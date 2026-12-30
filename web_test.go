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
	"slices"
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

// TestEmptyTrash: Empty asks on a page of its own, saying all the Trash holds, notes, removed notebooks and sections,
// and deletes just that: a note or a section removed after the question, in the same second too, makes it ask again
// and deletes nothing. Removed folders alone still have Empty; an empty Trash hasn't.
func TestEmptyTrash(t *testing.T) {
	l, c := notesWeb(t, append(slices.Clone(testNotes), "Work/Plans/Roof.md", "roof", "Later.md", "later",
		"Work/Late/attachments/x.png", "png")...)
	v := l.w.v
	hasEmpty := func() bool {
		t.Helper()
		return strings.Contains(l.do("GET", "/trash", nil, "", c).Body.String(), `href="/trash/empty"`)
	}
	sumRe := regexp.MustCompile(`name="sum" value="([0-9a-f]{64})"`)
	ask := func(want string) string {
		t.Helper()
		body := l.do("GET", "/trash/empty", nil, "", c).Body.String()
		m := sumRe.FindStringSubmatch(body)
		if m == nil || !strings.Contains(body, want) {
			t.Fatalf("the question, want %q: %s", want, body)
		}
		return m[1]
	}
	empty := func(sum, want string) {
		t.Helper()
		if rec := l.do("POST", "/trash/empty", url.Values{"sum": {sum}}, "", c); rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != want {
			t.Fatalf("empty: %d to %q, want %q", rec.Code, rec.Header().Get("Location"), want)
		}
	}
	if hasEmpty() {
		t.Error("Empty shown with nothing in the Trash")
	}
	if rec := l.do("GET", "/trash/empty", nil, "", c); rec.Code != http.StatusSeeOther {
		t.Errorf("asked with nothing to empty: %d", rec.Code)
	}
	for _, d := range []string{"Old", "Work/Gone"} {
		os.MkdirAll(filepath.Join(v.dir, d), 0o700)
	}
	v.scan()
	if err := v.removeDir("Old"); err != nil { // a notebook alone
		t.Fatal(err)
	}
	if body := l.do("GET", "/trash", nil, "", c).Body.String(); !hasEmpty() || !strings.Contains(body, "It still holds 1 removed notebook") {
		t.Errorf("a Trash of a removed notebook alone: %s", body)
	}
	for _, p := range []string{"Work/Plans/Roof.md", "Inbox/Idea.md"} {
		if _, err := v.toTrash(p); err != nil {
			t.Fatal(err)
		}
	}
	if err := v.removeDir("Work/Gone"); err != nil {
		t.Fatal(err)
	}
	sum := ask("It holds 2 notes, 1 removed notebook and 1 removed section, with the pictures and files in them. None")

	// After the question, in the same second: a section with a picture, then a note. Each makes it ask again.
	if err := v.removeDir("Work/Late"); err != nil {
		t.Fatal(err)
	}
	empty(sum, "/trash/empty?changed")
	if !strings.Contains(l.do("GET", "/trash/empty?changed", nil, "", c).Body.String(), "nothing was deleted") {
		t.Error("asked again without saying why")
	}
	sum = ask("It holds 2 notes, 1 removed notebook and 2 removed sections")
	// One note back, another in: as many notes as asked about, not the same ones.
	if _, err := v.restore("Inbox/Idea.md"); err != nil {
		t.Fatal(err)
	}
	if _, err := v.toTrash("Later.md"); err != nil {
		t.Fatal(err)
	}
	empty(sum, "/trash/empty?changed")
	if len(v.trashList()) != 2 {
		t.Errorf("deleted on a changed Trash: %+v", v.trashList())
	}
	empty(ask("It holds 2 notes, 1 removed notebook and 2 removed sections"), "/trash?did=purged")
	if l.note("Inbox/Idea.md") != "An idea\n" {
		t.Error("the restored note went with the Trash")
	}
	if ds, _ := os.ReadDir(filepath.Join(v.dir, trashDir)); len(ds) != 0 || len(v.trashList()) != 0 || hasEmpty() {
		var names []string
		filepath.WalkDir(filepath.Join(v.dir, trashDir), func(p string, d os.DirEntry, err error) error { names = append(names, p); return nil })
		t.Errorf("after Empty the trash folder holds %q, the list %d", names, len(v.trashList()))
	}
	for _, sum := range []string{"soon", ""} {
		if rec := l.do("POST", "/trash/empty", url.Values{"sum": {sum}}, "", c); rec.Code != http.StatusBadRequest {
			t.Errorf("sum %q: %d", sum, rec.Code)
		}
	}
	empty(strings.Repeat("0", 64), "/trash/empty?changed") // nothing left to empty: it asks, and that goes to the Trash

	// A note put in the place of a trashed one, on the drive, before Cahier looked again: same path, same size.
	trashed := filepath.Join(v.dir, trashDir, "Later.md")
	os.WriteFile(filepath.Join(v.dir, "Later.md"), []byte("old1"), 0o600)
	v.scan()
	if _, err := v.toTrash("Later.md"); err != nil {
		t.Fatal(err)
	}
	sum = ask("It holds 1 note.")
	os.Remove(trashed)
	os.WriteFile(trashed, []byte("new2"), 0o600)
	empty(sum, "/trash/empty?changed")
	if b, _ := os.ReadFile(trashed); string(b) != "new2" {
		t.Errorf("the replacement went: %q", b)
	}

	// A section removed again under the same name in the same second, after another tab emptied the first one.
	section := func(pic string) {
		t.Helper()
		os.MkdirAll(filepath.Join(v.dir, "Work/Again/attachments"), 0o700)
		os.WriteFile(filepath.Join(v.dir, "Work/Again/attachments", pic), []byte("png"), 0o600)
		v.scan()
		if err := v.removeDir("Work/Again"); err != nil {
			t.Fatal(err)
		}
	}
	section("a.png")
	first := ask("1 removed section")
	empty(first, "/trash?did=purged")
	section("b.png")
	empty(first, "/trash/empty?changed")
	var pics []string
	filepath.WalkDir(filepath.Join(v.dir, trashDir), func(p string, d os.DirEntry, err error) error {
		if err == nil && strings.HasSuffix(p, ".png") {
			pics = append(pics, filepath.Base(p))
		}
		return nil
	})
	if !slices.Equal(pics, []string{"b.png"}) {
		t.Errorf("the second section's picture: %q", pics)
	}
	empty(ask("1 removed section"), "/trash?did=purged")

	// A notebook named folders with a section named like a removal: its notes are notes, in the Trash and in its sum.
	for _, n := range []string{"A", "B"} {
		os.MkdirAll(filepath.Join(v.dir, "folders/Plan-1800000000"), 0o700)
		os.WriteFile(filepath.Join(v.dir, "folders/Plan-1800000000", n+".md"), []byte(n), 0o600)
	}
	v.scan()
	if _, err := v.toTrash("folders/Plan-1800000000/A.md"); err != nil {
		t.Fatal(err)
	}
	if l := v.trashList(); len(l) != 1 || l[0].Path != "folders/Plan-1800000000/A.md" {
		t.Errorf("the trash list: %+v", l)
	}
	sum = ask("It holds 1 note.")
	if _, err := v.toTrash("folders/Plan-1800000000/B.md"); err != nil {
		t.Fatal(err)
	}
	v.scan()
	empty(sum, "/trash/empty?changed")
	if len(v.trashList()) != 2 {
		t.Errorf("deleted on a changed Trash: %+v", v.trashList())
	}
	if got := binWords(1, 0, 0) + "|" + binWords(0, 2, 1) + "|" + binWords(2, 1, 0); got != "1 note|2 removed notebooks and 1 removed section|2 notes and 1 removed notebook" {
		t.Errorf("binWords: %q", got)
	}
}

