// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"go/ast"
	"go/constant"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io/fs"
	"maps"
	"math"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

const sources = "docs/math/sources.md"

var (
	link    = regexp.MustCompile(`\]\(([^)\s]+)\)`)
	heading = regexp.MustCompile(`(?m)^##+ (.+)$`)
	fenced  = regexp.MustCompile("(?ms)^```.*?^```$")
	inline  = regexp.MustCompile("`[^`\n]*`")
	dropped = regexp.MustCompile(`[^a-z0-9 _-]`)
)

// pages has the text of every page that people write or read here, without code: what git tracks, or in an archive all there is.
func pages(t *testing.T) map[string]string {
	t.Helper()
	all := map[string]string{}
	read := func(file string) error {
		if !strings.HasSuffix(file, ".md") || strings.HasPrefix(file, "third_party/") {
			return nil
		}
		text, err := os.ReadFile(file)
		if errors.Is(err, fs.ErrNotExist) {
			return nil // deleted, and git has not heard of it
		}
		all[file] = fenced.ReplaceAllString(string(text), "")
		return err
	}
	var err error
	if _, none := os.Stat(".git"); none == nil {
		var out []byte
		out, err = exec.Command("git", "ls-files", "-z").Output()
		for file := range strings.SplitSeq(string(out), "\x00") {
			err = errors.Join(err, read(file))
		}
	} else {
		err = filepath.WalkDir(".", func(file string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			return read(file)
		})
	}
	if err != nil || len(all) < 20 {
		t.Fatal(len(all), err)
	}
	return all
}

// anchors are the names that GitHub gives the headings of a page. Its title is none of them, as a website may give it none.
func anchors(text string) (all []string) {
	for _, h := range heading.FindAllStringSubmatch(text, -1) {
		title := link.ReplaceAllString(strings.ToLower(h[1]), "")
		all = append(all, strings.ReplaceAll(dropped.ReplaceAllString(title, ""), " ", "-"))
	}
	return all
}

func TestLinksLeadSomewhere(t *testing.T) {
	all := pages(t)
	for page, text := range all {
		for _, m := range link.FindAllStringSubmatch(inline.ReplaceAllString(text, ""), -1) {
			file, anchor, _ := strings.Cut(m[1], "#")
			if strings.Contains(m[1], ":") {
				continue
			}
			target := page
			if file != "" {
				target = path.Join(path.Dir(page), file)
			}
			if _, err := os.Stat(target); err != nil {
				t.Errorf("%s: %v", page, err)
			} else if anchor != "" && !slices.Contains(anchors(all[target]), anchor) {
				t.Errorf("%s: %s has no heading %q", page, target, anchor)
			}
		}
	}
}

// Prose is wrapped, so that a change shows as the lines that changed. Tables cannot be, nor can a long link.
func TestProseIsWrapped(t *testing.T) {
	for page, text := range pages(t) {
		for l := range strings.Lines(text) {
			if !wrapped(l) {
				t.Errorf("%s: a line of %d columns: %.60s", page, len(l)-1, l)
			}
		}
	}
}

func wrapped(l string) bool {
	text := strings.TrimLeft(l, " -")
	return len(l) <= 131 || l[0] == '|' || !strings.Contains(text[:min(len(text), 100)], " ")
}

func TestWrapped(t *testing.T) {
	long := strings.Repeat("x", 131)
	for l, want := range map[string]bool{
		long[:130] + "\n": true, "two " + long + "\n": false, "- [a](" + long + ")\n": true, "| a | " + long + "\n": true,
		strings.Repeat(" ", 80) + "two " + long[:60] + "\n": false, strings.Repeat(" ", 80) + long[:60] + "\n": true,
	} {
		if got := wrapped(l); got != want {
			t.Errorf("wrapped(%q) = %t", l, got)
		}
	}
}

// Every source has a place where it can be found and is cited, and says what of it was read.
func TestSources(t *testing.T) {
	all := pages(t)
	cited := map[string]bool{}
	for page, text := range all {
		for _, m := range link.FindAllStringSubmatch(text, -1) {
			if file, key, _ := strings.Cut(m[1], "#"); page != sources && path.Base(file) == path.Base(sources) {
				cited[key] = true
			}
		}
	}
	entries := strings.Split(all[sources], "\n### ")[1:]
	for _, e := range entries {
		name, text, _ := strings.Cut(e, "\n")
		if !cited[strings.ToLower(name)] {
			t.Errorf("%s is cited nowhere", name)
		}
		if !strings.Contains(text, "](https://") {
			t.Errorf("%s has no link", name)
		}
		if !strings.Contains(text, "\n- Read: ") && !strings.Contains(text, "\n- Not read: ") {
			t.Errorf("%s does not say what of it was read", name)
		}
	}
	if len(entries) < 20 {
		t.Errorf("only %d sources", len(entries))
	}
}

