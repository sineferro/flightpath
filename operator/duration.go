// SPDX-License-Identifier: Apache-2.0

package operator

import (
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
)

// Duration is a length of time as an operator API, its files and its schedule have it: a text such as 30s, 20ms or 1m30s, as Go
// writes one, without the zeros that it ends in and with us for microseconds, so that it is ASCII. It is a struct because huma
// would take a kind of integer for a number in a query.
type Duration struct{ time.Duration }

func (d Duration) String() string {
	text := strings.Replace(d.Duration.String(), "\u00b5s", "us", 1)
	if strings.HasSuffix(text, "m0s") {
		text = strings.TrimSuffix(text, "0s")
	}
	if strings.HasSuffix(text, "h0m") {
		text = strings.TrimSuffix(text, "0m")
	}
	return text
}

// MarshalText is String.
func (d Duration) MarshalText() ([]byte, error) { return []byte(d.String()), nil }

// UnmarshalText takes whatever time.ParseDuration does. How long it may be is for who asks.
func (d *Duration) UnmarshalText(text []byte) error {
	is, err := time.ParseDuration(string(text))
	if err == nil {
		d.Duration = is
	}
	return err
}

// durationForm has every unit that time.ParseDuration takes but for a microsecond in letters that are not of ASCII.
const durationForm = `^[-+]?(0|([0-9.]+(h|m|s|ms|us|ns))+)$`

// Schema is how a document has every length of time.
func (Duration) Schema(huma.Registry) *huma.Schema {
	return &huma.Schema{Type: huma.TypeString, Pattern: durationForm, Examples: []any{"30s"}}
}
