package main

import (
	"context"
	"errors"
	"html"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// cheap makes the password hash fast for a test.
func cheap(t *testing.T) {
	t.Helper()
	old := passwordCost
	passwordCost = argonCost{1, 8, 1}
	t.Cleanup(func() { passwordCost = old })
}

const testPassword = "correct horse battery"

// lockedWeb is the app behind a login, with no password set yet; clock is the time the login sees.
type lockedWeb struct {
	t     *testing.T
	w     *web
	h     http.Handler
	file  string
	clock time.Time
}

func newLockedWeb(t *testing.T) *lockedWeb {
	t.Helper()
	cheap(t)
	w := newWeb(newTestVault(t))
	dir := t.TempDir()
	ss, err := openSessions(filepath.Join(dir, "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "password")
	l := &lockedWeb{t: t, w: w, file: file, clock: time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)}
	w.auth = newAuth(file, ss)
	w.auth.now = func() time.Time { return l.clock }
	l.h = w.routes()
	return l
}

// withPassword is the app with testPassword set.
func withPassword(t *testing.T) *lockedWeb {
	t.Helper()
	l := newLockedWeb(t)
	if _, err := setPassword(l.file, testPassword); err != nil {
		t.Fatal(err)
	}
	return l
}

func (l *lockedWeb) do(method, path string, form url.Values, ip string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	l.t.Helper()
	var req *http.Request
	if form != nil {
		req = httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	} else {
		req = httptest.NewRequest(method, path, nil)
	}
	req.Host = "127.0.0.1:8792"
	if ip != "" {
		req.RemoteAddr = net.JoinHostPort(ip, "4000")
	}
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	l.h.ServeHTTP(rec, req)
	return rec
}

func (l *lockedWeb) signIn(ip string) *http.Cookie {
	l.t.Helper()
	rec := l.do("POST", "/login", url.Values{"password": {testPassword}, "next": {"/"}}, ip)
	if rec.Code != 303 {
		l.t.Fatalf("signing in: %d\n%s", rec.Code, rec.Body.String())
	}
	if c := cookieNamed(rec, cookieName); c != nil {
		return c
	}
	l.t.Fatal("no session cookie")
	return nil
}

func cookieNamed(rec *httptest.ResponseRecorder, name string) *http.Cookie {
	for _, c := range rec.Result().Cookies() {
		if c.Name == name && c.MaxAge > 0 {
			return c
		}
	}
	return nil
}

func TestPasswordHash(t *testing.T) {
	cheap(t)
	h, err := hashPassword("a long enough password", passwordCost)
	if err != nil || !strings.HasPrefix(h, "$argon2id$v=19$m=8,t=1,p=1$") {
		t.Fatalf("hash %q %v", h, err)
	}
	h2, _ := hashPassword("a long enough password", passwordCost)
	if h == h2 {
		t.Error("two hashes of one password are the same: no salt")
	}
	if !verifyPassword(h, "a long enough password") || verifyPassword(h, "a long enough passworD") || verifyPassword(h, "") {
		t.Error("verify")
	}
	for _, bad := range []string{"", "plain", "$argon2id$v=19$m=8,t=1,p=1$AAAA$AAAA", "$argon2id$v=19$m=99999999,t=1,p=1$" + strings.Repeat("A", 22) + "$" + strings.Repeat("A", 43),
		"$argon2i$v=19$m=8,t=1,p=1$x$y"} {
		if verifyPassword(bad, "x") {
			t.Errorf("%q verified", bad)
		}
	}
	file := filepath.Join(t.TempDir(), "sub", "password")
	if _, err := setPassword(file, "short"); err == nil {
		t.Error("a short password was taken")
	}
	if _, err := setPassword(file, strings.Repeat("x", maxPassword+1)); err == nil {
		t.Error("a password over the byte limit was taken")
	}
	if _, err := setPassword(file, "a long enough password"); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(file)
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("the password file: %v %v", fi, err)
	}
	if b, _ := os.ReadFile(file); strings.Contains(string(b), "a long enough password") {
		t.Error("the password is in the file")
	}
}

func TestLogin(t *testing.T) {
	l := withPassword(t)
	// Nothing opens without a session, but the page that signs in and its style sheets: a page leads there with a way
	// back, a form without.
	rec := l.do("GET", "/feeds?x=1", nil, "")
	if rec.Code != 303 || rec.Header().Get("Location") != "/login?next=%2Ffeeds%3Fx%3D1" {
		t.Errorf("the feeds: %d %q", rec.Code, rec.Header().Get("Location"))
	}
	for _, p := range []string{"/", "/favorites", "/search?q=a", "/settings", "/feeds/1", "/music", "/music/x", "/read/1", "/logo",
		"/img/1/x", "/feeds.opml", "/favorites.rss"} {
		if rec := l.do("GET", p, nil, ""); rec.Code != 303 || !strings.HasPrefix(rec.Header().Get("Location"), "/login?next=") {
			t.Errorf("%s: %d %q", p, rec.Code, rec.Header().Get("Location"))
		}
	}
	for _, p := range []string{"/refresh", "/feeds/add", "/feeds/import", "/favorites/1", "/settings/theme", "/settings/logo", "/read-all"} {
		if rec := l.do("POST", p, url.Values{"x": {"y"}}, ""); rec.Code != 303 || rec.Header().Get("Location") != "/login" {
			t.Errorf("POST %s: %d %q", p, rec.Code, rec.Header().Get("Location"))
		}
	}
	for _, p := range []string{"/static/style.css", "/static/manifest.json", "/static/favicon.png", "/favicon.ico"} {
		if rec := l.do("GET", p, nil, ""); rec.Code != 200 {
			t.Errorf("%s: %d", p, rec.Code)
		}
	}
	rec = l.do("GET", "/login?next=%2Ffeeds", nil, "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `type="password"`) || rec.Header().Get("Cache-Control") != "no-store" ||
		!strings.Contains(rec.Body.String(), `name="next" value="/feeds"`) || !strings.Contains(rec.Body.String(), "<title>Cahier › Sign in</title>") {
		t.Errorf("the sign-in page: %d %q", rec.Code, rec.Header().Get("Cache-Control"))
	}
	// A wrong password gets no cookie and no hint.
	rec = l.do("POST", "/login", url.Values{"password": {"not the password"}}, "")
	if rec.Code != 401 || len(rec.Result().Cookies()) != 0 || !strings.Contains(html.UnescapeString(rec.Body.String()), "That isn't the password.") ||
		rec.Result().Header.Get("Content-Type") != "text/html; charset=utf-8" {
		t.Errorf("a wrong password: %d %v", rec.Code, rec.Result().Cookies())
	}
	// The right one: a cookie that scripts cannot read, and the way on; only the cookie's hash is stored.
	rec = l.do("POST", "/login", url.Values{"password": {testPassword}, "next": {"/favorites?before=1-2"}}, "")
	if rec.Code != 303 || rec.Header().Get("Location") != "/favorites?before=1-2" {
		t.Fatalf("signing in: %d %q", rec.Code, rec.Header().Get("Location"))
	}
	c := cookieNamed(rec, cookieName)
	if c == nil || !c.HttpOnly || c.SameSite != http.SameSiteLaxMode || c.Secure || c.Path != "/" || len(c.Value) < 40 || c.MaxAge != int(sessionMax/time.Second) {
		t.Fatalf("the cookie: %+v", c)
	}
	b, err := os.ReadFile(l.w.auth.ss.file)
	if err != nil || strings.Contains(string(b), c.Value) || !strings.Contains(string(b), sessionID(c.Value)) {
		t.Errorf("the session as stored: %s %v", b, err)
	}
	if rec := l.do("GET", "/", nil, "", c); rec.Code != 200 {
		t.Errorf("All signed in: %d", rec.Code)
	}
	if rec := l.do("GET", "/login", nil, "", c); rec.Code != 303 || rec.Header().Get("Location") != "/" {
		t.Errorf("the sign-in page signed in: %d", rec.Code)
	}
	if rec := l.do("GET", "/settings", nil, "", c); !strings.Contains(rec.Body.String(), "Signing in takes a password") || !strings.Contains(rec.Body.String(), "1 browser signed in") {
		t.Errorf("settings: %s", rec.Body.String())
	}
	// The card reads: the text, then signing out, then the password form.
	page := l.do("GET", "/settings", nil, "", c).Body.String()
	text, out, form := strings.Index(page, "Signing in takes a password"), strings.Index(page, "Sign out everywhere"), strings.Index(page, `action="/settings/password"`)
	if text < 0 || text >= out || out >= form {
		t.Errorf("Security card out of order: text %d, Sign out everywhere %d, password form %d", text, out, form)
	}
	// A forged or an old cookie is nothing.
	if rec := l.do("GET", "/", nil, "", &http.Cookie{Name: cookieName, Value: "forged"}); rec.Code != 303 {
		t.Errorf("a forged cookie: %d", rec.Code)
	}
	// A way on that leads elsewhere is not followed.
	for _, next := range []string{"//evil.example/x", "https://evil.example", "/\\evil.example", "/\t/evil.example"} {
		rec = l.do("POST", "/login", url.Values{"password": {testPassword}, "next": {next}}, "")
		if rec.Code != 303 || rec.Header().Get("Location") != "/" {
			t.Errorf("an open redirect through %q: %d %q", next, rec.Code, rec.Header().Get("Location"))
		}
	}
	// A form from another site is refused before anything is read.
	req := httptest.NewRequest("POST", "/login", strings.NewReader("password="+testPassword))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	req.Host = "127.0.0.1:8792"
	rec = httptest.NewRecorder()
	l.h.ServeHTTP(rec, req)
	if rec.Code != 403 {
		t.Errorf("a cross-site sign-in: %d", rec.Code)
	}
	// Signing out ends this session only; signing out everywhere ends all.
	other := l.signIn("")
	rec = l.do("POST", "/logout", url.Values{}, "", other)
	if rec.Code != 303 || rec.Header().Get("Location") != "/login" {
		t.Fatalf("logout: %d", rec.Code)
	}
	if l.do("GET", "/", nil, "", other).Code != 303 || l.do("GET", "/", nil, "", c).Code != 200 {
		t.Error("logout ended the wrong session")
	}
	l.do("POST", "/logout", url.Values{"all": {"1"}}, "", c)
	if l.do("GET", "/", nil, "", c).Code != 303 {
		t.Error("still signed in after signing out everywhere")
	}
	// A new password ends what the old one began.
	c = l.signIn("")
	old, err := os.Stat(l.file)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := setPassword(l.file, "another long password"); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(l.file, old.ModTime(), old.ModTime()); err != nil {
		t.Fatal(err)
	}
	l.clock = l.clock.Add(fileLook) // set from outside, as by courant passwd: seen once the file is looked at again
	if l.do("GET", "/", nil, "", c).Code != 303 {
		t.Error("a session outlived its password")
	}
	if rec := l.do("POST", "/login", url.Values{"password": {testPassword}}, ""); rec.Code != 401 {
		t.Errorf("the old password: %d", rec.Code)
	}
}

func TestPasswordFileErrorsDoNotReopenSetup(t *testing.T) {
	l := withPassword(t)
	c := l.signIn("")
	assertClosed := func() {
		t.Helper()
		for _, path := range []string{"/", "/login", "/setup"} {
			rec := l.do(http.MethodGet, path, nil, "", c)
			if rec.Code != http.StatusInternalServerError || rec.Result().Header.Get("Cache-Control") != "no-store" {
				t.Errorf("%s: got %d %v, want non-cacheable server error", path, rec.Code, rec.Result().Header)
			}
		}
	}
	if err := os.Remove(l.file); err != nil {
		t.Fatal(err)
	}
	l.clock = l.clock.Add(fileLook)
	assertClosed()
	if err := os.WriteFile(l.file, []byte("not an Argon2id hash\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	assertClosed()
}

func TestUnreadablePasswordFileClosesExistingSession(t *testing.T) {
	l := withPassword(t)
	c := l.signIn("")
	if err := os.Chmod(l.file, 0); err != nil {
		t.Fatal(err)
	}
	if f, err := os.Open(l.file); err == nil {
		f.Close()
		t.Skip("the process can read the password file without permission bits")
	} else if !errors.Is(err, fs.ErrPermission) {
		t.Fatal(err)
	}
	l.clock = l.clock.Add(fileLook)

	rec := l.do(http.MethodGet, "/", nil, "", c)
	if rec.Code != http.StatusInternalServerError || rec.Result().Header.Get("Cache-Control") != "no-store" {
		t.Errorf("unreadable password file: got %d %v, want non-cacheable server error", rec.Code, rec.Result().Header)
	}
	if err := os.Chmod(l.file, 0o600); err != nil {
		t.Fatal(err)
	}
	if rec := l.do(http.MethodGet, "/", nil, "", c); rec.Code != http.StatusOK {
		t.Errorf("readable password file: got %d, want 200", rec.Code)
	}
}

// TestPasswordFileLook checks that the password file is looked at once a second at most, not at every request, also
// after a look that found it as it was: a password set from outside (courant passwd) counts once fileLook has passed.
// One changed in Settings counts at once, so the session that starts is good from its first page.
func TestPasswordFileLook(t *testing.T) {
	l := withPassword(t)
	c := l.signIn("")
	l.clock = l.clock.Add(fileLook)
	if l.do("GET", "/", nil, "", c).Code != 200 { // looked at, as it was: good for another fileLook
		t.Fatal("signed out by a password file that didn't change")
	}
	if _, err := setPassword(l.file, "another long password"); err != nil {
		t.Fatal(err)
	}
	if l.do("GET", "/", nil, "", c).Code != 200 {
		t.Error("the password file was read again within fileLook")
	}
	l.clock = l.clock.Add(fileLook)
	if l.do("GET", "/", nil, "", c).Code != 303 {
		t.Error("a password set from outside didn't count once fileLook had passed")
	}
	c = cookieNamed(l.do("POST", "/login", url.Values{"password": {"another long password"}, "next": {"/"}}, ""), cookieName)
	if c == nil {
		t.Fatal("no session with the password set from outside")
	}
	rec := l.do("POST", "/settings/password", url.Values{"current": {"another long password"},
		"password": {"a third long password"}, "again": {"a third long password"}}, "", c)
	if c = cookieNamed(rec, cookieName); c == nil {
		t.Fatalf("changing the password in Settings: %d, no new session", rec.Code)
	}
	if code := l.do("GET", "/", nil, "", c).Code; code != 200 {
		t.Errorf("the session a change in Settings started: %d on its first page, want 200", code)
	}
}

// TestPasswordLookedAtNow checks that signing in and Change password read the password file at once (look), not once
// fileLook has passed: right after courant passwd, the old password doesn't sign in, and a browser the new one ended
// can't change it back. A look that fails there leaves no password to rely on for the pages either.
func TestPasswordLookedAtNow(t *testing.T) {
	outside := func(t *testing.T) (*lockedWeb, *http.Cookie) {
		l := withPassword(t)
		c := l.signIn("")
		if _, err := setPassword(l.file, "another long password"); err != nil {
			t.Fatal(err)
		}
		return l, c
	}
	t.Run("sign in", func(t *testing.T) {
		l, _ := outside(t)
		if code := l.do("POST", "/login", url.Values{"password": {testPassword}}, "").Code; code != http.StatusUnauthorized {
			t.Errorf("signing in with the old password within fileLook: %d, want 401", code)
		}
	})
	t.Run("change", func(t *testing.T) {
		l, c := outside(t)
		rec := l.do("POST", "/settings/password", url.Values{"current": {testPassword}, "password": {"a third long password"},
			"again": {"a third long password"}}, "", c)
		if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/login" {
			t.Errorf("Change password from an ended session: %d to %q, want the sign-in", rec.Code, rec.Header().Get("Location"))
		}
		if cookieNamed(l.do("POST", "/login", url.Values{"password": {"another long password"}, "next": {"/"}}, ""), cookieName) == nil {
			t.Error("the password set from outside was changed back")
		}
	})
	t.Run("failed look", func(t *testing.T) {
		l, _ := outside(t)
		c := cookieNamed(l.do("POST", "/login", url.Values{"password": {"another long password"}, "next": {"/"}}, ""), cookieName)
		if c == nil {
			t.Fatal("the password set from outside doesn't sign in")
		}
		if err := os.Chmod(l.file, 0); err != nil {
			t.Fatal(err)
		}
		if f, err := os.Open(l.file); err == nil {
			f.Close()
			t.Skip("the process can read the password file without permission bits")
		}
		if code := l.do("POST", "/login", url.Values{"password": {"another long password"}}, "").Code; code != http.StatusInternalServerError {
			t.Errorf("signing in with an unreadable password file: %d, want 500", code)
		}
		if code := l.do("GET", "/", nil, "", c).Code; code != http.StatusInternalServerError {
			t.Errorf("a page after a failed look, within fileLook: %d, want 500", code)
		}
	})
}

// TestSessionWithoutRequestContext checks that the session look-up doesn't watch the request's context (sessionValid),
// which had database/sql and the driver start a goroutine each on every request: one already canceled is judged by
// its session as any other.
func TestSessionWithoutRequestContext(t *testing.T) {
	l := withPassword(t)
	c := l.signIn("")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	r := httptest.NewRequest("GET", "/", nil).WithContext(ctx)
	r.Host = "127.0.0.1:8792"
	r.AddCookie(c)
	rec := httptest.NewRecorder()
	l.h.ServeHTTP(rec, r)
	if rec.Code != 200 {
		t.Errorf("a canceled request with its session: %d, want 200", rec.Code)
	}
}

func TestSecureSessionBehindProxy(t *testing.T) {
	l := withPassword(t)
	l.w.secureCookies = true
	c := l.signIn("")
	if !c.Secure {
		t.Error("session cookie is not Secure behind the HTTPS proxy")
	}
	rec := l.do(http.MethodPost, "/logout", url.Values{}, "", c)
	for _, clear := range rec.Result().Cookies() {
		if clear.Name == cookieName && clear.Secure && clear.MaxAge < 0 {
			return
		}
	}
	t.Error("logout did not clear the Secure session cookie")
}

// TestSecureChoicesBehindProxy: behind the HTTPS proxy (-secure-cookies) every cookie Cahier sets is Secure, the
// device's choices and the articles kept on show too, over plain HTTP from the proxy; and the same, forgotten.
func TestSecureChoicesBehindProxy(t *testing.T) {
	for _, secure := range []bool{false, true} {
		l := withPassword(t)
		l.w.secureCookies = secure
		c := l.signIn("")
		for _, ask := range []struct {
			path string
			form url.Values
		}{
			{"/settings/theme", url.Values{"theme": {"dark"}}},
			{"/settings/theme", url.Values{"theme": {"system"}}}, // forgotten: the cookie that clears is Secure as well
			{"/settings/view", url.Values{"view": {"list"}}},
		} {
			path, form := ask.path, ask.form
			rec := l.do(http.MethodPost, path, form, "", c)
			cookies := rec.Result().Cookies()
			if len(cookies) == 0 {
				t.Errorf("secure %v, %s %v: no cookie set", secure, path, form)
			}
			for _, got := range cookies {
				if got.Secure != secure {
					t.Errorf("secure %v, %s %v: cookie %s has Secure %v", secure, path, form, got.Name, got.Secure)
				}
			}
		}
	}
}

func TestSessionTime(t *testing.T) {
	l := withPassword(t)
	c := l.signIn("")
	// Used now and then, it goes on until the most it may last; left alone it ends sooner.
	for day := 20; day <= 80; day += 20 {
		l.clock = l.clock.Add(20 * 24 * time.Hour)
		if l.do("GET", "/", nil, "", c).Code != 200 {
			t.Fatalf("the session ended at day %d", day)
		}
	}
	l.clock = l.clock.Add(11 * 24 * time.Hour) // day 91
	if l.do("GET", "/", nil, "", c).Code != 303 {
		t.Error("a session outlived 90 days")
	}
	c = l.signIn("")
	l.clock = l.clock.Add(31 * 24 * time.Hour)
	if l.do("GET", "/", nil, "", c).Code != 303 {
		t.Error("a session outlived 30 idle days")
	}
	// What has run out is deleted at the next sign-in.
	l.signIn("")
	l.w.auth.ss.mu.Lock()
	n := len(l.w.auth.ss.m)
	l.w.auth.ss.mu.Unlock()
	if n != 1 {
		t.Errorf("%d sessions are kept", n)
	}
}

// TestFailedSessionWritePreservesSessions: a sign-in or sign-out the file can't keep changes nothing, so a restart
// brings back what the browsers were told.
func TestFailedSessionWritePreservesSessions(t *testing.T) {
	file := filepath.Join(t.TempDir(), "sessions.json")
	s, err := openSessions(file)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	token, err := s.newSession("pw", "", now)
	if err != nil {
		t.Fatal(err)
	}
	s.file = filepath.Join(file, "unwritable")
	if err := s.end(token); err == nil || !s.valid(token, "pw", now) {
		t.Fatal("failed sign-out removed a live session")
	}
	if err := s.endAll(); err == nil || !s.valid(token, "pw", now) {
		t.Fatal("failed sign-out everywhere removed a live session")
	}
	if _, err := s.newSession("pw", "", now); err == nil || s.count("pw", now) != 1 {
		t.Fatal("failed sign-in changed the session count")
	}
}

func TestLoginThrottle(t *testing.T) {
	l := withPassword(t)
	wrong := url.Values{"password": {"wrong wrong wrong"}}
	// Three wrong tries cost nothing but the hash; each one after doubles the wait.
	for i := range 4 {
		if rec := l.do("POST", "/login", wrong, "10.0.0.1"); rec.Code != 401 {
			t.Fatalf("try %d: %d", i+1, rec.Code)
		}
	}
	rec := l.do("POST", "/login", url.Values{"password": {testPassword}}, "10.0.0.1")
	if rec.Code != 429 || rec.Header().Get("Retry-After") != "2" || !strings.Contains(rec.Body.String(), "Too many wrong passwords") {
		t.Fatalf("blocked: %d %q", rec.Code, rec.Header().Get("Retry-After"))
	}
	// The right password does not get through while the wait lasts; another address is not held up.
	if rec := l.do("POST", "/login", url.Values{"password": {testPassword}}, "10.0.0.2"); rec.Code != 303 {
		t.Errorf("another address: %d", rec.Code)
	}
	l.clock = l.clock.Add(2 * time.Second)
	if rec := l.do("POST", "/login", wrong, "10.0.0.1"); rec.Code != 401 {
		t.Errorf("after the wait: %d", rec.Code)
	}
	if rec := l.do("POST", "/login", wrong, "10.0.0.1"); rec.Code != 429 || rec.Header().Get("Retry-After") != "3" {
		t.Errorf("the wait doubles: %d %q", rec.Code, rec.Header().Get("Retry-After"))
	}
	// A success clears the address's record; the wait never passes a quarter hour.
	l.clock = l.clock.Add(time.Hour)
	if rec := l.do("POST", "/login", url.Values{"password": {testPassword}}, "10.0.0.1"); rec.Code != 303 {
		t.Errorf("an hour later: %d", rec.Code)
	}
	for range 40 {
		l.w.auth.failed("10.0.0.9")
		l.clock = l.clock.Add(time.Second)
	}
	if d := l.w.auth.wait("10.0.0.9"); d < 14*time.Minute || d > 15*time.Minute {
		t.Errorf("the longest wait: %v", d)
	}
	l.clock = l.clock.Add(16 * time.Minute)
	// Many addresses together: after thirty wrong tries in ten minutes nobody tries.
	l.clock = l.clock.Add(time.Hour)
	for i := range failAll {
		l.w.auth.failed("172.16.0." + string(rune('a'+i%26)) + string(rune('a'+i/26)))
	}
	if rec := l.do("POST", "/login", url.Values{"password": {testPassword}}, "10.1.1.1"); rec.Code != 429 {
		t.Errorf("a flood: %d", rec.Code)
	}
	l.clock = l.clock.Add(failWindow + time.Second)
	if rec := l.do("POST", "/login", url.Values{"password": {testPassword}}, "10.1.1.1"); rec.Code != 303 {
		t.Errorf("after the flood: %d", rec.Code)
	}
}

// A crowd of wrong guesses sent at once, before any of them is on record, is not a way round the count of wrong tries,
// and not a way to take the memory of the machine: each check of a password takes 32 MB, so only verifySlots go on at once.
func TestPasswordChecksAreFew(t *testing.T) {
	a := newAuth(filepath.Join(t.TempDir(), "password"), nil)
	h, err := hashPassword("a long enough password", argonCost{4, 8 << 10, 1}) // slow enough that the tries overlap
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	start := make(chan struct{})
	var mu sync.Mutex
	var checked, busy int
	for range 50 {
		wg.Go(func() {
			<-start
			ok, b, _ := a.verify("192.0.2.1", h, "wrong wrong wrong")
			mu.Lock()
			defer mu.Unlock()
			if ok {
				t.Error("a wrong password was taken")
			}
			if b {
				busy++
			} else {
				checked++
			}
		})
	}
	close(start)
	wg.Wait()
	if checked < 1 || checked > 10 || checked+busy != 50 {
		t.Errorf("50 tries at once: %d checked, %d turned away", checked, busy)
	}
	if ok, b, _ := a.verify("192.0.2.1", h, "a long enough password"); !ok || b {
		t.Errorf("the right password afterwards: ok %v busy %v", ok, b)
	}
}

// Turned away is not counted as wrong: the page says to try again, and nothing is on record against the address.
func TestBusyIsNotAWrongTry(t *testing.T) {
	l := withPassword(t)
	for range verifySlots {
		l.w.auth.slots <- struct{}{}
	}
	rec := l.do("POST", "/login", url.Values{"password": {testPassword}}, "10.0.0.5")
	if rec.Code != 503 || rec.Header().Get("Retry-After") == "" || !strings.Contains(rec.Body.String(), "Try again in a moment") {
		t.Fatalf("busy: %d %q", rec.Code, rec.Header().Get("Retry-After"))
	}
	if n := len(l.w.auth.fails); n != 0 || len(l.w.auth.all) != 0 {
		t.Errorf("a try that was turned away is on record: %d %d", n, len(l.w.auth.all))
	}
	for range verifySlots {
		<-l.w.auth.slots
	}
	if rec := l.do("POST", "/login", url.Values{"password": {testPassword}}, "10.0.0.5"); rec.Code != 303 {
		t.Errorf("the owner, once the checks are done: %d", rec.Code)
	}
}

func (l *lockedWeb) setupForm(token, pw, again, ip string) *httptest.ResponseRecorder {
	return l.do("POST", "/setup", url.Values{"token": {token}, "password": {pw}, "again": {again}}, ip)
}

func TestSetup(t *testing.T) {
	l := newLockedWeb(t)
	token := l.w.auth.setup
	if len(token) != 32 {
		t.Fatalf("the setup code: %q", token)
	}
	// Until it is set up, Cahier shows nothing but the setup page and its style: every page, form and the sign-in lead there.
	for _, p := range []string{"/", "/favorites", "/feeds", "/settings", "/music", "/login", "/read/1"} {
		if rec := l.do("GET", p, nil, ""); rec.Code != 303 || rec.Header().Get("Location") != "/setup" {
			t.Errorf("%s: %d %q", p, rec.Code, rec.Header().Get("Location"))
		}
	}
	for _, p := range []string{"/refresh", "/feeds/add", "/settings/theme", "/logout", "/login"} {
		if rec := l.do("POST", p, url.Values{"x": {"y"}}, ""); rec.Code != 303 || rec.Header().Get("Location") != "/setup" {
			t.Errorf("POST %s: %d %q", p, rec.Code, rec.Header().Get("Location"))
		}
	}
	if rec := l.do("GET", "/static/style.css", nil, ""); rec.Code != 200 {
		t.Errorf("the style sheet: %d", rec.Code)
	}
	rec := l.do("GET", "/setup?token="+token, nil, "")
	body := rec.Body.String()
	if rec.Code != 200 || rec.Header().Get("Cache-Control") != "no-store" || !strings.Contains(body, `value="`+token+`"`) ||
		!strings.Contains(body, `name="again"`) || !strings.Contains(body, "<title>Cahier › Set up</title>") {
		t.Errorf("the setup page: %d %q", rec.Code, rec.Header().Get("Cache-Control"))
	}
	// A wrong code sets nothing, and the tries are counted.
	for range 4 {
		if r := l.setupForm("not the code", testPassword, testPassword, "10.0.0.1"); r.Code != 403 ||
			!strings.Contains(html.UnescapeString(r.Body.String()), "That isn't the setup code.") || r.Result().Header.Get("Content-Type") != "text/html; charset=utf-8" {
			t.Fatalf("a wrong code: %d", r.Code)
		}
	}
	if r := l.setupForm(token, testPassword, testPassword, "10.0.0.1"); r.Code != 429 {
		t.Errorf("after four wrong codes: %d", r.Code)
	}
	if _, err := os.Stat(l.file); err == nil {
		t.Fatal("a password was set with a wrong code")
	}
	// The right code with a bad password sets nothing either.
	if r := l.setupForm(token, testPassword, "something else entirely", "10.0.0.2"); r.Code != 422 || !strings.Contains(html.UnescapeString(r.Body.String()), "aren't the same") {
		t.Errorf("a mismatch: %d", r.Code)
	}
	if r := l.setupForm(token, "short", "short", "10.0.0.2"); r.Code != 422 || !strings.Contains(r.Body.String(), "at least 12") {
		t.Errorf("a short password: %d", r.Code)
	}
	if _, err := os.Stat(l.file); err == nil {
		t.Fatal("a password was set that should not be")
	}
	// All right: the password, and this browser signed in, on Settings, which says so.
	r := l.setupForm(token, testPassword, testPassword, "10.0.0.2")
	if r.Code != 303 || r.Header().Get("Location") != "/settings?pw=set#security" {
		t.Fatalf("setting up: %d %q\n%s", r.Code, r.Header().Get("Location"), r.Body.String())
	}
	c := cookieNamed(r, cookieName)
	if c == nil || !c.HttpOnly {
		t.Fatalf("no session: %+v", c)
	}
	if b, _ := os.ReadFile(l.file); !verifyPassword(strings.TrimSpace(string(b)), testPassword) {
		t.Error("the password is not what was typed")
	}
	if rec := l.do("GET", "/", nil, "", c); rec.Code != 200 {
		t.Errorf("signed in after setup: %d", rec.Code)
	}
	if page := l.do("GET", "/settings?pw=set", nil, "", c).Body.String(); !strings.Contains(page, "Password set. This browser is signed in.") {
		t.Error("settings does not say the password is set")
	}
	// The setup is over: the page leads to the sign-in, and the code does nothing more.
	if rec := l.do("GET", "/setup?token="+token, nil, ""); rec.Code != 303 || rec.Header().Get("Location") != "/login" {
		t.Errorf("the setup page after setup: %d %q", rec.Code, rec.Header().Get("Location"))
	}
	if r := l.setupForm(token, "another long password", "another long password", "10.0.0.3"); r.Code != 303 || r.Header().Get("Location") != "/login" {
		t.Errorf("setting up twice: %d", r.Code)
	}
	if b, _ := os.ReadFile(l.file); !verifyPassword(strings.TrimSpace(string(b)), testPassword) {
		t.Error("the password was replaced through the setup page")
	}
}

func TestChangePassword(t *testing.T) {
	l := withPassword(t)
	c, other := l.signIn(""), l.signIn("")
	who := c // the browser that changes it: after the change, with its new session
	change := func(cur, pw, again, ip string) string {
		t.Helper()
		rec := l.do("POST", "/settings/password", url.Values{"back": {"/settings"}, "current": {cur}, "password": {pw}, "again": {again}}, ip, who)
		if rec.Code != 303 || !strings.HasPrefix(rec.Header().Get("Location"), "/settings?") {
			t.Fatalf("change: %d %q", rec.Code, rec.Header().Get("Location"))
		}
		to, err := url.Parse(rec.Header().Get("Location"))
		if err != nil || to.Fragment != "security" {
			t.Fatalf("change did not return to Security: %q", rec.Header().Get("Location"))
		}
		return to.RequestURI()
	}
	for _, tc := range []struct{ cur, pw, again, want, said string }{
		{"wrong password here", "a new long password", "a new long password", "/settings?pw=wrong", "That isn't the current password."},
		{testPassword, "a new long password", "something else here", "/settings?pw=mismatch", "aren't the same"},
		{testPassword, "short", "short", "/settings?pw=short", "at least 12"},
	} {
		to := change(tc.cur, tc.pw, tc.again, "10.0.0.7")
		if to != tc.want {
			t.Errorf("%q: sent to %q", tc.want, to)
		}
		if page := l.do("GET", to, nil, "", c).Body.String(); !strings.Contains(html.UnescapeString(page), tc.said) || !strings.Contains(page, `name="back" value="/settings"`) {
			t.Errorf("settings after %q lacks %q, or still carries it in its forms", tc.want, tc.said)
		}
	}
	if b, _ := os.ReadFile(l.file); !verifyPassword(strings.TrimSpace(string(b)), testPassword) {
		t.Fatal("the password changed on a bad form")
	}
	rec := l.do("POST", "/settings/password", url.Values{"current": {testPassword}, "password": {"a new long password"}, "again": {"a new long password"}}, "10.0.0.8", c)
	fresh := cookieNamed(rec, cookieName)
	if rec.Code != 303 || rec.Header().Get("Location") != "/settings?pw=changed#security" || fresh == nil {
		t.Fatalf("changed: %d %q %v", rec.Code, rec.Header().Get("Location"), fresh)
	}
	if page := l.do("GET", "/settings?pw=changed", nil, "", fresh).Body.String(); !strings.Contains(page, "Password changed. Other browsers have to sign in again.") ||
		!strings.Contains(page, "1 browser signed in") {
		t.Error("settings does not say it was changed")
	}
	if l.do("GET", "/", nil, "", fresh).Code != 200 {
		t.Error("this browser was signed out by its own change")
	}
	if l.do("GET", "/", nil, "", other).Code != 303 || l.do("GET", "/", nil, "", c).Code != 303 {
		t.Error("a session made with the old password lives")
	}
	who = fresh
	if rec := l.do("POST", "/login", url.Values{"password": {testPassword}}, "10.0.0.9"); rec.Code != 401 {
		t.Errorf("the old password: %d", rec.Code)
	}
	if rec := l.do("POST", "/login", url.Values{"password": {"a new long password"}}, "10.0.0.9"); rec.Code != 303 {
		t.Errorf("the new password: %d", rec.Code)
	}
	// Wrong again and again, the change waits too, and says for how long.
	for range 4 {
		change("wrong password here", "x", "x", "10.0.0.20")
	}
	if to := change("a new long password", "yet another long one", "yet another long one", "10.0.0.20"); !strings.Contains(to, "pw=wait") {
		t.Errorf("a change while waiting: %q", to)
	}
	if page := l.do("GET", "/settings?pw=wait&n=5", nil, "", fresh).Body.String(); !strings.Contains(page, "Too many wrong passwords. Try again in 5 seconds.") {
		t.Error("settings does not say how long to wait")
	}
}

// A notebook named like one of the login's addresses does not take it over: notebooks live under /f/.
func TestLoginAddressesAreReserved(t *testing.T) {
	l := withPassword(t)
	for _, name := range []string{"login", "logout", "setup"} {
		if _, err := l.w.v.mkdir("", name); err != nil {
			t.Fatal(err)
		}
	}
	if rec := l.do("GET", "/login", nil, ""); rec.Code != 200 || !strings.Contains(rec.Body.String(), `name="password"`) {
		t.Errorf("/login with a notebook named login: %d", rec.Code)
	}
	c := l.signIn("")
	if rec := l.do("GET", "/f/login", nil, "", c); rec.Code != 200 {
		t.Errorf("the notebook login: %d", rec.Code)
	}
}

// Cahier has no script but a list of cards', a note's page's and the editor's: the sign-in and the setup are plain
// forms, the policy forbids scripts on every other page, and no page's markup has an inline script, an event handler
// or a javascript: address; a list and a note's page load only share.js, the editor's only its own bundle.
func TestNoScript(t *testing.T) {
	l := withPassword(t)
	c := l.signIn("")
	for _, p := range []string{"/login", "/", "/settings", "/notebooks", "/todo", "/due", "/trash"} {
		rec := l.do("GET", p, nil, "", c)
		if p == "/login" {
			rec = l.do("GET", p, nil, "")
		}
		if got := rec.Header().Get("Content-Security-Policy"); !strings.Contains(got, "script-src 'none'") {
			t.Errorf("%s: the policy is %q", p, got)
		}
	}
	setup := newLockedWeb(t)
	if got := setup.do("GET", "/setup", nil, "").Header().Get("Content-Security-Policy"); !strings.Contains(got, "script-src 'none'") {
		t.Errorf("/setup: the policy is %q", got)
	}
	handler := regexp.MustCompile(`(?i)<script(?: src="/static/editor\.js[^"]*" data-markdown="/static/markdown\.js[^"]*" data-nonce="[^"]*" defer></script>| src="/static/share\.js[^"]*" defer></script>)?|\son[a-z]+\s*=|javascript:`)
	err := fs.WalkDir(webFS, "web", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".html") {
			return err
		}
		b, err := fs.ReadFile(webFS, path)
		for _, m := range handler.FindAll(b, -1) {
			if !(path == "web/edit.html" && strings.Contains(string(m), "editor.js")) &&
				!((path == "web/note.html" || path == "web/index.html") && strings.Contains(string(m), "share.js")) {
				t.Errorf("%s has %q", path, m)
			}
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestPasswdCommand(t *testing.T) {
	cheap(t)
	dir := t.TempDir()
	in, err := os.CreateTemp(dir, "in")
	if err != nil {
		t.Fatal(err)
	}
	in.WriteString("a long enough password\n")
	in.Seek(0, 0)
	file := filepath.Join(dir, "password")
	var out strings.Builder
	if err := cmdPasswd([]string{"-password", file}, in, &out); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(file); !verifyPassword(strings.TrimSpace(string(b)), "a long enough password") {
		t.Error("the password is not what was sent")
	}
	if !strings.Contains(out.String(), "Password set") {
		t.Errorf("the command said %q", out.String())
	}
	in.Seek(0, 0)
	in.Truncate(0)
	in.WriteString("short\n")
	in.Seek(0, 0)
	if err := cmdPasswd([]string{"-password", file}, in, &out); err == nil {
		t.Error("a short password was taken")
	}
	// -data alone puts the file in the data folder, where Cahier looks for it.
	in.Seek(0, 0)
	in.Truncate(0)
	in.WriteString("another long password\n")
	in.Seek(0, 0)
	if err := cmdPasswd([]string{"-data", filepath.Join(dir, "sub")}, in, &out); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "sub", "password")); !verifyPassword(strings.TrimSpace(string(b)), "another long password") {
		t.Error("-data did not put the password in the data folder")
	}
}

// The header's Search, Sort and View are one capsule, as in Courant; New note and the gear are circles of their own, before
// it and after it. The open search stays in the capsule, lit.
func TestHeaderCapsule(t *testing.T) {
	l := withPassword(t)
	c := l.signIn("")
	at := func(s, sub string) int { return strings.Index(s, sub) }
	for _, p := range []string{"/", "/search?q=moog"} {
		page := l.do("GET", p, nil, "", c).Body.String()
		open := at(page, `<div class="capsule">`)
		if open < 0 {
			t.Fatalf("%s: no capsule in the header", p)
		}
		capsule := page[open:]
		capsule = capsule[:at(capsule, "</div>")]
		search, sort, view := at(capsule, `accesskey="s"`), at(capsule, `class="icon sorter wide" popovertarget="sort"`), at(capsule, `aria-label="Show as `)
		if search < 0 || sort < search || view < sort || strings.Count(capsule, `class="icon`) != 3 {
			t.Errorf("%s: the capsule is not Search, Sort, then View:\n%s", p, capsule)
		}
		if add := at(page, `action="/new"`); add < 0 || add > open {
			t.Errorf("%s: New note is not a circle of its own before the capsule", p)
		}
		rest := page[open+len(capsule):] // the sidebar's Settings is before the header; the gear is in it, after the capsule
		if gear := at(rest, `accesskey=","`); gear < 0 || gear > at(rest, "</header>") {
			t.Errorf("%s: the gear is not a circle of its own after the capsule", p)
		}
		if lit := strings.Contains(capsule, `class="icon on"`); lit != (p != "/") {
			t.Errorf("%s: the open search is lit in the capsule: %v", p, lit)
		}
	}
	if page := l.do("GET", "/pinned", nil, "", c).Body.String(); !strings.Contains(page, `<div class="capsule">`) {
		t.Error("Pinned lost its capsule")
	}
	if page := l.do("GET", "/notebooks", nil, "", c).Body.String(); strings.Contains(page, "capsule") {
		t.Error("the Notebooks page has a capsule")
	}
	css, err := fs.ReadFile(webFS, "web/static/style.css")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(css), ".capsule { display: flex; align-items: center; border-radius: 999px; background: var(--panel); }") ||
		!strings.Contains(string(css), ".capsule .icon:not(.on) { background: none; }") {
		t.Error("the style sheet lacks the capsule")
	}
}

// TestGuardEscapedStatic checks that only a style sheet or picture passes signed out as /static/: an address that
// unescapes to one, as a folder's /static%2Fnews does, asks to sign in.
func TestGuardEscapedStatic(t *testing.T) {
	l := withPassword(t)
	if _, err := l.w.v.mkdir("", "static"); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"/f/static", "/static%2F..%2Fstatic-news", "/f/static%2Fx"} {
		if rec := l.do("GET", p, nil, ""); rec.Code != 303 || !strings.HasPrefix(rec.Header().Get("Location"), "/login?") {
			t.Errorf("%s: %d %q, want 303 to sign in", p, rec.Code, rec.Header().Get("Location"))
		}
	}
	if rec := l.do("GET", "/static/style.css", nil, ""); rec.Code != 200 {
		t.Errorf("the style sheet: %d", rec.Code)
	}
}

// TestPasswordFormsName checks that the setup, the sign-in and Change password each name the account, in a hidden
// field the server doesn't read, so a password manager keeps and fills the password under a name; also that signing
// in with it there works.
func TestPasswordFormsName(t *testing.T) {
	const field = `<input type="text" name="username" value="Cahier" autocomplete="username" hidden>`
	in := func(page, action string) bool {
		_, form, _ := strings.Cut(page, `action="`+action+`"`)
		form, _, _ = strings.Cut(form, "</form>")
		return strings.Contains(form, field)
	}
	l := newLockedWeb(t)
	if !in(l.do("GET", "/setup?token="+l.w.auth.setup, nil, "").Body.String(), "/setup") {
		t.Error("the setup's form doesn't name the account")
	}
	l = withPassword(t)
	if !in(l.do("GET", "/login", nil, "").Body.String(), "/login") {
		t.Error("the sign-in doesn't name the account")
	}
	rec := l.do("POST", "/login", url.Values{"username": {"Cahier"}, "password": {testPassword}, "next": {"/"}}, "10.0.0.9")
	if rec.Code != 303 || cookieNamed(rec, cookieName) == nil {
		t.Fatalf("signing in with the name: %d", rec.Code)
	}
	if !in(l.do("GET", "/settings", nil, "", cookieNamed(rec, cookieName)).Body.String(), "/settings/password") {
		t.Error("Change password doesn't name the account")
	}
}

// TestSignInFlood: one wrong password a second from fresh addresses, for an hour, never keeps an address that signed
// in before out. The flood takes the house's one try every failSlow while it lasts; a new address gets in failSlow
// after it stops.
func TestSignInFlood(t *testing.T) {
	l := withPassword(t)
	l.signIn("192.168.8.50") // the owner's phone, signed in before
	wrong := url.Values{"password": {"wrong wrong wrong"}}
	right := url.Values{"password": {testPassword}}
	owner, tries := 0, 0
	for sec := range 3600 {
		l.do("POST", "/login", wrong, "fd00::"+strconv.Itoa(sec+1))
		if sec%61 == 30 {
			tries++
			if l.do("POST", "/login", right, "192.168.8.50").Code == http.StatusSeeOther {
				owner++
			}
		}
		l.clock = l.clock.Add(time.Second)
	}
	if owner != tries {
		t.Errorf("the owner got in %d of %d tries", owner, tries)
	}
	l.clock = l.clock.Add(failSlow)
	if rec := l.do("POST", "/login", right, "192.168.8.77"); rec.Code != http.StatusSeeOther {
		t.Errorf("a new device %v after the flood: %d", failSlow, rec.Code)
	}
}

// TestFormHints: the setup form's hints belong to their fields, rather than to their names, and the sidebar's list
// names are no headings before the page's own.
func TestFormHints(t *testing.T) {
	l := newLockedWeb(t)
	page := l.do("GET", "/setup", nil, "").Body.String()
	for _, want := range []string{`<label for="token">`, `aria-describedby="token-hint"`, `id="token-hint"`, `<label for="password">`, `aria-describedby="password-hint"`, `id="password-hint"`} {
		if !strings.Contains(page, want) {
			t.Errorf("setup lacks %s", want)
		}
	}
	if strings.Contains(page, `<label class="field"><span>Setup code</span>`) {
		t.Error("the setup code's hint is still part of its name")
	}
	l = withPassword(t)
	page = l.do("GET", "/", nil, "", l.signIn("")).Body.String()
	if !strings.Contains(page, `<p class="lname">Notebooks</p>`) || strings.Contains(page, "<h2>Notebooks</h2>") {
		t.Error("the sidebar's list name is a heading")
	}
}

// TestSignInBurst: after a burst of wrong passwords that fills the house's limit, a new address waits failSlow after
// the last one, not until the burst has left the window.
func TestSignInBurst(t *testing.T) {
	l := withPassword(t)
	for i := range failAll {
		l.w.auth.failed("fd00::" + strconv.Itoa(i+1))
		l.clock = l.clock.Add(time.Second)
	}
	if d := l.w.auth.wait("192.168.8.77"); d <= 0 || d > failSlow {
		t.Errorf("right after the burst a new address waits %v, want up to %v", d, failSlow)
	}
	l.clock = l.clock.Add(failSlow)
	if d := l.w.auth.wait("192.168.8.77"); d != 0 {
		t.Errorf("%v after the burst a new address still waits %v", failSlow, d)
	}
}

// TestSignInFloodOldTry: a wrong try older than the flood's thirty doesn't open the house when it leaves the window:
// the wait is from the thirty, and the last of them.
func TestSignInFloodOldTry(t *testing.T) {
	l := withPassword(t)
	l.w.auth.failed("192.0.2.1")
	l.clock = l.clock.Add(failWindow - time.Second)
	for i := range failAll {
		l.w.auth.failed("fd00::" + strconv.Itoa(i+1))
	}
	if d := l.w.auth.wait("192.0.2.2"); d != failSlow {
		t.Errorf("the oldest try a second from leaving: wait %v, want %v", d, failSlow)
	}
	l.clock = l.clock.Add(2 * time.Second)
	if d := l.w.auth.wait("192.0.2.2"); d != failSlow-2*time.Second {
		t.Errorf("once it has left: wait %v, want %v", d, failSlow-2*time.Second)
	}
}

// TestSignInFloodOneTry: past failAll, the house's one try every failSlow is one, though two passwords can be checked at
// once: the address that takes it holds it, and the next new one waits failSlow.
func TestSignInFloodOneTry(t *testing.T) {
	l := withPassword(t)
	for i := range failAll {
		l.w.auth.failed("fd00::" + strconv.Itoa(i+1))
	}
	l.clock = l.clock.Add(failSlow)
	if d := l.w.auth.take("192.0.2.2"); d != 0 {
		t.Fatalf("the opening: wait %v", d)
	}
	if d := l.w.auth.wait("192.0.2.3"); d != failSlow {
		t.Errorf("a second address at the same opening: wait %v, want %v", d, failSlow)
	}
	l.clock = l.clock.Add(failSlow)
	if d := l.w.auth.wait("192.0.2.3"); d != 0 {
		t.Errorf("Cahier kept it out past the next opening: wait %v", d)
	}
}

// TestSignInRemembersAgain: an address that signs in again, with goodMost remembered, makes no room: none is forgotten.
func TestSignInRemembersAgain(t *testing.T) {
	l := withPassword(t)
	for i := range goodMost {
		l.w.auth.succeeded("192.0.2." + strconv.Itoa(i+1))
		l.clock = l.clock.Add(time.Second)
	}
	l.w.auth.succeeded("192.0.2.2")
	l.w.auth.mu.Lock()
	_, kept := l.w.auth.good["192.0.2.1"]
	n := len(l.w.auth.good)
	l.w.auth.mu.Unlock()
	if !kept || n != goodMost {
		t.Errorf("after a sign-in again: the oldest kept %v, %d remembered", kept, n)
	}
}

// TestSignInFloodBusy: past failAll, a sign-in turned away because two passwords are being checked hasn't used the
// house's one try: a second later, with the checks done, its password is checked.
func TestSignInFloodBusy(t *testing.T) {
	l := withPassword(t)
	for i := range failAll {
		l.w.auth.failed("fd00::" + strconv.Itoa(i+1))
	}
	l.clock = l.clock.Add(failSlow)
	for range verifySlots {
		l.w.auth.slots <- struct{}{}
	}
	right := url.Values{"password": {testPassword}}
	if rec := l.do("POST", "/login", right, "192.0.2.2"); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("with every check slot taken: %d", rec.Code)
	}
	for range verifySlots {
		<-l.w.auth.slots
	}
	l.clock = l.clock.Add(time.Second)
	if rec := l.do("POST", "/login", right, "192.0.2.2"); rec.Code != http.StatusSeeOther {
		t.Errorf("a second later, the checks done: %d, want the sign-in", rec.Code)
	}
}

