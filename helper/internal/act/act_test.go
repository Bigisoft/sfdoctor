package act

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"sfdoctor/internal/addon"
	"sfdoctor/internal/check"
	"sfdoctor/internal/desc"
	"sfdoctor/internal/rpmfile"
	"sfdoctor/internal/rpmq"
	"sfdoctor/internal/run"
	"sfdoctor/internal/state"
	"sfdoctor/internal/store"
)

var ctx = context.Background()

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// bench is a made-up phone with the add-on "good" (two packages, one system
// and one user unit, one described check).
type bench struct {
	t  *testing.T
	f  *run.Fake
	e  Exec
	a  addon.Addon
	st *state.AddonState
}

const (
	running = "UnitFileState=enabled\nActiveState=active\nType=simple\nRestart=always\n"
	stopped = "UnitFileState=disabled\nActiveState=inactive\nType=simple\nRestart=always\n"
)

func newBench(t *testing.T) *bench {
	f := &run.Fake{}
	s, err := store.Open(filepath.Join(t.TempDir(), "store"), true, uint32(os.Getuid()))
	must(t, err)
	b := &bench{t: t, f: f, st: &state.AddonState{}}
	b.e = Exec{Env: check.Env{R: f, Q: rpmq.Q{R: f}, Session: &run.User{UID: 7, Runtime: "/run/user/7"},
		SwitchedOn: func(string) bool { return true }, Trust: func(string) error { return nil }},
		S: s, Dir: t.TempDir(), Fit: "5.2|1-1", Mark: func(p string) string { return "mark-" + p }, Save: func() error { return nil }}
	b.a = addon.Addon{ID: "good", Name: "Good", Members: []rpmq.Pkg{b.pkg("good-1-1.noarch"), b.pkg("good-extra-1-1.noarch")}}
	b.a.Main = b.a.Members[0]
	b.a.Desc = desc.Description{Checks: []desc.Check{{ID: "c", Kind: "command", Run: []string{"/usr/bin/good", "check"},
		Problem: "p", Repair: [][]string{{"/usr/bin/good", "fix"}}, After: "home"}},
		Off:       &desc.Switch{Run: [][]string{{"/usr/bin/good", "restore"}}, After: "sound"},
		On:        &desc.Switch{Run: [][]string{{"/usr/bin/good", "apply"}}, After: "home"},
		Reinstall: desc.Effects{After: "sound"}}
	b.a.Source = desc.Own
	f.On([]string{"rpm", "-V"}, run.Result{})
	f.On([]string{"rpm", "-ql"}, run.Result{})
	f.On([]string{"rpm", "-ql", "good"}, run.Result{Out: "/usr/bin/good\n/usr/lib/systemd/system/good.service\n/usr/lib/systemd/user/good-user.service\n"})
	f.On([]string{"rpm", "-qf"}, run.Result{Out: "good\n"})
	f.On([]string{"rpm", "-U"}, run.Result{})
	f.On([]string{"systemctl"}, run.Result{})
	b.units(running)
	f.On([]string{"/usr/bin/good"}, run.Result{})
	f.Do([]string{"/usr/bin/good", "restore"}, func(run.Cmd) run.Result { b.check(1); return run.Result{} })
	f.Do([]string{"/usr/bin/good", "apply"}, func(run.Cmd) run.Result { b.check(0); return run.Result{} })
	return b
}

func (b *bench) units(s string) {
	b.f.On([]string{"systemctl", "show"}, run.Result{Out: s})
	b.f.On([]string{"systemctl", "--user", "show"}, run.Result{Out: s})
}

func (b *bench) check(exit int) { b.f.On([]string{"/usr/bin/good", "check"}, run.Result{Exit: exit}) }

func (b *bench) pkg(file string) rpmq.Pkg {
	i, err := rpmfile.Read("../../testdata/rpm/" + file + ".rpm")
	must(b.t, err)
	return rpmq.Pkg{Name: i.Name, Version: i.Version, Release: i.Release, Arch: i.Arch, HeaderSHA256: i.HeaderSHA256}
}

func (b *bench) copies(files ...string) []state.Copy {
	b.t.Helper()
	var l []state.Copy
	for _, file := range files {
		data, err := os.ReadFile("../../testdata/rpm/" + file + ".rpm")
		must(b.t, err)
		tmp, err := b.e.S.Temp()
		must(b.t, err)
		_, err = tmp.Write(data)
		must(b.t, err)
		must(b.t, tmp.Close())
		c, err := b.e.S.Adopt(tmp.Name(), "good", b.pkg(file))
		must(b.t, err)
		l = append(l, c)
	}
	return l
}

func (b *bench) plan(i Intent, problems ...check.Problem) ([]Step, error) {
	r := check.Evaluate(ctx, b.a, nil, b.e.Env)
	r.Problems = problems
	return b.e.Plan(ctx, i, b.a, r, b.st)
}

