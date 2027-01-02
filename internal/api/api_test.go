// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/sineferro/libhootl/api/endpoint"
	"github.com/sineferro/libhootl/testing/await"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/internal/held"
	"github.com/sineferro/flightpath/internal/site"
	"github.com/sineferro/flightpath/internal/standin"
	"github.com/sineferro/flightpath/network"
)

const right = "the-token-of-the-api"

type idle struct{}

func (idle) Run(ctx context.Context) error            { <-ctx.Done(); return nil }
func (idle) Fail(context.Context, fabric.Fault) error { return nil }
func (idle) Mend(context.Context, fabric.Fault) error { return nil }

// begin serves a site of one cable, which has the ports that hasPort says.
func begin(t *testing.T, hasPort func(_, _ fabric.End) bool) (api string, s *site.Site, over chan error, end func()) {
	t.Helper()
	host, leaf := fabric.End{Enclosure: "host-1", Port: "eth0"}, fabric.End{Enclosure: "leaf-1", Port: "swp1"}
	cables, err := fabric.NewCables([]fabric.Link{{A: host, B: leaf, Up: true}})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(standin.Context(t))
	lan, _ := network.New(network.Site{Source: cables}, idle{}, nil)
	s = site.New(ctx, site.Config{Cables: cables, HasPort: hasPort,
		Networks: []site.Member{{Name: "lan", Kind: site.Ethernet, At: func() site.At { return site.At{} }, Network: lan}}})
	server, err := endpoint.Open(endpoint.Config{Address: "127.0.0.1:0", Token: right})
	if err != nil {
		t.Fatal(err)
	}
	over = make(chan error, 1)
	go func() {
		over <- Serve(ctx, server, Config{Name: "lan", Site: s, Log: slog.New(slog.DiscardHandler)})
	}()
	return server.Ready().API, s, over, cancel
}

func served(t *testing.T) (call func(token, method, path, body string) (int, string)) {
	t.Helper()
	api, s, over, end := begin(t, func(_, e fabric.End) bool { return e.Enclosure == "leaf-1" })
	t.Cleanup(func() {
		end()
		if err := await.Within(t, over, "its end"); err != nil {
			t.Error(err)
		}
		if err := s.Wait(); err != nil {
			t.Error(err)
		}
	})
	return func(token, method, path, body string) (int, string) {
		t.Helper()
		r, err := http.NewRequestWithContext(standin.Context(t), method, api+strings.TrimPrefix(path, "*"),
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

// It ends the API, whose error it is. Net/http by itself would log it and go on.
func TestAPanicInACall(t *testing.T) {
	api, s, over, end := begin(t, func(_, _ fabric.End) bool { panic("what it was") })
	defer func() { end(); s.Wait() }()
	r, err := http.NewRequestWithContext(standin.Context(t), http.MethodPost, api+"/v0/facts/link",
		strings.NewReader(`{"link": "host-1/eth0", "to": "leaf-1/swp2"}`))
	if err != nil {
		t.Fatal(err)
	}
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Authorization", "Bearer "+right)
	if answer, err := http.DefaultClient.Do(r); err == nil {
		answer.Body.Close()
		t.Error("it is answered with", answer.Status)
	}
	if err := await.Within(t, over, "its end"); !errors.Is(err, held.ErrPanic) || !strings.Contains(err.Error(), "what it was") {
		t.Error("it ended with", err)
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
	for _, token := range []string{"", "wrong", right[1:], right + "1"} {
		if code, body := call(token, "GET", "/v0/status", ""); code != 401 || body != "" {
			t.Errorf("with the token %q: %d %s", token, code, body)
		}
	}
	if code, _ := call("", "OPTIONS", "*", ""); code != 401 { // which net/http would answer by itself
		t.Errorf("OPTIONS * without a token: %d", code)
	}
	if code, body := call(right, "GET", "/v0/changes?max=10001", ""); code != 400 ||
		body != `{"reason":"bad-body","detail":"max: expected number <= 10000"}` {
		t.Errorf("more changes than are kept for sure: %d %s", code, body)
	}
	if code, body := call(right, "POST", "/v0/facts/feed", `{"feed": "leaf-1", "on": true}`); code != 200 ||
		!strings.HasPrefix(body, `{"at":`) {
		t.Errorf("an act that did not wait: %d %s", code, body)
	}
}

// A state has so many cables at most, and a snapshot that goes with a call so many bytes of a body.
func TestTheCaps(t *testing.T) {
	call := served(t)
	facts := func(links int) string {
		all := strings.Repeat(`{"a":"","b":"","out":true},`, links)
		return `{"number":1,"state":{"links":[` + strings.TrimSuffix(all, ",") + `],"enclosures":{}}}`
	}
	// Spaces fill it, as the cap is of the body's bytes: a snapshot of that size takes so long under the race detector that the
	// server's context can end first.
	snapshot := func(size int) string {
		body := `{"snapshot":"AAAA"}`
		return body + strings.Repeat(" ", size-len(body))
	}
	for _, c := range []struct {
		what, path, body string
		code             int
		reason           string
	}{
		{"131072 cables", "/v0/facts/set", facts(131072), 409, "free"},
		{"131073 cables", "/v0/facts/set", facts(131073), 400, "bad-body"},
		{"64 MiB of a snapshot", "/v0/restore/check", snapshot(64 << 20), 400, "not-snapshot"},
		{"a byte more", "/v0/restore/check", snapshot(64<<20 + 1), 413, "too-large"},
	} {
		if code, body := call(right, "POST", c.path, c.body); code != c.code || !strings.Contains(body, `"`+c.reason+`"`) {
			t.Errorf("%s: %d %.200s, want %d %s", c.what, code, body, c.code, c.reason)
		}
	}
}

func TestQuestions(t *testing.T) {
	call := served(t)
	deep := "{switches " + strings.Repeat("{ports {enclosure ", 9) + "{name}" + strings.Repeat("}}", 9) + "}"
	for _, c := range []struct {
		question string
		code     int
		has      string
	}{
		{`{"query": "{links {a {name} b {name} up}}"}`, 200, `{"data":{"links":[{"a":{"name":"host-1/eth0"},`},
		{`{"query": "{links {nothing}}"}`, 400, `"reason":"bad-question","errors":[{"message":`},
		{`{"query": "` + deep + `"}`, 400, `"reason":"too-deep","errors":[{"message":`},
		{`{"ask": 1}`, 400, `"reason":"bad-body"`},
	} {
		if code, body := call(right, "POST", "/v0/graphql", c.question); code != c.code || !strings.Contains(body, c.has) {
			t.Errorf("%s: %d %s", c.question, code, body)
		}
	}
	if _, body := call(right, "POST", "/v0/graphql", `{"query": "{faults {kind}}"}`); !strings.Contains(body, `"extensions":`+
		`{"run":"`) || !strings.Contains(body, `"now":"2`) || !strings.Contains(body, `"seq":0}`) {
		t.Error("the moment is not told:", body)
	}
}
