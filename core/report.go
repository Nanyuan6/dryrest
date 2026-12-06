package core

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// MaskRepository redacts passwords embedded in repository URLs
// (restic-style sftp:user:pass@host:/path, rest:https://user:pass@host/,
// borg ssh://user:pass@host/...) so reports stay safe to share.
// Usernames and hostnames stay visible; only the password is masked.
// Repo strings without a scheme-prefixed user:pass@ section are returned
// unchanged (bare usernames like sftp:user@host are never touched).
func MaskRepository(repo string) string {
	m := credRe.FindStringSubmatchIndex(repo)
	if m == nil {
		return repo
	}
	// m[4]:m[5] spans the username; replace the password with *** and keep
	// everything from the @ onward.
	return repo[:m[5]] + ":***@" + repo[m[1]:]
}

// credRe matches a scheme-prefixed credential section: one or more scheme
// tokens (rest:https:// embeds a second scheme), optional //, then user, password, @.
var credRe = regexp.MustCompile(`^((?:[a-zA-Z][a-zA-Z0-9+.-]*:)+(?://)?)([a-zA-Z0-9._%+-]+):([^:@]+)@`)

// MarshalIndentReport serializes a report for disk storage.
func MarshalIndentReport(r Report) ([]byte, error) {
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

// SaveReport writes the report into dir following the naming scheme
// <command>-<timestamp>-<masked-repo-hash>.json and returns the path.
func SaveReport(dir string, r Report) (string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	stamp := r.StartedAt.UTC().Format("20060102T150405Z")
	name := fmt.Sprintf("%s-%s-%s.json", r.Command, stamp, shortHash(r.MaskedRepository))
	path := filepath.Join(dir, name)
	b, err := MarshalIndentReport(r)
	if err != nil {
		return "", err
	}
	return path, os.WriteFile(path, b, 0o644)
}

func shortHash(s string) string {
	sum := pickKey("mask", s)
	return fmt.Sprintf("%08x", sum)
}

// LoadReports reads every valid report file in dir, newest first.
func LoadReports(dir string) ([]Report, error) {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var reps []Report
	for _, e := range ents {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			continue
		}
		var r Report
		if json.Unmarshal(b, &r) != nil {
			continue
		}
		reps = append(reps, r)
	}
	sort.Slice(reps, func(i, j int) bool { return reps[i].StartedAt.After(reps[j].StartedAt) })
	return reps, nil
}

// FormatAge renders a duration the way humans read it in reports.
func FormatAge(d time.Duration) string {
	switch {
	case d < 0:
		return "future"
	case d < time.Minute:
		return d.Round(time.Second).String()
	case d < time.Hour:
		return d.Round(time.Minute).String()
	case d < 24*time.Hour:
		return d.Round(time.Hour).String()
	default:
		days := int(d.Hours() / 24)
		return fmt.Sprintf("%dd%02dh", days, int(d.Hours())%24)
	}
}
