package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"

	"sfdoctor/internal/addon"
	"sfdoctor/internal/desc"
	"sfdoctor/internal/fetch"
	"sfdoctor/internal/platform"
	"sfdoctor/internal/rpmfile"
	"sfdoctor/internal/run"
	"sfdoctor/internal/state"
	"sfdoctor/internal/testbus"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

const (
	running = "UnitFileState=enabled\nActiveState=active\nType=simple\nRestart=always\n"
	stopped = "UnitFileState=disabled\nActiveState=inactive\nType=simple\nRestart=always\n"
	down    = "UnitFileState=enabled\nActiveState=inactive\nType=simple\nRestart=always\n"
	cgroup  = "1:name=systemd:/user.slice/user-100000.slice/user@100000.service/%s.service\n"
)

type service struct {
	Path  dbus.ObjectPath
	Props map[string]dbus.Variant
}

// system answers like the phone's system bus.
type system struct {
	call  string // "" gives no answer
	wifi  bool
	gone  bool // the app has left the bus
	asked int
}

func (s *system) PID(string) (uint32, error)      { return 0, errors.New("no") }
func (s *system) HasOwner(n string) (bool, error) { return strings.HasPrefix(n, ":") && !s.gone, nil }
func (s *system) Call(dest, path, method string, out ...interface{}) error {
	s.asked++
	switch dest {
	case "call":
		if s.call == "" {
			return errors.New("no answer")
		}
		*out[0].(*string) = s.call
		return nil
	case "net":
		typ := "cellular"
		if s.wifi {
			typ = "wifi"
		}
		return dbus.Store([]interface{}{[]service{
			{"/a", map[string]dbus.Variant{"Type": dbus.MakeVariant("wifi"), "State": dbus.MakeVariant("idle")}},
			{"/b", map[string]dbus.Variant{"Type": dbus.MakeVariant(typ), "State": dbus.MakeVariant("online")}}}}, out...)
	}
	return errors.New("nobody there")
}

type session struct{}

func (session) PID(string) (uint32, error)                        { return 7, nil }
func (session) HasOwner(string) (bool, error)                     { return true, nil }
func (session) Call(string, string, string, ...interface{}) error { return errors.New("no") }

// release stands in for GitHub.
type release struct {
	file  string
	err   error
	found int
	wait  chan struct{}
}

