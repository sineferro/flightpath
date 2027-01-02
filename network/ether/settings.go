// SPDX-License-Identifier: Apache-2.0

package ether

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/sineferro/flightpath/internal/ethernet"
	"github.com/sineferro/flightpath/network"
)

// Settings is what a person says of an Ethernet, as a file in YAML has it. A command line has an option for each.
type Settings struct {
	Taps         []string `yaml:"taps"`         // each ENCLOSURE/PORT=NAME, as ParsePattern takes it, and so the next two
	Sockets      []string `yaml:"sockets"`      // with paths. Without any of the four each host's port has a pair in Config.Dir
	UDP          []string `yaml:"udp"`          // with host:port
	Remote       []string `yaml:"remote"`       // each ENCLOSURE/PORT
	RemoteListen string   `yaml:"remoteListen"` // the UDP address for those
	Spine        string   `yaml:"spine"`        // HOST:PORT, by which the pods of a split network reach the spine
	Uplink       string   `yaml:"uplink"`       // SWITCH/PORT=TAP
	Seed         uint64   `yaml:"seed"`
	// QEMU and Devices are of enclosures that QEMU runs: Devices has the file of each, by its name or names with letters, as
	// ParseDevice takes them.
	QEMU    string            `yaml:"qemu"`
	Devices map[string]string `yaml:"devices"`
}

// Config is what the settings say, but for Dir. A relative path of a socket is of dir, or of the directory of the process where
// that is "". An error is a *network.SettingError.
func (s Settings) Config(dir string) (c Config, err error) {
	c = Config{Listen: s.RemoteListen, Seed: s.Seed, Spine: s.Spine, QEMU: s.QEMU}
	if strings.ContainsRune(s.QEMU, '/') {
		c.QEMU = network.Path(dir, s.QEMU)
	}
	for _, enclosure := range slices.Sorted(maps.Keys(s.Devices)) {
		file := s.Devices[enclosure]
		d, err := ParseDevice(enclosure + "=" + file)
		if err == nil {
			d, err = deviceOf(dir, enclosure, file)
		}
		if err != nil {
			return c, &network.SettingError{Setting: "devices", Err: err}
		}
		c.Devices = append(c.Devices, d)
	}
	for _, ports := range []struct {
		name  string
		texts []string
		parse func(string) (Pattern, error)
		to    *[]Pattern
	}{
		{"taps", s.Taps, ParsePattern, &c.Taps}, {"sockets", s.Sockets, ParsePattern, &c.Sockets},
		{"udp", s.UDP, ParsePattern, &c.UDP}, {"remote", s.Remote, ParseRemote, &c.Remote},
	} {
		for _, text := range ports.texts {
			p, err := ports.parse(text)
			if err == nil && ports.name == "sockets" {
				p, err = socketsOf(dir, text)
			}
			if err != nil {
				return c, &network.SettingError{Setting: ports.name, Err: err}
			}
			*ports.to = append(*ports.to, p)
		}
	}
	switch {
	case s.Spine != "" && !ethernet.CanDial(context.Background(), s.Spine):
		return c, &network.SettingError{Setting: "spine", Err: errors.New("it is HOST:PORT")}
	case len(s.Remote) > 0 && s.RemoteListen == "":
		return c, &network.SettingError{Setting: "remoteListen", Err: errors.New("the ports of remote need it")}
	case len(s.Remote) == 0 && s.Spine == "" && s.RemoteListen != "":
		return c, &network.SettingError{Setting: "remoteListen", Err: errors.New("it is for the ports of remote, and for spine")}
	case s.Spine != "" && s.RemoteListen == "":
		return c, &network.SettingError{Setting: "remoteListen", Err: errors.New("the pods come to it, where spine leads")}
	case s.Uplink != "":
		u, err := ethernet.ParseUplink(s.Uplink)
		if err != nil {
			return c, &network.SettingError{Setting: "uplink", Err: err}
		}
		c.Uplink = Uplink(u)
	}
	return c, nil
}

// deviceOf is ParseDevice with the file of dir.
func deviceOf(dir, enclosure, file string) (Device, error) {
	if network.Path(dir, file) != file && ethernet.Letters.MatchString(dir) {
		return Device{}, fmt.Errorf("%s is of the directory %s, whose %% would stand for a part of a name: "+
			"give the whole path, or another directory", file, dir)
	}
	return ParseDevice(enclosure + "=" + network.Path(dir, file))
}

// socketsOf is the pattern of a text that is one, with its path of dir.
func socketsOf(dir, text string) (Pattern, error) {
	port, path, _ := strings.Cut(text, "=")
	if network.Path(dir, path) != path && ethernet.Letters.MatchString(dir) {
		return Pattern{}, fmt.Errorf("%s is of the directory %s, whose %% would stand for a part of a port: "+
			"give the whole path, or another directory", path, dir)
	}
	return ParsePattern(port + "=" + network.Path(dir, path))
}
