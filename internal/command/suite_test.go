// SPDX-License-Identifier: Apache-2.0

package command

import (
	"fmt"
	"testing"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/fabricapi"
	"github.com/sineferro/flightpath/fabricapi/fabrictest"
)

// suite holds the program, as it serves by HTTP, to what package fabrictest asks of any server. Nothing may be skipped.
func suite(t *testing.T, program func(t *testing.T) *driven, fault fabricapi.FaultAct, elsewhere string) {
	for _, mode := range []string{"free", "driven"} {
		t.Run(mode, func(t *testing.T) {
			skipped := fabrictest.Run(t, func(t *testing.T) fabrictest.Rig {
				d := program(t)
				if mode == "driven" {
					d.args = append(d.args, "--driven")
				}
				t.Cleanup(d.start())
				client, err := fabricapi.Dial(d.ready.API, func() string { return d.token }, nil)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(client.Close)
				return fabrictest.Rig{Client: client, Fault: fault, Elsewhere: elsewhere}
			})
			if len(skipped) > 0 {
				t.Error("skipped:", skipped)
			}
		})
	}
}

func TestSuiteOfEthernet(t *testing.T) {
	t.Parallel()
	suite(t, func(t *testing.T) *driven { return one(t, "ethernet", "mgmt", threeHosts("mgmt", "Ethernet 25", 1)) },
		fabricapi.FaultAct{Network: "mgmt", Fault: fabric.Fault{Kind: fabric.SwitchStop, Of: "mgmt-leaf-1"}}, "")
}

func TestSuiteOfNVLink(t *testing.T) {
	t.Parallel()
	suite(t, func(t *testing.T) *driven { return one(t, "nvlink", "nvl", threeHosts("nvl", "NVLink", 2)) },
		fabricapi.FaultAct{Network: "nvl", Fault: fabric.Fault{Kind: fabric.APIDown}}, "")
}

// Two networks of a kind in one serve are held to the same, and a fault of one to stay its own.
func TestSuiteOfTwoEthernets(t *testing.T) {
	t.Parallel()
	suite(t, func(t *testing.T) *driven {
		return several(t, "  mgmt: {file: mgmt.yaml}\n  storage: {file: storage.yaml}\n",
			map[string]string{"mgmt.yaml": threeHosts("mgmt", "Ethernet 25", 1),
				"storage.yaml": secondPort("stor", "Ethernet 25", 1)})
	}, fabricapi.FaultAct{Network: "mgmt", Fault: fabric.Fault{Kind: fabric.SwitchStop, Of: "mgmt-leaf-1"}}, "stor-leaf-1/swp4")
}

// What the files say of switches and networks is in the answers, as the program serves them.
func TestQuestionsOfAServe(t *testing.T) {
	t.Parallel()
	d := drive(t, true)
	defer d.start()()
	d.act("feed", `{"feed": "mgmt-leaf-1", "on": false}`)
	got := d.does("POST", "/v0/graphql", `{"query": "{hosts(cutOff: true) {name} network(name: \"mgmt\") {links {a {name}}}}"}`)
	want := `map[hosts:[map[name:host-1] map[name:host-2] map[name:host-3]] network:map[links:[map[a:map[name:host-1/eth0]] ` +
		`map[a:map[name:host-2/eth0]] map[a:map[name:host-3/eth0]]]]]`
	if is := fmt.Sprint(got["data"]); is != want {
		t.Error(is)
	}
}
