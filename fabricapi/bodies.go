// SPDX-License-Identifier: Apache-2.0

// Package fabricapi has the bodies of the operator API of flightpath serve, and a client for a program that drives it.
//
// The GraphQL of that program is not in here. It is for who looks at one, and another server of this API may have none.
package fabricapi

import (
	"time"

	"github.com/sineferro/libhootl/api/driven"
	"github.com/sineferro/libhootl/clock/duration"
)

// SetFacts is all the facts at once, from a parent.
type SetFacts struct {
	Number uint64     `json:"number" doc:"1 for the first of a run, and one more for each next. The last again is a repeat."`
	State  FactsState `json:"state" doc:"The cables and the power."`
}

// FactsState is a fabric at one instant.
type FactsState struct {
	Links      []FactsLink               `json:"links" doc:"Every cable of the files, each once." maxItems:"131072"`
	Enclosures map[string]FactsEnclosure `json:"enclosures" doc:"Every enclosure that a cable is meant for."`
	NVLink     *FactsNVLink              `json:"nvlink,omitempty" doc:"What NVLink alone needs."`
}

// FactsNVLink is for networks of the kind nvlink.
type FactsNVLink struct {
	BMCs map[string]BMC `json:"bmcs,omitempty" doc:"Where the ids of an enclosure's GPUs are read."`
}

// FactsLink is a cable, by the ends that it is meant for, each as 'enclosure/port'.
type FactsLink struct {
	A     string            `json:"a" doc:"One end."`
	B     string            `json:"b" doc:"The other end."`
	Out   bool              `json:"out,omitzero" doc:"Whether it is pulled. Whether it is up comes of this and the power, and is read."`
	To    string            `json:"to,omitzero" doc:"The port that the plug of 'b' is in, where that is another."`
	Loss  float64           `json:"loss,omitzero" doc:"The part of what goes over it that is lost, each way."`
	Delay duration.Duration `json:"delay,omitzero" doc:"How long a frame takes, each way."`
}

// FactsEnclosure is a host or a switch.
type FactsEnclosure struct {
	Powered     bool `json:"powered" doc:"Whether it has power at its ports."`
	Incarnation int  `json:"incarnation,omitzero" doc:"Which node simulates it. Another is another run of it."`
	Life        int  `json:"life,omitzero" doc:"How often it has got power."`
	Hardware    int  `json:"hardware,omitzero" doc:"How often it may have become other hardware."`
}

// BMC is where one answers, as host:port, and its login.
type BMC struct {
	Redfish  string `json:"redfish" doc:"The address, host:port."`
	User     string `json:"user" doc:"The user."`
	Password string `json:"password" doc:"The password."`
}

// Line is the time of the site, from a parent.
type Line = driven.Line

// Hold is the answer to one.
type Hold = driven.Hold

// Clock is the time of the site.
type Clock struct {
	Now   time.Time `json:"now" doc:"The time, by which every event and act is dated."`
	Scale float64   `json:"scale" doc:"How fast that goes against real time, which is 1 in a run that is free."`
}

// Set is the answer to SetFacts.
type Set struct {
	Number  uint64          `json:"number" doc:"The number of what was set."`
	Settled map[string]bool `json:"settled" doc:"Of each network, whether it said that it has the cables and the power so."`
}
