// SPDX-License-Identifier: Apache-2.0

package command

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/sineferro/libhootl/cli/exitcode"

	"github.com/sineferro/flightpath/topology/cabling"
)

// The guide has what its commands print, and each network that it makes can be read again. The first needs no roost.
func TestMakingANetwork(t *testing.T) {
	page, err := os.ReadFile("docs/guides/cabling.md")
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(t.TempDir())
	os.MkdirAll("roost", 0o700)
	os.WriteFile("roost/roost.yaml", nil, 0o600)
	var ran []string // the files
	command := regexp.MustCompile("(?ms)^\\$ flightpath (make ([a-z]+) [^\n]*?)( > [a-z.]+)?\n(.*?)^```$")
	for _, m := range command.FindAllStringSubmatch(string(page), -1) {
		var out, stderr bytes.Buffer
		args := strings.Fields(strings.ReplaceAll(m[1], `"Ethernet 25"`, "Ethernet_25"))
		for i := range args {
			args[i] = strings.ReplaceAll(args[i], "_", " ")
		}
		if code := run(t.Context(), args, &out, &stderr); code != 0 {
			t.Fatalf("%s: exit %d, %s", m[1], code, &stderr)
		}
		if got := stderr.String(); got != m[4] {
			t.Errorf("%s: the page has\n%sand it is\n%s", m[1], m[4], got)
		}
		file := filepath.Join("roost", "networks", m[2]+".yaml")
		if m[3] != "" {
			file = strings.TrimPrefix(m[3], " > ")
			os.WriteFile(file, out.Bytes(), 0o600)
		} else if len(ran) == 0 {
			t.Errorf("%s comes first and needs a roost", m[1])
		}
		ran = append(ran, file)
	}
	for _, name := range ran {
		f, err := os.Open(name)
		if err != nil {
			t.Fatal(err)
		}
		if d, err := cabling.Read(f); err != nil || len(d.Hosts) == 0 {
			t.Errorf("%s: %v", name, err)
		}
		f.Close()
	}
	if len(ran) < 4 {
		t.Errorf("only %v", ran)
	}
}

func TestMakeCommand(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "roost.yaml"), nil, 0o600)
	do := func(line string) (code exitcode.Code, stdout, stderr string) {
		var out, err bytes.Buffer
		code = run(t.Context(), strings.Fields(line), &out, &err)
		return code, out.String(), err.String()
	}
	const small = "make small --hosts 4 --radix 8"
	code, text, stderr := do(small)
	if code != 0 || !strings.Contains(text, `  - {a: "host-{1..4}/hca0", b: "small-leaf-1/p{1..4}"}`) || stderr !=
		"small: 4 hosts with 1 ports each, 1 switches (1 leaves), 4 cables\n"+
			"blocking factor none, as no switch is above another; worst-case throughput 1\n" {
		t.Errorf("exit %d\n%s%s", code, text, stderr)
	}
	if code, out, stderr := do(small + " --roost " + dir); code != 0 || out != "" {
		t.Errorf("exit %d, %q, %s", code, out, stderr)
	}
	if has, err := os.ReadFile(filepath.Join(dir, "networks", "small.yaml")); err != nil || string(has) != text {
		t.Errorf("%v, the file is not what stdout had", err)
	}
	if code, text, stderr := do("make rack --hosts 4 --radix 8 --planes 2 --technology NVLink"); code != 0 ||
		!strings.Contains(text, `  - {a: "host-{1..4}/gpu0-nvlink1", b: "rack-p2-leaf-1/p{1..4}"}`) {
		t.Errorf("exit %d\n%s%s", code, text, stderr)
	}
	for _, c := range [][3]string{{"NDR", "", "4"}, {"NVLink", "", "4"}, {"Ethernet 25", "", "1"}, {"Ethernet 100", "4", "4"},
		{"NDR", "1", "1"}} {
		args := []string{"make", "small", "--hosts", "4", "--technology", c[0]}
		if c[1] != "" {
			args = append(args, "--lanes", c[1])
		}
		var out strings.Builder
		if code := run(t.Context(), args, &out, io.Discard); code != 0 || !strings.Contains(out.String(), "\nlanes: "+c[2]+"\n") {
			t.Errorf("%q: exit %d, want %s lanes in\n%s", args, code, c[2], out.String())
		}
	}
	for _, c := range []struct {
		line string
		code exitcode.Code
		says string
	}{
		{small + " --roost " + dir, exitcode.Refused, "file exists"},
		{small + " --roost " + dir + "/networks", exitcode.Usage, "is no roost"},
		{"make small", exitcode.Usage, `"hosts" not set`},
		{"make ../small --hosts 4", exitcode.Usage, "a name is of"},
		{small + " --blocking 2", exitcode.Usage, "--blocking is a ratio"},
		{small + " --technology ndr", exitcode.Usage,
			`--technology "ndr" is not known: it is as HDR, NDR, XDR, NVLink or "Ethernet 100"`},
		{small + " --lanes 0", exitcode.Usage, "--lanes is 1 or more, and not 0"},
		{small + " --rails 2 --shape dragonfly", exitcode.Usage, "change rails"},
	} {
		if code, out, stderr := do(c.line); code != c.code || out != "" || !strings.Contains(stderr, c.says) {
			t.Errorf("%s: exit %d, %q, %s", c.line, code, out, stderr)
		}
	}
}

// A disk that fills up leaves no part under the name, which could be read as a smaller network and would stop the next try.
func TestAFileOfARoostIsWhole(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "roost.yaml"), nil, 0o600)
	full := errors.New("no space left")
	err := writeNew(dir, "networks", "a.yaml", io.MultiReader(strings.NewReader("a part"), iotest.ErrReader(full)))
	if left, _ := os.ReadDir(filepath.Join(dir, "networks")); !errors.Is(err, full) || len(left) > 0 {
		t.Errorf("%v, and there is %v", err, left)
	}
	if code := exitcode.Of(err); code == exitcode.Usage || code == exitcode.Refused {
		t.Errorf("a full disk has the exit code %d", code)
	}
	if err := writeNew(dir, "networks", "a.yaml", strings.NewReader("all")); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "networks", "a.yaml")
	is, err := os.Stat(file)
	if text, _ := os.ReadFile(file); err != nil || is.Mode() != 0o644 || string(text) != "all" {
		t.Errorf("%q, %v, %v", text, is, err)
	}
}
