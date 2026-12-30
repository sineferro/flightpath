// SPDX-License-Identifier: Apache-2.0

package site

import (
	"testing"

	"github.com/sineferro/libhootl/files/sealed/sealedtest"
)

func TestTheFormOfWhatIsSaved(t *testing.T) {
	sealedtest.JSON[snapshot](t, "testdata/snapshot.txt", snapshotForm.Version, nil)
	sealedtest.JSON[Kept](t, "testdata/kept.txt", keptForm.Version, nil)
}
