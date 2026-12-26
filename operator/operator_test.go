// SPDX-License-Identifier: Apache-2.0

package operator

import (
	"context"
	"encoding/json/v2"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
)

type (
	lamp struct {
		Name   string   `json:"name" doc:"The 'lamp'."`
		On     *bool    `json:"on,omitempty"`
		Bright *float64 `json:"bright,omitempty" maximum:"1"`
	}
	lamps struct {
		All   []string      `json:"all"`
		Of    colour        `json:"of"`
		For   time.Duration `json:"for"`
		Kinds map[string]string
	}
	colour struct {
		Hue string `json:"hue"`
	}
	ofLamp struct {
		ID int `path:"id" doc:"Its number."`
	}
	ofRoom struct {
		Room string `path:"room" pattern:"^[a-z]+$"`
	}
	ofList struct {
		Max int     `query:"max" default:"7" minimum:"1"`
		For float64 `query:"for" minimum:"0" maximum:"60"`
	}
	ofOther struct {
		Lamp string `query:"lamp" required:"true"`
		rest string
	}
)

func (o *ofOther) Resolve(c huma.Context) []error {
	u := c.URL()
	o.rest = u.RawQuery
	return nil
}

func (lamp) TransformSchema(_ huma.Registry, s *huma.Schema) *huma.Schema {
	OneOf(s, "on", "bright")
	return s
}

// broken is a refusal of a program's own form.
type broken struct {
	Reason string `json:"reason"`
	Lamp   string `json:"lamp,omitempty"`
}

func (broken) Error() string  { return "broken" }
func (broken) GetStatus() int { return http.StatusConflict }

func testConfig() Config {
	body := Reason{400, BadBody, "It cannot be."}
	const example = `{"name": "a", "on": true}`
	return Config{
		Info: huma.Info{Title: "lamps", Version: "v0"}, Groups: []*huma.Tag{{Name: "Lamps"}},
		Names: map[reflect.Type]string{reflect.TypeFor[broken](): "Reason", reflect.TypeFor[colour](): "Shade"},
		As:    map[reflect.Type]reflect.Type{reflect.TypeFor[time.Duration](): reflect.TypeFor[float64]()},
		Words: map[string][]string{"Lamps.all": {"a", "b"}, "Shade.hue": {"red"}, "Lamps.Kinds": {"old"}},
		Mend:  map[string]func(*huma.Schema){"Shade": func(s *huma.Schema) { s.Description = "A 'hue'." }},
		Refuse: func(err error) huma.StatusError {
			if no, is := errors.AsType[broken](err); is {
				return no
			}
			return Refusal{503, "stopping"}
		},
		Refusal: broken{}, Write: func(w io.Writer, v any) error { return json.MarshalWrite(w, v, json.Deterministic(true)) },
		Calls: []Call{
			{Method: "GET", Path: "/v0/openapi.json", ID: "openapi", Do: Reference()},
			{Method: "GET", Path: "/v0/lamps", ID: "list", Group: "Lamps", Refuses: []Reason{body},
				Do: Gives(func(_ context.Context, in *ofList) (map[string]any, error) {
					return map[string]any{"max": in.Max, "for": in.For}, nil
				})},
			{Method: "PUT", Path: "/v0/lamps", ID: "set", Example: example, Refuses: []Reason{body}, Size: 100,
				Do: Gives(func(_ context.Context, in *Body[lamp]) (lamp, error) { return in.Body, nil })},
			{Method: "DELETE", Path: "/v0/lamps/{id}", ID: "delete", Refuses: []Reason{body},
				Do: Does(func(_ context.Context, in *ofLamp) error {
					switch in.ID {
					case 1:
						return broken{"stuck", "one"}
					case 2:
						return errors.New("another")
					}
					return nil
				})},
			{Method: "GET", Path: "/v0/rooms/{room}", ID: "room", Refuses: []Reason{body},
				Do: Gives(func(context.Context, *ofRoom) (lamps, error) { return lamps{}, nil })},
			{Method: "GET", Path: "/v0/other", ID: "other", Refuses: []Reason{body}, AnyQuery: true, Else: "Of the other.",
				Do: Gives(func(_ context.Context, in *ofOther) (string, error) { return in.rest, nil })},
			{Method: "GET", Path: "/v0/names", ID: "names",
				Do: Gives(func(context.Context, *struct{}) (string, error) { return "\xff", nil })},
		},
	}
}

const testToken = "a-token"

