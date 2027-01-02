package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"sfdoctor/internal/desc"
	"sfdoctor/internal/platform"
)

func builtins(t *testing.T) map[string]desc.Description {
	t.Helper()
	files, _ := filepath.Glob("../data/builtin.d/*")
	got := map[string]desc.Description{}
	for _, f := range files {
		name, ok := strings.CutSuffix(filepath.Base(f), ".json")
		b, err := os.ReadFile(f)
		if err != nil || !ok {
			t.Fatal(f, err)
		}
		d, err := desc.Parse(b)
		if err != nil {
			t.Errorf("%s: %v", f, err)
		}
		if d.Package != name {
			t.Errorf("%s is about %q", f, d.Package)
		}
		got[name] = d
	}
	return got
}

func TestBuiltinsParse(t *testing.T) { builtins(t) }

func TestBuiltinCount(t *testing.T) {
	if n := len(builtins(t)); n != 10 {
		t.Errorf("%d files", n)
	}
}

// Every program a description may start, with the arguments it knows. All
// other paths and words are typing mistakes.
var programs = map[string][]string{
	"/usr/sbin/sfbar-apply":                      {"", "check", "restore"}, // the only one outside a folder of its package
	"/usr/libexec/sfmenu/sfmenu-apply":           {"apply", "check", "restore"},
	"/usr/libexec/sfvolume/sfvolume-tables":      {"apply", "restore"},
	"/usr/libexec/sfvolume/sfvolume-ringtone":    {"apply", "check", "restore"},
	"/usr/libexec/sfeq/sfeq-session":             {"start", "stop"},
	"/usr/libexec/sfpulse/sfpulse-settings-page": {"apply", "restore"},
	"/usr/bin/sftorch":                           {"restore"},
}

func TestBuiltinProgramsLiveInTheirPackagePaths(t *testing.T) {
	used := map[string]bool{}
	for name, d := range builtins(t) {
		var l [][]string
		for _, c := range d.Checks {
			l = append(l, c.Repair...)
			if c.Kind == "command" {
				l = append(l, c.Run)
			}
		}
		for _, s := range []*desc.Switch{d.Off, d.On} {
			if s != nil {
				l = append(l, s.Run...)
			}
		}
		for _, argv := range l {
			arg := strings.Join(argv[1:], " ")
			if !strings.Contains(argv[0], name) || !slices.Contains(programs[argv[0]], arg) {
				t.Errorf("%s: %v", name, argv)
			}
			used[argv[0]+" "+arg] = true
		}
	}
	for p, args := range programs {
		for _, a := range args {
			if !used[p+" "+a] {
				t.Errorf("nobody uses %s %s", p, a)
			}
		}
	}
}

func TestBuiltinRules(t *testing.T) {
	all := builtins(t)
	sound := []string{"recording", "playback", "bluetooth_audio"}
	eq := all["sfeq"]
	if eq.Off == nil || eq.On == nil || len(eq.Off.Aside) != 0 || eq.Follows != "sound" || !slices.Equal(eq.Off.Busy, sound) ||
		!slices.Equal(eq.On.Busy, sound) || !slices.Equal(eq.Reinstall.Busy, sound) {
		t.Errorf("the equalizer: %+v", eq)
	}
	if eq.Off != nil && (eq.Off.Hint == "" || strings.Contains(eq.Off.Hint, "Jolla")) { // its files stay where they are
		t.Errorf("the equalizer's hint: %q", eq.Off.Hint)
	}
	if k, ok := all["parrotfish-keyboard"]; !ok || k.Off != nil || k.On != nil {
		t.Errorf("the keyboard cannot be switched off from here: %+v", k)
	}
	for name, d := range all {
		if name != "parrotfish-keyboard" && (d.Off == nil || d.On == nil) {
			t.Errorf("%s cannot be switched off", name)
		}
	}
}

func TestPlatformFile(t *testing.T) {
	p, err := platform.Load("../data/platform.json", func(string) error { return nil })
	if err != nil || p.HomeBusName == "" || p.SoundSocket == "" || p.Call.Bus == "" || p.Call.Idle == "" || p.OSRelease == "" ||
		p.UpdateMarker == "" || p.PackageManager.Bus == "" || p.Bluetooth.AudioInterface == "" || p.Network.FreeType == "" || len(p.DownloadHosts) == 0 {
		t.Errorf("%+v %v", p, err)
	}
}
