// Package desc reads the small files that tell the doctor what the package
// database cannot know about an add-on (format 1, see the design's section 7.3).
// Such a file makes root run programs, so it is read strictly: one wrong field
// and the whole file does not count.
package desc

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"sfdoctor/internal/run"
)

// Source says who supplied a description.
type Source int

const (
	None    Source = iota
	Builtin        // the doctor's own package
	Local          // the phone's owner
	Own            // the add-on's package
)

// Check is one thing to look at, and what puts it right.
type Check struct {
	ID      string     `json:"id"`
	Kind    string     `json:"kind"`
	Run     []string   `json:"run"`
	Files   string     `json:"files"`
	Skip    string     `json:"skip"`
	Select  string     `json:"select"`
	Require string     `json:"require"`
	Problem string     `json:"problem"`
	Unfit   string     `json:"unfit"`
	After   string     `json:"after"`
	Repair  [][]string `json:"repair"`
}

// Switch is what Switch off or Switch on does besides the units.
type Switch struct {
	Run   [][]string `json:"run"`
	Aside []string   `json:"aside"`
	After string     `json:"after"`
	Busy  []string   `json:"busy"`
	Hint  string     `json:"hint"` // for off: what is said under the button
}

// Effects is what a reinstall needs afterwards and when it is refused.
type Effects struct {
	After string   `json:"after"`
	Busy  []string `json:"busy"`
}

// Description is one file.
type Description struct {
	Format    int      `json:"format"`
	Package   string   `json:"package"`
	Name      string   `json:"name"`
	Watch     []string `json:"watch"`
	Claims    []string `json:"claims"`
	Checks    []Check  `json:"checks"`
	Off       *Switch  `json:"off"`
	On        *Switch  `json:"on"`
	Reinstall Effects  `json:"reinstall"`
	Follows   string   `json:"follows"`
}

// ErrNewer is the answer to a format this version does not know; the app has
// a sentence for it.
var ErrNewer = errors.New("newer")

const (
	maxFile  = 64 << 10
	maxText  = 160
	maxName  = 40
	maxWords = 8
	maxRuns  = 8
)

