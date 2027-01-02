// SPDX-License-Identifier: Apache-2.0

package ethernet

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"log/slog"
	"maps"
	"net"
	"net/netip"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/internal/ethernet/tunnel"
	"github.com/sineferro/flightpath/internal/held"
)

// split is a network in several parts, each a lab, with a network in memory between them.
type split struct {
	*testing.T
	pods   fabric.Pods
	cables []string // as they are now
	n      *network
	parts  map[string]*lab
}

// twoPods has two leaves in each of two pods, a host at each leaf and two at the first, and two spines.
var (
	twoPods = []string{
		"host-1/eth0 leaf-1/swp1", "host-2/eth0 leaf-1/swp2", "host-3/eth0 leaf-2/swp1", "host-4/eth0 leaf-3/swp1",
		"host-5/eth0 leaf-4/swp1",
		"leaf-1/swp11 spine-1/swp1", "leaf-1/swp12 spine-2/swp1", "leaf-2/swp11 spine-1/swp2", "leaf-2/swp12 spine-2/swp2",
		"leaf-3/swp11 spine-1/swp3", "leaf-3/swp12 spine-2/swp3", "leaf-4/swp11 spine-1/swp4", "leaf-4/swp12 spine-2/swp4",
	}
	podsOfTwo = fabric.Pods{"p1": {"leaf-1", "leaf-2"}, "p2": {"leaf-3", "leaf-4"}}

	// threeTiers has in each of two pods two leaves and two rows, and two cores, one of which has a host.
	threeTiers = []string{
		"host-1/eth0 leaf-1/swp1", "host-2/eth0 leaf-2/swp1", "host-3/eth0 leaf-3/swp1", "host-4/eth0 leaf-4/swp1",
		"host-5/eth0 core-1/swp9",
		"leaf-1/swp11 row-1/swp1", "leaf-1/swp12 row-2/swp1", "leaf-2/swp11 row-1/swp2", "leaf-2/swp12 row-2/swp2",
		"leaf-3/swp11 row-3/swp1", "leaf-3/swp12 row-4/swp1", "leaf-4/swp11 row-3/swp2", "leaf-4/swp12 row-4/swp2",
		"row-1/swp11 core-1/swp1", "row-1/swp12 core-2/swp1", "row-2/swp11 core-1/swp2", "row-2/swp12 core-2/swp2",
		"row-3/swp11 core-1/swp3", "row-3/swp12 core-2/swp3", "row-4/swp11 core-1/swp4", "row-4/swp12 core-2/swp4",
	}
	podsOfThree = fabric.Pods{"p1": {"leaf-1", "leaf-2", "row-1", "row-2"}, "p2": {"leaf-3", "leaf-4", "row-3", "row-4"}}
)

