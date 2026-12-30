// SPDX-License-Identifier: Apache-2.0

package report

import (
	"fmt"
	"math/big"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/sineferro/flightpath/topology"
	"github.com/sineferro/flightpath/topology/cabling"
	"github.com/sineferro/flightpath/topology/rails"
)

// Each case has what the report says of one thing that is intended, and whether a check passes.
func TestScores(t *testing.T) {
	const (
		blocking = `blocking: "1:1"`
		wanted   = "rails: 4\n"
		up6      = `  - {a: "leaf-{1..8}/p6", b: "spine-2/p{1..8}"}` + "\n"
		up7      = `  - {a: "leaf-{1..8}/p7", b: "spine-3/p{1..8}"}` + "\n"
		up8      = `  - {a: "leaf-{1..8}/p8", b: "spine-4/p{1..8}"}` + "\n"
		card1    = `{a: "host-{1..4}/hca0", b: "leaf-1/p{1..4}"}`
		whole    = "throughput: 1"
		one7     = `"leaf-{1..8}/p7", b: "spine-3/p{1..8}"`
		less7    = `"leaf-{2..8}/p7", b: "spine-3/p{2..8}"`
	)
	// The first two uplinks of leaves 3 and 4 are at each other's spine.
	swap := []string{`{a: "leaf-{1..8}/p5", b: "spine-1/p{1..8}"}`, `{a: "leaf-{1,2,4..8}/p5", b: "spine-1/p{1,2,4..8}"}`,
		`{a: "leaf-{1..8}/p6", b: "spine-2/p{1..8}"}`, `{a: "leaf-{1..3,5..8}/p6", b: "spine-2/p{1..3,5..8}"}
  - {a: leaf-3/p5, b: spine-2/p4}
  - {a: leaf-4/p6, b: spine-1/p3}`}
	for _, c := range []struct {
		name  string
		but   []string
		says  string
		meets bool
	}{
		{"as meant", nil, "blocking factor 1:1: yes, it is 1:1\n", true},
		{"better than meant", []string{blocking, `blocking: "2:1"`}, "blocking factor 2:1: yes, it is 1:1\n", true},
		{"no cable off", nil, "shape fat-tree: yes, off by 0 cables\n", true},
		{"a blocking factor", []string{up7, ""},
			"blocking factor 1:1: no, it is 4:3, 4/3 times that, by every leaf\n", false},
		{"one at a leaf", []string{`"leaf-{1..8}/p7", b: "spine-3/p{1..8}"`, `"leaf-{2..8}/p7", b: "spine-3/p{2..8}"`},
			"blocking factor 1:1: no, it is 4:3, 4/3 times that, by leaf-1\n", false},
		{"a blocking factor within", []string{up7, "", wanted, "tolerance: {blocking: \"4:3\"}\n"},
			"no, it is 4:3, 4/3 times that, by every leaf; within the tolerance of 4:3\n", false}, // a spine is empty
		{"one within a tolerance of another factor", []string{"shape: fat-tree\n", "", blocking, `blocking: "5:4"`, up7, "",
			wanted, "tolerance: {blocking: \"4:3\"}\n"},
			"blocking factor 5:4: no, it is 4:3, 16/15 times that, by every leaf; within the tolerance of 4:3\n", true},
		{"one beyond", []string{up7, "", up8, "", wanted, "tolerance: {blocking: \"3:2\"}\n"},
			"no, it is 2:1, 2 times that, by every leaf; beyond the tolerance of 3:2\n", false},
		{"one beyond, of another factor", []string{blocking, `blocking: "2:1"`, up6 + up7 + up8, "", wanted,
			"tolerance: {blocking: \"3:1\"}\n"},
			"blocking factor 2:1: no, it is 4:1, 2 times that, by every leaf; beyond the tolerance of 3:1\n", false},
		{"the worst of all ports and of those attached", []string{up8, `  - {a: "leaf-{2..8}/p8", b: "spine-4/p{2..8}"}
  - {a: host-9/hca0, b: leaf-1/p8}` + "\n", `"host-{5..8}"`, `"host-{5..9}"`},
			"blocking factor 1:1: no, it is 5:3, 5/3 times that, by leaf-1\n", false},
		{"the worst where fewer are attached", []string{up8, "", card1, "{a: host-1/hca0, b: leaf-1/p1}",
			`{a: "host-{5..8}/hca0", b: "leaf-5/p{1..4}"}`, "{a: host-5/hca0, b: leaf-5/p1}"},
			"blocking factor 1:1: no, it is 4:3, 4/3 times that, by every leaf\n", false},
		{"a cable between leaves", []string{`{a: "leaf-{1..8}/p5", b: "spine-1/p{1..8}"}`,
			`{a: "leaf-{3..8}/p5", b: "spine-1/p{3..8}"}` + "\n  - {a: leaf-1/p5, b: leaf-2/p5}"},
			"shape fat-tree: no, off by at most 2 cables, by leaf-1/p5 to leaf-2/p5\n", false},
		{"planes joined", []string{"{rail: 3, plane: 1}", "{rail: 1, plane: 2}", "{rail: 4, plane: 1}", "{rail: 2, plane: 2}",
			wanted, "rails: 2\n", `{a: "leaf-{1..8}/p5", b: "spine-1/p{1..8}"}`, `{a: "leaf-{1,2,5,6}/p5", b: "spine-1/p{1..4}"}`,
			up6, `  - {a: "leaf-{1,2,5,6}/p6", b: "spine-2/p{1..4}"}` + "\n",
			up7, `  - {a: "leaf-{3,4,7,8}/p5", b: "spine-3/p{1..4}"}` + "\n",
			up8, `  - {a: "leaf-{3,4,7,8}/p6", b: "spine-4/p{1..4}"}` + "\n  - {a: leaf-1/p7, b: spine-3/p5}\n"},
			"rails 2: no, off by 1 cable, by leaf-1/p7 to spine-3/p5\n", false},
		{"a cable missing", []string{`"leaf-{1..8}/p7", b: "spine-3/p{1..8}"`, `"leaf-{2..8}/p7", b: "spine-3/p{2..8}"`,
			blocking + "\n", "", wanted, "rails: 4\ntolerance: {cables: 1}\n"},
			"shape fat-tree: no, off by at most 1 cable, by leaf-1 to spine-3; within the tolerance of 1 cable\n", true},
		{"two that changed places", swap, "shape fat-tree: no, off by at most 2 cables, by ", false},
		{"two that may", append(swap, wanted, "rails: 4\ntolerance: {cables: 2}\n"),
			"; within the tolerance of 2 cables\n", true},
		{"two of which one may", append(swap, wanted, "rails: 4\ntolerance: {cables: 1}\n"),
			"; beyond the tolerance of 1 cable\n", false},
		{"two adapters that changed places", []string{card1, `{a: "host-{1,2,4}/hca0", b: "leaf-1/p{1,2,4}"}
  - {a: host-3/hca0, b: leaf-2/p3}
  - {a: host-3/hca1, b: leaf-1/p3}`,
			`{a: "host-{1..4}/hca1", b: "leaf-2/p{1..4}"}`, `{a: "host-{1,2,4}/hca1", b: "leaf-2/p{1,2,4}"}`},
			"rails 4: no, off by 2 cables, by host-3/hca0, host-3/hca1\n", false},
		{"an adapter without a cable", []string{card1, `{a: "host-{2..4}/hca0", b: "leaf-1/p{2..4}"}`, wanted,
			"rails: 4\ntolerance: {cables: 1}\n"},
			"rails 4: no, off by 1 cable, by host-1/hca0; within the tolerance of 1 cable\n", true},
		{"a throughput", []string{blocking, whole}, "worst-case throughput 1: yes, it is 1\n", true},
		{"one that is more than wanted", []string{blocking, `throughput: "1/2"`}, "throughput 1/2: yes, it is 1\n", true},
		{"one that is less", []string{blocking, whole, one7, less7},
			"worst-case throughput 1: no, it is 3/4, 3/4 times that, by leaf-1\n", false},
		{"one that is less, of half", []string{"shape: fat-tree\n", "", blocking, `throughput: "7/8"`, one7, less7},
			"worst-case throughput 7/8: no, it is 3/4, 6/7 times that, by leaf-1\n", false},
		{"one within", []string{"shape: fat-tree\n", "", blocking, whole + "\ntolerance: {throughput: 3/4}", one7, less7},
			"no, it is 3/4, 3/4 times that, by leaf-1; within the tolerance of 3/4\n", true},
		{"one beyond that is just below", []string{"shape: fat-tree\n", "", blocking,
			whole + "\ntolerance: {throughput: 4/5}", one7, less7},
			"no, it is 3/4, 3/4 times that, by leaf-1; beyond the tolerance of 4/5\n", false},
		{"what no number says", []string{wanted, "rails: 5\ntolerance: {cables: 99}\n"},
			"rails 5: no: 4 rails, and no number says how far off; beyond the tolerance of 99 cables\n", false},
		{"what is accepted", []string{wanted, "rails: 5\ndeviationAcceptedBy: Kim\n"}, "deviation accepted by: Kim\n", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := reported(t, toldBy(t, but(t, example(t), c.but...)))
			if text := r.text(t); !strings.Contains(text, c.says) || r.Met() != c.meets {
				t.Errorf("met is %v, no %q in\n%s", r.Met(), c.says, text)
			}
		})
	}
}

