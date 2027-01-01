package main

import (
	"bytes"
	"cmp"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"path"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Claude's way in: /mcp, a Model Context Protocol server over HTTP (the Streamable HTTP transport, without its event
// stream: each request a JSON-RPC message, each answer one JSON body). Claude Desktop reaches it through the Cahier
// extension, `cahier mcp` on the Mac (mcpbridge.go), which passes on what Claude sends, with the access key
// (mcpkey.go). Nothing else signs in here: no cookie, no password; a request from a browser page (an Origin) is
// refused, so no site can drive it.
//
// The tools read and write the notes through the vault, as the pages do: atomic writes, a note changed since it was
// read never written over, its front matter kept. A note can go to the Trash and come back; nothing here deletes one
// for good, empties the Trash, or removes or renames a notebook: those are the app's alone, and mcp_test.go checks
// this file never calls them. Each change is logged: the tool and the note.

// mcpVersions are the protocol versions Cahier speaks, the newest last: a client's own is taken when it's one of them,
// else the newest.
var mcpVersions = []string{"2024-11-05", "2025-03-26", "2025-06-18", "2025-11-25"}

const (
	maxRPC      = 6*maxNote + maxForm // a byte in note text can be escaped as \u00xx
	maxPicture  = 5 << 20             // a picture Claude can be given
	listDefault = 50
	listMost    = 200
)

const mcpInstructions = `Cahier is the user's notebook: notes as Markdown files, in notebooks (folders) and their sections (folders in them); the Inbox holds notes without one. A note is named by its path without .md, such as "Work/Plans/Roof 2027". ` +
	`Find notes with search_notes or list_notes, then read_note; list_tasks has every open checkbox. Use the note version from read_note or list_tasks to tick a checkbox. To add to a note, prefer append_to_note; to change part of one, edit_note; update_note replaces a note's whole text and needs the version read_note gave. ` +
	`Before edit_note or update_note changes a note, its text as it was goes to the Trash as "Title (before Claude)", unless the note is as Claude last left it and that copy is still in the Trash: tell the user, who can restore it there. ` +
	`Tags are in a note's front matter (tag_note) or written as #word in its text. trash_note moves a note to the Trash, where it can be restored for 30 days; nothing here deletes a note for good.`

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   json.RawMessage `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

// mcp answers one JSON-RPC message: a request with its response, a notification or a response with 202 and nothing.
func (w *web) mcp(rw http.ResponseWriter, r *http.Request) {
	rw.Header().Set("Cache-Control", "no-store")
	if r.Header.Get("Origin") != "" {
		http.Error(rw, "Not from a web page.", http.StatusForbidden)
		return
	}
	if w.key == nil || !w.key.check(r.Header.Get("Authorization")) {
		rw.Header().Set("WWW-Authenticate", `Bearer realm="Cahier"`)
		http.Error(rw, "Cahier needs its access key: make one in Settings › Claude.", http.StatusUnauthorized)
		return
	}
	if versions := r.Header.Values("MCP-Protocol-Version"); len(versions) > 0 &&
		(len(versions) != 1 || !slices.Contains(mcpVersions, versions[0])) {
		http.Error(rw, "Cahier doesn't know that MCP-Protocol-Version.", http.StatusBadRequest)
		return
	}
	b, err := io.ReadAll(http.MaxBytesReader(rw, r.Body, maxRPC))
	if err != nil {
		if _, large := errors.AsType[*http.MaxBytesError](err); large {
			http.Error(rw, "That request is too large.", http.StatusRequestEntityTooLarge)
		} else {
			http.Error(rw, "Couldn't read that request.", http.StatusBadRequest)
		}
		return
	}
	var req rpcRequest
	err = json.Unmarshal(b, &req)
	if _, syntax := errors.AsType[*json.SyntaxError](err); syntax {
		writeRPC(rw, http.StatusBadRequest, rpcResponse{ID: json.RawMessage("null"), Error: &rpcError{-32700, "Not a JSON-RPC message."}})
		return
	}
	if err != nil || req.JSONRPC != "2.0" ||
		(len(req.ID) > 0 && !strings.ContainsRune(`"-0123456789`, rune(req.ID[0]))) ||
		(req.Method == "" && (len(req.ID) == 0 || (req.Result == nil) == (req.Error == nil))) ||
		(req.Method != "" && (req.Result != nil || req.Error != nil)) {
		writeRPC(rw, http.StatusBadRequest, rpcResponse{ID: json.RawMessage("null"), Error: &rpcError{-32600, "Not a JSON-RPC request, notification, or response."}})
		return
	}
	if len(req.ID) == 0 || req.Method == "" { // a notification, or a client's answer: nothing to say back
		rw.WriteHeader(http.StatusAccepted)
		return
	}
	res := rpcResponse{ID: req.ID}
	res.Result, res.Error = w.mcpCall(req.Method, req.Params)
	writeRPC(rw, http.StatusOK, res)
}

func writeRPC(rw http.ResponseWriter, status int, res rpcResponse) {
	res.JSONRPC = "2.0"
	rw.Header().Set("Content-Type", "application/json")
	rw.WriteHeader(status)
	json.NewEncoder(rw).Encode(res)
}

