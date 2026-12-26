// SPDX-License-Identifier: Apache-2.0

package routes

import (
	"bytes"
	"errors"
	"reflect"
	"strings"
	"testing"
)

const topologyText = `#
# Topology file: generated on Thu Dec 24 01:28:47 2026
#
# Initiated from node 1000000000000000 port 1000000000000001

vendid=0x0
devid=0x0
sysimgguid=0x2000000000010001		# Chassis 1 (cc) slot 2
switchguid=0x2000000000010001(2000000000010001)	# port 0 lid 4 lmc 0
Switch	4 "S-2000000000010001"		# "a "leaf" base port 0 lid 9 lmc 1" enhanced port 0 lid 4 lmc 0
[1]	"H-1000000000000020"[2](1000000000000021) 		# "one" lid 5 1xSDR x" lid 6 4xHDR
[3][ext 5]	"S-2000000000020000"[2]		# "spine" lid 3 2xNDR slot 4

switchguid=0x2000000000020000(2000000000020000)
Switch	2 "S-2000000000020000"		# "spine" base port 0 lid 3 lmc 0
[2]	"S-2000000000010001"[3][ext 5]		# "leaf" lid 4 2xNDR

caguid=0x1000000000000020
Ca	2 "H-1000000000000020"		# "one"
[2](1000000000000021) 	"S-2000000000010001"[1]		# lid 6 lmc 1 "a "leaf"" lid 4 4xHDR
`

const tablesText = spineTable + leafTable

const spineTable = `Unicast lids [0-7] of switch Lid 3 guid 0x2000000000020000 ('spine'):
0x0003 000 # Switch portguid 0x2000000000020000: 'spine'
0x0006 002 # Channel Adapter portguid 0x1000000000000021: 'one'
7 lids dumped
`

const leafTable = `Unicast lids [0x0-0x7] of switch Lid 4 guid 0x2000000000010001 (a "leaf"):
  Lid  Out   Destination
       Port     Info 
0x0006 001 : (Channel Adapter portguid 0x1000000000000021: 'one')
0x0007 001 : (Channel Adapter portguid 0x1000000000000021: 'one')
2 valid lids dumped 
`

const lanesText = `Channel Adapter 0x1000000000000021, base LID 6, "one"
#in out : 0  1  2  3  4  5  6  7  8  9  10 11 12 13 14 15
#--------------------------------------------------------
0   0   : 9  9  9  9  9  9  9  9  9  9  9  9  9  9  9  9 
#--------------------------------------------------------

Switch 0x2000000000010001, base LID 4, "a "leaf""
#in out : 0  1  2  3  4  5  6  7  8  9  10 11 12 13 14 15
#--------------------------------------------------------
1   3   : 0  1  2  3  4  5  6  7  0  1  2  3  4  5  6  15
#--------------------------------------------------------
` + spineLanes

const spineLanes = `
Switch 0x2000000000020000, base LID 3, "spine"
2   2   : 0  0  0  0  0  0  0  0  0  0  0  0  0  0  0  0 
`

const pathsText = `PathRecord dump:
		service_id..............0x0000000000000000
		dgid....................fe80::1000:0:0:21
		dlid....................6
		slid....................7
		hop_flow_raw............0x0
		sl......................0xA
		mtu.....................0x84
PathRecord dump:
		dlid....................7
		slid....................6
		sl......................0x0
PathRecord dump:
		dlid....................3
		slid....................6
		sl......................0x1
`

