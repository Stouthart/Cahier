<!-- 1.4 - Copyright (C) 2026 Stouthart. MIT License. -->

# Cahier, a notebook of Markdown files

Notes, to-do lists and scraps in one binary: Cahier keeps every note as a plain **Markdown file** in a folder, shows them fully rendered, edits them in a rich editor, and serves them as a web app you can install on a phone, tablet or Mac. It's built to run on a small always-on box such as a home router, for one person, on the home network and over a VPN. One password to sign in with and no account, no database and no cloud service: the folder is all there is, so any other editor that opens it sees the same notes, and Cahier sees what that editor changed within seconds. Claude Desktop works with the notes too, through Cahier's own extension.

<p align="center"><img src="docs/screenshot-mac.png" width="800" alt="Cahier installed in the Dock on a Mac, in light mode, at Welcome to Cahier: the sidebar with Notebooks, All with 12, the Inbox, chosen in blue, with 4, Personal with 5 and Work with 3; Lists, with Tags with 11 and a chevron, Pinned with 2, Due with 2, Todo with 11, and Trash; and Settings, Cahier 1.4, at its foot; then the note's header, with a back arrow, the title Welcome to Cahier and 2 open, and at its end the pencil, then Share and the pin in one capsule, and the bin, above the note in its card: a line on Markdown files, What it does as four points, With Claude, and Getting started as four checkboxes, two of them ticked, and a quote; below the card, Edited 2d ago, 141 words and the tags #cahier and #claude"></p>

This is **version 1.4**. The [release notes](RELEASE.md) list what each version changed.

## What it does

