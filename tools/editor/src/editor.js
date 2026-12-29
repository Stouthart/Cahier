// Cahier's editor: the one script of the app, on the editor's page alone. It puts a rich editor where the page has
// the note's text in a plain form: the note as its page shows it, edited as it's shown, with a bar of buttons and
// the keys of a word processor; the file stays Markdown, written back when it's saved. One click away is the
// Markdown view (markdown.js, loaded when it's first asked for), the text itself; which one a browser shows is
// remembered. Either saves by itself a second after typing stops, checked against the version the page had, so a
// change made elsewhere is never written over; it says how things stand in the header. Pictures and files dropped
// or pasted in go to the note's attachments folder. Without this script the page is a form with Save, and works as
// it is.

import { EditorState, Plugin, TextSelection } from "prosemirror-state";
import { EditorView, Decoration, DecorationSet } from "prosemirror-view";
import { Slice, Fragment } from "prosemirror-model";
import { keymap } from "prosemirror-keymap";
import { history, undo, redo } from "prosemirror-history";
import { baseKeymap, toggleMark, setBlockType, wrapIn, lift, chainCommands, exitCode } from "prosemirror-commands";
import { wrapInList, splitListItem, liftListItem, sinkListItem } from "prosemirror-schema-list";
import { inputRules, wrappingInputRule, textblockTypeInputRule, InputRule, undoInputRule } from "prosemirror-inputrules";
import { dropCursor } from "prosemirror-dropcursor";
import { quiet, loaded } from "./quiet.js";
import { gapCursor } from "prosemirror-gapcursor";
import {
  tableEditing, goToNextCell, isInTable, addRowBefore, addRowAfter, addColumnBefore, addColumnAfter,
  deleteRow, deleteColumn, deleteTable,
} from "prosemirror-tables";
import { schema, parse, serialize, fragmentText, setBase, address } from "./md.js";

const form = document.getElementById("editor");
const area = form && form.querySelector("textarea");
const tools = document.getElementById("tools"), tableMenu = document.getElementById("table-menu");
const linker = document.getElementById("linker");
const stateEl = document.getElementById("state"), said = document.getElementById("said");
const problemEl = document.getElementById("problem");
const me = document.currentScript;
const nonce = me ? me.dataset.nonce || "" : "";
const nodes = schema.nodes, marks = schema.marks;

// ---- Saving ----

let ver = form ? form.elements.ver.value : "";
let dirty = false, stopped = false, timer = 0, saving = null;

// say shows how the save goes, short, after the title (Saving…, Saved); a problem goes in its line above the text
// (#problem, an alert), where it has room, until a save makes it. A screen reader hears the problems and each Saved
// (#said), not every Saving….
function say(text, problem) {
  if (!stateEl) return;
  if (problem) {
    stateEl.textContent = "";
    if (problemEl) { problemEl.textContent = text; problemEl.hidden = false; }
    return;
  }
  stateEl.textContent = text;
  if (problemEl && text === "Saved") problemEl.hidden = true;
  if (said) said.textContent = text === "Saved" ? text : "";
}

// schedule saves in delay ms, once.
function schedule(delay) {
  clearTimeout(timer);
  timer = setTimeout(save, delay);
}

function soon() {
  dirty = true;
  if (!stopped) schedule(1000);
}

// save sends what's typed, if it isn't saved yet; the one on its way, if one is. It answers whether the text is saved
// (true), or stays unsaved (false: a problem, said).
function save() {
  if (saving) return saving;
  clearTimeout(timer);
  if (stopped) return Promise.resolve(false);
  if (!dirty) return Promise.resolve(true);
  dirty = false;
  saving = saveOnce().finally(() => { saving = null; });
  return saving;
}

// saveOnce is one save: signed out, it tries again until signed in; a note changed or gone elsewhere stops the saves.
async function saveOnce() {
  say("Saving…");
  try {
    const body = new URLSearchParams({ text: currentText(), ver });
    const r = await fetch(form.action, { method: "POST", headers: { "X-Cahier-Save": "1" }, body });
    if (r.redirected && new URL(r.url).pathname === "/login") {
      dirty = true;
      say("Not saved: signed out. Sign in again (in another tab); this page then saves by itself.", true);
      schedule(5000);
      return false;
    }
    const j = await r.json().catch(() => ({}));
    if (r.ok && j.ver) {
      ver = j.ver;
      say(dirty ? "" : "Saved");
      if (dirty) schedule(1000);
      return true;
    }
    dirty = true;
    stopped = r.status === 409 || r.status === 404;
    say(j.error || (r.status === 413 ? "Not saved: the note is too large." : "Not saved: something went wrong."), true);
  } catch {
    dirty = true;
    say("Not saved: Cahier didn't answer. Trying again…", true);
    schedule(5000);
  }
  return false;
}

