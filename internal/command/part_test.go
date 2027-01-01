// SPDX-License-Identifier: Apache-2.0

package command

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/sineferro/libhootl/cli/exitcode"
	"github.com/sineferro/libhootl/testing/await"
	"github.com/sineferro/libhootl/testing/isolate"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/fabricapi"
	"github.com/sineferro/flightpath/internal/ethernet"
	"github.com/sineferro/flightpath/internal/standin"
)

// A site of two pods with a leaf each, two spines, and a rack that is a pod by itself: it has an NVLink domain, and its one
// Ethernet port is at the leaf of the second pod.
const (
	podsMgmt = "apiVersion: flightpath/v0\nkind: Network\ntechnology: Ethernet 25\nlanes: 1\nadapters: [{plane: 1}]\n" +
		"hosts: {\"host-{1..4}\": {}, tray-1: {}}\n" +
		"switches: {\"leaf-{1..2}\": {level: 1, plane: 1, ports: 9}, \"spine-{1..2}\": {level: 2, plane: 1, ports: 9}}\n" +
		"cables:\n  - {a: \"host-{1..2}/eth0\", b: \"leaf-1/swp{1..2}\"}\n" +
		"  - {a: \"host-{3..4}/eth0\", b: \"leaf-2/swp{1..2}\"}\n" +
		"  - {a: tray-1/eth0, b: leaf-2/swp3}\n" +
		"  - {a: \"leaf-{1..2}/swp8\", b: \"spine-1/swp{1..2}\"}\n  - {a: \"leaf-{1..2}/swp9\", b: \"spine-2/swp{1..2}\"}\n"
	pods = "pods: {p1: [leaf-1], p2: [leaf-2, host-3, host-4], rack: [tray-1, tray-2, tray-3, nvl-leaf-1]}\n"
)

// inParts are the processes of that site.
type inParts struct {
	*testing.T
	*cards
	dir   string
	files map[string]string // of networks, by the part
	parts map[string]*driven
}

func newParts(t *testing.T) *inParts {
	t.Helper()
	p := &inParts{T: t, cards: newCards(t, "1", "2", "3", "4", "5"), dir: isolate.SocketDir(t), files: map[string]string{},
		parts: map[string]*driven{}}
	address := func() string { return strings.TrimSuffix(isolate.Loopback(), ":0") + ":4790" }
	spine := address()
	write := func(name, text string) string {
		file := filepath.Join(p.dir, name)
		if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		return file
	}
	write("mgmt.yaml", podsMgmt)
	write("nvl.yaml", strings.ReplaceAll(threeHosts("nvl", "NVLink", 1), "host-", "tray-"))
	for _, part := range []string{fabric.Spine, "p1", "p2", "rack"} {
		listen := spine
		if part == "p2" { // all else is the same in each
			listen = address()
		}
		p.files[part] = write(part+".yaml", "apiVersion: flightpath/v0\nkind: Networks\n"+pods+"networks:\n"+
			fmt.Sprintf("  mgmt: {file: mgmt.yaml, ethernet: {sockets: [\"host-%%n/eth0=%s/%%n\"], remote: [\"tray-%%n/eth0\"], "+
				"remoteListen: \"%s\", spine: \"%s\"}}\n", p.cards.dir, listen, spine)+
			"  nvl: {file: nvl.yaml, nvlink: {nmxc: {listen: \""+isolate.Loopback()+"\"}}}\n")
	}
	return p
}

func (p *inParts) part(name string) *driven {
	d := &driven{T: p.T, log: new(await.Output), args: []string{"serve", "--dir", filepath.Join(p.dir, "run-"+name),
		"--networks", p.files[name], "--part", name}}
	p.parts[name] = d
	return d
}

// until waits for the file of neighbours to have a port be as said: a system, or what is wrong with the trunk.
func (d *driven) until(port, want string) {
	d.Helper()
	is := ethernet.Neighbour{}
	for limit := time.Now().Add(standin.Limit); time.Now().Before(limit); time.Sleep(time.Millisecond) {
		all := map[string]ethernet.Neighbour{}
		if b, err := os.ReadFile(d.at["mgmt"].Ethernet.Neighbours); err != nil || json.Unmarshal(b, &all) != nil {
			d.Fatal(err)
		}
		if is = all[port]; is.System == want || is.Remote == want {
			return
		}
	}
	d.Fatalf("%s has %+v, never %s\n%s", port, is, want, d.log)
}

