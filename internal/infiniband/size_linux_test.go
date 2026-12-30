// SPDX-License-Identifier: Apache-2.0

package infiniband

import (
	"context"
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
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/sineferro/libhootl/testing/await"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/internal/partition"
	"github.com/sineferro/flightpath/internal/standin"
)

var anyKey = regexp.MustCompile(`0x[0-9a-f]{4}\b`)

// keysOf is the P_Keys in the table of an adapter's port, sorted, as smpquery says.
func keysOf(ctx context.Context, f *Fabric, query, in string, n *node) ([]string, error) {
	cmd := exec.CommandContext(ctx, query, "-D", "pkeys", "0")
	cmd.Dir, cmd.Env = in, append(os.Environ(), "IBSIM_SOCKNAME="+f.socket, "LD_PRELOAD="+f.Umad2sim, "SIM_HOST="+n.id())
	out, err := cmd.Output()
	keys := slices.DeleteFunc(anyKey.FindAllString(string(out), -1), func(key string) bool { return key == "0x0000" })
	slices.Sort(keys)
	return keys, err
}

// The real OpenSM is killed, killed in the middle of a change, and then cannot run for a while.
func TestRealManagerEnds(t *testing.T) {
	c := Config{Ibsim: os.Getenv("FLIGHTPATH_IBSIM"), Umad2sim: os.Getenv("FLIGHTPATH_UMAD2SIM"),
		OpenSM: filepath.Join(t.TempDir(), "opensm"), Dir: filepath.Join(t.TempDir(), "fabric"), Speed: "NDR",
		Manager: fabric.End{Enclosure: "a", Port: "hca0"}, Adapter: adapterPorts, SwitchPort: switchPorts}
	opensm, query := os.Getenv("FLIGHTPATH_OPENSM"), os.Getenv("FLIGHTPATH_SMPQUERY")
	if c.Ibsim == "" || c.Umad2sim == "" || opensm == "" || query == "" {
		t.Skip("FLIGHTPATH_IBSIM, _UMAD2SIM, _OPENSM and _SMPQUERY name no programs to run")
	}
	is := func(program string) {
		t.Helper()
		next := c.OpenSM + ".new"
		if err := errors.Join(os.Symlink(program, next), os.Rename(next, c.OpenSM)); err != nil {
			t.Fatal(err)
		}
	}
	is(opensm)
	src := &site{changed: make(chan struct{}), read: make(chan struct{})}
	src.set(triedCables)
	f, err := New(c, src.state.Links)
	if err != nil {
		t.Fatal(err)
	}
	paused, again := make(chan time.Duration, 100), make(chan time.Time)
	f.after = func(d time.Duration) <-chan time.Time {
		if d >= upIn && d%upIn == 0 {
			return nil // nobody waits for OpenSM that long
		}
		paused <- d
		return again
	}
	ctx, cancel := context.WithTimeout(t.Context(), standin.Limit)
	defer cancel()
	partitions := partitionsOf(t, f)
	up, over := make(chan struct{}), make(chan error, 1)
	go func() {
		over <- f.Serve(ctx, src, partitions, slog.New(slog.NewTextHandler(t.Output(), nil)), func() { close(up) })
	}()
	defer func() {
		cancel()
		if err := await.Within(t, over, "its end"); err != nil {
			t.Error(err)
		}
	}()
	await.Within(t, up, "the fabric is up")
	in := t.TempDir()
	b := f.topology.nodes[slices.IndexFunc(f.topology.nodes, func(n *node) bool { return n.name == "b/hca0" })]
	bind := func(key partition.PKey) error {
		return partitions.Add(ctx, partition.Keyed{Key: key, Members: []partition.Member{{GUID: b.portGUID(), Full: true}}})
	}
	has := func(want ...string) {
		t.Helper()
		want = append(want, "0xffff")
		for {
			got, err := keysOf(ctx, f, query, in, b)
			if err == nil && slices.Equal(got, want) {
				return
			}
			if ctx.Err() != nil {
				t.Fatalf("the port has %q, %v; want %q", got, err, want)
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	kill := func() {
		t.Helper()
		out, err := exec.CommandContext(ctx, "pgrep", "-P", fmt.Sprint(os.Getpid()), "-x", "opensm").Output()
		pid, bad := strconv.Atoi(strings.TrimSpace(string(out)))
		if err = errors.Join(err, bad); err == nil {
			err = syscall.Kill(pid, syscall.SIGKILL)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	pause := func(want time.Duration) {
		t.Helper()
		if d := await.Within(t, paused, "a pause"); d != want*time.Second {
			t.Errorf("the pause is %v, want %v", d, want*time.Second)
		}
		if err := f.Managed(); !errors.Is(err, ErrManager) {
			t.Errorf("without OpenSM it says %v", err)
		}
	}
	if err := bind(1); err != nil {
		t.Fatal(err)
	}
	has("0x8001")
	kill()
	pause(1)
	has("0x8001") // which is ibsim's, and stays
	again <- time.Time{}
	if err := bind(2); err != nil {
		t.Fatal(err)
	}
	has("0x8001", "0x8002")

	release, err := partitions.Hold(ctx)
	if err != nil {
		t.Fatal(err)
	}
	bound := make(chan error, 1)
	go func() { bound <- bind(3) }()
	kill()
	pause(2)
	release()
	if err := await.Within(t, bound, "the change"); err != nil {
		t.Fatal(err)
	}
	no, err := exec.LookPath("false")
	if err != nil {
		t.Fatal(err)
	}
	is(no)
	for _, d := range []time.Duration{4, 8, 16, 30, 30} {
		again <- time.Time{}
		pause(d)
	}
	has("0x8001", "0x8002")
	is(opensm)
	again <- time.Time{}
	has("0x8001", "0x8002", "0x8003")
	for f.Managed() != nil && ctx.Err() == nil {
		time.Sleep(time.Millisecond)
	}
	if err := f.Managed(); err != nil {
		t.Error(err)
	}
}

// A fabric of 500 adapters on 32 leaves and 8 spines, on the real programs. What it takes is in the log of the test.
func TestLargeFabric(t *testing.T) {
	c := Config{Ibsim: os.Getenv("FLIGHTPATH_IBSIM"), Umad2sim: os.Getenv("FLIGHTPATH_UMAD2SIM"),
		OpenSM: os.Getenv("FLIGHTPATH_OPENSM"), Dir: filepath.Join(t.TempDir(), "fabric"), Speed: "NDR",
		Manager: fabric.End{Enclosure: "node-0", Port: "hca0"}, Adapter: adapterPorts, SwitchPort: switchPorts}
	look, query := os.Getenv("FLIGHTPATH_IBLINKINFO"), os.Getenv("FLIGHTPATH_SMPQUERY")
	if c.Ibsim == "" || c.Umad2sim == "" || c.OpenSM == "" || look == "" || query == "" {
		t.Skip("FLIGHTPATH_IBSIM, _UMAD2SIM, _OPENSM, _IBLINKINFO and _SMPQUERY name no programs to run")
	}
	const adapters, leaves, spines = 500, 32, 8
	cables := func(dark string) (all []string) {
		add := func(a, b string) {
			if dark != "" && (strings.HasPrefix(a, dark+"/") || strings.HasPrefix(b, dark+"/")) {
				b += " down"
			}
			all = append(all, a+" "+b)
		}
		for n := range adapters {
			add(fmt.Sprintf("node-%d/hca0", n), fmt.Sprintf("leaf-%d/p%d", n%leaves, n/leaves+1))
		}
		for leaf := range leaves {
			for spine := range spines {
				add(fmt.Sprintf("leaf-%d/p%d", leaf, 33+spine), fmt.Sprintf("spine-%d/p%d", spine, leaf+1))
			}
		}
		return all
	}
	src := &site{changed: make(chan struct{}), read: make(chan struct{})}
	src.set(cables(""))
	f, err := New(c, src.state.Links)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), standin.Limit)
	defer cancel()
	partitions := partitionsOf(t, f)
	up, over := make(chan struct{}), make(chan error, 1)
	began := time.Now()
	go func() { over <- f.Serve(ctx, src, partitions, quiet, func() { close(up) }) }()
	defer func() {
		cancel()
		if err := await.Within(t, over, "its end"); err != nil {
			t.Error(err)
		}
	}()
	select {
	case <-up:
	case err := <-over:
		over <- nil
		t.Fatal(err)
	}
	t.Logf("up after %v", time.Since(began))

	in := t.TempDir()
	// active waits until the ends of so many links are active, as every port of a switch shows.
	active := func(what string, ends int) {
		began := time.Now()
		for {
			cmd := exec.CommandContext(ctx, look, "-l", "--switches-only")
			cmd.Dir, cmd.Env = in, os.Environ()
			for name, value := range f.Environment() {
				cmd.Env = append(cmd.Env, name+"="+value)
			}
			out, err := cmd.Output()
			got := strings.Count(string(out), "106.25 Gbps Active/")
			if err == nil && got == ends {
				t.Logf("%s after %v", what, time.Since(began))
				return
			}
			select {
			case <-ctx.Done():
				t.Fatalf("%s: %d ends are active, %v; want %d", what, got, err, ends)
			case <-time.After(20 * time.Millisecond):
			}
		}
	}
	const all = adapters + 2*leaves*spines
	active("all links", all)
	src.set(cables("spine-1"))
	active("a spine dark", all-2*leaves)
	src.set(cables(""))
	active("a spine back", all)
	src.set(cables("leaf-1"))
	active("a leaf dark", all-16-2*spines)
	src.set(cables(""))
	active("a leaf back", all)

	began = time.Now()
	ports, err := f.Ports(ctx)
	t.Logf("%d ports are listed after %v", len(ports), time.Since(began))
	if err != nil || len(ports) != adapters || slices.ContainsFunc(ports, func(p Port) bool {
		return p.State != "Active" || !p.LinkUp || p.LID == 0
	}) {
		t.Errorf("the ports are %+v, %v", ports, err)
	}

	// have waits until each of the adapters' ports has these P_Keys and the default one, as the port itself says. The log has
	// how long a port was waited for at most, as to ask all of them takes longer than the change.
	have := func(what string, keys map[*node][]string) {
		t.Helper()
		began := time.Now()
		var mu sync.Mutex
		var waited time.Duration
		var asking sync.WaitGroup
		room := make(chan struct{}, 6) // ibsim has it for ten programs
		for n, want := range keys {
			want = slices.Sorted(slices.Values(append(want, "0xffff")))
			room <- struct{}{}
			asking.Go(func() {
				defer func() { <-room }()
				for first := true; ; first = false {
					got, err := keysOf(ctx, f, query, in, n)
					if err == nil && slices.Equal(got, want) {
						mu.Lock()
						defer mu.Unlock()
						if !first {
							waited = max(waited, time.Since(began))
						}
						return
					}
					select {
					case <-ctx.Done():
						t.Errorf("%s: %s has %q, %v; want %q", what, n.name, got, err, want)
						return
					case <-time.After(5 * time.Millisecond):
					}
				}
			})
		}
		asking.Wait()
		t.Logf("%s after %v, and %d ports are asked after %v", what, waited, len(keys), time.Since(began))
	}
	everyone, one := map[*node][]string{}, map[*node][]string{}
	job := partition.Keyed{Key: 0x10, IPoIB: true}
	for _, n := range f.topology.nodes {
		if !n.isSwitch {
			job.Members = append(job.Members, partition.Member{GUID: n.portGUID(), Full: true})
			everyone[n] = []string{"0x8010"}
			if len(one) == 0 && n != f.at() {
				one[n] = nil
			}
		}
	}
	change := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	change(partitions.Add(ctx, job))
	have("a partition of all", everyone)
	t.Logf("its file has %d bytes", len(partitions.Save()))
	var guids []partition.GUID
	for _, m := range job.Members {
		guids = append(guids, m.GUID)
	}
	change(partitions.Remove(ctx, job.Key, guids))
	have("no partition", one)
	for n := range one {
		for key := partition.PKey(1); key <= maxKeys; key++ {
			change(partitions.Add(ctx, partition.Keyed{Key: key, Members: []partition.Member{{GUID: n.portGUID()}}}))
			one[n] = append(one[n], fmt.Sprintf("0x%04x", key))
		}
	}
	have("a full table", one)

	// A snapshot may have what no change could have made. OpenSM leaves that out, and all else is in force.
	const odd = `{"format":1,"fabric":"infiniband/node-0/hca0","partitions":[
		{"key":"0x0020","members":[{"guid":"0x0000000000000001","full":true},{"guid":"0x%016x"}]}%s]}`
	var others strings.Builder
	for n := range one {
		for key := partition.PKey(0x21); key <= 0x20+2*maxKeys; key++ {
			fmt.Fprintf(&others, `,{"key":"0x%04x","members":[{"guid":"0x%016x"}]}`, key, n.portGUID())
		}
	}
	change(partitions.Restore(ctx, fmt.Appendf(nil, odd, f.at().portGUID(), others.String())))
	have("more than there is room for", map[*node][]string{f.at(): {"0x0020"}})
	for _, program := range []string{"ibsim", "opensm"} {
		out, err := exec.CommandContext(ctx, "ps", "-o", "comm=,rss=", "--ppid", fmt.Sprint(os.Getpid())).Output()
		for line := range strings.Lines(string(out)) {
			if strings.Contains(line, program) {
				t.Logf("memory in KiB: %s", strings.TrimSpace(line))
			}
		}
		if err != nil {
			t.Error(err)
		}
	}
}
