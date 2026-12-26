// SPDX-License-Identifier: Apache-2.0

package yamlfile

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"
)

type own string

func (o *own) UnmarshalYAML(n *yaml.Node) error {
	if *o = own(n.Value); *o != "good" {
		return fmt.Errorf("line %d: %q is not good", n.Line, n.Value)
	}
	return nil
}

// It reads itself, so what stands for it is its own to judge.
type size int

func (s *size) UnmarshalYAML(n *yaml.Node) error {
	*s = size(len(n.Value))
	return nil
}

type shared struct {
	Wide int `yaml:"wide"`
}

// What only this decoder reads: fields of another struct, aliases, keys that are numbers, times, and types that read themselves.
func TestOfYAML(t *testing.T) {
	type file struct {
		shared `yaml:",inline"`
		In     map[string]shared `yaml:"in"`
		Own    own               `yaml:"own"`
		Size   size              `yaml:"size"`
		For    *time.Duration    `yaml:"for"`
		At     time.Time         `yaml:"at"`
		Slots  map[int]string    `yaml:"slots"`
		Plain  string
	}
	// Serials and versions are texts without quotes too.
	v, err := readTank(headText+"names: [12345, 007, 1.10, 28.99, no]\n", 100)
	if err != nil || !slices.Equal(v.Names, []string{"12345", "007", "1.10", "28.99", "no"}) {
		t.Errorf("%+v, %v", v, err)
	}
	for _, c := range []struct{ text, says string }{
		{"wide: 1\nin: {a: &a {wide: 2}, b: {<<: *a}, c: *a}\nown: good\nsize: 1.5\n" +
			"for: 5m\nat: 2026-01-31T12:00:00Z\nslots: {1: a}\nplain: b", ""},
		{"plain: !!str true", ""}, {"plain: 2026-01-31", ""}, {"plain: no", ""}, {"plain: null", ""},
		{"in: {7: {wide: 0x10}}", ""},
		{"narrow: 1", "line 3: /narrow: the valid keys are apiVersion, at, for, in, kind, own, plain, size, slots, wide"},
		{"in: {a: &a {narrow: 2}, b: *a}", "line 3: /in/a/narrow: the valid keys are wide"},
		{"in: {a: {<<: {narrow: 1}}}", "line 3: /in/a/narrow: "},
		{"in: &a\n  <<: *a\n", "contains itself"},
		{"own: bad", `line 3: /own: "bad" is not good`},
		{"for: 1.5", "line 3: /for: a number, expected a length of time such as 5m"},
		{"in: {7: {wide: x}}", "line 3: /in/7/wide: text, expected a whole number"},
		{"for: long", "line 3: /for: text, expected a length of time such as 5m"},
		{"at: noon", "line 3: /at: text, expected a time such as 2026-01-31T12:00:00Z"},
		{"slots: {a: b}", "line 3: /slots/a: text, expected a whole number"},
	} {
		var v struct {
			APIVersion string `yaml:"apiVersion"`
			Kind       string `yaml:"kind"`
			File       file   `yaml:",inline"`
		}
		err := Read(strings.NewReader(headText+c.text), 1000, tanks, errForm, &v)
		if c.says == "" && err != nil || c.says != "" && (!errors.Is(err, errForm) || !strings.Contains(err.Error(), c.says)) {
			t.Errorf("%q: %v, want %q", c.text, err, c.says)
		}
	}
}
