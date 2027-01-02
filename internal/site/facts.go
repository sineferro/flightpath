// SPDX-License-Identifier: Apache-2.0

package site

import (
	"cmp"
	"maps"
	"slices"
	"strings"

	"github.com/sineferro/libhootl/clock/duration"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/fabricapi"
	"github.com/sineferro/flightpath/network"
)

// The words of a Cause.
const (
	PathOut   = "path-out"
	NoPower   = "no-power"
	OtherPort = "other-port" // the network does not have the cable where its plug is
	NoCarrier = "no-carrier" // another program has the other end. The value is why
)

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
	silent   bool                      // the parent is missed
}

// see requires s.mu, so that no act on the cables is between the two reads.
func (s *Site) see() view {
	has, _ := s.Cables.State()
	in := s.Cables.Save().Links
	v := view{facts: Facts{Paths: map[string]Path{}, Feeds: map[string]Feed{}, Links: make([]Link, len(in))},
		boxes: map[string]Enclosure{}, networks: map[string]Network{}, told: map[string]network.Status{},
		silent: s.Parent != nil && s.Parent.heard.Silent()}
	for name, e := range has.Enclosures {
		v.boxes[name], v.facts.Feeds[name] = Enclosure{Powered: e.Powered, Life: e.Run.Life}, Feed{On: e.Powered}
	}
	cut := map[fabric.End]string{}
	for _, n := range s.Networks {
		is, _ := n.Status()
		maps.Copy(cut, is.Cut)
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
		for _, name := range n.Devices {
			d := is.Devices[name]
			box := v.boxes[name]
			box.Device = &Device{State: cmp.Or(d.State, deviceOff), Accelerator: d.Accelerator, Console: d.Console,
				Management: d.Management}
			v.boxes[name] = box
		}
	}
	for i, l := range has.Links {
		is := Link{A: text(l.A), B: text(l.B), Path: text(l.A), Up: l.Up, Loss: l.Loss,
			Delay: duration.Of(l.Delay)}
		at := l.B
		if l.Moved() {
			is.To, at = text(l.To), l.To
		}
		if !in[i].Up {
			is.Why = append(is.Why, Cause{Cause: PathOut})
		}
		if s.Cables.Misplaced(l) {
			is.Why = append(is.Why, Cause{Enclosure: at.Enclosure, Cause: OtherPort})
		}
		for _, name := range slices.Compact([]string{l.A.Enclosure, at.Enclosure}) {
			if !has.Enclosures[name].Powered {
				is.Why = append(is.Why, Cause{Enclosure: name, Cause: NoPower})
			}
		}
		if why := cmp.Or(cut[l.A], cut[at]); why != "" && is.Up {
			is.Up, is.Why = false, append(is.Why, Cause{Cause: NoCarrier, Value: why})
		}
		v.facts.Links[i], v.facts.Paths[is.A] = is, Path{Out: !in[i].Up}
	}
	return v
}

// since is the events by which another view became this one.
func (v view) since(was view) (all []Event) {
	if v.silent != was.silent {
		all = append(all, Event{Kind: NoParent, Value: onOff(v.silent)})
	}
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
		if l.Up != old.Up || l.To != old.To || l.Loss != old.Loss || l.Delay != old.Delay ||
			carrier(l) != carrier(old) {
			fact("link/"+l.A, map[bool]string{true: "up", false: "down"}[l.Up])
			e := &all[len(all)-1]
			e.To, e.Loss, e.Delay, e.Carrier = l.To, l.Loss, l.Delay, carrier(l)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(v.boxes)) {
		d, old := v.boxes[name].Device, was.boxes[name].Device
		if d == nil || old == nil || d.State == old.State {
			continue
		}
		e := Event{Kind: DeviceState, Key: name, Value: d.State}
		if d.State == deviceFailed {
			e.Error = v.why(name)
		}
		all = append(all, e)
		if d.State == deviceFailed {
			all = append(all, Event{Kind: DeviceFailed, Key: name, Error: e.Error})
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

// why is what a network says of a device of its that failed.
func (v view) why(enclosure string) (why string) {
	for _, is := range v.told {
		why = cmp.Or(why, is.Devices[enclosure].Why)
	}
	return why
}

// The states of a device that the site itself tells apart.
const (
	deviceOff    = "off"
	deviceFailed = "failed"
)

// carrier is why a link has none, "" for one that has or that is down by something else.
func carrier(l Link) string {
	if i := slices.IndexFunc(l.Why, func(c Cause) bool { return c.Cause == NoCarrier }); i >= 0 {
		return l.Why[i].Value
	}
	return ""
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

// As the API has them.
type (
	State        = fabricapi.State
	Event        = fabricapi.Event
	FaultAct     = fabricapi.FaultAct
	Entry        = fabricapi.Entry
	Taken        = fabricapi.Taken
	Facts        = fabricapi.Facts
	Path         = fabricapi.Path
	Feed         = fabricapi.Feed
	Link         = fabricapi.Link
	Cause        = fabricapi.Cause
	Enclosure    = fabricapi.Enclosure
	Device       = fabricapi.Device
	Network      = fabricapi.Network
	At           = fabricapi.At
	AtEthernet   = fabricapi.AtEthernet
	AtInfiniBand = fabricapi.AtInfiniBand
	AtNVLink     = fabricapi.AtNVLink
	Period       = fabricapi.Period
	Carried      = fabricapi.Carried
)
