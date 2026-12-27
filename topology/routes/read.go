// SPDX-License-Identifier: Apache-2.0

package routes

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"math/big"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/sineferro/flightpath/topology"
)

const (
	maxLine  = 1 << 12
	maxInput = 1 << 32
	unread   = 0xFF // no service level
)

// ErrRead is for input that is not what the tool writes. It is told by its line and never quoted.
var ErrRead = errors.New("not understood")

// lines calls each for every line with its number, and end after the last.
func lines(r io.Reader, what string, most int64, each func(line string) error, end func() error) error {
	rest := &io.LimitedReader{R: r, N: most}
	in := bufio.NewScanner(rest)
	in.Buffer(nil, maxLine)
	in.Split(whole)
	number := 1
	fail := func(err error) error { return fmt.Errorf("routes: %s, line %d: %w", what, number, err) }
	for ; in.Scan(); number++ {
		if err := each(in.Text()); err != nil {
			return fail(err)
		}
	}
	if errors.Is(in.Err(), bufio.ErrTooLong) || rest.N <= 0 {
		return fail(ErrSize)
	} else if in.Err() != nil {
		return fail(in.Err())
	}
	if err := end(); err != nil {
		return fail(err)
	}
	return nil
}

// whole is bufio.ScanLines, but a last line that does not end was cut off, and half a number is one too.
func whole(data []byte, last bool) (int, []byte, error) {
	if last && len(data) > 0 && !bytes.Contains(data, []byte("\n")) {
		return 0, nil, fmt.Errorf("%w: it ends within a line", ErrRead)
	}
	return bufio.ScanLines(data, last)
}

var (
	nodeLine  = regexp.MustCompile(`^(Switch|Ca|Rt)\s+\d+\s+"([SHR]-[0-9a-f]{16})"\s*#\s*"(.*)"(.*)$`)
	portLine  = regexp.MustCompile(`^\[(\d+)\][^"]*"([SHR]-[0-9a-f]{16})"\[(\d+)\]([^#]*#(.*))$`)
	ownLID    = regexp.MustCompile(`^\s*lid (\d+) lmc (\d+)\s`)
	switchLID = regexp.MustCompile(`^ (?:enhanced|base) port 0 lid (\d+) lmc \d+`)
	speed     = regexp.MustCompile(`.*" lid \d+ (\S+?)x(\S+)`)
)

// number is of digits that a pattern found.
func number(digits string, base, most int) (int, error) {
	n, err := strconv.ParseUint(digits, base, 31)
	if err != nil || int(n) > most { // #nosec G115 -- 31 bits
		return 0, ErrRead
	}
	return int(n), nil // #nosec G115 -- 31 bits
}

// readLID is digits as a LID, and small as a number that fits a byte: each is read at the size that it is kept in.
func readLID(digits string, base int) (uint16, error) {
	n, err := strconv.ParseUint(digits, base, 16)
	if err != nil || n > MaxLID {
		return 0, ErrRead
	}
	return uint16(n), nil
}

func small(digits string, most uint8) (uint8, error) {
	n, err := strconv.ParseUint(digits, 10, 8)
	if err != nil || uint8(n) > most {
		return 0, ErrRead
	}
	return uint8(n), nil
}

