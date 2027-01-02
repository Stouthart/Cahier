package main

import (
	"bytes"
	"math/rand"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	xhtml "golang.org/x/net/html"
)

// TestRenderSanitizes: raw HTML in a note keeps its marks but loses scripts, handlers and javascript: addresses.
func TestRenderSanitizes(t *testing.T) {
	got := string(render([]byte(`Text <mark>kept</mark> <script>alert(1)</script> <img src="x" onerror="alert(2)">
<a href="javascript:alert(3)">j</a> <iframe src="https://example.com"></iframe> <style>body{display:none}</style>
<form action="/remove"><button>x</button></form>

[web](https://example.com)
`), "", none))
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
`), "Work/Projects", none))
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
	if got := string(render([]byte("[x](../../../etc/passwd) ![y](../../secret.png) [z](../../Out.md)\n"), "Work", none)); got != "<p>x <img alt=\"y\"> z</p>\n" {
		t.Errorf("links out: %s", got)
	}
}

// TestRenderListStart: a numbered list keeps its first number through the cleaning, 0 too; one from 1 has none, and
// a start that isn't a number of up to 9 digits goes.
func TestRenderListStart(t *testing.T) {
	for in, want := range map[string]string{"0. zero\n1. one\n": `<ol start="0">`, "3. three\n": `<ol start="3">`, "1. one\n": "<ol>",
		`<ol start="-1"><li>x</li></ol>`: "<ol>", `<ol start="1e3"><li>x</li></ol>`: "<ol>"} {
		if got := string(render([]byte(in), "", none)); !strings.Contains(got, want) {
			t.Errorf("%q: no %s in\n%s", in, want, got)
		}
	}
}

// TestRenderTicks: each checkbox is a button of the tick form, numbered as tick counts them.
func TestRenderTicks(t *testing.T) {
	got := string(render([]byte("- [ ] a\n- [x] b\n  - [ ] c\n\n1. [ ] d\n\n```\n- [ ] not a box\n```\n"), "", none))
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
	describe(n, []byte("---\ntags: [front]\ncolor: blue\n---\n# Plan\n\nUse `os.Root` for #files and #Go-lang.\n\n![s](attachments/s.png)\n\n```\n#not-a-tag\n```\n\n- [ ] first\n- [x] second #done\n"), none)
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
	describe(m, []byte("# Roof renovation\n\nQuotes\n"), none)
	if !strings.HasPrefix(m.Excerpt, "Roof renovation") {
		t.Errorf("another heading's excerpt: %q", m.Excerpt)
	}
	if e := excerpt(strings.Repeat("word ", 100), 30); len(e) > 34 || !strings.HasSuffix(e, "…") {
		t.Errorf("a long excerpt: %q", e)
	}
}

// none is a vault with nothing in it.
func none(string) bool { return false }

// TestRebase writes a moved note's relative links from its new folder.
func TestRebase(t *testing.T) {
	exists := func(p string) bool { return p == "Work/Budget.md" || p == "Work/a/x.png" }
	got := rebase("[b](Budget.md) ![x](a/x.png) [n](Nope.md) [w](https://e.com/Budget.md) [b2](<Budget.md>)", "Work/Plan.md", "Home/Sub/Plan.md", exists)
	if want := "[b](../../Work/Budget.md) ![x](../../Work/a/x.png) [n](Nope.md) [w](https://e.com/Budget.md) [b2](<../../Work/Budget.md>)"; got != want {
		t.Errorf("rebased:\n%s\nwant:\n%s", got, want)
	}
}

