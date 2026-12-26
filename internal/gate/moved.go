// SPDX-License-Identifier: Apache-2.0

package gate

import (
	"context"
	"log/slog"

	"github.com/sineferro/flightpath/fabric"
)

// TellMoved logs once that a cable is in another port than its own, for a network that has it down then. Ours says which ports
// are the network's.
func TellMoved(ctx context.Context, src fabric.Source, log *slog.Logger, ours func(fabric.End) bool) {
	for {
		state, changed := src.State()
		for _, l := range state.Links {
			if l.Moved() && (ours(l.A) || ours(l.B)) {
				log.Warn("a cable is in another port than its own. It is down here for as long as it is, and so is any other",
					"cable", l.A.Enclosure+"/"+l.A.Port, "in", l.To.Enclosure+"/"+l.To.Port)
				return
			}
		}
		select {
		case <-changed:
		case <-ctx.Done():
			return
		}
	}
}
