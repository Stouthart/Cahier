/* A click on a note's words opens its editor with the caret where it was clicked, at the same height on the screen.
   A checkbox, a link, a picture or a button stays itself, and so does a selection or a click with a key held; a click
   beside the words (a margin, the space after a line) does nothing. The editor's page reads #at= (editor.js). */
"use strict";
(() => {
  const doc = document.querySelector("article.doc");
  const edit = document.querySelector("a[data-edit]");
  if (!doc || !edit) return;
  // The blocks that hold text as the editor has them: a list item's own words unless they're in a paragraph of their own.
  const BLOCKS = "p, h1, h2, h3, h4, h5, h6, pre, li, td, th";
  const isBlock = (el) => el.tagName !== "LI" || !el.querySelector(":scope > p");
  const bare = (s) => s.replace(/\s+/g, "");

  const caretAt = (x, y) => {
    if (document.caretPositionFromPoint) {
      const p = document.caretPositionFromPoint(x, y);
      return p && { node: p.offsetNode, offset: p.offset };
    }
    const r = document.caretRangeFromPoint && document.caretRangeFromPoint(x, y);
    return r && { node: r.startContainer, offset: r.startOffset };
  };
  // Whether the point is on a letter of node near offset, not only nearest to one.
  const onText = (node, offset, x, y) => {
    const r = document.createRange();
    for (const [a, b] of [[offset, offset + 1], [offset - 1, offset]]) {
      if (a < 0 || b > node.length) continue;
      r.setStart(node, a);
      r.setEnd(node, b);
      for (const q of r.getClientRects()) {
        if (x >= q.left - 2 && x <= q.right + 2 && y >= q.top && y <= q.bottom) return true;
      }
    }
    return false;
  };
  // A block's own words: a list item's without those of the lists in it.
  const ownText = (block) => {
    if (block.tagName !== "LI") return block.textContent;
    let s = "";
    const w = document.createTreeWalker(block, NodeFilter.SHOW_TEXT);
    for (let t = w.nextNode(); t; t = w.nextNode()) if (t.parentElement.closest("li") === block) s += t.data;
    return s;
  };

  doc.addEventListener("click", (e) => {
    if (e.defaultPrevented || e.button || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
    if (e.target.closest("a, button, img, video, audio, input, label, select, textarea, summary, iframe")) return;
    const sel = getSelection();
    if (sel && !sel.isCollapsed) return; // words being selected, to copy
    const at = caretAt(e.clientX, e.clientY);
    if (!at || !at.node || at.node.nodeType !== Node.TEXT_NODE || !doc.contains(at.node)) return;
    if (!onText(at.node, at.offset, e.clientX, e.clientY)) return;
    const block = at.node.parentElement.closest(BLOCKS);
    if (!block || !doc.contains(block)) return;
    const blocks = [...doc.querySelectorAll(BLOCKS)].filter(isBlock);
    const r = document.createRange();
    r.setStart(block, 0);
    r.setEnd(at.node, at.offset);
    const before = r.toString().replace(/^\s+/, ""); // a checkbox's space, a list's line break
    const snip = bare(ownText(block)).slice(0, 24);
    location.href = edit.href + "#at=" + [blocks.indexOf(block), before.length, Math.round(e.clientY), encodeURIComponent(snip)].join(",");
  });
})();
