package check

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"sfdoctor/internal/addon"
	"sfdoctor/internal/desc"
	"sfdoctor/internal/rpmq"
	"sfdoctor/internal/run"
)

var (
	ctx = context.Background()
	me  = &run.User{UID: 100000, GID: 100000, Name: "u", Runtime: "/run/user/100000"}
)

func show(file, active, typ, restart string) run.Result {
	return run.Result{Out: fmt.Sprintf("UnitFileState=%s\nActiveState=%s\nType=%s\nRestart=%s\nConditionResult=yes\nConditionTimestampMonotonic=5\n",
		file, active, typ, restart)}
}

func ended(restart, result, when string) run.Result {
	r := show("enabled", "inactive", "simple", restart)
	r.Out += "Result=" + result + "\nExecMainExitTimestampMonotonic=" + when + "\n"
	return r
}

func TestUnitRules(t *testing.T) {
	for _, c := range []struct {
		name, unit string
		r          run.Result
		down       bool
	}{
		{"running", "a.service", show("enabled", "active", "simple", "always"), false},
		{"starting", "a.service", show("enabled", "activating", "notify", "always"), false},
		{"stopped", "a.service", show("enabled", "inactive", "simple", "always"), true},
		{"stopped, restarts on failure", "a.service", show("enabled", "inactive", "simple", "on-failure"), true},
		{"ended by itself, restarts on failure", "a.service", ended("on-failure", "success", "77"), false},
		{"ended badly", "a.service", ended("on-failure", "exit-code", "77"), true},
		{"was never started, restarts on failure", "a.service", ended("on-failure", "success", "0"), true},
		{"ended by itself, should always run", "a.service", ended("always", "success", "77"), true},
		{"ended by itself, restarts on success", "a.service", ended("on-success", "success", "77"), true},
		{"failed", "a.service", show("enabled", "failed", "simple", "always"), true},
		{"failed for this start only", "a.service", show("enabled-runtime", "failed", "simple", "always"), true},
		{"switched off", "a.service", show("disabled", "inactive", "simple", "always"), false},
		{"switched off and failed", "a.service", show("disabled", "failed", "simple", "always"), false},
		{"started by others", "a.service", show("static", "inactive", "simple", "always"), false},
		{"one shot, done", "a.service", show("enabled", "inactive", "oneshot", "no"), false},
		{"one shot, failed", "a.service", show("enabled", "failed", "oneshot", "no"), true},
		{"meant to end", "a.service", show("enabled", "inactive", "simple", "no"), false},
		{"meant to end, failed", "a.service", show("enabled", "failed", "simple", "no"), true},
		{"its condition is not met", "a.service", run.Result{Out: "UnitFileState=enabled\nActiveState=inactive\nType=simple\nRestart=always\nConditionResult=no\nConditionTimestampMonotonic=77\n"}, false},
		{"never tried", "a.service", run.Result{Out: "UnitFileState=enabled\nActiveState=inactive\nType=simple\nRestart=always\nConditionResult=no\nConditionTimestampMonotonic=0\n"}, true},
		{"timer", "a.timer", show("enabled", "active", "", ""), false},
		{"timer stopped", "a.timer", show("enabled", "inactive", "", ""), true},
		{"path stopped", "a.path", show("enabled", "inactive", "", ""), true},
		{"no answer", "a.service", run.Result{Exit: 1, Out: "Failed to connect to bus"}, false},
	} {
		f := &run.Fake{}
		f.On([]string{"systemctl", "show", c.unit}, c.r)
		u := Units(ctx, f, []string{"/usr/lib/systemd/system/" + c.unit}, nil)
		if len(u) != 1 || u[0].Name != c.unit || u[0].User || u[0].Down() != c.down {
			t.Errorf("%s: %+v", c.name, u)
		}
	}
}

