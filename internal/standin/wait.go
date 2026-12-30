// SPDX-License-Identifier: Apache-2.0

package standin

import (
	"context"
	"testing"
	"time"
)

// Limit is longer than anything that a test waits for takes, on a busy machine too.
const Limit = time.Minute

// Context is a test's own, and ends after Limit too, so that no call hangs.
func Context(t testing.TB) context.Context {
	ctx, cancel := context.WithTimeout(t.Context(), Limit)
	t.Cleanup(cancel)
	return ctx
}
