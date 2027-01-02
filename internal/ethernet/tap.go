// SPDX-License-Identifier: Apache-2.0

package ethernet

import (
	"errors"
	"fmt"

	"github.com/sineferro/libhootl/net/tap"
)

// openTap takes a tap that is there.
func openTap(name string) (conn, error) {
	f, err := tap.Open(name)
	switch {
	case errors.Is(err, tap.ErrNoTaps):
		return nil, fmt.Errorf("%w: use --sockets", err)
	case err != nil:
		return nil, err // not f, which as a conn would not be nil
	}
	return f, nil
}
