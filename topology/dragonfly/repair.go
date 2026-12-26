// SPDX-License-Identifier: Apache-2.0

package dragonfly

import (
	"cmp"
	"maps"
	"slices"

	"github.com/sineferro/flightpath/topology"
)

// quota is how cables between groups are even: each two groups have few or many, a carrier has least or more, and no more than
// global, or than its part of the cables of its group.
type quota struct{ few, many, global, least int }

// wide is the cables between groups. between has them by the later group first.
type wide struct {
	between [][]int
	held    []int // by switch
}

func (w wide) pair(i, j int) *int { return &w.between[max(i, j)][min(i, j)] }

func (w wide) add(d *Dragonfly, c [2]int, n int) {
	*w.pair(d.group[c[0]], d.group[c[1]]) += n
	w.held[c[0]] += n
	w.held[c[1]] += n
}

// out is how many each group has.
func (w wide) out(most int) []int {
	out := make([]int, len(w.between))
	for i, row := range w.between {
		for j, have := range row[:i] {
			out[i] += min(have, most)
			out[j] += min(have, most)
		}
	}
	return out
}

// even is the rule: it takes global from the cables out of most groups. If the ports for these divide among the other groups and
// most pairs have their part in full, a pair that has less lacks cables. A pair may have one more where ports are empty.
func (d *Dragonfly) even(w wide) quota {
	out, others := usual(w.out(maxCables)), len(d.members)-1
	ports, pairs, whole := d.carriers()*up(out, d.carriers()), 0, 0
	for i, row := range w.between {
		pairs += i
		for _, cables := range row[:i] {
			if cables >= ports/others {
				whole++
			}
		}
	}
	few := max(1, out/others)
	if ports%others == 0 && 2*whole > pairs {
		few = max(few, ports/others)
	}
	return d.quota(out, few)
}

const maxCables = topology.MaxLinks

func (d *Dragonfly) quota(out, few int) quota {
	s := quota{few: few, many: few, global: up(out, d.carriers())}
	if max(d.carriers()*s.global, d.room) > few*(len(d.members)-1) {
		s.many++
	}
	s.least = min(s.global, few*(len(d.members)-1)/d.carriers())
	return s
}

// told is how many ports for cables to other groups most groups have, 0 where it cannot be told.
func (d *Dragonfly) told() int {
	near := (d.Routers - 1) * d.Trunk
	if d.Plus {
		near = d.Routers * d.Trunk
	}
	hosts, ports := make([]int, len(d.names)), map[string]int{}
	for _, s := range d.at {
		hosts[s]++
	}
	for _, s := range d.parts.Switches {
		forHosts, all := 0, 0
		for _, p := range s.Ports {
			if all += p.Count; p.Terminals {
				forHosts += p.Count
			}
		}
		if forHosts > 0 || d.Plus {
			ports[s.Name] = all - forHosts
		}
	}
	var free []int
	for s, name := range d.names {
		if d.spine(s) == d.Plus {
			free = append(free, max(0, ports[name]-near))
		}
	}
	return usual(free) * d.carriers()
}

// unlike calls do for each carrier and each two groups whose cables are not as many as the quota has.
func (d *Dragonfly) unlike(w wide, s quota, carrier func(at, want int), pair func(i, j, want int)) {
	fit := w.out(s.many) // without those that are too many for a pair
	for c, cables := range w.held {
		if want := min(max(cables, s.least), d.most(s, fit[d.group[c]])); d.spine(c) == d.Plus && cables != want {
			carrier(c, want)
		}
	}
	for i, row := range w.between {
		for j, have := range row[:i] {
			if want := min(max(have, s.few), s.many); have != want {
				pair(i, j, want)
			}
		}
	}
}

func (d *Dragonfly) most(s quota, out int) int { return max(s.global, up(out, d.carriers())) }

