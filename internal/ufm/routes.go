// SPDX-License-Identifier: Apache-2.0

package ufm

import (
	"fmt"
	"net/http"
	"strings"
)

// route is a call with what docs/reference/ufm-api.json says of it.
type route struct {
	method, path string
	do           func(call) (any, error)

	id, summary, about, tag string

	params   []param
	body     any   // of the type that it takes, nil for none
	answers  []any // of each type that it is answered with
	refusals map[int]string
}

// param is a parameter of the query.
type param struct {
	name, about string
	values      []string
}

const (
	ofFabric     = "fabric"
	ofPartitions = "partitions"
)

var (
	asked = []param{
		{guidsData, "Whether to give the members too.", []string{"true", "false"}},
		{qosConf, "Whether to give the QoS too.", []string{"true", "false"}},
	}

	// every has what any call is refused with.
	every = map[int]string{
		http.StatusBadRequest: "A parameter, the P_Key or the body is not as said here, or has something that is not known. " +
			"Nothing is passed over.",
		http.StatusUnauthorized:          "The token is not the one of this server.",
		http.StatusRequestEntityTooLarge: "The body has more than 1 MiB.",
	}
)

const unchanged = "The disk does not take the change, or OpenSM is not running although it has power. " +
	"Nothing is changed."

func (s *Server) routes() []route {
	return []route{{
		method: "GET", path: "app/ufm_version", do: s.version,
		id: "get-version", tag: ofFabric, summary: "Tell the version of UFM",
		about:   "The version is what `--ufm-version` says, for clients that look at it.",
		answers: []any{version{}},
	}, {
		method: "GET", path: "app/smconf", do: smConfig,
		id: "get-subnet-manager-settings", tag: ofFabric, summary: "Show the subnet manager's keys",
		about:   "The keys and the subnet prefix are those that OpenSM is started with, which are its defaults.",
		answers: []any{smConf{}},
	}, {
		method: "GET", path: "resources/ports", do: s.ports,
		id: "list-ports", tag: ofFabric, summary: "List the adapters' ports",
		about: "Each port has the LID and the state that it has in the fabric at that moment, asked of ibsim. " +
			"Ports of switches are not listed.",
		params:   []param{{"sys_type", "The one kind that is listed. It is the same without.", []string{"Computer"}}},
		answers:  []any{[]port{}},
		refusals: map[int]string{http.StatusServiceUnavailable: "The fabric does not answer."},
	}, {
		method: "GET", path: "resources/pkeys", do: s.partitions,
		id: "list-partitions", tag: ofPartitions, summary: "List the partitions",
		about:   "The answer has each partition by its P_Key, in hexadecimal with 0x, and the default one, 0x7fff, among them.",
		params:  asked,
		answers: []any{map[string]partitionShown{}},
	}, {
		method: "GET", path: "resources/pkeys/{pkey}", do: s.partition,
		id: "get-partition", tag: ofPartitions, summary: "Show a partition",
		about:   "A partition that is not there is `{}`, with the status 200. A P_Key without 0x is decimal.",
		params:  asked,
		answers: []any{partitionShown{}, done},
	}, {
		method: "POST", path: "resources/pkeys", do: s.bind,
		id: "add-ports-to-partition", tag: ofPartitions, summary: "Make a partition, or add ports to it",
		about: "A partition that is there gets the ports as more members, and `ip_over_ib` as the body says. " +
			"A port that is in it already is changed. A new partition needs a port. The answer comes " +
			"once the file has the change, and the ports' tables follow.",
		body: binding{}, answers: []any{done},
		refusals: map[int]string{
			http.StatusNotFound:           "The fabric has no port with one of the GUIDs.",
			http.StatusConflict:           "A port has no room for another P_Key.",
			http.StatusServiceUnavailable: unchanged,
		},
	}, {
		method: "POST", path: "actions/remove_guids_from_pkey", do: s.unbind,
		id: "remove-ports-from-partition", tag: ofPartitions, summary: "Take ports out of a partition",
		about: "The partition goes with its last port. One that is not there is no error.",
		body:  unbinding{}, answers: []any{done},
		refusals: map[int]string{http.StatusServiceUnavailable: unchanged},
	}, {
		method: "PUT", path: "resources/pkeys/qos_conf", do: s.setQoS,
		id: "set-partition-qos", tag: ofPartitions, summary: "Keep a QoS for a partition",
		about: "The QoS is given back when it is asked for, and changes nothing in the fabric. " +
			"The rate is one of " + strings.Trim(strings.ReplaceAll(fmt.Sprint(rates), " ", ", "), "[]") + ".",
		body: setting{}, answers: []any{done},
		refusals: map[int]string{
			http.StatusNotFound:           "There is no such partition.",
			http.StatusServiceUnavailable: unchanged,
		},
	}}
}
