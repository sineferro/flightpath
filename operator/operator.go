// SPDX-License-Identifier: Apache-2.0

// Package operator is what the operator APIs of several programs have in common around huma: a token, a fixed word for every
// refusal, bodies that are closed and answers that are open, and a document that says all of it. It knows nothing of what an API
// is for, and imports nothing of this module.
//
// Huma has its errors made by functions that are one for the whole process. Those are left as they are, as a program may serve
// two APIs: each API here makes its refusals of huma's errors itself, just before one is written.
package operator

import (
	"bytes"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"io"
	"maps"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humago"
)

// The words of the refusals that are made here.
const (
	NoRoute  = "no-route"
	NoMethod = "no-method"
	TooLarge = "too-large"
	BadBody  = "bad-body" // a name in the path and a value in the query are refused by it too
	// BrokenAnswer is a call that was done, and whose answer Config.Write has no JSON for.
	BrokenAnswer = "broken-answer"
)

const (
	usualBody = 64 << 10
	bodyIn    = 30 * time.Second // the body alone, as an act may take longer
)

// Refusal is a call that comes to nothing.
type Refusal struct {
	Status int    `json:"-"`
	Reason string `json:"reason" doc:"Why it came to nothing, a fixed word."`
}

func (r Refusal) Error() string           { return "operator: " + r.Reason }
func (r Refusal) GetStatus() int          { return r.Status }
func (Refusal) ContentType(string) string { return jsonType }

const jsonType = "application/json"

// Config is what one API has otherwise than another.
type Config struct {
	Info   huma.Info
	Token  string // what the document says of it
	Groups []*huma.Tag
	Calls  []Call

	// Names are the schemas' names of types whose own name says too little.
	Names map[reflect.Type]string
	// As has types whose JSON is that of another type.
	As map[reflect.Type]reflect.Type
	// Words are the texts that a member can be, or those that it is a list or a map of, by "Schema.member". They are for types of
	// packages that know nothing of an API.
	Words map[string][]string
	// Mend changes schemas of such types by their names.
	Mend map[string]func(*huma.Schema)

	// Refusal is a value of the type that Refuse gives, for its schema. It has a member reason.
	Refusal any
	// Refuse is the refusal that an error of a call is answered with, but for a Refusal, which is one.
	Refuse func(error) huma.StatusError
	// Write writes an answer as JSON.
	Write func(io.Writer, any) error
}

// API is the calls of a Config with their document.
type API struct {
	Config
	huma     huma.API
	mux      *http.ServeMux
	calls    map[string]Call               // by their ids
	bodies   map[reflect.Type]*huma.Schema // of a pointer to each
	acts     []act
	adds     reflect.Type // the body of the call that schedules them, nil without one
	document any
}

// New panics where the calls and the types do not fit together, whatever is asked of the API later.
func New(c Config) *API {
	a := &API{Config: c, mux: http.NewServeMux(), calls: map[string]Call{}, bodies: map[reflect.Type]*huma.Schema{}}
	format := huma.Format{Marshal: a.write, Unmarshal: a.read}
	a.huma = humago.New(a.mux, huma.Config{
		OpenAPI: &huma.OpenAPI{OpenAPI: "3.1.0", Info: &c.Info, Tags: c.Groups,
			Security: []map[string][]string{{"bearer": {}}},
			Components: &huma.Components{Schemas: registry(refs, c.Names, c.As),
				SecuritySchemes: map[string]*huma.SecurityScheme{
					"bearer": {Type: "http", Scheme: "bearer", Description: c.Token}}},
		},
		// "json" is what huma looks for where a type is one of JSON's many.
		Formats: map[string]huma.Format{jsonType: format, "json": format}, DefaultFormat: jsonType,
		Transformers: []huma.Transformer{a.refused, a.written},
	})
	a.huma.UseMiddleware(a.ask)
	takes := map[string][]string{} // the methods of each path
	for _, call := range c.Calls {
		a.add(call)
		if takes[call.Path] = append(takes[call.Path], call.Method); call.Method == http.MethodGet {
			takes[call.Path] = append(takes[call.Path], http.MethodHead) // which net/http takes for a GET
		}
	}
	for path, methods := range takes { // this takes what no pattern with a method does
		allow := strings.Join(slices.Sorted(slices.Values(methods)), ", ")
		a.mux.HandleFunc(path, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Allow", allow)
			a.answer(w, Refusal{http.StatusMethodNotAllowed, NoMethod})
		})
	}
	a.mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		a.answer(w, Refusal{http.StatusNotFound, NoRoute})
	})
	a.document = a.describe()
	return a
}

// Document is the OpenAPI document of the API, as JSON has it.
func (a *API) Document() any { return a.document }

