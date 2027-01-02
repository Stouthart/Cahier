package main

import (
	"bytes"
	"crypto/rand"
	"html/template"
	"net/url"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/microcosm-cc/bluemonday"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	extast "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/renderer"
	"github.com/yuin/goldmark/renderer/html"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
	xhtml "golang.org/x/net/html"
)

// A note as a page: CommonMark with GitHub's tables, strikethrough, task lists and bare links, and footnotes, by
// goldmark; HTML in a note shows too, cleaned by bluemonday first (no script, no styles, no frames, no forms but the
// checkboxes' own). Each checkbox is a button of the page's tick form: a tap ticks it in the file, no script. Links to
// pictures and other notes are written from the note's own folder, so they work here as they do in any editor.

// mdFrom is where the note being read is, for its relative links (linkFixer).
var mdFrom = parser.NewContextKey()

// from is a note's folder, and what's there in the vault.
type from struct {
	dir    string
	exists func(string) bool
}

var md = goldmark.New(
	goldmark.WithExtensions(
		extension.NewTable(extension.WithTableCellAlignMethod(extension.TableCellAlignAttribute)),
		extension.Strikethrough, extension.Linkify, extension.TaskList, extension.Footnote,
	),
	goldmark.WithParserOptions(parser.WithAutoHeadingID(),
		parser.WithASTTransformers(util.Prioritized(linkFixer{}, 100))),
	goldmark.WithRendererOptions(html.WithUnsafe(),
		renderer.WithNodeRenderers(util.Prioritized(tickRenderer{}, 100))),
)

// parse reads a note's body (its front matter split off), in the folder dir of a vault with what exists.
func parse(body []byte, dir string, exists func(string) bool) ast.Node {
	pc := parser.NewContext()
	pc.Set(mdFrom, from{dir, exists})
	return md.Parser().Parse(text.NewReader(body), parser.WithContext(pc))
}

// render is a note's body as the page shows it, cleaned.
func render(body []byte, dir string, exists func(string) bool) template.HTML {
	var buf bytes.Buffer
	if err := md.Renderer().Render(&buf, body, parse(body, dir, exists)); err != nil {
		return template.HTML(template.HTMLEscapeString(string(body)))
	}
	return template.HTML(policy.SanitizeBytes(buf.Bytes()))
}

// linkFixer writes a link's or picture's relative address from the note's folder: a picture or file to /file/, a
// note (.md) to its page, where the folder is given (rebaseForm wants them as written); and numbers the checkboxes,
// for their buttons and tick.
type linkFixer struct{}

func (linkFixer) Transform(doc *ast.Document, _ text.Reader, pc parser.Context) {
	at, ok := pc.Get(mdFrom).(from)
	n := 0
	ast.Walk(doc, func(nd ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch x := nd.(type) {
		case *ast.Image:
			if ok {
				x.Destination = []byte(address(at.dir, string(x.Destination), at.exists))
			}
		case *ast.Link:
			if ok {
				x.Destination = []byte(address(at.dir, string(x.Destination), at.exists))
			}
		case *extast.TaskCheckBox:
			x.SetAttributeString("n", strconv.Itoa(n))
			n++
		}
		return ast.WalkContinue, nil
	})
}