// TestLicenses: licenses.txt has a license for every Go module go.mod needs and every npm package the editor is built
// from, at the version used, so a new or updated one can't ship without its license (tools/licenses.sh writes it).
func TestLicenses(t *testing.T) {
	got, err := os.ReadFile("web/static/licenses.txt")
	if err != nil {
		t.Fatal(err)
	}
	var want []string
	for _, f := range []struct{ name, suffix string }{{"go.mod", ""}, {"tools/editor/packages.txt", " (npm)"}} {
		b, err := os.ReadFile(f.name)
		if err != nil {
			t.Fatal(err)
		}
		for line := range strings.Lines(string(b)) {
			w := strings.Fields(strings.TrimPrefix(strings.TrimSpace(line), "require "))
			if len(w) >= 2 && !strings.HasPrefix(w[0], "#") && (f.suffix != "" || strings.Contains(w[0], ".") && strings.HasPrefix(w[1], "v")) {
				want = append(want, "==== "+w[0]+" "+w[1]+f.suffix+"\n")
			}
		}
	}
	if len(want) < 40 {
		t.Fatalf("read only %d modules and packages", len(want))
	}
	for _, w := range append(want, "==== Go ", "==== Material Icons") {
		if !bytes.Contains(got, []byte(w)) {
			t.Errorf("licenses.txt has no %q: run tools/licenses.sh", strings.TrimSpace(w))
		}
	}
}

