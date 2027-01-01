// SPDX-License-Identifier: Apache-2.0

package command

import (
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/sineferro/libhootl/cli/exitcode"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/internal/site"
	"github.com/sineferro/flightpath/internal/standin"
	"github.com/sineferro/flightpath/network/ib"
)

// allKnown holds what a run left in the directories of its networks to what --fresh erases. The .vm of a socket is a host's.
func allKnown(t *testing.T, run string) {
	t.Helper()
	networks, _ := os.ReadDir(run)
	for _, n := range networks {
		if !n.IsDir() {
			continue
		}
		for _, name := range under(t, filepath.Join(run, n.Name())) {
			if !wrote.MatchString(name) && !strings.HasSuffix(name, ".vm") {
				t.Errorf("--fresh does not know %s/%s", n.Name(), name)
			}
		}
	}
}

// under is all that is in a directory, by its path from there.
func under(t *testing.T, dir string) (all []string) {
	t.Helper()
	if err := fs.WalkDir(os.DirFS(dir), ".", func(name string, _ fs.DirEntry, err error) error {
		if name != "." {
			all = append(all, name)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return all
}

// plant writes a file and the directories to it.
func plant(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}
}

// Of each kind of network --fresh erases what a run that was killed left, and no file of somebody else's.
func TestFreshErasesItsOwn(t *testing.T) {
	t.Parallel()
	ibsim, opensm := standin.Programs(t)
	c := serveConfig{infiniband: ib.Settings{Ibsim: ibsim, OpenSM: opensm, Umad2sim: os.DevNull,
		UFM: new(ib.UFMSettings)}}
	for _, k := range []struct {
		kind, text string
		more, has  []string
	}{
		{site.Ethernet, threeHosts("net", "Ethernet 25", 1), nil, []string{"neighbours.json", "sockets/host-1-eth0.sw"}},
		{site.InfiniBand, threeHosts("net", "NDR", 4),
			[]string{"--ibsim", ibsim, "--opensm", opensm, "--umad2sim", os.DevNull, "--routes"},
			[]string{"ibsim.net", "opensm.log", "partitions.conf", "partitions.json"}},
		{site.NVLink, threeHosts("net", "NVLink", 1), nil, []string{"partitions.json"}},
	} {
		if k.kind == site.InfiniBand && runtime.GOOS != "linux" {
			continue
		}
		d := one(t, k.kind, "net", k.text, k.more...)
		d.start()
		d.end(syscall.SIGKILL)
		c.dir = d.args[3]
		dir := filepath.Join(c.dir, "net")
		has := under(t, dir)
		for _, name := range k.has {
			if !slices.Contains(has, name) {
				t.Errorf("%s has %q, and no %s", k.kind, has, name)
			}
		}

		elsewhere := t.TempDir()
		plant(t, filepath.Join(elsewhere, "guid2lid"))
		// What no run here writes, or only for a moment.
		for _, name := range []string{".partitions.json.tmp", "partitions.conf.new", "cards.json", "cards.json.new",
			"neighbours.json.new", "ibsim.tables", "ibsim.log.1", "opensm.log.1", "routes.7/saquery.txt",
			"routes.7/ibnetdiscover.txt", "routes.7/opensm-lfts.dump", "saquery12/sys-34/class/x", "run/sys-56/class/x",
			"opensm/guid2lid", "opensm/guid2lid.tmp", "opensm/opensm-subnet.lst", "opensm/opensm.mcfdbs", "sockets/gone.sw"} {
			plant(t, filepath.Join(dir, name))
		}
		plant(t, filepath.Join(c.dir, ".kept.json.tmp"))
		plant(t, filepath.Join(c.dir, ".fresh", "net", "partitions.json")) // which would be refused as it is
		mine := []string{"notes", "opensm/notes", "partitions.json.old", "routes-notes", "routes.7/notes", "saquery.txt",
			"sockets/host-1-eth0.vm", "thesis/opensm.log"}
		for _, name := range mine {
			plant(t, filepath.Join(dir, name))
		}
		for name, to := range map[string]string{"routes": "routes.7", "routes.8": elsewhere, "theirs": elsewhere} {
			os.Remove(filepath.Join(dir, name))
			if err := os.Symlink(to, filepath.Join(dir, name)); err != nil {
				t.Fatal(err)
			}
		}

		c.tokenFile = filepath.Join(c.dir, "token")
		w, err := readNetwork(d.args[1])
		if err != nil {
			t.Fatal(err)
		}
		w.ofNetwork = c.ofNetwork
		links, _, _ := wire([]wired{w})
		cables, err := fabric.NewCables(links)
		if err != nil {
			t.Fatal(err)
		}
		if err := c.erase(standin.Context(t), []wired{w}, cables); err != nil {
			t.Fatal(k.kind, err)
		}
		want := append([]string{"opensm", "routes.7", "sockets", "theirs", "thesis"}, mine...)
		slices.Sort(want)
		if is := slices.Sorted(slices.Values(under(t, dir))); !slices.Equal(is, want) {
			t.Errorf("%s: left are\n%q, want\n%q", k.kind, is, want)
		}
		if is := under(t, elsewhere); len(is) != 1 {
			t.Errorf("%s: behind the links is %q", k.kind, is)
		}
		if is, err := os.ReadDir(c.dir); err != nil || len(is) != 2 || is[0].Name() != "net" || is[1].Name() != "token" {
			t.Errorf("%s: beside it are %v, %v", k.kind, is, err)
		}
		// Of a network that has nothing of others the directory goes too.
		if err := os.RemoveAll(dir); err != nil {
			t.Fatal(err)
		}
		plant(t, filepath.Join(dir, "partitions.json"))
		if err := c.erase(standin.Context(t), []wired{w}, cables); err != nil {
			t.Fatal(k.kind, err)
		}
		if _, err := os.Lstat(dir); err == nil {
			t.Errorf("%s: its directory is left, with %q", k.kind, under(t, dir))
		}
	}
}

// A directory of a network that is a link to another place is somebody's, and nothing is erased there or here.
func TestFreshFollowsNoLink(t *testing.T) {
	d, elsewhere := one(t, "nvlink", "net", threeHosts("net", "NVLink", 1), "--fresh"), t.TempDir()
	plant(t, filepath.Join(elsewhere, "partitions.json"))
	plant(t, filepath.Join(d.args[3], "kept.json"))
	if err := os.Symlink(elsewhere, filepath.Join(d.args[3], "net")); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr strings.Builder
	if code := run(standin.Context(t), d.args, &stdout, &stderr); code != exitcode.Usage || stdout.Len() > 0 ||
		!strings.Contains(stderr.String(), "/net, which is a link or a file: take it away yourself") {
		t.Errorf("%d, %q", code, stderr.String())
	}
	for _, path := range []string{filepath.Join(elsewhere, "partitions.json"), filepath.Join(d.args[3], "kept.json")} {
		if b, err := os.ReadFile(path); string(b) != "mine" {
			t.Errorf("%s is %q, %v", path, b, err)
		}
	}
}
