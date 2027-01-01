// SPDX-License-Identifier: Apache-2.0

package nvlink

import (
	"cmp"
	"errors"
	"fmt"
	"log/slog"
	"regexp"

	"github.com/sineferro/libhootl/clock"
	"github.com/sineferro/libhootl/files/secret"
	"github.com/sineferro/libhootl/net/tlscert"
	"github.com/sineferro/libhootl/net/tlsfiles"

	"github.com/sineferro/flightpath/internal/gate"
	"github.com/sineferro/flightpath/network"
)

// What the settings are where nobody says them. The names are those that package cabling gives, and those of a GPU's Processor
// in Redfish.
const (
	DefaultListen       = "127.0.0.1:0"
	DefaultGPUPort      = `^gpu(\d+)-nvlink\d+$`
	DefaultGPUProcessor = `^GPU_(\d+)$`
)

// Settings is what a person says of a domain, as a file in YAML has it. A command line has an option for each but for the last
// two, as its GPUs have the names of package cabling.
type Settings struct {
	Primary         string       `yaml:"primary"` // "" for the first switch that a GPU has a cable to
	NMXC            NMXCSettings `yaml:"nmxc"`
	MulticastGroups uint32       `yaml:"multicastGroups"`
	GPUPort         string       `yaml:"gpuPort"`
	GPUProcessor    string       `yaml:"gpuProcessor"`
}

// NMXCSettings is the part of Settings on NMX-C, which is served always.
type NMXCSettings struct {
	Listen   string `yaml:"listen"`
	Cert     string `yaml:"cert"`
	Key      string `yaml:"key"`
	ClientCA string `yaml:"clientCA"`
	// InsecureFiles takes the file of a key that others can read or write. It is for who runs the program to say, and no file of
	// settings has it.
	InsecureFiles bool `yaml:"-"`
}

// Check finds what is wrong with the settings themselves, and opens no file that they name. An error is a *network.SettingError.
func (s Settings) Check() error {
	_, err := s.plain()
	return err
}

// plain is a Config of all that is in no file.
func (s Settings) plain() (c Config, err error) {
	wrong := func(setting string, err error) (Config, error) {
		return Config{}, &network.SettingError{Setting: setting, Err: err}
	}
	c = Config{Primary: s.Primary, Address: cmp.Or(s.NMXC.Listen, DefaultListen), MulticastGroups: s.MulticastGroups}
	if (s.NMXC.Cert == "") != (s.NMXC.Key == "") {
		return wrong("nmxc.cert", errors.New("cert and key go together"))
	}
	if s.NMXC.ClientCA != "" && s.NMXC.Cert == "" {
		return wrong("nmxc.clientCA", errors.New("it is for a server that has a certificate"))
	}
	if err := gate.CheckAddress(c.Address, s.NMXC.Cert == ""); err != nil {
		return wrong("nmxc.listen", err)
	}
	for _, p := range []struct {
		name, text, otherwise string
		to                    **regexp.Regexp
	}{
		{"gpuPort", s.GPUPort, DefaultGPUPort, &c.GPUPort},
		{"gpuProcessor", s.GPUProcessor, DefaultGPUProcessor, &c.GPUProcessor},
	} {
		if p.text == "" {
			p.text = p.otherwise
		}
		re, err := regexp.Compile(p.text)
		if err != nil || re.NumSubexp() < 1 {
			return wrong(p.name, fmt.Errorf("%q is no regular expression with a group, for the GPU's number", p.text))
		}
		*p.to = re
	}
	return c, nil
}

// Config is what the settings say, but for Dir, BMC, Name and Version, and has read the files that they name. A relative path is
// of dir, or of the directory of the process where that is "". An error is a *network.SettingError.
func (s Settings) Config(dir string) (c Config, err error) {
	wrong := func(setting string, err error) (Config, error) {
		return Config{}, &network.SettingError{Setting: setting, Err: err}
	}
	if c, err = s.plain(); err != nil {
		return Config{}, err
	}
	if s.NMXC.Cert == "" {
		return c, nil
	}
	c.Certificate = tlsfiles.Files{Cert: network.Path(dir, s.NMXC.Cert), Key: network.Path(dir, s.NMXC.Key),
		Insecure: s.NMXC.InsecureFiles}
	// A key that is open is said first, whatever else is wrong.
	if err := (secret.Files{TakeOpen: s.NMXC.InsecureFiles}).Check(c.Certificate.Key); errors.Is(err, secret.ErrOpen) {
		return wrong("nmxc.key", err)
	}
	if _, err := gate.TLS(c.Certificate, slog.New(slog.DiscardHandler)); err != nil {
		return wrong("nmxc.cert", err)
	}
	// The CA is looked at by itself, so that what is wrong in it is not laid to the certificate.
	if c.Certificate.ClientCA = network.Path(dir, s.NMXC.ClientCA); c.Certificate.ClientCA != "" {
		if _, _, err := tlscert.Read(c.Certificate.ClientCA, clock.Real().Now()); err != nil {
			return wrong("nmxc.clientCA", err)
		}
	}
	return c, nil
}
