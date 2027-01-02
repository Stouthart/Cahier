package main

import (
	"bytes"
	"cmp"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"maps"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"
)

// The notes folder (the vault): plain Markdown files in folders, as any editor sees them. A folder at the top is a
// notebook, one in it a section; a note is one .md file, its name the note's title. Nothing else is kept anywhere: what
// the pages list is an index in memory, built from the files at start and kept current by a look at the folder every
// few seconds (watch), so a note changed in the folder itself shows up here, and at once after Cahier's own writes
// (Claude's included: they come through Cahier, mcp.go). Every path goes through an os.Root, so no name, however written, reaches outside
// the folder, and a link in it can't lead out either.
//
// Left out of the lists: names that start with a dot (.trash, the Mac's own files), and the attachments folders, which
// hold what notes show. A note's pictures and files go into the attachments folder beside it.

const (
	trashDir  = ".trash"
	removed   = ".trash/.folders" // the notebooks and sections removed: a hidden name, so never a notebook's
	attachDir = "attachments"
	inboxDir  = "Inbox"
	// A note larger than maxNote is listed, not read: no one types 256 KB, and Markdown made to hurt grows hundreds of
	// times in memory as it's read (4 MB of > took 1.9 GB; the router has 1).
	maxNote     = 256 << 10
	maxTitle    = 120 // bytes of a file name before .md
	trashFor    = 30 * 24 * time.Hour
	watchEvery  = 3 * time.Second
	tempPrefix  = ".cahier-write-"
	tempSuffix  = ".tmp"
	untitled    = "Untitled"
	maxAttach   = 20 << 20
	errNotFound = vaultError("That note isn't there anymore.")
	errTooLarge = vaultError("That note is too large to save.")
)

type vaultError string

func (e vaultError) Error() string { return string(e) }

var (
	errConflict = errors.New("the note changed since it was opened")
	errExists   = vaultError("There's a note of that name there already.")
	errBadName  = vaultError("That name can't be used.")
	errNotEmpty = vaultError("Only an empty notebook or section can be removed: move or remove its notes first.")
	errTaken    = vaultError("There's a notebook or section of that name there already.")
)

// note is one .md file as the index has it. Once built it isn't changed: a new version of the file is a new note.
type note struct {
	Path    string // in the vault, with / and .md: Work/Plans/Roof.md
	Dir     string // its folder: Work/Plans, "" at the top
	Title   string // the file's name without .md
	Mod     time.Time
	Size    int64
	Ver     string // the content's hash, what a save is checked against
	BodyVer string // the Markdown body's hash, used by MCP updates and task numbers
	Big     bool   // over maxNote: listed, not read
	Pinned  bool
	Color   string
	Due     string   // the day it's due, YYYY-MM-DD, "" for none
	Tags    []string // from the front matter and #tags in the text, lower case, A to Z
	Plain   string   // the text without its marks, lower case, for search
	Excerpt string   // the start of the text, for its card
	Image   string   // the first picture's address, for its card; "" for none
	Tasks   []task   // the checkboxes, in order
	Words   int
}

// task is a checkbox in a note: N counts them from 0 in the note's order, as the page's buttons send it back.
type task struct {
	N    int
	Text string
	Done bool
}

type vault struct {
	dir  string
	root *os.Root
	now  func() time.Time

	write sync.Mutex // one change of the files at a time, so a save's check and its write are one step

	mu      sync.RWMutex
	notes   map[string]*note // by Path
	sorted  []*note          // every note, the last edited first, for all; nil once notes changed
	tally   *tally           // the sidebar's counts, made with sorted
	folders []string         // every folder in the vault, A to Z
	trash   []trashed
	seen    map[string]stamp // what the last look found, by Path, so only changed files are read again
	gen     uint64           // counts Cahier's own changes to the index: a scan that saw one begin drops its result

	claudeLeft map[string]claudeSnapshot // by note path; under write
}

type claudeSnapshot struct {
	version, trashPath string
}

type stamp struct {
	mod  time.Time
	size int64
}

// trashed is a note in the trash: where it was, and since when it's there.
type trashed struct {
	Path  string // in .trash, as it was in the vault
	Title string
	Dir   string
	Since time.Time
}

// openVault opens the notes folder, made if it isn't there, and reads it.
// welcomeNote is the note a new Cahier starts with, from web/welcome.md: made with the notes folder, so a folder that's
// there already, notes or none, never gets it, nor one where it was deleted.
const welcomeNote = inboxDir + "/Welcome to Cahier.md"

func openVault(dir string) (*vault, error) {
	_, err := os.Lstat(dir)
	fresh := errors.Is(err, fs.ErrNotExist)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	if fresh {
		b, err := fs.ReadFile(webFS, "web/welcome.md")
		if err == nil {
			err = root.Mkdir(inboxDir, 0o700)
		}
		if err == nil {
			err = root.WriteFile(welcomeNote, b, 0o600)
		}
		if err != nil {
			root.Close()
			return nil, err
		}
	}
	v := &vault{dir: dir, root: root, now: time.Now, notes: map[string]*note{}, seen: map[string]stamp{}}
	if err := v.scan(); err != nil {
		root.Close()
		return nil, err
	}
	return v, nil
}

func (v *vault) close() { v.root.Close() }

// watch looks at the folder every watchEvery until ctx is done: notes changed elsewhere (in the folder itself, by hand) are
// read again, and the trash is emptied of what's been there trashFor.
func (v *vault) watch(done <-chan struct{}) {
	t := time.NewTicker(watchEvery)
	defer t.Stop()
	for {
		select {
		case <-done:
			return
		case <-t.C:
			if err := v.scan(); err != nil {
				log.Print(err)
			}
		}
	}
}

