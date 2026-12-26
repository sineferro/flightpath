// SPDX-License-Identifier: Apache-2.0

package ether

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/internal/ethernet/tunnel"
	"github.com/sineferro/flightpath/internal/standin"
	"github.com/sineferro/flightpath/network"
)

// rack is two hosts at a leaf, and one that is on another computer.
func rack() fabric.State {
	s := fabric.State{Enclosures: map[string]fabric.Enclosure{"leaf": {Powered: true}}}
	for i, host := range []string{"host-1", "host-2", "rack-1"} {
		s.Links = append(s.Links, fabric.Link{A: fabric.End{Enclosure: host, Port: "eth0"},
			B: fabric.End{Enclosure: "leaf", Port: "swp" + string(rune('1'+i))}, Up: true})
		s.Enclosures[host] = fabric.Enclosure{Powered: true}
	}
	return s
}

type lab struct {
	*testing.T
	net *Network
	dir string
}

func newLab(t *testing.T, log *slog.Logger) *lab {
	dir, err := os.MkdirTemp("", "e") // short, for the sockets' names
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	hosts, err := ParsePattern("host-%n/eth0=" + dir + "/%n")
	if err != nil {
		t.Fatal(err)
	}
	remote, err := ParseRemote("rack-%n/eth0")
	if err != nil {
		t.Fatal(err)
	}
	n, err := New(network.Site{Source: fabric.NewBoard(rack()), Log: log}, Config{Dir: filepath.Join(dir, "ether"),
		Sockets: []Pattern{hosts}, Remote: []Pattern{remote}, Listen: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { n.Close(context.Background()) })
	return &lab{t, n, dir}
}

func (l *lab) until(want network.Phase) network.Status {
	l.Helper()
	for {
		s, changed := l.net.Status()
		if s.Phase == want {
			return s
		}
		if s.Phase == network.Failed {
			l.Fatal(s.Err)
		}
		standin.Wait(l, "it is "+string(want), changed)
	}
}

func (l *lab) start() {
	l.Helper()
	for err := l.net.Start(); err != nil; err = l.net.Start() {
		if err != network.ErrEnding {
			l.Fatal(err)
		}
	}
	l.until(network.Up)
}

func (l *lab) host(name string) *net.UnixConn {
	l.Helper()
	c, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: filepath.Join(l.dir, name+".vm"), Net: "unixgram"})
	if err != nil {
		l.Fatal(err)
	}
	l.Cleanup(func() { c.Close() })
	return c
}

// passes sends a broadcast from one host, and waits until the other has it.
func (l *lab) passes(from, to *net.UnixConn, text string) {
	l.Helper()
	l.sends(from, text)
	l.gets(to, text)
}

func (l *lab) sends(from *net.UnixConn, text string) { l.Helper(); l.sendsFrom("1", from, text) }

func (l *lab) sendsFrom(name string, from *net.UnixConn, text string) {
	l.Helper()
	frame := []byte("\xff\xff\xff\xff\xff\xff\x52\x54\x00\x00\x00\x01\x88\xb5" + text)
	if _, err := from.WriteToUnix(frame, &net.UnixAddr{Name: filepath.Join(l.dir, name+".sw"), Net: "unixgram"}); err != nil {
		l.Fatal(err)
	}
}

func (l *lab) gets(to *net.UnixConn, text string) {
	l.Helper()
	got := make(chan string)
	go func() {
		for b := make([]byte, 9999); ; {
			n, err := to.Read(b)
			if err != nil || strings.HasSuffix(string(b[:n]), text) {
				close(got)
				return
			} else if strings.Contains(string(b[:n]), "lost") {
				l.Error("what was to be lost has arrived")
			}
		}
	}()
	standin.Wait(l, text, got)
}

// panics is a log that does so at a text, as any code may that is called from a goroutine of the network's.
type panics struct {
	slog.Handler
	at string
}

func (panics) Enabled(context.Context, slog.Level) bool { return true }

func (p panics) Handle(_ context.Context, r slog.Record) error {
	if strings.Contains(r.Message, p.at) {
		panic(p.at)
	}
	return nil
}

// It is in the goroutine that takes what comes from other computers, which has a lock then. The other network goes on, and this
// one passes frames again after a start.
func TestAPanicEndsThisNetworkAlone(t *testing.T) {
	bad, good := newLab(t, slog.New(panics{slog.DiscardHandler, "is joined"})), newLab(t, nil)
	bad.start()
	good.start()
	first, second := bad.host("1"), bad.host("2")
	bad.passes(first, second, "before")
	c, err := net.Dial("udp", bad.net.Listen())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if _, err := c.Write(tunnel.SayHello("rack-1/eth0", 7)); err != nil {
		t.Fatal(err)
	}
	if s := bad.fails(); !errors.Is(s.Err, network.ErrPanic) || s.Failures != 1 {
		t.Errorf("%+v", s)
	}
	good.passes(good.host("1"), good.host("2"), "the other goes on")
	if s, _ := good.net.Status(); s.Phase != network.Up {
		t.Error("the other is", s.Phase)
	}
	bad.start()
	bad.passes(first, second, "again")
}

func (l *lab) fails() network.Status {
	l.Helper()
	for {
		s, changed := l.net.Status()
		if s.Phase == network.Failed {
			return s
		}
		standin.Wait(l, "it fails", changed)
	}
}

