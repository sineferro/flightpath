// SPDX-License-Identifier: Apache-2.0

package fake_test

import (
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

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
			"what is no snapshot is refused and changes nothing"}},
		{"strange and driven", fake.Config{Driven: true, Strange: true}, []string{
			"a line can have the time stand",
			"a snapshot has faults and cables, and its check changes nothing",
			"what is no snapshot is refused and changes nothing"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			c.config.Cables = [][2]string{{"host-1/eth0", "leaf-1/swp1"}, {"host-2/eth0", "leaf-1/swp2"}}
			skipped := fabrictest.Run(t, func(t *testing.T) fabrictest.Rig {
				s, err := fake.New(c.config)
				if err != nil {
					t.Fatal(err)
				}
				server := httptest.NewServer(s)
				t.Cleanup(server.Close)
				client, err := fabricapi.Dial(strings.TrimPrefix(server.URL, "http://"), "", nil)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(client.Close)
				return fabrictest.Rig{Client: client,
					Fault: fabricapi.FaultAct{Network: fake.Network, Fault: fabric.Fault{Kind: fabric.APIDown}}}
			})
			if !slices.Equal(skipped, c.skipped) {
				t.Errorf("skipped %q, want %q", skipped, c.skipped)
			}
		})
	}
}
