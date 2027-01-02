// SPDX-License-Identifier: Apache-2.0

package graph

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/sineferro/libhootl/api/gqlguard"
	"github.com/sineferro/libhootl/clock/duration"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/fabricapi"
)

// dark is two hosts at a leaf without power, one of them with a port at a second leaf too, whose cable is moved, and a third
// host whose cable is pulled.
func dark() *Graph {
	links := []fabricapi.Link{
		{A: "h1/eth0", B: "leaf1/p1", Why: []fabricapi.Cause{{Enclosure: "leaf1", Cause: "no-power"}}},
		{A: "h2/eth0", B: "leaf1/p2", Why: []fabricapi.Cause{{Enclosure: "leaf1", Cause: "no-power"}}},
		{A: "h2/hca0", B: "leaf2/p1", To: "leaf2/p2", Up: true, Loss: 0.5, Delay: duration.Of(2e6)},
		{A: "h3/hca0", B: "leaf2/p3", Why: []fabricapi.Cause{{Cause: "path-out"}}},
	}
	now := time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC)
	state := fabricapi.State{Seq: 7, Now: now, Facts: fabricapi.Facts{Links: links, Paths: map[string]fabricapi.Path{
		"h1/eth0": {}, "h2/eth0": {}, "h2/hca0": {}, "h3/hca0": {Out: true}}},
		Enclosures: map[string]fabricapi.Enclosure{"h1": {Powered: true}, "h2": {Powered: true, Life: 2}, "h3": {Powered: true},
			"leaf1": {}, "leaf2": {Powered: true, Device: &fabricapi.Device{State: "ready", Accelerator: "kvm", Console: "/c",
				Management: map[string]fabric.Forward{"ssh": {Address: "127.0.0.1:2", Protocol: "tcp"},
					"snmp": {Address: "127.0.0.1:3", Protocol: "udp"}}}}},
		Networks: map[string]fabricapi.Network{
			"ib": {Kind: "infiniband", Phase: "up", At: fabricapi.At{InfiniBand: &fabricapi.AtInfiniBand{
				UFM: "127.0.0.1:1", GUIDs: map[string]string{"h2/hca0": "0x2"}}}},
			"lan": {Kind: "ethernet", Phase: "failed", Reason: "ended", Failures: 1, Trouble: "a tap",
				Faults: []fabric.Fault{{Kind: "switch-stop", Of: "leaf1"}}},
		}}
	d := Design{Switches: []string{"leaf1", "leaf2"},
		Network: map[string]string{"h1/eth0": "lan", "h2/eth0": "lan", "h2/hca0": "ib", "h3/hca0": "ib"}}
	d.Ports = []fabric.End{{Enclosure: "h1", Port: "eth0"}, {Enclosure: "h2", Port: "eth0"}, {Enclosure: "h2", Port: "hca0"},
		{Enclosure: "h3", Port: "hca0"}, {Enclosure: "leaf1", Port: "p1"}, {Enclosure: "leaf1", Port: "p2"},
		{Enclosure: "leaf2", Port: "p1"}, {Enclosure: "leaf2", Port: "p2"}, {Enclosure: "leaf2", Port: "p3"}}
	return New(d, func() fabricapi.State { return state })
}

