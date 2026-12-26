// SPDX-License-Identifier: Apache-2.0

package ufm

import (
	"encoding/json/v2"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/sineferro/flightpath/internal/infiniband"
	"github.com/sineferro/flightpath/internal/partition"
)

const (
	guidsData = "guids_data"
	qosConf   = "qos_conf"

	full, limited = "full", "limited"
)

type (
	version struct {
		// The version of UFM that `--ufm-version` names. It says nothing of flightpath's own.
		Release string `json:"ufm_release_version"`
	}
	smConf struct {
		// The upper half of the ports' GIDs, in hexadecimal with 0x, as the keys are.
		SubnetPrefix string `json:"subnet_prefix"`
		// The key that a manager gives to set a port.
		MKey string `json:"m_key"`
		// The key by which subnet managers know each other.
		SMKey string `json:"sm_key"`
		// The key of the subnet administration's trusted requests.
		SAKey string `json:"sa_key"`
		// Always false, as OpenSM has no M_Key for each port.
		MKeyPerPort bool `json:"m_key_per_port"`
	}
	port struct {
		// The port's GUID, 16 hexadecimal digits.
		GUID string `json:"guid"`
		// The GUID with the port's number behind it, which is 1.
		Name string `json:"name"`
		// The GUID of the adapter that has the port.
		SystemID string `json:"systemID"`
		// The LID that the subnet manager gave, 0 before that.
		LID uint16 `json:"lid"`
		// The port in the site's cables, as hca0.
		DName string `json:"dname"`
		// The enclosure in the site that has it, as tray-1.
		SystemName string `json:"system_name"`
		// Whether the link is up.
		PhysicalState string `json:"physical_state" enum:"Link Down,Link Up"`
		// The state in the fabric. A port is of use when it is Active.
		LogicalState string `json:"logical_state" enum:"Down,Initialize,Armed,Active"`
	}
	partitionShown struct {
		// The name, which is made of the P_Key, or management for the default partition.
		Partition string `json:"partition"`
		// Whether IP over InfiniBand is on in it.
		IPoIB bool `json:"ip_over_ib"`
		// Only with `qos_conf=true`.
		QoS *qos `json:"qos_conf,omitzero"`
		// Only with `guids_data=true`. The default partition has none listed, although every port is in it.
		GUIDs []member `json:"guids,omitzero"`
		// Of the default partition alone, with `guids_data=true`: what every port is in it.
		Membership string `json:"membership,omitzero" enum:"full"`
	}
	qos struct {
		// The MTU in KiB, 2 or 4.
		MTU int `json:"mtu_limit"`
		// The service level, from 0 to 15.
		ServiceLevel int `json:"service_level"`
		// The rate in Gb/s.
		Rate float64 `json:"rate_limit"`
	}
	member struct {
		// The port's GUID, 16 hexadecimal digits.
		GUID string `json:"guid"`
		// Whether the P_Key is the first in the port's table, in place of the default one.
		Index0 bool `json:"index0"`
		// Two limited members do not reach each other.
		Membership string `json:"membership" enum:"full,limited"`
	}
	// The members of a body are pointers, so that one that is not there is told from an empty one.
	binding struct {
		// The P_Key, from 0x1 to 0x7ffe. Without the 0x it is decimal.
		Key *string `json:"pkey"`
		// Whether IP over InfiniBand is on in the partition.
		IPoIB *bool `json:"ip_over_ib"`
		// What the ports become. Two limited members do not reach each other.
		Membership *string `json:"membership" enum:"full,limited"`
		// Whether the P_Key is the first in the ports' tables, in place of the default one.
		Index0 *bool `json:"index0"`
		// The ports, each by a GUID of up to 16 hexadecimal digits, with 0x or without.
		GUIDs []string `json:"guids"`
	}
	unbinding struct {
		// The P_Key, from 0x1 to 0x7ffe. Without the 0x it is decimal.
		Key *string `json:"pkey"`
		// The ports to take out. One that is not in the partition is passed over.
		GUIDs []string `json:"guids"`
	}
	setting struct {
		// The P_Key, from 0x1 to 0x7ffe. Without the 0x it is decimal.
		Key *string `json:"pkey"`
		// The MTU in KiB, 2 or 4.
		MTU *int `json:"mtu_limit"`
		// The service level, from 0 to 15.
		ServiceLevel *int `json:"service_level"`
		// The rate in Gb/s.
		Rate *float64 `json:"rate_limit"`
	}
)

