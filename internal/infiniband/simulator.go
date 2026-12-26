// SPDX-License-Identifier: Apache-2.0

package infiniband

import (
	"errors"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"syscall"
	"time"

	"github.com/sineferro/flightpath/fabric"
)

// simulator is ibsim, and the links that it has.
type simulator struct {
	*program
	console  console
	stdin    io.Closer
	topology *topology
	up       map[int]bool // by the number of the site's link
}

// startSimulator gives an ibsim that has every link up.
func (f *Fabric) startSimulator() (s *simulator, err error) {
	path := filepath.Join(f.Dir, "ibsim.net")
	if err := os.WriteFile(path, f.topology.file(f.Speed), 0o600); err != nil {
		return nil, err
	}
	l, err := newLog(filepath.Join(f.Dir, "ibsim.log"), f.group)
	if err != nil {
		return nil, err
	}
	out, stdout, err := os.Pipe()
	if err != nil {
		l.file.Close()
		return nil, err
	}
	defer stdout.Close()
	defer func() {
		if s == nil {
			out.Close()
			l.file.Close()
		}
	}()
	cmd := exec.Command(f.Ibsim, "-s", path) //nolint:gosec // to run it is the point
	cmd.Env = append(environ(), "IBSIM_SOCKNAME="+f.socket, "IBSIM_TABLES="+f.tablesFile())
	cmd.Stdout = stdout
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	p, err := run(cmd, l)
	if err != nil {
		return nil, err
	}
	stdout.Close()
	s = &simulator{program: p, console: console{in: in, out: out, limit: answerIn}, stdin: in,
		topology: f.topology, up: map[int]bool{}}
	for _, c := range f.topology.cables {
		s.up[c.link] = true
	}
	places, err := s.console.ready()
	if err = s.check(err); err == nil {
		err = f.hasRoom(places)
	}
	if err != nil {
		s.close()
		return nil, err
	}
	return s, nil
}

func (s *simulator) close() {
	s.stop()
	s.stdin.Close()
	s.console.out.Close()
	s.log.file.Close()
}

// check tells an ibsim that is gone from one that does not answer.
func (s *simulator) check(err error) error {
	if errors.Is(err, errAnswer) && !errors.Is(err, os.ErrDeadlineExceeded) {
		s.stop()
		return s.ended()
	}
	return err
}

// follow moves each link that ibsim has in another state than the site, and tells whether there was one.
func (s *simulator) follow(links []fabric.Link) (moved bool, err error) {
	if !s.topology.same(links) {
		return false, errChanged
	}
	for _, up := range []bool{false, true} {
		for _, c := range s.topology.cables {
			l := links[c.link]
			if (l.Up && !l.Moved()) != up || s.up[c.link] == up {
				continue
			}
			if err := s.check(s.console.link(c.a, up)); err != nil {
				return moved, err
			}
			s.up[c.link], moved = up, true
		}
	}
	return moved, nil
}

// ports is every adapter's.
func (s *simulator) ports() ([]Port, error) {
	var all []Port
	for _, n := range s.topology.adapters() {
		p, err := s.console.port(n)
		if err != nil {
			return nil, s.check(err)
		}
		all = append(all, p)
	}
	return all, nil
}

// forget frees the places of the programs that were killed.
func (s *simulator) forget() error {
	return s.check(s.console.forget(func(pid int) bool {
		return pid < firstClient && errors.Is(syscall.Kill(pid, 0), syscall.ESRCH)
	}))
}

// attached waits until ibsim has the program as a client, or the program has ended, or all is over. ibsim ends if one is killed
// while it connects.
func (s *simulator) attached(p *program, over <-chan struct{}) error {
	for deadline := time.After(answerIn); ; {
		pids, err := s.console.clients()
		if err != nil {
			return s.check(err)
		}
		if slices.Contains(slices.Collect(maps.Values(pids)), p.cmd.Process.Pid) {
			return nil
		}
		p.cmd.Process.Signal(syscall.SIGCONT) //nolint:errcheck // one that was made to hang would never connect
		select {
		case <-p.done:
			return nil
		case <-over:
			return nil
		case <-deadline:
			return nil
		case <-time.After(time.Millisecond):
		}
	}
}
