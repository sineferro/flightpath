// SPDX-License-Identifier: Apache-2.0

package infiniband

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/sineferro/libhootl/testing/await"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/internal/infiniband/wire"
	"github.com/sineferro/flightpath/internal/partition"
	"github.com/sineferro/flightpath/internal/standin"
)

const (
	simPortInfo         = 8 // a control message of ibsim
	classManagement     = 0x01
	classAdministration = 0x03
	attrPath            = 0x35
	attrGroupMember     = 0x38
	attrNodeInfoRecord  = 0x11
	methodGetTable      = 0x12
	lidOfManager        = 18 // of PortInfo
)

// asker is a program at a port, as the kernel of a guest is.
type asker struct {
	*testing.T
	*client
	guid    partition.GUID
	answers chan request
	asked   uint32
}

func newAsker(t *testing.T, f *Fabric, name string, id uint32) *asker {
	t.Helper()
	n := f.topology.nodes[slices.IndexFunc(f.topology.nodes, func(n *node) bool { return n.name == name })]
	p, err := connect(f.socket, n, id, true)
	if err != nil {
		t.Fatal(err)
	}
	a := &asker{T: t, client: p, guid: n.portGUID(), answers: make(chan request, 100)}
	over := make(chan struct{})
	go func() {
		defer close(over)
		for {
			r, err := p.receive()
			if err != nil {
				return
			}
			r.mad = bytes.Clone(r.mad)
			select {
			case a.answers <- r:
			default:
			}
		}
	}()
	t.Cleanup(func() { p.close(); <-over })
	return a
}

// ask gives the first answer, and the status in it. Who has none asks again, as a kernel does.
func (a *asker) ask(lid uint16, mad []byte) (answer []byte, status uint16) {
	a.Helper()
	a.asked++
	binary.BigEndian.PutUint32(mad[12:], a.asked)
	for limit := time.After(standin.Limit); ; {
		if err := a.send(lid, pairOf(mad), mad); err != nil {
			a.Fatal(err)
		}
		again := time.After(200 * time.Millisecond)
	wait:
		for {
			select {
			case r := <-a.answers:
				if r.mad[3]&isResponse != 0 && binary.BigEndian.Uint32(r.mad[12:]) == a.asked {
					return r.mad, binary.BigEndian.Uint16(r.mad[4:]) &^ 0x8000
				}
			case <-again:
				break wait
			case <-limit:
				a.Fatalf("no answer to %x", mad[:18])
			}
		}
	}
}

// manager is the subnet manager's LID, as the port has it.
func (a *asker) manager() uint16 {
	a.Helper()
	port, err := a.client.ask(simPortInfo, nil)
	if err != nil {
		a.Fatal(err)
	}
	return binary.BigEndian.Uint16(port[lidOfManager:])
}

// record asks the subnet manager for one, or to have one.
func (a *asker) record(method, about byte, mask uint64, content []byte) (answer []byte, status uint16) {
	a.Helper()
	mad := datagram(classAdministration, method, 0)
	mad[2], mad[17] = 2, about
	binary.BigEndian.PutUint64(mad[48:], mask)
	copy(mad[56:], content)
	return a.ask(a.manager(), mad)
}

func gid(guid partition.GUID) []byte {
	return binary.BigEndian.AppendUint64(binary.BigEndian.AppendUint64(nil, SubnetPrefix), uint64(guid))
}

func (a *asker) path(to partition.GUID) (status uint16) {
	a.Helper()
	_, status = a.record(methodGet, attrPath, 1<<2|1<<3, slices.Concat(make([]byte, 8), gid(to), gid(a.guid)))
	return status
}

// joins is for the group that IPoIB broadcasts to in a partition.
func (a *asker) joins(key uint16) (status uint16) {
	a.Helper()
	group, _ := hex.DecodeString(fmt.Sprintf("ff12401b%04x00000000000000ffffffff", key|0x8000)[:32])
	copy(group[12:], []byte{0xff, 0xff, 0xff, 0xff})
	const fullMember = 1
	_, status = a.record(methodSet, attrGroupMember, 1<<0|1<<1|1<<16,
		slices.Concat(group, gid(a.guid), make([]byte, 16), []byte{fullMember}))
	return status
}

