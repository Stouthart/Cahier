package main

import (
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

// An article or a page shared to Cahier: an address that another app or a bookmark opens, /add?title=…&url=…&source=…&
// summary=…&image=…, shows a page with those filled in, in a notebook (folder=…, else the Inbox). Any site can link there, so
// opening it writes nothing: the note is made by that page's own form, which, as every form, only Cahier's own pages
// can send. What came in is words alone: no mark in it makes Markdown and no # a tag. Only a web address is the
// article's link or its picture; a web or mail address in the words is a link, as in any note.

// headline writes what headlines often have and a file name can't (fileName), such as a colon or a question mark, as one
// would by hand, where a dash in its place would read badly. The link in the text keeps the title as it is.
var headline = strings.NewReplacer(": ", " - ", `"`, "'", "?", "", "#", "", "*", "")

// add is that page.
func (w *web) add(rw http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	d, ok := cleanDir(q.Get("folder"))
	if !ok || d == "" || !w.v.hasFolder(d) {
		d = inboxDir
	}
	w.addPage(rw, r, d, page{Name: fileName(headline.Replace(oneLine(q.Get("title")))),
		Text: sharedText(q.Get("title"), q.Get("url"), q.Get("source"), q.Get("summary"), q.Get("image"))}, http.StatusOK)
}

func (w *web) addPage(rw http.ResponseWriter, r *http.Request, d string, p page, status int) {
	p.Title, p.Path, p.Back = "Add note", "/add", "/"
	p.Folders = w.folderOpts(d)
	if !w.v.hasFolder(d) { // the Inbox, which its first note makes
		p.Folders = append(p.Folders, folderOpt{Dir: d, Label: d, On: true})
	}
	w.side(&p)
	w.renderStatus(rw, r, "add", p, status)
}

// addNote makes the note the page's form sends, and goes to it.
func (w *web) addNote(rw http.ResponseWriter, r *http.Request) {
	d, ok := cleanDir(r.PostFormValue("folder"))
	if !ok {
		http.Error(rw, "Bad form.", http.StatusBadRequest)
		return
	}
	if !w.v.hasFolder(d) { // removed since the page was opened
		d = inboxDir
	}
	title, text := r.PostFormValue("title"), strings.ReplaceAll(r.PostFormValue("text"), "\r\n", "\n")
	p, err := w.v.create(d, title, text)
	if errors.Is(err, errTooLarge) {
		w.addPage(rw, r, d, page{Name: title, Text: text, Err: err.Error()}, http.StatusUnprocessableEntity)
		return
	}
	if err != nil {
		w.fail(rw, err)
		return
	}
	http.Redirect(rw, r, noteAddr(p)+"?did=added", http.StatusSeeOther)
}

// sharedText is the Markdown of what was shared: its title as a link and where it's from, its picture, which stays on
// its site, and its summary as a quote, each a paragraph.
func sharedText(title, link, source, summary, image string) string {
	title, source, summary = oneLine(title), oneLine(source), oneLine(summary)
	var line string
	var parts []string
	if dest := webLink(link); dest != "" {
		line = "<" + dest + ">"
		if title != "" {
			line = "[" + plainText(title, nil) + "](" + escapeEntities(dest) + ")"
		}
	}
	switch {
	case line == "":
		line = plainText(source, addressesIn(source))
	case source != "":
		line += " · " + plainText(source, addressesIn(source))
	}
	if line != "" {
		parts = append(parts, line)
	}
	if dest := webLink(image); dest != "" {
		parts = append(parts, "![]("+escapeEntities(dest)+")")
	}
	if summary != "" {
		parts = append(parts, "> "+plainText(summary, addressesIn(summary)))
	}
	if len(parts) == 0 {
		return ""
	}
	return strings.Join(parts, "\n\n") + "\n"
}

// oneLine is s on one line, without what isn't text in it.
func oneLine(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && !unicode.IsSpace(r) {
			return -1
		}
		return r
	}, strings.ToValidUTF8(s, "\uFFFD"))
	return strings.Join(strings.Fields(s), " ")
}

