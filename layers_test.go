// SPDX-License-Identifier: Apache-2.0

package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/sineferro/libhootl/testing/repocheck"
)

const (
	module = "github.com/sineferro/flightpath"
	hootl  = "github.com/sineferro/libhootl"
)

// layers has what each package may import of this module and of libhootl, from the lowest up, and of what lets it speak to the
// world. CLAUDE.md says why.
var layers = map[string][]string{
	"internal/held":      {hootl + "/process/caught"},
	"fabric":             {},
	"internal/partition": {hootl + "/files/dirlock", hootl + "/files/wholefile"},
	"internal/union":     {},
	"topology":           {"internal/union"},
	"topology/rails":     {"internal/union"},
	"topology/dragonfly": {"topology", "internal/union"},
	"topology/routes":    {"topology"},
	"topology/cabling":   {"topology", "topology/rails", "topology/dragonfly", hootl + "/files/yamlfile"},
	"topology/words":     {},
	"topology/report": {"topology", "topology/rails", "topology/dragonfly", "topology/cabling", "topology/words",
		"internal/union"},
	"internal/ethernet/tunnel": {},
	"internal/ethernet": {"fabric", "internal/held", "internal/union", "internal/ethernet/tunnel",
		hootl + "/files/dirlock", hootl + "/net/tap"},
	"internal/device": {"fabric", "internal/held", "os/exec", "golang.org/x/sys/unix", hootl + "/clock",
		hootl + "/clock/duration", hootl + "/files/bounded", hootl + "/files/dirlock", hootl + "/files/wholefile",
		hootl + "/files/yamlfile", hootl + "/net/unixsocket", hootl + "/process/group", hootl + "/qemu/child",
		hootl + "/qemu/qmp"},
	"internal/infiniband": {"fabric", "internal/held", "internal/partition", "os/exec",
		"golang.org/x/sys/unix", hootl + "/net/iblink", hootl + "/process/group"},
	"internal/nmxc/pb": {"google.golang.org/grpc/..."},
	"nmxc/gpuid":       {"fabric", "internal/held", "net/http", hootl + "/files/bounded"},
	"internal/nmxc":    {"fabric", "internal/held", "internal/partition", "internal/nmxc/pb", "google.golang.org/grpc/..."},
	"internal/ufm": {"fabric", "internal/held", "internal/partition", "internal/infiniband", "net/http",
		hootl + "/net/httpserver"},
	"internal/gate": {"fabric", "internal/held", hootl + "/net/listen", hootl + "/net/tlsfiles"},
	"network":       {"fabric", "internal/held", hootl + "/files/secret"},
	"network/ether": {"fabric", "network", "internal/device", "internal/ethernet", "internal/gate", "internal/held",
		hootl + "/clock"},
	"network/ib": {"fabric", "network", "internal/infiniband", "internal/gate", "internal/held",
		"internal/partition", "internal/ufm", hootl + "/files/secret", hootl + "/net/tlsfiles"},
	"network/nvlink": {"fabric", "network", "internal/gate", "internal/held", "internal/nmxc",
		"internal/partition", "nmxc/gpuid", hootl + "/clock", hootl + "/files/secret", hootl + "/net/tlscert",
		hootl + "/net/tlsfiles"},
	"fabricapi": {"fabric", "network", "net/http", hootl + "/api/client", hootl + "/api/driven", hootl + "/api/eventlog",
		hootl + "/clock/duration"},
	"fabricapi/fabrictest": {"fabricapi", "internal/held", hootl + "/api/eventlog", hootl + "/clock"},
	"fabricapi/fake": {"fabric", "fabricapi", "internal/held", "net/http", hootl + "/api/driven", hootl + "/api/eventlog",
		hootl + "/clock", hootl + "/clock/duration"},
	"internal/site": {"fabric", "fabricapi", "network", "internal/held", hootl + "/api/driven", hootl + "/api/eventlog",
		hootl + "/api/validity",
		hootl + "/clock",
		hootl + "/clock/duration", hootl + "/files/bounded", hootl + "/files/sealed"},
	"internal/graph": {"fabric", "fabricapi", hootl + "/api/gqlguard"},
	"api":            {"internal/api"},
	"internal/api": {"fabric", "fabricapi", "network", "internal/graph", "internal/site", "internal/held", "net/http",
		hootl + "/api/driven", hootl + "/api/gqlcall", hootl + "/api/gqlguard",
		"github.com/danielgtaylor/huma/v2", hootl + "/api/endpoint", hootl + "/api/eventlog", hootl + "/api/operator"},
	"examples/embed":   {"fabric", "network", "network/ether"},       // public packages alone
	"internal/standin": {"net/http/...", hootl + "/testing/isolate"}, // for tests
	".":                {"internal/command", hootl + "/cli/program", hootl + "/process/group", hootl + "/process/watch"},
	"internal/command": {"fabric", hootl + "/api/driven", "internal/graph", "internal/ethernet", "internal/infiniband", "network",
		"network/ether", "network/ib", "network/nvlink", "nmxc/gpuid", "internal/site", "internal/api",
		"topology/cabling", "topology/report", hootl + "/api/endpoint", hootl + "/cli/exitcode", hootl + "/cli/program",
		hootl + "/clock", hootl + "/files/yamlfile", hootl + "/process/watch",
		hootl + "/files/dirlock", hootl + "/files/secret", hootl + "/files/wholefile"},
}

// guarded are the imports from outside the module that only a layer that names them has.
var guarded = []string{"net/http", "os/exec", "google.golang.org/grpc", "golang.org/x/sys/unix",
	"github.com/danielgtaylor/huma/v2", hootl}