func (w *web) mcpCall(method string, params json.RawMessage) (any, *rpcError) {
	switch method {
	case "initialize":
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		json.Unmarshal(params, &p)
		v := mcpVersions[len(mcpVersions)-1]
		if slices.Contains(mcpVersions, p.ProtocolVersion) {
			v = p.ProtocolVersion
		}
		return map[string]any{
			"protocolVersion": v,
			"capabilities":    map[string]any{"tools": map[string]any{"listChanged": false}},
			"serverInfo":      map[string]any{"name": "cahier", "title": "Cahier", "version": appVersion},
			"instructions":    mcpInstructions,
		}, nil
	case "ping":
		return map[string]any{}, nil
	case "tools/list":
		return map[string]any{"tools": mcpTools}, nil
	case "tools/call":
		var p struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, &rpcError{-32602, "Bad parameters."}
		}
		t, ok := toolRun[p.Name]
		if !ok {
			return nil, &rpcError{-32602, "No tool " + p.Name + "."}
		}
		args := p.Arguments
		if len(args) == 0 || string(args) == "null" {
			args = json.RawMessage("{}")
		}
		return w.runTool(p.Name, t, args), nil
	}
	return nil, &rpcError{-32601, "Cahier doesn't do " + method + "."}
}

// toolResult is a tool's answer: JSON as text, a picture, or what went wrong (isError, which Claude reads and can
// act on).
type toolResult struct {
	Content []map[string]any `json:"content"`
	IsError bool             `json:"isError,omitempty"`
}

// toolError is a problem a tool says to Claude in words, as a vaultError is said on a page.
type toolError string

func (e toolError) Error() string { return string(e) }

func (w *web) runTool(name string, run func(*web, json.RawMessage) (any, error), args json.RawMessage) toolResult {
	out, err := run(w, args)
	if err != nil {
		msg := ""
		var te toolError
		var ve vaultError
		switch {
		case errors.As(err, &te):
			msg = te.Error()
		case errors.As(err, &ve):
			msg = ve.Error()
		case errors.Is(err, errNotFound):
			msg = errNotFound.Error()
		case errors.Is(err, errConflict):
			msg = "This note changed since it was read: read it again, then make the change."
		default:
			log.Printf("mcp %s: %v", name, err)
			msg = "Something went wrong in Cahier; its log has the details."
		}
		return toolResult{Content: []map[string]any{{"type": "text", "text": msg}}, IsError: true}
	}
	if pic, ok := out.(picture); ok {
		return toolResult{Content: []map[string]any{{"type": "image", "data": base64.StdEncoding.EncodeToString(pic.data), "mimeType": pic.mime}}}
	}
	if s, ok := out.(string); ok {
		return toolResult{Content: []map[string]any{{"type": "text", "text": s}}}
	}
	j, _ := json.Marshal(out)
	return toolResult{Content: []map[string]any{{"type": "text", "text": string(j)}}}
}

type picture struct {
	data []byte
	mime string
}

// ---- The tools: what Claude sees of them, and what they do ----