// webLink is an http or https address as a Markdown link can hold it, "" for anything else.
func webLink(s string) string {
	u, err := url.Parse(strings.TrimSpace(s))
	if err != nil || u.Scheme != "http" && u.Scheme != "https" || u.Hostname() == "" {
		return ""
	}
	const hex = "0123456789ABCDEF"
	var b strings.Builder
	for _, c := range []byte(u.String()) {
		if c <= ' ' || c >= 0x7f || strings.IndexByte(`()<>\`, c) >= 0 {
			b.Write([]byte{'%', hex[c>>4], hex[c&15]})
		} else {
			b.WriteByte(c)
		}
	}
	return b.String()
}

// escapeEntities keeps an address's &copy; what it is: &amp;copy;, which Markdown reads back.
func escapeEntities(s string) string {
	return entity.ReplaceAllStringFunc(s, func(e string) string { return "&amp;" + e[1:] })
}

var (
	// entity is a character reference, which Markdown reads in text and in a link's address alike.
	entity     = regexp.MustCompile(`&#?[0-9A-Za-z]+;`)
	entityHere = regexp.MustCompile("^" + entity.String()) // anchored: a search from every & would read on to the end
	// lineMark is a line's start that makes it a list, a heading, a quote or a line across.
	lineMark = regexp.MustCompile(`^(?:(?:[-+]|#{1,6}|[0-9]{1,9}[.)])(?: |$)|-(?: ?-){2}|>)`)
)

// linkOnly reads a line for the addresses in it alone, bare or between < and >, with the parsers the pages use for them.
var linkOnly = parser.NewParser(parser.WithBlockParsers(util.Prioritized(parser.NewParagraphParser(), 1)),
	parser.WithInlineParsers(util.Prioritized(webAutoLinks{parser.NewAutoLinkParser()}, 1), util.Prioritized(extension.NewLinkifyParser(), 2)))

// webAutoLinks finds the web and mail addresses between < and >; one of another kind (javascript:) is text.
type webAutoLinks struct{ parser.InlineParser }

var (
	anyKind = regexp.MustCompile(`^<[A-Za-z][A-Za-z0-9.+-]*:`)
	webKind = regexp.MustCompile(`^<(?i:https?|mailto):`)
)

func (p webAutoLinks) Parse(parent ast.Node, block text.Reader, pc parser.Context) ast.Node {
	if line, _ := block.PeekLine(); anyKind.Match(line) && !webKind.Match(line) {
		return nil
	}
	return p.InlineParser.Parse(parent, block, pc)
}

// addressesIn are the web and mail addresses in a line of text, where a page would make each a link; without the < and >
// around one.
func addressesIn(s string) []span {
	// A backslash is a sign of its own here, as plainText writes it, and no part of an address.
	src := []byte(strings.ReplaceAll(s, `\`, "\x01"))
	var links []span
	at := 0
	ast.Walk(linkOnly.Parse(text.NewReader(src)), func(nd ast.Node, entering bool) (ast.WalkStatus, error) {
		if entering {
			switch x := nd.(type) {
			case *ast.Text:
				at = x.Segment.Stop
			case *ast.AutoLink:
				around := 0
				if src[at] == '<' {
					around = 1
				}
				lo := at + around
				links = append(links, span{lo, lo + len(x.Label(src))})
				at = links[len(links)-1].hi + around
			}
		}
		return ast.WalkContinue, nil
	})
	return links
}

// plainText writes a line of text so that Markdown shows it as it is: a backslash before each sign that would mark
// something where it stands, and only there, so most text stays as it reads. The addresses in links (addressesIn) stay as
// they are: a backslash in one would end its link there. A link's own text, which holds no other link, gives none.
func plainText(s string, links []span) string {
	lead := -1 // where the line's own mark is: after a number, else at its start
	if lineMark.MatchString(s) {
		lead = len(s) - len(strings.TrimLeft(s, "0123456789"))
	}
	var b strings.Builder
	before, marked := ' ', false // the character before this one, and whether it has a backslash
	done := 0                    // where the last address ends
	for i, r := range s {
		if i < done {
			continue
		}
		if len(links) > 0 && i == links[0].lo {
			address := s[i:links[0].hi]
			done, links = links[0].hi, links[1:]
			switch {
			case before == '<': // it stood between < and >
				address, before = "<"+address+">", '>'
			case marked || before == '>': // where a page looks for no address: after a backslash's sign, and after a > in text
				address, before = markedLink(address), '>'
			default:
				before, _ = utf8.DecodeLastRuneInString(address)
			}
			b.WriteString(address)
			marked = false
			continue
		}
		next, _ := utf8.DecodeRuneInString(s[i+utf8.RuneLen(r):])
		mark := i == lead
		switch r {
		case '\\', '`', '[', ']', '<', '*', '~':
			mark = true
		case '&':
			mark = entityHere.MatchString(s[i:])
		case '@': // in what is no address as it stands (addressesIn), but with a backslash after it would be
			mark = before != ' ' && before != '('
		case '_': // not inside a word, as in snake_case
			mark = !wordRune(before) || !wordRune(next)
		case '#': // a tag's (hashTags)
			mark = mark || (before == ' ' || before == '(') && (unicode.IsLetter(next) || next == '_')
		}
		if mark {
			b.WriteByte('\\')
		}
		b.WriteRune(r)
		before, marked = r, mark
	}
	return b.String()
}

// markedLink writes a bare address as a link by its marks: <https://…>, or as a link's text and address where that
// can't hold it: one that starts with www., or has a > in it.
func markedLink(address string) string {
	www := strings.HasPrefix(address, "www.")
	if !www && !strings.Contains(address, ">") {
		return "<" + address + ">"
	}
	dest := strings.ReplaceAll(address, ">", "%3E")
	if www {
		dest = "http://" + dest
	}
	return "[" + plainText(address, nil) + "](<" + escapeEntities(dest) + ">)"
}

func wordRune(r rune) bool { return unicode.IsLetter(r) || unicode.IsNumber(r) }