var (
	packageRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.+-]*$`)
	checkIDRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)
)

// Parse reads and checks one description.
func Parse(b []byte) (Description, error) {
	var v struct {
		Format int `json:"format"`
	}
	if err := json.Unmarshal(b, &v); err != nil {
		return Description{}, err
	}
	if v.Format > 1 {
		return Description{}, ErrNewer
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	var d Description
	if err := dec.Decode(&d); err != nil {
		return Description{}, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return Description{}, errors.New("more than one object")
	}
	if err := d.check(); err != nil {
		return Description{}, err
	}
	return d, nil
}

func (d Description) check() error {
	if d.Format != 1 {
		return fmt.Errorf("format %d", d.Format)
	}
	if !packageRe.MatchString(d.Package) {
		return fmt.Errorf("package %q", d.Package)
	}
	if err := text("name", d.Name, maxName); err != nil {
		return err
	}
	if len(d.Watch) > 32 || len(d.Claims) > 32 || len(d.Checks) > 16 {
		return errors.New("too many entries")
	}
	for _, w := range d.Watch {
		if !packageRe.MatchString(w) {
			return fmt.Errorf("watch: %q", w)
		}
	}
	if err := paths("claims", d.Claims); err != nil {
		return err
	}
	ids := map[string]bool{}
	for _, c := range d.Checks {
		if !checkIDRe.MatchString(c.ID) || ids[c.ID] {
			return fmt.Errorf("check id %q", c.ID)
		}
		ids[c.ID] = true
		if err := c.check(); err != nil {
			return fmt.Errorf("check %s: %w", c.ID, err)
		}
	}
	for name, s := range map[string]*Switch{"off": d.Off, "on": d.On} {
		if s == nil {
			continue
		}
		if len(s.Aside) > 16 || (name == "on" && len(s.Aside) > 0) {
			return fmt.Errorf("%s: aside", name)
		}
		if name == "on" && s.Hint != "" {
			return errors.New("on: hint")
		}
		if err := errors.Join(commands(s.Run), paths("aside", s.Aside), after(s.After), busy(s.Busy), text("hint", s.Hint, maxText)); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
	}
	if err := errors.Join(after(d.Reinstall.After), busy(d.Reinstall.Busy)); err != nil {
		return fmt.Errorf("reinstall: %w", err)
	}
	if d.Follows != "" && d.Follows != "sound" {
		return fmt.Errorf("follows %q", d.Follows)
	}
	return nil
}

func (c Check) check() error {
	switch c.Kind {
	case "command":
		if c.Files != "" || c.Skip != "" || c.Select != "" || c.Require != "" {
			return errors.New("a command has no files")
		}
		if err := command(c.Run); err != nil {
			return err
		}
	case "text":
		if len(c.Run) > 0 {
			return errors.New("a text check has no command")
		}
		if !filepath.IsAbs(c.Files) || filepath.Clean(c.Files) != c.Files {
			return fmt.Errorf("files %q", c.Files)
		}
		for _, p := range []string{c.Files, c.Skip} {
			if _, err := filepath.Match(p, "/"); err != nil {
				return err
			}
		}
		for _, e := range []string{c.Select, c.Require} {
			if e == "" {
				return errors.New("an expression is missing")
			}
			if _, err := regexp.Compile(e); err != nil {
				return err
			}
		}
	default:
		return fmt.Errorf("kind %q", c.Kind)
	}
	if c.Problem == "" {
		return errors.New("no problem text")
	}
	return errors.Join(text("problem", c.Problem, maxText), text("unfit", c.Unfit, maxText), after(c.After), commands(c.Repair))
}

func text(what, s string, max int) error {
	if utf8.RuneCountInString(s) > max || !utf8.ValidString(s) || strings.IndexFunc(s, unicode.IsControl) >= 0 {
		return fmt.Errorf("%s: longer than %d characters or not one plain line", what, max)
	}
	return nil
}

func after(s string) error {
	if s != "" && s != "home" && s != "sound" {
		return fmt.Errorf("after %q", s)
	}
	return nil
}

func busy(l []string) error {
	for _, s := range l {
		if !slices.Contains([]string{"recording", "playback", "bluetooth_audio"}, s) {
			return fmt.Errorf("busy %q", s)
		}
	}
	return nil
}

func plainPath(p string) bool {
	return filepath.IsAbs(p) && filepath.Clean(p) == p && p != "/" && !strings.ContainsAny(p, "*?[\\\n")
}

func paths(what string, l []string) error {
	for _, p := range l {
		if !plainPath(p) {
			return fmt.Errorf("%s: %q is not a plain absolute path", what, p)
		}
	}
	return nil
}

func commands(l [][]string) error {
	if len(l) > maxRuns {
		return errors.New("too many commands")
	}
	for _, c := range l {
		if err := command(c); err != nil {
			return err
		}
	}
	return nil
}

func command(argv []string) error {
	if len(argv) == 0 || len(argv) > maxWords || !plainPath(argv[0]) {
		return fmt.Errorf("command %q", argv)
	}
	for _, w := range argv {
		if strings.ContainsRune(w, 0) {
			return errors.New("a command with a zero byte")
		}
	}
	return nil
}

// Dirs are the three folders descriptions come from.
type Dirs struct {
	Own, Local, Builtin string
	Self                string             // the doctor's own package
	Trust               func(string) error // nil: run.Trusted
}

// Load finds the description of a package: its own, else the phone owner's,
// else the built-in one. A file counts only when it belongs to the right
// package. The first that counts decides, also when it is broken: that has to
// be noticed, not papered over.
func Load(d Dirs, pkg string, owner func(path string) (string, error)) (Description, Source, error) {
	if !packageRe.MatchString(pkg) {
		return Description{}, None, fmt.Errorf("package %q", pkg)
	}
	for _, c := range []struct {
		dir, owner string
		s          Source
	}{{d.Own, pkg, Own}, {d.Local, "", Local}, {d.Builtin, d.Self, Builtin}} {
		f := filepath.Join(c.dir, pkg+".json")
		if _, err := os.Lstat(f); err != nil {
			continue
		}
		if o, err := owner(f); err != nil {
			return Description{}, None, err
		} else if o != c.owner {
			continue
		}
		b, err := run.ReadFile(f, maxFile, d.Trust)
		if err != nil {
			return Description{}, None, err
		}
		got, err := Parse(b)
		if err == nil && got.Package != pkg {
			err = fmt.Errorf("it is about the package %q", got.Package)
		}
		if err != nil {
			return Description{}, None, err
		}
		return got, c.s, nil
	}
	return Description{}, None, nil
}