func TestUnitsComeFromTheFileList(t *testing.T) {
	f := &run.Fake{}
	f.On([]string{"systemctl"}, show("enabled", "active", "simple", "always"))
	u := Units(ctx, f, []string{"/usr/bin/a", "/usr/lib/systemd/system/a.service", "/usr/lib/systemd/user/b.timer",
		"/usr/lib/systemd/system/c@.service", "/usr/lib/systemd/system/d.service.d/x.conf", "/usr/lib/systemd/system/e.mount",
		"/usr/lib/systemd/system/multi-user.target.wants/a.service", "/usr/lib/systemd/system/-x.service", "/usr/lib/systemd/user/s.socket"}, me)
	var got []string
	for _, x := range u {
		got = append(got, fmt.Sprintf("%s:%v:%v", x.Name, x.User, x.Judged))
	}
	if strings.Join(got, " ") != "a.service:false:true b.timer:true:true s.socket:true:true" {
		t.Errorf("%v", got)
	}
	for _, c := range f.Cmds {
		user := c.Argv[1] == "--user"
		if user != (c.As == me) {
			t.Errorf("%v as %v", c.Argv, c.As)
		}
	}
}

// bench is one or more add-ons on a made-up phone.
type bench struct {
	f     *run.Fake
	e     Env
	off   map[string]bool
	addon addon.Addon
}

func newBench() *bench {
	b := &bench{f: &run.Fake{}, off: map[string]bool{}}
	b.e = Env{R: b.f, Q: rpmq.Q{R: b.f}, Session: me, SwitchedOn: func(id string) bool { return !b.off[id] },
		Trust: func(string) error { return nil }}
	p := rpmq.Pkg{Name: "a", Version: "1", Release: "1"}
	b.addon = addon.Addon{ID: "a", Main: p, Members: []rpmq.Pkg{p}}
	b.f.On([]string{"rpm", "-V"}, run.Result{})
	b.f.On([]string{"rpm", "-ql"}, run.Result{Out: "/usr/bin/a\n"})
	b.f.On([]string{"rpm", "-qf"}, run.Result{Out: "a\n"})
	return b
}

func codes(r Result) string {
	var l []string
	for _, p := range r.Problems {
		l = append(l, p.Code+" "+p.File)
	}
	return strings.Join(l, ", ")
}

func TestEverythingFine(t *testing.T) {
	b := newBench()
	if r := Evaluate(ctx, b.addon, nil, b.e); len(r.Problems) != 0 || r.Unfit || r.Failed || r.ID != "a" {
		t.Errorf("%+v", r)
	}
}

func TestNoSessionMeansNotJudged(t *testing.T) {
	b := newBench()
	b.f.On([]string{"rpm", "-ql"}, run.Result{Out: "/usr/lib/systemd/user/a.service\n/usr/lib/systemd/user/a.timer\n"})
	b.f.On([]string{"systemctl", "--user"}, show("enabled", "inactive", "simple", "always"))
	if r := Evaluate(ctx, b.addon, nil, b.e); codes(r) != "unit a.service, unit a.timer" || !r.Problems[0].User || !r.Problems[0].Fixable {
		t.Errorf("with a session: %+v", r)
	}
	b.e.Session = nil
	n := len(b.f.Seen("systemctl"))
	r := Evaluate(ctx, b.addon, nil, b.e)
	if len(r.Problems) != 0 || len(r.Unknown) != 1 || r.Failed {
		t.Errorf("without: %+v", r)
	}
	if len(b.f.Seen("systemctl")) != n {
		t.Error("nobody's user units were asked for")
	}
}