func (r *release) Find(ctx context.Context, repo, version, file string) (fetch.Asset, error) {
	r.found++
	return fetch.Asset{URL: "https://x/" + file, Size: 10}, r.err
}
func (r *release) Download(ctx context.Context, a fetch.Asset, dst *os.File) error {
	if r.wait != nil {
		select {
		case <-r.wait:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	b, err := os.ReadFile("../../testdata/rpm/" + r.file + ".rpm")
	if err == nil {
		_, err = dst.Write(b)
	}
	return err
}

// phone is a made-up phone with the add-ons "good" and "other".
type phone struct {
	t   *testing.T
	f   *run.Fake
	d   Deps
	sys *system
	rel *release
	now time.Time
	fp  string // version of the watched package
	dr  *Doctor
}

func line(file string) string {
	i, err := rpmfile.Read("../../testdata/rpm/" + file + ".rpm")
	if err != nil {
		panic(err)
	}
	return fmt.Sprintf("%s|%s|%s|%s|%s-%s-1.src.rpm|%s|%s|5\n", i.Name, i.Version, i.Release, i.Arch, i.Name, i.Version, i.HeaderSHA256, i.HeaderSHA1)
}

func (p *phone) write(path, text string) {
	p.t.Helper()
	must(p.t, os.MkdirAll(filepath.Dir(path), 0755))
	must(p.t, os.WriteFile(path, []byte(text), 0644))
}

const described = `{"format":1,"package":"good","name":"Good bar","watch":["home"],
 "checks":[{"id":"c","kind":"command","run":["/usr/bin/good","check"],"problem":"It is gone.","unfit":"It does not fit.","repair":[["/usr/bin/good"]],"after":"home"}],
 "off":{"run":[["/usr/bin/good","restore"]],"after":"home"},"on":{"run":[["/usr/bin/good"]],"after":"home"},"follows":"sound"}`

func newPhone(t *testing.T) *phone {
	top := t.TempDir()
	p := &phone{t: t, f: &run.Fake{}, sys: &system{call: "none"}, rel: &release{file: "good-1-1.noarch"}, now: time.Unix(1800000000, 0)}
	p.d = Deps{R: p.f, System: p.sys, Fetch: p.rel,
		Dirs: addon.Dirs{Registry: top + "/reg", SelfPackage: "sfdoctor", Desc: desc.Dirs{Own: top + "/own", Local: top + "/local",
			Builtin: top + "/builtin", Self: "sfdoctor", Trust: func(string) error { return nil }}},
		Session:    func() *run.User { return &run.User{UID: 100000, GID: 100000, Name: "u", Runtime: "/run/user/100000"} },
		SessionBus: func(*run.User) (platform.Bus, func(), error) { return session{}, func() {}, nil },
		Cgroup: func(pid uint32) (string, error) {
			return fmt.Sprintf(cgroup, map[uint32]string{7: "screen", 8: "sound"}[pid]), nil
		},
		Holders:  func(string) ([]uint32, error) { return []uint32{8}, nil },
		StateDir: top + "/state", StoreRoot: top + "/store", LookOnly: top + "/look-only", UID: uint32(os.Getuid()),
		Now: func() time.Time { return p.now }, BootID: "boot1"}
	p.d.Platform.HomeBusName, p.d.Platform.SoundSocket, p.d.Platform.OSRelease = "org.home", "pulse/native", top+"/os-release"
	p.d.Platform.SoundFollowers = []string{"bridge.service"}
	p.d.Platform.Call.Bus, p.d.Platform.Call.Idle = "call", "none"
	p.d.Platform.Network.Bus, p.d.Platform.Network.FreeType, p.d.Platform.Network.UpStates = "net", "wifi", []string{"online"}
	must(t, os.Mkdir(p.d.StateDir, 0755))
	p.write(top+"/os-release", "VERSION_ID=5.2\n")
	p.write(top+"/reg/good", "good me/good good\n")
	p.write(top+"/reg/other", "other me/other Another\n")
	p.write(top+"/own/good.json", described)
	p.f.On([]string{"rpm", "-V"}, run.Result{})
	p.f.On([]string{"rpm", "-U"}, run.Result{})
	p.f.On([]string{"rpm", "-ql"}, run.Result{Out: "/usr/bin/x\n"})
	p.f.On([]string{"rpm", "-ql", "good"}, run.Result{Out: "/usr/bin/good\n/usr/lib/systemd/system/good.service\n/usr/lib/systemd/user/good-user.service\n"})
	p.f.On([]string{"rpm", "-qf"}, run.Result{Out: "good\n"})
	p.f.On([]string{"systemctl"}, run.Result{})
	p.f.On([]string{"systemctl", "--user", "show", "screen.service"}, run.Result{Out: "InvocationID=s1\n"})
	p.f.On([]string{"/usr/bin/good"}, run.Result{})
	p.f.On([]string{"pactl", "list", "short", "sinks"}, run.Result{Out: "0\ta\tb\tc\tSUSPENDED\n"})
	p.f.On([]string{"pactl", "list", "source-outputs"}, run.Result{})
	p.units(running)
	p.fp = "1"
	p.installed(line("good-1-1.noarch"), "other|3|1|noarch|other-3.src.rpm|oo|o|5\n")
	p.dr = New(p.d)
	return p
}

func (p *phone) installed(l ...string) {
	out := run.Result{Out: strings.Join(l, "") + "home|" + p.fp + "|1|noarch|home.src.rpm|hh|h|5\nsfdoctor|1|1|aarch64|d.src.rpm|dd|d|5\n"}
	p.f.On([]string{"rpm", "-qa"}, out)
	p.f.On([]string{"rpm", "-q"}, out)
}

func (p *phone) units(s string) {
	p.f.On([]string{"systemctl", "show"}, run.Result{Out: s})
	for _, u := range []string{"good-user.service"} {
		p.f.On([]string{"systemctl", "--user", "show", u}, run.Result{Out: s})
	}
}

// reply is what the app would read.
type reply struct {
	OK       bool
	Error    string
	Job      *struct{ Addon, Action string }
	Checked  int64
	Why, OS  string
	Count    int
	Problems int
	Steps    int
	Unknown  int
	Doctor   string
	Stored   int64
	Options  map[string]bool
	History  []struct {
		When          int64
		Action, Addon string
		Failed        bool
	}
	Result *struct {
		Addon, Action, Code string
		OK                  bool
	}
	Restart []string
	Addons  []view
}

type view struct {
	ID, Name, State, Reason, Text, Installed, Previous, Copy, Step string
	TestBuild                                                      bool   `json:"test_build"`
	DescError                                                      string `json:"desc_error"`
	Unchecked                                                      string
	OffHint                                                        string `json:"off_hint"`
	OffUnits                                                       bool   `json:"off_units"`
	Files                                                          []string
	Can                                                            struct{ Repair, Off, On, Back, Fetch, Again, Dismiss bool }
	Why                                                            []string
}

func (p *phone) read(s string) reply {
	p.t.Helper()
	var r reply
	if err := json.Unmarshal([]byte(s), &r); err != nil {
		p.t.Fatalf("%q: %v", s, err)
	}
	return r
}

func (r reply) addon(id string) view {
	for _, a := range r.Addons {
		if a.ID == id {
			return a
		}
	}
	return view{}
}

const app, user = ":1.5", uint32(100000)

func (p *phone) ask(method string, args ...interface{}) reply {
	p.t.Helper()
	return p.read(p.dr.Ask(user, app, method, args...))
}

// done asks for a change, waits for its end and returns the state after it.
func (p *phone) done(method string, args ...interface{}) reply {
	p.t.Helper()
	if r := p.ask(method, args...); !r.OK {
		p.t.Fatalf("%s %v: %s", method, args, r.Error)
	}
	p.dr.Wait()
	return p.ask("Status")
}

func (p *phone) refused(why, method string, args ...interface{}) {
	p.t.Helper()
	if r := p.ask(method, args...); r.OK || r.Error != why {
		p.t.Errorf("%s %v: ok %v, %q, want %q", method, args, r.OK, r.Error, why)
	}
	p.dr.Wait()
}

func (p *phone) changes() int {
	return len(p.f.Seen("rpm", "-U")) + len(p.f.Seen("/usr/bin/good", "restore")) + len(p.f.Seen("systemctl", "stop")) +
		len(p.f.Seen("systemctl", "start")) + len(p.f.Seen("systemctl", "--user", "restart"))
}

func (p *phone) incoming(file string) {
	p.t.Helper()
	b, err := os.ReadFile("../../testdata/rpm/" + file + ".rpm")
	must(p.t, err)
	must(p.t, os.WriteFile(p.d.StoreRoot+"/incoming/"+file, b, 0600))
}

var changing = []struct {
	method string
	args   []interface{}
}{
	{"Repair", []interface{}{"good"}}, {"SwitchOff", []interface{}{"good"}}, {"SwitchOn", []interface{}{"good"}},
	{"GoBack", []interface{}{"good"}}, {"FetchCopy", []interface{}{"good"}}, {"InstallAgain", []interface{}{"good"}},
	{"Forget", []interface{}{"good"}}, {"Restart", []interface{}{"home"}}, {"SetOption", []interface{}{"fetch_copies", false}},
}

func TestEverythingFine(t *testing.T) {
	p := newPhone(t)
	r := p.ask("Check")
	if !r.OK || r.Count != 2 || r.Problems != 0 || r.Steps != 0 || r.Why != "opened" || r.OS != "5.2" || r.Checked != p.now.Unix() || r.Doctor != "" {
		t.Errorf("%+v", r)
	}
	g := r.addon("good")
	if g.Name != "Good bar" || g.State != "fine" || g.Installed != "1" || !g.Can.Off || g.Can.Repair || g.Can.On || g.Can.Back {
		t.Errorf("%+v", g)
	}
	if o := r.addon("other"); o.Name != "Another" || o.Can.Off {
		t.Errorf("no units and no description: nothing to switch off: %+v", o)
	}
	if b, err := os.ReadFile(p.d.StateDir + "/fingerprint"); err != nil || string(b) != "5.2|home=1-1@5\n" {
		t.Errorf("%q %v", b, err)
	}
}

func TestStrangerIsDenied(t *testing.T) {
	p := newPhone(t)
	all := append([]struct {
		method string
		args   []interface{}
	}{{"Status", nil}, {"Check", nil}}, changing...)
	for _, c := range all {
		for _, uid := range []uint32{100001, 1000, 99999} {
			if r := p.read(p.dr.Ask(uid, app, c.method, c.args...)); r.OK || r.Error != "denied" || r.Addons != nil {
				t.Errorf("%d %s: %+v", uid, c.method, r)
			}
		}
	}
	p.d.Session = func() *run.User { return nil }
	p.dr = New(p.d)
	if r := p.ask("Status"); r.Error != "denied" {
		t.Errorf("nobody is at the phone: %+v", r)
	}
	if len(p.f.Calls) != 0 || p.sys.asked != 0 {
		t.Errorf("something ran: %v", p.f.Calls)
	}
	if r := p.read(p.dr.Ask(0, app, "Status")); !r.OK {
		t.Errorf("root: %+v", r)
	}
}

func TestCallerAllowed(t *testing.T) {
	u := &run.User{UID: 100000}
	for _, c := range []struct {
		uid uint32
		s   *run.User
		ok  bool
	}{{0, nil, true}, {0, u, true}, {100000, u, true}, {100000, nil, false}, {100001, u, false}} {
		if callerAllowed(c.uid, c.s) != c.ok {
			t.Errorf("%+v", c)
		}
	}
}

func TestAddonArgumentIsChecked(t *testing.T) {
	p := newPhone(t)
	for _, c := range changing[:7] {
		for _, id := range []string{"../x", "a b", "", strings.Repeat("a", 65), "sfdoctor", "home", "not-there", "good\n"} {
			p.refused("unknown", c.method, id)
		}
	}
	p.refused("unknown", "SetOption", "other", true)
	p.refused("unknown", "Nonsense")
	if p.changes() != 0 {
		t.Errorf("%v", p.f.Calls)
	}
}

func TestRestartPartIsClosedSet(t *testing.T) {
	p := newPhone(t)
	for _, part := range []string{"phone", "", "home.service", "Home"} {
		p.refused("unknown", "Restart", part)
	}
	if p.changes() != 0 {
		t.Errorf("%v", p.f.Calls)
	}
}

func TestOneJobAtATime(t *testing.T) {
	p := newPhone(t)
	p.ask("Check")
	hold, in := make(chan struct{}), make(chan struct{})
	p.f.Do([]string{"/usr/bin/good", "restore"}, func(run.Cmd) run.Result {
		close(in)
		<-hold
		p.f.On([]string{"/usr/bin/good", "check"}, run.Result{Exit: 1})
		return run.Result{}
	})
	p.units(stopped)
	if r := p.ask("SwitchOff", "good"); !r.OK || r.Job == nil || r.Job.Addon != "good" || r.Job.Action != "off" {
		t.Errorf("%+v", r)
	}
	<-in
	for _, m := range []string{"Repair", "SwitchOn", "GoBack"} {
		if r := p.ask(m, "good"); r.Error != "busy" || r.Job == nil || r.Job.Addon != "good" {
			t.Errorf("%s: %+v", m, r)
		}
	}
	if r := p.ask("Check"); r.Error != "busy" {
		t.Errorf("%+v", r)
	}
	if r := p.ask("Status"); !r.OK || r.Job == nil || r.Count != 2 {
		t.Errorf("Status works all the time: %+v", r)
	}
	close(hold)
	p.dr.Wait()
	if r := p.ask("Status"); r.Job != nil || r.addon("good").State != "off" {
		t.Errorf("%+v", r)
	}
}

func (p *phone) switchOff() reply {
	p.t.Helper()
	p.f.Do([]string{"systemctl", "stop"}, func(run.Cmd) run.Result { p.units(stopped); return run.Result{} })
	p.f.Do([]string{"/usr/bin/good", "restore"}, func(run.Cmd) run.Result {
		p.f.On([]string{"/usr/bin/good", "check"}, run.Result{Exit: 1})
		return run.Result{}
	})
	return p.done("SwitchOff", "good")
}

func TestChangeIsLogged(t *testing.T) {
	p := newPhone(t)
	r := p.switchOff()
	if len(r.History) != 1 || r.History[0].Action != "off" || r.History[0].Addon != "Good bar" || r.History[0].When != p.now.Unix() || r.History[0].Failed {
		t.Errorf("%+v", r.History)
	}
	if r.Result == nil || !r.Result.OK || r.Result.Action != "off" || r.Result.Addon != "good" {
		t.Errorf("%+v", r.Result)
	}
	g := r.addon("good")
	if g.State != "off" || !g.Can.On || g.Can.Off || g.Can.Repair || r.Problems != 0 || g.Step != "home" {
		t.Errorf("%+v", g)
	}
	if got := state.Load(p.d.StateDir); !got.Addons["good"].Off || len(got.History) != 1 {
		t.Errorf("not on the disk: %+v", got)
	}
}

func TestSwitchedOnAgainByUpdate(t *testing.T) {
	p := newPhone(t)
	p.switchOff()
	p.f.On([]string{"/usr/bin/good", "check"}, run.Result{}) // a trigger put it back
	r := p.ask("Check")
	g := r.addon("good")
	if g.State != "problem" || g.Reason != "again" || !g.Can.Off || r.Problems != 1 {
		t.Errorf("%+v", g)
	}
	// or only its service runs again
	p.f.On([]string{"/usr/bin/good", "check"}, run.Result{Exit: 1})
	p.units(running)
	if g = p.ask("Check").addon("good"); g.Reason != "again" {
		t.Errorf("%+v", g)
	}
	if g = p.switchOff().addon("good"); g.State != "off" {
		t.Errorf("%+v", g)
	}
	p.units(running)
	p.f.On([]string{"/usr/bin/good", "check"}, run.Result{})
	if g = p.done("SwitchOn", "good").addon("good"); g.State != "step" || g.Can.On || !g.Can.Off {
		t.Errorf("%+v", g)
	}
}

func TestCallRefusesEveryChange(t *testing.T) {
	p := newPhone(t)
	p.sys.call = "active"
	for _, c := range changing[:6] {
		if c.method != "FetchCopy" {
			p.refused("call", c.method, c.args...)
		}
	}
	p.refused("call", "Restart", "home")
	p.refused("call", "Restart", "sound")
	if p.changes() != 0 {
		t.Errorf("%v", p.f.Calls)
	}
	for _, m := range []string{"Status", "Check"} {
		if r := p.ask(m); !r.OK || len(r.addon("good").Why) != 1 || r.addon("good").Why[0] != "call" {
			t.Errorf("%s: %+v", m, r)
		}
	}
}

// Nobody knows whether a call is active: that is like a call.
func TestUnknownCallStateRefusesEveryChange(t *testing.T) {
	p := newPhone(t)
	p.ask("Check")
	p.sys.call = ""
	for _, c := range changing[:6] {
		if c.method != "FetchCopy" {
			p.refused("unknown_call", c.method, c.args...)
		}
	}
	p.refused("unknown_call", "Restart", "home")
	p.refused("unknown_call", "Restart", "sound")
	if p.changes() != 0 {
		t.Errorf("%v", p.f.Calls)
	}
	if r := p.ask("Status"); !r.OK || strings.Join(r.addon("good").Why, " ") != "unknown_call" {
		t.Errorf("%+v", r)
	}
}

func TestSoundRestart(t *testing.T) {
	p := newPhone(t)
	p.ask("Check")
	p.done("Restart", "sound")
	var got []string
	for _, c := range p.f.Cmds {
		if len(c.Argv) > 2 && c.Argv[2] == "restart" {
			if c.As == nil || c.As.UID != 100000 {
				t.Errorf("%v as %v", c.Argv, c.As)
			}
			got = append(got, c.Argv[3])
		}
	}
	if strings.Join(got, " ") != "sound.service good-user.service bridge.service" {
		t.Errorf("%v", got)
	}
}

func TestSoundRestartRefusedWhenUnknown(t *testing.T) {
	p := newPhone(t)
	p.f.On([]string{"pactl", "list", "short", "sinks"}, run.Result{Exit: 1})
	p.refused("unknown_sound", "Restart", "sound")
	p.f.On([]string{"pactl", "list", "short", "sinks"}, run.Result{Out: "0\ta\tb\tc\tRUNNING\n"})
	p.refused("playback", "Restart", "sound")
	p.sys.call = ""
	p.f.On([]string{"pactl", "list", "short", "sinks"}, run.Result{Out: "0\ta\tb\tc\tIDLE\n"})
	p.refused("unknown_call", "Restart", "sound")
	if p.changes() != 0 {
		t.Errorf("%v", p.f.Calls)
	}
}

func TestRestartOnlyWhatWasFound(t *testing.T) {
	p := newPhone(t)
	p.d.Cgroup = func(uint32) (string, error) {
		return "1:name=systemd:/user.slice/user@100000.service/init.scope\n", nil
	}
	p.dr = New(p.d)
	p.refused("notoffered", "Restart", "home")
	p.refused("notoffered", "Restart", "sound")
	if p.changes() != 0 {
		t.Errorf("%v", p.f.Calls)
	}
}

func TestStepGoesWhenTheHomeScreenHasRestarted(t *testing.T) {
	p := newPhone(t)
	p.f.On([]string{"/usr/bin/good", "check"}, run.Result{Exit: 1})
	r := p.ask("Check")
	if g := r.addon("good"); g.State != "problem" || g.Reason != "part" || g.Text != "It is gone." || !g.Can.Repair {
		t.Errorf("%+v", g)
	}
	p.f.Do([]string{"/usr/bin/good"}, func(c run.Cmd) run.Result {
		p.f.On([]string{"/usr/bin/good", "check"}, run.Result{})
		return run.Result{}
	})
	r = p.done("Repair", "good")
	if g := r.addon("good"); g.State != "step" || g.Step != "home" || r.Steps != 1 || r.Problems != 0 || strings.Join(r.Restart, " ") != "home sound" {
		t.Errorf("%+v %v", g, r.Restart)
	}
	if r = p.ask("Check"); r.Steps != 1 {
		t.Errorf("nothing restarted yet: %+v", r)
	}
	p.f.Do([]string{"systemctl", "--user", "restart", "screen.service"}, func(run.Cmd) run.Result {
		p.f.On([]string{"systemctl", "--user", "show", "screen.service"}, run.Result{Out: "InvocationID=s2\n"})
		return run.Result{}
	})
	if r = p.done("Restart", "home"); r.Steps != 0 || r.addon("good").State != "fine" {
		t.Errorf("%+v", r)
	}
}

func TestUpdateIsTold(t *testing.T) {
	p := newPhone(t)
	p.ask("Check")
	p.f.On([]string{"/usr/bin/good", "check"}, run.Result{Exit: 1})
	if g := p.ask("Check").addon("good"); g.Reason != "part" {
		t.Errorf("%+v", g)
	}
	p.fp = "2"
	p.installed(line("good-1-1.noarch"))
	r := p.ask("Check")
	if g := r.addon("good"); g.Reason != "update" || r.Why != "update" {
		t.Errorf("%+v %s", g, r.Why)
	}
	if r = p.ask("Check"); r.addon("good").Reason != "update" || r.Why != "opened" {
		t.Errorf("the reason stays, the check is another one: %+v", r)
	}
	if g := r.addon("other"); g.State != "gone" || g.Reason != "gone" || g.Name != "Another" || g.Can.Again {
		t.Errorf("%+v", g)
	}
	if r = p.done("Forget", "other"); r.Count != 1 {
		t.Errorf("%+v", r)
	}
	p.refused("notoffered", "Forget", "good")
}

func TestUnfit(t *testing.T) {
	p := newPhone(t)
	p.f.On([]string{"/usr/bin/good", "check"}, run.Result{Exit: 1})
	r := p.done("Repair", "good")
	g := r.addon("good")
	if r.Result.OK || r.Result.Code != "unfit" || g.Reason != "unfit" || g.Text != "It does not fit." || !g.Can.Off || !g.Can.Repair {
		t.Errorf("%+v %+v", r.Result, g)
	}
	if len(r.History) != 1 || !r.History[0].Failed {
		t.Errorf("%+v", r.History)
	}
	p.fp = "2" // another system: a new chance
	p.installed(line("good-1-1.noarch"))
	if g = p.ask("Check").addon("good"); g.Reason != "part" && g.Reason != "update" {
		t.Errorf("%+v", g)
	}
	p.f.On([]string{"rpm", "-V", "good"}, run.Result{Exit: 1, Out: "Unsatisfied dependencies for good:\n\tx is needed by (installed) good-1-1.noarch\n"})
	if g = p.ask("Check").addon("good"); g.Reason != "unfit" || g.Files[0] != "x" {
		t.Errorf("%+v", g)
	}
}

func TestDamageIsRepairedFromTheSavedCopy(t *testing.T) {
	p := newPhone(t)
	p.ask("Check")
	p.f.On([]string{"rpm", "-V", "good"}, run.Result{Exit: 1, Out: "missing     /usr/share/good/a\nS.5....T.    /usr/share/good/b\n"})
	g := p.ask("Check").addon("good")
	if g.Reason != "files" || len(g.Files) != 2 || g.Files[0] != "a" || g.Can.Repair || !g.Can.Fetch {
		t.Errorf("no copy: %+v", g)
	}
	p.refused("nocopy", "Repair", "good")
	p.incoming("good-1-1.noarch")
	r := p.ask("Check")
	if g = r.addon("good"); !g.Can.Repair || g.Can.Fetch || g.Copy != "saved" || r.Stored == 0 {
		t.Errorf("with a copy: %+v", g)
	}
	p.f.Do([]string{"rpm", "-U", "--replacepkgs"}, func(c run.Cmd) run.Result {
		if c.Argv[3] != "--test" {
			p.f.On([]string{"rpm", "-V", "good"}, run.Result{})
		}
		return run.Result{}
	})
	if g = p.done("Repair", "good").addon("good"); g.State != "fine" {
		t.Errorf("%+v", g)
	}
}

func TestGoBack(t *testing.T) {
	p := newPhone(t)
	p.ask("Check")
	p.incoming("good-1-1.noarch")
	p.ask("Check")
	p.refused("notoffered", "GoBack", "good")
	p.installed(line("good-2-1.noarch"))
	p.dr = New(p.d) // the helper was away meanwhile
	g := p.ask("Check").addon("good")
	if g.Installed != "2" || g.Previous != "1" || !g.Can.Back {
		t.Errorf("%+v", g)
	}
	p.f.Do([]string{"rpm", "-U", "--oldpackage"}, func(run.Cmd) run.Result {
		p.installed(line("good-1-1.noarch"))
		return run.Result{}
	})
	g = p.done("GoBack", "good").addon("good")
	if g.Installed != "1" || g.Previous != "" && g.Can.Back || g.Copy != "saved" {
		t.Errorf("%+v", g)
	}
}

func TestInstallAgain(t *testing.T) {
	p := newPhone(t)
	p.ask("Check")
	p.incoming("good-1-1.noarch")
	p.ask("Check")
	p.refused("notoffered", "InstallAgain", "good")
	p.installed()
	if g := p.ask("Check").addon("good"); g.State != "gone" || !g.Can.Again {
		t.Errorf("%+v", g)
	}
	p.f.Do([]string{"rpm", "-U"}, func(run.Cmd) run.Result { p.installed(line("good-1-1.noarch")); return run.Result{} })
	if g := p.done("InstallAgain", "good").addon("good"); g.State != "fine" {
		t.Errorf("%+v", g)
	}
}

func TestInterruptedIsShown(t *testing.T) {
	p := newPhone(t)
	must(t, state.WriteJob(p.d.StateDir, state.Job{Addon: "good", Action: "repair"}))
	g := p.ask("Status").addon("good")
	if g.State != "problem" || g.Reason != "interrupted" || !g.Can.Repair {
		t.Errorf("%+v", g)
	}
	if g = p.done("Repair", "good").addon("good"); g.State != "fine" {
		t.Errorf("%+v", g)
	}
	must(t, state.WriteJob(p.d.StateDir, state.Job{Addon: "good", Action: "off"}))
	p.dr = New(p.d)
	if g = p.ask("Status").addon("good"); g.Reason != "interrupted" || g.Can.Repair || !g.Can.On || !g.Can.Off {
		t.Errorf("%+v", g)
	}
}

func TestLookOnlyRefusesChanges(t *testing.T) {
	p := newPhone(t)
	p.write(p.d.LookOnly, "")
	p.sys.wifi = true
	for _, c := range changing {
		p.refused("look-only", c.method, c.args...)
	}
	r := p.ask("Check")
	p.dr.Wait()
	if !r.OK || r.Count != 2 || r.Doctor != "" {
		t.Errorf("%+v", r)
	}
	if g := r.addon("good"); g.Can.Off || g.Can.Fetch || g.Can.Repair {
		t.Errorf("%+v", g)
	}
	if p.changes() != 0 || p.rel.found != 0 {
		t.Errorf("%v", p.f.Calls)
	}
	if _, err := os.Lstat(p.d.StoreRoot); err == nil {
		t.Error("the store was made")
	}
}

func TestLookOnlyMakesNothingInTheStore(t *testing.T) {
	p := newPhone(t)
	p.write(p.d.LookOnly, "")
	must(t, os.Mkdir(p.d.StoreRoot, 0700))
	p.ask("Check")
	if l, _ := os.ReadDir(p.d.StoreRoot); len(l) != 0 {
		t.Errorf("%v", l)
	}
	must(t, os.Remove(p.d.LookOnly)) // the helper still runs
	p.ask("Check")
	p.incoming("good-1-1.noarch")
	if g := p.ask("Check").addon("good"); g.Copy != "saved" {
		t.Errorf("%+v", g)
	}
}

func TestFetchesMissingCopiesOnWifiOnly(t *testing.T) {
	p := newPhone(t)
	p.ask("Check")
	p.dr.Wait()
	if p.rel.found != 0 {
		t.Error("fetched on mobile data")
	}
	p.sys.wifi, p.sys.gone = true, true
	p.ask("Check")
	p.dr.Wait()
	if p.rel.found != 0 {
		t.Error("fetched for an app that is closed")
	}
	p.sys.gone = false
	p.done("SetOption", "fetch_copies", false)
	p.ask("Check")
	p.dr.Wait()
	if p.rel.found != 0 {
		t.Error("fetched although it is switched off")
	}
	p.done("SetOption", "fetch_copies", true)
	p.ask("Check")
	p.dr.Wait()
	r := p.ask("Status")
	if p.rel.found != 2 || r.addon("good").Copy != "saved" || r.addon("other").Copy != "wrong" || r.addon("other").Can.Fetch {
		t.Errorf("%d asked, %+v", p.rel.found, r.Addons)
	}
	p.now = p.now.Add(2 * time.Hour)
	p.ask("Check")
	p.dr.Wait()
	if p.rel.found != 2 {
		t.Error("asked again for a package that is another one")
	}
}

func TestFetchRetriesOncePerHour(t *testing.T) {
	p := newPhone(t)
	p.sys.wifi, p.rel.err = true, errors.New("no network")
	look := func() int { p.ask("Check"); p.dr.Wait(); return p.rel.found }
	if a, b := look(), look(); a != 2 || b != 2 {
		t.Errorf("%d %d", a, b)
	}
	p.now = p.now.Add(61 * time.Minute)
	if n := look(); n != 4 {
		t.Errorf("%d", n)
	}
	if r := p.done("FetchCopy", "good"); r.Result.Code != "offline" || p.rel.found != 5 {
		t.Errorf("a tap asks at once: %+v, %d", r.Result, p.rel.found)
	}
}

func TestNoFetchAfterAnUpdate(t *testing.T) {
	p := newPhone(t)
	p.ask("Check")
	p.sys.wifi, p.fp = true, "2"
	p.installed(line("good-1-1.noarch"))
	p.ask("Check")
	p.dr.Wait()
	if p.rel.found != 0 {
		t.Error("the check after an update fetched")
	}
}

func TestATapEndsTheFetching(t *testing.T) {
	p := newPhone(t)
	p.sys.wifi, p.rel.wait = true, make(chan struct{})
	p.ask("Check")
	if r := p.switchOff(); r.addon("good").State != "off" {
		t.Errorf("%+v", r.addon("good"))
	}
}

func TestFetchNeedsSpace(t *testing.T) {
	p := newPhone(t)
	p.ask("Check")
	p.dr.free = func(string) (int64, error) { return 100 << 20, nil }
	r := p.done("FetchCopy", "good")
	if r.Result.Code != "space" || r.addon("good").Copy != "space" {
		t.Errorf("%+v %+v", r.Result, r.addon("good"))
	}
}

func TestUnsafeStoreIsToldAndNotUsed(t *testing.T) {
	p := newPhone(t)
	must(t, os.Mkdir(p.d.StoreRoot, 0755))
	must(t, os.Chmod(p.d.StoreRoot, 0755))
	r := p.ask("Check")
	if !strings.HasPrefix(r.Doctor, "store:") || r.addon("good").Can.Fetch {
		t.Errorf("%+v", r)
	}
	p.refused("notoffered", "FetchCopy", "good")
}

func TestDamagedDoctorIsTold(t *testing.T) {
	p := newPhone(t)
	p.f.On([]string{"rpm", "-V", "sfdoctor"}, run.Result{Exit: 1, Out: "missing     /usr/share/sfdoctor/platform.json\n"})
	if r := p.ask("Check"); r.Doctor != "damaged" || r.Problems != 0 {
		t.Errorf("%+v", r)
	}
}

func TestBrokenDescriptionIsTold(t *testing.T) {
	p := newPhone(t)
	p.write(p.d.Dirs.Desc.Own+"/good.json", `{"format":2}`)
	if g := p.ask("Check").addon("good"); g.DescError != "newer" || g.State != "unknown" || g.Can.Off {
		t.Errorf("none of its checks could run: %+v", g)
	}
	p.f.On([]string{"rpm", "-V", "good"}, run.Result{Exit: 1, Out: "missing     /usr/share/good/a\n"})
	if g := p.ask("Check").addon("good"); g.State != "problem" || g.Reason != "files" {
		t.Errorf("%+v", g)
	}
}

func TestWhatCannotBeCheckedIsNotFine(t *testing.T) {
	p := newPhone(t)
	p.ask("Check")
	p.f.On([]string{"/usr/bin/good", "check"}, run.Result{TimedOut: true})
	p.fp = "2"
	p.installed(line("good-1-1.noarch"), "other|3|1|noarch|other-3.src.rpm|oo|o|5\n")
	r := p.ask("Check")
	g := r.addon("good")
	if g.State != "unknown" || g.Reason != "" || !strings.Contains(g.Unchecked, "/usr/bin/good") || g.Can.Repair || !g.Can.Off ||
		r.Unknown != 1 || r.Problems != 0 || r.Addons[0].ID != "good" {
		t.Errorf("%+v", r)
	}
	if st := state.Load(p.d.StateDir).Addons["good"]; !strings.Contains(st.LastFineOn, "home=1") {
		t.Errorf("it counts as seen fine on the new system: %+v", st)
	}
	p.units(down) // what is known to be wrong goes first
	if g = p.ask("Check").addon("good"); g.State != "problem" || g.Reason != "unit" || g.Unchecked == "" {
		t.Errorf("%+v", g)
	}
}

// Without an answer from the home screen's bus there is no button, and the
// step must not wait for the next start of the phone.
func TestStepWithoutARestartButtonCanBeDismissed(t *testing.T) {
	p := newPhone(t)
	p.switchOff()
	g := p.ask("Status").addon("good")
	if g.Step != "home" || g.Can.Dismiss {
		t.Errorf("there is a button: %+v", g)
	}
	p.refused("notoffered", "Dismiss", "good")
	p.d.SessionBus = func(*run.User) (platform.Bus, func(), error) { return nil, nil, errors.New("closed") }
	p.dr = New(p.d)
	r := p.ask("Check")
	if g = r.addon("good"); g.Step != "home" || !g.Can.Dismiss || strings.Join(r.Restart, " ") != "sound" {
		t.Errorf("%+v %v", g, r.Restart)
	}
	p.sys.call = "active" // nothing on the phone changes: no reason to wait
	r = p.ask("Dismiss", "good")
	if !r.OK {
		t.Errorf("%+v", r)
	}
	r = p.ask("Check")
	if g = r.addon("good"); g.Step != "" || g.State != "off" || g.Can.Dismiss || r.History[0].Action != "dismiss" {
		t.Errorf("%+v %+v", g, r.History)
	}
	p.refused("notoffered", "Dismiss", "good")
	p.refused("unknown", "Dismiss", "nobody")
}

// When the service does not say when it started, a restart from here counts.
func TestRestartFromHereEndsTheStep(t *testing.T) {
	p := newPhone(t)
	p.f.On([]string{"systemctl", "--user", "show", "screen.service"}, run.Result{Exit: 1})
	if g := p.switchOff().addon("good"); g.Step != "home" || !g.Can.Dismiss {
		t.Errorf("a restart from Settings would not be seen: %+v", g)
	}
	p.f.On([]string{"systemctl", "--user", "restart", "screen.service"}, run.Result{Exit: 1})
	if g := p.done("Restart", "home").addon("good"); g.Step != "home" {
		t.Errorf("it did not restart: %+v", g)
	}
	p.f.On([]string{"systemctl", "--user", "restart", "screen.service"}, run.Result{})
	if g := p.done("Restart", "home").addon("good"); g.Step != "" {
		t.Errorf("%+v", g)
	}
}

func TestSwitchOnAfterTheStateWasLost(t *testing.T) {
	p := newPhone(t)
	p.switchOff()
	lose := func() {
		must(t, os.WriteFile(p.d.StateDir+"/state.json", []byte("{"), 0600))
		p.dr = New(p.d)
	}
	lose()
	r := p.ask("Check")
	if g := r.addon("good"); g.State != "off" || !g.Can.On || g.Can.Off || r.Problems != 0 {
		t.Errorf("its units are off: %+v", g)
	}
	n := len(p.f.Calls)
	p.f.Do([]string{"systemctl", "start"}, func(run.Cmd) run.Result { p.units(running); return run.Result{} })
	p.f.Do([]string{"/usr/bin/good"}, func(run.Cmd) run.Result {
		p.f.On([]string{"/usr/bin/good", "check"}, run.Result{})
		return run.Result{}
	})
	if g := p.done("SwitchOn", "good").addon("good"); g.State != "step" || g.Can.On {
		t.Errorf("%+v", g)
	}
	if got := p.f.Calls[n:]; len(p.f.Seen("systemctl", "enable", "good.service")) != 1 || len(p.f.Seen("systemctl", "--global", "enable", "good-user.service")) != 1 {
		t.Errorf("%v", got)
	}

	// or only a file is still aside
	f := t.TempDir() + "/x.conf"
	must(t, os.WriteFile(f, nil, 0644))
	must(t, p.dr.store.Aside("good", f))
	lose()
	if g := p.ask("Check").addon("good"); g.State != "problem" || g.Reason != "part" || !g.Can.On || !g.Can.Off || g.Can.Repair {
		t.Errorf("%+v", g)
	}
	p.done("SwitchOn", "good")
	if away(f) {
		t.Error("the file is not back")
	}
}

func TestForgetIsLogged(t *testing.T) {
	p := newPhone(t)
	p.ask("Check")
	p.installed(line("good-1-1.noarch"))
	p.ask("Check")
	if r := p.done("Forget", "other"); len(r.History) != 1 || r.History[0].Action != "forget" || r.History[0].Addon != "Another" {
		t.Errorf("%+v", r.History)
	}
	if l := state.Load(p.d.StateDir).History; len(l) != 1 {
		t.Errorf("not on the disk: %+v", l)
	}
}

func TestOffHintIsTrue(t *testing.T) {
	p := newPhone(t)
	if g := p.ask("Check").addon("good"); g.OffHint != "" || g.OffUnits {
		t.Errorf("it puts files back: %+v", g)
	}
	p.write(p.d.Dirs.Desc.Own+"/good.json", `{"format":1,"package":"good","off":{"run":[["/usr/bin/good","restore"]],"hint":"It rests."},"on":{}}`)
	if g := p.ask("Check").addon("good"); g.OffHint != "It rests." || g.OffUnits {
		t.Errorf("its own words: %+v", g)
	}
	p.write(p.d.Dirs.Desc.Own+"/good.json", `{"format":1,"package":"good","off":{},"on":{}}`)
	if g := p.ask("Check").addon("good"); g.OffHint != "" || !g.OffUnits {
		t.Errorf("only units, described: %+v", g)
	}
	must(t, os.Remove(p.d.Dirs.Desc.Own+"/good.json"))
	if g := p.ask("Check").addon("good"); !g.Can.Off || !g.OffUnits {
		t.Errorf("only units, not described: %+v", g)
	}
}

// A private add-on has a line in the registry, too, but no release to see.
func TestFetchFindsNothing(t *testing.T) {
	p := newPhone(t)
	p.ask("Check")
	p.rel.err = fetch.ErrNotThere
	r := p.done("FetchCopy", "good")
	if g := r.addon("good"); r.Result.OK || r.Result.Code != "absent" || g.Copy != "absent" || g.Can.Fetch {
		t.Errorf("%+v %+v", r.Result, g)
	}
}

func TestNotificationGoesWhenNothingIsWrong(t *testing.T) {
	p := newPhone(t)
	n := make(chan uint32, 9)
	p.d.Withdraw = func(u *run.User) { n <- u.UID }
	p.dr = New(p.d)
	p.ask("Status")
	p.f.On([]string{"/usr/bin/good", "check"}, run.Result{Exit: 1})
	p.ask("Check")
	time.Sleep(50 * time.Millisecond)
	if len(n) != 0 {
		t.Error("something is wrong, or nobody has checked")
	}
	p.f.On([]string{"/usr/bin/good", "check"}, run.Result{})
	p.ask("Check")
	select {
	case u := <-n:
		if u != 100000 {
			t.Errorf("as %d", u)
		}
	case <-time.After(5 * time.Second):
		t.Error("it stays")
	}
}

func TestNoAnswerFromThePackageDatabase(t *testing.T) {
	p := newPhone(t)
	p.f.On([]string{"rpm", "-V"}, run.Result{Exit: 1, Out: "error: cannot open Packages database\n"})
	if r := p.ask("Check"); r.OK || r.Error != "check" {
		t.Errorf("%+v", r)
	}
	if _, err := os.Stat(p.d.StateDir + "/fingerprint"); err == nil {
		t.Error("a check that did not work counts as done")
	}
}

func TestHalfAPackageListIsNoAnswer(t *testing.T) {
	p := newPhone(t)
	p.ask("Check")
	p.f.On([]string{"rpm", "-qa"}, run.Result{Exit: 1, Out: "other|3|1|noarch|other-3.src.rpm|oo|o|5\n"})
	if r := p.ask("Check"); r.OK || r.Error != "check" {
		t.Errorf("%+v", r)
	}
	if r := p.ask("Status"); r.addon("good").State != "fine" {
		t.Errorf("%+v", r.addon("good"))
	}
	p.refused("check", "Forget", "good")
}

func TestStatusOrderAndCounts(t *testing.T) {
	l := []AddonView{{Name: "b", State: "fine"}, {Name: "A", State: "fine"}, {Name: "z", State: "problem"}, {Name: "off", State: "off"},
		{Name: "gone", State: "gone"}, {Name: "step", State: "step"}, {Name: "who", State: "unknown"}, {Name: "c", State: "problem"}}
	text := StatusJSON(Status{Addons: l, History: []Done{{}}})
	var keys map[string]json.RawMessage // the app reads them in exactly this spelling
	must(t, json.Unmarshal([]byte(text), &keys))
	for _, k := range []string{"ok", "checked", "why", "os", "count", "problems", "steps", "unknown", "doctor", "stored", "options", "history", "restart", "look_only", "addons"} {
		if keys[k] == nil {
			t.Errorf("no %s in %s", k, text)
		}
	}
	for _, k := range []string{`"id":`, `"state":`, `"reason":`, `"test_build":`, `"can":{"repair":`, `"why":[]`, `"files":[]`, `"when":`, `"action":`} {
		if !strings.Contains(text, k) {
			t.Errorf("no %s in %s", k, text)
		}
	}
	var r reply
	must(t, json.Unmarshal([]byte(text), &r))
	var got []string
	for _, a := range r.Addons {
		got = append(got, a.Name)
	}
	if strings.Join(got, " ") != "c z gone step who off A b" || r.Problems != 3 || r.Steps != 1 || r.Unknown != 1 || r.Count != 8 || !r.OK {
		t.Errorf("%v %+v", got, r)
	}
}

func TestSetOption(t *testing.T) {
	p := newPhone(t)
	r := p.done("SetOption", "check_after_updates", false)
	if r.Options["check_after_updates"] || !r.Options["fetch_copies"] || !state.Quiet(p.d.StateDir) {
		t.Errorf("%+v", r.Options)
	}
}

func startBus(t *testing.T, p *phone, idle time.Duration) (c *dbus.Conn, ended chan error, stop func()) {
	t.Helper()
	join := testbus.Start(t)
	ctx, cancel := context.WithCancel(context.Background())
	srv := join()
	p.d.UIDOf = func(string) (uint32, error) { return user, nil }
	ended = make(chan error, 1)
	go func() { ended <- Serve(ctx, srv, p.d, idle) }()
	c = join()
	for i := 0; i < 200; i++ {
		if ok, _ := (platform.Conn{C: c}).HasOwner(Name); ok {
			return c, ended, cancel
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("the name did not come up")
	return
}

func TestOverTheBus(t *testing.T) {
	p := newPhone(t)
	c, ended, stop := startBus(t, p, time.Minute)
	must(t, c.AddMatchSignal(dbus.WithMatchInterface(Name)))
	sig := make(chan *dbus.Signal, 10)
	c.Signal(sig)
	o := c.Object(Name, Path)
	var s string
	must(t, o.Call(Name+".Check", 0).Store(&s))
	if r := p.read(s); !r.OK || r.Count != 2 {
		t.Errorf("%+v", r)
	}
	must(t, o.Call(Name+".SetOption", 0, "fetch_copies", false).Store(&s))
	select {
	case m := <-sig:
		if m.Name != Name+".Changed" || len(m.Body) != 0 {
			t.Errorf("%+v", m)
		}
	case <-time.After(5 * time.Second):
		t.Error("no signal")
	}
	must(t, o.Call("org.freedesktop.DBus.Introspectable.Introspect", 0).Store(&s))
	for _, w := range []string{`name="Changed"`, `name="SwitchOff"`, `name="Status"`} {
		if !strings.Contains(s, w) {
			t.Errorf("%s is not announced", w)
		}
	}
	if strings.Contains(s, "Ask") || o.Call(Name+".Ask", 0).Err == nil || o.Call(Name+".Repair", 0, "good", "x").Err == nil {
		t.Error("more than the fixed methods")
	}
	stop()
	if err := <-ended; err != nil {
		t.Error(err)
	}
}

func TestUnknownCallerIsDenied(t *testing.T) {
	p := newPhone(t)
	c, _, stop := startBus(t, p, time.Minute)
	defer stop()
	var s string
	must(t, c.Object(Name, Path).Call(Name+".Status", 0).Store(&s))
	p2 := newPhone(t)
	p2.d.UIDOf = func(string) (uint32, error) { return 0, errors.New("the bus does not say") }
	b := bus{New(p2.d)}
	s, _ = b.Status(":1.1")
	if r := p2.read(s); r.Error != "denied" {
		t.Errorf("%+v", r)
	}
}

func TestIdleExit(t *testing.T) {
	p := newPhone(t)
	p.d.Now = time.Now
	c, ended, _ := startBus(t, p, 300*time.Millisecond)
	hold := make(chan struct{})
	p.f.Do([]string{"/usr/bin/good", "restore"}, func(run.Cmd) run.Result { <-hold; return run.Result{} })
	var s string
	must(t, c.Object(Name, Path).Call(Name+".SwitchOff", 0, "good").Store(&s))
	select {
	case <-ended:
		t.Fatal("it left while a job runs")
	case <-time.After(900 * time.Millisecond):
	}
	close(hold)
	select {
	case err := <-ended:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(5 * time.Second):
		t.Error("it stays although nobody asks")
	}
}

func TestStopWaitsForTheStep(t *testing.T) {
	p := newPhone(t)
	c, ended, stop := startBus(t, p, time.Minute)
	hold, in := make(chan struct{}), make(chan struct{})
	p.f.Do([]string{"systemctl", "stop"}, func(run.Cmd) run.Result { close(in); <-hold; return run.Result{} })
	var s string
	must(t, c.Object(Name, Path).Call(Name+".SwitchOff", 0, "good").Store(&s))
	<-in
	stop()
	select {
	case <-ended:
		t.Fatal("it left in the middle of a step")
	case <-time.After(200 * time.Millisecond):
	}
	close(hold)
	<-ended
	if _, ok := state.ReadJob(p.d.StateDir); !ok || len(p.f.Seen("/usr/bin/good", "restore")) != 0 {
		t.Error("the next start must find the unfinished job")
	}
}

func TestOffStaysOffWithAUnitThatCannotBeDisabled(t *testing.T) {
	p := newPhone(t) // one that ends by itself and is linked by its package
	p.f.On([]string{"systemctl", "--user", "show", "good-user.service"},
		run.Result{Out: "UnitFileState=enabled\nActiveState=inactive\nType=simple\nRestart=no\n"})
	p.f.Do([]string{"systemctl", "stop"}, func(run.Cmd) run.Result {
		p.f.On([]string{"systemctl", "show"}, run.Result{Out: stopped})
		return run.Result{}
	})
	p.f.Do([]string{"/usr/bin/good", "restore"}, func(run.Cmd) run.Result {
		p.f.On([]string{"/usr/bin/good", "check"}, run.Result{Exit: 1})
		return run.Result{}
	})
	if g := p.done("SwitchOff", "good").addon("good"); g.State != "off" {
		t.Errorf("%+v", g)
	}
}
