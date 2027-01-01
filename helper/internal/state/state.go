// Package state keeps what the doctor has to remember: one small file for the
// add-ons, one for the job that is running, and the fingerprint of the system
// at the last check. Each is replaced in one step, so an interruption leaves
// either the old or the new content.
package state

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// Copy is a saved package file. Header is the digest the installed package had
// in the database when the file was taken in.
type Copy struct {
	Name, File, SHA256, Header, Version, Release string
	Saved                                        int64
}

// VerRel is the version and release in one.
func (c Copy) VerRel() string { return c.Version + "-" + c.Release }

// UnitWas is how a unit was before it was switched off.
type UnitWas struct {
	Name                  string
	User, Enabled, Active bool
}

// AddonState is what is remembered about one add-on.
type AddonState struct {
	Known        bool
	Name         string   // for when it is no longer installed
	Packages     []string // all that belong to it
	Off          bool
	OffPartly    bool
	UnitsWere    []UnitWas
	Unfit        string // for which system and version a repair did not help
	Step         string // "home" or "sound" still has to restart
	StepMark     string // how that service was when the step came up
	Interrupted  bool
	LastFine     string // version and release that was last seen fine
	LastFineOn   string // and the system it was fine on
	Current      []Copy // the installed version
	Previous     []Copy // the one before
	NoCopy       string // why there is no copy of the installed version
	LastFetchTry int64
}

// Entry is one line of "What was done".
type Entry struct {
	When          int64
	Action, Addon string
	Failed        bool
}

// Options are the two switches of the settings page.
type Options struct{ CheckAfterUpdates, FetchCopies bool }

// State is the whole file.
type State struct {
	Checked     int64
	Why         string // "opened" or "update"
	Fingerprint string
	Addons      map[string]*AddonState
	History     []Entry // newest first
	Options     Options
}

const (
	stateFile = "state.json"
	jobFile   = "job.json"
	printFile = "fingerprint"
	quietFile = "quiet"
	maxLog    = 20
)

// Load reads the state. A missing or damaged file means that nothing is known
// yet.
func Load(dir string) State {
	s := State{Addons: map[string]*AddonState{}, Options: Options{true, true}}
	b, err := os.ReadFile(filepath.Join(dir, stateFile))
	if err != nil {
		return s
	}
	got := s
	got.Addons = nil
	if json.Unmarshal(b, &got) != nil {
		return s
	}
	if got.Addons == nil {
		got.Addons = map[string]*AddonState{}
	}
	for id, a := range got.Addons {
		if a == nil {
			delete(got.Addons, id)
		}
	}
	return got
}

// Save writes the state. Whether checks after updates are off is also shown by
// an empty file everyone can see, because that check runs as the user.
func (s *State) Save(dir string) error {
	b, err := json.MarshalIndent(s, "", " ")
	if err != nil {
		return err
	}
	if err := write(dir, stateFile, b, 0600); err != nil {
		return err
	}
	if !s.Options.CheckAfterUpdates {
		return write(dir, quietFile, nil, 0644)
	}
	return remove(dir, quietFile)
}

// Quiet says whether checks after updates are off.
func Quiet(dir string) bool {
	_, err := os.Lstat(filepath.Join(dir, quietFile))
	return err == nil
}

// Of returns the entry of an add-on, a new one when there is none.
func (s *State) Of(id string) *AddonState {
	a := s.Addons[id]
	if a == nil {
		a = &AddonState{}
		s.Addons[id] = a
	}
	return a
}

// Log adds a line to what was done.
func (s *State) Log(e Entry) {
	s.History = append([]Entry{e}, s.History...)
	s.History = s.History[:min(len(s.History), maxLog)]
}

// WriteFingerprint notes the system of the last check where the user can read it.
func WriteFingerprint(dir, fp string) error { return write(dir, printFile, []byte(fp+"\n"), 0644) }

// ReadFingerprint is the system of the last check, "" when there was none.
func ReadFingerprint(dir string) (string, error) {
	b, err := os.ReadFile(filepath.Join(dir, printFile))
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	return strings.TrimSuffix(string(b), "\n"), err
}

// Job is the change that is running. Units is how the units were before, so
// that they can be put back even when the state was lost.
type Job struct {
	Addon, Action string
	Step          int
	Steps         []string
	Started       int64
	Units         []UnitWas
}

// WriteJob notes the step that comes next.
func WriteJob(dir string, j Job) error {
	b, err := json.Marshal(j)
	if err != nil {
		return err
	}
	return write(dir, jobFile, b, 0600)
}

// ReadJob returns the job that did not finish. A damaged file is one too, only
// nobody knows which.
func ReadJob(dir string) (Job, bool) {
	b, err := os.ReadFile(filepath.Join(dir, jobFile))
	if err != nil {
		return Job{}, false
	}
	var j Job
	if json.Unmarshal(b, &j) != nil {
		return Job{}, true
	}
	return j, true
}

// ClearJob notes that the job has ended.
func ClearJob(dir string) error { return remove(dir, jobFile) }

func remove(dir, name string) error {
	if err := os.Remove(filepath.Join(dir, name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return syncDir(dir)
}

func write(dir, name string, b []byte, mode os.FileMode) error {
	tmp := filepath.Join(dir, name+".new")
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC|syscall.O_NOFOLLOW, mode)
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	err = errors.Join(err, f.Chmod(mode), f.Sync(), f.Close())
	if err == nil {
		err = os.Rename(tmp, filepath.Join(dir, name))
	}
	if err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return syncDir(dir)
}

func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	return errors.Join(d.Sync(), d.Close())
}
