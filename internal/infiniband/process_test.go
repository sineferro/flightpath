// SPDX-License-Identifier: Apache-2.0

package infiniband

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sineferro/libhootl/testing/await"

	"github.com/sineferro/flightpath/internal/held"
	"github.com/sineferro/flightpath/internal/standin"
)

func newGroup(t *testing.T) *held.Group {
	g, _ := held.New(t.Context())
	return g
}

func TestLog(t *testing.T) {
	path := filepath.Join(t.TempDir(), "log")
	l, err := newLog(path, newGroup(t))
	if err != nil {
		t.Fatal(err)
	}
	l.max = 16
	write := func(text, want string) {
		t.Helper()
		if n, err := l.Write([]byte(text)); n != len(text) || err != nil {
			t.Error(n, err)
		}
		if b, err := os.ReadFile(path); err != nil || string(b) != want {
			t.Errorf("%q, %v; want %q", b, err, want)
		}
	}
	write("SUBNET UP\n", "SUBNET UP\n")
	up := l.await("SUBNET UP")
	write("SUBN", "SUBNET UP\nSUBN")
	write("ET U", "ET U")
	if closed(up) {
		t.Error("it was seen before it was whole")
	}
	write("P\n", "ET UP\n")
	if !closed(up) {
		t.Error("it was not seen")
	}
	write("SUBNET UP\n", "ET UP\nSUBNET UP\n")
	var lines []string
	l.each = func(line []byte) { lines = append(lines, string(line)) }
	for _, text := range []string{"on", "e\ntwo\n\nthr", "ee\nfour"} {
		l.Write([]byte(text))
	}
	if got := strings.Join(lines, "|"); got != "one|two||three" {
		t.Errorf("the lines are %q", got)
	}
	next, err := newLog(path, newGroup(t))
	if err != nil {
		t.Fatal(err)
	}
	next.Write([]byte("the next run"))
	if b, err := os.ReadFile(path + ".1"); err != nil || string(b) != "ee\nfour" {
		t.Errorf("the last run's log is %q, %v", b, err)
	}
	l.file.Close()
	if n, err := l.Write([]byte("x")); n != 1 || err != nil {
		t.Error("a program would end for want of its log", n, err)
	}
}

func TestALineWithoutAnEnd(t *testing.T) {
	l, err := newLog(filepath.Join(t.TempDir(), "log"), newGroup(t))
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	l.each = func(line []byte) { lines = append(lines, string(line)) }
	longest := strings.Repeat("y", maxLine)
	l.Write([]byte("one\n" + longest + "\n"))
	for range 100 {
		l.Write([]byte(longest))
	}
	if n := cap(l.part); n > 4*maxLine {
		t.Errorf("%d bytes of a line are kept", n)
	}
	l.Write([]byte("its end\ntwo\n"))
	if !slices.Equal(lines, []string{"one", longest, "two"}) {
		t.Errorf("there are %d lines, the last %q", len(lines), lines[len(lines)-1])
	}
}

func TestReason(t *testing.T) {
	const e1, e2 = "17:00 [A] 0x01 -> bind: ERR 5422: no port", "17:00 [A] 0x01 -> main: ERR 0001: no bind"
	for name, c := range map[string]struct{ before, said, want string }{
		"nothing":                       {"", "", ""},
		"no error":                      {"", "one\nthe end\n\n", "the end"},
		"an error above the end":        {"", e1 + "\n" + e2 + "\nExiting SM\n", e2},
		"an error of the run before":    {e1 + "\n", "Exiting SM\n", "Exiting SM"},
		"nothing of this run":           {e1 + "\n", "", ""},
		"an error far above":            {"", e1 + "\n" + strings.Repeat("-\n", maxTail) + "the end\n", "the end"},
		"a line that is long":           {"", strings.Repeat("x", 2*maxSaid), strings.Repeat("x", maxSaid)},
		"a word that is part of others": {"", "1 ERRORS\nthe end", "the end"},
	} {
		l, err := newLog(filepath.Join(t.TempDir(), "log"), newGroup(t))
		if err != nil {
			t.Fatal(err)
		}
		l.Write([]byte(c.before))
		l.await("SUBNET UP")
		l.Write([]byte(c.said))
		if got := l.reason(); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

// Os/exec has a goroutine of its own for what a program writes, and what it calls there is ours.
func TestAPanicOverALineIsHeld(t *testing.T) {
	g := newGroup(t)
	l, err := newLog(filepath.Join(t.TempDir(), "log"), g)
	if err != nil {
		t.Fatal(err)
	}
	l.each = func([]byte) { panic("a line") }
	p, err := run(exec.Command("echo", "to stderr"), l)
	if err != nil {
		t.Fatal(err)
	}
	await.Within(t, p.done, "the end of the program")
	if _, err := l.Write([]byte("a line\n")); err != nil || !errors.Is(g.Err(), held.ErrPanic) {
		t.Error(err, g.Err())
	}
	if _, err := run(exec.Command("/nowhere/ibsim"), l); !errors.Is(err, fs.ErrNotExist) {
		t.Error(err)
	}
}

// A script that starts the program without exec is the parent of what has the fabric, and of what holds the log open.
func TestStopEndsWhatAProgramStarted(t *testing.T) {
	const starts = "sleep 1000 & echo $! >&2"
	for name, script := range map[string]string{"it waits": starts + "; wait", "it ended": starts} {
		t.Run(name, func(t *testing.T) {
			l, err := newLog(filepath.Join(t.TempDir(), "log"), newGroup(t))
			if err != nil {
				t.Fatal(err)
			}
			children := make(chan string, 1)
			l.each = func(line []byte) { children <- string(line) }
			held, holds, err := os.Pipe() // it reads an end once nobody has the other side
			if err != nil {
				t.Fatal(err)
			}
			defer held.Close()
			cmd := exec.Command("sh", "-c", script)
			cmd.ExtraFiles = []*os.File{holds}
			p, err := run(cmd, l)
			holds.Close()
			if err != nil {
				t.Fatal(err)
			}
			child := await.Within(t, children, "the child")
			defer func() {
				if t.Failed() {
					exec.Command("kill", child).Run()
				}
			}()
			if name == "it waits" {
				go p.stop()
			}
			await.Within(t, p.done, "the end of the program")
			held.SetReadDeadline(time.Now().Add(standin.Limit))
			if _, err := held.Read(make([]byte, 1)); !errors.Is(err, io.EOF) {
				t.Error("the child stays:", err)
			}
		})
	}
}

// One that is there and says nothing did not end, and nobody ends it for that.
func TestASimulatorThatHangs(t *testing.T) {
	l, err := newLog(filepath.Join(t.TempDir(), "log"), newGroup(t))
	if err != nil {
		t.Fatal(err)
	}
	p, err := run(exec.Command("sleep", "1000"), l)
	if err != nil {
		t.Fatal(err)
	}
	defer p.stop()
	out, in, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	defer in.Close()
	s := &simulator{program: p, console: console{in: io.Discard, out: out, limit: time.Millisecond}}
	if err := s.forget(); !errors.Is(err, os.ErrDeadlineExceeded) || closed(p.done) {
		t.Errorf("%v, and it is ended: %t", err, closed(p.done))
	}
}
