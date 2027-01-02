<!-- 1.4 - Copyright (C) 2026 Stouthart. MIT License. -->

# Release notes

Highlights per version, newest first.

## 1.4 - January 2027

- **Sharing into Cahier:** an address such as `/add?url=…&title=…&source=…&summary=…&image=…`, from a feed reader's share setting or a bookmark, opens a new page, **Add note**, with the article filled in: its title, its link and source, its picture (which stays on its site), and its summary as a quote. Choose a notebook (the Inbox, or the one in `&folder=…`), add to the text, and press **Save**. Opening the address saves nothing, so no other site can write a note, and what comes in shows as it reads, without making formatting or tags.
- **Addresses on cards and in search:** a bare web or mail address in a note now shows on its card and is found by search; both left it out. A sign written with a backslash, such as `\#word`, shows without it there and in Todo, as on the note's page.
- **Move to Trash** is on a note's page too, where the sidebar shows, and has a key there and in the editor: ⌃⌥X.
- **Apply**, no longer Save, is the button beside a note's title, notebook and due date in the editor: the text saves by itself.
- **Your own logo:** Settings has a **Logo** card beside the sidebar: upload a PNG, JPEG, WebP or SVG of up to 2 MB, and it shows at the sidebar's foot, above Settings. Each browser shows or hides it for itself.
- **The password file** is made readable by its owner alone at every start, if it was left more open.
- **Small fixes:** without the sidebar, as on a phone, Settings comes last in the Trash's header, after Empty. Messages about a notebook or a section call it that, not a folder.

## 1.3 - January 2027

- **Due:** a note can have a due date, set in its editor beside its notebook, and kept in its file as `due: 2027-01-15`. Due, right before Todo, lists those notes by date, under Overdue, Today, Next 7 days and Later; a tap on a note's box takes the date off, and the note stays. A note's card and its page say when it's due, in red once that day has passed.
- **Sort:** the lists go by date, the last edited first, or by title, A to Z, from a Sort button beside View, or on a phone in Settings; each browser keeps its own choice. In All the pinned notes stay first.
- **Undo and Redo** in the editor's bar, first, so they're in sight on a phone too.
- **Attach a file:** a paperclip beside Picture puts a PDF or other attachment up to 20 MB in the note, as a drop or a paste did already; on a phone there was no way to. Markdown files belong in a notebook as notes. Share sends a note's PDFs along with its pictures.
- **The on-screen keyboard** no longer pushes the header and the editor's bar out of view in Android browsers, and the line you type stays clear of them.
- **A note's title and notebook**, with the due date, are one row above the text in the editor instead of a card below it; on a phone the card stays below. Saving it with nothing changed no longer says *Renamed*.
- **Due dates for Claude:** Claude sees a note's due date, lists the notes that have one, the earliest first, and sets a date or takes it off.
- **Moving a note changes its links alone,** reference links (`[name]: address`), pictures and links in HTML, files with parentheses in their name and addresses with a query (`plan.png?v=2`) among them: the same address in code, in a comment, in an HTML example, escaped or in its front matter stays as it is. A note that links to itself (`Guide.md#overview`, or `Guide#overview` in HTML) still does once it's renamed. A move that can't be written leaves the note where it was, under its own name.
- **Another program in the notes folder** can make a file at the same moment as Cahier: a move, a Restore, a new note or an attachment never takes the place of that file, on a drive that can move a file in one step only if its new name is free (ext4 and APFS can; on another, Cahier looks just before it moves). Where a move can't go back because its old name is taken, both notes are kept, and Cahier says where yours is.
- **More links open:** a picture, file or note with a query (`plan.png?v=2`), for Claude too, and a link in HTML to a note by its file name (`<a href="Budget.md">`). The page, a move and Claude find what a link leads to in the same way.
- **A file with `%` or parentheses in its name** opens from the note, and still does once the note has moved. A Markdown file is refused as an attachment, which couldn't be opened.
- **Remove says what goes along:** a notebook's pictures and files go to the Trash with it. Where the Trash can't be read, Remove says so, and the saves go on.
- **Share closed without sharing** leaves a heading named *Shared* on the page.

Upgrading from 1.2: nothing to do.

## 1.2 - December 2026

- **Share:** Share on a note's card, left of its pin (on a phone with the swipe, as the pin), opens the system's share sheet to mail the note: its text as plain text, with its lists, checkboxes, quotes, tables and links, and the pictures kept in Cahier attached; a picture from another site goes by its address, and one that couldn't be attached is named in the text as not attached. It shows only where the browser can share files, and keeps only the last three notes it made ready. A tap before its note is ready dims Share until it is, and the page says when a second tap is needed (Safari) or what went wrong. The lists now load one small script for it.
- **Cards:** a title no longer grays once its note was opened, as Courant's read articles do; on a touch screen a pinned note's pin shows only with a swipe; in the List view, where the browser can't share files, the swipe brings in the pin alone, half as wide.
- **A note's page:** Share in its header, in one capsule with Pin, as in Courant; on a phone Share is left to the card's swipe. Its trail, and the editor's, is the note's title alone, without its folder. An empty note's page runs no script.
- **The editor:** Color and Markdown (M↓) in one capsule, as both change how the note looks, and no M↓ on a phone, where the rich editor is always the one; its bar and text, and a note's page, keep 16px inside the card, as every other card, not 24px; a note's color tints the text only, no longer a 1px ring around the bar; the text's room is the window less the bar and the Note card, so a new note shows the Note card too.
- **Tags first:** without the sidebar Tags is a tab of its own, before Lists, its menu the tags, a tap fewer than from the Lists menu, which keeps Pinned, Todo and the Trash; in the sidebar Tags leads the Lists card, and ⌃⌥J/K go through the tags before Pinned. All menus are at least 11rem wide and grow with their rows.
- **Fixes:** a menu too wide to sit under its tab (a long tag) stays on the screen; Share's text keeps a picture written as HTML; a numbered list that starts at another number than 1, 0 too, keeps it, on a note's page and in Share's text; on a phone a note's page no longer fetches its pictures for the header's Share, which isn't shown there; narrowing the window in the Markdown view keeps M↓, the way back.
- **Todo:** no View (cards or list) in its header, as its task cards have no list view; Search stays.
- **No click-to-edit:** a click on a note's words no longer opens the editor, which was too easy by accident and put the cursor off; Edit (the pencil, ⌃⌥E) opens it.
- **Style sheet:** what only Courant uses is gone from it (a feed's logo, Refresh, saved searches, its Settings' forms), and the cards draw their pin directly.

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
