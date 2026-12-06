package core

import (
	"context"
	"io"
	"os"
	"strings"
	"testing"
	"time"
)

func osReadFile(p string) ([]byte, error) { return os.ReadFile(p) }

// fakeRepo implements Repository with in-memory data and call recording.
type fakeRepo struct {
	snaps     []Snapshot
	files     map[string][]BackupFile // snapshot ID → files
	contents  map[string]string      // "snapID|path" → content
	openCalls int
	failOpen  map[string]bool // "snapID|path" → fail opens
}

func (f *fakeRepo) Kind() RepositoryKind { return KindRestic }

func (f *fakeRepo) Snapshots(ctx context.Context) ([]Snapshot, error) {
	return f.snaps, nil
}

func (f *fakeRepo) ListFiles(ctx context.Context, snap Snapshot) ([]BackupFile, error) {
	return f.files[snap.ID], nil
}

func (f *fakeRepo) OpenFile(ctx context.Context, snap Snapshot, path string) (io.ReadCloser, error) {
	f.openCalls++
	key := snap.ID + "|" + path
	if f.failOpen[key] {
		return nil, io.ErrUnexpectedEOF
	}
	c, ok := f.contents[key]
	if !ok {
		return nil, &osMissing{path}
	}
	return io.NopCloser(strings.NewReader(c)), nil
}

type osMissing struct{ path string }

func (o *osMissing) Error() string { return "missing: " + o.path }

// buildFake constructs a two-snapshot repo with 6 files each.
func buildFake() *fakeRepo {
	now := time.Now().UTC()
	snaps := []Snapshot{
		{ID: "newest", Time: now.Add(-1 * time.Hour), Host: "h1"},
		{ID: "older", Time: now.Add(-72 * time.Hour), Host: "h1"},
	}
	files := map[string][]BackupFile{}
	contents := map[string]string{}
	for _, sid := range []string{"newest", "older"} {
		for i := 0; i < 6; i++ {
			p := "docs/file-" + string(rune('a'+i)) + ".txt"
			files[sid] = append(files[sid], BackupFile{Path: p, Size: int64(10 + i)})
			contents[sid+"|"+p] = "content-" + sid + "-" + p
		}
	}
	return &fakeRepo{snaps: snaps, files: files, contents: contents}
}

func TestEngineCheckOK(t *testing.T) {
	repo := buildFake()
	e := Engine{Repo: repo, Sampler: SpreadSampler{Seed: 1}, SecondReads: true}
	opt := Options{SampleCount: 4}
	res, err := e.Run(context.Background(), opt, false, "")
	if err != nil {
		t.Fatal(err)
	}
	if res.Report.Status != StatusOK {
		t.Fatalf("status = %s, want ok; files=%+v", res.Report.Status, res.Report.Files)
	}
	if res.Report.FilesChecked != 4 {
		t.Fatalf("checked %d, want 4", res.Report.FilesChecked)
	}
	if repo.openCalls != 8 { // 4 samples × 2 reads
		t.Fatalf("openCalls = %d, want 8", repo.openCalls)
	}
	// Determinism: same seed ⇒ same samples.
	res2, err := e.Run(context.Background(), opt, false, "")
	if err != nil {
		t.Fatal(err)
	}
	for i := range res.Report.Files {
		if res.Report.Files[i].Path != res2.Report.Files[i].Path {
			t.Fatalf("nondeterministic sample at %d: %s vs %s", i, res.Report.Files[i].Path, res2.Report.Files[i].Path)
		}
	}
}

func TestEngineDetectsCorruption(t *testing.T) {
	repo := buildFake()
	// Corrupt every other file's second read via failOpen on reopen: simulate
	// by failing the second open of the first sampled file only.
	e := Engine{Repo: repo, Sampler: SpreadSampler{Seed: 1}, SecondReads: true}
	opt := Options{SampleCount: 4}
	res, err := e.Run(context.Background(), opt, false, "")
	if err != nil {
		t.Fatal(err)
	}
	// All healthy: exercise failure path with a fresh repo whose opens fail.
	repo2 := buildFake()
	repo2.failOpen = map[string]bool{}
	for _, f := range res.Report.Files {
		repo2.failOpen[f.SnapshotID+"|"+f.Path] = true
	}
	res2, err := Engine{Repo: repo2, Sampler: SpreadSampler{Seed: 1}, SecondReads: true}.
		Run(context.Background(), opt, false, "")
	if err != nil {
		t.Fatal(err)
	}
	if res2.Report.Status != StatusFailed || res2.Report.FilesFailed == 0 {
		t.Fatalf("status = %s failed=%d, want failed>0", res2.Report.Status, res2.Report.FilesFailed)
	}
}

