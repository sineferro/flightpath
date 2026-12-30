// SPDX-License-Identifier: Apache-2.0

package partition

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

const (
	ports     = "infiniband/tray-1/hca0"
	portsKeys = 2             // of a port
	foreign   = GUID(1) << 63 // GUIDs from here on are of no port
)

func openSubnet(t *testing.T, path string) *Subnet {
	t.Helper()
	s, err := OpenSubnet(path, ports, func(guid GUID) bool { return guid < foreign }, portsKeys)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func keyed(s *Subnet) []Keyed {
	all, _ := s.All()
	return all
}

func TestSubnetChanges(t *testing.T) {
	type does = func(*Subnet) error
	add := func(p Keyed) does { return func(s *Subnet) error { return s.Add(ctx, p) } }
	remove := func(key PKey, guids ...GUID) does {
		return func(s *Subnet) error { return s.Remove(ctx, key, guids) }
	}
	set := func(key PKey, q QoS) does { return func(s *Subnet) error { return s.SetQoS(ctx, key, q) } }
	a := Keyed{Key: 5, Name: "a", Members: []Member{{GUID: 10, Full: true}, {GUID: 11}}}
	b := Keyed{Key: 0x7ffe, Name: "b", IPoIB: true, QoS: QoS{MTU: 4, ServiceLevel: 1, Rate: 2.5},
		Members: []Member{{GUID: 11, Full: true, Index0: true}}}
	for _, c := range []struct {
		name string
		do   does
		err  error
		want []Keyed
	}{
		{"a new one", add(Keyed{Key: 6, Name: "a", Members: []Member{{GUID: 12}, {GUID: 10}}}), nil,
			[]Keyed{a, {Key: 6, Name: "a", Members: []Member{{GUID: 10}, {GUID: 12}}}, b}},
		{"a new one without members", add(Keyed{Key: 1}), ErrEmpty, nil},
		{"no more members", add(Keyed{Key: 5, IPoIB: true}), nil, []Keyed{
			{Key: 5, Name: "a", IPoIB: true, Members: a.Members}, b}},
		{"more members, and one is another", add(Keyed{Key: 5, Name: "x", IPoIB: true,
			Members: []Member{{GUID: 9}, {GUID: 11}, {GUID: 11, Full: true, Index0: true}}}), nil,
			[]Keyed{{Key: 5, Name: "a", IPoIB: true, Members: []Member{{GUID: 9}, {GUID: 10, Full: true},
				{GUID: 11, Full: true, Index0: true}}}, b}},
		{"more members of one with a QoS", add(Keyed{Key: 0x7ffe, IPoIB: true, QoS: QoS{MTU: 2},
			Members: []Member{{GUID: 12}}}), nil,
			[]Keyed{a, {Key: 0x7ffe, Name: "b", IPoIB: true, QoS: b.QoS, Members: []Member{b.Members[0], {GUID: 12}}}}},
		{"a QoS", set(5, QoS{MTU: 2, ServiceLevel: 15, Rate: 200}), nil,
			[]Keyed{{Key: 5, Name: "a", QoS: QoS{MTU: 2, ServiceLevel: 15, Rate: 200}, Members: a.Members}, b}},
		{"a QoS of none", set(6, QoS{MTU: 2}), ErrUnknown, nil},
		{"a QoS of the default", set(0x7fff, QoS{MTU: 2}), ErrKey, nil},
		{"the default key", add(Keyed{Key: 0x7fff}), ErrKey, nil},
		{"the key 0", add(Keyed{Key: 0}), ErrKey, nil},
		{"a key of 16 bits", add(Keyed{Key: 0x8005}), ErrKey, nil},
		{"a port that is not there", add(Keyed{Key: 5, Members: []Member{{GUID: 12}, {GUID: foreign}}}), ErrPort, nil},
		{"the GUID 0", add(Keyed{Key: 5, Members: []Member{{GUID: 0}}}), ErrPort, nil},
		{"more keys than a port has room for", add(Keyed{Key: 6, Members: []Member{{GUID: 10}, {GUID: 11}}}), ErrFull, nil},
		{"a full port again", add(Keyed{Key: 5, Members: []Member{{GUID: 11}}}), nil, []Keyed{a, b}},
		{"remove", remove(5, 11, 12), nil, []Keyed{{Key: 5, Name: "a", Members: a.Members[:1]}, b}},
		{"remove the last", remove(0x7ffe, 11), nil, []Keyed{a}},
		{"remove from none", remove(6, 10), nil, []Keyed{a, b}},
		{"remove from the default", remove(0x7fff, 10), ErrKey, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "p.json")
			s := openSubnet(t, path)
			for _, p := range []Keyed{b, a} {
				if err := s.Add(ctx, p); err != nil {
					t.Fatal(err)
				}
			}
			if err := c.do(s); !errors.Is(err, c.err) {
				t.Fatalf("it gave %v, not %v", err, c.err)
			}
			if c.err != nil {
				c.want = []Keyed{a, b}
			}
			s.Close()
			if got, again := keyed(s), keyed(openSubnet(t, path)); !reflect.DeepEqual(got, c.want) ||
				!reflect.DeepEqual(again, c.want) {
				t.Errorf("there are %v, and %v on disk, not %v", got, again, c.want)
			}
		})
	}
}