type tool struct {
	Name        string         `json:"name"`
	Title       string         `json:"title"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
	Annotations map[string]any `json:"annotations"`
}

func schema(required []string, props map[string]any) map[string]any {
	s := map[string]any{"type": "object", "properties": props, "additionalProperties": false}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}

func str(desc string) map[string]any { return map[string]any{"type": "string", "description": desc} }

var (
	noteArg     = str(`The note: its path without .md, such as "Work/Plans/Roof 2027".`)
	notebookArg = str(`A notebook or section: its path, such as "Work" or "Work/Plans".`)
	limitArg    = map[string]any{"type": "integer", "minimum": 1, "maximum": listMost, "description": "How many notes at most (50 if not given)."}
	tagsArg     = map[string]any{"type": "array", "items": map[string]any{"type": "string"}}
)

// hints are a tool's annotations: whether it only reads, and whether what it changes can't be put back by itself.
func hints(title string, readOnly, destructive, idempotent bool) map[string]any {
	h := map[string]any{"title": title, "readOnlyHint": readOnly, "openWorldHint": false}
	if !readOnly {
		h["destructiveHint"] = destructive
		h["idempotentHint"] = idempotent
	}
	return h
}

var mcpTools = []tool{
	{"list_notebooks", "List notebooks", "The notebooks and their sections, with how many notes each holds (its sections' included).",
		schema(nil, map[string]any{}), hints("List notebooks", true, false, true)},
	{"list_notes", "List notes", "Notes, the last edited first: all of them, or a notebook's (its sections' too), a tag's, the pinned ones, or those with a due date. Each with its path, title, notebook, when it was edited, its due date, tags, open checkboxes and the start of its text.",
		schema(nil, map[string]any{"notebook": notebookArg, "tag": str("Only notes with this tag (without #)."), "pinned": map[string]any{"type": "boolean", "description": "Only pinned notes."},
			"due":   map[string]any{"type": "boolean", "description": "Only notes with a due date, the earliest first."},
			"limit": limitArg, "offset": map[string]any{"type": "integer", "minimum": 0, "description": "How many to skip, for the next ones."}}),
		hints("List notes", true, false, true)},
	{"search_notes", "Search notes", "Notes with every word of the query in their title or text (any case); a word with # finds a tag. The last edited first.",
		schema([]string{"query"}, map[string]any{"query": str(`Words, and #tags, such as "roof quote #urgent".`), "notebook": notebookArg, "limit": limitArg}),
		hints("Search notes", true, false, true)},
	{"list_tags", "List tags", "Every tag in the notes, with how many notes have it.",
		schema(nil, map[string]any{}), hints("List tags", true, false, true)},
	{"list_tasks", "List open tasks", "Every checkbox not ticked yet, grouped by note, the last edited note first, as Cahier's Todo page has them: all notes, or a notebook's (its sections' too). Gives the checkbox numbers and note versions for tick_task.",
		schema(nil, map[string]any{"notebook": notebookArg, "limit": limitArg,
			"offset": map[string]any{"type": "integer", "minimum": 0, "description": "How many notes to skip, for the next ones."}}),
		hints("List open tasks", true, false, true)},
	{"read_note", "Read a note", "A note's Markdown text (without its front matter), its title, notebook, tags, color, due date, whether it's pinned, its checkboxes by number, its pictures' and files' links, and its version for update_note or tick_task.",
		schema([]string{"note"}, map[string]any{"note": noteArg}), hints("Read a note", true, false, true)},
	{"read_attachment", "Read a note's picture or file", "A picture (PNG, JPEG, GIF or WebP, up to 5 MB) or a text file, by its link from the note, such as attachments/plan.png.",
		schema([]string{"note", "file"}, map[string]any{"note": noteArg, "file": str("The link to it from the note, as the note has it.")}), hints("Read a note's picture or file", true, false, true)},
	{"list_trash", "List the Trash", "The notes in the Trash, the last removed first, with how many days each has left before it's deleted for good.",
		schema(nil, map[string]any{}), hints("List the Trash", true, false, true)},
	{"create_note", "Create a note", "A new note with this title, in a notebook that exists (the Inbox if none is given). Its title becomes its file's name: one in use gets a number (Title 2). Gives the new note's path.",
		schema([]string{"title"}, map[string]any{"title": str("The note's title."), "notebook": notebookArg, "markdown": str("Its text, in Markdown."), "tags": tagsArg}),
		hints("Create a note", false, false, false)},
	{"append_to_note", "Add to a note", "Adds Markdown at the end of a note, after an empty line; what's there stays as it is.",
		schema([]string{"note", "markdown"}, map[string]any{"note": noteArg, "markdown": str("The text to add, in Markdown.")}),
		hints("Add to a note", false, false, false)},
	{"edit_note", "Change part of a note", "Replaces one passage of a note's text with another, or with nothing to take it out; the rest stays as it is. The passage must be in the text once, exactly as read_note gave it, line breaks included. The text as it was goes to the Trash first, as \"Title (before Claude)\", unless the note is as Claude last left it and that copy is still in the Trash.",
		schema([]string{"note", "old_text", "new_text"}, map[string]any{"note": noteArg, "old_text": str("The passage as it is in the note, once."), "new_text": str("What takes its place, in Markdown; empty to take it out.")}),
		hints("Change part of a note", false, true, false)},
	{"update_note", "Replace a note's text", "Replaces a note's whole text (its front matter stays). Needs the version read_note gave: if the Markdown body changed since, nothing is written. The text as it was goes to the Trash first, as \"Title (before Claude)\", unless the note is as Claude last left it and that copy is still in the Trash.",
		schema([]string{"note", "markdown", "version"}, map[string]any{"note": noteArg, "markdown": str("The note's new text, in Markdown."), "version": str("The version read_note gave.")}),
		hints("Replace a note's text", false, true, true)},
	{"tick_task", "Tick a checkbox", "Ticks or unticks a checkbox by its number and the version from read_note or list_tasks.",
		schema([]string{"note", "task", "done", "version"}, map[string]any{"note": noteArg, "task": map[string]any{"type": "integer", "minimum": 0, "description": "The checkbox's number, from read_note or list_tasks."}, "done": map[string]any{"type": "boolean"}, "version": str("The version of that note from read_note or list_tasks.")}),
		hints("Tick a checkbox", false, false, true)},
	{"move_note", "Rename or move a note", "Gives a note another title, or moves it to another notebook that exists, or both; its links to pictures and notes keep working. Gives its new path.",
		schema([]string{"note"}, map[string]any{"note": noteArg, "title": str("The new title."), "notebook": notebookArg}),
		hints("Rename or move a note", false, false, true)},
	{"set_note", "Pin, color or date a note", "Pins a note or unpins it, gives it a color or none, and sets its due date or takes it off.",
		schema([]string{"note"}, map[string]any{"note": noteArg, "pinned": map[string]any{"type": "boolean"},
			"color": map[string]any{"type": "string", "enum": append([]string{"none"}, colors...)},
			"due":   str("The day it's due, as 2027-01-15, or none to take the date off.")}),
		hints("Pin, color or date a note", false, false, true)},
	{"tag_note", "Tag a note", "Adds tags to a note's front matter, or takes them out. A tag is a letter or _ first, then letters, digits, _ - /; written without #. A tag written as #word in the text stays until the text changes.",
		schema([]string{"note"}, map[string]any{"note": noteArg, "add": tagsArg, "remove": tagsArg}),
		hints("Tag a note", false, false, true)},
	{"trash_note", "Move a note to the Trash", "Moves a note to the Trash, where it stays 30 days and can be restored (restore_note) until then.",
		schema([]string{"note"}, map[string]any{"note": noteArg}), hints("Move a note to the Trash", false, true, true)},
	{"restore_note", "Restore a note", "Takes a note out of the Trash, back to its notebook. Gives its path.",
		schema([]string{"note"}, map[string]any{"note": str("The note as list_trash gives it.")}), hints("Restore a note", false, false, false)},
}

