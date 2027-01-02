package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"html"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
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

// opener gives what an address on the page of the note at p opens, as a browser asks Cahier for it: what the file or
// note says it is (IS:name;), with the query it's opened with and the address's fragment; or "nothing: " and the answer.
func opener(l *lockedWeb, c *http.Cookie, p string) func(string) string {
	base, err := url.Parse(noteAddr(p))
	if err != nil {
		l.t.Fatal(err)
	}
	seen := map[string]string{}
	return func(address string) string {
		u, err := base.Parse(address)
		if err != nil || u.Host != "" || u.Scheme != "" {
			return "elsewhere: " + address
		}
		at := u.RequestURI()
		if seen[at] == "" {
			rec := l.do("GET", at, nil, "", c)
			_, query, _ := strings.Cut(at, "?")
			if to := rec.Header().Get("Location"); strings.HasPrefix(to, "/n/") {
				rec = l.do("GET", to, nil, "", c)
				_, query, _ = strings.Cut(to, "?")
			}
			query, _ = url.PathUnescape(query)
			_, is, ok := strings.Cut(rec.Body.String(), "IS:")
			is, _, _ = strings.Cut(is, ";")
			if seen[at] = html.UnescapeString(strings.ReplaceAll(is, "&amp;", "&")) + " ? " + query; !ok {
				seen[at] = "nothing: " + strconv.Itoa(rec.Code)
			}
		}
		return seen[at] + " # " + u.Fragment
	}
}

