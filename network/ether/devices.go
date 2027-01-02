// SPDX-License-Identifier: Apache-2.0

package ether

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	hootlclock "github.com/sineferro/libhootl/clock"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/internal/device"
	"github.com/sineferro/flightpath/internal/ethernet"
	"github.com/sineferro/flightpath/network"
)

// MaxDevices is how many devices a program runs at most.
const MaxDevices = device.MaxDevices

// Device says which enclosures QEMU plays, and the file that says how.
type Device struct {
	name string
	of   ethernet.Pattern
}

// ParseDevice takes "leaf-%n=leaf.yaml", with letters as ParsePattern has them.
func ParseDevice(text string) (Device, error) {
	name, file, _ := strings.Cut(text, "=")
	if name == "" || file == "" || strings.Contains(name, "/") {
		return Device{}, fmt.Errorf("%q is not ENCLOSURE=FILE", text)
	}
	of, err := ethernet.ParsePattern(name + "/x=" + file)
	return Device{name, of}, err
}

// Plan is what the devices of a network would be.
type Plan struct {
	Lines []string       // what a person is told of them before they are started
	Cards map[string]int // how many port cards each has, by its enclosure
	// Memory is what they ask for together, and Computer what this computer has, 0 where that is not known. Both in bytes.
	Memory, Computer int64
}

// NoCard says whether a port is of a device that has no card for it, so that no plug goes there.
func (p Plan) NoCard(e fabric.End) bool {
	cards, is := p.Cards[e.Enclosure]
	if !is {
		return false
	}
	card, ok := device.Card(false, e.Port)
	if !ok {
		card, ok = device.Card(true, e.Port)
	}
	return ok && card >= cards
}

// Plan is empty for a network without devices.
func (n *Network) Plan() Plan { return n.e.plan }

// devices is the plan of a network, and what device.New takes for it.
func (c Config) devices(state fabric.State, log *slog.Logger) (Plan, device.Config, error) {
	var of device.Config
	if len(c.Devices) == 0 {
		return Plan{}, of, nil
	}
	if c.Split != nil {
		return Plan{}, of, errors.New("devices are not for a part of a network that is split")
	}
	switchPort := c.SwitchPort
	if switchPort == nil {
		switchPort = ethernet.CabledSwitch
	}
	ports := map[string][]fabric.End{}
	for _, l := range state.Links {
		for _, e := range []fabric.End{l.A, l.B} {
			ports[e.Enclosure] = append(ports[e.Enclosure], e)
		}
	}
	enclosures := slices.Sorted(maps.Keys(ports))
	files := map[string]string{}
	for _, d := range c.Devices {
		matched := false
		for _, name := range enclosures {
			file := d.of.Match(fabric.End{Enclosure: name, Port: "x"})
			if file == "" {
				continue
			}
			if _, twice := files[name]; twice {
				return Plan{}, of, fmt.Errorf("%s is a device twice", name)
			}
			files[name], matched = file, true
		}
		if !matched {
			return Plan{}, of, fmt.Errorf("%s: no enclosure with a cable has that name", d.name)
		}
	}
	tools, err := device.Find(c.QEMU)
	if err != nil {
		return Plan{}, of, err
	}
	of = device.Config{Dir: filepath.Join(c.Dir, "devices"), Consoles: filepath.Join(c.Dir, "console"), Tools: tools}
	plan := Plan{Cards: map[string]int{}, Computer: tools.Memory}
	var warnings []string
	for _, name := range slices.Sorted(maps.Keys(files)) {
		m, err := c.machine(name, files[name], ports[name], switchPort)
		if err != nil {
			return Plan{}, of, err
		}
		of.Machines = append(of.Machines, m)
		plan.Cards[name] = len(m.Ports)
		plan.Memory += int64(m.File.Memory)
		accelerator, slow := strings.ToUpper(strings.TrimSuffix(tools.Accelerator, ":tcg")), ""
		if tools.Accelerator == "tcg" {
			accelerator, slow = "emulated", "no KVM or HVF for its processor here"
			if tools.NoKVM != nil {
				slow = fmt.Sprintf("no KVM here, as %v", tools.NoKVM)
			}
		}
		plan.Lines = append(plan.Lines, fmt.Sprintf("%s: %s, %s (%s), %s, %d processors, %d port cards, %s", name,
			filepath.Base(files[name]), filepath.Base(m.File.Disk.Image), m.File.Disk.Format, bytesOf(int64(m.File.Memory)),
			m.Processors(), len(m.Ports), accelerator))
		if w := m.Warning(); w != "" {
			warnings = append(warnings, fmt.Sprintf("%s: %s: %s", name, filepath.Base(files[name]), w))
		}
		if slow != "" {
			warnings = append(warnings, fmt.Sprintf("%s: %s: %s: it runs 10 or more times slower", name,
				filepath.Base(files[name]), slow))
		}
	}
	if err := of.Check(); err != nil {
		return Plan{}, of, err
	}
	warnings = append(warnings, loops(state.Links, plan.Cards, switchPort)...)
	memory := fmt.Sprintf("memory: %s for %d devices", bytesOf(plan.Memory), len(of.Machines))
	if tools.Free > 0 {
		memory += fmt.Sprintf(", %s are free", bytesOf(tools.Free))
		if tools.Free < plan.Memory {
			memory += ": less than they ask for"
			warnings = append(warnings, memory)
		}
	}
	for _, w := range warnings {
		log.Warn("devices", "warning", w)
	}
	plan.Lines = append(plan.Lines, warnings...)
	if !slices.Contains(warnings, memory) {
		plan.Lines = append(plan.Lines, memory)
	}
	return plan, of, nil
}

