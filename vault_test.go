package main

import (
	"errors"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func mustRead(t *testing.T, v *vault, p string) string {
	t.Helper()
	b, err := v.readFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// TestScan reads the notes and their folders; hidden files, the trash, attachments and other files are no notes.
func TestScan(t *testing.T) {
	v := newTestVault(t,
		"Top.md", "# Top\n",
		"Work/Plan.md", "Plan",
		"Work/Deep/Note.md", "Deep",
		"Work/attachments/Not a note.md", "x",
		".trash/Gone.md", "x",
		".obsidian/x.md", "x",
		"Work/.hidden.md", "x",
		"Work/readme.txt", "x",
		"Work/UPPER.MD", "x",
	)
	var got []string
	for _, n := range v.all() {
		got = append(got, n.Path)
	}
	slices.Sort(got)
	if want := []string{"Top.md", "Work/Deep/Note.md", "Work/Plan.md"}; !slices.Equal(got, want) {
		t.Errorf("notes: %q, want %q", got, want)
	}
	if got, want := v.folderList(), []string{"Work", "Work/Deep"}; !slices.Equal(got, want) {
		t.Errorf("folders: %q, want %q", got, want)
	}
	if n := v.get("Work/Plan.md"); n == nil || n.Title != "Plan" || n.Dir != "Work" {
		t.Errorf("Work/Plan.md: %+v", n)
	}
}

// TestOutsideEdits: a note changed, added or removed in the folder by hand is seen at the next scan.
func TestOutsideEdits(t *testing.T) {
	v := newTestVault(t, "A.md", "one #first")
	file := filepath.Join(v.dir, "A.md")
	if err := os.WriteFile(file, []byte("two words #second"), 0o600); err != nil {
		t.Fatal(err)
	}
	later := time.Now().Add(time.Minute)
	os.Chtimes(file, later, later)
	os.WriteFile(filepath.Join(v.dir, "B.md"), []byte("new"), 0o600)
	if err := v.scan(); err != nil {
		t.Fatal(err)
	}
	if n := v.get("A.md"); n == nil || !slices.Equal(n.Tags, []string{"second"}) || n.Words != 3 {
		t.Errorf("the changed note: %+v", n)
	}
	if v.get("B.md") == nil {
		t.Error("the new note isn't seen")
	}
	os.Remove(file)
	v.scan()
	if v.get("A.md") != nil {
		t.Error("the removed note is still there")
	}
}

// TestSaveConflict: a save from a page that read an older body writes nothing; one from the current body keeps the
// front matter, which the editor never sees.
func TestSaveConflict(t *testing.T) {
	v := newTestVault(t, "A.md", "---\npinned: true\ntags: [x]\n---\nBody\n")
	text, ver, err := v.text("A.md")
	if err != nil || text != "Body\n" {
		t.Fatalf("the editor's text: %q %v", text, err)
	}
	// A pin changed elsewhere meanwhile doesn't stop the save: it's not in the body.
	if err := v.change("A.md", "", func(s string) (string, error) { return setFront(s, "color", "blue"), nil }); err != nil {
		t.Fatal(err)
	}
	ver2, err := v.save("A.md", "Body, longer\n", ver)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := mustRead(t, v, "A.md"), "---\npinned: true\ntags: [x]\ncolor: blue\n---\nBody, longer\n"; got != want {
		t.Errorf("saved:\n%s\nwant:\n%s", got, want)
	}
	// The body changed elsewhere (a tick on another device): the old page's save is refused.
	if _, err := v.save("A.md", "Mine\n", ver); !errors.Is(err, errConflict) {
		t.Errorf("a save from an old body: %v", err)
	}
	if !strings.HasSuffix(mustRead(t, v, "A.md"), "Body, longer\n") {
		t.Error("the refused save wrote")
	}
	if _, err := v.save("A.md", "Next\n", ver2); err != nil {
		t.Errorf("a save from the new version: %v", err)
	}
	if _, err := v.save("Gone.md", "x", ver2); !errors.Is(err, errNotFound) {
		t.Errorf("a save to a missing note: %v", err)
	}
	if _, err := v.save("A.md", strings.Repeat("x", maxNote+1), mustVer(t, v, "A.md")); err == nil {
		t.Error("a note over maxNote was saved")
	}
	if ents, _ := os.ReadDir(v.dir); slices.ContainsFunc(ents, func(e os.DirEntry) bool { return strings.HasPrefix(e.Name(), tempPrefix) }) {
		t.Error("a temporary file was left")
	}
}

func mustVer(t *testing.T, v *vault, p string) string {
	t.Helper()
	_, ver, err := v.text(p)
	if err != nil {
		t.Fatal(err)
	}
	return ver
}

// TestPaths: what an address names stays inside the notes folder, out of the trash, hidden files and temporary files.
func TestPaths(t *testing.T) {
	for _, s := range []string{"../x", "a/../../x", ".trash/A", "a/.git/x", ".cahier-write-1.tmp", "a//b", "/../x"} {
		if p, ok := notePath(s); ok && !strings.HasPrefix(p, "a/b") {
			t.Errorf("notePath(%q) = %q", s, p)
		}
	}
	if p, ok := notePath("/Work/Plan/"); !ok || p != "Work/Plan.md" {
		t.Errorf("notePath of a plain note: %q %v", p, ok)
	}
	for _, s := range []string{"../x.png", ".trash/x.png", "a/.x/y.png", "a/b.md", ""} {
		if _, ok := cleanAttachment(s); ok {
			t.Errorf("cleanAttachment(%q) passed", s)
		}
	}
	if _, ok := cleanAttachment("Work/attachments/x.png"); !ok {
		t.Error("an attachment is refused")
	}
	for in, want := range map[string]string{"a/b": "a-b", `What? "Yes": <no>`: "What- -Yes-- -no-", " .hidden ": "hidden", "#tag^x[y]": "-tag-x-y-", "..": ""} {
		if got := fileName(in); got != want {
			t.Errorf("fileName(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestSymlinkOut: a link in the folder to a file outside the notes folder is never read through.
func TestSymlinkOut(t *testing.T) {
	v := newTestVault(t)
	secret := filepath.Join(t.TempDir(), "secret.md")
	os.WriteFile(secret, []byte("secret"), 0o600)
	if err := os.Symlink(secret, filepath.Join(v.dir, "Out.md")); err != nil {
		t.Skip(err)
	}
	if err := os.Symlink(filepath.Dir(secret), filepath.Join(v.dir, "Dir")); err != nil {
		t.Skip(err)
	}
	v.scan()
	if _, err := v.readFile("Out.md"); err == nil {
		t.Error("a note was read through a link out of the folder")
	}
	if _, err := v.readFile("Dir/secret.md"); err == nil {
		t.Error("a note was read through a folder link out of the folder")
	}
	if _, _, err := v.open("Dir/secret.md"); err == nil {
		t.Error("a file was served through a folder link out of the folder")
	}
}

// TestCreate makes free names: Untitled, Untitled 2; the Inbox is made when needed.
func TestCreate(t *testing.T) {
	v := newTestVault(t)
	a, err := v.create(inboxDir, untitled, "")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := v.create(inboxDir, untitled, "text")
	if a != "Inbox/Untitled.md" || b != "Inbox/Untitled 2.md" {
		t.Errorf("made %q and %q", a, b)
	}
	if v.get(b) == nil || !v.hasFolder(inboxDir) {
		t.Error("the new note or the Inbox isn't known")
	}
	if _, err := v.create("../x", "A", ""); err == nil {
		t.Error("a note was made outside")
	}
}

// TestRelocate renames and moves a note; its links and pictures still lead where they did, others are left alone.
func TestRelocate(t *testing.T) {
	v := newTestVault(t,
		"Work/Projects/Roof.md", "![s](attachments/s.png) [b](../Budget.md) [web](https://example.com/x.md) [missing](nowhere.md) <img src=\"attachments/s.png\">\n",
		"Work/Projects/attachments/s.png", "png",
		"Work/Budget.md", "b",
		"Home/Roof 2.md", "taken",
	)
	to, err := v.relocate("Work/Projects/Roof.md", "Home", "Roof 2")
	if !errors.Is(err, errExists) {
		t.Fatalf("onto another note: %q %v", to, err)
	}
	to, err = v.relocate("Work/Projects/Roof.md", "Home", "Roof 2027")
	if err != nil || to != "Home/Roof 2027.md" {
		t.Fatalf("moved to %q: %v", to, err)
	}
	got := mustRead(t, v, to)
	for _, want := range []string{"](../Work/Projects/attachments/s.png)", "](../Work/Budget.md)", "](https://example.com/x.md)", "](nowhere.md)", `src="../Work/Projects/attachments/s.png"`} {
		if !strings.Contains(got, want) {
			t.Errorf("after the move, no %s in\n%s", want, got)
		}
	}
	if v.get("Work/Projects/Roof.md") != nil || v.get(to) == nil {
		t.Error("the index wasn't updated")
	}
	if _, err := v.relocate(to, "", "a/b"); err != nil { // a slash in a title is no folder
		t.Errorf("a title with a slash: %v", err)
	}
	if v.get("a-b.md") == nil {
		t.Error("the title with a slash")
	}
}

// TestTrash: a note goes to the trash, comes back, and is gone for good after a purge or trashFor.
func TestTrash(t *testing.T) {
	v := newTestVault(t, "Work/A.md", "a", "Work/B.md", "b")
	if _, err := v.toTrash("Work/A.md"); err != nil {
		t.Fatal(err)
	}
	if v.get("Work/A.md") != nil {
		t.Error("a trashed note is still listed")
	}
	if l := v.trashList(); len(l) != 1 || l[0].Path != "Work/A.md" {
		t.Fatalf("the trash: %+v", l)
	}
	os.WriteFile(filepath.Join(v.dir, "Work/A.md"), []byte("new A"), 0o600)
	v.scan()
	back, err := v.restore("Work/A.md")
	if err != nil || back == "Work/A.md" {
		t.Errorf("restored over a new note of the same name: %q %v", back, err)
	}
	v.toTrash("Work/B.md")
	if err := v.purge("Work/B.md"); err != nil {
		t.Fatal(err)
	}
	if len(v.trashList()) != 0 {
		t.Errorf("after the purge: %+v", v.trashList())
	}
	v.toTrash(back)
	v.now = func() time.Time { return time.Now().Add(trashFor + time.Hour) }
	if l := v.readTrash(); len(l) != 0 {
		t.Errorf("kept past trashFor: %+v", l)
	}
	if _, err := os.Stat(filepath.Join(v.dir, trashDir, back)); !os.IsNotExist(err) {
		t.Error("the old note's file is still in the trash")
	}
}

// TestTrashScanWaitsForNewTimestamp: a note last edited long ago and trashed just now isn't let go of by a look at the
// trash that comes in the middle of the move.
func TestTrashScanWaitsForNewTimestamp(t *testing.T) {
	v := newTestVault(t, "Old.md", "old but newly trashed")
	now := time.Now()
	old := now.Add(-2 * trashFor)
	if err := v.root.Chtimes("Old.md", old, old); err != nil {
		t.Fatal(err)
	}
	moved, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	v.now = func() time.Time {
		if calls.Add(1) == 1 {
			close(moved)
			<-release
		}
		return now
	}
	trashed := make(chan error, 1)
	go func() { _, err := v.toTrash("Old.md"); trashed <- err }()
	select {
	case <-moved:
	case err := <-trashed:
		t.Fatalf("move didn't reach the timestamp update: %v", err)
	}
	scanned := make(chan error, 1)
	go func() { scanned <- v.scan() }()
	var scanErr error
	finished := false
	select {
	case scanErr = <-scanned:
		finished = true
	case <-time.After(100 * time.Millisecond):
	}
	close(release)
	if err := <-trashed; err != nil {
		t.Fatal(err)
	}
	if !finished {
		scanErr = <-scanned
	}
	if scanErr != nil {
		t.Fatal(scanErr)
	}
	if _, err := v.root.Stat(".trash/Old.md"); err != nil {
		t.Fatalf("newly trashed old note disappeared: %v", err)
	}
}

// TestFolders adds, renames and removes notebooks and sections; one with notes isn't removed.
func TestFolders(t *testing.T) {
	v := newTestVault(t, "Work/A.md", "a")
	d, err := v.mkdir("Work", "Clients")
	if err != nil || d != "Work/Clients" {
		t.Fatalf("mkdir: %q %v", d, err)
	}
	if _, err := v.mkdir("Work", "clients"); !errors.Is(err, errTaken) {
		t.Errorf("a second Clients: %v", err)
	}
	for _, bad := range []string{"", "..", "attachments"} {
		if d, err := v.mkdir("", bad); err == nil {
			t.Errorf("mkdir %q made %q", bad, d)
		}
	}
	if d, err := v.mkdir("", ".x"); err != nil || d != "x" { // a name, never a hidden folder
		t.Errorf("mkdir .x: %q %v", d, err)
	}
	v.removeDir("x")
	if d, err = v.renameDir("Work", "Job"); err != nil || d != "Job" {
		t.Fatalf("rename: %q %v", d, err)
	}
	if v.get("Job/A.md") == nil || !v.hasFolder("Job/Clients") || v.hasFolder("Work") {
		t.Errorf("after the rename: %q", v.folderList())
	}
	if err := v.removeDir("Job"); !errors.Is(err, errNotEmpty) {
		t.Errorf("removing a notebook with a note: %v", err)
	}
	if err := v.removeDir("Job/Clients"); err != nil {
		t.Error(err)
	}
	if v.hasFolder("Job/Clients") {
		t.Error("the removed section is still listed")
	}
}

// TestAttach stores a file next to its note, with a free name, and refuses one that's too large.
func TestAttach(t *testing.T) {
	v := newTestVault(t, "Work/A.md", "a")
	a, err := v.attach("Work/A.md", "../../sketch.png", strings.NewReader("png"))
	if err != nil || a != "attachments/sketch.png" {
		t.Fatalf("attach: %q %v", a, err)
	}
	b, _ := v.attach("Work/A.md", "sketch.png", strings.NewReader("png"))
	if b != "attachments/sketch 2.png" {
		t.Errorf("the second: %q", b)
	}
	if _, err := v.attach("Work/Gone.md", "x.png", strings.NewReader("x")); !errors.Is(err, errNotFound) {
		t.Errorf("for a missing note: %v", err)
	}
	if _, err := v.attach("Work/A.md", "big.bin", strings.NewReader(strings.Repeat("x", maxAttach+1))); err == nil {
		t.Error("a file over maxAttach was kept")
	}
	if _, err := os.Stat(filepath.Join(v.dir, "Work/attachments/big.bin")); !os.IsNotExist(err) {
		t.Error("the refused file was left")
	}
}

// caseSensitive skips a test unless the temp folder tells case apart, as the router's ext4 does (on a Mac: TMPDIR on a
// case-sensitive volume).
func caseSensitive(t *testing.T) {
	t.Helper()
	d := t.TempDir()
	os.WriteFile(filepath.Join(d, "A"), nil, 0o600)
	if _, err := os.Stat(filepath.Join(d, "a")); err == nil {
		t.Skip("the temp folder ignores case")
	}
}

// TestCaseRenameKeepsOther: where the drive tells case apart, a rename to another note's or folder's name in another
// case is taken, never a write over it.
func TestCaseRenameKeepsOther(t *testing.T) {
	caseSensitive(t)
	v := newTestVault(t, "Todo.md", "keep me", "X.md", "x", "Clients/a.md", "a", "clients/b.md", "b")
	os.WriteFile(filepath.Join(v.dir, "todo.md"), []byte("made on the router"), 0o600) // as another app might
	v.scan()
	if _, err := v.relocate("todo.md", "", "Todo"); !errors.Is(err, errExists) {
		t.Errorf("a rename onto another note in another case: %v, want errExists", err)
	}
	if got := mustRead(t, v, "Todo.md"); got != "keep me" {
		t.Errorf("Todo.md holds %q", got)
	}
	if _, err := v.renameDir("clients", "Clients"); !errors.Is(err, errTaken) {
		t.Errorf("a folder renamed onto another in another case: %v, want errTaken", err)
	}
	if _, err := v.relocate("X.md", "", "TODO"); !errors.Is(err, errExists) {
		t.Errorf("a note named as another in another case, which the Mac can't tell apart: %v", err)
	}
}

// TestCaseOnlyRename: a note's own name in another case is a rename, where the drive ignores case too.
func TestCaseOnlyRename(t *testing.T) {
	v := newTestVault(t, "Plan.md", "the plan")
	to, err := v.relocate("Plan.md", "", "plan")
	if err != nil || to != "plan.md" {
		t.Fatalf("%q, %v", to, err)
	}
	if got := mustRead(t, v, "plan.md"); got != "the plan" {
		t.Errorf("plan.md holds %q", got)
	}
}

// TestRemoveDirKeepsFiles: a notebook with a file in it that isn't a note isn't empty; one with pictures alone is.
func TestRemoveDirKeepsFiles(t *testing.T) {
	v := newTestVault(t, "Work/budget.xlsx", "numbers", "Old/Notes.MD", "a note in caps", "Pics/attachments/a.png", "png")
	for _, d := range []string{"Work", "Old"} {
		if err := v.removeDir(d); !errors.Is(err, errNotEmpty) {
			t.Errorf("%s removed: %v, want errNotEmpty", d, err)
		}
	}
	if _, err := os.Stat(filepath.Join(v.dir, "Work", "budget.xlsx")); err != nil {
		t.Error(err)
	}
	if err := v.removeDir("Pics"); err != nil {
		t.Errorf("a notebook with pictures alone: %v", err)
	}
}

func TestMoveKeepsLiteralLinks(t *testing.T) {
	const link = "[budget](Budget.md)"
	literals := "---\nexample: " + link + "\n---\n`" + link + "`\n\n```\n" + link + "\n```\n\n    " + link + "\n\n"
	v := newTestVault(t, "Work/Guide.md", literals+link, "Work/Budget.md", "figures")
	to, err := v.relocate("Work/Guide.md", "Inbox", "Guide")
	if err != nil {
		t.Fatal(err)
	}
	if got := mustRead(t, v, to); got != literals+"[budget](../Work/Budget.md)" {
		t.Errorf("moving the guide altered its examples or missed its link:\n%s", got)
	}
}

func TestMoveKeepsReadableSize(t *testing.T) {
	const link = "![pic](attachments/p.png)\n"
	body := link + strings.Repeat("a", maxNote-len(link))
	v := newTestVault(t, "Work/Plan.md", body, "Work/attachments/p.png", "pic")
	if _, err := v.relocate("Work/Plan.md", "Inbox", "New"); err == nil ||
		v.get("Inbox/New.md") != nil || mustRead(t, v, "Work/Plan.md") != body {
		t.Error("the longer link left a note too large to read")
	}
	if v.exists("Inbox") {
		t.Error("something moved before the size was known")
	}
}

// TestMoveKeepsNewFile: another program changes a note as it's moved, and writes a new one under its old name: the move
// fails, and both are kept.
func TestMoveKeepsNewFile(t *testing.T) {
	const text = "[b](Budget.md)\n"
	for range 50 {
		v := newTestVault(t, "Work/Guide.md", text, "Work/Budget.md", "b", "Home/Keep.md", "k")
		old, moved := filepath.Join(v.dir, "Work/Guide.md"), filepath.Join(v.dir, "Home/Guide.md")
		done := make(chan bool)
		stop := make(chan struct{})
		go func() {
			defer close(done)
			for {
				select {
				case <-stop:
					return
				default:
				}
				if f, err := os.OpenFile(moved, os.O_WRONLY|os.O_APPEND, 0); err == nil {
					os.WriteFile(old, []byte("new text"), 0o600)
					f.WriteString("more")
					f.Close()
					return
				}
			}
		}()
		_, err := v.relocate("Work/Guide.md", "Home", "Guide")
		close(stop)
		<-done
		if err == nil { // the other program came too late
			continue
		}
		if got := mustRead(t, v, "Work/Guide.md"); got != "new text" {
			t.Errorf("the new note is now %q", got)
		}
		if got, _ := os.ReadFile(moved); string(got) != text+"more" {
			t.Errorf("the moved note is now %q", got)
		}
		if v.get("Work/Guide.md") == nil || v.get("Home/Guide.md") == nil {
			t.Error("not both are in the lists")
		}
		if ve := vaultError(""); !errors.As(err, &ve) || !strings.Contains(ve.Error(), "“Home/Guide”") {
			t.Errorf("it says %v", err)
		}
		return
	}
	t.Skip("the other program never came in time")
}

// TestNoFileReplaced: another program makes notes of the same names at the same moment as Cahier makes, moves, and
// restores them: every text is still there.
func TestNoFileReplaced(t *testing.T) {
	const n = 40
	v := newTestVault(t, "Work/Keep.md", "k")
	texts := map[string]bool{}
	for i := range n {
		id := strconv.Itoa(i)
		if _, err := v.create("Work", "trashed"+id, "restored "+id); err != nil {
			t.Fatal(err)
		}
		if _, err := v.toTrash("Work/trashed" + id + ".md"); err != nil {
			t.Fatal(err)
		}
		if _, err := v.create("Home", "moved"+id, "moved "+id); err != nil {
			t.Fatal(err)
		}
	}
	var at atomic.Int64 // the number Cahier is at
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := range n {
			for at.Load() < int64(i) {
			}
			for _, name := range []string{"made", "trashed", "moved"} {
				p := filepath.Join(v.dir, "Work", name+strconv.Itoa(i)+".md")
				if f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600); err == nil {
					f.WriteString("other " + name + strconv.Itoa(i))
					f.Close()
					texts["other "+name+strconv.Itoa(i)] = true
				}
			}
		}
	}()
	for i := range n {
		id := strconv.Itoa(i)
		at.Store(int64(i))
		if _, err := v.restore("Work/trashed" + id + ".md"); err != nil {
			t.Error(err)
		}
		if _, err := v.create("Work", "made"+id, "made "+id); err != nil {
			t.Error(err)
		}
		if _, err := v.relocate("Home/moved"+id+".md", "Work", "moved"+id); err != nil && !errors.Is(err, errExists) {
			t.Error(err)
		}
	}
	<-done
	for i := range n {
		id := strconv.Itoa(i)
		texts["restored "+id], texts["made "+id], texts["moved "+id] = true, true, true
	}
	filepath.WalkDir(v.dir, func(p string, d fs.DirEntry, _ error) error {
		if !d.IsDir() {
			b, _ := os.ReadFile(p)
			delete(texts, string(b))
		}
		return nil
	})
	if len(texts) > 0 {
		t.Errorf("%d texts are gone: %.300s", len(texts), slices.Collect(maps.Keys(texts)))
	}
}

// TestMoveNew: a move onto a file leaves both as they were.
func TestMoveNew(t *testing.T) {
	v := newTestVault(t, "Work/A.md", "a", "Home/A.md", "other", "Home/B.md", "b")
	if err := v.moveNew("Work/A.md", "Home/A.md"); !errors.Is(err, errExists) {
		t.Errorf("onto a note: %v", err)
	}
	if mustRead(t, v, "Work/A.md") != "a" || mustRead(t, v, "Home/A.md") != "other" {
		t.Error("one of the notes changed")
	}
	if err := v.moveNew("Work/A.md", "Top.md"); err != nil || mustRead(t, v, "Top.md") != "a" || v.exists("Work/A.md") {
		t.Errorf("to a free name: %v", err)
	}
	if err := v.moveNew("Work/None.md", "Home/None.md"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a note that isn't there: %v", err)
	}
}

func TestRemoveDirTrashError(t *testing.T) {
	v := newTestVault(t, "Old/attachments/pic.png", "pic", removed, "not a directory")
	// Repair the fixture after a short wait so a regression fails rather than hanging the suite.
	timer := time.AfterFunc(2*time.Second, func() { os.Remove(filepath.Join(v.dir, removed)) })
	defer timer.Stop()
	if err := v.removeDir("Old"); err == nil {
		t.Fatal("the notebook was removed despite the storage error")
	}
	if got := mustRead(t, v, "Old/attachments/pic.png"); got != "pic" {
		t.Error("the original notebook changed")
	}
}

func TestMarkdownAttachment(t *testing.T) {
	v := newTestVault(t, "Work/Plan.md", "body")
	if _, err := v.attach("Work/Plan.md", "Other.md", strings.NewReader("another note")); err == nil {
		t.Error("upload accepted a file it can't link to")
	}
	if _, err := v.root.Lstat("Work/attachments/Other.md"); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the rejected upload left a file: %v", err)
	}
}

// TestRemovedNames: a notebook and a section removed in the same second each get an entry of their own in the
// trash's hidden folder, named by kind and time, under which the folder keeps its path.
func TestRemovedNames(t *testing.T) {
	v := newTestVault(t, "A/attachments/a.png", "a", "B/attachments/b.png", "b", "C/S/attachments/c.png", "c")
	at := time.Unix(1800000000, 0)
	v.now = func() time.Time { return at }
	for _, d := range []string{"A", "B", "C/S"} {
		if err := v.removeDir(d); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range []string{"notebook-1800000000/A", "notebook-1800000000-2/B", "section-1800000000/C/S"} {
		if _, err := os.Stat(filepath.Join(v.dir, removed, filepath.FromSlash(p))); err != nil {
			t.Error(err)
		}
	}
	if l := v.removedList(); len(l) != 3 || !l[2].section || !l[1].at.Equal(at) {
		t.Errorf("removed: %+v", l)
	}
}

// TestRemovedFolderPurged: a removed notebook goes from the trash, all of it, after the trash's 30 days.
func TestRemovedFolderPurged(t *testing.T) {
	v := newTestVault(t, "Work/attachments/pic.png", "png")
	if err := v.removeDir("Work"); err != nil {
		t.Fatal(err)
	}
	count := func() (n int) {
		filepath.WalkDir(filepath.Join(v.dir, trashDir), func(_ string, d os.DirEntry, err error) error {
			if err == nil && !d.IsDir() {
				n++
			}
			return nil
		})
		return n
	}
	v.readTrash()
	if count() != 1 {
		t.Fatal("the removed notebook went at once")
	}
	v.now = func() time.Time { return time.Now().Add(trashFor + time.Hour) }
	v.readTrash()
	if n := count(); n > 0 {
		t.Errorf("%d files in the trash after its 30 days", n)
	}
}

// TestTrashSameName: a second note of a name the trash has already goes in beside it; both come back.
func TestTrashSameName(t *testing.T) {
	v := newTestVault(t, "Inbox/Untitled.md", "first")
	if _, err := v.toTrash("Inbox/Untitled.md"); err != nil {
		t.Fatal(err)
	}
	if _, err := v.create("Inbox", "", "second"); err != nil {
		t.Fatal(err)
	}
	if _, err := v.toTrash("Inbox/Untitled.md"); err != nil {
		t.Fatal(err)
	}
	l := v.trashList()
	if len(l) != 2 || len(v.readTrash()) != 2 {
		t.Fatalf("the trash lists %d, holds %d", len(l), len(v.readTrash()))
	}
	got := map[string]bool{}
	for _, tr := range l {
		to, err := v.restore(tr.Path)
		if err != nil {
			t.Fatal(err)
		}
		got[mustRead(t, v, to)] = true
	}
	if !got["first"] || !got["second"] {
		t.Errorf("restored: %v", got)
	}
}

// TestSaveFront: a save keeps the front matter whole where the file ends on its closing ---, and text that would read
// as front matter (a divider first, then another) reads back as it was written, and saves again.
func TestSaveFront(t *testing.T) {
	v := newTestVault(t, "A.md", "---\npinned: true\n---", "B.md", "x\n")
	_, ver, err := v.text("A.md")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := v.save("A.md", "Hello\n", ver); err != nil {
		t.Fatal(err)
	}
	if front, body := splitFront(mustRead(t, v, "A.md")); !parseFront(front).pinned || body != "Hello\n" {
		t.Errorf("after the save: front %q, body %q", front, body)
	}
	_, ver, _ = v.text("B.md")
	text := "---\n\nIntro\n\n---\n\nMore\n"
	ver, err = v.save("B.md", text, ver)
	if err != nil {
		t.Fatal(err)
	}
	if body, _, _ := v.text("B.md"); body != text {
		t.Errorf("the editor gets back %q, saved %q", body, text)
	}
	if _, err := v.save("B.md", text+"typed\n", ver); err != nil {
		t.Errorf("the next save: %v", err)
	}
	if err := v.change("B.md", "", func(s string) (string, error) { return setFront(s, "pinned", ""), nil }); err != nil {
		t.Fatal(err)
	}
	if body, _, _ := v.text("B.md"); body != text+"typed\n" {
		t.Errorf("after an unpin the editor gets %q", body)
	}
}

// TestSaveUnchanged: a save of the text as it is writes nothing: the note keeps its time, and its place in the lists.
func TestSaveUnchanged(t *testing.T) {
	v := newTestVault(t, "A.md", "---\ncolor: red\n---\nSame\n")
	old := time.Now().Add(-time.Hour)
	os.Chtimes(filepath.Join(v.dir, "A.md"), old, old)
	_, ver, _ := v.text("A.md")
	if _, err := v.save("A.md", "Same\n", ver); err != nil {
		t.Fatal(err)
	}
	if info, _ := os.Stat(filepath.Join(v.dir, "A.md")); !info.ModTime().Equal(old) {
		t.Errorf("written: its time is now %v", info.ModTime())
	}
}

// TestWriteChecksFile: a write to the file by something else since the note was read isn't replaced by Cahier's.
func TestWriteChecksFile(t *testing.T) {
	v := newTestVault(t, "A.md", "as read\n")
	_, was, err := v.readStamped("A.md")
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(v.dir, "A.md"), []byte("written on the Mac meanwhile\n"), 0o600)
	if err := v.writeFile("A.md", []byte("Cahier's\n"), was); !errors.Is(err, errConflict) {
		t.Errorf("write over a newer file: %v, want errConflict", err)
	}
	if got := mustRead(t, v, "A.md"); got != "written on the Mac meanwhile\n" {
		t.Errorf("the note now holds %q", got)
	}
}

// TestClaudeChangeChecksFile: a change of Claude's to a note something else writes between Cahier's read and its write
// isn't made, and doesn't count as what Claude left there: its next change keeps the text as it is again.
func TestClaudeChangeChecksFile(t *testing.T) {
	v := newTestVault(t, "A.md", "as read\n")
	outside := "written elsewhere meanwhile\n"
	kept := ""
	err := v.changeWith("A.md", "", func(s string) (string, error) {
		os.WriteFile(filepath.Join(v.dir, "A.md"), []byte(outside), 0o600)
		return "Claude's\n", nil
	}, &kept)
	if !errors.Is(err, errConflict) || mustRead(t, v, "A.md") != outside {
		t.Fatalf("a change over a newer file: %v, the note holds %q", err, mustRead(t, v, "A.md"))
	}
	if _, ok := v.claudeLeft["A.md"]; ok {
		t.Error("a change that wasn't made counts as Claude's")
	}
	kept = ""
	if err := v.changeWith("A.md", "", func(string) (string, error) { return "Claude's\n", nil }, &kept); err != nil || kept == "" {
		t.Errorf("the next change: %v, kept %q", err, kept)
	}
}

// TestScanKeepsNewNote: a look at the folder that began before Cahier made a note doesn't drop it from the index.
func TestScanKeepsNewNote(t *testing.T) {
	var files []string
	for i := range 2000 {
		files = append(files, "Work/"+itoa(i)+".md", "x")
	}
	v := newTestVault(t, files...)
	start := time.Now()
	v.scan()
	walk := time.Since(start)
	missing := 0
	for i := range 100 {
		done := make(chan struct{})
		go func() { v.scan(); close(done) }()
		time.Sleep(walk * time.Duration(i%10) / 10)
		p, err := v.create("Inbox", "", "")
		if err != nil {
			t.Fatal(err)
		}
		<-done
		if v.get(p) == nil {
			missing++
		}
	}
	if missing > 0 {
		t.Errorf("%d of 100 new notes not in the index after a look that ran as they were made", missing)
	}
}

// TestAttachLetsSavesBy: a file still coming in doesn't keep a save of another note waiting.
func TestAttachLetsSavesBy(t *testing.T) {
	v := newTestVault(t, "A.md", "a", "B.md", "b")
	pr, pw := io.Pipe()
	defer pw.Close()
	go v.attach("A.md", "video.mov", pr)
	pw.Write([]byte("first bytes"))
	_, ver, _ := v.text("B.md")
	done := make(chan error, 1)
	go func() { _, err := v.save("B.md", "b2", ver); done <- err }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Error("a save waited on an upload still coming in")
	}
}

// TestFreeOnError: a folder Cahier can't look into gives an error at once, not a search for a free name that never ends.
func TestFreeOnError(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root looks into every folder")
	}
	v := newTestVault(t, "Locked/A.md", "a")
	locked := filepath.Join(v.dir, "Locked")
	os.Chmod(locked, 0o600)
	t.Cleanup(func() { os.Chmod(locked, 0o700) })
	done := make(chan error, 1)
	go func() { _, err := v.create("Locked", "x", ""); done <- err }()
	select {
	case err := <-done:
		if err == nil {
			t.Error("made a note in a folder it can't look into")
		}
	case <-time.After(2 * time.Second):
		t.Error("create didn't return")
	}
}

// TestFailedMoveKeepsLinks: a move that fails leaves the note as it was, its links to its folder's files too.
func TestFailedMoveKeepsLinks(t *testing.T) {
	text := "![p](attachments/p.png)\n"
	v := newTestVault(t, "Work/Roof.md", text, "Work/attachments/p.png", "png", "Home/Keep.md", "k")
	home := filepath.Join(v.dir, "Home")
	if err := os.Chmod(home, 0o500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(home, 0o700)
	if _, err := v.relocate("Work/Roof.md", "Home", "Roof"); err == nil {
		t.Fatal("a move into a folder that can't take it went through")
	}
	if got := mustRead(t, v, "Work/Roof.md"); got != text {
		t.Errorf("after a failed move the note holds %q", got)
	}
}

// TestWelcomeNote: a new notes folder starts with the welcome note in the Inbox, tagged, for its owner alone; one
// that's there, empty too, doesn't.
func TestWelcomeNote(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "notes")
	v, err := openVault(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(v.close)
	n := v.get(welcomeNote)
	if n == nil || n.Title != "Welcome to Cahier" || !slices.Equal(n.Tags, []string{"cahier", "claude"}) {
		t.Fatalf("the welcome note: %+v", n)
	}
	if info, err := os.Stat(filepath.Join(dir, filepath.FromSlash(welcomeNote))); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("its file: %v %v", info, err)
	}
	os.Remove(filepath.Join(dir, filepath.FromSlash(welcomeNote)))
	again, err := openVault(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(again.close)
	if len(again.all()) != 0 {
		t.Errorf("the welcome note came back: %d notes", len(again.all()))
	}
}
