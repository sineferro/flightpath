// SPDX-License-Identifier: Apache-2.0

package command

import (
	"fmt"
	"path/filepath"
	"slices"
	"syscall"
	"testing"

	"github.com/sineferro/libhootl/qemu/qemutest"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/fabricapi"
	"github.com/sineferro/flightpath/fabricapi/fabrictest"
)

// suite holds the program, as it serves by HTTP, to what package fabrictest asks of any server. What needs a clock that
// stands is skipped.
func suite(t *testing.T, program func(t *testing.T) *driven, fault fabricapi.FaultAct, elsewhere string) {
	suiteOn(t, func(t *testing.T, rig *fabrictest.Rig) *driven {
		rig.Fault, rig.Elsewhere = fault, elsewhere
		return program(t)
	})
}

// suiteOn is suite for a program that adds to the rig what is of it, and that has more skipped.
func suiteOn(t *testing.T, program func(*testing.T, *fabrictest.Rig) *driven, without ...string) {
	for _, mode := range []string{"free", "driven"} {
		t.Run(mode, func(t *testing.T) {
			skipped := fabrictest.Run(t, func(t *testing.T) fabrictest.Rig {
				var rig fabrictest.Rig
				d := program(t, &rig)
				if mode == "driven" {
					d.args = append(d.args, "--driven")
				}
				t.Cleanup(d.start())
				if d.joins != nil {
					d.joins()
				}
				dial := func(t *testing.T) *fabricapi.Client {
					client, err := fabricapi.Dial(d.ready.API, func() string { return d.token }, nil)
					if err != nil {
						t.Fatal(err)
					}
					t.Cleanup(client.Close)
					return client
				}
				restart := func(t *testing.T) *fabricapi.Client {
					d.end(syscall.SIGTERM)
					t.Cleanup(d.start())
					return dial(t)
				}
				rig.Client, rig.Restart = dial(t), restart
				return rig
			})
			want := append([]string{"a hold ends by itself"}, without...)
			if mode == "driven" {
				want = append(want, "a parent that is silent is missed until it is heard")
			}
			if mode == "driven" && len(without) > 0 {
				want = append(want, "a line can have the time stand")
			}
			// A program goes by the real time. The same server is held to them in package api.
			if !slices.Equal(slices.Sorted(slices.Values(skipped)), slices.Sorted(slices.Values(want))) {
				t.Errorf("skipped %q, want %q", skipped, want)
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

// With a switch that QEMU runs, which here is a stand-in that says what the suite has its guest say.
func TestSuiteWithADevice(t *testing.T) {
	suiteOn(t, func(t *testing.T, rig *fabrictest.Rig) *driven {
		dir, program := devices(t, "")
		var guest *qemutest.Proc
		booted := -1
		rig.Device = "mgmt-leaf-1"
		rig.Guest = func(t *testing.T, life int, state string) {
			if life != booted { // each life has its own QEMU
				guest, booted = program.Next(), life
			}
			switch state {
			case "ready":
				guest.Write("login:")
			case "booting":
				guest.GuestReset()
			case "halted":
				guest.GuestShutdown()
			case "failed":
				guest.Die()
			}
		}
		rig.Fault = fabricapi.FaultAct{Network: "storage", Fault: fabric.Fault{Kind: fabric.SwitchStop, Of: "stor-leaf-1"}}
		return several(t, "  mgmt: {file: "+filepath.Join(dir, "mgmt.yaml")+", ethernet: {qemu: "+program.Path+
			", devices: {"+rig.Device+": "+filepath.Join(dir, "d.yaml")+"}}}\n  storage: {file: storage.yaml}\n",
			map[string]string{"storage.yaml": secondPort("stor", "Ethernet 25", 1)})
	}, "a snapshot has faults and cables, and its check changes nothing", "what is no snapshot is refused and changes nothing",
		"a snapshot under a hold does not wait, and one that is not under it is refused", "a restore waits for the end of a hold")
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