// TestRebaseForms: a moved note's links of every form lead where they did; what only looks like one stays as it is.
func TestRebaseForms(t *testing.T) {
	there := []string{"Work/Budget.md", "Work/a (b).pdf", "Work/a(b.pdf", "Work/a.png", "Work/d e.md", "Work/Plan (rev(2)).pdf", "Work/e & f.pdf", "Work/Why?.md"}
	for in, want := range map[string]string{
		"[b](Budget.md#top \"t\")":           "[b](../Work/Budget.md#top \"t\")",
		"[`b`](<d e.md>)":                    "[`b`](<../Work/d%20e.md>)",
		"[![x](a.png)](Budget.md)":           "[![x](../Work/a.png)](../Work/Budget.md)",
		"[x](a%20(b).pdf)":                   "[x](../Work/a%20%28b%29.pdf)",
		`[x](a\(b.pdf)`:                      "[x](../Work/a%28b.pdf)",
		"See [b].\n\n[b]: Budget.md\n":       "See [b].\n\n[b]: ../Work/Budget.md\n",
		"> [b]: <d e.md> 't'\n\nx":           "> [b]: <../Work/d%20e.md> 't'\n\nx",
		"[x]: [b](Budget.md) y":              "[x]: [b](../Work/Budget.md) y",
		"x[^1]\n\n[^1]: [b](Budget.md)\n":    "x[^1]\n\n[^1]: [b](../Work/Budget.md)\n",
		"<img src=\"a.png\"> [b](Budget.md)": "<img src=\"../Work/a.png\"> [b](../Work/Budget.md)",
		"[p](Plan%20(rev(2)).pdf)":           "[p](../Work/Plan%20%28rev%282%29%29.pdf)",
		"[e](e%20&amp;%20f.pdf)":             "[e](../Work/e%20%26%20f.pdf)",
		"> [b](\n> Budget.md)":               "> [b](\n> ../Work/Budget.md)",
		"<img alt='x' src='a.png'>":          "<img alt='x' src='../Work/a.png'>",
		"<IMG SRC = a.png >":                 "<IMG SRC = ../Work/a.png >",
		"<a href=\"Budget.md#top\">b</a>":    "<a href=\"../Work/Budget.md#top\">b</a>",
		"the src=' <img src='a.png'>":        "the src=' <img src='../Work/a.png'>",
		"x <textarea>[b](Budget.md)":         "x <textarea>[b](../Work/Budget.md)",
		// A query, which isn't part of the name, but for a name with a ? in Markdown
		`<img src="a.png?v=2">`:                      "<img src=\"../Work/a.png?v=2\">",
		"<p>\n<img src=a.png?v=2&amp;w=3>\n</p>":     "<p>\n<img src=../Work/a.png?v=2&amp;w=3>\n</p>",
		`<a href="e & f.pdf?version=2#page=3">f</a>`: `<a href="../Work/e%20%26%20f.pdf?version=2#page=3">f</a>`,
		"[x](a.png?v=2&w=3#top)":                     "[x](../Work/a.png?v=2&amp;w=3#top)",
		"[w](Why?.md#a)":                             "[w](../Work/Why%3F.md#a)",
		`<img src="sub\..\a.png">`:                   `<img src="../Work/a.png">`,
		// The note itself, under its new name
		"[g](Guide.md#overview)":                          "[g](Handbook.md#overview)",
		"[g](../Work/Guide.md) <a href='./Guide.md?x#y'>": "[g](Handbook.md) <a href='Handbook.md?x#y'>",
		"[g]: Guide.md\n":                                 "[g]: Handbook.md\n",
		"[x](?v=2) [y](#top) <a href='?v=2'>":             "",
		"`[g](Guide.md)` [o](Guide.md.pdf)":               "",
		// Not links, or not to anything there
		"<!-- <img src=\"a.png\"> -->\n\nx":                           "",
		"x <!-- <img src='a.png'> --> y":                              "",
		"<div>\n<!--\n<img src=\"a.png\">\n-->\n</div>":               "",
		"<p title='<img src=a.png>'>x</p>\n":                          "",
		"[x](https://x.example \"[b](Budget.md) <img src='a.png'>\")": "",
		"<pre><code>\n[b](Budget.md)\n</code></pre>\n":                "",
		`\[b](Budget.md)`:                  "",
		"`<img src=\"a.png\">`":            "",
		"`[b](Budget.md)`":                 "",
		"x\n[b]: Budget.md\n":              "",
		"[b](Gone.md)":                     "",
		"[b](../../x.md)":                  "",
		"[b](https://x.example/Budget.md)": "",
	} {
		if want == "" {
			want = in
		}
		if got := rebase(in, "Work/Guide.md", "Home/Handbook.md", func(p string) bool { return slices.Contains(there, p) }); got != want {
			t.Errorf("%q\n got %q\nwant %q", in, got, want)
		}
	}
}

