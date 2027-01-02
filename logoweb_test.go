package main

import (
	"bytes"
	"errors"
	"html"
	"io"
	"log"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestLogo uploads a logo, shows and hides it in this device's sidebar alone, refuses what isn't an image with its
// reason on Settings, keeps an SVG's script from running, and removes it, file and all, each time back on Settings as
// it was opened.
func TestLogo(t *testing.T) {
	w := newWeb(newTestVault(t))
	lg, err := openLogo(t.TempDir(), false)
	if err != nil {
		t.Fatal(err)
	}
	w.logo = lg
	h := w.routes()
	device := "" // this device's logo cookie, as its browser keeps it
	send := func(method, target string, body io.Reader, ct string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, target, body)
		if ct != "" {
			r.Header.Set("Content-Type", ct)
		}
		if device != "" {
			r.Header.Set("Cookie", device)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		for _, c := range rec.Result().Cookies() {
			if c.Name == "logo" {
				device = ""
				if c.MaxAge >= 0 {
					device = "logo=" + c.Value
				}
			}
		}
		return rec
	}
	const here = "/settings?back=%2Ftodo" // Settings opened from Todo
	upload := func(b []byte) *httptest.ResponseRecorder {
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		fw, _ := mw.CreateFormFile("logo", "logo")
		fw.Write(b)
		mw.Close()
		return send(http.MethodPost, "/settings/logo?back="+url.QueryEscape(here), &buf, mw.FormDataContentType())
	}
	form := func(target string, v url.Values) *httptest.ResponseRecorder {
		v.Set("back", here)
		return send(http.MethodPost, target, strings.NewReader(v.Encode()), "application/x-www-form-urlencoded")
	}
	sidebar := func() bool {
		return strings.Contains(send(http.MethodGet, "/todo", nil, "").Body.String(), `<div class="side-logo">`)
	}
	another := func() bool { // another device's sidebar, without a cookie
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/todo", nil))
		return strings.Contains(rec.Body.String(), `<div class="side-logo">`)
	}

	if page := send(http.MethodGet, here, nil, "").Body.String(); !strings.Contains(page, `<section class="section desk" id="logo">`) ||
		!strings.Contains(page, `<span class="meta">None</span>`) {
		t.Fatal("Settings has no Logo card, or it doesn't say None")
	}
	png := wholePNG
	if rec := upload(png); rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != here+"#logo" {
		t.Fatalf("upload: %d to %q; want 303 to %s#logo", rec.Code, rec.Header().Get("Location"), here)
	}
	pngName := "logo-" + logoHash(png) + ".png"
	if s := lg.get(); s.File != pngName || s.Type != "image/png" || !sidebar() {
		t.Fatalf("after the upload: %+v, in the sidebar %v", s, sidebar())
	}
	rec := send(http.MethodGet, "/logo?v="+lg.get().V, nil, "")
	if rec.Code != 200 || rec.Header().Get("Content-Type") != "image/png" || !strings.Contains(rec.Header().Get("Cache-Control"), "immutable") ||
		rec.Body.String() != string(png) {
		t.Errorf("logo: %d %q %q", rec.Code, rec.Header().Get("Content-Type"), rec.Header().Get("Cache-Control"))
	}
	r := httptest.NewRequest(http.MethodGet, "/logo", nil)
	r.Header.Set("If-None-Match", rec.Header().Get("ETag"))
	same := httptest.NewRecorder()
	h.ServeHTTP(same, r)
	if same.Code != http.StatusNotModified {
		t.Errorf("asked whether it changed, with its ETag %q: %d, want 304", rec.Header().Get("ETag"), same.Code)
	}
	if got := same.Result().Header.Get("Cache-Control"); got != "private, no-cache" {
		t.Errorf("unversioned logo: Cache-Control %q, want private, no-cache", got)
	}
	// Hide: this device's alone, by its cookie; another still shows it.
	if rec := form("/settings/logo/show", url.Values{"logo": {"hide"}}); rec.Header().Get("Location") != here+"#logo" ||
		device != "logo=hide" || sidebar() || !another() {
		t.Errorf("Hide: to %q, cookie %q, in this sidebar %v, in another's %v", rec.Header().Get("Location"), device,
			sidebar(), another())
	}
	if page := send(http.MethodGet, here, nil, "").Body.String(); !strings.Contains(page, `<img class="logo-preview"`) ||
		!strings.Contains(page, `value="hide" aria-pressed="true"`) {
		t.Error("hidden, the logo has no preview in Settings, or Hide isn't chosen")
	}

	// An SVG replaces it, shown again on the device that sent it; the PNG's file goes, and it's served in a sandbox.
	svg := []byte(`<?xml version="1.0"?><svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`)
	svgName := "logo-" + logoHash(svg) + ".svg"
	upload(svg)
	if s := lg.get(); s.File != svgName || device != "" || !sidebar() {
		t.Errorf("after the SVG: %+v, cookie %q, in the sidebar %v", s, device, sidebar())
	}
	if _, err := os.Stat(filepath.Join(lg.dir, pngName)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the PNG stayed: %v", err)
	}
	if csp := send(http.MethodGet, "/logo", nil, "").Header().Get("Content-Security-Policy"); !strings.Contains(csp, "sandbox") || !strings.Contains(csp, "frame-ancestors 'none'") {
		t.Errorf("an SVG's CSP %q has no sandbox, or lets a page frame it", csp)
	}

	// Compressed on the way, the SVG has a weak ETag: a download resumed with If-Range gets the whole logo again,
	// rather than the uncompressed bytes after compressed ones; asking whether it changed still gets a 304.
	logoWith := func(hdr ...string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, "/logo", nil)
		for i := 0; i+1 < len(hdr); i += 2 {
			r.Header.Set(hdr[i], hdr[i+1])
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		return rec
	}
	zipped := logoWith("Accept-Encoding", "gzip")
	etag := zipped.Header().Get("ETag")
	if zipped.Header().Get("Content-Encoding") != "gzip" {
		t.Errorf("the SVG went %q, want gzip", zipped.Header().Get("Content-Encoding"))
	}
	if rec := logoWith("Accept-Encoding", "gzip", "Range", "bytes=10-", "If-Range", etag); rec.Code != http.StatusOK ||
		rec.Body.Len() != len(svg) {
		t.Errorf("resumed with If-Range %s: %d, %d bytes; want 200, the whole %d", etag, rec.Code, rec.Body.Len(), len(svg))
	}
	if rec := logoWith("Accept-Encoding", "gzip", "If-None-Match", etag); rec.Code != http.StatusNotModified {
		t.Errorf("asked whether it changed, with %s: %d, want 304", etag, rec.Code)
	}

	// Not an image, an SVG with a DTD, too big: refused with the reason on Settings, said once, the logo as it was.
	for name, c := range map[string]struct {
		b    []byte
		code string
	}{
		"text": {[]byte("hello"), "type"},
		"DTD":  {[]byte(`<!DOCTYPE svg [<!ENTITY a "b">]><svg xmlns="http://www.w3.org/2000/svg"/>`), "type"},
		"HTML": {[]byte(`<html><svg/></html>`), "type"},
		"big":  {append(append([]byte{}, png...), make([]byte, maxLogo)...), "big"},
		"huge": {append(append([]byte{}, png...), make([]byte, 4*maxLogo)...), "big"}, // past the form's own limit
	} {
		rec := upload(c.b)
		to := rec.Header().Get("Location")
		if rec.Code != http.StatusSeeOther || to != "/settings?back=%2Ftodo&err="+c.code+"#logo" || lg.get().File != svgName {
			t.Errorf("%s: %d to %q, logo %q", name, rec.Code, to, lg.get().File)
			continue
		}
		page := send(http.MethodGet, strings.TrimSuffix(to, "#logo"), nil, "").Body.String()
		if !strings.Contains(page, `<p class="err" role="alert">`+html.EscapeString(logoErrs[c.code])+`</p>`) ||
			strings.Contains(page, "err=") {
			t.Errorf("%s: Settings doesn't say %q, or its forms come back with the error", name, logoErrs[c.code])
		}
	}

	form("/settings/logo/remove", url.Values{})
	if s := lg.get(); s != (logoInfo{}) || sidebar() {
		t.Errorf("after Remove: %+v, in the sidebar %v", s, sidebar())
	}
	if _, err := os.Stat(filepath.Join(lg.dir, svgName)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the SVG stayed: %v", err)
	}
	if again, err := openLogo(lg.dir, false); err != nil || again.get() != (logoInfo{}) {
		t.Errorf("read again, as at a start: %+v, %v", again.get(), err)
	}

	// No place for a logo: no card.
	h = newWeb(newTestVault(t)).routes()
	if strings.Contains(send(http.MethodGet, "/settings", nil, "").Body.String(), `id="logo"`) {
		t.Error("without a place for the logo, Settings still has its card")
	}
}

// TestLogoRemoveSaid: a Remove that can't remove the file goes back to Settings with what went wrong, as a Remove.
func TestLogoRemoveSaid(t *testing.T) {
	dir := t.TempDir()
	lg, err := openLogo(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := lg.upload(wholePNG, "image/png"); err != nil {
		t.Fatal(err)
	}
	os.Chmod(dir, 0o500)
	t.Cleanup(func() { os.Chmod(dir, 0o700) })
	w := newWeb(newTestVault(t))
	w.logo = lg
	r := httptest.NewRequest(http.MethodPost, "/settings/logo/remove", strings.NewReader("back=%2Fsettings"))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	w.routes().ServeHTTP(rec, r)
	if loc := rec.Header().Get("Location"); !strings.Contains(loc, "err=gone") || logoErrs["gone"] != "The logo couldn't be removed; the log has the details." {
		t.Errorf("a Remove that can't remove, from Settings: back to %q; want err=gone, which says it couldn't be removed", loc)
	}
}

// unread is a body that fails the test when it's read.
type unread struct{ t *testing.T }

func (u unread) Read([]byte) (int, error) {
	u.t.Error("the form was read")
	return 0, io.EOF
}

// TestLogoBusy: a logo sent while another is on its way is refused without its form being read, back on Settings as it
// was opened, which says why.
func TestLogoBusy(t *testing.T) {
	w := newWeb(newTestVault(t))
	lg, err := openLogo(t.TempDir(), false)
	if err != nil {
		t.Fatal(err)
	}
	w.logo = lg
	lg.uploading.Lock() // another logo is on its way
	r := httptest.NewRequest(http.MethodPost, "/settings/logo?back=%2Fsettings%3Fback%3D%252Fnews", unread{t})
	r.Header.Set("Content-Type", "multipart/form-data; boundary=logo")
	rec := httptest.NewRecorder()
	w.routes().ServeHTTP(rec, r)
	if loc := rec.Header().Get("Location"); rec.Code != http.StatusSeeOther || loc != "/settings?back=%2Fnews&err=busy#logo" {
		t.Errorf("a logo while another is on its way: %d to %q", rec.Code, loc)
	}
}

// TestLogoBackStaysHere checks that a logo form's way back stays on this site, also where parsing and writing it
// again would turn /%2F… into //….
func TestLogoBackStaysHere(t *testing.T) {
	for _, b := range []string{"/%2Fevil.example/ ", "/%2F ", "//evil.example", "/settings?back=%2Fnews"} {
		r := httptest.NewRequest(http.MethodPost, "/settings/logo/remove", strings.NewReader(url.Values{"back": {b}}.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.ParseForm()
		if got := logoBack(r, "type"); !strings.HasPrefix(got, "/") || strings.HasPrefix(got, "//") {
			t.Errorf("back %q: %q", b, got)
		}
	}
}

// TestDropFile says in the log when a file that's no longer needed can't be removed, and nothing for one already gone.
func TestDropFile(t *testing.T) {
	var buf bytes.Buffer
	log.SetOutput(&buf)
	defer log.SetOutput(os.Stderr)
	dir := t.TempDir()
	dropFile(filepath.Join(dir, "gone.png"))
	if buf.Len() != 0 {
		t.Errorf("a file already gone: %q", buf.String())
	}
	os.MkdirAll(filepath.Join(dir, "full", "x"), 0o700) // a folder with something in it can't be removed
	dropFile(filepath.Join(dir, "full"))
	if !strings.Contains(buf.String(), "full") {
		t.Errorf("a file that stays: %q; want it in the log", buf.String())
	}
}

// TestLogoBehindSignIn: without signing in, there's no logo to see, send or remove.
func TestLogoBehindSignIn(t *testing.T) {
	l := withPassword(t)
	lg, err := openLogo(t.TempDir(), false)
	if err != nil {
		t.Fatal(err)
	}
	if err := lg.upload(wholePNG, "image/png"); err != nil {
		t.Fatal(err)
	}
	l.w.logo = lg
	l.h = l.w.routes()
	if rec := l.do("GET", "/logo", nil, ""); rec.Code != 303 {
		t.Errorf("the logo without a sign-in: %d", rec.Code)
	}
	l.do("POST", "/settings/logo/remove", url.Values{}, "")
	if lg.get().File == "" {
		t.Error("the logo was removed without a sign-in")
	}
	if rec := l.do("GET", "/logo", nil, "", l.signIn("")); rec.Code != 200 || rec.Body.String() != string(wholePNG) {
		t.Errorf("the logo, signed in: %d", rec.Code)
	}
}

// TestSavedUnflushed: a file saved (the password, the sessions, Claude's key, the logo) has its folder flushed to the
// drive too; where that fails, the save stands, and the log says so.
func TestSavedUnflushed(t *testing.T) {
	var flushed []string
	real := syncDir
	syncDir = func(dir string) error {
		flushed = append(flushed, dir)
		return errors.New("no flush for folders here")
	}
	defer func() { syncDir = real }()
	var said strings.Builder
	log.SetOutput(&said)
	defer log.SetOutput(os.Stderr)
	dir := t.TempDir()
	file := filepath.Join(dir, "password")
	if err := writeFile(file, []byte("x")); err != nil {
		t.Errorf("a save whose folder can't be flushed: %v", err)
	}
	if b, err := os.ReadFile(file); string(b) != "x" {
		t.Errorf("saved %q, %v", b, err)
	}
	if len(flushed) != 1 || flushed[0] != dir || !strings.Contains(said.String(), "couldn't be flushed") {
		t.Errorf("flushed %q, log %q", flushed, said.String())
	}
}
