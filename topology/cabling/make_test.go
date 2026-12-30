// SPDX-License-Identifier: Apache-2.0

package cabling

import (
	"bytes"
	"errors"
	"fmt"
	"math/big"
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/sineferro/libhootl/files/bounded"

	"github.com/sineferro/flightpath/topology"
	"github.com/sineferro/flightpath/topology/dragonfly"
)

// tally is the switches of a design by level, its cables, and its worth.
func tally(t *testing.T, d *Design) string {
	t.Helper()
	var levels [4]int
	for _, s := range d.Switches {
		levels[s.Level]++
	}
	w, err := d.Worth()
	if err != nil {
		t.Fatal(err)
	}
	out := fmt.Sprintf("%d hosts, switches %v, %d cables", len(d.Hosts), levels[1:], len(d.Cables))
	for _, r := range []*big.Rat{w.Blocking, w.Global, w.Throughput.Low, w.Throughput.High} {
		if r != nil {
			out += " " + r.RatString()
		}
	}
	return out
}

func TestMake(t *testing.T) {
	for _, c := range []struct {
		ask  Ask
		want string // blocking factors, and the throughput from below and from above
	}{
		{Ask{Hosts: 8, Rails: 4, Radix: 8}, "8 hosts, switches [8 4 0], 64 cables 1 1 1"},
		{Ask{Hosts: 32, Rails: 8, Radix: 64, Planes: 2, OnLeaf: 2}, "32 hosts, switches [16 8 0], 1024 cables 1 1 1"},
		{Ask{Hosts: 12, Rails: 2, Radix: 8, Blocking: q("3")}, "12 hosts, switches [4 1 0], 32 cables 3 1/3 1/3"},
		{Ask{Hosts: 40, Rails: 2, Radix: 8, Group: 4}, "40 hosts, switches [20 20 16], 240 cables 1 1 1"},
		{Ask{Hosts: 41, Rails: 2, Radix: 8, Group: 4}, "41 hosts, switches [22 24 16], 266 cables 1 1 1"}, // other pods need 66
		{Ask{Hosts: 4, Radix: 8}, "4 hosts, switches [1 0 0], 4 cables 1 1"},
		{Ask{Hosts: 3, Adapters: 2, Radix: 8, Planes: 2}, "3 hosts, switches [2 0 0], 12 cables 1 1"},
		{Ask{Hosts: 1, Radix: 8}, "1 hosts, switches [1 0 0], 1 cables"},
		{Ask{Hosts: 32, Radix: 8}, "32 hosts, switches [8 4 0], 64 cables 1 1 1"},
		{Ask{Hosts: 8, Adapters: 4, Radix: 8}, "8 hosts, switches [8 4 0], 64 cables 1 1 1"},
		{Ask{Hosts: 128, Radix: 8}, "128 hosts, switches [32 32 16], 384 cables 1 1 1"},
		{Ask{Hosts: 72, Radix: 7, Shape: Classic}, "72 hosts, switches [36 0 0], 162 cables 2/3 1 9/17 9/16"},
		{Ask{Hosts: 36, Adapters: 2, Radix: 7, Shape: Classic}, "36 hosts, switches [36 0 0], 162 cables 2/3 1 9/17 9/16"},
		{Ask{Hosts: 20, Radix: 4, Shape: WithSpines}, "20 hosts, switches [10 10 0], 50 cables 1 1 5/9 5/8"},
		{Ask{Hosts: 60, Radix: 12, Shape: Classic, Blocking: q("2")}, "60 hosts, switches [12 0 0], 93 cables 5/3 2 3/10 3/10"},
	} {
		d, err := Make(c.ask)
		if err != nil {
			t.Errorf("%+v: %v", c.ask, err)
			continue
		}
		if got := tally(t, d); got != c.want && c.want != "" {
			t.Errorf("%+v\ngot  %s\nwant %s", c.ask, got, c.want)
		}
	}
}