// What the pages on the figures name as `package.Name` is there, tests too.
func TestThePagesNameWhatIsThere(t *testing.T) {
	name := regexp.MustCompile("`((?:topology|rails|dragonfly|routes|report|cabling)\\.[A-Z]\\w*(?:\\.[A-Z]\\w*)?)`")
	there := map[string]bool{}
	for _, dir := range []string{"topology", "topology/rails", "topology/dragonfly", "topology/routes", "topology/report",
		"topology/cabling"} {
		files, err := filepath.Glob(dir + "/*.go")
		if err != nil {
			t.Fatal(err)
		}
		for _, file := range files {
			parsed, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.SkipObjectResolution)
			if err != nil {
				t.Fatal(err)
			}
			for _, d := range parsed.Decls {
				for _, n := range declared(d) {
					there[path.Base(dir)+"."+n] = true
				}
			}
		}
	}
	named := 0
	for page, text := range pages(t) {
		if path.Dir(page) != path.Dir(sources) {
			continue
		}
		for _, m := range name.FindAllStringSubmatch(text, -1) {
			if named++; !there[m[1]] {
				t.Errorf("%s names %s, which is not there", page, m[1])
			}
		}
	}
	if named < 40 {
		t.Errorf("the pages name only %d", named)
	}
}

// declared are the names of a declaration, a method's after that of its type.
func declared(d ast.Decl) (names []string) {
	switch d := d.(type) {
	case *ast.FuncDecl:
		if d.Recv == nil {
			return []string{d.Name.Name}
		}
		of := d.Recv.List[0].Type
		if star, ok := of.(*ast.StarExpr); ok {
			of = star.X
		}
		if id, ok := of.(*ast.Ident); ok {
			return []string{id.Name + "." + d.Name.Name}
		}
	case *ast.GenDecl:
		for _, s := range d.Specs {
			switch s := s.(type) {
			case *ast.TypeSpec:
				names = append(names, s.Name.Name)
			case *ast.ValueSpec:
				for _, id := range s.Names {
					names = append(names, id.Name)
				}
			}
		}
	}
	return names
}

func TestPagesArePlain(t *testing.T) {
	for page, text := range pages(t) {
		for n, line := range strings.Split(text, "\n") {
			for _, r := range line {
				if r > 126 {
					t.Errorf("%s:%d has %q", page, n+1, r)
				}
			}
		}
	}
}

// Each constant that docs/bounds.md names has a value that its row gives as the limit.
func TestTheBoundsAreThoseOfTheCode(t *testing.T) {
	text, err := os.ReadFile("docs/bounds.md")
	if err != nil {
		t.Fatal(err)
	}
	named, known := 0, map[string]map[string]int64{}
	for l := range strings.Lines(string(text)) {
		cells := strings.Split(l, "|")
		if len(cells) < 5 {
			continue
		}
		of := ""
		for _, m := range inline.FindAllString(cells[3], -1) {
			dir, name, whole := strings.Cut(strings.Trim(m, "`"), ".")
			if whole {
				of = dir
			} else {
				name = dir
			}
			if known[of] == nil {
				known[of] = map[string]int64{}
				for dir := range layers {
					if path.Base(dir) == of {
						maps.Copy(known[of], limits(t, dir))
					}
				}
			}
			named++
			if got, there := known[of][name]; !there {
				t.Errorf("docs/bounds.md names %s.%s, which is no constant", of, name)
			} else if !slices.Contains(amounts(cells[2]), got) {
				t.Errorf("%s.%s is %d, and docs/bounds.md says%s", of, name, got, cells[2])
			}
		}
	}
	if named < 60 {
		t.Errorf("docs/bounds.md names only %d constants", named)
	}
}

var amount = regexp.MustCompile(`(\d+)(?:\^(\d+))?(?: (KiB|MiB|GiB|s|min|h)\b)?`)

// amounts are the numbers in a text, and those with a unit in bytes or nanoseconds too.
func amounts(text string) (all []int64) {
	units := map[string]int64{"KiB": 1 << 10, "MiB": 1 << 20, "GiB": 1 << 30,
		"s": int64(time.Second), "min": int64(time.Minute), "h": int64(time.Hour)}
	for _, m := range amount.FindAllStringSubmatch(text, -1) {
		n, _ := strconv.ParseInt(m[1], 10, 64)
		if m[2] != "" {
			power, _ := strconv.Atoi(m[2])
			n = int64(math.Pow(float64(n), float64(power)))
		}
		all = append(all, n)
		if unit := units[m[3]]; unit != 0 {
			all = append(all, n*unit)
		}
	}
	return all
}

// limits are the constants of a package, and its variables that begin with one, as tests lower those. A length of time is in
// nanoseconds.
func limits(t *testing.T, dir string) map[string]int64 {
	t.Helper()
	files, err := filepath.Glob(dir + "/*.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	var parsed []*ast.File
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, file, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		parsed = append(parsed, f)
	}
	info := types.Info{Types: map[ast.Expr]types.TypeAndValue{}}
	// What is wrong for want of the other imports is nothing to a constant.
	conf := types.Config{Importer: onlyTime{importer.ForCompiler(fset, "source", nil)}, Error: func(error) {},
		IgnoreFuncBodies: true}
	pkg, _ := conf.Check(dir, fset, parsed, &info)
	all := map[string]int64{}
	add := func(name string, v constant.Value) {
		if v == nil || v.Kind() == constant.String || v.Kind() == constant.Bool {
			return
		}
		if n, whole := constant.Int64Val(constant.ToInt(v)); whole {
			all[name] = n
		}
	}
	for _, name := range pkg.Scope().Names() {
		if c, is := pkg.Scope().Lookup(name).(*types.Const); is {
			add(name, c.Val())
		}
	}
	for _, i := range info.InitOrder {
		add(i.Lhs[0].Name(), info.Types[i.Rhs].Value)
	}
	return all
}

type onlyTime struct{ types.Importer }

func (i onlyTime) Import(name string) (*types.Package, error) {
	if name != "time" {
		return nil, errors.New("not needed")
	}
	return i.Importer.Import(name)
}