// table is the P_Keys of the port, with 0 for a place that is free.
func (a *asker) table() (keys []uint16) {
	a.Helper()
	for block := range byte(2) {
		mad := datagram(classManagement, methodGet, 0)
		mad[17], mad[23] = attrPKeys, block
		answer, status := a.ask(wire.Permissive, mad)
		if status != 0 {
			a.Fatalf("its table is refused: %x", status)
		}
		for b := range slices.Chunk(answer[attribute:attribute+blockSize], 2) {
			keys = append(keys, binary.BigEndian.Uint16(b))
		}
	}
	return keys
}

// until waits for a table.
func (a *asker) until(what string, is func(keys []uint16) bool) {
	a.Helper()
	var keys []uint16
	for began := time.Now(); time.Since(began) < standin.Limit/2; time.Sleep(5 * time.Millisecond) {
		if keys = a.table(); is(keys) {
			return
		}
	}
	a.Fatalf("%s: its table is %04x", what, keys)
}

// realFabric is one of two leaves on the real programs, with its partitions.
func realFabric(t *testing.T) (*Fabric, *site, *partition.Subnet) {
	t.Helper()
	c := Config{Ibsim: os.Getenv("FLIGHTPATH_IBSIM"), Umad2sim: os.Getenv("FLIGHTPATH_UMAD2SIM"),
		OpenSM: os.Getenv("FLIGHTPATH_OPENSM"), Dir: filepath.Join(t.TempDir(), "fabric"), Speed: "NDR",
		Manager: fabric.End{Enclosure: "d", Port: "hca0"}, Adapter: adapterPorts, SwitchPort: switchPorts}
	if c.Ibsim == "" || c.Umad2sim == "" || c.OpenSM == "" {
		t.Skip("FLIGHTPATH_IBSIM, _UMAD2SIM and _OPENSM name no programs to run")
	}
	src := &site{changed: make(chan struct{}), read: make(chan struct{})}
	src.set(twoLeaves)
	f, err := New(c, src.state.Links)
	if err != nil {
		t.Fatal(err)
	}
	return f, src, brought(t, f, src)
}

// A list of OpenSM's comes in segments, as a guest's kernel takes them, in an ibsim that has the patches of third_party.
func TestLongAnswerOnTheRealPrograms(t *testing.T) {
	f, _, _ := realFabric(t)
	a := newAsker(t, f, "a/hca0", firstClient)
	first, status := a.record(methodGetTable, attrNodeInfoRecord, 0, nil)
	if status != 0 {
		t.Fatalf("the list is refused: %x", status)
	}
	const (
		data, acknowledgement      = 1, 2 // the types of a segment
		active, isFirst, isLast    = 1, 2, 4
		header, counted, inSegment = 56, 20, 200 // the bytes before the data, those of them that the length has, and the data
		record, window             = 112, 2
		segments, lastSize         = (8*record + inSegment - 1) / inSegment, 8*record - 4*inSegment
	)
	var list []byte
	for number := uint32(1); ; number++ {
		mad := first
		if number > 1 {
			mad = await.Within(t, a.answers, "a segment").mad
		}
		flags, length := byte(active), uint32(0)
		if number == 1 {
			flags, length = active|isFirst, 8*record+segments*counted
		}
		if number == segments {
			flags, length = active|isLast, lastSize+counted
		}
		if mad[24] != 1 || mad[25] != data || mad[26]&7 != flags || binary.BigEndian.Uint32(mad[28:]) != number ||
			binary.BigEndian.Uint32(mad[32:]) != length {
			t.Fatalf("segment %d has the header %x, want the flags %x and the length %d", number, mad[24:36], flags, length)
		}
		list = append(list, mad[header:]...)
		// None comes beyond the window.
		if number%window == 1 || number == segments {
			if len(a.answers) > 0 {
				t.Fatal("a segment comes that was not asked for")
			}
			ack := append([]byte(nil), mad...)
			ack[3] ^= isResponse
			ack[25], ack[26] = acknowledgement, active
			binary.BigEndian.PutUint32(ack[32:], number+window)
			if err := a.send(a.manager(), 1, ack); err != nil {
				t.Fatal(err)
			}
		}
		if number == segments {
			break
		}
	}
	names := map[string]bool{}
	for r := range slices.Chunk(list[:8*record], record) {
		names[string(bytes.TrimRight(r[44:], "\x00"))] = true // the NodeDescription
	}
	for _, n := range f.topology.nodes {
		if !names[n.name] {
			t.Errorf("%s is not in the list: %v", n.name, names)
		}
	}
}

