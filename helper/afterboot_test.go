package main

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

type night struct {
	stored, now     string
	off, marker     bool
	up              bool
	status          string
	checkErr        error
	waits, checks   int
	waited          time.Duration
	title, body, id string
	notes, gone     int
	deaf            int // the home screen takes no notification this many times
}

func (n *night) run() int {
	return afterBoot(context.Background(), bootDeps{
		ReadFingerprint: func() (string, error) { return n.stored, nil },
		Now:             func() (string, error) { return n.now, nil },
		MarkerExists:    func() bool { return n.marker },
		HomeActive:      func() (bool, error) { return n.up, nil },
		Wait:            func(d time.Duration) { n.waits++; n.waited += d },
		Check:           func() (string, error) { n.checks++; return n.status, n.checkErr },
		Notify: func(title, body, id string) error {
			if n.deaf > 0 {
				n.deaf--
				return errors.New("no answer")
			}
			n.notes++
			n.title, n.body, n.id = title, body, id
			return nil
		},
		Withdraw: func() error { n.gone++; return nil },
		Enabled:  func() bool { return !n.off },
	})
}

const (
	fine = `{"ok":true,"problems":0,"addons":[{"id":"a","name":"A","state":"fine"}]}`
	one  = `{"ok":true,"problems":1,"addons":[{"id":"sfbar","name":"Top bar","state":"problem"},{"id":"a","name":"A","state":"step"}]}`
	gone = `{"ok":true,"problems":1,"addons":[{"id":"sfbar","name":"Top bar","state":"gone"}]}`
	many = `{"ok":true,"problems":3,"addons":[{"id":"a","name":"A","state":"problem"},{"id":"b","name":"B","state":"problem"},{"id":"c","name":"C","state":"gone"}]}`
)

func changed(status string) *night { return &night{stored: "1", now: "2", up: true, status: status} }

func (n *night) want(t *testing.T, checks, notes, gone int) {
	t.Helper()
	if s := n.run(); s != 0 || n.checks != checks || n.notes != notes || n.gone != gone {
		t.Errorf("status %d: %+v", s, n)
	}
}

func TestAfterBootEqualFingerprintDoesNothing(t *testing.T) {
	n := changed(one)
	n.stored = "2"
	n.want(t, 0, 0, 0)
	if n.waits != 0 {
		t.Error("it waited")
	}
}

func TestAfterBootHomeNeverUp(t *testing.T) {
	n := changed(one)
	n.up = false
	n.want(t, 0, 0, 0)
	if n.waits != 120 || n.waited != 10*time.Minute {
		t.Errorf("%d waits, %s", n.waits, n.waited)
	}
}

func TestAfterBootSkipsDuringUpdate(t *testing.T) {
	n := changed(one)
	n.marker = true
	n.want(t, 0, 0, 0)
}

func TestAfterBootSwitchOff(t *testing.T) {
	n := changed(one)
	n.off = true
	n.want(t, 0, 0, 0)
}

func TestAfterBootNotifiesOne(t *testing.T) {
	for _, s := range []string{one, gone} {
		n := changed(s)
		n.want(t, 1, 1, 0)
		if n.title != "Top bar needs repair" || n.body != "Sailfish OS was updated. Tap to look." || n.id != "sfbar" {
			t.Errorf("%+v", n)
		}
	}
}

func TestAfterBootNotifiesMany(t *testing.T) {
	n := changed(many)
	n.want(t, 1, 1, 0)
	if n.title != "3 add-ons need repair" || n.id != "" {
		t.Errorf("%+v", n)
	}
}

// The check has already noted the new system: there is no other chance to tell.
func TestAfterBootTellsAgainWhenNobodyListens(t *testing.T) {
	n := changed(one)
	n.deaf = 3
	n.want(t, 1, 1, 0)
	if n.waits != 3 {
		t.Errorf("%d waits", n.waits)
	}
	n = changed(one)
	n.deaf = 1000
	n.want(t, 1, 0, 0)
	if n.waited != 2*time.Minute {
		t.Errorf("it gives up after %s", n.waited)
	}
}

// The helper starts "withdraw" as the user with hardly any environment, and it
// has to find the file the check after an update has written.
func TestNoticeFileNeedsNoEnvironment(t *testing.T) {
	want := noticeFile()
	t.Setenv("HOME", "")
	t.Setenv("XDG_CACHE_HOME", "")
	if got := noticeFile(); got != want || !strings.HasSuffix(got, "/.cache/sfdoctor/notice") {
		t.Errorf("%q, with a full environment %q", got, want)
	}
}

func TestWithdrawNotice(t *testing.T) {
	kept := t.TempDir() + "/notice"
	var closed []uint32
	shut := func(n uint32) error { closed = append(closed, n); return nil }
	if err := withdrawNotice(kept, shut); err != nil || len(closed) != 0 {
		t.Errorf("there is none: %v %v", err, closed)
	}
	if err := os.WriteFile(kept, []byte("7"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := withdrawNotice(kept, shut); err != nil || len(closed) != 1 || closed[0] != 7 {
		t.Errorf("%v %v", err, closed)
	}
	if _, err := os.Stat(kept); err == nil {
		t.Error("it is still noted")
	}
}

func TestAfterBootWithdrawsWhenFine(t *testing.T) { changed(fine).want(t, 1, 0, 1) }

func TestAfterBootFirstTimeSaysNothing(t *testing.T) {
	n := changed(one) // right after the install nothing was updated
	n.stored = ""
	n.want(t, 1, 0, 0)
}

func TestAfterBootWithoutAnAnswer(t *testing.T) {
	n := changed("")
	n.checkErr = errors.New("no answer")
	n.want(t, 1, 0, 0)
	changed(`{"ok":false,"error":"busy"}`).want(t, 1, 0, 0)
	changed(`nonsense`).want(t, 1, 0, 0)
}
