// SPDX-License-Identifier: Apache-2.0

package operator

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"math"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"
)

type (
	bell struct {
		Bell string `json:"bell"`
		Loud bool   `json:"loud"`
	}
	ofRing struct {
		ID   string `path:"id" doc:"How."`
		Body bell
	}
)

var noon = time.Date(2030, 1, 1, 12, 0, 0, 0, time.UTC)

// scheduling has two acts that can be done later and one that cannot, and tells of each.
func scheduling(tell func(string)) Config {
	c := testConfig()
	body := Reason{400, BadBody, ""}
	const example = `{"bell": "a", "loud": true}`
	due := func(at time.Time, what string, b bell) (Due, error) {
		if tell(fmt.Sprint(what, " ", b, " ", at.Sub(noon))); b.Bell == "none" {
			return Due{}, broken{"stuck", "none"}
		}
		return Due{7, at}, nil
	}
	c.Calls = []Call{
		{Method: "POST", Path: "/v0/bells/ring", ID: "bells-ring", Example: example, Refuses: []Reason{body},
			Do: Act(func(_ context.Context, in *Body[bell]) (string, error) { return "rung " + in.Body.Bell, nil },
				func(_ context.Context, at time.Time, in *Body[bell]) (Due, error) { return due(at, "ring", in.Body) })},
		{Method: "POST", Path: "/v0/tune/{id}", ID: "tune", Example: example, Refuses: []Reason{body},
			Do: Act(func(_ context.Context, in *ofRing) (string, error) { return "tuned " + in.ID, nil },
				func(_ context.Context, at time.Time, in *ofRing) (Due, error) { return due(at, "tune "+in.ID, in.Body) })},
		{Method: "POST", Path: "/v0/bells/melt", ID: "bells-melt", Example: example, Refuses: []Reason{body},
			Do: Does(func(context.Context, *Body[bell]) error { return nil })},
		{Method: "POST", Path: "/v0/schedule/add", ID: "schedule-add", Refuses: []Reason{body, {400, Past, ""}, {400,
			NoAct, ""}},
			Example: `{"act": "bells-ring", "body": {}, "after": "1s"}`, Do: Schedules(func() time.Time { return noon })},
		{Method: "POST", Path: "/v0/schedule/clear", ID: "schedule-clear", Example: `{"id": 1}`, Refuses: []Reason{body},
			Do: Clears(func(id int) error {
				if tell(fmt.Sprint("clear ", id)); id == 9 {
					return broken{"stuck", "nine"}
				}
				return nil
			}, func() { tell("clear all") })},
	}
	c.Mend, c.Words = nil, nil
	return c
}

