// SPDX-License-Identifier: Apache-2.0

package site

import (
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/network"
	"github.com/sineferro/flightpath/operator"
)

// State is all that is so at one instant, up to the event with the number Seq.
type State struct {
	Now        time.Time            `json:"now" doc:"The time, by which every event and act is dated."`
	Seq        uint64               `json:"seq" doc:"The number of the newest event that is in this."`
	Valid      bool                 `json:"valid" doc:"Whether nothing speaks against the run."`
	Why        []string             `json:"why" doc:"Why the run is not valid, in fixed words."`
	WhyBefore  []string             `json:"whyBefore,omitempty" doc:"What 'why' had before that was accepted or replaced."`
	Facts      Facts                `json:"facts" doc:"The cables and the power."`
	Enclosures map[string]Enclosure `json:"enclosures" doc:"The hosts and switches, by name."`
	Networks   map[string]Network   `json:"networks" doc:"The networks, by name."`
}

// Facts are what acts change, but for faults.
type Facts struct {
	Paths map[string]Path `json:"paths" doc:"Whether each cable is in. A cable is a path of its own, by the name of its link."`
	Feeds map[string]Feed `json:"feeds" doc:"The power. Each enclosure has a feed of its own, by its name."`
	Links []Link          `json:"links" doc:"The links, in the order of the files."`
}

// Path is the one cable of a link.
type Path struct {
	Out bool `json:"out" doc:"Whether the cable is pulled."`
}

// Feed is the power of an enclosure.
type Feed struct {
	On bool `json:"on" doc:"Whether it gives power."`
}

// Link is what a cable makes of its two ports.
type Link struct {
	A     string            `json:"a" doc:"One end, as 'enclosure/port'. It is the link's name."`
	B     string            `json:"b" doc:"The other end, whose plug can be moved."`
	Path  string            `json:"path" doc:"The path that the cable is of, which is its own."`
	Up    bool              `json:"up" doc:"Whether nothing cuts it and both ends have power. A card that stops leaves it up."`
	Why   []Cause           `json:"why,omitempty" doc:"What keeps it down."`
	To    string            `json:"to,omitzero" doc:"The port that the plug of 'b' is in, where that is another."`
	Loss  float64           `json:"loss,omitzero" doc:"The part of the frames that is lost, each way."`
	Delay operator.Duration `json:"delay,omitzero" doc:"How long a frame takes, each way."`
}

// Cause is one thing that keeps a link down.
type Cause struct {
	Enclosure string `json:"enclosure,omitempty" doc:"The enclosure at whose end it is. Without one it is between the two."`
	Cause     string `json:"cause" doc:"What it is."`
}

// The words of a Cause.
const (
	PathOut = "path-out"
	NoPower = "no-power"
)

// Enclosure is a host or a switch.
type Enclosure struct {
	Powered bool `json:"powered" doc:"Whether it has power at its ports, without which its links are down."`
	Life    int  `json:"life" doc:"How often it has got power since the start."`
}

// Network is one as it runs.
type Network struct {
	Kind     string         `json:"kind" doc:"What it is."`
	Phase    network.Phase  `json:"phase" doc:"Where it is in its life."`
	Reason   network.Reason `json:"reason,omitempty" doc:"Why it failed, in one that is 'failed': a fixed word."`
	Error    string         `json:"error,omitempty" doc:"The same for people. It is no fixed text."`
	Failures int            `json:"failures" doc:"How often it failed in this run. One more for the same reason is no event."`
	Trouble  string         `json:"trouble,omitempty" doc:"What went wrong by itself and is tried again, for people."`
	Faults   []fabric.Fault `json:"faults" doc:"What somebody made wrong and nobody mended."`
	At
}

// At is where programs find a network. Each kind has some of these.
type At struct {
	NMXC        string            `json:"nmxc,omitempty" doc:"The address of NMX-C, host:port."`
	UFM         string            `json:"ufm,omitempty" doc:"The address of UFM's API, host:port."`
	Listen      string            `json:"listen,omitempty" doc:"The UDP address for hosts' ports on other computers."`
	Neighbours  string            `json:"neighbours,omitempty" doc:"The file of what each switch hears by LLDP."`
	Environment map[string]string `json:"environment,omitempty" doc:"What a diagnostic program needs, as iblinkinfo."`
	GUIDs       map[string]string `json:"guids,omitempty" doc:"The GUID of each port of a card."`
}

// Period is what cables with a limit did in a length of time.
type Period struct {
	Seconds float64        `json:"seconds" doc:"How long it was."`
	Verdict fabric.Verdict `json:"verdict" doc:"Whether it can be compared with another period: only if both are 'kept'."`
	Spoiled float64        `json:"spoiled" doc:"The part of the time in which flightpath or the computer was too slow."`
	Because []string       `json:"because,omitempty" doc:"Why it is not 'kept', for people. They are no fixed texts."`
	// The rest is there whatever the verdict is.
	CannotWait []string  `json:"cannotWait,omitempty" doc:"The cards that lost packets, as they cannot be told to wait."`
	Cables     []Carried `json:"cables" doc:"Each direction of a cable that carried or lost something."`
}