// cause looks for a trunk in the status, in GraphQL and in the changes that has no carrier, and why.
func (d *driven) cause(link, want string) {
	d.Helper()
	d.after(0, "link/"+link+" without a carrier", func(e object) bool {
		return e["key"] == "link/"+link && e["value"] == "down" && e["carrier"] == want
	})
	cause := object{"cause": "no-carrier", "value": want}
	for _, l := range d.status()["facts"].(object)["links"].([]any) {
		if l := l.(object); l["a"] == link && (l["up"] != false || !reflect.DeepEqual(l["why"], []any{cause})) {
			d.Errorf("the status has %v, want it down by %v", l, cause)
		}
	}
	answer := d.does("POST", "/v0/graphql", fmt.Sprintf(`{"query": "{link(a: \"%s\") {up why {cause value}}}"}`, link))
	if got := answer["data"].(object)["link"]; !reflect.DeepEqual(got, object{"up": false, "why": []any{cause}}) {
		d.Errorf("GraphQL has %v", got)
	}
}

// down looks for a link in the status, in GraphQL and in the changes that is down by one cause.
func (d *driven) down(link string, cause object) {
	d.Helper()
	d.after(0, "link/"+link+" down", func(e object) bool { return e["key"] == "link/"+link && e["value"] == "down" })
	for _, l := range d.status()["facts"].(object)["links"].([]any) {
		if l := l.(object); l["a"] == link && (l["up"] != false || !reflect.DeepEqual(l["why"], []any{cause})) {
			d.Errorf("the status has %v, want it down by %v", l, cause)
		}
	}
	answer := d.does("POST", "/v0/graphql", fmt.Sprintf(`{"query": "{link(a: \"%s\") {up why {cause enclosure {name}}}}"}`, link))
	want := object{"up": false, "why": []any{object{"cause": cause["cause"], "enclosure": object{"name": cause["enclosure"]}}}}
	if got := answer["data"].(object)["link"]; !reflect.DeepEqual(got, want) {
		d.Errorf("GraphQL has %v, want %v", got, want)
	}
}

// linked waits until each link is up, as a trunk is down before the other part is heard.
func (d *driven) linked() {
	d.Helper()
	down := func(l any) bool { return l.(object)["up"] != true }
	for s := d.status(); slices.ContainsFunc(s["facts"].(object)["links"].([]any), down); s = d.status() {
		d.after(int(s["seq"].(float64)), "a trunk with a carrier", func(e object) bool { return e["value"] == "up" })
	}
}

func (p *inParts) joined() {
	p.Helper()
	p.parts["p1"].until("leaf-1/swp8", "spine-1")
	p.parts["p1"].until("leaf-1/swp9", "spine-2")
	p.parts["p2"].until("leaf-2/swp8", "spine-1")
	p.parts["p2"].until("leaf-2/swp9", "spine-2")
	for i, port := range []string{"spine-1/swp1", "spine-1/swp2", "spine-2/swp1", "spine-2/swp2"} {
		p.parts[fabric.Spine].until(port, fmt.Sprintf("leaf-%d", i%2+1))
	}
}

// reaches has a broadcast of the first host come to some others, each of which has nothing before it.
func (p *inParts) reaches(text string, others ...string) {
	p.Helper()
	p.send("1", text)
	for _, name := range others {
		if got := p.next(name); got != text {
			p.Errorf("host %s got %q, want %q", name, got, text)
		}
	}
}

