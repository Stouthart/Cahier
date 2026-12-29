// A note's Markdown and the editor's document: what the editor shows (its schema), how the text becomes that (parse,
// with markdown-it, read as the server reads a note: tables, strikethrough, task boxes, footnotes, bare links, HTML),
// and how it becomes text again (serialize). What has no button (HTML, footnotes, link definitions) comes through
// untouched: it's kept as it's written, and shown, not edited, in the rich view.

import { Schema, Fragment } from "prosemirror-model";
import { MarkdownParser, MarkdownSerializer, MarkdownSerializerState, defaultMarkdownSerializer } from "prosemirror-markdown";
import { tableNodes } from "prosemirror-tables";
import MarkdownIt from "markdown-it";

// ---- Addresses ----

let base = "";

// setBase sets where the note's relative addresses start (its folder, under /file/), as the page has it.
export function setBase(b) { base = b || ""; }

// address is where a link of the note leads, as the server writes it (markdown.go's address).
export function address(dest) {
  if (!dest || /^[a-z][a-z0-9+.-]*:/i.test(dest) || dest.startsWith("/") || dest.startsWith("#")) return dest;
  return base + dest;
}

// ---- The schema ----

const align = {
  default: null,
  getFromDOM: (dom) => dom.getAttribute("align") || dom.style.textAlign || null,
  setDOMAttr: (v, attrs) => { if (v) attrs.align = v; },
};

const tables = tableNodes({ tableGroup: "block", cellContent: "inline*", cellAttributes: { align } });

// The box of a pasted list item: a checkbox, or the note page's tick button.
function boxOf(li) {
  const b = li.querySelector(":scope > input[type=checkbox], :scope > p:first-child > input[type=checkbox], :scope > .tick, :scope > p:first-child > .tick");
  if (!b) return null;
  return b.localName === "input" ? b.checked || b.hasAttribute("checked") : b.classList.contains("on");
}

const tagMark = (tag) => ({ parseDOM: [{ tag }], toDOM: () => [tag, 0] });

