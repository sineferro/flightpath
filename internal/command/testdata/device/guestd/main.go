// SPDX-License-Identifier: Apache-2.0

//go:build linux

// Command guestd runs in the guest of the test of a device. It speaks and hears LLDP at each port that it is given, says at
// the console how the ports stand in the bridge whenever that changes, and answers at the management port by TCP and by UDP.
package main

import (
	"encoding/binary"
	"fmt"
	"net"
	"os"
	"strings"
	"syscall"
	"time"
)

const lldp = 0x88cc

// htons of lldp, on a computer that is little endian, as the guest is.
const protocol = lldp>>8 | lldp&0xff<<8

func main() {
	ports := os.Args[1:]
	for _, name := range ports {
		go neighbour(name)
	}
	go banner()
	go agent()
	for said := ""; ; time.Sleep(100 * time.Millisecond) {
		is := "ports"
		for _, name := range ports {
			is += " " + name + "=" + read(name, "carrier") + "/" + read(name, "brport/state")
		}
		if is != said {
			said = is
			fmt.Println(said)
		}
	}
}

func read(port, file string) string {
	b, _ := os.ReadFile("/sys/class/net/" + port + "/" + file)
	return strings.TrimSpace(string(b))
}

func banner() {
	l, err := net.Listen("tcp4", ":22")
	must(err)
	for {
		c, err := l.Accept()
		must(err)
		_, _ = c.Write([]byte("flightpath-guest\n"))
		_ = c.Close()
	}
}

// agent answers each datagram as a device answers a question of SNMP, with the same words as the banner.
func agent() {
	c, err := net.ListenPacket("udp4", ":161")
	must(err)
	for asked := make([]byte, 64); ; {
		_, from, err := c.ReadFrom(asked)
		must(err)
		_, _ = c.WriteTo([]byte("flightpath-guest\n"), from)
	}
}

// neighbour sends what the port says of itself each second, and prints what it hears of another whenever that is new.
func neighbour(name string) {
	card, err := net.InterfaceByName(name)
	must(err)
	socket, err := syscall.Socket(syscall.AF_PACKET, syscall.SOCK_RAW, protocol)
	must(err)
	at := &syscall.SockaddrLinklayer{Protocol: protocol, Ifindex: card.Index}
	must(syscall.Bind(socket, at))
	go hear(socket, name)
	frame := []byte{0x01, 0x80, 0xc2, 0, 0, 0x0e}
	frame = append(append(frame, card.HardwareAddr...), lldp>>8, lldp&0xff)
	add := func(kind int, value ...byte) {
		frame = append(binary.BigEndian.AppendUint16(frame, uint16(kind<<9|len(value))), value...)
	}
	add(1, append([]byte{4}, card.HardwareAddr...)...) // the chassis, by a MAC
	add(2, append([]byte{5}, name...)...)              // the port, by the name of the interface
	add(3, 0, 120)
	add(5, []byte("guest")...)
	add(0)
	for ; ; time.Sleep(time.Second) {
		_ = syscall.Sendto(socket, frame, 0, at) // a port without a carrier takes none
	}
}

func hear(socket int, name string) {
	said := ""
	for b := make([]byte, 2000); ; {
		n, from, err := syscall.Recvfrom(socket, b, 0)
		if err != nil {
			continue // as when the port lost its carrier
		}
		if of, is := from.(*syscall.SockaddrLinklayer); is && of.Pkttype == syscall.PACKET_OUTGOING || n < 14 {
			continue
		}
		var system, port string
		for rest := b[14:n]; len(rest) >= 2; {
			head := binary.BigEndian.Uint16(rest)
			kind, length := head>>9, int(head&0x1ff)
			if kind == 0 || length > len(rest)-2 {
				break
			}
			value := rest[2 : 2+length]
			switch {
			case kind == 2 && length > 1:
				port = string(value[1:])
			case kind == 5:
				system = string(value)
			}
			rest = rest[2+length:]
		}
		if is := fmt.Sprintf("%s hears %s %s", name, system, port); is != said {
			said = is
			fmt.Println(said)
		}
	}
}

func must(err error) {
	if err != nil {
		fmt.Println("guestd:", err)
		os.Exit(1)
	}
}