func splitOf(t *testing.T, pods fabric.Pods, part string, cables []string) *Split {
	t.Helper()
	plain := slices.Clone(cables)
	for i, c := range plain {
		plain[i] = strings.Join(strings.Fields(c)[:2], " ")
	}
	s, err := NewSplit(pods, part, cabled(plain...), "spine", nil)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// divided starts every part, and is over when the trunks have a carrier.
func divided(t *testing.T, pods fabric.Pods, cables []string) *split {
	t.Helper()
	s := &split{T: t, pods: pods, cables: cables, parts: map[string]*lab{}}
	s.n = &network{at: nil, lose: func([]byte) bool { return false }}
	s.n.at = map[netip.AddrPort]*path{}
	s.start(fabric.Spine)
	for pod := range pods {
		s.start(pod)
	}
	pass(2 * time.Second)
	return s
}

func (s *split) start(part string) *lab {
	s.Helper()
	l := newPart(s.T, splitOf(s.T, s.pods, part, s.cables), s.cables...)
	if part == fabric.Spine {
		s.n.serves(l.f)
	}
	l.f.dial = func(context.Context) (net.Conn, error) {
		p := &path{n: s.n, in: make(chan []byte, 1<<14), over: make(chan struct{})}
		s.n.moved(p)
		return p, nil
	}
	s.parts[part] = l
	l.serve()
	return l
}

// kill ends a part as a kill does: nobody hears of it.
func (s *split) kill(part string) {
	if part == fabric.Spine {
		s.n.serves(nil)
	}
	s.parts[part].stop()
	delete(s.parts, part)
}

func (s *split) stop() {
	for part := range s.parts {
		s.kill(part)
	}
}

// site has the cables be others in the parts named, or in all.
func (s *split) site(cables []string, parts ...string) {
	s.cables = cables
	for name, l := range s.parts {
		if len(parts) == 0 || slices.Contains(parts, name) {
			l.site(cables...)
		}
	}
	synctest.Wait()
}

func (s *split) put(port string, b []byte) {
	s.Helper()
	for _, l := range s.parts {
		if l.fresh(); l.cards[port] != nil {
			l.put(port, b)
			synctest.Wait()
			return
		}
	}
	s.Fatal("no part has ", port)
}

// got is what came to each port that got something, sorted.
func (s *split) got() map[string][]string {
	all := map[string][]string{}
	for _, l := range s.parts {
		maps.Copy(all, l.all())
	}
	return all
}

func (l *lab) all() map[string][]string {
	l.fresh()
	all := map[string][]string{}
	for port := range l.cards {
		if texts := l.got(port); len(texts) > 0 {
			all[port] = texts
		}
	}
	return all
}

func (s *split) neighbours() map[string]Neighbour {
	s.Helper()
	all := map[string]Neighbour{}
	for _, l := range s.parts {
		maps.Copy(all, l.f.Heard())
	}
	return all
}

// with is a cable changed, by where it begins.
func changed(cables []string, begins, to string) []string {
	all := slices.Clone(cables)
	i := slices.IndexFunc(all, func(c string) bool { return strings.HasPrefix(c, begins) })
	all[i] = to
	return all
}

var networks = map[string]struct {
	pods   fabric.Pods
	cables []string
}{"two tiers": {podsOfTwo, twoPods}, "three tiers": {podsOfThree, threeTiers}}

// A network in parts does what the same network does whole, with all cables and without any one between two switches.
func TestSplitIsAsWhole(t *testing.T) {
	for name, c := range networks {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				whole := newLab(t, c.cables...)
				whole.serve()
				defer whole.stop()
				s := divided(t, c.pods, c.cables)
				defer s.stop()
				hosts := 5
				if name == "three tiers" {
					hosts = strings.Count("\n"+strings.Join(c.cables, "\n"), "\nhost")
				}
				compare := func(what string) {
					t.Helper()
					if a, b := whole.f.Heard(), s.neighbours(); !reflect.DeepEqual(a, b) {
						t.Errorf("%s: the neighbours are %v, and whole %v", what, b, a)
					}
					for round := range 2 { // addresses are not known at first, and then they are
						for h := 1; h <= hosts; h++ {
							for o := range hosts + 2 {
								dst := map[int]string{0: "all", hosts + 1: "none"}[o]
								if dst == "" {
									dst = fmt.Sprintf("h%d", o)
								}
								if h == o {
									continue
								}
								port := fmt.Sprintf("host-%d/eth0", h)
								b := frame(dst, fmt.Sprintf("h%d", h), fmt.Sprintf("%s %d %d to %s", what, round, h, dst))
								whole.put(port, b)
								s.put(port, b)
								if want, got := whole.all(), s.got(); !reflect.DeepEqual(got, want) {
									t.Errorf("%s, round %d, %d to %s: split %v, whole %v", what, round, h, dst, got, want)
								}
							}
						}
					}
				}
				compare("at first")
				for _, cable := range c.cables[hosts:] {
					without := changed(c.cables, cable, cable+" out")
					whole.site(without...)
					s.site(without)
					pass(time.Second)
					for port, n := range s.neighbours() {
						if n.Remote != "" {
							t.Errorf("%s out: %s has %q", cable, port, n.Remote)
						}
					}
					compare(cable + " out")
					whole.site(c.cables...)
					s.site(c.cables)
					pass(time.Second)
				}
				compare("again")
			})
		})
	}
}

// Each flow of a split network takes the ways that it takes in the whole one, and the flows take every trunk.
func TestSplitFindsTheSameWays(t *testing.T) {
	for name, c := range networks {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				whole := newLab(t, c.cables...)
				whole.serve()
				defer whole.stop()
				s := divided(t, c.pods, c.cables)
				defer s.stop()
				w, pod := whole.f.now.Load(), s.parts["p1"].f
				taken := map[fabric.End]int{}
				for i := range 200 {
					b := frame(fmt.Sprint(i), "a", "")
					in := w.way("leaf-1", trip{to: w.lines[end("leaf-3/swp1")]}, b)
					out := pod.now.Load().way("leaf-1", trip{to: pod.away["leaf-3"]}, b)
					up := pod.now.Load().way("leaf-1", trip{to: anySpine}, b)
					if out == nil || up == nil || in.from != out.from || in.from != up.from {
						t.Fatalf("flow %d goes by %v, whole by %v, and up by %v", i, out, in, up)
					}
					taken[out.from]++
				}
				if len(taken) != 2 || taken[end("leaf-1/swp11")] < 60 || taken[end("leaf-1/swp12")] < 60 {
					t.Errorf("the flows go by %v", taken)
				}
			})
		})
	}
}

// counts has a split count the frames that go over the network between its parts, by their text.
func (s *split) counts() func(text string) int {
	seen := map[string]int{}
	s.n.loses(func(b []byte) bool {
		if d, err := tunnel.Parse(b); err == nil && d.Kind == tunnel.Part {
			if i := bytes.Index(b, []byte("count ")); i >= 0 {
				seen[string(b[i:])]++
			}
		}
		return false
	})
	return func(text string) int { s.n.mu.Lock(); defer s.n.mu.Unlock(); return seen[text] }
}

