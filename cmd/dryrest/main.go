package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/Nanyuan6/dryrest/core"
	"github.com/Nanyuan6/dryrest/restic"
)

const usage = `dryrest — fire drills for your backups.

Verify that your backup repository can actually give your files back:
sample files from snapshots, stream them out, hash the bytes twice, and
(when drilling) restore them into a sandbox before your next disaster does.

Usage:
  dryrest check [flags]     verify sampled files (streams only, no writes)
  dryrest drill [flags]     restore sampled files into a sandbox dir
  dryrest status [flags]    show latest report per repository
  dryrest version           print version

Flags:
  -n, --count int            files to sample (default 10; minimum 1)
  -m, --max-age duration     snapshot freshness threshold, e.g. 48h or 720h
                             (0 = no threshold; status degrades when exceeded)
      --snapshot-age dur     ignore snapshots older than this (0 = all)
      --seed int             sampler seed; change it to rotate sampled files
      --single-read          skip the second independent read (faster, weaker)
  -o, --report-dir path      where reports are written
                             (default: ~/.dryrest/reports on Windows:
                             %%USERPROFILE%%\\.dryrest\\reports)
      --repo kind            backup tool: restic (default)
      --keep-sandbox         (drill) do not delete the sandbox dir afterwards
  -h, --help                 show this help

Authentication is passed through to the backup tool's own environment
variables (e.g. RESTIC_REPOSITORY, RESTIC_PASSWORD_FILE). dryrest never
reads, stores, or logs credentials.

Examples:
  RESTIC_REPOSITORY=/backups/laptop RESTIC_PASSWORD_FILE=~/pw.txt \
    dryrest drill -n 20 -m 48h
  dryrest status
`

type flagSet struct {
	count        int
	maxAge       time.Duration
	snapshotAge  time.Duration
	seed         int64
	singleRead   bool
	reportDir    string
	repoKind     string
	keepSandbox  bool
}

func main() {
	args := os.Args[1:]
	if len(args) == 0 {
		os.Stderr.WriteString(usage)
		os.Exit(2)
	}
	cmd, rest := args[0], args[1:]
	switch cmd {
	case "version", "--version", "-v":
		fmt.Printf("dryrest %s (%s/%s)\n", core.Version, runtime.GOOS, runtime.GOARCH)
		return
	case "help", "--help", "-h":
		os.Stdout.WriteString(usage)
		return
	case "status":
		fs, err := parseFlags(rest)
		if err != nil {
			die(err)
		}
		statusCmd(fs)
	case "check", "drill":
		fs, err := parseFlags(rest)
		if err != nil {
			die(err)
		}
		runCmd(cmd, fs)
	default:
		die(fmt.Errorf("unknown command %q (see dryrest --help)", cmd))
	}
}

func die(err error) {
	fmt.Fprintf(os.Stderr, "dryrest: %v\n", err)
	os.Exit(1)
}

func defaultReportDir() string {
	if runtime.GOOS == "windows" {
		if up := os.Getenv("USERPROFILE"); up != "" {
			return filepath.Join(up, ".dryrest", "reports")
		}
	}
	if home, err := os.UserHomeDir(); err == nil {
		return filepath.Join(home, ".dryrest", "reports")
	}
	return ".dryrest-reports"
}

