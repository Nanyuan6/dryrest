package core

import (
	"fmt"
	"hash/fnv"
	"sort"
)

// SpreadSampler selects samples that cover as many snapshots as possible,
// then widens coverage file by file.
//
// Files inside one snapshot are ordered by a stable hash of (snapshot, path).
// Selection proceeds in passes: pass k draws one file from every snapshot
// that still has files left (newest snapshot first), rotating the starting
// index by Seed. For a fixed (Seed, snapshots, files) the output is fully
// deterministic; different Seeds surface different files across runs.
//
// The returned list may exceed the caller's desired count; the engine caps it
// with Options.SampleCount, preserving the newest-first, spread-first order.
type SpreadSampler struct {
	Seed int64
}

// Sample implements Sampler.
func (s SpreadSampler) Sample(snapshots []Snapshot, files map[string][]BackupFile) []Sample {
	var withFiles []Snapshot
	ordered := make(map[string][]BackupFile, len(snapshots))
	for _, sn := range snapshots { // snapshots arrive newest-first
		fs := files[sn.ID]
		if len(fs) == 0 {
			continue
		}
		o := make([]BackupFile, len(fs))
		copy(o, fs)
		sort.SliceStable(o, func(i, j int) bool {
			ki, kj := pickKey(sn.ID, o[i].Path), pickKey(sn.ID, o[j].Path)
			if ki != kj {
				return ki < kj
			}
			return o[i].Path < o[j].Path
		})
		ordered[sn.ID] = o
		withFiles = append(withFiles, sn)
	}
	if len(withFiles) == 0 {
		return nil
	}

	maxLen := 0
	for _, sn := range withFiles {
		if len(ordered[sn.ID]) > maxLen {
			maxLen = len(ordered[sn.ID])
		}
	}

	var out []Sample
	for k := 0; k < maxLen; k++ {
		for _, sn := range withFiles {
			o := ordered[sn.ID]
			if k >= len(o) {
				continue
			}
			idx := (int(s.Seed) + k) % len(o)
			if idx < 0 {
				idx += len(o)
			}
			out = append(out, Sample{SnapshotID: sn.ID, Path: o[idx].Path})
		}
	}
	return out
}

func pickKey(snapID, path string) uint32 {
	h := fnv.New32a()
	fmt.Fprintf(h, "%s|%s", snapID, path)
	return h.Sum32()
}