// attach puts a file in the note's attachments folder; what comes back says how to link it ({link, image, name}).
async function attach(file) {
  say("Adding " + (file.type.startsWith("image/") ? "the picture" : "the file") + "…");
  const fd = new FormData();
  fd.append("file", file, file.name || "pasted");
  try {
    const r = await fetch(form.dataset.attach, { method: "POST", body: fd });
    const j = await r.json().catch(() => ({}));
    if (!r.ok || !j.link) { say(j.error || "Not added: something went wrong.", true); return null; }
    say("");
    return j;
  } catch {
    say("Not added: Cahier didn't answer.", true);
    return null;
  }
}

// ---- The two views ----

let view = null; // the rich editor
let cm = null; // the Markdown view while it's open: {text(), focus(), destroy()}
let mode = "rich";
let richText = ""; // the text the rich editor's document was made of, while it hasn't changed
let richChanged = false;
let cmText = ""; // the text the Markdown view was opened with

// currentText is the note's text as it stands: unchanged in the rich editor, it's the text it was made of, so only
// a change writes the file in the editor's own way.
function currentText() {
  if (mode === "markdown" && cm) return cm.text();
  return richChanged ? serialize(view.state.doc) : richText;
}

const remember = (m) => { try { localStorage.setItem("cahier-editor", m); } catch { /* a private window */ } };

let markdownScript = null;

// loadMarkdown fetches the Markdown view's script, the first time it's asked for.
function loadMarkdown() {
  if (window.cahierMarkdown) return Promise.resolve(window.cahierMarkdown);
  if (!markdownScript) {
    markdownScript = new Promise((ok, fail) => {
      const s = document.createElement("script");
      s.src = me.dataset.markdown;
      s.onload = () => (window.cahierMarkdown ? ok(window.cahierMarkdown) : fail(new Error("no editor")));
      s.onerror = () => { markdownScript = null; fail(new Error("not loaded")); };
      document.head.append(s);
    });
  }
  return markdownScript;
}

let switching = false; // a view's being changed: a second press waits for it

async function toMarkdown(focus) {
  let lib;
  try { lib = await loaded(loadMarkdown, nothingToSave); } catch { say("The Markdown view didn't load.", true); return; }
  if (!lib) return;
  cmText = currentText();
  cm = lib.mount(form, view.dom, cmText, { nonce, changed: soon, save, attach });
  view.dom.hidden = true;
  mode = "markdown";
  showTools();
  if (focus) cm.focus();
}

function toRich(focus) {
  const text = cm.text();
  if (text !== cmText) { // changed in the Markdown view: the rich editor reads it anew
    view.updateState(newState(text));
    richText = text;
    richChanged = false;
  }
  cm.destroy();
  cm = null;
  view.dom.hidden = false;
  mode = "rich";
  showTools();
  if (focus) view.focus();
}

// ---- The rich editor's pieces ----

// A list item with a box: the note page's box (.tick); a tap ticks it.
class Item {
  constructor(node, v, getPos) {
    this.node = node;
    this.dom = this.contentDOM = document.createElement("li");
    if (node.attrs.checked == null) return;
    this.dom.className = "task";
    this.box = document.createElement("span");
    this.box.contentEditable = "false";
    this.box.setAttribute("role", "checkbox");
    this.box.addEventListener("mousedown", (e) => {
      e.preventDefault();
      const pos = getPos();
      if (pos != null) v.dispatch(v.state.tr.setNodeMarkup(pos, null, { ...this.node.attrs, checked: !this.node.attrs.checked }));
    });
    this.contentDOM = document.createElement("div");
    this.dom.append(this.box, this.contentDOM);
    this.draw();
  }
  draw() {
    const on = !!this.node.attrs.checked;
    this.box.className = on ? "tick on" : "tick";
    this.box.setAttribute("aria-checked", String(on));
  }
  update(node) {
    if (node.type !== this.node.type || (node.attrs.checked == null) !== (this.node.attrs.checked == null)) return false;
    this.node = node;
    if (this.box) this.draw();
    return true;
  }
  ignoreMutation(m) { return !!this.box && m.type !== "selection" && (m.target === this.box || m.target === this.dom); }
}