func parseFlags(args []string) (*flagSet, error) {
	fs := &flagSet{count: 10, repoKind: "restic"}
	i := 0
	need := func(flag string) (string, error) {
		i++
		if i >= len(args) {
			return "", fmt.Errorf("flag %s needs a value", flag)
		}
		return args[i], nil
	}
	for ; i < len(args); i++ {
		a := args[i]
		name := strings.TrimPrefix(a, "-")
		long := strings.TrimPrefix(name, "-")
		switch long {
		case "n", "count":
			v, err := need(a)
			if err != nil {
				return nil, err
			}
			n, err := parseInt(v)
			if err != nil || n < 1 {
				return nil, fmt.Errorf("-n/--count must be a positive integer, got %q", v)
			}
			fs.count = n
		case "m", "max-age":
			v, err := need(a)
			if err != nil {
				return nil, err
			}
			d, err := parseDuration(v)
			if err != nil || d < 0 {
				return nil, fmt.Errorf("-m/--max-age must be a duration like 48h or 720h, got %q", v)
			}
			fs.maxAge = d
		case "snapshot-age":
			v, err := need(a)
			if err != nil {
				return nil, err
			}
			d, err := parseDuration(v)
			if err != nil || d < 0 {
				return nil, fmt.Errorf("--snapshot-age must be a duration like 168h, got %q", v)
			}
			fs.snapshotAge = d
		case "seed":
			v, err := need(a)
			if err != nil {
				return nil, err
			}
			s, err := parseInt(v)
			if err != nil {
				return nil, fmt.Errorf("--seed must be an integer, got %q", v)
			}
			fs.seed = int64(s)
		case "single-read":
			fs.singleRead = true
		case "o", "report-dir":
			v, err := need(a)
			if err != nil {
				return nil, err
			}
			fs.reportDir = v
		case "repo":
			v, err := need(a)
			if err != nil {
				return nil, err
			}
			if v != "restic" {
				return nil, fmt.Errorf("unsupported --repo kind %q (supported: restic)", v)
			}
		case "keep-sandbox":
			fs.keepSandbox = true
		case "h", "help":
			os.Stdout.WriteString(usage)
			os.Exit(0)
		default:
			return nil, fmt.Errorf("unknown flag %q (see dryrest --help)", a)
		}
	}
	if fs.reportDir == "" {
		fs.reportDir = defaultReportDir()
	}
	return fs, nil
}

func parseInt(s string) (int, error) {
	var n int
	if _, err := fmt.Sscanf(s, "%d", &n); err != nil {
		return 0, err
	}
	return n, nil
}

// parseDuration accepts plain hours like "48" (interpreted as hours, the way
// people think about backup freshness) in addition to Go duration syntax.
func parseDuration(s string) (time.Duration, error) {
	if d, err := time.ParseDuration(s); err == nil {
		return d, nil
	}
	if h, err := parseInt(s); err == nil {
		return time.Duration(h) * time.Hour, nil
	}
	return 0, fmt.Errorf("not a duration")
}

func runCmd(cmd string, fs *flagSet) {
	if os.Getenv("RESTIC_REPOSITORY") == "" {
		die(fmt.Errorf("RESTIC_REPOSITORY is not set; point it at your repository (dryrest reads it, restic uses it, it never leaves this process)"))
	}
	repoStr := os.Getenv("RESTIC_REPOSITORY")
	masked := core.MaskRepository(repoStr)

	repo := &restic.Repo{Runner: restic.Binary{}}
	engine := core.Engine{Repo: repo, Sampler: core.SpreadSampler{Seed: fs.seed}, MaxAge: fs.maxAge, SecondReads: !fs.singleRead}
	opt := core.Options{SampleCount: fs.count, MaxSnapshotAge: fs.snapshotAge, MaxAge: fs.maxAge, SecondReads: !fs.singleRead}

	drill := cmd == "drill"
	var sandbox string
	if drill {
		base, err := os.MkdirTemp("", "dryrest-drill-")
		if err != nil {
			die(fmt.Errorf("create sandbox: %w", err))
		}
		sandbox = base
		defer func() {
			if !fs.keepSandbox {
				os.RemoveAll(sandbox)
			} else {
				fmt.Printf("sandbox kept at: %s\n", sandbox)
			}
		}()
	}

	start := time.Now()
	fmt.Printf("dryrest %s — %s on %s\n", core.Version, cmd, masked)
	if drill {
		fmt.Printf("sandbox: %s\n", sandbox)
	}

	res, err := engine.Run(context.Background(), opt, drill, sandbox)
	if err != nil {
		// Persist the error report too: silent failures are the enemy.
		rep := core.Report{
			Version: core.Version, StartedAt: start.UTC(), FinishedAt: time.Now().UTC(),
			Command: cmd, Kind: "restic", Repository: masked, MaskedRepository: masked,
			Drill: drill, Status: core.StatusError, Error: err.Error(),
		}
		if p, werr := core.SaveReport(fs.reportDir, rep); werr == nil {
			fmt.Printf("report saved: %s\n", p)
		}
		die(err)
	}

	rep := res.Report
	rep.Repository = masked
	rep.MaskedRepository = masked
	path, err := core.SaveReport(fs.reportDir, rep)
	if err != nil {
		fmt.Fprintf(os.Stderr, "warning: could not save report: %v\n", err)
	}
	printResult(rep, fs)
	if path != "" {
		fmt.Printf("report: %s\n", path)
	}
	if rep.Status != core.StatusOK {
		os.Exit(1)
	}
}