// hidden is whether a name is left out of the lists: dot names, and the attachments folders.
func hidden(name string) bool { return strings.HasPrefix(name, ".") || name == attachDir }

// isNote is whether a file name is a note's: .md, in lower case, as an address adds it to a note's key.
func isNote(name string) bool {
	return len(name) > 3 && strings.HasSuffix(name, ".md") && !strings.HasPrefix(name, ".")
}

// scan reads the vault: every folder, and every note whose time or size changed since the last look.
func (v *vault) scan() error {
	v.mu.RLock()
	gen := v.gen // Cahier's own changes from here on make what this look finds older than the index
	var folders []string
	found := make(map[string]stamp, len(v.seen))
	v.mu.RUnlock()
	fsys := v.root.FS()
	err := fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if p == "." {
				return err
			}
			log.Print(err)
			return nil
		}
		if p == "." {
			return nil
		}
		if hidden(d.Name()) {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			folders = append(folders, p)
			return nil
		}
		if !d.Type().IsRegular() || !isNote(d.Name()) {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil // gone meanwhile
		}
		found[p] = stamp{info.ModTime(), info.Size()}
		return nil
	})
	if err != nil {
		return err
	}
	slices.SortFunc(folders, folderOrder)

	v.mu.RLock()
	var changed []string
	for p, s := range found {
		if old, ok := v.seen[p]; !ok || !old.mod.Equal(s.mod) || old.size != s.size {
			changed = append(changed, p)
		}
	}
	gone := 0
	for p := range v.seen {
		if _, ok := found[p]; !ok {
			gone++
		}
	}
	same := len(changed) == 0 && gone == 0 && slices.Equal(folders, v.folders)
	v.mu.RUnlock()

	built := map[string]*note{}
	for _, p := range changed {
		if n, err := v.read(p); err == nil {
			built[p] = n
		} else if !errors.Is(err, fs.ErrNotExist) {
			log.Print(err)
		}
	}
	tr := v.readTrash()

	v.mu.Lock()
	if v.gen != gen { // Cahier changed something meanwhile: what this look found may be older; the next one reads it
		v.mu.Unlock()
		return nil
	}
	if !same {
		for p := range v.notes {
			if _, ok := found[p]; !ok {
				delete(v.notes, p)
				delete(v.seen, p)
			}
		}
		v.folders = folders
	}
	for p, n := range built {
		v.notes[p] = n
		v.seen[p] = found[p]
	}
	if !same || len(built) > 0 {
		v.sorted = nil
	}
	v.trash = tr
	v.mu.Unlock()
	return nil
}

// folderOrder sorts folders as the sidebar has them: A to Z without regard to case, a folder before what's in it.
func folderOrder(a, b string) int {
	for {
		an, ar, amore := strings.Cut(a, "/")
		bn, br, bmore := strings.Cut(b, "/")
		if c := compareFold(an, bn); c != 0 {
			return c
		}
		if c := cmp.Compare(an, bn); c != 0 {
			return c
		}
		if !amore || !bmore {
			return cmp.Compare(boolInt(amore), boolInt(bmore))
		}
		a, b = ar, br
	}
}

// compareFold compares as strings.ToLower of each would, without making them.
func compareFold(a, b string) int {
	for a != "" && b != "" {
		ra, na := utf8.DecodeRuneInString(a)
		rb, nb := utf8.DecodeRuneInString(b)
		if c := cmp.Compare(unicode.ToLower(ra), unicode.ToLower(rb)); c != 0 {
			return c
		}
		a, b = a[na:], b[nb:]
	}
	return cmp.Compare(len(a), len(b))
}

// read builds the index's note for one file.
func (v *vault) read(p string) (*note, error) {
	f, err := v.root.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	n := &note{Path: p, Dir: dirOf(p), Title: titleOf(p), Mod: info.ModTime(), Size: info.Size()}
	if info.Size() > maxNote {
		n.Big = true
		return n, nil
	}
	b, err := io.ReadAll(io.LimitReader(f, maxNote+1))
	if err != nil {
		return nil, err
	}
	n.Ver = version(b)
	describe(n, b, v.exists)
	return n, nil
}

// version is a text's hash: what the page had, checked at the save against what the file has now.
func version(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:8])
}

func dirOf(p string) string {
	if d := path.Dir(p); d != "." {
		return d
	}
	return ""
}

func titleOf(p string) string { b := path.Base(p); return b[:len(b)-len(path.Ext(b))] }

// readTrash lists the trash, newest first, and lets go of what's been there trashFor.
func (v *vault) readTrash() []trashed {
	var out []trashed
	now := v.now()
	for _, r := range v.removedList() { // a notebook or section removed (removeDir): it goes whole, its 30 days over
		if now.Sub(r.at) > trashFor {
			if err := v.root.RemoveAll(r.path); err != nil {
				log.Print(err)
			}
		}
	}
	fs.WalkDir(v.root.FS(), trashDir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() && p != trashDir && hidden(d.Name()) { // .folders, and no note is in a hidden one
			return fs.SkipDir
		}
		if err != nil || d.IsDir() || !isNote(d.Name()) {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		if now.Sub(info.ModTime()) > trashFor {
			if err := v.root.Remove(p); err != nil {
				log.Print(err)
			} else if dir := path.Dir(p); dir != trashDir {
				v.root.Remove(dir) // its folder, if that was its last note
			}
			return nil
		}
		rel := strings.TrimPrefix(p, trashDir+"/")
		out = append(out, trashed{Path: rel, Title: titleOf(rel), Dir: dirOf(rel), Since: info.ModTime()})
		return nil
	})
	slices.SortFunc(out, func(a, b trashed) int { return b.Since.Compare(a.Since) })
	return out
}