func (b *bench) do(i Intent, problems ...check.Problem) Outcome {
	b.t.Helper()
	steps, err := b.plan(i, problems...)
	must(b.t, err)
	return b.e.Do(ctx, i, b.a, steps, b.st)
}

func (b *bench) asked(prefix ...string) []string {
	var l []string
	for _, c := range b.f.Seen(prefix...) {
		l = append(l, strings.Join(c, " "))
	}
	return l
}

func kinds(l []Step) string {
	var k []string
	for _, s := range l {
		k = append(k, s.Kind)
	}
	return strings.Join(k, " ")
}

var (
	badFile  = check.Problem{Code: "files", File: "/a", Fixable: true, After: "sound"}
	badCheck = check.Problem{Code: "check:c", Fixable: true, After: "home", Repair: [][]string{{"/usr/bin/good", "fix"}}}
	badUnit  = check.Problem{Code: "unit", File: "good.service", Fixable: true}
	badUser  = check.Problem{Code: "unit", File: "good-user.service", User: true, Fixable: true}
)

func TestPlanRepairOrder(t *testing.T) {
	b := newBench(t)
	b.st.Current = b.copies("good-1-1.noarch", "good-extra-1-1.noarch")
	for _, c := range []struct {
		p    []check.Problem
		want string
	}{
		{[]check.Problem{badCheck, badFile}, "test-install install run recheck"},
		{[]check.Problem{badFile, badFile, badCheck, badCheck, badUnit}, "test-install install run unit-start recheck"},
		{[]check.Problem{badUnit, badUser}, "unit-start unit-start recheck"},
		{[]check.Problem{{Code: "twice"}}, "test-install install recheck"},
		{[]check.Problem{{Code: "deps"}}, "recheck"},
		{nil, "recheck"}, // after an interruption that left nothing wrong
	} {
		got, err := b.plan(Repair, c.p...)
		if err != nil || kinds(got) != c.want {
			t.Errorf("%+v: %s %v", c.p, kinds(got), err)
		}
	}
	// the entry to keep can be the older one, after a Go back that was cut off
	got, _ := b.plan(Repair, badFile, check.Problem{Code: "twice"})
	if got[0].Mode != rpmq.Settle || got[1].Mode != rpmq.Settle {
		t.Errorf("listed twice: %+v", got)
	}
	got, _ = b.plan(Repair, badFile)
	if len(got[1].Files) != 2 || got[1].Mode != rpmq.Reinstall {
		t.Errorf("all packages in one go: %+v", got[1])
	}
}

func TestPlanRepairNeedsCopy(t *testing.T) {
	b := newBench(t)
	if _, err := b.plan(Repair, badFile); !errors.Is(err, ErrNoCopy) {
		t.Errorf("none: %v", err)
	}
	b.st.Current = b.copies("good-1-1.noarch")
	if _, err := b.plan(Repair, badFile); !errors.Is(err, ErrNoCopy) {
		t.Errorf("half a set: %v", err)
	}
	b.st.Current = b.copies("good-2-1.noarch", "good-extra-2-1.noarch")
	if _, err := b.plan(Repair, badFile); !errors.Is(err, ErrNoCopy) {
		t.Errorf("another version: %v", err)
	}
	b.st.Current = b.copies("good-1-1.noarch", "good-extra-1-1.noarch")
	l, _ := filepath.Glob(b.e.S.Root + "/packages/good/*extra-1*")
	must(t, os.WriteFile(l[0], []byte("x"), 0600))
	if _, err := b.plan(Repair, badFile); !errors.Is(err, ErrNoCopy) {
		t.Errorf("a changed copy: %v", err)
	}
	b.e.S = nil
	if _, err := b.plan(Repair, badFile); !errors.Is(err, ErrNoCopy) {
		t.Errorf("no store: %v", err)
	}
}

func TestPlanBackNeedsCompletePrevious(t *testing.T) {
	b := newBench(t)
	if _, err := b.plan(Back); !errors.Is(err, ErrNotOffered) {
		t.Errorf("none: %v", err)
	}
	b.st.Previous = b.copies("good-2-1.noarch")
	if _, err := b.plan(Back); !errors.Is(err, ErrNotOffered) {
		t.Errorf("half a set: %v", err)
	}
	b.st.Previous = b.copies("good-2-1.noarch", "good-extra-2-1.noarch")
	got, err := b.plan(Back)
	if err != nil || kinds(got) != "test-install install recheck" || got[1].Mode != rpmq.GoBack || len(got[1].Files) != 2 {
		t.Errorf("%+v %v", got, err)
	}
	l, _ := filepath.Glob(b.e.S.Root + "/packages/good/*extra-2*")
	must(t, os.Remove(l[0]))
	if _, err := b.plan(Back); !errors.Is(err, ErrNotOffered) {
		t.Errorf("one file gone: %v", err)
	}
}

