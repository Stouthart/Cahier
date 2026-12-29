<!-- 1.0 - Copyright (C) 2026 Stouthart. All rights reserved. -->

# Release notes

Highlights per version, newest first.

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
