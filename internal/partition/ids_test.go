// SPDX-License-Identifier: Apache-2.0

package partition

import "testing"

func TestGUIDText(t *testing.T) {
	const guid, colons = GUID(0x02ab00000000000f), "02:ab:00:00:00:00:00:0f"
	if text, err := guid.MarshalText(); string(text) != colons || err != nil {
		t.Errorf("it is %s, %v", text, err)
	}
	for text, right := range map[string]bool{colons: true, "0x02ab00000000000f": true, "02ab00000000000f": false,
		"02:AB:00:00:00:00:00:0f": false, "0x02aB00000000000f": false, "2:ab:0:0:0:0:0:f": false, "0x2ab00000000000f": false,
		"0x02:ab:00:00:00:00:00:0f": false, "02:ab:00:00:00:00:00:0f:": false, "": false, "0x": false} {
		var g GUID
		if err := g.UnmarshalText([]byte(text)); (err == nil) != right || right && g != guid {
			t.Errorf("%q is %x, %v", text, uint64(g), err)
		}
	}
}
