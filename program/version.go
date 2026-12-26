// SPDX-License-Identifier: Apache-2.0

package program

import (
	"io"
	"path"
	"regexp"
	"runtime/debug"
	"strings"

	"github.com/spf13/cobra"
)

// stamped is the version that scripts/version.sh prints, if the linker was told it.
var stamped string

// Version is that of this build: seven characters of the commit, after the tag where the commit has one, and with -dirty where
// the source was changed since. Without a commit it is the version of the module.
func Version() string {
	if stamped != "" {
		return stamped
	}
	info, _ := debug.ReadBuildInfo()
	return versionOf(info)
}

const inside = "inside" // the annotation of a program with the module whose version it tells too

// Inside has a program say the version of a module that it is built with too: on a line of its own, after the module's name.
func Inside(root *cobra.Command, module string) *cobra.Command {
	root.Annotations = map[string]string{inside: module}
	return root
}

// versionIn is that of a module inside a program, as go.mod asks for it. One that a directory stands in for has none.
func versionIn(info *debug.BuildInfo, module string) string {
	if info == nil {
		return "unknown"
	}
	for _, m := range info.Deps {
		if m.Path != module {
			continue
		}
		if m.Replace != nil {
			m = m.Replace
		}
		if m.Version != "" && m.Version != "(devel)" {
			return m.Version
		}
	}
	return "unknown"
}

func printVersion(c *cobra.Command, _ []string) error {
	text := Version() + "\n"
	if module := c.Root().Annotations[inside]; module != "" {
		info, _ := debug.ReadBuildInfo()
		text += path.Base(module) + " " + versionIn(info, module) + "\n"
	}
	_, err := io.WriteString(c.OutOrStdout(), text)
	return err
}

// between is what Go makes up for a commit that has no tag.
var between = regexp.MustCompile(`[-.]\d{14}-[0-9a-f]{12}$`)

func versionOf(info *debug.BuildInfo) string {
	if info == nil {
		return "unknown"
	}
	tag := strings.TrimSuffix(info.Main.Version, "+dirty")
	if tag == "(devel)" {
		tag = ""
	}
	of := map[string]string{}
	for _, s := range info.Settings {
		of[s.Key] = s.Value
	}
	commit := of["vcs.revision"]
	switch {
	case len(commit) < 7 && tag == "":
		return "unknown"
	case len(commit) < 7:
		return tag
	case tag == "" || between.MatchString(tag):
		tag = commit[:7]
	default:
		tag += "-" + commit[:7]
	}
	if of["vcs.modified"] == "true" {
		tag += "-dirty"
	}
	return tag
}
