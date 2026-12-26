// SPDX-License-Identifier: Apache-2.0

package infiniband

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sineferro/flightpath/internal/standin"
)

const (
	leafEnd = `{ SW Ports:06 SystemGUID:0000000000000001 NodeGUID:000000000000000A PortGUID:000000000000000A VenID:000000 ` +
		`DevID:0000 Rev:000000A1 {leaf {1}} LID:0002 PN:%02X }`
	hostEnd = `{ CA-SM Ports:01 SystemGUID:0000000000000010 NodeGUID:0000000000000010 PortGUID:0000000000000011 VenID:00000000 ` +
		`DevID:0000 Rev:000000A1 {tray/hca0} LID:0011 PN:01 }`
	spineEnd = `{ SW Ports:01 SystemGUID:000000000000000B NodeGUID:000000000000000B PortGUID:000000000000000B VenID:000000 ` +
		`DevID:0000 Rev:000000A1 {spine} LID:0003 PN:01 }`
	linkEnd = " PHY=4x LOG=ACT SPD=??\n"
)

func TestDiscovered(t *testing.T) {
	l1, l12 := fmt.Sprintf(leafEnd, 1), fmt.Sprintf(leafEnd, 12)
	list := l1 + " " + hostEnd + linkEnd + l12 + " " + spineEnd + linkEnd +
		spineEnd + " " + l12 + linkEnd + hostEnd + " " + l1 + linkEnd
	const said = `# Net status

Switch 12 "S-000000000000000a"	nodeguid a	sysimgguid a
#	Forwarding table 0-3: [0]FF [1]0
a	[0]	"Sma Port"[0]	 lid 2 lmc 0 smlid 1  4x  2.5G Active/LinkUp
a	[1]	"H-0000000000000010"[1]	  4x  25G Active/LinkUp
a	[2]		  4x 100G Down/Polling
a	[12]	"S-000000000000000b"[1]	  1x 100G Active/LinkUp	# err_rate 1

Switch 1 "S-000000000000000b"	nodeguid b	sysimgguid b
b	[1]	"S-000000000000000a"[12]	  1x 100G Active/LinkUp

Ca 1 "H-0000000000000010"	nodeguid 10	sysimgguid 10
11	[1]	"S-000000000000000a"[1]	 lid 17 lmc 0 smlid 1  4x  25G Active/LinkUp

Ca 1 "H-0000000000000020"	nodeguid 20	sysimgguid 20
21	[1]	"S-000000000000000c"[1]	 lid 0 lmc 0 smlid 0  4x 100G Init/LinkUp
`
	const want = `
Switch	6 "S-000000000000000a"		# "leaf {1}" base port 0 lid 2 lmc 0
[1]	"H-0000000000000010"[1]		# "tray/hca0" lid 17 4xEDR
[12]	"S-000000000000000b"[1]		# "spine" lid 3 1xNDR

Switch	1 "S-000000000000000b"		# "spine" base port 0 lid 3 lmc 0
[1]	"S-000000000000000a"[12]		# "leaf {1}" lid 2 1xNDR

Ca	1 "H-0000000000000010"		# "tray/hca0"
[1](0000000000000011)	"S-000000000000000a"[1]		# lid 17 lmc 0 "leaf {1}" lid 2 4xEDR
`
	if got, err := discovered(said, []byte(list)); err != nil || string(got) != want {
		t.Errorf("%s\n%v, want\n%s", got, err, want)
	}
	for name, c := range map[string][2]string{
		"a cable that is out since": {strings.Replace(said, "\"H-0000000000000010\"[1]\t  4x  25G Active/LinkUp",
			"\t  4x  25G Down/Polling", 1),
			list},
		"a cable that is in since": {strings.Replace(said, "[2]\t\t  4x 100G Down/Polling",
			"[2]\t\"H-0000000000000020\"[1]\t  4x 100G Init/LinkUp", 1),
			list},
		"half a list":     {said, list[:strings.LastIndex(list, "{")]},
		"part of a list":  {said, l1 + " " + hostEnd + linkEnd},
		"in another port": {strings.Replace(said, "\"S-000000000000000a\"[12]", "\"S-000000000000000a\"[11]", 1), list},
	} {
		if got, err := discovered(c[0], []byte(c[1])); !errors.Is(err, errMoved) {
			t.Errorf("%s: %s, %v", name, got, err)
		}
	}
	if _, err := discovered(strings.Replace(said, " 25G", "  9G", 1), []byte(list)); err == nil || !strings.Contains(err.Error(),
		`"9G"`) {
		t.Error("an unknown speed is", err)
	}
}

func FuzzDiscovered(f *testing.F) {
	f.Add("Switch 1 \"S-000000000000000a\"\na\t[1]\t\"H-0000000000000010\"[1]\t  4x  25G Active/LinkUp\n",
		[]byte(fmt.Sprintf(leafEnd, 1)+" "+hostEnd+linkEnd))
	f.Fuzz(func(t *testing.T, said string, list []byte) {
		out, err := discovered(said, list)
		if ports := strings.Count(string(out), "\n["); err == nil && ports < strings.Count(strings.TrimSuffix(string(list), "\n"),
			"\n") {
			t.Errorf("%d ports of\n%s", ports, list)
		}
	})
}

