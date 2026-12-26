// SPDX-License-Identifier: Apache-2.0

package command

import (
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/sineferro/flightpath/internal/standin"
	"github.com/sineferro/flightpath/program"
)

// cards are the hosts' ends of ports, each at PATH.vm in dir.
type cards struct {
	*testing.T
	dir    string
	at     map[string]*net.UnixConn
	frames map[string]chan string
}

func newCards(t *testing.T, names ...string) *cards {
	t.Helper()
	dir, err := os.MkdirTemp("", "e") // short, for the sockets' names
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	c := &cards{T: t, dir: dir, at: map[string]*net.UnixConn{}, frames: map[string]chan string{}}
	for _, name := range names {
		vm, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: filepath.Join(dir, name+".vm"), Net: "unixgram"})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { vm.Close() })
		frames := make(chan string, 1000)
		c.at[name], c.frames[name] = vm, frames
		go func() {
			for b := make([]byte, 9999); ; {
				n, err := vm.Read(b)
				if err != nil {
					return
				}
				frames <- string(b[:n])
			}
		}()
	}
	return c
}

// told waits until a card gets a frame that has the text.
func (c *cards) told(name, text string) {
	c.Helper()
	for !strings.Contains(standin.Wait(c.T, name+" gets "+text, c.frames[name]), text) {
	}
}

// next is the text of the next frame that a card gets from another.
func (c *cards) next(name string) string {
	c.Helper()
	for {
		if f := standin.Wait(c.T, name+" gets a frame", c.frames[name]); f[12:14] == "\x08\x00" {
			return f[14:]
		}
	}
}

// send is a broadcast.
func (c *cards) send(name, text string) {
	c.Helper()
	b := []byte("\xff\xff\xff\xff\xff\xff\x52\x54\x00\x00\x00" + name[len(name)-1:] + "\x08\x00" + text)
	if _, err := c.at[name].WriteToUnix(b, &net.UnixAddr{Name: filepath.Join(c.dir, name+".sw"), Net: "unixgram"}); err != nil {
		c.Fatal(err)
	}
}

// Where nothing is said each host's port has its sockets, and one without a cable is no reason to refuse that.
func TestEthernetOfPortsWithoutACable(t *testing.T) {
	text := strings.Replace(threeHosts("mgmt", "Ethernet 25", 1), "[{plane: 1}]", "[{plane: 1}, {plane: 1}]", 1)
	d := one(t, "ethernet", "mgmt", text)
	d.start()
	if up := d.status()["valid"]; up != true {
		t.Errorf("it is valid: %v", up)
	}
}

func TestEthernet(t *testing.T) {
	const text = "apiVersion: flightpath/v0\nkind: Network\ntechnology: Ethernet 25\nlanes: 1\nadapters: [{plane: 1}]\n" +
		"hosts: {\"host-{1..3}\": {}}\nswitches: {\"mgmt-leaf-{1..2}\": {level: 1, plane: 1, ports: 9}}\n" +
		"cables: [{a: host-1/eth0, b: mgmt-leaf-1/swp1}, {a: host-2/eth0, b: mgmt-leaf-2/swp1},\n" +
		"  {a: host-3/eth0, b: mgmt-leaf-1/swp3},\n" +
		"  {a: mgmt-leaf-1/swp9, b: mgmt-leaf-2/swp9}]\n"
	c := newCards(t, "1", "2", "3")
	file := networkFile(t, "mgmt.yaml", text)
	for _, c := range []struct {
		args []string
		code program.Code
		says string
	}{
		{[]string{"--tap", "host-1/eth0"}, program.Usage, "is not ENCLOSURE/PORT=NAME"},
		{[]string{"--tap", "host-2/eth0=no-tap"}, stopped, "host-2/eth0: "},
		{[]string{"--tap", "host-%n/eth0=no-tap%n", "--sockets", "host-3/eth%c=x"}, stopped, "host-1/eth0: "},
		{[]string{"--fresh", "--sockets", "host-*/eth0=x"}, program.Usage, "host-*/eth0 is no host's port"},
		{[]string{"--fresh", "--sockets", "nobody/eth0=x"}, program.Usage,
			"nobody/eth0 is no host's port that has a cable in " + file},
		{[]string{"--sockets", "host-1/eth0=x", "--remote", "host-9/eth0", "--remote-listen", "127.0.0.1:0"}, program.Usage,
			"host-9/eth0 is no host's port that has a cable in " + file},
		{[]string{"--udp", "host-%n/eth1=127.0.0.1:1", "--tap", "mgmt-leaf-1/swp1=x"}, program.Usage,
			"mgmt-leaf-1/swp1 is no host's port"},
		{[]string{"--remote", "nobody-%n/eth%c", "--remote-listen", "127.0.0.1:0"}, program.Usage,
			"nobody-%n/eth%c is no host's port"},
		{[]string{"--uplink", "mgmt-leaf-1/swp8"}, program.Usage, "is not SWITCH/PORT=NAME"},
		{[]string{"--uplink", "mgmt-leaf-1/swp8=no-tap"}, stopped, "outside the site/no-tap: "},
	} {
		var refused strings.Builder
		if code := run(standin.Context(t), append([]string{"ethernet", file, "--dir", t.TempDir()}, c.args...), io.Discard,
			&refused); code != c.code || !strings.Contains(refused.String(), c.says) {
			t.Errorf("%v: %d, %q", c.args, code, refused.String())
		}
	}

	d := one(t, "ethernet", "mgmt", text, "--sockets", "host-%n/eth0="+c.dir+"/%n")
	d.start()
	if b, err := os.ReadFile(d.at["mgmt"].Neighbours); err != nil || !strings.Contains(string(b), `"mgmt-leaf-1/swp9"`) {
		t.Errorf("the neighbours are %s, %v", b, err)
	}
	c.told("1", "host-1/eth0")
	c.told("2", "mgmt-leaf-2")
	c.send("1", "over two leaves")
	c.told("2", "over two leaves")
	d.act("path", `{"path": "mgmt-leaf-1/swp9", "out": true}`)
	c.send("1", "while it is out")
	c.told("3", "while it is out") // or it may still wait in the socket when the next act is done
	d.act("link", `{"link": "host-1/eth0", "to": "mgmt-leaf-2/swp7"}`)
	c.told("1", "swp7")
	c.send("1", "at one leaf")
	if got := c.next("2"); got != "at one leaf" {
		t.Errorf("first it got %q", got)
	}
}