// A broadcast goes up once, and comes down once to each other part, which takes it to its leaves.
func TestABroadcastGoesUpOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := divided(t, podsOfTwo, twoPods)
		defer s.stop()
		count := s.counts()
		s.put("host-1/eth0", frame("all", "h1", "count all"))
		if n := count("count all"); n != 1+2 {
			t.Errorf("a broadcast is %d frames over trunks, want 1 up and 1 down to each pod", n)
		}
		s.put("host-4/eth0", frame("h1", "h4", "count one"))
		if n := count("count one"); n != 2 {
			t.Errorf("a frame to a known address is %d frames over trunks", n)
		}
	})
}

// A burst of frames for all takes one place for each part in the queue of its trunks, however many leaves that has, as far as
// their list fits a datagram with the frame. Each leaf has each frame once.
func TestAFrameForAllToManyLeaves(t *testing.T) {
	const leaves = 60
	pods := fabric.Pods{"p1": {"leaf-1"}}
	var cables []string
	for i := 1; i <= leaves+1; i++ {
		leaf := fmt.Sprintf("leaf-%d", i)
		if i > 1 {
			pods["p2"] = append(pods["p2"], leaf)
		}
		cables = append(cables, fmt.Sprintf("host-%d/eth0 %s/swp1", i, leaf), fmt.Sprintf("%s/swp11 spine-1/swp%d", leaf, i))
	}
	synctest.Test(t, func(t *testing.T) {
		s := divided(t, pods, cables)
		defer s.stop()
		count := s.counts()
		// The longest frame leaves room for the list of some fifty leaves.
		for _, size := range []int{60, maxFrame} {
			text := fmt.Sprintf("count %d", size)
			b := frame("all", "h1", text)
			b = append(b, make([]byte, max(size-len(b), 0))...)
			s.put("host-1/eth0", b)
			got := s.got()
			for i := 2; i <= leaves+1; i++ {
				if port := fmt.Sprintf("host-%d/eth0", i); len(got[port]) != 1 || !strings.HasPrefix(got[port][0], text) {
					t.Fatalf("%d bytes: %s got %d frames", size, port, len(got[port]))
				}
			}
			if len(got) != leaves {
				t.Errorf("%d bytes came to %d ports", size, len(got))
			}
			if n := count(string(b[header:])); size == 60 && n != 1+1 {
				t.Errorf("%d bytes are %d frames over trunks", size, n)
			}
		}
	})
}

// A copy that a delay holds goes by itself, and comes after the others.
func TestAFrameForAllByATrunkWithADelay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := divided(t, podsOfTwo, twoPods)
		defer s.stop()
		slow := changed(changed(twoPods, "leaf-3/swp11", "leaf-3/swp11 spine-1/swp3 delay=1s"), "leaf-3/swp12",
			"leaf-3/swp12 spine-2/swp3 delay=1s")
		s.site(slow, fabric.Spine)
		s.put("host-1/eth0", frame("all", "h1", "all"))
		if got := s.got(); len(got) != 3 || got["host-4/eth0"] != nil {
			t.Errorf("at once %v", got)
		}
		pass(time.Second)
		if got := s.got(); !reflect.DeepEqual(got, map[string][]string{"host-4/eth0": {"all"}}) {
			t.Errorf("after the delay %v", got)
		}
	})
}

// Whoever hears what came from the spine does not send it up, though that would be the one way left.
func TestNothingGoesUpAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cables := changed(changed(twoPods, "leaf-1/swp12", "leaf-1/swp12 spine-2/swp1 out"), "leaf-3/swp11",
			"leaf-3/swp11 spine-1/swp3 out")
		s := divided(t, podsOfTwo, cables) // from leaf 1 to leaf 3 there is only the way over leaf 2 or 4
		defer s.stop()
		s.put("host-1/eth0", frame("all", "h1", "all"))
		want := map[string][]string{"host-2/eth0": {"all"}, "host-3/eth0": {"all"}, "host-5/eth0": {"all"}}
		if got := s.got(); !reflect.DeepEqual(got, want) {
			t.Errorf("%v", got)
		}
	})
}

// A broadcast reaches every leaf where its one trunk ends at a spine that does not.
func TestABroadcastPastASpineWithoutAWay(t *testing.T) {
	for _, cut := range []string{"leaf-3/swp11 spine-1/swp3", "leaf-3/swp12 spine-2/swp3"} {
		synctest.Test(t, func(t *testing.T) {
			s := divided(t, podsOfTwo, changed(twoPods, cut, cut+" out"))
			defer s.stop()
			for i := range 20 {
				s.put("host-1/eth0", frame("all", fmt.Sprint("x", i), "all"))
				if got := s.got(); len(got) != 4 {
					t.Errorf("without %s flow %d reaches %v", cut, i, got)
				}
			}
		})
	}
}

