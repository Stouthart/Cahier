package main

import (
	"bytes"
	"cmp"
	"compress/gzip"
	"crypto/rand"
	"embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"html/template"
	"io"
	"io/fs"
	"log"
	"mime"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"
)

//go:embed web
var webFS embed.FS

const (
	pageSize = 60
	// The pages have no script, but for the lists', a note's and the editor's: a list of cards and a note's page may
	// load /static/share.js (Share: the system's share sheet), the editor's /static/editor.js, and give the styles the
	// editor makes the nonce its page has (editCSP).
	csp = "default-src 'self'; img-src * data: blob:; script-src 'none'; base-uri 'none'; form-action 'self'; " +
		"frame-ancestors 'none'"
	scriptCSP = "default-src 'self'; img-src * data: blob:; script-src 'self'; base-uri 'none'; form-action 'self'; " +
		"frame-ancestors 'none'"
	editCSP = "default-src 'self'; img-src * data: blob:; script-src 'self'; style-src 'self' 'nonce-%s'; " +
		"base-uri 'none'; form-action 'self'; frame-ancestors 'none'"
)

type web struct {
	v             *vault
	tpl           *template.Template
	static        http.Handler
	favicon       []byte
	assetHash     string            // all static files' hash, in their addresses, so a new build's isn't cached
	etags         map[string]string // each static file's own hash, by its name: its ETag
	gz            map[string][]byte // the static files of a text type, compressed once, by name
	auth          *auth             // the login; nil: none, as in the tests that don't test it
	key           *accessKey        // Claude's access key, for /mcp; nil: no /mcp, as in most tests
	logo          *logoStore        // nil: no logo, and no Logo card in Settings
	secureCookies bool
}

// page is what every template gets.
type page struct {
	Title   string
	Parent  string // the page above this one in the breadcrumb: a section's notebook; "" for none (a note's title stands alone)
	Up      string // where Parent links
	V       string
	Theme   string
	Nonce   string // the editor's page: the nonce its styles take
	Path    string // the list's own address, without its page
	Here    string // this page's address, for the forms on it to come back to
	Back    string // where a back arrow goes
	List    bool   // the browser shows the notes as a list, not as cards (Settings, or the header's toggle)
	ByTitle bool   // and has them by title, A to Z, not the last edited first (Settings, or the header's Sort)

	// Where this page is, in the sidebar and the tabs.
	All      bool
	Folder   string // the folder shown or searched, "" for none
	Pinned   bool
	Todo     bool
	Due      bool
	Tags     bool // a tag's page
	Tag      string
	Trash    bool
	Search   bool
	Query    string
	Settings bool // Settings or the notebooks page

	// Settings' Logo card, and the sidebar's logo.
	LogoCard bool   // while there's a place for the logo
	LogoV    string // the logo's address, shown or not; "" for none
	LogoOn   bool   // it shows in this browser
	LogoIs   string // its type and size
	LogoErr  string // what went wrong with a logo just sent or removed
	Logo     string // the logo's address while it shows in the sidebar; "" for none

	// The sidebar.
	Books    []book
	Total    int // every note
	PinnedN  int
	OpenN    int // the checkboxes not ticked, in every note
	DueN     int // the notes with a due date
	TrashN   int
	TagList  []tagRow
	NextChip string
	PrevChip string

	// A list of notes.
	Cards []card
	Count int
	From  int
	To    int
	Newer string
	Older string
	NewIn string // the folder New note makes its note in

	// A note, and its editor.
	N       *noteView
	Doc     template.HTML
	Name    string // the title Add note fills in
	Text    string
	Ver     string
	Folders []folderOpt
	Colors  []string

	Groups  []todoGroup
	Dues    []dueGroup
	Trashed []trashRow
	BinKept string // the Trash's removed notebooks and sections, when it holds no notes
	BinSum  string // Empty the Trash: the sum of what it was asked about
	BinWhat string // and what that is
	Stats   stats

	Note   string // a short confirmation after a change
	Err    string // what went wrong
	Setup  setupView
	Sec    secView
	Claude claudeView
}

// claudeView is Settings' Claude card: whether there's an access key, when it was made and last used (Unix seconds,
// 0 for not since Cahier started), a key just made (shown this once), and what the last change did.
type claudeView struct {
	On   bool
	Has  bool
	Made int64
	Used int64
	New  string
	Note string
}

// book is a folder's row in the sidebar or the notebooks page: a notebook, with its sections under it.
type book struct {
	Dir      string
	Name     string
	Addr     string
	Count    int // its notes, those in its sections too
	On       bool
	Open     bool // a section of it is the page: its sections show
	Sections []book
}

// CanRemove is whether the page shows a Remove: a notebook or section without notes.
func (p page) CanRemove() bool {
	empty := func(b book) bool { return b.Count == 0 }
	return slices.ContainsFunc(p.Books, func(b book) bool { return empty(b) || slices.ContainsFunc(b.Sections, empty) })
}

type tagRow struct {
	Name  string
	Addr  string
	Count int
	On    bool
}

// card is a note in a list.
type card struct {
	Key     string // the path without .md, as the forms send it
	Addr    string
	Title   string
	Where   string // its folder's name, "" at the top
	WhereAt string
	Mod     int64
	Excerpt string
	Image   string
	Color   string
	Pinned  bool
	Open    int // checkboxes not ticked
	Done    int
	Due     string // the day it's due, in words; "" for none
	Late    bool   // and that day has passed
	Share   bool   // words or a picture to share, and not too large to read
}

type noteView struct {
	*note
	Key        string // the path without .md, as the forms send it
	FileBase   string // where its relative pictures are: /file/ and its folder
	Addr       string
	EditAddr   string
	AttachAddr string
	TagRows    []tagRow
	Open       int
	DueIn      string // the day it's due, in words; "" for none
	Late       bool   // and that day has passed
}

type folderOpt struct {
	Dir   string
	Label string
	On    bool
}

type todoGroup struct {
	ID    string
	Note  card
	Ver   string
	Tasks []task
}

// dueGroup is a card of Due's: its notes, by their date.
type dueGroup struct {
	Name  string
	Late  bool
	Notes []dueNote
}

type dueNote struct {
	card
	Date string // YYYY-MM-DD, as the form sends it back
}

type trashRow struct {
	trashed
	Key  string // its path without .md, as the forms send it
	Left string // how long it stays
}

type stats struct {
	Notes, Books, Words, Open int
	Bytes                     int64
}

// SettingsLink is the way to Settings, with a way back to this page; on Settings itself, that way back.
func (p page) SettingsLink() string {
	if p.Path == "/settings" {
		return p.Back
	}
	return "/settings?back=" + url.QueryEscape(cmp.Or(p.Here, p.Path, "/"))
}

func newWeb(v *vault) *web {
	tpl := template.Must(template.New("").Funcs(template.FuncMap{
		"age": age, "ago": ago, "num": num, "size": size,
		"version": func() string { return appVersion },
		"dict": func(kv ...any) map[string]any { // a template's several values: (dict "P" . "ID" "side")
			m := map[string]any{}
			for i := 0; i+1 < len(kv); i += 2 {
				m[kv[i].(string)] = kv[i+1]
			}
			return m
		},
	}).ParseFS(webFS, "web/*.html"))
	static, err := fs.Sub(webFS, "web/static")
	if err != nil {
		panic(err)
	}
	h := fnv.New32a()
	etags := map[string]string{}
	gz := map[string][]byte{}
	if err := fs.WalkDir(static, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := fs.ReadFile(static, p)
		h.Write([]byte(p))
		h.Write(b)
		one := fnv.New32a()
		one.Write(b)
		etags[p] = fmt.Sprintf("%08x", one.Sum32())
		if compressible(mime.TypeByExtension(path.Ext(p))) {
			var out bytes.Buffer
			z, _ := gzip.NewWriterLevel(&out, gzip.BestCompression)
			z.Write(b)
			z.Close()
			gz[p] = out.Bytes()
		}
		return err
	}); err != nil {
		panic(err)
	}
	favicon, err := fs.ReadFile(static, "favicon.png")
	if err != nil {
		panic(err)
	}
	return &web{v: v, tpl: tpl, static: http.FileServerFS(static), favicon: favicon,
		assetHash: fmt.Sprintf("%08x", h.Sum32()), etags: etags, gz: gz}
}

