// SPDX-License-Identifier: Apache-2.0

package rails

import (
	"cmp"
	"maps"
	"math/bits"
	"slices"

	"github.com/sineferro/flightpath/internal/union"
)

// Word is a fixed word for the answer to a question.
type Word string

const (
	Yes  Word = "yes"
	No   Word = "no"
	Open Word = "cannot-be-told"
)

// Answer is that to "is it rail-optimized?".
type Answer struct {
	Word Word `json:"answer,omitempty"`
	// Certain says of a no that it holds however the hosts are grouped, or that the site gave the groups. Else it rests on
	// groups that were found, and may be a yes for others.
	Certain bool      `json:"certain,omitzero"`
	Kind    Kind      `json:"kind,omitempty"`    // of a yes
	Faults  []Fault   `json:"faults,omitempty"`  // of a no: all, not the first
	Missing []Missing `json:"missing,omitempty"` // what is not told and would be needed
	Groups  []Group   `json:"groups,omitempty"`
	// The rails that share a leaf, each set once. Sets that overlap say that groups pair their rails unlike.
	Sets  [][]int  `json:"sets,omitempty"`
	Alone []string `json:"alone,omitempty"` // hosts that share no number with another of their group: a yes says nothing of them

	// These need all numbers, planes and kinds, and are nil without. Pairs are of ports with one number in one group and plane,
	// Hosts those with every port right and working. Without the groups there are no pairs, and without a list no hosts.
	Pairs *Share `json:"pairs,omitempty"`
	Hosts *Share `json:"hosts,omitempty"`
	List  *List  `json:"list,omitempty"`
	// That pairs, hosts and list are for, in place of those that were found and are at fault.
	Regrouped []Group `json:"regrouped,omitempty"`

	Labels []string `json:"labels,omitempty"` // hosts whose labels may be wrong and not their cables
}

// Rule is a fixed word for what a fault breaks. docs/guides/fabric-report.md says what each means.
type Rule string

const (
	Numbered  Rule = "impossible-numbers"
	Planes    Rule = "planes-joined"
	NoCable   Rule = "no-cable"
	Leaves    Rule = "rail-on-several-leaves"
	Unlike    Rule = "group-on-different-leaves"
	Shared    Rule = "leaf-of-several-groups"
	Mixed     Rule = "other-rails-on-leaf"
	AllOnOne  Rule = "all-on-one-leaf"
	NotAsked  Rule = "not-asked-for"
	NotJoined Rule = "leaves-not-joined"
	Dead      Rule = "switch-down"
)

// Fault is what makes a no. What is empty does not matter to its rule.
type Fault struct {
	Rule     Rule        `json:"rule"`
	Host     string      `json:"host,omitempty"`
	Group    string      `json:"group,omitempty"` // or the first host of a group that was found
	Switches []string    `json:"switches,omitempty"`
	Cables   [][2]string `json:"cables,omitempty"` // that join two planes, as far as the cables show it
	Labels   []Label     `json:"labels,omitempty"`
	Found    bool        `json:"found,omitzero"` // whether it rests on groups that were found
}

// misplaced says that ports are on wrong leaves, which can make a leaf look as if it had other rails.
func (f Fault) misplaced() bool {
	return !slices.Contains([]Rule{Numbered, NoCable, NotJoined, Dead}, f.Rule) && f.Cables == nil
}

// What is a fixed word for something that is not told. docs/guides/fabric-report.md says what each means.
type What string

const (
	Numbers  What = "numbers"
	InPlanes What = "planes"
	HostKind What = "host-kind"
	HasRails What = "has-rails"
	InGroups What = "groups" // of the hosts that were found together with this one
	NoPair   What = "no-pair"
)

type Missing struct {
	What What   `json:"what"`
	Host string `json:"host,omitempty"`
}

type Group struct {
	Name  string `json:"name"` // or its first host where it was found
	Found bool   `json:"found,omitzero"`
	Hosts int    `json:"hosts"`
}

// Share is Good of Of; 0 of 0 is no share at all.
type Share struct {
	Good int `json:"good"`
	Of   int `json:"of"`
}

// Cabled answers for all cables, whether they work or not. For what was designed, ask it of a site with the cables of the design.
func Cabled(s Site) (Answer, error) {
	a, err := cabled(s)
	return a.Answer, err
}

