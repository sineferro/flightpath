// SPDX-License-Identifier: Apache-2.0

// Package infiniband keeps a simulated InfiniBand fabric as a site's cables and power are. The fabric is ibsim's, and OpenSM is
// its subnet manager: both are programs of others, which this package starts, tells what to do and ends.
package infiniband

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/internal/held"
	"github.com/sineferro/flightpath/internal/partition"
)

// Config is what a Fabric needs to know beside the site.
type Config struct {
	Ibsim, Umad2sim, OpenSM string     // programs, by path or as names of PATH, and the path of ibsim's library for others
	Dir                     string     // of one Fabric at a time
	Speed                   string     // one of Speeds
	Manager                 fabric.End // the zero for the first adapter's port that has a cable
	// Adapter says whether a port is an adapter's, and SwitchPort whether it is a switch's, with its number. Without either they
	// go by the names of package cabling.
	Adapter       func(fabric.End) bool
	SwitchPort    func(fabric.End) (number int, is bool)
	Data          Data
	RoutingEngine string // OpenSM's option routing_engine, "" for minhop
	QoS           bool   // OpenSM's option qos
	Routes        bool   // whether to write what tells of the routes, into the directory routes in Dir
	Limits        Limits // of the cables, for the data of cards
	SAQuery       string // the program saquery, by which Routes has the service levels. "" for none

	Trouble func(error)          // is told why OpenSM ended by itself, and nil once it runs again. It may be nil
	Faulty  func([]fabric.Fault) // is told all faults when they are others. It may be nil
}

// Fabric is a site's InfiniBand fabric.
type Fabric struct {
	Config
	topology     *topology
	managerCable cable
	socket       string
	after        func(time.Duration) <-chan time.Time
	clock        func() int64                // of cables with a limit, nil for that of the computer
	missing      atomic.Bool                 // OpenSM ended by itself or by a fault, and does not work again yet
	asked        chan func(*restarter) error // as only Serve talks to ibsim and to OpenSM
	group        *held.Group
}

// newSocket is a name that no other fabric's ibsim has. The number of the process is not enough: the names are of the network
// namespace, where each of two containers may have a process 1.
func newSocket() string { return fmt.Sprintf("flightpath-%d-%s", os.Getpid(), rand.Text()[:8]) }

// Port is an adapter's port as it is in the fabric: what OpenSM has written into it, and its link.
type Port struct {
	End          fabric.End
	GUID, System partition.GUID // System is the adapter's
	LID          uint16         // from OpenSM, and kept without a link. 0 before the first
	State        string         // Down, Initialize, Armed or Active
	LinkUp       bool
}

// Supported gives an error where there is no fabric to be had.
func Supported() error {
	if !supported {
		return errors.New("InfiniBand is simulated on Linux only, as the library of ibsim is")
	}
	return nil
}

// Speeds are those that ibsim has and a fabric can be of.
var Speeds = []string{"EDR", "HDR", "NDR"}

var cabledAdapter, cabledSwitch = regexp.MustCompile(`^hca\d+$`), regexp.MustCompile(`^p(\d+)$`)

func cabledSwitchPort(e fabric.End) (int, bool) {
	found := cabledSwitch.FindStringSubmatch(e.Port)
	if found == nil {
		return 0, false
	}
	number, _ := strconv.Atoi(found[1]) //nolint:errcheck // one that is too large is none that a switch has
	return number, true
}

// New finds the fabric among the cables of a site.
func New(c Config, links []fabric.Link) (*Fabric, error) {
	if !slices.Contains(Speeds, c.Speed) {
		return nil, fmt.Errorf("ibsim has no speed %q", c.Speed) // it would go on with its lowest
	}
	programs := []*string{&c.Ibsim, &c.OpenSM}
	if c.SAQuery != "" {
		programs = append(programs, &c.SAQuery)
	}
	for _, name := range programs {
		if strings.Contains(*name, "/") {
			continue
		}
		var err error
		if *name, err = exec.LookPath(*name); err != nil {
			return nil, err
		}
	}
	for _, path := range append(programs, &c.Umad2sim, &c.Dir) {
		var err error
		if *path, err = filepath.Abs(*path); err != nil {
			return nil, err
		}
	}
	// The loader only warns of a library that is not there.
	if _, err := os.Stat(c.Umad2sim); err != nil {
		return nil, err
	}
	if strings.ContainsAny(c.Umad2sim, " :") {
		return nil, fmt.Errorf("the loader takes no library with a space or a colon in its path: %q", c.Umad2sim)
	}
	if c.Adapter == nil {
		c.Adapter = func(e fabric.End) bool { return cabledAdapter.MatchString(e.Port) }
	}
	if c.SwitchPort == nil {
		c.SwitchPort = cabledSwitchPort
	}
	if err := cmp.Or(c.Data.CheckListen(), c.Data.CheckPorts(), c.Limits.Check(c.Data, c.QoS)); err != nil {
		return nil, err
	}
	t, err := newTopology(links, c.Adapter, c.SwitchPort)
	if err != nil {
		return nil, err
	}
	if err := cmp.Or(t.give(c.Data.Ports), c.Limits.checkCables(t, links)); err != nil {
		return nil, err
	}
	if c.Manager == (fabric.End{}) {
		c.Manager = t.first()
	}
	manager, ok := t.find(c.Manager)
	if !ok {
		return nil, fmt.Errorf("no cable ends at an adapter's port %s/%s, for the subnet manager",
			c.Manager.Enclosure, c.Manager.Port)
	}
	return &Fabric{Config: c, topology: t, managerCable: manager, socket: newSocket(),
		asked: make(chan func(*restarter) error), after: time.After}, nil
}

