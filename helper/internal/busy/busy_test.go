package busy

import (
	"context"
	"errors"
	"os"
	"reflect"
	"slices"
	"testing"

	"github.com/godbus/dbus/v5"

	"sfdoctor/internal/platform"
	"sfdoctor/internal/run"
)

type objects = map[dbus.ObjectPath]map[string]map[string]dbus.Variant

// system is a system bus where a service answers, fails or is not there.
type system struct{ answers map[string]interface{} }

var _ platform.Bus = system{}

func (s system) PID(string) (uint32, error) { return 0, errors.New("no") }
func (s system) HasOwner(n string) (bool, error) {
	if s.answers == nil {
		return false, errors.New("no bus")
	}
	_, ok := s.answers[n]
	return ok, nil
}
func (s system) Call(dest, path, method string, out ...interface{}) error {
	switch a := s.answers[dest].(type) {
	case nil:
		return errors.New("nobody there")
	case error:
		return a
	case []string:
		for i := range a {
			*out[i].(*string) = a[i]
		}
	case []dbus.ObjectPath:
		*out[0].(*[]dbus.ObjectPath) = a
	case objects:
		*out[0].(*objects) = a
	}
	return nil
}

// deaf gives no answer to the question whether one name is there.
type deaf struct {
	system
	name string
}

func (d deaf) HasOwner(n string) (bool, error) {
	if n == d.name {
		return false, errors.New("no answer")
	}
	return d.system.HasOwner(n)
}

func file(t *testing.T, name string) run.Result {
	t.Helper()
	b, err := os.ReadFile("../../testdata/pactl/" + name + ".txt")
	if err != nil {
		t.Fatal(err)
	}
	return run.Result{Out: string(b)}
}

func probe(t *testing.T) (Probe, *run.Fake, system) {
	f := &run.Fake{}
	f.On([]string{"pactl", "list", "short", "sinks"}, file(t, "sinks-silent"))
	f.On([]string{"pactl", "list", "source-outputs"}, run.Result{})
	s := system{map[string]interface{}{"call": []string{"none", "normal"}}}
	p := Probe{R: f, Session: &run.User{UID: 7}, System: s, Exists: func(string) bool { return false }}
	p.P.Call.Bus, p.P.Call.Idle, p.P.Call.Path, p.P.Call.Method = "call", "none", "/", "a.b"
	p.P.PackageManager.Bus = "packages"
	p.P.Bluetooth.Bus, p.P.Bluetooth.AudioInterface = "bluetooth", "org.Transport"
	p.P.UpdateMarker = "/marker"
	return p, f, s
}

func want(t *testing.T, what string, p Probe, l ...Reason) {
	t.Helper()
	got := []Reason{}
	for r, on := range p.Now(context.Background()) {
		if on {
			got = append(got, r)
		}
	}
	slices.Sort(got)
	slices.Sort(l)
	if !slices.Equal(got, l) {
		t.Errorf("%s: %v, want %v", what, got, l)
	}
}

func TestQuietPhone(t *testing.T) {
	p, f, _ := probe(t)
	want(t, "quiet", p)
	for _, c := range f.Cmds {
		if c.As != p.Session {
			t.Errorf("%v asked as somebody else", c.Argv)
		}
	}
	if len(f.Seen("pactl", "list", "sink-inputs")) != 0 {
		t.Error("the list of playing streams must never be asked for")
	}
}

func TestSinksRunningMeansPlayback(t *testing.T) {
	p, f, _ := probe(t)
	f.On([]string{"pactl", "list", "short", "sinks"}, file(t, "sinks-playing"))
	want(t, "playing", p, Playback)
}

func TestNoSinksListedMeansUnknown(t *testing.T) {
	p, f, _ := probe(t)
	for _, r := range []run.Result{{}, {Exit: 1, Out: "Connection failure"}, {TimedOut: true}, {Out: "0\tsink\tx\n"}} {
		f.On([]string{"pactl", "list", "short", "sinks"}, r)
		want(t, "no list", p, UnknownSound)
	}
}