// HTML of the note's own: drawn as the page draws it (what's safe of it), changed in the Markdown view.
const okTags = new Set(("a abbr b bdi bdo blockquote br caption center cite code col colgroup dd del details dfn div dl dt em " +
  "figcaption figure font h1 h2 h3 h4 h5 h6 hr i img ins kbd li mark ol p pre q rp rt ruby s samp small span strike strong " +
  "sub summary sup table tbody td tfoot th thead time tr u ul var").split(" "));
const okAttrs = new Set(["href", "src", "alt", "title", "colspan", "rowspan", "align", "width", "height", "open", "start", "dir", "lang", "datetime"]);
const dropped = new Set(["script", "style", "template", "iframe", "object", "embed", "noscript", "textarea", "select", "button", "input", "form", "svg", "math"]);

function copySafe(from, to) {
  for (const n of from.childNodes) {
    if (n.nodeType === 3) { to.append(n.data); continue; }
    if (n.nodeType !== 1) continue;
    const tag = n.localName;
    if (dropped.has(tag)) continue;
    if (!okTags.has(tag)) { copySafe(n, to); continue; }
    const el = document.createElement(tag);
    for (const a of n.attributes) {
      if (!okAttrs.has(a.name)) continue;
      let v = a.value;
      if (a.name === "href" || a.name === "src") {
        if (/^\s*(javascript|vbscript|data|file):/i.test(v) && !(a.name === "src" && /^data:image\/(png|gif|jpeg|webp);/i.test(v))) continue;
        v = address(v);
      }
      el.setAttribute(a.name, v);
    }
    copySafe(n, el);
    to.append(el);
  }
}

class Html {
  constructor(node) {
    this.dom = document.createElement("div");
    this.dom.className = "raw-html";
    this.dom.title = "HTML: change it in the Markdown view";
    copySafe(new window.DOMParser().parseFromString("<body>" + node.attrs.html, "text/html").body, this.dom);
    this.dom.addEventListener("click", (e) => { if (e.target.closest("a")) e.preventDefault(); });
  }
  ignoreMutation() { return true; }
}

// ---- Commands ----

const listTypes = [nodes.bullet_list, nodes.ordered_list];

// listAt: the list the selection is in and its position ({node, pos}), or null.
function listAt(st) {
  const { $from } = st.selection;
  for (let d = $from.depth; d > 0; d--) {
    const n = $from.node(d);
    if (listTypes.includes(n.type)) return { node: n, pos: $from.before(d) };
  }
  return null;
}

function itemAt(st) {
  const { $from } = st.selection;
  for (let d = $from.depth; d > 0; d--) if ($from.node(d).type === nodes.list_item) return { node: $from.node(d), pos: $from.before(d) };
  return null;
}

// markActive: whether the selection has the mark (all of it, or where the cursor is).
function markActive(st, type) {
  const { from, $from, to, empty } = st.selection;
  if (empty) return !!type.isInSet(st.storedMarks || $from.marks());
  return st.doc.rangeHasMark(from, to, type);
}

// setTasks gives the list's items boxes, or takes them off.
function setTasks(tr, l, on) {
  l.node.forEach((item, off) => {
    const want = on ? (item.attrs.checked == null ? false : item.attrs.checked) : null;
    if (want !== item.attrs.checked) tr.setNodeMarkup(l.pos + 1 + off, null, { ...item.attrs, checked: want });
  });
  return tr;
}

// list is the bar's list buttons: a list of the kind, or back to text when it's that already; a list of another kind
// turns into this one.
function list(kind) {
  return (st, dispatch) => {
    const type = kind === "ordered" ? nodes.ordered_list : nodes.bullet_list, task = kind === "task";
    const l = listAt(st);
    if (l) {
      const isTask = l.node.firstChild.attrs.checked != null;
      if (l.node.type === type && isTask === task) return liftListItem(nodes.list_item)(st, dispatch);
      if (!dispatch) return true;
      const tr = st.tr;
      if (l.node.type !== type) tr.setNodeMarkup(l.pos, type, { tight: l.node.attrs.tight });
      dispatch(setTasks(tr, { node: tr.doc.nodeAt(l.pos), pos: l.pos }, task));
      return true;
    }
    return wrapInList(type)(st, dispatch && ((tr) => {
      if (task) { const nl = listAt(st.apply(tr)); if (nl) setTasks(tr, nl, true); }
      dispatch(tr);
    }));
  };
}