// remoteOf is what the parts say is wrong with each trunk.
func (s *split) remoteOf() map[string]string {
	all := map[string]string{}
	for port, n := range s.neighbours() {
		if n.Remote != "" {
			all[port] = n.Remote
		}
	}
	return all
}

// A trunk that one end has out has no carrier at the other at once, and the flows take the other trunks.
func TestATrunkThatOneEndHasOut(t *testing.T) {
	out := changed(twoPods, "leaf-1/swp11", "leaf-1/swp11 spine-1/swp1 out")
	for part, far := range map[string]string{"p1": "spine-1/swp1", fabric.Spine: "leaf-1/swp11"} {
		synctest.Test(t, func(t *testing.T) {
			s := divided(t, podsOfTwo, twoPods)
			defer s.stop()
			s.site(out, part)
			if got := s.remoteOf(); !maps.Equal(got, map[string]string{far: noLink}) {
				t.Errorf("out in %s: %v", part, got)
			}
			all := s.neighbours()
			if all["leaf-1/swp11"].System != "" || all["spine-1/swp1"].System != "" {
				t.Error("LLDP still has the trunk")
			}
			for i := range 20 {
				s.put("host-1/eth0", frame("all", fmt.Sprint("x", i), "all"))
				if got := s.got(); len(got) != 4 {
					t.Errorf("out in %s: flow %d reaches %v", part, i, got)
				}
			}
			s.site(twoPods, part)
			if got := s.neighbours(); len(s.remoteOf()) != 0 || got["leaf-1/swp11"].System != "spine-1" ||
				got["spine-1/swp1"].System != "leaf-1" {
				t.Errorf("in again: %v", got)
			}
		})
	}
}

// Whoever serves the Ethernet is told of the trunks without a carrier, by the end that is its own, once for each change.
func TestWhatIsCutIsTold(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := divided(t, podsOfTwo, twoPods)
		defer s.stop()
		var told []map[fabric.End]string
		s.parts["p1"].f.Cut = func(all map[fabric.End]string) { told = append(told, all) }
		at := end("leaf-1/swp11")
		s.site(changed(twoPods, "leaf-1/swp11", "leaf-1/swp11 spine-1/swp1 out"), fabric.Spine)
		pass(2 * time.Second)
		s.kill(fabric.Spine)
		pass((trunkSilence + 2) * time.Second)
		s.site(twoPods, fabric.Spine)
		if len(told) != 2 || !maps.Equal(told[0], map[fabric.End]string{at: noLink}) || len(told[1]) != 4 ||
			told[1][at] != silent {
			t.Errorf("%v", told)
		}
	})
}

// The spine is killed and started anew. The pods find it by themselves, and take nothing of the last one's.
func TestASpineThatComesBack(t *testing.T) {
	for _, away := range []time.Duration{0, time.Minute} {
		synctest.Test(t, func(t *testing.T) {
			s := divided(t, podsOfTwo, twoPods)
			defer s.stop()
			reaches := func(what string, count int) {
				t.Helper()
				s.put("host-1/eth0", frame("all", "h1", what))
				if got := s.got(); len(got) != count {
					t.Errorf("%s it reaches %v", what, got)
				}
			}
			reaches("before", 4)
			s.put("host-4/eth0", frame("h1", "h4", "one"))
			s.got()
			s.kill(fabric.Spine)
			if away > 0 {
				pass((trunkSilence + 1) * time.Second)
				if got := s.remoteOf(); len(got) != 8 || got["leaf-1/swp11"] != silent {
					t.Errorf("%d s after it %v", trunkSilence+1, got)
				}
				pass(away)
				reaches("without it", 1)
			}
			s.start(fabric.Spine)
			pass(3 * time.Second)
			reaches("after", 4)
			s.put("host-4/eth0", frame("h1", "h4", "again")) // as its place was forgotten with the trunks
			s.got()
			s.put("host-1/eth0", frame("h4", "h1", "one"))
			if got := s.got(); !reflect.DeepEqual(got, map[string][]string{"host-4/eth0": {"one"}}) {
				t.Errorf("after: %v", got)
			}
			if got := s.neighbours(); len(s.remoteOf()) != 0 || got["spine-1/swp1"].System != "leaf-1" ||
				got["leaf-1/swp11"].System != "spine-1" {
				t.Errorf("after: %v", got)
			}
		})
	}
}

