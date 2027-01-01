package desc

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const example = `{
  "format": 1,
  "package": "sfbar",
  "name": "Top bar",
  "watch": ["lipstick-jolla-home-qt5"],
  "claims": [],
  "checks": [
    {
      "id": "patch",
      "kind": "command",
      "run": ["/usr/sbin/sfbar-apply", "check"],
      "problem": "The bar is missing from the home screen.",
      "repair": [["/usr/sbin/sfbar-apply"]],
      "after": "home",
      "unfit": "The bar does not fit this home screen version."
    }
  ],
  "off": { "run": [["/usr/sbin/sfbar-apply", "restore"]], "aside": [], "after": "home", "busy": [] },
  "on":  { "run": [["/usr/sbin/sfbar-apply"]], "after": "home", "busy": [] },
  "reinstall": { "after": "home", "busy": [] },
  "follows": ""
}`

func TestParseExampleFromSpec(t *testing.T) {
	d, err := Parse([]byte(example))
	if err != nil {
		t.Fatal(err)
	}
	if d.Checks[0].Repair[0][0] != "/usr/sbin/sfbar-apply" || d.Off == nil || d.Off.Run[0][1] != "restore" ||
		d.On.After != "home" || d.Reinstall.After != "home" || d.Name != "Top bar" {
		t.Fatalf("%+v", d)
	}
}

func TestParseRejects(t *testing.T) {
	sub := func(old, new string) string {
		t.Helper()
		if !strings.Contains(example, old) {
			t.Fatalf("%q is not in the example", old)
		}
		return strings.Replace(example, old, new, 1)
	}
	text := `"problem": "The bar is missing from the home screen."`
	for name, in := range map[string]string{
		"unknown field":        sub(`"follows": ""`, `"follows": "", "shell": "x"`),
		"unknown field inside": sub(`"kind": "command",`, `"kind": "command", "as": "root",`),
		"relative program":     sub(`"run": ["/usr/sbin/sfbar-apply", "check"]`, `"run": ["sfbar-apply", "check"]`),
		"unclean program":      sub(`"run": ["/usr/sbin/sfbar-apply", "check"]`, `"run": ["/usr/sbin/../bin/sh"]`),
		"relative repair":      sub(`[["/usr/sbin/sfbar-apply"]]`, `[["sfbar-apply"]]`),
		"empty repair command": sub(`[["/usr/sbin/sfbar-apply"]]`, `[[]]`),
		"nine words":           sub(`"check"]`, `"1","2","3","4","5","6","7","8"]`),
		"no program":           sub(`"run": ["/usr/sbin/sfbar-apply", "check"]`, `"run": []`),
		"kind":                 sub(`"kind": "command"`, `"kind": "shell"`),
		"after":                sub(`"after": "home"`, `"after": "reboot"`),
		"busy":                 sub(`"busy": []`, `"busy": ["always"]`),
		"follows":              sub(`"follows": ""`, `"follows": "home"`),
		"long problem":         sub(text, `"problem": "`+strings.Repeat("x", 161)+`"`),
		"two lines":            sub(text, `"problem": "a\nb"`),
		"no problem text":      sub(text, `"problem": ""`),
		"long name":            sub(`"Top bar"`, `"`+strings.Repeat("x", 41)+`"`),
		"claims with a star":   sub(`"claims": []`, `"claims": ["/usr/*"]`),
		"aside relative":       sub(`"aside": []`, `"aside": ["etc/x"]`),
		"aside in on":          sub(`"on":  { "run"`, `"on":  { "aside": ["/etc/x"], "run"`),
		"no package":           sub(`"package": "sfbar"`, `"package": ""`),
		"watch":                sub(`"lipstick-jolla-home-qt5"`, `"%{NAME}"`),
		"bad expression":       sub(`"run": ["/usr/sbin/sfbar-apply", "check"]`, `"kind": "text", "files": "/a", "select": "(", "require": "x"`),
		"bad skip":             sub(`"run": ["/usr/sbin/sfbar-apply", "check"]`, `"kind": "text", "files": "/a", "skip": "[", "select": "a", "require": "x"`),
		"skip on a command":    sub(`"run": ["/usr/sbin/sfbar-apply", "check"]`, `"run": ["/a"], "skip": "a"`),
		"hint for on":          sub(`"on":  { "run"`, `"on":  { "hint": "x", "run"`),
		"long hint":            sub(`"off": { "run"`, `"off": { "hint": "`+strings.Repeat("x", 161)+`", "run"`),
		"text on a command":    sub(`"run": ["/usr/sbin/sfbar-apply", "check"]`, `"run": ["/a"], "files": "/a"`),
		"more after the end":   example + "{}",
		"no format":            sub(`"format": 1,`, ``),
		"not json":             "hello",
		"empty":                "",
	} {
		if d, err := Parse([]byte(in)); err == nil || errors.Is(err, ErrNewer) {
			t.Errorf("%s: %v %+v", name, err, d)
		}
	}
	// a newer format may have fields this version does not know
	if _, err := Parse([]byte(sub(`"format": 1,`, `"format": 2, "new": 1,`))); !errors.Is(err, ErrNewer) {
		t.Errorf("format 2: %v", err)
	}
	many := `{"format":1,"package":"a","claims":["/a"` + strings.Repeat(`,"/a"`, 32) + `]}`
	if _, err := Parse([]byte(many)); err == nil {
		t.Error("33 claims")
	}
}

