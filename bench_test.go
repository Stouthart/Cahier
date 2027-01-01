package main

import (
	"fmt"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// benchVault writes a vault the size of a real one into dir: 2,000 notes of 1 to 20 kB in 30 notebooks (a third with
// sections), a third with checkboxes, some pinned, colored, tagged, with pictures, links and code; each its own time.
func benchVault(tb testing.TB, dir string) {
	tb.Helper()
	r := rand.New(rand.NewPCG(1, 2))
	words := strings.Fields("the roof plan for next week needs a new quote from the builder and a call about tiles " +
		"garden budget meeting notes coffee train ticket holiday Paris receipt invoice server router backup drive " +
		"Helmond Eindhoven song album speaker volume café über naïve")
	sentence := func(n int) string {
		var b strings.Builder
		for i := range n {
			if i > 0 {
				b.WriteByte(' ')
			}
			b.WriteString(words[r.IntN(len(words))])
		}
		return b.String()
	}
	var dirs []string
	for i := range 30 {
		d := fmt.Sprintf("Book %02d", i)
		dirs = append(dirs, d)
		if i%3 == 0 {
			dirs = append(dirs, d+"/Section A", d+"/Section B")
		}
	}
	dirs = append(dirs, "") // some at the top
	now := time.Now()
	for i := range 2000 {
		d := dirs[r.IntN(len(dirs))]
		var b strings.Builder
		var front []string
		if r.IntN(10) == 0 {
			front = append(front, "pinned: true")
		}
		if r.IntN(7) == 0 {
			front = append(front, "color: "+colors[r.IntN(len(colors))])
		}
		if r.IntN(5) == 0 {
			front = append(front, fmt.Sprintf("tags: [t%d, area/t%d]", r.IntN(40), r.IntN(10)))
		}
		if len(front) > 0 {
			b.WriteString("---\n" + strings.Join(front, "\n") + "\n---\n")
		}
		title := fmt.Sprintf("Note %04d %s", i, sentence(2))
		if r.IntN(2) == 0 {
			b.WriteString("# " + title + "\n\n")
		}
		want := 1000 + r.IntN(19000)
		tasks := r.IntN(3) == 0
		for b.Len() < want {
			switch r.IntN(10) {
			case 0:
				b.WriteString("## " + sentence(3) + "\n\n")
			case 1:
				for range 1 + r.IntN(5) {
					if tasks {
						mark := " "
						if r.IntN(3) == 0 {
							mark = "x"
						}
						b.WriteString("- [" + mark + "] " + sentence(5) + "\n")
					} else {
						b.WriteString("- " + sentence(6) + "\n")
					}
				}
				b.WriteString("\n")
			case 2:
				b.WriteString("```go\nfunc main() {\n\tfmt.Println(\"" + sentence(4) + "\")\n}\n```\n\n")
			case 3:
				if r.IntN(4) == 0 {
					b.WriteString("![photo](attachments/p" + fmt.Sprint(i) + ".jpg)\n\n")
				} else {
					b.WriteString("See [" + sentence(2) + "](../Other.md) and https://example.com/" + words[r.IntN(len(words))] + ".\n\n")
				}
			default:
				b.WriteString(sentence(20+r.IntN(60)) + " `code` **bold** #tag" + fmt.Sprint(r.IntN(25)) + ".\n\n")
			}
		}
		p := filepath.Join(dir, filepath.FromSlash(d), title+".md")
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			tb.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(b.String()), 0o600); err != nil {
			tb.Fatal(err)
		}
		t := now.Add(-time.Duration(r.IntN(365*24)) * time.Hour)
		os.Chtimes(p, t, t)
	}
}

// BenchmarkPages serves the pages over that vault, as a browser asks for them (gzip).
func BenchmarkPages(b *testing.B) {
	dir := b.TempDir()
	benchVault(b, dir)
	v, err := openVault(dir)
	if err != nil {
		b.Fatal(err)
	}
	defer v.close()
	w := newWeb(v)
	h := w.routes()
	var note string
	for _, n := range v.all() {
		if n.Size > 8000 && len(n.Tasks) > 0 {
			note = noteAddr(n.Path)
			break
		}
	}
	for _, c := range []struct{ name, addr string }{
		{"all", "/"},
		{"book", "/f/Book%2003"},
		{"search", "/search?q=roof+builder"},
		{"search-miss", "/search?q=nowhere"},
		{"tag", "/tag/tag7"},
		{"todo", "/todo"},
		{"note", note},
		{"editor.js", "/static/editor.js?v=" + w.assetHash},
	} {
		b.Run(c.name, func(b *testing.B) {
			req := httptest.NewRequest("GET", c.addr, nil)
			req.Header.Set("Accept-Encoding", "gzip, deflate, br")
			b.ReportAllocs()
			for b.Loop() {
				rec := httptest.NewRecorder()
				h.ServeHTTP(rec, req)
				if rec.Code != http.StatusOK {
					b.Fatalf("%s: %d", c.addr, rec.Code)
				}
			}
		})
	}
}

// BenchmarkVault is the index: the look every watchEvery when nothing changed, which runs as long as Cahier does,
// and the whole build at start.
func BenchmarkVault(b *testing.B) {
	dir := b.TempDir()
	benchVault(b, dir)
	v, err := openVault(dir)
	if err != nil {
		b.Fatal(err)
	}
	defer v.close()
	b.Run("poll", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if err := v.scan(); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("describe", func(b *testing.B) { // the open below without the drive: what the index makes of the text
		type file struct {
			n *note
			b []byte
		}
		var files []file
		for _, n := range v.all() {
			text, err := v.readFile(n.Path)
			if err != nil {
				b.Fatal(err)
			}
			files = append(files, file{n, text})
		}
		b.ReportAllocs()
		for b.Loop() {
			for _, f := range files {
				describe(&note{Path: f.n.Path, Dir: f.n.Dir, Title: f.n.Title}, f.b, none)
			}
		}
	})
	b.Run("open", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			v, err := openVault(dir)
			if err != nil {
				b.Fatal(err)
			}
			v.close()
		}
	})
}
