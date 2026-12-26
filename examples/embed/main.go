// SPDX-License-Identifier: Apache-2.0

// This program has a small Ethernet inside: two hosts, two leaves and two cables between those, given in code. It pulls a cable,
// and has a switch fail, and prints what gets through. It needs nothing from outside.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"path/filepath"
	"time"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/network"
	"github.com/sineferro/flightpath/network/ether"
)

var hostPort = fabric.End{Enclosure: "host-1", Port: "eth0"}

func site() (*fabric.Cables, error) {
	return fabric.NewCables([]fabric.Link{
		{A: hostPort, B: fabric.End{Enclosure: "leaf-1", Port: "swp1"}, Up: true},
		{A: fabric.End{Enclosure: "host-2", Port: "eth0"}, B: fabric.End{Enclosure: "leaf-2", Port: "swp1"}, Up: true},
		{A: fabric.End{Enclosure: "leaf-1", Port: "swp31"}, B: fabric.End{Enclosure: "leaf-2", Port: "swp31"}, Up: true},
		{A: fabric.End{Enclosure: "leaf-1", Port: "swp32"}, B: fabric.End{Enclosure: "leaf-2", Port: "swp32"}, Up: true},
	})
}

func main() {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if err := run(ctx, os.Stdout); err != nil {
		log.Fatal(err) //nolint:gocritic // the program is over
	}
}

func run(ctx context.Context, out io.Writer) error {
	dir, err := os.MkdirTemp("", "embed")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	hosts, err := ether.ParsePattern("host-%n/eth0=" + filepath.Join(dir, "%n"))
	if err != nil {
		return err
	}
	cables, err := site()
	if err != nil {
		return err
	}
	n, err := ether.New(network.Site{Source: cables, RestartAfter: time.Second}, ether.Config{Dir: filepath.Join(dir, "ether"),
		Sockets: []ether.Pattern{hosts}})
	if err != nil {
		return err
	}
	defer n.Close(context.Background()) //nolint:errcheck // it has no end
	if err := n.Start(); err != nil {
		return err
	}
	if err := until(ctx, n.Network, network.Up); err != nil {
		return err
	}

	// Each host is a program with a pair of sockets, as QEMU is.
	first, err := newHost(dir, 1)
	if err != nil {
		return err
	}
	defer first.Close()
	second, err := newHost(dir, 2)
	if err != nil {
		return err
	}
	defer second.Close()
	says := func(what string) { fmt.Fprintf(out, "%s: %t\n", what, reaches(first, second)) }
	plug := func(in bool) error { return errors.Join(cables.Plug(hostPort, in), n.Settle(ctx)) }

	says("all is well")
	if err := plug(false); err != nil {
		return err
	}
	says("the cable of host-1 is out")
	if err := plug(true); err != nil {
		return err
	}
	says("it is in again")
	stopped := fabric.Fault{Kind: fabric.SwitchStop, Of: "leaf-2"}
	if err := n.Fail(ctx, stopped); err != nil {
		return err
	}
	says("leaf-2 passes nothing on")
	status, _ := n.Status()
	fmt.Fprintf(out, "the network is %s, with %v\n", status.Phase, status.Faults)
	if err := n.Mend(ctx, stopped); err != nil {
		return err
	}
	says("it is mended")
	fmt.Fprintln(out, "leaf-3 cannot fail:", n.Fail(ctx, fabric.Fault{Kind: fabric.SwitchStop, Of: "leaf-3"}))
	return n.Stop(ctx)
}

// until waits for a phase, and gives the reason where the network fails.
func until(ctx context.Context, n *network.Network, want network.Phase) error {
	for {
		status, changed := n.Status()
		switch status.Phase {
		case want: // Err may still be that of an earlier failure
			return nil
		case network.Failed:
			return status.Err
		}
		select {
		case <-changed:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

type host struct {
	*net.UnixConn
	to *net.UnixAddr
}

func newHost(dir string, number int) (*host, error) {
	path := filepath.Join(dir, fmt.Sprint(number))
	c, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: path + ".vm", Net: "unixgram"})
	return &host{c, &net.UnixAddr{Name: path + ".sw", Net: "unixgram"}}, err
}

var sent byte

// reaches sends a broadcast, and says whether it arrived in a while.
func reaches(from, to *host) bool {
	sent++
	frame := append([]byte("\xff\xff\xff\xff\xff\xff\x52\x54\x00\x00\x00\x01\x88\xb5"), sent)
	if _, err := from.WriteToUnix(frame, from.to); err != nil {
		return false
	}
	to.SetReadDeadline(time.Now().Add(500 * time.Millisecond)) //nolint:errcheck // it is no closed one
	for got := make([]byte, 2048); ; {
		n, err := to.Read(got)
		if err != nil {
			return false
		}
		if string(got[:n]) == string(frame) { // else it is LLDP
			return true
		}
	}
}
