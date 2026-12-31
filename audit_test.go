package main

import (
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestBigNote: a note over maxNote is listed and named too large, never read.
func TestBigNote(t *testing.T) {
	l, c := notesWeb(t, "Inbox/Big.md", strings.Repeat("> ", maxNote/2+1), "Inbox/Small.md", "small")
	n := l.w.v.get("Inbox/Big.md")
	if n == nil || !n.Big {
		t.Fatalf("the big note: %+v", n)
	}
	if body := l.do("GET", "/f/Inbox", nil, "", c).Body.String(); !strings.Contains(body, "Big") {
		t.Error("the big note isn't listed")
	}
	if rec := l.do("GET", "/n/Inbox/Big", nil, "", c); rec.Code != 200 || !strings.Contains(rec.Body.String(), "too large to show here") {
		t.Errorf("the big note's page: %d", rec.Code)
	} else if strings.Contains(rec.Body.String(), `href="/edit/Inbox/Big"`) || strings.Contains(rec.Body.String(), "<script") ||
		strings.Contains(rec.Header().Get("Content-Security-Policy"), "script-src 'self'") {
		t.Error("the big note's page offers its editor")
	}
	if rec := l.do("GET", "/edit/Inbox/Big", nil, "", c); rec.Code != 303 || rec.Header().Get("Location") != "/n/Inbox/Big" {
		t.Errorf("the big note's editor: %d %q", rec.Code, rec.Header().Get("Location"))
	}
}

// TestTickIDClash: a note's own id="tick" can't come before the tick form, or its boxes would tick nothing.
func TestTickIDClash(t *testing.T) {
	l, c := notesWeb(t, "Inbox/List.md", "# Tick\n\n- [ ] one\n", "Inbox/Raw.md", "<div id=\"tick\">x</div>\n\n- [ ] one\n")
	for _, p := range []string{"/n/Inbox/List", "/n/Inbox/Raw"} {
		body := l.do("GET", p, nil, "", c).Body.String()
		first, form := strings.Index(body, `id="tick"`), strings.Index(body, `<form id="tick"`)
		if form < 0 || first < form {
			t.Errorf("%s: the tick form isn't the first id=\"tick\" (%d, %d)", p, first, form)
		}
	}
}

// TestTickBackLocal: a tick's way back stays on this site, also when a decoded path would start with //.
func TestTickBackLocal(t *testing.T) {
	l, c := notesWeb(t, testNotes...)
	for _, back := range []string{"/%2Fevil.example/ ", "//evil.example/", "/\\evil.example", "https://evil.example/"} {
		rec := l.do("POST", "/tick", url.Values{"note": {"Work/Plan"}, "task": {"0"}, "ver": {"old"}, "back": {back}}, "", c)
		loc := rec.Header().Get("Location")
		if !strings.HasPrefix(loc, "/") || strings.HasPrefix(loc, "//") || strings.HasPrefix(loc, "/\\") {
			t.Errorf("back %q went to %q", back, loc)
		}
	}
}

// TestFileTypes: only known types show in the browser, with their own type; the rest download as bytes.
func TestFileTypes(t *testing.T) {
	l, c := notesWeb(t, "Work/attachments/x.js", "alert(1)", "Work/attachments/x.txt", "text",
		"Work/attachments/x.heic", "heic", "Work/attachments/x.HTML", "<script>")
	for p, want := range map[string][2]string{
		"x.js":   {"application/octet-stream", "attachment"},
		"x.HTML": {"application/octet-stream", "attachment"},
		"x.txt":  {"text/plain; charset=utf-8", ""},
		"x.heic": {"image/heic", ""},
	} {
		rec := l.do("GET", "/file/Work/attachments/"+p, nil, "", c)
		h := rec.Header()
		if rec.Code != 200 || h.Get("Content-Type") != want[0] || h.Get("Content-Disposition") != want[1] {
			t.Errorf("%s: %d %q %q", p, rec.Code, h.Get("Content-Type"), h.Get("Content-Disposition"))
		}
		if csp := h.Get("Content-Security-Policy"); !strings.Contains(csp, "frame-ancestors 'none'") || !strings.Contains(csp, "sandbox") {
			t.Errorf("%s: the policy is %q", p, csp)
		}
	}
}

// TestDidMessages: a page after a change says what happened, in its own words; an unknown did says nothing.
func TestDidMessages(t *testing.T) {
	l, c := notesWeb(t, testNotes...)
	for addr, want := range map[string]string{"/edit/Inbox/Idea?did=colored": "Color changed.",
		"/trash?did=purged": "Deleted for good.", "/n/Inbox/Idea?did=conflict": "This note changed since its page was opened",
		"/f/Work?did=trashed": "Moved to the Trash."} {
		if body := l.do("GET", addr, nil, "", c).Body.String(); !strings.Contains(body, want) {
			t.Errorf("%s doesn't say %q", addr, want)
		}
	}
	body := l.do("GET", "/n/Inbox/Idea?did=Hacked", nil, "", c).Body.String()
	body = strings.NewReplacer("did=Hacked", "", "did%3DHacked", "").Replace(body) // the page's own address, in its links
	if strings.Contains(body, "Hacked") {
		t.Error("an address put its words on the page")
	}
}

// TestEditPage: the editor has a place for a save's problem, and Done saves the form.
func TestEditPage(t *testing.T) {
	l, c := notesWeb(t, testNotes...)
	body := l.do("GET", "/edit/Inbox/Idea", nil, "", c).Body.String()
	for _, want := range []string{`id="problem" role="alert" hidden`, `id="done" form="editor"`, `data-back="/n/Inbox/Idea"`} {
		if !strings.Contains(body, want) {
			t.Errorf("the editor lacks %s", want)
		}
	}
}

// TestFormSaveUnchanged: the form's Save with the text as it was goes to the note and leaves the file alone.
func TestFormSaveUnchanged(t *testing.T) {
	l, c := notesWeb(t, testNotes...)
	file := filepath.Join(l.w.v.dir, "Work", "Plan.md")
	old := time.Now().Add(-time.Hour).Truncate(time.Second)
	os.Chtimes(file, old, old)
	l.w.v.scan()
	text, ver, _ := l.w.v.text("Work/Plan.md")
	rec := l.do("POST", "/edit/Work/Plan", url.Values{"text": {strings.ReplaceAll(text, "\n", "\r\n")}, "ver": {ver}}, "", c)
	if rec.Code != 303 || rec.Header().Get("Location") != "/n/Work/Plan" {
		t.Errorf("save: %d %q", rec.Code, rec.Header().Get("Location"))
	}
	if info, err := os.Stat(file); err != nil || !info.ModTime().Equal(old) {
		t.Error("an unchanged save wrote the file")
	}
}

// TestTodoPagination: Todo shows pageSize tasks a page, with its pager; a page past the last, however large, goes to
// the first.
func TestTodoPagination(t *testing.T) {
	var note strings.Builder
	for i := range pageSize + 1 {
		fmt.Fprintf(&note, "- [ ] Task %03d\n", i)
	}
	l, c := notesWeb(t, "Work/Tasks.md", note.String())
	for _, tc := range []struct {
		path, want, absent string
		count              int
	}{
		{"/todo", `href="/todo?page=2"`, "Task 060", pageSize},
		{"/todo?page=2", `name="back" value="/todo?page=2"`, "Task 059", 1},
	} {
		rec := l.do("GET", tc.path, nil, "", c)
		if body := rec.Body.String(); rec.Code != http.StatusOK ||
			strings.Count(body, `name="task"`) != tc.count ||
			!strings.Contains(body, tc.want) || strings.Contains(body, tc.absent) {
			t.Errorf("%s: got status %d and %d task buttons", tc.path, rec.Code, strings.Count(body, `name="task"`))
		}
	}
	if rec := l.do("GET", "/todo?page=9223372036854775807", nil, "", c); rec.Code != http.StatusFound || rec.Header().Get("Location") != "/todo" {
		t.Errorf("out-of-range Todo page: %d %q", rec.Code, rec.Header().Get("Location"))
	}
}

// TestEditorAttachmentURL: a note with # or % in its name gets its drops at its own address.
func TestEditorAttachmentURL(t *testing.T) {
	l, c := notesWeb(t, "Work/Plan #2%.md", "Plan")
	rec := l.do("GET", "/edit/Work/Plan%20%232%25", nil, "", c)
	if !strings.Contains(rec.Body.String(), `data-attach="/attach/Work/Plan%20%232%25"`) {
		t.Fatalf("the edit page did not preserve the note's path in its upload URL: %d", rec.Code)
	}
}