func TestCalls(t *testing.T) {
	h := New(testConfig()).Handler(testToken)
	for _, c := range []struct {
		name, method, path, body string
		status                   int
		answer                   string
	}{
		{"a default", "GET", "/v0/lamps", ``, 200, `{"for":0,"max":7}`},
		{"a query", "GET", "/v0/lamps?max=2&for=1.5", ``, 200, `{"for":1.5,"max":2}`},
		{"a name twice", "GET", "/v0/lamps?max=2&max=2", ``, 400, `{"reason":"bad-body"}`},
		{"an empty value", "GET", "/v0/lamps?max=", ``, 400, `{"reason":"bad-body"}`},
		{"a name alone", "GET", "/v0/lamps?max", ``, 400, `{"reason":"bad-body"}`},
		{"a name that is not known", "GET", "/v0/lamps?min=1", ``, 400, `{"reason":"bad-body"}`},
		{"a broken query", "GET", "/v0/lamps?max=%zz", ``, 400, `{"reason":"bad-body"}`},
		{"no number", "GET", "/v0/lamps?max=x", ``, 400, `{"reason":"bad-body"}`},
		{"too small", "GET", "/v0/lamps?max=0", ``, 400, `{"reason":"bad-body"}`},
		{"NaN", "GET", "/v0/lamps?for=NaN", ``, 400, `{"reason":"bad-body"}`},
		{"a number of Go's alone", "GET", "/v0/lamps?for=0x1p2", ``, 400, `{"reason":"bad-body"}`},

		{"a body", "PUT", "/v0/lamps", `{"name": "a", "bright": 1}`, 200, `{"name":"a","bright":1}`},
		{"null is as left out", "PUT", "/v0/lamps", `{"name": "a", "on": true, "bright": null}`, 200, `{"name":"a","on":true}`},
		{"a value is the call's to refuse", "PUT", "/v0/lamps", `{"name": "a", "bright": 2}`, 200, `{"name":"a","bright":2}`},
		{"a member missing", "PUT", "/v0/lamps", `{"on": true}`, 400, `{"reason":"bad-body"}`},
		{"a member that must be there is null", "PUT", "/v0/lamps", `{"name": null, "on": true}`, 400, `{"reason":"bad-body"}`},
		{"none of those", "PUT", "/v0/lamps", `{"name": "a"}`, 400, `{"reason":"bad-body"}`},
		{"both of those", "PUT", "/v0/lamps", `{"name": "a", "on": true, "bright": 1}`, 400, `{"reason":"bad-body"}`},
		{"an unknown member", "PUT", "/v0/lamps", `{"name": "a", "on": true, "by": 1}`, 400, `{"reason":"bad-body"}`},
		{"a member twice", "PUT", "/v0/lamps", `{"name": "a", "name": "a", "on": true}`, 400, `{"reason":"bad-body"}`},
		{"another type", "PUT", "/v0/lamps", `{"name": 1, "on": true}`, 400, `{"reason":"bad-body"}`},
		{"no body", "PUT", "/v0/lamps", ``, 400, `{"reason":"bad-body"}`},
		{"no JSON", "PUT", "/v0/lamps", `name`, 400, `{"reason":"bad-body"}`},
		{"no object", "PUT", "/v0/lamps", `null`, 400, `{"reason":"bad-body"}`},
		{"as large as may be", "PUT", "/v0/lamps", `{"name": "a", "on": true}` + strings.Repeat(" ", 75), 200,
			`{"name":"a","on":true}`},
		{"too large", "PUT", "/v0/lamps", `{"name": "a", "on": true}` + strings.Repeat(" ", 76), 413, `{"reason":"too-large"}`},

		{"no answer", "DELETE", "/v0/lamps/3", ``, 204, ``},
		{"a name in a path that is none", "DELETE", "/v0/lamps/x", ``, 400, `{"reason":"bad-body"}`},
		{"a refusal of the program's", "DELETE", "/v0/lamps/1", ``, 409, `{"reason":"stuck","lamp":"one"}`},
		{"an error of the program's", "DELETE", "/v0/lamps/2", ``, 503, `{"reason":"stopping"}`},

		{"any query", "GET", "/v0/other?lamp=a&b=1&b=", ``, 200, `"lamp=a&b=1&b="`},
		{"without what it needs", "GET", "/v0/other?b=1", ``, 400, `{"reason":"bad-body"}`},

		{"an answer that JSON does not have", "GET", "/v0/names", ``, 500, `{"reason":"broken-answer"}`},

		{"another method", "POST", "/v0/lamps", `{}`, 405, `{"reason":"no-method"}`},
		{"another path", "GET", "/v0/nothing", ``, 404, `{"reason":"no-route"}`},
	} {
		t.Run(c.name, func(t *testing.T) {
			for _, chunked := range []bool{false, true} {
				r := httptest.NewRequest(c.method, c.path, strings.NewReader(c.body))
				if chunked {
					r.ContentLength = -1
				}
				r.Header.Set("Authorization", "Bearer "+testToken)
				r.Header.Set("Content-Type", "application/x-www-form-urlencoded") // as curl -d does
				w := httptest.NewRecorder()
				h.ServeHTTP(w, r)
				if w.Code != c.status || w.Body.String() != c.answer {
					t.Errorf("%d %s, want %d %s", w.Code, w.Body, c.status, c.answer)
				}
				if kind := w.Header().Get("Content-Type"); c.answer != "" && kind != "application/json" {
					t.Errorf("it is of the type %q", kind)
				}
				if allow := w.Header().Get("Allow"); c.status == 405 && allow != "GET, HEAD, PUT" {
					t.Errorf("it takes %q", allow)
				}
			}
		})
	}
}

