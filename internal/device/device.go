// SPDX-License-Identifier: Apache-2.0

package device

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/sineferro/libhootl/clock"
	"github.com/sineferro/libhootl/files/dirlock"
	"github.com/sineferro/libhootl/net/unixsocket"
	"github.com/sineferro/libhootl/qemu/child"
	"github.com/sineferro/libhootl/qemu/qmp"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/internal/held"
)

// MaxDevices is how many devices one Set runs at most.
const MaxDevices = 32

const (
	quitTime = 2 * time.Second // from quit to a kill
	// linkTime is the most that a cable waits for a QEMU. One goroutine follows the cables of all, so it is short.
	linkTime = 3 * time.Second
)

// State is where a device is in its life.
type State string

// The states of a device. Booting is from its start or reset until it has said File.Ready.
const (
	Off     State = "off"
	Booting State = "booting"
	Ready   State = "ready"
	Halted  State = "halted" // its guest shut down, until power is switched off and on
	Failed  State = "failed" // its QEMU is gone, until power is switched off and on
)

// Status is what is known of a device.
type Status struct {
	State       State
	Why         string // of Failed
	Late        bool   // Booting for longer than File.ReadyWithin
	Accelerator string // what QEMU says that it uses, as kvm, hvf or tcg; "" until it has greeted, or where it does not say
	Console     string // the socket of its serial port
	// Management is where its forwarded ports are reached, by their names, once its QEMU runs. It is not to be changed.
	Management map[string]fabric.Forward
}

// Config is what a Set runs.
type Config struct {
	Dir      string // a directory per device is made in it. One Set at a time has it
	Consoles string // the directory of the consoles' sockets, one by the name of each device
	Tools    Tools
	Machines []Machine // File, Enclosure and Ports of each. The Set fills the rest
	Fresh    bool      // remove the disks and begin anew
	Clock    clock.Clock
	Log      *slog.Logger
}

// Set is the devices of one network. All are off until Power says otherwise. It is an ethernet.Devices.
type Set struct {
	c       Config
	group   *held.Group
	ctx     context.Context
	dir     *dirlock.Held
	devices map[string]*device // as it is after New
	changed chan struct{}

	mu    sync.Mutex    // guards what of each device says so, and moved
	moved chan struct{} // closed and made anew as anything changes
}

type device struct {
	m       Machine
	dir     string
	console *console
	ports   []*port
	wake    chan struct{}

	links sync.Mutex // held while a card's link is set, before Set.mu

	// Set.mu guards these.
	open    []bool // the ports that have their carrier
	on      bool
	life    int
	gen     uint64             // one per change of power: what an older run says counts for nothing
	cancel  context.CancelFunc // of the run of gen
	run     *run               // that of gen once its links are set, for those that follow
	status  Status
	greeted bool   // its QEMU runs the guest
	resets  uint64 // of gen
	since   uint64 // resets as the time to be ready last began
}

// run is one QEMU.
type run struct {
	gen    uint64
	ctx    context.Context
	proc   *child.Process // nil where it could not be started
	client *qmp.Client    // nil until it has greeted
	serial serial
	ready  watchFor // serial.reading guards it
	stderr *child.Tail
	broke  chan string // why it is to be ended, said by who is not its device's goroutine
}