// tickHere turns over the box of the item the cursor is in (⌘↩).
function tickHere(st, dispatch) {
  const it = itemAt(st);
  if (!it || it.node.attrs.checked == null) return false;
  if (dispatch) dispatch(st.tr.setNodeMarkup(it.pos, null, { ...it.node.attrs, checked: !it.node.attrs.checked }));
  return true;
}

// Enter in an item with a box makes a new item with an empty box.
function newItem(st, dispatch) {
  const it = itemAt(st);
  return splitListItem(nodes.list_item, it && it.node.attrs.checked != null ? { checked: false } : undefined)(st, dispatch);
}

function quote(st, dispatch) {
  const { $from } = st.selection;
  for (let d = $from.depth; d > 0; d--) if ($from.node(d).type === nodes.blockquote) return lift(st, dispatch);
  return wrapIn(nodes.blockquote)(st, dispatch);
}

// insertTable puts a table of three columns (a header row and one more) after the block the cursor is in.
function insertTable(st, dispatch) {
  if (isInTable(st)) return false;
  const row = (type) => nodes.table_row.create(null, [type.create(), type.create(), type.create()]);
  const table = nodes.table.create(null, [row(nodes.table_header), row(nodes.table_cell)]);
  if (dispatch) {
    const { $to } = st.selection;
    const at = $to.depth ? $to.after(1) : $to.pos;
    const tr = st.tr.insert(at, table);
    tr.setSelection(TextSelection.near(tr.doc.resolve(at + 3)));
    dispatch(tr.scrollIntoView());
  }
  return true;
}

// blockKind is what the bar's style menu says of the block the cursor is in.
function blockKind(st) {
  const p = st.selection.$from.parent;
  if (p.type === nodes.heading) return String(Math.min(p.attrs.level, 3));
  if (p.type === nodes.code_block) return "code";
  return "p";
}

function setKind(k) {
  if (k === "code") return setBlockType(nodes.code_block);
  if (k === "p") return setBlockType(nodes.paragraph);
  return setBlockType(nodes.heading, { level: +k });
}

// ---- Links ----

const linkInput = linker && linker.querySelector("input");
let linkRange = null;

// linkAround: the link at the cursor or the selection's start ({from, to, mark}), or null.
function linkAround(st) {
  const $p = st.selection.$from, parent = $p.parent, start = $p.start();
  let mark = null;
  for (const i of [$p.index(), $p.index() - 1]) if (!mark && i >= 0 && i < parent.childCount) mark = marks.link.isInSet(parent.child(i).marks);
  if (!mark) return null;
  // the run of the link's pieces that holds the cursor
  let from = -1, to = -1, found = null;
  const holds = () => from >= 0 && from <= $p.pos && to >= $p.pos;
  parent.forEach((child, off) => {
    if (found) return;
    const pos = start + off;
    if (mark.isInSet(child.marks)) { if (from < 0) from = pos; to = pos + child.nodeSize; return; }
    if (holds()) found = { from, to };
    from = -1;
  });
  if (!found && holds()) found = { from, to };
  return found && { ...found, mark };
}

function openLink() {
  if (!linker || !view || mode !== "rich") return false;
  const st = view.state, l = linkAround(st);
  linkRange = l && st.selection.empty ? { from: l.from, to: l.to } : { from: st.selection.from, to: st.selection.to };
  linkInput.value = l ? l.mark.attrs.href : "";
  linker.hidden = false;
  linker.querySelector("[data-do=unlink]").hidden = !l;
  linkInput.focus();
  linkInput.select();
  return true;
}

function closeLink(focus) {
  if (!linker) return;
  linker.hidden = true;
  linkRange = null;
  if (focus) view.focus();
}

function applyLink() {
  if (!linkRange) return closeLink(true);
  let href = linkInput.value.trim();
  const { from, to } = linkRange, tr = view.state.tr;
  if (!href) {
    tr.removeMark(from, to, marks.link);
  } else {
    if (/^www\./i.test(href)) href = "https://" + href;
    href = href.replace(/ /g, "%20");
    const mark = marks.link.create({ href });
    if (from === to) {
      tr.insert(from, schema.text(href, [mark]));
      tr.setSelection(TextSelection.create(tr.doc, from + href.length));
    } else {
      tr.removeMark(from, to, marks.link).addMark(from, to, mark);
    }
  }
  view.dispatch(tr);
  closeLink(true);
}

// ---- Files ----

// addFiles uploads files and puts them in at pos: a picture as a picture, a file as a link with its name.
// drops are where the files still going up go: each moved along by what's typed meanwhile (dispatchTransaction).
const drops = new Set();