var toolRun map[string]func(*web, json.RawMessage) (any, error)

func init() {
	toolRun = map[string]func(*web, json.RawMessage) (any, error){
		"list_notebooks": (*web).toolNotebooks, "list_notes": (*web).toolList, "search_notes": (*web).toolSearch,
		"list_tags": (*web).toolTags, "list_tasks": (*web).toolTasks, "read_note": (*web).toolRead, "read_attachment": (*web).toolAttachment,
		"list_trash": (*web).toolTrash, "create_note": (*web).toolCreate, "append_to_note": (*web).toolAppend, "edit_note": (*web).toolEdit,
		"update_note": (*web).toolUpdate, "tick_task": (*web).toolTick, "move_note": (*web).toolMove,
		"set_note": (*web).toolSet, "tag_note": (*web).toolTag, "trash_note": (*web).toolTrashNote,
		"restore_note": (*web).toolRestore,
	}
}

// args reads a tool's arguments; what isn't one of them, or of the wrong kind, is said.
func args(raw json.RawMessage, v any) error {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return toolError("Bad arguments: " + err.Error() + ".")
	}
	return nil
}

// toolNote is the note an argument names, which must be there: by its exact ID, never a near one, so a note renamed
// since Claude read it can't stand in for another; spaces too are kept, as "Draft " is another note than "Draft".
func (w *web) toolNote(s string) (*note, error) {
	p, ok := notePath(s)
	if !ok {
		return nil, toolError(fmt.Sprintf("%q isn't a note's path.", s))
	}
	n := w.v.get(p)
	if n == nil {
		return nil, toolError(fmt.Sprintf("There's no note %q: search_notes or list_notes find one.", s))
	}
	return n, nil
}

// toolBook is a notebook an argument names, exactly as given (as toolNote), which must be there; the Inbox always is.
func (w *web) toolBook(s string) (string, error) {
	d, ok := cleanDir(s)
	if !ok || d == "" {
		return "", toolError(fmt.Sprintf("%q isn't a notebook's path.", s))
	}
	if d != inboxDir && !w.v.hasFolder(d) {
		return "", toolError(fmt.Sprintf("There's no notebook %q: list_notebooks has them. A new notebook is made in Cahier's Settings.", d))
	}
	return d, nil
}

type noteRow struct {
	Note     string   `json:"note"`
	Title    string   `json:"title"`
	Notebook string   `json:"notebook,omitempty"`
	Edited   string   `json:"edited"`
	Due      string   `json:"due,omitempty"`
	Pinned   bool     `json:"pinned,omitempty"`
	Color    string   `json:"color,omitempty"`
	Tags     []string `json:"tags,omitempty"`
	Open     int      `json:"open_tasks,omitempty"`
	Excerpt  string   `json:"excerpt,omitempty"`
	TooLarge bool     `json:"too_large,omitempty"`
}

func row(n *note) noteRow {
	r := noteRow{Note: keyOf(n.Path), Title: n.Title, Notebook: n.Dir, Edited: n.Mod.Format(time.RFC3339), Due: n.Due,
		Pinned: n.Pinned, Color: n.Color, Tags: n.Tags, Excerpt: n.Excerpt, TooLarge: n.Big}
	for _, t := range n.Tasks {
		if !t.Done {
			r.Open++
		}
	}
	return r
}

// rows is a page of notes: offset on, limit of them.
func rows(notes []*note, offset, limit int) map[string]any {
	if limit <= 0 {
		limit = listDefault
	}
	limit = min(limit, listMost)
	offset = min(max(offset, 0), len(notes))
	out := []noteRow{}
	for _, n := range notes[offset:min(offset+limit, len(notes))] {
		out = append(out, row(n))
	}
	return map[string]any{"total": len(notes), "offset": offset, "notes": out}
}

func (w *web) toolNotebooks(raw json.RawMessage) (any, error) {
	if err := args(raw, &struct{}{}); err != nil {
		return nil, err
	}
	_, counts := w.v.index()
	type bookRow struct {
		Notebook string `json:"notebook"`
		Notes    int    `json:"notes"`
	}
	out := []bookRow{}
	for _, d := range w.v.folderList() {
		out = append(out, bookRow{d, counts.inDir[d]})
	}
	return map[string]any{"notebooks": out}, nil
}

func (w *web) toolList(raw json.RawMessage) (any, error) {
	var a struct {
		Notebook *string `json:"notebook"`
		Tag      string  `json:"tag"`
		Pinned   bool    `json:"pinned"`
		Due      bool    `json:"due"`
		Limit    int     `json:"limit"`
		Offset   int     `json:"offset"`
	}
	if err := args(raw, &a); err != nil {
		return nil, err
	}
	d := ""
	if a.Notebook != nil {
		var err error
		if d, err = w.toolBook(*a.Notebook); err != nil {
			return nil, err
		}
	}
	tag := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(a.Tag), "#"))
	var out []*note
	for _, n := range w.v.all() {
		if d != "" && n.Dir != d && !within(n.Dir, d) || tag != "" && !hasTag(n, tag) || a.Pinned && !n.Pinned {
			continue
		}
		out = append(out, n)
	}
	if a.Due {
		out = dueFirst(out)
	}
	return rows(out, a.Offset, a.Limit), nil
}