// ReadTopology reads what ibnetdiscover prints. Nodes have its ids for names, S-<GUID> for a switch, and a terminal has the port
// too: H-<GUID>[1].
func ReadTopology(r io.Reader) (Parts, error) {
	var p Parts
	var node, about string // whose ports come
	terminal := false
	cabled := map[End]bool{}
	nodeAt := func(line string) error {
		m := nodeLine.FindStringSubmatch(line)
		if m == nil {
			return ErrRead
		}
		if node, terminal, about = m[2], m[1] != "Switch", m[3]; terminal {
			return nil
		}
		own := switchLID.FindStringSubmatch(m[4])
		if own == nil {
			return ErrRead
		}
		lid, err := readLID(own[1], 10)
		p.Switches = append(p.Switches, Switch{Name: node, Description: about, LID: lid})
		return err
	}
	portAt := func(line string) error {
		m := portLine.FindStringSubmatch(line)
		if m == nil || node == "" {
			return ErrRead
		}
		port, err := number(m[1], 10, maxPort)
		far, err2 := number(m[3], 10, maxPort)
		if err = errors.Join(err, err2); err != nil {
			return ErrRead
		}
		from, to := End{node, port}, End{m[2], far}
		if terminal {
			own := ownLID.FindStringSubmatch(m[5])
			if own == nil {
				return ErrRead
			}
			lid, err := readLID(own[1], 10)
			lmc, err2 := small(own[2], maxLMC)
			if errors.Join(err, err2) != nil {
				return ErrRead
			}
			from = adapter(from)
			p.Terminals = append(p.Terminals, Terminal{from.Node, about, lid, lmc})
		}
		if !strings.HasPrefix(to.Node, "S-") {
			to = adapter(to)
		}
		if cabled[from] {
			return nil
		}
		cabled[from], cabled[to] = true, true
		s := speed.FindStringSubmatch(m[4])
		if s == nil {
			return ErrRead
		}
		width, err := number(s[1], 10, 12)
		rate, err2 := topology.LaneRate(s[2])
		if errors.Join(err, err2) != nil {
			return ErrRead
		}
		p.Cables = append(p.Cables, Cable{from, to, rate.Mul(rate, big.NewRat(int64(width), 1))})
		return nil
	}
	err := lines(r, "topology", maxInput, func(line string) error {
		kind, _, _ := strings.Cut(line, "\t")
		switch {
		case line == "":
			node = ""
		case line[0] == '[':
			return portAt(line)
		case kind == "Switch" || kind == "Ca" || kind == "Rt":
			return nodeAt(line)
		}
		return nil
	}, func() error {
		if len(p.Switches) == 0 {
			return fmt.Errorf("%w: it has no switch", ErrRead)
		}
		return nil
	})
	return p, err
}

func adapter(e End) End { return End{fmt.Sprintf("%s[%d]", e.Node, e.Port), e.Port} }

var (
	tableLine = regexp.MustCompile(`^Unicast lids \[.*?\] of switch .*?guid 0x([0-9a-f]{16}) \(`)
	entryLine = regexp.MustCompile(`^0x([0-9a-f]{4}) (\d{3})\s`)
	tableEnd  = regexp.MustCompile(`^\d+ (?:valid )?lids dumped\s*$`)
)

// ReadTables reads the forwarding tables of the switches in p: opensm-lfts.dump of OpenSM, or what ibroute prints for one switch
// after the other. Each switch has to have one, with its LIDs in order.
func ReadTables(r io.Reader, p *Parts) error {
	at := map[string]int{}
	for i, s := range p.Switches {
		at[s.Name] = i
		p.Switches[i].Table = nil
	}
	var table *[]uint8 // that is open
	return lines(r, "tables", maxInput, func(line string) error {
		if m := tableLine.FindStringSubmatch(line); m != nil {
			i, known := at["S-"+m[1]]
			if !known || table != nil || p.Switches[i].Table != nil {
				return ErrRead
			}
			table = &p.Switches[i].Table
			*table = []uint8{}
		} else if m := entryLine.FindStringSubmatch(line); m != nil && table != nil {
			lid, err := readLID(m[1], 16)
			port, err2 := small(m[2], NoPort)
			if errors.Join(err, err2) != nil {
				return ErrRead
			}
			if int(lid) < len(*table) {
				return fmt.Errorf("%w: a LID that does not come after the last", ErrRead)
			}
			*table = append(*table, slices.Repeat([]uint8{NoPort}, int(lid)-len(*table))...)
			*table = append(*table, port)
		} else if tableEnd.MatchString(line) && table != nil {
			table = nil
		} else if table == nil || !strings.HasPrefix(line, " ") {
			return ErrRead
		}
		return nil
	}, func() error {
		if table != nil || slices.ContainsFunc(p.Switches, func(s Switch) bool { return s.Table == nil }) {
			return fmt.Errorf("%w: it ends before each switch has a whole table", ErrRead)
		}
		return nil
	})
}

var (
	lanesLine = regexp.MustCompile(`^(Switch|Channel Adapter|Router) 0x[0-9a-f]+, base LID (\d+), "`)
	lanesRow  = regexp.MustCompile(`^(\d+)\s+(\d+)\s*:((?:\s+\d+){16})\s*$`)
)

