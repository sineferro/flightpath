// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"testing"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/internal/site"
	"github.com/sineferro/flightpath/internal/standin"
	"github.com/sineferro/flightpath/network"
)

type idle struct{}

func (idle) Run(ctx context.Context) error            { <-ctx.Done(); return nil }
func (idle) Fail(context.Context, fabric.Fault) error { return nil }
func (idle) Mend(context.Context, fabric.Fault) error { return nil }

// served is the API of a site of one cable.
func served(t *testing.T) (call func(token, method, path, body string) (int, string)) {
	t.Helper()
	host, leaf := fabric.End{Enclosure: "host-1", Port: "eth0"}, fabric.End{Enclosure: "leaf-1", Port: "swp1"}
	cables, err := fabric.NewCables([]fabric.Link{{A: host, B: leaf, Up: true}})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(standin.Context(t))
	lan, _ := network.New(network.Site{Source: cables}, idle{}, nil)
	s := site.New(ctx, site.Config{Cables: cables, HasPort: func(e fabric.End) bool { return e.Enclosure == "leaf-1" },
		Networks: []site.Member{{Name: "lan", Kind: site.Ethernet, At: func() site.At { return site.At{} }, Network: lan}}})
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	over := make(chan error, 1)
	go func() {
		over <- Serve(ctx, l, Config{Name: "lan", Site: s, Token: "right", Log: slog.New(slog.DiscardHandler)})
	}()
	t.Cleanup(func() {
		cancel()
		if err := standin.Wait(t, "its end", over); err != nil {
			t.Error(err)
		}
		if err := s.Wait(); err != nil {
			t.Error(err)
		}
	})
	return func(token, method, path, body string) (int, string) {
		t.Helper()
		r, err := http.NewRequestWithContext(ctx, method, "http://"+l.Addr().String()+strings.TrimPrefix(path, "*"),
			strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		if path == "*" {
			r.URL.Opaque = path
		}
		r.Header.Set("Content-Type", "application/json")
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		answer, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer answer.Body.Close()
		b, err := io.ReadAll(answer.Body)
		if err != nil {
			t.Fatal(err)
		}
		return answer.StatusCode, strings.TrimSpace(string(b))
	}
}

// Whoever serves the program finds why an answer came to nothing.
func TestABrokenAnswerIsLogged(t *testing.T) {
	var log strings.Builder
	s := &server{Config: Config{Log: slog.New(slog.NewTextHandler(&log, nil))}}
	if err := s.write(io.Discard, "\xff"); err == nil || !strings.Contains(log.String(), "UTF-8") {
		t.Errorf("%v, and the log has %q", err, log.String())
	}
}

func TestRefusals(t *testing.T) {
	call := served(t)
	for _, token := range []string{"", "wrong", "righ", "right1"} {
		if code, body := call(token, "GET", "/v0/status", ""); code != 401 || body != "" {
			t.Errorf("with the token %q: %d %s", token, code, body)
		}
	}
	if code, _ := call("", "OPTIONS", "*", ""); code != 401 { // which net/http would answer by itself
		t.Errorf("OPTIONS * without a token: %d", code)
	}
	if code, body := call("right", "GET", "/v0/changes?max=10001", ""); code != 400 || body != `{"reason":"bad-body"}` {
		t.Errorf("more changes than are kept for sure: %d %s", code, body)
	}
	if code, body := call("right", "POST", "/v0/facts/feed", `{"feed": "leaf-1", "on": true}`); code != 200 ||
		!strings.HasPrefix(body, `{"at":`) {
		t.Errorf("an act that did not wait: %d %s", code, body)
	}
	const pull, link = `{"path": "host-1/eth0", "out": true`, `{"link": "host-1/eth0"`
	for _, c := range []struct {
		path, body string
		code       int
		reason     string
	}{
		{"path", pull + `, "more": 1}`, 400, "bad-body"},
		{"path", `{"path": "host-1/eth0"}`, 400, "bad-body"},
		{"path", `{"path": "host-9/eth0", "out": true}`, 400, "invalid"},
		{"path", pull + `, "after": "1s"}`, 400, "bad-body"},
		{"link", link + `, "to": "leaf-1/swp2", "loss": 0.5}`, 400, "bad-body"},
		{"link", link + `}`, 400, "bad-body"},
		{"link", link + `, "loss": 1.5}`, 400, "bad-body"},
		{"link", link + `, "to": "host-1/eth1"}`, 400, "invalid"},
		{"feed", `{"feed": "leaf-2", "on": true}`, 400, "invalid"},
	} {
		code, body := call("right", "POST", "/v0/facts/"+c.path, c.body)
		if code != c.code || body != `{"reason":"`+c.reason+`"}` {
			t.Errorf("%s %s: %d %s; want %d %s", c.path, c.body, code, body, c.code, c.reason)
		}
	}
	if code, body := call("right", "GET", "/v0/changes", ""); code != 200 || !strings.Contains(body, `"changes":[]`) {
		t.Errorf("after what was refused: %d %s", code, body)
	}
	code, body := call("right", "POST", "/v0/schedule/add", `{"act": "facts-path", "body": `+pull+`}, "after": "1h"}`)
	if code != 200 || !strings.Contains(body, `"id":1,"due":`) {
		t.Errorf("one that waits: %d %s", code, body)
	}
}