func TestRead(t *testing.T) {
	p, err := ReadTopology(strings.NewReader(topologyText))
	if err != nil {
		t.Fatal(err)
	}
	leaf, spine := "S-2000000000010001", "S-2000000000020000"
	want := Parts{
		Switches: []Switch{{Name: leaf, Description: `a "leaf" base port 0 lid 9 lmc 1`, LID: 4},
			{Name: spine, Description: "spine", LID: 3}},
		Terminals: []Terminal{{Name: "H-1000000000000020[2]", Description: "one", LID: 6, LMC: 1}},
		Cables: []Cable{{End{leaf, 1}, End{"H-1000000000000020[2]", 2}, q("200")},
			{End{leaf, 3}, End{spine, 2}, q("200")}},
	}
	if !reflect.DeepEqual(p, want) {
		t.Errorf("topology %+v\nwant %+v", p, want)
	}
	if err := ReadTables(strings.NewReader(tablesText), &p); err != nil {
		t.Fatal(err)
	}
	const no = NoPort
	if a, b := p.Switches[0].Table, p.Switches[1].Table; !bytes.Equal(a, []byte{no, no, no, no, no, no, 1, 1}) ||
		!bytes.Equal(b, []byte{no, no, no, 0, no, no, 2}) {
		t.Errorf("tables %v and %v", a, b)
	}
	if err := ReadLanes(strings.NewReader(lanesText), &p); err != nil {
		t.Fatal(err)
	}
	row := [16]uint8{0, 1, 2, 3, 4, 5, 6, 7, 0, 1, 2, 3, 4, 5, 6, 15}
	if got := p.Switches[0].Lanes; len(got) != 1 || got[[2]uint8{1, 3}] != row {
		t.Errorf("lanes %v", got)
	}
	if _, known := p.SL(6, 7); known {
		t.Error("levels that nobody told")
	}
	if err := ReadPaths(strings.NewReader(pathsText), &p); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		slid, dlid uint16
		sl         uint8
		known      bool
	}{{7, 6, 10, true}, {6, 7, 0, true}, {6, 6, 0, false}, {6, 3, 0, false}, {3, 6, 0, false}} {
		if sl, known := p.SL(c.slid, c.dlid); sl != c.sl || known != c.known {
			t.Errorf("from %d to %d: level %d, %v", c.slid, c.dlid, sl, known)
		}
	}
}

// Lanes that are cut off are refused, or Deadlock has no answer, or the one that it has with all of them.
func TestLanesCutOff(t *testing.T) {
	d := kept(t, "ring-dfsssp")
	refused, untold := 0, 0
	for end := 0; end < len(d["lanes"]); end += 97 {
		p, err := ReadTopology(bytes.NewReader(d["topology"]))
		if err = errors.Join(err, ReadTables(bytes.NewReader(d["tables"]), &p)); err != nil {
			t.Fatal(err)
		}
		if err := ReadLanes(bytes.NewReader(d["lanes"][:end]), &p); err != nil {
			refused++
			continue
		}
		if err := ReadPaths(bytes.NewReader(d["paths"]), &p); err != nil {
			t.Fatal(err)
		}
		if _, err := network(t, p).Deadlock(); errors.Is(err, ErrNotTold) {
			untold++
		} else if err != nil || !bytes.Contains(d["lanes"][end:], []byte("Channel")) {
			t.Fatalf("%d of %d bytes: %v", end, len(d["lanes"]), err)
		}
	}
	if refused == 0 {
		t.Error("nothing is refused")
	}
}

