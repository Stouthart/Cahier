package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
)

// The other command: cahier mcp, run by Claude Desktop on the Mac (the Cahier extension, tools/mcpb), passes what
// Claude sends on its input, one JSON-RPC message a line, on to Cahier's /mcp, with the access key, and writes what
// comes back on its output, a line each. Where Cahier is (CAHIER_URL, such as https://cahier.home.example.com:8792) and
// the key (CAHIER_KEY) are the extension's settings, which Claude Desktop keeps, the key in the macOS Keychain. All
// the notes' work is Cahier's: this only carries messages, and says in Claude's words when Cahier can't be reached.

// bridge is cahier mcp's state: where to send, with what, and one writer at a time on the output.
type bridge struct {
	url    string
	key    string
	client *http.Client
	out    io.Writer
	mu     sync.Mutex
	proto  string // the protocol version initialize settled on, sent with every request after it
	outErr error  // the first answer that couldn't be written to Claude: run ends with it
}

const (
	bridgeParallel = 4        // requests on their way to Cahier at once; the next waits for one to finish
	bridgeReplyMax = 64 << 20 // the largest answer passed on to Claude
)

func cmdMCP(args []string, in io.Reader, out io.Writer) error {
	if len(args) > 0 {
		return errors.New("takes no arguments: CAHIER_URL and CAHIER_KEY say where and with what")
	}
	u, err := bridgeEndpoint(strings.TrimSpace(os.Getenv("CAHIER_URL")))
	if err != nil {
		return err
	}
	key := strings.TrimSpace(os.Getenv("CAHIER_KEY"))
	if key == "" {
		return errors.New("CAHIER_KEY must be the access key made in Cahier's Settings.")
	}
	// A redirect isn't followed: the key goes to the address given and nowhere else.
	b := &bridge{url: u, key: key, out: out, client: &http.Client{Timeout: 90 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	return b.run(in)
}

// bridgeEndpoint is /mcp at the address CAHIER_URL gives: HTTPS, so the key never crosses a network in the clear;
// plain HTTP only to a loopback IP address, for a Cahier on this Mac.
func bridgeEndpoint(address string) (string, error) {
	u, err := url.Parse(address)
	if err != nil || u.Hostname() == "" || u.User != nil || strings.ContainsAny(address, "?#") {
		return "", errors.New("CAHIER_URL must be Cahier's address, such as https://cahier.home.example.com:8792.")
	}
	if u.Scheme != "https" && !(u.Scheme == "http" && net.ParseIP(u.Hostname()).IsLoopback()) {
		return "", errors.New("CAHIER_URL must start with https:// (http:// only for a loopback address, such as 127.0.0.1).")
	}
	return strings.TrimRight(u.String(), "/") + "/mcp", nil
}

// redirectAddress is the address to put in the settings for a redirect: where it points, without the /mcp the bridge
// adds itself, a query or a fragment.
func redirectAddress(res *http.Response) string {
	to, err := res.Location()
	if err != nil {
		return res.Header.Get("Location")
	}
	to.Path = strings.TrimSuffix(strings.TrimRight(to.Path, "/"), "/mcp")
	to.RawPath, to.RawQuery, to.Fragment, to.User = "", "", "", nil
	return to.String()
}

// run reads messages until the input ends (Claude Desktop closing it): each goes to Cahier on its own, so a slow one
// doesn't hold up the next, bridgeParallel at most at once; the answers are written as they come. A line longer than
// Cahier takes ends it.
func (b *bridge) run(in io.Reader) error {
	r := bufio.NewScanner(in)
	r.Buffer(make([]byte, 64<<10), maxRPC+2)
	slots := make(chan struct{}, bridgeParallel)
	var wg sync.WaitGroup
	for r.Scan() {
		msg := bytes.TrimSpace(r.Bytes())
		if len(msg) == 0 {
			continue
		}
		if len(msg) > maxRPC {
			wg.Wait()
			return errors.New("Claude sent a message larger than Cahier takes.")
		}
		slots <- struct{}{}
		wg.Add(1)
		go func(msg []byte) {
			defer wg.Done()
			defer func() { <-slots }()
			b.pass(msg)
		}(bytes.Clone(msg))
	}
	wg.Wait()
	if err := r.Err(); err != nil {
		return fmt.Errorf("couldn't read Claude's message: %w", err)
	}
	return b.outErr
}

// pass sends one message and writes Cahier's answer; where there's none to be had, a request (one with an id) gets
// a JSON-RPC error that says why, and a notification nothing.
func (b *bridge) pass(msg []byte) {
	var head struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
	}
	json.Unmarshal(msg, &head)
	answer, err := b.send(msg)
	if err != nil {
		fmt.Fprintln(os.Stderr, "cahier mcp:", err)
		if len(head.ID) == 0 || head.Method == "" {
			return
		}
		j, _ := json.Marshal(rpcResponse{JSONRPC: "2.0", ID: head.ID, Error: &rpcError{-32000, err.Error()}})
		answer = j
	}
	if len(answer) == 0 {
		return
	}
	if head.Method == "initialize" {
		var res struct {
			Result struct {
				ProtocolVersion string `json:"protocolVersion"`
			} `json:"result"`
		}
		if json.Unmarshal(answer, &res) == nil && res.Result.ProtocolVersion != "" {
			b.mu.Lock()
			b.proto = res.Result.ProtocolVersion
			b.mu.Unlock()
		}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.outErr == nil {
		if _, err := b.out.Write(append(answer, '\n')); err != nil {
			b.outErr = fmt.Errorf("couldn't send an answer to Claude: %w", err)
			fmt.Fprintln(os.Stderr, "cahier mcp:", b.outErr)
		}
	}
}

// send posts a message to /mcp: its answer, nothing for a 202, or an error in words Claude can pass on.
func (b *bridge) send(msg []byte) ([]byte, error) {
	req, err := http.NewRequest(http.MethodPost, b.url, bytes.NewReader(msg))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Authorization", "Bearer "+b.key)
	req.Header.Set("User-Agent", "cahier-mcp/"+appVersion)
	b.mu.Lock()
	if b.proto != "" {
		req.Header.Set("MCP-Protocol-Version", b.proto)
	}
	b.mu.Unlock()
	res, err := b.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("Cahier didn't answer at %s: %v. At home or on the VPN?", strings.TrimSuffix(b.url, "/mcp"), err)
	}
	defer res.Body.Close()
	switch {
	case res.StatusCode == http.StatusAccepted:
		return nil, nil
	case res.StatusCode == http.StatusUnauthorized:
		return nil, errors.New("Cahier refused the access key: make a new one in Cahier's Settings › Claude, and put it in the Cahier extension's settings in Claude Desktop.")
	case res.StatusCode >= 300 && res.StatusCode < 400:
		return nil, fmt.Errorf("Cahier redirected the request to %s: put that address in the Cahier extension's settings.", redirectAddress(res))
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, bridgeReplyMax+1))
	if err != nil {
		return nil, fmt.Errorf("Cahier's answer broke off: %v.", err)
	}
	if len(body) > bridgeReplyMax {
		return nil, fmt.Errorf("Cahier's answer is too large (over %d MB).", bridgeReplyMax>>20)
	}
	json200 := (res.StatusCode == http.StatusOK || res.StatusCode == http.StatusBadRequest) &&
		strings.HasPrefix(res.Header.Get("Content-Type"), "application/json")
	if !json200 {
		if why := strings.TrimRight(strings.TrimSpace(string(body)), "."); why != "" && len(why) < 300 {
			return nil, fmt.Errorf("Cahier answered %s: %s.", res.Status, why)
		}
		return nil, fmt.Errorf("Cahier answered %s.", res.Status)
	}
	// A JSON-RPC answer, an error one too: on one line, as Claude reads them.
	var answer bytes.Buffer
	if err := json.Compact(&answer, body); err != nil {
		return nil, errors.New("Cahier's answer isn't valid JSON.")
	}
	return answer.Bytes(), nil
}