func TestPlanOffRecordsUnits(t *testing.T) {
	b := newBench(t)
	got, err := b.plan(Off)
	if err != nil || kinds(got) != "unit-off unit-off run recheck" {
		t.Fatalf("%s %v", kinds(got), err)
	}
	b.f.Do([]string{"systemctl", "stop"}, func(run.Cmd) run.Result { b.units(stopped); return run.Result{} })
	out := b.e.Do(ctx, Off, b.a, got, b.st)
	want := []state.UnitWas{{Name: "good.service", Enabled: true, Active: true}, {Name: "good-user.service", User: true, Enabled: true, Active: true}}
	if !out.OK || out.After != "sound" || !b.st.Off || b.st.OffPartly || !reflect.DeepEqual(b.st.UnitsWere, want) ||
		b.st.Step != "sound" || b.st.StepMark != "mark-sound" {
		t.Errorf("%+v %+v", out, b.st)
	}
	// once more, after an update started it again in part: what was known stays
	b.f.On([]string{"systemctl", "show", "good.service"}, run.Result{Out: running})
	got, err = b.plan(Off)
	if err != nil || kinds(got) != "unit-off run recheck" {
		t.Fatalf("%s %v", kinds(got), err)
	}
	b.f.On([]string{"systemctl", "show", "good.service"}, run.Result{Out: stopped})
	if out = b.e.Do(ctx, Off, b.a, got, b.st); !out.OK || !reflect.DeepEqual(b.st.UnitsWere, want) {
		t.Errorf("%+v %+v", out, b.st)
	}
}

func TestUnitCommands(t *testing.T) {
	b := newBench(t)
	b.f.Do([]string{"systemctl", "stop"}, func(run.Cmd) run.Result { b.units(stopped); return run.Result{} })
	b.do(Off)
	var calls []string
	for _, c := range b.f.Cmds {
		if c.Argv[0] == "systemctl" && !slices.Contains(c.Argv, "show") {
			who := ""
			if c.As != nil {
				who = "user: "
			}
			calls = append(calls, who+strings.Join(c.Argv[1:], " "))
		}
	}
	if got := strings.Join(calls, ", "); got != "disable good.service, stop good.service, --global disable good-user.service, user: --user stop good-user.service" {
		t.Errorf("off: %s", got)
	}
	n := len(b.f.Cmds)
	b.units(running)
	if out := b.do(On); !out.OK || b.st.Off || b.st.UnitsWere != nil || out.After != "home" {
		t.Errorf("%+v %+v", out, b.st)
	}
	calls = nil
	for _, c := range b.f.Cmds[n:] {
		if (c.Argv[0] == "systemctl" && !slices.Contains(c.Argv, "show")) || (c.Argv[0] == "/usr/bin/good" && c.Argv[1] != "check") {
			calls = append(calls, strings.Join(c.Argv, " "))
		}
	}
	if got := strings.Join(calls, ", "); got != "systemctl enable good.service, systemctl start good.service, "+
		"systemctl --global enable good-user.service, systemctl --user start good-user.service, /usr/bin/good apply" {
		t.Errorf("on: %s", got)
	}
}

func TestPlanOffWithoutDescription(t *testing.T) {
	b := newBench(t)
	b.a.Desc, b.a.Source = desc.Description{}, desc.None
	if got, err := b.plan(Off); err != nil || kinds(got) != "unit-off unit-off recheck" {
		t.Errorf("its units only: %s %v", kinds(got), err)
	}
	b.a.DescError = "broken"
	if _, err := b.plan(Off); !errors.Is(err, ErrNotOffered) {
		t.Errorf("nobody knows what else there is to undo: %v", err)
	}
	b.a.DescError, b.a.Source = "", desc.Builtin
	if _, err := b.plan(Off); !errors.Is(err, ErrNotOffered) {
		t.Errorf("described without off: %v", err)
	}
	b.a.Source = desc.None
	b.f.On([]string{"rpm", "-ql"}, run.Result{})
	b.f.On([]string{"rpm", "-ql", "good"}, run.Result{})
	if _, err := b.plan(Off); !errors.Is(err, ErrNotOffered) {
		t.Errorf("nothing to switch off: %v", err)
	}
}

func TestPlanOffNeedsTheSession(t *testing.T) {
	b := newBench(t)
	b.e.Session = nil
	if _, err := b.plan(Off); !errors.Is(err, ErrNotOffered) {
		t.Errorf("a user unit nobody can ask about: %v", err)
	}
}

func TestPlanOffRejectsForeignAside(t *testing.T) {
	b := newBench(t)
	f := filepath.Join(t.TempDir(), "x.conf")
	must(t, os.WriteFile(f, nil, 0644))
	b.a.Desc.Off.Aside = []string{f}
	if got, err := b.plan(Off); err != nil || kinds(got) != "unit-off unit-off run aside recheck" {
		t.Fatalf("own file: %s %v", kinds(got), err)
	}
	b.f.On([]string{"rpm", "-qf"}, run.Result{Out: "systemd\n"})
	if got, err := b.plan(Off); err == nil || got != nil {
		t.Errorf("%+v %v", got, err)
	}
}

