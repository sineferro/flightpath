// SPDX-License-Identifier: Apache-2.0

package infiniband

import (
	"cmp"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/sineferro/flightpath/internal/partition"
)

// What OpenSM is told to run with. They are its own defaults, said so that whoever tells of them tells the truth.
const (
	SubnetPrefix uint64 = 0xfe80000000000000
	MKey         uint64 = 0
	SMKey        uint64 = 1
	SAKey        uint64 = 1
)

// manager is OpenSM at its port of the fabric.
type manager struct {
	*program
	up    <-chan struct{} // closed once it has brought the fabric up
	began time.Time
}

// look has it go over the whole fabric, and read the partitions again. By itself it does not read them, and passes over a switch
// that tells of many changes in a few seconds. One that is not up yet would end.
func (m *manager) look() {
	m.cmd.Process.Signal(syscall.SIGHUP) //nolint:errcheck // it may have ended
}

func (f *Fabric) optionsPath() string { return filepath.Join(f.Dir, "opensm.conf") }

// writeOptions has OpenSM keep the place of a P_Key in a port's table, or give all of them new ones. One that gives new ones does
// so at each sweep, and then takes a port whose table is as before for one without a P_Key: it refuses it paths and groups.
func (f *Fabric) writeOptions(renew bool) error {
	keep := "TRUE"
	if renew {
		keep = "FALSE"
	}
	options := fmt.Appendf(nil, "keep_pkey_indexes %s\nsubnet_prefix 0x%016x\nm_key 0x%016x\nsm_key 0x%016x\nsa_key 0x%016x\n%s"+
		"qos %s\n", keep, SubnetPrefix, MKey, SMKey, SAKey, f.engine(), strings.ToUpper(strconv.FormatBool(f.QoS)))
	if f.Routes {
		// It writes its tables with the flag 0x40, and else says only later that the subnet is up.
		options = append(options, "log_flags 0x43\nforce_log_flush TRUE\n"...)
	}
	return os.WriteFile(f.optionsPath(), options, 0o600)
}

func (f *Fabric) engine() string { return "routing_engine " + cmp.Or(f.RoutingEngine, "minhop") + "\n" }

// keptPath is where OpenSM has its files.
func (f *Fabric) keptPath(name ...string) string {
	return filepath.Join(append([]string{f.Dir, "opensm"}, name...)...)
}

func (f *Fabric) startManager(l *log, renew bool) (*manager, error) {
	if err := f.writeOptions(renew); err != nil {
		return nil, err
	}
	// What it keeps of the LIDs is in kept. The library makes files in the directory that a program is in, and one that is
	// killed leaves them.
	kept, in := f.keptPath(), filepath.Join(f.Dir, "run")
	if err := os.RemoveAll(in); err != nil {
		return nil, err
	}
	for _, dir := range []string{kept, in} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, err
		}
	}
	cmd := exec.Command(f.OpenSM, //nolint:gosec // to run it is the point
		// With its GUID it can be at no other port, so never at one of this machine.
		"-g", fmt.Sprintf("0x%016x", f.at().portGUID()),
		// Else it reads what the machine has for a manager of its own.
		"-F", f.optionsPath(), "-P", f.partitionsPath(),
		"-f", "stdout")
	cmd.Dir = in
	cmd.Env = append(environ(), "OSM_CACHE_DIR="+kept, "OSM_TMP_DIR="+kept)
	for name, value := range f.Environment() {
		cmd.Env = append(cmd.Env, name+"="+value)
	}
	cmd.Stdout = l
	m := &manager{up: l.await("SUBNET UP"), began: time.Now()}
	var err error
	if m.program, err = run(cmd, l); err != nil {
		return nil, err
	}
	return m, nil
}

const (
	firstPause   = time.Second
	longestPause = 30 * time.Second

	upIn = 20 * time.Second // of OpenSM, after which it is told that the fabric is not up
)

// pauseAfter is how long OpenSM is waited with after it ran for so long and was waited with for last, 0 for not yet.
func pauseAfter(last, ran time.Duration) time.Duration {
	if last == 0 || ran > longestPause {
		return firstPause
	}
	return min(2*last, longestPause)
}