// One cable makes two pieces of three leaves on one spine. The number is there as where something does not fit as well, and no
// tolerance covers the pieces.
func TestScoreOfPieces(t *testing.T) {
	const net = `apiVersion: flightpath/v0
kind: Network
technology: "Ethernet 25"
lanes: 1
shape: fat-tree
tolerance: {cables: 1}
adapters:
  - {plane: 1}
hosts:
  "host-{1..6}": {}
switches:
  "leaf-{1..3}": {level: 1, plane: 1, ports: 3, hosts: 2}
  "spine-1": {level: 2, plane: 1, ports: 3, hosts: 0}
cables:
  - {a: "host-{1..2}/eth0", b: "leaf-1/swp{1..2}"}
  - {a: "host-{3..4}/eth0", b: "leaf-2/swp{1..2}"}
  - {a: "host-{5..6}/eth0", b: "leaf-3/swp{1..2}"}
  - {a: "leaf-{1..2}/swp3", b: "spine-1/swp{1..2}"}
`
	r := reported(t, toldBy(t, net))
	const want = "shape fat-tree: no: 2 pieces, off by at most 1 cable, by leaf-3 to spine-1; " +
		"a tolerance of 1 cable does not cover\n"
	if text := r.text(t); !strings.Contains(text, want) || r.Met() {
		t.Errorf("met is %v, no %q in\n%s", r.Met(), want, text)
	}
	if i := r.Networks[0].Intended[0]; i.Pieces != 2 || i.Off != "1" || i.Unit != Cables || i.Tolerance != "1" {
		t.Errorf("%+v", i)
	}
}

