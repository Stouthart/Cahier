/* Share on a note's card (left of the pin; on a touch screen it comes with the swipe, above the pin on a card, left of
   it in the list) and in a note's header: the system's share sheet, with Mail among its choices. The note goes as plain text,
   with the pictures and PDFs kept in Cahier attached, each under its own name; a picture from another site goes by
   its address. Where the browser can't share files, Share stays hidden: a mail without its pictures is not offered.

   Safari opens the sheet only straight from the tap, with no wait in between, so a card has its note ready before:
   once the pointer rests on it a moment, once it's swiped, or once its Share has the keyboard's focus; a note's page
   at once. The note is its own page, read as a page (its words as shown, with their checkboxes), and its pictures:
   on a note's page, the page itself. Only the last three notes made ready are kept: one looked at again after that
   is read again, its pictures mostly from the browser's cache. A picture that couldn't be attached (it didn't load,
   or the browser can't share its kind) is named in the text as not attached, so the sheet shows it's missing, and
   the note is read again on the next look.
   A tap that comes before the note is ready dims Share until it is (aria-busy). Where the browser then still opens
   the sheet, it opens; where it no longer may (Safari, the tap's moment gone), the page says Share is ready: the next
   tap opens it. What went wrong is said too, as the pages say it (.note, going by itself): a note that couldn't be
   read, or a sheet the browser refused. */
