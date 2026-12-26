// SPDX-License-Identifier: Apache-2.0

package operator

import (
	"context"
	"encoding/json/v2"
	"io"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestDuration(t *testing.T) {
	form := regexp.MustCompile(durationForm)
	for text, d := range map[string]time.Duration{
		"0s": 0, "10s": 10 * time.Second, "20m": 20 * time.Minute, "10h": 10 * time.Hour, "1m30s": 90 * time.Second,
		"-1m30s": -90 * time.Second, "1h0m5s": time.Hour + 5*time.Second, "1h30m": 90 * time.Minute,
		"20ms": 20 * time.Millisecond,
		"1.5s": 1500 * time.Millisecond, "190.076us": 190076, "1m0.25s": time.Minute + 250*time.Millisecond,
	} {
		b, err := json.Marshal(Duration{d})
		if err != nil || string(b) != `"`+text+`"` {
			t.Errorf("%v is %s, %v; want %s", d, b, err, text)
		}
		if !form.MatchString(text) {
			t.Errorf("the schema does not allow %s", text)
		}
		var again Duration
		if err := json.Unmarshal(b, &again); err != nil || again.Duration != d {
			t.Errorf("%s is read as %v, %v", b, again, err)
		}
	}
	for _, text := range []string{`""`, `"10"`, `"soon"`, `"10 s"`, `"1d"`, `10`, `true`, `"3000000h"`} {
		is := Duration{7}
		if err := json.Unmarshal([]byte(text), &is); err == nil || is.Duration != 7 {
			t.Errorf("%s is read as %v, %v", text, is, err)
		}
		if long := text == `"3000000h"`; form.MatchString(strings.Trim(text, `"`)) != long {
			t.Errorf("the schema allows %s: %v", text, !long)
		}
	}
}

// A length that is none is refused by the one word that all has which is not as the call takes it.
func TestDurationRefused(t *testing.T) {
	type nap struct {
		For *Duration `json:"for" doc:"How long."`
	}
	type ofNap struct {
		Most Duration `query:"most" doc:"How long at most."`
	}
	c := testConfig()
	c.Mend, c.Words, c.As = nil, nil, nil
	c.Calls = []Call{
		{Method: "POST", Path: "/v0/nap", ID: "nap", Example: `{"for": "20m"}`,
			Do: Gives(func(_ context.Context, in *Body[nap]) (Duration, error) { return *in.Body.For, nil })},
		{Method: "GET", Path: "/v0/naps", ID: "naps", Refuses: []Reason{{400, BadBody, ""}},
			Do: Gives(func(_ context.Context, in *ofNap) (Duration, error) { return in.Most, nil })},
	}
	h := New(c).Handler(testToken)
	for _, c := range []struct {
		method, path, body string
		status             int
		answer             string
	}{
		{"POST", "nap", `{"for": "90m"}`, 200, `"1h30m"`},
		{"POST", "nap", `{"for": "long"}`, 400, `{"reason":"bad-body"}`},
		{"POST", "nap", `{"for": "20"}`, 400, `{"reason":"bad-body"}`},
		{"POST", "nap", `{"for": 20}`, 400, `{"reason":"bad-body"}`},
		{"POST", "nap", `{"for": null}`, 400, `{"reason":"bad-body"}`},
		{"POST", "nap", `{"for": "20s", "or": "1s"}`, 400, `{"reason":"bad-body"}`},
		{"GET", "naps?most=1h0m0s", "", 200, `"1h"`},
		{"GET", "naps", "", 200, `"0s"`},
		{"GET", "naps?most=20", "", 400, `{"reason":"bad-body"}`},
		{"GET", "naps?most=", "", 400, `{"reason":"bad-body"}`},
	} {
		r := httptest.NewRequestWithContext(t.Context(), c.method, "/v0/"+c.path, strings.NewReader(c.body))
		r.Header.Set("Authorization", "Bearer "+testToken)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		b, _ := io.ReadAll(w.Body) //nolint:errcheck // it is in memory
		if w.Code != c.status || strings.TrimSpace(string(b)) != c.answer {
			t.Errorf("%s %s %s: %d %s, want %d %s", c.method, c.path, c.body, w.Code, b, c.status, c.answer)
		}
	}
}

func FuzzDuration(f *testing.F) {
	for _, text := range []string{"1m30s", "-20ms", "1h0m0s", "0.0000000001s", "2562047h47m16.854775807s", "0", "+.5h",
		"1.us", "10", ""} {
		f.Add(text)
	}
	form := regexp.MustCompile(durationForm)
	f.Fuzz(func(t *testing.T, text string) {
		var is, again Duration
		if is.UnmarshalText([]byte(text)) != nil {
			return
		}
		if !form.MatchString(text) {
			t.Errorf("%q is taken, and the schema does not allow it", text)
		}
		b, err := is.MarshalText()
		if err != nil || again.UnmarshalText(b) != nil || again != is {
			t.Errorf("%q is %d, written %q and then %d", text, is.Duration, b, again.Duration)
		}
	})
}