// To move cables does not mend a switch that is down, so no number says how far off that is.
func TestWhatMovesDoNotMend(t *testing.T) {
	told := toldBy(t, but(t, example(t), `{a: "host-{1..4}/hca0", b: "leaf-1/p{1..4}"}`,
		`{a: "host-{1,2,4}/hca0", b: "leaf-1/p{1,2,4}"}
  - {a: host-3/hca0, b: leaf-2/p3}
  - {a: host-3/hca1, b: leaf-1/p3}`,
		`{a: "host-{1..4}/hca1", b: "leaf-2/p{1..4}"}`, `{a: "host-{1,2,4}/hca1", b: "leaf-2/p{1,2,4}"}`))
	told.Now, told.Switches[7].Down = true, true
	const want = "rails 4: no, and no number says how far off, by host-3/hca0, host-3/hca1, leaf-8\n"
	if text := reported(t, told).text(t); !strings.Contains(text, want) {
		t.Errorf("no %q in\n%s", want, text)
	}
}

// One network that is not met is enough.
func TestMetIsOfAll(t *testing.T) {
	right := Network{Intended: []Intended{{Is: rails.Yes, Passes: true}}}
	off := Network{Intended: []Intended{{Is: rails.Yes, Passes: true}, {Is: rails.No}}}
	if r := (&Report{Networks: []Network{right, right}}); !r.Met() {
		t.Error("two that are right are not met")
	}
	if r := (&Report{Networks: []Network{right, off}}); r.Met() {
		t.Error("one that is off is met")
	}
}

// Cabled has what is wanted, and the keys by which the file would tell what it does not.
func TestCabled(t *testing.T) {
	told := toldBy(t, but(t, example(t), "rails: 4\n",
		"rails: 4\nthroughput: 2/3\ntolerance: {blocking: \"3:1\", throughput: 1/2, cables: 2}\ndeviationAcceptedBy: Kim\n"))
	want := Want{Shape: "fat-tree", Blocking: big.NewRat(1, 1), Throughput: big.NewRat(2, 3), Rails: 4,
		Tolerance: cabling.Tolerance{Blocking: big.NewRat(3, 1), Throughput: big.NewRat(1, 2), Cables: 2}}
	if !reflect.DeepEqual(told.Want, want) || told.AcceptedBy != "Kim" || told.Now {
		t.Errorf("%+v, accepted by %q", told.Want, told.AcceptedBy)
	}
	h, l := told.Hosts[4], told.Switches[0]
	if h.Name != "host-5" || h.Key != "hosts.host-5" || h.Group != "group-2" ||
		h.Ports[2] != (Adapter{Port{"host-5/hca2", "adapters.3", "NDR", 4}, 3, 1}) {
		t.Errorf("%+v", h)
	}
	if l.Key != "switches.leaf-1" || l.Level != 1 || l.Ports[3].Joins != Hosts || l.Ports[4].Joins != Switches ||
		l.Ports[4].Name != "leaf-1/p5" {
		t.Errorf("%+v", l)
	}
}

