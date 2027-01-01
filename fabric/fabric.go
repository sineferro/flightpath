// SPDX-License-Identifier: Apache-2.0

// Package fabric is what a fabric service needs of the world around it: cables, and the power of the enclosures at their ends.
// It knows no product and no protocol.
package fabric

import (
	"sync"
	"time"
)

// Source shows a fabric. It holds the only state there is of the links: nobody else keeps one.
type Source interface {
	// State is the fabric as last read, not to be changed, and a channel that is closed once there is another.
	State() (State, <-chan struct{})
}

// Board is a Source for who has the cables and the power in the same program.
type Board struct {
	mu      sync.Mutex
	state   State
	changed chan struct{}
}

// NewBoard shows a state.
func NewBoard(s State) *Board { return &Board{state: s, changed: make(chan struct{})} }

// State is a Source's.
func (b *Board) State() (State, <-chan struct{}) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.state, b.changed
}

// Set shows another state from now on. Nobody changes it after that.
func (b *Board) Set(s State) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.state = s
	close(b.changed)
	b.changed = make(chan struct{})
}

// Clock is the time of the site, for what waits by it. It may be faster or slower than the real one, or stand.
type Clock interface {
	Now() time.Time
	After(d time.Duration) <-chan time.Time
}

// Real is the clock of this computer.
type Real struct{}

// Now is time.Now.
func (Real) Now() time.Time { return time.Now() }

// After is time.After.
func (Real) After(d time.Duration) <-chan time.Time { return time.After(d) }

// State is a fabric at one instant.
type State struct {
	Links      []Link
	Enclosures map[string]Enclosure // every one that a link ends at
	// Strays are cables that are none of Links and whose plug is in a port of this fabric: of another network, and moved here.
	// Nothing goes over one.
	Strays []Link
}

// Link is a cable, known by the ends that it is meant for. It is up while it is in and both its ends have power.
type Link struct {
	A, B  End
	Up    bool
	To    End           // where the plug of B is in now, if that is another port
	Loss  float64       // the part of what goes over it that is lost, each way
	Delay time.Duration // each way
}

// Moved says whether a plug is in another port than the one that it is meant for.
func (l Link) Moved() bool { return l.To != End{} }

// End is where a cable is plugged in.
type End struct{ Enclosure, Port string }

// Enclosure is a device with cables. What was read from one holds as long as its Run.
type Enclosure struct {
	Powered bool
	Run     Run
}

// Run is one life of the node that simulates an enclosure, with the hardware that is in it.
type Run struct {
	Incarnation, Life int
	// Hardware counts how often that may have become other hardware, as a GPU that was swapped, whose numbers are others then.
	Hardware int
}
