// sfdoctor is the root helper of Add-on doctor. The system bus starts it when
// the app asks for something, and it ends by itself when it has nothing to do.
package main

import (
	"fmt"
	"io"
	"os"
)

// set by the build: -ldflags "-X main.version=1.2.3"
var version = "dev"

func main() { os.Exit(run(os.Args[1:], os.Stdout)) }

func run(args []string, out io.Writer) int {
	if len(args) == 1 && args[0] == "version" {
		fmt.Fprintf(out, "sfdoctor %s\n", version)
		return 0
	}
	fmt.Fprintln(out, "usage: sfdoctor [version]")
	return 2
}
