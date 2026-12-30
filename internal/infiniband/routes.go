// SPDX-License-Identifier: Apache-2.0

package infiniband

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/sineferro/libhootl/process/group"
)

// The dumps in the order in which OpenSM writes them, at the end of each sweep and before it says that the subnet is up.
var dumps = []string{"opensm-lfts.dump", "opensm-sl2vl.dump", "opensm-subnet.lst"}

const lfts, sl2vl, subnet = 0, 1, 2

const pathsIn = time.Minute // of saquery, from one port

// errMoved is files of two sweeps, or of a fabric that changed since. Another sweep follows.
var errMoved = errors.New("the fabric changes")

// followRoutes writes the directory routes anew after each sweep of OpenSM's that brought the subnet up.
func (f *Fabric) followRoutes(ctx context.Context, sm *log, log *slog.Logger) (stop func(), err error) {
	// What is there is another run's.
	old, _ := filepath.Glob(filepath.Join(f.Dir, "routes.[0-9]*"))  //nolint:errcheck // the pattern is one
	left, _ := filepath.Glob(filepath.Join(f.Dir, "saquery[0-9]*")) //nolint:errcheck // the same
	old = append(old, left...)
	old = append(old, filepath.Join(f.Dir, "routes"), filepath.Join(f.Dir, "routes.new"))
	for _, name := range dumps {
		old = append(old, f.keptPath(name))
	}
	for _, name := range old {
		if err := os.RemoveAll(name); err != nil {
			return nil, err
		}
	}
	ups := make(chan []byte, 1)
	var said []byte // of the routing engine, in this sweep
	sm.each = func(line []byte) {
		switch {
		case bytes.Contains(line, []byte("tables configured on all switches")), bytes.Contains(line, []byte("(after balancing)")),
			bytes.Contains(line, []byte(". lane: ")):
			said = append(append(said, line...), '\n')
		case bytes.HasSuffix(line, []byte("SUBNET UP")):
			select {
			case <-ups:
			default:
			}
			ups <- said
			said = nil
		}
	}
	ctx, cancel := context.WithCancel(ctx)
	over := make(chan struct{})
	f.group.Go(func() {
		defer close(over)
		for number := 1; ; number++ {
			select {
			case engine := <-ups:
				if err := f.writeRoutes(ctx, number, engine, log); err != nil && !errors.Is(err, errMoved) && ctx.Err() == nil {
					log.Error("the routes are not written, and those of before stay", "error", err)
				}
			case <-ctx.Done():
				return
			}
		}
	})
	return func() { cancel(); <-over }, nil
}

// writeRoutes puts a whole new directory in the place of the last one, or nothing.
func (f *Fabric) writeRoutes(ctx context.Context, number int, engine []byte, log *slog.Logger) (err error) {
	before, err := f.dumped()
	if err != nil {
		return err
	}
	files := map[string][]byte{"opensm.txt": append([]byte(f.engine()), engine...)}
	for i, name := range dumps {
		if i == sl2vl && before[sl2vl] == nil {
			continue
		}
		if files[name], err = os.ReadFile(f.keptPath(name)); err != nil {
			return err
		}
	}
	var said string
	if err := f.act(ctx, func(k *restarter) (refused, broken error) {
		said, broken = k.sim.console.ask("Dump")
		return nil, k.sim.check(broken)
	}); err != nil {
		return err
	}
	if files["ibnetdiscover.txt"], err = discovered(said, files[dumps[subnet]]); err != nil {
		return err
	}
	delete(files, dumps[subnet])

	link := filepath.Join(f.Dir, "routes")
	dir := fmt.Sprint(link, ".", number)
	last, _ := os.Readlink(link)              //nolint:errcheck // there is none at first
	all, _ := filepath.Glob(link + ".[0-9]*") //nolint:errcheck // the pattern is one
	for _, name := range append(all, link+".new") {
		if filepath.Base(name) != last { // which somebody may read, after this one is there too
			os.RemoveAll(name)
		}
	}
	defer func() {
		if err != nil {
			os.RemoveAll(dir)
		}
	}()
	if err := os.Mkdir(dir, 0o700); err != nil {
		return err
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), content, 0o600); err != nil {
			return err
		}
	}
	if f.SAQuery != "" && before[sl2vl] != nil {
		if err := f.levels(ctx, dir, files["ibnetdiscover.txt"]); err != nil && ctx.Err() == nil {
			log.Warn("the service levels are not told", "error", err)
		}
	}
	if after, err := f.dumped(); err != nil || !slices.EqualFunc(before, after, unchanged) {
		return errors.Join(errMoved, err)
	}
	return errors.Join(os.Symlink(filepath.Base(dir), link+".new"), os.Rename(link+".new", link))
}

// dumped is what the directory says of OpenSM's dumps, nil for lanes of an earlier sweep. The last is only newer than the first
// where they are of one sweep.
func (f *Fabric) dumped() ([]fs.FileInfo, error) {
	all := make([]fs.FileInfo, len(dumps))
	for i, name := range dumps {
		var err error
		if all[i], err = os.Stat(f.keptPath(name)); err != nil && i != sl2vl {
			return nil, err
		}
	}
	if all[subnet].ModTime().Before(all[lfts].ModTime()) {
		return nil, errMoved
	}
	if all[sl2vl] != nil && all[sl2vl].ModTime().Before(all[lfts].ModTime()) {
		all[sl2vl] = nil
	}
	return all, nil
}

func unchanged(a, b fs.FileInfo) bool {
	return a == nil && b == nil || a != nil && b != nil && a.ModTime().Equal(b.ModTime()) && a.Size() == b.Size()
}

