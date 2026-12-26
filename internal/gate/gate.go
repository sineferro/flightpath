// SPDX-License-Identifier: Apache-2.0

// Package gate serves an API in an enclosure, as long as nobody makes it fail, at an address that such an API may have.
package gate

import (
	"context"
	"net"
	"sync"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/internal/held"
)

// Gate is one API.
type Gate struct {
	Told func([]fabric.Fault) // when they are others

	mu      sync.Mutex
	powered func() bool // by the source as it is now
	down    bool
	flipped chan struct{}
}

// New is an API that is not served yet.
func New(told func([]fabric.Fault)) *Gate {
	return &Gate{Told: told, powered: func() bool { return false }, flipped: make(chan struct{}, 1)}
}

// Serve runs a service that lives in an enclosure: serve is called with a listener at address when the enclosure gets power, and
// its context ends when the power goes, or with the fault. Nothing listens in between. Began is called once, when the first state
// was acted on.
func (g *Gate) Serve(ctx context.Context, src fabric.Source, enclosure, address string, began func(),
	serve func(context.Context, net.Listener) error) error {
	group, ctx := held.New(ctx)
	defer group.Wait()
	defer group.End()
	g.mu.Lock()
	g.down = false // that was another run's
	g.powered = func() bool { state, _ := src.State(); return state.Enclosures[enclosure].Powered }
	g.mu.Unlock()
	state, changed := src.State()
	board := fabric.NewBoard(g.through(state, enclosure))
	group.Go(func() {
		for {
			select {
			case <-changed:
				state, changed = src.State()
			case <-g.flipped:
			case <-ctx.Done():
				return
			}
			board.Set(g.through(state, enclosure))
		}
	})
	return follow(ctx, board, enclosure, address, began, serve)
}

// through is the power that the API has. The fault ends where there is none.
func (g *Gate) through(state fabric.State, enclosure string) fabric.State {
	g.mu.Lock()
	defer g.mu.Unlock()
	on := state.Enclosures[enclosure].Powered
	if !on {
		g.set(false)
	}
	return fabric.State{Enclosures: map[string]fabric.Enclosure{enclosure: {Powered: on && !g.down}}}
}

// set requires g.mu.
func (g *Gate) set(down bool) {
	if g.down == down {
		return
	}
	g.down = down
	var all []fabric.Fault
	if down {
		all = []fabric.Fault{{Kind: fabric.APIDown}}
	}
	g.Told(all)
}

// Set makes the fault or mends it.
func (g *Gate) Set(down bool) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if down && !g.powered() {
		return fabric.ErrNoAPI
	}
	g.set(down)
	select {
	case g.flipped <- struct{}{}:
	default:
	}
	return nil
}
