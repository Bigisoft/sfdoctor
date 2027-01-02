// quietphone stands in for the phone's call state on the test machine of
// rpm/test-package.sh: it says that there is no call. It is in no package.
package main

import (
	"fmt"
	"os"

	"github.com/godbus/dbus/v5"

	"sfdoctor/internal/platform"
)

type quiet struct{ idle string }

func (q quiet) CallState() (string, string, *dbus.Error) { return q.idle, "normal", nil }

func main() {
	if err := serve(os.Args[1]); err != nil {
		fmt.Fprintln(os.Stderr, "quietphone:", err)
		os.Exit(1)
	}
}

func serve(file string) error {
	p, err := platform.Load(file, func(string) error { return nil })
	if err != nil {
		return err
	}
	c, err := dbus.ConnectSystemBus()
	if err != nil {
		return err
	}
	defer c.Close()
	i := len(p.Call.Method) - 1
	for p.Call.Method[i] != '.' {
		i--
	}
	if err := c.ExportWithMap(quiet{p.Call.Idle}, map[string]string{"CallState": p.Call.Method[i+1:]}, dbus.ObjectPath(p.Call.Path), p.Call.Method[:i]); err != nil {
		return err
	}
	if r, err := c.RequestName(p.Call.Bus, dbus.NameFlagDoNotQueue); err != nil || r != dbus.RequestNameReplyPrimaryOwner {
		return fmt.Errorf("the name %s: %v %v", p.Call.Bus, r, err)
	}
	<-c.Context().Done()
	return nil
}