// relative is whether a link's address is one in the vault: no scheme, not from the root, not this page's own (#).
func relative(dest string) bool {
	if dest == "" || strings.HasPrefix(dest, "/") || strings.HasPrefix(dest, "#") || strings.HasPrefix(dest, `\`) {
		return false
	}
	u, err := url.Parse(strings.ReplaceAll(dest, "%", "%25")) // a name may hold a % of its own: 100%.png
	return err == nil && u.Scheme == "" && u.Host == ""
}

// target is what a relative Markdown address in a note in dir leads to: the path in the vault, and the query and the
// fragment behind it; found is whether it's there. The page, a move (rebaseDest) and Claude all ask it here, so they
// agree. A query starts at a ?, but a name can have one too (Why?.md): the longest name that's there counts, and where
// none is, the one before the first ?. full is "" for an address that leads out of the vault, or names nothing.
func target(dir, dest string, exists func(string) bool) (full, rest string, found bool) {
	name, rest := cutAt(dest, "#")
	for {
		full = path.Join(dir, unescapePath(name))
		if name == "" || full == "." || full == ".." || strings.HasPrefix(full, "../") {
			full = ""
		}
		// What's behind a ? is a name only as it's written: a path in a query (?ref=x/../other.png) leads nowhere.
		_, behind := cutAt(name, "?")
		behind = unescapePath(behind)
		if full != "" && (behind == "" || path.Clean(behind) == behind) && exists(full) {
			return full, rest, true
		}
		i := strings.LastIndex(name, "?")
		if i < 0 {
			return full, rest, false
		}
		name, rest = name[:i], name[i:]+rest
	}
}

// address is what a relative link or picture from a note in dir leads to here: a note's page, or a file; any other
// address as it is. One that leads out of the vault leads nowhere.
func address(dir, dest string, exists func(string) bool) string {
	if !relative(dest) {
		return dest
	}
	full, rest, _ := target(dir, plainDest(dest), exists)
	switch {
	case full == "":
		return "#"
	case strings.EqualFold(path.Ext(full), ".md"):
		return noteAddr(full) + rest
	}
	return "/file/" + escapePath(full) + rest
}

// unescapePath is the path an address names. A % that escapes nothing is the name's own: 100%%20done.png is
// 100% done.png.
func unescapePath(p string) string {
	return escaped.ReplaceAllStringFunc(p, func(e string) string {
		b, _ := strconv.ParseUint(e[1:], 16, 8)
		return string([]byte{byte(b)})
	})
}

var escaped = regexp.MustCompile("%[0-9A-Fa-f]{2}")

// escapePath escapes each name of a path for an address, the slashes kept.
func escapePath(p string) string {
	parts := strings.Split(p, "/")
	for i, s := range parts {
		parts[i] = url.PathEscape(s)
	}
	return strings.Join(parts, "/")
}

// tickRenderer draws a checkbox as a button of the page's tick form (#tick), which sends its number: named Done,
// pressed while ticked, as Todo's.
type tickRenderer struct{}

func (tickRenderer) RegisterFuncs(reg renderer.NodeRendererFuncRegisterer) {
	reg.Register(extast.KindTaskCheckBox, func(w util.BufWriter, _ []byte, nd ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		box := nd.(*extast.TaskCheckBox)
		n, _ := box.AttributeString("n")
		ns, _ := n.(string)
		if box.IsChecked {
			w.WriteString(`<button class="tick on" form="tick" name="task" value="` + ns + `" aria-pressed="true" title="Done"></button>`)
		} else {
			w.WriteString(`<button class="tick" form="tick" name="task" value="` + ns + `" aria-pressed="false" title="Done"></button>`)
		}
		return ast.WalkContinue, nil
	})
}

// policy cleans a rendered note: what bluemonday's user content policy allows, the checkboxes' buttons, the headings'
// and footnotes' ids, classes, tables' alignment, and a numbered list's first number (start, as Markdown writes it:
// up to 9 digits). Links to other sites open in a tab of their own.
var policy = func() *bluemonday.Policy {
	p := bluemonday.UGCPolicy()
	p.AllowElements("button")
	p.AllowAttrs("class").Matching(regexp.MustCompile(`^tick( on)?$`)).OnElements("button")
	p.AllowAttrs("form").Matching(regexp.MustCompile(`^tick$`)).OnElements("button")
	p.AllowAttrs("name").Matching(regexp.MustCompile(`^task$`)).OnElements("button")
	p.AllowAttrs("value").Matching(regexp.MustCompile(`^[0-9]+$`)).OnElements("button")
	p.AllowAttrs("aria-pressed").Matching(regexp.MustCompile(`^(true|false)$`)).OnElements("button")
	p.AllowAttrs("title").OnElements("button")
	p.AllowAttrs("id").Matching(regexp.MustCompile(`^[\p{L}\p{N}_:.-]+$`)).OnElements("h1", "h2", "h3", "h4", "h5", "h6", "li", "sup", "div")
	p.AllowAttrs("class").Matching(regexp.MustCompile(`^[\w -]+$`)).Globally()
	p.AllowAttrs("align").Matching(regexp.MustCompile(`^(left|center|right)$`)).OnElements("th", "td")
	p.AllowAttrs("start").Matching(regexp.MustCompile(`^[0-9]{1,9}$`)).OnElements("ol")
	p.AllowElements("mark", "kbd", "details", "summary", "sub", "sup", "u")
	p.AddTargetBlankToFullyQualifiedLinks(true)
	return p
}()

// The front matter: a block at the top between --- lines, as many editors keep it, of which Cahier reads four keys:
// pinned: true, color: <name>, due: 2027-01-15, tags: [a, b] (or a, b, or a list). Other lines are kept as they are.

// splitFront is the front matter block, its --- lines and line breaks with it, and the body after it.
func splitFront(s string) (front, body string) {
	s = strings.TrimPrefix(s, "\ufeff") // a byte order mark, as some editors write: gone at the next save
	nl := "\n"
	switch {
	case strings.HasPrefix(s, "---\n"):
	case strings.HasPrefix(s, "---\r\n"):
		nl = "\r\n"
	default:
		return "", s
	}
	rest := s[3+len(nl):]
	for off := 0; ; {
		i := strings.Index(rest[off:], "---")
		if i < 0 {
			return "", s
		}
		i += off
		atLine := i == 0 || rest[i-1] == '\n'
		end := i + 3
		if atLine && (end == len(rest) || strings.HasPrefix(rest[end:], nl)) {
			if end < len(rest) {
				end += len(nl)
			}
			return s[:3+len(nl)+end], rest[end:]
		}
		off = i + 3
	}
}

type frontMatter struct {
	pinned bool
	color  string
	due    string // YYYY-MM-DD, "" for none
	tags   []string
}

func frontLines(front string) []string {
	if front == "" {
		return nil
	}
	ls := strings.Split(strings.ReplaceAll(front, "\r\n", "\n"), "\n")
	// the --- at the top, and the one at the end with what's after it
	ls = ls[1:]
	for i := len(ls) - 1; i >= 0; i-- {
		if strings.TrimSpace(ls[i]) == "---" {
			return ls[:i]
		}
	}
	return ls
}

func parseFront(front string) frontMatter {
	var f frontMatter
	ls := frontLines(front)
	for i := 0; i < len(ls); i++ {
		k, v, ok := strings.Cut(ls[i], ":")
		if !ok || strings.HasPrefix(ls[i], " ") {
			continue
		}
		v = strings.TrimSpace(v)
		switch strings.ToLower(strings.TrimSpace(k)) {
		case "pinned":
			f.pinned = v == "true" || v == "yes"
		case "color", "colour":
			if slices.Contains(colors, strings.ToLower(v)) {
				f.color = strings.ToLower(v)
			}
		case "due":
			f.due = dueDate(strings.Trim(v, `"'`))
		case "tags":
			if v == "" { // a list under it
				for i+1 < len(ls) && strings.HasPrefix(strings.TrimSpace(ls[i+1]), "- ") {
					i++
					f.tags = append(f.tags, strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(ls[i]), "- ")))
				}
				continue
			}
			v = strings.TrimSuffix(strings.TrimPrefix(v, "["), "]")
			for t := range strings.SplitSeq(v, ",") {
				f.tags = append(f.tags, strings.TrimSpace(t))
			}
		}
	}
	for i, t := range f.tags {
		f.tags[i] = strings.ToLower(strings.Trim(strings.TrimPrefix(t, "#"), `"' `))
	}
	f.tags = slices.DeleteFunc(f.tags, func(t string) bool { return t == "" })
	return f
}

