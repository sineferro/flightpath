// SPDX-License-Identifier: Apache-2.0

// Package words has how a report on a network reads: a title, a line for each figure in two columns, names as people count them,
// and four of a long list at most.
package words

import (
	"cmp"
	"fmt"
	"maps"
	"math/big"
	"regexp"
	"slices"
	"strings"
)

const (
	shown = 4   // names or reasons in one list
	wide  = 150 // columns
	left  = 32  // of them for the labels
)

// Title writes the first line of a report.
func Title(out *strings.Builder, text string) { wrap(out, "", 4, text) }

// Line writes text beside its label. What is too long goes on below it, and so does what is after a newline.
func Line(out *strings.Builder, label, text string) {
	wrap(out, fmt.Sprintf("  %-*s", left-2, label), left, text)
}

func wrap(out *strings.Builder, label string, indent int, text string) {
	line, start := label, true
	for part := range strings.SplitSeq(text, "\n") {
		for word := range strings.SplitSeq(part, " ") {
			if !start && len(line)+1+len(word) > wide {
				out.WriteString(line + "\n")
				line, start = strings.Repeat(" ", indent), true
			}
			if !start {
				line += " "
			}
			line, start = line+word, false
		}
		out.WriteString(line + "\n")
		line, start = strings.Repeat(" ", indent), true
	}
}

// Note is one thing to say of some names.
type Note struct {
	Why   string
	Names []string
}

// Merged has one note for each reason, with the names of all notes that have it.
func Merged(notes []Note) (out []Note) {
	for _, x := range notes {
		if i := slices.IndexFunc(out, func(y Note) bool { return x.Why == y.Why }); i >= 0 {
			out[i].Names = append(out[i].Names, x.Names...)
		} else {
			out = append(out, Note{x.Why, slices.Clone(x.Names)})
		}
	}
	return out
}

// List has a line for each reason.
func List(notes []Note) string {
	out := Merged(notes)
	var lines []string
	for _, x := range out[:min(shown, len(out))] {
		lines = append(lines, strings.TrimSuffix(x.Why+": "+Some(x.Names), ": "))
	}
	return cmp.Or(strings.Join(lines, "\n")+more(len(out)), "nothing")
}

// Some is the first of the names, as people count them, and how many more there are.
func Some(names []string) string {
	names = slices.Compact(Natural(names))
	return strings.Join(names[:min(shown, len(names))], ", ") + more(len(names))
}

func more(all int) string {
	if all <= shown {
		return ""
	}
	return fmt.Sprintf(" and %d more", all-shown)
}

var digits = regexp.MustCompile("[0-9]+")

// Natural sorts names as people count them, leaf-2 before leaf-10: for that all numbers are made as long.
func Natural(names []string) []string {
	out := make([]string, len(names))
	for i, s := range names {
		out[i] = digits.ReplaceAllStringFunc(s, func(d string) string { return strings.Repeat("\x00", max(0, 9-len(d))) + d })
	}
	slices.Sort(out)
	for i, s := range out {
		out[i] = strings.ReplaceAll(s, "\x00", "")
	}
	return out
}

// Keys has the names of a map as people count them.
func Keys[T any](m map[string]T) []string { return Natural(slices.Collect(maps.Keys(m))) }

// Texts has each as it is written.
func Texts[T fmt.Stringer](all []T) (out []string) {
	for _, x := range all {
		out = append(out, x.String())
	}
	return out
}

// Count is a number of things: 1 host, 2 hosts.
func Count(n int, what string) string {
	if n != 1 {
		what = strings.Replace(what+"s", "chs", "ches", 1)
	}
	return fmt.Sprint(n, " ", what)
}

// Rate is a number for people, with the fraction where it is no whole one.
func Rate(r *big.Rat) string {
	if r.IsInt() {
		return r.RatString()
	}
	return r.FloatString(1) + " (" + r.RatString() + ")"
}