// removedFolder is a notebook or section removed: removeDir moves it to removed/<kind>-<time>/<its path>, with
// -2, -3 … after the time for a second one in the same second, so a name is never used twice and none can be a note's.
type removedFolder struct {
	path    string // removed/<kind>-<time>
	section bool
	at      time.Time
}

func (v *vault) removedList() []removedFolder {
	ds, _ := fs.ReadDir(v.root.FS(), removed)
	var out []removedFolder
	for _, d := range ds {
		kind, rest, _ := strings.Cut(d.Name(), "-")
		stamp, _, _ := strings.Cut(rest, "-")
		sec, err := strconv.ParseInt(stamp, 10, 64)
		if d.IsDir() && err == nil && (kind == "notebook" || kind == "section") {
			out = append(out, removedFolder{path.Join(removed, d.Name()), kind == "section", time.Unix(sec, 0)})
		}
	}
	return out
}

// all is every note, the last edited first; sorted once for every page until the index changes, so not to be
// changed by its callers.
func (v *vault) all() []*note { notes, _ := v.index(); return notes }

// tally is what the sidebar counts over every note.
type tally struct {
	inDir  map[string]int // a folder's notes, those in its sections too
	tags   []tagRow       // every tag with its count, A to Z
	pinned int
	open   int // checkboxes not ticked
	due    int // notes with a due date
}

// index is all, and its tally: both made once for every page until the index changes.
func (v *vault) index() ([]*note, *tally) {
	v.mu.RLock()
	notes, t := v.sorted, v.tally
	v.mu.RUnlock()
	if notes != nil {
		return notes, t
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.sorted == nil {
		notes = make([]*note, 0, len(v.notes))
		t = &tally{inDir: map[string]int{}}
		tags := map[string]int{}
		for _, n := range v.notes {
			notes = append(notes, n)
			for d := n.Dir; d != ""; d = dirOf(d) {
				t.inDir[d]++
			}
			if n.Pinned {
				t.pinned++
			}
			if n.Due != "" {
				t.due++
			}
			for _, k := range n.Tasks {
				if !k.Done {
					t.open++
				}
			}
			for _, g := range n.Tags {
				tags[g]++
			}
		}
		slices.SortFunc(notes, newestFirst)
		for g, c := range tags {
			t.tags = append(t.tags, tagRow{Name: g, Addr: "/tag/" + escapePath(g), Count: c})
		}
		slices.SortFunc(t.tags, func(a, b tagRow) int { return cmp.Compare(a.Name, b.Name) })
		v.sorted, v.tally = notes, t
	}
	return v.sorted, v.tally
}

func newestFirst(a, b *note) int {
	if c := b.Mod.Compare(a.Mod); c != 0 {
		return c
	}
	return cmp.Compare(a.Path, b.Path)
}

// get is the note at p, nil if there's none.
func (v *vault) get(p string) *note {
	v.mu.RLock()
	defer v.mu.RUnlock()
	return v.notes[p]
}

// folderList is every folder, A to Z, a folder before its own.
func (v *vault) folderList() []string {
	v.mu.RLock()
	defer v.mu.RUnlock()
	return slices.Clone(v.folders)
}

func (v *vault) hasFolder(dir string) bool {
	if dir == "" {
		return true
	}
	v.mu.RLock()
	defer v.mu.RUnlock()
	_, ok := slices.BinarySearchFunc(v.folders, dir, folderOrder)
	return ok
}

// trashCount is how many notes the trash holds, without a copy of them.
func (v *vault) trashCount() int {
	v.mu.RLock()
	defer v.mu.RUnlock()
	return len(v.trash)
}

func (v *vault) trashList() []trashed {
	v.mu.RLock()
	defer v.mu.RUnlock()
	return slices.Clone(v.trash)
}

// text is what the editor shows of a note: its body, without the front matter (the pin, the color and whatever
// other apps keep there), and the body's version, so a pin or a color changed meanwhile doesn't stop a save.
func (v *vault) text(p string) (string, string, error) {
	b, err := v.readFile(p)
	if err != nil {
		return "", "", err
	}
	_, body := splitFront(string(b))
	return body, version([]byte(body)), nil
}

// readFile is a note's file as it is now, up to maxNote; not a regular file is not found.
func (v *vault) readFile(p string) ([]byte, error) {
	b, _, err := v.readStamped(p)
	return b, err
}

// readStamped is readFile with the file's time and size as it was read, for writeFile to check against.
func (v *vault) readStamped(p string) ([]byte, stamp, error) {
	f, err := v.root.Open(p)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, stamp{}, errNotFound
	}
	if err != nil {
		return nil, stamp{}, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, stamp{}, err
	}
	if !info.Mode().IsRegular() {
		return nil, stamp{}, errNotFound
	}
	if info.Size() > maxNote {
		return nil, stamp{}, vaultError("That note is too large to open here.")
	}
	b, err := io.ReadAll(io.LimitReader(f, maxNote+1))
	if len(b) > maxNote {
		return nil, stamp{}, vaultError("That note is too large to open here.")
	}
	return b, stamp{info.ModTime(), info.Size()}, err
}

// save writes the editor's text as the note's body, under the front matter the file has now, if the body is still
// the version the page had (base): else errConflict and nothing written, so a change made elsewhere meanwhile, on
// the Mac or in another tab, is never written over.
func (v *vault) save(p, text, base string) (string, error) { return v.saveWith(p, text, base, nil) }