// Repair is what to change so that the fabric is Whole, as small as it finds one. As many cables as spare are to go anyhow,
// and so may be put in. There is none if groups have unlike switches, as cables do not mend that.
func (d *Dragonfly) Repair(spare int) (r topology.Repair, ok bool) {
	for _, m := range d.members {
		spines := 0
		for _, s := range m {
			if d.spine(s) {
				spines++
			}
		}
		if spines != d.Spines || len(m)-spines != d.Routers {
			return r, false
		}
	}
	var cables [][2]int // between groups
	w := wide{grid[int](len(d.members)), make([]int, len(d.names))}
	near := map[[2]string]int{} // in groups
	for _, t := range d.trunks {
		kind := d.kind(t)
		for _, rate := range t.rates {
			switch {
			case kind == neither || int(rate) != d.rates[kind]:
				r.Out = append(r.Out, d.named(t.a, t.b))
			case kind == global:
				c := [2]int{t.a, t.b}
				cables = append(cables, c)
				w.add(d, c, 1)
			default:
				near[d.named(t.a, t.b)]++
			}
		}
	}
	var pairs [][2]string
	for _, m := range d.members {
		for k, a := range m {
			for _, b := range m[k+1:] {
				if !d.Plus || d.level[a] != d.level[b] {
					pairs = append(pairs, d.named(a, b))
				}
			}
		}
	}
	r.Alike(near, pairs)
	out, in := d.outside(w, cables, len(r.Out)+spare, len(r.In))
	for _, c := range out {
		r.Out = append(r.Out, d.named(c[0], c[1]))
	}
	for _, c := range in {
		r.In = append(r.In, d.named(c[0], c[1]))
	}
	return r, true
}

func (d *Dragonfly) named(a, b int) [2]string { return [2]string{d.names[a], d.names[b]} }

// beyond and short are how many cables are above most, or lacking to least, by how often each number is there.
func beyond(times map[int]int, most int) (all int) {
	for have, n := range times {
		all += n * max(0, have-most)
	}
	return all
}

func short(times map[int]int, least int) (all int) {
	for have, n := range times {
		all += n * max(0, least-have)
	}
	return all
}

// outside tries each quota that the numbers of the groups suggest, and has the smallest change after which the rule finds the
// fabric even, of several the one that leaves the most cables. As many alike for all pairs always are, so there is one.
func (d *Dragonfly) outside(w wide, cables [][2]int, gone, put int) (out, in [][2]int) {
	times, others := map[int]int{}, len(d.members)-1
	for i, row := range w.between {
		for _, have := range row[:i] {
			times[have]++
		}
	}
	outs := map[int]bool{}
	for _, n := range w.out(maxCables) {
		outs[n] = true
	}
	for have := range times {
		outs[have*others] = true
	}
	tried := map[quota]int{} // the least that each can come to
	for n := range outs {
		s := d.quota(n, max(1, n/others))
		alike := d.quota(s.few*others, s.few)
		alike.many = s.few
		for _, s := range []quota{s, alike} {
			tried[s] = max(gone+beyond(times, s.many), put+short(times, s.few))
		}
	}
	by := make([][]int, len(d.names))
	for i, c := range cables {
		by[c[0]], by[c[1]] = append(by[c[0]], i), append(by[c[1]], i)
	}
	size, left := -1, 0
	for _, s := range slices.SortedFunc(maps.Keys(tried), func(a, b quota) int {
		return cmp.Or(tried[a]-tried[b], b.few-a.few, b.many-a.many, b.global-a.global)
	}) {
		for _, last := range []bool{false, true} {
			if size >= 0 && tried[s] > size {
				return out, in
			}
			m := mending{Dragonfly: d, quota: s, wide: w.clone(), cables: cables, by: by, gone: make([]bool, len(cables)),
				free: gone - put}
			m.mend(last)
			n, more := max(gone+len(m.out), put+len(m.in)), len(m.in)-len(m.out)
			if (size < 0 || n < size || n == size && more > left) && d.isEven(m.wide) {
				size, left, out, in = n, more, m.out, m.in
			}
		}
	}
	return out, in
}

func (w wide) clone() wide {
	c := wide{make([][]int, len(w.between)), slices.Clone(w.held)}
	for i, row := range w.between {
		c.between[i] = slices.Clone(row[:i])
	}
	return c
}

func (d *Dragonfly) isEven(w wide) bool {
	even := true
	d.unlike(w, d.even(w), func(_, _ int) { even = false }, func(_, _, _ int) { even = false })
	return even
}