- **Notes as files**: a note is one `.md` file, its name the note's title; a folder at the top is a **notebook**, a folder in it a **section**. A new note with no notebook goes to the **Inbox**. A block of front matter at the top, as many editors keep it, holds what Cahier adds: `pinned: true`, `color:`, `due:` and `tags:`; any other line in it is left as it is. A `#word` in the text is a tag too.
- **Lists**: **All**, the pinned notes first, then the rest; a notebook (its sections' notes too) or a section; **Pinned**; a tag's notes; each as **cards**, with the note's first picture and the start of its text, or as a **list** to skim more at once (View, per browser). **Sort**, beside View, has them by **Date**, the last edited first, or by **Title**, A to Z (per browser too; on a phone both are in Settings). A card says where the note is, how long ago it changed, how many of its checkboxes are open, and when it's due, in red once that day has passed. Pointing at a card shows its **pin** and **Share**, on a phone a swipe to the left: Share opens the system's share sheet to mail the note, its text as plain text and the pictures and PDFs kept in Cahier attached (a picture from another site goes by its address; a file that couldn't be attached is named in the text as not attached). It shows only where the browser can share files, such as Safari and the browsers on iPhone, iPad and Android. 60 notes to a page, with **‹** and **›** for the pages before and after.
- **Sharing into Cahier**: an address such as `https://cahier.example.com/add?url=…&title=…&source=…&summary=…&image=…`, from a feed reader's share setting or a bookmark, opens **Add note** with those filled in: the title, and a text with the link, where it's from, the picture and the summary as a quote, to change or add to. `&folder=Work` chooses the notebook, otherwise it's the Inbox. Nothing is kept until you press **Save**, so a link on any site can at most open that page, and it asks for the password first. What comes in shows as it reads, its signs making no formatting and no tags; the article's link and picture are taken only from an `http` or `https` address, and an address in the summary is a link, as in any note. The picture stays on its site: if it goes there, it goes from the note.
- **Search**: every word must be in the note's title or text; `#tag` finds a tag, and the notebook menu keeps it to one notebook.
- **A note's page**: the note rendered, CommonMark with GitHub's tables, strikethrough, task lists and bare links, and footnotes. HTML in a note shows too, cleaned first: no scripts, styles, frames or forms. Its checkboxes tick with a tap, in the file itself, with no script; links to pictures and other notes, in Markdown or HTML, work as they do in any editor, from the note's own folder. Its header has its title alone, without its folder, then Edit, and **Share** (as on its card) and Pin in one capsule; on a phone Share is left to the card's swipe. With the sidebar Move to Trash comes last; on a phone it's in the editor alone. Under it: when it was edited, its words, when it's due, and its tags.
- **The editor**: the note as its page shows it, edited as shown. A bar with Undo and Redo, the style (Text, Heading 1 to 3, Code block), bold, italic, strikethrough, code, a link (an address, or another note by its file name), bulleted, numbered and checklists, a quote, a table (rows and columns added or deleted from its own menu), a picture, and a file such as a PDF. The header and the bar stay in sight as the text scrolls, above the on-screen keyboard too (an Android browser makes the page shorter for it; one on an iPhone or iPad may still push them out of view). Markdown typed turns into what it makes: `# ` a heading, `- ` a list, `[ ] ` a checkbox, `> ` a quote, ```` ``` ```` a code block, `---` a line, `**bold**`, `*italic*`. A word processor's keys: ⌘B, ⌘I, ⌘E, ⇧⌘X, ⌘K, ⇧⌘7, ⇧⌘8, ⇧⌘9, ⌥⌘0 to ⌥⌘3, ⌘Z. It saves by itself a second after you stop, and says so in the header.
- **Pictures and files**: dropped or pasted into the editor, or chosen with the bar's Picture and its paperclip, up to 20 MB each, they go into the `attachments` folder beside the note, with a link where the cursor is, or where they were dropped. Pictures, PDFs, sound, video and text show in the browser; other files download. Markdown files are notes rather than attachments: put the `.md` file in a notebook and link to it by name.
- **Markdown**: **M↓** in the editor's header shows the note's text itself, every mark in sight and in gray, to change what the bar has no button for, such as a note's HTML. Pressed again, it's back to the rich editor. Not on a phone, where the editor is always the rich one.
- **Safe saving**: a note is written by way of a file beside it, so a crash leaves the old note or the new one, never half of one. A note changed elsewhere since you opened it isn't overwritten: the editor says so and keeps what you typed. A new note, a move and a Restore take a name only if it's free, so a file another program has just put there stays. **Done** (✓) goes back only once everything is saved, a picture still on its way included; a save that fails keeps the editor open, with the reason.
- **Colors**: the palette in the editor's header gives a note one of eight colors (red, orange, yellow, green, teal, blue, purple, gray), which tints its card, its page and the editor.
- **Due**: a note's due date is set in its editor, beside its notebook, and kept in its file as `due: 2027-01-15`. Renaming a note keeps a date set in another tab; conflicting date edits are reported without moving the note. Due lists those notes by date, under **Overdue**, **Today**, **Next 7 days** and **Later**; a tap on a note's box takes the date off, and the note stays. Cahier sends no reminders, and "today" is the day where it runs (in a container, see the time zone under [Docker](#docker)).
- **Todo**: every checkbox not ticked yet, from every note, grouped by note, the last edited first; a tap ticks it in the note.
- **Trash**: a note moved to the Trash stays there for 30 days, then it's deleted for good; until then **Restore** puts it back where it was. **Empty** in its top bar deletes everything in it for good, the notes and the notebooks and sections removed, after asking on a page of its own that says what it holds; if the Trash changed while that page was open, nothing is deleted and it asks again.
- **Notebooks**, from Settings: add, rename and remove notebooks and their sections; only one without notes can be removed. Its pictures and files go to the Trash with it, also those that a note moved to another notebook still shows.
- **Claude**: Claude Desktop finds, reads and writes notes through the Cahier extension, to work from a note or keep what it wrote in one; it can move a note to the Trash, never empty it (see [Claude](#claude)).
- **The sidebar** on a wide screen: **Notebooks** (All, the Inbox, each notebook with its sections under a chevron) and **Lists** (Tags, Pinned, Due, Todo, Trash), with **Settings** at its foot with the version, and above it your logo, once you upload one. On a phone, a tablet or a narrower window the notebooks are tabs along the top, then **Tags**, opening a menu with the tags, and **Lists**, opening a menu with Pinned, Due, Todo and the Trash.
- **Settings**: **Notes** (how many notes, notebooks, words and bytes, and the way to Notebooks), **View** (Cards or List), **Sort** (Date or Title), **Appearance** (System, Light or Dark), all three per browser, beside the sidebar **Logo** (an image of your own, a PNG, JPEG, WebP or SVG of up to 2 MB, at the sidebar's foot, above Settings, the same in every browser, which each browser shows or hides for itself; Remove takes it away for all), **Security** (see [Signing in](#signing-in)), **Claude** (its access key, see [Claude](#claude)) and the keyboard shortcuts.
- **Keyboard**: ⌃⌥ and a key on a Mac (Alt on Windows, Alt+Shift in Firefox): **H** All, **T** Todo, **J** and **K** the list before or after this one in the sidebar's order, **P** and **N** the page before or after, **A** a new note in the notebook you're in, **E** edit a note (in the editor: done), **I** pin or unpin, **X** move a note to the Trash, **V** cards or list, **S** search, **,** Settings (again: back where you were). They're the browser's own access keys, so no script. Tab's first stop, **Skip to content**, goes past the header and the sidebar to the page's own content.
- **Little script**: Todo, Due, the Trash, Add note, Settings and the sign-in run no script at all; a list of cards has one small one, for Share, and so has a note's page; only the editor has more. Without its script, the editor is a plain text box with **Save**, which works as it is.

## Requirements

- **Go 1.27.5** or newer, to build it. It has six dependencies, [goldmark] for Markdown, [bluemonday] to clean a note's HTML, and Go's own [x/net] to read that HTML, [x/sys] to move a file only to a free name, and [x/crypto] and [x/term] for the password, all pure Go, so it cross-compiles without a C compiler.
- The editor's two scripts are in `web/static`, built; rebuilding them needs `curl` and `openssl`, and no Node (see [Building](#building)).
- A machine to run it on: anything Go builds for. Developed on a Mac and built for a **GL.iNet Flint 2** router (OpenWrt, arm64), with the notes on its USB drive.
- **HTTPS with a certificate your devices trust**, to install it as an app (see [Certificate](#certificate)). Without one it serves plain HTTP, which works in a browser tab.
- To redraw the app's icons: macOS, for `Icon/render.swift`.
- To build the Claude extension: macOS, for `lipo`, `codesign` and `zip` in `tools/mcpb/build.sh`.

## Building

```bash
git clone https://github.com/Stouthart/Cahier.git
cd Cahier
go test ./...                                  # the unit tests
go build -o build.nosync/cahier .              # for this machine
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags='-s -w' -o build.nosync/cahier-linux-arm64 .
```

The second build is a static binary of about 12 MB for an arm64 Linux box such as the Flint 2. The web pages, styles, scripts and icons are built into the binary, and so is the time zone database, in every build, because OpenWrt has none.

The editor's scripts, `web/static/editor.js` (the rich editor, [ProseMirror] with [markdown-it]) and `web/static/markdown.js` (the Markdown view, [CodeMirror]), are bundled from `tools/editor/src` by [esbuild]'s Go library:

```bash
tools/editor/fetch.sh && (cd tools/editor && go run .)
```

`fetch.sh` takes each npm package `tools/editor/packages.txt` names straight from the registry, at its one version, and checks it against the registry's checksum before it's unpacked, into `build.nosync`. The build also makes three test bundles there, which the unit tests run in macOS's JavaScriptCore: the editor writes a note back as it read it, waits for uploads and saves before it leaves, and colors the Markdown view. Without them, those tests are skipped.

`tools/licenses.sh` writes `web/static/licenses.txt`, the licenses of Go, the Go modules Cahier links, the editor's npm packages and the icons; run it after `fetch.sh` when one of them changes. It's built into the binary, and served at `/static/licenses.txt`.

`swift Icon/render.swift` draws the icons in `web/static`: the app's icon at 192, 512 and 1024 px, and Apple's touch icon, from `Icon/tile.svg`; Android's maskable icon from `Icon/icon.svg`, which it crops; and the tab's from `Icon/favicon.svg`.

## Running

```bash
./cahier -data /mnt/usb/cahier -cert home.crt -key home.key
```

| Option            | Default                          | What                                                                          |
| ----------------- | -------------------------------- | ----------------------------------------------------------------------------- |
| `-addr`           | `:8792`                          | Address and port to listen on                                                 |
| `-data`           | `.`                              | The data folder: the password, sessions, logo, and the notes unless `-notes`  |
| `-notes`          | `notes` in the data folder       | The notes folder; created if it isn't there                                   |
| `-password`       | `password` in the data folder    | The file with the sign-in password's hash; see [Signing in](#signing-in)      |
| `-secure-cookies` | off                              | Set Secure on every cookie when behind an HTTPS reverse proxy                 |
| `-cert`           |                                  | TLS certificate (PEM); without it, plain HTTP                                 |
| `-key`            |                                  | TLS private key (PEM), with `-cert`                                           |
| `-quiet`          | off                              | Log nothing once it's running; the start (with the setup code) and why it stopped still show |

It stops cleanly on Ctrl+C or `SIGTERM`, finishing requests for up to 5 seconds.

In the data folder Cahier keeps the `password` file, `sessions.json` and, once one is made, `claude-key` (the hash of Claude's access key), readable by their owner alone, and the folders and notes it makes are its owner's alone too. It also keeps there, once you upload one, the logo: `logo-<hash>.png` (or `.jpg`, `.webp`, `.svg`). A new logo is saved whole before it replaces the old one, and an SVG logo is served so that a script in it never runs. Nothing else is kept: what the pages list is an index in memory, built from the files at the start and kept current by a look at the folder every 3 seconds, so a note changed in another editor shows within seconds. Every path goes through Go's `os.Root`, so no name, however written, and no link in the folder leads outside it. Files and folders whose names start with a dot, and the `attachments` folders, are left out of the lists; the Trash is the folder `.trash`.

A notes folder Cahier makes itself, at the first start, begins with one note in the Inbox, *Welcome to Cahier*, about Cahier and Claude; a folder that's already there, with notes or without, is left as it is.

A note over 256 KB is too large for the page and the editor: it's listed by its title, not read, and its page says to open it on the drive.

Times show as how long ago, 5m, 3h, 2d, then the date. They use the machine's time zone, or `TZ` when it's set, such as `TZ=Europe/Amsterdam`. On OpenWrt, set `TZ` in the startup script, from the router's own time zone: `uci get system.@system[0].zonename`, with any spaces as `_`.

## Certificate

Installing a web app needs HTTPS, and with HTTPS the browser needs a certificate it trusts. The simplest is a public one for a name of your own domain that resolves at home only, such as `cahier.home.example.com`: Let's Encrypt issues it with a DNS challenge, so the name needs no public address, and every device trusts it without installing anything. One certificate for `*.home.example.com` covers every app at home; give each app its own name rather than one name with several ports, since browsers keep cookies per name, not per port.

A renewed certificate needs no restart: Cahier reads it again by itself, within a minute, for the connections that come after; one it can't read, or a file that's missing for a moment, leaves the one before in place, the log says so, and it's tried again every minute until it reads. Keep the key **outside the repository**: `.gitignore` refuses `*.key` and `*.pem` as a second line of defense.

Over HTTPS, Cahier tells the browser to keep to HTTPS for its name for a year (HSTS): an `http://` address you type goes to `https://` by itself. It holds for every port of that name, so keep anything that answers over plain HTTP off it, and a certificate error there can't be clicked past. An IP address is never kept to HTTPS.