func TestAsideComesBack(t *testing.T) {
	b := newBench(t)
	f := filepath.Join(t.TempDir(), "x.conf")
	must(t, os.WriteFile(f, []byte("x"), 0644))
	b.a.Desc.Off.Aside = []string{f}
	b.f.Do([]string{"systemctl", "stop"}, func(run.Cmd) run.Result { b.units(stopped); return run.Result{} })
	if out := b.do(Off); !out.OK || len(b.e.S.AsideList("good")) != 1 {
		t.Fatalf("%+v %v", out, b.e.S.AsideList("good"))
	}
	if got, err := b.plan(Off); err != nil || kinds(got) != "run recheck" {
		t.Errorf("already aside: %s %v", kinds(got), err)
	}
	b.units(running)
	got, err := b.plan(On)
	if err != nil || kinds(got) != "return unit-on unit-on run recheck" {
		t.Errorf("%s %v", kinds(got), err)
	}
	if out := b.e.Do(ctx, On, b.a, got, b.st); !out.OK || len(b.e.S.AsideList("good")) != 0 {
		t.Errorf("%+v", out)
	}
	if c, err := os.ReadFile(f); err != nil || string(c) != "x" {
		t.Error(string(c), err)
	}
}

func TestPlanAgain(t *testing.T) {
	b := newBench(t)
	if _, err := b.plan(Again); !errors.Is(err, ErrNoCopy) {
		t.Errorf("%v", err)
	}
	b.st.Current = b.copies("good-1-1.noarch", "good-extra-1-1.noarch")
	b.a.Members = nil // it is gone: nothing but the state knows it
	got, err := b.e.Plan(ctx, Again, b.a, check.Result{}, b.st)
	if err != nil || kinds(got) != "test-install install" || got[1].Mode != rpmq.Fresh || len(got[1].Files) != 2 {
		t.Errorf("%+v %v", got, err)
	}
}

func TestDoRepairs(t *testing.T) {
	b := newBench(t)
	b.st.Current = b.copies("good-1-1.noarch", "good-extra-1-1.noarch")
	b.st.Interrupted, b.st.Unfit = true, "old"
	out := b.do(Repair, badFile, badCheck, badUnit, badUser)
	if !out.OK || out.Code != "" || out.After != "home" || b.st.Unfit != "" || b.st.Interrupted || b.st.Step != "home" {
		t.Errorf("%+v %+v", out, b.st)
	}
	u := b.asked("rpm", "-U")
	if len(u) != 2 || !strings.HasPrefix(u[0], "rpm -U --replacepkgs --test "+b.e.S.Root) || strings.Contains(u[1], "--test") {
		t.Errorf("%v", u)
	}
	got := strings.Join(append(b.asked("systemctl", "reset-failed"), b.asked("systemctl", "start")...), ", ") + ", " +
		strings.Join(append(b.asked("systemctl", "--user", "reset-failed"), b.asked("systemctl", "--user", "start")...), ", ")
	if got != "systemctl reset-failed good.service, systemctl start good.service, systemctl --user reset-failed good-user.service, systemctl --user start good-user.service" {
		t.Errorf("%s", got)
	}
	if _, ok := state.ReadJob(b.e.Dir); ok {
		t.Error("the job file is still there")
	}
}

func TestDoRepairsATwiceListedPackage(t *testing.T) {
	b := newBench(t)
	b.a.Twice = true
	b.st.Current = b.copies("good-1-1.noarch", "good-extra-1-1.noarch")
	entry := func(name, version string) string { return name + "|" + version + "|1|noarch|good.src.rpm|h|h|5\n" }
	b.f.On([]string{"rpm", "-q"}, run.Result{Out: entry("good", "1") + entry("good-extra", "1")})
	if out := b.do(Repair, check.Problem{Code: "twice"}); !out.OK || b.st.Unfit != "" {
		t.Errorf("once again: %+v %+v", out, b.st)
	}
	b.f.On([]string{"rpm", "-q"}, run.Result{Out: entry("good", "1") + entry("good", "2") + entry("good-extra", "1")})
	if out := b.do(Repair, check.Problem{Code: "twice"}); out.OK {
		t.Errorf("still twice: %+v", out)
	}
	b.f.On([]string{"rpm", "-q"}, run.Result{TimedOut: true})
	if out := b.do(Repair, check.Problem{Code: "twice"}); out.OK {
		t.Errorf("no answer: %+v", out)
	}
}