// dueDate is the date in a due: value, YYYY-MM-DD, without the time another editor may keep behind it; "" for anything
// that isn't one.
func dueDate(v string) string {
	d := v
	if len(v) > 10 && (v[10] == 'T' || v[10] == ' ') {
		d = v[:10]
	}
	if _, err := time.Parse(time.DateOnly, d); err != nil {
		return ""
	}
	return d
}

// setFront sets one key of a note's front matter, or with value "" takes it out; a front matter left empty goes.
func setFront(s, key, value string) string {
	front, body := splitFront(s)
	ls := frontLines(front)
	out := make([]string, 0, len(ls)+1)
	for i := 0; i < len(ls); i++ {
		k, _, ok := strings.Cut(ls[i], ":")
		k = strings.TrimSpace(k)
		if ok && !strings.HasPrefix(ls[i], " ") &&
			(strings.EqualFold(k, key) || key == "color" && strings.EqualFold(k, "colour")) {
			for i+1 < len(ls) && strings.HasPrefix(strings.TrimSpace(ls[i+1]), "- ") && strings.HasPrefix(ls[i+1], " ") {
				i++ // its list
			}
			continue
		}
		out = append(out, ls[i])
	}
	if value != "" {
		out = append(out, key+": "+value)
	}
	for len(out) > 0 && strings.TrimSpace(out[len(out)-1]) == "" {
		out = out[:len(out)-1]
	}
	if len(out) == 0 {
		return joinFront("", body)
	}
	return "---\n" + strings.Join(out, "\n") + "\n---\n" + body
}

