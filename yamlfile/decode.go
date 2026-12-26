// SPDX-License-Identifier: Apache-2.0

package yamlfile

import (
	"reflect"

	"go.yaml.in/yaml/v3"
)

const tag = "yaml" // of the fields of what is read

// asItIs says whether a type takes whatever is there, for others to read.
func asItIs(reflect.Type) bool { return false }

// otherwise says whether the decoder makes something else of what the walk takes for a text or a number, where a text is read.
// This one keeps both as they are written.
func otherwise(*yaml.Node) bool { return false }

func decode(_ []byte, root *yaml.Node, v any) error { return root.Decode(v) }
