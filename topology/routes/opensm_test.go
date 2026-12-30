// SPDX-License-Identifier: Apache-2.0

package routes

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sineferro/flightpath/topology"
)

// torus has x times y switches with a terminal each. Ports 2 and 3 lead on and back in x, 4 and 5 in y.
func torus(x, y int) *build {
	b := &build{}
	name := func(i, j int) string { return fmt.Sprintf("r%d-%d", i%x, j%y) }
	for i := range x {
		for j := range y {
			b.add(name(i, j), 1, "200")
		}
	}
	for i := range x {
		for j := range y {
			b.Cables = append(b.Cables, Cable{End{name(i, j), 2}, End{name(i+1, j), 3}, q("200")},
				Cable{End{name(i, j), 4}, End{name(i, j+1), 5}, q("200")})
		}
	}
	return b
}

func whole72() *build { return fatTree(12, 6, 6) }

func cut72() *build {
	b := whole72()
	b.Cables = slices.DeleteFunc(b.Cables, func(c Cable) bool { return c.A.Node == "l0" && c.B.Node == "s0" })
	return b
}

// mixed72 has the GUIDs of the terminals in no order, as adapters are bought. OpenSM goes by the ports of the switches.
func mixed72() *build {
	b := whole72()
	var mixed []Terminal
	for _, i := range shuffled(72, &splitMix{1}) {
		mixed = append(mixed, b.Terminals[i])
	}
	b.Terminals = mixed
	return b
}

// dragonfly72 has 9 groups of 4 routers with 2 terminals each. All routers of a group are joined, and any two groups by a cable.
func dragonfly72() *build {
	const groups, routers = 9, 4
	b := &build{}
	name := func(i, r int) string { return fmt.Sprintf("r%d-%d", i, r) }
	for i := range groups * routers {
		b.add(name(i/routers, i%routers), 2, "200")
	}
	for i := range groups {
		for r := range routers {
			for q := r + 1; q < routers; q++ {
				b.join(name(i, r), name(i, q), "200")
			}
		}
	}
	for i := range groups {
		for j := i + 1; j < groups; j++ {
			b.join(name(i, (j-i-1)/2), name(j, (groups-1-j+i)/2), "200")
		}
	}
	return b
}

// firstGroup is the GUIDs of its routers, as OpenSM takes the roots of updn.
const firstGroup = "0x2000000000000001\n0x2000000000000002\n0x2000000000000003\n0x2000000000000004\n"

const torusConf = `torus 5 5 1
xp_link 0x2000000000000001 0x2000000000000006
yp_link 0x2000000000000001 0x2000000000000002
`