// joinFront puts a note's front matter before its text. The front ends its line, also where the file ended on its
// closing ---; and text that would itself read as front matter (a --- line first, then another) gets an empty one
// before it, so the note reads back as it was written.
func joinFront(front, body string) string {
	if front == "" {
		if f, _ := splitFront(body); f == "" {
			return body
		}
		front = "---\n---\n"
	} else if !strings.HasSuffix(front, "\n") {
		front += "\n"
	}
	return front + body
}

// colors are the card colors a note can have, besides none.
var colors = []string{"red", "orange", "yellow", "green", "teal", "blue", "purple", "gray"}

// hashTags adds the #tags in a note's text to tags: a # at the start or after a space or (, a letter or _, then
// letters, digits, _ - /; lower case, without a / or - at the end.
func hashTags(s string, tags []string) []string {
	for i := 0; ; {
		j := strings.IndexByte(s[i:], '#')
		if j < 0 {
			return tags
		}
		at := i + j
		i = at + 1
		if at > 0 && !strings.ContainsRune("\t\n\f\r (", rune(s[at-1])) {
			continue
		}
		if r, _ := utf8.DecodeRuneInString(s[i:]); !unicode.IsLetter(r) && r != '_' {
			continue
		}
		end := i
		for end < len(s) {
			r, n := utf8.DecodeRuneInString(s[end:])
			if !unicode.IsLetter(r) && !unicode.IsNumber(r) && !strings.ContainsRune("_/-", r) {
				break
			}
			end += n
		}
		tags = append(tags, strings.ToLower(strings.TrimRight(s[i:end], "/-")))
		i = end
	}
}

// describe fills in what the index keeps of a note from its text: its front matter's keys, its plain text, excerpt,
// first picture, tags and checkboxes.
func describe(n *note, b []byte, exists func(string) bool) {
	front, body := splitFront(string(b))
	f := parseFront(front)
	n.Pinned, n.Color, n.Due = f.pinned, f.color, f.due
	src := []byte(body)
	n.BodyVer = version(src)
	doc := parse(src, n.Dir, exists)
	// plain: everything, for search; shown: the excerpt, with inline code; prose: where tags are found, no code at all.
	var plain, shown, prose strings.Builder
	tags := slices.Clone(f.tags)
	firstHeading := true
	ast.Walk(doc, func(nd ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			if nd.Type() == ast.TypeBlock {
				plain.WriteByte('\n')
				shown.WriteByte('\n')
				prose.WriteByte('\n')
			}
			return ast.WalkContinue, nil
		}
		switch x := nd.(type) {
		case *ast.Heading:
			first := firstHeading
			firstHeading = false
			if first && x.Level == 1 && strings.EqualFold(strings.TrimSpace(string(nodeText(x, src))), n.Title) {
				plain.Write(nodeText(x, src))
				return ast.WalkSkipChildren, nil // the title again, at the top: not in the excerpt
			}
		case *ast.FencedCodeBlock, *ast.CodeBlock:
			ls := x.Lines()
			for i := range ls.Len() {
				seg := ls.At(i)
				plain.Write(seg.Value(src))
			}
			return ast.WalkSkipChildren, nil
		case *ast.CodeSpan:
			plain.Write(nodeText(x, src))
			shown.Write(nodeText(x, src))
			return ast.WalkSkipChildren, nil
		case *ast.Image:
			if n.Image == "" {
				n.Image = string(x.Destination)
			}
		case *ast.Text:
			t := x.Segment.Value(src)
			prose.Write(t) // as written: the backslash keeps a literal \#word from being a tag
			t = asShown(x, t)
			plain.Write(t)
			shown.Write(t)
			if x.SoftLineBreak() || x.HardLineBreak() {
				plain.WriteByte(' ')
				shown.WriteByte(' ')
				prose.WriteByte(' ')
			}
		case *ast.AutoLink: // a bare address, or one in < >
			plain.Write(x.Label(src))
			shown.Write(x.Label(src))
			prose.WriteByte('.') // no tag in it or right after it, and one right before it ends there
		case *ast.String:
			plain.Write(x.Value)
			shown.Write(x.Value)
			prose.Write(x.Value)
		case *extast.TaskCheckBox:
			n.Tasks = append(n.Tasks, task{N: len(n.Tasks), Done: x.IsChecked, Text: taskText(x, src)})
		}
		return ast.WalkContinue, nil
	})
	tags = hashTags(prose.String(), tags)
	slices.Sort(tags)
	n.Tags = slices.Compact(tags)
	n.Plain = strings.ToLower(n.Title + "\n" + plain.String())
	for range strings.FieldsSeq(plain.String()) {
		n.Words++
	}
	n.Excerpt = excerpt(shown.String(), 280)
}

