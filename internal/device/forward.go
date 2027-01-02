// SPDX-License-Identifier: Apache-2.0

package device

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/sineferro/libhootl/qemu/qmp"

	"github.com/sineferro/flightpath/fabric"
)

// forward has QEMU listen on this computer's loopback for each port of the device's management card, and says where by
// their names. QEMU chooses the ports, so that there is no race for one.
func forward(ctx context.Context, c *qmp.Client, ports map[string]Target) (map[string]fabric.Forward, error) {
	if len(ports) == 0 {
		return nil, nil
	}
	human := func(line string) (string, error) {
		raw, err := c.Query(ctx, "human-monitor-command", map[string]any{"command-line": line})
		if err != nil {
			return "", err
		}
		var text string
		if err := json.Unmarshal(raw, &text); err != nil {
			return "", fmt.Errorf("%w: its answer is no text", qmp.ErrRefused)
		}
		return text, nil
	}
	names := slices.Sorted(maps.Keys(ports))
	for _, name := range names {
		// It says nothing where it does it, and else why not, in words of its own.
		said, err := human("hostfwd_add mgmt " + ports[name].Protocol + ":127.0.0.1:0-:" + strconv.Itoa(ports[name].Port))
		if err != nil {
			return nil, err
		}
		if said != "" {
			return nil, fmt.Errorf("%w: %.200q", qmp.ErrRefused, said)
		}
	}
	table, err := human("info usernet")
	if err != nil {
		return nil, err
	}
	at := listening(table)
	out := map[string]fabric.Forward{}
	for _, name := range names {
		to := ports[name]
		free := at[to]
		if len(free) == 0 {
			return nil, fmt.Errorf("%w: it does not say where it listens for port %d/%s", qmp.ErrRefused, to.Port, to.Protocol)
		}
		out[name], at[to] = fabric.Forward{Address: free[0], Protocol: to.Protocol}, free[1:]
	}
	return out, nil
}

// listening reads the table of info usernet: the addresses of this computer by the port of the guest that each leads to.
func listening(table string) map[Target][]string {
	out := map[Target][]string{}
	for line := range strings.Lines(table) {
		// Protocol[State] FD SourceAddress Port DestAddress Port RecvQ SendQ
		f := strings.Fields(line)
		if len(f) != 8 {
			continue
		}
		protocol, forwarded := strings.CutSuffix(f[0], "[HOST_FORWARD]")
		if !forwarded {
			continue
		}
		port, err := strconv.Atoi(f[3])
		guest, err2 := strconv.Atoi(f[5])
		if err == nil && err2 == nil && port > 0 && port <= 65535 {
			to := Target{guest, strings.ToLower(protocol)}
			out[to] = append(out[to], f[2]+":"+strconv.Itoa(port))
		}
	}
	return out
}
