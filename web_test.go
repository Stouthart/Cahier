package main

import (
	"bytes"
	"encoding/json"
	"html"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// notesWeb is the app signed in, with notes (path: text) in its vault.
func notesWeb(t *testing.T, notes ...string) (*lockedWeb, *http.Cookie) {
	t.Helper()
	l := withPassword(t)
	for i := 0; i+1 < len(notes); i += 2 {
		p := filepath.Join(l.w.v.dir, filepath.FromSlash(notes[i]))
		os.MkdirAll(filepath.Dir(p), 0o700)
		if err := os.WriteFile(p, []byte(notes[i+1]), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := l.w.v.scan(); err != nil {
		t.Fatal(err)
	}
	return l, l.signIn("")
}

func (l *lockedWeb) note(p string) string {
	l.t.Helper()
	b, err := os.ReadFile(filepath.Join(l.w.v.dir, filepath.FromSlash(p)))
	if err != nil {
		l.t.Fatal(err)
	}
	return string(b)
}

var testNotes = []string{
	"Work/Plan.md", "---\npinned: true\n---\n# Plan\n\n- [ ] one\n- [ ] two #urgent\n\n![s](attachments/s.png)\n",
	"Work/attachments/s.png", "png",
	"Work/attachments/evil.svg", "<svg onload=alert(1)>",
	"Inbox/Idea.md", "An idea\n",
}

// TestPages: every page answers, and only the editor's may run a script: its own, by a nonce new each time.
func TestPages(t *testing.T) {
	l, c := notesWeb(t, testNotes...)
	for _, p := range []string{"/", "/pinned", "/f/Work", "/tag/urgent", "/search?q=idea", "/todo", "/trash", "/notebooks", "/settings"} {
		rec := l.do("GET", p, nil, "", c)
		if rec.Code != 200 {
			t.Errorf("%s: %d", p, rec.Code)
			continue
		}
		if csp := rec.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "script-src 'none'") {
			t.Errorf("%s: the policy is %q", p, csp)
		}
	}
	// A note's page runs its own script only: a click on its words opens the editor there.
	if rec := l.do("GET", "/n/Work/Plan", nil, "", c); !strings.Contains(rec.Header().Get("Content-Security-Policy"), "script-src 'self';") ||
		!strings.Contains(rec.Body.String(), `<script src="/static/note.js?v=`) || strings.Contains(rec.Body.String(), "<script>") {
		t.Errorf("a note's page: %q", rec.Header().Get("Content-Security-Policy"))
	}
	nonce := regexp.MustCompile(`'nonce-([^']+)'`)
	var seen string
	for range 2 {
		rec := l.do("GET", "/edit/Work/Plan", nil, "", c)
		csp := rec.Header().Get("Content-Security-Policy")
		m := nonce.FindStringSubmatch(csp)
		if rec.Code != 200 || !strings.Contains(csp, "script-src 'self';") || m == nil {
			t.Fatalf("the editor: %d %q", rec.Code, csp)
		}
		if !strings.Contains(html.UnescapeString(rec.Body.String()), `data-nonce="`+m[1]+`"`) || m[1] == seen {
			t.Errorf("the nonce %q isn't the page's, or not new", m[1])
		}
		seen = m[1]
		if strings.Contains(rec.Body.String(), "pinned: true") {
			t.Error("the editor shows the front matter")
		}
	}
	if rec := l.do("GET", "/n/Nope", nil, "", c); rec.Code != 302 || rec.Header().Get("Location") != "/" {
		t.Errorf("a missing note: %d", rec.Code)
	}
}

func (l *lockedWeb) autosave(p, text, ver string, c *http.Cookie) (int, map[string]string) {
	l.t.Helper()
	req := httptest.NewRequest("POST", p, strings.NewReader(url.Values{"text": {text}, "ver": {ver}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("X-Cahier-Save", "1")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	req.AddCookie(c)
	rec := httptest.NewRecorder()
	l.h.ServeHTTP(rec, req)
	var j map[string]string
	json.Unmarshal(rec.Body.Bytes(), &j)
	return rec.Code, j
}

// TestAutosave: the editor's saves answer in JSON; one from an old page is refused and says why.
func TestAutosave(t *testing.T) {
	l, c := notesWeb(t, testNotes...)
	_, ver, _ := l.w.v.text("Work/Plan.md")
	code, j := l.autosave("/edit/Work/Plan", "New body\r\n", ver, c)
	if code != 200 || j["ver"] == "" {
		t.Fatalf("a save: %d %v", code, j)
	}
	if got := l.note("Work/Plan.md"); got != "---\npinned: true\n---\nNew body\n" {
		t.Errorf("saved: %q", got)
	}
	if code, j := l.autosave("/edit/Work/Plan", "Old page", ver, c); code != 409 || !strings.Contains(j["error"], "changed elsewhere") {
		t.Errorf("a save from an old page: %d %v", code, j)
	}
	if code, _ := l.autosave("/edit/Work/Gone", "x", ver, c); code != 404 {
		t.Errorf("a save to a missing note: %d", code)
	}
	if code, answer := l.autosave("/edit/Work/Plan", strings.Repeat("x", maxNote+1), j["ver"], c); code != http.StatusUnprocessableEntity ||
		!strings.Contains(answer["error"], "too large") {
		t.Errorf("a note over maxNote: %d %v", code, answer)
	}
	// Signed out, the editor's save is refused, not followed to the sign-in.
	if code, _ := l.autosave("/edit/Work/Plan", "x", j["ver"], &http.Cookie{Name: cookieName, Value: "nope"}); code == 200 {
		t.Error("a save without a session")
	}
}

// TestTickPinColor: the note's buttons change the file, and a tick from an old page changes nothing.
func TestTickPinColor(t *testing.T) {
	l, c := notesWeb(t, testNotes...)
	ver := version([]byte(l.note("Work/Plan.md")))
	rec := l.do("POST", "/tick", url.Values{"note": {"Work/Plan"}, "task": {"1"}, "ver": {ver}}, "", c)
	if rec.Code != 303 || !strings.Contains(l.note("Work/Plan.md"), "- [x] two") {
		t.Errorf("tick: %d %q\n%s", rec.Code, rec.Header().Get("Location"), l.note("Work/Plan.md"))
	}
	rec = l.do("POST", "/tick", url.Values{"note": {"Work/Plan"}, "task": {"0"}, "ver": {ver}}, "", c)
	if !strings.Contains(rec.Header().Get("Location"), "did=conflict") || strings.Contains(l.note("Work/Plan.md"), "- [x] one") {
		t.Errorf("a tick from an old page: %q", rec.Header().Get("Location"))
	}
	l.do("POST", "/pin", url.Values{"note": {"Work/Plan"}, "on": {"0"}}, "", c)
	if strings.Contains(l.note("Work/Plan.md"), "pinned") {
		t.Error("unpinned, the file still says pinned")
	}
	l.do("POST", "/color", url.Values{"note": {"Inbox/Idea"}, "color": {"green"}}, "", c)
	if got := l.note("Inbox/Idea.md"); got != "---\ncolor: green\n---\nAn idea\n" {
		t.Errorf("colored: %q", got)
	}
	l.do("POST", "/color", url.Values{"note": {"Inbox/Idea"}, "color": {"blink"}}, "", c)
	if !strings.Contains(l.note("Inbox/Idea.md"), "color: green") {
		t.Error("an unknown color was written")
	}
}

// TestFiles: a note's pictures show, anything else downloads, every file in a sandbox; notes and hidden files are
// no files.
func TestFiles(t *testing.T) {
	l, c := notesWeb(t, testNotes...)
	rec := l.do("GET", "/file/Work/attachments/s.png", nil, "", c)
	if rec.Code != 200 || rec.Header().Get("Content-Disposition") != "" || !strings.Contains(rec.Header().Get("Content-Security-Policy"), "sandbox") {
		t.Errorf("a picture: %d %v", rec.Code, rec.Header())
	}
	rec = l.do("GET", "/file/Work/attachments/evil.svg", nil, "", c)
	if rec.Code != 200 || rec.Header().Get("Content-Disposition") != "attachment" {
		t.Errorf("an SVG: %d %q", rec.Code, rec.Header().Get("Content-Disposition"))
	}
	for _, p := range []string{"/file/Work/Plan.md", "/file/.trash/x.md", "/file/..%2Fpassword", "/file/Work/attachments/none.png"} {
		if rec := l.do("GET", p, nil, "", c); rec.Code == 200 {
			t.Errorf("%s: %d", p, rec.Code)
		}
	}
	// A relative src in a note's raw HTML lands on /n/: the file is served from there too.
	if rec := l.do("GET", "/n/Work/attachments/s.png", nil, "", c); rec.Code != 200 || rec.Body.String() != "png" {
		t.Errorf("a file by /n/: %d", rec.Code)
	}
	if rec := l.do("GET", "/file/Work/attachments/s.png", nil, ""); rec.Code != 303 {
		t.Errorf("a file signed out: %d", rec.Code)
	}
}

// TestUpload stores a dropped file next to its note and gives its address back.
func TestUpload(t *testing.T) {
	l, c := notesWeb(t, testNotes...)
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fw, _ := mw.CreateFormFile("file", "photo.jpg")
	fw.Write([]byte("jpg"))
	mw.Close()
	req := httptest.NewRequest("POST", "/attach/Work/Plan", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.AddCookie(c)
	rec := httptest.NewRecorder()
	l.h.ServeHTTP(rec, req)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "attachments/photo.jpg") {
		t.Fatalf("upload: %d %s", rec.Code, rec.Body.String())
	}
	if l.note("Work/attachments/photo.jpg") != "jpg" {
		t.Error("the file isn't there")
	}
}

// TestNewMove: New opens an empty note, Move renames and files it, and nothing is left at /capture.
func TestNewMove(t *testing.T) {
	l, c := notesWeb(t, testNotes...)
	if rec := l.do("POST", "/capture", url.Values{"text": {"Buy milk"}}, "", c); rec.Code == 303 || l.w.v.get("Inbox/Buy milk.md") != nil {
		t.Errorf("a quick note was taken: %d", rec.Code)
	}
	rec := l.do("POST", "/new", url.Values{"folder": {"Work"}}, "", c)
	if rec.Code != 303 || !strings.HasPrefix(rec.Header().Get("Location"), "/edit/Work/Untitled") {
		t.Errorf("new: %d %q", rec.Code, rec.Header().Get("Location"))
	}
	rec = l.do("POST", "/move", url.Values{"note": {"Inbox/Idea"}, "folder": {"Work"}, "title": {"Big idea"}}, "", c)
	if rec.Code != 303 || l.w.v.get("Work/Big idea.md") == nil {
		t.Errorf("move: %d %q", rec.Code, rec.Header().Get("Location"))
	}
	rec = l.do("POST", "/move", url.Values{"note": {"Work/Big idea"}, "folder": {"../.."}, "title": {"x"}}, "", c)
	if rec.Code == 303 && l.w.v.get("Work/Big idea.md") == nil {
		t.Error("a move out of the vault")
	}
	l.do("POST", "/remove", url.Values{"note": {"Work/Big idea"}}, "", c)
	if l.w.v.get("Work/Big idea.md") != nil || len(l.w.v.trashList()) != 1 {
		t.Error("remove didn't trash it")
	}
}

// TestNotebookErrors: a redirect names a problem by code, so an address can't put words on the page.
func TestNotebookErrors(t *testing.T) {
	l, c := notesWeb(t, testNotes...)
	rec := l.do("POST", "/notebooks/remove", url.Values{"dir": {"Work"}}, "", c)
	loc := rec.Header().Get("Location")
	if !strings.Contains(loc, "err=full") {
		t.Fatalf("removing a full notebook: %q", loc)
	}
	if page := l.do("GET", loc, nil, "", c).Body.String(); !strings.Contains(page, "Only an empty folder can be removed") {
		t.Error("the problem isn't said")
	}
	if page := l.do("GET", "/notebooks?err=Your+session+ended.+Sign+in+at+evil.example", nil, "", c).Body.String(); strings.Contains(page, "evil.example") {
		t.Error("an address put its words on the page")
	}
}

// TestCrossSite: a post from another site changes nothing.
func TestCrossSite(t *testing.T) {
	l, c := notesWeb(t, testNotes...)
	req := httptest.NewRequest("POST", "/remove", strings.NewReader("note=Work/Plan"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	req.AddCookie(c)
	rec := httptest.NewRecorder()
	l.h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden || l.w.v.get("Work/Plan.md") == nil {
		t.Errorf("a cross-site remove: %d", rec.Code)
	}
}