// restarter has OpenSM run again after it ended by itself.
type restarter struct {
	*Fabric
	sim   *simulator
	hub   *hub // nil without cards, and before the fabric is up
	out   *log
	log   *slog.Logger
	sm    *manager         // nil for none
	due   <-chan time.Time // when to start it again, nil where it is not waited with
	pause time.Duration    // the last one
	said  string           // why it does not run, as it was logged
	over  <-chan struct{}  // Serve is to end
	late  <-chan time.Time // when to tell that OpenSM runs and the fabric is not up
	wait  time.Duration    // until then, from its start or from the last time

	troubled bool // it was told so, and not yet that it is over

	slots    keySlots
	renewing map[partition.GUID]bool // the ports that OpenSM runs for only to give their P_Keys new places, nil for none

	faults
}

// start gives an error of OpenSM's own only where it is the first.
func (k *restarter) start(first bool) error {
	if err := k.sim.forget(); err != nil {
		return err
	}
	renewing := k.crowded()
	sm, err := k.startManager(k.out, renewing != nil)
	if err != nil {
		return k.failed(first, err, err.Error(), 0)
	}
	k.sm, k.renewing = sm, renewing
	k.wait = upIn
	k.late = k.after(k.wait)
	return nil
}

// isLate tells of an OpenSM that neither ends nor brings the fabric up, each time after twice as long.
func (k *restarter) isLate() {
	switch {
	case k.hung: // as somebody has it so
	case !k.sim.up[k.managerCable.link]:
		k.works() // as well as one can without its cable, and not sooner, as it may end at each start
	default:
		k.log.Warn("OpenSM runs and has not brought the fabric up yet, which is waited for", "log", k.out.file.Name(),
			"says", k.out.reason())
	}
	k.wait *= 2
	k.late = k.after(k.wait)
}

// crowded is the ports that OpenSM reaches, where one of them may be out of places. Else it is nil.
func (k *restarter) crowded() map[partition.GUID]bool {
	if !k.slots.crowded(nil) {
		return nil
	}
	if ports := k.topology.reached(k.at(), k.sim.up); k.slots.crowded(ports) {
		return ports
	}
	return nil
}

// renew has two OpenSMs run in turn where a port may be out of places: one that gives new ones, until it has the fabric up, and
// then one that keeps them. It stops the one that is over, and start is next.
func (k *restarter) renew() error {
	switch {
	case k.sm == nil || !closed(k.sm.up) || k.hung: // a new one would not hang
		return nil
	case k.renewing != nil:
		// A port that lost its way meanwhile may have its old table.
		now := k.topology.reached(k.at(), k.sim.up)
		maps.DeleteFunc(k.renewing, func(guid partition.GUID, _ bool) bool { return !now[guid] })
		k.slots.renewed(k.renewing)
	case k.crowded() != nil:
		k.log.Info("OpenSM is started anew twice, as a port's table of P_Keys is used up")
	default:
		return nil
	}
	return k.stop()
}

func (k *restarter) trouble(err error) {
	if k.Trouble != nil && (err != nil || k.troubled) {
		k.Trouble(err)
	}
	k.troubled = err != nil
}

// ended is for an OpenSM that did so by itself.
func (k *restarter) ended(first bool) error {
	sm := k.sm
	k.sm, k.renewing, k.hung = nil, nil, false
	// It ends where ibsim does, and that is the reason then.
	if err := k.sim.forget(); err != nil {
		return err
	}
	return k.failed(first, sm.ended(), sm.cmd.ProcessState.String(), time.Since(sm.began))
}

func (k *restarter) failed(first bool, err error, how string, ran time.Duration) error {
	if first {
		return err
	}
	k.missing.Store(true)
	k.trouble(err)
	if k.said != how {
		k.said = how
		k.log.Error("OpenSM is started again until it runs, and the fabric stays as it is", "error", err)
	}
	k.pause = pauseAfter(k.pause, ran)
	k.due = k.after(k.pause)
	return nil
}

// works is for an OpenSM that has the fabric, or that has waited for a cable for long.
func (k *restarter) works() {
	if k.missing.Swap(false) {
		k.trouble(nil)
		k.said = ""
		k.log.Info("OpenSM runs again")
	}
}

// stop is for want of power, or of places.
func (k *restarter) stop() error {
	k.due, k.pause, k.said = nil, 0, ""
	k.missing.Store(false)
	k.trouble(nil)
	if k.sm == nil {
		return nil
	}
	if err := k.sim.attached(k.sm.program, k.over); err != nil {
		return err
	}
	k.sm.stop()
	k.sm, k.renewing = nil, nil
	return k.sim.forget()
}
