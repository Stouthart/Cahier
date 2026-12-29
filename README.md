<!-- 1.0 - Copyright (C) 2026 Stouthart. All rights reserved. -->

# Cahier, a notebook of Markdown files

Notes, to-do lists and scraps in one binary: Cahier keeps every note as a plain **Markdown file** in a folder, shows them fully rendered, edits them in a rich editor, and serves them as a web app you can install on a phone, tablet or Mac. It's built to run on a small always-on box such as a home router, for one person, on the home network and over a VPN. One password to sign in with and no account, no database and no cloud service: the folder is all there is, so any other editor that opens it sees the same notes, and Cahier sees what that editor changed within seconds.

This is **version 1.0**. The [release notes](RELEASE.md) list what each version changed.

## What it does

- **Notes as files**: a note is one `.md` file, its name the note's title; a folder at the top is a **notebook**, a folder in it a **section**. A new note with no notebook goes to the **Inbox**. A block of front matter at the top, as many editors keep it, holds what Cahier adds: `pinned: true`, `color:` and `tags:`; any other line in it is left as it is. A `#word` in the text is a tag too.
- **Lists**: **All**, the pinned notes first, then the last edited; a notebook (its sections' notes too) or a section; **Pinned**; a tag's notes; each as **cards**, with the note's first picture and the start of its text, or as a **list** to skim more at once (View, per browser). A card says where the note is, how long ago it changed, and how many of its checkboxes are open. 60 notes to a page, with **‹** and **›** for newer and older ones.
- **Search**: every word must be in the note's title or text; `#tag` finds a tag, and the notebook menu keeps it to one notebook.
- **A note's page**: the note rendered, CommonMark with GitHub's tables, strikethrough, task lists and bare links, and footnotes. HTML in a note shows too, cleaned first: no scripts, styles, frames or forms. Its checkboxes tick with a tap, in the file itself, with no script; links to pictures and other notes work as they do in any editor, from the note's own folder. A click on its words opens the editor with the cursor there; a checkbox, link or picture keeps its own click. Under it: when it was edited, its words and its tags.
- **The editor**: the note as its page shows it, edited as shown. A bar with the style (Text, Heading 1 to 3, Code block), bold, italic, strikethrough, code, a link (an address, or another note by its file name), bulleted, numbered and checklists, a quote, a table (rows and columns added or deleted from its own menu) and a picture. Markdown typed turns into what it makes: `# ` a heading, `- ` a list, `[ ] ` a checkbox, `> ` a quote, ```` ``` ```` a code block, `---` a line, `**bold**`, `*italic*`. A word processor's keys: ⌘B, ⌘I, ⌘E, ⇧⌘X, ⌘K, ⇧⌘7, ⇧⌘8, ⇧⌘9, ⌥⌘0 to ⌥⌘3, ⌘Z. It saves by itself a second after you stop, and says so in the header.
- **Pictures and files**: dropped or pasted into the editor, up to 20 MB each, they go into the `attachments` folder beside the note, with a link where they were dropped. Pictures, PDFs, sound, video and text show in the browser; other files download.
- **Markdown**: **M↓** in the editor's header shows the note's text itself, every mark in sight and in gray, to change what the bar has no button for, such as a note's HTML. Pressed again, it's back to the rich editor.
- **Safe saving**: a note is written by way of a file beside it, so a crash leaves the old note or the new one, never half of one. A note changed elsewhere since you opened it isn't overwritten: the editor says so and keeps what you typed. **Done** (✓) goes back only once everything is saved, a picture still on its way included; a save that fails keeps the editor open, with the reason.
- **Colors**: the palette in the editor's header gives a note one of eight colors (red, orange, yellow, green, teal, blue, purple, gray), which tints its card, its page and the editor.
- **Todo**: every checkbox not ticked yet, from every note, grouped by note, the last edited first; a tap ticks it in the note.
- **Trash**: a note moved to the Trash stays there for 30 days, then it's deleted for good; until then **Restore** puts it back where it was.
- **Notebooks**, from Settings: add, rename and remove notebooks and their sections; only an empty one can be removed.
- **The sidebar** on a wide screen: **Notebooks** (All, the Inbox, each notebook with its sections under a chevron) and **Lists** (Pinned, Todo, Tags, Trash), with **Settings** at its foot with the version. On a phone, a tablet or a narrower window the notebooks are tabs along the top, the last, **Lists**, opening a menu with the sidebar's lists.
- **Settings**: **Notes** (how many notes, notebooks, words and bytes, and the way to Notebooks), **View** (Cards or List), **Appearance** (System, Light or Dark), both per browser, **Security** (see [Signing in](#signing-in)) and the keyboard shortcuts.
- **Keyboard**: ⌃⌥ and a key on a Mac (Alt on Windows, Alt+Shift in Firefox): **H** All, **T** Todo, **J** and **K** the list before or after this one in the sidebar's order, **P** and **N** newer and older notes, **A** a new note in the notebook you're in, **E** edit a note (in the editor: done), **I** pin or unpin, **V** cards or list, **S** search, **,** Settings (again: back where you were). They're the browser's own access keys, so no script. Tab's first stop, **Skip to content**, goes past the header and the sidebar to the page's own content.
- **Little script**: the lists, Todo, the Trash, Settings and the sign-in run no script at all; a note's page has one small one, for the click into the editor; only the editor has more. Without its script, the editor is a plain text box with **Save**, which works as it is.

## Requirements

- **Go 1.27.5** or newer, to build it. It has four dependencies, [goldmark] for Markdown, [bluemonday] to clean a note's HTML, and Go's own [x/crypto] and [x/term] for the password, all pure Go, so it cross-compiles without a C compiler.
- The editor's two scripts are in `web/static`, built; rebuilding them needs `curl` and `openssl`, and no Node (see [Building](#building)).
- A machine to run it on: anything Go builds for. Developed on a Mac and built for a **GL.iNet Flint 2** router (OpenWrt, arm64), with the notes on its USB drive.
- **HTTPS with a certificate your devices trust**, to install it as an app (see [Certificate](#certificate)). Without one it serves plain HTTP, which works in a browser tab.
- To redraw the app's icons: macOS, for `Icon/render.swift`.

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

`swift Icon/render.swift` draws the icons in `web/static`: the app's icon at 192, 512 and 1024 px, and Apple's touch icon, from `Icon/tile.svg`; Android's maskable icon from `Icon/icon.svg`, which it crops; and the tab's from `Icon/favicon.svg`.

## Running

```bash
./cahier -data /mnt/usb/cahier -cert home.crt -key home.key
```

| Option            | Default                          | What                                                                          |
| ----------------- | -------------------------------- | ----------------------------------------------------------------------------- |
| `-addr`           | `:8792`                          | Address and port to listen on                                                 |
| `-data`           | `.`                              | The data folder: the password, the sessions, and the notes unless `-notes`    |
| `-notes`          | `notes` in the data folder       | The notes folder; created if it isn't there                                   |
| `-password`       | `password` in the data folder    | The file with the sign-in password's hash; see [Signing in](#signing-in)      |
| `-secure-cookies` | off                              | Set Secure on every cookie when behind an HTTPS reverse proxy                 |
| `-cert`           |                                  | TLS certificate (PEM); without it, plain HTTP                                 |
| `-key`            |                                  | TLS private key (PEM), with `-cert`                                           |
| `-quiet`          | off                              | Log nothing once it's running; the start (with the setup code) and why it stopped still show |

It stops cleanly on Ctrl+C or `SIGTERM`, finishing requests for up to 5 seconds.

In the data folder Cahier keeps the `password` file and `sessions.json`, readable by their owner alone, and the folders and notes it makes are its owner's alone too. Nothing else is kept: what the pages list is an index in memory, built from the files at the start and kept current by a look at the folder every 3 seconds, so a note changed in another editor, or over a network share, shows within seconds. Every path goes through Go's `os.Root`, so no name, however written, and no link in the folder leads outside it. Files and folders whose names start with a dot, and the `attachments` folders, are left out of the lists; the Trash is the folder `.trash`.

A note over 256 KB is too large for the page and the editor: it's listed by its title, not read, and its page says to open it on the drive.

Times show as how long ago, 5m, 3h, 2d, then the date. They use the machine's time zone, or `TZ` when it's set, such as `TZ=Europe/Amsterdam`. On OpenWrt, set `TZ` in the startup script, from the router's own time zone: `uci get system.@system[0].zonename`, with any spaces as `_`.

## Certificate

Installing a web app needs HTTPS, and with HTTPS the browser needs a certificate it trusts. The simplest is a public one for a name of your own domain that resolves at home only, such as `cahier.home.example.com`: Let's Encrypt issues it with a DNS challenge, so the name needs no public address, and every device trusts it without installing anything. One certificate for `*.home.example.com` covers every app at home; give each app its own name rather than one name with several ports, since browsers keep cookies per name, not per port.

A renewed certificate needs no restart: Cahier reads it again by itself, within a minute, for the connections that come after; one it can't read, or a file that's missing for a moment, leaves the one before in place, the log says so, and it's tried again until it reads. Keep the key **outside the repository**: `.gitignore` refuses `*.key` and `*.pem` as a second line of defense.

Over HTTPS, Cahier tells the browser to keep to HTTPS for its name for a year (HSTS): an `http://` address you type goes to `https://` by itself. It holds for every port of that name, so keep anything that answers over plain HTTP off it. An IP address is never kept to HTTPS.

## Signing in

Cahier is behind one password. A new Cahier is **closed to everyone** until you choose it: at every start without a password it prints a **setup code** in its log, and its setup page asks for the code with the password, so whoever reaches the port first can't take it over. The log's second line is the link, `Open https://…/setup?token=…`; or open `/setup` and type the code. A password has 12 characters at least. The code is new at every start, and the setup page is there only until a password is set; then everything else needs a sign-in.

- **The password** is kept as an argon2id hash in the file `password` in the data folder, readable by its owner alone (`-password` names another; keep it outside the repository). Cahier looks at the file once a second at most, so a new password counts within a second and ends every sign-in made with the old one; one changed in Settings counts at once.
- **A browser that signs in** keeps a cookie for up to 90 days, or until it has gone 30 unused (HttpOnly, SameSite Lax, and Secure over HTTPS); `sessions.json` keeps only a hash of it, so a copy of the file can't sign anyone in. **Settings › Security** says how many browsers are signed in, signs this browser out, or every one, and changes the password.
- **Wrong passwords are slowed down:** three tries from an address cost nothing, then each doubles the wait, up to 15 minutes. Past 30 wrong tries in 10 minutes from all addresses together, the addresses that haven't signed in lately share one try every 20 seconds, while one that signed in within the last 30 days still gets in. At most two passwords are checked at once, as a check takes 32 MB.
- **Forgotten it?** `./cahier passwd` sets a new one from the machine Cahier runs on (add `-data` with the data folder, or `-password`, if the file isn't in the folder you're in). Or delete the `password` file and restart: Cahier is in setup again, with a new code in its log.
- **What stays open:** the files under `/static` (the style sheets, the editor's scripts, the icons and the manifest), nothing else; a note's pictures and attachments need a sign-in too.
- **No script is involved:** the sign-in and the setup are plain forms, under a policy that allows none (`script-src 'none'`).

Over plain HTTP the password crosses the network as it is typed: use HTTPS (see [Certificate](#certificate)), or keep to your home network and VPN.

## Installing it on your devices

Open Cahier's address and install it:

| Device       | Install the app                      |
| ------------ | ------------------------------------ |
| Android      | Edge: ⋯ › Add to phone › **Install** |
| iPhone, iPad | Share › **Add to Home Screen**       |
| Mac          | Safari: File › **Add to Dock**       |

On Android 17, a browser needs permission to reach the home network: allow **Nearby devices** (or **Local network**) in Settings › Apps › the browser › Permissions. Without it the browser can't open Cahier at all.

## Notes

- **Your notes stay files.** Cahier changes a note only where you did: a tick touches its checkbox, a pin or a color its front matter, and the rest of the file stays as it was. A byte order mark some editors write goes at the next save.
- **One password.** Cahier is for one person, and one password closes it (see [Signing in](#signing-in)); there are no accounts. It is still meant for your home network and VPN. Its forms refuse what a browser sends them from another site's page, its pages allow only its own scripts, and another site can't embed them.
- Pages are compressed (gzip) and not kept in the browser's cache. The style sheets and scripts are cached for good: their address changes with every build. The manifest and the icons it names are kept a day, then asked again, and only the ones a build changed come back whole.
- Build output goes to a `build.nosync` folder, which iCloud Drive doesn't sync.

## Credits

The icons are Google's Material Icons, under the Apache License 2.0. Markdown is rendered by [goldmark] (MIT License) and cleaned by [bluemonday] (BSD 3-Clause License); the editor is [ProseMirror] with [markdown-it] (MIT License), and its Markdown view [CodeMirror] with Lezer's Markdown parser (MIT License), bundled by [esbuild] (MIT License). The password is hashed with argon2id by [x/crypto] and read without echo by [x/term] (BSD 3-Clause License).

## License

Copyright (C) 2026 Stouthart. All rights reserved.

_The source code in this repository is free for personal use. However, it is NOT published under a software license. This implies - as stated in the [GitHub Docs] - that standard copyright law applies, meaning the owner retains all rights to the source code and no one may reproduce, distribute, or create derivative works from this work._

[goldmark]: https://github.com/yuin/goldmark
[bluemonday]: https://github.com/microcosm-cc/bluemonday
[ProseMirror]: https://prosemirror.net
[markdown-it]: https://github.com/markdown-it/markdown-it
[CodeMirror]: https://codemirror.net
[esbuild]: https://esbuild.github.io
[x/crypto]: https://pkg.go.dev/golang.org/x/crypto
[x/term]: https://pkg.go.dev/golang.org/x/term
[GitHub Docs]: https://docs.github.com/en/repositories/managing-your-repositorys-settings-and-features/customizing-your-repository/licensing-a-repository