func (w *web) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", w.list)
	mux.HandleFunc("GET /pinned", w.list)
	mux.HandleFunc("GET /f/{dir...}", w.list)
	mux.HandleFunc("GET /tag/{tag...}", w.list)
	mux.HandleFunc("GET /search", w.list)
	mux.HandleFunc("GET /todo", w.todo)
	mux.HandleFunc("GET /due", w.due)
	mux.HandleFunc("POST /due", w.undue)
	mux.HandleFunc("GET /trash", w.trash)
	mux.HandleFunc("POST /trash/restore", w.restore)
	mux.HandleFunc("POST /trash/purge", w.purge)
	mux.HandleFunc("GET /trash/empty", w.emptyAsk)
	mux.HandleFunc("POST /trash/empty", w.emptyTrash)
	mux.HandleFunc("GET /n/{note...}", w.show)
	mux.HandleFunc("GET /edit/{note...}", w.edit)
	mux.HandleFunc("POST /edit/{note...}", w.save)
	mux.HandleFunc("POST /attach/{note...}", w.attach)
	mux.HandleFunc("GET /file/{file...}", w.file)
	mux.HandleFunc("POST /new", w.newNote)
	mux.HandleFunc("GET /add", w.add)
	mux.HandleFunc("POST /add", w.addNote)
	mux.HandleFunc("POST /tick", w.tick)
	mux.HandleFunc("POST /pin", w.pin)
	mux.HandleFunc("POST /color", w.color)
	mux.HandleFunc("POST /move", w.move)
	mux.HandleFunc("POST /remove", w.remove)
	mux.HandleFunc("GET /notebooks", w.notebooks)
	mux.HandleFunc("POST /notebooks/add", w.addBook)
	mux.HandleFunc("POST /notebooks/rename", w.renameBook)
	mux.HandleFunc("POST /notebooks/remove", w.removeBook)
	mux.HandleFunc("GET /settings", w.settings)
	mux.HandleFunc("POST /settings/theme", w.setTheme)
	mux.HandleFunc("POST /settings/view", w.setView)
	mux.HandleFunc("POST /settings/sort", w.setSort)
	if w.key != nil {
		mux.HandleFunc("POST /settings/claude", w.setClaude)
		mux.HandleFunc("POST /mcp", w.mcp)
		postOnly := func(rw http.ResponseWriter, r *http.Request) { // no event stream to open, no session to end
			rw.Header().Set("Allow", "POST")
			http.Error(rw, "POST only.", http.StatusMethodNotAllowed)
		}
		mux.HandleFunc("GET /mcp", postOnly)
		mux.HandleFunc("DELETE /mcp", postOnly)
	}
	if w.auth != nil {
		mux.HandleFunc("GET /login", w.login)
		mux.HandleFunc("POST /login", w.login)
		mux.HandleFunc("GET /setup", w.setup)
		mux.HandleFunc("POST /setup", w.setup)
		mux.HandleFunc("POST /logout", w.logout)
		mux.HandleFunc("POST /settings/password", w.changePassword)
	}
	if w.logo != nil {
		mux.HandleFunc("POST /settings/logo", w.uploadLogo)
		mux.HandleFunc("POST /settings/logo/show", w.showLogo)
		mux.HandleFunc("POST /settings/logo/remove", w.removeLogo)
		mux.HandleFunc("GET /logo", w.serveLogo)
	}
	files := http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("v") == w.assetHash {
			rw.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			rw.Header().Set("Cache-Control", "public, max-age=86400")
		}
		name := strings.TrimPrefix(r.URL.Path, "/")
		if tag, ok := w.etags[name]; ok {
			rw.Header().Set("ETag", `W/"`+tag+`"`)
		}
		// The scripts and style sheets as compressed at the start, at the best level: no file is compressed again
		// for each browser.
		if b, ok := w.gz[name]; ok && r.Header.Get("Range") == "" && acceptsGzip(strings.Join(r.Header.Values("Accept-Encoding"), ",")) {
			rw.Header().Set("Content-Type", mime.TypeByExtension(path.Ext(name)))
			rw.Header().Set("Content-Encoding", "gzip")
			rw.Header().Set("Content-Length", strconv.Itoa(len(b))) // ServeContent leaves it out with an encoding
			http.ServeContent(rw, r, "", time.Time{}, bytes.NewReader(b))
			return
		}
		w.static.ServeHTTP(rw, r)
	})
	mux.Handle("GET /static/{file}", http.StripPrefix("/static", files))
	mux.HandleFunc("GET /favicon.ico", func(rw http.ResponseWriter, r *http.Request) {
		hd := rw.Header()
		hd.Set("Content-Type", "image/png")
		hd.Set("Cache-Control", "public, max-age=86400")
		hd.Set("ETag", `W/"`+w.etags["favicon.png"]+`"`) // as /static's
		http.ServeContent(rw, r, "", time.Time{}, bytes.NewReader(w.favicon))
	})
	mux.HandleFunc("GET /", home)
	return headers(http.NewCrossOriginProtection().Handler(w.guard(limitForms(gzipped(mux)))))
}

const maxForm = 64 << 10

// limitForms reads every posted form whole before its handler does, as Courant's smallForms: 64 KB at most, but a
// note's text (Add or Edit), which may be maxNote and more as a form encodes it, and an upload, the logo's too, and
// /mcp's JSON, which their handlers read themselves.
func limitForms(h http.Handler) http.Handler {
	return http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && !strings.HasPrefix(r.URL.Path, "/attach/") && r.URL.Path != "/settings/logo" && r.URL.Path != "/mcp" {
			limit := int64(maxForm)
			if r.URL.Path == "/add" || strings.HasPrefix(r.URL.Path, "/edit/") {
				limit = 6*maxNote + maxForm // a textarea's LF can travel as %0D%0A
			}
			r.Body = http.MaxBytesReader(rw, r.Body, limit)
			err := r.ParseForm()
			if err == nil {
				if err = r.ParseMultipartForm(limit); errors.Is(err, http.ErrNotMultipart) {
					err = nil
				}
			}
			if err == nil {
				_, err = io.Copy(io.Discard, r.Body)
			}
			_, tooLarge := errors.AsType[*http.MaxBytesError](err)
			switch {
			case tooLarge:
				http.Error(rw, "That form is too large.", http.StatusRequestEntityTooLarge)
				return
			case err != nil:
				http.Error(rw, "Bad form.", http.StatusBadRequest)
				return
			}
		}
		h.ServeHTTP(rw, r)
	})
}

// headers adds Courant's security headers to every response; the editor's page sets its own CSP (edit).
func headers(h http.Handler) http.Handler {
	return http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		hd := rw.Header()
		hd.Set("Content-Security-Policy", csp)
		hd.Set("Referrer-Policy", "same-origin")
		hd.Set("X-Content-Type-Options", "nosniff")
		hd.Set("Cross-Origin-Resource-Policy", "same-origin")
		hd.Set("Cross-Origin-Opener-Policy", "same-origin")
		if r.TLS != nil {
			hd.Set("Strict-Transport-Security", "max-age=31536000")
		}
		h.ServeHTTP(rw, r)
	})
}

