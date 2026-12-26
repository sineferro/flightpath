// SPDX-License-Identifier: Apache-2.0

// Package report has what a network is worth, with every figure of the packages below it, whether it is what it was meant to be,
// and how far off that it is. The file of a network is told by Cabled, and other programs tell theirs port by port.
package report

import (
	"slices"

	"github.com/sineferro/flightpath/topology"
	"github.com/sineferro/flightpath/topology/rails"
)

// Report is what networks are worth. In JSON each figure is text, as 2/3, and so exact.
type Report struct {
	APIVersion string    `json:"apiVersion"` // that of the program whose report it is
	Kind       string    `json:"kind"`       // Kind
	Networks   []Network `json:"networks"`
}

// Kind is that of every report.
const Kind = "FabricReport"

// Cable is one by its two ends.
type Cable struct {
	A string `json:"a"`
	B string `json:"b"`
}

func (c Cable) String() string { return c.A + " to " + c.B }

// Network is the report of one. Rates are in Unit.
type Network struct {
	Name       string     `json:"name"`
	Family     string     `json:"family"`
	Technology string     `json:"technology"`
	Unit       string     `json:"unit"`
	Without               // why no figure can be told
	Now        bool       `json:"now"` // whether it is as the facts have it, and not as the file has
	Hosts      int        `json:"hosts"`
	Switches   int        `json:"switches"`
	Cables     int        `json:"cables"`
	Down       []Down     `json:"down"`
	NoCable    []string   `json:"noCable"` // hosts without any, and ports of adapters of the others
	Radix      []Radix    `json:"radix"`
	Full       *Figures   `json:"full,omitempty"`      // with all ports for hosts in use
	NoFull     string     `json:"fullNeeds,omitempty"` // the key of the file that is missing for that
	Attached   Figures    `json:"attached"`
	Ways       Ways       `json:"ways,omitempty"`
	AnyWay     string     `json:"anyWay,omitempty"` // for people: why Ways is ByAny where nobody wants a dragonfly
	Rails      Rails      `json:"rails"`
	CutOff     [][]string `json:"cutOff"` // ports of adapters that the most others do not reach
	Misfits    []Misfit   `json:"misfits"`
	Intended   []Intended `json:"intended"`
	AcceptedBy string     `json:"deviationAcceptedBy,omitempty"` // as people wrote it: what is not as intended is taken on
}

// Down is a cable that does not work.
type Down struct {
	Cable Cable  `json:"cable"`
	Why   string `json:"why"` // in the words of who told it
}

// Radix is switches that have the same ports.
type Radix struct {
	Ports    []topology.Ports `json:"ports"`
	Switches []string         `json:"switches"`
}

// Figures are those for one set of ports of adapters. In several pieces each figure is that of the worst.
type Figures struct {
	Ports          int     `json:"ports"`
	Pieces         int     `json:"pieces"`   // that have hosts, without a cable between them
	Blocking       Figure  `json:"blocking"` // of a dragonfly that in a group
	Global         *Figure `json:"blockingGlobal,omitempty"`
	Throughput     Figure  `json:"throughput"`
	Pair           *Pair   `json:"worstPair,omitempty"` // of a dragonfly
	Hops           Hops    `json:"hops"`
	Bisection      Figure  `json:"bisection"`      // one way, with the switches where they cost least
	BisectionOfAll Figure  `json:"bisectionOfAll"` // both ways, with the switches halved too
}

// Figure is exact where Low and High are the same, and else between them.
type Figure struct {
	topology.Bracket
	Without
	At      []string `json:"at,omitempty"`      // the switches of the narrowest place, none where all are alike
	Against []string `json:"against,omitempty"` // those on the other side, none for all others
}

// Pair is what each port keeps if all of a group send to another and all others are idle, for the two groups with the fewest
// cables for what they send.
type Pair struct {
	From    string           `json:"from"`
	To      string           `json:"to"`
	Found   bool             `json:"found,omitzero"` // by the cables, and then a group has the name of a switch of it
	Minimal topology.Bracket `json:"minimal"`        // over the cables between the two alone
	Any     topology.Bracket `json:"any"`            // by other groups too, with ideal routing
}

// Hops is the pairs of adapter ports by the switches between them.
type Hops struct {
	topology.Hops
	Without
}

// Rails answers whether a network is rail-optimized, with the ports of hosts by the names that these have in the file.
type Rails struct {
	rails.Answer
	Without             // also what a list of cables to move needs
	Count    int        `json:"rails,omitzero"`
	Planes   int        `json:"planes,omitzero"`
	List     *List      `json:"list,omitempty"`
	Faults   []Fault    `json:"faults"`
	AsCabled rails.Word `json:"asCabled,omitempty"`
}

// List is the cables that belong on other leaves, or why there is no such list.
type List struct {
	Moves []Move       `json:"moves"`
	None  rails.NoList `json:"none,omitempty"`
}

type Move struct {
	Port string `json:"port"`
	From string `json:"from"`
	To   string `json:"to"`
}

type Fault struct {
	rails.Fault
	Cables []Cable  `json:"cables"`
	Ports  []string `json:"ports"`
}

// Misfit is cables or switches that are not as the rest of the network is.
type Misfit struct {
	topology.Misfit
	Cables []Cable `json:"cables"`
}

// Intended is one thing that is wanted, whether it is so, and how far off it is.
type Intended struct {
	What    Ideal      `json:"what"`
	Want    string     `json:"want"`
	Is      rails.Word `json:"is"`
	Without            // why it cannot be told, or why there is no blocking factor
	Found   string     `json:"found,omitempty"` // what there is in place of Want, or also where it is as wanted
	// Between is a throughput that is known only between two bounds, in place of Found and Off.
	Between *topology.Bracket `json:"between,omitempty"`
	Pieces  int               `json:"pieces,omitzero"` // in how many the network is, where these are too many for its shape
	// Off is in Unit: cables that do not fit, 0 where all do, or a blocking factor or a throughput as so many times the one that
	// is wanted: up to 1, and from 1 on, where it is as wanted. It is empty where no number says it.
	Off       string   `json:"off,omitempty"`
	Unit      Unit     `json:"unit,omitempty"`
	Cause     []string `json:"cause"`               // the cables or the switches by which it is off, none for every leaf
	Tolerance string   `json:"tolerance,omitempty"` // as the file states it: cables, or a blocking factor or a throughput
	// Uncovered is why the tolerance does not hold for this network, however far off it is, and why it is not as wanted where
	// there is neither Found nor Off.
	Uncovered Uncovered `json:"uncovered,omitempty"`
	Passes    bool      `json:"passes"` // whether it is so, or no further off than the tolerance covers
}

// Unit is what a deviation is counted in.
type Unit string

const (
	Cables Unit = "cables"
	Times  Unit = "times"
)

// Met says whether each network is as it was meant to be, as far as the file says, or within the tolerance that this states, or
// whether somebody has taken on that it is not.
func (r *Report) Met() bool {
	return !slices.ContainsFunc(r.Networks, func(n Network) bool {
		return n.AcceptedBy == "" && slices.ContainsFunc(n.Intended, func(i Intended) bool { return !i.Passes })
	})
}
