// SPDX-License-Identifier: Apache-2.0

package cabling

import (
	"cmp"
	"fmt"
	"io"
	"maps"
	"math/big"
	"regexp"
	"slices"
	"strings"

	"github.com/sineferro/flightpath/topology/rails"
	"github.com/sineferro/flightpath/yamlfile"
)

// MaxBytes is the most that the file of a network may have.
const MaxBytes = 16 << 20

const (
	apiVersion = "flightpath/v0"
	fileKind   = "Network"
)

type file struct {
	APIVersion string                `yaml:"apiVersion"`
	Kind       string                `yaml:"kind"`
	Technology string                `yaml:"technology"`
	Lanes      int                   `yaml:"lanes"`
	Shape      string                `yaml:"shape"`
	Blocking   string                `yaml:"blocking"`
	Throughput string                `yaml:"throughput"`
	Rails      int                   `yaml:"rails"`
	Tolerance  fileTolerance         `yaml:"tolerance"`
	AcceptedBy string                `yaml:"deviationAcceptedBy"`
	Adapters   []fileAdapter         `yaml:"adapters"`
	Hosts      map[string]fileHost   `yaml:"hosts"`
	Switches   map[string]fileSwitch `yaml:"switches"`
	Cables     []fileCable           `yaml:"cables"`
}

type fileTolerance struct {
	Blocking   string `yaml:"blocking"`
	Throughput string `yaml:"throughput"`
	Cables     int    `yaml:"cables"`
}

type fileAdapter struct {
	Rail  int `yaml:"rail"`
	Plane int `yaml:"plane"`
}

type fileHost struct {
	Group string `yaml:"group"`
}

type fileSwitch struct {
	Level int    `yaml:"level"`
	Plane int    `yaml:"plane"`
	Group string `yaml:"group"`
	Ports int    `yaml:"ports"`
	Hosts int    `yaml:"hosts"`
}

type fileCable struct {
	A string `yaml:"a"`
	B string `yaml:"b"`
}

// Write writes a design as a file that people can read and change, with a comment over it.
func (d *Design) Write(w io.Writer, comment string) error {
	var b strings.Builder
	for line := range strings.SplitSeq(comment, "\n") {
		b.WriteString(strings.TrimRight("# "+line, " ") + "\n")
	}
	fmt.Fprintf(&b, "apiVersion: %s\nkind: %s\ntechnology: %s\nlanes: %d\nshape: %s\n", apiVersion, fileKind, d.Technology,
		d.Lanes, d.Shape)
	if d.Blocking != nil {
		fmt.Fprintf(&b, "blocking: %q\n", Ratio(d.Blocking))
	}
	if d.Throughput != nil {
		fmt.Fprintf(&b, "throughput: %q\n", d.Throughput.RatString())
	}
	if d.Rails > 0 {
		fmt.Fprintf(&b, "rails: %d\n", d.Rails)
	}
	names := d.ports()
	fmt.Fprintf(&b, "adapters: # the ports of every host in their order%s\n",
		when(len(names.host) > 0, ", from "+strings.Join(names.host[:min(1, len(names.host))], "")+" on"))
	for _, l := range d.Adapters {
		fmt.Fprintf(&b, "  - {%splane: %d}\n", when(l.Rail > 0, fmt.Sprintf("rail: %d, ", l.Rail)), l.Plane)
	}
	b.WriteString("hosts:\n")
	var rows [][]string
	for _, h := range d.Hosts {
		rows = append(rows, []string{h.Name, h.Group})
	}
	for _, r := range Rows(rows) {
		fmt.Fprintf(&b, "  %q: {%s}\n", r[0], when(r[1] != "", fmt.Sprintf("group: %q", r[1])))
	}
	fmt.Fprintf(&b, "switches: # of the ports, from %s1 on, the first are for hosts, as many as hosts says\n", names.prefix)
	for from := 0; from < len(d.Switches); {
		is, to := d.Switches[from], from
		for rows = nil; to < len(d.Switches); to++ {
			s := d.Switches[to]
			if s.Level != is.Level || s.Plane != is.Plane || s.Hosts != is.Hosts || s.Ports != is.Ports {
				break
			}
			rows = append(rows, []string{s.Name, s.Group})
		}
		for _, r := range Rows(rows) {
			fmt.Fprintf(&b, "  %q: {level: %d, plane: %d, %sports: %d, hosts: %d}\n", r[0], is.Level, is.Plane,
				when(r[1] != "", fmt.Sprintf("group: %q, ", r[1])), is.Ports, is.Hosts)
		}
		from = to
	}
	b.WriteString("cables:\n")
	rows = nil
	for _, c := range d.Cables {
		rows = append(rows, []string{names.text(c.A), names.text(c.B)})
	}
	for _, r := range Rows(rows) {
		fmt.Fprintf(&b, "  - {a: %q, b: %q}\n", r[0], r[1])
	}
	if b.Len() > MaxBytes {
		return fmt.Errorf("%w: its file would be larger than %d bytes", ErrAsk, MaxBytes)
	}
	_, err := io.WriteString(w, b.String())
	return err
}

