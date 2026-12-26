// SPDX-License-Identifier: Apache-2.0

package standin

import (
	"context"
	"testing"
	"time"
)

// Limit is longer than anything that a test waits for takes, on a busy machine too.
const Limit = time.Minute

// Wait receives from c, and fails the test where nothing comes. It gives the zero value once c is closed.
func Wait[T any](t testing.TB, what string, c <-chan T) T {
	t.Helper()
	select {
	case v := <-c:
		return v
	case <-time.After(Limit):
		t.Fatalf("waited %v in vain: %s", Limit, what)
		panic("unreachable")
	}
}

// Context is a test's own, and ends after Limit too, so that no call hangs.
func Context(t testing.TB) context.Context {
	ctx, cancel := context.WithTimeout(t.Context(), Limit)
	t.Cleanup(cancel)
	return ctx
}