func TestReadErrors(t *testing.T) {
	topology := func(s string, _ *Parts) error { _, err := ReadTopology(strings.NewReader(s)); return err }
	tables := func(s string, p *Parts) error { return ReadTables(strings.NewReader(s), p) }
	lanes := func(s string, p *Parts) error { return ReadLanes(strings.NewReader(s), p) }
	paths := func(s string, p *Parts) error { return ReadPaths(strings.NewReader(s), p) }
	for _, c := range []struct {
		name     string
		read     func(string, *Parts) error
		text     string
		old, new string
		want     string
	}{
		{"no switch", topology, topologyText, topologyText, "secret\n", "topology, line 2: not understood: it has no switch"},
		{"an id that is none", topology, topologyText, `4 "S-2000000000010001"`, `4 "secret"`, "topology, line 10"},
		{"a port of nobody", topology, topologyText, "Switch\t4", "switch\t4", "topology, line 11"},
		{"a switch without a LID", topology, topologyText, "enhanced port 0", "", "topology, line 10"},
		{"a LID too high", topology, topologyText, "lid 6 lmc 1", "lid 49152 lmc 1", "topology, line 20"},
		{"an LMC too high", topology, topologyText, "lid 6 lmc 1", "lid 6 lmc 8", "topology, line 20"},
		{"a port too high", topology, topologyText, "[1]\t", "[255]\t", "topology, line 11"},
		{"a far port too high", topology, topologyText, "[2](1000000000000021) \t\t", "[255](1000000000000021) \t\t",
			"topology, line 11"},
		{"no speed", topology, topologyText, "lid 6 4xHDR", "lid 6 4x???", "topology, line 11"},
		{"a new speed", topology, topologyText, "lid 6 4xHDR", "lid 6 4xQQR", "topology, line 11"},
		{"a long line", topology, topologyText, "vendid", strings.Repeat("x", maxLine), "topology, line 6: too large"},
		{"tables of nobody", tables, tablesText, "0x2000000000020000 (", "0x2000000000020009 (", "tables, line 1"},
		{"a table twice", tables, tablesText, "0x2000000000010001 (", "0x2000000000020000 (", "tables, line 5"},
		{"a table with no end", tables, tablesText, "7 lids dumped\n", "", "tables, line 4"},
		{"tables that end early", tables, tablesText, "2 valid lids dumped \n", "", "tables, line 10: not understood: it ends"},
		{"a switch without a table", tables, tablesText, leafTable, "", "tables, line 5"},
		{"a multicast LID", tables, tablesText, "0x0006 002", "0xc000 002", "tables, line 3"},
		{"a LID twice in a table", tables, tablesText, "0x0006 002", "0x0003 002", "tables, line 3: not understood: a LID that"},
		{"port 256", tables, tablesText, "0x0006 002", "0x0006 256", "tables, line 3"},
		{"no table", tables, tablesText, "0x0006 002", "secret", "tables, line 3"},
		{"an entry before", tables, tablesText, tablesText, "0x0006 002 #\n", "tables, line 1"},
		{"lanes of nobody", lanes, lanesText, "LID 4", "LID 5", "lanes, line 7"},
		{"lane 16", lanes, lanesText, "6  15", "6  16", "lanes, line 10"},
		{"15 levels", lanes, lanesText, "6  15", "6", "lanes, line 10"},
		{"lanes at port 255", lanes, lanesText, "1   3", "255   3", "lanes, line 10"},
		{"no lanes", lanes, lanesText, "Channel", "secret", "lanes, line 1"},
		{"lanes of one switch", lanes, lanesText, spineLanes, "", "lanes, line 12: not understood: it ends"},
		{"lanes twice", lanes, lanesText, spineLanes, lanesText, "lanes, line 18"},
		{"a row that is cut off", lanes, lanesText, "0 \n", "0", "lanes, line 14: not understood: it ends within"},
		{"no level", paths, pathsText, "\t\tsl......................0xA\n", "", "paths, line 8"},
		{"a last one without", paths, pathsText, "\t\tsl......................0x0\n", "", "paths, line 12"},
		{"a level twice, the first 0", paths, pathsText, "sl......................0x0\n",
			"sl......................0x0\n\t\tsl......................0x1\n", "paths, line 13"},
		{"two levels for a pair", paths, pathsText, "dlid....................3\n", "dlid....................7\n",
			"paths, line 17: not understood: two service levels"},
		{"half a number", paths, pathsText, "\n\t\tsl......................0x1\n", "",
			"paths, line 15: not understood: it ends within"},
		{"level 16", paths, pathsText, "0xA", "0x10", "paths, line 7"},
		{"two LIDs", paths, pathsText, "\t\tservice_id..............0x0000000000000000", "\t\tdlid....................6",
			"paths, line 4"},
	} {
		p, err := ReadTopology(strings.NewReader(topologyText))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(c.text, c.old) {
			t.Fatalf("%s: nothing to replace", c.name)
		}
		err = c.read(strings.Replace(c.text, c.old, c.new, 1), &p)
		if err == nil || !strings.HasPrefix(err.Error(), "routes: "+c.want) || strings.Contains(err.Error(), "secret") {
			t.Errorf("%s: %v, want %s", c.name, err, c.want)
		} else if !errors.Is(err, ErrRead) && !errors.Is(err, ErrSize) {
			t.Errorf("%s: %v is of no kind", c.name, err)
		}
	}
	// What is read is bounded by the pairs that the network has, 4 LIDs in this one, and not by a size of its own.
	p, err := ReadTopology(strings.NewReader(topologyText))
	if err != nil {
		t.Fatal(err)
	}
	if err := ReadPaths(strings.NewReader(strings.Repeat("\n", 4*4*maxLine-1)), &p); err != nil {
		t.Errorf("as long as may be: %v", err)
	}
	if err := ReadPaths(strings.NewReader(strings.Repeat("\n", 4*4*maxLine)), &p); !errors.Is(err, ErrSize) {
		t.Errorf("more than all pairs: %v", err)
	}
	if err := ReadLanes(failing{}, &Parts{}); !errors.Is(err, errFailing) {
		t.Error(err)
	}
}

var errFailing = errors.New("gone")

type failing struct{}

func (failing) Read([]byte) (int, error) { return 0, errFailing }