func statusCmd(fs *flagSet) {
	reps, err := core.LoadReports(fs.reportDir)
	if err != nil {
		die(fmt.Errorf("no reports found in %s: %v", fs.reportDir, err))
	}
	if len(reps) == 0 {
		fmt.Printf("no reports yet in %s — run a check or drill first\n", fs.reportDir)
		return
	}
	// Latest per repository.
	type key struct{ kind, masked string }
	latest := map[key]core.Report{}
	for _, r := range reps { // newest first
		k := key{r.Kind, r.MaskedRepository}
		if _, seen := latest[k]; !seen {
			latest[k] = r
		}
	}
	fmt.Printf("%-6s %-7s %-18s %-12s %s\n", "STATUS", "CMD", "WHEN", "SAMPLES", "REPOSITORY")
	for k, r := range latest {
		fmt.Printf("%-6s %-7s %-18s %-12s %s\n",
			strings.ToUpper(string(r.Status)), r.Command,
			r.StartedAt.Local().Format("2006-01-02 15:04"),
			fmt.Sprintf("%d/%d ok", r.FilesChecked-r.FilesFailed, r.FilesChecked),
			k.masked)
	}
}

func printResult(rep core.Report, fs *flagSet) {
	fmt.Println()
	fmt.Printf("repository : %s\n", rep.MaskedRepository)
	fmt.Printf("snapshots  : %d (newest %s old)\n", len(rep.Snapshots), core.FormatAge(rep.NewestSnapshotAge))
	fmt.Printf("samples    : %d files, %s read\n", rep.FilesChecked, humanBytes(rep.BytesRead))
	fmt.Printf("freshness  : %s (limit %s)\n", yesNo(rep.Fresh), limitOrUnlimited(fs.maxAge))
	if rep.FilesFailed > 0 {
		fmt.Printf("FAILURES   : %d\n", rep.FilesFailed)
		for _, f := range rep.Files {
			if !f.OK() {
				fmt.Printf("  ✗ %s@%s — %s\n", f.Path, f.SnapshotID, firstLine(f.Error))
			}
		}
	}
	fmt.Printf("verdict    : %s\n", strings.ToUpper(string(rep.Status)))
}

func yesNo(b bool) string { if b { return "ok" }; return "STALE" }
func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 { return s[:i] }
	return s
}
func limitOrUnlimited(d time.Duration) string {
	if d <= 0 { return "none" }
	return core.FormatAge(d)
}
func humanBytes(n int64) string {
	switch {
	case n >= 1<<30: return fmt.Sprintf("%.1f GiB", float64(n)/(1<<30))
	case n >= 1<<20: return fmt.Sprintf("%.1f MiB", float64(n)/(1<<20))
	case n >= 1<<10: return fmt.Sprintf("%.1f KiB", float64(n)/(1<<10))
	default: return fmt.Sprintf("%d B", n)
	}
}
