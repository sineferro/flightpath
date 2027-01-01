// SPDX-License-Identifier: Apache-2.0

package gate

import (
	"context"
	"log/slog"

	"github.com/sineferro/flightpath/fabric"
)

// TellMoved logs once that a cable is in another port than its own, for a network that has it down then. Ours says which ports
// are the network's. It logs once too that a cable of another network is in one of its ports.
func TellMoved(ctx context.Context, src fabric.Source, log *slog.Logger, ours func(fabric.End) bool) {
	var moved, strayed bool
	at := func(e fabric.End) string { return e.Enclosure + "/" + e.Port }
	for {
		state, changed := src.State()
		for _, l := range state.Links {
			if !moved && l.Moved() && (ours(l.A) || ours(l.B)) {
				moved = true
				log.Warn("a cable is in another port than its own. It is down here for as long as it is, and so is any other",
					"cable", at(l.A), "in", at(l.To))
			}
		}
		if !strayed && len(state.Strays) > 0 {
			strayed = true
			l := state.Strays[0]
			log.Warn("a cable of another network is in a port of this one, and its file does not name it. Nothing goes over it "+
				"here", "cable", at(l.A), "in", at(l.To))
		}
		select {
		case <-changed:
		case <-ctx.Done():
			return
		}
	}
}