func TestDoStopsAtFailedTestInstall(t *testing.T) {
	b := newBench(t)
	b.st.Current = b.copies("good-1-1.noarch", "good-extra-1-1.noarch")
	b.f.On([]string{"rpm", "-U", "--replacepkgs", "--test"}, run.Result{Exit: 1, Out: "error: Failed dependencies"})
	if out := b.do(Repair, badFile, badCheck); out.OK || out.Code != "rpm" || b.st.Unfit != "5.2|1-1" {
		t.Errorf("%+v %+v", out, b.st)
	}
	if u := b.asked("rpm", "-U"); len(u) != 1 || len(b.asked("/usr/bin/good", "fix")) != 0 {
		t.Errorf("it went on: %v", u)
	}
}

// Another installation holds the lock: that says nothing about the package.
func TestDoTellsAnotherInstallation(t *testing.T) {
	b := newBench(t)
	b.st.Current = b.copies("good-1-1.noarch", "good-extra-1-1.noarch")
	b.f.On([]string{"rpm", "-U"}, run.Result{Exit: 255, Out: "error: can't create transaction lock on /var/lib/rpm/.rpm.lock (Resource temporarily unavailable)\n"})
	if out := b.do(Repair, badFile); out.Code != "installing" || b.st.Unfit != "" {
		t.Errorf("%+v %+v", out, b.st)
	}
}

func TestDoLooksAtTheCopyOnceMore(t *testing.T) {
	b := newBench(t)
	b.st.Current = b.copies("good-1-1.noarch", "good-extra-1-1.noarch")
	steps, err := b.plan(Repair, badFile)
	must(t, err)
	must(t, os.WriteFile(steps[1].Files[0], []byte("x"), 0600)) // after the plan was made
	if out := b.e.Do(ctx, Repair, b.a, steps, b.st); out.Code != "nocopy" || len(b.asked("rpm", "-U")) != 0 {
		t.Errorf("%+v %v", out, b.asked("rpm", "-U"))
	}
}

func TestDoMarksUnfit(t *testing.T) {
	b := newBench(t)
	b.f.On([]string{"/usr/bin/good", "fix"}, run.Result{Exit: 1})
	if out := b.do(Repair, badCheck); out.Code != "unfit" || b.st.Unfit != "5.2|1-1" {
		t.Errorf("the command fails: %+v %+v", out, b.st)
	}
	b = newBench(t)
	b.f.On([]string{"/usr/bin/good", "check"}, run.Result{Exit: 1})
	if out := b.do(Repair, badCheck); out.Code != "unfit" || b.st.Unfit != "5.2|1-1" {
		t.Errorf("the check still fails: %+v %+v", out, b.st)
	}
	b = newBench(t)
	b.units("UnitFileState=enabled\nActiveState=failed\nType=simple\nRestart=always\n")
	if out := b.do(Repair, badUnit); out.Code != "unit" || b.st.Unfit != "" {
		t.Errorf("a service that does not start: %+v %+v", out, b.st)
	}
}

func TestDoTellsAServiceThatDoesNotStart(t *testing.T) {
	b := newBench(t)
	b.f.On([]string{"systemctl", "start"}, run.Result{Exit: 1})
	if out := b.do(Repair, badUnit); out.Code != "unit" || b.st.Unfit != "" {
		t.Errorf("repair: %+v %+v", out, b.st)
	}
	// halfway through Switch on nothing is put back yet
	b.st.Off, b.st.UnitsWere = true, []state.UnitWas{{Name: "good.service", Enabled: true, Active: true}}
	if out := b.do(On); out.Code != "partly" || !b.st.OffPartly || b.st.Unfit != "" || len(b.asked("/usr/bin/good", "apply")) != 0 {
		t.Errorf("on: %+v %+v", out, b.st)
	}
	// at its end it is on, but the service has ended again
	b = newBench(t)
	b.st.Off = true
	b.units("UnitFileState=enabled\nActiveState=failed\nType=simple\nRestart=always\n")
	if out := b.do(On); out.Code != "unit" || b.st.Off || b.st.OffPartly || b.st.Unfit != "" {
		t.Errorf("on, at the end: %+v %+v", out, b.st)
	}
}

func TestDoTellsWhatItCannotCheck(t *testing.T) {
	for _, i := range []Intent{Repair, On} {
		b := newBench(t)
		b.st.Off = i == On
		b.f.Do([]string{"/usr/bin/good", "apply"}, func(run.Cmd) run.Result { return run.Result{} })
		b.f.On([]string{"/usr/bin/good", "check"}, run.Result{TimedOut: true})
		out := b.do(i, badCheck)
		if out.OK || out.Code != "unchecked" || out.After != "home" || b.st.Step != "home" || b.st.Unfit != "" || b.st.Off || b.st.OffPartly {
			t.Errorf("%s: %+v %+v", i, out, b.st)
		}
	}
}

