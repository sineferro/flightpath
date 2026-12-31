// SPDX-License-Identifier: Apache-2.0

package command

import (
	"bytes"
	"fmt"
	"maps"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/sineferro/libhootl/cli/exitcode"

	"github.com/sineferro/flightpath/internal/standin"
)

func TestFabricCommand(t *testing.T) {
	text, err := os.ReadFile("examples/networks/rails.yaml")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	file := func(name string, pairs ...string) string {
		for i := 0; i < len(pairs); i += 2 {
			if strings.Count(string(text), pairs[i]) != 1 {
				t.Fatalf("%q is not there once", pairs[i])
			}
		}
		name = filepath.Join(dir, name)
		if err := os.WriteFile(name, []byte(strings.NewReplacer(pairs...).Replace(string(text))), 0o600); err != nil {
			t.Fatal(err)
		}
		return name
	}
	const cable = `  - {a: "host-{1..4}/hca0", b: "leaf-1/p{1..4}"}`
	right, without := file("right.yaml"), `  - {a: "host-{2..4}/hca0", b: "leaf-1/p{2..4}"}`
	off := file("off.yaml", cable, without)
	const bare = "rails 4: no, off by 1 cable, by host-1/hca0"
	for _, c := range []struct {
		name           string
		args           []string
		code           exitcode.Code
		stdout, stderr string // what they hold
	}{
		{"as wanted", []string{right}, 0, "right: InfiniBand NDR, 8 hosts, 12 switches, 64 cables, as the file has it\n", ""},
		{"not as wanted", []string{off}, exitcode.Findings, bare + "\n", "nobody has accepted that"},
		{"within the tolerance", []string{file("within.yaml", cable, without, "rails: 4\n",
			"rails: 4\ntolerance: {cables: 1}\n")}, 0,
			bare + "; within the tolerance of 1 cable\n", ""},
		{"accepted in the file", []string{file("accepted.yaml", cable, without,
			"rails: 4\n", "rails: 4\ndeviationAcceptedBy: Kim\n")}, 0,
			"deviation accepted by: Kim\n", ""},
		{"accepted for one call", []string{off, "--accepted-by", "a pillar"}, 0, "deviation accepted by: a pillar\n", ""},
		{"accepted by nobody", []string{off, "--accepted-by", ""}, exitcode.Usage, "", "--accepted-by is given and empty"},
		{"JSON", []string{off, "--json"}, exitcode.Findings,
			`{"apiVersion":"flightpath/v0","kind":"FabricReport","networks":[{"name":"off",`,
			"not as intended"},
		{"JSON of what there is none of", []string{right, "--json"}, 0, `"cutOff":[],"misfits":[],"intended":[{`, ""},
		{"a port with two cables", []string{file("twice.yaml", cable, cable+"\n"+cable)}, exitcode.Usage, "",
			"two cables in port"},
		{"an unknown technology", []string{file("unknown.yaml", "NDR", "NRD")}, exitcode.Usage, "", `technology "NRD"`},
		{"another extension", []string{file("net.yml")}, exitcode.Usage, "", "the file of a network ends in .yaml, and"},
		{"a rate that is too large", []string{networkFile(t, "large.yaml", threeHosts("large", "NDR", math.MaxInt))},
			exitcode.Usage, "", "/large.yaml: "},
		{"no network's name", []string{file("No.yaml")}, exitcode.Usage, "", "has its name from its file"},
		{"no file", []string{filepath.Join(dir, "nothing.yaml")}, exitcode.Usage, "", "no such file"},
		{"nothing", nil, exitcode.Usage, "", "accepts 1 arg"},
	} {
		t.Run(c.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			code := run(t.Context(), append([]string{"report"}, c.args...), &stdout, &stderr)
			if code != c.code || !strings.Contains(stdout.String(), c.stdout) || !strings.Contains(stderr.String(), c.stderr) {
				t.Errorf("exit %d, stdout %q, stderr %q; want %d, %q and %q", code, &stdout, &stderr, c.code, c.stdout, c.stderr)
			}
			if c.stderr == "" && stderr.Len() > 0 || c.stdout == "" && stdout.Len() > 0 {
				t.Errorf("stdout %q, stderr %q", &stdout, &stderr)
			}
		})
	}
}