export const schema = new Schema({
  nodes: {
    doc: { content: "block+" },
    paragraph: { content: "inline*", group: "block", parseDOM: [{ tag: "p" }], toDOM: () => ["p", 0] },
    blockquote: { content: "block+", group: "block", defining: true, parseDOM: [{ tag: "blockquote" }], toDOM: () => ["blockquote", 0] },
    horizontal_rule: { group: "block", parseDOM: [{ tag: "hr" }], toDOM: () => ["hr"] },
    heading: {
      attrs: { level: { default: 1 } }, content: "inline*", group: "block", defining: true,
      parseDOM: [1, 2, 3, 4, 5, 6].map((level) => ({ tag: "h" + level, attrs: { level } })),
      toDOM: (n) => ["h" + n.attrs.level, 0],
    },
    code_block: {
      attrs: { params: { default: "" } }, content: "text*", marks: "", group: "block", code: true, defining: true,
      parseDOM: [{
        tag: "pre", preserveWhitespace: "full",
        getAttrs: (d) => ({ params: (/(?:^|\s)language-(\S+)/.exec((d.querySelector("code") || d).className) || ["", ""])[1] }),
      }],
      toDOM: (n) => ["pre", ["code", n.attrs.params ? { class: "language-" + n.attrs.params } : {}, 0]],
    },
    bullet_list: {
      attrs: { tight: { default: true }, bullet: { default: "-" } }, content: "list_item+", group: "block",
      parseDOM: [{ tag: "ul" }],
      toDOM: (n) => ["ul", n.attrs.tight ? { class: "tight" } : {}, 0],
    },
    ordered_list: {
      attrs: { order: { default: 1 }, tight: { default: true }, delim: { default: "." } }, content: "list_item+", group: "block",
      parseDOM: [{ tag: "ol", getAttrs: (d) => ({ order: d.hasAttribute("start") ? +d.getAttribute("start") || 1 : 1 }) }],
      toDOM: (n) => ["ol", { ...(n.attrs.order === 1 ? {} : { start: n.attrs.order }), ...(n.attrs.tight ? { class: "tight" } : {}) }, 0],
    },
    list_item: {
      attrs: { checked: { default: null } }, content: "block+", defining: true,
      parseDOM: [{ tag: "li", getAttrs: (d) => ({ checked: boxOf(d) }) }],
      toDOM: (n) => ["li", n.attrs.checked == null ? {} : { class: "task" }, 0],
    },
    ...tables,
    // HTML of the note's own, a block of it: shown as the page shows it (editor.js), kept as written.
    html_block: {
      attrs: { html: {} }, group: "block", atom: true, selectable: true,
      parseDOM: [{ tag: "div.raw-html[data-html]", getAttrs: (d) => ({ html: d.dataset.html }) }],
      toDOM: (n) => ["div", { class: "raw-html", "data-html": n.attrs.html }],
    },
    // Markdown the rich view has no form for (a footnote, a link definition): shown as written, kept as written.
    raw_block: {
      attrs: { text: {} }, group: "block", atom: true, selectable: true,
      parseDOM: [{ tag: "div.raw[data-raw]", getAttrs: (d) => ({ text: d.dataset.raw }) }],
      toDOM: (n) => ["div", { class: "raw", "data-raw": n.attrs.text }, n.attrs.text],
    },
    text: { group: "inline" },
    image: {
      attrs: { src: {}, alt: { default: "" }, title: { default: null } }, inline: true, group: "inline", draggable: true,
      parseDOM: [{
        tag: "img[src]",
        getAttrs: (d) => ({ src: d.dataset.src || d.getAttribute("src"), alt: d.getAttribute("alt") || "", title: d.getAttribute("title") }),
      }],
      toDOM: (n) => ["img", { src: /^\s*(javascript|vbscript|file):/i.test(n.attrs.src) ? null : address(n.attrs.src), "data-src": n.attrs.src, alt: n.attrs.alt, title: n.attrs.title }],
    },
    hard_break: { inline: true, group: "inline", selectable: false, parseDOM: [{ tag: "br" }], toDOM: () => ["br"] },
    // A line break in the text that the page shows as a space; kept, so the file keeps its lines.
    soft_break: {
      inline: true, group: "inline", selectable: false,
      parseDOM: [{ tag: "span.soft" }],
      toDOM: () => ["span", { class: "soft" }, " "],
    },
    raw_inline: {
      attrs: { text: {} }, inline: true, group: "inline", atom: true,
      parseDOM: [{ tag: "span.raw[data-raw]", getAttrs: (d) => ({ text: d.dataset.raw }) }],
      toDOM: (n) => ["span", { class: "raw", "data-raw": n.attrs.text }, n.attrs.text],
    },
  },
  marks: {
    em: {
      parseDOM: [{ tag: "i" }, { tag: "em" }, { style: "font-style=italic" }, { style: "font-style=normal", clearMark: (m) => m.type.name === "em" }],
      toDOM: () => ["em", 0],
    },
    strong: {
      parseDOM: [
        { tag: "strong" },
        { tag: "b", getAttrs: (n) => n.style.fontWeight !== "normal" && null },
        { style: "font-weight=400", clearMark: (m) => m.type.name === "strong" },
        { style: "font-weight", getAttrs: (v) => /^(bold(er)?|[5-9]\d{2,})$/.test(v) && null },
      ],
      toDOM: () => ["strong", 0],
    },
    strike: { parseDOM: [{ tag: "s" }, { tag: "del" }, { tag: "strike" }, { style: "text-decoration=line-through" }], toDOM: () => ["del", 0] },
    link: {
      attrs: { href: {}, title: { default: null }, bare: { default: false } }, inclusive: false,
      parseDOM: [{ tag: "a[href]", getAttrs: (d) => ({ href: d.getAttribute("href"), title: d.getAttribute("title") }) }],
      toDOM: (m) => ["a", { href: unsafe(m.attrs.href) ? null : m.attrs.href, title: m.attrs.title }, 0],
    },
    highlight: tagMark("mark"),
    u: tagMark("u"),
    sub: tagMark("sub"),
    sup: tagMark("sup"),
    kbd: tagMark("kbd"),
    code: { parseDOM: [{ tag: "code" }], toDOM: () => ["code", 0] },
  },
});

// ---- Reading ----

// HTML tags the rich view shows as what they make (marks); any other HTML is kept as written.
const htmlMarks = { mark: "highlight", u: "u", sub: "sub", sup: "sup", kbd: "kbd" };

