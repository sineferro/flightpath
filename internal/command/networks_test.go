// SPDX-License-Identifier: Apache-2.0

package command

import (
	"cmp"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/sineferro/libhootl/cli/exitcode"
	"github.com/sineferro/libhootl/testing/await"
	"github.com/sineferro/libhootl/testing/isolate"

	"github.com/sineferro/flightpath/fabricapi"
	"github.com/sineferro/flightpath/internal/standin"
)

// secondPort is the file of threeHosts for the second port of the same hosts: they have two, and the first has no cable here.
func secondPort(network, technology string, lanes int) string {
	return strings.NewReplacer("[{plane: 1}]", "[{plane: 1}, {plane: 1}]", "/eth0", "/eth1", "/hca0", "/hca1").
		Replace(threeHosts(network, technology, lanes))
}

// thirdPort is the same for the third port.
func thirdPort(network string) string {
	return strings.NewReplacer("[{plane: 1}]", "[{plane: 1}, {plane: 1}, {plane: 1}]", "/eth0", "/eth2").
		Replace(threeHosts(network, "Ethernet 25", 1))
}

// several runs the networks of a file of networks, whose text has %[1]s where the directory of it is. The files of the
// networks lie beside it, by their names.
func several(t *testing.T, text string, files map[string]string) *driven {
	t.Helper()
	dir := isolate.SocketDir(t)
	t.Cleanup(func() { allKnown(t, filepath.Join(dir, "run")) })
	files = maps.Clone(files)
	files["networks.yaml"] = "apiVersion: flightpath/v0\nkind: Networks\nnetworks:\n" + strings.ReplaceAll(text, "DIR", dir)
	for name, text := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return &driven{T: t, args: []string{"serve", "--dir", filepath.Join(dir, "run"), "--networks",
		filepath.Join(dir, "networks.yaml")}}
}

// Two Ethernets and two NVLink domains of one process, which share hosts or have their own, are apart.
func TestServeSeveralOfAKind(t *testing.T) {
	t.Parallel()
	mgmt, storage := newCards(t, "1", "2"), newCards(t, "1", "2")
	nvl := strings.ReplaceAll(threeHosts("red", "NVLink", 1), "host-", "tray-")
	sockets := func(c *cards, port string) string {
		return fmt.Sprintf("{sockets: [\"host-%%n/%s=%s/%%n\"]}", port, c.dir)
	}
	d := several(t, "  mgmt: {file: mgmt.yaml, ethernet: "+sockets(mgmt, "eth0")+"}\n"+
		"  storage: {file: storage.yaml, ethernet: "+sockets(storage, "eth1")+"}\n"+
		"  oob: {file: oob.yaml}\n"+
		"  blue: {file: blue.yaml, nvlink: {nmxc: {listen: \""+isolate.Loopback()+"\"}}}\n"+
		"  red: {file: red.yaml, nvlink: {nmxc: {listen: \""+isolate.Loopback()+"\"}}}\n",
		map[string]string{"mgmt.yaml": threeHosts("mgmt", "Ethernet 25", 1),
			"storage.yaml": secondPort("stor", "Ethernet 100", 1),
			"oob.yaml":     thirdPort("oob"), "blue.yaml": threeHosts("blue", "NVLink", 1), "red.yaml": nvl})
	d.start()
	networks := func() object { return d.status()["networks"].(object) }
	first := networks()
	if got := slices.Sorted(maps.Keys(first)); !slices.Equal(got, []string{"blue", "mgmt", "oob", "red", "storage"}) {
		t.Fatal("the networks are", got)
	}
	if a, b := first["blue"].(object)["nvlink"], first["red"].(object)["nvlink"]; a == nil ||
		reflect.DeepEqual(a, b) {
		t.Error("NMX-C is at", a, b)
	}
	// Where nothing is said a network has sockets for the ports of its own cables, and for none of another's.
	want := []string{"host-1-eth2.sw", "host-2-eth2.sw", "host-3-eth2.sw"}
	if is := under(t, filepath.Join(d.args[2], "oob", "sockets")); !slices.Equal(is, want) {
		t.Errorf("oob has the sockets %q", is)
	}
	crosses := func(c *cards, text string) {
		t.Helper()
		c.send("1", text)
		if got := c.next("2"); got != text {
			t.Errorf("host 2 got %q, want %q", got, text)
		}
	}
	crosses(mgmt, "on the management network")
	crosses(storage, "on the storage network") // and not what went over the other, which came before it
	crosses(mgmt, "and again")

	d.act("fault", `{"network": "storage", "kind": "switch-stop", "of": "stor-leaf-1", "on": true}`)
	d.act("path", `{"path": "host-2/eth1", "out": true}`)
	for name, is := range networks() {
		if want := map[bool]int{true: 1}[name == "storage"]; len(is.(object)["faults"].([]any)) != want {
			t.Errorf("%s has the faults %v", name, is.(object)["faults"])
		}
	}
	crosses(mgmt, "past a fault of the other")

	got := d.does("POST", "/v0/graphql", `{"query": "{network(name: \"storage\") {links {a {name}} enclosures {name}}}"}`)
	wanted := `map[network:map[enclosures:[map[name:host-1] map[name:host-2] map[name:host-3] map[name:stor-leaf-1]] ` +
		`links:[map[a:map[name:host-1/eth1]] map[a:map[name:host-2/eth1]] map[a:map[name:host-3/eth1]]]]]`
	if is := fmt.Sprint(got["data"]); is != wanted {
		t.Error(is)
	}
}