func TestParseTextCheck(t *testing.T) {
	d, err := Parse([]byte(`{"format":1,"package":"a","checks":[{"id":"t","kind":"text","files":"/var/x/*","select":"^a","require":"^a = \\d+$","problem":"p"}]}`))
	if err != nil || d.Checks[0].Files != "/var/x/*" || d.Off != nil {
		t.Fatalf("%+v %v", d, err)
	}
}

// The app shows these texts as plain text (pinned in the app's test), so
// nothing is changed here behind the author's back.
func TestTextsStayPlain(t *testing.T) {
	in := strings.Replace(example, "The bar is missing from the home screen.", "See <a href='x'>here</a>", 1)
	d, err := Parse([]byte(in))
	if err != nil || d.Checks[0].Problem != "See <a href='x'>here</a>" {
		t.Fatalf("%+v %v", d, err)
	}
}

type place struct {
	Dirs
	owners map[string]string
}

func (p place) owner(path string) (string, error) { return p.owners[path], nil }

func newPlace(t *testing.T) place {
	top := t.TempDir()
	p := place{Dirs{Own: top + "/own", Local: top + "/local", Builtin: top + "/builtin", Self: "doctor",
		Trust: func(string) error { return nil }}, map[string]string{}}
	for _, d := range []string{p.Own, p.Local, p.Builtin} {
		if err := os.Mkdir(d, 0755); err != nil {
			t.Fatal(err)
		}
	}
	return p
}

func (p place) put(t *testing.T, dir, name, owner string) string {
	t.Helper()
	f := filepath.Join(dir, "a.json")
	if err := os.WriteFile(f, []byte(`{"format":1,"package":"a","name":"`+name+`"}`), 0644); err != nil {
		t.Fatal(err)
	}
	p.owners[f] = owner
	return f
}

func TestLoadOrder(t *testing.T) {
	p := newPlace(t)
	want := func(what, name string, s Source, bad bool) {
		t.Helper()
		d, got, err := Load(p.Dirs, "a", p.owner)
		if d.Name != name || got != s || (err != nil) != bad {
			t.Errorf("%s: %q from %d, %v", what, d.Name, got, err)
		}
	}
	want("nothing there", "", None, false)
	b := p.put(t, p.Builtin, "built in", "doctor")
	want("built in", "built in", Builtin, false)
	l := p.put(t, p.Local, "local", "")
	want("local wins", "local", Local, false)
	own := p.put(t, p.Own, "own", "a")
	want("own wins", "own", Own, false)

	p.owners[own] = "b"
	want("another package's file does not count", "local", Local, false)
	p.owners[l] = "b"
	want("a local file must belong to nobody", "built in", Builtin, false)
	p.owners[b] = "b"
	want("a built-in file must be ours", "", None, false)

	p.owners[own], p.owners[b], p.owners[l] = "a", "doctor", ""
	if err := os.WriteFile(own, []byte(`{"format":1}`), 0644); err != nil {
		t.Fatal(err)
	}
	want("a broken own file hides the others", "", None, true)
	if err := os.WriteFile(own, []byte(`{"format":1,"package":"b"}`), 0644); err != nil {
		t.Fatal(err)
	}
	want("a file about another package", "", None, true)
	p.put(t, p.Own, strings.Repeat(" ", 70000), "a")
	want("too large", "", None, true)
	p.put(t, p.Own, "own", "a")
	p.Trust = func(path string) error { return errors.New("others can write it") }
	want("not trusted", "", None, true)
	p.Trust = nil // the real rule refuses a folder below /tmp
	want("the real rule is the default", "", None, true)
}

func TestLoadRefusesOddNames(t *testing.T) {
	p := newPlace(t)
	for _, n := range []string{"../a", "", "a/b", "."} {
		if _, s, err := Load(p.Dirs, n, p.owner); err == nil || s != None {
			t.Errorf("%q: %v", n, err)
		}
	}
}