func TestToken(t *testing.T) {
	for _, c := range []struct {
		token, given string
		status       int
	}{
		{testToken, "Bearer a-token", 200}, {testToken, "bearer a-token", 200}, {testToken, "BEARER a-token", 200},
		{testToken, "", 401}, {testToken, "a-token", 401}, {testToken, "Basic a-token", 401}, {testToken, "Bearer another", 401},
		{testToken, "Bearer", 401}, {"", "Bearer ", 401}, {"", "Bearer", 401},
	} {
		for _, path := range []string{"/v0/lamps", "/v0/nothing"} {
			r := httptest.NewRequest("GET", path, nil)
			r.Header.Set("Authorization", c.given)
			w := httptest.NewRecorder()
			New(testConfig()).Handler(c.token).ServeHTTP(w, r)
			if refused := w.Code == 401; refused != (c.status == 401) {
				t.Errorf("%q for %q at %s: %d", c.given, c.token, path, w.Code)
			} else if refused && (w.Body.Len() > 0 || w.Header().Get("WWW-Authenticate") != "Bearer") {
				t.Errorf("%q: %s %v", c.given, w.Body, w.Header())
			}
		}
	}
}

type gone struct{ http.ResponseWriter }

func (gone) Write([]byte) (int, error) { return 0, errors.New("the client has gone") }

func TestAClientThatHasGoneIsNoPanic(t *testing.T) {
	for _, path := range []string{"/v0/lamps", "/v0/lamps?max=0", "/v0/nothing"} {
		r := httptest.NewRequest("GET", path, nil)
		r.Header.Set("Authorization", "Bearer "+testToken)
		New(testConfig()).Handler(testToken).ServeHTTP(gone{httptest.NewRecorder()}, r)
	}
}

// asked is an answer that has when the client has to have sent its body.
type asked struct {
	*httptest.ResponseRecorder
	until []time.Time
}

func (a *asked) SetReadDeadline(t time.Time) error { a.until = append(a.until, t); return nil }

// The limit is of the body alone: an act may take longer than that.
func TestABodyHasALimitOfTime(t *testing.T) {
	r := httptest.NewRequest("PUT", "/v0/lamps", strings.NewReader(`{"name": "a", "on": true}`))
	r.Header.Set("Authorization", "Bearer "+testToken)
	w := &asked{ResponseRecorder: httptest.NewRecorder()}
	before := time.Now()
	New(testConfig()).Handler(testToken).ServeHTTP(w, r)
	if len(w.until) != 2 || w.until[0].Before(before.Add(bodyIn)) || w.until[0].After(time.Now().Add(bodyIn)) ||
		!w.until[1].IsZero() {
		t.Errorf("a body that begins at %v has until %v", before, w.until)
	}
}

