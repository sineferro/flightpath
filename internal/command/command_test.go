// SPDX-License-Identifier: Apache-2.0

package command

import (
	"context"
	"crypto/x509"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/sineferro/libhootl/cli/exitcode"
	"github.com/sineferro/libhootl/cli/program"

	"github.com/sineferro/flightpath/internal/standin"
)

// run does a command line of the program.
func run(ctx context.Context, args []string, stdout, stderr io.Writer) exitcode.Code {
	return program.Run(ctx, commands(), args, stdout, stderr)
}

func TestVersion(t *testing.T) {
	for _, arg := range []string{"version", "--version"} {
		var stdout, stderr strings.Builder
		if code := run(t.Context(), []string{arg}, &stdout, &stderr); code != 0 || stdout.String() != program.Version()+"\n" {
			t.Errorf("%s: %d, %q, %q", arg, code, stdout.String(), stderr.String())
		}
	}
}

// The command of a kind does with its one network what serve does: it has the same API, goes on from its directory, which is its
// alone, and begins anew.
func TestOneNetwork(t *testing.T) {
	t.Parallel()
	ibsim, opensm := standin.Programs(t)
	for _, c := range []struct {
		kind, technology, port string
		more                   []string
	}{
		{"ethernet", "Ethernet 25", "eth0", nil}, {"nvlink", "NVLink", "gpu0-nvlink0", nil},
		{"infiniband", "NDR", "hca0", []string{"--ibsim", ibsim, "--opensm", opensm, "--umad2sim", os.DevNull}},
	} {
		t.Run(c.kind, func(t *testing.T) {
			d := one(t, c.kind, "net", threeHosts("net", c.technology, 1), c.more...)
			d.start()
			if n := d.status()["networks"].(object); len(n) != 1 || n["net"].(object)["kind"] != c.kind || len(d.at) != 1 {
				t.Errorf("the networks are %v, and those of the line %v", n, d.at)
			}
			d.act("path", fmt.Sprintf(`{"path": "host-1/%s", "out": true}`, c.port))
			d.act("link", fmt.Sprintf(`{"link": "host-2/%s", "to": "net-leaf-1/%s4"}`, c.port,
				map[bool]string{true: "swp", false: "p"}[c.kind == "ethernet"]))
			d.act("feed", `{"feed": "host-3", "on": false}`)
			facts := d.status()["facts"]
			var stderr strings.Builder
			if code := run(standin.Context(t), d.args, io.Discard, &stderr); code != exitcode.Usage ||
				!strings.Contains(stderr.String(), "another process has the directory") {
				t.Errorf("a second one in the directory: %d, %q", code, stderr.String())
			}
			d.end(syscall.SIGTERM)
			d.start()
			if now := d.status()["facts"]; !reflect.DeepEqual(now, facts) {
				t.Errorf("the next run has\n%v\nand the last had\n%v", now, facts)
			}
			d.end(syscall.SIGTERM)
			d.args = append(d.args, "--fresh")
			d.start()
			if now := d.status(); now["valid"] != true || reflect.DeepEqual(now["facts"], facts) {
				t.Errorf("anew it is %v\n%v", now["why"], now["facts"])
			}
		})
	}
}

// Each run ends by what is wrong elsewhere, which flightpath finds after it has taken the open files.
func TestInsecureFiles(t *testing.T) {
	file := func(name, technology string) string {
		return networkFile(t, name+".yaml", threeHosts(name, technology, 1))
	}
	own := issue(t, nil, x509.Certificate{})
	if err := os.Chmod(own.key, 0o644); err != nil { //nolint:gosec // others can read it, which is the case
		t.Fatal(err)
	}
	token := openFile(t)
	for _, c := range []struct {
		args []string
		says string
	}{
		{[]string{"ethernet", file("eth", "Ethernet 25"), "--token-file", token, "--cert", own.cert, "--key", own.key,
			"--tap", "x"}, "--tap: "},
		{[]string{"nvlink", file("nvl", "NVLink"), "--nmxc-cert", own.cert, "--nmxc-key", own.key, "--bmcs", token,
			"--primary", "nobody"}, "nobody"},
		{[]string{"infiniband", file("ib", "NDR"), "--ufm-listen", "127.0.0.1:0", "--ufm-token-file", token,
			"--ufm-cert", own.cert, "--ufm-key", own.key, "--manager", "nobody/hca0", "--ibsim", "x", "--opensm", "x",
			"--umad2sim", os.DevNull}, `"x": executable file not found`},
	} {
		if runtime.GOOS != "linux" && c.args[0] == "infiniband" {
			c.says = "Linux only"
		}
		args := slices.Concat(c.args, []string{"--dir", t.TempDir()})
		var stdout, stderr strings.Builder
		if code := run(standin.Context(t), args, &stdout, &stderr); code != exitcode.Refused {
			t.Errorf("%v: %d, %q; want it refused", args, code, stderr.String())
		}
		stderr.Reset()
		code := run(standin.Context(t), append(args, "--insecure-files"), &stdout, &stderr)
		if code != exitcode.Usage || !strings.Contains(stderr.String(), c.says) {
			t.Errorf("%v with --insecure-files: %d, %q; want %d, %q", args, code, stderr.String(), exitcode.Usage, c.says)
		}
	}
}