// runs are what OpenSM 3.3.24 made of networks on ibsim, by routing engine. The files in testdata are kept from such runs.
var runs = []struct {
	name    string
	net     func() *build
	args    []string
	levels  bool // whether the paths have service levels of their own
	cycle   int  // the lanes of the shortest cycle, 0 for none
	replies bool // whether that is there only with replies
	// dfsssp spreads what one lane could hold over a range of levels, and draws one for each that asks. If there is no cycle with
	// the first of its range in place of each level, no draw has one. If there is, some draws have.
	first   []uint8
	detours bool // whether the ways may be longer than the shortest
	// The figures for ranks leaf by leaf: the least that a round of the linear shift keeps, how many rounds of 71 keep all, what
	// all-to-all keeps in sum and in step, and the mean effective bisection bandwidth of 200 bisections from seed 1.
	figures string
}{
	{name: "ring-minhop", net: func() *build { return around(6) }, args: []string{"-R", "minhop"}, cycle: 6},
	{name: "ring-dfsssp", net: func() *build { return around(6) }, args: []string{"-R", "dfsssp", "-Q"}, levels: true,
		cycle: 6, replies: true, first: []uint8{0, 0, 0, 0, 0, 0, 0, 7}},
	{name: "ring-lash", net: func() *build { return around(6) }, args: []string{"-R", "lash", "-Q"}, levels: true},
	{name: "ring-lash-no-qos", net: func() *build { return around(6) }, args: []string{"-R", "lash"}, levels: true, cycle: 6},
	{name: "torus-minhop", net: func() *build { return torus(5, 5) }, args: []string{"-R", "minhop"}, cycle: 4},
	{name: "torus-dor", net: func() *build { return torus(5, 5) }, args: []string{"-R", "dor"}, cycle: 5},
	{name: "torus-dfsssp", net: func() *build { return torus(5, 5) }, args: []string{"-R", "dfsssp", "-Q"}, levels: true,
		cycle: 4, replies: true, first: []uint8{0, 0, 0, 0, 0, 5, 6, 7}},
	{name: "torus-lash", net: func() *build { return torus(5, 5) }, args: []string{"-R", "lash", "-Q"}, levels: true},
	{name: "torus-2qos", net: func() *build { return torus(5, 5) }, levels: true,
		args: []string{"-R", "torus-2QoS", "-Q", "--torus_config", "torus.conf"}},
	{name: "dragonfly-minhop", net: dragonfly72, args: []string{"-R", "minhop"}, cycle: 4},
	{name: "dragonfly-updn", net: dragonfly72, args: []string{"-R", "updn", "-a", "roots"}, detours: true},
	{name: "dragonfly-dfsssp", net: dragonfly72, args: []string{"-R", "dfsssp", "-Q"}, levels: true,
		cycle: 4, replies: true, first: []uint8{0, 0, 0, 0, 0, 5, 6, 7}},
	{name: "dragonfly-lash", net: dragonfly72, args: []string{"-R", "lash", "-Q"}, levels: true},
	{name: "lmc", net: func() *build { return fatTree(2, 2, 2) }, args: []string{"-R", "minhop", "-l", "1"}},
	{name: "72-ftree", net: whole72, args: []string{"-R", "ftree"}, figures: "1 71 1 1.000 0.846"},
	{name: "72-updn", net: whole72, args: []string{"-R", "updn"}, figures: "1 71 1 1.000 0.846"},
	{name: "72-minhop", net: whole72, args: []string{"-R", "minhop"}, figures: "1 71 1 1.000 0.846"},
	{name: "72-dfsssp", net: whole72, args: []string{"-R", "dfsssp", "-Q"}, levels: true,
		figures: "1 71 1 1.000 0.846", first: []uint8{7: 0}},
	{name: "72-cut-ftree", net: cut72, args: []string{"-R", "ftree"}, figures: "1/2 6 71/132 0.522 0.816"},
	{name: "72-cut-updn", net: cut72, args: []string{"-R", "updn"}, figures: "1/2 10 71/132 0.538 0.741"},
	{name: "72-cut-minhop", net: cut72, args: []string{"-R", "minhop"}, figures: "1/2 6 71/132 0.522 0.816"},
	{name: "72-cut-dfsssp", net: cut72, args: []string{"-R", "dfsssp", "-Q"}, levels: true,
		figures: "1/3 5 71/126 0.473 0.811", first: []uint8{7: 0}},
	{name: "72-mixed-minhop", net: mixed72, args: []string{"-R", "minhop"}, figures: "1 71 1 1.000 0.846"},
}

// dumps are the files of a run, by what they are read as. Lanes and paths may be missing.
type dumps map[string][]byte

func (d dumps) parts(t testing.TB) Parts {
	t.Helper()
	p, err := ReadTopology(bytes.NewReader(d["topology"]))
	err = errors.Join(err, ReadTables(bytes.NewReader(d["tables"]), &p))
	if len(d["lanes"]) > 0 {
		err = errors.Join(err, ReadLanes(bytes.NewReader(d["lanes"]), &p))
	}
	if len(d["paths"]) > 0 {
		err = errors.Join(err, ReadPaths(bytes.NewReader(d["paths"]), &p))
	}
	if err != nil {
		t.Fatal(err)
	}
	return p
}

var kinds = []string{"topology", "tables", "lanes", "paths"}

func kept(t testing.TB, name string) dumps {
	t.Helper()
	d := dumps{}
	for _, kind := range kinds {
		f, err := os.Open(filepath.Join("testdata", name, kind+".gz"))
		if errors.Is(err, os.ErrNotExist) && kind != "topology" && kind != "tables" {
			continue
		} else if err != nil {
			t.Fatal(err)
		}
		z, err := gzip.NewReader(f)
		if err == nil {
			d[kind], err = io.ReadAll(z)
		}
		f.Close()
		if err != nil {
			t.Fatal(err)
		}
	}
	return d
}

