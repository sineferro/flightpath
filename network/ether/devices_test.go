// SPDX-License-Identifier: Apache-2.0

package ether_test

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sineferro/libhootl/clock/clocktest"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/network"
	"github.com/sineferro/flightpath/network/ether"
)

// machines has a directory with QEMU's programs, which are only looked for, and the files of devices.
type machines struct {
	t   *testing.T
	dir string
}

func newMachines(t *testing.T) machines {
	t.Helper()
	m := machines{t, t.TempDir()}
	m.write("qemu", "#!/bin/sh\n", 0o700)
	m.write("qemu-img", "#!/bin/sh\n", 0o700)
	m.write("sonic.img", "QFI\xfb", 0o600)
	m.file("sonic.yaml", "")
	m.file("two.yaml", "ports: {count: 2}\n")
	m.file("huge.yaml", "memory: 64GiB\n")
	return m
}

func (m machines) write(name, text string, mode os.FileMode) {
	m.t.Helper()
	if err := os.WriteFile(filepath.Join(m.dir, name), []byte(text), mode); err != nil {
		m.t.Fatal(err)
	}
}

func (m machines) file(name, more string) {
	m.t.Helper()
	if !strings.Contains(more, "memory:") {
		more += "memory: 256MiB\n"
	}
	m.write(name, "apiVersion: flightpath/v0\nkind: Device\ndisk: {image: sonic.img}\n"+more, 0o600)
}

// cabled is a site of cables, each as "a/port b/port".
func cabled(t *testing.T, cables ...string) *fabric.Cables {
	t.Helper()
	var links []fabric.Link
	for _, c := range cables {
		var ends [2]fabric.End
		for i, text := range strings.Fields(c) {
			ends[i].Enclosure, ends[i].Port, _ = strings.Cut(text, "/")
		}
		links = append(links, fabric.Link{A: ends[0], B: ends[1], Up: true})
	}
	all, err := fabric.NewCables(links)
	if err != nil {
		t.Fatal(err)
	}
	return all
}

// open makes a network in which each of devices is ENCLOSURE=FILE.
func (m machines) open(site network.Site, change func(*ether.Config), devices ...string) (*ether.Network, error) {
	m.t.Helper()
	settings := ether.Settings{QEMU: "./qemu", Devices: map[string]string{}}
	for _, d := range devices {
		enclosure, file, _ := strings.Cut(d, "=")
		settings.Devices[enclosure] = file
	}
	c, err := settings.Config(m.dir)
	if err != nil {
		return nil, err
	}
	c.Dir = filepath.Join(m.dir, "net")
	if change != nil {
		change(&c)
	}
	return ether.New(site, c)
}

var pair = []string{"host-1/eth0 leaf-1/swp1", "host-2/eth0 leaf-2/swp1", "leaf-1/swp2 spine-1/swp1",
	"leaf-1/swp3 spine-2/swp1", "leaf-2/swp2 spine-1/swp2", "leaf-2/swp3 spine-2/swp2"}

func TestWhatTheDevicesOfANetworkWouldBe(t *testing.T) {
	t.Parallel()
	m := newMachines(t)
	n, err := m.open(network.Site{Source: cabled(t, pair...)}, nil, "spine-%n=sonic.yaml")
	if err != nil {
		t.Fatal(err)
	}
	plan := n.Plan()
	want := []string{
		"spine-1: sonic.yaml, sonic.img (qcow2), 256 MiB, 1 processors, 2 port cards, ",
		"spine-2: sonic.yaml, sonic.img (qcow2), 256 MiB, 1 processors, 2 port cards, ",
		"leaf-1, leaf-2: a loop leads through spine-1 and spine-2: these have to run a spanning tree, or route",
		"memory: 512 MiB for 2 devices",
	}
	lines := slices.DeleteFunc(slices.Clone(plan.Lines), func(l string) bool { return strings.Contains(l, "no KVM") })
	if len(lines) != len(want) || !slices.EqualFunc(lines, want, strings.HasPrefix) {
		t.Errorf("got %q", plan.Lines)
	}
	if fmt.Sprint(plan.Cards) != "map[spine-1:2 spine-2:2]" || plan.Memory != 512<<20 {
		t.Errorf("got %v and %d", plan.Cards, plan.Memory)
	}
	if _, err := os.Stat(filepath.Join(m.dir, "net", "devices")); !os.IsNotExist(err) {
		t.Errorf("to make a network writes no disk: %v", err)
	}

	// One that is all devices on a loop has no switch of flightpath's to name.
	n, err = m.open(network.Site{Source: cabled(t, "a/swp1 b/swp1", "a/swp2 b/swp2")}, nil, "%n=sonic.yaml")
	if err != nil {
		t.Fatal(err)
	}
	line := "a loop leads through a and b: these have to run a spanning tree, or route"
	if !slices.Contains(n.Plan().Lines, line) {
		t.Errorf("got %q", n.Plan().Lines)
	}
}

