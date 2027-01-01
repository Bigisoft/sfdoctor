package main

import (
	"bytes"
	"regexp"
	"testing"
)

func TestVersionFlag(t *testing.T) {
	var out bytes.Buffer
	if got := run([]string{"version"}, &out); got != 0 {
		t.Fatalf("exit status %d", got)
	}
	if !regexp.MustCompile(`^sfdoctor \S+\n$`).MatchString(out.String()) {
		t.Fatalf("printed %q", out.String())
	}
}
