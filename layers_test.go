// SPDX-License-Identifier: Apache-2.0

package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

const module = "github.com/sineferro/flightpath"

// layers has what each package may import of this module, from the lowest up, and of what lets it speak to the world.
// CLAUDE.md says why.
var layers = map[string][]string{
	"internal/held":        {},
	"fabric":               {},
	"internal/partition":   {},
	"internal/union":       {},
	"internal/credentials": {},
	"topology":             {"internal/union"},
	"topology/rails":       {"topology", "internal/union"},
	"topology/dragonfly":   {"topology", "internal/union"},
	"topology/routes":      {"topology"},
	"topology/cabling":     {"yamlfile", "topology", "topology/rails", "topology/dragonfly"},
	"topology/words":       {},
	"topology/report": {"topology", "topology/rails", "topology/dragonfly", "topology/cabling", "topology/words",
		"internal/union"},
	"internal/ethernet/tunnel": {},
	"internal/ethernet":        {"fabric", "internal/held", "internal/ethernet/tunnel", "golang.org/x/sys/unix"},
	"internal/infiniband/wire": {},
	"internal/infiniband":      {"fabric", "internal/held", "internal/partition", "internal/infiniband/wire", "os/exec"},
	"internal/nmxc/pb":         {"google.golang.org/grpc"},
	"nmxc/gpuid":               {"fabric", "internal/held", "net/http"},
	"internal/nmxc":            {"fabric", "internal/held", "internal/partition", "internal/nmxc/pb", "google.golang.org/grpc"},
	"internal/ufm":             {"fabric", "internal/held", "internal/partition", "internal/infiniband", "net/http"},
	"internal/gate":            {"fabric", "internal/held"},
	"network":                  {"fabric", "internal/credentials", "internal/held"},
	"network/ether":            {"fabric", "network", "internal/ethernet"},
	"network/ib": {"fabric", "network", "internal/infiniband", "internal/credentials", "internal/gate", "internal/held",
		"internal/partition", "internal/ufm"},
	"network/nvlink": {"fabric", "network", "internal/credentials", "internal/gate", "internal/held", "internal/nmxc",
		"internal/partition", "nmxc/gpuid"},
	"internal/site": {"fabric", "network", "internal/held", "operator"},
	"operator":      {"net/http", "github.com/danielgtaylor/huma/v2"}, // nothing of this module, so that it can move
	"program":       {},                                               // the same
	"yamlfile":      {},                                               // the same
	"api":           {"internal/api"},
	"internal/api": {"fabric", "network", "internal/site", "internal/held", "operator", "net/http",
		"github.com/danielgtaylor/huma/v2"},
	"examples/embed":     {"fabric", "network", "network/ether"}, // public packages alone
	"internal/standin":   {"net/http"},                           // for tests
	"internal/reference": {},                                     // the same
	".":                  {"internal/command"},
	"internal/command": {"fabric", "internal/ethernet", "internal/infiniband", "internal/credentials", "internal/gate", "network",
		"network/ether", "network/ib", "network/nvlink", "nmxc/gpuid", "internal/site", "internal/api", "program", "topology",
		"topology/cabling", "topology/rails", "topology/report", "yamlfile", "net/http"},
}

// guarded are the imports from outside the module that only a layer that names them has. None may have parliament's, which
// embeds packages of this module.
var guarded = []string{"net/http", "os/exec", "google.golang.org/grpc", "golang.org/x/sys/unix",
	"github.com/danielgtaylor/huma/v2", "github.com/sineferro/parliament"}

// crossing is what an import breaks, or "".
func crossing(from, imported string) string {
	own, inside := strings.CutPrefix(imported, module+"/")
	if !inside {
		i := slices.IndexFunc(guarded, func(g string) bool { return imported == g || strings.HasPrefix(imported, g+"/") })
		if i < 0 {
			return ""
		}
		own = guarded[i]
	}
	if may, known := layers[from]; !known {
		return from + " is in no layer"
	} else if !slices.Contains(may, own) {
		return from + " may not import " + own
	}
	return ""
}

// loose is what a library may not have, as it can end the whole program: a goroutine that internal/held does not start, and an
// exit.
func loose(from string, file *ast.File) (found []string) {
	banned := []string{"sync.WaitGroup", "context.AfterFunc", "time.AfterFunc",
		"os.Exit", "log.Fatal", "log.Fatalf", "log.Fatalln"}
	switch from {
	case "internal/held":
		banned = banned[3:]
	case "program": // of these only to end the process at a second signal
		banned = slices.Delete(banned, 1, 3)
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
		"program":           "sync.WaitGroup, a go statement, os.Exit",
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
	seen := map[string]bool{}
	err := filepath.WalkDir(".", func(file string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if name := d.Name(); d.IsDir() && file != "." && (name == "testdata" || file == "local" || strings.HasPrefix(name, ".")) {
			return filepath.SkipDir
		}
		if d.IsDir() || !strings.HasSuffix(file, ".go") || strings.HasSuffix(file, "_test.go") {
			return nil
		}
		from := path.Dir(file)
		seen[from] = true
		parsed, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		if own, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.SkipObjectResolution); err != nil {
			return err
		} else if from != "." && from != "internal/command" {
			for _, word := range loose(from, own) {
				t.Errorf("%s has %s: a panic there, or the call, would end the program that this runs in", file, word)
			}
		}
		for _, i := range parsed.Imports {
			imported, err := strconv.Unquote(i.Path.Value)
			if err != nil {
				return err
			}
			if broken := crossing(from, imported); broken != "" {
				t.Errorf("%s: %s", file, broken)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, wrong := range strays(seen) {
		t.Error(wrong)
	}
}

// strays are the packages that are in no layer, also those that import nothing which a layer guards, and the layers of none.
func strays(seen map[string]bool) (wrong []string) {
	for name := range seen {
		if _, known := layers[name]; !known {
			wrong = append(wrong, name+" is in no layer")
		}
	}
	for name := range layers {
		if !seen[name] {
			wrong = append(wrong, name+" has a layer and no code")
		}
	}
	return wrong
}

func TestStrays(t *testing.T) {
	seen := map[string]bool{"new": true}
	for name := range layers {
		seen[name] = name != "fabric"
	}
	got := slices.Sorted(slices.Values(strays(seen)))
	if want := []string{"fabric has a layer and no code", "new is in no layer"}; !slices.Equal(got, want) {
		t.Errorf("%q, want %q", got, want)
	}
}

func TestCrossing(t *testing.T) {
	for _, c := range []struct{ from, imported, want string }{
		{"fabric", module + "/internal/nmxc", "fabric may not import internal/nmxc"},
		{"internal/partition", "net/http", "internal/partition may not import net/http"},
		{"internal/ufm", "google.golang.org/grpc/codes", "internal/ufm may not import google.golang.org/grpc"},
		{"topology", module + "/fabric", "topology may not import fabric"},
		{"internal/command", "github.com/sineferro/parliament/site",
			"internal/command may not import github.com/sineferro/parliament"},
		{"new", module + "/fabric", "new is in no layer"},
		{"internal/nmxc", "google.golang.org/grpc/codes", ""},
		{"fabric", "net/netip", ""},
	} {
		if got := crossing(c.from, c.imported); got != c.want {
			t.Errorf("crossing(%q, %q) = %q, want %q", c.from, c.imported, got, c.want)
		}
	}
}