async function addFiles(files, pos) {
  const spot = { pos };
  drops.add(spot);
  try {
    for (const file of files) {
      const j = await attach(file);
      if (!j) return;
      const st = view.state, at = Math.min(spot.pos, st.doc.content.size);
      const node = j.image ? nodes.image.create({ src: j.link, alt: "" }) : schema.text(j.name, [marks.link.create({ href: j.link })]);
      const tr = st.tr;
      if (st.doc.resolve(at).parent.inlineContent) tr.insert(at, node);
      else tr.insert(at, nodes.paragraph.create(null, node));
      view.dispatch(tr);
      spot.pos = tr.mapping.map(at);
    }
  } finally {
    drops.delete(spot);
  }
}

// uploading is whether a file is on its way in, in either view; switching views and leaving wait for it (quiet.js),
// so its link lands in the text that's saved.
const uploading = () => drops.size > 0 || !!(cm && cm.uploading());
const nothingToSave = { uploading, unsaved: () => false, save, pause: () => new Promise((r) => setTimeout(r, 100)) };

// ---- Input rules: Markdown typed becomes what it makes ----

// markRule: text between marks (**…**) becomes marked when its last mark is typed (that one isn't in the text yet).
function markRule(re, type) {
  return new InputRule(re, (st, m, start, end) => {
    const open = m[1].length, len = m[2].length, at = start + m[0].length - 2 * open - len;
    const tr = st.tr.delete(at + open + len, end).delete(at, at + open);
    return tr.addMark(at, at + len, type.create()).removeStoredMark(type);
  });
}