// mending changes cables until they fill a quota.
type mending struct {
	*Dragonfly
	quota
	wide
	cables  [][2]int
	by      [][]int // the cables of each switch
	gone    []bool
	tops    []int // the most of a carrier, by group
	free    int   // how many can be put in for those that go
	out, in [][2]int
}

func (m *mending) take(i int) {
	m.gone[i] = true
	m.free++
	m.out = append(m.out, m.cables[i])
	m.add(m.Dragonfly, m.cables[i], -1)
}

func (m *mending) put(a, b int) {
	m.free--
	m.in = append(m.in, [2]int{a, b})
	m.add(m.Dragonfly, [2]int{a, b}, 1)
}

// gain is in how many places it helps to take a cable, less those where it is missed. Without the first it is far below 0.
func (m *mending) gain(c [2]int) (n int) {
	helps := false
	place := func(have, least, most int) {
		if have > most {
			helps = true
			n++
		} else if have <= least {
			n--
		}
	}
	place(*m.pair(m.group[c[0]], m.group[c[1]]), m.few, m.many)
	place(m.held[c[0]], m.least, m.tops[m.group[c[0]]])
	place(m.held[c[1]], m.least, m.tops[m.group[c[1]]])
	if !helps {
		return -4
	}
	return n
}

func (m *mending) mend(last bool) {
	for _, out := range m.wide.out(m.many) {
		m.tops = append(m.tops, m.most(m.quota, out))
	}
	var some []int
	for i, c := range m.cables {
		if m.gain(c) > -4 {
			some = append(some, i)
		}
	}
	if last {
		slices.Reverse(some)
	}
	lacks := func(i int) (n int) { // what is taken from groups with a carrier that has too few helps that one
		for _, s := range m.cables[i] {
			if m.held[m.neediest(m.group[s])] < m.least {
				n++
			}
		}
		return n
	}
	slices.SortStableFunc(some, func(i, j int) int { return lacks(j) - lacks(i) })
	for gain := 3; gain > -4; gain-- { // to take one never makes the gain of another larger
		for _, i := range some {
			if !m.gone[i] && m.gain(m.cables[i]) >= gain {
				m.take(i)
			}
		}
	}
	for i, row := range m.between {
		for j := range row[:i] {
			for row[j] < m.few {
				m.put(m.neediest(j), m.neediest(i))
			}
		}
	}
	for c := range m.held {
		for m.spine(c) == m.Plus && m.held[c] < m.least {
			m.feed(c)
		}
	}
}

// neediest is the carrier of a group that has the fewest cables.
func (m *mending) neediest(g int) int {
	best := -1
	for _, c := range m.members[g] {
		if m.spine(c) == m.Plus && (best < 0 || m.held[c] < m.held[best]) {
			best = c
		}
	}
	return best
}

// sum is the cables of a group to others.
func (m *mending) sum(g int) (all int) {
	for _, c := range m.members[g] {
		all += m.held[c]
	}
	return all
}

// feed gives a carrier that has too few one more: a cable that goes anyhow, or one of another carrier of its group.
func (m *mending) feed(c int) {
	g, to := m.group[c], -1
	for j := range m.members {
		if m.free > 0 && j != g && *m.pair(g, j) < m.many {
			if s := m.neediest(j); m.held[s] < m.most(m.quota, m.sum(j)+1) && (to < 0 || m.held[s] < m.held[to]) {
				to = s
			}
		}
	}
	if to >= 0 {
		m.put(c, to)
		return
	}
	best, end := -1, 0
	for _, rich := range m.members[g] {
		if m.spine(rich) != m.Plus || m.held[rich] <= m.least {
			continue
		}
		for _, i := range m.by[rich] {
			far := m.cables[i][0] + m.cables[i][1] - rich
			if s := m.neediest(m.group[far]); !m.gone[i] && m.held[s] < m.least && m.held[far] > m.least {
				m.take(i) // both ends are of use
				m.put(c, s)
				return
			} else if !m.gone[i] && best < 0 {
				best, end = i, far
			}
		}
	}
	m.take(best)
	m.put(c, end)
}
