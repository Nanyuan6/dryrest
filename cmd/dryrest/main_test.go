package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// TestParseDuration verifies the "48" → hours shorthand.
func TestParseDuration(t *testing.T) {
	cases := []struct{ in string; want time.Duration }{
		{"48", 48 * time.Hour},
		{"48h", 48 * time.Hour},
		{"720h", 720 * time.Hour},
		{"1.5h", 90 * time.Minute},
		{"0", 0},
	}
	for _, c := range cases {
		got, err := parseDuration(c.in)
		if err != nil || got != c.want {
			t.Errorf("parseDuration(%q) = %v, %v; want %v", c.in, got, err, c.want)
		}
	}
}

// TestParseFlagsCount checks flag parsing incl. missing values.
func TestParseFlagsCount(t *testing.T) {
	fs, err := parseFlags([]string{"-n", "25", "--max-age", "72h", "--seed", "3"})
	if err != nil {
		t.Fatal(err)
	}
	if fs.count != 25 || fs.maxAge != 72*time.Hour || fs.seed != 3 {
		t.Fatalf("flags = %+v", fs)
	}
	if _, err := parseFlags([]string{"-n"}); err == nil {
		t.Fatal("-n without value must error")
	}
	if _, err := parseFlags([]string{"-n", "0"}); err == nil {
		t.Fatal("-n 0 must error")
	}
}

// TestMainHelp lets `go test` see the usage path compile-checked.
func TestUsageExists(t *testing.T) {
	if !strings.Contains(usage, "dryrest check") {
		t.Fatal("usage text missing check command")
	}
}

// TestVersionGoVetOnly is a placeholder ensuring the binary builds under test.
func TestPlaceholder(t *testing.T) { _ = runtime.GOOS }

// silence unused warnings for helpers used only under drill.
var _ = filepath.Join
var _ = exec.Command
var _ = os.Getenv
