// SPDX-License-Identifier: Apache-2.0

package command

import (
	"cmp"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"io"

	"github.com/spf13/cobra"

	"github.com/sineferro/flightpath/program"
	"github.com/sineferro/flightpath/topology/report"
	"github.com/sineferro/flightpath/yamlfile"
)

var errFindings = errors.New("the network is not as intended, or it cannot be told, and nobody has accepted that: " +
	"--accepted-by, or deviationAcceptedBy in its file, says who does")

func reportCommand() *cobra.Command {
	var asJSON bool
	var accepted string
	cmd := &cobra.Command{Use: "report FILE", Short: "Report what a network is worth, and what is cabled wrong",
		Long: `Print for the network of a file its radix, blocking factor, worst-case throughput and the rest, whether it is
rail-optimized, and which cables do not fit. It runs nothing.

A file is one that flightpath make writes, and the network has the name of the file. What the file says that the network is
meant to be is an ideal, and the report says how far off the network is, and by which cables or switches. The exit code is 1 if
that is further than the tolerance that the file states, or if it cannot be told. It is 0 whatever the network is like if
somebody has accepted that, by deviationAcceptedBy in the file or by --accepted-by. A file that is broken gives 2.`,
		Args: cobra.ExactArgs(1)}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print JSON, with every figure exact")
	cmd.Flags().StringVar(&accepted, "accepted-by", "",
		"who has decided what the network is like, or why, in any words: show how far off it is, and exit with 0")
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		endAtOnce()
		if accepted == "" && cmd.Flags().Changed("accepted-by") {
			return usage("--accepted-by says who or why")
		}
		w, err := readNetwork(args[0])
		if err != nil {
			return err
		}
		w.AcceptedBy = cmp.Or(accepted, w.AcceptedBy)
		n, err := report.Of(report.Cabled(w.name, w.Design))
		if err != nil {
			return program.Usage.Of(yamlfile.At(args[0], err))
		}
		r := report.Report{APIVersion: "flightpath/v0", Kind: report.Kind, Networks: []report.Network{*n}}
		if asJSON {
			err = json.MarshalWrite(cmd.OutOrStdout(), r, jsontext.AllowInvalidUTF8(true)) // as somebody may have typed it
			if err == nil {
				_, err = io.WriteString(cmd.OutOrStdout(), "\n")
			}
		} else {
			err = r.Write(cmd.OutOrStdout())
		}
		if err == nil && !r.Met() {
			return program.Findings.Of(errFindings)
		}
		return err
	}
	return cmd
}