// TestEmptyTrashLinks: a link in a removed section is in the question's sum, and Empty deletes the link, never what it
// names; a link added after the question makes it ask again.
func TestEmptyTrashLinks(t *testing.T) {
	l, c := notesWeb(t, "Work/Linked/attachments/a.png", "png", "Work/Late/attachments/b.png", "png")
	v := l.w.v
	outside := filepath.Join(t.TempDir(), "keep.txt")
	os.WriteFile(outside, []byte("keep"), 0o600)
	if err := os.Symlink(outside, filepath.Join(v.dir, "Work/Linked/attachments/link.png")); err != nil {
		t.Fatal(err)
	}
	v.scan()
	for _, d := range []string{"Work/Linked", "Work/Late"} {
		if err := v.removeDir(d); err != nil {
			t.Fatal(err)
		}
	}
	sumOf := func() string {
		t.Helper()
		m := regexp.MustCompile(`name="sum" value="([0-9a-f]{64})"`).FindStringSubmatch(l.do("GET", "/trash/empty", nil, "", c).Body.String())
		if m == nil {
			t.Fatal("no question")
		}
		return m[1]
	}
	empty := func(sum string) string {
		t.Helper()
		return l.do("POST", "/trash/empty", url.Values{"sum": {sum}}, "", c).Header().Get("Location")
	}
	sum := sumOf()
	var late string
	for _, r := range v.removedList() {
		if strings.Contains(r.path, "section") {
			if _, err := os.Stat(filepath.Join(v.dir, r.path, "Work/Late")); err == nil {
				late = filepath.Join(v.dir, r.path, "Work/Late/attachments/late-link.png")
			}
		}
	}
	if err := os.Symlink(outside, late); err != nil {
		t.Fatal(err)
	}
	if to := empty(sum); to != "/trash/empty?changed" {
		t.Errorf("a link added after the question: %q", to)
	}
	if to := empty(sumOf()); to != "/trash?did=purged" {
		t.Fatalf("empty: %q", to)
	}
	if ds, _ := os.ReadDir(filepath.Join(v.dir, trashDir)); len(ds) != 0 {
		t.Errorf("left in the trash folder: %d", len(ds))
	}
	if b, err := os.ReadFile(outside); err != nil || string(b) != "keep" {
		t.Errorf("what the link named: %q %v", b, err)
	}
}
