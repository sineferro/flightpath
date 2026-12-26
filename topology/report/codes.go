// SPDX-License-Identifier: Apache-2.0

package report

import (
	"errors"
	"strings"

	"github.com/sineferro/flightpath/topology"
	"github.com/sineferro/flightpath/topology/dragonfly"
	"github.com/sineferro/flightpath/topology/rails"
)

// JSON has fixed words for programs, and the text report has these sentences in their place. The guide on the report lists both.

// Beside what the packages below say does not fit.
const (
	outside        topology.Why = "out-of-network"
	noSwitch       topology.Why = "no-switch"
	hostAtSwitches topology.Why = "host-at-switch-port"
	toItself       topology.Why = "to-itself"
	switchAtHosts  topology.Why = "switch-at-host-port"
	oneLevel       topology.Why = "same-level"
)

var whyText = map[topology.Why]string{
	topology.AboveLeaves:   "a terminal on a switch that is no leaf",
	topology.SkipsLevel:    "cables between levels that are no neighbours",
	topology.OtherRate:     "cables of another rate than most of their level",
	topology.OtherCables:   "more or fewer cables between the two than its neighbours have",
	topology.OtherParents:  "more or fewer switches above than most of its level",
	topology.OtherTrunk:    "more or fewer cables between the two than most of their level",
	topology.NoChild:       "no cable down",
	topology.Mixed:         "the switches below it are not joined to the same switches",
	topology.Crossed:       "not joined to exactly one switch in each part below",
	dragonfly.OtherRouters: "a group with more or fewer routers or leaves than most",
	dragonfly.OtherSpines:  "a group with more or fewer spines than most",
	dragonfly.OtherTrunk:   "more or fewer cables between two switches of a group than most have",
	dragonfly.NoPlace:      "cables where the shape has none",
	dragonfly.OtherRate:    "cables of another rate than most of their kind",
	dragonfly.OtherGlobal:  "more or fewer cables to other groups than most",
	dragonfly.NotJoined:    "no cable between two groups",
	dragonfly.Uneven:       "more or fewer cables between two groups than an even spread has",
	outside:                "a cable out of the network",
	noSwitch:               "a cable without a switch at either end",
	hostAtSwitches:         "a host at a port that is for switches",
	toItself:               "a cable from a switch to itself",
	switchAtHosts:          "a switch at a port that is for hosts",
	oneLevel:               "a cable between switches of one level",
}

// The halves of the second bisection are among those of the first, and both directions of each carry as much.
const byOneWay topology.By = "twice-one-way"

var byText = map[topology.By]string{
	topology.ByRate:       "no terminal sends more than its rate",
	topology.ByCut:        "the maximum flow across the cut named",
	topology.ByTrees:      "traffic split over trees that each reach every terminal",
	topology.ByShortest:   "the largest channel load with traffic spread over shortest ways",
	topology.ByThroughput: "the worst-case throughput times what half of the terminals inject",
	topology.ByBoth:       "twice the worst-case throughput times what half of the terminals inject",
	topology.ByCounting:   "the least over all cuts, by the count of leaves and terminals",
	topology.ByCutOff:     "terminals are cut off from each other",
	topology.ByHalf:       "the capacity of a cut in halves that was found",
	topology.TooLarge:     "nothing: the fabric is too large to spread traffic pair by pair",
	dragonfly.ByRandom: "each packet by a random router or leaf first, over at most one global cable each time, " +
		"or two where none is up between the two groups",
	dragonfly.ByGlobal: "each way that is not direct takes two global cables",
	dragonfly.ByDirect: "the capacity of the cables between the two groups",
	dragonfly.ByEven:   "traffic split over the cables between the two groups by their capacity",
	dragonfly.Split:    "nothing: a group hangs together only by other groups",
	dragonfly.ByWorst:  "the worst-case throughput, which holds for any traffic",
	dragonfly.NoWay: "nothing: between two groups, or parts of groups that only others join, there is no way over two global " +
		"cables",
	dragonfly.Unproved: "nothing: with as many cables between each two groups the routers or spines of a group have unlike " +
		"numbers",
	byOneWay: "twice the bisection one way",
}

var wordText = map[rails.Word]string{rails.Yes: "yes", rails.No: "no", rails.Open: "cannot be told"}

var ruleText = map[rails.Rule]string{
	rails.Numbered:  "numbers that the host cannot have",
	rails.Planes:    "two planes joined",
	rails.NoCable:   "no cable",
	rails.Leaves:    "one rail on several leaves",
	rails.Unlike:    "hosts of a group on different leaves",
	rails.Shared:    "a leaf serves several groups",
	rails.Mixed:     "a leaf with other rails for one host than for another",
	rails.AllOnOne:  "all rails on one leaf",
	rails.NotAsked:  "not the rails that were asked for",
	rails.NotJoined: "leaves not joined as either kind",
	rails.Dead:      "a switch that is down",
}