// TestMoveKeepsEveryLink opens every kind of link of a note on its page, before and after each kind of move: to another
// notebook, to one and under another name, and renamed where it is. Each leads to the file or note it names, with its
// query and its fragment; each notebook has files of the same names, so one that leads to the wrong one shows.
func TestMoveKeepsEveryLink(t *testing.T) {
	names := []string{"Guide.md", "Budget.md", "Why?.md", "Guide.md?copy.md", "a b (c).md", "Sub/Roof.md", "Dot.v1.md", "Both", "Both.md",
		"diagram.png", "v.png", "v.png?v=2", "P & Q=1.pdf", "é ü.png", "attachments/x.png", "100%.png", "100% done.png", "it's [1].png"}
	// How a note can write a name besides escaped: with a ? or a % as it is. In HTML that's another address.
	asIs := map[string]string{"Why?.md": "Why?.md", "Guide.md?copy.md": "Guide.md?copy.md", "v.png?v=2": "v.png?v=2",
		"100%.png": "100%.png", "100% done.png": "100%%20done.png"}
	type link struct{ text, want string }
	tags := regexp.MustCompile(`(?:href|src)="([^"]*)"`)
	attr := strings.NewReplacer("&", "&amp;", "'", "&#39;")
	var moves sync.WaitGroup // side by side, each in a Cahier of its own
	for _, m := range [][2]string{{"Work/Guide.md", "Home/Guide.md"}, {"Work/Guide.md", "Home/Deep/Handbook.md"}, {"Work/Guide.md", "Work/Handbook.md"},
		{"Work/Plans/Guide.md", "Home/Guide.md"}, {"Work/Plans/Guide.md", "Work/Plans/Handbook.md"}, {"Work/Plans/Guide.md", "R & D = (new)/The guide (2).md"}} {
		from, to := m[0], m[1]
		notes := []string{from, ""}
		for _, dir := range []string{"Work", "Work/Plans", "Home", "Home/Deep", "R & D = (new)"} {
			for _, f := range names {
				if p := dir + "/" + f; p != from && p != to {
					notes = append(notes, p, "IS:"+p+";")
				}
			}
		}
		var links []link
		for _, f := range names {
			for _, in := range []string{"", "./", "../" + path.Base(dirOf(from)) + "/", "../"} {
				if in == "../" && dirOf(from) == "Work" {
					continue
				}
				for _, behind := range []string{"", "#a", "?v=3", "?v=3&w=4#a", "?ref=x/../diagram.png", "?ref=Notes.md", "?back=/pinned"} {
					if in == "./" && behind != "" {
						continue
					}
					query, frag, _ := strings.Cut(strings.TrimPrefix(behind, "?"), "#")
					leads := func(f string) string {
						p := path.Join(dirOf(from), in, f)
						if p == from {
							p = "itself"
						}
						return p + " ? " + query + " # " + frag
					}
					markdown := func(d string) {
						for _, s := range []string{"[x](" + d + ")", "[x](<" + d + ">)", "![x](" + d + ")", "[x][r#]\n\n[r#]: " + d} {
							links = append(links, link{s, leads(f)})
						}
					}
					d := in + escapePath(f) + behind
					markdown(d)
					if s := asIs[f]; s != "" {
						markdown(in + s + behind)
					}
					want := leads(f)
					for _, s := range []string{`<a href="` + attr.Replace(d) + `">x</a>`, `<a href='` + attr.Replace(d) + `'>x</a>`, `<img src="` + attr.Replace(d) + `">`} {
						if f == "Both" { // the note is there without its .md too, and first
							want = leads("Both.md")
						}
						links = append(links, link{s, want})
					}
					if s, ok := strings.CutSuffix(f, ".md"); ok {
						links = append(links, link{`<a href="` + attr.Replace(in+escapePath(s)+behind) + `">x</a>`, want})
					}
				}
			}
		}
		var b strings.Builder
		b.WriteString("IS:itself;\n\n")
		for i, s := range links {
			b.WriteString("x " + strings.ReplaceAll(s.text, "[r#]", "[r"+strconv.Itoa(i)+"]") + "\n\n")
		}
		notes[1] = b.String()
		l, c := notesWeb(t, notes...)
		moves.Go(func() {
			check := func(p string) {
				open := opener(l, c, p)
				_, page, _ := strings.Cut(l.do("GET", noteAddr(p), nil, "", c).Body.String(), "IS:itself;")
				on := tags.FindAllStringSubmatch(page, -1)
				failed := 0
				for i, s := range links {
					if got := open(html.UnescapeString(on[i][1])); got != s.want {
						if failed++; failed <= 5 {
							t.Errorf("%s → %s, at %s: %s opens %s, want %s", from, to, p, s.text, got, s.want)
						}
					}
				}
				if failed > 0 {
					t.Errorf("%s → %s, at %s: %d of %d links", from, to, p, failed, len(links))
				}
			}
			check(from)
			if got, err := l.w.v.relocate(from, dirOf(to), titleOf(to)); err != nil || got != to {
				t.Error(got, err)
				return
			}
			check(to)
		})
	}
	moves.Wait()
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

// TestPages: every page answers, and only a list of cards, a note's page and the editor's may run a script: their own,
// the editor's by a nonce new each time.
func TestPages(t *testing.T) {
	l, c := notesWeb(t, testNotes...)
	for _, p := range []string{"/", "/pinned", "/f/Work", "/tag/urgent", "/search?q=idea", "/todo", "/due", "/trash", "/notebooks", "/settings", "/search?q=nothing"} {
		rec := l.do("GET", p, nil, "", c)
		if rec.Code != 200 {
			t.Errorf("%s: %d", p, rec.Code)
			continue
		}
		cards := strings.Contains(rec.Body.String(), `<article class="card`)
		want := "script-src 'none'"
		if cards {
			want = "script-src 'self';"
		}
		if csp := rec.Header().Get("Content-Security-Policy"); !strings.Contains(csp, want) {
			t.Errorf("%s: the policy is %q", p, csp)
		}
		if cards != strings.Contains(rec.Body.String(), `<script src="/static/share.js?v=`) || strings.Contains(rec.Body.String(), "<script>") {
			t.Errorf("%s: share.js where there are no cards, or none where there are", p)
		}
	}
	// A note's page has Edit, then one capsule of Share (hidden until share.js shows it, and gone on a phone: .wide)
	// and Pin, which stays on a phone. Its trail is its title alone, without the folder.
	if body := l.do("GET", "/n/Work/Plan", nil, "", c).Body.String(); !strings.Contains(body, `<div class="capsule"><button type="button" class="icon share wide" data-note="/n/Work/Plan" title="Share" aria-label="Share" hidden>`) ||
		!regexp.MustCompile(`(?s)accesskey="e"[^>]*>.*?</a>\s*<div class="capsule">.*?action="/pin">.*?</form></div>`).MatchString(body) || !strings.Contains(body, `<script src="/static/share.js?v=`) {
		t.Error("a note's page has no Share, or Share and Pin aren't one capsule after Edit, Pin kept on a phone")
	}
	for _, a := range []string{"/n/Work/Plan", "/edit/Work/Plan"} {
		if body := l.do("GET", a, nil, "", c).Body.String(); strings.Contains(body, `class="parent`) {
			t.Errorf("%s: the trail names the note's folder", a)
		}
	}
	// The editor's Color and M↓ are one capsule, as both change how the note looks; M↓ goes on a phone (.wide).
	if body := l.do("GET", "/edit/Work/Plan", nil, "", c).Body.String(); !regexp.MustCompile(`<div class="capsule"><button type="button" class="icon paint"[^>]*>.*?</button><button type="button" class="icon wide" id="view"[^>]*>.*?</button></div>`).MatchString(body) {
		t.Error("the editor's Color and M↓ aren't one capsule")
	}
	// Without the sidebar Tags is a tab of its own, before Lists, with the tags in its menu, chosen on a tag's page;
	// the Lists menu has no Tags, the sidebar's Lists card has, first.
	if body := l.do("GET", "/tag/urgent", nil, "", c).Body.String(); !strings.Contains(body, `<button class="chip tagged on" aria-current="true" popovertarget="tagged">`) ||
		!strings.Contains(body, `<button class="chip saved" popovertarget="saved">`) ||
		!regexp.MustCompile(`<div class="menu phone" id="tagged" popover><nav class="list tag-list" aria-label="Tags"><a class="on" aria-current="page" href="/tag/urgent">`).MatchString(body) ||
		strings.Contains(body, `id="tags-menu"`) || !strings.Contains(body, `id="tags-side"`) ||
		!regexp.MustCompile(`popovertarget="tagged">.*\n<button class="chip saved"`).MatchString(body) ||
		!regexp.MustCompile(`<nav class="list" aria-label="Lists">\n<div class="node tags">`).MatchString(body) {
		t.Error("a tag's page: no Tags tab chosen with its menu, or Tags still in the Lists menu, or not in the sidebar")
	}
	// Todo has no View: its task cards have no list view. Search stays, as on every list; the others keep View.
	// Nor Sort; and so for Due.
	for _, p := range []string{"/todo", "/due"} {
		if body := l.do("GET", p, nil, "", c).Body.String(); strings.Contains(body, `action="/settings/view"`) || strings.Contains(body, `action="/settings/sort"`) || !strings.Contains(body, `aria-label="Search"`) {
			t.Errorf("%s has View or Sort, or no Search", p)
		}
	}
	if body := l.do("GET", "/", nil, "", c).Body.String(); !strings.Contains(body, `action="/settings/view"`) {
		t.Error("All has no View")
	}
	// Move to Trash, with its key, is in the editor and, with the sidebar only (.desk), on a note's page.
	for a, form := range map[string]string{"/n/Work/Plan": `<form class="desk" method="post" action="/remove">`, "/edit/Work/Plan": `<form method="post" action="/remove" id="trash">`} {
		want := form + `<input type="hidden" name="note" value="Work/Plan"><button class="icon" accesskey="x" title="Move to Trash · ⌃⌥X"`
		if body := l.do("GET", a, nil, "", c).Body.String(); !strings.Contains(body, want) || strings.Count(body, `action="/remove"`) != 1 {
			t.Errorf("%s: no Move to Trash as it should be", a)
		}
	}
	// A note's page runs share.js only.
	if rec := l.do("GET", "/n/Work/Plan", nil, "", c); !strings.Contains(rec.Header().Get("Content-Security-Policy"), "script-src 'self';") ||
		!strings.Contains(rec.Body.String(), `<script src="/static/share.js?v=`) || strings.Contains(rec.Body.String(), "<script>") {
		t.Errorf("a note's page: %q", rec.Header().Get("Content-Security-Policy"))
	}
	// Share: on a card with words or a picture, twice (beside the pin, and in the swipe), hidden until share.js finds
	// the browser can share files; none on an empty note's card or a note too large to read.
	os.WriteFile(filepath.Join(l.w.v.dir, "Inbox", "Blank.md"), nil, 0o600)
	os.WriteFile(filepath.Join(l.w.v.dir, "Inbox", "Huge.md"), []byte(strings.Repeat("word ", maxNote/4)), 0o600)
	l.w.v.scan()
	body := l.do("GET", "/", nil, "", c).Body.String()
	share := func(addr string) int {
		return strings.Count(body, `<button type="button" class="share" data-note="`+addr+`" aria-label="Share `)
	}
	if share("/n/Work/Plan") != 2 || share("/n/Inbox/Idea") != 2 || share("/n/Inbox/Blank") != 0 || share("/n/Inbox/Huge") != 0 ||
		strings.Count(body, `class="share"`) != strings.Count(body, `title="Share" hidden></button>`) {
		t.Errorf("Share: Plan %d, Idea %d, Blank %d, Huge %d", share("/n/Work/Plan"), share("/n/Inbox/Idea"), share("/n/Inbox/Blank"), share("/n/Inbox/Huge"))
	}
	// An empty note's page, and a big one's, have no Share, so no script and a policy that allows none.
	for _, addr := range []string{"/n/Inbox/Blank", "/n/Inbox/Huge"} {
		rec := l.do("GET", addr, nil, "", c)
		if rec.Header().Get("Content-Security-Policy") != csp || strings.Contains(rec.Body.String(), "<script") {
			t.Errorf("%s: a script, or a policy that allows one: %q", addr, rec.Header().Get("Content-Security-Policy"))
		}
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
	const name = "Draft %20 (final).jpg"
	fw, _ := mw.CreateFormFile("file", name)
	fw.Write([]byte("jpg"))
	mw.Close()
	req := httptest.NewRequest("POST", "/attach/Work/Plan", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.AddCookie(c)
	rec := httptest.NewRecorder()
	l.h.ServeHTTP(rec, req)
	var upload struct{ Link, Name string }
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &upload) != nil || upload.Name != name {
		t.Fatalf("upload: %d %s", rec.Code, rec.Body.String())
	}
	text := "![photo](" + upload.Link + ")"
	if _, err := l.w.v.create("Work", "Photo", text); err != nil {
		t.Fatal(err)
	}
	check := func(note string) {
		t.Helper()
		body := l.do("GET", note, nil, "", c).Body.String()
		m := regexp.MustCompile(`<img src="([^"]+)" alt="photo"`).FindStringSubmatch(body)
		if len(m) != 2 {
			t.Fatalf("no photo in %s", note)
		}
		if got := l.do("GET", html.UnescapeString(m[1]), nil, "", c); got.Code != 200 || got.Body.String() != "jpg" {
			t.Errorf("%s: photo at %s returned %d", note, m[1], got.Code)
		}
	}
	check("/n/Work/Photo")
	if _, err := l.w.v.relocate("Work/Photo.md", "Inbox", "Photo"); err != nil {
		t.Fatal(err)
	}
	check("/n/Inbox/Photo")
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
	if page := l.do("GET", loc, nil, "", c).Body.String(); !strings.Contains(page, "Only an empty notebook or section can be removed") {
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

// TestRemoveWarning: the notebooks page says what goes along with one removed, only where one can be.
func TestRemoveWarning(t *testing.T) {
	l, c := notesWeb(t, "Inbox/Idea.md", "An idea", "Work/Plan.md", "A plan")
	const says = "pictures and files to the Trash"
	if page := l.do("GET", "/notebooks", nil, "", c).Body.String(); strings.Contains(page, says) || strings.Contains(page, ">Remove<") {
		t.Error("a warning, or a Remove, with notes in each notebook")
	}
	if _, err := l.w.v.mkdir("Work", "Empty"); err != nil {
		t.Fatal(err)
	}
	if page := l.do("GET", "/notebooks", nil, "", c).Body.String(); !strings.Contains(page, says) || !strings.Contains(page, ">Remove<") {
		t.Error("an empty section can be removed without the warning")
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

// titles are the cards' titles on a list's page, in order.
func titles(body string) []string {
	var out []string
	for _, m := range regexp.MustCompile(`<a class="open" href="[^"]*">([^<]*)</a>`).FindAllStringSubmatch(body, -1) {
		out = append(out, m[1])
	}
	return out
}

// TestSort: a browser's lists go by title once it chose so, the pinned first in All still; back by date, the last
// edited first; and the choice starts the list from its first page.
func TestSort(t *testing.T) {
	l, c := notesWeb(t, "Inbox/beta.md", "x", "Inbox/Alpha.md", "x", "Work/gamma.md", "x", "Work/Zed.md", "---\npinned: true\n---\nx")
	for i, n := range []string{"Inbox/Alpha.md", "Work/Zed.md", "Inbox/beta.md", "Work/gamma.md"} { // gamma the last edited
		at := time.Now().Add(time.Duration(i-10) * time.Hour)
		if err := os.Chtimes(filepath.Join(l.w.v.dir, filepath.FromSlash(n)), at, at); err != nil {
			t.Fatal(err)
		}
	}
	if err := l.w.v.scan(); err != nil {
		t.Fatal(err)
	}
	rec := l.do("POST", "/settings/sort", url.Values{"sort": {"title"}, "back": {"/f/Inbox"}}, "", c)
	by := cookieNamed(rec, "sort")
	if rec.Code != 303 || rec.Header().Get("Location") != "/f/Inbox" || by == nil || by.Value != "title" {
		t.Fatalf("sort by title: %d %v", rec.Code, rec.Header())
	}
	for _, x := range []struct {
		path        string
		date, title []string
	}{
		{"/", []string{"Zed", "gamma", "beta", "Alpha"}, []string{"Zed", "Alpha", "beta", "gamma"}},
		{"/f/Inbox", []string{"beta", "Alpha"}, []string{"Alpha", "beta"}},
		{"/f/Work", []string{"gamma", "Zed"}, []string{"gamma", "Zed"}},
		{"/search?q=x", []string{"gamma", "beta", "Zed", "Alpha"}, []string{"Alpha", "beta", "gamma", "Zed"}},
	} {
		if got := titles(l.do("GET", x.path, nil, "", c).Body.String()); !slices.Equal(got, x.date) {
			t.Errorf("%s by date: %v, want %v", x.path, got, x.date)
		}
		if got := titles(l.do("GET", x.path, nil, "", c, by).Body.String()); !slices.Equal(got, x.title) {
			t.Errorf("%s by title: %v, want %v", x.path, got, x.title)
		}
	}
	if set := l.do("POST", "/settings/sort", url.Values{"sort": {"date"}}, "", c, by).Header().Get("Set-Cookie"); !strings.HasPrefix(set, "sort=;") || !strings.Contains(set, "Max-Age=0") {
		t.Errorf("sort by date: the choice stays: %q", set)
	}
	if rec := l.do("POST", "/settings/sort", url.Values{"sort": {"size"}}, "", c); rec.Code != 400 {
		t.Errorf("an unknown sort: %d", rec.Code)
	}
	// Its menu comes back to the list's first page, and by title the pages are Previous and Next.
	for i := range pageSize + 1 {
		os.WriteFile(filepath.Join(l.w.v.dir, "Work", fmt.Sprintf("n%02d.md", i)), []byte("y"), 0o600)
	}
	l.w.v.scan()
	body := l.do("GET", "/f/Work?page=2", nil, "", c, by).Body.String()
	if !strings.Contains(body, `action="/settings/sort"><input type="hidden" name="back" value="/f/Work">`) ||
		!strings.Contains(body, `aria-label="Previous"`) || strings.Contains(body, `aria-label="Newer"`) {
		t.Error("by title, page 2 has no way back to page 1, or says Newer")
	}
}

func TestDueEditConflict(t *testing.T) {
	const a, b, c = "2027-01-10", "2027-01-11", "2027-01-12"
	l, cookie := notesWeb(t, "Inbox/Plan.md", "---\ndue: "+a+"\n---\nbody")
	if page := l.do("GET", "/edit/Inbox/Plan", nil, "", cookie); !strings.Contains(page.Body.String(), `name="wasDue" value="`+a+`"`) {
		t.Error("the form didn't keep the date it showed")
	}
	submit := func(title, was, due string) string {
		form := url.Values{"note": {"Inbox/Plan"}, "folder": {"Inbox"}, "title": {title}, "wasDue": {was}, "due": {due}}
		return l.do("POST", "/move", form, "", cookie).Header().Get("Location")
	}
	submit("Plan", a, b)
	if to := submit("Changed", a, c); to != "/edit/Inbox/Plan?did=conflict" {
		t.Fatalf("two different date edits: %q", to)
	}
	if to := submit("Renamed", a, a); to != "/n/Inbox/Renamed?did=renamed" || l.note("Inbox/Renamed.md") != "---\ndue: "+b+"\n---\nbody" {
		t.Error("a rename from an old tab lost the other tab's date")
	}
	// A form of before the date went along (a tab left open over an update) can't say which date it had.
	form := url.Values{"note": {"Inbox/Renamed"}, "folder": {"Inbox"}, "title": {"Older"}, "due": {a}}
	if to := l.do("POST", "/move", form, "", cookie).Header().Get("Location"); to != "/edit/Inbox/Renamed?did=conflict" ||
		l.note("Inbox/Renamed.md") != "---\ndue: "+b+"\n---\nbody" {
		t.Errorf("an older form: %q, %q", to, l.note("Inbox/Renamed.md"))
	}
	l.do("POST", "/due?was="+b, url.Values{"note": {"Inbox/Renamed"}}, "", cookie) // done: the date is off
	if to := l.do("POST", "/move", form, "", cookie).Header().Get("Location"); to != "/edit/Inbox/Renamed?did=conflict" || l.note("Inbox/Renamed.md") != "body" {
		t.Errorf("an older form, the date taken off since: %q, %q", to, l.note("Inbox/Renamed.md"))
	}
}

func TestFailedDueMoveKeepsOriginal(t *testing.T) {
	text := strings.Repeat("a", maxNote)
	l, c := notesWeb(t, "Work/Plan.md", text)
	form := url.Values{"note": {"Work/Plan"}, "folder": {"Inbox"}, "title": {"New"}, "wasDue": {""}, "due": {"2027-01-12"}}
	r := l.do("POST", "/move", form, "", c)
	if r.Code != http.StatusUnprocessableEntity || !strings.Contains(r.Body.String(), "too large to save") {
		t.Errorf("move: status %d, expected an editor with a size error", r.Code)
	}
	if l.w.v.get("Inbox/New.md") != nil || l.note("Work/Plan.md") != text {
		t.Error("the rejected change moved the note")
	}
}

func TestDueReturnPage(t *testing.T) {
	var notes []string
	for i := range pageSize + 2 {
		notes = append(notes, fmt.Sprintf("Inbox/D%02d.md", i), "---\ndue: 2027-01-15\n---\nx")
	}
	l, c := notesWeb(t, notes...)
	for _, page := range []string{"/due", "/due?page=2"} {
		body := l.do("GET", page, nil, "", c).Body.String()
		if !strings.Contains(body, `name="back" value="`+page+`"`) {
			t.Errorf("completing a note doesn't return to %s", page)
		}
		m := regexp.MustCompile(`href="(/n/Inbox/D[^"]+)"`).FindStringSubmatch(body)
		if m == nil {
			t.Fatalf("no note on %s", page)
		}
		u, err := url.Parse(html.UnescapeString(m[1]))
		if err != nil || u.Query().Get("back") != page {
			t.Errorf("opening %q doesn't preserve the page", m[1])
		}
	}
}

// TestDue: a date set in the Note card is a line in the note's file, shown on its card, its page and in Due, by day;
// ticked there, the date goes and the note stays.
func TestDue(t *testing.T) {
	l, c := notesWeb(t, "Inbox/Late.md", "---\ndue: 2027-01-14\n---\nx", "Inbox/Now.md", "---\ndue: '2027-01-15'\n---\n- [ ] x",
		"Work/Soon.md", "---\ndue: 2027-01-22T09:00\n---\nx", "Work/Far.md", "---\ndue: 2028-02-01\n---\nx", "Work/Odd.md", "---\ndue: next week\n---\nx", "Work/None.md", "x")
	l.w.v.now = func() time.Time { return time.Date(2027, 1, 15, 23, 0, 0, 0, time.Local) }
	due := func() string { return l.do("GET", "/due", nil, "", c).Body.String() }
	body := due()
	last := -1
	for _, want := range []string{`<h2 class="late">Overdue</h2>`, `/n/Inbox/Late?back=`, `<h2>Today</h2>`, `/n/Inbox/Now?back=`, `Inbox · today · 1 open</p>`,
		`<h2>Next 7 days</h2>`, `/n/Work/Soon?back=`, `Work · Jan 22</p>`, `<h2>Later</h2>`, `/n/Work/Far?back=`, `Work · Feb 1, 2028</p>`} {
		i := strings.Index(body, want)
		if i <= last {
			t.Errorf("Due has no %s after the one before it", want)
		}
		last = max(last, i)
	}
	if !strings.Contains(body, `<span class="count">4 notes</span>`) || strings.Contains(body, "/n/Work/Odd?") || strings.Contains(body, "/n/Work/None?") {
		t.Error("Due counts or lists a note without a date")
	}
	if !regexp.MustCompile(`(?s)<a[^>]* href="/pinned".*?</a>\s*<a class="on" aria-current="page" href="/due">.*?<span class="n">4</span></a>\s*<a href="/todo"`).MatchString(body) {
		t.Error("Due isn't right after Todo in the Lists, with its count")
	}
	if all := l.do("GET", "/", nil, "", c).Body.String(); !strings.Contains(all, ` · <span class="late">due Jan 14</span></p>`) || !strings.Contains(all, ` · 1 open · due today</p>`) {
		t.Error("the cards don't say when their notes are due")
	}
	if n := l.do("GET", "/n/Inbox/Late", nil, "", c).Body.String(); !strings.Contains(n, ` · <span class="late">due Jan 14</span>`) {
		t.Error("a note's page doesn't say when it's due")
	}

	// A tick takes the date off; one from an old page, of another date, changes nothing.
	tick := func(note, was string) string {
		return l.do("POST", "/due?was="+was, url.Values{"note": {note}, "back": {"/due"}}, "", c).Header().Get("Location")
	}
	if to := tick("Inbox/Late", "2027-01-13"); to != "/due?did=conflict" || !strings.Contains(l.note("Inbox/Late.md"), "due: 2027-01-14") {
		t.Errorf("a tick from an old page: %q", to)
	}
	if to := tick("Inbox/Late", "2027-01-14"); to != "/due?did=undue" || l.note("Inbox/Late.md") != "x" {
		t.Errorf("ticked: %q, the note is %q", to, l.note("Inbox/Late.md"))
	}
	if to := tick("Inbox/Gone", "2027-01-14"); to != "/due?did=conflict" {
		t.Errorf("a note that's gone: %q", to)
	}

	// The Note card sets it, changes it with the title, and takes it off; the rest of the front matter stays.
	move := func(note, title, folder, due string) (int, string) {
		was := ""
		if n := l.w.v.get(note + ".md"); n != nil {
			was = n.Due
		}
		rec := l.do("POST", "/move", url.Values{"note": {note}, "title": {title}, "folder": {folder}, "wasDue": {was}, "due": {due}}, "", c)
		return rec.Code, rec.Header().Get("Location")
	}
	if _, to := move("Work/None", "None", "Work", "2027-03-01"); to != "/n/Work/None?did=due" || l.note("Work/None.md") != "---\ndue: 2027-03-01\n---\nx" {
		t.Errorf("set: %q, %q", to, l.note("Work/None.md"))
	}
	if body := l.do("GET", "/edit/Work/None", nil, "", c).Body.String(); !strings.Contains(body, `<input type="date" name="due" value="2027-03-01">`) {
		t.Error("the editor doesn't show the due date")
	} else if i := strings.Index(body, `id="about"`); i < 0 || i > strings.Index(body, `id="editor"`) {
		t.Error("the editor's title, notebook and due date aren't above its text")
	}
	if _, to := move("Work/None", "Some", "Inbox", "2027-03-02"); to != "/n/Inbox/Some?did=moved" || !strings.Contains(l.note("Inbox/Some.md"), "due: 2027-03-02") {
		t.Errorf("moved with a date: %q", to)
	}
	if _, to := move("Inbox/Some", "Some", "Inbox", ""); to != "/n/Inbox/Some?did=undue" || l.note("Inbox/Some.md") != "x" {
		t.Errorf("taken off: %q, %q", to, l.note("Inbox/Some.md"))
	}
	if _, to := move("Inbox/Some", "Some", "Inbox", ""); to != "/n/Inbox/Some" {
		t.Errorf("nothing changed: %q", to)
	}
	if code, _ := move("Inbox/Some", "Some", "Inbox", "2027-02-30"); code != 400 {
		t.Errorf("a day that isn't there: %d", code)
	}
	// Another editor's due: that's no date stays, as does one a form without the field says nothing of.
	move("Work/Odd", "Odd", "Work", "")
	if !strings.Contains(l.note("Work/Odd.md"), "due: next week") {
		t.Error("a due: line Cahier can't read was taken out")
	}
	l.do("POST", "/move", url.Values{"note": {"Work/Far"}, "title": {"Farther"}, "folder": {"Work"}}, "", c)
	if !strings.Contains(l.note("Work/Farther.md"), "due: 2028-02-01") {
		t.Error("a form without a due date took it off")
	}
}