// New checks what is asked, makes the disks and takes the directory. It starts no QEMU. Every device ends with ctx, and
// Close frees what New took.
func New(ctx context.Context, c Config) (*Set, error) {
	c.Clock = cmp.Or(c.Clock, clock.Real())
	c.Log = cmp.Or(c.Log, slog.New(slog.DiscardHandler))
	if err := c.check(); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(c.Dir, dirPerms); err != nil {
		return nil, err
	}
	dir, err := dirlock.Lock(c.Dir)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", c.Dir, err)
	}
	s := &Set{c: c, dir: dir, devices: map[string]*device{}, changed: make(chan struct{}, 1), moved: make(chan struct{})}
	for _, m := range c.Machines {
		d := &device{m: m, dir: filepath.Join(c.Dir, m.Enclosure), open: make([]bool, len(m.Ports)),
			wake: make(chan struct{}, 1), status: Status{State: Off}}
		d.m.Accelerator = c.Tools.Accelerator
		for range m.Ports {
			d.ports = append(d.ports, newPort())
		}
		if err := prepare(ctx, c.Clock, c.Tools, d.dir, &d.m, c.Fresh); err != nil {
			dir.Close() //nolint:errcheck // the other error is what matters
			return nil, fmt.Errorf("%s: %w", m.Enclosure, err)
		}
		s.devices[m.Enclosure] = d
	}
	if err := s.listen(); err != nil {
		return nil, errors.Join(err, s.closeConsoles(), dir.Close())
	}
	s.group, s.ctx = held.New(ctx)
	s.group.After(s.ctx, func() {
		if err := s.closeConsoles(); err != nil {
			c.Log.Warn("a console's socket stays", "error", err)
		}
	})
	for _, name := range slices.Sorted(maps.Keys(s.devices)) {
		d := s.devices[name]
		s.group.Go(func() { s.tend(d) })
		s.group.Go(func() { s.attend(d.console) })
	}
	return s, nil
}

// listen makes the consoles' sockets.
func (s *Set) listen() error {
	if err := os.MkdirAll(s.c.Consoles, dirPerms); err != nil {
		return err
	}
	for name, d := range s.devices {
		console, err := listenConsole(filepath.Join(s.c.Consoles, name))
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		d.console, d.status.Console = console, console.path
	}
	return nil
}

func (s *Set) closeConsoles() error {
	var errs []error
	for _, d := range s.devices {
		if d.console != nil {
			errs = append(errs, d.console.close())
		}
	}
	return errors.Join(errs...)
}

// Check refuses what New would, but for what only the making of the disks tells. It writes nothing.
func (c Config) Check() error {
	if err := c.check(); err != nil {
		return err
	}
	for _, m := range c.Machines {
		// Whoever begins anew removes the files of the devices, and an image is not to be among them.
		images := []string{m.File.Disk.Image, m.File.Firmware}
		for _, medium := range m.File.Media {
			images = append(images, medium.Image)
		}
		if i := slices.IndexFunc(images, ownPlace); i >= 0 {
			return fmt.Errorf("%s: %s is where the files of a device are made: keep the image elsewhere", m.Enclosure, images[i])
		}
		if err := unchanged(filepath.Join(c.Dir, m.Enclosure), m.File); err != nil {
			return fmt.Errorf("%s: %w", m.Enclosure, err)
		}
	}
	return nil
}

// check bounds what would be started.
func (c *Config) check() error {
	if len(c.Machines) > MaxDevices {
		return fmt.Errorf("%d devices, and %d are the most", len(c.Machines), MaxDevices)
	}
	seen, memory := map[string]bool{}, int64(0)
	for _, m := range c.Machines {
		name := m.Enclosure
		switch {
		case seen[name]:
			return fmt.Errorf("%s is a device twice", name)
		case !filepath.IsLocal(name) || strings.ContainsRune(name, '/') || name == ".":
			return fmt.Errorf("%q cannot be the name of a directory", name)
		case len(m.Ports) > maxPorts:
			return fmt.Errorf("%s: %d ports, and %d are the most", name, len(m.Ports), maxPorts)
		case m.File.Ports.Model == "e1000" && len(m.Ports) > maxE1000:
			return fmt.Errorf("%s: %d e1000 port cards, and QEMU ends with more than %d: use virtio",
				name, len(m.Ports), maxE1000)
		}
		if at := filepath.Join(c.Consoles, name); len(at) > unixsocket.MaxPath {
			return fmt.Errorf("%s: the console's socket would be at %s, which has %d bytes, and %d are the most",
				name, at, len(at), unixsocket.MaxPath)
		}
		if err := c.Tools.Can(m.File); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		seen[name] = true
		memory += int64(m.File.Memory)
	}
	if c.Tools.Memory > 0 && memory > c.Tools.Memory {
		return fmt.Errorf("the devices have %d MiB of memory, and this computer has %d", memory>>20, c.Tools.Memory>>20)
	}
	return nil
}