// saveWith keeps a copy in the Trash before a Claude overwrite when kept is non-nil.
func (v *vault) saveWith(p, text, base string, kept *string) (string, error) {
	v.write.Lock()
	defer v.write.Unlock()
	b, was, err := v.readStamped(p)
	if err != nil {
		return "", err
	}
	front, body := splitFront(string(b))
	if version([]byte(body)) != base {
		return "", errConflict
	}
	nb := []byte(joinFront(front, text))
	if string(nb) == string(b) { // as it is: no write, so its time and its place in the lists stay
		return version([]byte(text)), nil
	}
	if err := v.writeChange(p, b, nb, was, kept); err != nil {
		return "", err
	}
	return version([]byte(text)), nil
}

// change applies fn to a note's text and writes the result: a checkbox ticked, the pin, a color. The base, where
// given, is checked as save does; fn's error stops it.
func (v *vault) change(p, base string, fn func(string) (string, error)) error {
	return v.changeWith(p, base, fn, nil)
}

// changeWith can keep a copy in the Trash as saveWith does.
func (v *vault) changeWith(p, base string, fn func(string) (string, error), kept *string) error {
	v.write.Lock()
	defer v.write.Unlock()
	b, was, err := v.readStamped(p)
	if err != nil {
		return err
	}
	if base != "" && version(b) != base {
		return errConflict
	}
	text, err := fn(string(b))
	if err != nil {
		return err
	}
	if text == string(b) {
		return nil
	}
	return v.writeChange(p, b, []byte(text), was, kept)
}

// writeChange writes a checked change and updates its undo state only after it succeeds. The caller holds write.
func (v *vault) writeChange(p string, old, next []byte, was stamp, kept *string) error {
	var snapshot claudeSnapshot
	if kept != nil {
		if len(next) > maxNote {
			return errTooLarge
		}
		prev := v.claudeLeft[p]
		if prev.version == version(old) && v.liveSnapshot(prev.trashPath) {
			snapshot.trashPath = prev.trashPath
		} else {
			to, err := v.keepCopy(p, old)
			if err != nil {
				log.Printf("keeping %q: %v", p, err)
				return vaultError("Cahier couldn't keep the note's text as it was, so nothing changed.")
			}
			snapshot.trashPath, *kept = to, to
		}
	}
	if err := v.writeFile(p, next, was); err != nil {
		return err
	}
	if kept != nil {
		if v.claudeLeft == nil {
			v.claudeLeft = map[string]claudeSnapshot{}
		}
		snapshot.version = version(next)
		v.claudeLeft[p] = snapshot
	} else {
		delete(v.claudeLeft, p)
	}
	v.refresh(p)
	return nil
}

// writeFile writes b to p by way of a file beside it, so a crash leaves the old note or the new one, never half; on
// the drive before it takes the name; then the folder is flushed too.
func (v *vault) writeFile(p string, b []byte, was stamp) error {
	if len(b) > maxNote {
		return errTooLarge
	}
	tmp, err := v.writeTemp(path.Dir(p), bytes.NewReader(b))
	if err != nil {
		return err
	}
	defer v.root.Remove(tmp) // gone already once renamed
	// A write to the file by something else since p was read (was) isn't replaced: it's said as a change made elsewhere.
	if info, err := v.root.Lstat(p); err != nil || !info.ModTime().Equal(was.mod) || info.Size() != was.size {
		return errConflict
	}
	if err := v.root.Rename(tmp, p); err != nil {
		return err
	}
	v.syncDir(path.Dir(p))
	return nil
}

// writeTemp writes what r gives to a new hidden file in dir, on the drive too, and returns its path: it takes its name
// once it's whole. Nothing is left of one that fails.
func (v *vault) writeTemp(dir string, r io.Reader) (string, error) {
	var id [8]byte
	rand.Read(id[:])
	tmp := path.Join(dir, tempPrefix+hex.EncodeToString(id[:])+tempSuffix)
	f, err := v.root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", err
	}
	_, err = io.Copy(f, r)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		v.root.Remove(tmp)
		return "", err
	}
	return tmp, nil
}

// moveNew gives the file p the name to, if there's none of that name; else errExists, and both stay as they are. The
// notes folder is other programs' too: one of them can take a name between a look for it and a rename onto it.
func (v *vault) moveNew(p, to string) error {
	from, err := v.root.Open(path.Dir(p))
	if err != nil {
		return err
	}
	defer from.Close()
	in, err := v.root.Open(path.Dir(to))
	if err != nil {
		return err
	}
	defer in.Close()
	err = renameNew(from, path.Base(p), in, path.Base(to))
	switch {
	case errors.Is(err, fs.ErrExist):
		return errExists
	case errors.Is(err, errors.ErrUnsupported), errors.Is(err, fs.ErrPermission), isEINVAL(err):
		// This drive can't, or a container doesn't allow it: a look just before is the best there is.
		if v.exists(to) {
			return errExists
		}
		return v.root.Rename(p, to)
	}
	return err
}

// moveFree is moveNew to a free name in dir: name, else name 2, name 3 …; it returns the path. The caller holds write.
func (v *vault) moveFree(p, dir, name, ext string) (string, error) {
	for try := 1; ; try++ {
		to := v.free(dir, name, ext)
		if err := v.moveNew(p, to); err == nil {
			return to, nil
		} else if !errors.Is(err, errExists) || try == 100 {
			return "", err
		}
	}
}