// sweep has OpenSM's files be as after a sweep, at a time that is so many seconds later, and gives what ibsim says then.
func (tr *trial) sweep(at int, lanes bool, files string) (said string) {
	tr.Helper()
	var dump, list strings.Builder
	for _, n := range tr.f.topology.nodes {
		kind, id := "Ca", "CA"
		if n.isSwitch {
			kind, id = "Switch", "SW"
		}
		fmt.Fprintf(&dump, "%s 6 %q\n", kind, n.id())
		for number, p := range n.ports {
			fmt.Fprintf(&dump, "%x\t[%d]\t%s\t  4x 100G Active/LinkUp\n", n.guid, number, p)
			far := "CA"
			if p.isSwitch {
				far = "SW"
			}
			const end = "{ %s Ports:06 SystemGUID:1 NodeGUID:%016X PortGUID:%016X VenID:1 {%s} LID:0001 PN:%02X } "
			fmt.Fprintf(&list, end+end+"\n", id, n.guid, n.guid, n.name, number, far, p.guid, p.guid, p.name, p.number)
		}
	}
	for i, name := range dumps {
		content := files + " " + name
		if i == subnet {
			content = list.String()
		}
		if i == sl2vl && !lanes {
			continue
		}
		path, when := tr.f.keptPath(name), time.Unix(int64(1000+at), int64(i))
		if err := errors.Join(os.WriteFile(path, []byte(content), 0o600), os.Chtimes(path, when, when)); err != nil {
			tr.Fatal(err)
		}
	}
	return dump.String()
}

func until(t *testing.T, what string, is func() bool) {
	t.Helper()
	for deadline := time.Now().Add(standin.Limit); !is(); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("no end of waiting: " + what)
		}
	}
}

// written waits until the directory is the one of a sweep, and gives its files.
func (tr *trial) written(number int) map[string]string {
	tr.Helper()
	link, files := filepath.Join(tr.f.Dir, "routes"), map[string]string{}
	until(tr.T, fmt.Sprint("the routes of sweep ", number), func() bool {
		to, _ := os.Readlink(link)
		return to == fmt.Sprint("routes.", number)
	})
	all, err := os.ReadDir(link)
	if err != nil {
		tr.Fatal(err)
	}
	for _, e := range all {
		b, err := os.ReadFile(filepath.Join(link, e.Name()))
		if err != nil {
			tr.Fatal(err)
		}
		files[e.Name()] = string(b)
	}
	return files
}

const ran = "Dec 24 01:50:50 1 [1] 0x02 -> osm_ucast_mgr_process: %s tables configured on all switches\n"