func TestClaimSilencesContentOnly(t *testing.T) {
	b := newBench()
	m := addon.Addon{ID: "m", Desc: desc.Description{Claims: []string{"/e/t.json"}}}
	all := []addon.Addon{b.addon, m}
	b.f.On([]string{"rpm", "-V"}, run.Result{Exit: 1, Out: "S.5....T.    /e/t.json\n"})
	if r := Evaluate(ctx, b.addon, all, b.e); codes(r) != "" {
		t.Errorf("claimed: %+v", r)
	}
	b.off["m"] = true
	if r := Evaluate(ctx, b.addon, all, b.e); codes(r) != "files /e/t.json" {
		t.Errorf("the other is switched off: %+v", r)
	}
	b.f.On([]string{"rpm", "-V"}, run.Result{Exit: 1, Out: "missing     /e/t.json\n"})
	for _, off := range []bool{true, false} {
		b.off["m"] = off
		if r := Evaluate(ctx, b.addon, all, b.e); codes(r) != "files /e/t.json" {
			t.Errorf("missing, off %v: %+v", off, r)
		}
	}
	// its own claim does not hide a file of its own
	b.addon.Desc.Claims = []string{"/e/t.json"}
	b.f.On([]string{"rpm", "-V"}, run.Result{Exit: 1, Out: "S.5....T.    /e/t.json\n"})
	if r := Evaluate(ctx, b.addon, []addon.Addon{b.addon}, b.e); codes(r) != "files /e/t.json" {
		t.Errorf("own claim: %+v", r)
	}
}

func described(run []string) desc.Description {
	return desc.Description{Checks: []desc.Check{{ID: "c", Kind: "command", Run: run, Problem: "It is gone.", After: "home",
		Repair: [][]string{{"/usr/bin/a", "fix"}}}}}
}

func TestDescribedCommand(t *testing.T) {
	b := newBench()
	b.addon.Desc = described([]string{"/usr/bin/a", "check"})
	b.f.On([]string{"/usr/bin/a", "check"}, run.Result{})
	if r := Evaluate(ctx, b.addon, nil, b.e); codes(r) != "" {
		t.Errorf("%+v", r)
	}
	b.f.On([]string{"/usr/bin/a", "check"}, run.Result{Exit: 1})
	r := Evaluate(ctx, b.addon, nil, b.e)
	if codes(r) != "check:c " || r.Problems[0].Text != "It is gone." || r.Problems[0].After != "home" ||
		!r.Problems[0].Fixable || r.Problems[0].Repair[0][1] != "fix" {
		t.Errorf("%+v", r)
	}
	b.f.On([]string{"/usr/bin/a", "check"}, run.Result{Exit: -1, TimedOut: true})
	if r = Evaluate(ctx, b.addon, nil, b.e); codes(r) != "" || len(r.Unknown) != 1 || r.Passed != 0 {
		t.Errorf("a check that hangs: %+v", r)
	}
	if len(b.f.Seen("/usr/bin/a", "fix")) != 0 {
		t.Error("a check repaired something")
	}
}

func TestCommandMustBelongToTheAddon(t *testing.T) {
	b := newBench()
	b.addon.Desc = described([]string{"/usr/sbin/reboot"})
	b.f.On([]string{"rpm", "-qf"}, run.Result{Out: "systemd\n"})
	unknown := func(r Result) bool {
		return codes(r) == "" && len(r.Unknown) == 1 && strings.Contains(r.Unknown[0], "/usr/sbin/reboot") && r.Passed == 0 &&
			len(b.f.Seen("/usr/sbin/reboot")) == 0
	}
	if r := Evaluate(ctx, b.addon, nil, b.e); !unknown(r) {
		t.Errorf("%+v %v", r, b.f.Calls)
	}
	b.f.On([]string{"rpm", "-qf"}, run.Result{Out: "a\n"})
	b.e.Trust = func(string) error { return errors.New("others can write it") }
	if r := Evaluate(ctx, b.addon, nil, b.e); !unknown(r) {
		t.Errorf("not trusted: %+v", r)
	}
	b.e.Trust = nil // then the real rule counts, and there is no such file
	if r := Evaluate(ctx, b.addon, nil, b.e); !unknown(r) {
		t.Errorf("default rule: %+v", r)
	}
}