func TestServeInParts(t *testing.T) {
	t.Parallel()
	p := newParts(t)
	for _, part := range []string{"p1", fabric.Spine, "p2", "rack"} { // a pod may be there before the spine
		p.part(part).start()
	}
	p.joined()
	for part, want := range map[string]int{"p1": 4, "p2": 5, fabric.Spine: 4, "rack": 3} {
		s := p.parts[part].status()
		if links := s["facts"].(object)["links"].([]any); len(links) != want || s["valid"] != true ||
			len(s["networks"].(object)) != 1 || (s["networks"].(object)["nvl"] != nil) != (part == "rack") || s["part"] != part {
			t.Errorf("%s has the links %v and the networks %v, as the part %v", part, links, s["networks"], s["part"])
		}
	}
	p.reaches("one", "2", "3", "4")

	// The rack's own process has no Ethernet: its port comes to the leaf as from any other computer.
	tray := new(await.Output)
	_, _ = launch(t, tray, &struct{}{}, "ethernet-ports", "--sockets", "tray-1/eth0="+p.cards.dir+"/5", "--to",
		p.parts["p2"].at["mgmt"].Ethernet.Listen)
	tray.Await(t, `joined" port=tray-1/eth0`)
	p.reaches("with the rack", "2", "3", "4", "5")

	p1, spine := p.parts["p1"], p.parts[fabric.Spine]
	p1.act("path", `{"path": "leaf-1/swp8", "out": true}`)
	spine.until("spine-1/swp1", "no link")
	spine.cause("leaf-1/swp8", "no link")
	p.reaches("by the other trunk", "2", "3", "4", "5")
	p1.act("path", `{"path": "leaf-1/swp8", "out": false}`)
	spine.act("feed", `{"feed": "spine-2", "on": false}`)
	p1.until("leaf-1/swp9", "no link")
	p1.until("leaf-1/swp8", "spine-1")
	p.reaches("by the one that is back", "2", "3", "4", "5")
	spine.act("feed", `{"feed": "spine-2", "on": true}`)
	p.joined()

	spine.end(syscall.SIGKILL)
	p1.until("leaf-1/swp8", "silent")
	p1.cause("leaf-1/swp8", "silent")
	p.parts["p2"].until("leaf-2/swp9", "silent")
	p.reaches("without the spine", "2")
	spine.start()
	p.joined()
	p.reaches("with it again", "2", "3", "4", "5")

	// Whichever is killed and begins anew at once is joined again, also while the others think that it is still there.
	for _, part := range []string{"p1", "p2", "rack", fabric.Spine} {
		p.parts[part].end(syscall.SIGKILL)
		p.parts[part].start()
		p.parts["p1"].linked()
		p.parts["p2"].linked()
		p.joined()
	}
	for _, part := range []string{fabric.Spine, "p2", "p1"} {
		p.parts[part].end(syscall.SIGKILL)
	}
	for _, part := range []string{"p2", fabric.Spine, "p1"} {
		p.parts[part].start()
	}
	p.joined()
	p.reaches("all anew", "2", "3", "4")

	// A trunk whose plug is moved is down, and says so, in the process that was told. The other end has no carrier.
	for _, c := range []struct {
		told, far   *driven
		to, farPort string
		at          string
	}{
		{p1, spine, "leaf-1/swp5", "spine-1/swp1", "leaf-1"},
		{spine, p1, "spine-1/swp7", "leaf-1/swp8", "spine-1"},
	} {
		c.told.act("link", fmt.Sprintf(`{"link": "leaf-1/swp8", "to": "%s"}`, c.to))
		c.told.down("leaf-1/swp8", object{"enclosure": c.at, "cause": "other-port"})
		c.far.until(c.farPort, "no link")
		c.told.act("link", `{"link": "leaf-1/swp8", "to": "spine-1/swp1"}`)
		p.joined()
		p1.linked()
		spine.linked()
	}

	// A plug goes to no port of a switch that another process has, but back to its own.
	p1.refused("POST", "/v0/facts/link", `{"link": "host-1/eth0", "to": "spine-1/swp7"}`, 400, "invalid")
	// The far end of a trunk takes the plug of that trunk alone, also while the trunk is pulled and the port is free.
	p1.act("path", `{"path": "leaf-1/swp8", "out": true}`)
	for _, other := range []string{"host-1/eth0", "leaf-1/swp9"} {
		p1.refused("POST", "/v0/facts/link", `{"link": "`+other+`", "to": "spine-1/swp1"}`, 400, "invalid")
	}
	p1.act("link", `{"link": "leaf-1/swp8", "to": "spine-1/swp1"}`)
	p1.act("path", `{"path": "leaf-1/swp8", "out": false}`)
	p1.refused("POST", "/v0/networks/fault", `{"network": "mgmt", "kind": "switch-stop", "of": "spine-1", "on": true}`,
		409, "no-switch")
}

// The same files without a part are the whole site in one process.
func TestTheFilesOfPartsServeWhole(t *testing.T) {
	t.Parallel()
	p := newParts(t)
	d := p.part("p1")
	d.args = d.args[:len(d.args)-2]
	d.start()
	p.reaches("whole", "2", "3", "4")
	s := d.status()
	if got := slices.Sorted(maps.Keys(s["networks"].(object))); !slices.Equal(got, []string{"mgmt", "nvl"}) || s["part"] != nil {
		t.Error(got, s["part"])
	}
}

