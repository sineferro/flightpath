// SPDX-License-Identifier: Apache-2.0

package words

import (
	"math/big"
	"slices"
	"strings"
	"testing"
)

func TestLists(t *testing.T) {
	names := strings.Fields
	for name, c := range map[string]struct {
		notes []Note
		want  string
	}{
		"none":              {nil, "nothing"},
		"as people count":   {[]Note{{"at", names("l10 l9/p2 l9/p10 l9")}}, "at: l9, l9/p2, l9/p10, l10"},
		"no more than four": {[]Note{{"at", names("e d c b a")}}, "at: a, b, c, d and 1 more"},
		"one reason twice":  {[]Note{{"x", names("b")}, {"y", nil}, {"x", names("a b")}}, "x: a, b\ny"},
		"many reasons": {[]Note{{"a", nil}, {"b", nil}, {"c", nil}, {"d", nil}, {"e", nil}, {"f", nil}},
			"a\nb\nc\nd and 2 more"},
	} {
		if got := List(c.notes); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

// A list is made from slices that the caller goes on with.
func TestMergedLeavesItsInput(t *testing.T) {
	in := append(make([]string, 0, 4), "a")
	Merged([]Note{{"x", in}, {"x", []string{"b"}}})
	if got := in[:2]; !slices.Equal(got, []string{"a", ""}) {
		t.Errorf("%q", got)
	}
}

func TestWrap(t *testing.T) {
	word := func(n int) string { return strings.Repeat("w", n) }
	for _, c := range []struct{ text, want string }{
		{word(100) + " " + word(wide-101), word(100) + " " + word(wide-101) + "\n"},
		{word(100) + " " + word(wide-100), word(100) + "\n    " + word(wide-100) + "\n"},
		{word(wide+1) + " b\nc", word(wide+1) + "\n    b\n    c\n"},
	} {
		var out strings.Builder
		if Title(&out, c.text); out.String() != c.want {
			t.Errorf("%q becomes\n%q, want\n%q", c.text, &out, c.want)
		}
	}
	var out strings.Builder
	if Line(&out, "radix", "a\nb"); out.String() != "  radix"+strings.Repeat(" ", 25)+"a\n"+strings.Repeat(" ", 32)+"b\n" {
		t.Errorf("%q", &out)
	}
}

func TestNumbers(t *testing.T) {
	for got, want := range map[string]string{
		Count(1, "switch"): "1 switch", Count(2, "switch"): "2 switches", Count(0, "host"): "0 hosts",
		Rate(big.NewRat(400, 1)): "400", Rate(big.NewRat(9600, 11)): "872.7 (9600/11)",
	} {
		if got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
}
