package main

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"strings"
	"sync"
	"time"
)

// The access key Claude's Cahier extension sends with every request to /mcp (Authorization: Bearer …): one at a time,
// made in Settings, shown once there and never again. The file (claude-key in the data folder, mode 0600) keeps only
// its SHA-256 and when it was made: 32 random bytes need no slow hash, and a copy of the file can't be used. A new key
// replaces the old one at once; Remove ends Claude's access. The key opens /mcp alone, and a browser session doesn't.

const keyPrefix = "cahier_"

type accessKey struct {
	file string
	now  func() time.Time

	mu   sync.Mutex
	sum  []byte // nil: no key
	made time.Time
	used time.Time // the last request with it since Cahier started; not written down
}

type keyFile struct {
	Sum  string    `json:"sum"`
	Made time.Time `json:"made"`
}

// openKey reads the key file; a missing one is no key, one that can't be read an error.
func openKey(file string) (*accessKey, error) {
	k := &accessKey{file: file, now: time.Now}
	b, err := os.ReadFile(file)
	if errors.Is(err, fs.ErrNotExist) {
		return k, nil
	}
	if err != nil {
		return nil, err
	}
	var f keyFile
	if err := json.Unmarshal(b, &f); err != nil {
		return nil, errors.New(file + ": " + err.Error())
	}
	sum, err := hex.DecodeString(f.Sum)
	if err != nil || len(sum) != sha256.Size {
		return nil, errors.New(file + ": not a key's sum")
	}
	k.sum, k.made = sum, f.Made
	return k, nil
}

// make makes a new key, which replaces the one before, and returns it: the only time it's seen whole.
func (k *accessKey) make() (string, error) {
	b := make([]byte, 32)
	rand.Read(b)
	key := keyPrefix + base64.RawURLEncoding.EncodeToString(b)
	sum := sha256.Sum256([]byte(key))
	k.mu.Lock()
	defer k.mu.Unlock()
	made := k.now().UTC().Truncate(time.Second)
	j, _ := json.Marshal(keyFile{Sum: hex.EncodeToString(sum[:]), Made: made})
	if err := writeFile(k.file, append(j, '\n')); err != nil {
		return "", err
	}
	k.sum, k.made, k.used = sum[:], made, time.Time{}
	return key, nil
}

// remove ends the key: no request to /mcp gets in until a new one is made.
func (k *accessKey) remove() error {
	k.mu.Lock()
	defer k.mu.Unlock()
	if err := os.Remove(k.file); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	k.sum, k.made, k.used = nil, time.Time{}, time.Time{}
	return nil
}

// check is whether an Authorization header carries the key, compared in the same time however much of it matches;
// a request it lets in counts as its use.
func (k *accessKey) check(header string) bool {
	got, ok := strings.CutPrefix(header, "Bearer ")
	if !ok || !strings.HasPrefix(got, keyPrefix) {
		return false
	}
	sum := sha256.Sum256([]byte(strings.TrimSpace(got)))
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.sum == nil || subtle.ConstantTimeCompare(sum[:], k.sum) != 1 {
		return false
	}
	k.used = k.now()
	return true
}

// state is what Settings says about the key: whether there is one, when it was made, and when it was last used.
func (k *accessKey) state() (has bool, made, used time.Time) {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.sum != nil, k.made, k.used
}