// Environment is what a program needs to be at the manager's port of the fabric.
func (f *Fabric) Environment() map[string]string {
	return map[string]string{"IBSIM_SOCKNAME": f.socket, "LD_PRELOAD": f.Umad2sim, "SIM_HOST": f.at().id()}
}

// GUIDs is the GUID of each port that is for a card, by enclosure/port. The card has it as its own.
func (f *Fabric) GUIDs() map[string]partition.GUID {
	all := map[string]partition.GUID{}
	for _, p := range f.Data.Ports {
		all[p.name()] = f.topology.adapter(p.At).portGUID()
	}
	return all
}

// Ports is every adapter's port as it is now, by GUID. It waits for Serve, and so for the end of ctx where that is over.
func (f *Fabric) Ports(ctx context.Context) ([]Port, error) {
	var all []Port // which Serve may still write after ctx has ended
	err := f.act(ctx, func(k *restarter) (refused, broken error) { all, broken = k.sim.ports(); return nil, broken })
	if err != nil {
		return nil, err
	}
	return all, nil
}

// ErrManager is a subnet manager that ended by itself, and is not back yet.
var ErrManager = errors.New("infiniband: the subnet manager is not running, and is started again")

// Managed gives ErrManager while that is so. A manager without power is none of it.
func (f *Fabric) Managed() error {
	if f.missing.Load() {
		return ErrManager
	}
	return nil
}

func (f *Fabric) at() *node { return f.topology.adapter(f.Manager) }

// Serve runs the fabric until ctx ends, with the partitions that Partitions gave. The manager runs while its enclosure has
// power, and only then, and is told of the partitions when it starts and at each change. Began is called once, when the links
// are as the site has them and the manager, if it can reach the fabric, has brought it up. An ibsim that ends by itself is an
// error. So are, before that call alone, a manager that does and partitions that cannot be written. Later the manager is started
// again, and keeps those that it has until they can. It may be called again once it has returned.
func (f *Fabric) Serve(ctx context.Context, src fabric.Source, partitions *partition.Subnet, log *slog.Logger,
	began func()) error {
	f.group, ctx = held.New(ctx)
	defer f.group.End()
	sim, err := f.startSimulator()
	if err != nil {
		return err
	}
	defer sim.close()
	smLog, err := newLog(filepath.Join(f.Dir, "opensm.log"), f.group)
	if err != nil {
		return err
	}
	defer smLog.file.Close()
	if f.Routes {
		stop, err := f.followRoutes(ctx, smLog, log)
		if err != nil {
			return err
		}
		defer stop()
	}
	k := &restarter{Fabric: f, sim: sim, out: smLog, log: log, over: ctx.Done()}
	defer func() {
		if k.sm != nil {
			k.sm.stop()
		}
	}()

	var h *hub
	var told []byte // of the partitions
	for running, stale, unwritten := false, false, false; ; {
		if k.renewing != nil {
			if err := k.renew(); err != nil {
				return err
			}
		}
		var again <-chan time.Time
		all, replaced := partitions.All()
		all = k.known(all)
		// The file is there before OpenSM starts or is told to look. So a sweep that is under way then has read the new one, or
		// is followed by one that does. One that gives new places is not told, as its successor is started soon.
		if text := partitionsFile(all); !bytes.Equal(text, told) && k.renewing == nil {
			err := f.writePartitions(text)
			switch {
			case err == nil:
				told, stale, unwritten = text, true, false
				k.slots.take(all)
			case told == nil:
				return err
			default:
				if !unwritten {
					log.Error("the partitions are changed and not in force yet, as OpenSM's file is not written", "error", err)
				}
				unwritten, again = true, f.after(firstPause)
			}
		}
		state, changed := src.State()
		on := state.Enclosures[f.Manager.Enclosure].Powered
		if !on {
			k.crashed, k.hung = false, false // it is another one that begins with the power
			if err := k.stop(); err != nil {
				return err
			}
		}
		k.tell()
		moved, err := sim.follow(state.Links)
		if err != nil {
			return err
		}
		stale = stale || moved
		if on && k.renewing == nil {
			if err := k.renew(); err != nil {
				return err
			}
		}
		if on && k.sm == nil && k.due == nil && !k.crashed {
			stale = false
			if err := k.start(!running); err != nil {
				return err
			}
		}
		var ended, up <-chan struct{}
		var late <-chan time.Time
		if k.sm != nil {
			ended, up, late = k.sm.done, k.sm.up, k.late
			if closed(up) && k.renewing == nil { // else it is the next to be seen
				up, late = nil, nil
				if stale {
					k.sm.look()
					stale = false
				}
			}
			if up == nil {
				k.works()
			}
		}
		if h != nil {
			h.follow(nil, state.Links)
		}
		if !running && (k.sm == nil || !sim.up[f.managerCable.link] || up == nil) {
			// Not before, as every link is up in an ibsim that has just begun.
			var leave func()
			if h, leave, err = f.join(ctx, log); err != nil {
				return err
			}
			defer leave()
			k.hub = h
			if h != nil {
				h.follow(nil, state.Links)
			}
			began()
			running = true
		}
		select {
		case <-changed:
		case <-replaced:
		case <-again:
		case <-up:
		case <-k.due:
			k.due = nil
		case <-late:
			k.isLate()
		case asks := <-f.asked:
			if err := asks(k); err != nil {
				return err
			}
		case <-ended:
			if err := k.ended(!running); err != nil {
				return err
			}
		case <-sim.done:
			return cmp.Or(f.group.Err(), sim.ended())
		case <-ctx.Done():
			return f.group.Err()
		}
	}
}

func closed(c <-chan struct{}) bool {
	select {
	case <-c:
		return true
	default:
		return false
	}
}
