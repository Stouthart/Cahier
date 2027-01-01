package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

// mcpWeb is the app with a password, Claude's access key made, and notes (path: text) in its vault.
func mcpWeb(t *testing.T, notes ...string) (*lockedWeb, string) {
	t.Helper()
	l := withPassword(t)
	k, err := openKey(filepath.Join(t.TempDir(), "claude-key"))
	if err != nil {
		t.Fatal(err)
	}
	l.w.key = k
	l.h = l.w.routes()
	for i := 0; i+1 < len(notes); i += 2 {
		p := filepath.Join(l.w.v.dir, filepath.FromSlash(notes[i]))
		os.MkdirAll(filepath.Dir(p), 0o700)
		if err := os.WriteFile(p, []byte(notes[i+1]), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := l.w.v.scan(); err != nil {
		t.Fatal(err)
	}
	key, err := k.make()
	if err != nil {
		t.Fatal(err)
	}
	return l, key
}

func TestMCPBridgeFraming(t *testing.T) {
	t.Setenv("CAHIER_KEY", "synthetic-fixture")
	t.Setenv("CAHIER_URL", "http://cahier.example")
	if err := cmdMCP(nil, strings.NewReader(""), &bytes.Buffer{}); err == nil {
		t.Error("allowed plain HTTP to a remote host")
	}
	for _, address := range []string{"https:///cahier", "https://user@cahier.example", "https://cahier.example?x=y", "https://cahier.example#test"} {
		t.Setenv("CAHIER_URL", address)
		if err := cmdMCP(nil, strings.NewReader(""), &bytes.Buffer{}); err == nil {
			t.Errorf("allowed %q", address)
		}
	}
	for _, c := range []struct {
		name, want string
	}{
		{"redirect", "redirected the request to https://cahier.example:8792: "},
		{"invalid", "isn't valid JSON"},
		{"formatted", `"result":{}`},
	} {
		t.Run(c.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/mcp" {
					t.Errorf("followed redirect to %q", r.URL.Path)
					w.WriteHeader(http.StatusNotFound)
					return
				}
				if c.name == "redirect" {
					http.Redirect(w, r, "https://cahier.example:8792/mcp?x=y", http.StatusTemporaryRedirect)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				if c.name == "invalid" {
					fmt.Fprint(w, `{"jsonrpc":`)
				} else {
					fmt.Fprint(w, "{\n\"jsonrpc\":\"2.0\", \"id\":1,\n\"result\":{}\n}\n")
				}
			}))
			defer srv.Close()
			t.Setenv("CAHIER_URL", srv.URL)
			var out bytes.Buffer
			if err := cmdMCP(nil, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`), &out); err != nil {
				t.Fatal(err)
			}
			if strings.Count(out.String(), "\n") != 1 || !json.Valid(out.Bytes()) || !strings.Contains(out.String(), c.want) {
				t.Errorf("bridge output: %q", out.String())
			}
		})
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("forwarded an overlong input line")
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer srv.Close()
	t.Setenv("CAHIER_URL", srv.URL)
	if err := cmdMCP(nil, strings.NewReader(strings.Repeat("a", maxRPC+2)), &bytes.Buffer{}); err == nil {
		t.Fatal("allowed an overlong input line")
	}
}

// post sends one body to /mcp with the key and headers given.
func (l *lockedWeb) post(body, key string, hdr ...string) *httptest.ResponseRecorder {
	l.t.Helper()
	req := httptest.NewRequest("POST", "/mcp", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	rec := httptest.NewRecorder()
	l.h.ServeHTTP(rec, req)
	return rec
}

type rpcAnswer struct {
	ID     json.RawMessage `json:"id"`
	Result json.RawMessage `json:"result"`
	Error  *rpcError       `json:"error"`
}

func (l *lockedWeb) rpc(key, method string, params any) rpcAnswer {
	l.t.Helper()
	p, _ := json.Marshal(params)
	rec := l.post(`{"jsonrpc":"2.0","id":7,"method":"`+method+`","params":`+string(p)+`}`, key)
	var a rpcAnswer
	if err := json.Unmarshal(rec.Body.Bytes(), &a); err != nil {
		l.t.Fatalf("%s: %d %s", method, rec.Code, rec.Body.String())
	}
	return a
}

// call runs a tool: its text (or a picture's type), and whether it's an error.
func (l *lockedWeb) call(key, name string, args any) (string, bool) {
	l.t.Helper()
	a := l.rpc(key, "tools/call", map[string]any{"name": name, "arguments": args})
	if a.Error != nil {
		l.t.Fatalf("%s: %+v", name, a.Error)
	}
	var r struct {
		Content []struct {
			Type, Text, Data, MimeType string
		}
		IsError bool
	}
	if err := json.Unmarshal(a.Result, &r); err != nil || len(r.Content) != 1 {
		l.t.Fatalf("%s: %s", name, a.Result)
	}
	if c := r.Content[0]; c.Type == "image" {
		return c.MimeType + " " + c.Data, r.IsError
	}
	return r.Content[0].Text, r.IsError
}

// ok runs a tool that must work, and reads its JSON into v.
func (l *lockedWeb) ok(key, name string, args, v any) {
	l.t.Helper()
	text, isErr := l.call(key, name, args)
	if isErr {
		l.t.Fatalf("%s %v: %s", name, args, text)
	}
	if v != nil {
		if err := json.Unmarshal([]byte(text), v); err != nil {
			l.t.Fatalf("%s: %v\n%s", name, err, text)
		}
	}
}

// refused runs a tool that must say no, with words that contain want.
func (l *lockedWeb) refused(key, name string, args any, want string) {
	l.t.Helper()
	text, isErr := l.call(key, name, args)
	if !isErr || !strings.Contains(text, want) {
		l.t.Errorf("%s %v: %v %q, want an error with %q", name, args, isErr, text, want)
	}
}

// TestMCPKey: /mcp takes the access key and nothing else: not a browser's session, not a page's request, not a key
// that was replaced or removed; the key file keeps only its sum.
func TestMCPKey(t *testing.T) {
	l, key := mcpWeb(t, testNotes...)
	ping := `{"jsonrpc":"2.0","id":1,"method":"ping"}`
	if rec := l.post(ping, key); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"result":{}`) {
		t.Fatalf("with the key: %d %s", rec.Code, rec.Body.String())
	}
	if rec := l.post(ping, ""); rec.Code != 401 || rec.Header().Get("WWW-Authenticate") == "" {
		t.Errorf("without a key: %d", rec.Code)
	}
	if rec := l.post(ping, key[:len(key)-1]+"x"); rec.Code != 401 {
		t.Errorf("a wrong key: %d", rec.Code)
	}
	if rec := l.post(ping, strings.TrimPrefix(key, keyPrefix)); rec.Code != 401 {
		t.Errorf("the key without its prefix: %d", rec.Code)
	}
	c := l.signIn("")
	req := httptest.NewRequest("POST", "/mcp", strings.NewReader(ping))
	req.AddCookie(c)
	rec := httptest.NewRecorder()
	l.h.ServeHTTP(rec, req)
	if rec.Code != 401 {
		t.Errorf("a browser's session: %d", rec.Code)
	}
	if rec := l.post(ping, key, "Origin", "https://example.com"); rec.Code != 403 {
		t.Errorf("from a web page: %d", rec.Code)
	}
	if rec := l.do("GET", "/mcp", nil, ""); rec.Code != 405 || rec.Header().Get("Allow") != "POST" {
		t.Errorf("GET: %d", rec.Code)
	}
	b, _ := os.ReadFile(l.w.key.file)
	if info, _ := os.Stat(l.w.key.file); strings.Contains(string(b), strings.TrimPrefix(key, keyPrefix)) || info.Mode().Perm() != 0o600 {
		t.Errorf("the key file: %s %v", b, info.Mode())
	}
	// It's read back after a restart.
	k2, err := openKey(l.w.key.file)
	if err != nil || !k2.check("Bearer "+key) {
		t.Errorf("read again: %v", err)
	}
	newer, _ := l.w.key.make()
	if l.post(ping, key).Code != 401 || l.post(ping, newer).Code != 200 {
		t.Error("a new key doesn't replace the old one")
	}
	l.w.key.remove()
	if l.post(ping, newer).Code != 401 {
		t.Error("a removed key still works")
	}
	if _, err := os.Stat(l.w.key.file); !os.IsNotExist(err) {
		t.Errorf("the key file stays: %v", err)
	}
}

// TestMCPProtocol: initialize, the tool list, notifications, and what isn't asked right.
func TestMCPProtocol(t *testing.T) {
	l, key := mcpWeb(t)
	var init struct {
		ProtocolVersion string
		ServerInfo      struct{ Name, Version string }
		Capabilities    struct{ Tools map[string]any }
		Instructions    string
	}
	for _, c := range []struct{ asked, want string }{{"2025-06-18", "2025-06-18"}, {"2099-01-01", mcpVersions[len(mcpVersions)-1]}} {
		a := l.rpc(key, "initialize", map[string]any{"protocolVersion": c.asked, "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "test"}})
		if err := json.Unmarshal(a.Result, &init); err != nil || init.ProtocolVersion != c.want || init.ServerInfo.Version != appVersion || init.Capabilities.Tools == nil || init.Instructions == "" {
			t.Errorf("initialize %s: %s", c.asked, a.Result)
		}
	}
	if rec := l.post(`{"jsonrpc":"2.0","method":"notifications/initialized"}`, key); rec.Code != 202 || rec.Body.Len() != 0 {
		t.Errorf("a notification: %d %q", rec.Code, rec.Body.String())
	}
	var list struct{ Tools []tool }
	json.Unmarshal(l.rpc(key, "tools/list", nil).Result, &list)
	var names []string
	for _, tl := range list.Tools {
		names = append(names, tl.Name)
		if _, ok := toolRun[tl.Name]; !ok || tl.Description == "" || tl.InputSchema["type"] != "object" {
			t.Errorf("tool %s: %+v", tl.Name, tl)
		}
		ro := tl.Annotations["readOnlyHint"] == true
		if ro != (strings.HasPrefix(tl.Name, "list_") || strings.HasPrefix(tl.Name, "read_") || tl.Name == "search_notes") {
			t.Errorf("%s: read-only is %v", tl.Name, ro)
		}
		if d := tl.Annotations["destructiveHint"] == true; d != (tl.Name == "edit_note" || tl.Name == "update_note" || tl.Name == "trash_note") {
			t.Errorf("%s: destructive is %v", tl.Name, d)
		}
	}
	if len(names) != len(toolRun) || len(names) != 18 {
		t.Errorf("tools: %v", names)
	}
	if a := l.rpc(key, "resources/list", nil); a.Error == nil || a.Error.Code != -32601 {
		t.Errorf("an unknown method: %+v", a)
	}
	if a := l.rpc(key, "tools/call", map[string]any{"name": "empty_trash"}); a.Error == nil || a.Error.Code != -32602 {
		t.Errorf("an unknown tool: %+v", a)
	}
	if rec := l.post(`[{"jsonrpc":"2.0","id":1,"method":"ping"}]`, key); rec.Code != 400 {
		t.Errorf("a batch: %d", rec.Code)
	}
	if rec := l.post(`{"id":1,"method":"ping"}`, key); rec.Code != 400 {
		t.Errorf("not JSON-RPC 2.0: %d", rec.Code)
	}
	for _, c := range []struct {
		body string
		code int
	}{
		{`{`, -32700},
		{`null`, -32600},
		{`{"jsonrpc":"2.0"}`, -32600},
		{`{"jsonrpc":"2.0","id":true,"method":"ping"}`, -32600},
	} {
		rec := l.post(c.body, key)
		var reply rpcAnswer
		if rec.Code != 400 || json.Unmarshal(rec.Body.Bytes(), &reply) != nil || reply.Error == nil || reply.Error.Code != c.code {
			t.Errorf("%s: HTTP %d %s", c.body, rec.Code, rec.Body.String())
		}
	}
	ping := `{"jsonrpc":"2.0","id":1,"method":"ping"}`
	if rec := l.post(ping, key, "MCP-Protocol-Version", "2099-01-01"); rec.Code != 400 {
		t.Errorf("unsupported protocol: %d", rec.Code)
	}
	if rec := l.post(ping, key, "MCP-Protocol-Version", "2025-11-25"); rec.Code != 200 {
		t.Errorf("supported protocol: %d", rec.Code)
	}
	l.refused(key, "list_notes", map[string]any{"folder": "Work"}, "Bad arguments")
}

var mcpNotes = append(slices.Clone(testNotes),
	"Work/Plans/Roof 2027.md", "---\ntags: [house]\ncolor: blue\n---\nQuotes for the roof.\n\n- [x] Call Van Dijk\n- [ ] Ask the neighbours\n\n![sketch](../attachments/s.png) and [budget](../Budget.md)\n",
	"Work/Budget.md", "Budget\n",
	"Work/attachments/a.txt", "plain words",
)

// TestMCPRead: the read tools give what the pages show, from the files as they are.
func TestMCPRead(t *testing.T) {
	l, key := mcpWeb(t, mcpNotes...)
	var books struct {
		Notebooks []struct {
			Notebook string
			Notes    int
		}
	}
	l.ok(key, "list_notebooks", nil, &books)
	got := map[string]int{}
	for _, b := range books.Notebooks {
		got[b.Notebook] = b.Notes
	}
	if got["Work"] != 3 || got["Work/Plans"] != 1 || got["Inbox"] != 1 {
		t.Errorf("notebooks: %+v", books)
	}
	type rowsOut struct {
		Total int
		Notes []noteRow
	}
	var r rowsOut
	l.ok(key, "list_notes", map[string]any{"notebook": "Work/Plans"}, &r)
	if r.Total != 1 || r.Notes[0].Note != "Work/Plans/Roof 2027" || r.Notes[0].Color != "blue" || r.Notes[0].Open != 1 {
		t.Errorf("a section's notes: %+v", r)
	}
	l.ok(key, "list_notes", map[string]any{"pinned": true}, &r)
	if r.Total != 1 || r.Notes[0].Note != "Work/Plan" {
		t.Errorf("pinned: %+v", r)
	}
	l.ok(key, "list_notes", map[string]any{"tag": "#house"}, &r)
	if r.Total != 1 {
		t.Errorf("a tag's: %+v", r)
	}
	l.ok(key, "list_notes", map[string]any{"limit": 2, "offset": 3}, &r)
	if r.Total != 4 || len(r.Notes) != 1 {
		t.Errorf("a page: %+v", r)
	}
	l.refused(key, "list_notes", map[string]any{"notebook": "Nowhere"}, "There's no notebook")
	l.refused(key, "list_notes", map[string]any{"notebook": "../x"}, "isn't a notebook's path")
	l.ok(key, "search_notes", map[string]any{"query": "ROOF neighbours"}, &r)
	if r.Total != 1 || r.Notes[0].Title != "Roof 2027" {
		t.Errorf("search: %+v", r)
	}
	l.ok(key, "search_notes", map[string]any{"query": "#urgent", "notebook": "Work"}, &r)
	if r.Total != 1 || r.Notes[0].Note != "Work/Plan" {
		t.Errorf("search a tag: %+v", r)
	}
	l.refused(key, "search_notes", map[string]any{"query": "  "}, "a word or more")
	var tags struct {
		Tags []struct {
			Tag   string
			Notes int
		}
	}
	l.ok(key, "list_tags", nil, &tags)
	if len(tags.Tags) != 2 || tags.Tags[0].Tag != "house" || tags.Tags[1].Tag != "urgent" {
		t.Errorf("tags: %+v", tags)
	}

	var n struct {
		Note, Title, Notebook, Color, Version, Markdown string
		Tags, Attachments                               []string
		Tasks                                           []struct {
			Task int
			Text string
			Done bool
		}
	}
	l.refused(key, "read_note", map[string]any{"note": "Work/Plans/Roof 2027.md"}, "There's no note")
	l.ok(key, "read_note", map[string]any{"note": "Work/Plans/Roof 2027"}, &n)
	if n.Note != "Work/Plans/Roof 2027" || n.Notebook != "Work/Plans" || n.Color != "blue" || !slices.Equal(n.Tags, []string{"house"}) ||
		strings.Contains(n.Markdown, "tags:") || !strings.HasPrefix(n.Markdown, "Quotes for the roof.") ||
		len(n.Tasks) != 2 || !n.Tasks[0].Done || n.Tasks[1].Text != "Ask the neighbours" ||
		!slices.Equal(n.Attachments, []string{"../attachments/s.png"}) || n.Version != version([]byte(n.Markdown)) {
		t.Errorf("read: %+v", n)
	}
	l.refused(key, "read_note", map[string]any{"note": "Work/Nothing"}, "There's no note")
	l.refused(key, "read_note", map[string]any{"note": "../secret"}, "isn't a note's path")
	l.refused(key, "read_note", map[string]any{"note": ".trash/x"}, "isn't a note's path")

	if pic, isErr := l.call(key, "read_attachment", map[string]any{"note": "Work/Plans/Roof 2027", "file": "../attachments/s.png"}); isErr || pic != "image/png cG5n" {
		t.Errorf("a picture: %v %q", isErr, pic)
	}
	if text, isErr := l.call(key, "read_attachment", map[string]any{"note": "Work/Plan", "file": "attachments/a.txt"}); isErr || text != "plain words" {
		t.Errorf("a text file: %v %q", isErr, text)
	}
	for _, file := range []string{"attachments/a.txt?v=2#top", "attachments/a.txt?ref=x/../s.png", "attachments/a.txt?ref=Notes.md", "<attachments/a.txt>"} {
		if text, isErr := l.call(key, "read_attachment", map[string]any{"note": "Work/Plan", "file": file}); isErr || text != "plain words" {
			t.Errorf("read_attachment %s: %v %v", file, text, isErr)
		}
	}
	l.refused(key, "read_attachment", map[string]any{"note": "Work/Plan", "file": "attachments/evil.svg"}, "not a .svg")
	l.refused(key, "read_attachment", map[string]any{"note": "Work/Plan", "file": "attachments/none.png"}, "There's no file")
	l.refused(key, "read_attachment", map[string]any{"note": "Work/Plan", "file": "../../../etc/passwd.txt"}, "There's no file")
	l.refused(key, "read_attachment", map[string]any{"note": "Work/Plan", "file": "https://example.com/x.png"}, "not a link to a file")
	l.refused(key, "read_attachment", map[string]any{"note": "Work/Plan", "file": "/etc/hosts.txt"}, "not a link to a file")
}

// TestMCPWrite: the write tools change the files as the pages do: the front matter kept, a changed note never written
// over, a note in the Trash restorable.
func TestMCPWrite(t *testing.T) {
	l, key := mcpWeb(t, mcpNotes...)
	var c struct{ Note, Title, Notebook string }
	l.ok(key, "create_note", map[string]any{"title": "Meeting: notes / Q1", "markdown": "# Agenda\n", "tags": []string{"#Work", "work"}}, &c)
	if c.Note != "Inbox/Meeting- notes - Q1" || c.Notebook != "Inbox" {
		t.Errorf("created: %+v", c)
	}
	if got := l.note("Inbox/Meeting- notes - Q1.md"); got != "---\ntags: [work]\n---\n# Agenda\n" {
		t.Errorf("its file: %q", got)
	}
	l.ok(key, "create_note", map[string]any{"title": "Budget", "notebook": "Work"}, &c)
	if c.Note != "Work/Budget 2" {
		t.Errorf("a title in use: %+v", c)
	}
	l.refused(key, "create_note", map[string]any{"title": "X", "notebook": "Elsewhere"}, "There's no notebook")
	l.refused(key, "create_note", map[string]any{"title": "  "}, "needs a title")
	l.refused(key, "create_note", map[string]any{"title": "X", "tags": []string{"9lives"}}, "can't be a tag")
	l.refused(key, "create_note", map[string]any{"title": "Big", "markdown": strings.Repeat("x", maxNote+1)}, "over 256 KB")

	l.ok(key, "append_to_note", map[string]any{"note": "Inbox/Idea", "markdown": "Claude's answer\n\n"}, nil)
	if got := l.note("Inbox/Idea.md"); got != "An idea\n\nClaude's answer\n" {
		t.Errorf("appended: %q", got)
	}
	l.ok(key, "append_to_note", map[string]any{"note": "Work/Plan", "markdown": "More"}, nil)
	if got := l.note("Work/Plan.md"); !strings.HasPrefix(got, "---\npinned: true\n---\n# Plan") || !strings.HasSuffix(got, ".png)\n\nMore\n") {
		t.Errorf("appended under front matter: %q", got)
	}
	l.refused(key, "append_to_note", map[string]any{"note": "Inbox/Idea", "markdown": " \n"}, "nothing to add")

	var n struct{ Version, Markdown string }
	l.ok(key, "read_note", map[string]any{"note": "Work/Plans/Roof 2027"}, &n)
	stale := n.Version
	before := l.note("Work/Plans/Roof 2027.md")
	var u struct {
		Version string
		Kept    string `json:"kept_in_trash"`
	}
	l.ok(key, "update_note", map[string]any{"note": "Work/Plans/Roof 2027", "markdown": "New text\n", "version": n.Version}, &u)
	if got := l.note("Work/Plans/Roof 2027.md"); got != "---\ntags: [house]\ncolor: blue\n---\nNew text\n" || u.Version != version([]byte("New text\n")) {
		t.Errorf("updated: %q %+v", got, u)
	}
	if u.Kept != "Work/Plans/Roof 2027 (before Claude)" || l.note(".trash/Work/Plans/Roof 2027 (before Claude).md") != before {
		t.Errorf("the text as it was isn't in the Trash: %+v", u)
	}
	l.refused(key, "update_note", map[string]any{"note": "Work/Plans/Roof 2027", "markdown": "Lost?\n", "version": stale}, "changed since it was read")
	l.refused(key, "update_note", map[string]any{"note": "Work/Plans/Roof 2027", "markdown": "No version\n"}, "needs the version")
	if got := l.note("Work/Plans/Roof 2027.md"); !strings.HasSuffix(got, "New text\n") {
		t.Errorf("a stale update wrote: %q", got)
	}

	var tk struct {
		Text string
		Done bool
	}
	taskArgs := func(num int, done bool) map[string]any {
		l.ok(key, "read_note", map[string]any{"note": "Work/Plan"}, &n)
		return map[string]any{"note": "Work/Plan", "task": num, "done": done, "version": n.Version}
	}
	l.ok(key, "tick_task", taskArgs(1, true), &tk)
	l.ok(key, "tick_task", taskArgs(1, true), nil) // as it is: no change
	l.ok(key, "tick_task", taskArgs(0, false), nil)
	if got := l.note("Work/Plan.md"); !strings.Contains(got, "- [ ] one\n- [x] two #urgent") || tk.Text != "two #urgent" {
		t.Errorf("ticked: %q %+v", got, tk)
	}
	l.refused(key, "tick_task", taskArgs(5, true), "has 2 checkboxes")
	l.refused(key, "tick_task", map[string]any{"note": "Work/Plan", "done": true}, "needs the checkbox's number")

	var s struct {
		Pinned bool
		Color  string
	}
	l.ok(key, "set_note", map[string]any{"note": "Inbox/Idea", "pinned": true, "color": "green"}, &s)
	if !s.Pinned || s.Color != "green" || !strings.HasPrefix(l.note("Inbox/Idea.md"), "---\npinned: true\ncolor: green\n---\nAn idea") {
		t.Errorf("set: %+v %q", s, l.note("Inbox/Idea.md"))
	}
	l.ok(key, "set_note", map[string]any{"note": "Inbox/Idea", "pinned": false, "color": "none"}, nil)
	if got := l.note("Inbox/Idea.md"); got != "An idea\n\nClaude's answer\n" {
		t.Errorf("unset: %q", got)
	}
	l.refused(key, "set_note", map[string]any{"note": "Inbox/Idea", "color": "pink"}, "A color is one of")
	l.refused(key, "set_note", map[string]any{"note": "Inbox/Idea"}, "needs pinned, color or due")

	// A due date: set, listed with the earliest first, read, and taken off.
	var d struct{ Due string }
	l.ok(key, "set_note", map[string]any{"note": "Inbox/Idea", "due": "2027-02-01"}, &d)
	l.ok(key, "set_note", map[string]any{"note": "Work/Plan", "due": "2027-01-15"}, nil)
	if got := l.note("Inbox/Idea.md"); d.Due != "2027-02-01" || !strings.HasPrefix(got, "---\ndue: 2027-02-01\n---\nAn idea") {
		t.Errorf("due: %+v %q", d, got)
	}
	var dl struct {
		Total int
		Notes []struct{ Note, Due string }
	}
	l.ok(key, "list_notes", map[string]any{"due": true}, &dl)
	if got := fmt.Sprint(dl); got != "{2 [{Work/Plan 2027-01-15} {Inbox/Idea 2027-02-01}]}" {
		t.Errorf("the notes due: %s", got)
	}
	l.ok(key, "list_notes", map[string]any{"due": true, "notebook": "Inbox"}, &dl)
	if got := fmt.Sprint(dl); got != "{1 [{Inbox/Idea 2027-02-01}]}" {
		t.Errorf("the Inbox's notes due: %s", got)
	}
	l.ok(key, "search_notes", map[string]any{"query": "idea"}, &dl)
	if len(dl.Notes) == 0 || dl.Notes[0].Due != "2027-02-01" {
		t.Errorf("found: %+v", dl)
	}
	for _, bad := range []string{"15-01-2027", "2027-02-30", "Friday", "2027-01-15T10:00"} {
		l.refused(key, "set_note", map[string]any{"note": "Inbox/Idea", "due": bad}, "A due date is a day")
	}
	l.ok(key, "set_note", map[string]any{"note": "Inbox/Idea", "pinned": false}, &d) // not named: the date stays
	l.ok(key, "read_note", map[string]any{"note": "Inbox/Idea"}, &d)
	if d.Due != "2027-02-01" {
		t.Errorf("read: %+v", d)
	}
	l.ok(key, "set_note", map[string]any{"note": "Inbox/Idea", "due": "none"}, &d)
	l.ok(key, "set_note", map[string]any{"note": "Work/Plan", "due": "none"}, nil)
	if got := l.note("Inbox/Idea.md"); d.Due != "" || got != "An idea\n\nClaude's answer\n" {
		t.Errorf("not due: %+v %q", d, got)
	}

	var tg struct {
		Tags        []string
		StillInText []string `json:"still_in_text"`
	}
	l.ok(key, "tag_note", map[string]any{"note": "Work/Plan", "add": []string{"Roof/2027", "#q1"}, "remove": []string{"urgent"}}, &tg)
	if got := l.note("Work/Plan.md"); !strings.HasPrefix(got, "---\npinned: true\ntags: [roof/2027, q1]\n---\n") ||
		!slices.Equal(tg.Tags, []string{"q1", "roof/2027", "urgent"}) || !slices.Equal(tg.StillInText, []string{"#urgent"}) {
		t.Errorf("tagged: %q %+v", got, tg)
	}
	l.ok(key, "tag_note", map[string]any{"note": "Work/Plan", "remove": []string{"q1", "roof/2027"}}, nil)
	if got := l.note("Work/Plan.md"); strings.Contains(got, "tags:") {
		t.Errorf("untagged: %q", got)
	}
	l.refused(key, "tag_note", map[string]any{"note": "Work/Plan"}, "needs a tag")

	var m struct{ Note string }
	l.ok(key, "move_note", map[string]any{"note": "Work/Plans/Roof 2027", "notebook": "Work", "title": "Roof"}, &m)
	if m.Note != "Work/Roof" || l.w.v.get("Work/Roof.md") == nil || l.w.v.get("Work/Plans/Roof 2027.md") != nil {
		t.Errorf("moved: %+v", m)
	}
	l.refused(key, "move_note", map[string]any{"note": "Work/Roof", "title": "Budget"}, "already")
	l.refused(key, "move_note", map[string]any{"note": "Work/Roof", "notebook": "Elsewhere"}, "There's no notebook")

	var tr struct {
		Trashed     string
		RestoreWith string `json:"restore_with"`
	}
	l.ok(key, "trash_note", map[string]any{"note": "Work/Roof"}, &tr)
	if tr.RestoreWith != "Work/Roof" || l.w.v.get("Work/Roof.md") != nil {
		t.Errorf("trashed: %+v", tr)
	}
	var trash struct {
		Trash []struct {
			Note     string
			DaysLeft int `json:"days_left"`
		}
	}
	l.ok(key, "list_trash", nil, &trash)
	if len(trash.Trash) != 2 || trash.Trash[0].Note != "Work/Roof" || trash.Trash[0].DaysLeft != 29 && trash.Trash[0].DaysLeft != 30 ||
		trash.Trash[1].Note != "Work/Plans/Roof 2027 (before Claude)" {
		t.Errorf("the Trash: %+v", trash)
	}
	l.ok(key, "restore_note", map[string]any{"note": tr.RestoreWith}, &m)
	if m.Note != "Work/Roof" || l.w.v.get("Work/Roof.md") == nil || len(l.w.v.trashList()) != 1 {
		t.Errorf("restored: %+v", m)
	}
	l.refused(key, "restore_note", map[string]any{"note": "Work/Roof"}, "no note \"Work/Roof\" in the Trash")
}

// TestMCPNoPurge: nothing Claude can reach deletes a note for good, empties the Trash, changes the notebooks or the
// password: no tool says so, and the MCP code calls none of the vault's or the login's functions that do.
func TestMCPNoPurge(t *testing.T) {
	for name := range toolRun {
		if regexp.MustCompile(`delete|purge|empty|remove_|destroy|password|notebook_`).MatchString(name) {
			t.Errorf("a tool %s", name)
		}
	}
	forbidden := regexp.MustCompile(`\.(purge|dropTrash|removeDir|renameDir|mkdir|readTrash)\(|\.root\.Remove|os\.Remove|setPassword\(|\.key\.(make|remove)\(|\.ss\.`)
	for _, f := range []string{"mcp.go", "mcpbridge.go"} {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range strings.Split(string(b), "\n") {
			if code, _, _ := strings.Cut(line, "//"); forbidden.MatchString(code) {
				t.Errorf("%s:%d: %s", f, i+1, strings.TrimSpace(line))
			}
		}
	}
}

// TestMCPBridge: cahier mcp passes Claude's lines to /mcp and its answers back, a line each; where Cahier refuses the
// key or can't be reached, a request gets an error in words, a notification nothing.
func TestMCPBridge(t *testing.T) {
	l, key := mcpWeb(t, testNotes...)
	srv := httptest.NewServer(l.h)
	defer srv.Close()
	run := func(url, key, in string) []string {
		t.Helper()
		var out bytes.Buffer
		b := &bridge{url: url + "/mcp", key: key, out: &out, client: srv.Client()}
		if err := b.run(strings.NewReader(in)); err != nil {
			t.Fatal(err)
		}
		return strings.Split(strings.TrimSpace(out.String()), "\n")
	}
	in := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}` + "\n" +
		`{"jsonrpc":"2.0","method":"notifications/initialized"}` + "\n\n" +
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"read_note","arguments":{"note":"Inbox/Idea"}}}`
	lines := run(srv.URL, key, in)
	slices.Sort(lines) // they come as they're answered
	if len(lines) != 2 || !strings.Contains(lines[0], `"id":1`) || !strings.Contains(lines[0], `"protocolVersion":"2025-06-18"`) ||
		!strings.Contains(lines[1], `"id":2`) || !strings.Contains(lines[1], `An idea`) {
		t.Errorf("answers: %q", lines)
	}
	lines = run(srv.URL, "cahier_wrong", in)
	if len(lines) != 2 || !strings.Contains(lines[0], "refused the access key") || !strings.Contains(lines[1], `"code":-32000`) {
		t.Errorf("a wrong key: %q", lines)
	}
	dead := httptest.NewServer(http.NotFoundHandler())
	dead.Close()
	lines = run(dead.URL, key, `{"jsonrpc":"2.0","id":"a","method":"ping"}`+"\n"+`{"jsonrpc":"2.0","method":"notifications/cancelled"}`)
	if len(lines) != 1 || !strings.Contains(lines[0], `"id":"a"`) || !strings.Contains(lines[0], "didn't answer") {
		t.Errorf("Cahier unreachable: %q", lines)
	}
	for _, env := range [][2]string{{"", "k"}, {"cahier.home", "k"}, {"https://x", ""}} {
		t.Setenv("CAHIER_URL", env[0])
		t.Setenv("CAHIER_KEY", env[1])
		if err := cmdMCP(nil, strings.NewReader(""), &bytes.Buffer{}); err == nil {
			t.Errorf("started with %q", env)
		}
	}
}

// TestSettingsClaude: Settings makes the key and shows it that once, replaces it, and removes it.
func TestSettingsClaude(t *testing.T) {
	l, _ := mcpWeb(t)
	c := l.signIn("")
	rec := l.do("POST", "/settings/claude", url.Values{"do": {"make"}}, "", c)
	m := regexp.MustCompile(`value="(cahier_[A-Za-z0-9_-]{43})" readonly`).FindStringSubmatch(rec.Body.String())
	if rec.Code != 200 || m == nil || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("made: %d %s", rec.Code, rec.Body.String())
	}
	if l.post(`{"jsonrpc":"2.0","id":1,"method":"ping"}`, m[1]).Code != 200 {
		t.Error("the key shown doesn't work")
	}
	page := l.do("GET", "/settings", nil, "", c).Body.String()
	if strings.Contains(page, m[1]) || !strings.Contains(page, "Make a new key") || !strings.Contains(page, "Key made") {
		t.Errorf("Settings after: %s", page)
	}
	rec = l.do("POST", "/settings/claude", url.Values{"do": {"remove"}}, "", c)
	if rec.Code != 303 || l.post(`{"jsonrpc":"2.0","id":1,"method":"ping"}`, m[1]).Code != 401 {
		t.Errorf("removed: %d", rec.Code)
	}
	if page := l.do("GET", "/settings?claude=removed", nil, "", c).Body.String(); !strings.Contains(page, "No key") || !strings.Contains(page, "The key is removed") {
		t.Errorf("Settings removed: %s", page)
	}
	if rec := l.do("POST", "/settings/claude", url.Values{"do": {"make"}}, ""); rec.Code != 303 || strings.Contains(rec.Body.String(), "cahier_") {
		t.Errorf("without signing in: %d", rec.Code)
	}
	if rec := l.do("POST", "/settings/claude", url.Values{"do": {"x"}}, "", c); rec.Code != 400 {
		t.Errorf("a bad form: %d", rec.Code)
	}
}

// TestMCPManifest: the extension's manifest lists the tools Cahier has, in its order and with their titles, at
// Cahier's version, and runs cahier mcp with the address and the key, the key kept as a secret.
func TestMCPManifest(t *testing.T) {
	b, err := os.ReadFile("tools/mcpb/manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	var m struct {
		ManifestVersion string `json:"manifest_version"`
		Version         string
		Server          struct {
			EntryPoint string `json:"entry_point"`
			MCPConfig  struct {
				Command string
				Args    []string
				Env     map[string]string
			} `json:"mcp_config"`
		}
		Tools      []struct{ Name, Description string }
		UserConfig map[string]struct {
			Required, Sensitive bool
		} `json:"user_config"`
	}
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	if m.ManifestVersion != "0.3" || m.Version != appVersion+".0" || m.Server.MCPConfig.Command != "${__dirname}/"+m.Server.EntryPoint ||
		!slices.Equal(m.Server.MCPConfig.Args, []string{"mcp"}) || m.Server.MCPConfig.Env["CAHIER_URL"] != "${user_config.url}" ||
		m.Server.MCPConfig.Env["CAHIER_KEY"] != "${user_config.key}" || !m.UserConfig["key"].Sensitive || !m.UserConfig["url"].Required {
		t.Errorf("the manifest: %+v", m)
	}
	if len(m.Tools) != len(mcpTools) {
		t.Fatalf("%d tools in the manifest, %d in Cahier", len(m.Tools), len(mcpTools))
	}
	for i, tl := range mcpTools {
		if m.Tools[i].Name != tl.Name || m.Tools[i].Description != tl.Title {
			t.Errorf("tool %d: %+v, Cahier's is %s %q", i, m.Tools[i], tl.Name, tl.Title)
		}
	}
}

// TestMCPEditAndTasks: list_tasks has the open checkboxes, by note, numbered as tick_task takes them; edit_note changes
// one passage that's there once, in the text, not the front matter; and before Claude changes a note, the text as it
// was goes to the Trash: not again while the note is as Claude left it, again after a change made elsewhere, and if it
// can't be kept, nothing changes.
func TestMCPEditAndTasks(t *testing.T) {
	l, key := mcpWeb(t,
		"Home/Jobs.md", "---\npinned: true\n---\nJobs\n\n- [ ] Paint\n- [x] Sand\n- [ ] Oil the door\n",
		"Work/Plans/Q1.md", "- [ ] Budget\n",
		"Work/Done.md", "- [x] All of it\n",
		"Inbox/Text.md", "One two two three.\n",
	)
	type tasks struct {
		Total  int
		Open   int `json:"open_tasks"`
		Offset int
		Notes  []struct {
			Note    string
			Version string
			Tasks   []struct {
				Task int
				Text string
			}
		}
	}
	var ts tasks
	l.ok(key, "list_tasks", nil, &ts)
	got := map[string]string{}
	versions := map[string]string{}
	for _, n := range ts.Notes {
		got[n.Note] = fmt.Sprint(n.Tasks)
		versions[n.Note] = n.Version
	}
	if ts.Total != 2 || ts.Open != 3 || len(got) != 2 || got["Home/Jobs"] != "[{0 Paint} {2 Oil the door}]" || got["Work/Plans/Q1"] != "[{0 Budget}]" {
		t.Errorf("list_tasks: %+v", ts)
	}
	ts = tasks{}
	l.ok(key, "list_tasks", map[string]any{"notebook": "Work"}, &ts)
	if ts.Total != 1 || ts.Open != 1 || len(ts.Notes) != 1 || ts.Notes[0].Note != "Work/Plans/Q1" {
		t.Errorf("list_tasks in Work: %+v", ts)
	}
	ts = tasks{}
	l.ok(key, "list_tasks", map[string]any{"limit": 1}, &ts)
	if ts.Total != 2 || len(ts.Notes) != 1 {
		t.Errorf("list_tasks, one: %+v", ts)
	}
	ts = tasks{}
	l.ok(key, "list_tasks", map[string]any{"offset": 99}, &ts)
	if ts.Total != 2 || ts.Open != 3 || ts.Offset != 2 || ts.Notes == nil || len(ts.Notes) != 0 {
		t.Errorf("list_tasks past the end: %+v", ts)
	}
	l.refused(key, "list_tasks", map[string]any{"notebook": "Nope"}, "There's no notebook")
	var tk struct{ Text string }
	l.ok(key, "tick_task", map[string]any{"note": "Home/Jobs", "task": 2, "done": true, "version": versions["Home/Jobs"]}, &tk)
	if tk.Text != "Oil the door" {
		t.Errorf("list_tasks' number ticked %+v", tk)
	}

	type edited struct {
		Version string
		Kept    string `json:"kept_in_trash"`
	}
	orig := l.note("Home/Jobs.md")
	l.refused(key, "edit_note", map[string]any{"note": "Home/Jobs", "old_text": "Varnish", "new_text": "x"}, "isn't in the note's text")
	l.refused(key, "edit_note", map[string]any{"note": "Home/Jobs", "old_text": "pinned: true", "new_text": "x"}, "isn't in the note's text")
	l.refused(key, "edit_note", map[string]any{"note": "Inbox/Text", "old_text": "two", "new_text": "2"}, "2 times")
	l.refused(key, "edit_note", map[string]any{"note": "Home/Jobs", "old_text": "Paint"}, "needs old_text")
	if l.note("Home/Jobs.md") != orig || len(l.w.v.trashList()) != 0 {
		t.Fatal("a refused edit changed something")
	}
	var e edited
	l.ok(key, "edit_note", map[string]any{"note": "Home/Jobs", "old_text": "Paint", "new_text": "Paint the shed"}, &e)
	want := "---\npinned: true\n---\nJobs\n\n- [ ] Paint the shed\n- [x] Sand\n- [x] Oil the door\n"
	if g := l.note("Home/Jobs.md"); g != want || e.Version != version([]byte(want[strings.Index(want, "Jobs"):])) {
		t.Errorf("edited: %q %+v", g, e)
	}
	if e.Kept != "Home/Jobs (before Claude)" || l.note(".trash/Home/Jobs (before Claude).md") != orig {
		t.Errorf("not kept: %+v", e)
	}
	// Claude's next change, the note as Claude left it: nothing kept again.
	e = edited{}
	l.ok(key, "edit_note", map[string]any{"note": "Home/Jobs", "old_text": "\n- [x] Sand", "new_text": ""}, &e)
	var n struct{ Version, Markdown string }
	l.ok(key, "read_note", map[string]any{"note": "Home/Jobs"}, &n)
	if n.Markdown != "Jobs\n\n- [ ] Paint the shed\n- [x] Oil the door\n" || e.Kept != "" || len(l.w.v.trashList()) != 1 {
		t.Errorf("taken out: %q %+v", n.Markdown, e)
	}
	var u edited
	l.ok(key, "update_note", map[string]any{"note": "Home/Jobs", "markdown": "Jobs, all done\n", "version": n.Version}, &u)
	if u.Kept != "" || len(l.w.v.trashList()) != 1 {
		t.Errorf("kept again after Claude's own change: %+v", u)
	}
	// Changed elsewhere since: kept again, under a free name.
	outside := "---\npinned: true\n---\nJobs, and one more\n"
	os.WriteFile(filepath.Join(l.w.v.dir, "Home", "Jobs.md"), []byte(outside), 0o600)
	e = edited{}
	l.ok(key, "edit_note", map[string]any{"note": "Home/Jobs", "old_text": "one more", "new_text": "two more"}, &e)
	if e.Kept != "Home/Jobs (before Claude) 2" || l.note(".trash/Home/Jobs (before Claude) 2.md") != outside {
		t.Errorf("a change made elsewhere wasn't kept: %+v", e)
	}
	var m struct{ Note string }
	l.ok(key, "restore_note", map[string]any{"note": "Home/Jobs (before Claude)"}, &m)
	if m.Note != "Home/Jobs (before Claude)" || l.note("Home/Jobs (before Claude).md") != orig {
		t.Errorf("restored: %+v", m)
	}
	// Can't be kept (a file where its folder in the trash goes): the change isn't made.
	if err := os.WriteFile(filepath.Join(l.w.v.dir, ".trash", "Inbox"), []byte("in the way"), 0o600); err != nil {
		t.Fatal(err)
	}
	l.refused(key, "edit_note", map[string]any{"note": "Inbox/Text", "old_text": "One", "new_text": "Uno"}, "couldn't keep")
	if g := l.note("Inbox/Text.md"); g != "One two two three.\n" {
		t.Errorf("changed without a copy kept: %q", g)
	}
}

func TestMCPUpdateRequiresMarkdown(t *testing.T) {
	const original = "Original"
	for _, markdown := range []string{"missing", "null"} {
		t.Run(markdown, func(t *testing.T) {
			l, key := mcpWeb(t, "Plan.md", original)
			var n struct{ Version string }
			l.ok(key, "read_note", map[string]any{"note": "Plan"}, &n)
			update := map[string]any{"note": "Plan", "version": n.Version}
			if markdown == "null" {
				update["markdown"] = nil
			}
			l.refused(key, "update_note", update, "needs markdown")
			if got := l.note("Plan.md"); got != original {
				t.Fatalf("missing text changed the file: %q", got)
			}
			update["markdown"] = ""
			l.ok(key, "update_note", update, nil)
			if got := l.note("Plan.md"); got != "" {
				t.Fatalf("an explicit empty replacement left %q", got)
			}
		})
	}
}

func TestMCPTickRequiresCurrentVersion(t *testing.T) {
	const original = "- [ ] First\n- [ ] Second\n"
	l, key := mcpWeb(t, "Plan.md", original)
	var n struct{ Version string }
	l.ok(key, "read_note", map[string]any{"note": "Plan"}, &n)
	now := "- [ ] New\n" + original
	l.ok(key, "update_note", map[string]any{"note": "Plan", "markdown": now, "version": n.Version}, nil)
	task := map[string]any{"note": "Plan", "task": 1, "done": true}
	l.refused(key, "tick_task", task, "needs the version")
	task["version"] = n.Version
	l.refused(key, "tick_task", task, "changed since it was read")
	if got := l.note("Plan.md"); got != now {
		t.Fatalf("outdated task changed the file: %q", got)
	}
}

func TestMCPRenewsMissingUndo(t *testing.T) {
	for _, action := range []string{"purged", "expired"} {
		t.Run(action, func(t *testing.T) {
			l, key := mcpWeb(t, "Plan.md", "First")
			edit := map[string]any{"note": "Plan", "old_text": "First", "new_text": "Second"}
			var r struct {
				Kept string `json:"kept_in_trash"`
			}
			l.ok(key, "edit_note", edit, &r)
			if r.Kept == "" {
				t.Fatal("no initial undo copy")
			}
			if action == "purged" {
				if err := l.w.v.purge(r.Kept + ".md"); err != nil {
					t.Fatal(err)
				}
			} else {
				old := time.Now().Add(-trashFor - time.Hour)
				if err := os.Chtimes(filepath.Join(l.w.v.dir, ".trash", r.Kept+".md"), old, old); err != nil {
					t.Fatal(err)
				}
				if err := l.w.v.scan(); err != nil {
					t.Fatal(err)
				}
			}
			r.Kept = ""
			edit["old_text"], edit["new_text"] = "Second", "Third"
			l.ok(key, "edit_note", edit, &r)
			if r.Kept == "" || l.note(".trash/"+r.Kept+".md") != "Second" {
				t.Fatalf("no recoverable copy after backup was %s: %+v", action, r)
			}
		})
	}
}

func TestMCPFileNamesAndMarkdown(t *testing.T) {
	t.Run("note ID", func(t *testing.T) {
		l, key := mcpWeb(t, "Plan.md", "Other note", "Plan.md.md", "Requested note")
		var n struct{ Markdown string }
		l.ok(key, "read_note", map[string]any{"note": "Plan.md"}, &n)
		if n.Markdown != "Requested note" {
			t.Errorf("MCP note ID selected the wrong file: %q", n.Markdown)
		}
		l.ok(key, "trash_note", map[string]any{"note": "Plan.md"}, nil)
		l.ok(key, "restore_note", map[string]any{"note": "Plan.md"}, nil)
		if l.note("Plan.md.md") != "Requested note" || l.note("Plan.md") != "Other note" {
			t.Error("trash and restore did not round-trip the note ID")
		}
		// Renamed since Claude read it: its old ID mustn't reach "Plan", for a read, a change or the Trash.
		l.ok(key, "move_note", map[string]any{"note": "Plan.md", "title": "Later"}, nil)
		l.refused(key, "read_note", map[string]any{"note": "Plan.md"}, "There's no note")
		l.refused(key, "append_to_note", map[string]any{"note": "Plan.md", "markdown": "x"}, "There's no note")
		l.refused(key, "trash_note", map[string]any{"note": "Plan.md"}, "There's no note")
		if l.note("Plan.md") != "Other note" || l.note("Later.md") != "Requested note" {
			t.Errorf("a stale ID reached another note: Plan %q, Later %q", l.note("Plan.md"), l.note("Later.md"))
		}
		l.ok(key, "trash_note", map[string]any{"note": "Later"}, nil)
		l.refused(key, "restore_note", map[string]any{"note": "Later.md"}, "in the Trash")
		l.ok(key, "restore_note", map[string]any{"note": "Later"}, nil)
	})
	t.Run("spaces", func(t *testing.T) {
		// Every ID the list gives reaches its own file, a space at its end and all: read, trash, restore.
		l, key := mcpWeb(t, "Draft.md", "plain", "Draft .md", "spaced", "Work/A.md", "in Work", "Work /B.md", "in Work-space")
		var r struct{ Notes []noteRow }
		l.ok(key, "list_notes", map[string]any{}, &r)
		ids := map[string]string{"Draft": "plain", "Draft ": "spaced", "Work/A": "in Work", "Work /B": "in Work-space"}
		if len(r.Notes) != len(ids) {
			t.Fatalf("listed: %+v", r.Notes)
		}
		for _, row := range r.Notes {
			var n struct{ Markdown string }
			if l.ok(key, "read_note", map[string]any{"note": row.Note}, &n); n.Markdown != ids[row.Note] {
				t.Errorf("ID %q read %q", row.Note, n.Markdown)
			}
		}
		l.ok(key, "trash_note", map[string]any{"note": "Draft "}, nil)
		if _, err := os.Stat(filepath.Join(l.w.v.dir, "Draft .md")); l.note("Draft.md") != "plain" || err == nil {
			t.Errorf("trash took the wrong Draft: %q, spaced one still there: %v", l.note("Draft.md"), err == nil)
		}
		l.ok(key, "restore_note", map[string]any{"note": "Draft "}, nil)
		if l.note("Draft .md") != "spaced" {
			t.Error("restore missed the spaced Draft")
		}
		l.ok(key, "list_notes", map[string]any{"notebook": "Work "}, &r)
		if len(r.Notes) != 1 || r.Notes[0].Note != "Work /B" {
			t.Errorf("notebook \"Work \": %+v", r.Notes)
		}
	})
	t.Run("body", func(t *testing.T) {
		l, key := mcpWeb(t, "Plan.md", "")
		const body = "---\ncolor: blue\n---\nText"
		l.ok(key, "append_to_note", map[string]any{"note": "Plan", "markdown": body}, nil)
		var n struct{ Markdown string }
		l.ok(key, "read_note", map[string]any{"note": "Plan"}, &n)
		if n.Markdown != body+"\n" {
			t.Errorf("append hid part of the Markdown: %q", n.Markdown)
		}
	})
	t.Run("attachment", func(t *testing.T) {
		l, key := mcpWeb(t, "Plan.md", "Plan", "#draft 100%.txt", "attachment")
		text, isErr := l.call(key, "read_attachment", map[string]any{"note": "Plan", "file": "%23draft%20100%25.txt#section"})
		if isErr || text != "attachment" {
			t.Errorf("encoded file path: %v %q", isErr, text)
		}
	})
}

func TestMCPUpdateEscapedSize(t *testing.T) {
	l, key := mcpWeb(t, "Plan.md", "Original")
	var n struct{ Version string }
	l.ok(key, "read_note", map[string]any{"note": "Plan"}, &n)
	markdown := strings.Repeat("\x01", maxNote) // Each byte is six on the wire.
	l.ok(key, "update_note", map[string]any{"note": "Plan", "markdown": markdown, "version": n.Version}, nil)
	if got := l.note("Plan.md"); got != markdown {
		t.Fatalf("stored %d bytes, want %d", len(got), len(markdown))
	}
}
