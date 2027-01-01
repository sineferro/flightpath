// SPDX-License-Identifier: Apache-2.0

package ethernet

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/internal/ethernet/tunnel"
)

// Split is one part of an Ethernet whose other parts are in other programs. All of them know all cables of the network, by which
// they find the same ways as one that has it whole.
type Split struct {
	part  string
	parts fabric.Parts
	spine string // the address of the spine's program, for a pod

	cables   []fabric.Link         // of the whole network, as its file has them
	byEnd    map[fabric.End]int    // the same by A, whose plug is never moved
	between  []int                 // those from switch to switch
	switches []string              // all, sorted
	number   map[string]int        // of a switch
	edges    map[string]int        // how many cables of hosts a switch has
	same     [sha256.Size / 4]byte // is that of each part that was given the same
}

// NewSplit is the part of that name. Each program is given the same cables and pods.
func NewSplit(pods fabric.Pods, part string, cables []fabric.Link, spine string, isSwitch func(fabric.End) bool) (*Split, error) {
	if isSwitch == nil {
		isSwitch = isCabledSwitch
	}
	parts, err := pods.Divide(cables, isSwitch)
	if err != nil {
		return nil, err
	}
	s := &Split{part: part, parts: parts, spine: spine, cables: cables, byEnd: map[fabric.End]int{}, number: map[string]int{},
		edges: map[string]int{}}
	sum := sha256.New()
	for i, l := range cables {
		s.byEnd[l.A] = i
		if isSwitch(l.A) && isSwitch(l.B) {
			s.between = append(s.between, i)
		}
		for _, ends := range [][2]fabric.End{{l.A, l.B}, {l.B, l.A}} {
			fmt.Fprintf(sum, "%s/%s %s\n", ends[0].Enclosure, ends[0].Port, parts[ends[0].Enclosure])
			if isSwitch(ends[0]) {
				s.number[ends[0].Enclosure] = 0
				if !isSwitch(ends[1]) {
					s.edges[ends[0].Enclosure]++
				}
			}
		}
	}
	copy(s.same[:], sum.Sum(nil))
	s.switches = slices.Sorted(maps.Keys(s.number))
	for i, name := range s.switches {
		s.number[name] = i
	}
	switch {
	case len(parts.Own(part, cables)) == 0:
		return nil, fmt.Errorf("no cable of the network ends in the part %s", part)
	case spine == "" && len(s.peers()) > 0:
		return nil, errNoSpine
	case stateHeader+bytesOf(len(s.between))+bytesOf(len(s.switches)) > tunnel.MaxFrame:
		return nil, fmt.Errorf("a network that is split has %d switches and cables between them at most",
			(tunnel.MaxFrame-stateHeader-2)*8)
	}
	return s, nil
}

var errNoSpine = errors.New("a network that is split needs the address by which the pods come to the spine")

func bytesOf(bits int) int { return (bits + 7) / 8 }

// foreign says whether an enclosure is of another part. What no cable of the file ends at is not.
func (s *Split) foreign(enclosure string) bool {
	if s == nil {
		return false
	}
	part := s.parts[enclosure]
	return part != "" && part != s.part
}

// pod is that of a switch, "" for the spine and for a network in one piece.
func (s *Split) pod(name string) string {
	if s == nil || s.parts[name] == fabric.Spine {
		return ""
	}
	return s.parts[name]
}

// peers are the parts that this one has trunks to.
func (s *Split) peers() (all []string) {
	if s == nil {
		return nil
	}
	for _, i := range s.between {
		a, b := s.parts[s.cables[i].A.Enclosure], s.parts[s.cables[i].B.Enclosure]
		for _, far := range [][2]string{{a, b}, {b, a}} {
			if far[0] == s.part && far[1] != s.part && !slices.Contains(all, far[1]) {
				all = append(all, far[1])
			}
		}
	}
	return all
}

// trunk is the far part of a cable between two, or "".
func (s *Split) trunk(l fabric.Link) string {
	a, b := s.parts[l.A.Enclosure], s.parts[l.B.Enclosure]
	switch a {
	case b:
		return ""
	case s.part:
		return b
	}
	return a
}

// own are the cables of the part, where their plugs are. A trunk whose plug is moved is down, as the other part has it where it
// was, and so is a cable that is moved to another part.
func (s *Split) own(links []fabric.Link) (cables []fabric.Link, err error) {
	for _, l := range links {
		i, is := s.byEnd[l.A]
		if !is || s.cables[i].B != l.B || s.parts[l.A.Enclosure] != s.part && s.parts[l.B.Enclosure] != s.part {
			continue
		}
		if l.Moved() && (s.trunk(l) != "" || s.foreign(l.To.Enclosure)) {
			l.Up = false
		} else if l.Moved() {
			l.B = l.To
		}
		cables = append(cables, l)
	}
	if len(cables) == 0 {
		return nil, errNoneOwn
	}
	return cables, nil
}

var errNoneOwn = errors.New("the site has no cable of this part of the network")

// bits is one for each of several, in the order of them.
type bits []byte

func newBits(n int) bits      { return make(bits, bytesOf(n)) }
func (b bits) set(i int)      { b[i/8] |= 1 << (i % 8) }
func (b bits) has(i int) bool { return b != nil && b[i/8]&(1<<(i%8)) != 0 }
