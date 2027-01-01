// SPDX-License-Identifier: Apache-2.0

package command

import (
	"strings"
	"testing"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/fabricapi"
	"github.com/sineferro/flightpath/fabricapi/fabrictest"
)

// suite holds the program, as it serves by HTTP, to what package fabrictest asks of any server. Nothing may be skipped.
func suite(t *testing.T, program func(t *testing.T) *driven, fault fabricapi.FaultAct) {
	for _, mode := range []string{"free", "driven"} {
		t.Run(mode, func(t *testing.T) {
			skipped := fabrictest.Run(t, func(t *testing.T) fabrictest.Rig {
				d := program(t)
				if mode == "driven" {
					d.args = append(d.args, "--driven")
				}
				t.Cleanup(d.start())
				client, err := fabricapi.Dial(strings.TrimPrefix(d.ready.API, "http://"), d.token, nil)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(client.Close)
				return fabrictest.Rig{Client: client, Fault: fault}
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
		fabricapi.FaultAct{Network: "mgmt", Fault: fabric.Fault{Kind: fabric.SwitchStop, Of: "mgmt-leaf-1"}})
}

func TestSuiteOfNVLink(t *testing.T) {
	t.Parallel()
	suite(t, func(t *testing.T) *driven { return one(t, "nvlink", "nvl", threeHosts("nvl", "NVLink", 2)) },
		fabricapi.FaultAct{Network: "nvl", Fault: fabric.Fault{Kind: fabric.APIDown}})
}