const md = MarkdownIt("commonmark", { html: true, linkify: true }).enable(["table", "strikethrough", "linkify"]);
md.linkify.set({ fuzzyLink: false });
// Every link is read as a link, as the server does (which then takes off what's unsafe); the editor's own page
// doesn't link what's unsafe either (unsafe).
md.validateLink = () => true;
const unsafe = (href) => /^\s*(javascript|vbscript|data|file):/i.test(href || "");

// A footnote's text ([^1]: …, with its indented lines): kept as written.
md.block.ruler.before("reference", "footnote", (state, start, end, silent) => {
  if (state.sCount[start] - state.blkIndent >= 4) return false;
  const first = state.src.slice(state.bMarks[start] + state.tShift[start], state.eMarks[start]);
  if (!/^\[\^[^\]\s]+\]:/.test(first)) return false;
  if (silent) return true;
  let next = start + 1;
  while (next < end) {
    if (state.isEmpty(next)) { // a blank line: the footnote goes on only if an indented line follows
      let k = next;
      while (k < end && state.isEmpty(k)) k++;
      if (k < end && state.sCount[k] - state.blkIndent >= 4) { next = k + 1; continue; }
      break;
    }
    if (state.sCount[next] - state.blkIndent >= 4) { next++; continue; }
    const line = state.src.slice(state.bMarks[next] + state.tShift[next], state.eMarks[next]);
    if (/^(\[\^[^\]\s]+\]:|#{1,6}(\s|$)|>|[-*+](\s|$)|\d{1,9}[.)](\s|$)|```|~~~|<|\|)/.test(line)) break;
    next++; // its paragraph's lazy line
  }
  const t = state.push("raw_block", "", 0);
  t.content = state.getLines(start, next, state.blkIndent, false).replace(/\n+$/, "");
  t.map = [start, next];
  state.line = next;
  return true;
});

// A link definition ([x]: address) still makes its links, and is kept as written.
const reference = md.block.ruler.__rules__.find((r) => r.name === "reference").fn;
md.block.ruler.at("reference", (state, start, end, silent) => {
  if (!reference(state, start, end, silent)) return false;
  if (!silent) {
    const t = state.push("raw_block", "", 0);
    t.content = state.getLines(start, state.line, state.blkIndent, false).replace(/\n+$/, "");
    t.map = [start, state.line];
  }
  return true;
});

// A footnote's mark in the text ([^1]): kept as written.
md.inline.ruler.before("link", "footnote_ref", (state, silent) => {
  if (state.src.charCodeAt(state.pos) !== 0x5b || state.src.charCodeAt(state.pos + 1) !== 0x5e) return false;
  const m = /^\[\^[^\]\s]+\](?!\(|:)/.exec(state.src.slice(state.pos));
  if (!m) return false;
  if (!silent) state.push("raw_inline", "", 0).content = m[0];
  state.pos += m[0].length;
  return true;
});

// ~one tilde~ strikes through as ~~two~~ do, as the server (and GitHub) read it; a pair of one or of two, not mixed.
const tilde1 = 0x1007e;
md.inline.ruler.before("strikethrough", "strikethrough1", (state, silent) => {
  if (silent || state.src.charCodeAt(state.pos) !== 0x7e) return false;
  const s = state.scanDelims(state.pos, true);
  if (s.length !== 1) return false;
  state.push("text", "", 0).content = "~";
  state.delimiters.push({ marker: tilde1, length: 0, token: state.tokens.length - 1, end: -1, open: s.can_open, close: s.can_close });
  state.pos++;
  return true;
});
function strike1(state, delimiters) {
  for (const d of delimiters) {
    if (d.marker !== tilde1 || d.end === -1) continue;
    const a = state.tokens[d.token], b = state.tokens[delimiters[d.end].token];
    Object.assign(a, { type: "s_open", tag: "s", nesting: 1, markup: "~", content: "" });
    Object.assign(b, { type: "s_close", tag: "s", nesting: -1, markup: "~", content: "" });
  }
}
md.inline.ruler2.after("strikethrough", "strikethrough1", (state) => {
  strike1(state, state.delimiters);
  for (const m of state.tokens_meta) if (m && m.delimiters) strike1(state, m.delimiters);
});