func TestAPlanWithManyVirtioCards(t *testing.T) {
	t.Parallel()
	m := newMachines(t)
	sonic, err := os.ReadFile(filepath.Join(m.dir, "sonic.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	for name, more := range map[string]string{"unsaid.yaml": "", "one.yaml": "processors: 1\n"} {
		text := append(slices.Clone(sonic), "ports: {count: 64}\n"+more...)
		if err := os.WriteFile(filepath.Join(m.dir, name), text, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	n, err := m.open(network.Site{Source: cabled(t, pair...)}, nil, "spine-1=unsaid.yaml", "spine-2=one.yaml")
	if err != nil {
		t.Fatal(err)
	}
	all := strings.Join(n.Plan().Lines, "\n")
	for _, want := range []string{"256 MiB, 2 processors, 64 port cards", "256 MiB, 1 processors, 64 port cards",
		"spine-2: one.yaml: processors: "} {
		if !strings.Contains(all, want) {
			t.Errorf("no %q in %q", want, all)
		}
	}
	if strings.Contains(all, "spine-1: unsaid.yaml: processors") {
		t.Error(all)
	}
}

func TestDevicesThatAreRefused(t *testing.T) {
	t.Parallel()
	m := newMachines(t)
	taps := func(c *ether.Config) {
		p, err := ether.ParsePattern("host-1/eth0=tap0")
		if err != nil {
			t.Fatal(err)
		}
		c.Taps = []ether.Pattern{p}
	}
	uplink := func(c *ether.Config) {
		c.Uplink = ether.Uplink{At: fabric.End{Enclosure: "spine-1", Port: "swp3"}, Tap: "t"}
	}
	split := func(c *ether.Config) {
		c.Split = &ether.Split{Pods: fabric.Pods{"p1": {"leaf-1"}}, Part: "p1"}
	}
	many := []string{}
	var cables []string
	for i := range ether.MaxDevices + 1 {
		cables = append(cables, fmt.Sprintf("h%d/eth0 sw/swp%d", i, i+1))
	}
	huge := []string{}
	for i := range 32 {
		huge = append(huge, fmt.Sprintf("h%d=huge.yaml", i))
	}
	many = append(many, "h%n=sonic.yaml")
	m.write("other.img", "QFI\xfb", 0o600)
	for _, c := range []struct {
		cables  []string
		change  func(*ether.Config)
		devices []string
		want    string
	}{
		{pair, nil, []string{"leaf-9=sonic.yaml"}, "leaf-9: no enclosure with a cable has that name"},
		{pair, nil, []string{"spine-1=sonic.yaml", "spine-%n=sonic.yaml"}, "spine-1 is a device twice"},
		{pair, taps, []string{"host-1=sonic.yaml"}, "host-1/eth0 is named by the ports of hosts too"},
		{pair, uplink, []string{"spine-1=sonic.yaml"}, "spine-1 has the uplink"},
		{pair, split, []string{"spine-1=sonic.yaml"}, "not for a part of a network that is split"},
		{pair, nil, []string{"leaf-1=two.yaml"}, "leaf-1/swp3 has a cable, and " + filepath.Join(m.dir, "two.yaml") +
			" has ports.count 2"},
		{[]string{"host-1/eth0 sw/eth0"}, func(c *ether.Config) {
			c.SwitchPort = func(e fabric.End) bool { return e.Enclosure == "sw" }
		}, []string{"sw=sonic.yaml"}, "sw/eth0: a device has no card of that name: those of a switch are swp1 and up"},
		{pair, nil, []string{"spine-1=none.yaml"}, filepath.Join(m.dir, "none.yaml")},
		{cables, nil, many, "33 devices, and 32 are the most"},
		{cables, nil, huge, "MiB of memory, and this computer has"},
		{pair, func(c *ether.Config) { c.QEMU = filepath.Join(m.dir, "gone") }, []string{"spine-1=sonic.yaml"},
			"there is no QEMU"},
	} {
		if c.want == "MiB of memory, and this computer has" {
			if _, err := os.Stat("/proc/meminfo"); err != nil {
				continue
			}
		}
		_, err := m.open(network.Site{Source: cabled(t, c.cables...)}, c.change, c.devices...)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%v: got %v, want %s", c.devices, err, c.want)
		}
	}
}

// A disk of an earlier run is of the image that it was made over.
func TestADiskOfAnotherImageIsRefused(t *testing.T) {
	t.Parallel()
	m := newMachines(t)
	dir := filepath.Join(m.dir, "net", "devices", "spine-1")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	m.write("net/devices/spine-1/disk.qcow2", "QFI\xfb", 0o600)
	m.write("net/devices/spine-1/base.json", `{"image":"`+filepath.Join(m.dir, "sonic.img")+`","size":9}`, 0o600)
	_, err := m.open(network.Site{Source: cabled(t, pair...)}, nil, "spine-1=sonic.yaml")
	if err == nil || !strings.Contains(err.Error(), "spine-1: the image is another") {
		t.Errorf("got %v", err)
	}
}

func TestDevicesGoByTheRealTime(t *testing.T) {
	t.Parallel()
	m := newMachines(t)
	site := network.Site{Source: cabled(t, pair...), Clock: clocktest.NewByHand(time.Unix(0, 0))}
	if _, err := m.open(site, nil, "spine-1=sonic.yaml"); err == nil || !strings.Contains(err.Error(), "the real time") {
		t.Errorf("got %v", err)
	}
	site.Clock = fabric.Real{}
	if _, err := m.open(site, nil, "spine-1=sonic.yaml"); err != nil {
		t.Error(err)
	}
}