// Now answers for what works now, held against the fabric as cabled: the ports that were meant, the groups, the list and the
// kind are those as cabled.
func Now(s Site) (Answer, error) {
	was, err := cabled(s)
	if err != nil {
		return Answer{}, err
	}
	v, err := read(s, true)
	if err != nil {
		return Answer{}, err
	}
	a, err := v.answer(&was)
	return a.Answer, err
}

// past is an answer with what one for now takes from it.
type past struct {
	Answer
	kind   Kind           // as the hosts show that are known to have rails, also if something else is wrong
	home   []int          // the group of each of them, for shares and list
	target map[number]int // the leaf of each number; nil without a list
}

func cabled(s Site) (past, error) {
	v, err := read(s, false)
	if err != nil {
		return past{}, err
	}
	return v.answer(nil)
}

func (v *view) answer(was *past) (past, error) {
	var a past
	var known []*host
	broken, unsaid := 0, 0
	for _, h := range v.hosts {
		switch {
		case h.class == Unsaid:
			unsaid++
		case h.class == Railed && h.wrong != nil:
			broken++
			a.Faults = append(a.Faults, Fault{Rule: Numbered, Host: h.name, Labels: h.wrong})
		case h.class == Railed:
			known = append(known, h)
		}
	}
	home, groups := homes(known)
	a.home, a.Groups = home, groups
	a.Faults = append(a.Faults, v.faults(known, a.home, a.Groups)...)
	a.Sets, a.Alone, a.Labels = sets(v.masks(known)), alone(known, a.home), v.odd(known)
	numbered, whole := true, true
	for _, h := range known {
		lacks := func(what What, not bool) {
			if whole = whole && !not; not {
				a.Missing = append(a.Missing, Missing{what, h.name})
			}
		}
		lacks(Numbers, slices.ContainsFunc(h.ports, func(p port) bool { return p.Rail == 0 }))
		lacks(InPlanes, slices.ContainsFunc(h.ports, func(p port) bool { return p.Plane == 0 }))
		numbered = numbered && whole
		lacks(HostKind, h.kind == nil)
	}
	if whole {
		if err := v.measure(&a, known, broken, was); err != nil {
			return past{}, err
		}
	}
	if err := v.join(&a, known, numbered, unsaid+broken == 0, was); err != nil {
		return past{}, err
	}
	if v.now {
		v.bury(&a)
	}
	for _, f := range a.Faults {
		if a.Certain = a.Certain || !f.Found; f.Found {
			a.Missing = append(a.Missing, Missing{InGroups, f.Group})
		}
	}
	if len(a.Faults) > 0 {
		a.Word, a.Certain = No, a.Certain || v.intent.OwnLeaves && v.anyhow(known, home, groups)
	} else {
		for _, h := range v.hosts {
			if h.class == Unsaid {
				a.Missing = append(a.Missing, Missing{HasRails, h.name})
			}
		}
		if len(a.Missing) == 0 && len(a.Alone) == len(known) {
			a.Missing = []Missing{{What: NoPair}}
		}
		if a.Word, a.Kind = Yes, a.kind; len(a.Missing) > 0 {
			a.Word, a.Kind = Open, ""
		}
	}
	slices.SortStableFunc(a.Missing, func(a, b Missing) int { return cmp.Compare(a.Host, b.Host) })
	a.Missing = slices.Compact(a.Missing)
	return a, nil
}

// join looks how the leaves are joined. Where ports are on wrong leaves it takes them as the list puts them. Without a list
// it can only see that every two leaves have a way, whatever their rails, and later that one is lost.
func (v *view) join(a *past, hosts []*host, numbered, all bool, was *past) error {
	unsure := false
	if slices.ContainsFunc(a.Faults, func(f Fault) bool { return !f.Found && f.misplaced() }) {
		if unsure = a.target == nil; !unsure {
			hosts = moved(hosts, a.home, a.target)
		} else if was != nil && was.kind != Optimized {
			return nil
		}
	}
	exact := numbered && all
	if was != nil && was.kind != "" { // ports that are down now make leaves look as if they shared no rail
		v.intent.Kind, exact = was.kind, false
	}
	up, err := v.ways()
	if err != nil {
		return err
	}
	kind, apart, err := v.kind(hosts, up, exact)
	if unsure && was == nil && kind != Optimized {
		return err
	}
	if len(apart) > 0 {
		a.Faults = append(a.Faults, Fault{Rule: NotJoined, Switches: v.names(apart...)})
	}
	if numbered {
		a.kind = kind
	}
	return err
}