const rules = inputRules({
  rules: [
    textblockTypeInputRule(/^(#{1,6})\s$/, nodes.heading, (m) => ({ level: m[1].length })),
    wrappingInputRule(/^\s*>\s$/, nodes.blockquote),
    wrappingInputRule(/^\s*([-+*])\s$/, nodes.bullet_list),
    wrappingInputRule(/^(\d+)([.)])\s$/, nodes.ordered_list, (m) => ({ order: +m[1], delim: m[2] }),
      (m, node) => node.childCount + node.attrs.order === +m[1]),
    textblockTypeInputRule(/^```([\w+-]*)\s$/, nodes.code_block, (m) => ({ params: m[1] })),
    new InputRule(/^\[([ xX]?)\]\s$/, (st, m, start, end) => { // a box, at the start of a list item
      const it = itemAt(st), $f = st.selection.$from;
      if (!it || it.node.attrs.checked != null || $f.index($f.depth - 1) !== 0) return null;
      return st.tr.delete(start, end).setNodeMarkup(it.pos, null, { ...it.node.attrs, checked: /x/i.test(m[1]) });
    }),
    new InputRule(/^(?:---|\*\*\*|___)$/, (st, m, start, end) => { // a paragraph of just ---: a line
      const $s = st.doc.resolve(start);
      if ($s.parent.type !== nodes.paragraph || $s.parent.content.size !== end - $s.start()) return null;
      const tr = st.tr.replaceWith($s.before(), $s.after(), [nodes.horizontal_rule.create(), nodes.paragraph.create()]);
      return tr.setSelection(TextSelection.create(tr.doc, $s.before() + 2));
    }),
    markRule(/(?:^|[^*\w])(\*\*)([^*\s](?:[^*]*[^*\s])?)\*\*$/, marks.strong),
    markRule(/(?:^|[^*\w])(\*)([^*\s](?:[^*]*[^*\s])?)\*$/, marks.em),
    markRule(/(?:^|[^_\w])(_)([^_\s](?:[^_]*[^_\s])?)_$/, marks.em),
    markRule(/(?:^|[^~])(~~)([^~\s](?:[^~]*[^~\s])?)~~$/, marks.strike),
    markRule(/(?:^|[^`])(`)([^`]+)`$/, marks.code),
  ],
});

// ---- Keys ----

const keys = keymap({
  Backspace: undoInputRule, // right after a conversion (- made a list), it's undone
  "Mod-z": undo, "Shift-Mod-z": redo, "Mod-y": redo,
  "Mod-b": toggleMark(marks.strong), "Mod-i": toggleMark(marks.em), "Mod-e": toggleMark(marks.code),
  "Shift-Mod-x": toggleMark(marks.strike), "Mod-k": () => openLink(),
  "Mod-s": () => { save(); return true; },
  "Mod-Alt-0": setKind("p"), "Mod-Alt-1": setKind("1"), "Mod-Alt-2": setKind("2"), "Mod-Alt-3": setKind("3"),
  "Shift-Mod-7": list("ordered"), "Shift-Mod-8": list("bullet"), "Shift-Mod-9": list("task"),
  "Mod-Enter": chainCommands(tickHere, exitCode),
  "Shift-Enter": chainCommands(exitCode, (st, dispatch) => {
    if (dispatch) dispatch(st.tr.replaceSelectionWith(nodes.hard_break.create()).scrollIntoView());
    return true;
  }),
  Enter: newItem,
  Tab: chainCommands(goToNextCell(1), sinkListItem(nodes.list_item)),
  "Shift-Tab": chainCommands(goToNextCell(-1), liftListItem(nodes.list_item)),
});

// ---- The bar ----

const commands = {
  strong: toggleMark(marks.strong), em: toggleMark(marks.em), strike: toggleMark(marks.strike), code: toggleMark(marks.code),
  link: () => openLink(),
  bullet: list("bullet"), ordered: list("ordered"), task: list("task"),
  quote, table: insertTable,
  "row-before": addRowBefore, "row-after": addRowAfter, "col-before": addColumnBefore, "col-after": addColumnAfter,
  "row-delete": deleteRow, "col-delete": deleteColumn, "table-delete": deleteTable,
};

function showTools() {
  if (!tools || !view) return;
  tools.classList.toggle("md", mode === "markdown");
  const toggle = document.getElementById("view");
  if (toggle) { toggle.setAttribute("aria-pressed", String(mode === "markdown")); toggle.classList.toggle("on", mode === "markdown"); }
  if (mode === "markdown") { closeLink(false); return; }
  const st = view.state;
  const press = (name, on) => {
    const b = tools.querySelector(`[data-do=${name}]`);
    if (b) { b.setAttribute("aria-pressed", String(on)); b.classList.toggle("on", on); }
  };
  for (const m of ["strong", "em", "strike", "code"]) press(m, markActive(st, marks[m]));
  press("link", !!linkAround(st));
  const l = listAt(st), task = !!l && l.node.firstChild.attrs.checked != null;
  press("bullet", !!l && l.node.type === nodes.bullet_list && !task);
  press("ordered", !!l && l.node.type === nodes.ordered_list && !task);
  press("task", task);
  let inQuote = false;
  for (let d = st.selection.$from.depth; d > 0; d--) if (st.selection.$from.node(d).type === nodes.blockquote) inQuote = true;
  press("quote", inQuote);
  const kind = tools.querySelector("#kind");
  if (kind) kind.value = blockKind(st);
  // In a table, Table is lit and opens its menu (the browser's popover); out of one it puts one in, and its menu goes.
  const inTable = isInTable(st), tb = tools.querySelector("[data-do=table]");
  if (tb && tableMenu) {
    tb.classList.toggle("on", inTable);
    tb.popoverTargetElement = inTable ? tableMenu : null;
    if (!inTable && tableMenu.matches(":popover-open")) tableMenu.hidePopover();
  }
}

function wireTools() {
  for (const b of form.querySelectorAll(".tools [data-do]")) {
    b.addEventListener("mousedown", (e) => e.preventDefault()); // the editor keeps its selection
    b.addEventListener("click", () => {
      const what = b.dataset.do;
      if (mode !== "rich") return;
      if (what === "table" && b.popoverTargetElement) return; // its menu opens instead
      if (what === "picture") { form.querySelector("#picture").click(); return; }
      const cmd = commands[what];
      if (!cmd) return;
      cmd(view.state, view.dispatch, view);
      if (what !== "link") view.focus();
    });
  }
  const toggle = document.getElementById("view");
  if (toggle) {
    toggle.hidden = false;
    toggle.addEventListener("click", async () => {
      if (switching) return;
      switching = true;
      remember(mode === "rich" ? "markdown" : "rich");
      try {
        if (mode === "rich") await toMarkdown(true);
        else if (await quiet(nothingToSave)) toRich(true);
      } finally { switching = false; }
    });
  }
  if (tableMenu) for (const b of tableMenu.querySelectorAll("[data-table]")) {
    b.addEventListener("mousedown", (e) => e.preventDefault()); // the editor keeps its selection
    b.addEventListener("click", () => {
      tableMenu.hidePopover();
      const cmd = commands[b.dataset.table];
      if (cmd && mode === "rich") cmd(view.state, view.dispatch, view);
      view.focus();
    });
  }
  const kind = tools.querySelector("#kind");
  if (kind) {
    // The Style box hands the focus back to the text once its list closes, chosen from or not, the cursor where it
    // was: the browser gives it to the box (ringed) as the list goes, after a choice too, so a moment later.
    const back = () => setTimeout(() => { if (mode === "rich") view.focus(); }, 0);
    kind.addEventListener("change", () => {
      setKind(kind.value)(view.state, view.dispatch);
      kind.value = blockKind(view.state); // what it is now: a table's cell stays text
      back();
    });
    if (CSS.supports("selector(:open)")) kind.addEventListener("pointerdown", () => {
      let seen = false;
      const t0 = performance.now();
      const watch = () => {
        if (kind.matches(":open")) seen = true;
        else if (seen) { if (document.activeElement === kind) back(); return; }
        else if (performance.now() - t0 > 1000) return; // it never opened
        setTimeout(watch, 50);
      };
      setTimeout(watch, 50);
    });
  }
  const pic = form.querySelector("#picture");
  if (pic) pic.addEventListener("change", () => {
    const files = [...pic.files];
    pic.value = "";
    if (files.length) addFiles(files, view.state.selection.from);
  });
  if (linker) {
    linkInput.addEventListener("keydown", (e) => {
      if (e.key === "Enter") { e.preventDefault(); applyLink(); }
      if (e.key === "Escape") { e.preventDefault(); closeLink(true); }
    });
    linker.querySelector("[data-do=apply]").addEventListener("click", applyLink);
    linker.querySelector("[data-do=unlink]").addEventListener("click", () => { linkInput.value = ""; applyLink(); });
    linker.querySelector("[data-do=cancel]").addEventListener("click", () => closeLink(true));
  }
}

// ---- The rich editor ----

function newState(text) {
  return EditorState.create({
    doc: parse(text),
    plugins: [
      rules, keys, keymap(baseKeymap), history(), dropCursor({ color: false, width: 2, class: "drop-cursor" }), gapCursor(), tableEditing(),
      new Plugin({ view: () => ({ update: () => showTools() }) }),
      new Plugin({ props: { decorations: (st) => { // an empty note says where to write
        const d = st.doc, p = d.firstChild;
        if (d.childCount !== 1 || p.type !== nodes.paragraph || p.content.size) return null;
        return DecorationSet.create(d, [Decoration.node(0, p.nodeSize, { class: "blank" })]);
      } } }),
    ],
  });
}

// pasteText reads text pasted without its formatting as Markdown, so a piece of a note pasted in shows as it
// should; pasted as plain text (⇧⌘V), it's lines of text.
function pasteText(text, $context, plain) {
  if (plain) return Slice.maxOpen(Fragment.from(text.split(/\r?\n/).map((l) => nodes.paragraph.create(null, l ? schema.text(l) : null))));
  return Slice.maxOpen(parse(text).content);
}

// place puts the caret in the i-th block that holds text, off letters in, and scrolls it to height y; the block is
// the one nearest i whose words start as snip, so a block the page and the editor count differently (raw HTML) doesn't
// send the caret elsewhere.
function place(i, off, y, snip) {
  const blocks = [], bare = (s) => s.replace(/\s+/g, "");
  view.state.doc.descendants((n, pos) => {
    if (!n.isTextblock) return true;
    blocks.push({ n, pos });
    return false;
  });
  let k = -1;
  blocks.forEach((b, j) => {
    if (snip && bare(b.n.textContent).slice(0, 24) === snip && (k < 0 || Math.abs(j - i) < Math.abs(k - i))) k = j;
  });
  if (k < 0 && i < blocks.length) k = i;
  if (k < 0) return view.focus();
  const { n, pos } = blocks[k];
  let p = pos + 1, left = off;
  for (let j = 0; j < n.childCount && left > 0; j++) {
    const c = n.child(j);
    if (c.isText) {
      const t = Math.min(left, c.text.length);
      p += t;
      left -= t;
      if (t < c.text.length) break;
    } else {
      if (c.type === nodes.hard_break || c.type === nodes.soft_break) left--; // a line break is a letter on the page
      p += c.nodeSize;
    }
  }
  view.dispatch(view.state.tr.setSelection(TextSelection.create(view.state.doc, p)));
  view.focus();
  const c = view.coordsAtPos(p);
  window.scrollBy(0, (c.top + c.bottom) / 2 - y);
}

if (form && area) {
  setBase(form.dataset.base);
  richText = area.value;
  view = new EditorView(null, {
    state: newState(richText),
    nodeViews: { list_item: (n, v, getPos) => new Item(n, v, getPos), html_block: (n) => new Html(n) },
    attributes: { class: "doc rich", "aria-label": "Text", spellcheck: "true", autocapitalize: "sentences" },
    clipboardTextParser: pasteText,
    clipboardTextSerializer: (slice) => {
      try { return fragmentText(slice.content); } catch { return slice.content.textBetween(0, slice.content.size, "\n\n"); }
    },
    handlePaste(v, e) {
      const files = e.clipboardData && [...e.clipboardData.files];
      if (files && files.length) { e.preventDefault(); addFiles(files, v.state.selection.from); return true; }
      const text = e.clipboardData && e.clipboardData.getData("text/plain").trim();
      if (text && !v.state.selection.empty && /^(https?:\/\/|mailto:)\S+$/i.test(text)) { // an address over words: a link
        const { from, to } = v.state.selection;
        v.dispatch(v.state.tr.removeMark(from, to, marks.link).addMark(from, to, marks.link.create({ href: text })));
        return true;
      }
      return false;
    },
    handleDrop(v, e) {
      const files = e.dataTransfer && [...e.dataTransfer.files];
      if (!files || !files.length) return false;
      e.preventDefault();
      const at = v.posAtCoords({ left: e.clientX, top: e.clientY });
      addFiles(files, at ? at.pos : v.state.selection.from);
      return true;
    },
    dispatchTransaction(tr) {
      view.updateState(view.state.apply(tr));
      if (tr.docChanged) {
        richChanged = true;
        soon();
        if (linkRange) linkRange = { from: tr.mapping.map(linkRange.from, -1), to: tr.mapping.map(linkRange.to) }; // typed in meanwhile
        for (const d of drops) d.pos = tr.mapping.map(d.pos);
      }
    },
  });
  form.insertBefore(view.dom, area);
  if (tools) { tools.hidden = false; wireTools(); }
  form.classList.add("live");
  showTools();
  let wanted = "rich";
  try { wanted = localStorage.getItem("cahier-editor") || "rich"; } catch { /* a private window */ }
  // A click on the note's words came here (note.js): the caret goes where it was, at the height it was clicked.
  const at = /^#at=(\d+),(\d+),(-?\d+),(.*)$/.exec(location.hash);
  if (at) window.history.replaceState(null, "", location.pathname + location.search); // history is ProseMirror's here
  const focus = !!at || area.hasAttribute("autofocus") || new URLSearchParams(location.search).has("new");
  if (wanted === "markdown") toMarkdown(focus);
  else if (at) place(+at[1], +at[2], +at[3], decodeURIComponent(at[4]));
  else if (focus) view.focus();

  // Done, Move and Rename, a color and Move to Trash wait for a file on its way in and for every save, the typing of a
  // moment ago and what's typed while one goes too: the note is left, moved, colored or trashed as it was typed. A save
  // that doesn't make it keeps the page, and its problem in sight; leaving with something not saved asks first.
  const settled = async () => {
    await new Promise((r) => setTimeout(r, 0));
    return quiet({ uploading, unsaved: () => dirty || !!saving, save, pause: () => new Promise((r) => setTimeout(r, 50)) });
  };
  const done = document.getElementById("done"), back = done ? done.dataset.back : "";
  const leave = async (to) => { if (await settled()) location.href = to; };
  form.addEventListener("submit", (e) => { e.preventDefault(); leave(back); });
  for (const a of document.querySelectorAll('a[href="' + CSS.escape(back) + '"]')) {
    a.addEventListener("click", (e) => {
      if (e.metaKey || e.ctrlKey || e.shiftKey || e.button) return; // a new tab or window: this page stays
      e.preventDefault();
      leave(a.href);
    });
  }
  for (const f of document.querySelectorAll("#trash, #colors form, #about form")) {
    let sending = false, sent = false;
    f.addEventListener("submit", async (e) => {
      if (sent) return;
      e.preventDefault();
      if (sending) return;
      sending = true;
      try {
        if (!await settled()) return;
        sent = true;
        f.requestSubmit(e.submitter);
      } finally {
        sending = sent = false;
      }
    });
  }
  addEventListener("beforeunload", (e) => {
    if (dirty || saving) { if (!stopped) save(); e.preventDefault(); }
  });
  addEventListener("visibilitychange", () => { if (document.visibilityState === "hidden") save(); });
}