// The page has what its commands print.
func TestReportingOnANetwork(t *testing.T) {
	page, err := os.ReadFile("docs/guides/fabric-report.md")
	if err != nil {
		t.Fatal(err)
	}
	ran := 0
	command := regexp.MustCompile("(?ms)^\\$ flightpath ([^\n]*)\n(.*?)^```$")
	for _, m := range command.FindAllStringSubmatch(string(page), -1) {
		ran++
		args, reason, named := strings.Cut(m[1], ` "`)
		all := strings.Fields(args)
		if named {
			all = append(all, strings.TrimSuffix(reason, `"`))
		}
		var out bytes.Buffer
		code, want := run(t.Context(), all, &out, &out), exitcode.Done
		if strings.Contains(m[2], "nobody has accepted") {
			want = exitcode.Findings
		}
		if code != want || out.String() != m[2] {
			t.Errorf("%s: exit %d; the page has\n%sand it is\n%s", m[1], code, m[2], &out)
		}
	}
	if ran < 3 {
		t.Errorf("%d commands", ran)
	}
}

// A network as it was made is as it was meant to be, also where its planes have no rails to tell them by.
func TestPlanesWithoutRails(t *testing.T) {
	var made, stderr bytes.Buffer
	args := []string{"make", "m", "--hosts", "20", "--radix", "8", "--planes", "2"}
	if code := run(t.Context(), args, &made, &stderr); code != 0 {
		t.Fatalf("exit %d: %s", code, &stderr)
	}
	uplinks := regexp.MustCompile(`(?m)^.*a: "m-p1-leaf-\{1\.\.5\}/.*\n`)
	if found := len(uplinks.FindAllString(made.String(), -1)); found != 4 {
		t.Fatalf("%d rows of uplinks in plane 1", found)
	}
	for name, c := range map[string]struct {
		text string
		code exitcode.Code
		says string
	}{
		"whole":     {made.String(), 0, "shape fat-tree: yes, off by 0 cables\n"},
		"one split": {uplinks.ReplaceAllString(made.String(), ""), exitcode.Findings, "shape fat-tree: no"},
	} {
		file := filepath.Join(t.TempDir(), "m.yaml")
		if err := os.WriteFile(file, []byte(c.text), 0o600); err != nil {
			t.Fatal(err)
		}
		var stdout, stderr bytes.Buffer
		if code := run(t.Context(), []string{"report", file}, &stdout, &stderr); code != c.code ||
			!strings.Contains(stdout.String(), c.says) {
			t.Errorf("%s: exit %d, %s%s", name, code, &stdout, &stderr)
		}
	}
}

// Every name in a report is one of the network as it runs: what it says of a port or a switch can be put into the calls that mend
// it. No name is taken from the file.
func TestReportedNamesRun(t *testing.T) {
	text, err := os.ReadFile("examples/networks/swapped.yaml")
	if err != nil {
		t.Fatal(err)
	}
	ibsim, opensm := standin.Programs(t)
	for _, c := range []struct {
		kind, technology, host, port string
		more                         []string
	}{
		{"ethernet", "Ethernet 100", "eth$1", "swp", nil},
		{"infiniband", "NDR", "hca$1", "p", []string{"--ibsim", ibsim, "--opensm", opensm, "--umad2sim", os.DevNull}},
		{"nvlink", "NVLink", "gpu$1-nvlink0", "p", nil},
	} {
		t.Run(c.kind, func(t *testing.T) {
			of := strings.Replace(string(text), "technology: NDR", "technology: "+c.technology, 1)
			of = regexp.MustCompile(`/hca(\d)`).ReplaceAllString(of, "/"+c.host)
			of = strings.ReplaceAll(of, "/p", "/"+c.port)
			d := one(t, c.kind, "swapped", of, c.more...)
			file := d.args[1]
			var out, stderr bytes.Buffer
			for _, args := range [][]string{{"report", file}, {"report", file, "--json"}} {
				if code := run(t.Context(), args, &out, &stderr); code != exitcode.Findings {
					t.Fatalf("exit %d: %s", code, &stderr)
				}
			}
			d.start()
			ports, enclosures := map[string]bool{}, map[string]bool{}
			for _, name := range regexp.MustCompile(`(host|leaf|spine)-\d+(/[a-z0-9-]+)?`).FindAllString(out.String(), -1) {
				if strings.Contains(name, "/") {
					ports[name] = true
				} else {
					enclosures[name] = true
				}
			}
			if len(ports) != 2 || len(enclosures) != 13 {
				t.Fatalf("the report has the ports %v and the enclosures %v", ports, enclosures)
			}
			swapped := slices.Sorted(maps.Keys(ports))
			for _, name := range swapped {
				d.act("path", fmt.Sprintf(`{"path": %q, "out": true}`, name))
			}
			for i, name := range swapped {
				d.act("link", fmt.Sprintf(`{"link": %q, "to": "leaf-%d/%s3"}`, name, i+1, c.port))
				d.act("path", fmt.Sprintf(`{"path": %q, "out": false}`, name))
			}
			for name := range enclosures {
				d.act("feed", fmt.Sprintf(`{"feed": %q, "on": true}`, name))
			}
		})
	}
}
