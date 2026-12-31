package main

import (
	"bytes"
	"html/template"
	"net/url"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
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
)

// A note as a page: CommonMark with GitHub's tables, strikethrough, task lists and bare links, and footnotes, by
// goldmark; HTML in a note shows too, cleaned by bluemonday first (no script, no styles, no frames, no forms but the
// checkboxes' own). Each checkbox is a button of the page's tick form: a tap ticks it in the file, no script. Links to
// pictures and other notes are written from the note's own folder, so they work here as they do in any editor.

// mdDir is the folder of the note being read, for its relative links (linkFixer).
var mdDir = parser.NewContextKey()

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

// parse reads a note's body (its front matter split off), in the folder dir.
func parse(body []byte, dir string) ast.Node {
	pc := parser.NewContext()
	pc.Set(mdDir, dir)
	return md.Parser().Parse(text.NewReader(body), parser.WithContext(pc))
}

// render is a note's body as the page shows it, cleaned.
func render(body []byte, dir string) template.HTML {
	var buf bytes.Buffer
	if err := md.Renderer().Render(&buf, body, parse(body, dir)); err != nil {
		return template.HTML(template.HTMLEscapeString(string(body)))
	}
	return template.HTML(policy.SanitizeBytes(buf.Bytes()))
}

// linkFixer writes a link's or picture's relative address from the note's folder: a picture or file to /file/, a
// note (.md) to its page; and numbers the checkboxes, for their buttons and tick.
type linkFixer struct{}

func (linkFixer) Transform(doc *ast.Document, _ text.Reader, pc parser.Context) {
	dir, _ := pc.Get(mdDir).(string)
	n := 0
	ast.Walk(doc, func(nd ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch x := nd.(type) {
		case *ast.Image:
			x.Destination = []byte(address(dir, string(x.Destination), true))
		case *ast.Link:
			x.Destination = []byte(address(dir, string(x.Destination), false))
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
	u, err := url.Parse(dest)
	return err == nil && u.Scheme == "" && u.Host == ""
}

// address is what a relative link from a note in dir leads to here; any other address as it is. One that leads out
// of the vault leads nowhere.
func address(dir, dest string, image bool) string {
	if !relative(dest) {
		return dest
	}
	p, frag, _ := strings.Cut(dest, "#")
	if q, err := url.PathUnescape(p); err == nil {
		p = q
	}
	full := path.Join(dir, p)
	if full == ".." || strings.HasPrefix(full, "../") || full == "." {
		return "#"
	}
	if frag != "" {
		frag = "#" + frag
	}
	if !image && strings.EqualFold(path.Ext(full), ".md") {
		return "/n/" + escapePath(strings.TrimSuffix(full, path.Ext(full))) + frag
	}
	return "/file/" + escapePath(full) + frag
}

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

// The front matter: a block at the top between --- lines, as many editors keep it, of which Cahier reads three keys:
// pinned: true, color: <name>, tags: [a, b] (or a, b, or a list). Other lines are kept as they are.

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
func describe(n *note, b []byte) {
	front, body := splitFront(string(b))
	f := parseFront(front)
	n.Pinned, n.Color = f.pinned, f.color
	src := []byte(body)
	n.BodyVer = version(src)
	doc := parse(src, n.Dir)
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
			plain.Write(t)
			shown.Write(t)
			prose.Write(t)
			if x.SoftLineBreak() || x.HardLineBreak() {
				plain.WriteByte(' ')
				shown.WriteByte(' ')
				prose.WriteByte(' ')
			}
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
				b.Write(x.Segment.Value(src))
			case *ast.String:
				b.Write(x.Value)
			}
		}
		return ast.WalkContinue, nil
	})
	return b.Bytes()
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
	doc := parse(src, "")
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

// linkDest finds the addresses of a note's links and pictures in its text, to write them anew when it moves: the
// (address) after ] , or an img's src.
var linkDest = regexp.MustCompile(`\]\(\s*(<[^>\n]+>|[^)\s]+)|<img\s[^>]*?src="([^"]+)"`)

// rebase writes a note's relative links, which lead to something in the vault (exists), from folder from to folder
// to, so they lead where they did once it's moved. Others stay as they are.
func rebase(s, from, to string, exists func(string) bool) string {
	return linkDest.ReplaceAllStringFunc(s, func(m string) string {
		sub := linkDest.FindStringSubmatchIndex(m)
		lo, hi := sub[2], sub[3]
		if lo < 0 {
			lo, hi = sub[4], sub[5]
		}
		dest := m[lo:hi]
		angle := strings.HasPrefix(dest, "<")
		raw := strings.TrimSuffix(strings.TrimPrefix(dest, "<"), ">")
		if !relative(raw) {
			return m
		}
		p, frag, _ := strings.Cut(raw, "#")
		plain := p
		if q, err := url.PathUnescape(p); err == nil {
			plain = q
		}
		full := path.Join(from, plain)
		if strings.HasPrefix(full, "../") || !exists(full) {
			return m
		}
		rel, err := filepath.Rel(cmpDir(to), full)
		if err != nil {
			return m
		}
		rel = filepath.ToSlash(rel)
		if !angle {
			rel = strings.ReplaceAll(rel, " ", "%20")
		}
		if frag != "" {
			rel += "#" + frag
		}
		if angle {
			rel = "<" + rel + ">"
		}
		return m[:lo] + rel + m[hi:]
	})
}

func cmpDir(d string) string {
	if d == "" {
		return "."
	}
	return d
}