// An undo that leaves things alone also ends with status 0.
func TestDoOffThatUndidNothing(t *testing.T) {
	b := newBench(t)
	b.f.Do([]string{"systemctl", "stop"}, func(run.Cmd) run.Result { b.units(stopped); return run.Result{} })
	b.f.On([]string{"/usr/bin/good", "restore"}, run.Result{})
	if out := b.do(Off); out.Code != "partly" || b.st.Off || !b.st.OffPartly {
		t.Errorf("%+v %+v", out, b.st)
	}
}

// The state file is lost, the units are still off.
func TestPlanOnWithoutTheState(t *testing.T) {
	b := newBench(t)
	b.units(stopped)
	if got, err := b.plan(On); err != nil || kinds(got) != "run recheck" {
		t.Errorf("the rest of it works: %s %v", kinds(got), err)
	}
	b.check(1)
	got, err := b.plan(On)
	if err != nil || kinds(got) != "unit-on unit-on run recheck" || got[0].Unit != (state.UnitWas{Name: "good.service", Enabled: true, Active: true}) {
		t.Errorf("%s %v", kinds(got), err)
	}
	b.e.Dir = t.TempDir()
	b.f.On([]string{"systemctl", "start"}, run.Result{Exit: 1})
	if out := b.e.Do(ctx, On, b.a, got, b.st); out.Code != "partly" || len(b.st.UnitsWere) != 2 {
		t.Errorf("what is to be put back is known from now on: %+v %+v", out, b.st)
	}
	b = newBench(t)
	b.f.On([]string{"systemctl", "show"}, run.Result{Out: stopped}) // one runs: no Switch off has done this
	if got, err = b.plan(On); err != nil || kinds(got) != "run recheck" {
		t.Errorf("%s %v", kinds(got), err)
	}
}

func TestDoTellsASlowStep(t *testing.T) {
	b := newBench(t)
	b.f.On([]string{"/usr/bin/good", "fix"}, run.Result{Exit: -1, TimedOut: true})
	if out := b.do(Repair, badCheck); out.Code != "slow" || b.st.Unfit != "" {
		t.Errorf("%+v %+v", out, b.st)
	}
}

func TestDoRunsOnlyItsOwnPrograms(t *testing.T) {
	b := newBench(t)
	steps, err := b.plan(Repair, badCheck)
	must(t, err)
	b.f.On([]string{"rpm", "-qf"}, run.Result{Out: "systemd\n"})
	if out := b.e.Do(ctx, Repair, b.a, steps, b.st); out.OK || len(b.asked("/usr/bin/good", "fix")) != 0 {
		t.Errorf("%+v %v", out, b.asked("/usr/bin/good"))
	}
}

func TestDoOffHalfway(t *testing.T) {
	b := newBench(t)
	b.f.On([]string{"/usr/bin/good", "restore"}, run.Result{Exit: 1})
	if out := b.do(Off); out.Code != "partly" || b.st.Off || !b.st.OffPartly || len(b.st.UnitsWere) != 2 {
		t.Errorf("%+v %+v", out, b.st)
	}
	// and back from there
	if out := b.do(On); !out.OK || b.st.OffPartly || b.st.Off || b.st.UnitsWere != nil {
		t.Errorf("%+v %+v", out, b.st)
	}
	b = newBench(t) // everything ran, but the service is still there
	if out := b.do(Off); out.Code != "partly" || !b.st.OffPartly {
		t.Errorf("%+v %+v", out, b.st)
	}
}

func TestDoGoesBack(t *testing.T) {
	b := newBench(t)
	one, two := b.copies("good-1-1.noarch", "good-extra-1-1.noarch"), b.copies("good-2-1.noarch", "good-extra-2-1.noarch")
	b.st.Current, b.st.Previous = one, two
	out := b.do(Back)
	if !out.OK || out.After != "sound" || !reflect.DeepEqual(b.st.Current, two) || !reflect.DeepEqual(b.st.Previous, one) {
		t.Errorf("%+v %+v", out, b.st)
	}
	b.f.On([]string{"rpm", "-U", "--oldpackage"}, run.Result{Exit: 1})
	if out = b.do(Back); out.Code != "rpm" || b.st.Unfit != "" || !reflect.DeepEqual(b.st.Current, two) {
		t.Errorf("refused: %+v %+v", out, b.st)
	}
}

type crash struct{ run.Runner }

func (c crash) Run(x context.Context, cmd run.Cmd) (run.Result, error) {
	if cmd.Argv[0] == "/usr/bin/good" && cmd.Argv[1] == "fix" {
		panic("power loss")
	}
	return c.Runner.Run(x, cmd)
}

func TestDoWritesJobBeforeEachStep(t *testing.T) {
	b := newBench(t)
	steps, err := b.plan(Repair, badUnit, badCheck)
	must(t, err)
	if kinds(steps) != "run unit-start recheck" {
		t.Fatal(kinds(steps))
	}
	steps[0], steps[1] = steps[1], steps[0]
	b.e.R = crash{b.f}
	func() {
		defer func() { _ = recover() }()
		b.e.Do(ctx, Repair, b.a, steps, b.st)
	}()
	j, ok := state.ReadJob(b.e.Dir)
	if !ok || j.Step != 1 || j.Addon != "good" || j.Action != "repair" || len(j.Steps) != 3 {
		t.Errorf("%+v %v", j, ok)
	}
}

