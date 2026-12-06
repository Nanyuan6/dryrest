package main

import (
	"os"
	"testing"
)

// TestUsageMentionsAllCommands pins the CLI surface documented in README.
func TestUsageMentionsAllCommands(t *testing.T) {
	for _, want := range []string{"dryrest check", "dryrest drill", "dryrest status", "dryrest version"} {
		if !contains(usage, want) {
			t.Errorf("usage text does not document %q", want)
		}
	}
}

// TestDefaultReportDirEnv honors HOME/USERPROFILE plumbing.
func TestDefaultReportDirEnv(t *testing.T) {
	t.Setenv("USERPROFILE", "")
	dir := defaultReportDir()
	if dir == "" {
		t.Fatal("defaultReportDir must not be empty")
	}
}

func contains(s, sub string) bool {
	return len(sub) == 0 || len(s) >= len(sub) && indexOf(s, sub) >= 0
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}

var _ = os.Exit