// loose is what a library may not have, as it can end the whole program: a goroutine that internal/held does not start, and an
// exit.
func loose(from string, file *ast.File) (found []string) {
	banned := []string{"sync.WaitGroup", "context.AfterFunc", "time.AfterFunc",
		"os.Exit", "log.Fatal", "log.Fatalf", "log.Fatalln"}
	if from == "internal/held" {
		banned = banned[3:]
	}
	if from == "internal/standin" || strings.HasPrefix(from, "examples/") {
		return nil
	}
	ast.Inspect(file, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.GoStmt:
			found = append(found, "a go statement")
		case *ast.SelectorExpr:
			if x, ok := n.X.(*ast.Ident); ok && slices.Contains(banned, x.Name+"."+n.Sel.Name) {
				found = append(found, x.Name+"."+n.Sel.Name)
			}
		}
		return true
	})
	return found
}

func TestLoose(t *testing.T) {
	const text = "package p\nvar all sync.WaitGroup\n" +
		"func f() { go f(); os.Exit(1); context.AfterFunc(c, f); held.Go(f); os.Open(p) }"
	file, err := parser.ParseFile(token.NewFileSet(), "", text, 0)
	if err != nil {
		t.Fatal(err)
	}
	for from, want := range map[string]string{
		"internal/ethernet": "sync.WaitGroup, a go statement, os.Exit, context.AfterFunc",
		"internal/held":     "a go statement, os.Exit",
		"internal/standin":  "",
	} {
		if got := strings.Join(loose(from, file), ", "); got != want {
			t.Errorf("%s has %q, want %q", from, got, want)
		}
	}
}

// Who embeds a network that needs no gRPC does not get it.
func TestOnlyNVLinkBringsGRPC(t *testing.T) {
	for name, want := range map[string]bool{"network/ether": false, "network/ib": false, "network/nvlink": true} {
		out, err := exec.Command("go", "list", "-deps", "./"+name).Output()
		if got := strings.Contains(string(out), "google.golang.org/grpc\n"); err != nil || got != want {
			t.Errorf("%s has gRPC %t, %v", name, got, err)
		}
	}
}

// What is not under internal is promised to others, so it is only what the guide for them lists.
func TestTheGuideListsThePublicPackages(t *testing.T) {
	out, err := exec.Command("go", "list", "-f", `{{if ne .Name "main"}}{{.ImportPath}}{{end}}`, "./...").Output()
	if err != nil {
		t.Fatal(err)
	}
	public := slices.DeleteFunc(strings.Fields(strings.ReplaceAll(string(out), module+"/", "")),
		func(name string) bool { return strings.HasPrefix(name, "internal/") })
	guide, err := os.ReadFile("docs/guides/embed.md")
	if err != nil {
		t.Fatal(err)
	}
	var listed []string
	text, _, _ := strings.Cut(string(guide), "\n## ")
	for _, row := range regexp.MustCompile("(?m)^\\| `([^`]+)` \\|").FindAllStringSubmatch(text, -1) {
		listed = append(listed, row[1])
	}
	if slices.Sort(listed); !slices.Equal(listed, slices.Sorted(slices.Values(public))) {
		t.Errorf("docs/guides/embed.md lists\n%q, and others can import\n%q", listed, public)
	}
}

func TestLayers(t *testing.T) {
	r := repocheck.Open(t, ".")
	r.Layers(t, repocheck.Layers{May: layers, Guarded: guarded, ForTests: []string{"internal/standin"}})
	for _, file := range r.Files() {
		from := path.Dir(file)
		if _, code := layers[from]; !code || from == "." || from == "internal/command" || !strings.HasSuffix(file, ".go") ||
			strings.HasSuffix(file, "_test.go") {
			continue
		}
		parsed, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		for _, word := range loose(from, parsed) {
			t.Errorf("%s has %s: a panic there, or the call, would end the program that this runs in", file, word)
		}
	}
	// Parliament embeds packages of this module.
	if mod, err := os.ReadFile("go.mod"); err != nil || strings.Contains(string(mod), "github.com/sineferro/parliament") {
		t.Errorf("go.mod must not need parliament: %v", err)
	}
}

// make check runs every step of CI, but for these.
func TestWorkflows(t *testing.T) {
	repocheck.Open(t, ".").Workflows(t, repocheck.Workflows{
		Skip: map[string]string{
			"container.yml":   "it only publishes the image of a release",
			"integration.yml": "it needs checkouts of parliament and cuckoo",
			"release.yml":     "it only publishes a release",
		},
		Except: map[string]string{
			"make profile":                 "it measures, and judges nothing",
			"make device":                  "it fetches QEMU and a guest",
			"make ibsim":                   "it needs the libraries of InfiniBand",
			"make infiniband":              "it needs ibsim and OpenSM",
			"make test-image":              "it needs containers",
			"install OpenSM and the tools": "it sets up the runner",
			"install mtools, and open KVM where there is one": "it sets up the runner",
		},
		RollUp: "verdict",
	})
}

// The patches to ibsim name the licence of ibsim, whose text is beside them.
func TestEveryFileNamesItsLicense(t *testing.T) {
	r := repocheck.Open(t, ".")
	r.SPDX(t, "Apache-2.0")
	const dir = "third-party/ibsim"
	patches := 0
	for _, file := range append(r.Files(), dir+"/LICENSE") {
		want := "\nLicense: the OpenIB.org BSD license"
		switch {
		case file == dir+"/LICENSE":
			want = "Redistribution and use in source and binary forms"
		case path.Dir(file) == dir && strings.HasSuffix(file, ".patch"):
			patches++
		default:
			continue
		}
		if text, err := os.ReadFile(file); err != nil || !strings.Contains("\n"+string(text), want) {
			t.Errorf("%s has no %q: %v", file, want, err)
		}
	}
	if patches == 0 {
		t.Error("there is no patch, so nothing was looked at")
	}
}
