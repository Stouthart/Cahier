package main

import (
	"slices"
	"strings"
	"testing"
)

// TestRenderSanitizes: raw HTML in a note keeps its marks but loses scripts, handlers and javascript: addresses.
func TestRenderSanitizes(t *testing.T) {
	got := string(render([]byte(`Text <mark>kept</mark> <script>alert(1)</script> <img src="x" onerror="alert(2)">
<a href="javascript:alert(3)">j</a> <iframe src="https://example.com"></iframe> <style>body{display:none}</style>
<form action="/remove"><button>x</button></form>

[web](https://example.com)
`), ""))
	for _, bad := range []string{"<script", "onerror", "javascript:", "<iframe", "<style", "<form", "alert"} {
		if strings.Contains(got, bad) {
			t.Errorf("rendered %q:\n%s", bad, got)
		}
	}
	for _, want := range []string{"<mark>kept</mark>", `href="https://example.com"`, `target="_blank"`, `rel="nofollow noopener"`} {
		if !strings.Contains(got, want) {
			t.Errorf("no %s in\n%s", want, got)
		}
	}
}

// TestRenderLinks: a note's relative pictures and files are served from its folder under /file/, its links to
// notes lead to /n/, and what's outside the vault stays as written.
func TestRenderLinks(t *testing.T) {
	got := string(render([]byte(`![a](attachments/s%20k.png) [b](../Budget%202027.md) [c](Other.md#part) [d](attachments/x.pdf) [e](/n/Abs) [f](#top) ![g](https://example.com/p.png)
`), "Work/Projects"))
	for _, want := range []string{
		`src="/file/Work/Projects/attachments/s%20k.png"`,
		`href="/n/Work/Budget%202027"`,
		`href="/n/Work/Projects/Other#part"`,
		`href="/file/Work/Projects/attachments/x.pdf"`,
		`href="/n/Abs"`,
		`href="#top"`,
		`src="https://example.com/p.png"`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("no %s in\n%s", want, got)
		}
	}
	// A link out of the vault leads nowhere of the vault's.
	if got := string(render([]byte("[x](../../../etc/passwd) ![y](../../secret.png) [z](../../Out.md)\n"), "Work")); got != "<p>x <img alt=\"y\"> z</p>\n" {
		t.Errorf("links out: %s", got)
	}
}

// TestRenderListStart: a numbered list keeps its first number through the cleaning, 0 too; one from 1 has none, and
// a start that isn't a number of up to 9 digits goes.
func TestRenderListStart(t *testing.T) {
	for in, want := range map[string]string{"0. zero\n1. one\n": `<ol start="0">`, "3. three\n": `<ol start="3">`, "1. one\n": "<ol>",
		`<ol start="-1"><li>x</li></ol>`: "<ol>", `<ol start="1e3"><li>x</li></ol>`: "<ol>"} {
		if got := string(render([]byte(in), "")); !strings.Contains(got, want) {
			t.Errorf("%q: no %s in\n%s", in, want, got)
		}
	}
}

// TestRenderTicks: each checkbox is a button of the tick form, numbered as tick counts them.
func TestRenderTicks(t *testing.T) {
	got := string(render([]byte("- [ ] a\n- [x] b\n  - [ ] c\n\n1. [ ] d\n\n```\n- [ ] not a box\n```\n"), ""))
	for i, want := range []string{`value="0" aria-pressed="false"`, `value="1" aria-pressed="true"`, `value="2" aria-pressed="false"`, `value="3" aria-pressed="false"`} {
		if !strings.Contains(got, want) {
			t.Errorf("box %d: no %s in\n%s", i, want, got)
		}
	}
	if strings.Count(got, `form="tick"`) != 4 {
		t.Errorf("%d boxes:\n%s", strings.Count(got, `form="tick"`), got)
	}
}

// TestTick turns over the box asked for, front matter, nesting and code blocks notwithstanding.
func TestTick(t *testing.T) {
	src := "---\ntags: [a]\n---\n# T\n\n- [ ] a\n- [x] b\n  - [ ] c\n\n```\n- [ ] code\n```\n\n1. [X] d\n* [ ] e\n"
	for n, want := range map[int]string{
		0: "- [x] a\n",
		1: "- [ ] b\n",
		2: "  - [x] c\n",
		3: "1. [ ] d\n",
		4: "* [x] e\n",
	} {
		got, ok := tick(src, n)
		if !ok || !strings.Contains(got, want) {
			t.Errorf("tick %d: %v\n%s", n, ok, got)
		}
		if !strings.HasPrefix(got, "---\ntags: [a]\n---\n") || !strings.Contains(got, "- [ ] code") {
			t.Errorf("tick %d changed something else:\n%s", n, got)
		}
		if d := len(got) - len(src); d != 0 {
			t.Errorf("tick %d changed the length by %d", n, d)
		}
	}
	if _, ok := tick(src, 5); ok {
		t.Error("a sixth box was ticked")
	}
	if _, ok := tick(src, -1); ok {
		t.Error("box -1 was ticked")
	}
}

