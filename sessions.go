package main

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log"
	"maps"
	"os"
	"sync"
	"time"
)

// Signed-in browsers. A session is a random value kept in a cookie; the sessions file holds only its SHA-256, so a copy
// of the file cannot be used to sign in. A session ends after 30 days of not being used, and 90 days after it began.
// Cahier has no database: the sessions are a small JSON file next to the password (mode 0600), read at start and
// written whole at each change, by way of a file beside it (writeFile).
const (
	sessionIdle  = 30 * 24 * time.Hour
	sessionMax   = 90 * 24 * time.Hour
	sessionTouch = time.Hour // how often use is written down
	sessionMost  = 200       // more browsers than that: the least lately used goes
)

type session struct {
	PW      string `json:"pw"` // which password it was made with: a new password ends it
	Created int64  `json:"created"`
	Seen    int64  `json:"seen"`
	Agent   string `json:"agent,omitempty"`
}

type sessions struct {
	file string
	mu   sync.Mutex
	m    map[string]*session // by the SHA-256 of the cookie's value, in hex
}

// openSessions reads the sessions file; a missing one is no sessions, an unreadable one an error.
func openSessions(file string) (*sessions, error) {
	s := &sessions{file: file, m: map[string]*session{}}
	b, err := os.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, &s.m); err != nil {
		log.Printf("%s isn't readable, so every browser signs in again: %v", file, err)
		s.m = map[string]*session{}
	}
	if s.m == nil {
		s.m = map[string]*session{}
	}
	for k, x := range s.m {
		if x == nil {
			delete(s.m, k)
		}
	}
	return s, nil
}

func sessionID(token string) string {
	h := sha256.Sum256([]byte(token))
	return hex.EncodeToString(h[:])
}

// save writes the file; the caller holds mu.
func (s *sessions) save() error {
	b, err := json.Marshal(s.m)
	if err != nil {
		return err
	}
	return writeFile(s.file, b)
}

// live is whether a session still counts at now.
func (x *session) live(now time.Time) bool {
	return now.Sub(time.Unix(x.Created, 0)) <= sessionMax && now.Sub(time.Unix(x.Seen, 0)) <= sessionIdle
}

// newSession starts a session and returns the value for its cookie. What has run out goes, and past sessionMost
// the least lately used.
func (s *sessions) newSession(pw, agent string, now time.Time) (string, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	token := base64.RawURLEncoding.EncodeToString(b[:])
	if len(agent) > 200 {
		agent = agent[:200]
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	prev := s.m
	s.m = maps.Clone(prev)
	for k, x := range s.m {
		if !x.live(now) {
			delete(s.m, k)
		}
	}
	for len(s.m) >= sessionMost {
		oldest := ""
		for k, x := range s.m {
			if oldest == "" || x.Seen < s.m[oldest].Seen {
				oldest = k
			}
		}
		delete(s.m, oldest)
	}
	s.m[sessionID(token)] = &session{PW: pw, Created: now.Unix(), Seen: now.Unix(), Agent: agent}
	if err := s.save(); err != nil {
		s.m = prev
		return "", err
	}
	return token, nil
}

// valid says whether the cookie's value is a live session made with this password, and notes its use, at most once
// in sessionTouch: a write that fails then is said, not a reason to refuse the page.
func (s *sessions) valid(token, pw string, now time.Time) bool {
	if token == "" || len(token) > 100 {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	x := s.m[sessionID(token)]
	if x == nil || x.PW != pw || !x.live(now) {
		return false
	}
	if now.Sub(time.Unix(x.Seen, 0)) > sessionTouch {
		x.Seen = now.Unix()
		if err := s.save(); err != nil {
			log.Print(err)
		}
	}
	return true
}

// end and endAll say whether the sessions are gone: a sign-out the drive refused has signed no one out.
func (s *sessions) end(token string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	id := sessionID(token)
	x, ok := s.m[id]
	if !ok {
		return nil
	}
	delete(s.m, id)
	if err := s.save(); err != nil {
		s.m[id] = x
		return err
	}
	return nil
}

func (s *sessions) endAll() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	prev := s.m
	s.m = map[string]*session{}
	if err := s.save(); err != nil {
		s.m = prev
		return err
	}
	return nil
}

// count is how many browsers are signed in with this password.
func (s *sessions) count(pw string, now time.Time) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, x := range s.m {
		if x.PW == pw && x.live(now) {
			n++
		}
	}
	return n
}
