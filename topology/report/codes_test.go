// SPDX-License-Identifier: Apache-2.0

package report

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

var code = regexp.MustCompile(`^[a-z]+(-[a-z]+)*$`)

// constants has the text of each constant that is declared with a type, by package and type.
func constants(t *testing.T, dirs ...string) map[string][]string {
	t.Helper()
	all := map[string][]string{}
	for _, dir := range dirs {
		files, err := filepath.Glob(dir + "/*.go")
		if err != nil || files == nil {
			t.Fatal(dir, err)
		}
		for _, file := range files {
			parsed, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.SkipObjectResolution)
			if err != nil {
				t.Fatal(err)
			}
			ast.Inspect(parsed, func(n ast.Node) bool {
				s, ok := n.(*ast.ValueSpec)
				if !ok || strings.HasSuffix(file, "_test.go") {
					return true
				}
				of := ""
				switch x := s.Type.(type) {
				case *ast.Ident:
					of = parsed.Name.Name + "." + x.Name
				case *ast.SelectorExpr:
					of = x.X.(*ast.Ident).Name + "." + x.Sel.Name
				}
				for _, v := range s.Values {
					if l, ok := v.(*ast.BasicLit); ok && l.Kind == token.STRING {
						text, _ := strconv.Unquote(l.Value)
						all[of] = append(all[of], text)
					}
				}
				return true
			})
		}
	}
	return all
}

// texts has a map of sentences by the plain text of its codes.
func texts[C ~string](of map[C]string) map[string]string {
	all := map[string]string{}
	for c, text := range of {
		all[string(c)] = text
	}
	return all
}

// Each type of code has a table in the guide with the codes that there are and no other, and with the sentences of the text
// report if it has some.
func TestTheGuideHasTheCodes(t *testing.T) {
	page, err := os.ReadFile("../../docs/guides/fabric-report.md")
	if err != nil {
		t.Fatal(err)
	}
	_, codes, _ := strings.Cut(string(page), "\n## The codes\n")
	codes, _, _ = strings.Cut(codes, "\n## ")
	tables := map[string]map[string]string{}
	for _, part := range strings.Split(codes, "\n### ")[1:] {
		title, table, _ := strings.Cut(part, "\n")
		rows := map[string]string{}
		for _, m := range regexp.MustCompile("(?m)^\\| `([^`]+)` \\| (.+) \\|$").FindAllStringSubmatch(table, -1) {
			rows[m[1]] = m[2]
		}
		tables[title] = rows
	}
	there := constants(t, "..", "../dragonfly", "../rails", ".")
	for title, c := range map[string]struct {
		of   string
		says map[string]string
	}{
		"What does not fit":                {"topology.Why", texts(whyText)},
		"What a bound rests on":            {"topology.By", texts(byText)},
		"Answers":                          {"rails.Word", texts(wordText)},
		"What makes a no on rails":         {"rails.Rule", texts(ruleText)},
		"What is not told of rails":        {"rails.What", nil},
		"Kinds of rails":                   {"rails.Kind", nil},
		"Why there is no list of moves":    {"rails.NoList", texts(noListText)},
		"Why there is no figure or answer": {"report.None", texts(noneText)},
		"What is intended":                 {"report.Ideal", texts(idealText)},
		"What it is off in":                {"report.Unit", nil},
		"Ways":                             {"report.Ways", texts(waysText)},
		"What no tolerance covers":         {"report.Uncovered", texts(uncoveredText)},
	} {
		want := slices.Sorted(slices.Values(there[c.of]))
		if len(want) < 2 || len(slices.Compact(slices.Clone(want))) != len(want) {
			t.Errorf("%s has %q", c.of, want)
		}
		if got := slices.Sorted(maps.Keys(tables[title])); !slices.Equal(got, want) {
			t.Errorf("%s: the guide has %q, and there are %q", title, got, want)
		}
		if got := slices.Sorted(maps.Keys(c.says)); c.says != nil && !slices.Equal(got, want) {
			t.Errorf("%s: sentences for %q, and there are %q", c.of, got, want)
		}
		for _, word := range want {
			if !code.MatchString(word) {
				t.Errorf("%s has %q, which is no code", c.of, word)
			}
			if says := c.says[word]; c.says != nil && (says == "" || !strings.Contains(tables[title][word], says)) {
				t.Errorf("%s: the guide does not have %q for %s", title, says, word)
			}
		}
		delete(tables, title)
	}
	if len(tables) > 0 {
		t.Errorf("the guide has more: %v", tables)
	}
}

// What the JSON has with a space in it is a cable, a technology, or one of the keys that are for people.
func wordsOnly(t *testing.T, r *Report) {
	t.Helper()
	text, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	var all any
	if err := json.Unmarshal(text, &all); err != nil {
		t.Fatal(err)
	}
	var look func(key string, v any)
	look = func(key string, v any) {
		switch v := v.(type) {
		case map[string]any:
			for k, x := range v {
				look(k, x)
			}
		case []any:
			for _, x := range v {
				look(key, x)
			}
		case string:
			people := slices.Contains([]string{"detail", "anyWay", "cause", "technology", "deviationAcceptedBy"}, key)
			if strings.Contains(v, " ") && !people {
				t.Errorf("%s is %q", key, v)
			}
		}
	}
	look("", all)
}