func when(is bool, text string) string {
	if is {
		return text
	}
	return ""
}

var nameForm = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// Read reads the file of a network, also one that people have changed. Hosts and switches come in the order of their names. What
// is broken in it is ErrBroken, and what is not YAML of these keys a *yamlfile.Error too; a network that is not what it was meant
// to be is not broken.
func Read(r io.Reader) (*Design, error) {
	var f file
	if err := yamlfile.Read(r, MaxBytes, yamlfile.Head{Version: apiVersion, Kind: fileKind}, ErrBroken, &f); err != nil {
		return nil, err
	}
	return f.design()
}

func (f *file) design() (*Design, error) {
	d := &Design{Network: &Network{}, Technology: f.Technology, Lanes: f.Lanes, Shape: f.Shape, Rails: f.Rails,
		AcceptedBy: f.AcceptedBy, Tolerance: Tolerance{Cables: f.Tolerance.Cables}}
	switch {
	case f.Technology == "" || f.Lanes < 1:
		return nil, fmt.Errorf("%w: it needs a technology and lanes", ErrBroken)
	case f.Shape != "" && f.Shape != FatTree && f.Shape != Classic:
		return nil, fmt.Errorf("%w: shape %q is not %s or %s", ErrBroken, f.Shape, FatTree, Classic)
	case f.Rails < 0 || f.Rails > MaxAdapters || f.Tolerance.Cables < 0:
		return nil, fmt.Errorf("%w: %d rails, or a tolerance of %d cables", ErrBroken, f.Rails, f.Tolerance.Cables)
	}
	if _, err := Family(f.Technology); err != nil {
		return nil, fmt.Errorf("%w: %w: it is as NDR, NVLink or \"Ethernet 25\"", ErrBroken, err)
	}
	var ok bool
	if d.Blocking, ok = ReadRatio(f.Blocking); !ok && f.Blocking != "" {
		return nil, fmt.Errorf("%w: blocking %q is no ratio as 2:1", ErrBroken, f.Blocking)
	}
	if d.Tolerance.Blocking, ok = ReadRatio(f.Tolerance.Blocking); !ok && f.Tolerance.Blocking != "" {
		return nil, fmt.Errorf("%w: tolerance.blocking %q is no ratio as 2:1", ErrBroken, f.Tolerance.Blocking)
	}
	if d.Throughput, ok = readPart(f.Throughput); !ok && f.Throughput != "" {
		return nil, fmt.Errorf("%w: throughput %q is no part of 1 as 1/2", ErrBroken, f.Throughput)
	}
	if d.Tolerance.Throughput, ok = readPart(f.Tolerance.Throughput); !ok && f.Tolerance.Throughput != "" {
		return nil, fmt.Errorf("%w: tolerance.throughput %q is no part of 1 as 1/2", ErrBroken, f.Tolerance.Throughput)
	}
	switch t := d.Tolerance; {
	case t.Blocking != nil && (d.Blocking == nil || t.Blocking.Cmp(d.Blocking) < 0):
		return nil, fmt.Errorf("%w: tolerance.blocking is of a blocking that is there, and not below it", ErrBroken)
	case t.Throughput != nil && (d.Throughput == nil || t.Throughput.Cmp(d.Throughput) > 0):
		return nil, fmt.Errorf("%w: tolerance.throughput is of a throughput that is there, and not above it", ErrBroken)
	case t.Cables > 0 && d.Shape == "" && d.Rails == 0:
		return nil, fmt.Errorf("%w: tolerance.cables is of a shape or rails, and there are none", ErrBroken)
	}
	for i, a := range f.Adapters {
		if a.Rail < 0 || a.Rail > MaxAdapters || a.Plane < 1 || a.Plane > rails.MaxPlanes {
			return nil, fmt.Errorf("%w: adapter %d has rail %d in plane %d", ErrBroken, i+1, a.Rail, a.Plane)
		}
		d.Adapters = append(d.Adapters, rails.Label{Rail: a.Rail, Plane: a.Plane})
	}
	for _, key := range keys(f.Hosts) {
		rows, err := expand(key, f.Hosts[key].Group)
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			if !nameForm.MatchString(r[0]) {
				return nil, fmt.Errorf("%w: host %q is no name of lower-case letters, digits and inner hyphens", ErrBroken, r[0])
			}
			if d.Hosts = append(d.Hosts, Host{r[0], r[1]}); len(d.Hosts) > MaxHosts {
				return nil, fmt.Errorf("%w: it has more than %d hosts", ErrBroken, MaxHosts)
			}
		}
	}
	for _, key := range keys(f.Switches) {
		s := f.Switches[key]
		rows, err := expand(key, s.Group)
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			d.Switches = append(d.Switches, Switch{r[0], s.Level, r[1], s.Plane, s.Hosts, s.Ports})
			switch {
			case !nameForm.MatchString(r[0]):
				return nil, fmt.Errorf("%w: switch %q is no name of lower-case letters, digits and inner hyphens", ErrBroken,
					r[0])
			case s.Ports > MaxRadix:
				return nil, fmt.Errorf("%w: switch %q has more than %d ports", ErrBroken, r[0], MaxRadix)
			case len(d.Switches) > rails.MaxSwitches:
				return nil, fmt.Errorf("%w: it has more than %d switches", ErrBroken, rails.MaxSwitches)
			}
		}
	}
	if err := d.checkNodes(); err != nil {
		return nil, err
	}
	names := d.ports()
	if len(names.number) != len(d.Adapters) {
		return nil, fmt.Errorf("%w: adapters of NVLink all have a rail, or none has", ErrBroken)
	}
	for _, c := range f.Cables {
		rows, err := expand(c.A, c.B)
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			a, errA := names.read(r[0])
			b, errB := names.read(r[1])
			if err := cmp.Or(errA, errB); err != nil {
				return nil, err
			}
			if d.join(a.Name, a.Port, b.Name, b.Port); len(d.Cables) > maxCables {
				return nil, fmt.Errorf("%w: more than %d cables", ErrBroken, maxCables)
			}
		}
	}
	slices.SortFunc(d.Hosts, func(a, b Host) int { return byNumbers(a.Name, b.Name) })
	slices.SortFunc(d.Switches, func(a, b Switch) int { return byNumbers(a.Name, b.Name) })
	return d, d.checkCables()
}

// byNumbers has host-2 before host-10.
func byNumbers(a, b string) int {
	return slices.CompareFunc(pieces.FindAllString(a, -1), pieces.FindAllString(b, -1), func(x, y string) int {
		n, okN := number(x)
		m, okM := number(y)
		if okN && okM {
			return n - m
		}
		return strings.Compare(x, y)
	})
}

func keys[V any](m map[string]V) []string { return slices.Sorted(maps.Keys(m)) }

// ReadRatio reads a blocking factor as Ratio writes it.
func ReadRatio(text string) (*big.Rat, bool) {
	down, up, _ := strings.Cut(text, ":")
	x, okX := number(down)
	y, okY := number(up)
	if !okX || !okY || x == 0 || y == 0 {
		return nil, false
	}
	return big.NewRat(int64(x), int64(y)), true
}

// readPart reads a worst-case throughput, which is above 0 and at most 1: 1/2 or 1.
func readPart(text string) (*big.Rat, bool) {
	part, of, divided := strings.Cut(text, "/")
	x, okX := number(part)
	y, okY := number(of)
	if !divided {
		y, okY = 1, true
	}
	if !okX || !okY || x == 0 || x > y {
		return nil, false
	}
	return big.NewRat(int64(x), int64(y)), true
}