// empty is what a change is answered with, and a partition that is not there: the client knows that by it.
type empty struct{}

var done = empty{}

func (s *Server) version(call) (any, error) { return version{s.Version}, nil }

func smConfig(call) (any, error) {
	hex := func(v uint64) string { return fmt.Sprintf("0x%016x", v) }
	// OpenSM has no M_Key for each port.
	return smConf{hex(infiniband.SubnetPrefix), hex(infiniband.MKey), hex(infiniband.SMKey), hex(infiniband.SAKey), false}, nil
}

func (s *Server) ports(c call) (any, error) {
	if c.query.Has("sys_type") && c.query.Get("sys_type") != "Computer" {
		return nil, bad("only ports of computers are listed")
	}
	ports, err := s.Fabric.Ports(c.ctx)
	if err != nil {
		return nil, err
	}
	all := []port{}
	for _, p := range ports {
		physical := "Link Down"
		if p.LinkUp {
			physical = "Link Up"
		}
		all = append(all, port{GUID: guid(p.GUID), Name: guid(p.GUID) + "_1", SystemID: guid(p.System), LID: p.LID,
			DName: p.End.Port, SystemName: p.End.Enclosure, PhysicalState: physical, LogicalState: p.State})
	}
	return all, nil
}

func guid(g partition.GUID) string { return fmt.Sprintf("%016x", g) }

// keyed is every partition with the default one. Its ports are not listed, although every one is in it: the controller would
// count it as another partition of each, and wait for ever for a port to be in its own alone.
func (s *Server) keyed() []partition.Keyed {
	all, _ := s.Partitions.All()
	return append(all, partition.Keyed{Key: partition.DefaultKey, Name: "management", IPoIB: true})
}

func (s *Server) partitions(c call) (any, error) {
	guids, qos, err := parts(c)
	if err != nil {
		return nil, err
	}
	all := map[string]partitionShown{}
	for _, p := range s.keyed() {
		all[fmt.Sprintf("0x%x", p.Key)] = show(p, guids, qos)
	}
	return all, nil
}

func (s *Server) partition(c call) (any, error) {
	guids, qos, err := parts(c)
	if err != nil {
		return nil, err
	}
	key, err := parseKey(c.pkey)
	if err != nil {
		return nil, err
	}
	all := s.keyed()
	i := slices.IndexFunc(all, func(p partition.Keyed) bool { return p.Key == key })
	if i < 0 {
		return done, nil
	}
	return show(all[i], guids, qos), nil
}

// parts is what the call asks for of a partition beside its name.
func parts(c call) (guids, qos bool, err error) {
	for name, asked := range map[string]*bool{guidsData: &guids, qosConf: &qos} {
		if value := c.query.Get(name); value == "true" {
			*asked = true
		} else if c.query.Has(name) && value != "false" {
			return false, false, bad(name + " is true or false")
		}
	}
	return guids, qos, nil
}

func show(p partition.Keyed, withGUIDs, withQoS bool) partitionShown {
	v := partitionShown{Partition: p.Name, IPoIB: p.IPoIB}
	if withQoS {
		v.QoS = &qos{MTU: 2, Rate: 2.5}
		if p.QoS != (partition.QoS{}) {
			*v.QoS = qos(p.QoS)
		}
	}
	if withGUIDs {
		v.GUIDs = []member{}
		for _, m := range p.Members {
			v.GUIDs = append(v.GUIDs, member{guid(m.GUID), m.Index0, membership(m.Full)})
		}
		if p.Key == partition.DefaultKey {
			v.Membership = membership(true)
		}
	}
	return v
}