// Handler serves the API to whoever gives the token.
func (a *API) Handler(token string) http.Handler {
	want := sha256.Sum256([]byte(token))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		scheme, given, _ := strings.Cut(r.Header.Get("Authorization"), " ")
		got := sha256.Sum256([]byte(given)) // so that the time tells no length either
		if !strings.EqualFold(scheme, "Bearer") || token == "" || subtle.ConstantTimeCompare(got[:], want[:]) != 1 {
			w.Header().Set("WWW-Authenticate", "Bearer")
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		r.Header.Del("Content-Type") // a body is read as JSON, whatever curl -d says of it
		a.mux.ServeHTTP(w, r)
	})
}

func (a *API) answer(w http.ResponseWriter, r Refusal) {
	w.Header().Set("Content-Type", jsonType)
	w.WriteHeader(r.Status)
	a.write(w, r) //nolint:errcheck // it can be written
}

// write says nothing of a client that has gone, for which huma would panic.
func (a *API) write(w io.Writer, v any) error {
	text, is := v.(answer)
	if !is {
		var b bytes.Buffer
		if err := a.Write(&b, v); err != nil {
			return err
		}
		text = b.Bytes()
	}
	w.Write(text) //nolint:errcheck // as said
	return nil
}

// answer is one that is JSON already.
type answer []byte

// written makes JSON of an answer while the status may still become another: huma would panic later.
func (a *API) written(c huma.Context, _ string, v any) (any, error) {
	var b bytes.Buffer
	if a.Write(&b, v) == nil {
		return answer(b.Bytes()), nil
	}
	r := Refusal{http.StatusInternalServerError, BrokenAnswer}
	c.SetHeader("Content-Type", jsonType)
	c.(*answering).refused = r.Status
	return r, nil
}

type inner = huma.Context // else its field would be in the way of its method

// answering is a call whose status may still become another.
type answering struct {
	inner
	refused int
}

func (c *answering) SetStatus(status int) {
	if c.refused != 0 {
		status = c.refused
	}
	c.inner.SetStatus(status)
}

var errQuery = &huma.ErrorDetail{Location: "query"}

// ask refuses a query that huma would take: with a name that is not known or is there twice, with an empty value, which huma
// takes for none, and with a number that JSON does not have, as NaN.
func (a *API) ask(c huma.Context, next func(huma.Context)) {
	c = &answering{inner: c}
	if a.calls[c.Operation().OperationID].AnyQuery {
		next(c)
		return
	}
	numbers := map[string]bool{}
	for _, p := range c.Operation().Parameters {
		if p.In == "query" {
			numbers[p.Name] = p.Schema.Type == huma.TypeNumber
		}
	}
	if len(numbers) > 0 {
		u := c.URL()
		q, err := url.ParseQuery(u.RawQuery)
		for name, values := range q {
			number, known := numbers[name]
			if !known || len(values) > 1 || values[0] == "" || number && !isNumber(values[0]) {
				err = errQuery
			}
		}
		if err != nil {
			huma.WriteErr(a.huma, c, http.StatusBadRequest, "", errQuery) //nolint:errcheck // the client may have gone
			return
		}
	}
	next(c)
}

func isNumber(text string) bool {
	v := jsontext.Value(text)
	return v.IsValid() && v.Kind() == jsontext.KindNumber
}

// refused makes an error of huma's one of this API's, and lets all else pass.
func (a *API) refused(c huma.Context, _ string, v any) (any, error) {
	e, is := v.(*huma.ErrorModel)
	if !is {
		return v, nil
	}
	r := Refusal{http.StatusBadRequest, BadBody}
	if e.Status == http.StatusRequestEntityTooLarge {
		r = Refusal{e.Status, TooLarge}
	}
	c.SetHeader("Content-Type", jsonType)
	c.(*answering).refused = r.Status
	return r, nil
}

var errMembers = errors.New("operator: a member is missing, or there is one too many")

// read reads a body. A member that is null counts as left out. What a member may be the call says, as it has words for that.
func (a *API) read(b []byte, v any) error {
	var members map[string]jsontext.Value
	if err := json.Unmarshal(b, &members); err != nil {
		return err
	}
	maps.DeleteFunc(members, func(_ string, v jsontext.Value) bool { return v.Kind() == jsontext.KindNull })
	if !fits(members, a.bodies[reflect.TypeOf(v)]) {
		return errMembers
	}
	b, err := json.Marshal(members)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v, json.RejectUnknownMembers(true))
}

// fits says whether a body has the members that its schema wants, and just one of those that exclude each other.
func fits(members map[string]jsontext.Value, s *huma.Schema) bool {
	has := func(s *huma.Schema) bool {
		return !slices.ContainsFunc(s.Required, func(name string) bool { return members[name] == nil })
	}
	some := 0
	for _, one := range s.OneOf {
		if has(one) {
			some++
		}
	}
	return has(s) && (len(s.OneOf) == 0 || some == 1)
}
