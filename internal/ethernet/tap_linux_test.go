// SPDX-License-Identifier: Apache-2.0

package ethernet

import (
	"bytes"
	"fmt"
	"net"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/sineferro/flightpath/internal/standin"
)

const inside = "FLIGHTPATH_TEST_INSIDE"

func TestUplinkIsATap(t *testing.T) {
	f := New(Config{Uplink: Uplink{Tap: "no-tap"}}, nil)
	if _, err := f.connect(f.Uplink.outside()); err == nil || err.Error() != "there is no tap no-tap" {
		t.Errorf("got %v", err)
	}
}

// The test runs itself in a network namespace of its own, where it may make taps.
func TestTap(t *testing.T) {
	if os.Getenv(inside) == "" {
		cmd := exec.CommandContext(standin.Context(t), "/proc/self/exe", "-test.run=^TestTap$", "-test.v")
		cmd.Env = append(os.Environ(), inside+"=1")
		cmd.SysProcAttr = &syscall.SysProcAttr{Cloneflags: syscall.CLONE_NEWUSER | syscall.CLONE_NEWNET,
			UidMappings: []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Getuid(), Size: 1}},
			GidMappings: []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Getgid(), Size: 1}}}
		out, err := cmd.CombinedOutput()
		if strings.Contains(string(out), "--- SKIP") || cmd.ProcessState == nil {
			t.Skipf("there are no taps here: %v\n%s", err, out)
		}
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		return
	}
	makeTap(t, "sw1", unix.IFF_TAP, true)
	makeTap(t, "sw2", unix.IFF_TAP, false)
	makeTap(t, "tun1", unix.IFF_TUN, true)
	c, err := openTap("sw1")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { c.Close() }()
	for name, want := range map[string]string{"sw1": "another process has the tap sw1", "sw2": "the tap sw2 is down",
		"sw3": "there is no tap sw3", "tun1": "tun1 is no tap of one queue", "lo": "the tap lo is down"} {
		if _, err := openTap(name); err == nil || !strings.HasPrefix(err.Error(), want) {
			t.Errorf("%s: %v", name, err)
		}
	}

	// The kernel has the other end, and the test is there by a packet socket.
	protocol := uint16(unix.ETH_P_ALL<<8&0xff00 | unix.ETH_P_ALL>>8)
	far, err := unix.Socket(unix.AF_PACKET, unix.SOCK_RAW, int(protocol))
	if err != nil {
		t.Fatal(err)
	}
	tap, err := net.InterfaceByName("sw1")
	if err != nil {
		t.Fatal(err)
	}
	at := &unix.SockaddrLinklayer{Protocol: protocol, Ifindex: tap.Index}
	if err := unix.Bind(far, at); err != nil {
		t.Fatal(err)
	}
	to, from := frame("all", "a", strings.Repeat("t", 60)), frame("all", "b", strings.Repeat("f", 60))
	if _, err := c.Write(to); err != nil {
		t.Fatal(err)
	}
	b := make([]byte, 999)
	for n := 0; !bytes.Equal(b[:n], to); {
		if n, _, err = unix.Recvfrom(far, b, 0); err != nil {
			t.Fatal(err)
		}
	}
	if err := unix.Sendto(far, from, 0, at); err != nil {
		t.Fatal(err)
	}
	for n := 0; !bytes.Equal(b[:n], from); { // the kernel says something of its own too
		if n, err = c.Read(b); err != nil {
			t.Fatal(err)
		}
	}

	carrier(t, "sw1", true)
	c.Close()
	carrier(t, "sw1", false)
	if c, err = openTap("sw1"); err != nil {
		t.Fatal(err)
	}
	carrier(t, "sw1", true)
}

// carrier waits until a tap has a carrier or has none, of which the kernel tells a moment later.
func carrier(t *testing.T, name string, want bool) {
	t.Helper()
	for ctx := standin.Context(t); ; time.Sleep(time.Millisecond) {
		tap, err := net.InterfaceByName(name)
		switch {
		case err != nil:
			t.Fatal(err)
		case tap.Flags&net.FlagRunning != 0 == want:
			return
		case ctx.Err() != nil:
			t.Fatalf("%s has a carrier: %t", name, !want)
		}
	}
}

// makeTap makes one that stays.
func makeTap(t *testing.T, name string, kind uint16, up bool) {
	t.Helper()
	fd, err := unix.Open("/dev/net/tun", unix.O_RDWR, 0)
	if err != nil {
		t.Skip(err)
	}
	defer unix.Close(fd)
	r, err := unix.NewIfreq(name)
	if err != nil {
		t.Fatal(err)
	}
	r.SetUint16(kind | unix.IFF_NO_PI)
	if err := unix.IoctlIfreq(fd, unix.TUNSETIFF, r); err != nil {
		t.Skip(err)
	}
	if err := unix.IoctlSetInt(fd, unix.TUNSETPERSIST, 1); err != nil {
		t.Fatal(err)
	}
	if up {
		r.SetUint16(unix.IFF_UP)
		s, err := unix.Socket(unix.AF_INET, unix.SOCK_DGRAM, 0)
		if err == nil {
			err = unix.IoctlIfreq(s, unix.SIOCSIFFLAGS, r)
		}
		if err != nil {
			t.Fatal(fmt.Errorf("%s up: %w", name, err))
		}
		unix.Close(s)
	}
}