func TestSchedule(t *testing.T) {
	var told []string
	h := New(scheduling(func(what string) { told = append(told, what) })).Handler(testToken)
	const ring = `"act": "bells-ring", "body": {"bell": "a", "loud": true}`
	for _, c := range []struct {
		name, path, body string
		status           int
		answer, tells    string
	}{
		{"an act by itself", "bells/ring", `{"bell": "a", "loud": true}`, 200, `"rung a"`, ""},
		{"an act by itself of a path that is open", "tune/low", `{"bell": "a", "loud": true}`, 200, `"tuned low"`, ""},
		{"after a time", "schedule/add", `{` + ring + `, "after": "1500ms"}`, 200, `{"id":7,"due":"2030-01-01T12:00:01.5Z"}`,
			"ring {a true} 1.5s"},
		{"after no time", "schedule/add", `{` + ring + `, "after": "0s"}`, 200, `{"id":7,"due":"2030-01-01T12:00:00Z"}`,
			"ring {a true} 0s"},
		{"at an instant", "schedule/add", `{` + ring + `, "at": "2030-01-01T14:00:00+01:00"}`, 200,
			`{"id":7,"due":"2030-01-01T13:00:00Z"}`, "ring {a true} 1h0m0s"},
		{"an open one", "schedule/add", `{"act": "tune-very-low", "body": {"bell": "a", "loud": false}, "after": "1s"}`, 200,
			`{"id":7,"due":"2030-01-01T12:00:01Z"}`, "tune very-low {a false} 1s"},
		{"what the act refuses", "schedule/add", `{"act": "bells-ring", "body": {"bell": "none", "loud": true}, "after": "1s"}`,
			409, `{"reason":"stuck","lamp":"none"}`, "ring {none true} 1s"},
		{"both instants", "schedule/add", `{` + ring + `, "after": "1s", "at": "2031-01-01T00:00:00Z"}`, 400,
			`{"reason":"bad-body"}`, ""},
		{"no instant", "schedule/add", `{` + ring + `}`, 400, `{"reason":"bad-body"}`, ""},
		{"one that is null", "schedule/add", `{` + ring + `, "after": null}`, 400, `{"reason":"bad-body"}`, ""},
		{"no text of an instant", "schedule/add", `{` + ring + `, "at": "soon"}`, 400, `{"reason":"bad-body"}`, ""},
		{"no text of a time", "schedule/add", `{` + ring + `, "after": "soon"}`, 400, `{"reason":"bad-body"}`, ""},
		{"a number for a time", "schedule/add", `{` + ring + `, "after": 5}`, 400, `{"reason":"bad-body"}`, ""},
		{"too long a time", "schedule/add", `{` + ring + `, "after": "2562048h"}`, 400, `{"reason":"bad-body"}`, ""},
		{"an instant that has passed", "schedule/add", `{` + ring + `, "at": "2030-01-01T11:59:59Z"}`, 400,
			`{"reason":"past"}`, ""},
		{"a time that has passed", "schedule/add", `{` + ring + `, "after": "-1ns"}`, 400, `{"reason":"past"}`, ""},
		{"the last instant", "schedule/add", `{` + ring + `, "at": "9999-12-31T22:59:59-01:00"}`, 200,
			`{"id":7,"due":"9999-12-31T23:59:59Z"}`, fmt.Sprintf("ring {a true} %v", time.Duration(math.MaxInt64))},
		{"one whose year in UTC has five digits", "schedule/add", `{` + ring + `, "at": "9999-12-31T23:59:59-23:59"}`, 400,
			`{"reason":"bad-body"}`, ""},
		{"no such act", "schedule/add", `{"act": "bells-break", "body": {}, "after": "1s"}`, 400, `{"reason":"no-act"}`, ""},
		{"one that cannot wait", "schedule/add", `{"act": "bells-melt", "body": {"bell": "a", "loud": true}, "after": "1s"}`, 400,
			`{"reason":"no-act"}`, ""},
		{"more than a name", "schedule/add", `{"act": "bells-ring-a", "body": {"bell": "a", "loud": true}, "after": "1s"}`, 400,
			`{"reason":"no-act"}`, ""},
		{"an open one without its end", "schedule/add", `{"act": "tune-", "body": {"bell": "a", "loud": true}, "after": "1s"}`,
			400, `{"reason":"no-act"}`, ""},
		{"a member of the act's missing", "schedule/add", `{"act": "bells-ring", "body": {"bell": "a"}, "after": "1s"}`, 400,
			`{"reason":"bad-body"}`, ""},
		{"a member that the act does not have", "schedule/add",
			`{"act": "bells-ring", "body": {"bell": "a", "loud": true, "after": "1s"}, "after": "1s"}`, 400,
			`{"reason":"bad-body"}`, ""},
		{"a body that is a text", "schedule/add", `{"act": "bells-ring", "body": "{}", "after": "1s"}`, 400,
			`{"reason":"bad-body"}`, ""},
		{"no body of the act", "schedule/add", `{"act": "bells-ring", "after": "1s"}`, 400, `{"reason":"bad-body"}`, ""},
		{"one back", "schedule/clear", `{"id": 3}`, 204, ``, "clear 3"},
		{"one that cannot be", "schedule/clear", `{"id": 9}`, 409, `{"reason":"stuck","lamp":"nine"}`, "clear 9"},
		{"all", "schedule/clear", `{"all": true}`, 204, ``, "clear all"},
		{"not all", "schedule/clear", `{"all": false}`, 400, `{"reason":"bad-body"}`, ""},
		{"one and all", "schedule/clear", `{"id": 3, "all": true}`, 400, `{"reason":"bad-body"}`, ""},
		{"nothing", "schedule/clear", `{}`, 400, `{"reason":"bad-body"}`, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			told = nil
			r := httptest.NewRequest("POST", "/v0/"+c.path, strings.NewReader(c.body))
			r.Header.Set("Authorization", "Bearer "+testToken)
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != c.status || w.Body.String() != c.answer || strings.Join(told, ", ") != c.tells {
				t.Errorf("%d %s and %q; want %d %s and %q", w.Code, w.Body, told, c.status, c.answer, c.tells)
			}
		})
	}
}

// The document names each act that can wait, with its body.
func TestScheduleInTheDocument(t *testing.T) {
	d := New(scheduling(func(string) {})).Document().(map[string]any)
	got := d["components"].(map[string]any)["schemas"].(map[string]any)["AddBody"].(map[string]any)["anyOf"]
	var want any
	if err := json.Unmarshal([]byte(`[
		{"type":"object","properties":{"act":{"const":"bells-ring"},"body":{"$ref":"#/components/schemas/Bell"}}},
		{"type":"object","properties":{"act":{"type":"string","pattern":"^tune-."},"body":{"$ref":"#/components/schemas/Bell"}}}
	]`), &want); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("it has %v, want %v", got, want)
	}
}

func TestAnActHasTheNameOfItsPath(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("another is taken")
		}
	}()
	c := scheduling(func(string) {})
	c.Calls[0].ID = "ring"
	New(c)
}

func FuzzDue(f *testing.F) {
	for _, at := range []string{"", "2031-01-01T00:00:00Z", "2030-01-01T12:00:00+14:00", "0001-01-01T00:00:00Z", "noon"} {
		for _, after := range []int64{0, int64(time.Hour), -1, math.MaxInt64, math.MinInt64} {
			f.Add(at, after)
		}
	}
	f.Fuzz(func(t *testing.T, at string, after int64) {
		b := addBody{At: &at}
		if at == "" {
			b = addBody{After: &Duration{time.Duration(after)}}
		}
		due, err := b.due(noon)
		if no := new(Refusal); err != nil && !errors.As(err, no) {
			t.Fatalf("%v is no refusal", err)
		} else if err == nil && due.Before(noon) {
			t.Errorf("%q and %v are for %v, which has passed", at, after, due)
		}
	})
}