// Task boxes, as goldmark reads them: [ ], [x] or [X] at the start of a list item's first paragraph.
md.core.ruler.after("block", "tasks", (state) => {
  const t = state.tokens;
  for (let i = 2; i < t.length; i++) {
    if (t[i].type !== "inline" || t[i - 1].type !== "paragraph_open" || t[i - 2].type !== "list_item_open") continue;
    const m = /^\[([\sxX])\]\s*/.exec(t[i].content);
    if (!m) continue;
    t[i - 2].meta = { checked: m[1] === "x" || m[1] === "X" };
    t[i].content = t[i].content.slice(m[0].length);
  }
});

// <mark>…</mark> and its like, without attributes, become marks; the rest of the HTML in a line stays as written.
md.core.ruler.after("inline", "html_marks", (state) => {
  for (const block of state.tokens) {
    if (block.type !== "inline" || !block.children) continue;
    const kids = block.children, open = [];
    for (let i = 0; i < kids.length; i++) {
      const k = kids[i];
      if (k.type !== "html_inline") continue;
      const m = /^<(\/?)([a-z]+)>$/i.exec(k.content), tag = m && m[2].toLowerCase();
      if (!m || !htmlMarks[tag]) continue;
      if (!m[1]) { open.push({ tag, i }); continue; }
      const at = open.map((o) => o.tag).lastIndexOf(tag);
      if (at < 0) continue;
      const o = open[at];
      open.length = at;
      kids[o.i].type = "html_" + tag + "_open";
      k.type = "html_" + tag + "_close";
    }
  }
});

// A mark inside one of its own kind (**a **b** c**) is the outer one alone: the editor holds a mark once, and the
// page shows it the same.
md.core.ruler.after("html_marks", "flatten", (state) => {
  for (const block of state.tokens) {
    if (block.type !== "inline" || !block.children) continue;
    const open = {}, stack = [], keep = [];
    for (const k of block.children) {
      const m = /^(.*)_(open|close)$/.exec(k.type);
      if (!m || m[1] === "link") { keep.push(k); continue; }
      if (m[2] === "open") {
        const inner = (open[m[1]] || 0) > 0;
        open[m[1]] = (open[m[1]] || 0) + 1;
        stack.push(inner);
        if (!inner) keep.push(k);
      } else {
        open[m[1]]--;
        if (!stack.pop()) keep.push(k);
      }
    }
    block.children = keep;
  }
});

// listIsTight: whether a list's paragraphs are tight (no blank lines between its items).
function listIsTight(tokens, i) {
  while (++i < tokens.length) if (tokens[i].type !== "list_item_open") return tokens[i].hidden;
  return false;
}

const cellAlign = (tok) => (/text-align:\s*(left|right|center)/.exec(tok.attrGet("style") || "") || [])[1] || null;

const tokens = {
  blockquote: { block: "blockquote" },
  paragraph: { block: "paragraph" },
  list_item: { block: "list_item", getAttrs: (tok) => ({ checked: tok.meta ? tok.meta.checked : null }) },
  bullet_list: { block: "bullet_list", getAttrs: (tok, toks, i) => ({ tight: listIsTight(toks, i), bullet: tok.markup || "-" }) },
  ordered_list: {
    block: "ordered_list",
    getAttrs: (tok, toks, i) => ({ order: +tok.attrGet("start") || 1, tight: listIsTight(toks, i), delim: tok.markup === ")" ? ")" : "." }),
  },
  heading: { block: "heading", getAttrs: (tok) => ({ level: +tok.tag.slice(1) }) },
  code_block: { block: "code_block", noCloseToken: true },
  fence: { block: "code_block", getAttrs: (tok) => ({ params: tok.info || "" }), noCloseToken: true },
  hr: { node: "horizontal_rule" },
  table: { block: "table" },
  thead: { ignore: true },
  tbody: { ignore: true },
  tr: { block: "table_row" },
  th: { block: "table_header", getAttrs: (tok) => ({ align: cellAlign(tok) }) },
  td: { block: "table_cell", getAttrs: (tok) => ({ align: cellAlign(tok) }) },
  html_block: { node: "html_block", getAttrs: (tok) => ({ html: tok.content.replace(/\n+$/, "") }) },
  html_inline: { node: "raw_inline", getAttrs: (tok) => ({ text: tok.content }) },
  raw_block: { node: "raw_block", getAttrs: (tok) => ({ text: tok.content }) },
  raw_inline: { node: "raw_inline", getAttrs: (tok) => ({ text: tok.content }) },
  image: {
    node: "image",
    getAttrs: (tok) => ({ src: tok.attrGet("src"), title: tok.attrGet("title") || null, alt: (tok.children || []).map((c) => c.content).join("") }),
  },
  hardbreak: { node: "hard_break" },
  softbreak: { node: "soft_break" },
  em: { mark: "em" },
  strong: { mark: "strong" },
  s: { mark: "strike" },
  link: {
    mark: "link",
    getAttrs: (tok) => ({ href: tok.attrGet("href"), title: tok.attrGet("title") || null, bare: tok.markup === "linkify" }),
  },
  code_inline: { mark: "code", noCloseToken: true },
};
for (const [tag, mark] of Object.entries(htmlMarks)) tokens["html_" + tag] = { mark };