// No tolerance covers hosts that are cut off, or a network in more pieces than it is meant to be in, whatever else is off and
// whichever ideal it is for. Somebody can still accept them.
func TestNoToleranceOfWhatIsCutOff(t *testing.T) {
	tree := func(t *testing.T, a cabling.Ask) Told {
		a.Hosts, a.Radix = 8, 4
		told := made(t, a)
		told.Want.Blocking, told.Want.Tolerance = big.NewRat(1, 1), cabling.Tolerance{Cables: 99, Blocking: big.NewRat(2, 1)}
		return told
	}
	railed := func(t *testing.T) Told {
		told := toldBy(t, example(t))
		told.Want.Tolerance = cabling.Tolerance{Cables: 99, Blocking: big.NewRat(2, 1)}
		return told
	}
	lose := func(told *Told, ends ...string) {
		told.Cables = slices.DeleteFunc(told.Cables, func(c Link) bool { return joins(c, ends) })
	}
	down := func(told *Told, ends ...string) {
		told.Now = true
		for i, c := range told.Cables {
			if joins(c, ends) {
				told.Cables[i].Down = "pulled"
			}
		}
	}
	for name, c := range map[string]struct {
		of        Ideal
		told      func(t *testing.T) Told
		uncovered Uncovered
	}{
		"a leaf without a cable up, and one cable too many elsewhere": {OfShape, func(t *testing.T) Told {
			return toldBy(t, cutAndMore)
		}, InPieces},
		"a group of a dragonfly": {OfShape, func(t *testing.T) Told {
			told := made(t, cabling.Ask{Shape: cabling.Classic, Hosts: 72, Radix: 7})
			told.Want.Tolerance.Cables = 99
			told.Cables = slices.DeleteFunc(told.Cables, func(c Link) bool {
				return strings.HasPrefix(c.A, "group-") && (groupOf(c.A) == "group-1") != (groupOf(c.B) == "group-1")
			})
			return told
		}, InPieces},
		"halves by cables that are down": {OfBlocking, func(t *testing.T) Told {
			told := tree(t, cabling.Ask{})
			down(&told, "leaf-1/ spine-2/", "leaf-2/ spine-2/", "leaf-3/ spine-1/", "leaf-4/ spine-1/")
			return told
		}, InPieces},
		"halves by cables that are not there": {OfBlocking, func(t *testing.T) Told {
			told := tree(t, cabling.Ask{})
			lose(&told, "leaf-1/ spine-2/", "leaf-2/ spine-2/", "leaf-3/ spine-1/", "leaf-4/ spine-1/")
			return told
		}, InPieces},
		"a host with its cable down, and a cable up elsewhere": {OfBlocking, func(t *testing.T) Told {
			told := tree(t, cabling.Ask{})
			down(&told, "host-1/ leaf-1/", "leaf-2/ spine-2/")
			return told
		}, HostsCutOff},
		"a host without a cable": {OfRails, func(t *testing.T) Told {
			told := railed(t)
			lose(&told, "host-1/ leaf-")
			return told
		}, HostsCutOff},
		"a host with all its cables down": {OfRails, func(t *testing.T) Told {
			told := railed(t)
			down(&told, "host-1/ leaf-")
			return told
		}, HostsCutOff},
		"one adapter of a host": {OfRails, func(t *testing.T) Told {
			told := railed(t)
			lose(&told, "host-1/ leaf-1/")
			return told
		}, ""},
		"one of them down": {OfRails, func(t *testing.T) Told {
			told := railed(t)
			down(&told, "host-1/ leaf-1/")
			return told
		}, ""},
		"one plane of two that are apart": {OfBlocking, func(t *testing.T) Told {
			told := tree(t, cabling.Ask{Planes: 2})
			lose(&told, "p1-leaf-1/ p1-spine-1/")
			return told
		}, ""},
		"rails that are apart": {OfShape, func(t *testing.T) Told {
			told := railed(t)
			told.Want.Shape = RailOnly
			told.Cables = slices.DeleteFunc(told.Cables, func(c Link) bool { return strings.HasPrefix(c.B, "spine-") })
			for i, c := range told.Cables { // the second group is on the leaves of the first
				if host, port, _ := strings.Cut(c.A, "/"); host > "host-4" {
					told.Cables[i].B = "leaf-" + string(port[3]+1) + "/p" + string(host[5])
				}
			}
			lose(&told, "host-1/ leaf-1/")
			return told
		}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			told := c.told(t)
			r := reported(t, told)
			n := &r.Networks[0]
			i := n.Intended[slices.IndexFunc(n.Intended, func(i Intended) bool { return i.What == c.of })]
			if i.Is != rails.No || i.Off == "" || i.Uncovered != c.uncovered || i.Passes != (c.uncovered == "") {
				t.Errorf("%+v\n%s", i, r.text(t))
			}
			if n.AcceptedBy = "Kim"; !r.Met() {
				t.Error("it is accepted, and not met")
			}
		})
	}
}

const ideals = "apiVersion: flightpath/v0\nkind: Network\ntechnology: NDR\nlanes: 4\nthroughput: \"1\"\nblocking: \"1:1\"\n"
const twoPlanes = ideals + "shape: fat-tree\nadapters: [{plane: 1}, {plane: 2}]\nhosts: {\"host-{1..4}\": {}}\n" +
	"switches: {leaf-1: {level: 1, plane: 1, ports: 4, hosts: 4},\n" +
	"  leaf-2: {level: 1, plane: 2, ports: 4, hosts: 4}}\ncables:\n"

