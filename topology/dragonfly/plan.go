// SPDX-License-Identifier: Apache-2.0

package dragonfly

import (
	"cmp"
	"errors"
	"fmt"
	"math/big"

	"github.com/sineferro/flightpath/topology"
)

// The bounds on what a plan takes.
const (
	MaxRadix     = 1024
	MaxTerminals = 1 << 40
	planWork     = 1 << 28 // designs looked at
)

// Design is a dragonfly by its numbers, with every place for a terminal filled and all cables of a kind alike.
type Design struct {
	Groups    int // g
	Routers   int // a, in a group; with spines its leaves
	Spines    int // in a group, 0 for the classic form
	Terminals int // p, at each router or leaf
	Trunk     int // cables between two routers of a group, or between a leaf and a spine
	Global    int // h, ports for cables to other groups at each router or spine
	Rates     Rates
}

// Rates are of one cable of each kind, in one unit. Those that are nil are 1.
type Rates struct{ Terminal, Local, Global *big.Rat }

func (r Rates) filled() (Rates, error) {
	for _, x := range []**big.Rat{&r.Terminal, &r.Local, &r.Global} {
		if *x == nil {
			*x = rat(1)
		}
		if (*x).Sign() <= 0 {
			return r, fmt.Errorf("dragonfly: %w: a rate that is not above 0", topology.ErrInput)
		}
	}
	return r, nil
}

// Figures of a design. They are by formula, and hold for cables that are laid as it says: as many between each two groups,
// and the ports that are Left empty. None counts what more cables on these would add.
type Figures struct {
	Radix            int // the ports of a router, or the more of a leaf and a spine, also those that are Left
	Blocking         Blocking
	Throughput       topology.Bracket // Low is nil if the routers of a group cannot have as many global cables each
	Minimal          *big.Rat         // what all groups on their neighbours keep by minimal ways, at most
	Switches         int64
	Terminals        int64
	Local, Global    int64 // cables
	Between          int   // the cables between two groups that all pairs can have
	Left             int   // the ports for global cables of a group that then stay over: g-1 does not divide them
	HopsMinimal      int   // the switches on the way, at most: see Dragonfly.Hops
	HopsRandomRouter int   // as the lower bound of the throughput has it
}

// Unproved is why some designs have no lower bound: that is of the cables as they are laid, which Read takes.
const Unproved topology.By = "unlike-routers"

func (d Design) check() error {
	wrong := func(n, least int) bool { return n < least || n > MaxRadix*MaxRadix+1 }
	if wrong(d.Groups, 2) || wrong(d.Routers, 1) || wrong(d.Spines, 0) || wrong(d.Terminals, 1) || wrong(d.Trunk, 1) ||
		wrong(d.Global, 1) || d.Spines == 0 && d.Routers < 2 {
		return fmt.Errorf("dragonfly: %w: %+v", topology.ErrInput, d)
	}
	if d.radix() > MaxRadix {
		return fmt.Errorf("dragonfly: a radix of more than %d: %w", MaxRadix, topology.ErrSize)
	}
	if d.ports() < d.Groups-1 {
		return fmt.Errorf("dragonfly: %w: %d groups with %d ports each to join them", topology.ErrInput, d.Groups, d.ports())
	}
	return nil
}

func (d Design) radix() int {
	if d.Spines == 0 {
		return d.Terminals + d.near() + d.Global
	}
	return max(d.Terminals+d.near(), d.Routers*d.Trunk+d.Global)
}

// ports is those of a group for global cables.
func (d Design) ports() int { return cmp.Or(d.Spines, d.Routers) * d.Global }

// between is the cables that each two groups can have.
func (d Design) between() int { return d.ports() / (d.Groups - 1) }

// even says whether each router or spine then has as many.
func (d Design) even() bool { return d.between()*(d.Groups-1)%cmp.Or(d.Spines, d.Routers) == 0 }

// near is the cables of a router or leaf inside its group.
func (d Design) near() int {
	if d.Spines > 0 {
		return d.Spines * d.Trunk
	}
	return (d.Routers - 1) * d.Trunk
}

func (d Design) size() int64 { return int64(d.Groups) * int64(d.Routers*d.Terminals) }

func (d Design) switches() int64 { return int64(d.Groups) * int64(d.Routers+d.Spines) }

func (d Design) cables() (local, global int64) {
	pairs := d.Routers * d.Spines
	if d.Spines == 0 {
		pairs = d.Routers * (d.Routers - 1) / 2
	}
	return int64(d.Groups) * int64(pairs*d.Trunk), int64(d.Groups) * int64(d.Groups-1) / 2 * int64(d.between())
}