// TestRenameKeepsLinks: a note renamed where it is leads to itself under its new name; its other links stay as written.
func TestRenameKeepsLinks(t *testing.T) {
	const other = "[b](<Budget.md>) ![x](a.png?v=2)"
	v := newTestVault(t, "Work/Guide.md", "[top](Guide.md#overview) "+other, "Work/Budget.md", "x", "Work/a.png", "x")
	for _, c := range []struct{ dir, title, want string }{
		{"Work", "Handbook", "[top](Handbook.md#overview) " + other},
		{"Home", "Manual", "[top](Manual.md#overview) [b](<../Work/Budget.md>) ![x](../Work/a.png?v=2)"},
		{"Work", "Manual", "[top](Manual.md#overview) [b](<Budget.md>) ![x](a.png?v=2)"},
	} {
		from := v.all()
		i := slices.IndexFunc(from, func(n *note) bool { return n.Title != "Budget" })
		to, err := v.relocate(from[i].Path, c.dir, c.title)
		if err != nil {
			t.Fatal(err)
		}
		if got := mustRead(t, v, to); got != c.want {
			t.Errorf("%s: %q, want %q", to, got, c.want)
		}
	}
}

// TestRebaseKeepsPage: notes put together at random from Markdown's marks and HTML give the same page after a move:
// every link and picture leads where it did, and the text, the code and the comments are as they were.
func TestRebaseKeepsPage(t *testing.T) {
	parts := []string{"`", "``", "```\n", "\n", "\n\n", "    ", "\t", "> ", "- ", "1. ", "[a](b.md)", "![i](c%20d.png)",
		"[p](a%20(b).pdf)", `[p](a%20\(b\).pdf)`, "[r](P%20(r(2)).pdf)", "[e](e%20&amp;%20f.pdf)", "| x | y |\n|-|-|\n", `\|`, "|",
		"[^1]", "[^1]: ", "é", "\r\n", "---\n", `<img src="q.png">`, "<img alt='' src='q.png'>", "<IMG SRC=q.png>", `<a href="b.md">`,
		"<a href='b.md#x'>", "</a>", "[`k`](b.md)", "[a]: b.md\n", "\n[a]: <b.md>\n", "[a]", "[t][a]", "~~~\n", "<div>\n", "</div>\n",
		"<pre><code>\n", "*", "_", "x ", `\`, `\[`, "!", "[", "]", "(", ")", "<", ">", "<!--", "<!-- ", "-->", "  \n",
		"https://a.b/c.md", "](b.md)", "](", "](\n", "]: ", " src=", "'", `"`, "&amp;",
		"[g](Guide.md#o)", "<a href='Guide.md?x'>", `<img src="q.png?v=2">`, "<img src=q.png?a=1&amp;b=2#c>", "[q](c%20d.png?v=2)", "[w](Why?.md)", "[a]: Guide.md\n", "?v=2",
		"[o](q.png?r=x/../b.md)", "?r=b.md", "[z](100%%20z.png)", "<a href='b?back=/x'>"}
	// The same names in each notebook, so a link that leads to another's shows.
	var files []string
	for _, dir := range []string{"Work", "Home/Sub", "R&D = (new)"} {
		for _, f := range []string{"b.md", "c d.png", "a (b).pdf", "P (r(2)).pdf", "e & f.pdf", "q.png", "Why?.md", "100% z.png"} {
			files = append(files, dir+"/"+f, "IS:"+dir+"/"+f+";")
		}
	}
	// Not compared: a heading's id, made from its text, the source of HTML in it too; and a title, as goldmark keeps
	// one of a reference that isn't a title, and shows it as text too, with its links (TestRebaseForms has titles).
	skip := regexp.MustCompile(` (id|title)="[^"]*"`)
	// page is what the page of the note at p holds, piece by piece, each address as what it opens.
	page := func(s, p string, exists func(string) bool, open func(string) string) []string {
		var b bytes.Buffer
		if err := md.Renderer().Render(&b, []byte(s), parse([]byte(s), dirOf(p), exists)); err != nil {
			t.Error(err)
		}
		var out []string
		for z := xhtml.NewTokenizer(strings.NewReader(skip.ReplaceAllString(b.String(), ""))); z.Next() != xhtml.ErrorToken; {
			tok := z.Token()
			// An open comment takes in what follows, a link to the note itself too.
			piece := strconv.Itoa(int(tok.Type)) + " " + strings.NewReplacer(noteAddr(p), "itself", "/file/"+escapePath(p), "itself").Replace(tok.Data)
			for _, a := range tok.Attr {
				if a.Key == "href" || a.Key == "src" {
					a.Val = open(a.Val)
				}
				piece += "|" + a.Key + "=" + a.Val
			}
			out = append(out, piece)
		}
		return out
	}
	const from = "Work/Guide.md"
	var moves sync.WaitGroup // side by side, each with a Cahier for the note where it was and one where it is
	for _, to := range []string{"Home/Sub/Guide.md", "R&D = (new)/The & guide (2).md", "Work/Handbook.md"} {
		before, c := notesWeb(t, append([]string{from, "IS:itself;"}, files...)...)
		opened := opener(before, c, from)
		after, c := notesWeb(t, append([]string{to, "IS:itself;"}, files...)...)
		opens := opener(after, c, to)
		moves.Go(func() {
			r := rand.New(rand.NewSource(1))
			for range 3000 {
				s := "x\n\n"
				for range 1 + r.Intn(22) {
					s += parts[r.Intn(len(parts))]
				}
				moved := rebase(s, from, to, before.w.v.exists)
				if was, is := page(s, from, before.w.v.exists, opened), page(moved, to, after.w.v.exists, opens); !slices.Equal(was, is) {
					t.Errorf("%q moved is\n%q\nits page was\n%s\nand is\n%s", s, moved, strings.Join(was, "\n"), strings.Join(is, "\n"))
					return
				}
			}
		})
	}
	moves.Wait()
}

// TestIndexAsShown checks that a card, search and Todo have a note's words as its page shows them: bare addresses in,
// the backslashes before signs out, but not those in code; and that neither makes a tag.
func TestIndexAsShown(t *testing.T) {
	var n note
	describe(&n, []byte("- [ ] mail a@b.nl \\#ai, www.nos.nl\n\nSee https://nos.nl/x#top or a@b.nl#no or <https://b.nl>: \\*C\\#\\* C:\\dir `a\\*b`\n"),
		func(string) bool { return false })
	if want := "mail a@b.nl #ai, www.nos.nl"; len(n.Tasks) != 1 || n.Tasks[0].Text != want {
		t.Errorf("Todo has %+v, want %q", n.Tasks, want)
	}
	want := "mail a@b.nl #ai, www.nos.nl See https://nos.nl/x#top or a@b.nl#no or https://b.nl: *C#* C:\\dir a\\*b"
	if n.Excerpt != want {
		t.Errorf("the card has\n%q, want\n%q", n.Excerpt, want)
	}
	if !strings.Contains(n.Plain, "https://nos.nl/x#top") || !strings.Contains(n.Plain, "*c#*") || len(n.Tags) != 0 {
		t.Errorf("search has %q, tags %q", n.Plain, n.Tags)
	}
	n = note{}
	describe(&n, []byte("#work<https://example.org> #<https://example.org> <https://example.org>#no a@b.nl#no #ok\n"), func(string) bool { return false })
	if want := []string{"ok", "work"}; !slices.Equal(n.Tags, want) {
		t.Errorf("beside addresses: tags %q, want %q", n.Tags, want)
	}
}
