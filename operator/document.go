// SPDX-License-Identifier: Apache-2.0

package operator

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"net/http"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/danielgtaylor/huma/v2"
)

const refs = "#/components/schemas/"

// registry makes the schemas of an API or of a file.
func registry(at string, names map[reflect.Type]string, as map[reflect.Type]reflect.Type) huma.Registry {
	r := huma.NewMapRegistry(at, func(t reflect.Type, _ string) string {
		for t.Kind() == reflect.Pointer {
			t = t.Elem()
		}
		if name := names[t]; name != "" || t.Name() == "" {
			return name
		}
		return string(unicode.ToUpper(rune(t.Name()[0]))) + t.Name()[1:]
	})
	for t, other := range as {
		r.RegisterTypeAlias(t, other)
	}
	return r
}

// Schema is the JSON Schema of a type for a document of its own, as that of a file, by the names and the words of a Config.
// Nothing in it may have a member that it does not name.
func Schema(c Config, t reflect.Type) map[string]any {
	r := registry("#/$defs/", c.Names, c.As)
	s := r.Schema(t, true, "")
	c.tidy(r, false)
	plain(s)
	whole := asJSON(s).(map[string]any)
	whole["$schema"] = "https://json-schema.org/draft/2020-12/schema"
	whole["$defs"] = asJSON(r.Map())
	return whole
}

// OneOf has a schema want exactly one of these members.
func OneOf(s *huma.Schema, members ...string) {
	for _, name := range members {
		s.OneOf = append(s.OneOf, &huma.Schema{Required: []string{name}})
	}
}

// Enum has a schema take these texts alone.
func Enum[T ~string](s *huma.Schema, words []T) {
	s.Enum = make([]any, len(words))
	for i, word := range words {
		s.Enum[i] = string(word)
	}
}

// complete adds to a call that huma has what its refusals are.
func (a *API) complete(c Call, size int64) {
	op := a.operation(c)
	delete(op.Responses, "default")
	for status, text := range map[string]string{"200": "It is done.", "204": "It is done. There is no body."} {
		if r := op.Responses[status]; r != nil {
			r.Description = text
		}
	}
	in := 0
	for _, p := range op.Parameters {
		if !slices.ContainsFunc(c.Refuses, func(r Reason) bool { return r.Word == BadBody }) {
			panic("operator: " + c.ID + " has parameters, and does not say that it refuses one that is wrong")
		}
		if p.In == "path" {
			in++
		}
	}
	if in != strings.Count(c.Path, "{") {
		panic("operator: " + c.ID + " does not say what each name in its path is") // huma sees none inside another type
	}
	refuses := slices.Clone(c.Refuses)
	if op.RequestBody != nil {
		body := op.RequestBody.Content[jsonType]
		body.Example = jsontext.Value(c.Example)
		op.Extensions = map[string]any{"x-max-body-bytes": size}
		refuses = append(refuses, Reason{http.StatusRequestEntityTooLarge, TooLarge,
			"The body has more than " + strconv.FormatInt(size, 10) + " bytes."})
	}
	op.Responses["401"] = &huma.Response{Description: "The token is not the API's. There is no body.",
		Headers: map[string]*huma.Param{"WWW-Authenticate": {Schema: &huma.Schema{Const: "Bearer"}}}}
	refusal := a.huma.OpenAPI().Components.Schemas.Schema(reflect.TypeOf(a.Refusal), true, "").Ref
	answer := func(text string, only *huma.Schema) *huma.Response {
		s := &huma.Schema{Ref: refusal}
		if only != nil {
			s.Properties = map[string]*huma.Schema{"reason": only}
		}
		return &huma.Response{Description: text, Content: map[string]*huma.MediaType{jsonType: {Schema: s}}}
	}
	slices.SortStableFunc(refuses, func(a, b Reason) int { return strings.Compare(a.Word, b.Word) })
	by := map[int][]Reason{}
	for _, r := range refuses {
		by[r.Status] = append(by[r.Status], r)
	}
	for status, all := range by {
		text, words := http.StatusText(status)+", with one of these reasons:\n", []string{}
		for _, r := range all {
			text += "\n- `" + r.Word + "`: " + r.Text
			words = append(words, r.Word)
		}
		only := new(huma.Schema)
		if Enum(only, words); c.Else != "" {
			only = nil
		}
		op.Responses[strconv.Itoa(status)] = answer(text, only)
	}
	if c.Else != "" {
		op.Responses["default"] = answer(c.Else, nil)
	}
}

func (a *API) operation(c Call) *huma.Operation {
	at := a.huma.OpenAPI().Paths[c.Path]
	for _, op := range []*huma.Operation{at.Get, at.Put, at.Post, at.Delete} {
		if op != nil && op.OperationID == c.ID {
			return op
		}
	}
	panic("operator: " + c.ID + " is of the method " + c.Method)
}

// describe is the document, once every call is there.
func (a *API) describe() any {
	all := a.huma.OpenAPI().Components.Schemas
	a.tidy(all, true)
	a.schedulable(all)
	for _, c := range a.Calls {
		op := a.operation(c)
		for _, p := range op.Parameters {
			plain(p.Schema)
			p.Description, p.Schema.Description = p.Schema.Description, ""
			p.Explode = nil // which is about lists alone
		}
		for _, r := range op.Responses {
			if body := r.Content[jsonType]; body != nil {
				plain(body.Schema)
			}
		}
		if op.RequestBody != nil {
			all.SchemaFromRef(op.RequestBody.Content[jsonType].Schema.Ref).AdditionalProperties = false
		}
	}
	return asJSON(a.huma.OpenAPI())
}

// tidy has the schemas say what the JSON is, and no more. In open ones a reader has to let members pass that it does not know.
func (c Config) tidy(all huma.Registry, open bool) {
	for name, change := range c.Mend {
		s := all.Map()[name]
		if s == nil {
			panic("operator: there is no schema " + name)
		}
		change(s)
	}
	for at, words := range c.Words {
		of, name, _ := strings.Cut(at, ".")
		s := all.Map()[of]
		if s != nil {
			s = s.Properties[name]
		}
		if s == nil {
			panic("operator: there is no member " + at)
		}
		for s.Items != nil {
			s = s.Items
		}
		if each, is := s.AdditionalProperties.(*huma.Schema); is {
			s = each
		}
		Enum(s, words)
	}
	for _, s := range all.Map() {
		if plain(s); open {
			s.AdditionalProperties = nil
		}
	}
}

// quoted is a word in a tag, which cannot have the backquotes of Markdown.
var quoted = regexp.MustCompile(`\B'([^' ]+)'\B`)

// plain takes away what huma says beyond JSON: how many bits Go has for a number, and that null stands for a member that is left
// out.
func plain(s *huma.Schema) {
	if s == nil {
		return
	}
	if s.Nullable = false; s.Type == huma.TypeInteger || s.Type == huma.TypeNumber {
		s.Format = ""
	}
	s.Description = quoted.ReplaceAllString(s.Description, "`$1`")
	for _, p := range s.Properties {
		plain(p)
	}
	plain(s.Items)
	if each, is := s.AdditionalProperties.(*huma.Schema); is {
		plain(each)
	}
}

func asJSON(v any) (plain any) {
	b, err := json.Marshal(v)
	if err == nil {
		err = json.Unmarshal(b, &plain)
	}
	if err != nil {
		panic(err)
	}
	return plain
}