// A plug that is moved to a switch of another network of the same kind is gone from its own, and the other has a cable that its
// file does not name.
func TestAPlugMovedToAnotherNetwork(t *testing.T) {
	t.Parallel()
	mgmt := newCards(t, "1", "2", "3")
	d := several(t, fmt.Sprintf("  mgmt: {file: mgmt.yaml, ethernet: {sockets: [\"host-%%n/eth0=%s/%%n\"]}}\n", mgmt.dir)+
		"  storage: {file: storage.yaml}\n", map[string]string{"mgmt.yaml": threeHosts("mgmt", "Ethernet 25", 1),
		"storage.yaml": secondPort("stor", "Ethernet 100", 1)})
	log := new(await.Output)
	d.log = log
	d.start()
	crosses := func(text string) {
		t.Helper()
		mgmt.send("1", text)
		if got := mgmt.next("2"); got != text {
			t.Errorf("host 2 got %q, want %q", got, text)
		}
	}
	crosses("before")
	d.act("link", `{"link": "host-2/eth0", "to": "stor-leaf-1/swp4"}`)
	log.Await(t, `msg="a cable of another network is in a port of this one, and its file does not name it. Nothing goes over `+
		`it here" network=storage cable=host-2/eth0 in=stor-leaf-1/swp4`)
	d.linkIs("host-2/eth0", "mgmt", false, "stor-leaf-1/swp4")
	mgmt.send("1", "while it is gone")
	d.refused("POST", "/v0/networks/fault", `{"network": "mgmt", "kind": "switch-stop", "of": "stor-leaf-1", "on": true}`,
		409, "no-switch")
	at := d.does("POST", "/v0/graphql", `{"query": "{enclosure(name: \"stor-leaf-1\") {ports {name plugged {a {name}}}}}"}`)
	if is := fmt.Sprint(at["data"]); !strings.Contains(is, "map[name:stor-leaf-1/swp4 plugged:map[a:map[name:host-2/eth0]]]") {
		t.Error("the plug is not seen where it is:", is)
	}
	d.act("link", `{"link": "host-2/eth0", "to": "mgmt-leaf-1/swp4"}`) // the switches of its own network follow it
	d.linkIs("host-2/eth0", "mgmt", true, "mgmt-leaf-1/swp4")
	d.act("link", `{"link": "host-2/eth0", "to": "mgmt-leaf-1/swp2"}`)
	d.linkIs("host-2/eth0", "mgmt", true, "")
	crosses("after") // and not what was sent while it was gone, which came before it
	if s := d.status(); s["valid"] != true {
		t.Error("why is", s["why"])
	}
}

// linkIs fails the test unless the status, the last change and GraphQL say the same of a cable.
func (d *driven) linkIs(name, network string, up bool, to string) {
	d.Helper()
	want := fabricapi.Link{}
	for _, l := range d.does("GET", "/v0/status", "")["facts"].(object)["links"].([]any) {
		if l := l.(object); l["a"] == name {
			want.Up, want.To = l["up"].(bool), fmt.Sprint(cmp.Or(l["to"], any("")))
			if why, _ := l["why"].([]any); (len(why) == 0) != up {
				d.Errorf("%s is up %t, by %v", name, up, why)
			}
		}
	}
	if want.Up != up || want.To != to {
		d.Errorf("in the status %s is up %t, in %q", name, want.Up, want.To)
	}
	var last object
	for _, e := range d.does("GET", "/v0/changes?after=0", "")["changes"].([]any) {
		if e := e.(object); e["key"] == "link/"+name {
			last = e
		}
	}
	if last["value"] != map[bool]string{true: "up", false: "down"}[up] || fmt.Sprint(cmp.Or(last["to"], any(""))) != to {
		d.Errorf("the last change of %s is %v", name, last)
	}
	got := d.does("POST", "/v0/graphql",
		fmt.Sprintf(`{"query": "{network(name: \"%s\") {links(up: %t) {a {name}}}}"}`, network, up))
	if !strings.Contains(fmt.Sprint(got["data"]), name) {
		d.Errorf("%s is not among the links of %s that are up %t: %v", name, network, up, got["data"])
	}
}

