package core

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"time"
)

// Run executes one check or drill.
//
// Drill mode extracts each sampled file into dir (which must already exist
// and be empty; dryrest owns it) before hashing. Check mode hashes the stream
// in memory. Both modes hash the FIRST pass directly from the repository
// stream; a second independent read (opt-in) closes the loop against flaky
// reads and partially-written snapshots.
func (e Engine) Run(ctx context.Context, opt Options, drill bool, dir string) (*ReportResult, error) {
	if e.Repo == nil {
		return nil, errors.New("no repository configured")
	}
	now := opt.Now
	if now.IsZero() {
		now = time.Now()
	}

	rep := Report{
		Version:   Version,
		StartedAt: now.UTC(),
		Command:   map[bool]string{true: "drill", false: "check"}[drill],
		Kind:      string(e.Repo.Kind()),
		Drill:     drill,
	}
	defer func() {
		rep.FinishedAt = time.Now().UTC()
	}()

	snaps, err := e.Repo.Snapshots(ctx)
	if err != nil {
		return nil, fmt.Errorf("list snapshots: %w", err)
	}
	rep.Snapshots = snaps
	if len(snaps) == 0 {
		return nil, errors.New("no snapshots found in repository")
	}

	// Freshness of newest snapshot.
	newest := snaps[0].Time
	if !snaps[0].Time.IsZero() {
		rep.NewestSnapshotAge = now.Sub(newest)
	}
	rep.FreshnessLimit = opt.MaxAge
	rep.Fresh = opt.MaxAge <= 0 || rep.NewestSnapshotAge <= opt.MaxAge

	// Candidate snapshots: newest first, filtered by age.
	var candidates []Snapshot
	for _, s := range snaps {
		if opt.MaxSnapshotAge > 0 && !s.Time.IsZero() && now.Sub(s.Time) > opt.MaxSnapshotAge {
			continue
		}
		candidates = append(candidates, s)
	}
	if len(candidates) == 0 {
		return nil, errors.New("no snapshots within the configured age window")
	}

	// List files per candidate snapshot.
	filesBySnap := make(map[string][]BackupFile, len(candidates))
	for _, s := range candidates {
		fs, err := e.Repo.ListFiles(ctx, s)
		if err != nil {
			return nil, fmt.Errorf("list files in snapshot %s: %w", s.ID, err)
		}
		filesBySnap[s.ID] = fs
	}

	// Sample.
	n := opt.SampleCount
	if n < 1 {
		n = 1
	}
	samples := e.Sampler.Sample(candidates, filesBySnap)
	if len(samples) == 0 {
		return nil, errors.New("no files available to sample")
	}
	if len(samples) > n {
		samples = samples[:n]
	}
	rr := &ReportResult{SamplesPlanned: len(samples)}
	snapByID := make(map[string]Snapshot, len(candidates))
	for _, s := range candidates {
		snapByID[s.ID] = s
	}

	for _, smp := range samples {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		snap := snapByID[smp.SnapshotID]
		fc := e.verifyOne(ctx, snap, smp.Path, drill, dir)
		rep.FilesChecked++
		if !fc.OK() {
			rep.FilesFailed++
		}
		rep.BytesRead += fc.BytesRead
		rep.Files = append(rep.Files, fc)
	}

	// Overall status.
	switch {
	case rep.FilesFailed > 0:
		rep.Status = StatusFailed
	case !rep.Fresh:
		rep.Status = StatusDegraded
	default:
		rep.Status = StatusOK
	}

	rr.Report = rep
	return rr, nil
}

// verifyOne runs the double-read (or single-read) verification for one file,
// optionally extracting to the drill sandbox first.
func (e Engine) verifyOne(ctx context.Context, snap Snapshot, path string, drill bool, dir string) FileCheck {
	fc := FileCheck{Path: path, SnapshotID: snap.ID}

	// Pass 1: read from repository (drill mode persists the bytes to dir).
	var h1 hash.Hash = sha256.New()
	var first io.Writer = h1
	var sink *fileSink
	if drill {
		sink = &fileSink{dir: dir, path: path}
		first = io.MultiWriter(h1, sink)
	}
	rc, err := e.Repo.OpenFile(ctx, snap, path)
	if err != nil {
		fc.Error = fmt.Sprintf("open: %v", err)
		if sink != nil {
			sink.Close()
		}
		return fc
	}
	n1, copyErr := io.Copy(first, rc)
	rc.Close()
	fc.BytesRead = n1
	if copyErr != nil {
		fc.Error = fmt.Sprintf("read: %v", copyErr)
		if sink != nil {
			sink.Close()
		}
		return fc
	}
	fc.ReadOK = true
	fc.ExpectedSHA256 = hex.EncodeToString(h1.Sum(nil))
	if sink != nil {
		if err := sink.Close(); err != nil { // sync + close
			fc.Error = fmt.Sprintf("persist: %v", err)
			return fc
		}
		fc.ExtractedTo = sink.dest
	}

	if !e.SecondReads {
		return fc
	}

	// Pass 2: independent second read, digest only.
	rc2, err := e.Repo.OpenFile(ctx, snap, path)
	if err != nil {
		fc.Error = fmt.Sprintf("reopen: %v", err)
		return fc
	}
	h2 := sha256.New()
	if _, err := io.Copy(h2, rc2); err != nil {
		rc2.Close()
		fc.Error = fmt.Sprintf("reread: %v", err)
		return fc
	}
	rc2.Close()
	fc.SecondPassSHA256 = hex.EncodeToString(h2.Sum(nil))
	fc.HashMismatch = fc.SecondPassSHA256 != fc.ExpectedSHA256
	if fc.HashMismatch {
		fc.Error = "second read digest differs from first read"
	}
	return fc
}
