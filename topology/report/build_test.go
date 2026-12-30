// SPDX-License-Identifier: Apache-2.0

package report

import (
	"os"
	"regexp"
	"runtime/debug"
	"strings"
	"testing"

	"github.com/sineferro/flightpath/topology/cabling"
)

// Reports are many small numbers in a small heap, so with the usual limit half of the time goes to the collector.
func TestMain(m *testing.M) {
	debug.SetGCPercent(400)
	m.Run()
}

func example(t testing.TB) string {
	t.Helper()
	text, err := os.ReadFile("../../examples/networks/rails.yaml")
	if err != nil {
		t.Fatal(err)
	}
	return string(text)
}

// but changes a file, each old text for the new one after it.
func but(t testing.TB, text string, pairs ...string) string {
	t.Helper()
	for i := 0; i < len(pairs); i += 2 {
		if strings.Count(text, pairs[i]) != 1 {
			t.Fatalf("%q is there %d times", pairs[i], strings.Count(text, pairs[i]))
		}
		text = strings.Replace(text, pairs[i], pairs[i+1], 1)
	}
	return text
}

func toldBy(t testing.TB, text string) Told {
	t.Helper()
	d, err := cabling.Read(strings.NewReader(text))
	if err != nil {
		t.Fatal(err)
	}
	return Cabled("compute", d)
}

func reported(t testing.TB, told Told) *Report {
	t.Helper()
	n, err := Of(told)
	if err != nil {
		t.Fatal(err)
	}
	return &Report{Networks: []Network{*n}}
}

func (r *Report) text(t testing.TB) string {
	t.Helper()
	var out strings.Builder
	if err := r.Write(&out); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

// scores is what follows the word for each thing that is intended, which TestScores has.
var scores = regexp.MustCompile(`(?m)^((?:  intended {22}| {32})(?:shape|blocking factor|worst-case throughput|rails) ` +
	`\S+: (?:yes|no))[,:].*$`)

// hold looks for the start of lines, written as label|value, with what is wrapped below them in the same line.
func hold(t *testing.T, got string, want ...string) {
	t.Helper()
	for line := range strings.Lines(got) {
		if len(line) > 151 {
			t.Errorf("%d columns: %s", len(line)-1, line)
		}
	}
	got = scores.ReplaceAllString(got, "$1")
	got = strings.NewReplacer("\n"+strings.Repeat(" ", 32), " ", "\n    ", " ").Replace(got)
	for _, w := range want {
		if label, value, ok := strings.Cut(w, "|"); ok {
			w = "\n  " + label + strings.Repeat(" ", 30-len(label)) + value
		}
		if !strings.Contains("\n"+got, w) {
			t.Errorf("no %q in\n%s", w, got)
		}
	}
}