// nodeText is the text in a node, its marks left out.
func nodeText(nd ast.Node, src []byte) []byte {
	var b bytes.Buffer
	ast.Walk(nd, func(c ast.Node, entering bool) (ast.WalkStatus, error) {
		if entering {
			switch x := c.(type) {
			case *ast.Text:
				b.Write(asShown(x, x.Segment.Value(src)))
			case *ast.AutoLink:
				b.Write(x.Label(src))
			case *ast.String:
				b.Write(x.Value)
			}
		}
		return ast.WalkContinue, nil
	})
	return b.Bytes()
}

// asShown is a text's words t without the backslashes that only say a sign is itself; in code they're its own.
func asShown(x *ast.Text, t []byte) []byte {
	if x.IsRaw() || bytes.IndexByte(t, '\\') < 0 {
		return t
	}
	return util.UnescapePunctuations(t)
}

// taskText is what a checkbox's line says, after the box.
func taskText(box *extast.TaskCheckBox, src []byte) string {
	var b bytes.Buffer
	for c := box.NextSibling(); c != nil; c = c.NextSibling() {
		b.Write(nodeText(c, src))
		if t, ok := c.(*ast.Text); ok && (t.SoftLineBreak() || t.HardLineBreak()) {
			break
		}
	}
	return strings.TrimSpace(b.String())
}

// excerpt is a text's start, its lines run together, ending in … after max bytes at a word.
func excerpt(s string, max int) string {
	var b strings.Builder
	for w := range strings.FieldsSeq(s) { // as far as the cut
		if b.Len() > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(w)
		if b.Len() > max {
			break
		}
	}
	s = b.String()
	if len(s) <= max {
		return s
	}
	cut := max
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	if i := strings.LastIndexFunc(s[:cut], unicode.IsSpace); i > max/2 {
		cut = i
	}
	return strings.TrimRight(s[:cut], " ,;:.-") + "…"
}

// tick turns checkbox n of a note's text over, and gives the text back; false if there's no such box.
func tick(s string, n int) (string, bool) {
	front, body := splitFront(s)
	src := []byte(body)
	doc := md.Parser().Parse(text.NewReader(src))
	at := -1
	i := 0
	ast.Walk(doc, func(nd ast.Node, entering bool) (ast.WalkStatus, error) {
		box, ok := nd.(*extast.TaskCheckBox)
		if !entering || !ok {
			return ast.WalkContinue, nil
		}
		if i == n {
			if p := box.Parent(); p != nil && p.Lines().Len() > 0 {
				start := p.Lines().At(0).Start
				end := min(start+8, len(src))
				if j := bytes.IndexByte(src[start:end], '['); j >= 0 && start+j+2 < len(src) && src[start+j+2] == ']' {
					at = start + j + 1
				}
			}
			return ast.WalkStop, nil
		}
		i++
		return ast.WalkContinue, nil
	})
	if at < 0 {
		return s, false
	}
	mark := byte('x')
	if src[at] == 'x' || src[at] == 'X' {
		mark = ' '
	}
	src[at] = mark
	return front + string(src), true
}

