// SPDX-License-Identifier: Apache-2.0

package partition

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const rack = "nvlink/sw-1"

var ctx = context.Background()

func open(t *testing.T, path string, groups uint32) *Domain {
	t.Helper()
	s, err := OpenDomain(path, rack, groups)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func create(s *Domain, name string, groups uint32, members ...GUID) error {
	_, err := s.Create(ctx, name, members, groups)
	return err
}

func TestChanges(t *testing.T) {
	type does = func(*Domain) error
	create := func(name string, groups uint32, members ...GUID) does {
		return func(s *Domain) error { return create(s, name, groups, members...) }
	}
	add := func(id uint32, members ...GUID) does {
		return func(s *Domain) error { return s.Add(ctx, id, members) }
	}
	remove := func(id uint32, members ...GUID) does {
		return func(s *Domain) error { return s.Remove(ctx, id, members) }
	}
	del := func(id uint32) does { return func(s *Domain) error { return s.Delete(ctx, id) } }
	a := Partition{ID: 1, Name: "a", Members: []GUID{10, 11}, Groups: 4}
	b := Partition{ID: 2, Name: "b", Members: []GUID{20}, Groups: 2}
	for _, c := range []struct {
		name string
		do   does
		err  error
		want []Partition
	}{
		{"create", create("c", 2, 31, 30, 31), nil, []Partition{a, b, {3, "c", []GUID{30, 31}, 2}}},
		{"create without a name", create("", 0, 30), nil, []Partition{a, b, {3, "", []GUID{30}, 0}}},
		{"a name twice", create("a", 0, 30), ErrName, nil},
		{"a member of another", create("c", 0, 30, 11), ErrMember, nil},
		{"more groups than are left", create("c", 3, 30), ErrGroups, nil},
		{"add", add(1, 12, 10, 9), nil, []Partition{{1, "a", []GUID{9, 10, 11, 12}, 4}, b}},
		{"add a member of another", add(1, 12, 20), ErrMember, nil},
		{"add to none", add(3, 30), ErrUnknown, nil},
		{"remove", remove(1, 10, 20), nil, []Partition{{1, "a", []GUID{11}, 4}, b}},
		{"remove the last", remove(2, 20), nil, []Partition{a, {2, "b", []GUID{}, 2}}},
		{"remove from none", remove(3, 10), ErrUnknown, nil},
		{"delete", del(1), nil, []Partition{b}},
		{"delete none", del(3), nil, []Partition{a, b}},
	} {
		t.Run(c.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "made", "p.json")
			s := open(t, path, 8)
			for _, do := range []does{create("a", 4, 10, 11), create("b", 2, 20)} {
				if err := do(s); err != nil {
					t.Fatal(err)
				}
			}
			if err := c.do(s); !errors.Is(err, c.err) {
				t.Fatalf("it gave %v, not %v", err, c.err)
			}
			if c.err != nil {
				c.want = []Partition{a, b}
			}
			s.Close()
			again := open(t, path, 8)
			if got := s.All(); !reflect.DeepEqual(got, c.want) || !reflect.DeepEqual(again.All(), c.want) {
				t.Errorf("there are %v, and %v on disk, not %v", got, again.All(), c.want)
			}
			if again.ID() != s.ID() {
				t.Error("the domain has another id after a restart")
			}
		})
	}
}

func TestAnIDIsNotGivenTwice(t *testing.T) {
	path := filepath.Join(t.TempDir(), "p.json")
	s := open(t, path, 0)
	if err := errors.Join(create(s, "a", 1<<31), create(s, "b", 1<<31), s.Delete(ctx, 2)); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s = open(t, path, 0)
	if err := errors.Join(create(s, "c", 0), s.Delete(ctx, 1), create(s, "d", 0)); err != nil {
		t.Fatal(err)
	}
	if all := s.All(); all[0].ID != 3 || all[1].ID != 4 {
		t.Error(all)
	}
}

