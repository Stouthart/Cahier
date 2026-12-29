// Cahier's Markdown view: the note's text itself, in a CodeMirror editor, for what the rich editor (editor.js) has no
// button for. It shows the text as the file has it, every mark (#, **, - [ ], a link's address) in sight. editor.js
// loads it when it's first asked for, and mounts it (window.cahierMarkdown.mount); saving and uploading stay editor.js's.

import { EditorState, EditorSelection } from "@codemirror/state";
import { EditorView, Decoration, ViewPlugin, keymap, drawSelection, placeholder } from "@codemirror/view";
import { defaultKeymap, history, historyKeymap, indentMore, indentLess } from "@codemirror/commands";
import { Language, defineLanguageFacet, syntaxTree, ensureSyntaxTree } from "@codemirror/language";
import { searchKeymap } from "@codemirror/search";
import { parser as mdParser, GFM } from "@lezer/markdown";

export const markdown = new Language(defineLanguageFacet({}), mdParser.configure([GFM]), [], "markdown");

// ---- How the text looks ----

// The text as it is in the file: every mark shows, in gray; what a mark makes is only hinted at (bold, italics, a
// link's words in the accent color, a done task gray), at the text's own size and font.
const mark = (cls) => Decoration.mark({ class: cls });
const line = (cls) => Decoration.line({ class: cls });

// decorate colors the whole text: a note the editor takes is small enough (the server leaves big ones out), and it
// mustn't wait for the view to be on the page, where it measures what's in sight.
export function decorate(st) {
  const doc = st.doc;
  const out = [];
  // a mark spans something (CodeMirror refuses an empty one: ![](picture) has no words), a line's is at its start
  const add = (from, to, d) => { if (from < to) out.push(d.range(from, to)); };
  const atLine = (pos, cls) => out.push(line(cls).range(pos));
  const lines = (from, to, cls) => {
    for (let n = doc.lineAt(from).number, last = doc.lineAt(to).number; n <= last; n++) atLine(doc.line(n).from, cls);
  };
  syntaxTree(st).iterate({
    enter(node) {
      const name = node.name, f = node.from, t = node.to;
      if (/^ATXHeading\d$/.test(name) || /^SetextHeading\d$/.test(name)) { atLine(f, "cm-md-h"); return; }
      switch (name) {
        case "HeaderMark": case "EmphasisMark": case "StrikethroughMark": case "QuoteMark": case "ListMark":
        case "LinkMark": case "HorizontalRule":
          add(f, t, mark("cm-md-mark")); return;
        case "CodeMark": {
          const p = node.node.parent;
          if (p && p.name === "InlineCode") add(f, t, mark("cm-md-mark"));
          return;
        }
        case "TaskMarker":
          add(f, t, mark("cm-md-mark"));
          if (/x/i.test(doc.sliceString(f, t))) atLine(doc.lineAt(f).from, "cm-md-done");
          return;
        case "StrongEmphasis": add(f, t, mark("cm-md-strong")); return;
        case "Emphasis": add(f, t, mark("cm-md-em")); return;
        case "Strikethrough": add(f, t, mark("cm-md-strike")); return;
        case "InlineCode": add(f, t, mark("cm-md-code")); return;
        case "FencedCode": case "CodeBlock": lines(f, t, "cm-md-codeblock"); return false;
        case "Blockquote": lines(f, t, "cm-md-quote"); return;
        case "HTMLBlock": case "HTMLTag": case "Comment": add(f, t, mark("cm-md-html")); return;
        case "Link": case "Image": {
          const marks = node.node.getChildren("LinkMark");
          if (marks.length >= 2) add(marks[0].to, marks[1].from, mark("cm-md-link")); // the words
          return;
        }
        case "URL": {
          const p = node.node.parent;
          add(f, t, mark(p && (p.name === "Link" || p.name === "Image") ? "cm-md-mark" : "cm-md-link")); // an address alone is a link
          return;
        }
      }
    },
  });
  return Decoration.set(out, true);
}

const looks = ViewPlugin.fromClass(class {
  constructor(view) { this.decorations = decorate(view.state); }
  update(u) {
    if (u.docChanged || syntaxTree(u.startState) !== syntaxTree(u.state)) this.decorations = decorate(u.state);
  }
}, { decorations: (v) => v.decorations });

// ---- Typing ----

// Enter in a list item goes on with the list: the same bullet, the next number, a new box; on an empty item it ends
// the list instead.
function continueList(view) {
  const st = view.state;
  if (st.selection.ranges.length !== 1 || !st.selection.main.empty) return false;
  const pos = st.selection.main.head, ln = st.doc.lineAt(pos);
  const m = /^(\s*(?:>\s*)*)([-*+]|(\d+)([.)]))(\s+)(\[[ xX]\]\s+)?/.exec(ln.text);
  if (!m || pos < ln.from + m[0].length) return false;
  if (ln.text.slice(m[0].length).trim() === "" && pos === ln.to) { // an empty item: the list ends
    view.dispatch({ changes: { from: ln.from, to: ln.to, insert: m[1] }, selection: { anchor: ln.from + m[1].length } });
    return true;
  }
  const bullet = m[3] ? String(Number(m[3]) + 1) + m[4] : m[2];
  const insert = "\n" + m[1] + bullet + m[5] + (m[6] ? "[ ] " : "");
  view.dispatch(st.replaceSelection(insert), { scrollIntoView: true, userEvent: "input" });
  return true;
}