// Where an address may start in a note's text: after a link's or picture's ]( , after a reference's ]: , and after the
// src= or href= of a tag in HTML.
var (
	linkStart = regexp.MustCompile(`\]\(`)
	refStart  = regexp.MustCompile(`\]:`)
	attrStart = regexp.MustCompile(`(?i)[\s"'/](?:src|href)\s*=\s*`)
)

const maxAddress = 4096 // longer than any path

// span is an address in a note's text: s[lo:hi], with a Markdown one's < and >, without an HTML one's quotes.
type span struct{ lo, hi int }

// addresses are the places in s where an address may stand after start. Not each is a link: see rebaseForm.
func addresses(s string, start *regexp.Regexp) []span {
	end := linkEnd
	if start == attrStart {
		end = attrEnd
	}
	var out []span
	for _, m := range start.FindAllStringIndex(s, -1) {
		if a := end(s, m[1]); a.lo < a.hi && a.hi-a.lo <= maxAddress {
			out = append(out, a)
		}
	}
	return out
}

// linkEnd reads an address as Markdown does: between < and >, or up to a space or the ) that closes the link, with the
// pairs of parentheses in it. It may stand on the next line, after a quote's > .
func linkEnd(s string, at int) span {
	for line := false; at < len(s) && (strings.IndexByte(" \t\r\n", s[at]) >= 0 || line && s[at] == '>'); at++ {
		line = line || s[at] == '\n'
	}
	most := min(len(s), at+maxAddress)
	if at < most && s[at] == '<' {
		for i := at + 1; i < most && s[i] != '\n'; i++ {
			if s[i] == '>' {
				return span{at, i + 1}
			} else if s[i] == '\\' && i+1 < len(s) && util.IsPunct(s[i+1]) {
				i++
			}
		}
		return span{}
	}
	open, i := 0, at
	for ; i < most && !util.IsSpace(s[i]); i++ {
		switch {
		case s[i] == '\\' && i+1 < len(s) && util.IsPunct(s[i+1]):
			i++
		case s[i] == '(':
			open++
		case s[i] == ')':
			if open--; open < 0 {
				return span{at, i}
			}
		}
	}
	return span{at, min(i, len(s))}
}

// attrEnd reads an HTML attribute's value as a browser does: between quotes of either kind, or up to a space or the
// tag's end.
func attrEnd(s string, at int) span {
	rest := s[at:min(len(s), at+maxAddress)]
	if rest != "" && (rest[0] == '"' || rest[0] == '\'') {
		if n := strings.IndexByte(rest[1:], rest[0]); n >= 0 {
			return span{at + 1, at + 1 + n}
		}
		return span{}
	}
	if n := strings.IndexAny(rest, " \t\r\n>"); n >= 0 {
		rest = rest[:n]
	}
	return span{at, at + len(rest)}
}

// plainDest is a Markdown address without its marks: \( is ( and &amp; is &.
func plainDest(dest string) string {
	return string(util.ResolveEntityNames(util.ResolveNumericReferences(util.UnescapePunctuations([]byte(dest)))))
}

// rebase writes the relative links of a note moved or renamed from was to is, both its paths, so they lead where they
// did: to something in the vault (exists), or to the note itself. Others stay as they are, and so does what only looks
// like a link.
func rebase(s, was, is string, exists func(string) bool) string {
	_, body := splitFront(s)
	front := s[:len(s)-len(body)] // any byte order mark too
	for _, start := range []*regexp.Regexp{linkStart, refStart, attrStart} {
		body = rebaseForm(body, start, was, is, exists)
	}
	return front + body
}

