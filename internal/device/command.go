// SPDX-License-Identifier: Apache-2.0

package device

import (
	"crypto/sha256"
	"fmt"
	"net"
	"strconv"
	"strings"

	"github.com/sineferro/libhootl/qemu/child"
)

// Where the cards are on the root bus, so that the guest finds the management card first and then the ports in their order.
// A bridge has a place for the controller of its hot plug, and so 31 cards.
const (
	managementAt = 0x3
	diskAt       = 0x4
	usbAt        = 0x5
	bridgeAt     = 0x10
	bridgeCards  = 31
)

// Machine is one device as it is to be started.
type Machine struct {
	File        File     // of Load
	Enclosure   string   // of which the MAC addresses come
	Ports       []string // one card each, in their order. The socket of the nth is the nth of child.Command.Files
	Accelerator string   // for -machine accel=
	Disk        string   // a qcow2 file over File.Disk.Image
	Code, Vars  string   // of uefi: QEMU's code, and this device's own variables
}

// Processors is how many the guest has: what the file says, and else 1, or 2 for many virtio cards.
func (m Machine) Processors() int {
	switch {
	case m.File.Processors > 0:
		return m.File.Processors
	case m.crowded():
		return 2
	}
	return 1
}

// crowded says whether the cards need more interrupts than one processor has.
func (m Machine) crowded() bool { return m.File.Ports.Model == "virtio" && len(m.Ports) >= manyVirtio }

// Warning is what may keep the device from starting as it should, and "" for nothing.
func (m Machine) Warning() string {
	if m.crowded() && m.Processors() == 1 {
		return fmt.Sprintf("processors: with %d virtio port cards or more a guest may never be ready on 1: give it 2", manyVirtio)
	}
	return ""
}

// PortName is the name of the nth port card, from 0: a switch's are swp1 on, and a host's eth0 on.
func PortName(host bool, n int) string {
	if host {
		return "eth" + strconv.Itoa(n)
	}
	return "swp" + strconv.Itoa(n+1)
}

// Card is the port card that has a name, and false where none has it.
func Card(host bool, port string) (int, bool) {
	prefix, first := "swp", 1
	if host {
		prefix, first = "eth", 0
	}
	n, err := strconv.Atoi(strings.TrimPrefix(port, prefix))
	n -= first
	if err != nil || n < 0 || n >= maxPorts || PortName(host, n) != port {
		return 0, false
	}
	return n, true
}

// mac is the same in every run, and of a card that no maker gave out.
func mac(enclosure, port string) string {
	sum := sha256.Sum256([]byte(enclosure + "/" + port))
	return net.HardwareAddr(append([]byte{2}, sum[:5]...)).String()
}

// Args are QEMU's arguments, without its name. It starts stopped, with its monitor and its serial port as child.Streams has
// them, and does not end when its guest shuts down.
func (m Machine) Args() []string {
	f := m.File
	args := []string{"-machine", "pc,accel=" + m.Accelerator, "-cpu", "max", "-m", fmt.Sprintf("%dM", f.Memory>>20),
		"-smp", strconv.Itoa(m.Processors()), "-nodefaults", "-no-user-config", "-display", "none", "-vga", "std",
		"-no-shutdown", "-S", "-sandbox", child.Sandbox}
	args = append(args, child.Streams()...)
	device := func(parts ...string) { args = append(args, "-device", strings.Join(parts, ",")) }
	drive := func(id, format, path string, more ...string) {
		parts := append([]string{"if=none", "id=" + id, "format=" + format}, more...)
		args = append(args, "-drive", strings.Join(append(parts, "file="+child.Quote(path)), ","))
	}
	switch f.Firmware {
	case "bios":
	case "uefi":
		args = append(args, "-drive", "if=pflash,unit=0,format=raw,readonly=on,file="+child.Quote(m.Code),
			"-drive", "if=pflash,unit=1,format=raw,file="+child.Quote(m.Vars))
	default:
		args = append(args, "-bios", f.Firmware)
	}
	model := "e1000"
	if f.Ports.Model == "virtio" {
		model = "virtio-net-pci"
	}
	// No card has a boot ROM, which would ask for an address at each start.
	card := func(netdev, id, port, at string) {
		device(model, "netdev="+netdev, "id="+id, "mac="+mac(m.Enclosure, port), at, "romfile=")
	}
	addr := func(n int) string { return fmt.Sprintf("addr=0x%x", n) }
	if !f.Management.None {
		args = append(args, "-netdev", "user,id=mgmt,restrict=on")
		card("mgmt", "management", "management", addr(managementAt))
	}

	drive("disk", "qcow2", m.Disk)
	ide := 0 // of the two channels' four places
	nextIDE := func() []string {
		at := []string{"bus=ide." + strconv.Itoa(ide/2), "unit=" + strconv.Itoa(ide%2)}
		ide++
		return at
	}
	switch f.Disk.Bus {
	case "virtio":
		device("virtio-blk-pci", "drive=disk", addr(diskAt), "bootindex=1")
	case "sata":
		device("ich9-ahci", "id=ahci", addr(diskAt))
		device("ide-hd", "drive=disk", "bus=ahci.0", "bootindex=1")
	case "ide":
		device(append(append([]string{"ide-hd", "drive=disk"}, nextIDE()...), "bootindex=1")...)
	}
	usb := false
	for i, medium := range f.Media {
		id := "media" + strconv.Itoa(i)
		var parts []string
		if medium.As == "usb" {
			if !usb {
				device("qemu-xhci", "id=usb", addr(usbAt))
				usb = true
			}
			parts = []string{"usb-storage", "drive=" + id, "bus=usb.0"}
		}
		drive(id, "raw", medium.Image, "readonly=on")
		if medium.As == "cdrom" {
			parts = append([]string{"ide-cd", "drive=" + id}, nextIDE()...)
		}
		if medium.Boot {
			parts = append(parts, "bootindex=0")
		}
		device(parts...)
	}

	for i, port := range m.Ports {
		bridge := "bridge" + strconv.Itoa(i/bridgeCards)
		if i%bridgeCards == 0 {
			device("pci-bridge", "id="+bridge, "chassis_nr="+strconv.Itoa(i/bridgeCards+1), addr(bridgeAt+i/bridgeCards))
		}
		n := strconv.Itoa(i)
		args = append(args, "-netdev", "dgram,id=p"+n+",local.type=fd,local.str="+strconv.Itoa(child.FilesFD+i))
		card("p"+n, "port"+n, port, "bus="+bridge+","+addr(i%bridgeCards+1))
	}
	return append(args, f.Arguments...)
}
