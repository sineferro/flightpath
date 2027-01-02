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
)

// forward has QEMU listen on this computer's loopback for each port of the device's management card, and says where by
// their names. QEMU chooses the ports, so that there is no race for one.
func forward(ctx context.Context, c *qmp.Client, ports map[string]int) (map[string]string, error) {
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
		said, err := human("hostfwd_add mgmt tcp:127.0.0.1:0-:" + strconv.Itoa(ports[name]))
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
	out := map[string]string{}
	for _, name := range names {
		free := at[ports[name]]
		if len(free) == 0 {
			return nil, fmt.Errorf("%w: it does not say where it listens for port %d", qmp.ErrRefused, ports[name])
		}
		out[name], at[ports[name]] = free[0], free[1:]
	}
	return out, nil
}

// listening reads the table of info usernet: the addresses of this computer by the port of the guest that each leads to.
func listening(table string) map[int][]string {
	out := map[int][]string{}
	for line := range strings.Lines(table) {
		// Protocol[State] FD SourceAddress Port DestAddress Port RecvQ SendQ
		f := strings.Fields(line)
		if len(f) != 8 || f[0] != "TCP[HOST_FORWARD]" {
			continue
		}
		port, err := strconv.Atoi(f[3])
		guest, err2 := strconv.Atoi(f[5])
		if err == nil && err2 == nil && port > 0 && port <= 65535 {
			out[guest] = append(out[guest], f[2]+":"+strconv.Itoa(port))
		}
	}
	return out
}