func TestSubnetIsUnchangedByARefusedChange(t *testing.T) {
	s := openSubnet(t, filepath.Join(t.TempDir(), "p.json"))
	was := []Keyed{{Key: 1, Members: []Member{{GUID: 1}, {GUID: 2}}}}
	if err := s.Add(ctx, was[0]); err != nil {
		t.Fatal(err)
	}
	keyed(s)[0].Members[0].Full = true
	if got := keyed(s); !reflect.DeepEqual(got, was) {
		t.Errorf("whoever has the list changes it to %v", got)
	}
	if err := errors.Join(os.Remove(s.path), os.Mkdir(s.path, 0o700)); err != nil { // so that the disk takes no change
		t.Fatal(err)
	}
	for _, do := range []func() error{
		func() error { return s.Add(ctx, Keyed{Key: 1, IPoIB: true, Members: []Member{{GUID: 1, Full: true}}}) },
		func() error { return s.Remove(ctx, 1, []GUID{1}) },
	} {
		err := do()
		if got := keyed(s); !errors.Is(err, errDisk) || !reflect.DeepEqual(got, was) {
			t.Errorf("%v, and there are %v", err, got)
		}
	}
}

// What was saved is kept whole, also a port that is not of the fabric, and it can be taken out.
func TestSubnetIsWhatWasSaved(t *testing.T) {
	s := openSubnet(t, filepath.Join(t.TempDir(), "p.json"))
	if err := s.Add(ctx, Keyed{Key: 1, Name: "own", Members: []Member{{GUID: 2}}}); err != nil {
		t.Fatal(err)
	}
	theirs := subnet{heading: heading{format, ports}, Partitions: []Keyed{{Key: 2, Name: "theirs",
		Members: []Member{{GUID: 1}, {GUID: foreign}}}}}
	if err := s.Restore(ctx, []byte(theirs.text())); err != nil {
		t.Fatal(err)
	}
	if got := keyed(s); !reflect.DeepEqual(got, theirs.Partitions) {
		t.Errorf("there are %v", got)
	}
	_, replaced := s.All()
	if err := s.Remove(ctx, 2, []GUID{foreign}); err != nil {
		t.Error(err)
	}
	select {
	case <-replaced:
	default:
		t.Error("nobody is told of the change")
	}
	if got := keyed(s); len(got) != 1 || !slices.Equal(got[0].Members, []Member{{GUID: 1}}) {
		t.Errorf("there are %v", got)
	}
}

// ofSubnet is a file with these partitions.
func ofSubnet(partitions string) string {
	return `{"format":1,"fabric":"infiniband/tray-1/hca0","partitions":[` + partitions + `]}`
}

// member is a partition of one port.
func member(key PKey) string { return of(key, 1) }

func of(key PKey, guids ...GUID) string {
	var members []string
	for _, g := range guids {
		members = append(members, fmt.Sprintf(`{"guid":"0x%016x"}`, g))
	}
	return fmt.Sprintf(`{"key":"0x%04x","members":[%s]}`, key, strings.Join(members, ","))
}

var subnetFiles = map[string]bool{
	ofSubnet(``): true,
	ofSubnet(`{"key":"0x0001","members":[{"guid":"0x0000000000000001"},{"guid":"0x02aB00000000000f","full":true}]}`): false,
	ofSubnet(`{"key":"0x0001","members":[{"guid":"0x0000000000000001"},{"guid":"0x02ab00000000000f","full":true}]}`): true,
	ofSubnet(of(1, 1, 2) + "," + of(0x7ffe, 1)): true,
	ofSubnet(member(1) + "," + member(1)):       false,
	ofSubnet(member(2) + "," + member(1)):       false,
	ofSubnet(member(0)):                         false,
	ofSubnet(member(0x7fff)):                    false,
	ofSubnet(member(0x8001)):                    false,
	ofSubnet(of(1)):                             false,
	ofSubnet(of(1, 0)):                          false,
	ofSubnet(of(1, 1, 1)):                       false,
	ofSubnet(of(1, 2, 1)):                       false,
	ofSubnet(`{"key":1,"members":[{"guid":"0x0000000000000001"}]}`):         false,
	ofSubnet(`{"key":"1","members":[{"guid":"0x0000000000000001"}]}`):       false,
	ofSubnet(`{"key":"0x1","members":[{"guid":"0x0000000000000001"}]}`):     false,
	ofSubnet(`{"key":"0x10001","members":[{"guid":"0x0000000000000001"}]}`): false,
	ofSubnet(`{"key":"0x0001","members":[{"guid":1}]}`):                     false,
	ofSubnet(`{"key":"0x0001","members":[{"guid":"0x1"}]}`):                 false,
	ofSubnet(`{"key":"0x0001","members":[{"guid":"0000000000000001"}]}`):    false,
	ofSubnet(`{`): false,
	`{"format":2,"fabric":"infiniband/tray-1/hca0"}`: false,
	`{"fabric":"infiniband/tray-1/hca0"}`:            false,
}

func TestOpenSubnetReadsOnlyWhatItWrites(t *testing.T) {
	for text, ok := range subnetFiles {
		path := filepath.Join(t.TempDir(), "p.json")
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		_, err := OpenSubnet(path, ports, nil, portsKeys)
		if ok != (err == nil) || !ok && !errors.Is(err, errDocument) {
			t.Errorf("%s: %v", text, err)
		}
	}
}

func FuzzReadSubnet(f *testing.F) {
	for text := range subnetFiles {
		f.Add([]byte(text))
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		d, err := readSubnet(b)
		if err != nil {
			return
		}
		written, err := json.Marshal(d)
		if err != nil {
			t.Fatal(err)
		}
		if again, err := readSubnet(written); err != nil || !reflect.DeepEqual(again, d) {
			t.Fatalf("%v became %v: %v", d, again, err)
		}
	})
}
