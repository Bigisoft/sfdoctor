package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// There is no Qt where these tests run, so they read the app's files.

func sources(t *testing.T, patterns ...string) map[string]string {
	t.Helper()
	got := map[string]string{}
	for _, p := range patterns {
		files, _ := filepath.Glob(p)
		if len(files) == 0 {
			t.Fatalf("nothing at %s", p)
		}
		for _, f := range files {
			b, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			got[filepath.ToSlash(f)] = string(b)
		}
	}
	return got
}

func part(t *testing.T, text, from, to string) string {
	t.Helper()
	i := strings.Index(text, from)
	j := strings.Index(text, to)
	if i < 0 || j < i {
		t.Fatalf("no text between %q and %q", from, to)
	}
	return text[i:j]
}

// The sentences on the screen are those of the design, word for word.
func TestTextsMatchTheSpec(t *testing.T) {
	spec := ""
	for _, s := range sources(t, "../docs/superpowers/specs/*.md") {
		spec += s
	}
	text := part(t, spec, "### 9.3 ", "## 10. ") + part(t, spec, "## 11. ", "## 12. ")
	all := ""
	for _, s := range sources(t, "../app/qml/*", "afterboot.go") {
		all += s
	}
	examples := map[string]bool{
		"%date  Repaired Top bar": true, // put together from date, verb and name
		"%1 needs repair":         true, // the same, in afterboot.go
		"rpm":                     true,
	}
	sentence := regexp.MustCompile(`^[A-Z%1]|^checked `)
	n := 0
	for _, m := range regexp.MustCompile("`([^`]+)`").FindAllStringSubmatch(text, -1) {
		s := strings.TrimPrefix(m[1], "... ")
		if examples[s] || !sentence.MatchString(s) {
			continue
		}
		n++
		if s == "%n add-ons need repair" && strings.Contains(all, `"%d add-ons need repair"`) && strings.Contains(all, s) {
			continue
		}
		if !strings.Contains(all, s) {
			t.Errorf("not in the app: %s", s)
		}
	}
	if n < 60 {
		t.Errorf("only %d sentences found in the design", n)
	}
}

var textOpen = regexp.MustCompile(`\b(Label|Text|TextArea|LinkedLabel)\s*\{`)

// block returns the text from an opening brace to its closing one.
func block(s string) string {
	depth := 0
	for i, r := range s {
		switch r {
		case '{':
			depth++
		case '}':
			if depth--; depth == 0 {
				return s[:i+1]
			}
		}
	}
	return s
}

// What comes from the helper can hold an add-on's own words.
func TestHelperTextIsPlain(t *testing.T) {
	foreign := regexp.MustCompile(`\b(status|report|addon|modelData|model)\b`)
	n := 0
	for f, src := range sources(t, "../app/qml/*.qml") {
		for _, at := range textOpen.FindAllStringIndex(src, -1) {
			if b := block(src[at[1]-1:]); foreign.MatchString(b) {
				n++
				if !strings.Contains(b, "textFormat: Text.PlainText") {
					t.Errorf("%s: %s%s", f, src[at[0]:at[1]-1], b)
				}
			}
		}
		// these have no textFormat: a name passes through plain() first
		for _, l := range strings.Split(src, "\n") {
			if regexp.MustCompile(`\b(title|text|description|value):.*\baddon\.(name|installed|previous)\b`).MatchString(l) &&
				!strings.Contains(l, "plain(") {
				t.Errorf("%s: %s", f, strings.TrimSpace(l))
			}
		}
	}
	if n == 0 {
		t.Error("no such text found")
	}
}

// QML does not load a file in which one object sets a property twice. For
// every block a QML type opens, the names set directly in it have to differ;
// JavaScript is skipped.
var (
	qmlObjectOpen = regexp.MustCompile(`^\s*(?:[A-Za-z_][\w.]*\s*:\s*)?[A-Z][\w.]*\s*\{`)
	qmlProperty   = regexp.MustCompile(`^\s*([a-z][\w.]*)\s*:`)
)

func duplicates(src string) []string {
	type open struct {
		object bool
		props  map[string]int
	}
	var out []string
	var stack []open
	for n, line := range strings.Split(src, "\n") {
		code, _, _ := strings.Cut(line, "//")
		object := qmlObjectOpen.MatchString(code)
		if len(stack) > 0 && stack[len(stack)-1].object && !object {
			if m := qmlProperty.FindStringSubmatch(code); m != nil {
				top := stack[len(stack)-1]
				if first, ok := top.props[m[1]]; ok {
					out = append(out, fmt.Sprintf("%s on lines %d and %d", m[1], first, n+1))
				}
				top.props[m[1]] = n + 1
			}
		}
		for i := 0; i < strings.Count(code, "{"); i++ {
			stack = append(stack, open{object && i == 0, map[string]int{}})
		}
		for i := 0; i < strings.Count(code, "}") && len(stack) > 0; i++ {
			stack = stack[:len(stack)-1]
		}
	}
	return out
}