const parser = new MarkdownParser(schema, md, tokens);

// parse makes the editor's document of a note's text.
export function parse(text) { return parser.parse(text); }

// ---- Writing ----

// Text at the start of a line is escaped as such also after a line break within a paragraph, and the spaces it
// starts with go (the page doesn't show them; four would make it code).
const P = MarkdownSerializerState.prototype, esc0 = P.esc, text0 = P.text;
P.esc = function (str, startOfLine) {
  if (startOfLine) str = str.replace(/^[ \t]+/, "");
  str = esc0.call(this, str, startOfLine);
  if (startOfLine) str = str.replace(/^(\d+)\)(\s|$)/, "$1\\)$2").replace(/^([=|])/, "\\$1");
  return str;
};
P.text = function (text, escape = true) {
  const inline = this.inlineContext;
  if (inline && escape && inline.text && /\n$/.test(inline.text)) { inline.text += this.esc(text, true); return; }
  return text0.call(this, text, escape);
};

// renderItems writes a list's items as renderList does, with each item's own first-line mark and indent.
function renderItems(state, node, mark) {
  if (state.inTightList && !(state.closed && state.closed.type === node.type)) state.flushClose(1);
  const tight = node.attrs.tight, prev = state.inTightList;
  state.inTightList = tight;
  node.forEach((child, _, i) => {
    if (i && tight) state.flushClose(1);
    const m = mark(i);
    state.wrapBlock(" ".repeat(m.length), m, node, () => state.render(child, node, i));
  });
  state.inTightList = prev;
}

// bareLink: a link the note has as a bare address (no marks), still its own text.
function bareLink(mark, parent, index) {
  if (!mark.attrs.bare) return false;
  const node = parent.child(index), next = index + 1 < parent.childCount ? parent.child(index + 1) : null;
  if (!node.isText || (next && mark.isInSet(next.marks))) return false;
  const h = mark.attrs.href, t = node.text;
  return h === t || h === "http://" + t || h === "mailto:" + t;
}

const dm = defaultMarkdownSerializer.marks, dn = defaultMarkdownSerializer.nodes;
const htmlMark = (tag) => ({ open: "<" + tag + ">", close: "</" + tag + ">" });

let serializer;

// cellText is a table cell's text on one line, its pipes escaped.
function cellText(cell) {
  const doc = schema.node("doc", null, [schema.node("paragraph", null, cell.content)]);
  return serializer.serialize(doc).replace(/\s+$/, "").replace(/\\\n/g, "<br>").replace(/\n/g, " ").replace(/\|/g, "\\|");
}

const width = (s) => [...s].length;