// Without rails no tree of two tiers has fewer switches, of all whose leaves are cabled alike with as many cables to each spine,
// and none is refused that there is.
func TestFewestWithoutRails(t *testing.T) {
	t.Parallel()
	two := 0
	for radix := 3; radix <= 12; radix++ {
		for _, blocking := range []string{"1/2", "1", "3/2", "2", "3"} {
			for hosts := radix + 1; hosts <= radix*radix; hosts++ {
				least := 0
				for leaves := 2; leaves <= radix; leaves++ {
					full := (hosts + leaves - 1) / leaves
					for spines := 1; spines <= radix; spines++ {
						for trunk := 1; trunk*leaves <= radix && full+trunk*spines <= radix; trunk++ {
							passes := big.NewRat(int64(full), int64(trunk*spines)).Cmp(q(blocking)) <= 0
							if passes && (least == 0 || leaves+spines < least) {
								least = leaves + spines
							}
						}
					}
				}
				d, err := Make(Ask{Hosts: hosts, Radix: radix, Blocking: q(blocking)})
				made := 0
				if err == nil && d.Switches[len(d.Switches)-1].Level == 2 {
					made = len(d.Switches)
					two++
				}
				if made != least {
					t.Errorf("%d hosts, %d ports, %s: %d switches, and there is one of two tiers with %d: %v", hosts, radix,
						blocking, made, least, err)
				}
			}
		}
	}
	if two < 1000 {
		t.Errorf("only %d of two tiers", two)
	}
}

// The adapters of a host are on leaves of their own where there are hosts enough to fill one.
func TestAdaptersApart(t *testing.T) {
	d, err := Make(Ask{Hosts: 10, Adapters: 3, Radix: 12})
	if err != nil {
		t.Fatal(err)
	}
	at := map[string]bool{}
	for _, c := range d.Cables {
		if c.A.Name == "host-4" {
			at[c.B.Name] = true
		}
	}
	if len(at) != 3 {
		t.Errorf("host-4 is on %v", at)
	}
}

func q(s string) *big.Rat {
	r, _ := new(big.Rat).SetString(s)
	return r
}

func TestRefused(t *testing.T) {
	for _, c := range []struct {
		ask    Ask
		change string
	}{
		{Ask{Hosts: 8, Radix: 8, Shape: "ring"}, "shape"},
		{Ask{Radix: 8}, "hosts"},
		{Ask{Hosts: 8, Radix: 2}, "radix"},
		{Ask{Hosts: 8, Radix: 8, Planes: 9}, "planes"},
		{Ask{Hosts: 8, Radix: 8, Rails: 2, Adapters: 2}, "rails or adapters"},
		{Ask{Hosts: 8, Radix: 8, Rails: 1}, "rails"},
		{Ask{Hosts: 8, Radix: 8, Adapters: 65}, "adapters"},
		{Ask{Hosts: 8, Radix: 8, Blocking: q("0")}, "blocking"},
		{Ask{Hosts: 8, Radix: 8, OnLeaf: 2}, "rails"},
		{Ask{Hosts: 8, Radix: 8, Rails: 4, OnLeaf: 4}, "rails-on-leaf"},
		{Ask{Hosts: 8, Radix: 8, Rails: 4, Group: -1}, "group"},
		{Ask{Hosts: 1, Radix: 8, Rails: 4}, "hosts"},
		{Ask{Hosts: 8, Radix: 8, Rails: 4, Group: 1}, "group"},
		{Ask{Hosts: 6, Radix: 6, Rails: 4, OnLeaf: 2}, "radix, blocking or rails-on-leaf"},
		{Ask{Hosts: 9, Radix: 4, Rails: 2, Blocking: q("1/9")}, "radix or blocking"},
		{Ask{Hosts: 99, Radix: 8, Rails: 2, Blocking: q("2")}, "hosts, radix or blocking"},
		{Ask{Hosts: 9999, Radix: 200, Rails: 8}, "hosts"},
		{Ask{Hosts: 9999, Radix: 8, Rails: 2}, "hosts or radix"},
		{Ask{Hosts: 8, Radix: 8, Rails: 2, Shape: Classic}, "rails"},
		{Ask{Hosts: 8, Radix: 8, Planes: 2, Shape: Classic}, "planes"},
		{Ask{Hosts: 9999, Radix: 8, Shape: Classic}, "hosts, radix or blocking"},
		// More cables than Read takes.
		{Ask{Hosts: 65536, Radix: 1024, Rails: 8, Planes: 4}, "hosts, rails or planes"},
		{Ask{Hosts: 8192, Radix: 128, Rails: 64, Planes: 8}, "hosts, rails or planes"},
		{Ask{Hosts: 65536, Radix: 128, Adapters: 2, Planes: 8}, "hosts, adapters or planes"},
		{Ask{Hosts: 65536, Radix: 128, Adapters: 16, Shape: Classic}, "hosts or adapters"},
	} {
		if d, err := Make(c.ask); !errors.Is(err, ErrAsk) || !strings.HasSuffix(err.Error(), ": change "+c.change) {
			t.Errorf("%+v: %+v, %v, want to change %s", c.ask, d, err, c.change)
		}
	}
}

