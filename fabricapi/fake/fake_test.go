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
	} {
		t.Run(c.name, func(t *testing.T) {
			c.config.Cables = [][2]string{{"host-1/eth0", "leaf-1/swp1"}, {"host-2/eth0", "leaf-1/swp2"}}
			skipped := fabrictest.Run(t, func(t *testing.T) fabrictest.Rig {
				base := clock.NewDriven(time.Unix(2e9, 0))
				c.config.Base = base
				serve := func(t *testing.T) *fabricapi.Client {
					s, err := fake.New(c.config)
					if err != nil {
						t.Fatal(err)
					}
					t.Cleanup(s.Close)
					server := httptest.NewServer(s)
					t.Cleanup(server.Close)
					client, err := fabricapi.Dial(server.URL, nil, nil)
					if err != nil {
						t.Fatal(err)
					}
					t.Cleanup(client.Close)
					return client
				}
				return fabrictest.Rig{Client: serve(t), Clock: base, Restart: serve,
					Fault: fabricapi.FaultAct{Network: fake.Network, Fault: fabric.Fault{Kind: fabric.APIDown}}}
			})
			if !slices.Equal(slices.Sorted(slices.Values(skipped)), slices.Sorted(slices.Values(c.skipped))) {
				t.Errorf("skipped %q, want %q", skipped, c.skipped)
			}
		})
	}
}