func TestDoChangesNothingWithoutAJobFile(t *testing.T) {
	b := newBench(t)
	b.e.Dir = filepath.Join(b.e.Dir, "gone")
	if out := b.do(Off); out.Code != "disk" || b.st.OffPartly || b.st.UnitsWere != nil || len(b.asked("systemctl", "stop")) != 0 {
		t.Errorf("%+v %+v", out, b.st)
	}
	b = newBench(t)
	b.e.Save = func() error { return errors.New("full") }
	if out := b.do(Off); out.Code != "disk" || b.st.OffPartly || len(b.asked("systemctl", "stop")) != 0 {
		t.Errorf("%+v %+v", out, b.st)
	}
}

func TestDoStopsBetweenSteps(t *testing.T) {
	b := newBench(t)
	steps, err := b.plan(Off)
	must(t, err)
	c, cancel := context.WithCancel(ctx)
	b.f.Do([]string{"systemctl", "stop"}, func(run.Cmd) run.Result { cancel(); return run.Result{} })
	out := b.e.Do(c, Off, b.a, steps, b.st)
	j, ok := state.ReadJob(b.e.Dir)
	if out.Code != "stopped" || !ok || j.Step != 1 || len(b.asked("/usr/bin/good", "restore")) != 0 || !b.st.OffPartly {
		t.Errorf("%+v, job %+v %v", out, j, ok)
	}
}

// What is set aside ends up all in one place, the one the noted step says.
func TestRecoverPutsAsideFilesInOnePlace(t *testing.T) {
	all := []string{"unit-off", "aside", "aside", "recheck"}
	for _, c := range []struct {
		action string
		step   int
		steps  []string
		aside  int
	}{
		{"off", 2, all, 0}, // one is aside, the other may be
		{"off", 3, all, 2}, // both were
		{"on", 1, []string{"return", "return", "unit-on", "recheck"}, 0},
	} {
		b := newBench(t)
		dir := t.TempDir()
		for _, n := range []string{"/x", "/y"} {
			must(t, os.WriteFile(dir+n, []byte(n), 0644))
			must(t, b.e.S.Aside("good", dir+n))
		}
		must(t, state.WriteJob(b.e.Dir, state.Job{Addon: "good", Action: c.action, Step: c.step, Steps: c.steps}))
		st := state.Load(b.e.Dir)
		b.e.Recover(&st)
		l, _ := os.ReadDir(dir)
		if n := len(b.e.S.AsideList("good")); n != c.aside || len(l) != 2-c.aside || !st.Of("good").OffPartly {
			t.Errorf("%s at %d: %d aside, %d back", c.action, c.step, n, len(l))
		}
	}
}

func TestRecoverAfterInterruptedOff(t *testing.T) {
	b := newBench(t)
	f := filepath.Join(t.TempDir(), "x.conf")
	must(t, os.WriteFile(f, nil, 0644))
	must(t, b.e.S.Aside("good", f))
	units := []state.UnitWas{{Name: "good.service", Enabled: true}}
	must(t, state.WriteJob(b.e.Dir, state.Job{Addon: "good", Action: "off", Step: 2, Steps: []string{"unit-off", "aside", "recheck"}, Units: units}))
	tmp, err := b.e.S.Temp()
	must(t, err)
	tmp.Close()
	st := state.Load(b.e.Dir) // there is no state file
	if got := b.e.Recover(&st); got != "good" {
		t.Errorf("%q", got)
	}
	a := st.Of("good")
	if !a.OffPartly || !a.Interrupted || !reflect.DeepEqual(a.UnitsWere, units) || !reflect.DeepEqual(b.e.S.AsideList("good"), []string{f}) {
		t.Errorf("%+v", a)
	}
	if _, ok := state.ReadJob(b.e.Dir); ok {
		t.Error("the job file is still there")
	}
	if _, err := os.Stat(tmp.Name()); err == nil {
		t.Error("the temporary file is still there")
	}
	if got := b.e.Recover(&st); got != "" {
		t.Errorf("nothing to do: %q", got)
	}
}

func TestRecoverAfterInterruptedRepair(t *testing.T) {
	b := newBench(t)
	must(t, state.WriteJob(b.e.Dir, state.Job{Addon: "good", Action: "repair"}))
	st := state.Load(b.e.Dir)
	b.e.Recover(&st)
	if a := st.Of("good"); !a.Interrupted || a.OffPartly {
		t.Errorf("%+v", a)
	}
	must(t, os.WriteFile(b.e.Dir+"/job.json", []byte("{"), 0600))
	st = state.Load(b.e.Dir)
	if b.e.Recover(&st); len(st.Addons) != 0 {
		t.Errorf("a damaged job names nobody: %+v", st.Addons)
	}
	if _, ok := state.ReadJob(b.e.Dir); ok {
		t.Error("the damaged job file is still there")
	}
}