// syncDir has a folder's names on the drive; one that can't be flushed is said, not an error.
func (v *vault) syncDir(dir string) {
	d, err := v.root.Open(dir)
	if err != nil {
		return
	}
	defer d.Close()
	if err := d.Sync(); err != nil && !errors.Is(err, errors.ErrUnsupported) && !isEINVAL(err) {
		log.Printf("%s: folder not flushed to the drive: %v", dir, err)
	}
}

// refresh reads one note again after Cahier changed it, so the next page has it at once; the caller holds write.
func (v *vault) refresh(p string) {
	n, err := v.read(p)
	v.mu.Lock()
	v.gen++
	defer v.mu.Unlock()
	v.sorted = nil
	if err != nil {
		delete(v.notes, p)
		delete(v.seen, p)
		return
	}
	v.notes[p] = n
	v.seen[p] = stamp{n.Mod, n.Size}
}

// forget drops a note from the index after Cahier moved or removed it; the caller holds write.
func (v *vault) forget(p string) {
	delete(v.claudeLeft, p)
	v.mu.Lock()
	v.gen++
	delete(v.notes, p)
	delete(v.seen, p)
	v.sorted = nil
	v.mu.Unlock()
}

// fileName turns a title into a file name: what a file system (the router's, a Mac's, Windows') can't hold becomes a dash, and
// it's no longer than maxTitle bytes; "" when nothing is left.
func fileName(title string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(title) {
		switch {
		case strings.ContainsRune(`/\:*?"<>|#^[]`, r), r < 32, r == 127:
			b.WriteRune('-')
		case unicode.IsSpace(r):
			b.WriteRune(' ')
		default:
			b.WriteRune(r)
		}
	}
	s := strings.Trim(strings.Join(strings.Fields(b.String()), " "), ". ")
	for len(s) > maxTitle {
		_, n := utf8.DecodeLastRuneInString(s)
		s = strings.TrimRight(s[:len(s)-n], ". ")
	}
	return s
}

// cleanDir checks a folder as a page sends it: "" for the top, or a path of names, none hidden; false for anything
// else, as ../x or a name with a dot first.
func cleanDir(d string) (string, bool) {
	d = strings.Trim(d, "/")
	if d == "" {
		return "", true
	}
	if !fs.ValidPath(d) {
		return "", false
	}
	for part := range strings.SplitSeq(d, "/") {
		if hidden(part) || strings.HasPrefix(part, tempPrefix) {
			return "", false
		}
	}
	return d, true
}

// notePath is the note an address names (its path without .md), when it's one the vault may hold.
func notePath(s string) (string, bool) {
	d, ok := cleanDir(s)
	if !ok || d == "" {
		return "", false
	}
	return d + ".md", true
}

// free is a path for a new note or file in dir: name, else name 2, name 3 …; moveFree takes it.
func (v *vault) free(dir, name, ext string) string {
	for i := 1; ; i++ {
		n := name
		if i > 1 {
			n = name + " " + strconv.Itoa(i)
		}
		p := path.Join(dir, n+ext)
		if _, err := v.root.Lstat(p); err != nil { // not there, or not to be looked at: the create after it says which
			return p
		}
	}
}

// create makes a note in dir, its title made free (Untitled 2 …), and returns its path. A missing folder is made:
// the Inbox, the first time something goes there.
func (v *vault) create(dir, title, text string) (string, error) {
	dir, ok := cleanDir(dir)
	if !ok {
		return "", errBadName
	}
	if len(text) > maxNote {
		return "", errTooLarge
	}
	name := cmp.Or(fileName(title), untitled)
	v.write.Lock()
	defer v.write.Unlock()
	if dir != "" {
		if err := v.root.MkdirAll(dir, 0o700); err != nil {
			return "", err
		}
	}
	tmp, err := v.writeTemp(cmp.Or(dir, "."), strings.NewReader(text))
	if err != nil {
		return "", err
	}
	defer v.root.Remove(tmp)
	p, err := v.moveFree(tmp, dir, name, ".md")
	if err != nil {
		return "", err
	}
	v.syncDir(path.Dir(p))
	if dir != "" {
		v.addFolder(dir)
	}
	v.refresh(p)
	return p, nil
}

// addFolder puts a folder (and those it's in) in the index at once; the caller holds write.
func (v *vault) addFolder(dir string) {
	v.mu.Lock()
	v.gen++
	defer v.mu.Unlock()
	for d := dir; d != "" && d != "."; d = dirOf(d) {
		if _, ok := slices.BinarySearchFunc(v.folders, d, folderOrder); !ok {
			v.folders = append(v.folders, d)
		}
	}
	slices.SortFunc(v.folders, folderOrder)
}

// relocate gives a note another title or folder, or both, and returns its new path. Its links to pictures and other
// notes are written anew from its new folder, so they still lead where they did.
func (v *vault) relocate(p, dir, title string) (string, error) {
	return v.relocateWithDue(p, dir, title, nil)
}

type dueEdit struct{ was, date string }