// Each figure of a network in pieces is the worst of one piece, so all of them may be as wanted.
func TestNothingIsAsWantedWhereHostsAreCutOff(t *testing.T) {
	const one = ideals + "adapters: [{plane: 1}]\nhosts: {\"host-{1..4}\": {}}\n" +
		"switches: {\"leaf-{1..2}\": {level: 1, plane: 1, ports: 4, hosts: 4}}\ncables:\n"
	all := one + "  - {a: \"host-{1..4}/hca0\", b: \"leaf-1/p{1..4}\"}\n"
	pulled := func(ports ...string) func(*Told) { return func(told *Told) { pull(told, ports) } }
	for name, c := range map[string]struct {
		file   string
		change func(*Told)
		why    Uncovered
	}{
		"each plane has all its hosts": {twoPlanes + "  - {a: \"host-{1..4}/hca0\", b: \"leaf-1/p{1..4}\"}\n" +
			"  - {a: \"host-{1..4}/hca1\", b: \"leaf-2/p{1..4}\"}\n", nil, ""},
		"each plane has other hosts": {twoPlanes + "  - {a: \"host-{1..2}/hca0\", b: \"leaf-1/p{1..2}\"}\n" +
			"  - {a: \"host-{1..2}/hca1\", b: \"leaf-1/p{3..4}\"}\n  - {a: \"host-{3..4}/hca0\", b: \"leaf-2/p{1..2}\"}\n" +
			"  - {a: \"host-{3..4}/hca1\", b: \"leaf-2/p{3..4}\"}\n", nil, HostsCutOff},
		"leaves that nobody told to be rails": {strings.Replace(one, "[{plane: 1}]", "[{plane: 1}, {plane: 1}]", 1) +
			"  - {a: \"host-{1..4}/hca0\", b: \"leaf-1/p{1..4}\"}\n  - {a: \"host-{1..4}/hca1\", b: \"leaf-2/p{1..4}\"}\n",
			func(told *Told) {}, InPieces},
		"a host without a cable": {one + "  - {a: \"host-{1..3}/hca0\", b: \"leaf-1/p{1..3}\"}\n", nil, HostsCutOff},
		"all are joined":         {all, pulled(), ""},
		"one cable is down":      {all, pulled("host-1/hca0"), HostsCutOff},
		"most cables are down":   {all, pulled("host-1/hca0", "host-2/hca0"), HostsCutOff},
	} {
		t.Run(name, func(t *testing.T) {
			told := toldBy(t, c.file)
			if c.change != nil {
				c.change(&told)
			}
			r := reported(t, told)
			n := &r.Networks[0]
			if want := map[bool]int{true: 3, false: 2}[told.Want.Shape != ""]; len(n.Intended) != want {
				t.Fatalf("%d ideals, want %d", len(n.Intended), want)
			}
			for _, i := range n.Intended {
				if i.Passes != (c.why == "") || i.Uncovered != c.why || (i.Is == rails.Yes) != (c.why == "") {
					t.Errorf("%+v", i)
				}
				if c.why != "" && (i.Is != rails.No || i.Found+i.Off+string(i.Unit) != "" || i.Between != nil) {
					t.Errorf("a figure of a piece is in the answer: %+v", i)
				}
			}
			text := r.text(t)
			if strings.Contains(text, "no: hosts that are cut off") != (c.why == HostsCutOff) ||
				strings.Contains(text, "no: 2 pieces") != (c.why == InPieces) {
				t.Error(text)
			}
			if r.Met() != (c.why == "") {
				t.Errorf("met is %v", r.Met())
			}
			if n.AcceptedBy = "Kim"; !r.Met() {
				t.Error("it is accepted, and not met")
			}
		})
	}
}

// pull has the cables at these ports of hosts down.
func pull(told *Told, ports []string) {
	told.Now = true
	for i, c := range told.Cables {
		if slices.Contains(ports, c.A) {
			told.Cables[i].Down = "pulled"
		}
	}
}

// Every set of cables that are down, in two planes of a leaf each: it is as intended for as long as every two hosts have a plane
// in common. A host that is in both passes nothing on for others.
func TestHostsInTwoPlanes(t *testing.T) {
	var ports []string
	for host := range 4 {
		for plane := range 2 {
			ports = append(ports, fmt.Sprintf("host-%d/hca%d", host+1, plane))
		}
	}
	cut := 0
	for set := range 1 << len(ports) {
		var down []string
		for i, p := range ports {
			if set>>i&1 == 1 {
				down = append(down, p)
			}
		}
		apart := false
		for a := range 4 {
			for b := range a {
				up := ^set >> (2 * a) & (^set >> (2 * b)) & 3
				apart = apart || up == 0
			}
		}
		if apart {
			cut++
		}
		told := toldBy(t, twoPlanes+"  - {a: \"host-{1..4}/hca0\", b: \"leaf-1/p{1..4}\"}\n"+
			"  - {a: \"host-{1..4}/hca1\", b: \"leaf-2/p{1..4}\"}\n")
		pull(&told, down)
		r := reported(t, told)
		if r.Met() == apart {
			t.Errorf("without %v it is met: %v\n%s", down, r.Met(), r.text(t))
		}
	}
	if cut == 0 || cut == 1<<len(ports) {
		t.Errorf("%d are cut off", cut)
	}
}

