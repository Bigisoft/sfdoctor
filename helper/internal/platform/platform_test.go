package platform

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/godbus/dbus/v5"

	"sfdoctor/internal/rpmq"
	"sfdoctor/internal/run"
	"sfdoctor/internal/testbus"
)

const passwd = "root:x:0:0:root:/root:/bin/sh\ndefaultuser:x:100000:100000::/home/defaultuser:/bin/sh\nguest:x:100001:100001::/home/guest:/bin/sh\n"

func TestSessionUserPicksSeat0Only(t *testing.T) {
	u, err := SessionUser("  c1 100000 defaultuser seat0 tty1\n c2 100001 guest\n c4 100000 defaultuser seat0 tty2\n 3 0 root seat0\n", passwd, 100000)
	if err != nil || *u != (run.User{UID: 100000, GID: 100000, Name: "defaultuser", Runtime: "/run/user/100000"}) {
		t.Errorf("%+v %v", u, err)
	}
	for _, out := range []string{"", "c1 100000 defaultuser\n", "c1 1000 somebody seat0\n", "c1 100005 unknown seat0\n", "c1 100000 other seat0\n"} {
		if u, err := SessionUser(out, passwd, 100000); err == nil {
			t.Errorf("%q gave %+v", out, u)
		}
	}
}

func TestFirstUser(t *testing.T) {
	older := "nemo:x:1000:1000::/home/nemo:/bin/sh\n"
	if u, err := SessionUser("c1 1000 nemo seat0\n", older, 1000); err != nil || u.UID != 1000 {
		t.Errorf("%+v %v", u, err)
	}
	if u, err := SessionUser("c1 999 nemo seat0\n", "nemo:x:999:999::/:/bin/sh\n", 1000); err == nil {
		t.Errorf("a system user: %+v", u)
	}
	for text, want := range map[string]uint32{
		"# x\nUID_MIN\t\t 100000\nUID_MAX 200000\n": 100000,
		"UID_MIN 1000\n":        1000,
		"#UID_MIN 1000\n":       100000, // not said
		"SYS_UID_MIN 1000\n":    100000,
		"":                      100000,
		"UID_MIN 0\n":           100000, // never root and the system's own users
		"UID_MIN 999\n":         100000,
		"UID_MIN x\n":           100000,
		"UID_MIN -5\n":          100000,
		"UID_MIN 99999999999\n": 100000,
	} {
		if got := FirstUser(text); got != want {
			t.Errorf("%q: %d, want %d", text, got, want)
		}
	}
}

func TestSessionUserRefusesTwo(t *testing.T) {
	if u, err := SessionUser("c1 100000 defaultuser seat0\nc2 100001 guest seat0\n", passwd, 100000); err == nil {
		t.Errorf("%+v", u)
	}
}

const (
	homeGroup  = "2:cpu:/\n1:name=systemd:/user.slice/user-100000.slice/user@100000.service/lipstick.service\n"
	soundGroup = "1:name=systemd:/user.slice/user-100000.slice/user@100000.service/pulseaudio.service\n"
	newGroup   = "0::/user.slice/user-100000.slice/user@100000.service/app.slice/lipstick.service\n"
)

func TestUnitOfPID(t *testing.T) {
	for in, want := range map[string]string{
		homeGroup: "lipstick.service", soundGroup: "pulseaudio.service", newGroup: "lipstick.service",
		// the user's whole manager must never come out of this
		"1:name=systemd:/user.slice/user-100000.slice/user@100000.service/init.scope\n": "",
		"1:name=systemd:/user.slice/user-100000.slice/user@100000.service\n":            "",
		"1:name=systemd:/system.slice/sfeq.service\n":                                   "",
		"1:name=systemd:/user.slice/user-100000.slice/session-c1.scope\n":               "",
		"1:name=systemd:/user.slice/user@1.service/-x.service\n":                        "",
		"": "",
	} {
		got, err := UnitOfPID(in)
		if got != want || (err == nil) != (want != "") {
			t.Errorf("%q: %q %v", in, got, err)
		}
	}
}

