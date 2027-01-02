package main

import (
	"context"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"

	"sfdoctor/internal/addon"
	"sfdoctor/internal/api"
	"sfdoctor/internal/desc"
	"sfdoctor/internal/fetch"
	"sfdoctor/internal/platform"
	prog "sfdoctor/internal/run"
)

const (
	self     = "sfdoctor"
	dataDir  = "/usr/share/sfdoctor"
	stateDir = "/var/lib/sfdoctor"
)

// patients says where add-ons and their descriptions are found.
func patients() addon.Dirs {
	return addon.Dirs{Registry: "/usr/share/sfupdate/repos.d", SelfPackage: self, Desc: desc.Dirs{
		Own: dataDir + "/addons.d", Local: "/etc/sfdoctor/addons.d", Builtin: dataDir + "/builtin.d", Self: self}}
}

// phone is the real one.
func phone(system platform.Bus) (api.Deps, error) {
	r := prog.New()
	boot, _ := os.ReadFile("/proc/sys/kernel/random/boot_id")
	d := api.Deps{R: r, System: system, Dirs: patients(), StateDir: stateDir, StoreRoot: "/home/.sfdoctor",
		LookOnly: "/etc/sfdoctor/look-only", Now: time.Now, BootID: strings.TrimSpace(string(boot)),
		Cgroup: platform.ReadCgroup, Holders: platform.SocketHolders, SessionBus: sessionBus,
		Session: func() *prog.User { return atThePhone(r) }}
	if exe, err := os.Executable(); err == nil {
		d.Withdraw = func(u *prog.User) { // only the user's own programs can reach it for sure
			_, _ = r.Run(context.Background(), prog.Cmd{Argv: []string{exe, "withdraw"}, As: u, Timeout: 20 * time.Second})
		}
	}
	p, err := platform.Load(dataDir+"/platform.json", nil)
	d.Platform, d.Fetch = p, fetch.New(p.DownloadHosts)
	return d, err
}

// atThePhone is the user of the session on the phone's own screen, or nil.
func atThePhone(r prog.Runner) *prog.User {
	out, err := r.Run(context.Background(), prog.Cmd{Argv: []string{"loginctl", "list-sessions", "--no-legend"}, Timeout: 10 * time.Second})
	if err != nil || out.Exit != 0 {
		return nil
	}
	passwd, err := os.ReadFile("/etc/passwd")
	if err != nil {
		return nil
	}
	defs, _ := os.ReadFile("/etc/login.defs")
	u, err := platform.SessionUser(out.Out, string(passwd), platform.FirstUser(string(defs)))
	if err != nil {
		return nil
	}
	return u
}

// sessionBus joins the bus of the user's session, as root.
func sessionBus(u *prog.User) (platform.Bus, func(), error) {
	c, err := dbus.Connect(u.Bus(), dbus.WithAuth(dbus.AuthExternal(strconv.Itoa(os.Geteuid()))))
	if err != nil {
		return nil, nil, err
	}
	return platform.Conn{C: c}, func() { c.Close() }, nil
}