var adapterLID = regexp.MustCompile(`(?m)^\[1\]\([0-9a-f]+\)\t.*# lid (\d+) lmc `)

// levels has saquery write the path records from each adapter's port in turn, as OpenSM answers too late for all at once in a
// large fabric.
func (f *Fabric) levels(ctx context.Context, dir string, topology []byte) error {
	in, err := os.MkdirTemp(f.Dir, "saquery") // where the library makes files
	if err != nil {
		return err
	}
	defer os.RemoveAll(in)
	path := filepath.Join(dir, "saquery.txt")
	out, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer out.Close()
	for _, m := range adapterLID.FindAllSubmatch(topology, -1) {
		if err := f.ask(ctx, in, out, string(m[1])); err != nil {
			return errors.Join(err, os.Remove(path))
		}
	}
	return nil
}

// ask has saquery write to out the path records from one port. On ibsim it waits for ever for an answer that is lost.
func (f *Fabric) ask(ctx context.Context, in string, out *os.File, lid string) error {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	late := f.after(pathsIn)
	f.group.Go(func() {
		select {
		case <-late:
			cancel(fmt.Errorf("saquery had no answer in %v", pathsIn))
		case <-ctx.Done():
		}
	})
	cmd := exec.CommandContext(ctx, f.SAQuery, "--slid", lid, "PR") //nolint:gosec // to run it is the point
	cmd.Dir, cmd.Env, cmd.Stdout = in, environ(), out
	for name, value := range f.Environment() {
		cmd.Env = append(cmd.Env, name+"="+value)
	}
	all, err := group.Start(cmd, group.Killed)
	if err == nil {
		err = all.Wait()
	}
	if err != nil {
		return errors.Join(context.Cause(ctx), err)
	}
	return nil
}

var (
	dumpedNode = regexp.MustCompile(`^(?:Switch|Ca) \d+ "([SH]-[0-9a-f]{16})"`)
	dumpedPort = regexp.MustCompile(`^[0-9a-f]+\t\[(\d+)\]\t("[SH]-[0-9a-f]{16}"\[\d+\])\t.*? (\d+x) +(\S+) \w+/LinkUp`)
	subnetEnd  = regexp.MustCompile(`\{ (SW|CA)\S* Ports:(\w+) SystemGUID:\w+ NodeGUID:(\w+) PortGUID:(\w+) .*? \{(.*?)\} ` +
		`LID:(\w+) PN:(\w+) \}`)

	speeds = map[string]string{"2.5G": "SDR", "5.0G": "DDR", "10.0G": "QDR", "FDR10": "FDR10", "14G": "FDR", "25G": "EDR",
		"50G": "HDR", "100G": "NDR"}
)

// discovered is what ibnetdiscover would print of the links that OpenSM has in its list of the subnet, which has not their
// rates. These are from what ibsim says of its ports. It is errMoved where ibsim has other links at the same nodes.
func discovered(said string, list []byte) ([]byte, error) {
	rates, id := map[[2]string]string{}, "" // by both ends
	for line := range strings.Lines(said) {
		if m := dumpedNode.FindStringSubmatch(line); m != nil {
			id = m[1]
		} else if m := dumpedPort.FindStringSubmatch(line); m != nil {
			if speeds[m[4]] == "" {
				return nil, fmt.Errorf("ibsim tells of an unknown speed: %q", m[4])
			}
			rates[[2]string{fmt.Sprintf("%q[%s]", id, m[1]), m[2]}] = m[3] + speeds[m[4]]
		}
	}
	var b bytes.Buffer
	known, last := map[string]bool{}, ""
	for line := range strings.Lines(string(list)) {
		ends := subnetEnd.FindAllStringSubmatch(line, -1)
		if len(ends) != 2 {
			return nil, errMoved // it is written just now
		}
		var ids, ports, names [2]string
		var numbers, lids [2]uint64
		for i, m := range ends {
			ids[i] = strconv.Quote(map[string]string{"SW": "S-", "CA": "H-"}[m[1]] + strings.ToLower(m[3]))
			numbers[i], _ = strconv.ParseUint(m[7], 16, 16)
			lids[i], _ = strconv.ParseUint(m[6], 16, 16)
			ports[i], names[i] = fmt.Sprintf("%s[%d]", ids[i], numbers[i]), m[5]
		}
		rate, up := rates[ports]
		if !up {
			return nil, errMoved
		}
		delete(rates, ports)
		if known[ids[0]] = true; last != ids[0] {
			last = ids[0]
			size, _ := strconv.ParseUint(ends[0][2], 16, 16)
			if ends[0][1] == "SW" {
				fmt.Fprintf(&b, "\nSwitch\t%d %s\t\t# %q base port 0 lid %d lmc 0\n", size, last, names[0], lids[0])
			} else {
				fmt.Fprintf(&b, "\nCa\t%d %s\t\t# %q\n", size, last, names[0])
			}
		}
		if ends[0][1] == "SW" {
			fmt.Fprintf(&b, "[%d]\t%s\t\t# %q lid %d %s\n", numbers[0], ports[1], names[1], lids[1], rate)
		} else {
			fmt.Fprintf(&b, "[%d](%s)\t%s\t\t# lid %d lmc 0 %q lid %d %s\n", numbers[0], strings.ToLower(ends[0][4]), ports[1],
				lids[0], names[1], lids[1], rate)
		}
	}
	for ends := range rates {
		if node, _, _ := strings.Cut(ends[0], "["); known[node] {
			return nil, errMoved
		}
	}
	return b.Bytes(), nil
}
