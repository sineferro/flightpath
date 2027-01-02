// SPDX-License-Identifier: Apache-2.0

package fabricapi

import (
	"time"

	"github.com/sineferro/libhootl/clock/duration"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/network"
)

// Status is all as it is at one instant, up to the event with the number Seq.
type Status struct {
	Site  string  `json:"site" doc:"The names of the networks, with a + between two."`
	Run   string  `json:"run" doc:"Another text each time that the program starts."`
	Scale float64 `json:"scale" doc:"How fast the time goes against real time, which is 1 in a run that is free."`
	State
	Mode     string              `json:"mode" doc:"'driven' where a parent sets the facts, else 'free'." enum:"free,driven"`
	Part     string              `json:"part,omitempty" doc:"The part that this is of networks split by pod: a pod, or 'spine'."`
	StandIns map[string][]string `json:"standIns" doc:"What is assumed of each kind of network, in fixed words."`
}

// Snapshot is the answer to a call that takes one.
type Snapshot struct {
	Clock
	Taken
	Snapshot []byte `json:"snapshot,omitempty" doc:"Where no file was named: all that a restore takes. Nobody reads into it."`
}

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
	Up    bool              `json:"up" doc:"Whether its network has the cable in, with power at both ends. No card changes it."`
	Why   []Cause           `json:"why,omitempty" doc:"What keeps it down."`
	To    string            `json:"to,omitzero" doc:"The port that the plug of 'b' is in, where that is another."`
	Loss  float64           `json:"loss,omitzero" doc:"The part of the frames that is lost, each way."`
	Delay duration.Duration `json:"delay,omitzero" doc:"How long a frame takes, each way."`
}

// Cause is one thing that keeps a link down.
type Cause struct {
	Enclosure string `json:"enclosure,omitempty" doc:"The enclosure at whose end it is. Without one it is between the two."`
	Cause     string `json:"cause" doc:"What it is."`
	Value     string `json:"value,omitempty" doc:"Of no-carrier: what is known of the other end, which another program has."`
}

// Enclosure is a host or a switch.
type Enclosure struct {
	Powered bool `json:"powered" doc:"Whether it has power at its ports, without which its links are down."`
	Life    int  `json:"life" doc:"How often it has got power since the start."`
	// Device is of one that QEMU runs.
	Device *Device `json:"device,omitempty" doc:"Of an enclosure that QEMU runs."`
}

// Device is the guest of an enclosure that QEMU runs.
type Device struct {
	State       string                    `json:"state" doc:"Where it is in its life. No carrier unless it is 'ready'."`
	Accelerator string                    `json:"accelerator,omitempty" doc:"What runs it, as QEMU's -machine accel= has it."`
	Console     string                    `json:"console,omitempty" doc:"The unix socket of its console."`
	Management  map[string]fabric.Forward `json:"management,omitempty" doc:"Where its forwarded ports are reached, by name."`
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

// At is where programs find a network. It has what is of the network's kind, by the name of that.
type At struct {
	Ethernet   *AtEthernet   `json:"ethernet,omitempty" doc:"Of a network of this kind."`
	InfiniBand *AtInfiniBand `json:"infiniband,omitempty" doc:"Of a network of this kind."`
	NVLink     *AtNVLink     `json:"nvlink,omitempty" doc:"Of a network of this kind."`
}

// AtEthernet is where an Ethernet is found.
type AtEthernet struct {
	Listen     string `json:"listen,omitempty" doc:"The UDP address for hosts' ports on other computers."`
	Neighbours string `json:"neighbours,omitempty" doc:"The file of what each switch hears by LLDP."`
}

// AtInfiniBand is where a subnet is found.
type AtInfiniBand struct {
	Environment map[string]string `json:"environment,omitempty" doc:"What a diagnostic program needs, as iblinkinfo."`
	GUIDs       map[string]string `json:"guids,omitempty" doc:"The GUID of each port of a card."`
	UFM         string            `json:"ufm,omitempty" doc:"The address of UFM's API, host:port."`
}

// AtNVLink is where a domain is found.
type AtNVLink struct {
	NMXC string `json:"nmxc,omitempty" doc:"The address of NMX-C, host:port."`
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

// Event is one thing that happened.
type Event struct {
	Seq   uint64            `json:"seq" doc:"Its number in the run."`
	At    time.Time         `json:"at" doc:"When it happened."`
	Kind  string            `json:"kind" doc:"What happened."`
	Key   string            `json:"key,omitempty" doc:"What it happened to, as 'path/host-1/eth0', or as the kind says."`
	Value string            `json:"value,omitempty" doc:"What that has become, or as the kind says."`
	To    string            `json:"to,omitzero" doc:"Of a link: the port that its plug is in, where that is not 'b'."`
	Loss  float64           `json:"loss,omitzero" doc:"Of a link: the part of the frames that is lost, each way."`
	Delay duration.Duration `json:"delay,omitzero" doc:"Of a link: how long a frame takes, each way."`
	// Carrier is the value of the cause no-carrier.
	Carrier string `json:"carrier,omitzero" doc:"Of a link that is down by no-carrier: the value of that cause."`
	Error   string `json:"error,omitempty" doc:"What went wrong, for people. It is no fixed text."`
	ActID   int    `json:"actId,omitzero" doc:"The number of the act that made it, where that had to wait."`
}

// FaultAct makes a fault in a network, or mends it.
type FaultAct struct {
	Network string `json:"network" doc:"The network, by its name."`
	fabric.Fault
	On bool `json:"on" doc:"Whether it is to be there."`
}

// Taken is what a snapshot is of.
type Taken struct {
	At     time.Time `json:"at" doc:"The instant that the snapshot is of."`
	Seq    uint64    `json:"seq" doc:"The number of the newest event that is in it."`
	Doubts []string  `json:"doubts" doc:"Why the run of the snapshot was not valid, as 'why' of the status."`
}

// Schedule is the acts that are under way or wait, the next one first. An act that is gone from it has its events.
type Schedule struct {
	Now     time.Time `json:"now" doc:"The time."`
	Entries []Entry   `json:"entries" doc:"The acts that are under way or wait, the next one first."`
}

// Entry is an act of a Schedule.
type Entry struct {
	ID   int       `json:"id" doc:"The number to take it back by."`
	Act  string    `json:"act" doc:"The name of the act."`
	Body any       `json:"body" doc:"The body of the act."`
	Due  time.Time `json:"due" doc:"The instant that it is for."`
}

// Validity is whether anything speaks against the run.
type Validity struct {
	Valid bool     `json:"valid" doc:"Whether nothing speaks against the run."`
	Why   []string `json:"why" doc:"Why the run is not valid, in fixed words."`
}

// Doubted is the answer to a restore and to its check.
type Doubted struct {
	Clock
	Doubts []string `json:"doubts" doc:"Why the run of the snapshot was not valid, as 'why' of the status."`
}