func TestEngineDegradedOnStaleSnapshot(t *testing.T) {
	repo := buildFake()
	e := Engine{Repo: repo, Sampler: SpreadSampler{Seed: 1}, SecondReads: false}
	// Newest snapshot is 1h old; threshold 30m ⇒ degraded.
	opt := Options{SampleCount: 2, MaxAge: 30 * time.Minute}
	res, err := e.Run(context.Background(), opt, false, "")
	if err != nil {
		t.Fatal(err)
	}
	if res.Report.Status != StatusDegraded {
		t.Fatalf("status = %s, want degraded", res.Report.Status)
	}
	if !res.Report.Fresh == false || res.Report.Fresh {
		t.Fatal("Fresh must be false")
	}
}

func TestEngineDrillExtracts(t *testing.T) {
	repo := buildFake()
	dir := t.TempDir()
	e := Engine{Repo: repo, Sampler: SpreadSampler{Seed: 2}, SecondReads: false}
	res, err := e.Run(context.Background(), Options{SampleCount: 3}, true, dir)
	if err != nil {
		t.Fatal(err)
	}
	if res.Report.Status != StatusOK {
		t.Fatalf("status = %s", res.Report.Status)
	}
	for _, f := range res.Report.Files {
		if f.ExtractedTo == "" {
			t.Fatalf("file %s not extracted", f.Path)
		}
		got, err := osReadFile(f.ExtractedTo)
		if err != nil {
			t.Fatalf("read extracted %s: %v", f.ExtractedTo, err)
		}
		if want := repo.contents[f.SnapshotID+"|"+f.Path]; string(got) != want {
			t.Fatalf("extracted content mismatch for %s", f.Path)
		}
	}
}

func TestSamplerSpread(t *testing.T) {
	repo := buildFake()
	s := SpreadSampler{Seed: 0}
	samples := s.Sample(repo.snaps, repo.files)
	if len(samples) != 12 { // 6 files × 2 snapshots, ordered pass-by-pass
		t.Fatalf("got %d samples, want 12", len(samples))
	}
	// Pass 1 draws from both snapshots (spread first).
	sawNewest, sawOlder := false, false
	for _, smp := range samples[:2] {
		if smp.SnapshotID == "newest" { sawNewest = true }
		if smp.SnapshotID == "older" { sawOlder = true }
	}
	if !sawNewest || !sawOlder {
		t.Fatalf("first pass must spread across snapshots: %+v", samples[:2])
	}
	// No duplicates.
	seen := map[string]bool{}
	for _, smp := range samples {
		k := smp.SnapshotID + "|" + smp.Path
		if seen[k] {
			t.Fatal("duplicate sample: " + k)
		}
		seen[k] = true
	}
}

// flakyRepo returns different content on the second read of one file,
// simulating a backup layer that silently serves inconsistent data.
type flakyRepo struct {
	*fakeRepo
	flakyOpens int // opens counted only for flakyPath
}

var flakyPath string

func (f *flakyRepo) OpenFile(ctx context.Context, snap Snapshot, path string) (io.ReadCloser, error) {
	if path == flakyPath {
		f.flakyOpens++
		if f.flakyOpens%2 == 0 { // second read of flakyPath
			return io.NopCloser(strings.NewReader("TAMPERED-BYTES")), nil
		}
	}
	// Bypass the shared openCalls counter with a direct content read.
	c, ok := f.contents[snap.ID+"|"+path]
	if !ok {
		return nil, &osMissing{path}
	}
	return io.NopCloser(strings.NewReader(c)), nil
}

func TestEngineDetectsSilentDataChange(t *testing.T) {
	repo := buildFake()
	// Pick a file that WILL be sampled: use the sampler itself.
	sampler := SpreadSampler{Seed: 1}
	samples := sampler.Sample(repo.snaps, repo.files)
	if len(samples) == 0 {
		t.Fatal("no samples")
	}
	flakyPath = samples[0].Path
	fr := &flakyRepo{fakeRepo: repo}
	e := Engine{Repo: fr, Sampler: sampler, SecondReads: true}
	res, err := e.Run(context.Background(), Options{SampleCount: 2}, false, "")
	if err != nil {
		t.Fatal(err)
	}
	if res.Report.FilesFailed == 0 || res.Report.Status != StatusFailed {
		t.Fatalf("silent tampering not detected: status=%s failed=%d files=%+v",
			res.Report.Status, res.Report.FilesFailed, res.Report.Files)
	}
	// The failure must be a hash mismatch, not an open error.
	for _, f := range res.Report.Files {
		if f.Path == flakyPath && !f.HashMismatch {
			t.Fatalf("expected hash mismatch on %s", flakyPath)
		}
	}
}

func TestMaskRepository(t *testing.T) {
	cases := map[string]string{
		"sftp:admin:secret@nas:/srv/backup":    "sftp:admin:***@nas:/srv/backup",
		"rest:https://u:p@rest.example.com/":   "rest:https://u:***@rest.example.com/",
		"/mnt/backups/repo":                    "/mnt/backups/repo",
		"H:/backups/repo":                      "H:/backups/repo",
	}
	for in, want := range cases {
		if got := MaskRepository(in); got != want {
			t.Errorf("MaskRepository(%q) = %q, want %q", in, got, want)
		}
	}
}