func TestCorkedRecordingIsQuiet(t *testing.T) {
	p, f, _ := probe(t)
	f.On([]string{"pactl", "list", "source-outputs"}, file(t, "recording-paused"))
	want(t, "paused", p)
	f.On([]string{"pactl", "list", "source-outputs"}, file(t, "recording"))
	want(t, "recording", p, Recording)
	f.On([]string{"pactl", "list", "source-outputs"}, run.Result{Out: "Source Output #1\n"})
	want(t, "does not say", p, Recording)
	f.On([]string{"pactl", "list", "source-outputs"}, run.Result{Exit: 1})
	want(t, "no answer", p, UnknownSound)
}

func TestNoSessionMeansUnknownSound(t *testing.T) {
	p, f, _ := probe(t)
	p.Session = nil
	want(t, "no session", p, UnknownSound)
	if len(f.Calls) != 0 {
		t.Errorf("%v", f.Calls)
	}
}

func TestCallState(t *testing.T) {
	p, _, s := probe(t)
	s.answers["call"] = []string{"active", "normal"}
	want(t, "in a call", p, Call)
	s.answers["call"] = []string{"ringing", "normal"}
	want(t, "ringing", p, Call)
	s.answers["call"] = errors.New("no answer")
	want(t, "no answer", p, UnknownCall)
	s.answers["call"] = []string{"", ""}
	want(t, "an empty answer", p, UnknownCall)
	p.System = nil
	want(t, "no system bus", p, UnknownCall, Installing, UnknownSound)
}

func TestOtherInstalls(t *testing.T) {
	p, _, s := probe(t)
	s.answers["packages"] = []dbus.ObjectPath{}
	want(t, "package manager idle", p)
	s.answers["packages"] = []dbus.ObjectPath{"/1"}
	want(t, "package manager works", p, Installing)
	s.answers["packages"] = errors.New("no answer")
	want(t, "package manager does not answer", p, Installing)
	p.System = deaf{s, "packages"}
	want(t, "nobody knows whether the package manager is there", p, Installing)
	p.System = s
	delete(s.answers, "packages")
	p.Exists = func(f string) bool { return f == "/marker" }
	want(t, "system update", p, Updating)
}

func TestBluetoothAudio(t *testing.T) {
	p, _, s := probe(t)
	s.answers["bluetooth"] = objects{"/dev": {"org.Device": nil}}
	want(t, "no headphones", p)
	s.answers["bluetooth"] = objects{"/dev": {"org.Device": nil}, "/dev/fd0": {"org.Transport": nil}}
	want(t, "headphones", p, BluetoothAudio)
	s.answers["bluetooth"] = errors.New("no answer")
	want(t, "no answer", p, UnknownSound)
}

func TestCallAlwaysBlocks(t *testing.T) {
	for _, r := range []Reason{Call, UnknownCall} {
		if got := Blocked(map[Reason]bool{r: true}, nil, false); !reflect.DeepEqual(got, []Reason{r}) {
			t.Errorf("%s: %v", r, got)
		}
	}
	got := Blocked(map[Reason]bool{Installing: true, Updating: true, Playback: true, Recording: true}, nil, false)
	if !reflect.DeepEqual(got, []Reason{Installing, Updating}) {
		t.Errorf("%v", got)
	}
}

func TestUnknownBlocksOnlySoundWork(t *testing.T) {
	now := map[Reason]bool{UnknownSound: true, Playback: true}
	if got := Blocked(now, nil, false); len(got) != 0 {
		t.Errorf("%v", got)
	}
	if got := Blocked(now, []string{"playback"}, true); !reflect.DeepEqual(got, []Reason{Playback, UnknownSound}) {
		t.Errorf("%v", got)
	}
	if got := Blocked(now, []string{"recording"}, true); !reflect.DeepEqual(got, []Reason{UnknownSound}) {
		t.Errorf("%v", got)
	}
	if got := Blocked(map[Reason]bool{}, []string{"recording", "playback", "bluetooth_audio"}, true); len(got) != 0 {
		t.Errorf("%v", got)
	}
}