// Whatever is made has all hosts and their adapters, is what was asked by those who judge it, and comes back from its file.
func TestAnyMade(t *testing.T) {
	t.Parallel()
	var trees, classic, spines atomic.Int64
	made := map[string]*atomic.Int64{FatTree: &trees, Classic: &classic, WithSpines: &spines}
	t.Cleanup(func() {
		if trees.Load() < 80 || classic.Load() < 20 || spines.Load() < 20 {
			t.Errorf("only %d trees, %d classic dragonflies and %d with spines were made", trees.Load(), classic.Load(),
				spines.Load())
		}
	})
	inParts(t, 300, func(t *testing.T, seed uint64) {
		r := rand.New(rand.NewPCG(seed, 11))
		a := Ask{Shape: []string{FatTree, FatTree, Classic, WithSpines}[r.IntN(4)], Hosts: 1 + r.IntN(150), Radix: 4 + r.IntN(30)}
		if a.Shape == FatTree {
			a.Planes = 1 + r.IntN(3)
		}
		if r.IntN(2) == 0 && a.Shape == FatTree {
			a.Rails = 2 + r.IntN(5)
		} else {
			a.Adapters = r.IntN(4)
		}
		if r.IntN(2) == 0 {
			a.Blocking = big.NewRat(1+r.Int64N(3), 1+r.Int64N(2))
		}
		d, err := Make(a)
		if errors.Is(err, ErrAsk) {
			return
		} else if err != nil {
			t.Fatalf("%+v: %v", a, err)
		}
		made[a.Shape].Add(1)
		again, err := Make(a)
		if err != nil || !reflect.DeepEqual(d, again) {
			t.Errorf("%+v: made again it is another, %v", a, err)
		}
		if err := d.check(); err != nil {
			t.Errorf("%+v: %v", a, err)
		}
		adapters := max(a.Rails, a.Adapters, 1) * max(a.Planes, 1)
		ends := 0
		for _, c := range d.Cables {
			if strings.HasPrefix(c.A.Name, "host-") {
				ends++
			}
		}
		if len(d.Hosts) != a.Hosts || len(d.Adapters) != adapters || ends != a.Hosts*adapters {
			t.Errorf("%+v: %d hosts with %d adapters and %d cables", a, len(d.Hosts), len(d.Adapters), ends)
		}
		w, err := d.Worth()
		if err != nil {
			t.Errorf("%+v: %v", a, err)
		}
		if d.Blocking != nil && (w.Blocking != nil && w.Blocking.Cmp(d.Blocking) > 0 || w.Global != nil &&
			w.Global.Cmp(d.Blocking) > 0) {
			t.Errorf("%+v: blocking factors %v and %v", a, w.Blocking, w.Global)
		}
		if a.Shape == FatTree {
			for p := range max(a.Planes, 1) {
				f, err := topology.New(d.Plane(p+1, one))
				if err != nil {
					t.Fatalf("%+v: %v", a, err)
				}
				if tree, err := f.FatTree(); err != nil || !tree.Proved {
					t.Errorf("%+v: %+v, %v", a, tree, err)
				}
			}
			if d.Blocking.Cmp(one) == 0 && w.Throughput.High != nil && w.Throughput.Low.Cmp(one) != 0 {
				t.Errorf("%+v: throughput %+v", a, w.Throughput)
			}
		} else if f, err := dragonfly.Read(d.Plane(1, one), d.Groups()); err != nil || f.Least != f.Most {
			t.Errorf("%+v: %+v, %v", a, f, err)
		}
		d.Technology, d.Lanes = "NDR", 4
		var text bytes.Buffer
		if err := d.Write(&text, "made"); err != nil {
			t.Fatal(err)
		}
		back, err := Read(&text)
		if err != nil {
			t.Fatalf("%+v: %v", a, err)
		}
		slices.SortFunc(d.Switches, func(a, b Switch) int { return byNumbers(a.Name, b.Name) }) // the hosts are in order
		if d.Blocking != nil && back.Blocking.Cmp(d.Blocking) == 0 {
			back.Blocking = d.Blocking
		}
		if !reflect.DeepEqual(d, back) {
			t.Errorf("%+v: its file reads as another", a)
		}
	})
}

