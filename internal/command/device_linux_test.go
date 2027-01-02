// SPDX-License-Identifier: Apache-2.0

package command

import (
	"bufio"
	"crypto/sha512"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/sineferro/libhootl/testing/await"
	"github.com/sineferro/libhootl/testing/isolate"

	"github.com/sineferro/flightpath/internal/ethernet"
)

// A small Linux guest as a switch between two of flightpath's, with a second cable to one of them:
//
//	host-1 - leaf-1 = spine-1 - leaf-2 - host-2
//
// It needs what scripts/check-device.sh fetches and builds, which make device runs it with.
func TestALinuxGuestAsADevice(t *testing.T) {
	qemu, guest := os.Getenv("FLIGHTPATH_QEMU"), os.Getenv("FLIGHTPATH_GUEST")
	if qemu == "" || guest == "" {
		t.Skip("FLIGHTPATH_QEMU and FLIGHTPATH_GUEST name no QEMU and guest; make device has both")
	}
	const network = "apiVersion: flightpath/v0\nkind: Network\ntechnology: Ethernet 25\nlanes: 1\nadapters: [{plane: 1}]\n" +
		"hosts: {\"host-{1..2}\": {}}\nswitches: {\"leaf-{1..2}\": {level: 1, plane: 1, ports: 4}, " +
		"spine-1: {level: 2, plane: 1, ports: 4}}\n" +
		"cables: [{a: host-1/eth0, b: leaf-1/swp1}, {a: host-2/eth0, b: leaf-2/swp1},\n" +
		"  {a: leaf-1/swp2, b: spine-1/swp1}, {a: leaf-2/swp2, b: spine-1/swp2}, {a: leaf-1/swp3, b: spine-1/swp3}]\n"
	c := newCards(t, "1", "2")
	dir := isolate.SocketDir(t)
	device := filepath.Join(dir, "device.yaml")
	config, disk := filepath.Join(dir, "config.img"), filepath.Join(dir, "disk.raw")
	fat(t, config, "cidata", "internal/command/testdata/device/day0")
	fat(t, disk, "data", "")
	image := sum(t, disk)
	write(t, device, fmt.Sprintf("apiVersion: flightpath/v0\nkind: Device\nmemory: 256MiB\nprocessors: 1\n"+
		"disk: {image: disk.raw, format: raw}\nmedia: [{image: config.img, as: usb}]\nready: guest ready\nreadyWithin: 10m\n"+
		"management: {forward: {ssh: 22, snmp: 161/udp}}\n"+
		"arguments: [-kernel, %q, -initrd, %q, -append, \"console=ttyS0 loglevel=3 panic=-1\"]\n",
		filepath.Join(guest, "vmlinuz"), filepath.Join(guest, "initrd.gz")))

	d := one(t, "ethernet", "mgmt", network, "--qemu", qemu, "--device", "spine-1="+device,
		"--sockets", "host-%n/eth0="+c.dir+"/%n")
	defer d.start()()
	var typed func(string)
	spine := func(s object) object { return s["enclosures"].(object)["spine-1"].(object)["device"].(object) }
	console := func() *await.Output {
		t.Helper()
		conn, err := net.Dial("unix", spine(d.status())["console"].(string))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { conn.Close() })
		said := new(await.Output)
		go func() { _, _ = io.Copy(said, conn) }()
		typed = func(command string) {
			t.Helper()
			if _, err := io.WriteString(conn, command+"\n"); err != nil {
				t.Fatal(err)
			}
		}
		return said
	}
	said := console()

	// Before the guest has booted its cables have no carrier, on both sides of it.
	d.carrier("leaf-1/swp2", "booting")
	d.carrier("leaf-2/swp2", "booting")
	c.send("1", "while it boots")
	d.stateIs("spine-1", "ready")
	t.Log("accelerator:", spine(d.status())["accelerator"])
	d.carrier("leaf-1/swp2", "")

	// Spanning tree has the second cable to leaf-1 block, so that a broadcast arrives once.
	const forwarding = "ports eth1=1/3 eth2=1/3 eth3=1/4"
	said.Next(t, forwarding)
	passes := func(from, to, text string) {
		t.Helper()
		c.send(from, text)
		if got := c.next(to); got != text {
			t.Errorf("host-%s got %.40q of %d bytes, want %.40q", to, got, len(got), text)
		}
	}
	passes("1", "2", "once")
	passes("1", "2", "and then")
	passes("2", "1", "back again")
	passes("1", "2", strings.Repeat("j", 9018-14))
	// Each switch hears the guest's own name for the port at it, which also shows that the ports are in order.
	for port, own := range map[string]string{"leaf-1/swp2": "eth1", "leaf-2/swp2": "eth2", "leaf-1/swp3": "eth3"} {
		d.until(port, "guest")
		if is := d.neighbour(port); is.Port != own {
			t.Errorf("%s hears %+v, want the port %s", port, is, own)
		}
	}
	banner := func() {
		t.Helper()
		conn, err := net.Dial("tcp", spine(d.status())["management"].(object)["ssh"].(object)["address"].(string))
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		if line, err := bufio.NewReader(conn).ReadString('\n'); line != "flightpath-guest\n" {
			t.Errorf("the management port says %q, %v", line, err)
		}
	}
	banner()
	// And by UDP, which has no greeting: it is asked again until the answer is there, as a datagram may be lost.
	agent := spine(d.status())["management"].(object)["snmp"].(object)
	if agent["protocol"] != "udp" {
		t.Errorf("%v", agent)
	}
	conn, err := net.Dial("udp", agent["address"].(string))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	answer := make([]byte, 64)
	for {
		_, err := conn.Write([]byte("?"))
		if err != nil {
			t.Fatal(err)
		}
		_ = conn.SetReadDeadline(time.Now().Add(time.Second)) //nolint:forbidigo // a socket's deadline goes by the real time
		n, err := conn.Read(answer)
		if err == nil {
			if string(answer[:n]) != "flightpath-guest\n" {
				t.Errorf("by UDP it says %q", answer[:n])
			}
			break
		}
		if t.Context().Err() != nil || !errors.Is(err, os.ErrDeadlineExceeded) {
			t.Fatal(err)
		}
	}

	// A pulled cable shows in the guest, and comes back.
	d.act("path", `{"path": "leaf-2/swp2", "out": true}`)
	said.Next(t, "ports eth1=1/3 eth2=0/0 eth3=1/4")
	typed("ip link show eth2")
	said.Next(t, "NO-CARRIER")
	d.act("path", `{"path": "leaf-2/swp2", "out": false}`)
	said.Next(t, forwarding)
	passes("1", "2", "after the cable")

	// What the guest writes is there after its power was off, and while it is off its cables are dead.
	typed("echo kept-$((40+2)) >/disk/file; sync; echo written-$((1+1))")
	said.Next(t, "written-2")
	d.act("feed", `{"feed": "spine-1", "on": false}`)
	d.stateIs("spine-1", "off")
	d.powerless("leaf-1/swp2", "spine-1")
	c.send("1", "while it is off")
	d.act("feed", `{"feed": "spine-1", "on": true}`)
	d.stateIs("spine-1", "ready")
	said.Next(t, "guest ready")
	said.Next(t, forwarding)
	passes("1", "2", "after the power")
	banner()
	typed("cat /disk/file")
	said.Next(t, "kept-42")

	// A guest that restarts itself is dark meanwhile.
	seq := d.seq()
	typed("sync; reboot -f")
	for _, value := range []string{"booting", "ready"} {
		d.awaits(seq, "the device is "+value, func(e object) bool { return e["key"] == "spine-1" && e["value"] == value })
	}
	said.Next(t, forwarding)
	passes("1", "2", "after the reboot")

	d.end(syscall.SIGTERM)
	if is := sum(t, disk); is != image {
		t.Error("the image was written to")
	}
}