func TestNoDuplicateProperties(t *testing.T) {
	if got := duplicates("Item {\n    Label {\n        width: 1\n        text: \"a\"\n        width: 2\n    }\n}\n"); len(got) != 1 {
		t.Fatalf("the scan does not work: %v", got)
	}
	if got := duplicates("Item {\n    width: 1\n    Label { width: 2 }\n    onClicked: {\n        var o = { width: 3 }\n        width = 4\n    }\n}\n"); len(got) != 0 {
		t.Fatalf("the scan does not work: %v", got)
	}
	for f, src := range sources(t, "../app/qml/*.qml") {
		for _, d := range duplicates(src) {
			t.Errorf("%s: %s", f, d)
		}
	}
}

// A property with the name of a built-in one leaves the app's window empty,
// and Qt 5.6 does not know everything newer versions do.
func TestNoForbiddenRootNames(t *testing.T) {
	bad := regexp.MustCompile(`property\s+\w+\s+(enabled|active|width|height|visible|data|parent|state|children|status|title|app|busy)\b`)
	alias := regexp.MustCompile(`readonly\s+property\s+alias|\b(let|const)\s|=>|\?\?|\?\.[a-zA-Z]|required property|\.includes\(|\.padStart\(`)
	for f, src := range sources(t, "../app/qml/*") {
		for _, m := range bad.FindAllString(src, -1) {
			if !strings.HasSuffix(f, "/sfdoctor.qml") || !strings.HasSuffix(m, " status") { // a window has none of its own
				t.Errorf("%s: %s", f, m)
			}
		}
		for _, m := range alias.FindAllString(src, -1) {
			t.Errorf("%s: %q is not for Qt 5.6", f, m)
		}
	}
}

// has looks for a pattern in one file of the app.
func has(t *testing.T, file, pattern string) bool {
	t.Helper()
	return regexp.MustCompile(pattern).MatchString(sources(t, "../app/qml/"+file)["../app/qml/"+file])
}

// What forbids a change passes while the page is open.
func TestReasonsAreAskedAgain(t *testing.T) {
	if !has(t, "AddonPage.qml", `inView: status === PageStatus.Active && Qt.application.active`) ||
		!has(t, "AddonPage.qml", `onInViewChanged: if \(inView\) app\.refresh\(\)`) ||
		!has(t, "AddonPage.qml", `running: page\.inView && page\.refusedNow !== ""`) {
		t.Error("the page shows old reasons")
	}
}

// A call that fails after a long time was not answered yet; one that fails at
// once has nobody to answer it.
func TestSlowHelperIsNotDead(t *testing.T) {
	if !has(t, "sfdoctor.qml", `failed\(Date\.now\(\) - since > \d+\)`) || !has(t, "sfdoctor.qml", `slow && patience > 0`) ||
		!has(t, "sfdoctor.qml", `done\(slow \? Texts\.slowHelper\(\)`) {
		t.Error("a slow helper looks dead")
	}
	for _, f := range []string{"FirstPage.qml"} {
		if !has(t, f, `Texts\.silence\(app\.silence\)`) {
			t.Errorf("%s has one sentence for every failure", f)
		}
	}
}

// PageHeader aligns to the right: what does not fit must go at the end.
func TestLongTitlesAreShortened(t *testing.T) {
	if !has(t, "AddonPage.qml", `PageHeader \{ title: \w+\.elidedText \}`) || !has(t, "AddonPage.qml", `elide: Text\.ElideRight`) {
		t.Error("a long name is cut at its beginning")
	}
}

func TestNoDashes(t *testing.T) {
	for _, top := range []string{"../app", "../data", "../docs", "../README.md", "../rpm", "../update", "../tools", "../test", "../helper", "../.github"} {
		_ = filepath.WalkDir(top, func(p string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() || strings.Contains(p, "testdata") || strings.HasSuffix(p, ".png") {
				return nil
			}
			b, _ := os.ReadFile(p)
			if strings.ContainsAny(string(b), "\u2013\u2014") {
				t.Errorf("%s has a long dash", p)
			}
			return nil
		})
	}
}

// A clock that was set back must not give a negative number of minutes.
func TestCheckedLineGuardsTheClock(t *testing.T) {
	src := sources(t, "../app/qml/Texts.js")["../app/qml/Texts.js"]
	i := strings.Index(src, "function checkedLine(")
	if i < 0 {
		t.Fatal("no checkedLine")
	}
	body := block(src[i+strings.Index(src[i:], "{"):])
	guard, div := strings.Index(body, "if (age < 60) return"), strings.Index(body, " / ")
	if guard < 0 || (div >= 0 && div < guard) {
		t.Errorf("%s", body)
	}
}

// Every code the helper can send has a sentence.
func TestEveryCodeHasASentence(t *testing.T) {
	src := sources(t, "../app/qml/Texts.js")["../app/qml/Texts.js"]
	for _, c := range []string{"files", "update", "part", "unit", "unfit", "again", "interrupted", "gone", // reasons
		"call", "recording", "playback", "bluetooth_audio", "unknown_sound", "unknown_call", "installing", "updating", "busy", // refusals
		"look-only", "nocopy", "notoffered", "disk", "check",
		"rpm", "unit", "unchecked", "slow", "partly", "stopped", "restart", "offline", "wrong", "absent", "space", // outcomes
		"unknown", "denied", "forget", "dismiss",
		"repair", "off", "on", "back", "fetch", "home", "sound"} {
		if !strings.Contains(src, `case "`+c+`"`) {
			t.Errorf("no sentence for %s", c)
		}
	}
}