const small = `# Four hosts
# on one switch.
apiVersion: flightpath/v0
kind: Network
technology: NDR
lanes: 4
shape: fat-tree
blocking: "1:1"
adapters: # the ports of every host in their order, from hca0 on
  - {plane: 1}
hosts:
  "host-{1..4}": {}
switches: # of the ports, from p1 on, the first are for hosts, as many as hosts says
  "leaf-1": {level: 1, plane: 1, ports: 8, hosts: 8}
cables:
  - {a: "host-{1..4}/hca0", b: "leaf-1/p{1..4}"}
`

func TestWrite(t *testing.T) {
	d, err := Make(Ask{Hosts: 4, Radix: 8})
	if err != nil {
		t.Fatal(err)
	}
	d.Technology, d.Lanes = "NDR", 4
	var out bytes.Buffer
	if err := d.Write(&out, "Four hosts\non one switch."); err != nil || out.String() != small {
		t.Errorf("%v\n%s", err, &out)
	}
}

func TestRead(t *testing.T) {
	d, err := Read(strings.NewReader(strings.Replace(small, "lanes: 4",
		"lanes: 2\ntolerance: {blocking: \"3:2\", cables: 4}\ndeviationAcceptedBy: a pillar", 1)))
	if err != nil || d.Tolerance.Blocking.Cmp(q("3/2")) != 0 || d.Tolerance.Cables != 4 || d.AcceptedBy != "a pillar" ||
		d.Lanes != 2 {
		t.Errorf("%+v, %v", d, err)
	}
	for _, c := range []struct{ old, new, says string }{
		{"flightpath/v0\nkind: Network", "flightpath/v1\nkind: Net", `/apiVersion: "flightpath/v1", expected flightpath/v0`},
		{"kind: Network", "kind: Site\nclock: 1", `/kind: "Site", expected Network`},
		{"lanes: 4", "lanes: 4\nlane: 4", "has an unknown field: line 7: /lane: the valid keys are adapters, "},
		{"lanes: 4", "lanes: 0", "lanes"},
		{"shape: fat-tree", "shape: ring", "shape"},
		{`"1:1"`, "1.5", "blocking"},
		{"lanes: 4", "lanes: 4\ntolerance: {blocking: x}", "tolerance.blocking"},
		{"lanes: 4", "lanes: 4\ntolerance: {cables: -1}", "tolerance"},
		{"lanes: 4", "lanes: 4\ntolerance: {blocking: \"1:2\"}", "tolerance.blocking"},
		{"blocking: \"1:1\"", "tolerance: {blocking: \"2:1\"}", "tolerance.blocking"},
		{"shape: fat-tree", "tolerance: {cables: 1}", "tolerance.cables"},
		{"lanes: 4", "lanes: 4\nthroughput: \"1:2\"", `throughput "1:2" is no part of 1 as 1/2`},
		{"lanes: 4", "lanes: 4\nthroughput: 0.5", "throughput"},
		{"lanes: 4", "lanes: 4\nthroughput: 0", "throughput"},
		{"lanes: 4", "lanes: 4\nthroughput: 1/0", "throughput"},
		{"lanes: 4", "lanes: 4\nthroughput: 3/2", "throughput"},
		{"lanes: 4", "lanes: 4\nthroughput: 1/2\ntolerance: {throughput: 2}", `tolerance.throughput "2"`},
		{"lanes: 4", "lanes: 4\nthroughput: 1/2\ntolerance: {throughput: 2/3}", "tolerance.throughput is of a throughput"},
		{"lanes: 4", "lanes: 4\ntolerance: {throughput: 1/2}", "tolerance.throughput is of a throughput"},
		{"{plane: 1}", "{plane: 0}", "adapter 1"},
		{`"host-{1..4}": {}`, `"Host-{1..4}": {}`, `host "Host-1" is no name of lower-case letters, digits and inner hyphens`},
		{`"host-{1..4}": {}`, `"host-{1..65537}": {}`, "it has more than 65536 hosts"},
		{`"leaf-1":`, `"leaf_1":`, `switch "leaf_1" is no name of lower-case letters, digits and inner hyphens`},
		{`"leaf-1":`, `"leaf-{1..65537}":`, "it has more than 65536 switches"},
		{"ports: 8,", "ports: 1025,", `switch "leaf-1" has more than 1024 ports`},
		{`"host-{1..4}": {}`, `"host-{4..1}": {}`, "range"},
		{`"host-{1..4}": {}`, `"host-{1..4}": {group: "g{1..2}"}`, "pair up"},
		{`"leaf-1":`, `"host-1":`, "host-1"},
		{"level: 1, ", "", "level"},
		{"ports: 8, hosts: 8", "ports: 3, hosts: 3", `no port "leaf-1/p4": leaf-1 has p1 to p3`},
		{"leaf-1/p{1..4}", "leaf-1/p1", "two cables in port leaf-1/p1"},
		{"leaf-1/p{1..4}", "leaf-2/p{1..4}", `no port "leaf-2/p1": no host or switch`},
		{"leaf-1/p{1..4}", "leaf-1/{1..4}", `no port "leaf-1/1": port 1 is leaf-1/p1`},
		{"leaf-1/p{1..4}", "leaf-1/9", `no port "leaf-1/9": leaf-1 has p1 to p8`},
		{"leaf-1/p{1..4}", "leaf-1/p0", "leaf-1 has p1 to p8"},
		{"leaf-1/p{1..4}", "leaf-1/hca0", "leaf-1 has p1 to p8"},
		{"host-{1..4}/hca0", "host-{1..4}/1", `no port "host-1/1": port 1 is host-1/hca0`},
		{"host-{1..4}/hca0", "host-{1..4}/p1", "host-1 has hca0 to hca0"},
		{"host-{1..4}/hca0", "host-{1..4}", `no port "host-1": host-1 has hca0 to hca0`},
		{"  - {plane: 1}\n", "", `no port "host-1/hca0": no host or switch with ports`},
		{"NDR", "NRD", `technology "NRD": it is as NDR, NVLink or "Ethernet 25"`},
		{"technology: NDR", "technology: Ethernet 100", `no port "host-1/hca0": host-1 has eth0 to eth0`},
		{`a: "host-{1..4}/hca0", b: "leaf-1/p{1..4}"`, `a: leaf-1/p1, b: host-1/hca0`, "no switch"},
		{"cables:", "---\n", "more than one document"},
		{"lanes: 4", "lanes: 4\ndeviationAcceptedBy: false", "/deviationAcceptedBy: false must be in quotes to be text"},
		{"lanes: 4", "lanes: 4.9", "/lanes: a number, expected a whole number"},
		{"ports: 8,", "ports: 8.5,", "/switches/leaf-1/ports: a number, expected a whole number"},
	} {
		if strings.Count(small, c.old) != 1 {
			t.Fatalf("%q is not there once", c.old)
		}
		if d, err := Read(strings.NewReader(strings.Replace(small, c.old, c.new, 1))); !errors.Is(err, ErrBroken) ||
			!strings.Contains(err.Error(), c.says) {
			t.Errorf("%q for %q: %+v, %v", c.new, c.old, d, err)
		}
	}
}

