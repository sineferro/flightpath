// SPDX-License-Identifier: Apache-2.0

package infiniband

import (
	"cmp"
	"fmt"
	"strings"
	"testing"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/internal/partition"
)

var dataPortTexts = []struct {
	text string
	want DataPort // the zero for a text that is refused
}{
	{"a/hca0", DataPort{At: fabric.End{Enclosure: "a", Port: "hca0"}}},
	{"b/x/y=02:00:00:00:00:00:71:01", DataPort{fabric.End{Enclosure: "b", Port: "x/y"}, "02:00:00:00:00:00:71:01"}},
	{"a/b=c=d", DataPort{fabric.End{Enclosure: "a", Port: "b"}, "c=d"}},
	{"", DataPort{}},
	{"hca0", DataPort{}},
	{"/hca0", DataPort{}},
	{"a/", DataPort{}},
	{"a/=02:00:00:00:00:00:71:01", DataPort{}},
	{"a=b/c", DataPort{}},
	{"a/hca0=", DataPort{}},
}

func TestParseDataPort(t *testing.T) {
	for _, c := range dataPortTexts {
		if got, err := ParseDataPort(c.text); got != c.want || (err != nil) != (c.want == DataPort{}) {
			t.Errorf("%q: %+v, %v, want %+v", c.text, got, err, c.want)
		}
	}
}

func FuzzParseDataPort(f *testing.F) {
	for _, c := range dataPortTexts {
		f.Add(c.text)
	}
	f.Fuzz(func(t *testing.T, text string) {
		p, err := ParseDataPort(text)
		if err != nil {
			return
		}
		again := p.name()
		if p.GUID != "" {
			again += "=" + p.GUID
		}
		if again != text || p.At.Enclosure == "" || p.At.Port == "" {
			t.Errorf("%q is %+v", text, p)
		}
		if (Data{Ports: []DataPort{p}}).CheckPorts() == nil {
			if guid, _ := p.guid(); (guid == 0) != (p.GUID == "") || guid == 1 ||
				guid != 0 && (guid>>56&1 != 0 || (guid-1)>>56&1 != 0) {
				t.Errorf("%q has the GUID %x", text, guid)
			}
		}
	})
}

func dataPorts(t *testing.T, texts ...string) (all []DataPort) {
	t.Helper()
	for _, text := range texts {
		p, err := ParseDataPort(text)
		if err != nil {
			t.Fatal(err)
		}
		all = append(all, p)
	}
	return all
}

func TestDataByItself(t *testing.T) {
	const one = "02:00:00:00:00:00:71:01"
	for _, c := range []struct{ listen, ports, says string }{
		{"", "", ""},
		{":8432", "a/hca0 b/hca0=" + one, ""},
		{"switch.example:8432", "a/hca0=0x0200000000007101", ""},
		{"192.0.2.1:8432", "a/hca0=fe:ff:ff:ff:ff:ff:ff:ff b/hca0=00:00:00:00:00:00:00:02", ""},
		{":1", "a/hca0=" + one + " b/hca0=02:00:00:00:00:00:71:03", ""},
		{"", "a/hca0", "no address"},
		{":8432", "", "no port"},
		{"localhost", "a/hca0", `"localhost" is not HOST:PORT`},
		{"192.0.2.1:65536", "a/hca0", "is not HOST:PORT"},
		{"[2001:db8::1]:8432", "a/hca0", "IPv4"},
		{":1", "a/hca0 b/hca0 a/hca0", "a/hca0 is there twice"},
		{":1", "a/hca0 a/hca0=" + one, "a/hca0 is there twice"},
		{":1", "a/hca0=none", `a/hca0: "none" is no GUID`},
		{":1", "a/hca0=02:00:00:00:00:00:7A:01", "in lower case"},
		{":1", "a/hca0=02:00:00:00:71:01", "is no GUID"},
		{":1", "a/hca0=00:00:00:00:00:00:00:00", "of no port"},
		{":1", "a/hca0=00:00:00:00:00:00:00:01", "of no port"},
		{":1", "a/hca0=02:00:00:00:00:00:00:00", "of no port"}, // the adapter's is 01:ff:ff:ff:ff:ff:ff:ff
		{":1", "a/hca0=03:00:00:00:00:00:00:02", "of no port"},
		{":1", "a/hca0=ff:ff:ff:ff:ff:ff:ff:ff", "of no port"},
		{":1", "a/hca0=" + one + " b/hca0=" + one, "a/hca0 and b/hca0 would both have"},
		// The adapter of the one has the GUID of the other's port.
		{":1", "a/hca0=" + one + " b/hca0=02:00:00:00:00:00:71:02", one},
		{":1", "a/hca0=" + one + " b/hca0=02:00:00:00:00:00:71:00", "02:00:00:00:00:00:71:00"},
	} {
		d := Data{c.listen, dataPorts(t, strings.Fields(c.ports)...)}
		err := cmp.Or(d.CheckListen(), d.CheckPorts())
		if (err == nil) != (c.says == "") || err != nil && !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s at %q: %v, want %q", c.ports, c.listen, err, c.says)
		}
		if _, asked := New(Config{Ibsim: "/", Umad2sim: "/", OpenSM: "/", Speed: "NDR", Adapter: adapterPorts,
			SwitchPort: switchPorts, Data: d}, cabled("a/hca0 leaf/p1", "b/hca0 leaf/p2")); fmt.Sprint(asked) != fmt.Sprint(err) {
			t.Errorf("%s at %q: a fabric has %v, and the check %v", c.ports, c.listen, asked, err)
		}
	}
}