// A card at a pair of sockets sees the link of its port by whether it can connect. It sees that at once when an act is answered.
func TestACardSeesItsLink(t *testing.T) {
	d := drive(t, true)
	stop := d.start()
	dir := filepath.Join(filepath.Dir(d.at["mgmt"].Neighbours), "sockets")
	snapshot := filepath.Join(t.TempDir(), "snapshot")
	sees := func(what string, first, second bool) {
		t.Helper()
		for name, want := range map[string]bool{"host-1-eth0": first, "host-2-eth0": second} {
			at := &net.UnixAddr{Name: filepath.Join(dir, name+".sw"), Net: "unixgram"}
			c, err := net.DialUnix("unixgram", nil, at)
			if err == nil {
				c.Close()
			}
			if got := err == nil; got != want {
				t.Errorf("%s: %s has a link %t, %v", what, name, got, err)
			}
		}
	}
	sees("at the start", true, true)
	for _, c := range []struct {
		act, body     string
		first, second bool
	}{
		{"path", `{"path": "host-1/eth0", "out": true}`, false, true},
		{"path", `{"path": "host-1/eth0", "out": false}`, true, true},
		{"link", `{"link": "host-1/eth0", "to": "mgmt-leaf-1/swp4"}`, true, true},
		{"link", `{"link": "host-1/eth0", "loss": 1}`, true, true},
		{"fault", `{"network": "mgmt", "kind": "switch-stop", "of": "mgmt-leaf-1", "on": true}`, true, true},
		{"feed", `{"feed": "mgmt-leaf-1", "on": false}`, false, false},
		{"feed", `{"feed": "mgmt-leaf-1", "on": true}`, true, true},
		{"path", `{"path": "host-1/eth0", "out": true}`, false, true},
	} {
		d.act(c.act, c.body)
		sees(c.act+" "+c.body, c.first, c.second)
	}
	file := fmt.Sprintf(`{"file": %q}`, snapshot)
	d.does("POST", "/v0/snapshot", file)
	d.act("path", `{"path": "host-1/eth0", "out": false}`)
	d.act("path", `{"path": "host-2/eth0", "out": true}`)
	sees("other cables", true, false)
	d.does("POST", "/v0/restore", file)
	sees("those of the snapshot", false, true)
	stop()
	sees("without flightpath", false, false)
	defer d.start()()
	d.does("POST", "/v0/restore", file)
	sees("the snapshot in the next run", false, true)
}

// Beside another network the Ethernet has the hosts' ports of its own file, and no other network's.
func TestAnEthernetHasItsOwnPortsAlone(t *testing.T) {
	d := drive(t, false)
	defer d.start()()
	all, err := os.ReadDir(filepath.Join(filepath.Dir(d.at["mgmt"].Neighbours), "sockets"))
	var names []string
	for _, e := range all {
		names = append(names, e.Name())
	}
	if want := []string{"host-1-eth0.sw", "host-2-eth0.sw", "host-3-eth0.sw"}; err != nil || !slices.Equal(names, want) {
		t.Errorf("it has the sockets %q, not %q, %v", names, want, err)
	}
}