// TestSignInFloodOneCheck: past failAll, two passwords checked at once from two new addresses: the first takes the
// house's one try as its check starts, so the second waits, though the first's result isn't in yet.
func TestSignInFloodOneCheck(t *testing.T) {
	l := withPassword(t)
	hash, _, err := l.w.auth.current()
	if err != nil {
		t.Fatal(err)
	}
	for i := range failAll {
		l.w.auth.failed("fd00::" + strconv.Itoa(i+1))
	}
	l.clock = l.clock.Add(failSlow)
	if _, busy, d := l.w.auth.verify("192.0.2.2", hash, "wrong wrong wrong"); busy || d != 0 {
		t.Fatalf("the first: busy %v, wait %v", busy, d)
	}
	if ok, busy, d := l.w.auth.verify("192.0.2.3", hash, testPassword); ok || busy || d != failSlow {
		t.Errorf("the second at the same opening: ok %v, busy %v, wait %v; want a wait of %v", ok, busy, d, failSlow)
	}
}

// TestSetupFloodOneTry: past failAll, a setup code is the house's one try too, also one that's right with passwords
// that don't match, which isn't a wrong try: the next new address waits.
func TestSetupFloodOneTry(t *testing.T) {
	l := newLockedWeb(t)
	for i := range failAll {
		l.w.auth.failed("fd00::" + strconv.Itoa(i+1))
	}
	l.clock = l.clock.Add(failSlow)
	if rec := l.setupForm(l.w.auth.setup, testPassword, testPassword+"x", "192.0.2.2"); rec.Code == http.StatusTooManyRequests ||
		rec.Code == http.StatusSeeOther {
		t.Fatalf("the code with passwords that don't match, at the opening: %d", rec.Code)
	}
	l.clock = l.clock.Add(time.Second)
	if rec := l.setupForm(l.w.auth.setup, testPassword, testPassword, "192.0.2.3"); rec.Code != http.StatusTooManyRequests {
		t.Errorf("the next address a second later: %d, want a wait", rec.Code)
	}
}

// TestPasswordFileTightened: a password file others can read, as one restored from a backup can be, is its owner's
// alone once Cahier starts.
func TestPasswordFileTightened(t *testing.T) {
	file := filepath.Join(t.TempDir(), "password")
	if err := os.WriteFile(file, []byte("x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(file, 0o644); err != nil { // whatever the umask
		t.Fatal(err)
	}
	newAuth(file, nil)
	if fi, err := os.Stat(file); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("after the start: %v, %v; want 0600", fi.Mode(), err)
	}
}

// TestPasswordFolderLeftAlone: a folder named as the password file by mistake keeps its permissions.
func TestPasswordFolderLeftAlone(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	newAuth(dir, nil)
	if fi, err := os.Stat(dir); err != nil || fi.Mode().Perm() != 0o755 {
		t.Errorf("after the start: %v, %v; want 0755", fi.Mode(), err)
	}
}