// fat makes a disk with a FAT file system of a label, with a file in it or none.
func fat(t *testing.T, image, label, file string) {
	t.Helper()
	write(t, image, "")
	if err := os.Truncate(image, 4<<20); err != nil {
		t.Fatal(err)
	}
	calls := [][]string{{"mformat", "-i", image, "-v", label, "::"}}
	if file != "" {
		calls = append(calls, []string{"mcopy", "-i", image, file, "::"})
	}
	for _, c := range calls {
		if out, err := exec.Command(c[0], c[1:]...).CombinedOutput(); err != nil {
			t.Fatalf("%s: %v: %s", c[0], err, out)
		}
	}
}

func write(t *testing.T, file, text string) {
	t.Helper()
	if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func sum(t *testing.T, file string) [sha512.Size]byte {
	t.Helper()
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	return sha512.Sum512(b)
}

// awaits is after for what a guest takes long for: it waits as long as the test may run.
func (d *driven) awaits(seq int, what string, last func(object) bool) {
	d.Helper()
	for d.Context().Err() == nil {
		answer := d.does("GET", fmt.Sprintf("/v0/changes?after=%d&wait=10s", seq), "")
		if slices.ContainsFunc(answer["changes"].([]any), func(e any) bool { return last(e.(object)) }) {
			return
		}
		if deadline, has := d.Deadline(); has && time.Until(deadline) < 30*time.Second {
			d.Fatalf("there is no event of %s\n%s", what, d.log)
		}
		seq = int(answer["seq"].(float64))
	}
}

// holds waits, by the events, for the status to be as said.
func (d *driven) holds(what string, is func(object) bool) {
	d.Helper()
	for {
		s := d.status()
		if is(s) {
			return
		}
		d.awaits(int(s["seq"].(float64)), what, func(object) bool { return true })
	}
}

func (d *driven) stateIs(enclosure, state string) {
	d.Helper()
	d.holds(enclosure+" is "+state, func(s object) bool {
		device := s["enclosures"].(object)[enclosure].(object)["device"].(object)
		if device["state"] == "failed" {
			d.Fatalf("%s failed\n%s", enclosure, d.log)
		}
		return device["state"] == state
	})
}

func link(status object, name string) object {
	links := status["facts"].(object)["links"].([]any)
	return links[slices.IndexFunc(links, func(l any) bool { return l.(object)["a"] == name })].(object)
}

// carrier waits for a link to be up, with "", or down with no carrier by what is said.
func (d *driven) carrier(name, why string) {
	d.Helper()
	d.holds(name+" is by "+why, func(s object) bool {
		l := link(s, name)
		if why == "" {
			return l["up"] == true
		}
		return l["up"] == false && strings.Contains(asText(l), `"value":"`+why+`"`)
	})
}

// powerless waits for a link to be down for want of power at an enclosure.
func (d *driven) powerless(name, enclosure string) {
	d.Helper()
	d.holds(name+" has no power", func(s object) bool {
		text := asText(link(s, name))
		return strings.Contains(text, `"no-power"`) && strings.Contains(text, enclosure)
	})
}

func (d *driven) neighbour(port string) ethernet.Neighbour {
	d.Helper()
	all := map[string]ethernet.Neighbour{}
	b, err := os.ReadFile(d.at["mgmt"].Ethernet.Neighbours)
	if err != nil || json.Unmarshal(b, &all) != nil {
		d.Fatal(err)
	}
	return all[port]
}
