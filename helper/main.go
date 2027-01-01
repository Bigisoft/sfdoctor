// sfdoctor is the root helper of Add-on doctor. The system bus starts it when
// the app asks for something, and it ends by itself when it has nothing to do.
package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/godbus/dbus/v5"

	"sfdoctor/internal/api"
)

// set by the build: -ldflags "-X main.version=1.2.3"
var version = "dev"

const idleLimit = time.Minute

func main() { os.Exit(run(os.Args[1:], os.Stdout)) }

func run(args []string, out io.Writer) int {
	if len(args) == 1 {
		switch args[0] {
		case "version":
			fmt.Fprintf(out, "sfdoctor %s\n", version)
			return 0
		case "serve":
			if err := serve(); err != nil {
				fmt.Fprintln(os.Stderr, "sfdoctor:", err)
				return 1
			}
			return 0
		}
	}
	fmt.Fprintln(out, "usage: sfdoctor serve|version")
	return 2
}

func serve() error {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	conn, err := dbus.ConnectSystemBus()
	if err != nil {
		return err
	}
	defer conn.Close()
	d, err := phone(nil)
	if err != nil {
		return err
	}
	return api.Serve(ctx, conn, d, idleLimit)
}
