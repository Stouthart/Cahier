package main

import (
	"bytes"
	"html"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/yuin/goldmark/text"
)

var tags = regexp.MustCompile(`<[^>]*>`)

// shown is the text a note's page shows.
func shown(md string) string {
	page := string(render([]byte(md), "", func(string) bool { return true }))
	return strings.TrimSpace(html.UnescapeString(tags.ReplaceAllString(page, "")))
}

// TestPlainText checks that a text shared to Cahier shows as it came, whatever marks it has, and makes no tag, list,
// checkbox or HTML; and that an ordinary one gets no backslash.
func TestPlainText(t *testing.T) {
	check := func(s string) {
		t.Helper()
		s = oneLine(s)
		words := plainText(s, addressesIn(s))
		for _, md := range []string{words + "\n", "> " + words + "\n", "[" + plainText(s, nil) + "](https://example.com/)\n"} {
			if got := shown(md); got != s {
				t.Errorf("%q, as %q, shows %q", s, md, got)
			}
			var n note
			describe(&n, []byte(md), func(string) bool { return true })
			if len(n.Tags)+len(n.Tasks) > 0 || n.Image != "" {
				t.Errorf("%q makes tags %q, checkboxes %v, image %q", s, n.Tags, n.Tasks, n.Image)
			}
		}
	}
	for _, s := range []string{"# 1 tip", "## x", "- a", "+ a", "1. a", "12) a", "---", "- - -", "-- -", "- --", "***", "___", "> a", "a & b", "&amp; &lt;b&gt; &#35;tag",
		`C:\dir\&amp;`, "#ai and (#go)", "[ ] todo", "- [x] done", "![x](y.png)", "[a](b)", "[^1]", "<script>alert(1)</script>", "<b>",
		"`code`", "**b** *i* _u_ __b__ ~~s~~ ~s~", "snake_case_name", "a_ b _c", "2 * 3 * 4", "]( https://evil.example", `ends in \`, "a | b", "\x00a\u0085b\xff"} {
		check(s)
	}
	parts := []string{"#", "a", "1", ".", ")", "-", "+", " ", " ", "*", "_", "~", "`", "[", "]", "(", "<", ">", "!", "&", "amp;", "#35;", `\`, "|", "=", "é", "^", ":", "\"", "https://a.nl/", " www.b.nl/", " c@d.nl"}
	for range 20000 {
		var b strings.Builder
		for range rand.IntN(12) {
			b.WriteString(parts[rand.IntN(len(parts))])
		}
		if check(b.String()); t.Failed() {
			return
		}
	}
	for _, s := range []string{"Apple's new iPhone: 5% thinner, 1.5x faster!", "-5 degrees", "C# 14 & .NET", "file_name.go", "2026-27 season"} {
		if got := plainText(s, addressesIn(s)); got != s {
			t.Errorf("%q became %q", s, got)
		}
	}
}

// TestSharedWords checks that the words shared with an article keep their web and mail addresses, as links any note
// would have, and are found and shown on its card as they read, without a tag.
func TestSharedWords(t *testing.T) {
	const words = "See #news, www.example.org, https://example.org/a_b, *this* and editor@example.org."
	md := sharedText("Article", "https://example.com/story", words, words, "")
	if strings.Count(shown(md), words) != 2 {
		t.Errorf("%q shows %q", md, shown(md))
	}
	var n note
	describe(&n, []byte(md), func(string) bool { return false })
	if !strings.Contains(n.Excerpt, words) || !strings.Contains(n.Plain, strings.ToLower(words)) || len(n.Tags) != 0 {
		t.Errorf("in the index: excerpt %q, tags %v", n.Excerpt, n.Tags)
	}
}

// TestWebLink checks that only a web address becomes a link, and leads where it did.
func TestWebLink(t *testing.T) {
	for _, s := range []string{"javascript:alert(1)", "JavaScript:alert(1)", "data:text/html,x", "file:///etc/passwd", "//example.com", "/n/Inbox/a",
		"https://", "https://:443/story", "https:example.com", "mailto:a@b.c", "x", ""} {
		if got := webLink(s); got != "" {
			t.Errorf("%q is a link: %q", s, got)
		}
	}
	href := regexp.MustCompile(`<a href="([^"]*)"`)
	for in, want := range map[string]string{
		"https://example.com/a?b=1&c=2#d":        "https://example.com/a?b=1&c=2#d",
		"https://example.com/a_(b)?q=x y":        "https://example.com/a_%28b%29?q=x%20y",
		"https://example.com/?a=1&copy;=2":       "https://example.com/?a=1&copy;=2",
		"https://example.com/) [x](https://evil": "https://example.com/%29%20%5Bx%5D%28https://evil",
		"HTTP://example.com/<b>":                 "http://example.com/%3Cb%3E",
	} {
		for _, title := range []string{"T", ""} {
			md := sharedText(title, in, "", "", "javascript:alert(1)")
			m := href.FindAllStringSubmatch(string(render([]byte(md), "", func(string) bool { return true })), -1)
			if len(m) != 1 || html.UnescapeString(m[0][1]) != want {
				t.Errorf("%q, title %q, as %q, links %q; want %q", in, title, md, m, want)
			}
		}
	}
}

// TestAddNoteSize checks that Add note takes a text as long as the editor does, and gives a longer one back as it was.
func TestAddNoteSize(t *testing.T) {
	l, c := notesWeb(t, "Work/Plan.md", "Plan\n")
	text := strings.Repeat("x\n", maxNote/2)
	form := url.Values{"folder": {"Work"}, "title": {"Clipping"}, "text": {strings.ReplaceAll(text, "\n", "\r\n")}}
	if r := l.do("POST", "/add", form, "", c); r.Code != http.StatusSeeOther || l.note("Work/Clipping.md") != text {
		t.Fatalf("valid note at the editor limit: status %d", r.Code)
	}
	form.Set("text", text+"!")
	r := l.do("POST", "/add", form, "", c)
	if r.Code != http.StatusUnprocessableEntity || !strings.Contains(r.Body.String(), text+"!") ||
		!strings.Contains(r.Body.String(), `value="Work" selected`) || !strings.Contains(r.Body.String(), `value="Clipping"`) ||
		!strings.Contains(r.Body.String(), errTooLarge.Error()) || l.w.v.get("Work/Clipping 2.md") != nil {
		t.Errorf("oversize note: status %d; expected the intact draft and no new note", r.Code)
	}
}

// TestAdd checks the page an address shares to: it asks for the sign-in and comes back filled in; opening it writes
// nothing; its Save makes the note, in its notebook, and another site's form doesn't.
func TestAdd(t *testing.T) {
	l, c := notesWeb(t, "Work/Plan.md", "Plan\n")
	files := func() (n int) {
		filepath.WalkDir(l.w.v.dir, func(p string, d os.DirEntry, err error) error {
			if err == nil && !d.IsDir() {
				n++
			}
			return nil
		})
		return n
	}
	had := files()
	at := "/add?" + url.Values{"title": {`Tom & "Jerry": <b>#1</b>`}, "url": {"https://example.com/a?b=1&c=2"}, "source": {"The #News"},
		"summary": {"</textarea><script>alert(1)</script>"}, "folder": {"Work"}, "image": {"https://img.example.com/a (1).jpg?w=768&h=2"}}.Encode()

	rec := l.do("GET", at, nil, "")
	if to := rec.Header().Get("Location"); rec.Code != http.StatusSeeOther || to != "/login?next="+url.QueryEscape(at) {
		t.Errorf("signed out: %d to %q", rec.Code, to)
	}
	rec = l.do("GET", at, nil, "", c)
	body := rec.Body.String()
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Security-Policy") != csp || strings.Contains(body, "<script") {
		t.Errorf("the page: %d, %q", rec.Code, rec.Header().Get("Content-Security-Policy"))
	}
	if !strings.Contains(body, `<option value="Work" selected>`) {
		t.Error("Work isn't chosen")
	}
	_, text, _ := strings.Cut(body, "<textarea name=\"text\" spellcheck=\"true\">\n")
	text, _, _ = strings.Cut(text, "</textarea>")
	text = html.UnescapeString(text)
	want := `[Tom & "Jerry": \<b>#1\</b>](https://example.com/a?b=1&c=2) · The \#News` +
		"\n\n![](https://img.example.com/a%20%281%29.jpg?w=768&h=2)\n\n> \\</textarea>\\<script>alert(1)\\</script>\n"
	if text != want {
		t.Errorf("the text is\n%q, want\n%q", text, want)
	}
	if !strings.Contains(l.do("GET", "/add?folder=../x", nil, "", c).Body.String(), `<option value="Inbox" selected>`) {
		t.Error("without a notebook of Cahier's, the Inbox isn't chosen")
	}
	if !strings.Contains(html.UnescapeString(body), `name="title" value="Tom & 'Jerry' - -b-1--b-"`) {
		t.Error("the title isn't filled in as a file name can have it")
	}
	body = l.do("GET", "/add?title="+url.QueryEscape(`Review: is the "C# 14" any good?`), nil, "", c).Body.String()
	if !strings.Contains(html.UnescapeString(body), `value="Review - is the 'C 14' any good"`) {
		t.Error("a headline's signs became dashes")
	}
	if n := files(); n != had {
		t.Errorf("opening the page made %d files", n-had)
	}

	form := url.Values{"title": {"Tom: Jerry"}, "folder": {"Work"}, "text": {"My remark\r\n\r\n" + text}}
	rec = l.do("POST", "/add", form, "", c)
	if to := rec.Header().Get("Location"); rec.Code != http.StatusSeeOther || to != "/n/Work/Tom-%20Jerry?did=added" {
		t.Errorf("Save: %d to %q", rec.Code, to)
	}
	if b, err := os.ReadFile(filepath.Join(l.w.v.dir, "Work", "Tom- Jerry.md")); err != nil || string(b) != "My remark\n\n"+text {
		t.Errorf("the note: %q, %v", b, err)
	}
	r := httptest.NewRequest("POST", "/add", strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Sec-Fetch-Site", "cross-site")
	r.AddCookie(c)
	cross := httptest.NewRecorder()
	had = files()
	l.h.ServeHTTP(cross, r)
	if cross.Code != http.StatusForbidden || files() != had {
		t.Errorf("another site's form: %d, %d new files", cross.Code, files()-had)
	}
	if n := l.w.v.get("Work/Tom- Jerry.md"); n == nil || n.Image != "https://img.example.com/a%20%281%29.jpg?w=768&h=2" {
		t.Errorf("the note's picture: %+v", n)
	}
	l.do("POST", "/add", url.Values{"title": {"Top"}, "folder": {""}}, "", c)
	if l.w.v.get("Top.md") == nil {
		t.Error("No notebook: the note isn't at the top")
	}
	l.do("POST", "/add", url.Values{"title": {"Gone"}, "folder": {"Gone"}}, "", c)
	if l.w.v.get("Inbox/Gone.md") == nil {
		t.Error("a notebook removed meanwhile: the note isn't in the Inbox")
	}
}

var hrefs = regexp.MustCompile(`<a href="([^"]*)"`)

// linksOf are the addresses a page's links lead to.
func linksOf(page string) (to []string) {
	for _, m := range hrefs.FindAllStringSubmatch(page, -1) {
		to = append(to, html.UnescapeString(m[1]))
	}
	return to
}

// TestSharedLinks checks that the addresses in the words shared with an article, in the source and the summary, are
// links that lead where they do in a note of their own, whatever signs are in them or around them; that nothing else
// is a link; and that the words read as they came.
func TestSharedLinks(t *testing.T) {
	page := func(md string) string { return string(render([]byte(md), "", func(string) bool { return false })) }
	check := func(words string, want ...string) {
		t.Helper()
		md := sharedText("T", "https://example.com/", words, words, "")
		if got := linksOf(page(md)); !slices.Equal(got, slices.Concat([]string{"https://example.com/"}, want, want)) {
			t.Errorf("%q, as %q, links %q; want %q twice", words, md, got, want)
		}
		if shown(md) != "T · "+words+"\n\n"+words {
			t.Errorf("%q, as %q, shows %q", words, md, shown(md))
		}
	}
	for address, want := range map[string]string{
		"https://example.org/~alice":             "https://example.org/~alice",
		"https://example.org/_draft":             "https://example.org/_draft",
		"https://example.org/a_(b)?q=[1]&c=x#~d": "https://example.org/a_(b)?q=%5B1%5D&c=x#~d",
		"https://example.org/a>b&copy;c":         "https://example.org/a%3Eb&copy;c",
		"www.example.org/~alice/_x":              "http://www.example.org/~alice/_x",
		"www.example.org/a>b_(c)&copy;c":         "http://www.example.org/a%3Eb_(c)&copy;c",
		"first_*last*@example.org":               "mailto:first_*last*@example.org",
	} {
		if got := linksOf(page(address + "\n")); !slices.Equal(got, []string{want}) {
			t.Errorf("%q in a note links %q, want %q", address, got, want)
		}
		for _, around := range []string{"|", "See | now", "*See* (|) _now_", "~ |. ~", `\ (|) \`, "See *|* today", "**|**", "~~|~~", "(*|*)",
			"_|, *_*", "*|*a", "*|*|*", "<|> or *<|>*"} {
			if strings.Contains(around, "<") && (strings.HasPrefix(address, "www.") || strings.Contains(address, ">")) {
				continue // no address between < and >
			}
			n := strings.Count(around, "|")
			check(strings.ReplaceAll(around, "|", address), slices.Repeat([]string{want}, n)...)
		}
	}

	// Between < and > an address is a link as in any note, where the signs around it don't show.
	for words, want := range map[string][]string{
		"Contact <d@e.org> or visit <https://example.org/~alice>.": {"mailto:d@e.org", "https://example.org/~alice"},
		"<HTTP://example.org/_a?b&copy;c><mailto:d@e.org>":         {"http://example.org/_a?b&copy;c", "mailto:d@e.org"},
		"<javascript:alert(1)> <ftp://f.org> <www.c.org> <d@e.org": nil,
		"<https://a.org/>www.c.org/_b <www.c.org/d@e.org>":         {"https://a.org/", "http://www.c.org/_b", "mailto:www.c.org/d@e.org"},
	} {
		if got := linksOf(page(words + "\n")); !slices.Equal(got, want) {
			t.Errorf("%q in a note links %q, want %q", words, got, want)
		}
		check(words, want...)
	}
	if got := sharedText("", "", "", "<javascript:alert(1)>", ""); got != "> \\<javascript:alert(1)>\n" { // for any other editor too
		t.Errorf("a script's address is written as %q", got)
	}

	// Any words without other marks: the links are those of a note with the same words.
	plain := []string{"<", "<", ">", ">", "(", ")", "é", "1", "/", "=", ".", ",", ":", ";", " ", " ", "https://a.org/", "HTTP://b.org/é?x", "www.c.org/",
		"d@e.org", "mailto:"}
	for range 20000 {
		var b strings.Builder
		for range 1 + rand.IntN(14) {
			b.WriteString(plain[rand.IntN(len(plain))])
		}
		if words := oneLine(b.String()); words != "" {
			if check(words, linksOf(page("é "+words+"\n"))...); t.Failed() {
				return
			}
		}
	}

	// Any words: the links are those the pages' own parsers of addresses find in them.
	parts := []string{"~", "_", "*", "[", "]", "`", "&", "&amp;", "#", "<", ">", "(", ")", "a", "B", "1", "/", "?", "=", ".", ",", "-", "!", ";",
		"é", `\`, " ", " ", "<https://a.org/~b>", "<d@e.org>", "https://a.org/", "http://a_b.org/", "www.c.org/", "d@e.org", "ftp://f.org"}
	for range 20000 {
		var b strings.Builder
		for range 1 + rand.IntN(14) {
			b.WriteString(parts[rand.IntN(len(parts))])
		}
		words := oneLine(b.String())
		if words == "" {
			continue
		}
		src := []byte(strings.ReplaceAll(words, `\`, "\x01"))
		var out bytes.Buffer
		if err := md.Renderer().Render(&out, src, linkOnly.Parse(text.NewReader(src))); err != nil {
			t.Fatal(err)
		}
		if check(words, linksOf(policy.Sanitize(out.String()))...); t.Failed() {
			return
		}
	}
}
