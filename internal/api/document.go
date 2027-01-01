// SPDX-License-Identifier: Apache-2.0

package api

import (
	"encoding/json/v2"
	"io"
	"maps"
	"reflect"
	"slices"

	"github.com/danielgtaylor/huma/v2"
	"github.com/sineferro/libhootl/api/eventlog"
	"github.com/sineferro/libhootl/api/operator"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/fabricapi"
	"github.com/sineferro/flightpath/internal/site"
	"github.com/sineferro/flightpath/network"
)

// pages is a whole address, as the document is read here and as the program serves it.
const pages = "https://github.com/sineferro/flightpath/blob/main/docs/"

const about = "The operator API of networks that [flightpath runs by itself](" + pages + "guides/alone.md). " +
	"The [contract](" + pages + "reference/contract.md) says what whoever drives them can rely on. " +
	"Every instant is in RFC 3339 and UTC, and a length of time is a text such as `20ms`, `30s` or `1m30s`. " +
	"A member of a body that is null counts as left out. An answer may have members that this document does not, and a later " +
	"release may give words beside those that it lists, as a `reason` or the `kind` of a change. A client has to take both.\n\n" +
	"A refusal has a `reason`, in fixed words. Beside those of each call, a " +
	"path that the API does not have is answered with 404 `no-route`, and a method that a path " +
	"does not take with 405 `no-method`, where `Allow` has those that it does. A call whose answer cannot be written as JSON " +
	"is answered with 500 `broken-answer`, and was done."

// Document is the OpenAPI document of the API.
func Document() any { return new(server).api().Document() }

func (s *server) api() *operator.API {
	return operator.New(operator.Config{
		Info: huma.Info{Title: "flightpath operator API", Version: "v0", Description: about,
			License: &huma.License{Name: "Apache-2.0", Identifier: "Apache-2.0"}},
		Token:  "The token of the file that `flightpath serve` names as `tokenFile`.",
		Groups: groups, Calls: s.calls(), Names: names, Words: words, Mend: mend,
		Refuse: refuse, Refusal: refusal{},
		Write: s.write,
	})
}

func (s *server) write(w io.Writer, v any) error {
	err := json.MarshalWrite(w, v, json.Deterministic(true))
	if err != nil {
		s.Log.Error("an answer of the API cannot be written as JSON", "error", err)
	}
	return err
}

// names are for types whose own name says too little.
var names = map[reflect.Type]string{
	reflect.TypeFor[refusal]():                      "Reason",
	reflect.TypeFor[eventlog.Changes[site.Event]](): "Changes",
	reflect.TypeFor[trust]():                        "Validity",
	reflect.TypeFor[fabricapi.State]():              "FactsState",
	reflect.TypeFor[fabricapi.Link]():               "SetLink",
	reflect.TypeFor[fabricapi.Enclosure]():          "SetEnclosure",
}

func texts[T ~string](all []T) (words []string) {
	for _, word := range all {
		words = append(words, string(word))
	}
	return words
}

// words is the texts that a member can be, or those that it is a list of, by its schema and its name.
var words = map[string][]string{
	"Cause.cause":      {site.PathOut, site.NoPower},
	"Event.kind":       slices.Sorted(maps.Keys(site.Kinds)),
	"Status.why":       slices.Sorted(slices.Values(site.Whys)),
	"Status.whyBefore": slices.Sorted(slices.Values(site.Lasting)),
	"Validity.why":     slices.Sorted(slices.Values(site.Whys)),
	"Doubted.doubts":   slices.Sorted(slices.Values(site.Lasting)),
	"Taken.doubts":     slices.Sorted(slices.Values(site.Lasting)),
	"Network.phase":    {string(network.Down), string(network.Starting), string(network.Up), string(network.Failed)},
	"Network.kind":     {site.Ethernet, site.InfiniBand, site.NVLink},
	"Network.reason":   texts(network.Reasons),
	"FaultAct.kind":    texts(fabric.Kinds),
	"Period.verdict":   texts(fabric.Verdicts),
	"Fault.kind":       texts(fabric.Kinds),
}

// mend is what package fabric and package site do not say of their types, as they know no API.
var mend = map[string]func(*huma.Schema){
	"Fault":    describeFault,
	"FaultAct": describeFault,
	"Event": func(s *huma.Schema) {
		text := "\n"
		for _, kind := range slices.Sorted(maps.Keys(site.Kinds)) {
			text += "\n- `" + kind + "`: " + site.Kinds[kind]
		}
		s.Properties["kind"].Description += text
	},
	"LinkAct":  oneChange,
	"FromBody": fileOrSnapshot,
	"Period": func(s *huma.Schema) {
		s.Properties["spoiled"].Description += " Flightpath looks at windows of about a second, and counts all of one that was " +
			"not in order. With 0.01 or less the verdict may still be `kept`."
		s.Properties["verdict"].Description += "\n" +
			"\n- `kept`: the cables were as fast as their limits, as far as flightpath can see." +
			"\n- `not-kept`: flightpath or the computer was too slow for more than a hundredth of the time, or lost packets, or" +
			" packets of cards were lost where their cable was full, or waited in a circle." +
			"\n- `cannot-tell`: nothing was sent, the period is under a second, or the computer does not say how busy it is."
	},
}

func describeFault(s *huma.Schema) {
	s.Properties["kind"].Description = "What is wrong."
	s.Properties["of"].Description = "Which one, where a network has more than one of the kind."
}
