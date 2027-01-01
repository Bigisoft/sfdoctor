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

const (
	idleLimit  = time.Minute
	leaveLimit = 2 * time.Minute
)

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
		case "after-boot":
			ctx, stop := ending()
			defer stop()
			d, done, err := bootPhone(ctx)
			if err != nil {
				fmt.Fprintln(os.Stderr, "sfdoctor:", err)
				return 0 // the next start of the session tries again
			}
			defer done()
			return afterBoot(ctx, d)
		case "withdraw":
			if err := withdraw(); err != nil {
				fmt.Fprintln(os.Stderr, "sfdoctor:", err)
				return 1
			}
			return 0
		case "leave":
			leave()
			return 0 // the package goes either way
		}
	}
	fmt.Fprintln(out, "usage: sfdoctor serve|after-boot|withdraw|leave|version")
	return 2
}

func ending() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
}

func serve() error {
	ctx, stop := ending()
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

// leave runs when the package is removed.
func leave() {
	ctx, stop := context.WithTimeout(context.Background(), leaveLimit)
	defer stop()
	d, err := phone(nil)
	if err != nil {
		fmt.Fprintln(os.Stderr, "sfdoctor:", err) // it can still do without that file
	}
	if !api.New(d).Leave(ctx) {
		fmt.Fprintln(os.Stderr, "sfdoctor: not everything could be switched on again; what belongs to the add-ons is in", d.StoreRoot)
	}
}