// Each part is held to all that a server of the API is, while the others run.
func TestSuiteOfParts(t *testing.T) {
	t.Parallel()
	for part, of := range map[string]string{"p1": "leaf-1", fabric.Spine: "spine-1"} {
		t.Run(part, func(t *testing.T) {
			t.Parallel()
			suite(t, func(t *testing.T) *driven {
				p := newParts(t)
				if part != fabric.Spine {
					p.part(fabric.Spine).start()
				}
				d := p.part(part)
				d.joins = func() { // the pods last, as they look for the spine once a second
					for _, pod := range []string{"p1", "p2"} {
						if pod != part {
							p.part(pod).start()
						}
					}
					d.linked()
				}
				return d
			}, fabricapi.FaultAct{Network: "mgmt", Fault: fabric.Fault{Kind: fabric.SwitchStop, Of: of}}, "")
		})
	}
}

func TestServeRefusesParts(t *testing.T) {
	dir := t.TempDir()
	write := func(name, text string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("mgmt.yaml", podsMgmt)
	write("nvl.yaml", strings.NewReplacer("switches: {", "switches: {nvl-leaf-2: {level: 1, plane: 1, ports: 4}, ",
		`"host-{1..3}/gpu0-nvlink0", b: "nvl-leaf-1/p{1..3}"}`, `"host-{1..2}/gpu0-nvlink0", b: "nvl-leaf-1/p{1..2}"}, `+
			`{a: host-3/gpu0-nvlink0, b: nvl-leaf-2/p3}`).Replace(threeHosts("nvl", "NVLink", 1)))
	write("ib.yaml", threeHosts("ib", "NDR", 4))
	write("flat.yaml", strings.Replace(podsMgmt, "b: \"spine-1/swp{1..2}\"", "b: \"leaf-{2..1}/swp8\"", 1))
	const split = "ethernet: {spine: \"h:1\", remoteListen: \":0\"}"
	for _, c := range []struct{ part, pods, networks, says string }{
		{"p3", "pods: {p1: [leaf-1]}\n", "mgmt: {file: mgmt.yaml}", "no such pod"},
		{"p1", "pods: {p1: [leaf-1, leaf-7]}\n", "mgmt: {file: mgmt.yaml}", `pods: p1 has "leaf-7"`},
		{"p1", "pods: {p1: [leaf-1], spine: [leaf-2]}\n", "mgmt: {file: mgmt.yaml}", "no name of a pod"},
		{"p1", "pods: {p1: [leaf-1], p2: [leaf-1]}\n", "mgmt: {file: mgmt.yaml}", "leaf-1 is in the pods p1 and p2"},
		{"p1", "pods: {p1: [leaf-1, host-3]}\n", "mgmt: {file: mgmt.yaml, " + split + "}",
			"cable from host-3/eth0 to leaf-2/swp1"},
		{"p1", "pods: {p1: [leaf-1]}\n", "mgmt: {file: mgmt.yaml}", "needs the address"},
		{"p1", "pods: {p1: [leaf-1]}\n", "mgmt: {file: mgmt.yaml, ethernet: {spine: \"h:1\"}}", "mgmt.ethernet.remoteListen: "},
		{"p1", "pods: {p1: [ib-leaf-1]}\n", "ib: {file: ib.yaml}", "one subnet has one ibsim and one OpenSM"},
		{"p1", "pods: {p1: [nvl-leaf-1], p2: [nvl-leaf-2]}\n", "nvl: {file: nvl.yaml}",
			"its cable from host-3/gpu0-nvlink0 to nvl-leaf-2/p3 is not in p1"},
		{"rack", "pods: {p1: [leaf-1], rack: [tray-1]}\n", "mgmt: {file: mgmt.yaml, " + split + "}", "ends in the part rack"},
	} {
		write("n.yaml", "apiVersion: flightpath/v0\nkind: Networks\n"+c.pods+"networks:\n  "+c.networks+"\n")
		var stdout, stderr strings.Builder
		code := run(standin.Context(t), []string{"serve", "--dir", t.TempDir(), "--networks", filepath.Join(dir, "n.yaml"),
			"--part", c.part}, &stdout, &stderr)
		if code != exitcode.Usage || !strings.Contains(stderr.String(), c.says) || stdout.Len() > 0 {
			t.Errorf("%s of %s: %d, %q; want %q", c.part, c.pods, code, stderr.String(), c.says)
		}
	}
	var stderr strings.Builder
	if code := run(standin.Context(t), []string{"serve", "--dir", t.TempDir(), "--part", "p1", filepath.Join(dir, "mgmt.yaml")},
		&stderr, &stderr); code != exitcode.Usage || !strings.Contains(stderr.String(), "--part is of the pods") {
		t.Errorf("without --networks: %d, %s", code, stderr.String())
	}
}
