package api

import (
	"context"
	"os"
	"testing"
	"time"

	"sfdoctor/internal/run"
	"sfdoctor/internal/state"
)

func away(p string) bool { _, err := os.Lstat(p); return os.IsNotExist(err) }

func TestLeaveSwitchesEverythingOn(t *testing.T) {
	p := newPhone(t)
	p.switchOff()
	p.sys.call = "active" // nothing holds it up: there will be no other chance
	n := len(p.f.Calls)
	if !New(p.d).Leave(context.Background()) {
		t.Error("it says that something is left")
	}
	on, applied := 0, 0
	for _, c := range p.f.Calls[n:] {
		if c[0] == "systemctl" && (c[1] == "enable" || c[2] == "enable") {
			on++
		}
		if c[0] == "/usr/bin/good" && len(c) == 1 {
			applied++
		}
	}
	if on != 2 || applied != 1 {
		t.Errorf("%v", p.f.Calls[n:])
	}
	if !away(p.d.StoreRoot) || !away(p.d.StateDir+"/state.json") || !away(p.d.StateDir+"/fingerprint") {
		t.Error("its files are still there")
	}
	if away(p.d.StateDir) {
		t.Error("the folder belongs to the package, which takes it away itself")
	}
}

func TestLeaveWithNothingToDo(t *testing.T) {
	p := newPhone(t)
	if !p.dr.Leave(context.Background()) || p.changes() != 0 || !away(p.d.StoreRoot) {
		t.Errorf("%v", p.f.Calls)
	}
}

func TestLeaveAfterAnInterruption(t *testing.T) {
	p := newPhone(t)
	must(t, state.WriteJob(p.d.StateDir, state.Job{Addon: "good", Action: "off",
		Units: []state.UnitWas{{Name: "good.service", Enabled: true, Active: true}}}))
	if !p.dr.Leave(context.Background()) || len(p.f.Seen("systemctl", "enable", "good.service")) != 1 {
		t.Errorf("%v", p.f.Calls)
	}
}

func TestLeavePutsAsideFilesBack(t *testing.T) {
	for _, gone := range []bool{false, true} {
		p := newPhone(t)
		dir := t.TempDir() + "/d"
		p.write(dir+"/x.conf", "x")
		p.switchOff()
		p.dr.mu.Lock()
		must(t, p.dr.store.Aside("good", dir+"/x.conf"))
		p.dr.mu.Unlock()
		must(t, os.WriteFile(p.d.StateDir+"/state.json", []byte("{"), 0600)) // it no longer knows
		if gone {
			must(t, os.Remove(dir)) // there is no place to put it
		}
		clean := New(p.d).Leave(context.Background())
		if clean == gone || away(dir+"/x.conf") != gone || away(p.d.StoreRoot) == gone {
			t.Errorf("no place %v: clean %v, file away %v, store away %v", gone, clean, away(dir+"/x.conf"), away(p.d.StoreRoot))
		}
	}
}

func TestLeaveWithoutThePackageDatabase(t *testing.T) {
	p := newPhone(t)
	p.switchOff()
	p.f.On([]string{"rpm"}, run.Result{Exit: 1, Out: "error: database is locked"})
	p.f.On([]string{"rpm", "-qa"}, run.Result{Exit: 1, Out: "error: database is locked"})
	New(p.d).Leave(context.Background())
	if len(p.f.Seen("systemctl", "enable", "good.service")) != 1 || len(p.f.Seen("systemctl", "start", "good.service")) != 1 {
		t.Errorf("%v", p.f.Calls)
	}
}

func TestLeaveGivesUpInTime(t *testing.T) {
	p := newPhone(t)
	p.switchOff()
	hold := make(chan struct{})
	defer close(hold)
	p.f.Do([]string{"systemctl", "enable"}, func(run.Cmd) run.Result { <-hold; return run.Result{} })
	c, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	began := time.Now()
	if New(p.d).Leave(c) || time.Since(began) > 3*time.Second {
		t.Errorf("after %s", time.Since(began))
	}
	if away(p.d.StoreRoot) {
		t.Error("the store went while a step runs")
	}
}
