// SPDX-License-Identifier: Apache-2.0

package device

import (
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/sineferro/libhootl/qemu/child"
)

// line is a command line with an option and its value on each line.
func line(args []string) string {
	var b strings.Builder
	for i, a := range args {
		switch {
		case i == 0:
		case strings.HasPrefix(a, "-"):
			b.WriteByte('\n')
		default:
			b.WriteByte(' ')
		}
		b.WriteString(a)
	}
	return b.String()
}

func machine(t *testing.T, yaml string, ports ...string) Machine {
	t.Helper()
	f, err := Read(strings.NewReader(head + yaml))
	if err != nil {
		t.Fatal(err)
	}
	return Machine{File: f, Enclosure: "leaf-1", Ports: ports, Accelerator: "kvm:tcg", Disk: "/run/a,b/disk.qcow2",
		Vars: "/run/vars.fd", Code: "/q/code.fd"}
}

// The MAC addresses are 02 and the first five bytes of the SHA-256 of leaf-1/management, leaf-1/swp1 and leaf-1/swp2.
const macManagement, mac1, mac2 = "02:28:ff:46:e4:e7", "02:2c:45:d2:7f:ce", "02:fc:4c:9e:2a:46"

func TestCommandLine(t *testing.T) {
	both := "-machine pc,accel=kvm:tcg\n-cpu max\n"
	fixed := "-nodefaults\n-no-user-config\n-display none\n-vga std\n-no-shutdown\n-S\n-sandbox " + child.Sandbox + "\n" +
		line(child.Streams()) + "\n"
	for _, c := range []struct {
		what, file string
		ports      []string
		want       string
	}{
		{"the least", "memory: 4GiB\ndisk: {image: a}\n", []string{"swp1", "swp2"}, both + "-m 4096M\n-smp 1\n" + fixed +
			`-netdev user,id=mgmt,restrict=on
-device virtio-net-pci,netdev=mgmt,id=management,mac=` + macManagement + `,addr=0x3,romfile=
-drive if=none,id=disk,format=qcow2,file=/run/a,,b/disk.qcow2
-device virtio-blk-pci,drive=disk,addr=0x4,bootindex=1
-device pci-bridge,id=bridge0,chassis_nr=1,addr=0x10
-netdev dgram,id=p0,local.type=fd,local.str=` + strconv.Itoa(child.FilesFD) + `
-device virtio-net-pci,netdev=p0,id=port0,mac=` + mac1 + `,bus=bridge0,addr=0x1,romfile=
-netdev dgram,id=p1,local.type=fd,local.str=` + strconv.Itoa(child.FilesFD+1) + `
-device virtio-net-pci,netdev=p1,id=port1,mac=` + mac2 + `,bus=bridge0,addr=0x2,romfile=`},
		{"sata, uefi, e1000 and a cdrom", `memory: 10GiB
processors: 4
disk: {image: a, bus: sata}
firmware: uefi
ports: {model: e1000}
media: [{image: "/m/a,b.iso", as: cdrom}]
`, []string{"swp1"}, both + "-m 10240M\n-smp 4\n" + fixed + `-drive if=pflash,unit=0,format=raw,readonly=on,file=/q/code.fd
-drive if=pflash,unit=1,format=raw,file=/run/vars.fd
-netdev user,id=mgmt,restrict=on
-device e1000,netdev=mgmt,id=management,mac=` + macManagement + `,addr=0x3,romfile=
-drive if=none,id=disk,format=qcow2,file=/run/a,,b/disk.qcow2
-device ich9-ahci,id=ahci,addr=0x4
-device ide-hd,drive=disk,bus=ahci.0,bootindex=1
-drive if=none,id=media0,format=raw,readonly=on,file=/m/a,,b.iso
-device ide-cd,drive=media0,bus=ide.0,unit=0
-device pci-bridge,id=bridge0,chassis_nr=1,addr=0x10
-netdev dgram,id=p0,local.type=fd,local.str=` + strconv.Itoa(child.FilesFD) + `
-device e1000,netdev=p0,id=port0,mac=` + mac1 + `,bus=bridge0,addr=0x1,romfile=`},
		{"usb, booted first, no management, and more", `memory: 5GiB
disk: {image: a}
firmware: /fw/whole.fd
management: none
media: [{image: /m/day0.img, as: usb, boot: true}, {image: /m/b.img, as: usb}]
nested: true
arguments: [-smbios, "type=1,product=X"]
`, nil, both + "-m 5120M\n-smp 1\n" + fixed + `-bios /fw/whole.fd
-drive if=none,id=disk,format=qcow2,file=/run/a,,b/disk.qcow2
-device virtio-blk-pci,drive=disk,addr=0x4,bootindex=1
-device qemu-xhci,id=usb,addr=0x5
-drive if=none,id=media0,format=raw,readonly=on,file=/m/day0.img
-device usb-storage,drive=media0,bus=usb.0,bootindex=0
-drive if=none,id=media1,format=raw,readonly=on,file=/m/b.img
-device usb-storage,drive=media1,bus=usb.0
-smbios type=1,product=X`},
		{"an ide disk beside cdroms", "memory: 1GiB\ndisk: {image: a, bus: ide}\nmanagement: none\n" +
			"media: [{image: /a, as: cdrom, boot: true}, {image: /b, as: cdrom}]\n", nil, both + "-m 1024M\n-smp 1\n" + fixed +
			`-drive if=none,id=disk,format=qcow2,file=/run/a,,b/disk.qcow2
-device ide-hd,drive=disk,bus=ide.0,unit=0,bootindex=1
-drive if=none,id=media0,format=raw,readonly=on,file=/a
-device ide-cd,drive=media0,bus=ide.0,unit=1,bootindex=0
-drive if=none,id=media1,format=raw,readonly=on,file=/b
-device ide-cd,drive=media1,bus=ide.1,unit=0`},
	} {
		if got := line(machine(t, c.file, c.ports...).Args()); got != c.want {
			t.Errorf("%s:\n%s\nwant:\n%s", c.what, got, c.want)
		}
	}
}

