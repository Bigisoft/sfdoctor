// Package busy tells whether this is a bad moment for a change: a call,
// recording, music, Bluetooth headphones, or something else being installed.
// What cannot be read counts as busy: an unknown call state like a call, for
// everything, and an unknown sound state for everything that touches sound.
package busy

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"

	"sfdoctor/internal/platform"
	"sfdoctor/internal/run"
)

// Reason is why something is refused right now.
type Reason string

const (
	Call           Reason = "call"
	Recording      Reason = "recording"
	Playback       Reason = "playback"
	BluetoothAudio Reason = "bluetooth_audio"
	UnknownSound   Reason = "unknown_sound"
	UnknownCall    Reason = "unknown_call"
	Installing     Reason = "installing"
	Updating       Reason = "updating"
)

// Probe asks the phone.
type Probe struct {
	R       run.Runner
	Session *run.User
	System  platform.Bus // nil: no system bus
	P       platform.Platform
	Exists  func(string) bool
}

// Now says what goes on at this moment.
func (p Probe) Now(ctx context.Context) map[Reason]bool {
	now := map[Reason]bool{}
	if p.P.UpdateMarker != "" && p.Exists(p.P.UpdateMarker) {
		now[Updating] = true
	}
	p.sound(ctx, now)
	if p.System == nil {
		now[UnknownSound], now[UnknownCall], now[Installing] = true, true, true
		return now
	}
	var state, kind string
	c := p.P.Call
	if err := p.System.Call(c.Bus, c.Path, c.Method, &state, &kind); err != nil || state == "" {
		now[UnknownCall] = true
	} else if state != c.Idle {
		now[Call] = true
	}
	// the package manager is asked only when it runs already
	m := p.P.PackageManager
	if up, err := p.System.HasOwner(m.Bus); err != nil {
		now[Installing] = true
	} else if up {
		var jobs []dbus.ObjectPath
		if err := p.System.Call(m.Bus, m.Path, m.Method, &jobs); err != nil || len(jobs) > 0 {
			now[Installing] = true
		}
	}
	b := p.P.Bluetooth
	if up, err := p.System.HasOwner(b.Bus); err != nil {
		now[UnknownSound] = true
	} else if up {
		var all map[dbus.ObjectPath]map[string]map[string]dbus.Variant
		if err := p.System.Call(b.Bus, b.Path, b.Method, &all); err != nil {
			now[UnknownSound] = true
		}
		for _, o := range all {
			if _, ok := o[b.AudioInterface]; ok {
				now[BluetoothAudio] = true
			}
		}
	}
	return now
}

// sound asks the sound service for its outputs and for who records. The list
// of playing streams is never asked for: that question can bring down a sound
// service that is already in trouble.
func (p Probe) sound(ctx context.Context, now map[Reason]bool) {
	if p.Session == nil {
		now[UnknownSound] = true
		return
	}
	ask := func(args ...string) (string, bool) {
		r, err := p.R.Run(ctx, run.Cmd{Argv: append([]string{"pactl", "list"}, args...), As: p.Session,
			Timeout: 10 * time.Second, MaxOut: 1 << 20})
		if err != nil || r.Exit != 0 || r.TimedOut {
			now[UnknownSound] = true
			return "", false
		}
		return r.Out, true
	}
	if out, ok := ask("short", "sinks"); ok {
		seen := 0
		for _, l := range strings.Split(out, "\n") {
			f := strings.Split(l, "\t")
			if len(f) < 5 {
				continue
			}
			seen++
			if strings.TrimSpace(f[len(f)-1]) == "RUNNING" {
				now[Playback] = true
			}
		}
		if seen == 0 { // there is always one: this is no answer
			now[UnknownSound] = true
		}
	}
	if out, ok := ask("source-outputs"); ok {
		for _, block := range strings.Split(out, "Source Output #")[1:] {
			if !strings.Contains(block, "Corked: yes") {
				now[Recording] = true
			}
		}
	}
}

// Blocked lists what forbids an action. A call, or not knowing whether there is
// one, and other installs always do;
// rules are the moments the add-on itself names.
func Blocked(now map[Reason]bool, rules []string, touchesSound bool) []Reason {
	var l []Reason
	for _, r := range []Reason{Call, UnknownCall, Installing, Updating, Recording, Playback, BluetoothAudio, UnknownSound} {
		always := r == Call || r == UnknownCall || r == Installing || r == Updating
		if now[r] && (always || (r == UnknownSound && touchesSound) || slices.Contains(rules, string(r))) {
			l = append(l, r)
		}
	}
	return l
}