// A pod that is killed is gone at the spine after the silence, and the others go on.
func TestAPodThatIsLost(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := divided(t, podsOfThree, threeTiers)
		defer s.stop()
		s.kill("p2")
		pass((trunkSilence + 1) * time.Second)
		if got := s.remoteOf(); len(got) != 4 || got["core-1/swp3"] != silent {
			t.Errorf("%v", got)
		}
		s.put("host-1/eth0", frame("all", "h1", "all"))
		if got := s.got(); len(got) != 2 {
			t.Errorf("it reaches %v", got)
		}
		s.start("p2")
		pass(3 * time.Second)
		s.put("host-1/eth0", frame("all", "h1", "all"))
		if got := s.got(); len(got) != 4 || len(s.remoteOf()) != 0 {
			t.Errorf("back again it reaches %v", got)
		}
	})
}

const datagramHeader = 26

// A network that passes what goes one way alone has the trunks lose their carrier at both ends.
func TestOneWayIsNoCarrier(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := divided(t, podsOfTwo, twoPods)
		defer s.stop()
		pod, spine := s.parts["p1"], s.parts[fabric.Spine]
		run := spine.f.desk.run
		s.n.loses(func(b []byte) bool { d, err := tunnel.Parse(b); return err == nil && d.Run == run })
		pass(2 * (trunkSilence + 1) * time.Second)
		if pod.f.Heard()["leaf-1/swp11"].Remote != silent || spine.f.Heard()["spine-1/swp1"].Remote == "" {
			t.Errorf("%v", s.remoteOf())
		}
		s.n.loses(func([]byte) bool { return false })
		pass(3 * time.Second)
		if got := s.remoteOf(); len(got) != 0 {
			t.Errorf("whole again: %v", got)
		}
	})
}

// A state that is lost is said again each second, so two that are lost of three take no carrier.
func TestStatesAreSaidAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := divided(t, podsOfTwo, twoPods)
		defer s.stop()
		type way struct{ port, run uint64 }
		sent := map[way]int{}
		s.n.loses(func(b []byte) bool {
			d, err := tunnel.Parse(b)
			if err != nil || d.Kind != tunnel.Part || b[datagramHeader] != sayState {
				return false
			}
			sent[way{d.Port, d.Run}]++
			return sent[way{d.Port, d.Run}]%3 != 0
		})
		for range 30 {
			pass(time.Second)
			if got := s.remoteOf(); len(got) != 0 {
				t.Fatalf("%v", got)
			}
		}
		if len(sent) != 4 {
			t.Errorf("states went %d ways", len(sent))
		}
	})
}

// Whoever sends anything is there, so a part that is too busy for its states keeps its carrier.
func TestAnyWordOfAPartIsACarrier(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := divided(t, podsOfTwo, twoPods)
		defer s.stop()
		s.n.loses(func(b []byte) bool {
			d, err := tunnel.Parse(b)
			return err == nil && d.Kind == tunnel.Part && b[datagramHeader] == sayState
		})
		for range 3 * trunkSilence {
			pass(time.Second)
			if got := s.remoteOf(); len(got) != 0 {
				t.Fatalf("%v", got)
			}
		}
		s.put("host-1/eth0", frame("all", "h1", "all"))
		if got := s.got(); len(got) != 4 {
			t.Errorf("it reaches %v", got)
		}
	})
}

// slow is a conn that takes nothing until it is let.
type slow struct {
	conn
	let chan struct{}
	got chan []byte
}

func (s *slow) Write(b []byte) (int, error) { <-s.let; s.got <- b; return len(b), nil }
func (s *slow) Close() error                { return nil }

// A state has its place in a queue that is full of frames, and comes after those that were there before it.
func TestAStateIsNotLostAmongFrames(t *testing.T) {
	const more = 100
	b, state := append([]byte{sayFrame}, "frame"...), append([]byte{sayState}, "state"...)
	last := func(what string, next func() []byte, left func() int) {
		t.Helper()
		var got []byte
		count := 0
		for left() > 0 {
			got = next()
			count++
		}
		if !bytes.Equal(got, state) || count < trunkWaiting || count > trunkWaiting+2 {
			t.Errorf("%s has %d, and %q as the last", what, count, got)
		}
	}
	now := new(atomic.Int64)
	d := newDesk(slog.New(slog.DiscardHandler), now)
	port := d.join(podPort("p1"), now).(*remote)
	number := uint32(0)
	to := func(run uint64, take func([]byte)) func([]byte) {
		return func(b []byte) { number++; tunnel.Split(b, tunnel.ID("the pod/p1"), run, number, take) }
	}
	take := func(b []byte) { d.take(b, netip.AddrPort{}) }
	take(tunnel.SayHello("the pod/p1", 7))
	for range trunkWaiting + more {
		to(7, take)(b)
	}
	to(7, take)(state)
	last("the spine", func() []byte { return <-port.frames }, func() int { return len(port.frames) })

	group, _ := held.New(t.Context())
	c, err := NewCarrier("spine", nil, d.log)
	if err != nil {
		t.Fatal(err)
	}
	c.group = group
	at := &slow{let: make(chan struct{}), got: make(chan []byte, 2*trunkWaiting)}
	c.carry(podPort("p1"), func() {}, nil)
	p := c.ports[0]
	p.wire = newTrunkWire(at, group)
	c.take(tunnel.SayAnswer(tunnel.ID("the pod/p1"), 8, tunnel.Joined))
	for range trunkWaiting + more {
		to(8, c.take)(b)
	}
	to(8, c.take)(state)
	close(at.let)
	for len(p.wire.out) > 0 {
		runtime.Gosched()
	}
	close(p.wire.over)
	group.Wait()
	last("a pod", func() []byte { return <-at.got }, func() int { return len(at.got) })
}

