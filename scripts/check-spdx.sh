#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
#
# Fails if a Go file that git tracks or would track lacks the SPDX license header on its first line, or a script on its second.
# Generated code has the header of its source further down. So does it if a patch to ibsim does not name its license, or that
# license's text is not beside the patches.
set -euo pipefail
missing=0
while IFS= read -r -d '' f; do
  [[ -f "$f" ]] || continue
  if [[ "$(head -n1 "$f")" != "// SPDX-License-Identifier: Apache-2.0" ]]; then
    echo "missing SPDX header: $f"; missing=1
  fi
done < <(git ls-files -z --cached --others --exclude-standard -- '*.go' ':!:*.pb.go')
while IFS= read -r -d '' f; do
  [[ -f "$f" ]] || continue
  if [[ "$(sed -n 2p "$f")" != "# SPDX-License-Identifier: Apache-2.0" ]]; then
    echo "missing SPDX header: $f"; missing=1
  fi
done < <(git ls-files -z --cached --others --exclude-standard -- '*.sh')
while IFS= read -r -d '' f; do
  grep -q '^License: the OpenIB.org BSD license' "$f" || { echo "missing license line: $f"; missing=1; }
done < <(git ls-files -z --cached --others --exclude-standard -- 'third_party/ibsim/*.patch')
grep -q 'Redistribution and use in source and binary forms' third_party/ibsim/LICENSE ||
  { echo "missing license text: third_party/ibsim/LICENSE"; missing=1; }
exit $missing
