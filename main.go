// Command cahier is a small self-hosted notes app: one binary that serves a folder of Markdown files as an installable
// web app, with notebooks, checklists, pins, tags, search and an editor that shows a note rendered as it's typed.
package main

import (
	"cmp"
	"context"
	"crypto/tls"
	"errors"
	"flag"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"
	_ "time/tzdata" // the time zones, in every build: OpenWrt has none
)

// appVersion is Cahier's version, shown in Settings.
const appVersion = "1.3"

func main() {
	if runCommand(os.Args[1:]) { // cahier passwd
		return
	}
	addr := flag.String("addr", ":8792", "listen `address`")
	data := flag.String("data", ".", "the data `folder`: the password, the sessions, and the notes unless -notes")
	notes := flag.String("notes", "", "the notes `folder` (default: notes in the data folder)")
	passwordFile := flag.String("password", "", "`file` with the sign-in password's hash (default: password in the data folder)")
	secureCookies := flag.Bool("secure-cookies", false, "always set Secure on the cookies (for an HTTPS reverse proxy)")
	cert := flag.String("cert", "", "TLS certificate `file` (PEM); plain HTTP without it")
	key := flag.String("key", "", "TLS private key `file` (PEM)")
	quiet := flag.Bool("quiet", false, "log nothing once it's running: only the start, and why it stopped")
	flag.Parse()
	if (*cert == "") != (*key == "") {
		log.Fatal("-cert and -key go together")
	}
	if err := os.MkdirAll(*data, 0o700); err != nil {
		log.Fatal(err)
	}

	v, err := openVault(cmp.Or(*notes, filepath.Join(*data, "notes")))
	if err != nil {
		log.Fatal(err)
	}
	defer v.close()
	ss, err := openSessions(filepath.Join(*data, "sessions.json"))
	if err != nil {
		log.Fatal(err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go v.watch(ctx.Done())

	w := newWeb(v)
	w.auth = newAuth(cmp.Or(*passwordFile, filepath.Join(*data, "password")), ss)
	w.secureCookies = *secureCookies
	if w.key, err = openKey(filepath.Join(*data, "claude-key")); err != nil {
		log.Fatal(err)
	}
	_, passwordID, err := w.auth.current()
	if err != nil {
		log.Fatal(err)
	}

	srv := &http.Server{
		Addr:              *addr,
		Handler:           w.routes(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       2 * time.Minute, // an upload of 20 MB over a slow phone line
		WriteTimeout:      2 * time.Minute,
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    16 << 10,
	}
	shutdown := make(chan error, 1)
	go func() {
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		shutdown <- srv.Shutdown(sctx)
	}()

	log.Printf("cahier listening on %s, notes in %s", *addr, v.dir)
	if passwordID == "" {
		scheme, host, port := "http", "localhost", ""
		if *cert != "" {
			scheme = "https"
		}
		if h, p, err := net.SplitHostPort(*addr); err == nil {
			port = ":" + p
			if h != "" && h != "0.0.0.0" && h != "::" {
				host = h
			}
		}
		log.Printf("Cahier isn't set up yet. Setup code: %s", w.auth.setup)
		log.Printf("Open %s://%s%s/setup?token=%s to choose the password.", scheme, host, port, w.auth.setup)
	}
	if *quiet {
		log.SetOutput(io.Discard)
	}
	if *cert != "" {
		var cs *certs
		if cs, err = loadCerts(*cert, *key); err == nil {
			srv.TLSConfig = &tls.Config{GetCertificate: cs.get}
			err = srv.ListenAndServeTLS("", "")
		}
	} else {
		err = srv.ListenAndServe()
	}
	log.SetOutput(os.Stderr)
	if !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
	if err := <-shutdown; err != nil {
		log.Printf("HTTP shutdown: %v", err)
		srv.Close()
	}
}

// writeFile writes b to name by way of a file beside it, so a crash leaves the old one or the new one, never half;
// for the password and the sessions, which live outside the notes.
func writeFile(name string, b []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(name), ".cahier-write-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), name)
}