type fakeBus struct {
	pid map[string]uint32
}

func (f fakeBus) PID(n string) (uint32, error) {
	if p, ok := f.pid[n]; ok {
		return p, nil
	}
	return 0, errors.New("no owner")
}
func (f fakeBus) HasOwner(n string) (bool, error)                          { _, ok := f.pid[n]; return ok, nil }
func (f fakeBus) Call(dest, path, method string, out ...interface{}) error { return errors.New("no") }

func group(m map[uint32]string) func(uint32) (string, error) {
	return func(p uint32) (string, error) {
		if s, ok := m[p]; ok {
			return s, nil
		}
		return "", os.ErrNotExist
	}
}

func TestHomeUnit(t *testing.T) {
	p := Platform{HomeBusName: "org.home"}
	u, err := p.HomeUnit(fakeBus{map[string]uint32{"org.home": 7}}, group(map[uint32]string{7: homeGroup}))
	if err != nil || u != "lipstick.service" {
		t.Errorf("%q %v", u, err)
	}
}

func TestHomeUnitFailsClosed(t *testing.T) {
	for name, c := range map[string]struct {
		p Platform
		b Bus
		g map[uint32]string
	}{
		"no owner":   {Platform{HomeBusName: "org.home"}, fakeBus{}, nil},
		"no process": {Platform{HomeBusName: "org.home"}, fakeBus{map[string]uint32{"org.home": 7}}, nil},
		"no service": {Platform{HomeBusName: "org.home"}, fakeBus{map[string]uint32{"org.home": 7}}, map[uint32]string{7: "1:name=systemd:/"}},
		"no name":    {Platform{}, fakeBus{map[string]uint32{"": 7}}, map[uint32]string{7: homeGroup}},
		"no bus":     {Platform{HomeBusName: "org.home"}, nil, nil},
	} {
		if u, err := c.p.HomeUnit(c.b, group(c.g)); err == nil || u != "" {
			t.Errorf("%s: %q", name, u)
		}
	}
}

func TestSoundUnit(t *testing.T) {
	p := Platform{SoundSocket: "pulse/native"}
	u := &run.User{Runtime: "/run/user/5"}
	g := group(map[uint32]string{7: soundGroup, 1: "1:name=systemd:/user.slice/user-100000.slice/user@100000.service/init.scope\n", 9: homeGroup})
	holders := func(l ...uint32) func(string) ([]uint32, error) {
		return func(s string) ([]uint32, error) {
			if s != "/run/user/5/pulse/native" {
				t.Errorf("asked for %s", s)
			}
			return l, nil
		}
	}
	if got, err := p.SoundUnit(u, holders(1, 7, 7), g); err != nil || got != "pulseaudio.service" {
		t.Errorf("with systemd holding it too: %q %v", got, err)
	}
	for _, l := range [][]uint32{{}, {1}, {7, 9}, {44}} {
		if got, err := p.SoundUnit(u, holders(l...), g); err == nil {
			t.Errorf("%v: %q", l, got)
		}
	}
	if _, err := p.SoundUnit(nil, holders(7), g); err == nil {
		t.Error("without a session")
	}
}

func TestSocketHolders(t *testing.T) {
	s := filepath.Join(t.TempDir(), "sock")
	l, err := net.Listen("unix", s)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	got, err := SocketHolders(s)
	if err != nil || !reflect.DeepEqual(got, []uint32{uint32(os.Getpid())}) {
		t.Errorf("%v %v, we are %d", got, err, os.Getpid())
	}
	if got, err := SocketHolders(s + "x"); err == nil {
		t.Errorf("nobody has it: %v", got)
	}
}

