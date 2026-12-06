package core

import (
	"context"
	"io"
	"time"
)

// Repository is the adapter interface every backup backend implements.
//
// Implementations must be read-only with respect to the backup repository:
// dryrest never writes, prunes, or mounts anything inside the repo. The only
// writable locations are the drill sandbox (a temp dir dryrest owns) and the
// reports directory.
type Repository interface {
	// Kind returns the repository kind this adapter speaks.
	Kind() RepositoryKind

	// Snapshots lists snapshots in the repository, newest first, honoring
	// host/path/tag filters when non-empty.
	Snapshots(ctx context.Context) ([]Snapshot, error)

	// ListFiles returns the files (not directories) inside one snapshot.
	// Paths use forward slashes and are absolute inside the snapshot.
	ListFiles(ctx context.Context, snap Snapshot) ([]BackupFile, error)

	// OpenFile streams one file out of the snapshot. The caller MUST Close
	// the returned reader. The stream must reflect a single consistent read
	// of the stored object (adapters must not retry partial reads silently).
	OpenFile(ctx context.Context, snap Snapshot, path string) (io.ReadCloser, error)
}

// Sampler picks which files to verify. Implementations must be deterministic
// for a fixed (seed, snapshot set, file list) so runs are reproducible.
type Sampler interface {
	Sample(snapshots []Snapshot, files map[string][]BackupFile) []Sample
}

// Sample is one selected file, bound to its snapshot.
type Sample struct {
	SnapshotID string
	Path       string
}

// Engine holds the orchestration policy for one run.
type Engine struct {
	Repo        Repository
	Sampler     Sampler
	MaxAge      time.Duration // freshness threshold; 0 = unlimited
	SecondReads bool          // verify with a second independent read
}

// ReportResult carries a completed Report plus sampling metadata.
type ReportResult struct {
	Report
	// SamplesPlanned is the number of samples the sampler selected.
	SamplesPlanned int
}

// Options controls a single drill/check run.
type Options struct {
	SampleCount int           // total files to sample across snapshots (>=1)
	MaxSnapshotAge time.Duration // skip snapshots older than this (0 = all)
	MaxAge         time.Duration // freshness threshold (0 = unlimited)
	SecondReads    bool          // perform second-pass reads
	Now            time.Time    // clock override for tests; zero = time.Now
}

// Clock abstraction is unnecessary here: Options.Now covers test injection.
