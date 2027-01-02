// SPDX-License-Identifier: Apache-2.0

package ether

import (
	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/internal/ethernet"
)

// Config is what an Ethernet needs to know beside the site.
type Config struct {
	Dir string // of one Network at a time
	// The hosts' ports, and what the frames of each come from. The first that names a port counts. One of these is open only
	// while it has a link, by which a card can see that.
	Taps, Sockets []Pattern
	UDP           []Pattern // more of them, each at an address of its own for bare frames
	Remote        []Pattern // more of them, by ParseRemote, which flightpath ethernet-ports has on another computer
	Listen        string    // where that comes to, "" for nowhere
	Uplink        Uplink    // none without a tap
	Seed          uint64    // of the frames that are lost

	// Devices are enclosures that QEMU runs, whose ports are their cards. They go by the real time, so the site is given no
	// clock of its own. Their disks and consoles are in Dir.
	Devices []Device
	QEMU    string // the program, by a path or a name in PATH, "" for qemu-system-x86_64

	// SwitchPort says whether a port is a switch's and the network's, nil for by the names of package cabling.
	SwitchPort func(fabric.End) bool

	Spine string // HOST:PORT, where the spine of a network that is split listens, for the pods
	Split *Split // the part of the network that this is, nil for all of it
}

// Split says which part of a network one program runs, where others run the rest: each pod its hosts and leaves, and the spine
// what is in no pod. Every cable between two parts is a trunk over UDP, which has a carrier while both ends have it in and hear
// each other. Each program has the cables of its own part and the trunks in its Source, as fabric.Parts has them. What else is
// there is passed over.
type Split struct {
	Pods   fabric.Pods
	Part   string        // the name of a pod, or fabric.Spine
	Cables []fabric.Link // all of the network, the same and in the same order in each part
}

// Pattern leads from a host's port to the name of what its frames come from.
type Pattern struct{ of ethernet.Pattern }

// ParsePattern takes "host-%n/eth%c=tap%n-%c". Each letter after a % stands for the same text on both sides, without a slash,
// and is once in the port.
func ParsePattern(text string) (Pattern, error) {
	p, err := ethernet.ParsePattern(text)
	return Pattern{p}, err
}

// ParseRemote takes "host-%n/eth%c", the ports of hosts on other computers.
func ParseRemote(text string) (Pattern, error) {
	p, err := ethernet.ParseRemote(text)
	return Pattern{p}, err
}

// Uplink is a port of a switch with a cable that the site does not have, as it leads out of it: to a tap.
type Uplink struct {
	At  fabric.End
	Tap string
}

func (c Config) engine(clock fabric.Clock) (of ethernet.Config, err error) {
	each := func(all []Pattern) (of []ethernet.Pattern) {
		for _, p := range all {
			of = append(of, p.of)
		}
		return of
	}
	of = ethernet.Config{Dir: c.Dir, Taps: each(c.Taps), Sockets: each(c.Sockets), UDP: each(c.UDP), Remote: each(c.Remote),
		Listen: c.Listen, Uplink: ethernet.Uplink(c.Uplink), Seed: c.Seed, Clock: clock, SwitchPort: c.SwitchPort}
	if c.Split == nil {
		if c.Spine != "" && len(c.Remote) == 0 { // nobody comes to a network in one piece
			of.Listen = ""
		}
	} else {
		of.Split, err = ethernet.NewSplit(c.Split.Pods, c.Split.Part, c.Split.Cables, c.Spine, c.SwitchPort)
	}
	return of, err
}
