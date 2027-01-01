// SPDX-License-Identifier: Apache-2.0

package fabricapi

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWhatIsNoAnswer(t *testing.T) {
	answer := func(w http.ResponseWriter) {}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { answer(w) }))
	defer server.Close()
	c, err := Dial(strings.TrimPrefix(server.URL, "http://"), "a token", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	say := func(status int, text string) {
		answer = func(w http.ResponseWriter) { w.WriteHeader(status); io.WriteString(w, text) }
	}
	say(http.StatusConflict, `{"reason": "out-of-step", "expected": 7, "more": 1}`)
	_, err = c.Status(t.Context())
	if no, is := errors.AsType[*Refused](err); !is || *no != (Refused{Status: 409, Reason: "out-of-step", Expected: 7}) {
		t.Error(err)
	}
	for _, other := range []struct {
		status     int
		text, says string
	}{
		{http.StatusOK, `<html>`, "not the API"},
		{http.StatusBadGateway, `<html>`, "502"},
		{http.StatusOK, `{"run": "` + strings.Repeat("a", MaxAnswer) + `"}`, "too long"},
	} {
		say(other.status, other.text)
		if _, err := c.Status(t.Context()); err == nil || !strings.Contains(err.Error(), other.says) {
			t.Errorf("%d: %v, want %s", other.status, err, other.says)
		}
	}
}

func TestAddresses(t *testing.T) {
	for _, no := range []string{"", "host", "unix:", "unix:relative", "http://host:1", "host:1/path"} {
		if _, err := Dial(no, "t", nil); !errors.Is(err, ErrAddress) {
			t.Errorf("%q: %v", no, err)
		}
	}
}

// A later release may say more than this one knows.
func TestUnknownMembersAndWordsArePassedOver(t *testing.T) {
	answers := map[string]string{
		"/v0/status": `{"new": {"a": 1}, "mode": "borrowed", "seq": 2, "why": ["sunspots"],
			"facts": {"new": 1, "paths": {"h/p": {"out": true, "new": 1}}, "feeds": {}, "links": [{"a": "h/p", "new": [1],
				"why": [{"cause": "moth", "new": 1}]}]},
			"enclosures": {"h": {"powered": true, "new": 1}},
			"networks": {"n": {"kind": "string", "phase": "dreaming", "reason": "moonlight", "new": 1,
				"faults": [{"kind": "gremlin", "new": 1}]}}}`,
		"/v0/changes":   `{"seq": 1, "whole": true, "new": 1, "changes": [{"seq": 1, "kind": "weather", "new": 1}]}`,
		"/v0/facts/set": `{"number": 1, "settled": {"n": false}, "new": 1}`,
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if answer, known := answers[r.URL.Path]; known {
			io.WriteString(w, answer)
			return
		}
		w.WriteHeader(http.StatusTeapot)
		io.WriteString(w, `{"reason": "mercury-retrograde", "until": "2040", "new": 1}`)
	}))
	defer server.Close()
	client, err := Dial(strings.TrimPrefix(server.URL, "http://"), "token", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	s, err := client.Status(t.Context())
	if err != nil || s.Seq != 2 || s.Mode != "borrowed" || s.Why[0] != "sunspots" || !s.Facts.Paths["h/p"].Out ||
		s.Facts.Links[0].Why[0].Cause != "moth" || s.Networks["n"].Phase != "dreaming" ||
		s.Networks["n"].Reason != "moonlight" || s.Networks["n"].Faults[0].Kind != "gremlin" {
		t.Errorf("%+v, %v", s, err)
	}
	c, err := client.Changes(t.Context(), 0, 0)
	if err != nil || len(c.Events) != 1 || c.Events[0].Kind != "weather" {
		t.Errorf("%+v, %v", c, err)
	}
	if set, err := client.SetFacts(t.Context(), SetFacts{Number: 1}); err != nil || set.Number != 1 {
		t.Errorf("%+v, %v", set, err)
	}
	no, is := errors.AsType[*Refused](client.Hold(t.Context()))
	if !is || no.Reason != "mercury-retrograde" || no.Status != http.StatusTeapot {
		t.Errorf("%+v", no)
	}
}
