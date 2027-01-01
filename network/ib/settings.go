// SPDX-License-Identifier: Apache-2.0

package ib

import (
	"cmp"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"slices"
	"strings"

	"github.com/sineferro/libhootl/files/secret"
	"github.com/sineferro/libhootl/net/tlsfiles"

	"github.com/sineferro/flightpath/internal/gate"
	"github.com/sineferro/flightpath/internal/infiniband"
	"github.com/sineferro/flightpath/network"
)

// What the settings are where nobody says them.
const (
	DefaultRoutingEngine = "minhop"
	DefaultUFMListen     = "127.0.0.1:0"
	DefaultUFMVersion    = "6.19.0"
)

// Settings is what a person says of a fabric, as a file in YAML has it. A command line has an option for each. A program is a
// path, or a name alone for one of PATH.
type Settings struct {
	Manager       string       `yaml:"manager"`  // enclosure/port, "" for the first adapter's port that has a cable
	Ibsim         string       `yaml:"ibsim"`    // needed, and so are the next two
	Umad2sim      string       `yaml:"umad2sim"` // the path of ibsim's library
	OpenSM        string       `yaml:"opensm"`
	RoutingEngine string       `yaml:"routingEngine"`
	QoS           bool         `yaml:"qos"`
	Routes        bool         `yaml:"routes"`
	SAQuery       string       `yaml:"saquery"`
	Data          DataSettings `yaml:"data"`
	UFM           *UFMSettings `yaml:"ufm"` // nil for no API
}

// DataSettings is the part of Settings on the cards of guests, which send data. Listen and Ports are both there or
// neither, and Limits only with them.
type DataSettings struct {
	Listen string   `yaml:"listen"` // host:port, UDP over IPv4
	Ports  []string `yaml:"ports"`  // each ENCLOSURE/PORT, or ENCLOSURE/PORT=GUID with the port's
	Limits []string `yaml:"limits"` // of all cables, as 30MB/s, and of single ones, as leaf-1/p3=10MB/s. None for no limit
}

// UFMSettings is the part of Settings on UFM's API.
type UFMSettings struct {
	Listen    string `yaml:"listen"`
	TokenFile string `yaml:"tokenFile"` // needed
	Cert      string `yaml:"cert"`
	Key       string `yaml:"key"`
	Version   string `yaml:"version"`
	// InsecureFiles takes the file of a token or a key that others can read or write. It is for who runs the program to say, and
	// no file of settings has it.
	InsecureFiles bool `yaml:"-"`
}

var engines = regexp.MustCompile(`^[\w-]+(,[\w-]+)*$`)

// CheckTechnology says whether a fabric of this one can run.
func CheckTechnology(name string) error {
	if !slices.Contains(infiniband.Speeds, name) {
		return fmt.Errorf("InfiniBand is simulated as EDR, HDR or NDR, and not as %s", name)
	}
	return nil
}

// Check finds what is wrong with the settings themselves, and opens no file that they name. An error is a *network.SettingError.
func (s Settings) Check() error {
	wrong := func(setting string, err error) error { return &network.SettingError{Setting: setting, Err: err} }
	for _, needed := range [][2]string{{"ibsim", s.Ibsim}, {"umad2sim", s.Umad2sim}, {"opensm", s.OpenSM}} {
		if needed[1] == "" {
			return wrong(needed[0], errors.New("InfiniBand needs it"))
		}
	}
	if enclosure, port, _ := strings.Cut(s.Manager, "/"); s.Manager != "" && (enclosure == "" || port == "") {
		return wrong("manager", fmt.Errorf("%q is not enclosure/port", s.Manager))
	}
	if s.RoutingEngine != "" && !engines.MatchString(s.RoutingEngine) {
		return wrong("routingEngine", errors.New("it is the name of an engine of OpenSM's, or several with commas between"))
	}
	if _, err := s.Data.config(s.QoS); err != nil {
		return err
	}
	if s.UFM == nil {
		return nil
	}
	if (s.UFM.Cert == "") != (s.UFM.Key == "") {
		return wrong("ufm.cert", errors.New("cert and key go together"))
	}
	if err := gate.CheckAddress(cmp.Or(s.UFM.Listen, DefaultUFMListen), s.UFM.Cert == ""); err != nil {
		return wrong("ufm.listen", err)
	}
	if s.UFM.TokenFile == "" {
		return wrong("ufm.tokenFile", errors.New("the API needs it"))
	}
	return nil
}