// wrap puts marks around the selection (bold, italics), or takes them off when they're there.
function wrap(marks) {
  return (view) => {
    view.dispatch(view.state.changeByRange((r) => {
      const st = view.state, n = marks.length;
      const before = st.sliceDoc(r.from - n, r.from), after = st.sliceDoc(r.to, r.to + n);
      if (before === marks && after === marks) {
        return { changes: [{ from: r.from - n, to: r.from }, { from: r.to, to: r.to + n }], range: EditorSelection.range(r.from - n, r.to - n) };
      }
      return { changes: [{ from: r.from, insert: marks }, { from: r.to, insert: marks }], range: EditorSelection.range(r.from + n, r.to + n) };
    }));
    return true;
  };
}

// ---- Files ----

// upload puts files dropped or pasted in into the note's attachments folder (hooks.attach), and links to them where
// they were dropped: the place moves with what's typed while they go up (drops, kept by the update listener in mount),
// and the cursor moves past the link only if it was there.
const drops = new Set();

async function upload(view, attach, files, at) {
  const spot = { at };
  drops.add(spot);
  try {
    for (const file of files) {
      const j = await attach(file);
      if (!j) return;
      const text = (j.image ? "!" : "") + "[" + (j.image ? "" : j.name) + "](" + j.link + ")";
      const pos = Math.min(spot.at, view.state.doc.length), ln = view.state.doc.lineAt(pos);
      const insert = (j.image && pos > ln.from ? "\n" : "") + text + (j.image ? "\n" : "");
      const here = view.state.selection.main.empty && view.state.selection.main.head === pos;
      view.dispatch(here ? { changes: { from: pos, insert }, selection: { anchor: pos + insert.length } } : { changes: { from: pos, insert } });
      spot.at = pos + insert.length;
    }
  } finally {
    drops.delete(spot);
  }
}

// ---- The editor ----

// mount puts the Markdown view of text in form, after the element after; hooks are editor.js's: nonce, changed() on
// every change, save(), attach(file).
function mount(form, after, text, hooks) {
  const theme = EditorView.theme({ "&": { backgroundColor: "transparent" } });
  const state = EditorState.create({
    doc: text,
    extensions: [
      EditorView.cspNonce.of(hooks.nonce || ""),
      history(),
      drawSelection(),
      EditorView.lineWrapping,
      EditorView.updateListener.of((u) => {
        if (u.docChanged) for (const d of drops) d.at = u.changes.mapPos(d.at);
      }),
      markdown,
      looks,
      theme,
      placeholder("Write here…"),
      EditorView.contentAttributes.of({ "aria-label": "Text", spellcheck: "true", autocapitalize: "sentences" }),
      keymap.of([
        { key: "Enter", run: continueList },
        { key: "Mod-b", run: wrap("**") },
        { key: "Mod-i", run: wrap("*") },
        { key: "Mod-s", run: () => { hooks.save(); return true; }, preventDefault: true },
        { key: "Tab", run: (v) => { const ln = v.state.doc.lineAt(v.state.selection.main.head); return /^\s*([-*+]|\d+[.)])\s/.test(ln.text) && indentMore(v); } },
        { key: "Shift-Tab", run: indentLess },
        ...defaultKeymap, ...historyKeymap, ...searchKeymap,
      ]),
      EditorView.updateListener.of((u) => { if (u.docChanged) hooks.changed(); }),
      EditorView.domEventHandlers({
        drop(e, v) {
          const files = e.dataTransfer && [...e.dataTransfer.files];
          if (!files || !files.length) return false;
          e.preventDefault();
          const at = v.posAtCoords({ x: e.clientX, y: e.clientY }) ?? v.state.selection.main.head;
          upload(v, hooks.attach, files, at);
          return true;
        },
        paste(e, v) {
          const files = e.clipboardData && [...e.clipboardData.files];
          if (!files || !files.length) return false;
          e.preventDefault();
          upload(v, hooks.attach, files, v.state.selection.main.head);
          return true;
        },
      }),
    ],
  });
  ensureSyntaxTree(state, state.doc.length, 200); // the text read before it's first colored
  const view = new EditorView({ state });
  form.insertBefore(view.dom, after.nextSibling);
  return {
    text: () => view.state.doc.toString(),
    focus: () => view.focus(),
    destroy: () => view.destroy(),
    uploading: () => drops.size > 0,
  };
}

window.cahierMarkdown = { mount };