func (d dumps) keep(t *testing.T, name string) {
	dir := filepath.Join("testdata", name)
	os.RemoveAll(dir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for kind, content := range d {
		if len(content) == 0 {
			continue
		}
		var b bytes.Buffer
		z, _ := gzip.NewWriterLevel(&b, gzip.BestCompression)
		z.Write(content)
		z.Close()
		if err := os.WriteFile(filepath.Join(dir, kind+".gz"), b.Bytes(), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// TestOpenSM looks at the runs that are kept, or, where the environment names the programs, at new ones.
// FLIGHTPATH_KEEP_RUNS=1 keeps those.
func TestOpenSM(t *testing.T) {
	t.Parallel()
	programs := findPrograms()
	for _, r := range runs {
		t.Run(r.name, func(t *testing.T) {
			var d dumps
			if programs == nil {
				d = kept(t, r.name)
			} else if d = programs.run(t, r.net().Parts, r.levels, r.args...); os.Getenv("FLIGHTPATH_KEEP_RUNS") != "" {
				d.keep(t, r.name)
			}
			p := d.parts(t)
			if r.levels != (p.SL != nil) {
				t.Errorf("levels are there: %v", p.SL != nil)
			}
			if told := p.SL; r.first != nil {
				p.SL = func(slid, dlid uint16) (uint8, bool) {
					sl, known := told(slid, dlid)
					return r.first[sl], known
				}
			}
			n := network(t, p)
			for f := range n.Faults() {
				if !r.detours || f.Why != Detour {
					t.Fatalf("%+v", f)
				}
			}
			c, err := n.Deadlock()
			if err != nil {
				t.Fatal(err)
			}
			if length := lengthOf(c); length != r.cycle || c != nil && c.Replies != r.replies {
				t.Errorf("a cycle of %d lanes, want %d, with replies only %v: %+v", length, r.cycle, r.replies, c)
			}
			if !strings.HasPrefix(r.name, "72") {
				return
			}
			order := byName(p, 72)
			least, free := q("1"), 0
			for flows := range Rounds(Shift(72), order) {
				l, err := n.Load(slices.Values(flows))
				if err != nil {
					t.Fatal(err)
				}
				k := l.Kept()
				if k.Cmp(q("1")) == 0 {
					free++
				}
				if k.Cmp(least) < 0 {
					least = k
				}
			}
			b, err := n.EffectiveBisection(order, 200, 1)
			if err != nil {
				t.Fatal(err)
			}
			all, err := n.Load(Sum(Rounds(Shift(72), order)))
			if err != nil {
				t.Fatal(err)
			}
			step, err := n.InStep(Rounds(Shift(72), order))
			if err != nil {
				t.Fatal(err)
			}
			if got := fmt.Sprintf("%s %d %s %s %s", least.RatString(), free, all.Kept().RatString(), step.FloatString(3),
				b.Effective.Mean.FloatString(3)); got != r.figures {
				t.Errorf("%s, want %s", got, r.figures)
			}
			worst := all.Worst(1)[0]
			t.Logf("%s: worst %v with %d; fair %s, variance %s", r.name, worst.Channel, worst.Flows, b.Fair.Mean.FloatString(3),
				b.Effective.Variance.FloatString(6))
			for _, p := range []struct {
				name string
				of   Pattern
			}{{"recursive doubling", RecursiveDoubling(72)}, {"6x12", Neighbours(6, 12)}, {"3x4x6", Neighbours(3, 4, 6)}} {
				var line []string
				for flows := range Rounds(p.of, order) {
					l, _ := n.Load(slices.Values(flows))
					line = append(line, l.Kept().RatString())
				}
				t.Logf("%s: %s keeps %v", r.name, p.name, line)
			}
		})
	}
}

// The leaf that lost a cable has 5 for 6 terminals: the worst-case throughput is 5/6. All-to-all keeps 71/132, for two of its
// terminals get all they receive over one cable, so that is between 71/132 and 71/110 of what ideal routing would.
func TestAgainstTheFabric(t *testing.T) {
	p := kept(t, "72-cut-minhop").parts(t)
	for i, s := range p.Switches {
		p.Switches[i].Level = 1
		if s.Description[0] == 's' {
			p.Switches[i].Level = 2
		}
	}
	n := network(t, p)
	f, err := n.Fabric()
	if err != nil {
		t.Fatal(err)
	}
	ideal, err := f.Throughput(topology.UpDown)
	if err != nil {
		t.Fatal(err)
	}
	l, err := n.Load(Sum(Rounds(Shift(72), byName(p, 72))))
	if err != nil {
		t.Fatal(err)
	}
	if high := l.OfIdeal(); ideal.Low.RatString() != "5/6" || l.Kept().RatString() != "71/132" || high.RatString() != "71/110" {
		t.Errorf("%v: %v to %v", ideal.Low, l.Kept(), high)
	}
}

// With one adapter at a quarter of its rate no round of the network with a cable out seems to be held up by the routes, as each
// waits for that adapter. The worst flow of the others shows them. And ranks at random change nothing in sum.
func TestWhatOneFigureHides(t *testing.T) {
	p := kept(t, "72-cut-minhop").parts(t)
	order := byName(p, 72)
	i := slices.IndexFunc(p.Cables, func(c Cable) bool { return c.B.Node == p.Terminals[order[0]].Name })
	p.Cables[i].Rate = q("50")
	n := network(t, p)
	free, worst := 0, q("1")
	for flows := range Rounds(Shift(72), order) {
		l, err := n.Load(slices.Values(flows))
		if err != nil {
			t.Fatal(err)
		}
		if l.Kept().Cmp(q("1")) == 0 {
			free++
		}
		if k, err := n.KeptByWorst(slices.Values(flows)); err != nil {
			t.Fatal(err)
		} else if k.Cmp(worst) < 0 {
			worst = k
		}
	}
	if free != 71 || worst.RatString() != "1/2" {
		t.Errorf("%d rounds keep all, and the worst flow %v", free, worst)
	}
	p = kept(t, "72-ftree").parts(t)
	n, order = network(t, p), byName(p, 72)
	var mixed []int
	for _, rank := range shuffled(72, &splitMix{1}) {
		mixed = append(mixed, order[rank])
	}
	all, err := n.Load(Sum(Rounds(Shift(72), mixed)))
	if err != nil {
		t.Fatal(err)
	}
	step, err := n.InStep(Rounds(Shift(72), mixed))
	if err != nil || all.Kept().RatString() != "1" || step.FloatString(3) != "0.316" {
		t.Errorf("ranks at random: %v in sum, %v in step, %v", all.Kept(), step.FloatString(3), err)
	}
}

// The levels of a ring that are kept are a draw of dfsssp which is free, and others are not.
func TestOneDrawIsFree(t *testing.T) {
	if c := cycleOf(t, kept(t, "ring-dfsssp").parts(t)); c != nil {
		t.Errorf("%+v", c)
	}
}

func lengthOf(c *Cycle) int {
	if c == nil {
		return 0
	}
	return len(c.Lanes)
}

// byName has rank i at the terminal that was made as t<i>.
func byName(p Parts, ranks int) []int {
	order := make([]int, ranks)
	for i, t := range p.Terminals {
		var rank int
		if _, err := fmt.Sscanf(t.Description, "t%d", &rank); err == nil && rank < ranks {
			order[rank] = i
		}
	}
	return order
}

// programs are ibsim, its library, OpenSM, ibnetdiscover and saquery.
type programs struct{ sim, library, manager, discover, query string }

func findPrograms() *programs {
	p := &programs{}
	for name, at := range map[string]*string{"IBSIM": &p.sim, "UMAD2SIM": &p.library, "OPENSM": &p.manager,
		"IBNETDISCOVER": &p.discover, "SAQUERY": &p.query} {
		if *at = os.Getenv("FLIGHTPATH_" + name); *at == "" {
			return nil
		}
	}
	return p
}

// simulated writes parts for ibsim, with a GUID for each node by its place.
func simulated(p Parts) string {
	id := map[string]string{}
	for i, s := range p.Switches {
		id[s.Name] = fmt.Sprintf("S-%016x", 0x2000000000000001+i)
	}
	for i, t := range p.Terminals {
		id[t.Name] = fmt.Sprintf("H-%016x", 0x1000000000000000+16*i)
	}
	ports := map[string][]string{}
	for _, c := range p.Cables {
		for _, e := range [][2]End{{c.A, c.B}, {c.B, c.A}} {
			ports[e[0].Node] = append(ports[e[0].Node], fmt.Sprintf("[%d]\t\"%s\"[%d]", e[0].Port, id[e[1].Node], e[1].Port))
		}
	}
	var b strings.Builder
	for _, s := range p.Switches {
		fmt.Fprintf(&b, "switchguids=0x%s\nSwitch\t16 \"%s\"\t\t# \"%s\" base port 0 lid 0 lmc 0\n",
			id[s.Name][2:], id[s.Name], s.Name)
		for _, line := range ports[s.Name] {
			fmt.Fprintf(&b, "%s\t\t# \"\" lid 0 4xHDR\n", line)
		}
		b.WriteString("\n")
	}
	for _, t := range p.Terminals {
		fmt.Fprintf(&b, "caguid=0x%s\nCa\t1 \"%s\"\t\t# \"%s\"\n", id[t.Name][2:], id[t.Name], t.Name)
		fmt.Fprintf(&b, "%s\t\t# lid 0 lmc 0 \"\" lid 0 4xHDR\n\n", ports[t.Name][0])
	}
	return b.String()
}

// start runs a program until the test ends, and returns once it has written a word.
func start(t *testing.T, cmd *exec.Cmd, word string) {
	t.Helper()
	out, err := cmd.StdoutPipe()
	if err == nil {
		err = cmd.Start()
	}
	if err != nil {
		t.Fatal(err)
	}
	said := make(chan bool, 1)
	go func() {
		found, tail := false, ""
		in := bufio.NewReader(out)
		for {
			c, err := in.ReadByte()
			if err != nil {
				break
			}
			if tail += string(c); len(tail) > len(word) {
				tail = tail[1:]
			}
			if !found && tail == word {
				found = true
				said <- true
			}
		}
		if !found {
			said <- false
		}
	}()
	t.Cleanup(func() {
		cmd.Process.Kill()
		cmd.Wait()
	})
	if !<-said {
		t.Fatalf("%s ended early", cmd.Path)
	}
}

func (p *programs) run(t *testing.T, parts Parts, levels bool, args ...string) dumps {
	t.Helper()
	dir := t.TempDir()
	write := func(name, content string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	env := append(os.Environ(), "IBSIM_SOCKNAME="+filepath.Base(dir)+t.Name(), "OSM_TMP_DIR="+dir, "OSM_CACHE_DIR="+dir)
	sim := exec.Command(p.sim, "-s", write("net", simulated(parts)))
	sim.Env, sim.Dir = env, dir
	if _, err := sim.StdinPipe(); err != nil { // held open, as ibsim ends with it
		t.Fatal(err)
	}
	start(t, sim, "sim>")
	command := func(ctx context.Context, program string, args ...string) *exec.Cmd {
		cmd := exec.CommandContext(ctx, program, args...)
		cmd.Env = append(slices.Clone(env), "LD_PRELOAD="+p.library, "SIM_HOST=H-1000000000000000")
		cmd.Dir = dir
		return cmd
	}
	write("torus.conf", torusConf)
	write("roots", firstGroup)
	// 0x43 has it write its tables.
	options := []string{"-F", write("opensm.conf", "force_log_flush TRUE\n"), "-s", "0", "-D", "0x43", "-f", "stdout"}
	start(t, command(t.Context(), p.manager, append(options, args...)...), "SUBNET UP")
	d := dumps{}
	var err error
	if d["topology"], err = command(t.Context(), p.discover).Output(); err != nil {
		t.Fatal(err)
	}
	for kind, name := range map[string]string{"tables": "opensm-lfts.dump", "lanes": "opensm-sl2vl.dump"} {
		if d[kind], err = os.ReadFile(filepath.Join(dir, name)); err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
	}
	if !levels {
		return d
	}
	read, err := ReadTopology(bytes.NewReader(d["topology"]))
	if err != nil {
		t.Fatal(err)
	}
	for _, from := range read.Terminals { // one after another, as Flightpath asks
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		out, err := command(ctx, p.query, "--slid", fmt.Sprint(from.LID), "PR").Output()
		cancel()
		if err != nil {
			t.Fatal(err)
		}
		d["paths"] = append(d["paths"], out...)
	}
	return d
}