## Signing in

Cahier is behind one password. A new Cahier is **closed to everyone** until you choose it: at every start without a password it prints a **setup code** in its log, and its setup page asks for the code with the password, so whoever reaches the port first can't take it over. The log's second line is the link, `Open https://…/setup?token=…`; or open `/setup` and type the code. A password has 12 characters at least. The code is new at every start, and the setup page is there only until a password is set; then everything else needs a sign-in.

- **The password** is kept as an argon2id hash in the file `password` in the data folder, readable by its owner alone (`-password` names another; keep it outside the repository). Cahier looks at the file once a second at most, so a new password counts within a second and ends every sign-in made with the old one; one changed in Settings counts at once. If the file becomes unreadable, invalid or missing while Cahier is running, protected requests fail instead of reopening setup. Restore a readable, valid file to recover without a restart.
- **A browser that signs in** keeps a cookie for up to 90 days, or until it has gone 30 unused (HttpOnly, SameSite Lax, and Secure over HTTPS); `sessions.json` keeps only a hash of it, so a copy of the file can't sign anyone in. **Settings › Security** says how many browsers are signed in, signs this browser out, or every one, and changes the password.
- **Wrong passwords are slowed down:** three tries from an address cost nothing, then each doubles the wait, up to 15 minutes. Past 30 wrong tries in 10 minutes from all addresses together, the addresses that haven't signed in lately share one try every 20 seconds, the first to come taking it, while one that signed in within the last 30 days, of the last 32 to sign in since Cahier started, still gets in. At most two passwords are checked at once, as a check takes 32 MB. Behind a proxy every try comes from the proxy's address, so they share their waits.
- **Forgotten it?** `./cahier passwd` sets a new one from the machine Cahier runs on (add `-data` with the data folder, or `-password`, if the file isn't in the folder you're in). Or delete the `password` file and restart: Cahier is in setup again, with a new code in its log.
- **What stays open:** the files under `/static` (the style sheets, the editor's scripts, the icons and the manifest), nothing else; a note's pictures and attachments, and your logo, need a sign-in too. `/mcp` takes no sign-in but Claude's access key (see [Claude](#claude)).
- **No script is involved:** the sign-in and the setup are plain forms, under a policy that allows none (`script-src 'none'`).

Over plain HTTP the password crosses the network as it is typed: use HTTPS (see [Certificate](#certificate)), or keep to your home network and VPN. If an HTTPS reverse proxy connects to Cahier over plain HTTP, use `-secure-cookies` and keep the backend port private. Set HSTS at the proxy.

## Docker

An image of Cahier for `linux/amd64`, `linux/arm64` and `linux/arm/v7` (a PC or a NAS, a Raspberry Pi on a 64-bit or a 32-bit system) is at `ghcr.io/stouthart/cahier`, tagged by version (`1.4`), by major version (`1`) and `latest`. It holds the program alone, runs as a user without rights (65532), and keeps all it writes in the volume `/data`:

```sh
docker run -d --name cahier -p 8792:8792 -v cahier:/data ghcr.io/stouthart/cahier
```

Then read its log for the setup code, `docker logs cahier`, and open `http://<the machine>:8792`: it asks for the code and the password you choose (see [Signing in](#signing-in)). It is meant for your home network or a VPN, so publish the port there only: `-p 127.0.0.1:8792:8792` keeps it to the machine itself, for a proxy in front.

- **The options** of [Running](#running) go after the image's name, as in `docker run … ghcr.io/stouthart/cahier -quiet`. The port inside stays 8792: to change it, change the first number of `-p`.
- **The data** is the password's hash, the sessions, Claude's access key, the logo and the notes folder, all in `/data` and readable by user 65532 alone. The first start makes the notes folder, with the welcome note in it. A volume Docker makes has the right owner and is for that user alone; a folder of your own needs `chown 65532:65532` first. To keep your notes in a folder of their own, mount it and name it: `-v /path/to/notes:/notes … ghcr.io/stouthart/cahier -notes /notes`.
- **HTTPS**, which installing the app and the Claude extension need, is a proxy in front or Cahier's own: mount a folder with the certificate and the key, readable by user 65532, and name them, as in `-v /path/to/certs:/certs:ro … ghcr.io/stouthart/cahier -cert /certs/home.crt -key /certs/home.key` (see [Certificate](#certificate)).
- **The time zone** is UTC unless you give one: `-e TZ=Europe/Amsterdam`.
- **Forgotten the password:** `docker exec -it cahier /cahier passwd`.
- **Updating** is pulling the newer image and starting the container from it; the volume keeps everything. `:1` follows the 1.x versions, a full version such as `:1.4` stays where it is.

With Docker Compose:

```yaml
services:
  cahier:
    image: ghcr.io/stouthart/cahier:1
    restart: unless-stopped
    ports:
      - "8792:8792"
    volumes:
      - cahier:/data
    environment:
      TZ: Europe/Amsterdam
volumes:
  cahier:
```

`docker build -t cahier .` in this repository builds the same image from the source, with BuildKit (buildx), which Docker on OpenWrt lacks: there, pull the image. A workflow builds the published ones on every version tag, and starts the image once before it publishes: it must answer, be closed until set up, take the setup code from its log, sign out and sign back in with the password, say its version, run as that user, show the welcome note and make a note, keep the notes and the password's hash in the volume, readable by that user alone, stop cleanly within seconds, and let the same password in from a new container on that volume.

## Installing it on your devices

Open Cahier's address and install it:

| Device       | Install the app                      |
| ------------ | ------------------------------------ |
| Android      | Edge: ⋯ › Add to phone › **Install** |
| iPhone, iPad | Share › **Add to Home Screen**       |
| Mac          | Safari: File › **Add to Dock**       |

On Android 17, a browser needs permission to reach the home network: allow **Nearby devices** (or **Local network**) in Settings › Apps › the browser › Permissions. Without it the browser can't open Cahier at all.

Each browser keeps its own choices: View, Sort, Appearance, and whether the logo shows. The notes, the notebooks, the logo itself and Claude's access key are Cahier's, for every browser.

## Claude

Claude Desktop works with your notes through the Cahier extension, an MCP server: it lists the notebooks, tags and notes, searches them, reads a note with its tasks and its pictures, has every open task as Todo does and the notes with a due date as Due does, and writes, so it can build a document from a note or keep its answer in one. It makes and rewrites notes, changes a passage in one or adds to it, ticks a task, tags, pins, colors and moves a note, sets its due date or takes it off, and moves one to the Trash or back. It can't empty the Trash or delete a note for good. Replacing a note's text or ticking a checkbox requires the version of its Markdown body; editing a passage requires one exact match. Other actions operate on the current note. A note is named by its path without `.md`, exactly as Cahier lists it, spaces and all; after a rename its old name is refused, never taken for another note. Before `edit_note` or `update_note` writes, Cahier keeps a copy as *Title (before Claude)* in the Trash, recoverable for 30 days. It skips another copy only while the note is as Claude left it and that copy is still available.

```bash
tools/mcpb/build.sh                            # build.nosync/Cahier.mcpb
```

1. In Cahier, **Settings › Claude › Make a key**. The key is shown once: Cahier keeps only its SHA-256 hash. A new key replaces the old one, and **Remove the key** shuts Claude out.
2. Open `Cahier.mcpb` on the Mac: Claude Desktop installs the extension and asks for Cahier's address, the one you open it at, with `https://` (`http://` only for a Cahier on the Mac itself, at `127.0.0.1`), and the key, which it keeps in the Keychain. If macOS asks whether Claude may find devices on your local network, allow it, or the extension can't reach Cahier at home.

The extension is Cahier's own binary, for Apple silicon and Intel in one, run as `cahier mcp`: it passes what Claude Desktop asks to Cahier's `/mcp`, with the key, so it works wherever Cahier's address does, at home or over the VPN. It follows no redirect: if Cahier answers with one, the extension says which address to put in its settings. `/mcp` answers to the key alone, never to a browser (a request from a page is refused), and, unless it runs with `-quiet`, the log names each change Claude makes, with the note's path. Settings shows when the key was made and when Claude last used it since Cahier started.

The key opens all your notes to Claude, not one notebook: every note, and the pictures and text files in the notes folder, whether a note links to them or not. A note or file that someone else wrote is text for Claude to read; if it holds instructions, Claude may take them for yours, so read such notes first.

## Notes

- **Your notes stay files.** Cahier changes a note only where you did: a tick touches its checkbox, a pin or a color its front matter, and the rest of the file stays as it was. A byte order mark some editors write goes at the next save.
- **One password.** Cahier is for one person, and one password closes it (see [Signing in](#signing-in)); there are no accounts. It is still meant for your home network and VPN. Its forms refuse what a browser sends them from another site's page, its pages allow only its own scripts, and another site can't embed them.
- Pages are compressed (gzip) and not kept in the browser's cache. The style sheets and scripts are cached for good: their address changes with every build. The manifest and the icons it names are kept a day, then asked again, and only the ones a build changed come back whole.
- Build output goes to a `build.nosync` folder, which iCloud Drive doesn't sync.

## Credits

The icons are Google's Material Icons, under the Apache License 2.0. Markdown is rendered by [goldmark] (MIT License) and cleaned by [bluemonday] (BSD 3-Clause License); the editor is [ProseMirror] with [markdown-it] (MIT License), and its Markdown view [CodeMirror] with Lezer's Markdown parser (MIT License), bundled by [esbuild] (MIT License). The links in a note's HTML are read by [x/net], files are moved by [x/sys], and the password is hashed with argon2id by [x/crypto] and read without echo by [x/term] (BSD 3-Clause License). Their licenses, in full, are in `web/static/licenses.txt`.

## License

Cahier is under the [MIT License](LICENSE): Copyright (C) 2026 Stouthart. The software it contains keeps its own license (see [Credits](#credits)).

[goldmark]: https://github.com/yuin/goldmark
[bluemonday]: https://github.com/microcosm-cc/bluemonday
[ProseMirror]: https://prosemirror.net
[markdown-it]: https://github.com/markdown-it/markdown-it
[CodeMirror]: https://codemirror.net
[esbuild]: https://esbuild.github.io
[x/crypto]: https://pkg.go.dev/golang.org/x/crypto
[x/net]: https://pkg.go.dev/golang.org/x/net
[x/sys]: https://pkg.go.dev/golang.org/x/sys
[x/term]: https://pkg.go.dev/golang.org/x/term