// Programs that were given other files do not join, as they would take one cable for another.
func TestPartsOfOtherFiles(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := divided(t, podsOfTwo, twoPods)
		defer s.stop()
		s.kill("p2")
		s.cables = append(slices.Clone(twoPods), "host-9/eth0 leaf-4/swp9")
		s.start("p2")
		pass(9 * time.Second)
		if got := s.remoteOf(); len(got) != 8 || got["leaf-3/swp11"] != otherFile || got["spine-1/swp3"] != otherFile {
			t.Errorf("%v", got)
		}
		for _, part := range []string{"p2", fabric.Spine} {
			if n := strings.Count(s.parts[part].log.String(), "other cables or pods"); n != 1 {
				t.Errorf("%s says it %d times", part, n)
			}
		}
	})
}

// Tagged frames and the longest ones cross as they are, and longer ones do not.
func TestWhatATrunkPasses(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := divided(t, podsOfTwo, twoPods)
		defer s.stop()
		for _, size := range []int{60, 1514, 1518, maxFrame, maxFrame + 1} {
			b := make([]byte, size)
			copy(b, slices.Concat(address("h4"), address("h1"), []byte{0x81, 0, 0, 7, 0x08, 0}))
			for i := 18; i < size; i++ {
				b[i] = byte(i * 7)
			}
			s.parts["p2"].raw("host-4/eth0")
			s.put("host-1/eth0", b)
			var got [][]byte
			for _, one := range s.parts["p2"].raw("host-4/eth0") {
				if bytes.Equal(one[12:14], []byte{0x81, 0}) {
					got = append(got, one)
				}
			}
			if size > maxFrame && len(got) != 0 || size <= maxFrame && (len(got) != 1 || !bytes.Equal(got[0], b)) {
				t.Errorf("%d bytes come as %d frames", size, len(got))
			}
		}
	})
}

// A flow over trunks stays in order while others take the same and other ways.
func TestAFlowOverTrunksIsInOrder(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := divided(t, podsOfTwo, twoPods)
		defer s.stop()
		s.put("host-4/eth0", frame("all", "h4", "here"))
		s.got()
		for i := range 300 {
			s.parts["p1"].cards["host-1/eth0"].in <- frame("h4", "h1", fmt.Sprintf("%03d", i))
		}
		synctest.Wait()
		if got := s.got()["host-4/eth0"]; len(got) != 300 || !slices.IsSorted(got) {
			t.Errorf("%d frames came, in order %t", len(got), slices.IsSorted(got))
		}
	})
}

// What a life of a program sent and comes late, after the next one has begun, is not taken.
func TestFramesOfAnOlderLife(t *testing.T) {
	for _, part := range []string{fabric.Spine, "p1"} {
		synctest.Test(t, func(t *testing.T) {
			s := divided(t, podsOfTwo, twoPods)
			defer s.stop()
			var late [][]byte
			s.n.loses(func(b []byte) bool {
				if bytes.Contains(b, []byte("late")) || len(b) > datagramHeader && b[datagramHeader] == sayState {
					late = append(late, bytes.Clone(b))
				}
				return false
			})
			s.put("host-1/eth0", frame("all", "h1", "late")) // up from p1, and down to both pods
			if got := s.got(); len(got) != 4 {
				t.Fatalf("%v", got)
			}
			pass(2 * time.Second)
			s.n.loses(func([]byte) bool { return false })
			s.kill(part)
			s.start(part)
			pass(3 * time.Second)
			var paths []*path
			for _, p := range s.n.at {
				paths = append(paths, p)
			}
			for _, b := range late {
				d, err := tunnel.Parse(b)
				if err != nil {
					t.Fatal(err)
				}
				if part == "p1" && d.Port == tunnel.ID("the pod/p1") {
					s.parts[fabric.Spine].f.desk.take(b, paths[0].from)
				} else if part == fabric.Spine {
					for _, p := range paths {
						p.in <- b
					}
				}
				synctest.Wait()
			}
			if got := s.got(); len(got) != 0 || len(s.remoteOf()) != 0 {
				t.Errorf("%s anew: %v, %v", part, got, s.remoteOf())
			}
		})
	}
}