func TestReadThroughput(t *testing.T) {
	for text, want := range map[string]string{`"1/2"`: "1/2", "1/2": "1/2", "2/4": "1/2", "1": "1", "3/3": "1"} {
		d, err := Read(strings.NewReader(strings.Replace(small, "lanes: 4",
			"lanes: 4\nthroughput: "+text+"\ntolerance: {throughput: 1/3}", 1)))
		if err != nil || d.Throughput.Cmp(q(want)) != 0 || d.Tolerance.Throughput.Cmp(q("1/3")) != 0 {
			t.Errorf("%s: %+v, %v", text, d, err)
			continue
		}
		var out strings.Builder
		if err := d.Write(&out, ""); err != nil || !strings.Contains(out.String(), "\nthroughput: \""+want+"\"\n") {
			t.Errorf("%s: %v\n%s", text, err, &out)
		}
	}
}

func TestReadHasALimit(t *testing.T) {
	t.Parallel()
	text := small + "#" + strings.Repeat("x", MaxBytes-len(small)-1)
	if _, err := Read(strings.NewReader(text)); err != nil {
		t.Errorf("%d bytes: %v", len(text), err)
	}
	if _, err := Read(strings.NewReader(text + "x")); !errors.Is(err, bounded.ErrTooLong) || !errors.Is(err, ErrBroken) {
		t.Errorf("a byte more: %v", err)
	}
}

