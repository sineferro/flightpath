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

	// SwitchPort says whether a port is a switch's and the network's, nil for by the names of package cabling.
	SwitchPort func(fabric.End) bool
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

func (c Config) engine(clock fabric.Clock) ethernet.Config {
	each := func(all []Pattern) (of []ethernet.Pattern) {
		for _, p := range all {
			of = append(of, p.of)
		}
		return of
	}
	return ethernet.Config{Dir: c.Dir, Taps: each(c.Taps), Sockets: each(c.Sockets), UDP: each(c.UDP), Remote: each(c.Remote),
		Listen: c.Listen, Uplink: ethernet.Uplink(c.Uplink), Seed: c.Seed, Clock: clock, SwitchPort: c.SwitchPort}
}