serializer = new MarkdownSerializer({
  ...dn,
  horizontal_rule(state, node) { state.write("---"); state.closeBlock(node); },
  code_block(state, node) {
    const text = node.textContent, runs = text.match(/^ {0,3}(`{3,}|~{3,})/gm) || [];
    let fence = "```";
    for (const r of runs) { const f = r.trim(); if (f[0] === "`" && f.length >= fence.length) fence = "`".repeat(f.length + 1); }
    state.write(fence + (node.attrs.params || "") + "\n");
    state.text(text, false);
    state.ensureNewLine();
    state.write(fence);
    state.closeBlock(node);
  },
  // A list right after one of its kind, with the same mark, would become part of it: it gets the other mark.
  bullet_list(state, node) {
    let b = node.attrs.bullet || "-";
    if (state.closed && state.closed.type === node.type && state.lastMark === b) b = b === "-" ? "*" : "-";
    renderItems(state, node, () => b + " ");
    state.lastMark = b;
  },
  ordered_list(state, node) {
    const start = node.attrs.order == null ? 1 : node.attrs.order;
    let d = node.attrs.delim || ".";
    if (state.closed && state.closed.type === node.type && state.lastMark === d) d = d === "." ? ")" : ".";
    renderItems(state, node, (i) => String(start + i) + d + " ");
    state.lastMark = d;
  },
  list_item(state, node) {
    if (node.attrs.checked != null) state.write(node.attrs.checked ? "[x] " : "[ ] ");
    state.renderContent(node);
  },
  table(state, node) {
    const rows = [];
    node.forEach((row) => {
      const cells = [];
      row.forEach((cell) => { cells.push(cellText(cell)); for (let k = 1; k < cell.attrs.colspan; k++) cells.push(""); });
      rows.push(cells);
    });
    const n = Math.max(1, ...rows.map((r) => r.length)), aligns = [];
    node.firstChild.forEach((cell) => { aligns.push(cell.attrs.align); for (let k = 1; k < cell.attrs.colspan; k++) aligns.push(null); });
    const w = [];
    for (let i = 0; i < n; i++) w[i] = Math.max(3, ...rows.map((r) => width(r[i] || "")));
    const line = (cells) => "| " + w.map((x, i) => (cells[i] || "") + " ".repeat(x - width(cells[i] || ""))).join(" | ") + " |";
    const rule = "| " + w.map((x, i) => {
      const a = aligns[i];
      if (a === "center") return ":" + "-".repeat(x - 2) + ":";
      if (a === "left") return ":" + "-".repeat(x - 1);
      if (a === "right") return "-".repeat(x - 1) + ":";
      return "-".repeat(x);
    }).join(" | ") + " |";
    state.text([line(rows[0]), rule, ...rows.slice(1).map(line)].join("\n"), false);
    state.closeBlock(node);
  },
  html_block(state, node) { state.text(node.attrs.html, false); state.closeBlock(node); },
  raw_block(state, node) { state.text(node.attrs.text, false); state.closeBlock(node); },
  raw_inline(state, node) { state.text(node.attrs.text, false); },
  soft_break(state) {
    const inline = state.inlineContext;
    if (inline) inline.text = inline.text.replace(/[ \t]+$/, ""); // two spaces before it would make it a break
    state.text("\n", false);
  },
  // The tables' own nodes are written by table.
  table_row() {}, table_cell() {}, table_header() {},
}, {
  em: { open: "*", close: "*", mixable: true, expelEnclosingWhitespace: true },
  strong: { open: "**", close: "**", mixable: true, expelEnclosingWhitespace: true },
  strike: { open: "~~", close: "~~", mixable: true, expelEnclosingWhitespace: true },
  link: {
    open(state, mark, parent, index) {
      if (bareLink(mark, parent, index)) { state.bare = true; state.inAutolink = true; return ""; }
      state.bare = false;
      return dm.link.open(state, mark, parent, index);
    },
    close(state, mark, parent, index) {
      if (state.bare) { state.bare = false; state.inAutolink = undefined; return ""; }
      return dm.link.close(state, mark, parent, index);
    },
    mixable: true,
  },
  highlight: htmlMark("mark"),
  u: htmlMark("u"),
  sub: htmlMark("sub"),
  sup: htmlMark("sup"),
  kbd: htmlMark("kbd"),
  code: dm.code,
}, {
  tightLists: true,
  // <, & of an entity: text, not HTML.
  escapeExtraCharacters: /<(?=[A-Za-z\/!?])|&(?=#?\w+;)/g,
});

// serialize writes the editor's document as a note's text.
export function serialize(doc) {
  const s = serializer.serialize(doc).replace(/\s+$/, "");
  return s ? s + "\n" : "";
}

// fragmentText is a piece of the document as Markdown, for the clipboard.
export function fragmentText(content) {
  let c = content;
  if (c.firstChild && c.firstChild.isInline) c = Fragment.from(schema.node("paragraph", null, c));
  return serialize(schema.node("doc", null, c)).replace(/\n$/, "");
}
