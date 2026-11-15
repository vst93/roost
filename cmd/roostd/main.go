// Command roostd is the roost hub daemon and CLI: `sessions`, `transcript`,
// `search`, `send`, `serve`, `agents`, `approvals`, `approve`, `interrupt`,
// `token` and `connect`.
//
// The subcommands themselves live in internal/cli (this file was 1,473 lines
// before M36-C1): this one assembles the build stamp and turns an error into an
// exit code, and nothing else.
package main

import (
	"fmt"
	"os"

	"github.com/vst93/roost/internal/cli"
)

// version is reported by /healthz and printed in the serve banner.
//
// It is a var, not a const, so a release build can stamp it without editing
// the source: scripts/dist.sh passes -X main.version=<the app's version>. A
// downloaded binary that cannot say which build it is makes every bug report
// start with a round trip.
var version = "0.9.0-m7h1"

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "roostd: "+err.Error())
		os.Exit(1)
	}
}

// run is the assembly seam: it hands the link-time stamp to internal/cli and
// returns the same error main prints.
func run(args []string) error {
	cli.Version = version
	return cli.Run(args)
}