func TestUnmetDepsMeanUnfit(t *testing.T) {
	b := newBench()
	b.f.On([]string{"rpm", "-V"}, run.Result{Exit: 1, Out: "Unsatisfied dependencies for a-1-1.noarch:\n\tx >= 2 is needed by (installed) a-1-1.noarch\n"})
	if r := Evaluate(ctx, b.addon, nil, b.e); !r.Unfit || codes(r) != "deps x >= 2" || r.Problems[0].Fixable {
		t.Errorf("%+v", r)
	}
}

func TestTwiceInstalled(t *testing.T) {
	b := newBench()
	b.addon.Twice = true
	if r := Evaluate(ctx, b.addon, nil, b.e); codes(r) != "twice " || !r.Problems[0].Fixable {
		t.Errorf("%+v", r)
	}
}

func TestNoAnswerIsNotFine(t *testing.T) {
	b := newBench()
	b.f.On([]string{"rpm", "-V"}, run.Result{Exit: 1, Out: "error: cannot open Packages database\n"})
	if r := Evaluate(ctx, b.addon, nil, b.e); !r.Failed {
		t.Errorf("%+v", r)
	}
}

func TestTextCheck(t *testing.T) {
	src, err := os.ReadFile("../../../data/builtin.d/sfvolume.json")
	if err != nil {
		t.Fatal(err)
	}
	var d desc.Description
	if err := json.Unmarshal(src, &d); err != nil {
		t.Fatal(err)
	}
	c := d.Checks[0]
	if c.Kind != "text" {
		t.Fatalf("%+v", c)
	}
	dir := t.TempDir()
	c.Files = dir + "/*"
	levels := func(n int) string {
		var l []string
		for i := 0; i < n; i++ {
			l = append(l, fmt.Sprintf("%d:-%d", i, 6000-i))
		}
		return "x-nemo.mode = \"a\"\nx-nemo.mainvolume.media = \"" + strings.Join(l, ",") + "\"\nx-nemo.mainvolume.high-volume-step = \"5\"\n"
	}
	for name, text := range map[string]string{"a": levels(64), "b": levels(11), "other": "nothing about it\n"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(dir+"/folder", 0755); err != nil {
		t.Fatal(err)
	}
	b := newBench()
	b.addon.Desc = desc.Description{Checks: []desc.Check{c}}
	if r := Evaluate(ctx, b.addon, nil, b.e); codes(r) != "check:levels "+dir+"/b" {
		t.Errorf("%+v", r)
	}
	if err := os.WriteFile(dir+"/b", []byte(levels(64)), 0644); err != nil {
		t.Fatal(err)
	}
	// what the add-on's own program left half done is not a table
	if err := os.WriteFile(dir+"/b.new", []byte(levels(11)), 0644); err != nil {
		t.Fatal(err)
	}
	if r := Evaluate(ctx, b.addon, nil, b.e); codes(r) != "" || len(r.Unknown) != 0 || r.Passed != 1 {
		t.Errorf("%+v", r)
	}
	if err := os.Symlink(dir+"/nowhere", dir+"/c"); err != nil {
		t.Fatal(err)
	}
	if r := Evaluate(ctx, b.addon, nil, b.e); codes(r) != "" || len(r.Unknown) != 0 {
		t.Errorf("a dead link: %+v", r)
	}
	if err := os.WriteFile(dir+"/large", make([]byte, maxSize+1), 0644); err != nil {
		t.Fatal(err)
	}
	if r := Evaluate(ctx, b.addon, nil, b.e); codes(r) != "" || len(r.Unknown) != 1 || r.Passed != 0 {
		t.Errorf("one cannot be read: %+v", r)
	}
	// without a file that has the line there is nothing to judge
	for _, files := range []string{dir + "/other", dir + "/none*", dir + "/folder"} {
		c.Files = files
		b.addon.Desc = desc.Description{Checks: []desc.Check{c}}
		if r := Evaluate(ctx, b.addon, nil, b.e); codes(r) != "" || len(r.Unknown) != 1 || r.Passed != 0 {
			t.Errorf("%s: %+v", files, r)
		}
	}
}