// An adapter in no rail, as for storage, has leaves of its own in the plane of the rails.
func TestAdaptersInNoRailArePiecesOfTheirOwn(t *testing.T) {
	const text = "apiVersion: flightpath/v0\nkind: Network\ntechnology: NDR\nlanes: 4\nblocking: \"4:1\"\nrails: 2\n" +
		"adapters: [{rail: 1, plane: 1}, {rail: 2, plane: 1}, {plane: 1}]\nhosts: {\"host-{1..4}\": {}}\n" +
		"switches: {\"leaf-{1..4}\": {level: 1, plane: 1, ports: 4, hosts: 4}}\ncables:\n" +
		"  - {a: \"host-{1..4}/hca0\", b: \"leaf-1/p{1..4}\"}\n  - {a: \"host-{1..4}/hca1\", b: \"leaf-2/p{1..4}\"}\n"
	for cables, met := range map[string]bool{
		"  - {a: \"host-{1..4}/hca2\", b: \"leaf-3/p{1..4}\"}\n":                                                       true,
		"  - {a: \"host-{1..2}/hca2\", b: \"leaf-3/p{1..2}\"}\n  - {a: \"host-{3..4}/hca2\", b: \"leaf-4/p{1..2}\"}\n": false,
	} {
		for _, shape := range []string{"", RailOnly} {
			told := toldBy(t, text+cables)
			told.Want.Shape = shape
			for i := range told.Hosts {
				told.Hosts[i].Ports[2].Rail = NoRail
			}
			if r := reported(t, told); r.Met() != met {
				t.Errorf("shape %q: it is met: %v\n%s", shape, r.Met(), r.text(t))
			}
		}
	}
}

// joins says whether a cable has two ends that begin as one of the pairs does.
func joins(c Link, pairs []string) bool {
	return slices.ContainsFunc(pairs, func(p string) bool {
		a, b, _ := strings.Cut(p, " ")
		return strings.HasPrefix(c.A, a) && strings.HasPrefix(c.B, b)
	})
}

const cutAndMore = `apiVersion: flightpath/v0
kind: Network
technology: "Ethernet 25"
lanes: 1
shape: fat-tree
tolerance: {cables: 9}
adapters:
  - {plane: 1}
hosts:
  "host-{1..6}": {}
switches:
  "leaf-{1..3}": {level: 1, plane: 1, ports: 4, hosts: 2}
  "spine-1": {level: 2, plane: 1, ports: 4, hosts: 0}
cables:
  - {a: "host-{1..2}/eth0", b: "leaf-1/swp{1..2}"}
  - {a: "host-{3..4}/eth0", b: "leaf-2/swp{1..2}"}
  - {a: "host-{5..6}/eth0", b: "leaf-3/swp{1..2}"}
  - {a: "leaf-{1..2}/swp3", b: "spine-1/swp{1..2}"}
  - {a: leaf-1/swp4, b: spine-1/swp4}
`

// In this dragonfly the throughput is between 9/17 and 9/16. What is asked for between the two cannot be told, and what the lower
// one proves passes.
func TestThroughputBetweenBounds(t *testing.T) {
	t.Parallel()
	dragonfly := made(t, cabling.Ask{Shape: cabling.Classic, Hosts: 72, Radix: 7})
	const is = ", it is at least 9/17, at most 9/16"
	r := big.NewRat
	for _, c := range []struct {
		least, tolerance *big.Rat
		says             string
		meets            bool
	}{
		{r(1, 2), nil, "1/2: yes" + is + "\n", true},
		{r(9, 17), nil, "9/17: yes" + is + "\n", true},
		{r(5, 9), nil, "5/9: cannot be told" + is + "\n", false},
		{r(9, 16), nil, "9/16: cannot be told" + is + "\n", false},
		{r(4, 7), nil, "4/7: no" + is + "\n", false},
		{r(5, 9), r(9, 17), "5/9: cannot be told" + is + "; within the tolerance of 9/17\n", true},
		{r(4, 7), r(1, 2), "4/7: no" + is + "; within the tolerance of 1/2\n", true},
		{r(4, 7), r(5, 9), "4/7: no" + is + "; it cannot be told whether that is within the tolerance of 5/9\n", false},
		{r(1, 1), r(4, 7), "1: no" + is + "; beyond the tolerance of 4/7\n", false},
	} {
		dragonfly.Want.Throughput, dragonfly.Want.Tolerance.Throughput = c.least, c.tolerance
		got := reported(t, dragonfly)
		text := strings.ReplaceAll(got.text(t), "\n"+strings.Repeat(" ", 32), " ")
		if !strings.Contains(text+" ", " worst-case throughput "+c.says) || got.Met() != c.meets {
			t.Errorf("met is %v, no %q in\n%s", got.Met(), c.says, text)
		}
		wordsOnly(t, got)
	}
}