// Figures works out what the numbers of a design say.
func (d Design) Figures() (f Figures, err error) {
	if err := d.check(); err != nil {
		return f, err
	}
	r, err := d.Rates.filled()
	if err != nil {
		return f, err
	}
	f = Figures{Radix: d.radix(), Switches: d.switches(), Terminals: d.size(),
		Between: d.between(), Left: d.ports() % (d.Groups - 1), HopsMinimal: 4, HopsRandomRouter: 7}
	f.Local, f.Global = d.cables()
	sent := mul(rat(int64(d.Terminals)), r.Terminal)
	f.Blocking.Local = new(big.Rat).Quo(sent, mul(rat(int64(d.near())), r.Local))
	sent = mul(sent, rat(int64(d.Routers)))
	f.Blocking.Global = new(big.Rat).Quo(sent, mul(rat(int64(d.ports()-f.Left)), r.Global))
	high := new(big.Rat).Quo(big.NewRat(int64(d.Groups), 2*int64(d.Groups-1)), f.Blocking.Global)
	f.Throughput = topology.Bracket{High: atMost1(high), HighBy: ByGlobal, LowBy: Unproved}
	if high.Cmp(rat(1)) >= 0 {
		f.Throughput.HighBy = topology.ByRate
	}
	f.Minimal = atMost1(new(big.Rat).Quo(mul(rat(int64(f.Between)), r.Global), sent))
	if d.even() {
		f.Throughput.Low, f.Throughput.LowBy = atMost1(d.inside(r)), ByRandom
		if f.Throughput.Low.Cmp(high) > 0 {
			f.Throughput.Low = atMost1(high)
		}
	}
	return f, nil
}

// inside is what the cables inside a group leave of all traffic that goes by a random router.
func (d Design) inside(r Rates) *big.Rat {
	p, a, g := int64(d.Terminals), int64(d.Routers), int64(d.Groups)
	x := big.NewRat(a*g*int64(d.Trunk), 2*p*(2*g-1))
	if s := int64(d.Spines); s > 0 {
		x = mul(big.NewRat(a*g, 2*p*(a*g-1)), rat(s*int64(d.Trunk)))
	}
	return x.Mul(x, new(big.Rat).Quo(r.Local, r.Terminal))
}

// Want is what a plan has to meet. One of Balanced, Blocking and Throughput has to be set, as else the smallest design is one
// that hardly joins its groups.
type Want struct {
	Radix      int
	Terminals  int64    // at least so many, or 0 for the largest there is
	Spines     bool     // for a Dragonfly+
	Balanced   bool     // a = 2p = 2h, or with spines leaves, spines, p and h alike, with one cable in each place
	Blocking   *big.Rat // the most that either blocking factor may be, as Figures has it
	Throughput *big.Rat // the worst case, proved: Figures has it for designs that have as many global cables at each router
	Rates      Rates
}

// Plan is the design with the fewest switches that meets what is wanted, and of these the one with the fewest cables between
// switches; or that with the most terminals. It may have ports Left, which count for nothing that is wanted.
func Plan(w Want) (Design, error) {
	r, err := w.Rates.filled()
	if err != nil {
		return Design{}, err
	}
	above := func(x *big.Rat) bool { return x == nil || x.Sign() > 0 }
	if w.Radix < 2 || w.Terminals < 0 || !above(w.Blocking) || !above(w.Throughput) ||
		w.Throughput != nil && w.Throughput.Cmp(rat(1)) > 0 || !w.Balanced && w.Blocking == nil && w.Throughput == nil {
		return Design{}, fmt.Errorf("dragonfly: %w: a plan for %+v", topology.ErrInput, w)
	}
	if w.Radix > MaxRadix || w.Terminals > MaxTerminals {
		return Design{}, fmt.Errorf("dragonfly: a plan: %w: at most %d ports and %d terminals", topology.ErrSize, MaxRadix,
			int64(MaxTerminals))
	}
	s := search{want: w}
	ask := func(to *ratio, part, of *big.Rat) { // so many cables of a rate for each terminal
		x := new(big.Rat).Quo(mul(part, r.Terminal), of)
		if x.Num().BitLen() > 20 || x.Denom().BitLen() > 20 {
			err = fmt.Errorf("dragonfly: a plan: %w: a ratio of rates with more than 20 bits", topology.ErrSize)
		}
		*to = ratio{int(x.Num().Int64()), int(x.Denom().Int64())}
	}
	if w.Throughput != nil {
		ask(&s.twice, mul(rat(2), w.Throughput), r.Local)
		ask(&s.across, mul(rat(2), w.Throughput), r.Global)
	}
	if w.Blocking != nil {
		ask(&s.tapered, new(big.Rat).Inv(w.Blocking), r.Global)
		ask(&s.near, new(big.Rat).Inv(w.Blocking), r.Local)
	}
	if err != nil {
		return Design{}, err
	}
	s.all()
	if s.work > planWork {
		return Design{}, fmt.Errorf("dragonfly: a plan of so many ports: %w", topology.ErrSize)
	}
	if s.best.Groups == 0 {
		return Design{}, fmt.Errorf("dragonfly: a plan: %w", ErrNoDesign)
	}
	s.best.Rates = w.Rates
	return s.best, nil
}

