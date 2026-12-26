// SPDX-License-Identifier: Apache-2.0

// Package api has the document of the operator API of flightpath serve, for a program that holds an API of its own to the same.
package api

import "github.com/sineferro/flightpath/internal/api"

// Document is the OpenAPI document, to be written as JSON.
func Document() any { return api.Document() }
