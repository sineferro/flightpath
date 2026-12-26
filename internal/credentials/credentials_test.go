// SPDX-License-Identifier: Apache-2.0

package credentials

import (
	"io/fs"
	"testing"
)

func TestClosed(t *testing.T) {
	for _, c := range []struct {
		mode  fs.FileMode
		owner uint32
		want  bool
	}{
		{0o600, 1000, true}, {0o400, 0, true}, {0o640, 1000, false}, {0o604, 1000, false}, {0o620, 0, false},
		{0o440, 0, true}, {0o444, 0, false}, // Kubernetes gives a Secret so to who is not root
	} {
		if got := closed(c.mode, c.owner); got != c.want {
			t.Errorf("%o of %d: %v", c.mode, c.owner, got)
		}
	}
}
