<!-- 1.1 - Copyright (C) 2026 Stouthart. MIT License. -->

# Release notes

Highlights per version, newest first.

## 1.1 - December 2026

- **Claude:** Claude Desktop finds, reads and writes notes through the Cahier extension (MCP): it lists notebooks, tags, notes and every open task, searches, reads a note with its tasks and pictures, makes and rewrites notes, changes a passage in one or adds to it, ticks tasks, tags, pins, colors and moves notes, and moves them to the Trash or back. It can't empty the Trash or delete a note for good. Replacing a note's text or ticking a checkbox checks that the Markdown body hasn't changed since it was read, and a note is named exactly as Cahier lists it, so an old name after a rename is refused.
- **Undo for Claude's changes:** before Claude replaces a passage or the whole body, the text as it was goes to the Trash as *Title (before Claude)*, to restore for 30 days. While the note stays as Claude left it and that copy is still in the Trash, Claude's next changes add no more.
- **The access key:** made in Settings › Claude, shown once and kept as a hash; a new key replaces the old one, and Remove the key shuts Claude out. `/mcp` answers to the key alone, never to a browser.
- **The extension:** `tools/mcpb/build.sh` builds `Cahier.mcpb` around Cahier's own binary (`cahier mcp`), for Apple silicon and Intel; it reaches Cahier at its address, at home or over the VPN, over HTTPS only and without following a redirect.
- **Empty the Trash:** Empty in the Trash's top bar deletes everything in it for good, notes and removed notebooks and sections, after asking what it holds; if the Trash changed since, it deletes nothing and asks again.
- **Sign out everywhere** in Settings is red, as it ends every sign-in.
- **Welcome note:** a new Cahier's notes folder starts with *Welcome to Cahier* in the Inbox.
- **Container image:** `ghcr.io/stouthart/cahier` for `linux/amd64`, `linux/arm64` and `linux/arm/v7`, built on every version tag; the workflow's test starts the image, sets it up with the code from its log, signs out and in again, and checks the welcome note and a new note on the volume, for its user alone.
- **MIT License:** Cahier's source is now under the MIT License; `/static/licenses.txt` holds the licenses of everything it contains.

## 1.0 - December 2026

The first version.

- **Notes as Markdown files:** a note is one `.md` file, a notebook a folder, a section a folder in it, and the Inbox for the rest; pinned, color and tags in the note's own front matter, `#tags` in its text. No database: an index in memory, kept current by a look at the folder every 3 seconds, so a note changed in another editor shows within seconds.
- **Lists:** All, the pinned notes first; a notebook or section; Pinned; a tag's notes; as cards with a picture and the start of the text, or as a list, 60 to a page.
- **Search:** every word in the title or the text, `#tag` for a tag, in one notebook or all.
- **A note's page:** fully rendered, with GitHub's tables, strikethrough, task lists, bare links and footnotes, and cleaned HTML; checkboxes tick with a tap, in the file; a click on the words opens the editor at that spot.
- **The rich editor:** the note edited as it shows, with a bar for the style, marks, links, lists and checklists, quotes, tables and pictures; Markdown typed turns into what it makes, with a word processor's keys. It saves by itself, never over a change made elsewhere, and Done waits for the last save and any upload.
- **The Markdown view:** M↓ shows the note's text itself, every mark in sight.
- **Pictures and files:** dropped or pasted in, kept in the `attachments` folder beside the note.
- **Colors:** eight, for a note's card, page and editor.
- **Todo:** every open checkbox from every note, ticked with a tap.
- **Trash:** 30 days to restore a note, then it's deleted for good.
- **Notebooks:** add, rename and remove notebooks and sections, from Settings.
- **Sidebar and tabs:** Notebooks and Lists in a sidebar on a wide screen; on a phone, the notebooks as tabs along the top, with the lists in a menu.
- **Signing in:** one password, set on a setup page with a code from the log; wrong tries slowed down, while an address that signed in lately still gets in; sessions kept as hashes; `cahier passwd` for a forgotten one.
- **Self-hosted:** one binary of about 12 MB and a folder of notes, built for a small always-on box such as a home router, over HTTPS, with no cloud service, and scripts only on a note's page and in the editor.
