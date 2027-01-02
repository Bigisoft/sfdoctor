package check

import (
	"context"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"sfdoctor/internal/run"
)

// Unit is a systemd unit a package brought, and how it is.
type Unit struct {
	Name     string
	User     bool // runs in the user's session
	Enabled  bool
	Disabled bool // it could start by itself, and somebody has switched that off
	Active   string
	OneShot  bool
	Stays    bool // systemd itself would keep it running once started
	Ended    bool // it was started, has ended well, and systemd leaves it at that
	Judged   bool // false: nobody could be asked
}

// Down says whether a unit that should run does not. One that is not enabled
// is somebody's choice. One that ends by itself is not down when it has ended.
func (u Unit) Down() bool {
	if !u.Judged || !u.Enabled {
		return false
	}
	return u.Active == "failed" || (u.Stays && !u.Running() && !u.Ended)
}

// Running says whether it runs or is about to.
func (u Unit) Running() bool {
	return u.Active == "active" || u.Active == "activating" || u.Active == "reloading"
}

var unitRe = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]*\.(service|path|timer|socket)$`)

// Units finds the units in a package's file list and asks systemd about them.
// Those of the user's session can be asked only when there is a session.
func Units(ctx context.Context, r run.Runner, files []string, session *run.User) []Unit {
	var l []Unit
	for _, f := range files {
		dir, name := path.Split(f)
		if (dir != "/usr/lib/systemd/system/" && dir != "/usr/lib/systemd/user/") || !unitRe.MatchString(name) {
			continue
		}
		u := Unit{Name: name, User: dir == "/usr/lib/systemd/user/"}
		c := run.Cmd{Argv: []string{"systemctl", "show", name, "-p", "UnitFileState", "-p", "ActiveState", "-p", "Type",
			"-p", "Restart", "-p", "ConditionResult", "-p", "ConditionTimestampMonotonic",
			"-p", "Result", "-p", "ExecMainExitTimestampMonotonic"}, Timeout: 10 * time.Second}
		if u.User {
			if session == nil {
				l = append(l, u)
				continue
			}
			c.Argv, c.As = slices.Insert(c.Argv, 1, "--user"), session
		}
		res, err := r.Run(ctx, c)
		if err == nil && res.Exit == 0 && !res.TimedOut {
			u.read(res.Out)
		}
		l = append(l, u)
	}
	return l
}

func (u *Unit) read(out string) {
	p := map[string]string{}
	for _, line := range strings.Split(out, "\n") {
		if k, v, ok := strings.Cut(line, "="); ok {
			p[k] = v
		}
	}
	if p["ActiveState"] == "" {
		return
	}
	u.Judged = true
	u.Enabled = p["UnitFileState"] == "enabled" || p["UnitFileState"] == "enabled-runtime"
	u.Disabled = p["UnitFileState"] == "disabled"
	u.Active = p["ActiveState"]
	u.OneShot = p["Type"] == "oneshot"
	u.Stays = true
	if strings.HasSuffix(u.Name, ".service") {
		// one without Restart= may end whenever it likes, and one whose
		// condition is not met was not started for a reason
		skipped := p["ConditionResult"] == "no" && p["ConditionTimestampMonotonic"] != "0" && p["ConditionTimestampMonotonic"] != ""
		again := p["Restart"] == "always" || p["Restart"] == "on-success"
		exit := p["ExecMainExitTimestampMonotonic"]
		u.Ended = !again && p["Result"] == "success" && exit != "0" && exit != ""
		u.Stays = !u.OneShot && p["Restart"] != "no" && p["Restart"] != "" && !skipped
	}
}