// machine is the device of an enclosure, whose cabled ports each need a card.
func (c Config) machine(name, file string, cabled []fabric.End, switchPort func(fabric.End) bool) (device.Machine, error) {
	m := device.Machine{Enclosure: name}
	if name == c.Uplink.At.Enclosure {
		return m, fmt.Errorf("%s has the uplink, and cannot be a device", name)
	}
	isSwitch := slices.ContainsFunc(cabled, switchPort)
	for _, e := range cabled {
		for _, p := range slices.Concat(c.Taps, c.Sockets, c.UDP, c.Remote) {
			if p.of.Match(e) != "" {
				return m, fmt.Errorf("%s/%s is named by the ports of hosts too, and %s is a device", name, e.Port, name)
			}
		}
	}
	var err error
	if m.File, err = device.Load(file, name); err != nil {
		return m, err
	}
	count := 0
	if m.File.Ports.Count != nil {
		count = *m.File.Ports.Count
	}
	for _, e := range cabled {
		card, is := device.Card(!isSwitch, e.Port)
		switch {
		case !is:
			return m, fmt.Errorf("%s/%s: a device has no card of that name: those of a switch are swp1 and up, "+
				"and those of a host eth0 and up", name, e.Port)
		case m.File.Ports.Count == nil:
			count = max(count, card+1)
		case card >= count:
			return m, fmt.Errorf("%s/%s has a cable, and %s has ports.count %d", name, e.Port, file, count)
		}
	}
	for i := range count {
		m.Ports = append(m.Ports, device.PortName(!isSwitch, i))
	}
	return m, nil
}

// bytesOf is a size as the file of a device writes it, rounded down.
func bytesOf(n int64) string {
	if n >= 1<<30 && n%(1<<30) == 0 || n >= 10<<30 {
		return fmt.Sprintf("%d GiB", n>>30)
	}
	return fmt.Sprintf("%d MiB", n>>20)
}

// loops names a loop of each part of the network that has one through a device. Switches that cables join are one node, as
// flightpath's do not loop among themselves.
func loops(links []fabric.Link, devices map[string]int, switchPort func(fabric.End) bool) []string {
	group := map[string]string{} // the switches that cables join, by a way up to one of them
	var root func(string) string
	root = func(name string) string {
		if up, is := group[name]; is && up != name {
			group[name] = root(up)
			return group[name]
		}
		return name
	}
	node := func(e fabric.End) (string, bool) {
		if _, is := devices[e.Enclosure]; is {
			return e.Enclosure, true
		}
		return root(e.Enclosure), switchPort(e)
	}
	isDevice := func(e fabric.End) bool { _, is := devices[e.Enclosure]; return is }
	for _, l := range links {
		if !isDevice(l.A) && !isDevice(l.B) && switchPort(l.A) && switchPort(l.B) {
			group[root(l.A.Enclosure)] = root(l.B.Enclosure)
		}
	}
	type edge struct {
		from, to string
		ends     [2]string // the enclosures of the cable
	}
	at := map[string][]int{}
	var edges []edge
	for _, l := range links {
		a, aIs := node(l.A)
		b, bIs := node(l.B)
		if !aIs || !bIs || !isDevice(l.A) && !isDevice(l.B) {
			continue
		}
		at[a], at[b] = append(at[a], len(edges)), append(at[b], len(edges))
		edges = append(edges, edge{a, b, [2]string{l.A.Enclosure, l.B.Enclosure}})
	}
	var lines []string
	by := map[string]int{} // the edge by which a node was reached, -1 for the first of its part
	depth := map[string]int{}
	up := func(n string) (string, [2]string) {
		e := edges[by[n]]
		if e.to == n {
			return e.from, e.ends
		}
		return e.to, e.ends
	}
	for _, first := range slices.Sorted(maps.Keys(at)) {
		if _, seen := by[first]; seen {
			continue
		}
		by[first] = -1
		told := false
		for queue := []string{first}; len(queue) > 0; queue = queue[1:] {
			n := queue[0]
			for _, i := range at[n] {
				other := edges[i].from
				if other == n {
					other = edges[i].to
				}
				if _, seen := by[other]; !seen {
					by[other], depth[other] = i, depth[n]+1
					queue = append(queue, other)
				} else if i != by[n] && !told {
					told = true
					through := [][2]string{edges[i].ends}
					for a, b := n, other; a != b; {
						if depth[a] < depth[b] {
							a, b = b, a
						}
						next, ends := up(a)
						a, through = next, append(through, ends)
					}
					lines = append(lines, loopOf(through, devices))
				}
			}
		}
	}
	return lines
}