// bury names what is dead once, as itself: a switch with ports of hosts that have rails, and any where leaves are not joined.
func (v *view) bury(a *past) {
	joined := !slices.ContainsFunc(a.Faults, func(f Fault) bool { return f.Rule == NotJoined })
	used := map[int]bool{}
	for _, h := range v.hosts {
		for _, p := range h.ports {
			used[p.at] = used[p.at] || h.class == Railed
		}
	}
	var dead []string
	for s, w := range v.switches {
		if w.Down && (used[s] || !joined && w.Level > 1) {
			dead = append(dead, w.Name)
		}
	}
	if dead != nil {
		a.Faults = append(a.Faults, Fault{Rule: Dead, Switches: dead})
	}
}

// homes has the group of each host: the site's, or the first of the hosts that it shares leaves with, as long as that goes. It
// takes cables that are down too: what is dead does not regroup hosts.
func homes(hosts []*host) (home []int, groups []Group) {
	named, at := map[string]int{}, map[int]int{} // the first host of a group, and at a switch
	in := union.New[int](len(hosts))
	for x, h := range hosts {
		if h.group != "" {
			if _, seen := named[h.group]; !seen {
				named[h.group] = x
			}
			in.Join(x, named[h.group])
			continue
		}
		for _, p := range h.ports {
			if _, seen := at[p.at]; !seen {
				at[p.at] = x
			}
			in.Join(x, at[p.at])
		}
	}
	for x, h := range hosts {
		g := len(groups)
		if first := in.Find(x); first < x {
			g = home[first]
		} else if h.group != "" {
			groups = append(groups, Group{Name: h.group})
		} else {
			groups = append(groups, Group{Name: h.name, Found: true})
		}
		groups[g].Hosts++
		home = append(home, g)
	}
	return home, groups
}

// anyhow says that no grouping has leaves of its own for each group: a host that is in none is of the one that it shares with.
func (v *view) anyhow(hosts []*host, home []int, groups []Group) bool {
	at, to := map[int]int{}, map[int]int{} // the group of the site at a leaf, and the one for each that was found
	for _, found := range []bool{false, true} {
		for x, h := range hosts {
			for _, p := range h.ports {
				if g, seen := at[p.at]; !groups[home[x]].Found {
					at[p.at] = home[x]
				} else if found && seen {
					to[home[x]] = g
				}
			}
		}
	}
	joined := slices.Clone(home)
	for x, g := range home {
		if into, seen := to[g]; seen {
			joined[x] = into
		}
	}
	return len(v.spread(hosts, joined, groups)) > 0
}

// alone has the hosts that share no number with another of their group.
func alone(hosts []*host, home []int) []string {
	count := map[number]int{}
	for x, h := range hosts {
		for _, p := range h.ports {
			count[number{home[x], p.Label}]++
		}
	}
	var out []string
	for x, h := range hosts {
		if !slices.ContainsFunc(h.ports, func(p port) bool { return count[number{home[x], p.Label}] > 1 }) {
			out = append(out, h.name)
		}
	}
	return out
}

func sets(on map[leaf]uint64) [][]int {
	var out [][]int
	for _, rails := range slices.Compact(slices.Sorted(maps.Values(on))) {
		var set []int
		for ; rails != 0; rails &= rails - 1 {
			set = append(set, bits.TrailingZeros64(rails)+1)
		}
		if set != nil {
			out = append(out, set)
		}
	}
	slices.SortFunc(out, slices.Compare[[]int])
	return out
}

// odd has the hosts with a number that no other has, and without one that two others have. Where the rails are told such a number
// is among them, or a fault.
func (v *view) odd(hosts []*host) (out []string) {
	mine := make([]uint64, len(hosts))
	var one, two uint64 // the rails that a host has, and that two have
	for x, h := range hosts {
		for _, p := range h.ports {
			mine[x] |= bit(p.Rail)
		}
		one, two = one|mine[x], two|one&mine[x]
	}
	for x, h := range hosts {
		if !v.told && mine[x]&^two != 0 && two&^mine[x] != 0 {
			out = append(out, h.name)
		}
	}
	return out
}
