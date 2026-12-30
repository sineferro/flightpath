// SPDX-License-Identifier: Apache-2.0

package infiniband

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"testing"

	"github.com/sineferro/libhootl/testing/await"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/internal/standin"
	"github.com/sineferro/flightpath/topology/routes"
)

func ringOf(switches int) (cables []string) {
	for i := range switches {
		cables = append(cables, fmt.Sprintf("host-%d/hca0 sw-%d/p1", i, i), fmt.Sprintf("sw-%d/p2 sw-%d/p3", i, (i+1)%switches))
	}
	return cables
}

// treeOf has leaves with six hosts each and six spines.
func treeOf(leaves int) (cables []string) {
	for l := range leaves {
		for i := range 6 {
			cables = append(cables, fmt.Sprintf("host-%d/hca0 leaf-%d/p%d", 6*l+i, l, i+1),
				fmt.Sprintf("leaf-%d/p%d spine-%d/p%d", l, i+7, i, l+1))
		}
	}
	return cables
}

// drawn is what the directory of routes has, with service levels or without, the engine that was asked for and the one that ran.
func drawn(dir string, levels bool) (n *routes.Network, parts routes.Parts, asked, ran string, err error) {
	if dir, err = filepath.EvalSymlinks(dir); err != nil { // so that all are of one sweep
		return
	}
	read := func(name string, by func(io.Reader) error) {
		if err != nil {
			return
		}
		var b []byte
		if b, err = os.ReadFile(filepath.Join(dir, name)); err == nil {
			err = by(bytes.NewReader(b))
		}
	}
	read("ibnetdiscover.txt", func(r io.Reader) (err error) { parts, err = routes.ReadTopology(r); return err })
	read("opensm-lfts.dump", func(r io.Reader) error { return routes.ReadTables(r, &parts) })
	if levels {
		read("opensm-sl2vl.dump", func(r io.Reader) error { return routes.ReadLanes(r, &parts) })
		read("saquery.txt", func(r io.Reader) error { return routes.ReadPaths(r, &parts) })
	}
	read("opensm.txt", func(r io.Reader) error {
		b, err := io.ReadAll(r)
		for _, m := range regexp.MustCompile(`(?m)^routing_engine (\S+)$`).FindAllSubmatch(b, -1) {
			asked = string(m[1])
		}
		for _, m := range regexp.MustCompile(`: (\S+) tables configured on all switches`).FindAllSubmatch(b, -1) {
			ran = string(m[1])
		}
		return err
	})
	if err == nil {
		n, err = routes.New(parts)
	}
	return n, parts, asked, ran, err
}

// The files of the routes are what the real OpenSM does, with each engine, and after a cable is out.
func TestRealRoutes(t *testing.T) {
	c := Config{Ibsim: os.Getenv("FLIGHTPATH_IBSIM"), Umad2sim: os.Getenv("FLIGHTPATH_UMAD2SIM"),
		OpenSM: os.Getenv("FLIGHTPATH_OPENSM"), SAQuery: os.Getenv("FLIGHTPATH_SAQUERY"), Speed: "HDR", Routes: true,
		Manager: fabric.End{Enclosure: "host-0", Port: "hca0"}, Adapter: adapterPorts, SwitchPort: switchPorts}
	if c.Ibsim == "" || c.Umad2sim == "" || c.OpenSM == "" || c.SAQuery == "" {
		t.Skip("FLIGHTPATH_IBSIM, _UMAD2SIM, _OPENSM and _SAQUERY name no programs to run")
	}
	type want struct {
		cables int
		ran    string // the engine
		kept   string // of all-to-all, "" for whatever it is
		cycle  int    // the lanes in one that can deadlock
	}
	tree, cut := treeOf(12), "leaf-0/p7 spine-0/p1"
	for _, r := range []struct {
		engine string
		qos    bool
		cables []string
		want   want
		cut    *want // with the first cable of leaf-0 to a spine out
	}{
		{"minhop", false, ringOf(6), want{12, "minhop", "", 6}, nil},
		{"updn", false, ringOf(6), want{12, "minhop", "", 6}, nil}, // which finds no root in a ring
		{"dfsssp", true, ringOf(6), want{12, "dfsssp", "", 6}, nil},
		{"minhop", false, tree, want{144, "minhop", "1", 0}, &want{143, "minhop", "71/132", 0}},
		{"updn", false, tree, want{144, "updn", "1", 0}, &want{143, "updn", "71/132", 0}},
		{"dfsssp", true, tree, want{144, "dfsssp", "1", 0}, &want{143, "dfsssp", "71/126", 0}},
	} {
		t.Run(fmt.Sprintf("%s-%d", r.engine, len(r.cables)), func(t *testing.T) {
			c := c
			c.Dir, c.RoutingEngine, c.QoS = filepath.Join(t.TempDir(), "fabric"), r.engine, r.qos
			src := &site{changed: make(chan struct{}), read: make(chan struct{})}
			src.set(r.cables)
			f, err := New(c, src.state.Links)
			if err != nil {
				t.Fatal(err)
			}
			partitions := partitionsOf(t, f)
			ctx, cancel := context.WithTimeout(t.Context(), standin.Limit)
			over := make(chan error, 1)
			go func() {
				over <- f.Serve(ctx, src, partitions, slog.New(slog.NewTextHandler(t.Output(), nil)), func() {})
			}()
			defer func() {
				cancel()
				if err := await.Within(t, over, "its end"); err != nil {
					t.Error(err)
				}
			}()
			report := func(want want) {
				t.Helper()
				var n *routes.Network
				until(t, fmt.Sprintf("%+v", want), func() bool {
					all, parts, asked, ran, err := drawn(filepath.Join(c.Dir, "routes"), r.qos)
					if errors.Is(err, fs.ErrNotExist) || len(parts.Cables) != want.cables {
						return false
					} else if err != nil || asked != r.engine || ran != want.ran {
						t.Fatalf("asked for %s, and %s ran, %v; want %s", asked, ran, err, want.ran)
					}
					n = all
					return true
				})
				for f := range n.Faults() {
					t.Errorf("%+v", f)
				}
				cycle, err := n.Deadlock()
				if err != nil {
					t.Fatal(err)
				}
				// dfsssp draws a level for each that asks for a path, so with the replies there may be a cycle or none.
				if drawn := want.ran == "dfsssp" && (cycle == nil || cycle.Replies); !drawn &&
					(cycle == nil) != (want.cycle == 0) || cycle != nil && len(cycle.Lanes) != want.cycle {
					t.Errorf("a cycle is %+v, want %d lanes", cycle, want.cycle)
				}
				order := make([]int, len(r.cables)/2) // as half of the cables are hosts'
				for i := range order {
					order[i] = i
				}
				all, err := n.Load(routes.Sum(routes.Rounds(routes.Shift(len(order)), order)))
				if err != nil {
					t.Fatal(err)
				}
				if kept := all.Kept().RatString(); want.kept != "" && kept != want.kept {
					t.Errorf("all-to-all keeps %s, want %s", kept, want.kept)
				}
			}
			report(r.want)
			if r.cut == nil {
				return
			}
			less := slices.Clone(r.cables)
			less[slices.Index(less, cut)] += " down"
			src.set(less)
			report(*r.cut)
			src.set(r.cables)
			report(r.want)
		})
	}
}
