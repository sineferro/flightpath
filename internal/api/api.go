// SPDX-License-Identifier: Apache-2.0

// Package api serves the operator API of a site that has networks alone. It decides nothing: what is so and what may be done is
// the site's. The table in calls.go is all that it has, and package operator makes the API and its document of that.
package api

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"net/http"

	"github.com/danielgtaylor/huma/v2"
	"github.com/sineferro/libhootl/api/endpoint"
	"github.com/sineferro/libhootl/api/gqlguard"
	"github.com/sineferro/libhootl/api/operator"

	"github.com/sineferro/flightpath/internal/graph"
	"github.com/sineferro/flightpath/internal/held"
	"github.com/sineferro/flightpath/internal/site"
)

// Config is what the API is of.
type Config struct {
	Name     string
	Site     *site.Site
	StandIns map[string][]string // of each kind, what is assumed
	Log      *slog.Logger
	Design   graph.Design // of the files, for questions in GraphQL
}

type server struct {
	Config
	graph *graph.Graph
}

const graphqlPath = "/v0/graphql"

// handler serves the API, with the form that GraphQL has over HTTP where a question is asked.
func (s *server) handler(t operator.Tokens) http.Handler {
	api := s.api().Handler(t)
	questions := gqlguard.OverHTTP(api, nil)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == graphqlPath {
			questions.ServeHTTP(w, r)
			return
		}
		api.ServeHTTP(w, r)
	})
}

// Serve answers at the endpoint until ctx ends, and closes it. No call is under way any more when it returns. A panic in a call
// ends it too, and is its error.
func Serve(ctx context.Context, at *endpoint.Server, c Config) error {
	group, ctx := held.New(ctx)
	defer group.End()
	calls := (&server{Config: c, graph: graph.New(c.Design, c.Site.State)}).handler(at.Tokens())
	err := at.Serve(ctx, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Net/http takes a panic for the end of one connection.
		if err := held.Call(func() error { calls.ServeHTTP(w, r); return nil }); err != nil {
			group.Fail(err)
			panic(http.ErrAbortHandler)
		}
	}))
	return cmp.Or(err, group.Err())
}

// reasons are the words of the refusals, each with its status and what it says to a client.
var reasons = map[string]operator.Reason{
	"bad-question": {Status: http.StatusBadRequest, Text: "The question is not GraphQL, or does not fit the schema. `errors` " +
		"says where."},
	"too-deep": {Status: http.StatusBadRequest, Text: "The question goes more than 16 fields deep."},
	"too-much": {Status: http.StatusBadRequest, Text: "The question asks for more than one question may."},
	"bad-body": {Status: http.StatusBadRequest, Text: "The call is not as it is to be: a member is missing, unknown or of " +
		"another type, or a value is out of its range or no word, instant, length of time or whole path that the call knows."},
	"invalid":       {Status: http.StatusBadRequest, Text: "There is nothing of that name."},
	"no-entry":      {Status: http.StatusBadRequest, Text: "This run has given no act that number."},
	"past":          {Status: http.StatusBadRequest, Text: "The instant has passed."},
	"no-act":        {Status: http.StatusBadRequest, Text: "There is no such act, or it is none that can wait."},
	"not-snapshot":  {Status: http.StatusBadRequest, Text: "The file is broken, or is no snapshot."},
	"other-version": {Status: http.StatusBadRequest, Text: "The snapshot is of another version of the format."},
	"driven":        {Status: http.StatusConflict, Text: "A parent sets the facts of this run."},
	"free":          {Status: http.StatusConflict, Text: "This run has no parent: it was not started with `--driven`."},
	"out-of-step": {Status: http.StatusConflict, Text: "The number is neither the last again, with the same body, nor " +
		"the next. `expected` has the next."},
	"no-file":      {Status: http.StatusNotFound, Text: "No file can be read there, or none can be made."},
	"not-pending":  {Status: http.StatusConflict, Text: "The act is under way, or was done, refused or taken back."},
	"other-run":    {Status: http.StatusConflict, Text: "The status that is accepted is of an earlier run."},
	"conflict":     {Status: http.StatusConflict, Text: "The port has another plug."},
	"no-limit":     {Status: http.StatusConflict, Text: "The network's cables have no limit."},
	"no-fault":     {Status: http.StatusConflict, Text: "The network has no fault of this kind."},
	"no-manager":   {Status: http.StatusConflict, Text: "The subnet manager is not running."},
	"no-partition": {Status: http.StatusConflict, Text: "The network has no partition of this P_Key."},
	"no-switch":    {Status: http.StatusConflict, Text: "The network has no switch of this name with power."},
	"no-api":       {Status: http.StatusConflict, Text: "The network serves no API, or its enclosure has no power."},
	"network-down": {Status: http.StatusConflict, Text: "The network is not up."},
	"not-ended":    {Status: http.StatusConflict, Text: "What the network ran has not ended yet. Ask again."},
	"exists":       {Status: http.StatusConflict, Text: "There is a file of that name."},
	"other-site":   {Status: http.StatusConflict, Text: "The snapshot, or the state, is of other networks or cables."},
	"half-restored": {Status: http.StatusConflict, Text: "A fault or the partitions of a network are not as in the snapshot, " +
		"and all else is. The event says which."},
	"not-written": {Status: http.StatusInternalServerError, Text: "The file cannot be written, as on a full disk."},
	"no-answer":   {Status: http.StatusBadGateway, Text: "A network did not answer in 10 s. The act may have been done."},
	"not-started": {Status: http.StatusBadGateway, Text: "The network failed again. The status has why."},
	"stopping":    {Status: http.StatusServiceUnavailable, Text: "The program is being stopped."},
}

func refusals(words ...string) (all []operator.Reason) {
	for _, word := range words {
		r := reasons[word]
		r.Word = word
		all = append(all, r)
	}
	return all
}

func refused(word string) operator.Refusal {
	return operator.Refusal{Status: reasons[word].Status, Reason: word}
}

// refusal is an operator.Refusal, with what only some have.
type refusal struct {
	operator.Refusal
	Expected uint64            `json:"expected,omitzero" doc:"With 'out-of-step': the number that is expected."`
	Errors   gqlguard.Mistakes `json:"errors,omitempty" doc:"Why a question in GraphQL was refused, for people, ten at most."`
}

// inGraphQL gives a refusal of a question its errors, as GraphQL has them.
func inGraphQL(no huma.StatusError) any {
	is, own := no.(refusal)
	if !own {
		of := no.(operator.Refusal)
		is = refusal{Refusal: of}
	}
	if is.Errors == nil {
		is.Errors = gqlguard.Mistakes{{Message: cmp.Or(reasons[is.Reason].Text, is.Detail, is.Reason)}}
	}
	return is
}

func refuse(err error) huma.StatusError {
	if of, is := errors.AsType[refusal](err); is {
		return of
	}
	if of, is := errors.AsType[site.OutOfStep](err); is {
		return refusal{Refusal: refused("out-of-step"), Expected: of.Expected}
	}
	return refused(site.Reason(err))
}
