// SPDX-License-Identifier: Apache-2.0

// Package union keeps disjoint sets of the numbers from 0 on.
package union

type Sets[T int | int32] []T

// New has each of n numbers in a set by itself.
func New[T int | int32](n int) Sets[T] {
	s := make(Sets[T], n)
	for i := range s {
		s[i] = T(i) // #nosec G115 -- n is a length that the caller bounds
	}
	return s
}

// Find is the least number of the set that x is in.
func (s Sets[T]) Find(x T) T {
	for s[x] != x {
		s[x] = s[s[x]]
		x = s[x]
	}
	return x
}

func (s Sets[T]) Join(a, b T) {
	a, b = s.Find(a), s.Find(b)
	s[max(a, b)] = min(a, b)
}
