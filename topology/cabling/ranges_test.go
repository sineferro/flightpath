// SPDX-License-Identifier: Apache-2.0

package cabling

import (
	"errors"
	"reflect"
	"testing"
)

func TestExpand(t *testing.T) {
	got, err := expand("leaf-{1,3..4}/p1", "spine/p{7..9}")
	want := [][]string{{"leaf-1/p1", "spine/p7"}, {"leaf-3/p1", "spine/p8"}, {"leaf-4/p1", "spine/p9"}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("%v, %v, want %v", got, err, want)
	}
	for _, text := range []string{"leaf-1/p{1..4", "leaf-{4..1}", "leaf-{1..2}/p{1..2}", "leaf-{a}", "leaf-{}"} {
		if got, err := expand(text); !errors.Is(err, ErrBroken) {
			t.Errorf("%q: %v, %v", text, got, err)
		}
	}
}