func TestDataPortsOfTheFabric(t *testing.T) {
	at := func(guid uint64) string { return fmt.Sprintf("a/hca0=0x%016x", guid) }
	const twins = "t10980319/hca0 leaf/p1,t39324982/hca0 leaf/p2"
	for _, c := range []struct{ cables, ports, says string }{
		{"a/hca0 leaf/p1,b/hca0 leaf/p2 down", "a/hca0 b/hca0", ""},
		{"a/hca0 leaf/p1", "a/hca1", "a/hca1"},
		{"a/hca0 leaf/p1", "leaf/p1", "leaf/p1"},
		{"a/hca0 leaf/p1", "b/hca0=02:00:00:00:00:00:71:01", "b/hca0"},
		{"a/hca0 leaf/p1", at(guid("a/hca0") + 1), ""}, // which it has anyway
		{"a/hca0 leaf/p1", at(guid("leaf")), "a/hca0 and leaf"},
		{"a/hca0 leaf/p1", at(guid("leaf") + 1), "a/hca0 and leaf"},
		{"a/hca0 leaf/p1", at(guid("leaf") + 2), ""},
		{"a/hca0 leaf/p1,b/hca0 leaf/p2", at(guid("b/hca0")), "a/hca0 and b/hca0"},
		{"a/hca0 leaf/p1,b/hca0 leaf/p2", at(guid("b/hca0") + 1), "a/hca0 and b/hca0"},
		{"a/hca0 leaf/p1,b/hca0 leaf/p2", at(guid("b/hca0") + 2), "a/hca0 and b/hca0"},
		{"a/hca0 leaf/p1,b/hca0 leaf/p2", at(guid("b/hca0")+1) + " b/hca0=02:00:00:00:00:00:71:01", ""},
		{twins, "", "t10980319/hca0 and t39324982/hca0"},
		{twins, "t10980319/hca0=02:00:00:00:00:00:71:01", ""},
	} {
		top, err := newTopology(cabled(strings.Split(c.cables, ",")...), adapterPorts, switchPorts)
		if err != nil {
			t.Fatal(err)
		}
		err = top.give(dataPorts(t, strings.Fields(c.ports)...))
		if (err == nil) != (c.says == "") || err != nil && !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s of %s: %v, want %q", c.ports, c.cables, err, c.says)
		}
	}
}

// A GUID that is given is the port's wherever one is, and the others keep theirs.
func TestAGivenGUIDIsThePorts(t *testing.T) {
	const given = 0x020000000000_7101
	f, err := New(Config{Ibsim: "/", Umad2sim: "/", OpenSM: "/", Speed: "NDR", Adapter: adapterPorts, SwitchPort: switchPorts,
		Data: Data{":1", dataPorts(t, "a/hca0=02:00:00:00:00:00:71:01", "b/hca0")}}, cabled("a/hca0 leaf/p1", "b/hca0 leaf/p2"))
	if err != nil {
		t.Fatal(err)
	}
	made := partition.GUID(guid("b/hca0") + 1)
	if got := f.GUIDs(); len(got) != 2 || got["a/hca0"] != given || got["b/hca0"] != made {
		t.Errorf("the GUIDs are %x", got)
	}
	if !f.topology.hasPort(given) || f.topology.hasPort(partition.GUID(guid("a/hca0")+1)) {
		t.Error("a partition takes another GUID than the one that is given")
	}
	// ibsim gives an adapter's port the GUID after its own.
	for _, want := range []string{"caguids=0x0200000000007100\nCa\t1 \"H-0200000000007100\"", `"H-0200000000007100"[1]`,
		fmt.Sprintf("caguids=0x%016x\n", guid("b/hca0"))} {
		if text := string(f.topology.file("NDR")); !strings.Contains(text, want) {
			t.Errorf("%q is not in\n%s", want, text)
		}
	}
	if got := f.Environment()["SIM_HOST"]; got != "H-0200000000007100" {
		t.Errorf("a program at the port of OpenSM is at %s", got)
	}
}