// rebaseForm is rebase for the addresses after start. Which of them are links, and which are in code, a comment or
// escaped, the page tells: it's made with a mark behind each one, which changes nothing else in how the text reads,
// and one that comes back as a whole address with its mark, of a Markdown link or in a tag, is a link's.
func rebaseForm(s string, start *regexp.Regexp, was, is string, exists func(string) bool) string {
	var at []span
	var dests []string         // as the note writes them now
	marked := map[string]int{} // an address as the page would have it, mark and all
	word := "#" + rand.Text() + "x"
	var b strings.Builder
	done := 0
	for _, a := range addresses(s, start) {
		if a.lo < done {
			continue
		}
		if s[a.lo] == '<' && start != attrStart { // what's between < and > alone; they stay
			a = span{a.lo + 1, a.hi - 1}
		}
		raw, mark := s[a.lo:a.hi], word+strconv.Itoa(len(at))+"x"
		dest, seen := plainDest(raw), raw+mark
		if start == attrStart {
			dest = xhtml.UnescapeString(raw)
			seen = dest + mark
		}
		if dest = rebaseDest(dest, was, is, start == attrStart, exists); dest == "" {
			continue
		}
		marked[seen] = len(at)
		at, dests = append(at, a), append(dests, dest)
		b.WriteString(s[done:a.hi] + mark)
		done = a.hi
	}
	if len(at) == 0 {
		return s
	}
	b.WriteString(s[done:])
	src := []byte(b.String())
	isLink := make([]bool, len(at))
	see := func(dest string) {
		if i, ok := marked[dest]; ok {
			isLink[i] = true
		}
	}
	pc := parser.NewContext()
	doc := md.Parser().Parse(text.NewReader(src), parser.WithContext(pc))
	if start == attrStart {
		var page bytes.Buffer
		if err := md.Renderer().Render(&page, src, doc); err != nil {
			return s
		}
		for z := xhtml.NewTokenizer(&page); z.Next() != xhtml.ErrorToken; {
			for _, a := range z.Token().Attr {
				if a.Key == "src" || a.Key == "href" {
					see(a.Val)
				}
			}
		}
	} else {
		ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
			if x, ok := n.(*ast.Link); ok && entering {
				see(string(x.Destination))
			} else if x, ok := n.(*ast.Image); ok && entering {
				see(string(x.Destination))
			}
			return ast.WalkContinue, nil
		})
		for _, r := range pc.References() { // one no link uses yet too
			see(string(r.Destination()))
		}
	}
	b.Reset()
	done = 0
	for i, a := range at {
		if isLink[i] {
			b.WriteString(s[done:a.lo] + dests[i])
			done = a.hi
		}
	}
	return b.String() + s[done:]
}

// rebaseDest is an address in a note that was at was, as the note writes it now that it is at is; "" for one that
// stays.
func rebaseDest(dest, was, is string, inHTML bool, exists func(string) bool) string {
	there := func(p string) bool { return p == was || exists(p) } // the note itself is at is by now
	if inHTML {
		dest = strings.TrimSpace(dest)
	}
	if !relative(dest) {
		return ""
	}
	var full, rest, ext string
	if inHTML { // as a browser reads it and show opens it: a ? starts the query, and a note is there without its .md too
		name, frag := cutAt(dest, "#")
		name, query := cutAt(name, "?")
		name, err := url.PathUnescape(strings.ReplaceAll(name, `\`, "/"))
		if err != nil || name == "" {
			return ""
		}
		full, rest = path.Join(dirOf(was), name), query+frag
		if !strings.HasSuffix(name, "/") && there(full+".md") {
			full, ext = full+".md", ".md"
		} else if !there(full) {
			return ""
		}
	} else {
		found := false
		if full, rest, found = target(dirOf(was), dest, there); !found {
			return ""
		}
	}
	switch {
	case full == was:
		full = is
	case dirOf(was) == dirOf(is): // renamed where it is: its other links lead where they did
		return ""
	}
	rel, err := filepath.Rel(cmpDir(dirOf(is)), strings.TrimSuffix(full, ext))
	if err != nil {
		return ""
	}
	// Written so that it reads the same in Markdown and in HTML, with quotes or without.
	return strings.NewReplacer("&", "%26", "=", "%3D").Replace(escapePath(filepath.ToSlash(rel))) +
		strings.NewReplacer(" ", "%20", "(", "%28", ")", "%29", "<", "%3C", ">", "%3E", `"`, "%22", "'", "%27", "&", "&amp;", `\`, "%5C").Replace(rest)
}

// cutAt splits s before the first at.
func cutAt(s, at string) (string, string) {
	if i := strings.Index(s, at); i >= 0 {
		return s[:i], s[i:]
	}
	return s, ""
}

func cmpDir(d string) string {
	if d == "" {
		return "."
	}
	return d
}
