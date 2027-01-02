// SPDX-License-Identifier: Apache-2.0

package ethernet

import (
	"runtime"
	"testing"
)

func TestUplinkIsATap(t *testing.T) {
	want := "there is no tap no-tap"
	if runtime.GOOS != "linux" {
		want = "a tap is for Linux only: use --sockets"
	}
	f := New(Config{Uplink: Uplink{Tap: "no-tap"}}, nil)
	if c, err := f.connect(f.Uplink.outside()); c != nil || err == nil || err.Error() != want {
		t.Errorf("got %v, %v", c, err)
	}
}