// A leaf with as much up as down says nothing of the tier above it: here that has a quarter.
func TestThroughputSeesEveryTier(t *testing.T) {
	const net = `apiVersion: flightpath/v0
kind: Network
technology: NDR
lanes: 4
shape: fat-tree
blocking: "1:1"
adapters:
  - {plane: 1}
hosts:
  "host-{1..8}": {}
switches:
  "leaf-{1..2}": {level: 1, plane: 1, ports: 8, hosts: 4}
  "mid-{1..2}": {level: 2, plane: 1, ports: 5, hosts: 0}
  "core-1": {level: 3, plane: 1, ports: 2, hosts: 0}
cables:
  - {a: "host-{1..4}/hca0", b: "leaf-1/p{1..4}"}
  - {a: "host-{5..8}/hca0", b: "leaf-2/p{1..4}"}
  - {a: "leaf-1/p{5..8}", b: "mid-1/p{1..4}"}
  - {a: "leaf-2/p{5..8}", b: "mid-2/p{1..4}"}
  - {a: "mid-{1..2}/p5", b: "core-1/p{1..2}"}
`
	if r := reported(t, toldBy(t, net)); !r.Met() {
		t.Errorf("not met by its shape and its blocking factor:\n%s", r.text(t))
	}
	r := reported(t, toldBy(t, but(t, net, `blocking: "1:1"`, "blocking: \"1:1\"\nthroughput: 1")))
	const want = "worst-case throughput 1: no, it is 1/4, 1/4 times that, by "
	if text := r.text(t); r.Met() || !strings.Contains(text, "blocking factor 1:1: yes") || !strings.Contains(text, want) {
		t.Errorf("met is %v, no %q in\n%s", r.Met(), want, text)
	}
}

// Without a figure for all that is there no throughput passes.
func TestThroughputThatIsNone(t *testing.T) {
	for name, c := range map[string]struct {
		change func(*Told)
		says   string
	}{
		"in pieces": {func(told *Told) {
			told.Cables = slices.DeleteFunc(told.Cables, func(c Link) bool { return strings.HasPrefix(c.A, "leaf-1/") })
		}, "no: 2 pieces, and no number says how far off; a tolerance of 1/9 does not cover pieces\n"},
		"in pieces by cables that are down": {func(told *Told) {
			told.Now = true
			for i, c := range told.Cables {
				if strings.HasPrefix(c.A, "leaf-1/") {
					told.Cables[i].Down = "pulled"
				}
			}
		}, "no: terminals are cut off from each other: those at "},
		"no switch":        {func(told *Told) { told.Switches = nil }, "cannot be told without a switch of it\n"},
		"no level":         {func(told *Told) { told.Switches[0].Level = 0 }, "cannot be told without switches.leaf-1.level\n"},
		"a key that lacks": {func(told *Told) { told.Needs = "a.key" }, "cannot be told without a.key\n"},
	} {
		told := toldBy(t, but(t, example(t), "shape: fat-tree\nblocking: \"1:1\"\nrails: 4\n",
			"shape: fat-tree\nthroughput: 1/8\ntolerance: {throughput: 1/9}\n"))
		c.change(&told)
		r := reported(t, told)
		if text := strings.ReplaceAll(r.text(t), "\n"+strings.Repeat(" ", 32), " "); r.Met() ||
			!strings.Contains(text, " worst-case throughput 1/8: "+c.says) {
			t.Errorf("%s: met is %v, no %q in\n%s", name, r.Met(), c.says, text)
		}
	}
}

// What a list of moves counts is the least, which a repair is not said to be.
func TestAtMostIsForRepairs(t *testing.T) {
	told := toldBy(t, cutAndMore)
	told.Cables[1].B = "leaf-3/swp3" // of a host, at a port for switches
	if text := reported(t, told).text(t); !strings.Contains(text, "shape fat-tree: no: 2 pieces, off by at most ") {
		t.Error(text)
	}
	told = toldBy(t, example(t))
	told.Cables = slices.DeleteFunc(told.Cables, func(c Link) bool {
		return strings.HasPrefix(c.A, "spine-1/") || strings.HasPrefix(c.B, "spine-1/")
	})
	if text := reported(t, told).text(t); !strings.Contains(text, "fat-tree: no, and no number says how far off, by spine-1") {
		t.Error("a spine without cables:", text)
	}
	told = toldBy(t, example(t))
	told.Want.Shape, told.Hosts = RailOnly, told.Hosts[:4]
	told.Cables = slices.DeleteFunc(told.Cables, func(c Link) bool {
		return c.A > "host-5" || strings.HasPrefix(c.A, "host-1/") && strings.HasPrefix(c.B, "leaf-1/")
	})
	told.Want.Blocking = nil
	if text := reported(t, told).text(t); !strings.Contains(text, "shape rail-only: no, off by 1 cable, by host-1/hca0") {
		t.Error(text)
	}
}

