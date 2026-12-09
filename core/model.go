// Package core defines dryrest's domain model: backup repositories,
// snapshots, sampled files, verification results, and audit reports.
//
// The core package is transport-agnostic: adapters (restic, borg, ...)
// implement the Repository interface, and the engine orchestrates sampling
// and verification purely against these types.
package core

import "time"

// Version is the version of dryrest that produced a report.
// It is set at build time via -ldflags "-X github.com/Nanyuan6/dryrest/core.Version=...".
var Version = "dev"

// RepositoryKind identifies a backup tool.
type RepositoryKind string

const (
	KindRestic RepositoryKind = "restic"
	KindBorg   RepositoryKind = "borg"
)

// Snapshot describes a single point-in-time backup state inside a repository.
type Snapshot struct {
	// ID is the adapter-specific snapshot identifier (restic: 8+ hex chars).
	ID string `json:"id"`
	// Time is the snapshot creation time in UTC.
	Time time.Time `json:"time"`
	// Host is the host the snapshot was taken from, if known.
	Host string `json:"host,omitempty"`
	// Paths are the backup paths covered by this snapshot, if known.
	Paths []string `json:"paths,omitempty"`
	// Tags are user-assigned tags, if known.
	Tags []string `json:"tags,omitempty"`
}

// BackupFile describes a file (not a directory) inside a snapshot.
type BackupFile struct {
	// Path is the path of the file inside the snapshot, using forward slashes.
	Path string `json:"path"`
	// Size is the file size in bytes as recorded by the backup tool.
	Size int64 `json:"size"`
	// Mode is the adapter-reported file mode string (informational only).
	Mode string `json:"mode,omitempty"`
	// ModTime is the file modification time as recorded by the backup tool.
	ModTime time.Time `json:"mtime,omitempty"`
}

// FileCheck is the verification outcome for one sampled file.
type FileCheck struct {
	// Path of the file inside the snapshot (same as BackupFile.Path).
	Path string `json:"path"`
	// SnapshotID is the snapshot the file was sampled from.
	SnapshotID string `json:"snapshot_id"`
	// ExtractedTo is the sandbox path the file was restored to (drills only).
	ExtractedTo string `json:"extracted_to,omitempty"`

	// ReadOK: the adapter could stream the file contents out of the snapshot.
	ReadOK bool `json:"read_ok"`
	// ExpectedSHA256 is the digest computed over the extracted bytes by dryrest
	// on the FIRST pass, when the adapter exposes checksums directly.
	// When the adapter has no checksum API (restic), both passes are byte
	// streams and this field records the first-pass digest.
	ExpectedSHA256 string `json:"expected_sha256,omitempty"`
	// SecondPassSHA256 is the digest computed over a second independent read.
	SecondPassSHA256 string `json:"second_pass_sha256,omitempty"`
	// HashMismatch is true when the two digests differ.
	HashMismatch bool `json:"hash_mismatch"`
	// BytesRead is the number of bytes successfully streamed on the first pass.
	BytesRead int64 `json:"bytes_read"`

	// Error carries a human-readable failure reason (empty on success).
	Error string `json:"error,omitempty"`
}

// OK reports whether this file passed verification.
func (c FileCheck) OK() bool {
	return c.ReadOK && !c.HashMismatch && c.Error == ""
}

// Status is the rolling health classification of a repository.
type Status string

const (
	// StatusOK: last drill/check passed, and a recent-enough snapshot exists.
	StatusOK Status = "ok"
	// StatusDegraded: verification passed, but the newest snapshot is older
	// than the freshness threshold (backups may have silently stopped).
	StatusDegraded Status = "degraded"
	// StatusFailed: at least one sampled file failed verification.
	StatusFailed Status = "failed"
	// StatusError: the drill could not run at all (repo unreachable, auth
	// failure, adapter error). Distinct from failed data verification.
	StatusError Status = "error"
)

// Report is the persisted, self-contained outcome of one dryrest run.
type Report struct {
	// Version of the dryrest binary that produced this report.
	Version string `json:"version"`
	// StartedAt / FinishedAt bracket the whole run (UTC).
	StartedAt  time.Time `json:"started_at"`
	FinishedAt time.Time `json:"finished_at"`
	// Command is the subcommand that was run ("check" or "drill").
	Command string `json:"command"`
	// Kind / Repository identify the target.
	Kind       string `json:"kind"`
	Repository string `json:"repository"` // as printed to the user, e.g. "h:/backups/repo" (secrets never included)
	// MaskedRepository is the repository identifier with user:password@ redacted.
	MaskedRepository string `json:"masked_repository"`

	// Drill flags whether this run performed real extractions.
	Drill bool `json:"drill"`

	// Snapshots considered during sampling, newest first.
	Snapshots []Snapshot `json:"snapshots"`

	// FilesChecked counts FileChecks in Files.
	FilesChecked int `json:"files_checked"`
	// FilesFailed counts FileChecks with !OK().
	FilesFailed int `json:"files_failed"`
	// BytesRead is the sum of per-file bytes actually streamed.
	BytesRead int64 `json:"bytes_read"`

	// Freshness: age of the newest snapshot at run time.
	NewestSnapshotAge time.Duration `json:"newest_snapshot_age_ns"`
	// FreshnessLimit is the configured MaxAge for the degraded threshold.
	FreshnessLimit time.Duration `json:"freshness_limit_ns"`
	// Fresh is false when NewestSnapshotAge > FreshnessLimit.
	Fresh bool `json:"fresh"`

	// Status is the final overall status for this repository.
	Status Status `json:"status"`

	// Files holds the per-file results (may be empty when Status is error).
	Files []FileCheck `json:"files,omitempty"`

	// Error carries the fatal error message when Status is StatusError.
	Error string `json:"error,omitempty"`
}