// What a command of a kind refuses it says before it erases anything, and prints no line.
func TestOneNetworkRefuses(t *testing.T) {
	file := func(name, technology string) string {
		return networkFile(t, name+".yaml", threeHosts(name, technology, 1))
	}
	eth, nvl, ib := file("eth", "Ethernet 25"), file("nvl", "NVLink"), file("ib", "NDR")
	programs := []string{"--ibsim", "x", "--opensm", "x", "--umad2sim", os.DevNull}
	own, key := issue(t, nil, x509.Certificate{}), openFile(t)
	const open = " is open to its group or others: chmod 600, or give --insecure-files"
	for _, c := range []struct {
		args []string
		code exitcode.Code
		says string
	}{
		{[]string{"ethernet"}, exitcode.Usage, "accepts 1 arg(s), received 0"},
		{[]string{"nvlink", nvl, nvl}, exitcode.Usage, "accepts 1 arg(s), received 2"},
		{[]string{"ethernet", nvl}, exitcode.Usage, "is of nvlink: run flightpath nvlink, or flightpath serve"},
		{[]string{"nvlink", ib}, exitcode.Usage, "is of infiniband: run flightpath infiniband, or flightpath serve"},
		{append([]string{"infiniband", eth}, programs...), exitcode.Usage, "is of ethernet: run flightpath ethernet, or"},
		{[]string{"infiniband", ib}, exitcode.Usage, "required flag"},
		{[]string{"nvlink", "/nowhere.yaml"}, exitcode.Usage, "no such file"},
		{[]string{"nvlink", nvl, "--ibsim", "x"}, exitcode.Usage, "unknown flag"},
		{[]string{"ethernet", eth, "--bmcs", "x"}, exitcode.Usage, "unknown flag"},
		{append([]string{"infiniband", ib, "--tap", "x"}, programs...), exitcode.Usage, "unknown flag"},
		{[]string{"nvlink", nvl, "--primary", "nobody"}, exitcode.Usage, "nobody"},
		{[]string{"nvlink", nvl, "--nmxc-listen", "0.0.0.0:0"}, exitcode.Usage,
			"flightpath nvlink: --nmxc-listen: without a certificate it is IP:PORT of a loopback address, " +
				"as it is in plain text\n"},
		{[]string{"ethernet", eth, "--cert", own.cert, "--key", key}, exitcode.Refused, "the operator API: " + key + open},
		{[]string{"nvlink", nvl, "--nmxc-cert", own.cert, "--nmxc-key", key}, exitcode.Refused, "--nmxc-key: " + key + open},
		{[]string{"nvlink", nvl, "--bmcs", key}, exitcode.Refused, "--bmcs: " + key + open},
		{append([]string{"infiniband", ib, "--ufm-listen", "127.0.0.1:0", "--ufm-token-file", own.key, "--ufm-cert", own.cert,
			"--ufm-key", key}, programs...), exitcode.Refused, "--ufm-key: " + key + open},
	} {
		dir := t.TempDir()
		kept := filepath.Join(dir, "kept.json")
		if err := os.WriteFile(kept, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		var stdout, stderr strings.Builder
		code := run(standin.Context(t), slices.Concat(c.args, []string{"--fresh", "--dir", dir}), &stdout, &stderr)
		if code != c.code || !strings.Contains(stderr.String(), c.says) || stdout.Len() > 0 {
			t.Errorf("%v: %d, %q, %q; want %d, %q", c.args, code, stdout.String(), stderr.String(), c.code, c.says)
		}
		if _, err := os.Stat(kept); err != nil {
			t.Errorf("%v erased what the last run left: %v", c.args, err)
		}
	}
	// The current directory is no directory that anybody gave.
	t.Chdir(t.TempDir())
	for _, dir := range [][]string{nil, {"--dir", ""}, {"--dir", "", "--fresh"}} {
		var stderr strings.Builder
		code := run(standin.Context(t), append([]string{"ethernet", eth}, dir...), io.Discard, &stderr)
		if code != exitcode.Usage || !strings.Contains(stderr.String(), "dir") {
			t.Errorf("with %q it ended with %d, %q", dir, code, &stderr)
		}
	}
}
