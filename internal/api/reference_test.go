// SPDX-License-Identifier: Apache-2.0

package api

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/sineferro/libhootl/testing/reference"

	"github.com/sineferro/flightpath/internal/graph"
	"github.com/sineferro/flightpath/internal/site"
	"github.com/sineferro/libhootl/api/gqlcall"
)

func TestReference(t *testing.T) {
	reference.Matches(t, "schema.graphql", graph.Schema)
	b, err := json.Marshal(Document(), json.Deterministic(true), jsontext.WithIndent("  "))
	if err != nil {
		t.Fatal(err)
	}
	reference.Matches(t, "operator-api.json", string(b)+"\n")
}

// The document is read in docs/reference and as the program serves it, so only a whole address leads somewhere from both.
func TestTheDocumentLinksToPages(t *testing.T) {
	text, err := json.Marshal(Document())
	if err != nil {
		t.Fatal(err)
	}
	all := regexp.MustCompile(`\]\(([^)#]*)[^)]*\)`).FindAllSubmatch(text, -1)
	if len(all) == 0 {
		t.Error("there is no link")
	}
	for _, link := range all {
		page, is := strings.CutPrefix(string(link[1]), "https://github.com/sineferro/flightpath/blob/main/")
		if _, err := os.Stat(filepath.Join("..", "..", page)); !is || err != nil {
			t.Errorf("%s: %v", link[1], err)
		}
	}
}

// A type that is new may have a member of fixed words, and no list of them. What a refusal can say is with each call.
func TestFixedWordsAreListed(t *testing.T) {
	var doc struct {
		Components struct {
			Schemas map[string]struct {
				Properties map[string]struct {
					Type  string
					Enum  []string
					Items struct {
						Type string
						Enum []string
					}
				}
			}
		}
	}
	text, err := json.Marshal(Document())
	if err := errors.Join(err, json.Unmarshal(text, &doc, json.MatchCaseInsensitiveNames(true))); err != nil {
		t.Fatal(err)
	}
	fixed := map[string]bool{}
	for of := range words {
		_, member, _ := strings.Cut(of, ".")
		fixed[member] = true
	}
	for name, s := range doc.Components.Schemas {
		for member, is := range s.Properties {
			none := is.Type == "string" && is.Enum == nil || is.Items.Type == "string" && is.Items.Enum == nil
			if fixed[member] && none && name+"."+member != "Reason.reason" {
				t.Errorf("%s.%s does not say which words there are", name, member)
			}
		}
	}
}

// Every word is one of some call, and every call names words that there are. An error of the site has one of them.
func TestReasons(t *testing.T) {
	named := map[string]bool{}
	for _, c := range new(server).calls() {
		if c.Path == gqlcall.Path { // its words are not of the site
			continue
		}
		for _, r := range c.Refuses {
			if r.Text == "" {
				t.Errorf("%s names %s, which is no reason", c.ID, r.Word)
			}
			named[r.Word] = true
		}
	}
	if all := slices.Sorted(maps.Keys(reasons)); !slices.Equal(slices.Sorted(maps.Keys(named)), all) {
		t.Errorf("the calls name %v, and there are %v", slices.Sorted(maps.Keys(named)), all)
	}
	for _, word := range site.Words() {
		if !named[word] {
			t.Errorf("the site refuses with %s, and no call names it", word)
		}
	}
}
