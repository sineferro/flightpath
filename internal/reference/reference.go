// SPDX-License-Identifier: Apache-2.0

// Package reference has tests hold docs/reference to the code that it is made from.
package reference

import (
	"flag"
	"go/ast"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var update = flag.Bool("update", false, "write docs/reference anew")

// Header is the first line of a page.
const Header = "<!-- Generated from the code by make reference. Do not edit. -->\n\n"

// Is fails where a file of docs/reference is not the text, or writes it with -update.
func Is(t *testing.T, name, text string) {
	t.Helper()
	root := "."
	for {
		if _, err := os.Stat(filepath.Join(root, "go.mod")); err == nil {
			break
		}
		if len(root) > 100 {
			t.Fatal("there is no go.mod above")
		}
		root = filepath.Join(root, "..")
	}
	path := filepath.Join(root, "docs", "reference", name)
	if *update {
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil { //nolint:gosec // it is for all to read
			t.Fatal(err)
		}
		return
	}
	if has, err := os.ReadFile(path); err != nil || string(has) != text {
		t.Errorf("docs/reference/%s is not what the code makes (%v): run make reference, and look at what it changes", name, err)
	}
}

// Text is a comment as one line, and "" for none.
func Text(c *ast.CommentGroup) string { return strings.Join(strings.Fields(c.Text()), " ") }