// until is a log that tells when it has a text.
type until struct {
	text  string
	begin sync.Once
	seen  chan struct{}
}

func (u *until) Write(b []byte) (int, error) {
	if strings.Contains(string(b), u.text) {
		u.begin.Do(func() { close(u.seen) })
	}
	return len(b), nil
}

func TestEthernetPorts(t *testing.T) {
	c := newCards(t, "1", "2", "3")
	text := threeHosts("mgmt", "Ethernet 25", 1)
	text = strings.Replace(text, "host-{1..3}\": {}", "host-1\": {}, \"node-{2..3}\": {}", 1)
	text = strings.Replace(text, `{a: "host-{1..3}/eth0", b: "mgmt-leaf-1/swp{1..3}"}`,
		`{a: host-1/eth0, b: mgmt-leaf-1/swp1}, {a: "node-{2..3}/eth0", b: "mgmt-leaf-1/swp{2..3}"}`, 1)
	file := networkFile(t, "mgmt.yaml", text)
	args := func(more ...string) []string {
		return append([]string{"ethernet", file, "--dir", t.TempDir(), "--sockets", "host-%n/eth0=" + c.dir + "/%n"}, more...)
	}
	rack := []string{"ethernet-ports", "--sockets", "node-2/eth0=" + c.dir + "/2", "--sockets", "node-3/eth0=" + c.dir + "/3"}
	taken, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer taken.Close()
	for _, c := range []struct {
		args []string
		code program.Code
		says string
	}{
		{args("--remote", "node-%n/eth0"), program.Usage, "[remote remote-listen]"},
		{args("--remote", "node-2/eth0=x", "--remote-listen", ":0"), program.Usage, "is not ENCLOSURE/PORT"},
		{args("--udp", "node-2/eth0"), program.Usage, "is not ENCLOSURE/PORT=NAME"},
		{args("--remote", "node-%n/eth0", "--remote-listen", taken.LocalAddr().String()), stopped, "in use"},
		{args("--udp", "node-2/eth0="+taken.LocalAddr().String()), stopped, "node-2/eth0: "},
		{rack, program.Usage, `"to" not set`},
		{append(rack[:5:5], "--to", "nowhere"), program.Usage, "--to is HOST:PORT"},
		{append(rack[:5:5], "--to", ":1"), program.Usage, "--to is HOST:PORT"},
		{append(rack[:5:5], "--to", "a:"), program.Usage, "--to is HOST:PORT"},
		{append(rack[:5:5], "--to", "a:0"), program.Usage, "--to is HOST:PORT"},
		{append(rack[:5:5], "--to", "a:zz"), program.Usage, "--to is HOST:PORT"},
		{append(rack[:5:5], "--to", "a:65536"), program.Usage, "--to is HOST:PORT"},
		{append(rack[:5:5], "--to", "a:1", "--tap", "node-%n/eth0=x"), program.Usage, "only one port"},
		{append(rack[:5:5], "--to", "a:1", "--tap", "node-2/eth0=x"), program.Usage, "node-2/eth0 is there twice"},
		{append(rack[:5:5], "--to", "a:1", "--tap", "node-4/eth0=no-tap"), stopped, "node-4/eth0: "},
	} {
		var refused strings.Builder
		if code := run(standin.Context(t), c.args, io.Discard, &refused); code != c.code ||
			!strings.Contains(refused.String(), c.says) {
			t.Errorf("%v: %d, %q", c.args, code, refused.String())
		}
	}

	d := one(t, "ethernet", "mgmt", text, args("--remote", "node-%n/eth0", "--remote-listen", "127.0.0.1:0")[4:]...)
	d.start()
	ctx, cancel := context.WithCancel(t.Context())
	joined, ports := &until{text: `joined" port=node-3/eth0`, seen: make(chan struct{})}, new(strings.Builder)
	over := make(chan program.Code, 1)
	go func() { over <- run(ctx, append(rack, "--to", d.at["mgmt"].Listen), ports, joined) }()
	standin.Wait(t, "a port is joined", joined.seen) // the last of them, as they are in the order of the command line
	c.send("1", "to the rack")
	c.told("2", "to the rack")
	c.told("3", "to the rack")
	large := strings.Repeat("large", 1800)
	c.send("2", large)
	c.told("1", large)
	c.told("3", large)
	cancel()
	if code := standin.Wait(t, "its end", over); code != 0 || ports.String() != `{"ports":["node-2/eth0","node-3/eth0"]}`+"\n" {
		t.Errorf("it ended with %d and printed %q", code, ports)
	}
}