func TestStartMark(t *testing.T) {
	f, u := &run.Fake{}, &run.User{UID: 5}
	mark := func(out string, exit int) string {
		f.On([]string{"systemctl", "--user", "show", "a.service"}, run.Result{Out: out, Exit: exit})
		m, err := StartMark(context.Background(), f, u, "a.service")
		if (err == nil) != (m != "") {
			t.Errorf("%q: %q %v", out, m, err)
		}
		return m
	}
	if m := mark("InvocationID=abc\nActiveEnterTimestampMonotonic=12\n", 0); m != "abc" {
		t.Errorf("%q", m)
	}
	if m := mark("InvocationID=\nActiveEnterTimestampMonotonic=12\n", 0); m != "12" {
		t.Errorf("%q", m)
	}
	if m := mark("InvocationID=\nActiveEnterTimestampMonotonic=0\n", 0); m != "" {
		t.Errorf("never started: %q", m)
	}
	mark("x", 1)
	if f.Cmds[0].As != u {
		t.Error("asked as somebody else")
	}
}

func TestFingerprintStable(t *testing.T) {
	a := rpmq.Pkg{Name: "a", Version: "1", Release: "2", InstallTime: 10}
	b := rpmq.Pkg{Name: "b", Version: "3", Release: "4", InstallTime: 20}
	f := Fingerprint("5.2.0.23", []rpmq.Pkg{b, a})
	if f != "5.2.0.23|a=1-2@10|b=3-4@20" || f != Fingerprint("5.2.0.23", []rpmq.Pkg{a, b, a}) {
		t.Errorf("%q", f)
	}
	b.InstallTime++
	if f == Fingerprint("5.2.0.23", []rpmq.Pkg{b, a}) || f == Fingerprint("5.2.0.24", []rpmq.Pkg{b, a}) {
		t.Error("a change does not show")
	}
}

func TestOSVersion(t *testing.T) {
	for in, want := range map[string]string{"NAME=x\nVERSION_ID=5.2.0.23\n": "5.2.0.23", "VERSION_ID=\"5.2\"\n": "5.2", "NAME=x": "", "VERSION_ID=a b|c\n": ""} {
		if got := OSVersion(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
}

func TestPlatformFileParses(t *testing.T) {
	trust := func(string) error { return nil }
	p, err := Load("../../../data/platform.json", trust)
	if err != nil {
		t.Fatal(err)
	}
	var walk func(name string, v reflect.Value)
	walk = func(name string, v reflect.Value) {
		if v.Kind() == reflect.Struct {
			for i := 0; i < v.NumField(); i++ {
				walk(name+"."+v.Type().Field(i).Name, v.Field(i))
			}
		} else if v.Len() == 0 {
			t.Errorf("%s is empty", name)
		}
	}
	walk("platform", reflect.ValueOf(p))
	f := filepath.Join(t.TempDir(), "p.json")
	for _, bad := range []string{"{", `{"unknown":1}`, `{"sound_followers":["../x.service"]}`, `{"sound_followers":["reboot.target"]}`, `{"sound_socket":"/abs"}`, `{"download_hosts":["a/b"]}`} {
		if err := os.WriteFile(f, []byte(bad), 0644); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(f, trust); err == nil {
			t.Errorf("%s accepted", bad)
		}
	}
}

type state struct{}

func (state) Get() (string, string, *dbus.Error) { return "none", "normal", nil }

func TestConnAsksARealBus(t *testing.T) {
	join := testbus.Start(t)
	srv := join()
	if err := srv.Export(state{}, "/s", "org.test"); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.RequestName("org.test", dbus.NameFlagDoNotQueue); err != nil {
		t.Fatal(err)
	}
	c := Conn{join()}
	if p, err := c.PID("org.test"); err != nil || p != uint32(os.Getpid()) {
		t.Errorf("%d %v", p, err)
	}
	if ok, err := c.HasOwner("org.test"); err != nil || !ok {
		t.Error(ok, err)
	}
	if ok, err := c.HasOwner("org.nobody"); err != nil || ok {
		t.Error(ok, err)
	}
	if u, err := c.UID("org.test"); err != nil || u != uint32(os.Getuid()) {
		t.Error(u, err)
	}
	var a, b string
	if err := c.Call("org.test", "/s", "org.test.Get", &a, &b); err != nil || a != "none" || b != "normal" {
		t.Error(a, b, err)
	}
	if err := c.Call("org.nobody", "/s", "org.test.Get", &a); err == nil {
		t.Error("a call to nobody")
	}
}
