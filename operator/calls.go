// SPDX-License-Identifier: Apache-2.0

package operator

import (
	"cmp"
	"context"
	"errors"
	"reflect"

	"github.com/danielgtaylor/huma/v2"
)

// Call is one call of an API: what does it, and what the document says of it. Texts are Markdown.
type Call struct {
	Method, Path string
	ID           string // of the words of the path
	Group        string // the name of one
	Summary      string
	Text         string
	Example      string   // of the body
	Size         int64    // of the body at most, 0 for 64 KiB
	Refuses      []Reason // TooLarge aside, which every body can be
	Else         string   // what a refusal with any other status is, "" where there is none
	AnyQuery     bool     // the query may have names that its input does not
	Do           Doer
}

// Reason is a word of a refusal, with its status and what it says to a client.
type Reason struct {
	Status     int
	Word, Text string
}

// Doer is what a call does. Gives and Does make one.
type Doer func(*API, huma.Operation)

// Body is the input of a call that takes a body and nothing else.
type Body[B any] struct{ Body B }

type reply[O any] struct{ Body O }

// Gives is a call that is answered with what do gives. What it takes is an input of huma's.
func Gives[I, O any](do func(context.Context, *I) (O, error)) Doer {
	return func(a *API, op huma.Operation) {
		register(a, op, func(ctx context.Context, in *I) (*reply[O], error) {
			v, err := do(ctx, in)
			if err != nil {
				return nil, a.refusal(err)
			}
			return &reply[O]{v}, nil
		})
	}
}

// Does is a call that has no answer but that it is done.
func Does[I any](do func(context.Context, *I) error) Doer {
	return func(a *API, op huma.Operation) {
		register(a, op, func(ctx context.Context, in *I) (*struct{}, error) {
			if err := do(ctx, in); err != nil {
				return nil, a.refusal(err)
			}
			return nil, nil
		})
	}
}

// refusal is what an error of a call is answered with. Those of this package are what they say.
func (a *API) refusal(err error) huma.StatusError {
	if no, is := errors.AsType[Refusal](err); is {
		return no
	}
	return a.Refuse(err)
}

// Reference is a call that gives the document of the API itself.
func Reference() Doer {
	return func(a *API, op huma.Operation) {
		register(a, op, func(context.Context, *struct{}) (*reply[map[string]any], error) {
			return &reply[map[string]any]{a.document.(map[string]any)}, nil
		})
	}
}

func register[I, O any](a *API, op huma.Operation, do func(context.Context, *I) (*O, error)) {
	huma.Register(a.huma, op, do)
	if body, is := reflect.TypeFor[I]().FieldByName("Body"); is {
		a.bodies[reflect.PointerTo(body.Type)] = a.huma.OpenAPI().Components.Schemas.Schema(body.Type, false, "")
		if err := a.read([]byte(a.calls[op.OperationID].Example), reflect.New(body.Type).Interface()); err != nil {
			panic("operator: the example of " + op.OperationID + " is no body of it: " + err.Error())
		}
	}
}

func (a *API) add(c Call) {
	a.calls[c.ID] = c
	size := cmp.Or(c.Size, usualBody)
	op := huma.Operation{OperationID: c.ID, Method: c.Method, Path: c.Path, Summary: c.Summary, Description: c.Text,
		Tags: []string{c.Group}, MaxBodyBytes: size, BodyReadTimeout: bodyIn,
		SkipValidateBody: true, // see read
	}
	c.Do(a, op)
	a.complete(c, size)
}
