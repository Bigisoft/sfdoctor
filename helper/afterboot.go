package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"

	"sfdoctor/internal/addon"
	"sfdoctor/internal/api"
	"sfdoctor/internal/notice"
	"sfdoctor/internal/platform"
	"sfdoctor/internal/rpmq"
	prog "sfdoctor/internal/run"
	"sfdoctor/internal/state"
)

// bootDeps is what the check after a start of the session needs.
type bootDeps struct {
	ReadFingerprint func() (string, error) // of the last check, "" when there was none
	Now             func() (string, error)
	MarkerExists    func() bool // a system update is running
	HomeActive      func() (bool, error)
	Wait            func(time.Duration)
	Check           func() (statusJSON string, err error)
	Notify          func(title, body, addon string) error
	Withdraw        func() error
	Enabled         func() bool
}

const (
	homePause = 5 * time.Second
	homeTries = 120
	tellTries = 24
)

// afterBoot looks whether the system has changed since the last check. Only
// then it asks the helper for one, and it speaks up only when something is
// wrong. Whatever does not work now is tried at the next start.
func afterBoot(ctx context.Context, d bootDeps) int {
	if !d.Enabled() || d.MarkerExists() {
		return 0
	}
	was, err := d.ReadFingerprint()
	if err != nil {
		return 0
	}
	if now, err := d.Now(); err != nil || now == was {
		return 0
	}
	for n := 0; ; n++ {
		if up, err := d.HomeActive(); err == nil && up {
			break
		}
		if n == homeTries || ctx.Err() != nil {
			return 0
		}
		d.Wait(homePause)
	}
	if d.MarkerExists() {
		return 0
	}
	text, err := d.Check()
	if err != nil {
		return 0
	}
	var s struct {
		OK       bool `json:"ok"`
		Problems int  `json:"problems"`
		Addons   []struct{ ID, Name, State string }
	}
	if json.Unmarshal([]byte(text), &s) != nil || !s.OK || was == "" {
		return 0 // the very first look: no update has done this
	}
	if s.Problems == 0 {
		_ = d.Withdraw()
		return 0
	}
	title, id := fmt.Sprintf("%d add-ons need repair", s.Problems), ""
	if s.Problems == 1 {
		for _, a := range s.Addons {
			if a.State == "problem" || a.State == "gone" {
				title, id = a.Name+" needs repair", a.ID
			}
		}
	}
	// the check has noted the new system: the next start would say nothing
	for n := 0; ; n++ {
		err := d.Notify(title, "Sailfish OS was updated. Tap to look.", id)
		if err == nil {
			return 0
		}
		if n == tellTries || ctx.Err() != nil {
			fmt.Fprintln(os.Stderr, "sfdoctor:", err)
			return 0
		}
		d.Wait(homePause)
	}
}

// bootPhone is the real phone, seen by the user of the session.
func bootPhone(ctx context.Context) (bootDeps, func(), error) {
	p, err := platform.Load(dataDir+"/platform.json", nil)
	if err != nil {
		return bootDeps{}, nil, err
	}
	session, err := dbus.ConnectSessionBus()
	if err != nil {
		return bootDeps{}, nil, err
	}
	r := prog.New()
	kept := noticeFile()
	return bootDeps{
		Enabled:         func() bool { return !state.Quiet(stateDir) },
		MarkerExists:    func() bool { _, err := os.Lstat(p.UpdateMarker); return err == nil },
		ReadFingerprint: func() (string, error) { return state.ReadFingerprint(stateDir) },
		Now: func() (string, error) {
			q := rpmq.Q{R: r}
			all, err := q.All(ctx)
			if err != nil {
				return "", err
			}
			l, err := addon.Discover(ctx, q, patients(), all)
			if err != nil {
				return "", err
			}
			b, _ := os.ReadFile(p.OSRelease)
			return platform.Fingerprint(platform.OSVersion(string(b)), addon.Watched(l, all)), nil
		},
		HomeActive: func() (bool, error) {
			u, err := p.HomeUnit(platform.Conn{C: session}, platform.ReadCgroup)
			if err != nil {
				return false, err
			}
			out, err := r.Run(ctx, prog.Cmd{Argv: []string{"systemctl", "--user", "is-active", u}, As: me(), Timeout: 10 * time.Second})
			return err == nil && out.Exit == 0, err
		},
		Wait: func(d time.Duration) {
			select {
			case <-time.After(d):
			case <-ctx.Done():
			}
		},
		Check: func() (s string, err error) {
			system, err := dbus.ConnectSystemBus()
			if err != nil {
				return "", err
			}
			defer system.Close()
			c, cancel := context.WithTimeout(ctx, 5*time.Minute)
			defer cancel()
			err = system.Object(api.Name, api.Path).CallWithContext(c, api.Name+".Check", 0).Store(&s)
			return s, err
		},
		Notify: func(title, body, id string) error {
			n, err := notice.Send(session, readNotice(kept), title, body, id)
			if err != nil {
				return err
			}
			if err := os.MkdirAll(filepath.Dir(kept), 0700); err != nil {
				return err
			}
			return os.WriteFile(kept, []byte(strconv.Itoa(int(n))), 0600)
		},
		Withdraw: func() error {
			return withdrawNotice(kept, func(n uint32) error { return notice.Close(session, n) })
		},
	}, func() { session.Close() }, nil
}

// me is the user this runs as, for programs that ask the session.
func me() *prog.User {
	return &prog.User{UID: uint32(os.Getuid()), GID: uint32(os.Getgid()), Runtime: fmt.Sprintf("/run/user/%d", os.Getuid())}
}

// noticeFile does not depend on the environment: withdraw has hardly any.
func noticeFile() string {
	u, err := user.LookupId(strconv.Itoa(os.Getuid()))
	if err != nil {
		return filepath.Join(fmt.Sprintf("/run/user/%d", os.Getuid()), self, "notice")
	}
	return filepath.Join(u.HomeDir, ".cache", self, "notice")
}

// withdrawNotice takes the notification away whose number is noted in kept.
func withdrawNotice(kept string, shut func(uint32) error) error {
	n := readNotice(kept)
	if n == 0 {
		return nil
	}
	return errors.Join(shut(n), os.Remove(kept))
}

// withdraw does that for the user it runs as. The helper starts it after a
// check in the app that has found nothing wrong.
func withdraw() error {
	if readNotice(noticeFile()) == 0 {
		return nil
	}
	c, err := dbus.ConnectSessionBus()
	if err != nil {
		return err
	}
	defer c.Close()
	return withdrawNotice(noticeFile(), func(n uint32) error { return notice.Close(c, n) })
}

func readNotice(path string) uint32 {
	b, _ := os.ReadFile(path)
	n, _ := strconv.ParseUint(strings.TrimSpace(string(b)), 10, 32)
	return uint32(n)
}
