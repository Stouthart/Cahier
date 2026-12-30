// Command build bundles the editor (src/editor.js, the rich editor, and src/markdown.js, its Markdown view, with the
// npm packages fetch.sh fetched) into web/static, with esbuild's Go library, so no Node is needed:
//
//	tools/editor/fetch.sh && (cd tools/editor && go run .)
//
// It also makes build.nosync/roundtrip.js, md.js alone, for the round trip test, and build.nosync/quiet.js, the editor's
// wait before it leaves or changes views, for the wait test, and build.nosync/looks.js, the Markdown view's colors, for
// the looks test (editor_test.go).
package main

import (
	"fmt"
	"os"

	"github.com/evanw/esbuild/pkg/api"
)

func main() {
	ok := bundle("src/editor.js", "../../web/static/editor.js", "Cahier's editor: tools/editor/src/editor.js with ProseMirror and markdown-it (MIT)") &&
		bundle("src/markdown.js", "../../web/static/markdown.js", "Cahier's Markdown view: tools/editor/src/markdown.js with CodeMirror (MIT)") &&
		bundle("src/roundtrip.js", "../../build.nosync/roundtrip.js", "md.js for the round trip test") &&
		bundle("src/quiet-test.js", "../../build.nosync/quiet.js", "quiet.js for the wait test") &&
		bundle("src/looks-test.js", "../../build.nosync/looks.js", "the Markdown view's colors for the looks test")
	if !ok {
		os.Exit(1)
	}
}

func bundle(entry, out, what string) bool {
	r := api.Build(api.BuildOptions{
		EntryPoints:       []string{entry},
		Bundle:            true,
		Format:            api.FormatIIFE,
		Target:            api.ES2020,
		MinifyWhitespace:  true,
		MinifyIdentifiers: true,
		MinifySyntax:      true,
		LegalComments:     api.LegalCommentsEndOfFile,
		NodePaths:         []string{"../../build.nosync/editor/node_modules"},
		Outfile:           out,
		Banner:            map[string]string{"js": "/* " + what + ", bundled by tools/editor/build.go; the licenses of its packages are in licenses.txt. */"},
		Write:             true,
	})
	for _, m := range r.Errors {
		fmt.Fprintln(os.Stderr, m.Text, m.Location)
	}
	for _, m := range r.Warnings {
		fmt.Fprintln(os.Stderr, "warning:", m.Text, m.Location)
	}
	if len(r.Errors) > 0 {
		return false
	}
	fi, err := os.Stat(out)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return false
	}
	fmt.Printf("%s: %d bytes\n", out, fi.Size())
	return true
}
