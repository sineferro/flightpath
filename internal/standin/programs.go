// SPDX-License-Identifier: Apache-2.0

package standin

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Programs are scripts that behave as ibsim and OpenSM do for flightpath: one with every link active and with OpenSM as
// its one client, and one that brings the fabric up at once, and may be told to look from then on. This ibsim ends at the first
// link that is to go while the file ends is beside it.
func Programs(t *testing.T) (ibsim, opensm string) {
	t.Helper()
	dir := t.TempDir()
	ibsim, opensm = filepath.Join(dir, "ibsim"), filepath.Join(dir, "opensm")
	for path, text := range map[string]string{ibsim: `#!/bin/sh
printf 'sim> '
while read -r line; do
	case $line in
	Attached) [ ! -e PID ] || printf 'Client 1: pid %s connected\n' "$(cat PID)" ;;
	Dump*)
		id=${line#*H-0}
		printf '%s01\t[1]\t"S"[1]\t lid 1 lmc 0 smlid 1  4x 100G Active/LinkUp\n' "${id%00\"}" ;;
	X*) rm -f PID ;;
	Unlink*) [ ! -e ENDS ] || exit 3 ;;
	esac
	printf 'sim> '
done
`, opensm: "#!/bin/sh\ntrap '' HUP\necho $$ > PID\necho SUBNET UP\nkill -STOP $$\n"} {
		text = strings.NewReplacer("PID", filepath.Join(dir, "pid"), "ENDS", filepath.Join(dir, "ends")).Replace(text)
		if err := os.WriteFile(path, []byte(text), 0o700); err != nil { //nolint:gosec // it is to be run
			t.Fatal(err)
		}
	}
	return ibsim, opensm
}