// Close ends every device, and any Read of a port, and returns once no QEMU is left. Call it once.
func (s *Set) Close() error {
	s.group.End()
	s.group.Wait()
	return errors.Join(s.group.Err(), s.dir.Close()) // the consoles closed as the group ended
}

// Power says whether an enclosure has power, and which time it is that it has. QEMU is started or ended accordingly; a life
// that is another than before starts it anew. It does not wait for that.
func (s *Set) Power(enclosure string, on bool, life int) {
	d := s.devices[enclosure]
	if d == nil {
		return
	}
	if !on {
		life = 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if d.on == on && d.life == life {
		return
	}
	d.on, d.life = on, life
	d.gen++
	if d.cancel != nil {
		d.cancel()
	}
	d.run, d.greeted, d.resets, d.since = nil, false, 0, 0
	d.status = Status{State: Off, Console: d.status.Console}
	if on {
		d.status.State = Booting
	}
	s.signal(d)
}

// signal tells all who wait that d is another now. Set.mu is held.
func (s *Set) signal(d *device) {
	close(s.moved)
	s.moved = make(chan struct{})
	for _, c := range []chan struct{}{s.changed, d.wake} {
		select {
		case c <- struct{}{}:
		default:
		}
	}
}

// Status is that of an enclosure, and false where that is no device.
func (s *Set) Status(enclosure string) (Status, bool) {
	d := s.devices[enclosure]
	if d == nil {
		return Status{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return d.status, true
}

// Settle returns once the QEMU of every device with power runs its guest, which is long before that has booted, or has
// failed. It gives why the first by name did.
func (s *Set) Settle(ctx context.Context) error {
	for {
		if s.ctx.Err() != nil {
			return cmp.Or(s.group.Err(), s.ctx.Err())
		}
		moved, waiting, err := s.unsettled()
		if !waiting {
			return err
		}
		select {
		case <-moved:
		case <-ctx.Done():
			return ctx.Err()
		case <-s.ctx.Done():
			return cmp.Or(s.group.Err(), s.ctx.Err())
		}
	}
}

func (s *Set) unsettled() (moved <-chan struct{}, waiting bool, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, name := range slices.Sorted(maps.Keys(s.devices)) {
		switch d := s.devices[name]; {
		case d.on && d.status.State == Failed:
			err = cmp.Or(err, fmt.Errorf("%s: %s", name, d.status.Why))
		case d.on && !d.greeted:
			waiting = true
		}
	}
	return s.moved, waiting, err
}

// Has says whether an enclosure is a device.
func (s *Set) Has(enclosure string) bool { return s.devices[enclosure] != nil }

// Dark is why no port of an enclosure has a carrier, and "" for a device that is ready.
func (s *Set) Dark(enclosure string) string {
	status, _ := s.Status(enclosure)
	switch status.State {
	case Ready, "":
		return ""
	case Halted, Failed:
		return string(status.State)
	}
	return string(Booting)
}

// Moved is closed once Dark or Status may say something else than at the call. It is for any number of readers, and none of
// them holds the devices up.
func (s *Set) Moved() <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.moved
}

// Done is closed once the Set has ended, by itself after a panic.
func (s *Set) Done() <-chan struct{} { return s.ctx.Done() }

// Changed has a value once Dark or Status may say something else. It is for one reader.
func (s *Set) Changed() <-chan struct{} { return s.changed }

// Open gives a port its carrier and its frames. Close of what it gives takes the carrier, and ends a Read that waits.
func (s *Set) Open(e fabric.End) (io.ReadWriteCloser, error) {
	d := s.devices[e.Enclosure]
	if d == nil {
		return nil, fmt.Errorf("%s is no device", e.Enclosure)
	}
	i := slices.Index(d.m.Ports, e.Port)
	if i < 0 {
		return nil, fmt.Errorf("%s has no card for %s", e.Enclosure, e.Port)
	}
	l := &link{port: d.ports[i], over: s.ctx.Done(), closed: make(chan struct{}), unlink: func() { s.setLink(d, i, false) }}
	d.ports[i].drain() // before the link is up, so that what comes from then on arrives
	s.setLink(d, i, true)
	return l, nil
}

// setLink has a card's link up or down, now if QEMU runs its guest, and at each start. A QEMU that does not do it fails,
// and not who asked, who waits linkTime at most.
func (s *Set) setLink(d *device, i int, up bool) {
	d.links.Lock()
	defer d.links.Unlock()
	s.mu.Lock()
	d.open[i] = up
	r := d.run
	s.mu.Unlock()
	if r == nil {
		return
	}
	ctx, cancel := context.WithCancel(r.ctx)
	defer cancel()
	answered := make(chan error, 1)
	s.group.Go(func() { answered <- r.client.Run(ctx, "set_link", linkOf(i, up)) })
	limit := s.c.Clock.NewTimer(linkTime)
	defer limit.Stop()
	why := ""
	select {
	case err := <-answered:
		// A monitor that broke is seen by the device's goroutine.
		if errors.Is(err, qmp.ErrRefused) {
			why = refused("set_link")
		}
	case <-limit.C():
		why = unanswered
		s.mu.Lock()
		if d.run == r {
			d.run = nil // so that no other cable waits for it
		}
		s.mu.Unlock()
	}
	if why == "" {
		return
	}
	select {
	case r.broke <- why:
	default:
	}
}

func linkOf(i int, up bool) map[string]any {
	return map[string]any{"name": "port" + strconv.Itoa(i), "up": up}
}

func refused(command string) string { return "its QEMU refused " + command }

const unanswered = "its QEMU did not answer in time"

// tend starts and ends the QEMU of a device, as its power and its life go.
func (s *Set) tend(d *device) {
	var r *run
	var gen, since uint64
	var late clock.Timer
	defer func() {
		if r != nil {
			s.stop(d, r)
		}
	}()
	for s.ctx.Err() == nil {
		s.mu.Lock()
		now, on, state := d.gen, d.on, d.status
		began := d.since
		s.mu.Unlock()
		if now != gen {
			if r != nil {
				s.stop(d, r)
				r = nil
			}
			if late != nil {
				late.Stop()
				late = nil
			}
			gen = now
			if on {
				r = s.start(d, gen)
			}
			continue
		}
		if late != nil && (r == nil || state.State != Booting || state.Late || began != since) {
			late.Stop()
			late = nil
		}
		var lost, ended <-chan struct{}
		var broke <-chan string
		var overdue <-chan time.Time
		if r != nil {
			lost, ended, broke = r.client.Done(), r.proc.Done(), r.broke
			if late == nil && state.State == Booting && !state.Late {
				late, since = s.c.Clock.NewTimer(d.m.File.ReadyWithin.Duration), began
			}
			if late != nil {
				overdue = late.C()
			}
		}
		why := ""
		select {
		case <-d.wake:
		case why = <-broke:
		case <-lost:
			why = lostBy(r.client)
		case <-ended:
			why = lostBy(r.client)
		case <-overdue:
			s.overdue(d, gen)
		case <-s.ctx.Done():
		}
		if why != "" {
			s.fail(d, r, why, nil)
			r = nil
		}
	}
}

func lostBy(c *qmp.Client) string {
	if c.Unanswered() {
		return unanswered
	}
	return "its QEMU ended"
}

func (s *Set) overdue(d *device, gen uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if d.gen != gen || d.status.State != Booting {
		return
	}
	d.status.Late = true
	s.c.Log.Warn("a device is not ready in time", "enclosure", d.m.Enclosure, "waits for", d.m.File.Ready,
		"after", d.m.File.ReadyWithin.Duration)
	s.signal(d)
}

// fail ends a QEMU that does not do what it should, and says so, unless its power is another by now.
func (s *Set) fail(d *device, r *run, why string, cause error) {
	if r.proc != nil {
		// First, so that all of its standard error is there.
		r.proc.Finish(s.c.Clock, r.client)
	}
	s.stop(d, r)
	s.mu.Lock()
	defer s.mu.Unlock()
	if d.gen != r.gen || s.ctx.Err() != nil {
		return
	}
	d.run = nil
	d.status.State, d.status.Why, d.status.Late, d.status.Management = Failed, why, false, nil
	attrs := []any{"enclosure", d.m.Enclosure, "why", why, "stderr", string(r.stderr.Text())}
	if cause != nil {
		attrs = append(attrs, "error", cause)
	}
	s.c.Log.Error("a device failed", attrs...)
	s.signal(d)
}

// stop ends a run and all that it holds: its QEMU by quit, and after a while by a kill. It may be called again.
func (s *Set) stop(d *device, r *run) {
	s.mu.Lock()
	if d.run == r {
		d.run = nil
	}
	s.mu.Unlock()
	if r.client != nil && !r.client.Broken() {
		wait := s.c.Clock.NewTimer(quitTime)
		s.group.Go(func() { _ = r.client.Run(context.Background(), "quit", nil) })
		select {
		case <-r.proc.Done():
		case <-wait.C():
		}
		wait.Stop()
	}
	if r.proc != nil {
		r.proc.Finish(s.c.Clock, r.client)
	}
	for _, p := range d.ports {
		p.plug(nil)
	}
}

// start runs a QEMU for gen and returns it once it runs its guest, or nil where it does not and that has been said. A run
// whose power changed meanwhile is returned as it is, to be stopped.
func (s *Set) start(d *device, gen uint64) *run {
	ctx, cancel := context.WithCancel(s.ctx)
	s.mu.Lock()
	if d.gen != gen {
		s.mu.Unlock()
		cancel()
		return nil
	}
	d.cancel = cancel
	s.mu.Unlock()
	r := &run{gen: gen, ctx: ctx, ready: watchFor{text: []byte(d.m.File.Ready)}, stderr: child.NewTail(child.MaxStderr),
		broke: make(chan string, 1)}
	var files []*os.File
	for _, p := range d.ports {
		ours, theirs, err := pair()
		if err != nil {
			for _, f := range files {
				f.Close()
			}
			s.fail(d, r, "the sockets of its ports could not be made", err)
			return nil
		}
		p.plug(ours)
		files = append(files, theirs)
	}
	if err := s.spawn(d, r, files); err != nil {
		s.fail(d, r, "its QEMU could not be run", err)
		return nil
	}
	client, err := qmp.New(ctx, r.proc.Monitor, qmp.Options{Clock: s.c.Clock, Handler: func(e qmp.Event) {
		s.group.Do(func() { s.event(d, r, e) })
	}})
	switch {
	case ctx.Err() != nil:
		r.client = client
		return r
	case errors.Is(err, qmp.ErrLate):
		s.fail(d, r, "its QEMU did not greet in time", nil)
		return nil
	case err != nil:
		s.fail(d, r, "its QEMU ended before it greeted", nil)
		return nil
	}
	r.client = client
	command, err := s.begin(d, r)
	switch {
	case ctx.Err() != nil || err == nil:
		return r
	case errors.Is(err, qmp.ErrRefused):
		s.fail(d, r, refused(command), err)
	default:
		s.fail(d, r, lostBy(client), nil)
	}
	return nil
}

// spawn starts the process, with its console read from then on.
func (s *Set) spawn(d *device, r *run, files []*os.File) error {
	started := make(chan struct{})
	defer close(started)
	proc, err := child.Start(child.Command{Path: s.c.Tools.QEMU, Args: d.m.Args(), Dir: d.dir, Stderr: r.stderr, Files: files,
		Drain: func(*child.Process) {
			<-started
			s.group.Do(func() {
				buf := make([]byte, readBuffer)
				for r.serial.rc != nil && r.serial.pull(buf, func(b []byte) { s.output(d, r, b) }) {
				}
			})
		}})
	if err != nil {
		return err
	}
	r.proc = proc
	if r.serial.rc, err = proc.Console.(syscall.Conn).SyscallConn(); err == nil {
		k := newKeyboard(r.serial.rc, proc.Done())
		s.group.Go(k.pump)
		d.console.plug(k)
	}
	return err
}

// begin sets the links of a QEMU that has greeted, and lets its guest go. With an error it names the command. It does not
// hold up who plugs a cable meanwhile: what has changed is set before the run is given to them.
func (s *Set) begin(d *device, r *run) (string, error) {
	sent := slices.Repeat([]bool{true}, len(d.ports)) // as QEMU starts
	set := func(want []bool) error {
		for i, up := range want {
			if up == sent[i] {
				continue
			}
			if err := r.client.Run(r.ctx, "set_link", linkOf(i, up)); err != nil {
				return err
			}
			sent[i] = up
		}
		return nil
	}
	s.mu.Lock()
	want := slices.Clone(d.open)
	s.mu.Unlock()
	if err := set(want); err != nil {
		return "set_link", err
	}
	by, err := accelerator(r.ctx, r.client, d.m.Accelerator)
	if err != nil {
		return "query-kvm", err
	}
	forwards, err := forward(r.ctx, r.client, d.m.File.Management.Forward)
	if err != nil {
		return "a forward", err
	}
	if err := r.client.Run(r.ctx, "cont", nil); err != nil {
		return "cont", err
	}
	for {
		want, done := s.greet(d, r, sent, by, forwards)
		if done {
			return "", nil
		}
		if err := set(want); err != nil {
			return "set_link", err
		}
	}
}

// greet has a run be the device's, once its links are as the ports are, and else gives how those are.
func (s *Set) greet(d *device, r *run, sent []bool, by string, forwards map[string]fabric.Forward) ([]bool, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case d.gen != r.gen:
		return nil, true
	case !slices.Equal(d.open, sent):
		return slices.Clone(d.open), false
	}
	d.run, d.greeted = r, true
	d.status.Accelerator, d.status.Management = by, forwards
	if d.m.File.Ready == "" {
		d.status.State = Ready
	}
	s.signal(d)
	return nil, true
}

// accelerator asks QEMU what runs its guest, as choice only says what it was to try. "" is for a QEMU that does not say.
func accelerator(ctx context.Context, c *qmp.Client, choice string) (string, error) {
	var answer struct{ Enabled string }
	raw, err := c.Query(ctx, "query-accelerators", nil)
	if err == nil {
		_ = json.Unmarshal(raw, &answer) // one of another shape says nothing
		return answer.Enabled, nil
	}
	if !errors.Is(err, qmp.ErrRefused) {
		return "", err
	}
	// An older QEMU tells of KVM alone.
	var kvm struct{ Enabled *bool }
	raw, err = c.Query(ctx, "query-kvm", nil)
	switch {
	case errors.Is(err, qmp.ErrRefused):
		return "", nil
	case err != nil:
		return "", err
	}
	_ = json.Unmarshal(raw, &kvm)
	switch {
	case kvm.Enabled == nil:
		return "", nil
	case *kvm.Enabled:
		return "kvm", nil
	case strings.HasPrefix(choice, "hvf"):
		return "", nil
	}
	return "tcg", nil
}

// output takes text from the console. serial.reading is held.
func (s *Set) output(d *device, r *run, b []byte) {
	d.console.say(b)
	if !r.ready.in(b) {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if d.gen == r.gen && d.status.State == Booting {
		d.status.State, d.status.Late = Ready, false
		s.signal(d)
	}
}

// event takes what QEMU says of its guest, after all that the guest wrote before it.
func (s *Set) event(d *device, r *run, e qmp.Event) {
	var data struct {
		Guest bool `json:"guest"`
	}
	_ = json.Unmarshal(e.Data, &data) // without it the guest did nothing
	var to State
	switch {
	case e.Name == "RESET":
		to = Booting
	case e.Name == "SHUTDOWN" && data.Guest:
		to = Halted
	default:
		return
	}
	r.serial.settle(func(b []byte) { s.output(d, r, b) }, func() {
		r.ready.forget()
		s.mu.Lock()
		defer s.mu.Unlock()
		if d.gen != r.gen || d.status.State == Failed {
			return
		}
		if to == Booting {
			d.resets++
			// A device that was ready, or halted, has the whole time again, and one that never was has not.
			if d.status.State != Booting {
				d.since = d.resets
			}
			if d.greeted && d.m.File.Ready == "" {
				to = Ready
			}
		}
		d.status.State, d.status.Late = to, to == Booting && d.status.State == Booting && d.status.Late
		s.signal(d)
	})
}