// One processor has not the interrupts of many virtio cards: a file that says nothing gets 2, and one that says 1 is warned.
func TestProcessors(t *testing.T) {
	const file = "memory: 4GiB\ndisk: {image: a}\n"
	ports := func(n int) []string {
		var out []string
		for i := range n {
			out = append(out, PortName(false, i))
		}
		return out
	}
	for _, c := range []struct {
		what, file string
		ports      int
		want       int
		warned     bool
	}{
		{"few", file, 63, 1, false},
		{"many", file, 64, 2, false},
		{"many, and 1 is said", file + "processors: 1\n", 64, 1, true},
		{"few, and 1 is said", file + "processors: 1\n", 63, 1, false},
		{"many, and 2 are said", file + "processors: 2\n", 64, 2, false},
		{"many of e1000", file + "ports: {model: e1000}\n", 64, 1, false},
	} {
		m := machine(t, c.file, ports(c.ports)...)
		smp := m.Args()[slices.Index(m.Args(), "-smp")+1]
		if m.Processors() != c.want || smp != strconv.Itoa(c.want) || (m.Warning() != "") != c.warned {
			t.Errorf("%s: %d processors, -smp %s, warning %q", c.what, m.Processors(), smp, m.Warning())
		}
	}
}

// A bridge has 31 places, and the guest finds the cards in our order.
func TestManyPortsAreOnBridges(t *testing.T) {
	var ports []string
	for i := range 128 {
		ports = append(ports, PortName(false, i))
	}
	args := machine(t, "memory: 4GiB\ndisk: {image: a}\n", ports...).Args()
	has := func(part string) bool {
		return slices.ContainsFunc(args, func(a string) bool { return strings.Contains(a, part) })
	}
	for _, part := range []string{"id=port30,", "bus=bridge0,addr=0x1f,", "pci-bridge,id=bridge1,chassis_nr=2,addr=0x11",
		"pci-bridge,id=bridge4,", "id=port127,", "local.str=" + strconv.Itoa(child.FilesFD+127)} {
		if !has(part) {
			t.Errorf("there is no %s", part)
		}
	}
	if has("bridge5") || has("addr=0x20,") {
		t.Error("too many")
	}
}

func TestPortNames(t *testing.T) {
	for _, c := range []struct {
		host bool
		name string
		card int
		is   bool
	}{{false, "swp1", 0, true}, {false, "swp128", 127, true}, {true, "eth0", 0, true}, {true, "eth3", 3, true},
		{false, "swp0", 0, false}, {false, "swp129", 0, false}, {false, "eth1", 0, false}, {true, "swp1", 0, false},
		{true, "eth128", 0, false}, {false, "swp01", 0, false}, {false, "swp", 0, false}, {true, "eth-1", 0, false}} {
		card, is := Card(c.host, c.name)
		if card != c.card || is != c.is {
			t.Errorf("%t %s: %d, %t", c.host, c.name, card, is)
		}
		if c.is && PortName(c.host, c.card) != c.name {
			t.Errorf("card %d is %s", c.card, PortName(c.host, c.card))
		}
	}
}
