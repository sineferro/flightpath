// SPDX-License-Identifier: Apache-2.0

package operator

import (
	"context"
	"encoding/json/jsontext"
	"net/http"
	"reflect"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
)

// The words of the refusals of a schedule. A call that schedules has these two and what its acts are refused with.
const (
	Past  = "past"
	NoAct = "no-act"
)

// Due is an act that waits.
type Due struct {
	ID  int       `json:"id" doc:"The number to take it back by."`
	Due time.Time `json:"due" doc:"The instant that it is for."`
}

// act is what a schedule may have. Name is the path of the call with dashes, up to the parameter that it ends in, if any.
type act struct {
	name  string
	open  bool // it ends in a parameter
	body  reflect.Type
	later func(ctx context.Context, at time.Time, rest string, body []byte) (Due, error)
}

// Act is a call that does something now, and that a call of Schedules can have done at an instant: later takes the same input,
// and refuses all that can be told to be wrong before that. The input has a body, and a path may end in one parameter.
func Act[I, O any](now func(context.Context, *I) (O, error), later func(context.Context, time.Time, *I) (Due, error)) Doer {
	return func(a *API, op huma.Operation) {
		Gives(now)(a, op)
		body, _ := reflect.TypeFor[I]().FieldByName("Body")
		of := act{name: nameOf(op.Path), body: body.Type}
		if of.name, of.open = strings.CutSuffix(of.name, "{id}"); !of.open && of.name != op.OperationID {
			panic("operator: " + op.OperationID + " is not the path of the act with dashes")
		}
		of.later = func(ctx context.Context, at time.Time, rest string, body []byte) (Due, error) {
			in := new(I)
			v := reflect.ValueOf(in).Elem()
			if err := a.read(body, v.FieldByIndex(fieldOf(v, "Body")).Addr().Interface()); err != nil {
				return Due{}, Refusal{http.StatusBadRequest, BadBody}
			}
			if of.open {
				v.FieldByIndex(fieldOf(v, "ID")).SetString(rest)
			}
			return later(ctx, at, in)
		}
		a.acts = append(a.acts, of)
	}
}

func fieldOf(v reflect.Value, name string) []int {
	f, is := v.Type().FieldByName(name)
	if !is {
		panic("operator: an act has no " + name)
	}
	return f.Index
}

// nameOf is a path below its version, with dashes.
func nameOf(path string) string {
	_, below, _ := strings.Cut(strings.TrimPrefix(path, "/"), "/")
	return strings.ReplaceAll(below, "/", "-")
}

type addBody struct {
	Act   string         `json:"act" doc:"The name of the act, which is its path with dashes for slashes."`
	Body  jsontext.Value `json:"body" doc:"The body of that call."`
	At    *string        `json:"at,omitempty" doc:"The instant to do it at." format:"date-time"`
	After *Duration      `json:"after,omitempty" doc:"How long from now to do it."`
}

func (addBody) TransformSchema(_ huma.Registry, s *huma.Schema) *huma.Schema {
	s.Properties["body"] = &huma.Schema{Type: huma.TypeObject, Description: s.Properties["body"].Description}
	OneOf(s, "at", "after")
	return s
}

func (b addBody) due(now time.Time) (at time.Time, err error) {
	switch {
	case b.At != nil:
		if at, err = time.Parse(time.RFC3339, *b.At); err != nil {
			return at, Refusal{http.StatusBadRequest, BadBody}
		}
	default:
		at = now.Add(b.After.Duration)
	}
	if at = at.UTC(); at.Before(now) {
		return at, Refusal{http.StatusBadRequest, Past}
	} else if at.Year() > 9999 { // which RFC 3339 has no text for
		return at, Refusal{http.StatusBadRequest, BadBody}
	}
	return at, nil
}

// Schedules is a call that has an Act of the API done at an instant, by the clock that now reads.
func Schedules(now func() time.Time) Doer {
	return func(a *API, op huma.Operation) {
		a.adds = reflect.TypeFor[addBody]()
		Gives(func(ctx context.Context, in *Body[addBody]) (Due, error) {
			at, err := in.Body.due(now())
			if err != nil {
				return Due{}, err
			}
			for _, of := range a.acts {
				rest, is := strings.CutPrefix(in.Body.Act, of.name)
				if is && of.open == (rest != "") {
					return of.later(ctx, at, rest, in.Body.Body)
				}
			}
			return Due{}, Refusal{http.StatusBadRequest, NoAct}
		})(a, op)
	}
}

// schedulable has the schema of what a schedule takes name each act with its body.
func (a *API) schedulable(all huma.Registry) {
	if a.adds == nil {
		return
	}
	s := all.SchemaFromRef(all.Schema(a.adds, true, "").Ref)
	for _, of := range a.acts {
		name := &huma.Schema{Const: of.name}
		if of.open {
			name = &huma.Schema{Type: huma.TypeString, Pattern: "^" + of.name + "."}
		}
		s.AnyOf = append(s.AnyOf, &huma.Schema{Type: huma.TypeObject,
			Properties: map[string]*huma.Schema{"act": name, "body": all.Schema(of.body, true, "")}})
	}
}

type clearBody struct {
	ID  *int  `json:"id,omitempty" doc:"The number that the act was given."`
	All *bool `json:"all,omitempty" doc:"Every act that waits."`
}

func (clearBody) TransformSchema(_ huma.Registry, s *huma.Schema) *huma.Schema {
	s.Properties["all"].Const = true
	OneOf(s, "id", "all")
	return s
}

// Clears is a call that takes back one act that waits, by its number, or all of them.
func Clears(one func(id int) error, all func()) Doer {
	return Does(func(_ context.Context, in *Body[clearBody]) error {
		switch b := in.Body; {
		case b.ID != nil:
			return one(*b.ID)
		case !*b.All:
			return Refusal{http.StatusBadRequest, BadBody}
		}
		all()
		return nil
	})
}