func TestServeWritesRoutes(t *testing.T) {
	tr := standIns(t)
	query := filepath.Join(tr.dir, "saquery")
	once := filepath.Join(tr.dir, "once")
	tr.with = func(f *Fabric) {
		f.Routes, f.QoS, f.RoutingEngine, f.SAQuery = true, true, "ftree,updn", query
		// Of another run.
		if err := errors.Join(os.MkdirAll(filepath.Join(f.Dir, "routes.7"), 0o700), os.MkdirAll(f.keptPath(), 0o700),
			os.Symlink("routes.7", filepath.Join(f.Dir, "routes")), os.WriteFile(f.keptPath(dumps[sl2vl]), nil, 0o600),
			os.WriteFile(filepath.Join(f.Dir, "routes.mine"), nil, 0o600),
			os.WriteFile(filepath.Join(f.Dir, "saquery.mine"), nil, 0o600)); err != nil {
			t.Fatal(err)
		}
	}
	tr.serve(triedCables)
	sm := tr.opensm()
	if left, _ := filepath.Glob(filepath.Join(tr.f.Dir, "routes*")); len(left) != 1 || filepath.Base(left[0]) != "routes.mine" {
		t.Errorf("of the last run there is %q", left)
	}
	if _, err := os.Stat(tr.f.keptPath(dumps[sl2vl])); err == nil {
		t.Error("the last run's lanes are there")
	}
	options, _ := os.ReadFile(tr.f.optionsPath())
	for _, want := range []string{"\nrouting_engine ftree,updn\n", "\nqos TRUE\n", "\nlog_flags 0x43\n",
		"\nforce_log_flush TRUE\n"} {
		if !strings.Contains(string(options), want) {
			t.Errorf("no %q in %s", want, options)
		}
	}
	// While saquery runs for the first time OpenSM writes anew, so what was read may be of two sweeps.
	script := fmt.Sprintf("#!/bin/sh\necho \"$@ at $SIM_HOST\"\n[ -e %s ] || { echo new >> %s; : > %[1]s; }\n", once,
		tr.f.keptPath(dumps[subnet]))
	if err := os.WriteFile(query, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	tr.refuse <- tr.sweep(1, true, "first")
	sm.say(fmt.Sprintf(ran, "updn") + "SUBNET UP\n")
	tr.told("Dump")
	tr.isUp()
	until(t, "saquery has written", func() bool { _, err := os.Stat(once); return err == nil })
	for _, name := range []string{"second", "third", "fourth"} {
		at := map[string]int{"second": 2, "third": 3, "fourth": 4}[name]
		lanes := at < 4 // those of the third are there still
		tr.refuse <- tr.sweep(at, lanes, name)
		sm.say(fmt.Sprintf(ran, "updn") + "Dec 24 01:50:50 1 [1] 0x02 -> SUBNET UP\n")
		tr.told("Dump")
		got := tr.written(at)
		id := tr.f.topology.nodes[slices.IndexFunc(tr.f.topology.nodes, func(n *node) bool { return n.name == "a/hca0" })].id()
		want := map[string]string{dumps[lfts]: name + " " + dumps[lfts], dumps[sl2vl]: name + " " + dumps[sl2vl],
			"opensm.txt": "routing_engine ftree,updn\n" + fmt.Sprintf(ran, "updn")}
		if lanes {
			want["saquery.txt"] = strings.Repeat("--slid 1 PR at "+id+"\n", 2)
		} else {
			delete(want, dumps[sl2vl])
		}
		topology := got["ibnetdiscover.txt"]
		if delete(got, "ibnetdiscover.txt"); strings.Count(topology, "\n[") != 6 || fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("%s:\n%q; want\n%q, and the topology\n%s", name, got, want, topology)
		}
	}
	if left, _ := filepath.Glob(filepath.Join(tr.f.Dir, "routes.[0-9]*")); len(left) != 2 {
		t.Errorf("there is %q; want the last and the one before", left)
	}
	for _, name := range []string{"routes.mine", "saquery.mine"} {
		if _, err := os.Stat(filepath.Join(tr.f.Dir, name)); err != nil {
			t.Error("what is no run's is gone:", err)
		}
	}
	// One that is given up leaves nothing, and the last stays while the next is made.
	if err := os.Remove(once); err != nil {
		t.Fatal(err)
	}
	tr.refuse <- tr.sweep(5, true, "given up")
	sm.say("SUBNET UP\n")
	tr.told("Dump")
	until(t, "the end of the fifth", func() bool {
		_, err := os.Stat(once)
		_, still := os.Stat(filepath.Join(tr.f.Dir, "routes.5"))
		return err == nil && errors.Is(still, os.ErrNotExist)
	})
	seen := fmt.Sprintf("#!/bin/sh\ncat %s/routes/opensm.txt\n", tr.f.Dir)
	if err := os.WriteFile(query, []byte(seen), 0o700); err != nil {
		t.Fatal(err)
	}
	tr.refuse <- tr.sweep(6, true, "sixth")
	sm.say("SUBNET UP\n")
	tr.told("Dump")
	if got := tr.written(6)["saquery.txt"]; !strings.Contains(got, "updn tables") {
		t.Errorf("while the sixth is made the last has %q", got)
	}
	// The file that OpenSM writes last is older than the first: it is in the middle of a sweep.
	when := time.Unix(2000, 0)
	if err := os.Chtimes(tr.f.keptPath(dumps[lfts]), when, when); err != nil {
		t.Fatal(err)
	}
	if _, err := tr.f.dumped(); !errors.Is(err, errMoved) {
		t.Errorf("in the middle of a sweep %v", err)
	}
	// Without its answers the rest is written, and said so.
	if err := os.WriteFile(query, []byte("#!/bin/sh\necho half\nexit 3\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	tr.refuse <- tr.sweep(7, true, "seventh")
	sm.say("SUBNET UP\n")
	tr.told("Dump")
	if got := tr.written(7); len(got) != 4 || got["saquery.txt"] != "" {
		t.Errorf("without saquery %q", got)
	}
	// An answer that never comes is not waited for either.
	waits := filepath.Join(t.TempDir(), "waits")
	if err := os.WriteFile(query, []byte("#!/bin/sh\n: > "+waits+"\nexec sleep 1000\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	tr.refuse <- tr.sweep(8, true, "eighth")
	sm.say("SUBNET UP\n")
	tr.told("Dump")
	until(t, "saquery waits", func() bool { _, err := os.Stat(waits); return err == nil })
	select {
	case tr.slow <- time.Time{}:
	case <-time.After(standin.Limit):
		t.Fatal("saquery has no limit")
	}
	if got := tr.written(8); len(got) != 4 || got["saquery.txt"] != "" {
		t.Errorf("without an answer %q", got)
	}
	tr.cancel()
	if err := tr.ends(); err != nil {
		t.Error(err)
	}
	tr.over <- nil
	if !strings.Contains(tr.log.String(), "the service levels are not told") {
		t.Errorf("the log has %q", tr.log.String())
	}
}
