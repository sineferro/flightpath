// SPDX-License-Identifier: Apache-2.0

package union

import "testing"

func TestSets(t *testing.T) {
	s := New[int32](6)
	for _, pair := range [][2]int32{{5, 4}, {3, 1}, {4, 3}, {4, 5}} {
		s.Join(pair[0], pair[1])
	}
	for x, want := range []int32{0, 1, 2, 1, 1, 1} {
		if got := s.Find(int32(x)); got != want {
			t.Errorf("%d is in the set of %d, want %d", x, got, want)
		}
	}
}