func (w *web) toolSearch(raw json.RawMessage) (any, error) {
	var a struct {
		Query    string  `json:"query"`
		Notebook *string `json:"notebook"`
		Limit    int     `json:"limit"`
	}
	if err := args(raw, &a); err != nil {
		return nil, err
	}
	words := strings.Fields(strings.ToLower(a.Query))
	if len(words) == 0 || len(a.Query) > 200 {
		return nil, toolError("A search takes a word or more, 200 characters at most.")
	}
	d := ""
	if a.Notebook != nil {
		var err error
		if d, err = w.toolBook(*a.Notebook); err != nil {
			return nil, err
		}
	}
	var out []*note
	for _, n := range w.v.all() {
		if found(n, words, d) {
			out = append(out, n)
		}
	}
	return rows(out, 0, a.Limit), nil
}

func (w *web) toolTags(raw json.RawMessage) (any, error) {
	if err := args(raw, &struct{}{}); err != nil {
		return nil, err
	}
	_, counts := w.v.index()
	type tagCount struct {
		Tag   string `json:"tag"`
		Notes int    `json:"notes"`
	}
	out := make([]tagCount, 0, len(counts.tags))
	for _, t := range counts.tags {
		out = append(out, tagCount{t.Name, t.Count})
	}
	return map[string]any{"tags": out}, nil
}

// links are the addresses of the pictures and files in the text of a note in dir: the (address) of a link that leads
// to a file in the vault, not to another note or another site.
func links(body, dir string, exists func(string) bool) []string {
	var out []string
	for _, a := range slices.Concat(addresses(body, linkStart), addresses(body, attrStart)) {
		dest := strings.Trim(body[a.lo:a.hi], "<>")
		if !relative(dest) || slices.Contains(out, dest) {
			continue
		}
		if full, _, _ := target(dir, plainDest(dest), exists); !strings.EqualFold(path.Ext(full), ".md") {
			out = append(out, dest)
		}
	}
	return out
}

func (w *web) toolRead(raw json.RawMessage) (any, error) {
	var a struct {
		Note string `json:"note"`
	}
	if err := args(raw, &a); err != nil {
		return nil, err
	}
	n, err := w.toolNote(a.Note)
	if err != nil {
		return nil, err
	}
	if n.Big {
		return nil, toolError("This note is over 256 KB, too large to read here.")
	}
	b, err := w.v.readFile(n.Path)
	if err != nil {
		return nil, err
	}
	// One read for all of it, so the text, its version and its checkboxes' numbers are of the same file.
	now := &note{Path: n.Path, Dir: n.Dir, Title: n.Title}
	describe(now, b, w.v.exists)
	_, body := splitFront(string(b))
	type taskRow struct {
		Task int    `json:"task"`
		Text string `json:"text"`
		Done bool   `json:"done"`
	}
	tasks := []taskRow{}
	for _, t := range now.Tasks {
		tasks = append(tasks, taskRow{t.N, t.Text, t.Done})
	}
	return map[string]any{
		"note": keyOf(n.Path), "title": n.Title, "notebook": n.Dir, "edited": n.Mod.Format(time.RFC3339),
		"pinned": now.Pinned, "color": now.Color, "due": now.Due, "tags": now.Tags, "tasks": tasks, "attachments": links(body, n.Dir, w.v.exists),
		"version": now.BodyVer, "markdown": body,
	}, nil
}

