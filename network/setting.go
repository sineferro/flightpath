// SPDX-License-Identifier: Apache-2.0

package network

import (
	"path/filepath"

	"github.com/sineferro/flightpath/internal/credentials"
)

// ErrExposed is the file of a secret that others than its owner can read or write.
var ErrExposed = credentials.ErrOpen

// SettingError is what is wrong with one setting of a network. The name is that in the Settings of its kind, as ufm.tokenFile.
// Whoever has the settings from a person says it as that person wrote it.
type SettingError struct {
	Setting string
	Err     error
}

func (e *SettingError) Error() string { return e.Setting + ": " + e.Err.Error() }
func (e *SettingError) Unwrap() error { return e.Err }

// Path is the path of a file that settings name, which is of dir where it is relative, "" for that of the process.
func Path(dir, name string) string {
	if dir == "" || name == "" || filepath.IsAbs(name) {
		return name
	}
	return filepath.Join(dir, name)
}