// TestFront reads and writes the front matter: pinned, color, tags; other keys and a list stay.
func TestFront(t *testing.T) {
	s := "---\ntitle: x\ntags:\n  - one\n  - Two\npinned: yes\ncolor: Teal\n---\nBody\n"
	front, body := splitFront(s)
	if body != "Body\n" {
		t.Fatalf("the body: %q", body)
	}
	f := parseFront(front)
	if !f.pinned || f.color != "teal" || !slices.Equal(f.tags, []string{"one", "two"}) {
		t.Errorf("read: %+v", f)
	}
	s = setFront(s, "pinned", "")
	s = setFront(s, "color", "red")
	if want := "---\ntitle: x\ntags:\n  - one\n  - Two\ncolor: red\n---\nBody\n"; s != want {
		t.Errorf("written:\n%s\nwant:\n%s", s, want)
	}
	if got := setFront("Body\n", "pinned", "true"); got != "---\npinned: true\n---\nBody\n" {
		t.Errorf("added: %q", got)
	}
	if got := setFront("---\npinned: true\n---\nBody\n", "pinned", ""); got != "Body\n" {
		t.Errorf("emptied: %q", got)
	}
	for _, s := range []string{"---\nno end\n", "--- \nx\n---\n", "text\n---\nx\n---\n"} {
		if front, body := splitFront(s); front != "" || body != s {
			t.Errorf("splitFront(%q) = %q, %q", s, front, body)
		}
	}
	if got := setFront("\ufeff---\ntags: [a]\n---\nBody\n", "pinned", "true"); got != "---\ntags: [a]\npinned: true\n---\nBody\n" {
		t.Errorf("after a byte-order mark: %q", got)
	}
	if f := parseFront("---\ncolor: blink\n---\n"); f.color != "" {
		t.Errorf("an unknown color: %q", f.color)
	}
}

// TestClearLegacyColour: no color takes the British spelling away too, and nothing else.
func TestClearLegacyColour(t *testing.T) {
	text := "---\ncolour: red\ntags: [work]\n---\nBody\n"
	front, body := splitFront(setFront(text, "color", ""))
	f := parseFront(front)
	if f.color != "" || len(f.tags) != 1 || f.tags[0] != "work" || body != "Body\n" {
		t.Fatalf("clearing colour changed unrelated content or kept the colour: %q, %q", front, body)
	}
}

// TestDescribe: the card's excerpt, tags, tasks and words, as the lists show them.
func TestDescribe(t *testing.T) {
	n := &note{Path: "Work/Plan.md", Dir: "Work", Title: "Plan"}
	describe(n, []byte("---\ntags: [front]\ncolor: blue\n---\n# Plan\n\nUse `os.Root` for #files and #Go-lang.\n\n![s](attachments/s.png)\n\n```\n#not-a-tag\n```\n\n- [ ] first\n- [x] second #done\n"))
	if !slices.Equal(n.Tags, []string{"done", "files", "front", "go-lang"}) {
		t.Errorf("tags: %q", n.Tags)
	}
	if !strings.HasPrefix(n.Excerpt, "Use os.Root for #files") {
		t.Errorf("excerpt: %q", n.Excerpt)
	}
	if n.Image != "/file/Work/attachments/s.png" || n.Color != "blue" {
		t.Errorf("image %q, color %q", n.Image, n.Color)
	}
	if len(n.Tasks) != 2 || n.Tasks[0].Text != "first" || n.Tasks[0].Done || !n.Tasks[1].Done || n.Tasks[1].Text != "second #done" {
		t.Errorf("tasks: %+v", n.Tasks)
	}
	if !strings.Contains(n.Plain, "#not-a-tag") || !strings.Contains(n.Plain, "os.root") {
		t.Error("search doesn't find the code")
	}
	// A heading that isn't the title is part of the excerpt.
	m := &note{Title: "Roof 2027"}
	describe(m, []byte("# Roof renovation\n\nQuotes\n"))
	if !strings.HasPrefix(m.Excerpt, "Roof renovation") {
		t.Errorf("another heading's excerpt: %q", m.Excerpt)
	}
	if e := excerpt(strings.Repeat("word ", 100), 30); len(e) > 34 || !strings.HasSuffix(e, "…") {
		t.Errorf("a long excerpt: %q", e)
	}
}

// TestRebase writes a moved note's relative links from its new folder.
func TestRebase(t *testing.T) {
	exists := func(p string) bool { return p == "Work/Budget.md" || p == "Work/a/x.png" }
	got := rebase("[b](Budget.md) ![x](a/x.png) [n](Nope.md) [w](https://e.com/Budget.md) [b2](<Budget.md>)", "Work", "Home/Sub", exists)
	if want := "[b](../../Work/Budget.md) ![x](../../Work/a/x.png) [n](Nope.md) [w](https://e.com/Budget.md) [b2](<../../Work/Budget.md>)"; got != want {
		t.Errorf("rebased:\n%s\nwant:\n%s", got, want)
	}
}