// Config is what the settings say, but for Dir and Speed, and has read the files that they name. A relative path is of dir, or
// of the directory of the process where that is "". An error is a *network.SettingError.
func (s Settings) Config(dir string) (c Config, err error) {
	program := func(name string) string {
		if !strings.Contains(name, "/") {
			return name
		}
		return network.Path(dir, name)
	}
	if err := s.Check(); err != nil {
		return Config{}, err
	}
	c = Config{Ibsim: program(s.Ibsim), OpenSM: program(s.OpenSM), SAQuery: program(s.SAQuery),
		Umad2sim: network.Path(dir, s.Umad2sim), RoutingEngine: cmp.Or(s.RoutingEngine, DefaultRoutingEngine),
		QoS: s.QoS, Routes: s.Routes}
	c.Manager.Enclosure, c.Manager.Port, _ = strings.Cut(s.Manager, "/")
	if c.Data, err = s.Data.config(s.QoS); err != nil {
		return Config{}, err
	}
	if s.UFM != nil {
		if c.UFM, err = s.UFM.config(dir); err != nil {
			return Config{}, err
		}
	}
	return c, nil
}

func (s DataSettings) config(qos bool) (Data, error) {
	wrong := func(setting string, err error) (Data, error) {
		return Data{}, &network.SettingError{Setting: "data." + setting, Err: err}
	}
	d := Data{Listen: s.Listen}
	for _, text := range s.Ports {
		p, err := infiniband.ParseDataPort(text)
		if err != nil {
			return wrong("ports", err)
		}
		d.Ports = append(d.Ports, DataPort(p))
	}
	if err := d.engine().CheckListen(); err != nil {
		return wrong("listen", err)
	}
	if err := d.engine().CheckPorts(); err != nil {
		return wrong("ports", err)
	}
	limits, err := infiniband.ParseLimits(s.Limits)
	if err := cmp.Or(err, limits.Check(d.engine(), qos)); err != nil {
		return wrong("limits", err)
	}
	d.Limits = Limits(limits)
	return d, nil
}

// config is of settings that Check takes.
func (s UFMSettings) config(dir string) (*UFM, error) {
	wrong := func(setting string, err error) (*UFM, error) {
		return nil, &network.SettingError{Setting: "ufm." + setting, Err: err}
	}
	u := &UFM{Address: cmp.Or(s.Listen, DefaultUFMListen), Version: cmp.Or(s.Version, DefaultUFMVersion)}
	if s.Cert != "" {
		u.Certificate = tlsfiles.Files{Cert: network.Path(dir, s.Cert), Key: network.Path(dir, s.Key), Insecure: s.InsecureFiles}
		// A key that is open is said first, whatever else is wrong.
		if err := (secret.Files{TakeOpen: s.InsecureFiles}).Check(u.Certificate.Key); errors.Is(err, secret.ErrOpen) {
			return wrong("key", err)
		}
		if _, err := gate.TLS(u.Certificate, slog.New(slog.DiscardHandler)); err != nil {
			return wrong("cert", err)
		}
	}
	var err error
	if u.Token, err = token(network.Path(dir, s.TokenFile), s.InsecureFiles); err != nil {
		return wrong("tokenFile", err)
	}
	return u, nil
}

// token reads the file of a token that others gave out, so it may be shorter than one of this program's. The file is closed to
// others, or insecure takes it all the same.
func token(file string, insecure bool) (string, error) {
	b, err := secret.Files{TakeOpen: insecure}.Read(file, secret.MaxFile)
	if err != nil {
		return "", err
	}
	text := strings.TrimSpace(string(b))
	if text == "" {
		return "", fmt.Errorf("there is no token in %s", file)
	}
	return text, nil
}