// Carried is one direction of a cable in a Period.
type Carried struct {
	From    string  `json:"from" doc:"The port that sent, as 'enclosure/port'."`
	To      string  `json:"to" doc:"The port at the other end."`
	Limit   int64   `json:"limit" doc:"The limit, in bytes a second."`
	Bytes   int64   `json:"bytes" doc:"The bytes of the packets, with InfiniBand's headers."`
	Packets int64   `json:"packets" doc:"The packets."`
	Share   float64 `json:"share" doc:"The bytes, as a part of what the limit lets through in that time."`
	Waited  float64 `json:"waited" doc:"The part of the time in which packets waited here for room at the other end."`
	Lost    int64   `json:"lost,omitzero" doc:"The packets that had no room, or that waited in a circle."`
}

func text(e fabric.End) string { return e.Enclosure + "/" + e.Port }

func end(text string) fabric.End {
	enclosure, port, _ := strings.Cut(text, "/")
	return fabric.End{Enclosure: enclosure, Port: port}
}

func onOff(on bool) string {
	if on {
		return "on"
	}
	return "off"
}

// view is what events tell the changes of.
type view struct {
	facts    Facts
	boxes    map[string]Enclosure
	networks map[string]Network
	told     map[string]network.Status // what networks is made of
}

// see requires s.mu, so that no act on the cables is between the two reads.
func (s *Site) see() view {
	has, _ := s.Cables.State()
	in := s.Cables.Save().Links
	v := view{facts: Facts{Paths: map[string]Path{}, Feeds: map[string]Feed{}, Links: make([]Link, len(in))},
		boxes: map[string]Enclosure{}, networks: map[string]Network{}, told: map[string]network.Status{}}
	for name, e := range has.Enclosures {
		v.boxes[name], v.facts.Feeds[name] = Enclosure{e.Powered, e.Run.Life}, Feed{e.Powered}
	}
	for i, l := range has.Links {
		is := Link{A: text(l.A), B: text(l.B), Path: text(l.A), Up: l.Up, Loss: l.Loss,
			Delay: operator.Duration{Duration: l.Delay}}
		at := l.B
		if l.Moved() {
			is.To, at = text(l.To), l.To
		}
		if !in[i].Up {
			is.Why = append(is.Why, Cause{Cause: PathOut})
		}
		for _, name := range slices.Compact([]string{l.A.Enclosure, at.Enclosure}) {
			if !has.Enclosures[name].Powered {
				is.Why = append(is.Why, Cause{name, NoPower})
			}
		}
		v.facts.Links[i], v.facts.Paths[is.A] = is, Path{!in[i].Up}
	}
	for _, n := range s.Networks {
		is, _ := n.Status()
		is, _ = is.After(s.seen.told[n.Name])
		now := Network{Kind: n.Kind, Phase: is.Phase, Failures: is.Failures, Faults: append([]fabric.Fault{}, is.Faults...),
			At: n.At()}
		if is.Phase == network.Failed {
			now.Reason, now.Error = is.Reason, is.Err.Error()
		}
		if is.Trouble != nil {
			now.Trouble = is.Trouble.Error()
		}
		v.networks[n.Name], v.told[n.Name] = now, is
	}
	return v
}

// since is the events by which another view became this one.
func (v view) since(was view) (all []Event) {
	fact := func(key, value string) { all = append(all, Event{Kind: Fact, Key: key, Value: value}) }
	for _, name := range slices.Sorted(maps.Keys(v.facts.Feeds)) {
		if on := v.facts.Feeds[name].On; on != was.facts.Feeds[name].On {
			fact("feed/"+name, onOff(on))
		}
	}
	for i, l := range v.facts.Links {
		old := was.facts.Links[i]
		if out := v.facts.Paths[l.A].Out; out != was.facts.Paths[l.A].Out {
			fact("path/"+l.A, map[bool]string{true: "out", false: "in"}[out])
		}
		if l.Up != old.Up || l.To != old.To || l.Loss != old.Loss || l.Delay != old.Delay {
			fact("link/"+l.A, map[bool]string{true: "up", false: "down"}[l.Up])
			e := &all[len(all)-1]
			e.To, e.Loss, e.Delay = l.To, l.Loss, l.Delay
		}
	}
	for _, name := range slices.Sorted(maps.Keys(v.networks)) {
		n, old := v.networks[name], was.networks[name]
		for _, f := range old.Faults {
			if !slices.Contains(n.Faults, f) {
				all = append(all, Event{Kind: NetworkFault, Key: faultKey(name, f), Value: "off"})
			}
		}
		is, failed := v.told[name].After(was.told[name])
		if failed {
			all = append(all, failure(name, is))
		}
		if n.Phase != network.Failed && (failed || n.Phase != old.Phase) {
			all = append(all, Event{Kind: Phase, Key: name, Value: string(n.Phase)})
		}
		if n.Trouble != old.Trouble {
			all = append(all, Event{Kind: NetworkTrouble, Key: name, Value: onOff(n.Trouble != ""), Error: n.Trouble})
		}
		for _, f := range n.Faults {
			if !slices.Contains(old.Faults, f) {
				all = append(all, Event{Kind: NetworkFault, Key: faultKey(name, f), Value: "on"})
			}
		}
	}
	return all
}

func failure(name string, is network.Status) Event {
	return Event{Kind: NetworkFailed, Key: name, Value: string(is.Reason), Error: is.Err.Error()}
}

func faultKey(network string, f fabric.Fault) string {
	return network + "/" + string(f.Kind) + map[bool]string{true: "/" + f.Of}[f.Of != ""]
}

// The kinds of networks.
const (
	Ethernet   = "ethernet"
	InfiniBand = "infiniband"
	NVLink     = "nvlink"
)