// A host that moves to a leaf of another pod is found there once it speaks.
func TestAHostMovesToAnotherPod(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := divided(t, podsOfTwo, twoPods)
		defer s.stop()
		s.put("host-4/eth0", frame("all", "vm", "here"))
		s.put("host-1/eth0", frame("vm", "h1", "one"))
		s.got()
		s.put("host-3/eth0", frame("all", "vm", "moved"))
		s.got()
		s.put("host-1/eth0", frame("vm", "h1", "two"))
		s.put("host-5/eth0", frame("vm", "h5", "three"))
		if got := s.got(); !reflect.DeepEqual(got, map[string][]string{"host-3/eth0": {"two", "three"}}) {
			t.Errorf("%v", got)
		}
	})
}

// A trunk whose plug is moved has no carrier, and no frame goes to where it was.
func TestATrunkWhosePlugIsMoved(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := divided(t, podsOfTwo, twoPods)
		defer s.stop()
		s.site(changed(twoPods, "leaf-1/swp11", "leaf-1/swp11 spine-1/swp1 to=spine-1/swp30"), fabric.Spine)
		if got := s.remoteOf(); !maps.Equal(got, map[string]string{"leaf-1/swp11": noLink}) {
			t.Errorf("%v", got)
		}
	})
}

// A rack that is a pod by itself has no leaf: its hosts are at one of another part, where they come as ports on other computers.
func TestARackWithoutALeaf(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cables := append(slices.Clone(twoPods), "rack-1/eth0 leaf-4/swp5")
		pods := fabric.Pods{"rack": {"rack-1", "nvswitch-1"}}
		maps.Copy(pods, podsOfTwo)
		if _, err := NewSplit(pods, "rack", cabled(cables...), "spine", nil); err == nil ||
			!strings.Contains(err.Error(), "no cable of the network ends in the part rack") {
			t.Error(err)
		}
		s := &split{T: t, pods: pods, cables: cables, parts: map[string]*lab{}, n: &network{at: map[netip.AddrPort]*path{},
			lose: func([]byte) bool { return false }}}
		for _, part := range []string{fabric.Spine, "p1", "p2"} {
			s.start(part)
		}
		defer s.stop()
		leaf := s.parts["p2"]
		r := leaf.rack(leaf.network(), "", "rack-1/eth0")
		defer r.stop()
		pass(3 * time.Second)
		s.put("host-1/eth0", frame("all", "h1", "all"))
		if got := s.got()["rack-1/eth0"]; !slices.Equal(got, []string{"all"}) {
			t.Errorf("the rack got %q", got)
		}
		s.put("rack-1/eth0", frame("h1", "r1", "back"))
		if got := s.got(); !reflect.DeepEqual(got, map[string][]string{"host-1/eth0": {"back"}}) {
			t.Errorf("%v", got)
		}
	})
}

// standing is a part whose cables are up and whose others say that all is, and that nothing is served of.
func standing(t testing.TB, pods fabric.Pods, part string, cables []fabric.Link, up []fabric.Link) *Fabric {
	t.Helper()
	s, err := NewSplit(pods, part, cables, "spine", nil)
	if err != nil {
		t.Fatal(err)
	}
	f := New(Config{Dir: t.TempDir(), Split: s}, slog.New(slog.DiscardHandler))
	all := func(n int) bits { return bits(bytes.Repeat([]byte{255}, bytesOf(n))) }
	for _, p := range f.peers {
		p.links, p.edges, p.here = all(len(s.between)), all(len(s.switches)), true
	}
	f.edges.Store(f.allEdges())
	own, err := s.own(up)
	if err != nil {
		t.Fatal(err)
	}
	f.lay(slices.DeleteFunc(own, func(l fabric.Link) bool { return !l.Up }))
	f.drain() // LLDP
	return f
}

// drain counts the frames that wait for each part, and takes them out.
func (f *Fabric) drain() map[string]int {
	all := map[string]int{}
	for name, p := range f.peers {
		for len(p.out) > 0 {
			<-p.out
			all[name]++
		}
	}
	return all
}

// from is the head of a frame for all that came into a part at a switch, and goes by a cable.
func (s *Split) from(at string, cable int) []byte {
	b := append(binary.BigEndian.AppendUint32([]byte{sayFrame}, uint32(s.number[at])), 0, 0, 1)
	b = binary.BigEndian.AppendUint32(b, uint32(cable))
	return binary.BigEndian.AppendUint32(b, nowhere)
}

// A pod that names a switch of another as where a frame came in teaches the spine nothing, and its frame goes nowhere.
func TestASwitchOfAnotherPodIsNotBelieved(t *testing.T) {
	cables := cabled(twoPods...)
	f := standing(t, podsOfTwo, fabric.Spine, cables, cables)
	trunk := slices.IndexFunc(cables, func(l fabric.Link) bool { return l.A == end("leaf-1/swp11") })
	for _, c := range []struct {
		entry string
		down  int
		where *line
	}{{"leaf-3", 0, nil}, {"spine-2", 0, nil}, {"leaf-1", 1, f.away["leaf-1"]}} {
		f.take(t.Context(), f.peers["p1"], append(f.Split.from(c.entry, trunk), frame("all", "h1", "text")...))
		if at, down := f.where(island{}, [6]byte(address("h1"))), f.drain()["p2"]; down != c.down || at != c.where {
			t.Errorf("as of %s: %d frames go down, and the address is at %v", c.entry, down, at)
		}
	}
}