var noListText = map[rails.NoList]string{
	rails.NoGroups:   "the groups have to be told",
	rails.NotAligned: "with each number on a leaf that has most of it, as far as was tried, the rails are not aligned",
	rails.NoRoom:     "a leaf has no room for the ports that would go to it",
	rails.Alone:      "a host has no other in its group that would show where its ports belong",
}

// Ideal is a fixed word for what a network can be meant to have: the key of its file.
type Ideal string

const (
	OfShape      Ideal = "shape"
	OfBlocking   Ideal = "blocking"
	OfThroughput Ideal = "throughput"
	OfRails      Ideal = "rails"
)

var idealText = map[Ideal]string{OfShape: "shape", OfBlocking: "blocking factor", OfThroughput: "worst-case throughput",
	OfRails: "rails"}

// None is a fixed word for why there is no figure or no answer.
type None string

const (
	NotTold   None = "not-told"    // Needs has the key
	NoSwitch  None = "no-switch"   // the network has none
	NoCable   None = "no-cable"    // Needs has the host
	NoTier    None = "no-tier"     // and so no cable up
	FewPorts  None = "few-ports"   // and so no traffic
	NoRails   None = "no-rails"    // and none is asked for
	NoPair    None = "no-pair"     // of hosts of one group
	NoUplink  None = "no-cable-up" // at a leaf, or a group of a dragonfly
	Severed   None = "cut-off"
	NoLevels  None = "no-up-and-down"
	TooLarge  None = "too-large"
	Bounds    None = "bounds" // one of which meets it, and the other does not
	NotOfKind None = "unfit"
)

var noneText = map[None]string{
	NotTold:   "a key of the file is missing",
	NoSwitch:  "the network has no switch",
	NoCable:   "a host has no cable",
	NoTier:    "no switch above the leaves",
	FewPorts:  "fewer than two ports of adapters",
	NoRails:   "no adapter is told to have a rail",
	NoPair:    "no two hosts to compare",
	NoUplink:  "no cable up",
	Severed:   "terminals are cut off from each other",
	NoLevels:  "the levels do not give an up and a down",
	TooLarge:  "too large",
	Bounds:    "what is wanted is between the two bounds",
	NotOfKind: "the network has not what the figure is of",
}

// Ways is a fixed word for the ways by which the figures hold.
type Ways string

const (
	UpThenDown Ways = "up-and-down" // but for BisectionOfAll, which is always by any
	ByAny      Ways = "any"         // but for the hops of a dragonfly, which take one cable between groups at most
)

var waysText = map[Ways]string{UpThenDown: "up and then down", ByAny: "any"}

// Uncovered is a fixed word for what no tolerance covers.
type Uncovered string

const (
	InPieces    Uncovered = "pieces"
	HostsCutOff Uncovered = "hosts-cut-off"
)

var uncoveredText = map[Uncovered]string{InPieces: "pieces", HostsCutOff: "hosts that are cut off"}

// Without is why there is no figure or no answer.
type Without struct {
	None   None   `json:"none,omitempty"`
	Needs  string `json:"needs,omitempty"`  // the key of the file that is missing, or for NoCable the host
	Detail string `json:"detail,omitempty"` // the same for people, with the names of switches: its words may change
}

func notTold(key string) Without {
	if key == "" {
		return Without{}
	}
	return Without{None: NotTold, Needs: key}
}

// failed is an error of the packages below, without the name of the package.
func failed(err error) Without {
	w := Without{None: NotOfKind}
	for _, x := range []struct {
		is   error
		none None
	}{{topology.ErrNotTold, NotTold}, {topology.ErrNoTerminals, FewPorts}, {topology.ErrNoUplink, NoUplink},
		{topology.ErrCutOff, Severed}, {topology.ErrLevels, NoLevels}, {topology.ErrSize, TooLarge}, {rails.ErrSize, TooLarge}} {
		if errors.Is(err, x.is) {
			w.None = x.none
			break
		}
	}
	_, w.Detail, _ = strings.Cut(err.Error(), ": ")
	return w
}

// missing goes on after "cannot be told": what has to be told first, or "" where that is nothing.
func (w Without) missing() string {
	switch {
	case w.None == NoSwitch:
		return " without a switch of it"
	case w.None == NoCable:
		return " without a cable of " + w.Needs
	case w.Needs != "":
		return " without " + w.Needs
	}
	return ""
}

// why is a sentence for it, whether something is missing or not.
func (w Without) why() string {
	if w.Detail != "" {
		return w.Detail
	}
	return noneText[w.None]
}