func TestWhatIsMissingEndsThisNetwork(t *testing.T) {
	l := newLab(t, nil)
	taken := filepath.Join(l.dir, "1.sw")
	c, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: taken, Net: "unixgram"})
	if err != nil {
		t.Fatal(err)
	}
	if err := l.net.Start(); err != nil {
		t.Fatal(err)
	}
	if s := l.fails(); !strings.Contains(s.Err.Error(), "host-1/eth0: another process has the socket") {
		t.Error(s.Err)
	}
	c.Close()
	l.start()
}

// linked asks as a network card does whose cable is a pair of sockets: whether it can connect.
func (l *lab) linked(name string) bool {
	c, err := net.DialUnix("unixgram", nil, &net.UnixAddr{Name: filepath.Join(l.dir, name+".sw"), Net: "unixgram"})
	if err == nil {
		c.Close()
	}
	return err == nil
}

func TestACardSeesItsCable(t *testing.T) {
	l := newLab(t, nil)
	l.start()
	first, second := l.host("1"), l.host("2")
	board := l.net.e.site.Source.(*fabric.Board)
	sees := func(what string, want bool) {
		t.Helper()
		if err := l.net.Settle(t.Context()); err != nil {
			t.Fatal(err)
		}
		if got := l.linked("1"); got != want || !l.linked("2") {
			t.Errorf("%s: the first card has a link %t, and the second %t", what, got, l.linked("2"))
		}
	}
	for range 10 {
		sees("the cable is in", true)
		l.passes(first, second, "to the other")
		l.passes(first, second, "and again")
		out := rack()
		out.Links[0].Up = false
		board.Set(out)
		sees("it is out", false)
		board.Set(rack())
	}
	out := rack()
	out.Links[0].Up = false
	board.Set(out)
	if err := l.net.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	if l.linked("1") || l.linked("2") {
		t.Error("a network that is down has links")
	}
	l.start()
	sees("the network was started with it out", false)
	board.Set(rack())
	sees("it is in after that", true)
	l.passes(first, second, "at the end")
}

func TestASwitchThatStops(t *testing.T) {
	l := newLab(t, nil)
	l.start()
	first, second := l.host("1"), l.host("2")
	fault := fabric.Fault{Kind: fabric.SwitchStop, Of: "leaf"}
	for _, c := range []struct {
		do   func(context.Context, fabric.Fault) error
		of   fabric.Fault
		want error
		has  []fabric.Fault
	}{
		{l.net.Fail, fabric.Fault{Kind: fabric.SwitchStop, Of: "host-1"}, fabric.ErrNoSwitch, nil},
		{l.net.Fail, fabric.Fault{Kind: fabric.ManagerCrash}, fabric.ErrKind, nil},
		{l.net.Mend, fabric.Fault{Kind: fabric.SwitchStop, Of: "no-switch"}, nil, nil},
		{l.net.Fail, fault, nil, []fabric.Fault{fault}},
		{l.net.Fail, fault, nil, []fabric.Fault{fault}},
	} {
		if err := c.do(t.Context(), c.of); err != c.want {
			t.Errorf("%v: %v, want %v", c.of, err, c.want)
		}
		if s, _ := l.net.Status(); !slices.Equal(s.Faults, c.has) {
			t.Errorf("it has %v, want %v", s.Faults, c.has)
		}
	}
	if !l.linked("1") {
		t.Error("a switch that hangs has no link")
	}
	l.sends(first, "lost")
	// The switch still hears LLDP. What is sent by a host is taken in order, so the frame before was too.
	hello := "\x01\x80\xc2\x00\x00\x0e\x52\x54\x00\x00\x00\x01\x88\xcc" +
		"\x02\x07\x04\x52\x54\x00\x00\x00\x01\x04\x02\x07x\x06\x02\x00\x78\x00\x00"
	to := &net.UnixAddr{Name: filepath.Join(l.dir, "1.sw"), Net: "unixgram"}
	if _, err := first.WriteToUnix([]byte(hello), to); err != nil {
		t.Fatal(err)
	}
	for l.net.e.now.Load().Heard()["leaf/swp1"].Port != "x" {
		if err := l.net.Settle(standin.Context(t)); err != nil {
			t.Fatal(err)
		}
	}
	dark := rack()
	dark.Enclosures["leaf"] = fabric.Enclosure{}
	if err := l.net.Mend(t.Context(), fault); err != nil {
		t.Fatal(err)
	}
	l.passes(first, second, "mended")
	if err := l.net.Fail(t.Context(), fault); err != nil {
		t.Fatal(err)
	}
	board := l.net.e.site.Source.(*fabric.Board)
	board.Set(dark)
	if err := l.net.Settle(t.Context()); err != nil {
		t.Fatal(err)
	}
	if s, _ := l.net.Status(); len(s.Faults) > 0 {
		t.Error("it stands without power, and has", s.Faults)
	}
	if err := l.net.Fail(t.Context(), fault); err != fabric.ErrNoSwitch {
		t.Error("a dark one fails with", err)
	}
	board.Set(rack())
	if err := l.net.Settle(t.Context()); err != nil {
		t.Fatal(err)
	}
	l.passes(first, second, "with new power")
}