func TestDocument(t *testing.T) {
	at := func(v any, path ...string) any {
		for _, key := range path {
			m, _ := v.(map[string]any)
			v = m[key]
		}
		return v
	}
	d := New(testConfig()).Document()
	schemas := []string{"components", "schemas"}
	for _, c := range []struct {
		path []string
		want string
	}{
		{append(schemas, "Lamp"), `{"additionalProperties":false,"type":"object","required":["name"],
			"oneOf":[{"required":["on"]},{"required":["bright"]}],"properties":{"name":{"type":"string","description":"The ` +
			"`lamp`" + `."},"on":{"type":"boolean"},"bright":{"type":"number","maximum":1}}}`},
		{append(schemas, "Lamps"), `{"type":"object","required":["all","of","for","Kinds"],"properties":{
			"all":{"type":"array","items":{"type":"string","enum":["a","b"]}},"of":{"$ref":"#/components/schemas/Shade"},
			"for":{"type":"number"},"Kinds":{"type":"object","additionalProperties":{"type":"string","enum":["old"]}}}}`},
		{append(schemas, "Shade"), `{"type":"object","description":"A ` + "`hue`" + `.","required":["hue"],
			"properties":{"hue":{"type":"string","enum":["red"]}}}`},
		{append(schemas, "ErrorModel"), `null`},
		{[]string{"paths", "/v0/lamps", "put", "x-max-body-bytes"}, `100`},
		{[]string{"paths", "/v0/lamps", "put", "requestBody"}, `{"required":true,"content":{"application/json":{
			"example":{"name":"a","on":true},"schema":{"$ref":"#/components/schemas/Lamp"}}}}`},
		{[]string{"paths", "/v0/lamps", "put", "responses", "413", "description"},
			`"Request Entity Too Large, with one of these reasons:\n\n- ` + "`too-large`" +
				`: The body has more than 100 bytes."`},
		{[]string{"paths", "/v0/lamps", "get", "responses", "400", "content", "application/json", "schema"},
			`{"$ref":"#/components/schemas/Reason","properties":{"reason":{"enum":["bad-body"]}}}`},
		{[]string{"paths", "/v0/lamps", "get", "responses", "413"}, `null`},
		{[]string{"paths", "/v0/lamps/{id}", "delete", "responses", "204"},
			`{"description":"It is done. There is no body."}`},
		{[]string{"paths", "/v0/lamps/{id}", "delete", "parameters"},
			`[{"name":"id","in":"path","required":true,"description":"Its number.","schema":{"type":"integer"}}]`},
		{[]string{"paths", "/v0/other", "get", "responses", "default"}, `{"description":"Of the other.","content":{
			"application/json":{"schema":{"$ref":"#/components/schemas/Reason"}}}}`},
		{[]string{"paths", "/v0/other", "get", "responses", "400", "content", "application/json", "schema"},
			`{"$ref":"#/components/schemas/Reason"}`},
		{[]string{"paths", "/v0/lamps", "get", "responses", "401", "headers", "WWW-Authenticate", "schema"},
			`{"const":"Bearer"}`},
	} {
		var want any
		if err := json.Unmarshal([]byte(c.want), &want); err != nil {
			t.Fatal(err)
		}
		if got := at(d, c.path...); !reflect.DeepEqual(got, want) {
			t.Errorf("%v is\n%v\nwant\n%v", c.path, got, want)
		}
	}
	s := Schema(Config{}, reflect.TypeFor[[]colour]())
	if !reflect.DeepEqual(at(s, "$defs", "Colour", "additionalProperties"), false) ||
		!reflect.DeepEqual(at(s, "items"), map[string]any{"$ref": "#/$defs/Colour"}) {
		t.Errorf("the schema of a file is %v", s)
	}
}

func TestNewPanics(t *testing.T) {
	for name, spoil := range map[string]func(*Config){
		"an example that is no body":        func(c *Config) { c.Calls[2].Example = `{"name": "a"}` },
		"parameters and no bad-body":        func(c *Config) { c.Calls[1].Refuses = nil },
		"a name in a path that is not said": func(c *Config) { c.Calls[4].Path = "/v0/rooms/{room}/{door}" },
		"words of a member that is not":     func(c *Config) { c.Words["Lamps.none"] = []string{"x"} },
		"words of a schema that is not":     func(c *Config) { c.Words["None.all"] = []string{"x"} },
		"a change of a schema that is not":  func(c *Config) { c.Mend["None"] = func(*huma.Schema) {} },
		"two types of one name":             func(c *Config) { c.Names[reflect.TypeFor[lamps]()] = "Lamp" },
	} {
		t.Run(name, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Error("it is made")
				}
			}()
			c := testConfig()
			spoil(&c)
			New(c)
		})
	}
}

// What is taken has the members that the schema wants, and is read the same again.
func FuzzBody(f *testing.F) {
	for _, body := range []string{`{"name": "a", "on": true}`, `{"name": "a", "bright": 1e999}`, `{"name": null, "on": true}`,
		`{"name": "a", "on": true, "bright": null}`, `{"name": "a", "name": "b"}`, `[]`, `null`, ``,
		"{\"name\": \"\xff\"}"} {
		f.Add([]byte(body))
	}
	a := New(testConfig())
	f.Fuzz(func(t *testing.T, body []byte) {
		var is, again lamp
		if a.read(body, &is) != nil {
			return
		}
		if (is.On != nil) == (is.Bright != nil) {
			t.Errorf("%q is taken as %+v", body, is)
		}
		if b, err := json.Marshal(is); err != nil || a.read(b, &again) != nil || !reflect.DeepEqual(is, again) {
			t.Errorf("%q is %+v, and then %+v, %v", body, is, again, err)
		}
	})
}