func (v *vault) relocateWithDue(p, dir, title string, due *dueEdit) (string, error) {
	dir, ok := cleanDir(dir)
	if !ok {
		return "", errBadName
	}
	name := fileName(title)
	if name == "" {
		return "", errBadName
	}
	v.write.Lock()
	defer v.write.Unlock()
	b, was, err := v.readStamped(p)
	if err != nil {
		return "", err
	}
	to := path.Join(dir, name+".md")
	text := string(b)
	if due != nil {
		front, _ := splitFront(text)
		switch current := parseFront(front).due; {
		case current == due.date:
		case current != due.was:
			return "", errConflict
		default:
			text = setFront(text, "due", due.date)
		}
	}
	if to == p {
		if text != string(b) {
			if err := v.writeChange(p, b, []byte(text), was, nil); err != nil {
				return "", err
			}
		}
		return p, nil
	}
	move := v.moveNew
	if fi, err := v.root.Lstat(to); err == nil { // the same file under a new case, where the drive ignores case, is fine
		if pi, err := v.root.Lstat(p); err != nil || !os.SameFile(fi, pi) {
			return "", errExists
		}
		move = v.root.Rename
	} else if v.foldTaken(to, p) {
		return "", errExists
	}
	// Its text as it's going to be, before anything moves: one that's too large stays where it is.
	text = rebase(text, p, to, v.exists)
	if len(text) > maxNote {
		return "", errTooLarge
	}
	if dir != "" {
		if err := v.root.MkdirAll(dir, 0o700); err != nil {
			return "", err
		}
	}
	if err := move(p, to); err != nil {
		return "", err
	}
	if text != string(b) {
		if err := v.writeFile(to, []byte(text), was); err != nil {
			back := move(to, p)
			if back == nil {
				return "", err
			}
			// It can't go back: something else has its old name by now. Both stay, and both are in the lists.
			log.Printf("moving %q to %q: %v; and back: %v", p, to, err, back)
			v.forget(p)
			v.refresh(p)
			if dir != "" {
				v.addFolder(dir)
			}
			v.refresh(to)
			if errors.Is(back, errExists) {
				return "", vaultError("Something else wrote a note under the old name during the move. Both are kept: yours is “" +
					keyOf(to) + "” now, its links and due date not updated.")
			}
			return "", err
		}
	}
	v.syncDir(path.Dir(to))
	v.forget(p)
	if dir != "" {
		v.addFolder(dir)
	}
	v.refresh(to)
	return to, nil
}

// exists is whether a path in the vault is there; for rebase.
func (v *vault) exists(p string) bool { _, err := v.root.Lstat(p); return err == nil }

// toTrash moves a note to the trash, where it stays trashFor; its time there starts now. It gives the note's path in
// the trash, which restore takes.
func (v *vault) toTrash(p string) (string, error) {
	v.write.Lock()
	defer v.write.Unlock()
	info, err := v.root.Lstat(p)
	if err != nil {
		return "", errNotFound
	}
	in := path.Join(trashDir, dirOf(p))
	if err := v.root.MkdirAll(in, 0o700); err != nil {
		return "", err
	}
	// Its time in the trash starts now, set before it gets there: the trash's look (readTrash, without the write lock)
	// never sees it there with its old time, as a note gone 30 days to let go of.
	now := v.now()
	if err := v.root.Chtimes(p, now, now); err != nil {
		return "", err
	}
	to, err := v.moveFree(p, in, titleOf(p), ".md") // one of that name in the trash already stays its 30 days too
	if err != nil {
		v.root.Chtimes(p, info.ModTime(), info.ModTime()) // still where it was, as it was
		return "", err
	}
	v.forget(p)
	return v.addTrash(to, now), nil
}

// addTrash puts a note that's in the trash now (to, its path there) at the top of the Trash's list; it gives its path
// in the trash.
func (v *vault) addTrash(to string, at time.Time) string {
	rel := strings.TrimPrefix(to, trashDir+"/")
	v.mu.Lock()
	v.gen++
	v.trash = slices.Insert(v.trash, 0, trashed{Path: rel, Title: titleOf(rel), Dir: dirOf(rel), Since: at})
	v.mu.Unlock()
	return rel
}

// keptSuffix ends the name a note's text gets in the trash when it's kept before Claude changes it.
const keptSuffix = " (before Claude)"

func (v *vault) liveSnapshot(p string) bool {
	if p == "" {
		return false
	}
	info, err := v.root.Lstat(path.Join(trashDir, p))
	return err == nil && info.Mode().IsRegular() && v.now().Sub(info.ModTime()) < trashFor
}

// keepCopy writes b to the trash as a note of p's title with keptSuffix, its time there starting now.
func (v *vault) keepCopy(p string, b []byte) (string, error) {
	in := path.Join(trashDir, dirOf(p))
	if err := v.root.MkdirAll(in, 0o700); err != nil {
		return "", err
	}
	t := titleOf(p)
	for len(t)+len(keptSuffix) > maxTitle {
		_, n := utf8.DecodeLastRuneInString(t)
		t = t[:len(t)-n]
	}
	tmp, err := v.writeTemp(in, bytes.NewReader(b))
	if err != nil {
		return "", err
	}
	defer v.root.Remove(tmp)
	now := v.now()
	if err := v.root.Chtimes(tmp, now, now); err != nil {
		return "", err
	}
	to, err := v.moveFree(tmp, in, t+keptSuffix, ".md")
	if err != nil {
		return "", err
	}
	v.syncDir(in)
	return v.addTrash(to, now), nil
}

// restore takes a note out of the trash, back where it was (its folder made again if it's gone), under a free name.
func (v *vault) restore(p string) (string, error) {
	v.write.Lock()
	defer v.write.Unlock()
	from := path.Join(trashDir, p)
	if _, err := v.root.Lstat(from); err != nil {
		return "", errNotFound
	}
	dir := dirOf(p)
	if dir != "" {
		if err := v.root.MkdirAll(dir, 0o700); err != nil {
			return "", err
		}
	}
	to, err := v.moveFree(from, dir, titleOf(p), ".md")
	if err != nil {
		return "", err
	}
	now := v.now() // edited now, as far as the lists go: it comes back at the top
	v.root.Chtimes(to, now, now)
	v.dropTrash(p)
	if dir != "" {
		v.addFolder(dir)
	}
	v.refresh(to)
	return to, nil
}