// Two rails that are subnets of their own have each a simulator and a manager, with names and files of their own.
func TestServeTwoInfiniBands(t *testing.T) {
	t.Parallel()
	ibsim, opensm := standin.Programs(t)
	each := fmt.Sprintf("infiniband: {ibsim: %s, opensm: %s, umad2sim: %s}", ibsim, opensm, os.DevNull)
	d := several(t, "  rail0: {file: rail0.yaml, "+each+"}\n  rail1: {file: rail1.yaml, "+each+"}\n",
		map[string]string{"rail0.yaml": threeHosts("rail0", "NDR", 4), "rail1.yaml": secondPort("rail1", "NDR", 4)})
	d.start()
	a, b := d.at["rail0"].InfiniBand.Environment, d.at["rail1"].InfiniBand.Environment
	if a["IBSIM_SOCKNAME"] == b["IBSIM_SOCKNAME"] || a["SIM_HOST"] == b["SIM_HOST"] || b["IBSIM_SOCKNAME"] == "" {
		t.Errorf("the simulators are %v and %v", a, b)
	}
	run := d.args[2]
	for name, other := range map[string]string{"rail0": "rail1", "rail1": "rail0"} {
		if _, err := os.Stat(filepath.Join(run, name, "opensm.conf")); err != nil {
			t.Error(err)
		}
		has, err := os.ReadFile(filepath.Join(run, name, "ibsim.net"))
		if err != nil || !strings.Contains(string(has), name+"-leaf-1") || strings.Contains(string(has), other+"-leaf-1") {
			t.Errorf("the fabric of %s is %q, %v", name, has, err)
		}
	}
}

func TestServeRefusesNetworks(t *testing.T) {
	dir := t.TempDir()
	write := func(name, text string) string {
		file := filepath.Join(dir, name)
		if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		return file
	}
	mgmt := write("mgmt.yaml", threeHosts("mgmt", "Ethernet 25", 1))
	write("storage.yaml", threeHosts("stor", "Ethernet 100", 1))
	write("ib.yaml", threeHosts("ib", "NDR", 4))
	write("nvl.yaml", threeHosts("nvl", "NVLink", 1))
	files := 0
	of := func(text string) []string {
		files++
		return []string{"--networks", write(fmt.Sprintf("n%d.yaml", files),
			"apiVersion: flightpath/v0\nkind: Networks\nnetworks:\n"+text)}
	}
	one := of("  a: {file: mgmt.yaml}\n")
	for _, c := range []struct {
		args []string
		says string
	}{
		{append(one, mgmt), "--networks has the files"},
		{append(one, "--seed", "1"), "--seed is of one network"},
		{append(one, "--ibsim", "x"), "--ibsim is of one network"},
		{of(""), "networks: there are none"},
		{of("  a: {file: mgmt.yaml, seed: 1}\n"), "unknown field"},
		{of("  A: {file: mgmt.yaml}\n"), `"A" is not a name`},
		{of("  a: {}\n"), "networks.a.file: the file of the network is to be named"},
		{of("  a: {file: none.yaml}\n"), "none.yaml"},
		{of("  a: {file: mgmt.yaml, nvlink: {}}\n"), "networks.a.nvlink: " + mgmt + " is of ethernet"},
		{of("  a: {file: mgmt.yaml, ethernet: {udp: [x]}}\n"), "networks.a.ethernet.udp: "},
		{of("  a: {file: mgmt.yaml, ethernet: {sockets: [\"host-1/eth9=/x\"]}}\n"), "host-1/eth9 is no host's port"},
		{of("  a: {file: ib.yaml}\n"), "networks.a.infiniband.ibsim: InfiniBand needs it"},
		{of("  a: {file: nvl.yaml, nvlink: {nmxc: {listen: \"0.0.0.0:0\"}}}\n"), "networks.a.nvlink.nmxc.listen: "},
		{of("  a: {file: mgmt.yaml}\n  b: {file: storage.yaml}\n"), "a has a cable from host-1/eth0 to mgmt-leaf-1/swp1, " +
			"and b one from host-1/eth0 to stor-leaf-1/swp1: a port has one cable"},
		{[]string{"--networks", mgmt}, "expected Networks"},
	} {
		var stdout, stderr strings.Builder
		code := run(standin.Context(t), append([]string{"serve", "--dir", t.TempDir()}, c.args...), &stdout, &stderr)
		if code != exitcode.Usage || !strings.Contains(stderr.String(), c.says) || stdout.Len() > 0 {
			t.Errorf("%v: %d, %q; want %q", c.args, code, stderr.String(), c.says)
		}
	}
}