// A pod has no more frames a second for all than its hosts may send, and the others have theirs.
func TestAPodThatFloodsTheSpine(t *testing.T) {
	cables := cabled(twoPods...)
	f := standing(t, podsOfTwo, fabric.Spine, cables, cables)
	flood := func(pod, entry, port string) (passed int) {
		trunk := slices.IndexFunc(cables, func(l fabric.Link) bool { return l.A == end(port) })
		b := append(f.Split.from(entry, trunk), frame("all", entry, "text")...)
		for range 10 * maxFlooded {
			f.take(t.Context(), f.peers[pod], b)
			passed += f.drain()[map[string]string{"p1": "p2", "p2": "p1"}[pod]]
		}
		return passed
	}
	most := 4 * maxFlooded // of three hosts, and of an uplink
	if first, second := flood("p1", "leaf-1", "leaf-1/swp11"), flood("p2", "leaf-3", "leaf-3/swp11"); first != most ||
		second != most-maxFlooded {
		t.Errorf("%d frames of a pod pass in a second, want %d, and %d of the other", first, most, second)
	}
	f.realTick()
	if again := flood("p1", "leaf-1", "leaf-1/swp11"); again != most {
		t.Errorf("%d pass in the next second", again)
	}
}

// BenchmarkSpread is a frame for all at a spine that has lost its cables to all pods but the one that it came from.
func BenchmarkSpread(b *testing.B) {
	const podsOf, leaves, spines = 16, 16, 32
	pods := fabric.Pods{}
	var cables, up []string
	for p := range podsOf {
		pod := fmt.Sprintf("p%d", p)
		for l := range leaves {
			leaf := fmt.Sprintf("leaf-%d", p*leaves+l)
			pods[pod] = append(pods[pod], leaf)
			cables = append(cables, fmt.Sprintf("host-%d/eth0 %s/swp1", p*leaves+l, leaf))
			for s := range spines {
				c := fmt.Sprintf("%s/swp%d spine-%d/swp%d", leaf, 10+s, s, p*leaves+l)
				cables = append(cables, c)
				if s == 0 && p < podsOf-1 {
					c += " out"
				}
				up = append(up, c)
			}
		}
	}
	all := cabled(cables...)
	f := standing(b, pods, fabric.Spine, all, cabled(up...))
	last := slices.IndexFunc(all, func(l fabric.Link) bool { return l.A == end("leaf-255/swp10") })
	text := append(f.Split.from("leaf-255", last), frame("all", "h0", "text")...)
	for b.Loop() {
		f.take(b.Context(), f.peers["p15"], text)
		f.peers["p15"].flooded.Store(0)
	}
	if n := len(f.peers["p1"].out); n == 0 {
		b.Error("nothing goes to another pod")
	}
}

// Nothing that another part says is more than a frame that is lost.
func FuzzTake(f *testing.F) {
	s, err := NewSplit(podsOfTwo, fabric.Spine, cabled(twoPods...), "spine", nil)
	if err != nil {
		f.Fatal(err)
	}
	fabricOf := New(Config{Dir: f.TempDir(), Split: s}, slog.New(slog.DiscardHandler))
	p := fabricOf.peers["p1"]
	fabricOf.lay(nil)
	up, err := s.own(cabled(twoPods...))
	if err != nil {
		f.Fatal(err)
	}
	f.Add([]byte{sayState})
	f.Add(append(append([]byte{sayState}, s.same[:]...), make([]byte, stateHeader+8)...))
	f.Add(slices.Concat([]byte{sayFrame, 0, 0, 0, 0, 0, 0, 1, 0, 0, 0, 5, 255, 255, 255, 255}, frame("all", "h1", "text")))
	f.Add(slices.Concat([]byte{sayFrame, 0, 0, 0, 0, 1, 0, 2, 0, 0, 0, 5, 0, 0, 0, 2, 0, 0, 0, 6, 0, 0, 0, 3},
		frame("h3", "h1", "text")))
	f.Add(slices.Concat([]byte{sayFrame, 0, 0, 0, 0, 1, 255, 255}, frame("h3", "h1", "text")))
	f.Fuzz(func(_ *testing.T, b []byte) {
		if len(b) >= stateHeader && b[0] == sayState {
			fabricOf.hearState(p, b[1:])
			return
		}
		p.links, p.edges, p.here = bits(slices.Repeat([]byte{255}, 2)), bits{255}, true
		fabricOf.lay(up)
		fabricOf.take(context.Background(), p, b)
	})
}
