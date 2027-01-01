package main

import (
	"encoding/json"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

const jsc = "/System/Library/Frameworks/JavaScriptCore.framework/Versions/Current/Helpers/jsc"

// TestEditorRoundTrip: the rich editor writes a note back as it read it. After md.js has read a text and written it
// (as the editor does at a save), the note's page is the same, and reading and writing it again changes nothing. It
// runs md.js in macOS's JavaScriptCore (jsc), from build.nosync/roundtrip.js (tools/editor's build); without them
// it's skipped. The notes are testdata/roundtrip's, and those under the folders CAHIER_ROUNDTRIP lists.
func TestEditorRoundTrip(t *testing.T) {
	bundle := filepath.Join("build.nosync", "roundtrip.js")
	if _, err := os.Stat(jsc); err != nil {
		t.Skip("no jsc")
	}
	if _, err := os.Stat(bundle); err != nil {
		t.Skip("no build.nosync/roundtrip.js: run tools/editor's build")
	}
	files, _ := filepath.Glob("testdata/roundtrip/*.md")
	for _, dir := range filepath.SplitList(os.Getenv("CAHIER_ROUNDTRIP")) {
		filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() && (strings.HasPrefix(d.Name(), ".") || d.Name() == "node_modules" || strings.HasSuffix(d.Name(), ".nosync")) {
				if d != nil && d.IsDir() && p != dir {
					return filepath.SkipDir
				}
				return nil
			}
			if !d.IsDir() && strings.HasSuffix(p, ".md") {
				files = append(files, p)
			}
			return nil
		})
	}
	// The editor edits a note's body: its front matter stays the server's.
	tmp := t.TempDir()
	var args []string
	bodies := map[string]string{}
	for i, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		_, body := splitFront(string(b))
		p := filepath.Join(tmp, strings.Repeat("0", 4-len(itoa(i)))+itoa(i)+".md")
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		args = append(args, p)
		bodies[p] = f
	}
	driver := filepath.Join(tmp, "driver.js")
	os.WriteFile(driver, []byte(`const out = {};
for (const f of arguments) { try { const once = roundtrip(readFile(f)); out[f] = [once, roundtrip(once)]; } catch (e) { out[f] = ["", "", String(e)]; } }
print(JSON.stringify(out));
`), 0o600)
	cmd := exec.Command(jsc, append([]string{bundle, driver, "--"}, args...)...)
	outb, err := cmd.Output()
	if err != nil {
		t.Fatalf("jsc: %v", err)
	}
	var out map[string][]string
	if err := json.Unmarshal(outb, &out); err != nil {
		t.Fatalf("jsc's answer: %v\n%.500s", err, outb)
	}
	space := regexp.MustCompile(`\s+`)
	norm := func(s string) string {
		return strings.TrimSpace(space.ReplaceAllString(strings.ReplaceAll(s, "> <", "><"), " "))
	}
	for _, p := range args {
		name, r := bodies[p], out[p]
		if len(r) == 3 {
			t.Errorf("%s: %s", name, r[2])
			continue
		}
		orig, _ := os.ReadFile(p)
		once, twice := r[0], r[1]
		if once != twice {
			t.Errorf("%s: a second round changes it:\n%s", name, diffLines(once, twice))
		}
		dir := filepath.Dir(name)
		a, b := string(render(orig, dir, none)), string(render([]byte(once), dir, none))
		switch {
		case a == b:
		case norm(a) == norm(b):
			t.Logf("%s: the page differs in white space only", name)
		default:
			t.Errorf("%s: the page differs:\n%s\ntext:\n%s", name, diffLines(a, b), diffLines(string(orig), once))
		}
	}
	t.Logf("%d notes", len(args))
}

func itoa(i int) string {
	s := ""
	for {
		s = string(rune('0'+i%10)) + s
		if i /= 10; i == 0 {
			return s
		}
	}
}

// diffLines shows the lines of a and b from the first that differs (a few of each).
func diffLines(a, b string) string {
	x, y := strings.Split(a, "\n"), strings.Split(b, "\n")
	i := 0
	for i < len(x) && i < len(y) && x[i] == y[i] {
		i++
	}
	cut := func(l []string) string {
		if i >= len(l) {
			return "(end)"
		}
		return strings.Join(l[i:min(len(l), i+6)], "\n")
	}
	return "- " + cut(x) + "\n+ " + cut(y)
}