func TestAChangeThatIsNotWritten(t *testing.T) {
	path := filepath.Join(t.TempDir(), "p.json")
	s := open(t, path, 0)
	err := errors.Join(create(s, "a", 0, 1, 2), create(s, "b", 0), os.Remove(path), os.Mkdir(path, 0o700))
	if err != nil {
		t.Fatal(err)
	}
	was := []Partition{{1, "a", []GUID{1, 2}, 0}, {2, "b", nil, 0}}
	for _, err := range []error{create(s, "c", 0), s.Remove(ctx, 1, []GUID{1}), s.Delete(ctx, 1)} {
		if !errors.Is(err, errDisk) || !reflect.DeepEqual(s.All(), was) {
			t.Errorf("%v: %v, not %v", err, s.All(), was)
		}
	}
}

func TestAnIDThatIsNotGiven(t *testing.T) {
	path := filepath.Join(t.TempDir(), "p.json")
	if err := os.WriteFile(path, []byte(`{`+id+`,"next":32765}`), 0o600); err != nil {
		t.Fatal(err)
	}
	s := open(t, path, 0)
	for _, want := range []uint32{32765, 32767, 32768} {
		if got, err := s.Create(ctx, "", nil, 0); got != want || err != nil {
			t.Errorf("%d, not %d: %v", got, want, err)
		}
	}
}

func TestADirectoryIsOfOneDomain(t *testing.T) {
	path := filepath.Join(t.TempDir(), "p.json")
	s := open(t, path, 0)
	if _, err := OpenDomain(path, rack, 0); !errors.Is(err, errTaken) {
		t.Fatal(err)
	}
	s.Close()
	open(t, path, 0)
}

const id = `"format":1,"fabric":"nvlink/sw-1","domain":"6a1f3c52-9d0e-4b7a-8c11-2f6e5d4c3b2a"`

// ofDomain is a file with these partitions, where the next has the id 3.
func ofDomain(partitions string) string {
	return `{` + id + `,"next":3,"partitions":[` + partitions + `]}`
}

var files = map[string]bool{
	ofDomain(`{"id":1,"members":["0x0000000000000001"]},{"id":2,"members":["0x0000000000000002"]}`): true,
	ofDomain(`{"id":1,"members":["0x0000000000000001"]},{"id":2,"members":["0x0000000000000001"]}`): false,
	ofDomain(`{"id":1,"members":[1]}`): false,
	ofDomain(`{"id":1},{"id":1}`):      false,
	ofDomain(`{"id":3}`):               false,
	ofDomain(`{"id":0}`):               false,
	`{` + id + `}`:                     false,
	`{` + id + `,"next":1`:             false,
	strings.Replace(ofDomain(``), "6a1f3c52-9d0e-4b7a-8c11-2f6e5d4c3b2a", "00000000-0000-0000-0000-000000000000", 1): false,
	strings.Replace(ofDomain(``), "6a1f3c52-9d0e-4b7a-8c11-2f6e5d4c3b2a", "rack", 1):                                 false,
	strings.Replace(ofDomain(``), `"format":1`, `"format":2`, 1):                                                     false,
	strings.Replace(ofDomain(``), `"format":1,`, ``, 1):                                                              false,
	ofDomain(``): true,
}

func TestOpenReadsOnlyWhatItWrites(t *testing.T) {
	for text, ok := range files {
		path := filepath.Join(t.TempDir(), "p.json")
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		_, err := OpenDomain(path, rack, 0)
		if ok != (err == nil) || !ok && !errors.Is(err, errDocument) {
			t.Errorf("%s: %v", text, err)
		}
	}
}

func FuzzRead(f *testing.F) {
	for text := range files {
		f.Add([]byte(text))
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		d, err := readDomain(b)
		if err != nil {
			return
		}
		written, err := json.Marshal(d)
		if err != nil {
			t.Fatal(err)
		}
		if again, err := readDomain(written); err != nil || !reflect.DeepEqual(again, d) {
			t.Fatalf("%v became %v: %v", d, again, err)
		}
	})
}