func TestNoRestartVerbAnywhere(t *testing.T) {
	files, _ := filepath.Glob("../../../data/builtin.d/*.json")
	if len(files) == 0 {
		t.Fatal("no descriptions")
	}
	platform, err := os.ReadFile("../../../data/platform.json")
	must(t, err)
	var p struct {
		Home string `json:"home_bus_name"`
	}
	must(t, json.Unmarshal(platform, &p))
	home := p.Home[strings.LastIndex(p.Home, ".")+1:] // also the name of its service
	if home == "" {
		t.Fatal("no home screen name")
	}
	for _, f := range files {
		src, err := os.ReadFile(f)
		must(t, err)
		b := newBench(t)
		b.a.Desc, err = desc.Parse(src)
		must(t, err)
		b.st.Current = b.copies("good-1-1.noarch", "good-extra-1-1.noarch")
		b.st.Previous = b.copies("good-2-1.noarch", "good-extra-2-1.noarch")
		b.st.UnitsWere = []state.UnitWas{{Name: "good.service", Enabled: true, Active: true}}
		b.f.On([]string{"/usr"}, run.Result{})
		problems := []check.Problem{badFile, badUnit}
		for _, c := range b.a.Desc.Checks {
			problems = append(problems, check.Problem{Code: "check:" + c.ID, Repair: c.Repair})
		}
		for _, i := range []Intent{Repair, Off, On, Back, Again} {
			if i == Off && b.a.Desc.Off == nil {
				continue
			}
			if out := b.do(i, problems...); out.Code == "disk" {
				t.Errorf("%s %s: %+v", f, i, out)
			}
		}
		for _, c := range b.f.Calls {
			for _, w := range c {
				for _, bad := range []string{"reboot", "poweroff", "unload-module", "pulseaudio", home} {
					if strings.Contains(w, bad) && c[0] != "rpm" {
						t.Errorf("%s: %v", f, c)
					}
				}
			}
		}
	}
}

// stubborn notes a program that would be killed because the helper has to end.
type stubborn struct {
	run.Runner
	cancel func()
	killed []string
}

func (s *stubborn) Run(x context.Context, c run.Cmd) (run.Result, error) {
	if c.Argv[0] == "rpm" && c.Argv[1] == "-U" {
		s.cancel()
		if x.Err() != nil {
			s.killed = c.Argv
		}
	}
	return s.Runner.Run(x, c)
}

func TestStopNeverKillsAStep(t *testing.T) {
	b := newBench(t)
	b.st.Current = b.copies("good-1-1.noarch", "good-extra-1-1.noarch")
	steps, err := b.plan(Repair, badFile)
	must(t, err)
	c, cancel := context.WithCancel(ctx)
	s := &stubborn{Runner: b.f, cancel: cancel}
	b.e.R, b.e.Q = s, rpmq.Q{R: s}
	if out := b.e.Do(c, Repair, b.a, steps, b.st); out.Code != "stopped" || s.killed != nil {
		t.Errorf("%+v, killed %v", out, s.killed)
	}
}

// Each add-on brings a timer that looks for a newer version. It stays on: that
// version may be just what somebody waits for who has switched the add-on off.
func TestOffLeavesTheUpdateCheckAlone(t *testing.T) {
	b := newBench(t)
	b.f.On([]string{"rpm", "-ql", "good"}, run.Result{Out: "/usr/bin/good\n/usr/lib/systemd/system/good.service\n" +
		"/usr/lib/systemd/user/good-update.timer\n/usr/lib/systemd/user/good-update.service\n"})
	b.f.On([]string{"systemctl", "--user", "show"}, run.Result{Out: running})
	got, err := b.plan(Off)
	if err != nil || kinds(got) != "unit-off run recheck" || got[0].Unit.Name != "good.service" {
		t.Errorf("%+v %v", got, err)
	}
	b.f.Do([]string{"systemctl", "stop"}, func(run.Cmd) run.Result {
		b.f.On([]string{"systemctl", "show"}, run.Result{Out: stopped})
		return run.Result{}
	})
	if out := b.e.Do(ctx, Off, b.a, got, b.st); !out.OK {
		t.Errorf("its timer still runs, and that is fine: %+v", out)
	}
	b.a.Desc, b.a.Source = desc.Description{}, desc.None
	b.f.On([]string{"rpm", "-ql", "good"}, run.Result{Out: "/usr/lib/systemd/user/good-update.timer\n"})
	if _, err := b.plan(Off); !errors.Is(err, ErrNotOffered) {
		t.Errorf("nothing but that timer: %v", err)
	}
}
