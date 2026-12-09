package restic

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/Nanyuan6/dryrest/core"
)

// Runner abstracts the restic binary so tests can fake process output.
type Runner interface {
	Run(ctx context.Context, args ...string) ([]byte, error)
}

// Binary runs the real restic found on PATH (or at Path when set).
type Binary struct {
	Path string
}

// Run executes restic with args and returns stdout bytes. Credentials are
// never passed on the command line; they flow via the caller's environment
// (RESTIC_REPOSITORY, RESTIC_PASSWORD_FILE, ...), which restic reads itself.
func (b Binary) Run(ctx context.Context, args ...string) ([]byte, error) {
	name := b.Path
	if name == "" {
		name = "restic"
	}
	cmd := exec.CommandContext(ctx, name, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	cmd.Env = os.Environ()
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return nil, fmt.Errorf("restic %s: %s", strings.Join(args, " "), truncate(msg, 400))
	}
	return stdout.Bytes(), nil
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}

// Repo is a read-only restic adapter.
type Repo struct {
	Runner Runner
	// Host limits snapshots to one host (optional).
	Host string
	// Paths limits snapshots to given backup paths (optional).
	Paths []string
	// Tags limits snapshots to given tags (optional).
	Tags []string
	// BinPath overrides the restic binary path (optional; "restic" on PATH).
	BinPath string
}

// Kind implements core.Repository.
func (r *Repo) Kind() core.RepositoryKind { return core.KindRestic }

// Snapshots lists snapshots, newest first.
func (r *Repo) Snapshots(ctx context.Context) ([]core.Snapshot, error) {
	args := append([]string{"snapshots", "--json"}, r.filterArgs()...)
	out, err := r.Runner.Run(ctx, args...)
	if err != nil {
		return nil, err
	}
	var raw []resticSnapshot
	if err := json.Unmarshal(out, &raw); err != nil {
		return nil, fmt.Errorf("parse snapshots: %w", err)
	}
	snaps := make([]core.Snapshot, 0, len(raw))
	for _, s := range raw {
		snaps = append(snaps, core.Snapshot{
			ID:    firstNonEmpty(s.ShortID, s.ID),
			Time:  parseTime(s.Time),
			Host:  s.Hostname,
			Paths: s.Paths,
			Tags:  s.Tags,
		})
	}
	// restic lists oldest→newest; insert-sort to newest-first.
	for i := 1; i < len(snaps); i++ {
		for j := i; j > 0 && snaps[j].Time.After(snaps[j-1].Time); j-- {
			snaps[j], snaps[j-1] = snaps[j-1], snaps[j]
		}
	}
	return snaps, nil
}

// ListFiles returns all files in one snapshot, forward-slash paths.
// Uses `restic ls --json` (JSONL: one "snapshot" header line, then "node" lines).
func (r *Repo) ListFiles(ctx context.Context, snap core.Snapshot) ([]core.BackupFile, error) {
	args := []string{"ls", "--json", snap.ID}
	out, err := r.Runner.Run(ctx, args...)
	if err != nil {
		return nil, err
	}
	var files []core.BackupFile
	sc := bufio.NewScanner(bytes.NewReader(out))
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 || line[0] != '{' {
			continue
		}
		var n resticLsNode
		if json.Unmarshal(line, &n) != nil {
			continue // tolerate unknown node kinds
		}
		if n.StructType != "node" || n.Type != "file" {
			continue
		}
		if n.Path == "" {
			continue
		}
		files = append(files, core.BackupFile{
			Path:    strings.TrimPrefix(n.Path, "/"),
			Size:    n.Size,
			Mode:    modeString(n.Mode),
			ModTime: parseTime(n.ModTime),
		})
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("scan ls output: %w", err)
	}
	return files, nil
}

// OpenFile streams one file out of the snapshot via `restic dump`.
// stderr stays separated: error text never mixes into file bytes.
func (r *Repo) OpenFile(ctx context.Context, snap core.Snapshot, path string) (io.ReadCloser, error) {
	cmd := exec.CommandContext(ctx, r.bin(), "dump", snap.ID, path)
	cmd.Env = os.Environ()
	pr, pw := io.Pipe()
	cmd.Stdout = pw
	var stderr bytes.Buffer
	cmd.Stderr = &stderr

	errCh := make(chan error, 1)
	go func() {
		err := cmd.Run()
		if err != nil {
			if msg := strings.TrimSpace(stderr.String()); msg != "" {
				err = fmt.Errorf("%v: %s", err, truncate(msg, 200))
			}
		}
		pw.CloseWithError(err)
		errCh <- err
	}()
	return &dumpReader{pr: pr, errCh: errCh}, nil
}

func (r *Repo) bin() string {
	if r.BinPath != "" {
		return r.BinPath
	}
	return "restic"
}

// dumpReader couples the pipe read end with command completion so Close
// waits for the child process and propagates its exit status.
type dumpReader struct {
	pr    *io.PipeReader
	errCh chan error
}

func (d *dumpReader) Read(b []byte) (int, error) { return d.pr.Read(b) }
func (d *dumpReader) Close() error {
	err := d.pr.Close()
	<-d.errCh // reap child; may return process error, but Close returns reader err
	return err
}

// filterArgs assembles --host/--path/--tag arguments shared by subcommands.
func (r *Repo) filterArgs() []string {
	var args []string
	if r.Host != "" {
		args = append(args, "--host", r.Host)
	}
	for _, p := range r.Paths {
		args = append(args, "--path", p)
	}
	for _, t := range r.Tags {
		args = append(args, "--tag", t)
	}
	return args
}

// --- restic JSON shapes (only fields dryrest reads) ---

type resticSnapshot struct {
	ID       string   `json:"id"`
	ShortID  string   `json:"short_id"`
	Time     string   `json:"time"`
	Hostname string   `json:"hostname"`
	Paths    []string `json:"paths"`
	Tags     []string `json:"tags"`
}

type resticLsNode struct {
	StructType string          `json:"struct_type"`
	Name       string          `json:"name"`
	Type       string          `json:"type"`
	Path       string          `json:"path"`
	Mode       json.RawMessage `json:"mode"` // numeric (modern) or string (older)
	Size       int64           `json:"size"`
	ModTime    string          `json:"mtime"`
}

// modeString renders the raw mode field without failing on either shape.
func modeString(raw json.RawMessage) string {
	s := string(raw)
	if len(s) >= 2 && s[0] == '"' {
		var q string
		if json.Unmarshal(raw, &q) == nil {
			return q
		}
	}
	return strings.Trim(s, `"`)
}

func parseTime(s string) time.Time {
	for _, layout := range []string{time.RFC3339, "2006-01-02 15:04:05", time.RFC3339Nano} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC()
		}
	}
	return time.Time{}
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
