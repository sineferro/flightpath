// SPDX-License-Identifier: Apache-2.0

package ib

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/internal/gate"
	"github.com/sineferro/flightpath/network"
)

func TestSettings(t *testing.T) {
	dir := t.TempDir()
	file := func(name, text string, mode os.FileMode) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), mode); err != nil {
			t.Fatal(err)
		}
	}
	file("token", "a-token\n", 0o600)
	file("open", "a-token\n", 0o644)
	file("empty", "\n", 0o600)
	good := func() Settings {
		return Settings{Ibsim: "bin/ibsim", Umad2sim: "libumad2sim.so", OpenSM: "opensm", UFM: &UFMSettings{TokenFile: "token"}}
	}
	s := good()
	s.Data = DataSettings{Listen: "h:1", Ports: []string{"host-1/hca0", "host-2/hca0/x=02:00:00:00:00:00:71:01"},
		Limits: []string{"leaf-1/p3=2MB/s", "30MB/s"}}
	s.SAQuery = "/bin/saquery"
	c, err := s.Config(dir)
	if err != nil {
		t.Fatal(err)
	}
	if c.Ibsim != filepath.Join(dir, "bin/ibsim") || c.Umad2sim != filepath.Join(dir, "libumad2sim.so") || c.OpenSM != "opensm" ||
		c.SAQuery != "/bin/saquery" {
		t.Errorf("the files are %+v", c)
	}
	if want := (Data{"h:1", []DataPort{{At: fabric.End{Enclosure: "host-1", Port: "hca0"}},
		{fabric.End{Enclosure: "host-2", Port: "hca0/x"}, "02:00:00:00:00:00:71:01"}},
		Limits{30_000_000, map[fabric.End]int64{{Enclosure: "leaf-1", Port: "p3"}: 2_000_000}}}); !reflect.DeepEqual(c.Data,
		want) {
		t.Errorf("the ports are %+v", c.Data)
	}
	if c.Manager != (fabric.End{}) || c.RoutingEngine != "minhop" || c.UFM.Address != "127.0.0.1:0" || c.UFM.Token != "a-token" ||
		c.UFM.Version != "6.19.0" {
		t.Errorf("where nothing is said it is %+v with %+v", c, c.UFM)
	}
	s = good()
	if s.UFM.Listen, s.UFM.Cert, s.UFM.Key = "0.0.0.0:0", "cert", "key"; s.Check() != nil {
		t.Errorf("with a certificate it may listen anywhere, and Check gives %v", s.Check())
	}
	s = good()
	s.UFM.TokenFile, s.UFM.InsecureFiles = "open", true
	if c, err := s.Config(dir); err != nil || c.UFM.Token != "a-token" {
		t.Errorf("an open file that is to be taken gives %+v, %v", c.UFM, err)
	}
	s = good()
	s.UFM = nil
	s.Manager = "host-1/hca0"
	if c, err := s.Config(""); err != nil || c.UFM != nil || c.Ibsim != "bin/ibsim" ||
		c.Manager != (fabric.End{Enclosure: "host-1", Port: "hca0"}) {
		t.Errorf("it is %+v, %v", c, err)
	}
	for _, c := range []struct {
		setting string
		change  func(*Settings)
		is      error
		inFile  bool // Check cannot see it
	}{
		{"ibsim", func(s *Settings) { s.Ibsim = "" }, nil, false},
		{"umad2sim", func(s *Settings) { s.Umad2sim = "" }, nil, false},
		{"opensm", func(s *Settings) { s.OpenSM = "" }, nil, false},
		{"manager", func(s *Settings) { s.Manager = "host-1" }, nil, false},
		{"manager", func(s *Settings) { s.Manager = "/hca0" }, nil, false},
		{"routingEngine", func(s *Settings) { s.RoutingEngine = "updn," }, nil, false},
		{"routingEngine", func(s *Settings) { s.RoutingEngine = "updn\nqos TRUE" }, nil, false},
		{"data.listen", func(s *Settings) { s.Data.Ports = []string{"a/b"} }, nil, false},
		{"data.listen", func(s *Settings) { s.Data.Listen = ":1" }, nil, false},
		{"data.listen", func(s *Settings) { s.Data = DataSettings{"localhost", []string{"a/b"}, nil} }, nil, false},
		{"data.ports", func(s *Settings) { s.Data = DataSettings{":1", []string{"a"}, nil} }, nil, false},
		{"data.ports", func(s *Settings) { s.Data = DataSettings{":1", []string{"a/b", "a/b"}, nil} }, nil, false},
		{"data.limits", func(s *Settings) { s.Data = DataSettings{":1", []string{"a/b"}, []string{"30"}} }, nil, false},
		{"data.limits", func(s *Settings) { s.Data.Limits = []string{"30MB/s"} }, nil, false},
		{"data.limits", func(s *Settings) { s.QoS, s.Data = true, DataSettings{":1", []string{"a/b"}, []string{"30MB/s"}} }, nil,
			false},
		{"ufm.tokenFile", func(s *Settings) { s.UFM.TokenFile = "" }, nil, false},
		{"ufm.tokenFile", func(s *Settings) { s.UFM.TokenFile = "empty" }, nil, true},
		{"ufm.tokenFile", func(s *Settings) { s.UFM.TokenFile = "open" }, network.ErrExposed, true},
		{"ufm.listen", func(s *Settings) { s.UFM.Listen = "0.0.0.0:0" }, gate.ErrPlain, false},
		{"ufm.cert", func(s *Settings) { s.UFM.Cert = "token" }, nil, false},
		{"ufm.cert", func(s *Settings) { s.UFM.Cert, s.UFM.Key = "token", "token" }, nil, true},
		{"ufm.key", func(s *Settings) { s.UFM.Cert, s.UFM.Key = "token", "open" }, network.ErrExposed, true},
		{"ufm.cert", func(s *Settings) { s.UFM.Cert, s.UFM.Key, s.UFM.InsecureFiles = "token", "open", true }, nil, true},
	} {
		s := good()
		c.change(&s)
		_, err := s.Config(dir)
		if of, is := errors.AsType[*network.SettingError](err); !is || of.Setting != c.setting ||
			c.is != nil && !errors.Is(err, c.is) {
			t.Errorf("%+v: %v, want it of %s", s, err, c.setting)
		}
		if checked := s.Check(); (checked == nil) != c.inFile || !c.inFile && checked.Error() != err.Error() {
			t.Errorf("%+v: Check gives %v, and Config %v", s, checked, err)
		}
	}
	if CheckTechnology("HDR") != nil || CheckTechnology("XDR") == nil {
		t.Error("ibsim has HDR, and has no XDR")
	}
}
