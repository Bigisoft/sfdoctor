package main

import (
	"context"
	"errors"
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
}

func (n *night) run() int {
	return afterBoot(context.Background(), bootDeps{
		ReadFingerprint: func() (string, error) { return n.stored, nil },
		Now:             func() (string, error) { return n.now, nil },
		MarkerExists:    func() bool { return n.marker },
		HomeActive:      func() (bool, error) { return n.up, nil },
		Wait:            func(d time.Duration) { n.waits++; n.waited += d },
		Check:           func() (string, error) { n.checks++; return n.status, n.checkErr },
		Notify:          func(title, body, id string) error { n.notes++; n.title, n.body, n.id = title, body, id; return nil },
		Withdraw:        func() error { n.gone++; return nil },
		Enabled:         func() bool { return !n.off },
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
