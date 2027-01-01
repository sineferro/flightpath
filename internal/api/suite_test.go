// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"log/slog"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/sineferro/libhootl/api/endpoint"
	"github.com/sineferro/libhootl/clock"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/fabricapi"
	"github.com/sineferro/flightpath/fabricapi/fabrictest"
	"github.com/sineferro/flightpath/internal/site"
	"github.com/sineferro/flightpath/internal/standin"
	"github.com/sineferro/flightpath/network"
)

// marked is a network that has the faults which it is given, and nothing else.
type marked struct {
	network.Report
	mu  sync.Mutex
	all []fabric.Fault
}

func (m *marked) Run(ctx context.Context) error { m.Up(); <-ctx.Done(); return nil }

func (m *marked) set(f fabric.Fault, on bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.all = slices.DeleteFunc(slices.Clone(m.all), func(is fabric.Fault) bool { return is == f })
	if on {
		m.all = append(m.all, f)
	}
	m.Faults("", m.all)
	return nil
}

func (m *marked) Fail(_ context.Context, f fabric.Fault) error { return m.set(f, true) }
func (m *marked) Mend(_ context.Context, f fabric.Fault) error { return m.set(f, false) }

// The server by a clock that stands, which shows what takes long. The program by the real one is held to the rest.
func TestSuite(t *testing.T) {
	for _, mode := range []string{"free", "driven"} {
		t.Run(mode, func(t *testing.T) {
			skipped := fabrictest.Run(t, func(t *testing.T) fabrictest.Rig {
				base := clock.NewDriven(time.Unix(2e9, 0))
				return fabrictest.Rig{Client: marks(t, base, mode == "driven"), Clock: base,
					Fault: fabricapi.FaultAct{Network: "lan", Fault: fabric.Fault{Kind: fabric.APIDown}}}
			})
			want := []string{"a server that begins anew is another run, and its facts begin at 1"}
			if !slices.Equal(skipped, want) {
				t.Errorf("skipped %q, want %q", skipped, want)
			}
		})
	}
}

// marks serves a site of two cables.
func marks(t *testing.T, base *clock.Driven, isDriven bool) *fabricapi.Client {
	t.Helper()
	end := func(enclosure, port string) fabric.End { return fabric.End{Enclosure: enclosure, Port: port} }
	cables, err := fabric.NewCables([]fabric.Link{{A: end("host-1", "eth0"), B: end("leaf-1", "swp1"), Up: true},
		{A: end("host-2", "eth0"), B: end("leaf-1", "swp2"), Up: true}})
	if err != nil {
		t.Fatal(err)
	}
	m := new(marked)
	lan, report := network.New(network.Site{Source: cables}, m, nil)
	m.Report = report
	ctx, cancel := context.WithCancel(standin.Context(t))
	if err := lan.StartAndWait(ctx); err != nil {
		t.Fatal(err)
	}
	c := site.Config{Cables: cables, Clock: base, Base: base,
		HasPort:  func(_, e fabric.End) bool { return e.Enclosure == "leaf-1" },
		Networks: []site.Member{{Name: "lan", Kind: site.Ethernet, At: func() site.At { return site.At{} }, Network: lan}}}
	if isDriven {
		c.Parent = site.NewParent(base, 10*time.Second)
		c.Clock = c.Parent.Time
	}
	s := site.New(ctx, c)
	server, err := endpoint.Open(endpoint.Config{Address: "127.0.0.1:0", Token: right})
	if err != nil {
		t.Fatal(err)
	}
	over := make(chan error, 1)
	go func() {
		over <- Serve(ctx, server, Config{Name: "lan", Site: s, Log: slog.New(slog.DiscardHandler)})
	}()
	client, err := fabricapi.Dial(server.Ready().API, func() string { return right }, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		client.Close()
		cancel()
		if err := <-over; err != nil {
			t.Error(err)
		}
		if err := s.Wait(); err != nil {
			t.Error(err)
		}
		if err := lan.Close(context.Background()); err != nil {
			t.Error(err)
		}
	})
	return client
}