func membership(isFull bool) string {
	if isFull {
		return full
	}
	return limited
}

// change does nothing while nobody would put it in force.
func (s *Server) change(do func() error) (any, error) {
	if err := s.Fabric.Managed(); err != nil {
		return nil, err
	}
	return done, do()
}

func (s *Server) bind(c call) (any, error) {
	var b binding
	if decode(c.body, &b) != nil || b.Key == nil || b.IPoIB == nil || b.Membership == nil || b.Index0 == nil || b.GUIDs == nil {
		return nil, bad("the body is an object of pkey, ip_over_ib, membership, index0 and guids, and of nothing else")
	}
	if *b.Membership != full && *b.Membership != limited {
		return nil, bad("membership is full or limited")
	}
	key, guids, err := parse(*b.Key, b.GUIDs)
	if err != nil {
		return nil, err
	}
	p := partition.Keyed{Key: key, Name: fmt.Sprintf("api_pkey_0x%x", key), IPoIB: *b.IPoIB}
	for _, g := range guids {
		p.Members = append(p.Members, partition.Member{GUID: g, Full: *b.Membership == full, Index0: *b.Index0})
	}
	return s.change(func() error { return s.Partitions.Add(c.ctx, p) })
}

func (s *Server) unbind(c call) (any, error) {
	var b unbinding
	if decode(c.body, &b) != nil || b.Key == nil || b.GUIDs == nil {
		return nil, bad("the body is an object of pkey and guids, and of nothing else")
	}
	key, guids, err := parse(*b.Key, b.GUIDs)
	if err != nil {
		return nil, err
	}
	return s.change(func() error { return s.Partitions.Remove(c.ctx, key, guids) })
}

// rates is what the client can read, in Gb/s. It fails for the whole fabric at another one, and so at another MTU or level.
var rates = []float64{2.5, 5, 10, 14, 20, 25, 30, 40, 56, 60, 80, 100, 112, 120, 168, 200, 300}

func (s *Server) setQoS(c call) (any, error) {
	var b setting
	if decode(c.body, &b) != nil || b.Key == nil || b.MTU == nil || b.ServiceLevel == nil || b.Rate == nil {
		return nil, bad("the body is an object of pkey, mtu_limit, service_level and rate_limit, and of nothing else")
	}
	if *b.MTU != 2 && *b.MTU != 4 || *b.ServiceLevel < 0 || *b.ServiceLevel > 15 || !slices.Contains(rates, *b.Rate) {
		return nil, bad("mtu_limit is 2 or 4, service_level from 0 to 15, and rate_limit a rate of InfiniBand up to 300")
	}
	key, err := parseKey(*b.Key)
	if err != nil {
		return nil, err
	}
	return s.change(func() error {
		return s.Partitions.SetQoS(c.ctx, key, partition.QoS{MTU: *b.MTU, ServiceLevel: *b.ServiceLevel, Rate: *b.Rate})
	})
}

func decode(body []byte, into any) error {
	return json.Unmarshal(body, into, json.RejectUnknownMembers(true))
}

func parse(key string, guids []string) (partition.PKey, []partition.GUID, error) {
	k, err := parseKey(key)
	if err != nil {
		return 0, nil, err
	}
	var all []partition.GUID
	for _, text := range guids {
		g, err := strconv.ParseUint(strings.TrimPrefix(text, "0x"), 16, 64)
		if err != nil {
			return 0, nil, bad("a GUID is of up to 16 hexadecimal digits")
		}
		all = append(all, partition.GUID(g))
	}
	return k, all, nil
}

// parseKey takes a decimal number where there is no 0x, as the client and NVIDIA's mock do.
func parseKey(text string) (partition.PKey, error) {
	digits, hex := strings.CutPrefix(text, "0x")
	base := 10
	if hex {
		base = 16
	}
	key, err := strconv.ParseUint(digits, base, 16)
	if err != nil || partition.PKey(key) > partition.DefaultKey {
		return 0, bad("a P_Key is from 0x0 to 0x7fff, and is decimal without the 0x")
	}
	return partition.PKey(key), nil
}