"use strict";
(() => {
  if (!navigator.share || !navigator.canShare) return;
  try {
    if (!navigator.canShare({ files: [new File(["x"], "x.png", { type: "image/png" })] })) return;
  } catch {
    return;
  }

  // The note as plain text: a paragraph a block, lists with their bullets, numbers and checkboxes, a quote's lines
  // after "> ", a table's cells between " | ", a link's address after its words, a picture as picture() names it.
  // A linked PDF that couldn't be attached says so (missing).
  const plain = (doc, picture, missing) => {
    const out = [];
    const inline = (el) => [...el.childNodes].map(piece).join("");
    const piece = (n) => {
      if (n.nodeType === Node.TEXT_NODE) return n.data.replace(/\s+/g, " ");
      if (n.nodeType !== Node.ELEMENT_NODE) return "";
      switch (n.tagName) {
        case "BR":
          return "\n";
        case "IMG":
          return `[${picture(n)}]`;
        case "BUTTON":
          return n.classList.contains("tick") ? (n.classList.contains("on") ? "☑ " : "☐ ") : "";
        case "SUP":
          return `[${n.textContent.trim()}]`;
        case "A": {
          if (n.classList.contains("footnote-backref")) return "";
          const words = inline(n);
          const href = n.getAttribute("href") || "";
          const shown = href.replace(/^mailto:/i, "");
          if (/^(https?|mailto):/i.test(href) && words.trim() !== shown) return `${words} (${shown})`;
          return missing(n) ? `${words} (not attached)` : words;
        }
        default:
          return inline(n);
      }
    };
    const lines = (list, indent) => {
      const all = [];
      let i = list.tagName === "OL" ? list.start : 1; // start="0" counts from 0
      for (const li of list.children) {
        if (li.tagName !== "LI") continue;
        let words = "";
        const under = [];
        for (const c of li.childNodes) {
          if (c.nodeType === Node.ELEMENT_NODE && (c.tagName === "UL" || c.tagName === "OL")) under.push(...lines(c, indent + "   "));
          else if (c.nodeType === Node.ELEMENT_NODE && c.tagName === "P") words += (words.trim() ? " " : "") + inline(c);
          else words += piece(c);
        }
        words = words.trim();
        const mark = /^[☐☑] /.test(words) ? "" : list.tagName === "OL" ? `${i}. ` : "• ";
        i++;
        all.push(indent + mark + words, ...under);
      }
      return all;
    };
    const put = (prefix, s) => {
      if (s.trim()) out.push(s.split("\n").map((l) => prefix + l).join("\n"));
    };
    const blocks = (el, prefix) => {
      for (const n of el.childNodes) {
        if (n.nodeType === Node.TEXT_NODE) put(prefix, n.data.trim());
        if (n.nodeType !== Node.ELEMENT_NODE) continue;
        const t = n.tagName;
        if (t === "UL" || t === "OL") put(prefix, lines(n, "").join("\n"));
        else if (t === "BLOCKQUOTE") blocks(n, prefix + "> ");
        else if (t === "PRE") put(prefix, n.textContent.replace(/\n$/, ""));
        else if (t === "TABLE") put(prefix, [...n.rows].map((r) => [...r.cells].map((c) => inline(c).trim()).join(" | ")).join("\n"));
        else if (t === "HR") put(prefix, "———");
        else if (t === "DIV" || t === "DETAILS" || t === "SECTION") blocks(n, prefix);
        else put(prefix, piece(n).trim()); // a picture on its own (HTML) too, not only what it holds
      }
    };
    blocks(doc, "");
    return out.join("\n\n") + "\n";
  };

  // A note's page, and its pictures and PDFs as files: what the sheet gets.
  const load = async (addr) => {
    let page = document;
    let base = location.href;
    if (new URL(addr, location.href).pathname !== location.pathname) {
      const r = await fetch(addr, { credentials: "same-origin" });
      if (!r.ok) throw new Error(`${addr}: ${r.status}`);
      page = new DOMParser().parseFromString(await r.text(), "text/html");
      base = r.url;
    }
    const doc = page.querySelector("article.doc");
    if (!doc) throw new Error(`${addr}: no note`);
    const at = (el) => {
      const u = new URL(el.getAttribute(el.tagName === "A" ? "href" : "src") || "", base);
      u.hash = ""; // #page=2: the same file
      return u;
    };
    const own = (img) => at(img).origin === location.origin;
    const pdf = (a) => {
      try {
        return own(a) && /^\/file\/.*\.pdf$/i.test(at(a).pathname);
      } catch {
        return false; // no address at all
      }
    };
    const fileName = (el) => decodeURIComponent(at(el).pathname.split("/").pop() || "picture");
    const title = (page.querySelector("h1 .title") || {}).textContent || "";
    const attached = new Map(); // a picture's or PDF's address: its file, or null where it couldn't be attached
    for (const img of doc.querySelectorAll("img")) if (own(img)) attached.set(at(img).href, img);
    for (const a of doc.querySelectorAll("a[href]")) if (pdf(a)) attached.set(at(a).href, a);
    await Promise.all(
      [...attached].map(([href, img]) =>
        fetch(href, { credentials: "same-origin" })
          .then((p) => (p.ok ? p.blob() : null))
          .then((b) => b && new File([b], fileName(img), { type: b.type }))
          .catch(() => null)
          .then((f) => attached.set(href, f && navigator.canShare({ files: [f] }) ? f : null)),
      ),
    );
    const picture = (img) =>
      !own(img) ? `${img.alt || "picture"}: ${img.getAttribute("src")}`
      : attached.get(at(img).href) ? fileName(img)
      : `${fileName(img)}: not attached`;
    const text = plain(doc, picture, (a) => pdf(a) && !attached.get(at(a).href));
    const files = [...attached.values()].filter(Boolean);
    const whole = files.length === attached.size;
    return { whole, data: files.length ? { title, text, files } : { title, text } };
  };

  const keep = 3; // notes kept ready, the last ones made so
  const loading = new Map(); // a note's address: its load, once
  const ready = new Map(); // a note's address: what the sheet gets, once loaded; the oldest first
  const prepare = (addr) => {
    if (!loading.has(addr)) {
      loading.set(
        addr,
        load(addr).then(
          ({ whole, data }) => {
            ready.delete(addr); // to the end: the newest
            ready.set(addr, data);
            if (!whole) loading.delete(addr); // a file is missing: read again on the next look, this one kept till then
            for (const old of ready.keys()) {
              if (ready.size <= keep) break;
              ready.delete(old);
              loading.delete(old);
            }
            return data;
          },
          (e) => {
            loading.delete(addr); // tried again on the next look
            throw e;
          },
        ),
      );
    }
    return loading.get(addr);
  };
  // Back to this page from a note, it may have changed since.
  addEventListener("pageshow", (e) => {
    if (e.persisted) loading.clear(), ready.clear();
  });

  let notice;
  const said = () => { notice?.remove(); notice = null; };

  // A line at the top, as the pages' own (layout.html's "notes"): a list's row above its cards, a note's in its main.
  const say = (words, wrong) => {
    said();
    const main = document.getElementById("main");
    if (!main) return;
    const p = document.createElement("p");
    p.className = wrong ? "note err" : "note";
    p.setAttribute("role", wrong ? "alert" : "status");
    p.textContent = words;
    let at = p;
    if (!main.classList.contains("cards")) {
      at = document.createElement("div");
      at.className = "cards notes-row";
      at.append(p);
      main.before(at);
    } else main.prepend(p);
    notice = at;
  };

  // One sheet at a time: a tap while one is open, or on its way, is let go (the browser would refuse a second); and
  // a note made ready after its tap opens, or says it couldn't be read, only if that tap is still the last one.
  let sharing = false;
  let last = null; // the button last tapped
  const open = (data, waited) => {
    if (sharing) return;
    sharing = true;
    return navigator
      .share(data)
      .then(said, (e) => {
        if (e.name === "AbortError") return said(); // the sheet closed without sharing
        console.warn("Share:", e);
        if (waited && e.name === "NotAllowedError") say("Share is ready now: tap it again.");
        else say(data.files ? "The browser wouldn't share this note with its files." : "The browser wouldn't share this note.", true);
      })
      .finally(() => (sharing = false));
  };

  const wire = (b, addr, soon) => {
    b.hidden = false;
    b.addEventListener("focus", soon);
    b.addEventListener("click", () => {
      if (sharing || b.hasAttribute("aria-busy")) return; // a sheet open, or this one on its way
      last = b;
      if (ready.has(addr)) return open(ready.get(addr)); // straight from the tap
      b.setAttribute("aria-busy", "true");
      prepare(addr)
        .then(
          (d) => last === b && open(d, true), // where the browser lets the tap wait
          (e) => (console.warn("Share:", e), last === b && say("This note couldn't be read to share it.", true)),
        )
        .finally(() => b.removeAttribute("aria-busy"));
    });
  };

  // A note's page: its own note, ready at once where the header shows Share (not on a phone, .wide: there a card's
  // swipe has it), else on its first tap.
  for (const b of document.querySelectorAll(".bar button.share[data-note]")) {
    const addr = b.dataset.note;
    const soon = () => prepare(addr).catch((e) => console.warn("Share:", e));
    wire(b, addr, soon);
    if (b.getClientRects().length) soon();
  }

  for (const card of document.querySelectorAll(".card")) {
    const buttons = card.querySelectorAll("button.share[data-note]");
    if (!buttons.length) continue;
    const addr = buttons[0].dataset.note;
    const soon = () => prepare(addr).catch((e) => console.warn("Share:", e));
    let rest;
    card.addEventListener("pointerenter", (e) => {
      if (e.pointerType === "mouse") rest = setTimeout(soon, 300);
    });
    card.addEventListener("pointerleave", () => clearTimeout(rest));
    card.addEventListener("scroll", soon, { passive: true }); // the swipe
    for (const b of buttons) wire(b, addr, soon);
  }
})();