// saquery takes a list by ibsim's library alone.
func TestListOnTheRealPrograms(t *testing.T) {
	saquery := os.Getenv("FLIGHTPATH_SAQUERY")
	if saquery == "" {
		t.Skip("FLIGHTPATH_SAQUERY names no program to run")
	}
	f, _, _ := realFabric(t)
	for query, want := range map[string]int{"-N": len(f.topology.nodes), "-p": len(f.topology.nodes) * len(f.topology.nodes)} {
		cmd := exec.CommandContext(standin.Context(t), saquery, query)
		cmd.Dir, cmd.Env = t.TempDir(), os.Environ()
		for name, value := range f.Environment() {
			cmd.Env = append(cmd.Env, name+"="+value)
		}
		out, err := cmd.CombinedOutput()
		if got := bytes.Count(out, []byte("Record dump:")); err != nil || got != want {
			t.Errorf("saquery %s gives %d records, want %d, and %v:\n%.2000s", query, got, want, err, out)
		}
	}
}

// Paths and groups are given while OpenSM sweeps, and a port has the default P_Key whatever other ones it had.
func TestPartitionsOnTheRealPrograms(t *testing.T) {
	f, src, partitions := realFabric(t)
	a, crowded := newAsker(t, f, "a/hca0", firstClient), newAsker(t, f, "c/hca0", firstClient+1)
	add := func(p partition.Keyed) {
		t.Helper()
		if err := partitions.Add(t.Context(), p); err != nil {
			t.Fatal(err)
		}
	}
	remove := func(key partition.PKey) {
		t.Helper()
		if err := partitions.Remove(t.Context(), key, []partition.GUID{a.guid, crowded.guid}); err != nil {
			t.Fatal(err)
		}
	}
	const fine = 0
	served := func(when string) {
		t.Helper()
		if status := a.path(crowded.guid); status != fine {
			t.Fatalf("%s a path is refused: %x", when, status)
		}
		if status := a.joins(uint16(partition.DefaultKey)); status != fine {
			t.Fatalf("%s a group is refused: %x", when, status)
		}
	}
	served("at first")

	of := func(first bool, ports ...partition.GUID) (all []partition.Member) {
		for _, guid := range ports {
			all = append(all, partition.Member{GUID: guid, Full: true, Index0: first})
		}
		return all
	}
	const own = partition.PKey(0x7001)
	cables := append([]string(nil), twoLeaves...)
	cables[5] += " down"
	for range 3 {
		add(partition.Keyed{Key: own, IPoIB: true, Members: of(false, a.guid, crowded.guid)})
		for range 20 {
			served("while a partition comes")
		}
		a.until("a partition comes", func(keys []uint16) bool { return slices.Contains(keys, uint16(own)|0x8000) })
		if status := a.joins(uint16(own)); status != fine {
			t.Fatalf("the group of the partition is refused: %x", status)
		}
		src.set(cables)
		for range 20 {
			served("while a cable goes")
		}
		src.set(twoLeaves)
		remove(own)
		for range 20 {
			served("while a partition goes")
		}
		a.until("a partition goes", func(keys []uint16) bool { return !slices.Contains(keys, uint16(own)|0x8000) })
	}

	has := func(first uint16) func(keys []uint16) bool {
		return func(keys []uint16) bool { return keys[0] == first && slices.Contains(keys, 0xffff) }
	}
	for key := range partition.PKey(maxKeys) {
		add(partition.Keyed{Key: key + 1, Members: of(false, crowded.guid)})
	}
	crowded.until("it is full", func(keys []uint16) bool { return has(0xffff)(keys) && !slices.Contains(keys, 0) })
	for key := range partition.PKey(maxKeys) {
		if key+1 != 5 {
			remove(key + 1)
		}
	}
	crowded.until("it is all but empty", func(keys []uint16) bool {
		return has(0xffff)(keys) && len(slices.DeleteFunc(slices.Clone(keys), func(key uint16) bool { return key == 0 })) == 2
	})
	for range 2 {
		add(partition.Keyed{Key: own, Members: of(true, crowded.guid)})
		crowded.until("another one is the first", has(uint16(own)|0x8000))
		remove(own)
		crowded.until("the default one is the first again", has(0xffff))
	}
	for key := range partition.PKey(2 * cardKeys) {
		add(partition.Keyed{Key: own + key, Members: of(false, crowded.guid)})
		crowded.until("a card has room for the new one", func(keys []uint16) bool {
			return slices.Contains(keys[:cardKeys], uint16(own+key)|0x8000)
		})
		remove(own + key)
	}
	served("at the end")
}