var pictureTypes = map[string]string{".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".gif": "image/gif", ".webp": "image/webp"}

var textTypes = []string{".txt", ".csv", ".tsv", ".json", ".xml", ".html", ".htm", ".log", ".yaml", ".yml"}

func (w *web) toolAttachment(raw json.RawMessage) (any, error) {
	var a struct {
		Note string `json:"note"`
		File string `json:"file"`
	}
	if err := args(raw, &a); err != nil {
		return nil, err
	}
	n, err := w.toolNote(a.Note)
	if err != nil {
		return nil, err
	}
	dest := strings.Trim(strings.TrimSpace(a.File), "<>")
	if !relative(dest) {
		return nil, toolError("That's not a link to a file of the note's: give the link as the note has it.")
	}
	p, _, ok := target(n.Dir, plainDest(dest), w.v.exists) // the link as the note has it
	if !ok {
		if q, _, ok := target(n.Dir, dest, w.v.exists); ok { // or as it reads
			p = q
		}
	}
	if p == "" {
		return nil, toolError("There's no file " + dest + " beside that note.")
	}
	ext := strings.ToLower(path.Ext(p))
	mime, isPicture := pictureTypes[ext]
	if !isPicture && !slices.Contains(textTypes, ext) {
		return nil, toolError("Cahier gives Claude a note's pictures (PNG, JPEG, GIF, WebP) and text files; not a " + cmp.Or(ext, "file without an extension") + ".")
	}
	f, info, err := w.v.open(p)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, toolError("There's no file " + dest + " beside that note.")
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	most := int64(maxPicture)
	if !isPicture {
		most = maxNote
	}
	if info.Size() > most {
		return nil, toolError(fmt.Sprintf("That file is %s, more than Claude can be given here (%s).", size(info.Size()), size(most)))
	}
	b, err := io.ReadAll(io.LimitReader(f, most+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > most {
		return nil, toolError(fmt.Sprintf("That file is too large (over %s).", size(most)))
	}
	if isPicture {
		return picture{b, mime}, nil
	}
	if !utf8.Valid(b) {
		return nil, toolError("That file isn't text.")
	}
	return string(b), nil
}

func (w *web) toolTasks(raw json.RawMessage) (any, error) {
	var a struct {
		Notebook *string `json:"notebook"`
		Limit    int     `json:"limit"`
		Offset   int     `json:"offset"`
	}
	if err := args(raw, &a); err != nil {
		return nil, err
	}
	d := ""
	if a.Notebook != nil {
		var err error
		if d, err = w.toolBook(*a.Notebook); err != nil {
			return nil, err
		}
	}
	type taskRow struct {
		Task int    `json:"task"`
		Text string `json:"text"`
	}
	type group struct {
		Note     string    `json:"note"`
		Title    string    `json:"title"`
		Notebook string    `json:"notebook,omitempty"`
		Edited   string    `json:"edited"`
		Version  string    `json:"version"`
		Tasks    []taskRow `json:"tasks"`
	}
	notes := []group{}
	limit := a.Limit
	if limit <= 0 {
		limit = listDefault
	}
	limit = min(limit, listMost)
	offset := max(a.Offset, 0)
	open, total := 0, 0
	for _, n := range w.v.all() {
		if d != "" && n.Dir != d && !within(n.Dir, d) {
			continue
		}
		onPage := total >= offset && len(notes) < limit
		var tasks []taskRow
		count := 0
		for _, t := range n.Tasks {
			if !t.Done {
				count++
				if onPage {
					tasks = append(tasks, taskRow{t.N, t.Text})
				}
			}
		}
		if count > 0 {
			total++
			open += count
			if onPage {
				notes = append(notes, group{keyOf(n.Path), n.Title, n.Dir, n.Mod.Format(time.RFC3339), n.BodyVer, tasks})
			}
		}
	}
	return map[string]any{"total": total, "open_tasks": open, "offset": min(offset, total), "notes": notes}, nil
}

func (w *web) toolTrash(raw json.RawMessage) (any, error) {
	if err := args(raw, &struct{}{}); err != nil {
		return nil, err
	}
	type trashRow struct {
		Note     string `json:"note"`
		Title    string `json:"title"`
		Notebook string `json:"notebook,omitempty"`
		Removed  string `json:"removed"`
		DaysLeft int    `json:"days_left"`
	}
	out := []trashRow{}
	now := w.v.now()
	for _, t := range w.v.trashList() {
		left := int(t.Since.Add(trashFor).Sub(now).Hours() / 24)
		out = append(out, trashRow{keyOf(t.Path), t.Title, t.Dir, t.Since.Format(time.RFC3339), max(left, 0)})
	}
	return map[string]any{"trash": out}, nil
}

// changed logs a change Claude made: the tool and the note.
func changed(tool, note string) { log.Printf("mcp: %s %s", tool, note) }

func (w *web) toolCreate(raw json.RawMessage) (any, error) {
	var a struct {
		Title    string   `json:"title"`
		Notebook *string  `json:"notebook"`
		Markdown string   `json:"markdown"`
		Tags     []string `json:"tags"`
	}
	if err := args(raw, &a); err != nil {
		return nil, err
	}
	if fileName(a.Title) == "" {
		return nil, toolError("A note needs a title.")
	}
	d := inboxDir
	if a.Notebook != nil {
		var err error
		if d, err = w.toolBook(*a.Notebook); err != nil {
			return nil, err
		}
	}
	text := joinFront("", a.Markdown)
	if len(a.Tags) > 0 {
		tags, err := cleanTags(a.Tags)
		if err != nil {
			return nil, err
		}
		text = setFront(text, "tags", "["+strings.Join(tags, ", ")+"]")
	}
	if len(text) > maxNote {
		return nil, toolError("That text is over 256 KB, more than a note can be.")
	}
	p, err := w.v.create(d, a.Title, text)
	if err != nil {
		return nil, err
	}
	changed("create_note", keyOf(p))
	return map[string]any{"note": keyOf(p), "title": titleOf(p), "notebook": dirOf(p)}, nil
}

func (w *web) toolAppend(raw json.RawMessage) (any, error) {
	var a struct {
		Note     string `json:"note"`
		Markdown string `json:"markdown"`
	}
	if err := args(raw, &a); err != nil {
		return nil, err
	}
	n, err := w.toolNote(a.Note)
	if err != nil {
		return nil, err
	}
	add := strings.TrimRight(a.Markdown, "\n")
	if strings.TrimSpace(add) == "" {
		return nil, toolError("There's nothing to add.")
	}
	err = w.v.change(n.Path, "", func(s string) (string, error) {
		front, body := splitFront(s)
		body = strings.TrimRight(body, "\n")
		if body != "" {
			body += "\n\n"
		}
		s = joinFront(front, body+add+"\n")
		if len(s) > maxNote {
			return "", toolError("With that added the note would be over 256 KB, more than a note can be.")
		}
		return s, nil
	})
	if err != nil {
		return nil, err
	}
	changed("append_to_note", keyOf(n.Path))
	return map[string]any{"note": keyOf(n.Path), "added": true}, nil
}

func (w *web) toolUpdate(raw json.RawMessage) (any, error) {
	var a struct {
		Note     string  `json:"note"`
		Markdown *string `json:"markdown"`
		Version  string  `json:"version"`
	}
	if err := args(raw, &a); err != nil {
		return nil, err
	}
	n, err := w.toolNote(a.Note)
	if err != nil {
		return nil, err
	}
	if a.Version == "" {
		return nil, toolError("update_note needs the version read_note gave.")
	}
	if a.Markdown == nil {
		return nil, toolError("update_note needs markdown, the note's new text (\"\" to empty it).")
	}
	kept := ""
	ver, err := w.v.saveWith(n.Path, *a.Markdown, a.Version, &kept)
	if err != nil {
		return nil, err
	}
	changed("update_note", keyOf(n.Path))
	return keptOut(map[string]any{"note": keyOf(n.Path), "version": ver}, kept), nil
}

// keptOut adds to a change's answer where the note's text as it was went, if it went to the Trash.
func keptOut(out map[string]any, kept string) map[string]any {
	if kept != "" {
		out["kept_in_trash"] = keyOf(kept)
	}
	return out
}

func (w *web) toolEdit(raw json.RawMessage) (any, error) {
	var a struct {
		Note    string  `json:"note"`
		OldText string  `json:"old_text"`
		NewText *string `json:"new_text"`
	}
	if err := args(raw, &a); err != nil {
		return nil, err
	}
	if a.OldText == "" || a.NewText == nil {
		return nil, toolError("edit_note needs old_text, the passage as it is, and new_text, what takes its place.")
	}
	n, err := w.toolNote(a.Note)
	if err != nil {
		return nil, err
	}
	ver, kept := "", ""
	err = w.v.changeWith(n.Path, "", func(s string) (string, error) {
		front, body := splitFront(s)
		switch c := strings.Count(body, a.OldText); c {
		case 0:
			return "", toolError("That passage isn't in the note's text as it is now, exactly (spaces and line breaks too): read_note has the text.")
		case 1:
		default:
			return "", toolError(fmt.Sprintf("That passage is in the note %d times: give more of it around the change, so it's there once.", c))
		}
		body = strings.Replace(body, a.OldText, *a.NewText, 1)
		out := joinFront(front, body)
		if len(out) > maxNote {
			return "", toolError("With that change the note would be over 256 KB, more than a note can be.")
		}
		ver = version([]byte(body))
		return out, nil
	}, &kept)
	if err != nil {
		return nil, err
	}
	changed("edit_note", keyOf(n.Path))
	return keptOut(map[string]any{"note": keyOf(n.Path), "version": ver}, kept), nil
}

func (w *web) toolTick(raw json.RawMessage) (any, error) {
	var a struct {
		Note    string `json:"note"`
		Task    *int   `json:"task"`
		Done    *bool  `json:"done"`
		Version string `json:"version"`
	}
	if err := args(raw, &a); err != nil {
		return nil, err
	}
	if a.Task == nil || a.Done == nil {
		return nil, toolError("tick_task needs the checkbox's number and done.")
	}
	if a.Version == "" {
		return nil, toolError("tick_task needs the version from read_note or list_tasks.")
	}
	n, err := w.toolNote(a.Note)
	if err != nil {
		return nil, err
	}
	text := ""
	err = w.v.change(n.Path, "", func(s string) (string, error) {
		_, body := splitFront(s)
		if version([]byte(body)) != a.Version {
			return "", errConflict
		}
		now := &note{Path: n.Path, Dir: n.Dir, Title: n.Title}
		describe(now, []byte(s), w.v.exists)
		if *a.Task < 0 || *a.Task >= len(now.Tasks) {
			return "", toolError(fmt.Sprintf("That note has %d checkboxes, numbered from 0.", len(now.Tasks)))
		}
		t := now.Tasks[*a.Task]
		text = t.Text
		if t.Done == *a.Done {
			return s, nil
		}
		out, ok := tick(s, *a.Task)
		if !ok {
			return "", errConflict
		}
		return out, nil
	})
	if err != nil {
		return nil, err
	}
	changed("tick_task", keyOf(n.Path))
	return map[string]any{"note": keyOf(n.Path), "task": *a.Task, "text": text, "done": *a.Done}, nil
}

func (w *web) toolMove(raw json.RawMessage) (any, error) {
	var a struct {
		Note     string  `json:"note"`
		Title    *string `json:"title"`
		Notebook *string `json:"notebook"`
	}
	if err := args(raw, &a); err != nil {
		return nil, err
	}
	n, err := w.toolNote(a.Note)
	if err != nil {
		return nil, err
	}
	title, d := n.Title, n.Dir
	if a.Title != nil {
		if title = strings.TrimSpace(*a.Title); fileName(title) == "" {
			return nil, toolError("A note needs a title.")
		}
	}
	if a.Notebook != nil {
		if d, err = w.toolBook(*a.Notebook); err != nil {
			return nil, err
		}
	}
	to, err := w.v.relocate(n.Path, d, title)
	if err != nil {
		return nil, err
	}
	changed("move_note", keyOf(n.Path)+" → "+keyOf(to))
	return map[string]any{"note": keyOf(to), "title": titleOf(to), "notebook": dirOf(to)}, nil
}

func (w *web) toolSet(raw json.RawMessage) (any, error) {
	var a struct {
		Note   string  `json:"note"`
		Pinned *bool   `json:"pinned"`
		Color  *string `json:"color"`
		Due    *string `json:"due"`
	}
	if err := args(raw, &a); err != nil {
		return nil, err
	}
	n, err := w.toolNote(a.Note)
	if err != nil {
		return nil, err
	}
	c := ""
	if a.Color != nil {
		c = strings.ToLower(strings.TrimSpace(*a.Color))
		if c == "none" {
			c = ""
		}
		if c != "" && !slices.Contains(colors, c) {
			return nil, toolError("A color is one of none, " + strings.Join(colors, ", ") + ".")
		}
	}
	due := ""
	if a.Due != nil {
		due = strings.TrimSpace(*a.Due)
		if strings.EqualFold(due, "none") {
			due = ""
		}
		if due != "" && dueDate(due) != due {
			return nil, toolError("A due date is a day, written as 2027-01-15, or none.")
		}
	}
	if a.Pinned == nil && a.Color == nil && a.Due == nil {
		return nil, toolError("set_note needs pinned, color or due.")
	}
	err = w.v.change(n.Path, "", func(s string) (string, error) {
		if a.Pinned != nil {
			s = setFront(s, "pinned", map[bool]string{true: "true"}[*a.Pinned])
		}
		if a.Color != nil {
			s = setFront(s, "color", c)
		}
		if a.Due != nil {
			s = setFront(s, "due", due)
		}
		return s, nil
	})
	if err != nil {
		return nil, err
	}
	changed("set_note", keyOf(n.Path))
	m := w.v.get(n.Path)
	if m == nil {
		m = n
	}
	return map[string]any{"note": keyOf(n.Path), "pinned": m.Pinned, "color": m.Color, "due": m.Due}, nil
}

// cleanTags checks tags as a note's #tags are read (hashTags): a letter or _ first, then letters, digits, _ - /;
// lower case, without # and without a / or - at the end.
func cleanTags(in []string) ([]string, error) {
	var out []string
	for _, t := range in {
		t = strings.ToLower(strings.TrimRight(strings.TrimPrefix(strings.TrimSpace(t), "#"), "/-"))
		r, _ := utf8.DecodeRuneInString(t)
		ok := t != "" && (unicode.IsLetter(r) || r == '_')
		for _, r := range t {
			ok = ok && (unicode.IsLetter(r) || unicode.IsNumber(r) || strings.ContainsRune("_/-", r))
		}
		if !ok {
			return nil, toolError(fmt.Sprintf("%q can't be a tag: a letter or _ first, then letters, digits, _ - /.", t))
		}
		if !slices.Contains(out, t) {
			out = append(out, t)
		}
	}
	return out, nil
}

func (w *web) toolTag(raw json.RawMessage) (any, error) {
	var a struct {
		Note   string   `json:"note"`
		Add    []string `json:"add"`
		Remove []string `json:"remove"`
	}
	if err := args(raw, &a); err != nil {
		return nil, err
	}
	add, err := cleanTags(a.Add)
	if err != nil {
		return nil, err
	}
	remove, err := cleanTags(a.Remove)
	if err != nil {
		return nil, err
	}
	if len(add)+len(remove) == 0 {
		return nil, toolError("tag_note needs a tag to add or to remove.")
	}
	n, err := w.toolNote(a.Note)
	if err != nil {
		return nil, err
	}
	err = w.v.change(n.Path, "", func(s string) (string, error) {
		front, _ := splitFront(s)
		tags := parseFront(front).tags
		for _, t := range add {
			if !slices.Contains(tags, t) {
				tags = append(tags, t)
			}
		}
		tags = slices.DeleteFunc(tags, func(t string) bool { return slices.Contains(remove, t) })
		if len(tags) == 0 {
			return setFront(s, "tags", ""), nil
		}
		return setFront(s, "tags", "["+strings.Join(tags, ", ")+"]"), nil
	})
	if err != nil {
		return nil, err
	}
	changed("tag_note", keyOf(n.Path))
	m := w.v.get(n.Path)
	if m == nil {
		m = n
	}
	out := map[string]any{"note": keyOf(n.Path), "tags": m.Tags}
	var still []string
	for _, t := range remove {
		if slices.Contains(m.Tags, t) {
			still = append(still, "#"+t)
		}
	}
	if len(still) > 0 {
		out["still_in_text"] = still
	}
	return out, nil
}

func (w *web) toolTrashNote(raw json.RawMessage) (any, error) {
	var a struct {
		Note string `json:"note"`
	}
	if err := args(raw, &a); err != nil {
		return nil, err
	}
	n, err := w.toolNote(a.Note)
	if err != nil {
		return nil, err
	}
	in, err := w.v.toTrash(n.Path)
	if err != nil {
		return nil, err
	}
	changed("trash_note", keyOf(n.Path))
	return map[string]any{"trashed": keyOf(n.Path), "restore_with": keyOf(in), "days": int(trashFor.Hours() / 24)}, nil
}

func (w *web) toolRestore(raw json.RawMessage) (any, error) {
	var a struct {
		Note string `json:"note"`
	}
	if err := args(raw, &a); err != nil {
		return nil, err
	}
	trash := w.v.trashList()
	p, ok := notePath(a.Note)
	if !ok || !slices.ContainsFunc(trash, func(t trashed) bool { return t.Path == p }) {
		return nil, toolError(fmt.Sprintf("There's no note %q in the Trash: list_trash has them.", a.Note))
	}
	to, err := w.v.restore(p)
	if err != nil {
		return nil, err
	}
	changed("restore_note", keyOf(to))
	return map[string]any{"note": keyOf(to), "notebook": dirOf(to)}, nil
}