func TestRows(t *testing.T) {
	got := Rows([][]string{{"a1/p1", "x"}, {"a2/p1", "x"}, {"a3/p1", "x"}, {"a3/p2", "x"}, {"a3/p3", "y"}, {"a4/p4", "y"},
		{"b09", "z"}, {"b10", "z"}, {"b1", "z1"}, {"b2", "z2"}, {"b3", "z2"}})
	want := [][]string{{"a{1..3}/p1", "x"}, {"a3/p2", "x"}, {"a3/p3", "y"}, {"a4/p4", "y"}, {"b09", "z"}, {"b10", "z"},
		{"b{1..2}", "z{1..2}"}, {"b3", "z2"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %v\nwant %v", got, want)
	}
}

func FuzzRead(f *testing.F) {
	f.Add(small)
	f.Add(strings.Replace(small, "{1..4}", "{1,3..5}", 1))
	f.Add(strings.NewReplacer("NDR", "Ethernet 25", "hca", "eth", "/p", "/swp").Replace(small))
	f.Add(strings.NewReplacer("NDR", "NVLink", "hca0", "gpu0-nvlink0").Replace(small))
	f.Add(strings.Replace(small, "/p{1..4}", "/{1..4}", 1))
	f.Add(strings.Replace(small, "blocking: \"1:1\"", "throughput: 2/3\ntolerance: {throughput: 1/2}", 1))
	f.Fuzz(func(t *testing.T, text string) {
		d, err := Read(strings.NewReader(text))
		if err != nil {
			return
		}
		if part := d.Throughput; part != nil && (part.Sign() <= 0 || part.Cmp(one) > 0) {
			t.Errorf("a throughput of %v", part)
		}
		_, err = topology.New(d.Plane(1, one))
		if err != nil && !errors.Is(err, topology.ErrSize) && !errors.Is(err, topology.ErrInput) {
			t.Error(err)
		}
	})
}
