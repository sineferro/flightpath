// SPDX-License-Identifier: Apache-2.0

package fake_test

import (
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/sineferro/libhootl/clock"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/fabricapi"
	"github.com/sineferro/flightpath/fabricapi/fabrictest"
	"github.com/sineferro/flightpath/fabricapi/fake"
)

func TestSuite(t *testing.T) {
	// A run with a device is in no snapshot, and its time goes by no other scale.
	noSnapshot := []string{
		"a snapshot has faults and cables, and its check changes nothing",
		"what is no snapshot is refused and changes nothing",
		"a snapshot under a hold does not wait, and one that is not under it is refused",
		"a restore waits for the end of a hold"}
	device := []string{"leaf-1"}
	for _, c := range []struct {
		name    string
		config  fake.Config
		skipped []string
	}{
		{"free", fake.Config{}, nil},
		{"driven", fake.Config{Driven: true}, nil},
		{"strange and free", fake.Config{Strange: true}, []string{
			"a snapshot has faults and cables, and its check changes nothing",
			"what is no snapshot is refused and changes nothing",
			"a snapshot under a hold does not wait, and one that is not under it is refused",
			"a restore waits for the end of a hold"}},
		{"strange and driven", fake.Config{Driven: true, Strange: true}, []string{
			"a line can have the time stand",
			"a snapshot has faults and cables, and its check changes nothing",
			"what is no snapshot is refused and changes nothing",
			"a snapshot under a hold does not wait, and one that is not under it is refused",
			"a restore waits for the end of a hold"}},
		{"a device, free", fake.Config{Devices: device}, noSnapshot},
		{"a device, driven", fake.Config{Devices: device, Driven: true},
			append([]string{"a line can have the time stand"}, noSnapshot...)},
		{"a device, strange and free", fake.Config{Devices: device, Strange: true}, noSnapshot},
		{"a device, strange and driven", fake.Config{Devices: device, Driven: true, Strange: true},
			append([]string{"a line can have the time stand"}, noSnapshot...)},
	} {
		t.Run(c.name, func(t *testing.T) {
			c.config.Cables = [][2]string{{"host-1/eth0", "leaf-1/swp1"}, {"host-2/eth0", "spine-1/swp2"}}
			if len(c.config.Devices) == 0 {
				c.config.Cables[1][1] = "leaf-1/swp2"
			}
			skipped := fabrictest.Run(t, func(t *testing.T) fabrictest.Rig {
				base := clock.NewDriven(time.Unix(2e9, 0))
				c.config.Base = base
				var server *fake.Server
				serve := func(t *testing.T) *fabricapi.Client {
					s, err := fake.New(c.config)
					if err != nil {
						t.Fatal(err)
					}
					t.Cleanup(s.Close)
					server = s
					front := httptest.NewServer(s)
					t.Cleanup(front.Close)
					client, err := fabricapi.Dial(front.URL, nil, nil)
					if err != nil {
						t.Fatal(err)
					}
					t.Cleanup(client.Close)
					return client
				}
				rig := fabrictest.Rig{Client: serve(t), Clock: base, Restart: serve,
					Fault: fabricapi.FaultAct{Network: fake.Network, Fault: fabric.Fault{Kind: fabric.APIDown}}}
				if len(c.config.Devices) > 0 {
					rig.Device = c.config.Devices[0]
					rig.Guest = func(_ *testing.T, _ int, state string) { server.Guest(rig.Device, state) }
				}
				return rig
			})
			if !slices.Equal(slices.Sorted(slices.Values(skipped)), slices.Sorted(slices.Values(c.skipped))) {
				t.Errorf("skipped %q, want %q", skipped, c.skipped)
			}
		})
	}
}