// purge removes a note in the trash for good.
func (v *vault) purge(p string) error {
	v.write.Lock()
	defer v.write.Unlock()
	if err := v.root.Remove(path.Join(trashDir, p)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	v.dropTrash(p)
	return nil
}

// binContents is everything in the Trash, read from the drive: its notes, and the notebooks and sections removed with
// all their files and links, each by its path and what makes it that entry (entryID), with a sum of it all, so
// Empty deletes just what it showed: not a file put in the place of one, nor a folder removed under a name used before.
type binContents struct {
	notes               []string          // as the trash list has them
	files               map[string]string // each file to delete, in the vault, by what it is
	Notebooks, Sections int
	Sum                 string
}

func (c binContents) Notes() int { return len(c.notes) }

func (v *vault) binContents() binContents {
	c := binContents{files: map[string]string{}}
	add := func(p string, d fs.DirEntry) {
		if info, err := d.Info(); err == nil {
			c.files[p] = v.entryID(p, info)
		}
	}
	fs.WalkDir(v.root.FS(), trashDir, func(p string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
		case d.IsDir() && p != trashDir && hidden(d.Name()):
			return fs.SkipDir
		case !d.IsDir() && isNote(d.Name()):
			c.notes = append(c.notes, strings.TrimPrefix(p, trashDir+"/"))
			add(p, d)
		}
		return nil
	})
	for _, r := range v.removedList() {
		if r.section {
			c.Sections++
		} else {
			c.Notebooks++
		}
		c.files[r.path+"/"] = "" // a folder removed with nothing in it is in the Trash too
		fs.WalkDir(v.root.FS(), r.path, func(p string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() {
				add(p, d)
			}
			return nil
		})
	}
	if len(c.notes)+c.Notebooks+c.Sections == 0 {
		return c
	}
	h := sha256.New()
	for _, p := range slices.Sorted(maps.Keys(c.files)) {
		fmt.Fprintf(h, "%s\x00%s\n", p, c.files[p])
	}
	c.Sum = hex.EncodeToString(h.Sum(nil))
	return c
}

// entryID is what makes an entry in the trash that entry, read without following a link: its kind, size, times and
// inode, and for a link where it points, so neither a file nor a link put in its place passes for it.
func (v *vault) entryID(p string, info fs.FileInfo) string {
	id := fmt.Sprintf("%v\x00%d\x00%d\x00%s", info.Mode().Type(), info.Size(), info.ModTime().UnixNano(), fileID(info))
	if info.Mode()&fs.ModeSymlink != 0 {
		to, _ := v.root.Readlink(p)
		id += "\x00" + to
	}
	return id
}

// empty deletes for good everything in the Trash, if it's still what the sum says, as binContents showed it: its
// notes and the notebooks and sections removed, with what they held. It's false, and deletes nothing, when the
// Trash changed since; a file changed after that check stays.
func (v *vault) empty(sum string) (bool, error) {
	v.write.Lock()
	defer v.write.Unlock()
	c := v.binContents()
	if sum == "" || c.Sum != sum {
		return false, nil
	}
	for p, id := range c.files {
		if id == "" {
			continue
		}
		if info, err := v.root.Lstat(p); err != nil || v.entryID(p, info) != id {
			continue
		}
		if err := v.root.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) { // a link goes, not what it names
			return true, err
		}
	}
	for _, p := range c.notes {
		v.dropTrash(p)
	}
	// The folders that leaves empty, the removed ones' and those a restore left, the deepest first: a Remove of one
	// that holds anything fails and keeps it.
	var dirs []string
	fs.WalkDir(v.root.FS(), trashDir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() && p != trashDir {
			dirs = append(dirs, p)
		}
		return nil
	})
	for _, dir := range slices.Backward(dirs) {
		v.root.Remove(dir)
	}
	return true, nil
}

func (v *vault) dropTrash(p string) {
	for note, snapshot := range v.claudeLeft {
		if snapshot.trashPath == p {
			delete(v.claudeLeft, note)
		}
	}
	v.mu.Lock()
	v.gen++
	v.trash = slices.DeleteFunc(v.trash, func(t trashed) bool { return t.Path == p })
	v.mu.Unlock()
}

// foldTaken is whether a note or folder other than self has the name p in another case: the router's drive tells the
// two apart, a copy of the notes on a Mac can't.
func (v *vault) foldTaken(p, self string) bool {
	v.mu.RLock()
	defer v.mu.RUnlock()
	for q := range v.notes {
		if q != self && strings.EqualFold(q, p) {
			return true
		}
	}
	return slices.ContainsFunc(v.folders, func(f string) bool { return f != self && strings.EqualFold(f, p) })
}

// mkdir makes a notebook (parent "") or a section in one.
func (v *vault) mkdir(parent, name string) (string, error) {
	parent, ok := cleanDir(parent)
	n := fileName(name)
	if !ok || n == "" || hidden(n) {
		return "", errBadName
	}
	d := path.Join(parent, n)
	v.write.Lock()
	defer v.write.Unlock()
	if _, err := v.root.Lstat(d); err == nil || v.foldTaken(d, "") {
		return "", errTaken
	}
	if err := v.root.MkdirAll(d, 0o700); err != nil {
		return "", err
	}
	v.addFolder(d)
	return d, nil
}

