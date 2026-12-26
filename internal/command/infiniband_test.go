// SPDX-License-Identifier: Apache-2.0

package command

import (
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/sineferro/flightpath/internal/standin"
	"github.com/sineferro/flightpath/program"
)

func TestInfinibandExitCodes(t *testing.T) {
	token := networkFile(t, "token", "a-token-of-a-test\n")
	good := []string{"infiniband", networkFile(t, "ib.yaml", threeHosts("ib", "NDR", 4)), "--dir", t.TempDir(),
		"--ibsim", "/nowhere/ibsim", "--umad2sim", os.DevNull, "--opensm", "/nowhere/opensm"}
	with := func(more ...string) []string { return append(good[:len(good):len(good)], more...) }
	xdr := append([]string{"infiniband", networkFile(t, "ib.yaml", threeHosts("ib", "XDR", 4))}, good[2:]...)
	type refused struct {
		args []string
		code program.Code
		says string
	}
	cases := []refused{
		{xdr, program.Usage, "EDR, HDR or NDR"},
		{with("--manager", "tray"), program.Usage, "--manager"},
		{with("--routing-engine", "updn\nqos TRUE"), program.Usage, "--routing-engine"},
		{with("--routing-engine", "updn,"), program.Usage, "--routing-engine"},
		{with("--ufm-listen", "127.0.0.1:0"), program.Usage, "ufm-token-file"},
		{with("--ufm-cert", token), program.Usage, "ufm-key"},
		{with("--data-port", "host-1/hca0"), program.Usage, "data-listen"},
		{with("--data-listen", ":1"), program.Usage, "data-port"},
		{with("--data-listen", "", "--data-port", "host-1/hca0"), program.Usage, "--data-listen: there are ports"},
		{with("--data-listen", ":1", "--data-port", "host-1/hca0", "--data-port", "host-1"), program.Usage,
			`--data-port: "host-1" is not`},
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
		cases = append(cases, refused{api("0.0.0.0:0"), program.Usage, "--ufm-listen: without a certificate it is"},
			refused{api("localhost"), program.Usage, "--ufm-listen: without a certificate it is IP:PORT"},
			refused{with("--ufm-cert", token, "--ufm-key", token), program.Usage, "--ufm-cert is for --ufm-listen"},
			refused{api("0.0.0.0:0", "--ufm-cert", token, "--ufm-key", token), program.Usage, "no certificate in " + token},
			refused{api("127.0.0.1:0", "--ufm-token-file", networkFile(t, "none", "")), program.Usage, "there is no token in"},
			refused{api("127.0.0.1:0", "--ufm-token-file", openFile(t)), program.Refused, "is open to its group or others"},
			refused{api(taken.Addr().String()), program.Usage, "address already in use"})
		ibsim, _ := standin.Programs(t)
		ends := filepath.Join(t.TempDir(), "opensm")
		if err := os.WriteFile(ends, []byte("#!/bin/sh\necho no such port\nexit 7\n"), 0o700); err != nil {
			t.Fatal(err)
		}
		cases = append(cases, refused{with("--ibsim", ibsim), stopped, "/nowhere/opensm: no such file"},
			refused{with("--ibsim", ibsim, "--opensm", ends), stopped, `exit status 7: see `},
			refused{with("--ibsim", ibsim, "--opensm", ends), stopped, `which says "no such port"`},
			refused{good, stopped, "/nowhere/ibsim"},
			refused{with("--manager", "host-1/hca1"), program.Usage, "host-1/hca1"},
			refused{with("--data-listen", ":1", "--data-port", "host-1/hca1"), program.Usage, "port host-1/hca1, for a card"})
	} else {
		cases = append(cases, refused{good, program.Usage, "Linux only"})
	}
	for _, c := range cases {
		var stderr strings.Builder
		code := run(standin.Context(t), c.args, io.Discard, &stderr)
		if code != c.code || !strings.Contains(stderr.String(), c.says) {
			t.Errorf("%v: %d, %q", c.args, code, stderr.String())
		}
	}
}
