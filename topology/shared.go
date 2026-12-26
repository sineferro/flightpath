// SPDX-License-Identifier: Apache-2.0

package topology

import "math/big"

// What packages for one shape of fabric need too.

// Most is the value that is there most often, the largest of several. 0 is one only if there is no other.
func Most(times map[int]int) int { return most(times) }

// Compare is a/b against c/d, none of which is below 0.
func Compare(a, b, c, d int64) int { return compare(a, d, c, b) }

// BisectionFrom is the lower bound of the bisection bandwidth that a lower bound of the worst-case throughput gives.
func (f *Fabric) BisectionFrom(throughput *big.Rat) *big.Rat {
	rates := f.slowest()
	return f.rat(rounded(throughput, sum(rates[:len(rates)/2])))
}