// renameDir gives a folder a new name, in the same place. The links of the notes in it stay right: they're relative,
// and everything in it moves along.
func (v *vault) renameDir(dir, name string) (string, error) {
	dir, ok := cleanDir(dir)
	n := fileName(name)
	if !ok || dir == "" || n == "" || hidden(n) {
		return "", errBadName
	}
	to := path.Join(dirOf(dir), n)
	if to == dir {
		return dir, nil
	}
	v.write.Lock()
	defer v.write.Unlock()
	if fi, err := v.root.Lstat(to); err == nil { // the same folder under a new case, where the drive ignores case, is fine
		if di, err := v.root.Lstat(dir); err != nil || !os.SameFile(fi, di) {
			return "", errTaken
		}
	} else if v.foldTaken(to, dir) {
		return "", errTaken
	}
	if err := v.root.Rename(dir, to); err != nil {
		return "", err
	}
	v.mu.Lock()
	v.gen++
	v.seen = map[string]stamp{} // every note in it has a new path: the look below reads them all again
	v.notes = map[string]*note{}
	v.sorted = nil
	v.mu.Unlock()
	return to, v.scan()
}

// removeDir removes a folder that has no notes in it, its attachments folder and all; into the trash, as a note goes.
func (v *vault) removeDir(dir string) error {
	dir, ok := cleanDir(dir)
	if !ok || dir == "" {
		return errBadName
	}
	v.write.Lock()
	defer v.write.Unlock()
	// Empty on the drive, not in the index: a file that isn't a note (a spreadsheet, a .MD) or a note put in the folder
	// by hand a moment ago keeps it; what's left (pictures in attachments, dot files) goes with it.
	full := false
	fs.WalkDir(v.root.FS(), dir, func(p string, d fs.DirEntry, err error) error {
		switch {
		case err != nil: // what can't be read can't be said to be empty
			full = true
			return fs.SkipAll
		case p == dir:
			return nil
		case hidden(d.Name()):
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		case !d.IsDir():
			full = true
			return fs.SkipAll
		}
		return nil
	})
	if full {
		return errNotEmpty
	}
	kind := "notebook"
	if strings.Contains(dir, "/") {
		kind = "section"
	}
	entry := path.Join(removed, kind+"-"+strconv.FormatInt(v.now().Unix(), 10))
	for i, base := 2, entry; ; i++ {
		if _, err := v.root.Lstat(entry); errors.Is(err, fs.ErrNotExist) {
			break
		} else if err != nil {
			return err
		}
		entry = base + "-" + strconv.Itoa(i)
	}
	to := path.Join(entry, dir)
	if err := v.root.MkdirAll(path.Dir(to), 0o700); err != nil {
		return err
	}
	if err := v.root.Rename(dir, to); err != nil {
		return err
	}
	v.mu.Lock()
	v.gen++
	v.folders = slices.DeleteFunc(v.folders, func(f string) bool { return f == dir || strings.HasPrefix(f, dir+"/") })
	v.mu.Unlock()
	return nil
}

// attach keeps a file a note shows (a picture dropped into it) in the attachments folder beside the note, under a
// free name, and returns its path relative to the note's folder, as the note links it.
func (v *vault) attach(notePath, name string, r io.Reader) (string, error) {
	name = fileName(path.Base(strings.ReplaceAll(name, `\`, "/")))
	if name == "" || hidden(name) {
		name = "file"
	}
	ext := path.Ext(name)
	if strings.EqualFold(ext, ".md") {
		return "", vaultError("Not added: Markdown files are notes. Put the file in a notebook instead.")
	}
	base := strings.TrimSuffix(name, ext)
	dir := path.Join(dirOf(notePath), attachDir)
	// What comes in, up to 20 MB over a phone's link, doesn't keep the saves waiting: it takes its name once it's all here.
	v.write.Lock()
	_, err := v.root.Lstat(notePath)
	if err != nil {
		err = errNotFound
	} else {
		err = v.root.MkdirAll(dir, 0o700)
	}
	v.write.Unlock()
	if err != nil {
		return "", err
	}
	in := &io.LimitedReader{R: r, N: maxAttach + 1}
	tmp, err := v.writeTemp(dir, in)
	if err != nil {
		return "", err
	}
	defer v.root.Remove(tmp)
	if in.N == 0 {
		return "", vaultError(fmt.Sprintf("Not added: that file is too large (over %d MB).", maxAttach>>20))
	}
	v.write.Lock()
	p, err := v.moveFree(tmp, dir, cmp.Or(base, "file"), ext)
	v.write.Unlock()
	if err != nil {
		return "", err
	}
	v.syncDir(dir)
	return attachDir + "/" + path.Base(p), nil
}

// open is a file in the vault for /file/: a note's picture or attachment. Notes themselves aren't served as files.
func (v *vault) open(p string) (*os.File, os.FileInfo, error) {
	d, ok := cleanAttachment(p)
	if !ok {
		return nil, nil, fs.ErrNotExist
	}
	f, err := v.root.Open(d)
	if err != nil {
		return nil, nil, err
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		f.Close()
		return nil, nil, fs.ErrNotExist
	}
	return f, info, nil
}

// cleanAttachment allows what /file/ may serve: any file in the vault but the hidden ones and notes; the attachments
// folders are allowed, where cleanDir leaves them out.
func cleanAttachment(p string) (string, bool) {
	p = strings.Trim(p, "/")
	if p == "" || !fs.ValidPath(p) || isNote(path.Base(p)) {
		return "", false
	}
	for part := range strings.SplitSeq(p, "/") {
		if strings.HasPrefix(part, ".") {
			return "", false
		}
	}
	return p, true
}

func isEINVAL(err error) bool { return errors.Is(err, syscall.EINVAL) }