// side fills in what the sidebar and the tabs show on every page: the notebooks with their sections and counts, the
// counts of Pinned, Due, Todo and Trash, and the tags.
func (w *web) side(p *page) []*note {
	notes, t := w.v.index()
	counts := t.inDir
	p.Total, p.PinnedN, p.OpenN, p.DueN = len(notes), t.pinned, t.open, t.due
	p.TrashN = w.v.trashCount()
	var books []book
	for _, d := range w.v.folderList() {
		parts := strings.Split(d, "/")
		b := book{Dir: d, Name: parts[len(parts)-1], Addr: folderAddr(d), Count: counts[d], On: d == p.Folder}
		switch len(parts) {
		case 1:
			books = append(books, b)
		case 2:
			if i := len(books) - 1; i >= 0 && books[i].Dir == parts[0] {
				if b.On || strings.HasPrefix(p.Folder, d+"/") {
					books[i].Open, b.On = true, true
				}
				books[i].Sections = append(books[i].Sections, b)
			}
		default: // deeper: its section's, as far as the sidebar goes
			if i := len(books) - 1; i >= 0 && b.On {
				books[i].Open = true
			}
		}
	}
	// The Inbox first, as the place new things land; the rest A to Z.
	slices.SortStableFunc(books, func(a, b book) int {
		return cmp.Compare(boolInt(b.Dir == inboxDir), boolInt(a.Dir == inboxDir))
	})
	for i := range books {
		if strings.HasPrefix(p.Folder, books[i].Dir+"/") && !books[i].Open {
			books[i].Open = true
		}
	}
	p.Books = books
	p.TagList = slices.Clone(t.tags)
	if p.Tags {
		if i, ok := slices.BinarySearchFunc(p.TagList, p.Tag, func(r tagRow, s string) int { return cmp.Compare(r.Name, s) }); ok {
			p.TagList[i].On = true
		}
	}
	p.NextChip, p.PrevChip = neighbors(p)
	return notes
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// neighbors are the lists either side of this one in the sidebar's order, for the keys K and J: All, the notebooks,
// then the tags, Pinned, Due, Todo and Trash. A section's page counts as its notebook's, a note's not at all.
func neighbors(p *page) (next, prev string) {
	order := []string{"/"}
	i := -1
	if p.All {
		i = 0
	}
	for _, b := range p.Books {
		if b.On || strings.HasPrefix(p.Folder, b.Dir+"/") {
			i = len(order)
		}
		order = append(order, b.Addr)
	}
	add := func(addr string, on bool) {
		if on {
			i = len(order)
		}
		order = append(order, addr)
	}
	for _, t := range p.TagList {
		add(t.Addr, t.On)
	}
	add("/pinned", p.Pinned)
	add("/due", p.Due)
	add("/todo", p.Todo)
	add("/trash", p.Trash)
	if i < 0 || p.Search || p.N != nil {
		return "", ""
	}
	if i+1 < len(order) {
		next = order[i+1]
	}
	if i > 0 {
		prev = order[i-1]
	}
	return next, prev
}

// keyOf is a note's path without .md: what an address and a form name it by.
func keyOf(p string) string { return strings.TrimSuffix(p, ".md") }

func noteAddr(p string) string { return "/n/" + escapePath(strings.TrimSuffix(p, path.Ext(p))) }

func editAddr(p string) string { return "/edit/" + escapePath(strings.TrimSuffix(p, path.Ext(p))) }

func folderAddr(d string) string {
	if d == "" {
		return "/"
	}
	return "/f/" + escapePath(d)
}

// lastName is a folder's own name, the last of its path.
func lastName(d string) string { return d[strings.LastIndexByte(d, '/')+1:] }

func (w *web) toCard(n *note) card {
	c := card{Key: keyOf(n.Path), Addr: noteAddr(n.Path), Title: n.Title, Mod: n.Mod.Unix(), Excerpt: n.Excerpt,
		Image: n.Image, Color: n.Color, Pinned: n.Pinned, Share: !n.Big && (n.Words > 0 || n.Image != "")}
	if n.Dir != "" {
		c.Where, c.WhereAt = lastName(n.Dir), folderAddr(n.Dir)
	}
	for _, t := range n.Tasks {
		if t.Done {
			c.Done++
		} else {
			c.Open++
		}
	}
	c.Due, c.Late = w.dueIn(n.Due)
	return c
}

// dueIn says when a date (YYYY-MM-DD) is, as a phrase goes on from "due": today, tomorrow, Jan 15, or Jan 15, 2028 when
// it's half a year away or more; and whether it has passed.
func (w *web) dueIn(date string) (words string, late bool) {
	d, err := time.Parse(time.DateOnly, date)
	if err != nil {
		return "", false
	}
	now := w.v.now()
	switch today := now.Format(time.DateOnly); {
	case date == today:
		return "today", false
	case date == now.AddDate(0, 0, 1).Format(time.DateOnly):
		return "tomorrow", false
	case d.Sub(now).Abs() < 183*24*time.Hour:
		return d.Format("Jan 2"), date < today
	default:
		return d.Format("Jan 2, 2006"), date < today
	}
}

// list is a list of notes as cards: All (the pinned first), a notebook or section (its notes and its sections'),
// Pinned, a tag's, and a search's; the last edited first, or by title where the browser chose that.
func (w *web) list(rw http.ResponseWriter, r *http.Request) {
	notes := w.v.all()
	p := page{Title: "All", Path: r.URL.Path, Here: r.URL.RequestURI(), List: listView(r), ByTitle: byTitle(r)}
	keep := func(*note) bool { return true }
	switch {
	case r.URL.Path == "/":
		p.All = true
	case r.URL.Path == "/pinned":
		p.Pinned, p.Title = true, "Pinned"
		keep = func(n *note) bool { return n.Pinned }
	case r.URL.Path == "/search":
		q := r.URL.Query()
		p.Search, p.Title, p.Query = true, "Search", strings.TrimSpace(q.Get("q"))
		if len(p.Query) > 200 {
			http.Error(rw, "Bad search.", http.StatusBadRequest)
			return
		}
		if d, ok := cleanDir(q.Get("folder")); ok && w.v.hasFolder(d) {
			p.Folder = d
		}
		p.Back = localPath(cmp.Or(q.Get("back"), "/"))
		p.Path = "/search?" + url.Values{"q": {p.Query}, "folder": {p.Folder}, "back": {p.Back}}.Encode()
		words := strings.Fields(strings.ToLower(p.Query))
		if len(words) == 0 {
			keep = func(*note) bool { return false }
			break
		}
		keep = func(n *note) bool { return found(n, words, p.Folder) }
	case strings.HasPrefix(r.URL.Path, "/tag/"):
		p.Tags, p.Tag = true, strings.ToLower(r.PathValue("tag"))
		p.Title = "#" + p.Tag
		p.Path = "/tag/" + escapePath(p.Tag)
		keep = func(n *note) bool {
			return hasTag(n, p.Tag)
		}
	default:
		d, ok := cleanDir(r.PathValue("dir"))
		if !ok || d == "" || !w.v.hasFolder(d) {
			home(rw, r)
			return
		}
		p.Folder, p.Title, p.NewIn = d, lastName(d), d
		p.Path = folderAddr(d)
		if up := dirOf(d); up != "" {
			p.Parent, p.Up = lastName(up), folderAddr(up)
		}
		keep = func(n *note) bool { return within(n.Path, d) }
	}
	w.side(&p)
	var shown []*note
	for _, n := range notes {
		if keep(n) {
			shown = append(shown, n)
		}
	}
	if p.ByTitle {
		slices.SortStableFunc(shown, func(a, b *note) int { return compareFold(a.Title, b.Title) })
	}
	if p.All {
		slices.SortStableFunc(shown, func(a, b *note) int { return cmp.Compare(boolInt(b.Pinned), boolInt(a.Pinned)) })
	}
	from, to, ok := p.paginate(rw, r, len(shown))
	if !ok {
		return
	}
	for _, n := range shown[from:to] {
		p.Cards = append(p.Cards, w.toCard(n))
	}
	if len(p.Cards) > 0 {
		rw.Header().Set("Content-Security-Policy", scriptCSP) // share.js
	}
	w.render(rw, r, "index", p)
}

// paginate is the page of count items the address asks for (?page=), from and to, with its pager; a page past the
// last (any number, however large) goes to the first, and ok is false.
func (p *page) paginate(rw http.ResponseWriter, r *http.Request, count int) (from, to int, ok bool) {
	p.Count = count
	pg, _ := strconv.Atoi(r.URL.Query().Get("page"))
	pg = max(pg, 1)
	if pg-1 > max(count-1, 0)/pageSize {
		http.Redirect(rw, r, p.Path, http.StatusFound)
		return 0, 0, false
	}
	from = (pg - 1) * pageSize
	to = from + min(pageSize, count-from)
	p.From, p.To = from+1, to
	if pg > 1 {
		p.Newer = pageAt(p.Path, pg-1)
	}
	if to < count {
		p.Older = pageAt(p.Path, pg+1)
	}
	return from, to, true
}

// found is whether a note is a search's: in folder (or anywhere, for ""), with every word, lower case, in its title or
// text, and every #tag among its tags. Search's page and Claude's search_notes both ask it.
func found(n *note, words []string, folder string) bool {
	if folder != "" && !within(n.Path, folder) {
		return false
	}
	for _, wd := range words {
		if t, ok := strings.CutPrefix(wd, "#"); ok && t != "" {
			if !hasTag(n, t) {
				return false
			}
		} else if !strings.Contains(n.Plain, wd) {
			return false
		}
	}
	return true
}

// hasTag is whether a note has tag t, or one under it (t/…).
func hasTag(n *note, t string) bool {
	return slices.ContainsFunc(n.Tags, func(x string) bool { return x == t || within(x, t) })
}

// within is whether a path (or tag) is under d: d/….
func within(p, d string) bool { return len(p) > len(d) && p[len(d)] == '/' && strings.HasPrefix(p, d) }

// pageAt is page n of a list.
func pageAt(path string, n int) string {
	if n <= 1 {
		return path
	}
	sep := "?"
	if strings.Contains(path, "?") {
		sep = "&"
	}
	return path + sep + "page=" + strconv.Itoa(n)
}

// noteFrom is the note an address names, or nil with the answer given: a note that isn't there goes home.
func (w *web) noteFrom(rw http.ResponseWriter, r *http.Request, value string) *note {
	p, ok := notePath(value)
	if !ok {
		home(rw, r)
		return nil
	}
	n := w.v.get(p)
	if n == nil {
		home(rw, r)
		return nil
	}
	return n
}

func (w *web) view(n *note) *noteView {
	key := keyOf(n.Path)
	nv := &noteView{note: n, Key: key, Addr: noteAddr(n.Path), EditAddr: editAddr(n.Path),
		AttachAddr: "/attach/" + escapePath(key), FileBase: "/file/"}
	if n.Dir != "" {
		nv.FileBase += escapePath(n.Dir) + "/"
	}
	for _, t := range n.Tags {
		nv.TagRows = append(nv.TagRows, tagRow{Name: t, Addr: "/tag/" + escapePath(t)})
	}
	for _, t := range n.Tasks {
		if !t.Done {
			nv.Open++
		}
	}
	nv.DueIn, nv.Late = w.dueIn(n.Due)
	return nv
}

// show is a note's page, rendered; an address under a note's folder that's a file (a picture an HTML <img> in a
// note links relatively) is that file.
func (w *web) show(rw http.ResponseWriter, r *http.Request) {
	var n *note
	if p, ok := notePath(r.PathValue("note")); ok {
		n = w.v.get(p)
	}
	if n == nil {
		// Raw HTML in a note can hold a relative address the link fixer never sees: serve the file it names, if it's
		// there, or go to the note, named with its .md.
		if p := r.PathValue("note"); isNote(path.Base(p)) && w.v.get(p) != nil {
			to := noteAddr(p)
			if q := r.URL.RawQuery; q != "" {
				to += "?" + q
			}
			http.Redirect(rw, r, to, http.StatusSeeOther)
		} else if !w.serveFile(rw, r, p) {
			home(rw, r)
		}
		return
	}
	pg := page{Title: n.Title, Path: noteAddr(n.Path), Here: r.URL.RequestURI(), Folder: n.Dir} // the trail: its title alone
	pg.Back = localPath(cmp.Or(r.URL.Query().Get("back"), folderAddr(n.Dir)))
	if pg.Back == pg.Path {
		pg.Back = folderAddr(n.Dir)
	}
	w.side(&pg)
	pg.N = w.view(n)
	if !n.Big { // a big one's page says so, and no more
		b, err := w.v.readFile(n.Path)
		if err != nil {
			w.fail(rw, err)
			return
		}
		pg.Ver = version(b)
		_, body := splitFront(string(b))
		pg.Doc = render([]byte(body), n.Dir, w.v.exists)
		if pg.Doc != "" { // share.js, for its Share: an empty note has none, and runs no script
			rw.Header().Set("Content-Security-Policy", scriptCSP)
		}
	}
	w.render(rw, r, "note", pg)
}

// didSay is what a page says after a change came back to it (did=), and didWrong what went wrong: the words are
// here, never in the address, which can only name them.
var (
	didSay = map[string]string{"moved": "Moved.", "renamed": "Renamed.", "restored": "Restored from the Trash.",
		"colored": "Color changed.", "pinned": "Pinned.", "purged": "Deleted for good.", "added": "Added.",
		"removed": "Removed.", "trashed": "Moved to the Trash.", "due": "Due date set.",
		"undue": "Due date removed."}
	didWrong = map[string]string{"conflict": "This note changed since its page was opened. Here it is as it is now."}
)

// edit is a note's editor: its text in a form that saves it, which the editor's script (editor.js) turns into one
// that shows it rendered as it's typed, and saves by itself. Without the script it's the form, with its Save.
func (w *web) edit(rw http.ResponseWriter, r *http.Request) {
	n := w.noteFrom(rw, r, r.PathValue("note"))
	if n == nil {
		return
	}
	if n.Big { // not read, so not edited here: its page says why
		http.Redirect(rw, r, noteAddr(n.Path), http.StatusSeeOther)
		return
	}
	text, ver, err := w.v.text(n.Path)
	if err != nil {
		w.fail(rw, err)
		return
	}
	w.editPage(rw, r, n, text, ver, "", http.StatusOK)
}

func (w *web) editPage(rw http.ResponseWriter, r *http.Request, n *note, text, ver, problem string, status int) {
	p := page{Title: n.Title, Path: editAddr(n.Path), Here: editAddr(n.Path), Folder: n.Dir, Text: text, Ver: ver,
		Back: noteAddr(n.Path), Err: problem, Colors: colors} // the trail: its title alone, as on its page
	w.side(&p)
	p.N = w.view(n)
	p.Folders = w.folderOpts(n.Dir)
	var b [16]byte
	rand.Read(b[:])
	p.Nonce = base64.RawStdEncoding.EncodeToString(b[:])
	rw.Header().Set("Content-Security-Policy", fmt.Sprintf(editCSP, p.Nonce))
	w.renderStatus(rw, r, "edit", p, status)
}

// folderOpts are the notebooks and sections to choose from, on chosen.
func (w *web) folderOpts(on string) []folderOpt {
	opts := []folderOpt{{Dir: "", Label: "No notebook", On: on == ""}}
	for _, d := range w.v.folderList() {
		opts = append(opts, folderOpt{Dir: d, Label: strings.ReplaceAll(d, "/", " › "), On: d == on})
	}
	return opts
}

// save writes the editor's text, if the note is still as it was opened (ver). The script's saves (X-Cahier-Save)
// get JSON: the new version, or 409 and why; the form's go on to the note, or back to the editor with what happened.
func (w *web) save(rw http.ResponseWriter, r *http.Request) {
	auto := r.Header.Get("X-Cahier-Save") == "1"
	p, ok := notePath(r.PathValue("note"))
	if !ok {
		http.Error(rw, "Bad note.", http.StatusBadRequest)
		return
	}
	text := strings.ReplaceAll(r.PostFormValue("text"), "\r\n", "\n")
	ver, err := w.v.save(p, text, r.PostFormValue("ver"))
	var ve vaultError
	if auto {
		rw.Header().Set("Content-Type", "application/json")
		rw.Header().Set("Cache-Control", "no-store")
		switch {
		case err == nil:
			json.NewEncoder(rw).Encode(map[string]string{"ver": ver})
		case errors.Is(err, errConflict):
			rw.WriteHeader(http.StatusConflict)
			json.NewEncoder(rw).Encode(map[string]string{"error": "This note changed elsewhere since you opened it, so it isn't saved here. Copy what you typed, then reload."})
		case errors.Is(err, errNotFound):
			rw.WriteHeader(http.StatusNotFound)
			json.NewEncoder(rw).Encode(map[string]string{"error": "This note isn't there anymore: it was moved or removed elsewhere."})
		case errors.As(err, &ve):
			rw.WriteHeader(http.StatusUnprocessableEntity)
			json.NewEncoder(rw).Encode(map[string]string{"error": ve.Error()})
		default:
			log.Print(err)
			rw.WriteHeader(http.StatusInternalServerError)
			json.NewEncoder(rw).Encode(map[string]string{"error": "Not saved: something went wrong; the log has the details."})
		}
		return
	}
	switch {
	case err == nil:
		http.Redirect(rw, r, noteAddr(p), http.StatusSeeOther)
	case errors.Is(err, errConflict):
		n := w.v.get(p)
		if n == nil {
			home(rw, r)
			return
		}
		_, cur, terr := w.v.text(p)
		if terr != nil {
			w.fail(rw, terr)
			return
		}
		w.editPage(rw, r, n, text, cur, "This note changed elsewhere since you opened it. What you typed is below: saving it now replaces the other change.", http.StatusConflict)
	case errors.Is(err, errNotFound):
		home(rw, r)
	case errors.As(err, &ve):
		if n := w.v.get(p); n != nil {
			w.editPage(rw, r, n, text, r.PostFormValue("ver"), ve.Error(), http.StatusUnprocessableEntity)
		} else {
			http.Error(rw, ve.Error(), http.StatusUnprocessableEntity)
		}
	default:
		w.fail(rw, err)
	}
}

// attach keeps a file dropped or pasted into the editor in the note's attachments folder, and answers with the
// link the editor puts in the text.
func (w *web) attach(rw http.ResponseWriter, r *http.Request) {
	p, ok := notePath(r.PathValue("note"))
	rw.Header().Set("Content-Type", "application/json")
	answer := func(status int, msg string) {
		rw.WriteHeader(status)
		json.NewEncoder(rw).Encode(map[string]string{"error": msg})
	}
	if !ok {
		answer(http.StatusBadRequest, "Bad note.")
		return
	}
	r.Body = http.MaxBytesReader(rw, r.Body, maxAttach+maxForm)
	mr, err := r.MultipartReader()
	if err != nil {
		answer(http.StatusBadRequest, "Bad upload.")
		return
	}
	for {
		part, err := mr.NextPart()
		if err != nil {
			answer(http.StatusBadRequest, "Bad upload.")
			return
		}
		if part.FormName() != "file" {
			continue
		}
		link, err := w.v.attach(p, part.FileName(), part)
		if err != nil {
			var ve vaultError
			if errors.As(err, &ve) {
				answer(http.StatusUnprocessableEntity, ve.Error())
				return
			}
			if _, big := errors.AsType[*http.MaxBytesError](err); big {
				answer(http.StatusRequestEntityTooLarge, fmt.Sprintf("Not added: that file is too large (over %d MB).", maxAttach>>20))
				return
			}
			log.Print(err)
			answer(http.StatusInternalServerError, "Not added: something went wrong; the log has the details.")
			return
		}
		ct := part.Header.Get("Content-Type")
		json.NewEncoder(rw).Encode(map[string]any{"link": escapePath(link),
			"image": strings.HasPrefix(ct, "image/"), "name": path.Base(link)})
		return
	}
}

// file serves a note's picture or attachment.
func (w *web) file(rw http.ResponseWriter, r *http.Request) {
	if !w.serveFile(rw, r, r.PathValue("file")) {
		http.NotFound(rw, r)
	}
}

func (w *web) serveFile(rw http.ResponseWriter, r *http.Request, p string) bool {
	f, info, err := w.v.open(p)
	if err != nil {
		return false
	}
	defer f.Close()
	// What a note holds is the user's, but shown here as a file it mustn't become a page of Cahier's: an SVG or HTML
	// file opened on its own would run as one. Pictures show inline; everything else downloads.
	// Its type is set here, never read from the file or the system's list (OpenWrt has none): a script or a page
	// stays a download, which no page of Cahier's can then run as one either.
	typ, ok := inlineTypes[strings.ToLower(path.Ext(p))]
	if !ok {
		typ = "application/octet-stream"
		rw.Header().Set("Content-Disposition", "attachment")
	}
	rw.Header().Set("Content-Type", typ)
	rw.Header().Set("Content-Security-Policy", "default-src 'none'; img-src 'self'; style-src 'unsafe-inline'; sandbox; frame-ancestors 'none'")
	rw.Header().Set("Cache-Control", "private, max-age=0")
	http.ServeContent(rw, r, path.Base(p), info.ModTime(), f)
	return true
}

// inlineTypes are the files a note's link shows in the browser, and their types; any other downloads.
var inlineTypes = map[string]string{
	".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".gif": "image/gif", ".webp": "image/webp",
	".avif": "image/avif", ".heic": "image/heic", ".bmp": "image/bmp", ".ico": "image/x-icon", ".pdf": "application/pdf",
	".mp3": "audio/mpeg", ".m4a": "audio/mp4", ".mp4": "video/mp4", ".mov": "video/quicktime",
	".txt": "text/plain; charset=utf-8",
}

// newNote makes an empty note in the folder the list was in (none: the Inbox) and opens it in the editor.
func (w *web) newNote(rw http.ResponseWriter, r *http.Request) {
	d, ok := cleanDir(r.PostFormValue("folder"))
	if !ok {
		http.Error(rw, "Bad form.", http.StatusBadRequest)
		return
	}
	if d == "" || !w.v.hasFolder(d) {
		d = inboxDir
	}
	p, err := w.v.create(d, untitled, "")
	if err != nil {
		w.fail(rw, err)
		return
	}
	http.Redirect(rw, r, editAddr(p)+"?new=1", http.StatusSeeOther)
}

// tick turns one checkbox of a note over, from its page or Todo, if the note is as that page had it (ver).
func (w *web) tick(rw http.ResponseWriter, r *http.Request) {
	p, ok := notePath(r.PostFormValue("note"))
	n, err := strconv.Atoi(r.PostFormValue("task"))
	if !ok || err != nil || n < 0 {
		http.Error(rw, "Bad form.", http.StatusBadRequest)
		return
	}
	to := localPath(cmp.Or(r.PostFormValue("back"), noteAddr(p)))
	err = w.v.change(p, r.PostFormValue("ver"), func(s string) (string, error) {
		t, ok := tick(s, n)
		if !ok {
			return s, errConflict
		}
		return t, nil
	})
	switch {
	case err == nil:
		http.Redirect(rw, r, to, http.StatusSeeOther)
	case errors.Is(err, errConflict):
		http.Redirect(rw, r, withQuery(to, "did", "conflict"), http.StatusSeeOther)
	case errors.Is(err, errNotFound):
		home(rw, r)
	default:
		w.fail(rw, err)
	}
}

// withQuery adds key=value to a local address's query.
func withQuery(addr, key, value string) string {
	u, err := url.Parse(addr)
	if err != nil {
		return addr
	}
	q := u.Query()
	q.Set(key, value)
	u.RawQuery = q.Encode()
	return localPath(u.String()) // a path that only decoded to //host is one again now: made local once more
}

// pin pins a note (on=1) or lets it go (on=0): pinned: true in its front matter.
func (w *web) pin(rw http.ResponseWriter, r *http.Request) {
	p, ok := notePath(r.PostFormValue("note"))
	on := r.PostFormValue("on")
	if !ok || on != "0" && on != "1" {
		http.Error(rw, "Bad form.", http.StatusBadRequest)
		return
	}
	err := w.v.change(p, "", func(s string) (string, error) {
		if on == "1" {
			return setFront(s, "pinned", "true"), nil
		}
		return setFront(s, "pinned", ""), nil
	})
	if errors.Is(err, errNotFound) {
		home(rw, r)
		return
	}
	if err != nil {
		w.fail(rw, err)
		return
	}
	http.Redirect(rw, r, localPath(cmp.Or(r.PostFormValue("back"), noteAddr(p))), http.StatusSeeOther)
}

// color gives a note's card a color, or none.
func (w *web) color(rw http.ResponseWriter, r *http.Request) {
	p, ok := notePath(r.PostFormValue("note"))
	c := r.PostFormValue("color")
	if !ok || c != "" && !slices.Contains(colors, c) {
		http.Error(rw, "Bad form.", http.StatusBadRequest)
		return
	}
	err := w.v.change(p, "", func(s string) (string, error) { return setFront(s, "color", c), nil })
	if errors.Is(err, errNotFound) {
		home(rw, r)
		return
	}
	if err != nil {
		w.fail(rw, err)
		return
	}
	http.Redirect(rw, r, editAddr(p)+"?did=colored", http.StatusSeeOther)
}

// move gives a note another title, notebook or due date, or all, from its editor's Note card.
func (w *web) move(rw http.ResponseWriter, r *http.Request) {
	p, ok := notePath(r.PostFormValue("note"))
	d, dok := cleanDir(r.PostFormValue("folder"))
	due := r.PostFormValue("due") // "" for none
	if !ok || !dok || due != "" && dueDate(due) != due {
		http.Error(rw, "Bad form.", http.StatusBadRequest)
		return
	}
	n := w.v.get(p)
	if n == nil {
		home(rw, r)
		return
	}
	title := strings.TrimSpace(r.PostFormValue("title"))
	var edit *dueEdit
	was := r.PostFormValue("wasDue") // the date the form opened with; a form of before it had one can't tell
	if r.PostForm.Has("due") && !r.PostForm.Has("wasDue") {
		http.Redirect(rw, r, editAddr(p)+"?did=conflict", http.StatusSeeOther)
		return
	}
	if due != was && r.PostForm.Has("due") {
		edit = &dueEdit{was, due}
	}
	to, err := w.v.relocateWithDue(p, d, title, edit)
	var ve vaultError
	switch {
	case errors.Is(err, errConflict):
		http.Redirect(rw, r, editAddr(p)+"?did=conflict", http.StatusSeeOther)
		return
	case errors.As(err, &ve):
		text, ver, terr := w.v.text(p)
		if terr != nil {
			w.fail(rw, terr)
			return
		}
		w.editPage(rw, r, n, text, ver, ve.Error(), http.StatusUnprocessableEntity)
		return
	case err != nil:
		w.fail(rw, err)
		return
	}
	did := ""
	switch {
	case dirOf(to) != n.Dir:
		did = "moved"
	case to != n.Path:
		did = "renamed"
	case edit != nil && due == "":
		did = "undue"
	case edit != nil:
		did = "due"
	}
	addr := noteAddr(to)
	if did != "" {
		addr += "?did=" + did
	}
	http.Redirect(rw, r, addr, http.StatusSeeOther)
}

// formNote is the note a form names (note=), or false with the answer given.
func formNote(rw http.ResponseWriter, r *http.Request) (string, bool) {
	p, ok := notePath(r.PostFormValue("note"))
	if !ok {
		http.Error(rw, "Bad form.", http.StatusBadRequest)
	}
	return p, ok
}

// remove moves a note to the Trash, and goes back to its folder, saying so.
func (w *web) remove(rw http.ResponseWriter, r *http.Request) {
	p, ok := formNote(rw, r)
	if !ok {
		return
	}
	if _, err := w.v.toTrash(p); err != nil && !errors.Is(err, errNotFound) {
		w.fail(rw, err)
		return
	}
	to := folderAddr(dirOf(p))
	http.Redirect(rw, r, withQuery(to, "did", "trashed"), http.StatusSeeOther)
}

// todo is every checkbox not ticked yet, by note, the last edited first.
func (w *web) todo(rw http.ResponseWriter, r *http.Request) {
	p := page{Title: "Todo", Path: "/todo", Here: r.URL.RequestURI(), Todo: true}
	notes := w.side(&p)
	from, to, ok := p.paginate(rw, r, p.OpenN)
	if !ok {
		return
	}
	i := 0
	for _, n := range notes {
		var open []task
		for _, t := range n.Tasks {
			if t.Done {
				continue
			}
			if i >= from {
				open = append(open, t)
			}
			i++
			if i == to {
				break
			}
		}
		if len(open) > 0 {
			p.Groups = append(p.Groups, todoGroup{ID: "t" + strconv.Itoa(len(p.Groups)), Note: w.toCard(n), Ver: n.Ver, Tasks: open})
		}
		if i == to {
			break
		}
	}
	w.render(rw, r, "todo", p)
}

// due is every note with a due date, by that date, in four cards: Overdue, Today, Next 7 days and Later.
func (w *web) due(rw http.ResponseWriter, r *http.Request) {
	p := page{Title: "Due", Path: "/due", Here: r.URL.RequestURI(), Due: true}
	notes := dueFirst(w.side(&p))
	from, to, ok := p.paginate(rw, r, len(notes))
	if !ok {
		return
	}
	now := w.v.now()
	today, week := now.Format(time.DateOnly), now.AddDate(0, 0, 7).Format(time.DateOnly)
	for _, n := range notes[from:to] {
		name := "Later"
		switch {
		case n.Due < today:
			name = "Overdue"
		case n.Due == today:
			name = "Today"
		case n.Due <= week:
			name = "Next 7 days"
		}
		if i := len(p.Dues) - 1; i < 0 || p.Dues[i].Name != name {
			p.Dues = append(p.Dues, dueGroup{Name: name, Late: n.Due < today})
		}
		g := &p.Dues[len(p.Dues)-1]
		g.Notes = append(g.Notes, dueNote{card: w.toCard(n), Date: n.Due})
	}
	w.render(rw, r, "due", p)
}

// dueFirst is the notes with a due date, the earliest first; those of one day stay in the order given.
func dueFirst(all []*note) []*note {
	var notes []*note
	for _, n := range all {
		if n.Due != "" {
			notes = append(notes, n)
		}
	}
	slices.SortStableFunc(notes, func(a, b *note) int { return cmp.Compare(a.Due, b.Due) })
	return notes
}

// undue takes a note's due date off, ticked in Due, if it's still the date that page had (was).
func (w *web) undue(rw http.ResponseWriter, r *http.Request) {
	p, ok := formNote(rw, r)
	if !ok {
		return
	}
	was := r.FormValue("was")
	err := w.v.change(p, "", func(s string) (string, error) {
		front, _ := splitFront(s)
		if d := parseFront(front).due; d == "" || d != was {
			return s, errConflict
		}
		return setFront(s, "due", ""), nil
	})
	to := localPath(cmp.Or(r.PostFormValue("back"), "/due"))
	switch {
	case err == nil:
		http.Redirect(rw, r, withQuery(to, "did", "undue"), http.StatusSeeOther)
	case errors.Is(err, errConflict), errors.Is(err, errNotFound):
		http.Redirect(rw, r, withQuery(to, "did", "conflict"), http.StatusSeeOther)
	default:
		w.fail(rw, err)
	}
}

// trash lists the notes in the Trash, the last removed first, with how long each stays.
func (w *web) trash(rw http.ResponseWriter, r *http.Request) {
	p := page{Title: "Trash", Path: "/trash", Here: "/trash", Trash: true}
	w.side(&p)
	now := time.Now()
	for _, t := range w.v.trashList() {
		left := trashFor - now.Sub(t.Since)
		days := int(left.Hours()/24) + 1
		s := strconv.Itoa(days) + " days left"
		if days <= 1 {
			s = "Goes today"
		}
		p.Trashed = append(p.Trashed, trashRow{trashed: t, Key: keyOf(t.Path), Left: s})
	}
	if c := w.v.binContents(); len(p.Trashed) == 0 && c.Sum != "" {
		p.BinKept = binWords(0, c.Notebooks, c.Sections)
	}
	w.render(rw, r, "trash", p)
}

func (w *web) restore(rw http.ResponseWriter, r *http.Request) {
	p, ok := formNote(rw, r)
	if !ok {
		return
	}
	to, err := w.v.restore(p)
	if errors.Is(err, errNotFound) {
		http.Redirect(rw, r, "/trash", http.StatusSeeOther)
		return
	}
	if err != nil {
		w.fail(rw, err)
		return
	}
	http.Redirect(rw, r, noteAddr(to)+"?did=restored", http.StatusSeeOther)
}

func (w *web) purge(rw http.ResponseWriter, r *http.Request) {
	p, ok := formNote(rw, r)
	if !ok {
		return
	}
	if err := w.v.purge(p); err != nil {
		w.fail(rw, err)
		return
	}
	http.Redirect(rw, r, "/trash?did=purged", http.StatusSeeOther)
}

// emptyAsk asks before the Trash is emptied: the one change that can't be undone gets a page of its own, as no script
// asks. It says all the Trash holds, and the sum of it goes with the answer, so what's emptied is what was shown.
func (w *web) emptyAsk(rw http.ResponseWriter, r *http.Request) {
	c := w.v.binContents()
	if c.Sum == "" {
		http.Redirect(rw, r, "/trash", http.StatusSeeOther)
		return
	}
	p := page{Title: "Empty the Trash", Parent: "Trash", Up: "/trash", Path: "/trash", Here: "/trash/empty", Trash: true,
		BinSum: c.Sum, BinWhat: "It holds " + binWords(c.Notes(), c.Notebooks, c.Sections)}
	if c.Notebooks+c.Sections > 0 {
		p.BinWhat += ", with the pictures and files in them"
	}
	if r.URL.Query().Has("changed") {
		p.Err = "The Trash changed since you were asked, so nothing was deleted: this is what it holds now."
	}
	w.side(&p)
	w.render(rw, r, "empty", p)
}

func (w *web) emptyTrash(rw http.ResponseWriter, r *http.Request) {
	sum := r.PostFormValue("sum")
	if len(sum) != 64 {
		http.Error(rw, "Bad form.", http.StatusBadRequest)
		return
	}
	done, err := w.v.empty(sum)
	switch {
	case err != nil:
		w.fail(rw, err)
	case !done:
		http.Redirect(rw, r, "/trash/empty?changed", http.StatusSeeOther)
	default:
		http.Redirect(rw, r, "/trash?did=purged", http.StatusSeeOther)
	}
}

// binWords says what the Trash holds, such as "3 notes, 1 removed notebook and 1 removed section".
func binWords(notes, notebooks, sections int) string {
	var parts []string
	for _, n := range []struct {
		n         int
		one, many string
	}{{notes, "note", "notes"}, {notebooks, "removed notebook", "removed notebooks"}, {sections, "removed section", "removed sections"}} {
		if n.n == 1 {
			parts = append(parts, "1 "+n.one)
		} else if n.n > 1 {
			parts = append(parts, strconv.Itoa(n.n)+" "+n.many)
		}
	}
	if len(parts) < 2 {
		return strings.Join(parts, "")
	}
	return strings.Join(parts[:len(parts)-1], ", ") + " and " + parts[len(parts)-1]
}

// notebooks is the page to add, rename and remove notebooks and their sections, from Settings.
func (w *web) notebooks(rw http.ResponseWriter, r *http.Request) {
	p := page{Title: "Notebooks", Parent: "Settings", Up: "/settings", Path: "/notebooks", Here: "/notebooks",
		Settings: true, Back: "/settings"}
	w.side(&p)
	q := r.URL.Query()
	p.Query = q.Get("open") // the notebook to show open
	if e, ok := bookErrors[q.Get("err")]; ok {
		p.Err = e.Error()
	}
	w.render(rw, r, "notebooks", p)
}

// bookErrors are the notebook problems a redirect names by code, never by text: an address can't put words on the page.
var bookErrors = map[string]vaultError{"name": errBadName, "taken": errTaken, "full": errNotEmpty, "gone": errNotFound}

func bookError(err error) string {
	for k, e := range bookErrors {
		if errors.Is(err, e) {
			return k
		}
	}
	return ""
}

func (w *web) bookAnswer(rw http.ResponseWriter, r *http.Request, open, did string, err error) {
	q := url.Values{}
	if open != "" {
		q.Set("open", open)
	}
	switch {
	case err != nil && bookError(err) != "":
		q.Set("err", bookError(err))
	case err != nil:
		w.fail(rw, err)
		return
	default:
		q.Set("did", did)
	}
	http.Redirect(rw, r, "/notebooks?"+q.Encode(), http.StatusSeeOther)
}

func (w *web) addBook(rw http.ResponseWriter, r *http.Request) {
	parent := r.PostFormValue("parent")
	d, err := w.v.mkdir(parent, r.PostFormValue("name"))
	open := strings.Split(cmp.Or(parent, d), "/")[0]
	w.bookAnswer(rw, r, open, "added", err)
}

func (w *web) renameBook(rw http.ResponseWriter, r *http.Request) {
	d, err := w.v.renameDir(r.PostFormValue("dir"), r.PostFormValue("name"))
	w.bookAnswer(rw, r, strings.Split(d, "/")[0], "renamed", err)
}

func (w *web) removeBook(rw http.ResponseWriter, r *http.Request) {
	dir := r.PostFormValue("dir")
	err := w.v.removeDir(dir)
	open := ""
	if err != nil || strings.Contains(dir, "/") {
		open = strings.Split(dir, "/")[0]
	}
	w.bookAnswer(rw, r, open, "removed", err)
}

// settings is the Settings page: the notes in numbers and the way to the notebooks, View, Sort, Appearance, the Logo,
// Security, Claude and the keys.
func (w *web) settings(rw http.ResponseWriter, r *http.Request) {
	p, err := w.settingsPage(r)
	if err != nil {
		w.fail(rw, err)
		return
	}
	w.render(rw, r, "settings", p)
}

// settingsPage is what Settings shows.
func (w *web) settingsPage(r *http.Request) (page, error) {
	p := page{Title: "Settings", Path: "/settings", List: listView(r), ByTitle: byTitle(r), Settings: true, Here: r.URL.RequestURI(), Back: "/"}
	if r.URL.Query().Has("back") {
		p.Back = localPath(r.URL.Query().Get("back"))
	}
	// What went wrong with the logo, or came of the password, said once: the forms come back without it.
	if q := r.URL.Query(); q.Has("pw") || q.Has("err") {
		p.LogoErr = logoErrs[q.Get("err")]
		p.Sec.Note, p.Sec.Err = pwMessage(q.Get("pw"), q.Get("n"))
		q.Del("err")
		q.Del("pw")
		q.Del("n")
		p.Here = "/settings"
		if len(q) > 0 {
			p.Here += "?" + q.Encode()
		}
	}
	if w.auth != nil {
		p.Sec.On = true
		_, id, err := w.auth.current()
		if err != nil {
			return p, err
		}
		p.Sec.Browsers = w.auth.ss.count(id, w.auth.now())
	}
	if w.logo != nil {
		p.LogoCard = true
		if s := w.logo.get(); s.File != "" {
			p.LogoV, p.LogoOn, p.LogoIs = "/logo?v="+s.V, !logoHidden(r), logoKind(s)
		}
	}
	if w.key != nil {
		p.Claude.On = true
		has, made, used := w.key.state()
		p.Claude.Has, p.Claude.Made = has, made.Unix()
		if !used.IsZero() {
			p.Claude.Used = used.Unix()
		}
		if r.URL.Query().Get("claude") == "removed" {
			p.Claude.Note = "The key is removed: Claude can't reach your notes until you make a new one."
		}
	}
	notes := w.v.all()
	w.side(&p)
	p.Stats.Notes, p.Stats.Open = len(notes), p.OpenN
	p.Stats.Books = len(p.Books)
	for _, n := range notes {
		p.Stats.Words += n.Words
		p.Stats.Bytes += n.Size
	}
	return p, nil
}

// setClaude makes Claude's access key, which Settings then shows this once, or removes it.
func (w *web) setClaude(rw http.ResponseWriter, r *http.Request) {
	switch r.PostFormValue("do") {
	case "make":
		key, err := w.key.make()
		if err != nil {
			w.fail(rw, err)
			return
		}
		log.Print("Claude's access key made in Settings")
		r.URL.RawQuery = ""
		p, err := w.settingsPage(r)
		if err != nil {
			w.fail(rw, err)
			return
		}
		p.Here, p.Claude.New = "/settings", key
		rw.Header().Set("Cache-Control", "no-store")
		w.render(rw, r, "settings", p)
	case "remove":
		if err := w.key.remove(); err != nil {
			w.fail(rw, err)
			return
		}
		log.Print("Claude's access key removed in Settings")
		http.Redirect(rw, r, "/settings?claude=removed#claude", http.StatusSeeOther)
	default:
		http.Error(rw, "Bad form.", http.StatusBadRequest)
	}
}

func (w *web) setTheme(rw http.ResponseWriter, r *http.Request) {
	switch v := r.FormValue("theme"); v {
	case "light", "dark":
		w.setChoice(rw, r, "theme", v)
	case "system":
		w.setChoice(rw, r, "theme", "")
	default:
		http.Error(rw, "Bad form.", http.StatusBadRequest)
		return
	}
	http.Redirect(rw, r, toSettings(r), http.StatusSeeOther)
}

func (w *web) setView(rw http.ResponseWriter, r *http.Request) {
	switch r.FormValue("view") {
	case "list":
		w.setChoice(rw, r, "view", "list")
	case "cards":
		w.setChoice(rw, r, "view", "")
	default:
		http.Error(rw, "Bad form.", http.StatusBadRequest)
		return
	}
	http.Redirect(rw, r, toSettings(r), http.StatusSeeOther)
}

func (w *web) setSort(rw http.ResponseWriter, r *http.Request) {
	switch r.FormValue("sort") {
	case "title":
		w.setChoice(rw, r, "sort", "title")
	case "date":
		w.setChoice(rw, r, "sort", "")
	default:
		http.Error(rw, "Bad form.", http.StatusBadRequest)
		return
	}
	http.Redirect(rw, r, toSettings(r), http.StatusSeeOther)
}

func toSettings(r *http.Request) string {
	if r.Form.Has("back") {
		return back(r)
	}
	return "/settings"
}

// logoDone goes back to Settings after a logo's form, with the code of what went wrong (logoErrs), or "": in the address
// as ?err=…, so a reload doesn't send the file again.
func (w *web) logoDone(rw http.ResponseWriter, r *http.Request, code string) {
	http.Redirect(rw, r, logoBack(r, code), http.StatusSeeOther)
}

// logoBack is where a logo form goes back to: Settings as it was opened, at the Logo card, with what went wrong
// (logoErrs) when something did.
func logoBack(r *http.Request, code string) string {
	u, err := url.Parse(toSettings(r))
	if err != nil {
		u = &url.URL{Path: "/settings"}
	}
	if code != "" {
		q := u.Query()
		q.Set("err", code)
		u.RawQuery = q.Encode()
	}
	u.Fragment = "logo"
	return localPath(u.String()) // parsed and written again, /%2F… can come out as //…
}

// logoHidden is the browser's Show or Hide for the logo: hidden while its cookie says so; shown, the default, without.
func logoHidden(r *http.Request) bool {
	c, err := r.Cookie("logo")
	return err == nil && c.Value == "hide"
}

func listView(r *http.Request) bool {
	c, err := r.Cookie("view")
	return err == nil && c.Value == "list"
}

// byTitle is the browser's Sort choice: true to have the lists by title, false for the last edited first.
func byTitle(r *http.Request) bool {
	c, err := r.Cookie("sort")
	return err == nil && c.Value == "title"
}

func (w *web) setChoice(rw http.ResponseWriter, r *http.Request, name, value string) {
	c := &http.Cookie{Name: name, Value: value, Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode,
		Secure: w.secureCookies || r.TLS != nil, MaxAge: 10 * 365 * 24 * 60 * 60}
	if value == "" {
		c.MaxAge = -1
	}
	http.SetCookie(rw, c)
}

// theme is the browser's Appearance choice: "light", "dark", or "" to follow the system.
func theme(r *http.Request) string {
	if c, err := r.Cookie("theme"); err == nil && (c.Value == "light" || c.Value == "dark") {
		return c.Value
	}
	return ""
}

// home answers an address that leads nowhere with All; temporary, so a browser doesn't keep it.
func home(rw http.ResponseWriter, r *http.Request) { http.Redirect(rw, r, "/", http.StatusFound) }

// back is the form's own page to return to; anything that isn't a local path becomes "/".
func back(r *http.Request) string { return localPath(r.FormValue("back")) }

// localPath is v if it is an address on this site, else "/": also for the sign-in's way on (next).
func localPath(v string) string {
	if !strings.HasPrefix(v, "/") || strings.HasPrefix(v, "//") || strings.ContainsAny(v, "\\\t\r\n") {
		return "/"
	}
	return v
}

func (w *web) render(rw http.ResponseWriter, r *http.Request, name string, p page) {
	w.renderStatus(rw, r, name, p, http.StatusOK)
}

func (w *web) renderStatus(rw http.ResponseWriter, r *http.Request, name string, p page, status int) {
	p.V, p.Theme = w.assetHash, theme(r)
	if w.logo != nil && !logoHidden(r) { // the sidebar's logo, unless this browser hides it
		if s := w.logo.get(); s.File != "" {
			p.Logo = "/logo?v=" + s.V
		}
	}
	if p.Here == "" {
		p.Here = r.URL.RequestURI()
	}
	if p.Note == "" && p.Err == "" {
		did := r.URL.Query().Get("did")
		p.Note, p.Err = didSay[did], didWrong[did]
	}
	var buf *bytes.Buffer
	select {
	case buf = <-pageBufs:
		buf.Reset()
	default:
		buf = new(bytes.Buffer)
	}
	defer func() {
		select {
		case pageBufs <- buf:
		default:
		}
	}()
	if err := w.tpl.ExecuteTemplate(buf, name, p); err != nil {
		w.fail(rw, err)
		return
	}
	rw.Header().Set("Content-Type", "text/html; charset=utf-8")
	rw.Header().Set("Cache-Control", "no-store")
	rw.WriteHeader(status)
	rw.Write(buf.Bytes())
}

// pageBufs keeps a few pages' buffers, grown to a page's size, for the next pages.
var pageBufs = make(chan *bytes.Buffer, 4)

func (w *web) fail(rw http.ResponseWriter, err error) {
	log.Print(err)
	http.Error(rw, "Something went wrong; the log has the details.", http.StatusInternalServerError)
}

// age is how long ago, as Courant writes it: now, 5m, 3h, 2d, then the date.
func age(unix int64) string {
	d := time.Since(time.Unix(unix, 0))
	switch {
	case d < time.Minute:
		return "now"
	case d < time.Hour:
		return fmt.Sprintf("%dm", d/time.Minute)
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh", d/time.Hour)
	case d < 7*24*time.Hour:
		return fmt.Sprintf("%dd", d/(24*time.Hour))
	case d < 183*24*time.Hour:
		return time.Unix(unix, 0).Format("Jan 2")
	}
	return time.Unix(unix, 0).Format("Jan 2, 2006")
}

// ago is age as a phrase: just now, 5m ago, a date.
func ago(unix int64) string {
	switch a := age(unix); {
	case a == "now":
		return "just now"
	case time.Since(time.Unix(unix, 0)) < 7*24*time.Hour:
		return a + " ago"
	default:
		return a
	}
}

// num writes a count with thousands separators: 1,197.
func num(n int) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

// size writes a number of bytes as the disk's maker counts them: 512 bytes, 18 kB, 9.5 MB.
func size(n int64) string {
	if n < 1000 {
		return strconv.FormatInt(n, 10) + " bytes"
	}
	v, unit := float64(n)/1000, "kB"
	for _, u := range []string{"MB", "GB", "TB"} {
		if v < 999.5 {
			break
		}
		v, unit = v/1000, u
	}
	if v < 9.95 {
		return strconv.FormatFloat(v, 'f', 1, 64) + " " + unit
	}
	return strconv.FormatFloat(v, 'f', 0, 64) + " " + unit
}
