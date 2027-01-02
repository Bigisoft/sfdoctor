package rpmfile

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"sfdoctor/internal/rpmq"
)

const dir = "../../testdata/rpm/"

func TestReadGood(t *testing.T) {
	wants, _ := filepath.Glob(dir + "*.want")
	if len(wants) != 5 {
		t.Fatalf("fixtures: %v", wants)
	}
	for _, w := range wants {
		b, err := os.ReadFile(w)
		if err != nil {
			t.Fatal(err)
		}
		i, err := Read(strings.TrimSuffix(w, ".want") + ".rpm")
		if err != nil {
			t.Errorf("%s: %v", w, err)
			continue
		}
		got := strings.Join([]string{i.Name, i.Version, i.Release, i.Arch, i.HeaderSHA256, i.HeaderSHA1}, "|")
		if got != strings.TrimSpace(string(b)) {
			t.Errorf("%s\n got %s", b, got)
		}
	}
}

func rejected(t *testing.T, name, file, why string) {
	t.Helper()
	i, err := Read(file)
	if err == nil {
		t.Errorf("%s: accepted as %+v", name, i)
	} else if !strings.Contains(err.Error(), why) {
		t.Errorf("%s: %v, want %q", name, err, why)
	}
}

func TestReadRejectsFlippedPayload(t *testing.T) {
	rejected(t, "payload", dir+"flipped-payload.rpm", "contents")
}

func TestReadRejectsFlippedHeader(t *testing.T) {
	rejected(t, "header", dir+"flipped-header.rpm", "header")
}

func good(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile(dir + "good-1-1.noarch.rpm")
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestReadRejectsTruncated(t *testing.T) {
	b, f := good(t), filepath.Join(t.TempDir(), "a.rpm")
	n := min(4096, len(b)-1)
	for i := 0; i <= n; i++ {
		if _, err := read(strings.NewReader(string(b[:i]))); err == nil {
			t.Fatalf("%d bytes accepted", i)
		}
	}
	for _, i := range []int{0, 96, n, len(b) - 1} {
		if err := os.WriteFile(f, b[:i], 0600); err != nil {
			t.Fatal(err)
		}
		rejected(t, "cut file", f, "")
	}
}

func TestReadRejectsHugeCounts(t *testing.T) {
	for _, at := range []int{96 + 8, 96 + 12} { // the signature's counts
		b := good(t)
		binary.BigEndian.PutUint32(b[at:], 0xFFFFFFFF)
		if _, err := read(strings.NewReader(string(b))); err == nil {
			t.Errorf("count at %d accepted", at)
		}
	}
}

// Every single wrong byte in the headers is an error and never a crash.
func TestReadSurvivesAnyByte(t *testing.T) {
	b := good(t)
	for i := 96; i < 4500 && i < len(b); i++ {
		c := append([]byte{}, b...)
		c[i] = ^c[i]
		_, _ = read(strings.NewReader(string(c)))
	}
}

func TestReadRefusesLinks(t *testing.T) {
	abs, _ := filepath.Abs(dir + "good-1-1.noarch.rpm")
	l := filepath.Join(t.TempDir(), "l.rpm")
	if err := os.Symlink(abs, l); err != nil {
		t.Fatal(err)
	}
	rejected(t, "link", l, "")
}

func TestMatches(t *testing.T) {
	i := Info{"a", "1", "2", "noarch", "aa", "bb"}
	p := rpmq.Pkg{Name: "a", Version: "1", Release: "2", Arch: "noarch", HeaderSHA256: "aa", HeaderSHA1: "zz"}
	if !Matches(i, p) {
		t.Error("the same package")
	}
	for _, c := range []func(*rpmq.Pkg){
		func(p *rpmq.Pkg) { p.Release = "3" }, func(p *rpmq.Pkg) { p.Version = "3" },
		func(p *rpmq.Pkg) { p.Name = "b" }, func(p *rpmq.Pkg) { p.Arch = "aarch64" },
		func(p *rpmq.Pkg) { p.HeaderSHA256 = "ab" }, func(p *rpmq.Pkg) { p.HeaderSHA256 = "" },
	} {
		q := p
		c(&q)
		if Matches(i, q) {
			t.Errorf("another package: %+v", q)
		}
	}
	p.HeaderSHA256, p.HeaderSHA1 = "", "bb"
	if !Matches(i, p) {
		t.Error("a database with the older digest only")
	}
	p.HeaderSHA1 = ""
	if Matches(Info{"a", "1", "2", "noarch", "", ""}, p) {
		t.Error("no digests on both sides")
	}
}