func TestQuestions(t *testing.T) {
	g := dark()
	for _, c := range []struct{ what, question, want string }{
		{"what runs in QEMU", `{a: enclosure(name: "leaf2") {
			device {state accelerator console management {name address protocol}}}
				b: enclosure(name: "leaf1") {device {state}}}`,
			`{"a":{"device":{"state":"ready","accelerator":"kvm","console":"/c","management":[
				{"name":"snmp","address":"127.0.0.1:3","protocol":"udp"},
				{"name":"ssh","address":"127.0.0.1:2","protocol":"tcp"}]}},"b":{"device":null}}`},
		{"what hangs on a switch", `{enclosure(name: "leaf1") {switch powered cutOff ports {name peer {enclosure {name}}}}}`,
			`{"enclosure":{"switch":true,"powered":false,"cutOff":true,"ports":[
				{"name":"leaf1/p1","peer":{"enclosure":{"name":"h1"}}},
				{"name":"leaf1/p2","peer":{"enclosure":{"name":"h2"}}}]}}`},
		{"who is cut off", `{hosts(cutOff: true) {name} reached: hosts(cutOff: false) {name life} switches {name}}`,
			`{"hosts":[{"name":"h1"},{"name":"h3"}],"reached":[{"name":"h2","life":2}],
				"switches":[{"name":"leaf1"},{"name":"leaf2"}]}`},
		{"a link, and back", `{link(a: "h2/hca0") {a {name guid network {name}} b {name plugged {a {name}} cable {a {name}}
				peer {name}} at {name peer {name}} up out loss delay why {cause} network {ufm links {a {name}}}}}`,
			`{"link":{"a":{"name":"h2/hca0","guid":"0x2","network":{"name":"ib"}},
				"b":{"name":"leaf2/p1","plugged":null,"cable":{"a":{"name":"h2/hca0"}},"peer":null},
				"at":{"name":"leaf2/p2","peer":{"name":"h2/hca0"}},"up":true,"out":false,"loss":0.5,"delay":"2ms","why":[],
				"network":{"ufm":"127.0.0.1:1","links":[{"a":{"name":"h2/hca0"}},{"a":{"name":"h3/hca0"}}]}}}`},
		{"why a link is down", `{links(up: false) {a {name} out why {cause enclosure {name links {up}}}}}`,
			`{"links":[{"a":{"name":"h1/eth0"},"out":false,"why":[{"cause":"no-power","enclosure":{"name":"leaf1",
				"links":[{"up":false},{"up":false}]}}]},{"a":{"name":"h2/eth0"},"out":false,"why":[{"cause":"no-power",
				"enclosure":{"name":"leaf1","links":[{"up":false},{"up":false}]}}]},
				{"a":{"name":"h3/hca0"},"out":true,"why":[{"cause":"path-out","enclosure":null}]}]}`},
		{"a network and its parts", `{network(name: "lan") {kind phase reason failures trouble nmxc links(up: false) {a {name}}
				enclosures {name networks {name}} faults {kind of network {name} enclosure {name faults {kind}}}}}`,
			`{"network":{"kind":"ethernet","phase":"failed","reason":"ended","failures":1,"trouble":"a tap","nmxc":null,
				"links":[{"a":{"name":"h1/eth0"}},{"a":{"name":"h2/eth0"}}],
				"enclosures":[{"name":"h1","networks":[{"name":"lan"}]},{"name":"h2","networks":[{"name":"ib"},{"name":"lan"}]},
				{"name":"leaf1","networks":[{"name":"lan"}]}],
				"faults":[{"kind":"switch-stop","of":"leaf1","network":{"name":"lan"},
				"enclosure":{"name":"leaf1","faults":[{"kind":"switch-stop"}]}}]}}`},
		{"all there is", `{networks {name} enclosures {name} faults {kind} port(name: "leaf2/p3") {enclosure {name}}
				no: network(name: "x") {name} none: port(name: "leaf2/p9") {name}}`,
			`{"networks":[{"name":"ib"},{"name":"lan"}],"enclosures":[{"name":"h1"},{"name":"h2"},{"name":"h3"},
				{"name":"leaf1"},{"name":"leaf2"}],"faults":[{"kind":"switch-stop"}],"port":{"enclosure":{"name":"leaf2"}},
				"no":null,"none":null}`},
	} {
		data, seq, now, err := g.Ask(t.Context(), c.question, "", nil)
		var got, want any
		if err != nil || seq != 7 || !now.Equal(dark().state().Now) || now.IsZero() {
			t.Errorf("%s: %d, %v", c.what, seq, err)
		} else if err := errors.Join(json.Unmarshal(data, &got), json.Unmarshal([]byte(c.want), &want)); err != nil {
			t.Fatal(c.what, err)
		} else if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %s", c.what, data)
		}
	}
}

// A question pays for what it has the resolvers make and look at.
func TestAQuestionThatAsksForTooMuch(t *testing.T) {
	q := "{links " + strings.Repeat("{a {enclosure {links ", 3) + "{up}" + strings.Repeat("}}}", 3) + "}"
	big := dark()
	state := big.state()
	for range 200 {
		state.Facts.Links = append(state.Facts.Links, state.Facts.Links[0])
	}
	big.state = func() fabricapi.State { return state }
	if _, _, _, err := big.Ask(t.Context(), q, "", nil); !errors.Is(err, gqlguard.ErrMuch) {
		t.Error(err)
	}
}