// ReadLanes reads opensm-sl2vl.dump of OpenSM, which it writes where it sets SL2VL tables. Each switch has to have one. Those of
// terminals are passed over: a cable from a terminal is in no cycle. Where lanes are set, levels matter, so Deadlock has no
// answer until ReadPaths or the caller has given them.
func ReadLanes(r io.Reader, p *Parts) error {
	at := map[uint16]int{}
	for i, s := range p.Switches {
		at[s.LID] = i
		p.Switches[i].Lanes = nil
	}
	if p.SL == nil {
		p.SL = func(uint16, uint16) (uint8, bool) { return 0, false }
	}
	var lanes map[[2]uint8][16]uint8
	return lines(r, "lanes", maxInput, func(line string) error {
		if m := lanesLine.FindStringSubmatch(line); m != nil {
			lid, err := readLID(m[2], 10)
			if lanes = nil; m[1] != "Switch" || err != nil {
				return err
			}
			i, known := at[lid]
			if !known || p.Switches[i].Lanes != nil {
				return ErrRead
			}
			lanes = map[[2]uint8][16]uint8{}
			p.Switches[i].Lanes = lanes
		} else if m := lanesRow.FindStringSubmatch(line); m != nil {
			in, err := small(m[1], maxPort)
			out, err2 := small(m[2], maxPort)
			var row [16]uint8
			for sl, digits := range strings.Fields(m[3]) {
				vl, err := small(digits, management)
				if err != nil {
					return err
				}
				row[sl] = vl
			}
			if lanes != nil {
				lanes[[2]uint8{in, out}] = row
			}
			return errors.Join(err, err2)
		} else if line != "" && line[0] != '#' {
			return ErrRead
		}
		return nil
	}, func() error {
		if slices.ContainsFunc(p.Switches, func(s Switch) bool { return s.Lanes == nil }) {
			return fmt.Errorf("%w: it ends before each switch has a table", ErrRead)
		}
		return nil
	})
}

// ReadPaths reads the service levels from path records as saquery prints them, between the terminals of p. OpenSM tells them to
// who asks for a path, and writes them to no file of its own. Records of one pair have to have one level. A byte is kept for each
// pair of LIDs, and the input may be as long as that many records are.
func ReadPaths(r io.Reader, p *Parts) error {
	place, lids := slices.Repeat([]int32{-1}, 1<<16), int32(0)
	for _, t := range p.Terminals {
		for i := range uint16(1) << min(t.LMC, maxLMC) {
			place[t.LID+i] = lids
			lids++
		}
	}
	levels := make([][]uint8, lids)
	p.SL = func(slid, dlid uint16) (uint8, bool) {
		from, to := place[slid], place[dlid]
		if from < 0 || to < 0 || levels[from] == nil || levels[from][to] == unread {
			return 0, false
		}
		return levels[from][to], true
	}
	names := []string{"dlid", "slid", "sl"}
	record := []int{-1, -1, -1}
	keep := func() error {
		if slices.Max(record) < 0 {
			return nil
		}
		if slices.Min(record) < 0 {
			return ErrRead
		}
		if from, to := place[record[1]], place[record[0]]; from >= 0 && to >= 0 {
			if levels[from] == nil {
				levels[from] = slices.Repeat([]uint8{unread}, int(lids))
			}
			sl := uint8(record[2]) // #nosec G115 -- virtualLanes
			if had := levels[from][to]; had != unread && had != sl {
				return fmt.Errorf("%w: two service levels for one pair of LIDs", ErrRead)
			}
			levels[from][to] = sl
		}
		record[0], record[1], record[2] = -1, -1, -1
		return nil
	}
	all := int64(lids) + int64(len(p.Switches))
	return lines(r, "paths", maxLine*all*all, func(line string) error {
		if strings.HasPrefix(line, "PathRecord dump:") {
			return keep()
		}
		name, value, _ := strings.Cut(line, ".")
		field := slices.Index(names, strings.TrimSpace(name))
		if field < 0 {
			return nil
		}
		value, base, most := strings.TrimSpace(strings.TrimLeft(value, ".")), 10, MaxLID
		if strings.HasPrefix(value, "0x") {
			value, base = value[2:], 16
		}
		if names[field] == "sl" {
			most = virtualLanes - 1
		}
		n, err := number(value, base, most)
		if record[field] >= 0 || err != nil {
			return ErrRead
		}
		record[field] = n
		return nil
	}, keep)
}