// ErrNoDesign says that no dragonfly meets what is wanted.
var ErrNoDesign = errors.New("no dragonfly of this radix meets it")

// ratio is a fraction of small whole numbers, so that products with ports and groups stay in an int64. It is 0 for not asked.
type ratio struct{ num, den int }

// search goes through all designs of a radix but those that are no better than the best so far.
type search struct {
	want Want
	// What the wanted figures ask, with the rates in them: local cables for twice what terminals send, global ones for the
	// same, and global and local ones by the blocking factor.
	twice, across, tapered, near ratio

	best Design
	work int
}

func (s *search) all() {
	k := s.want.Radix
	if s.want.Balanced {
		for p := 1; p <= k/2; p++ {
			if s.want.Spines {
				s.try(Design{Routers: p, Spines: p, Terminals: p, Trunk: 1}, p, p)
			} else if 4*p-1 <= k {
				s.try(Design{Routers: 2 * p, Terminals: p, Trunk: 1}, p, p)
			}
		}
		return
	}
	for p := k - 1; p > 0 && s.work <= planWork; p-- {
		if s.best.Groups > 0 && s.want.Terminals > int64(p)*s.best.switches() {
			return // with fewer terminals at a router there are more routers
		}
		for t := 1; t < k; t++ {
			for a := 2; !s.want.Spines && p+(a-1)*t < k; a++ {
				s.try(Design{Routers: a, Terminals: p, Trunk: t}, 1, k-p-(a-1)*t)
			}
			for spines := 1; s.want.Spines && p+spines*t <= k && s.work <= planWork; spines++ {
				if 2*spines*t*s.twice.den < s.twice.num*p && s.twice.num > 0 {
					continue // not for any number of leaves
				}
				for l := 1; l*t < k; l++ {
					s.try(Design{Routers: l, Spines: spines, Terminals: p, Trunk: t}, 1, k-l*t)
				}
			}
		}
	}
}

// up is a/b rounded up, or 0 for a ratio that is not asked.
func up(a, b int) int {
	if a == 0 {
		return 0
	}
	return (a + b - 1) / b
}

// try finds the number of groups for the rest of a design, and the fewest global cables, from least to most at each switch.
func (s *search) try(d Design, least, most int) {
	s.work++
	carriers, sends := cmp.Or(d.Spines, d.Routers), d.Routers*d.Terminals
	if s.tapered.num > 0 {
		if d.near()*s.near.den < d.Terminals*s.near.num {
			return
		}
		least = max(least, up(s.tapered.num*sends, s.tapered.den*carriers))
	}
	groups := carriers*most + 1
	// Both conditions on the throughput are g x <= y, by the formulas in Figures.
	bound := func(x, y int) {
		if x > 0 {
			groups = min(groups, y/x)
		}
	}
	if n := s.twice.num * d.Terminals; n > 0 && d.Spines == 0 {
		bound(2*n-d.Routers*d.Trunk*s.twice.den, n)
	} else if n > 0 {
		bound(d.Routers*(n-d.Spines*d.Trunk*s.twice.den), n)
	}
	if n := s.across.num * sends; n > 0 {
		bound(n-carriers*most*s.across.den, n)
	}
	if least > most {
		return
	}
	first, last, step := 2, groups, 1
	if s.want.Terminals > 0 {
		first = max(2, int((s.want.Terminals+int64(sends)-1)/int64(sends)))
	} else {
		first, last, step = groups, 2, -1
	}
	for g := first; (last-g)*step >= 0 && s.work <= planWork; g += step {
		s.work++
		d.Groups = g
		if s.best.Groups > 0 && s.compare(d) > 0 {
			return
		}
		// So many cables between two groups, and for a throughput so many that every carrier has the same number.
		between := max(1, least*carriers/(g-1), up(s.tapered.num*sends, s.tapered.den*(g-1)),
			up(s.across.num*sends, s.across.den*g))
		for s.want.Throughput != nil && between*(g-1)%carriers > 0 && between*(g-1) < carriers*most {
			between++
			s.work++
		}
		d.Global = max(least, up(between*(g-1), carriers))
		if d.Global > most || s.want.Throughput != nil && !d.even() {
			continue
		}
		if c := cmp.Or(s.compare(d), s.compareCables(d)); s.best.Groups == 0 || c < 0 {
			s.best = d
		}
		return
	}
}

// compare is below 0 if d is better than the best by its size alone.
func (s *search) compare(d Design) int {
	fewer := cmp.Compare(d.switches(), s.best.switches())
	if s.want.Terminals == 0 {
		return cmp.Or(cmp.Compare(s.best.size(), d.size()), fewer)
	}
	return fewer
}

func (s *search) compareCables(d Design) int {
	local, global := d.cables()
	l, g := s.best.cables()
	return cmp.Or(cmp.Compare(local+global, l+g), cmp.Compare(s.best.size(), d.size()))
}
