// SPDX-License-Identifier: Apache-2.0

package cabling

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Rows writes rows of texts shorter, in their order: where in rows one after the other one number of a column goes up by 1 each
// time, and the rest is the same, there is one row for all, with a range as leaf-{1..8}. A column that stays as it is has none.
func Rows(rows [][]string) [][]string {
	var out [][]string
	for from := 0; from < len(rows); {
		first := split(rows[from])
		places, to := []int(nil), from+1 // which part of each column goes up, or stays
		for ; to < len(rows) && len(rows[to]) == len(first); to++ {
			next := make([]int, len(first))
			for i, parts := range split(rows[to]) {
				next[i] = goesUp(first[i], parts, to-from)
			}
			if slices.Contains(next, breaks) || places != nil && !slices.Equal(places, next) {
				break
			}
			places = next
		}
		row := slices.Clone(rows[from])
		for i, at := range places {
			if at != stays {
				parts := slices.Clone(first[i])
				n, _ := number(parts[at])
				parts[at] = fmt.Sprintf("{%d..%d}", n, n+to-from-1)
				row[i] = strings.Join(parts, "")
			}
		}
		out, from = append(out, row), to
	}
	return out
}

const (
	stays  = -1
	breaks = -2
)

var pieces = regexp.MustCompile(`[0-9]+|[^0-9]+`)

func split(row []string) (all [][]string) {
	for _, text := range row {
		all = append(all, pieces.FindAllString(text, -1))
	}
	return all
}

// goesUp is the only part in which two texts differ, if it is a number that is larger by that much.
func goesUp(a, b []string, by int) int {
	at := stays
	if len(a) != len(b) {
		return breaks
	}
	for i := range a {
		if a[i] == b[i] {
			continue
		}
		x, okX := number(a[i])
		y, okY := number(b[i])
		if at != stays || !okX || !okY || y != x+by {
			return breaks
		}
		at = i
	}
	return at
}

// number reads a number as a range writes it, so without a 0 before it.
func number(text string) (int, bool) {
	n, err := strconv.Atoi(text)
	return n, err == nil && n >= 0 && strconv.Itoa(n) == text
}

// expand has the rows that one with ranges stands for. The ranges pair up by order.
func expand(row ...string) ([][]string, error) {
	n, cols := 0, make([][]string, len(row))
	for i, text := range row {
		before, rest, has := strings.Cut(text, "{")
		if !has {
			continue
		}
		body, after, closed := strings.Cut(rest, "}")
		for part := range strings.SplitSeq(body, ",") {
			first, last, is := strings.Cut(part, "..")
			if !is {
				last = first
			}
			x, okX := number(first)
			y, okY := number(last)
			if !closed || !okX || !okY || x > y || y-x >= maxCables-len(cols[i]) || strings.Contains(after, "{") {
				return nil, fmt.Errorf("%w: %q has no range as leaf-{1..8}", ErrBroken, text)
			}
			for ; x <= y; x++ {
				cols[i] = append(cols[i], before+strconv.Itoa(x)+after)
			}
		}
		if n > 0 && len(cols[i]) != n {
			return nil, fmt.Errorf("%w: %q does not pair up with what is beside it", ErrBroken, text)
		}
		n = len(cols[i])
	}
	out := make([][]string, max(n, 1))
	for k := range out {
		for i, text := range row {
			if cols[i] != nil {
				text = cols[i][k]
			}
			out[k] = append(out[k], text)
		}
	}
	return out, nil
}