// TestEditorQuiet: the editor leaves a note, or switches to the Markdown view, only when no picture is on its way in
// and all is saved, checked again after every wait (Copilot's two cases: a picture dropped while Done waits for a
// save, and one dropped while the Markdown view loads). It runs quiet.js's cases in jsc, from build.nosync/quiet.js.
func TestEditorQuiet(t *testing.T) {
	bundle := filepath.Join("build.nosync", "quiet.js")
	if _, err := os.Stat(jsc); err != nil {
		t.Skip("no jsc")
	}
	if _, err := os.Stat(bundle); err != nil {
		t.Skip("no build.nosync/quiet.js: run tools/editor's build")
	}
	driver := filepath.Join(t.TempDir(), "driver.js")
	os.WriteFile(driver, []byte(`let out = "none";
quietCases().then((r) => { out = JSON.stringify(r); }, (e) => { out = "error: " + e; });
drainMicrotasks();
print(out);
`), 0o600)
	outb, err := exec.Command(jsc, bundle, driver).Output()
	if err != nil {
		t.Fatalf("jsc: %v", err)
	}
	var out struct {
		DoneDuringSave struct {
			OK      bool
			Saved   []string
			Uploads int
			Unsaved bool
		}
		SwitchDuringLoad struct {
			Lib     *string
			Text    string
			Uploads int
		}
		FailedSave bool
	}
	if err := json.Unmarshal(outb, &out); err != nil {
		t.Fatalf("jsc's answer: %v\n%.500s", err, outb)
	}
	d := out.DoneDuringSave
	if !d.OK || d.Uploads != 0 || d.Unsaved || len(d.Saved) == 0 || d.Saved[len(d.Saved)-1] != "a[pic]" {
		t.Errorf("Done during a save with a picture coming: %+v, want left with a[pic] saved", d)
	}
	s := out.SwitchDuringLoad
	if s.Lib == nil || *s.Lib != "lib" || s.Text != "a[pic]" || s.Uploads != 0 {
		t.Errorf("Markdown view while a picture comes: %+v, want switched with a[pic]", s)
	}
	if out.FailedSave {
		t.Error("a failed save still let the page go")
	}
}

// TestEditorLooks: the Markdown view colors a note's text, also one with a picture or link without words (![](a.png):
// CodeMirror refuses an empty colored stretch, and the colors went off for the whole note). It runs markdown.js's
// decorate in jsc, from build.nosync/looks.js.
func TestEditorLooks(t *testing.T) {
	bundle := filepath.Join("build.nosync", "looks.js")
	if _, err := os.Stat(jsc); err != nil {
		t.Skip("no jsc")
	}
	if _, err := os.Stat(bundle); err != nil {
		t.Skip("no build.nosync/looks.js: run tools/editor's build")
	}
	texts := map[string][]string{
		"# Title\n\n- [x] ~~done~~\n- [ ] open\n\n![](attachments/image%202.png) and [](b)\n": {"cm-md-h@0-0", "cm-md-done@", "cm-md-strike@", "cm-md-mark@"},
		"**bold** *it* `code` [words](there) <b>x</b>\n\n> quote\n":                           {"cm-md-strong@", "cm-md-em@", "cm-md-code@", "cm-md-link@", "cm-md-html@", "cm-md-quote@"},
	}
	var keys []string
	for k := range texts {
		keys = append(keys, k)
	}
	q, _ := json.Marshal(keys)
	driver := filepath.Join(t.TempDir(), "driver.js")
	os.WriteFile(driver, []byte("print(JSON.stringify("+string(q)+".map(looks)));\n"), 0o600)
	outb, err := exec.Command(jsc, bundle, driver).Output()
	if err != nil {
		t.Fatalf("jsc: %v", err)
	}
	var out [][]string
	if err := json.Unmarshal(outb, &out); err != nil || len(out) != len(keys) {
		t.Fatalf("jsc's answer: %v\n%.500s", err, outb)
	}
	for i, k := range keys {
		got := strings.Join(out[i], " ")
		if strings.Contains(got, "error") {
			t.Errorf("%q: %s", k, got)
			continue
		}
		for _, want := range texts[k] {
			if !strings.Contains(got, want) {
				t.Errorf("%q: no %s in %s", k, want, got)
			}
		}
	}
}
