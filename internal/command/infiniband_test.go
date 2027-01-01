// SPDX-License-Identifier: Apache-2.0

package command

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/sineferro/libhootl/cli/exitcode"
	"github.com/sineferro/libhootl/cli/program"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/internal/standin"
)

func TestInfinibandExitCodes(t *testing.T) {
	token := networkFile(t, "token", "a-token-of-a-test\n")
	good := []string{"infiniband", networkFile(t, "ib.yaml", threeHosts("ib", "NDR", 4)), "--dir", t.TempDir(),
		"--ibsim", "/nowhere/ibsim", "--umad2sim", os.DevNull, "--opensm", "/nowhere/opensm"}
	with := func(more ...string) []string { return append(good[:len(good):len(good)], more...) }
	xdr := append([]string{"infiniband", networkFile(t, "ib.yaml", threeHosts("ib", "XDR", 4))}, good[2:]...)
	type refused struct {
		args []string
		code exitcode.Code
		says string
	}
	cases := []refused{
		{xdr, exitcode.Usage, "EDR, HDR or NDR"},
		{with("--manager", "tray"), exitcode.Usage, "--manager"},
		{with("--routing-engine", "updn\nqos TRUE"), exitcode.Usage, "--routing-engine"},
		{with("--routing-engine", "updn,"), exitcode.Usage, "--routing-engine"},
		{with("--ufm-listen", "127.0.0.1:0"), exitcode.Usage, "ufm-token-file"},
		{with("--ufm-cert", token), exitcode.Usage, "ufm-key"},
		{with("--data-port", "host-1/hca0"), exitcode.Usage, "data-listen"},
		{with("--data-listen", ":1"), exitcode.Usage, "data-port"},
		{with("--data-listen", "", "--data-port", "host-1/hca0"), exitcode.Usage, "--data-listen is given and empty"},
		{with("--data-listen", ":1", "--data-port", "host-1/hca0", "--data-port", "host-1"), exitcode.Usage,
			`--data-port: "host-1" is not`},
		{with("--cable-limit", "30MB/s"), exitcode.Usage, "--cable-limit: a limit of cables is for the data of cards"},
		{with("--data-listen", ":1", "--data-port", "host-1/hca0", "--cable-limit", "30"), exitcode.Usage,
			`--cable-limit: "30" is no limit`},
		{with("--data-listen", ":1", "--data-port", "host-1/hca0", "--cable-limit", "30MB/s", "--qos"), exitcode.Usage,
			"one lane"},
		{[]string{"serve", networkFile(t, "eth.yaml", threeHosts("eth", "Ethernet 25", 1)), "--dir", t.TempDir(), "--cable-limit",
			"30MB/s"}, exitcode.Usage, "--cable-limit is for a network of infiniband, and no file has one"},
	}
	if runtime.GOOS == "linux" {
		taken, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer taken.Close()
		api := func(address string, more ...string) []string {
			return with(append([]string{"--ufm-listen", address, "--ufm-token-file", token}, more...)...)
		}
		cases = append(cases, refused{api("0.0.0.0:0"), exitcode.Usage, "--ufm-listen: without a certificate it is"},
			refused{api("localhost"), exitcode.Usage, "--ufm-listen: without a certificate it is IP:PORT"},
			refused{with("--ufm-cert", token, "--ufm-key", token), exitcode.Usage, "--ufm-cert is for --ufm-listen"},
			refused{api("0.0.0.0:0", "--ufm-cert", token, "--ufm-key", token), exitcode.Usage, token + " has no PEM certificate"},
			refused{api("127.0.0.1:0", "--ufm-token-file", networkFile(t, "none", "")), exitcode.Usage, "there is no token in"},
			refused{api("127.0.0.1:0", "--ufm-token-file", openFile(t)), exitcode.Refused, "is open to its group or others"},
			refused{api(taken.Addr().String()), exitcode.Usage, "address already in use"})
		ibsim, _ := standin.Programs(t)
		ends := filepath.Join(t.TempDir(), "opensm")
		if err := os.WriteFile(ends, []byte("#!/bin/sh\necho no such port\nexit 7\n"), 0o700); err != nil {
			t.Fatal(err)
		}
		cases = append(cases, refused{with("--ibsim", ibsim), stopped, "/nowhere/opensm: no such file"},
			refused{with("--ibsim", ibsim, "--opensm", ends), stopped, `exit status 7: see `},
			refused{with("--ibsim", ibsim, "--opensm", ends), stopped, `which says "no such port"`},
			refused{good, stopped, "/nowhere/ibsim"},
			refused{with("--manager", "host-1/hca1"), exitcode.Usage, "host-1/hca1"},
			refused{with("--data-listen", ":1", "--data-port", "host-1/hca1"), exitcode.Usage, "port host-1/hca1, for a card"},
			refused{with("--data-listen", ":1", "--data-port", "host-1/hca0", "--cable-limit", "30MB/s", "--cable-limit",
				"host-1/eth0=10MB/s"), exitcode.Usage, "no cable of InfiniBand is meant for the port host-1/eth0"})
	} else {
		cases = append(cases, refused{good, exitcode.Usage, "Linux only"})
	}
	for _, c := range cases {
		var stderr strings.Builder
		code := run(standin.Context(t), c.args, io.Discard, &stderr)
		if code != c.code || !strings.Contains(stderr.String(), c.says) {
			t.Errorf("%v: %d, %q", c.args, code, stderr.String())
		}
	}
}

func TestMeasureLimit(t *testing.T) {
	for _, c := range []struct {
		best   int64
		err    error
		code   exitcode.Code
		stdout string
	}{{30_000_000, nil, exitcode.Done, "30MB/s\n"}, {0, nil, exitcode.Findings, ""},
		{0, errors.New("no"), exitcode.Internal, ""}} {
		var stdout, stderr strings.Builder
		cmd := measuring(func(_ context.Context, tell func(int64, fabric.Period)) (int64, error) {
			tell(50_000_000, fabric.Period{Verdict: fabric.NotKept, Because: []string{"late", "lost"}})
			return c.best, c.err
		})
		cmd.SilenceUsage, cmd.SilenceErrors = true, true
		code := program.Run(t.Context(), cmd, []string{}, &stdout, &stderr)
		if code != c.code || stdout.String() != c.stdout || !strings.HasPrefix(stderr.String(),
			"50MB/s: not-kept: late: lost\n") {
			t.Errorf("%d, %v: it ends with %d, %q, %q", c.best, c.err, code, stdout.String(), stderr.String())
		}
	}
}