// A tolerance does not pass what is so for the hosts attached while nobody has told what all ports for hosts are.
func TestToleranceNeedsAllPorts(t *testing.T) {
	told := toldBy(t, but(t, example(t), "shape: fat-tree\nblocking: \"1:1\"\nrails: 4\n",
		"throughput: 1\ntolerance: {throughput: 3/4}\n",
		`"leaf-{1..8}/p7", b: "spine-3/p{1..8}"`, `"leaf-{2..8}/p7", b: "spine-3/p{2..8}"`))
	if r := reported(t, told); !r.Met() {
		t.Errorf("not met with all told:\n%s", r.text(t))
	}
	for i := range told.Switches[0].Ports {
		told.Switches[0].Ports[i].Joins = Any
	}
	const want = "worst-case throughput 1: no, it is 3/4, 3/4 times that, "
	if r := reported(t, told); r.Networks[0].NoFull == "" || r.Met() || !strings.Contains(r.text(t), want) {
		t.Errorf("met is %v, no %q in\n%s", r.Met(), want, r.text(t))
	}
	told.Want.Throughput, told.Want.Blocking = nil, big.NewRat(1, 1)
	told.Want.Tolerance = cabling.Tolerance{Blocking: big.NewRat(4, 3)}
	if r := reported(t, told); r.Met() || !strings.Contains(r.text(t),
		"4/3 times that, by leaf-1; it cannot be told whether that is within the tolerance") {
		t.Errorf("of a blocking factor met is %v:\n%s", r.Met(), r.text(t))
	}
}

// Of three hosts on a leaf with three cables up nothing shows that they have less than all of their rate. With a fourth they have
// three quarters.
func TestThroughputIsWithAllPortsInUse(t *testing.T) {
	told := toldBy(t, but(t, example(t), "shape: fat-tree\nblocking: \"1:1\"\nrails: 4\n", "throughput: 1\n",
		`"leaf-{1..8}/p7", b: "spine-3/p{1..8}"`, `"leaf-{2..8}/p7", b: "spine-3/p{2..8}"`,
		`"host-{1..4}/hca0", b: "leaf-1/p{1..4}"`, `"host-{1..3}/hca0", b: "leaf-1/p{1..3}"`))
	r := reported(t, told)
	if at := r.Networks[0].Attached.Throughput; at.High.Cmp(big.NewRat(1, 1)) != 0 {
		t.Fatalf("%v for the hosts attached", at)
	}
	const want = "worst-case throughput 1: no, it is 3/4, 3/4 times that, by leaf-1\n"
	if text := r.text(t); r.Met() || !strings.Contains(text, want) {
		t.Errorf("met is %v in\n%s", r.Met(), text)
	}
}

// Of the figures for the hosts attached and for all ports either may be too large to work out while the other is there.
func TestThroughputOfWhichOneIsNotKnown(t *testing.T) {
	is := func(low, high int64) Figure {
		return Figure{Bracket: topology.Bracket{Low: big.NewRat(low, 8), High: big.NewRat(high, 8)}}
	}
	large, few := Figure{Without: Without{None: TooLarge}}, Figure{Without: Without{None: FewPorts}}
	for name, c := range map[string]struct {
		full, attached Figure
		is             rails.Word
		none           None
		found          string
		passes         bool
	}{
		"both known":                {is(6, 6), is(7, 7), rails.No, "", "3/4", true},
		"all ports too large":       {large, is(6, 6), rails.No, "", "3/4", false},
		"the attached too large":    {is(6, 6), large, rails.No, "", "3/4", false},
		"one is as wanted":          {large, is(8, 8), rails.Open, TooLarge, "", false},
		"one is between its bounds": {large, is(6, 8), rails.Open, TooLarge, "", false},
		"none is attached":          {is(8, 8), few, rails.Yes, "", "1", true},
		"no two ports":              {few, few, rails.Yes, "", "none", true},
	} {
		n := &net{told: Told{Want: Want{Throughput: big.NewRat(1, 1),
			Tolerance: cabling.Tolerance{Throughput: big.NewRat(3, 4)}}}}
		n.Full, n.Attached = &Figures{Throughput: c.full}, Figures{Throughput: c.attached}
		n.intended(true, Without{})
		i := n.Intended[0]
		if i.Is != c.is || i.None != c.none || i.Found != c.found || i.Passes != c.passes || i.Between != nil {
			t.Errorf("%s: %+v", name, i)
		}
	}
}
