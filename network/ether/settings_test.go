// SPDX-License-Identifier: Apache-2.0

package ether

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/sineferro/libhootl/testing/isolate"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/internal/standin"
	"github.com/sineferro/flightpath/network"
)

func TestSettings(t *testing.T) {
	c, err := Settings{Taps: []string{"a-%n/e=t%n"}, Remote: []string{"b/e"}, RemoteListen: ":1", Uplink: "s/swp1=up0",
		Seed: 3}.Config("")
	if err != nil || len(c.Taps) != 1 || len(c.Remote) != 1 || c.Listen != ":1" || c.Uplink.Tap != "up0" || c.Seed != 3 {
		t.Errorf("it is %+v, %v", c, err)
	}
	for _, c := range []struct {
		setting string
		Settings
	}{
		{"taps", Settings{Taps: []string{"a"}}}, {"sockets", Settings{Sockets: []string{"a"}}},
		{"udp", Settings{UDP: []string{"a"}}}, {"remote", Settings{Remote: []string{"a"}, RemoteListen: ":1"}},
		{"uplink", Settings{Uplink: "s"}}, {"remoteListen", Settings{RemoteListen: ":1"}},
		{"remoteListen", Settings{Remote: []string{"a/b"}}}, {"remoteListen", Settings{Spine: "h:1"}},
		{"spine", Settings{Spine: "nonsense", RemoteListen: ":1"}}, {"spine", Settings{Spine: ":1", RemoteListen: ":1"}},
		{"spine", Settings{Spine: "h:0", RemoteListen: ":1"}}, {"spine", Settings{Spine: "h:no-such-port", RemoteListen: ":1"}},
	} {
		_, err := c.Config("")
		if of, is := errors.AsType[*network.SettingError](err); !is || of.Setting != c.setting {
			t.Errorf("%+v: %v, want it of %s", c.Settings, err, c.setting)
		}
	}
}

// The paths are short, as a socket's has a limit.
func TestWhereSocketsAre(t *testing.T) {
	root := isolate.SocketDir(t)
	for _, name := range []string{"here", "of-%n", "100%", "all"} {
		if err := os.Mkdir(filepath.Join(root, name), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(filepath.Join(root, "here"))
	cables, err := fabric.NewCables(rack().Links[:1])
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ dir, path, is string }{ // of the settings, of the socket in them, and where it is
		{"100%", "%n", "100%/1"},
		{"100%", filepath.Join(root, "all/%n"), "all/1"},
		{"of-%n", filepath.Join(root, "all/%n"), "all/1"},
		{"of-%n", "x", ""},
		{"", "%n", "here/1"},
	} {
		dir := c.dir
		if dir != "" {
			dir = filepath.Join(root, dir)
		}
		config, err := Settings{Sockets: []string{"host-%n/eth0=" + c.path}}.Config(dir)
		if c.is == "" {
			if of, is := errors.AsType[*network.SettingError](err); !is || of.Setting != "sockets" {
				t.Errorf("%s in %s: %v, want it refused", c.path, c.dir, err)
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		config.Dir = filepath.Join(root, "net")
		n, err := New(network.Site{Source: cables}, config)
		if err != nil {
			t.Fatal(err)
		}
		if err := n.StartAndWait(standin.Context(t)); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(filepath.Join(root, c.is+".sw")); err != nil {
			t.Errorf("%s in %q: %v", c.path, c.dir, err)
		}
		if err := n.Close(standin.Context(t)); err != nil {
			t.Fatal(err)
		}
	}
}

// TestEachHostHasSockets is of a network that nobody told where the hosts' ports are.
func TestEachHostHasSockets(t *testing.T) {
	site := network.Site{Source: fabric.NewBoard(rack())}
	l := newLab(t, nil)
	n, err := New(site, Config{Dir: l.dir})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { n.Close(t.Context()) })
	l.net, l.dir = n, filepath.Join(l.dir, "sockets")
	l.start()
	one, two := l.host("host-1-eth0"), l.host("host-2-eth0")
	l.sendsFrom("host-1-eth0", one, "by the sockets of its own")
	l.gets(two, "by the sockets of its own")
	if _, err := New(site, Config{Dir: filepath.Join(l.dir, "%h")}); err == nil {
		t.Error("a directory was taken that reads as a pattern")
	}
}