// loopOf names the switches of flightpath that the cables of a loop end at, and the devices that it leads through.
func loopOf(cables [][2]string, devices map[string]int) string {
	var switches, through []string
	for _, ends := range cables {
		for _, name := range ends {
			if _, is := devices[name]; is {
				through = append(through, name)
			} else {
				switches = append(switches, name)
			}
		}
	}
	slices.Sort(switches)
	slices.Sort(through)
	line := "a loop leads through " + and(slices.Compact(through)) + ": these have to run a spanning tree, or route"
	if len(switches) > 0 {
		line = strings.Join(slices.Compact(switches), ", ") + ": " + line
	}
	return line
}

func and(names []string) string {
	if len(names) < 2 {
		return strings.Join(names, "")
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

// running is the devices of one run of a network.
type running struct {
	set      *device.Set
	source   fabric.Source
	machines []device.Machine
	tell     func(map[string]network.Device)

	mu    sync.Mutex // so that the power and the word of an earlier look never follow those of a later one
	runs  map[string]fabric.Run
	lives map[string]int
	told  map[string]network.Device
}

// look gives each device the power that its enclosure has now, and tells of those that are another than before. It returns a
// channel that is closed once the power may be other.
func (r *running) look() <-chan struct{} {
	r.mu.Lock()
	defer r.mu.Unlock()
	state, changed := r.source.State()
	for _, m := range r.machines {
		e := state.Enclosures[m.Enclosure]
		if run, seen := r.runs[m.Enclosure]; !seen || run.Incarnation != e.Run.Incarnation || run.Life != e.Run.Life {
			r.runs[m.Enclosure] = e.Run
			r.lives[m.Enclosure]++
		}
		r.set.Power(m.Enclosure, e.Powered, r.lives[m.Enclosure])
	}
	now := map[string]network.Device{}
	for _, m := range r.machines {
		s, _ := r.set.Status(m.Enclosure)
		now[m.Enclosure] = network.Device{State: string(s.State), Why: s.Why, Accelerator: s.Accelerator, Console: s.Console,
			Management: s.Management}
	}
	if !maps.EqualFunc(now, r.told, sameDevice) {
		r.told = now
		r.tell(now)
	}
	return changed
}

// sameDevice compares what can change of one.
func sameDevice(a, b network.Device) bool {
	return a.State == b.State && a.Why == b.Why && a.Accelerator == b.Accelerator && maps.Equal(a.Management, b.Management)
}

// late is what is wrong with devices that are not ready in time, or nil.
func (r *running) late() error {
	var errs []error
	for _, m := range r.machines {
		if s, _ := r.set.Status(m.Enclosure); s.Late {
			errs = append(errs, fmt.Errorf("%s is not ready after %v: it waits for %q at its console", m.Enclosure,
				m.File.ReadyWithin.Duration, m.File.Ready))
		}
	}
	return errors.Join(errs...)
}

// follow keeps the devices' power as the site's, and tells how they are, until the run ends.
func (r *running) follow(ctx context.Context, trouble func(error)) error {
	for {
		moved := r.set.Moved()
		changed := r.look()
		trouble(r.late())
		select {
		case <-moved:
		case <-changed:
		case <-r.set.Done():
			if ctx.Err() == nil {
				return errors.New("the devices ended")
			}
			return nil
		case <-ctx.Done():
			return nil
		}
	}
}

// start makes the disks and runs what has power, for a run that ends with ctx.
func (e *engine) start(ctx context.Context) (*running, error) {
	c := e.devices
	c.Clock, c.Log = hootlclock.Real(), e.site.Log
	set, err := device.New(ctx, c)
	if err != nil {
		return nil, err
	}
	return &running{set: set, source: e.site.Source, machines: c.Machines, tell: e.report.Devices, runs: map[string]fabric.Run{},
		lives: map[string]int{}}, nil
}
