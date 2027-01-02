package state

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func sample() State {
	s := Load("/no/such/folder")
	s.Checked, s.Fingerprint = 5, "1|a"
	s.Addons["a"] = &AddonState{Known: true, Name: "Ay", Off: true, UnitsWere: []UnitWas{{Name: "a.service", Enabled: true}},
		Current: []Copy{{Name: "a", File: "x.rpm", SHA256: "aa", Version: "1", Release: "1"}}}
	return s
}

func TestStateRoundTrip(t *testing.T) {
	d, s := t.TempDir(), sample()
	if err := s.Save(d); err != nil {
		t.Fatal(err)
	}
	if got := Load(d); !reflect.DeepEqual(got, s) {
		t.Errorf("%+v\n%+v", got, s)
	}
}

func TestSaveIsAtomic(t *testing.T) {
	d, s := t.TempDir(), sample()
	if err := s.Save(d); err != nil {
		t.Fatal(err)
	}
	// nothing new can be written
	if err := os.MkdirAll(filepath.Join(d, "state.json.new", "x"), 0755); err != nil {
		t.Fatal(err)
	}
	s.Checked = 99
	if err := s.Save(d); err == nil {
		t.Error("no error")
	}
	if got := Load(d); got.Checked != 5 || !got.Addons["a"].Off {
		t.Errorf("the first content is gone: %+v", got)
	}
}

func TestLoadDamagedGivesDefaults(t *testing.T) {
	for _, text := range []string{`{"Addons":`, "", "[]", `{"Addons":{"a":null}}`, "\x00\x00\x00"} {
		d := t.TempDir()
		if err := os.WriteFile(filepath.Join(d, "state.json"), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
		s := Load(d)
		if len(s.Addons) != 0 || s.Addons == nil || !s.Options.CheckAfterUpdates || !s.Options.FetchCopies {
			t.Errorf("%q: %+v", text, s)
		}
	}
	if s := Load(t.TempDir()); s.Addons == nil || !s.Options.FetchCopies {
		t.Errorf("nothing there: %+v", s)
	}
}

func TestHistoryKeepsTwenty(t *testing.T) {
	s := Load(t.TempDir())
	for i := 1; i <= 25; i++ {
		s.Log(Entry{When: int64(i), Action: "repair", Addon: fmt.Sprint(i)})
	}
	if len(s.History) != 20 || s.History[0].When != 25 || s.History[19].When != 6 {
		t.Errorf("%+v", s.History)
	}
}

func TestJobRoundTrip(t *testing.T) {
	d := t.TempDir()
	if _, ok := ReadJob(d); ok {
		t.Error("a job without a file")
	}
	j := Job{Addon: "a", Action: "off", Step: 1, Steps: []string{"unit-off", "run"}, Started: 7, Units: []UnitWas{{Name: "a.service", Active: true}}}
	if err := WriteJob(d, j); err != nil {
		t.Fatal(err)
	}
	if got, ok := ReadJob(d); !ok || !reflect.DeepEqual(got, j) {
		t.Errorf("%+v %v", got, ok)
	}
	if err := ClearJob(d); err != nil {
		t.Fatal(err)
	}
	if _, ok := ReadJob(d); ok {
		t.Error("still there")
	}
	if err := ClearJob(d); err != nil {
		t.Errorf("nothing to clear is fine: %v", err)
	}
	// a damaged one still says that something was interrupted
	if err := os.WriteFile(filepath.Join(d, "job.json"), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if j, ok := ReadJob(d); !ok || j.Addon != "" {
		t.Errorf("damaged: %+v %v", j, ok)
	}
}

func mode(t *testing.T, f string) os.FileMode {
	t.Helper()
	st, err := os.Stat(f)
	if err != nil {
		t.Fatal(err)
	}
	return st.Mode().Perm()
}

func TestStateFileIsPrivate(t *testing.T) {
	d, s := t.TempDir(), sample()
	if err := s.Save(d); err != nil {
		t.Fatal(err)
	}
	if m := mode(t, d+"/state.json"); m != 0600 {
		t.Errorf("%o", m)
	}
	if err := WriteJob(d, Job{}); err != nil || mode(t, d+"/job.json") != 0600 {
		t.Errorf("job: %v", err)
	}
}

func TestFingerprintIsReadable(t *testing.T) {
	d := t.TempDir()
	if err := WriteFingerprint(d, "5.2|a"); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(d + "/fingerprint"); err != nil || string(b) != "5.2|a\n" || mode(t, d+"/fingerprint") != 0644 {
		t.Errorf("%q %v", b, err)
	}
}

// after-boot runs as the user and cannot read the state.
func TestQuietIsVisibleToTheUser(t *testing.T) {
	d, s := t.TempDir(), sample()
	quiet := func() bool { _, err := os.Stat(d + "/quiet"); return err == nil }
	s.Options.CheckAfterUpdates = false
	if err := s.Save(d); err != nil || !quiet() {
		t.Errorf("off: %v", err)
	}
	s.Options.CheckAfterUpdates = true
	if err := s.Save(d); err != nil || quiet() {
		t.Errorf("on: %v", err)
	}
}

func TestReadFingerprint(t *testing.T) {
	dir := t.TempDir()
	if s, err := ReadFingerprint(dir); err != nil || s != "" {
		t.Errorf("never checked: %q %v", s, err)
	}
	if err := WriteFingerprint(dir, "5.2|a=1-1@5"); err != nil {
		t.Fatal(err)
	}
	if s, err := ReadFingerprint(dir); err != nil || s != "5.2|a=1-1@5" {
		t.Errorf("%q %v", s, err)
	}
}
