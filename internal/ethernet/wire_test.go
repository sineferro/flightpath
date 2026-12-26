// SPDX-License-Identifier: Apache-2.0

package ethernet

import (
	"errors"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/internal/standin"
)

func TestPatterns(t *testing.T) {
	for _, c := range []struct{ pattern, port, want string }{
		{"host-%n/eth%c=/run/%n/net%c", "host-12/eth3", "/run/12/net3"},
		{"%h/eth0=%h", "a.b/eth0", "a.b"},
		{"a.b/eth0=x=y", "a.b/eth0", "x=y"},
		{"a.b/eth0=x", "a-b/eth0", ""},
		{"host-%n/eth0=x", "host-1/eth01", ""},
		{"host-%n/eth0=x", "a-host-1/eth0", ""},
		{"host-%n/%p=x%p", "host-1/a/b", ""},
	} {
		if got := patterns(t, c.pattern)[0].of(end(c.port)); got != c.want {
			t.Errorf("%s of %s is %q, not %q", c.pattern, c.port, got, c.want)
		}
	}
	for text, want := range map[string]string{"host-1=x": "is not", "a/b": "is not", "a/b=": "is not",
		"%a/b=%c": "%c after the = alone", "host-%n/eth%n=tap%n": "%n twice in host-%n/eth%n"} {
		if _, err := ParsePattern(text); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", text, err)
		}
	}
}

func TestSockets(t *testing.T) {
	dir, err := os.MkdirTemp("", "s") // short, for the sockets' names
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "host-1-0")
	listen := func(path string) *net.UnixConn {
		t.Helper()
		l, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: path, Net: "unixgram"})
		if err != nil {
			t.Fatal(err)
		}
		return l
	}
	space := func(c *net.UnixConn, option int) (size int) {
		t.Helper()
		raw, err := c.SyscallConn()
		if err == nil {
			err = errors.Join(raw.Control(func(fd uintptr) {
				size, err = syscall.GetsockoptInt(int(fd), syscall.SOL_SOCKET, option)
			}), err)
		}
		if err != nil {
			t.Fatal(err)
		}
		return size
	}
	vm := listen(path + ".vm")
	defer vm.Close()
	listen(path + ".sw").Close() // which leaves the file, as a process that is killed does

	f := New(Config{Sockets: patterns(t, "host-%n/eth%c="+dir+"/host-%n-%c"), Taps: patterns(t, "host-9/eth0=no-such-tap")}, nil)
	c, err := f.connect(fabric.End{Enclosure: "host-1", Port: "eth0"})
	if err != nil {
		t.Fatal(err)
	}
	// A socket has room for a few short frames alone on some systems, and more than that only where it is asked for.
	asked := listen(path + ".asked")
	defer asked.Close()
	if err := errors.Join(asked.SetReadBuffer(pairSpace), asked.SetWriteBuffer(pairSpace)); err != nil {
		t.Fatal(err)
	}
	for what, option := range map[string]int{"send": syscall.SO_SNDBUF, "receive": syscall.SO_RCVBUF} {
		if got, want := space(c.(*sockets).UnixConn, option), space(asked, option); got != want {
			t.Errorf("it has %d bytes to %s, and one that asked has %d", got, what, want)
		}
	}
	read := func(from interface{ Read([]byte) (int, error) }) string {
		t.Helper()
		came := make(chan string, 1)
		go func() { b := make([]byte, 99); n, _ := from.Read(b); came <- string(b[:n]) }()
		return standin.Wait(t, "a frame", came)
	}
	if _, err := c.Write([]byte("to the host")); err != nil || read(vm) != "to the host" {
		t.Error(err)
	}
	sw := &net.UnixAddr{Name: path + ".sw", Net: "unixgram"}
	if _, err := vm.WriteToUnix([]byte("from it"), sw); err != nil || read(c) != "from it" {
		t.Error(err)
	}
	for port, want := range map[string]string{"host-1/eth0": "another process has the socket " + path + ".sw",
		"host-1/eth" + strings.Repeat("1", 104): "103 bytes at most, and this has 1", "host-9/eth0": "no-such-tap"} {
		if _, err := f.connect(end(port)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", port, err)
		}
	}
	if err := c.Close(); err != nil {
		t.Error(err)
	}
	if _, err := os.Lstat(path + ".sw"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("its socket is left: %v", err)
	}
	if err := os.WriteFile(path+".sw", nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := openSockets(path); err == nil {
		t.Error("it took the place of a file that is no socket")
	}
}
