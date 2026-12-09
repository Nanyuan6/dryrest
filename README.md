# dryrest

**Fire drills for your backups.** A backup you have never restored is a guess.

`dryrest` verifies that your backup repository can actually give your files
back — by sampling real files from your snapshots, streaming them out through
the backup tool itself, hashing the bytes **twice** with independent reads,
and (when drilling) extracting them into a sandbox before your next disaster
does it for you.

```
$ dryrest drill -n 20 -m 48h
dryrest 0.1.0 — drill on /mnt/backups/laptop

repository : /mnt/backups/laptop
snapshots  : 14 (newest 3h10m old)
samples    : 20 files, 41.3 MiB read
freshness  : ok (limit 2d00h)
verdict    : OK
```

## Why

Every backup tool happily reports "success" while writing. Almost none of
them prove the other direction: that your data **comes back**. Rot gets in
silently — bit rot on disk, a truncated upload, a mid-write crash, a cloud
bucket that quietly changed permissions. `restic check` validates pack
structure, but the only proof that a *file* survived is reading that file
out and comparing.

dryrest is the scheduled fire alarm for exactly that:

- **check** — sample N files across your snapshots, stream each one out,
  SHA-256 the bytes, then stream it **again** and compare. Silent
  inconsistency between two reads is caught.
- **drill** — everything check does, **plus** write the bytes into a
  sandbox directory tree, so you can open them yourself: run `dryrest drill
  --keep-sandbox` and poke your photos.
- **status** — last known verdict per repository, from the JSON report
  history. Wire it into cron/systemd and alert on non-OK exit codes
  (0 = ok, 1 = degraded/failed/error).

## Install

Grab a binary from [releases], or build from source (Go ≥ 1.24, zero third-party dependencies — `go build` works fully offline):

```sh
go build -ldflags "-s -w -X github.com/Nanyuan6/dryrest/core.Version=$(git describe --tags)" -o dryrest ./cmd/dryrest
```

You also need the `restic` binary on your `PATH` (dryrest drives it; it does
not link against restic).

## Usage

dryrest reads your existing restic environment — the same variables you
already use. **It never touches credentials**: no passwords are read,
stored, logged, or passed on a command line. They stay between restic and
your environment.

```sh
export RESTIC_REPOSITORY=/mnt/backups/laptop
export RESTIC_PASSWORD_FILE=~/.restic-pass       # or RESTIC_PASSWORD, AWS_*, B2_*, ...

# Verify 20 sampled files, require a snapshot newer than 48h
dryrest check -n 20 -m 48h

# Same, plus real extraction into a sandbox dir (kept for inspection)
dryrest drill -n 20 --keep-sandbox

# What does dryrest know about my repositories?
dryrest status
```

Exit codes are alert-friendly: `0` ok · `1` degraded (stale snapshots)
or failed (bad files) or error (repo unreachable). Reports are JSON,
one file per run, under `~/.dryrest/reports/`.

### Flags

```
-n, --count int          files to sample (default 10)
-m, --max-age duration   freshness threshold: 48h, 720h, or plain "14" (= 14h).
                          0 disables. Exceeding it degrades status even if
                          all sampled files verify.
    --snapshot-age dur   ignore snapshots older than this (0 = all)
    --seed int           rotate which files get sampled; keep default for
                          reproducible drills, change to widen coverage
    --single-read        skip the second independent read (faster, weaker)
-o, --report-dir path    where JSON reports go (default ~/.dryrest/reports)
    --keep-sandbox       (drill) keep the sandbox dir after the run
```

### Scheduling

Linux (systemd timer):

```ini
# /etc/systemd/system/dryrest.service
[Unit]
Description=dryrest backup fire drill

[Service]
Type=oneshot
Environment=RESTIC_REPOSITORY=/mnt/backups/laptop
Environment=RESTIC_PASSWORD_FILE=/root/.restic-pass
ExecStart=/usr/local/bin/dryrest drill -n 30 -m 48h
```

```ini
# /etc/systemd/system/dryrest.timer
[Timer]
OnCalendar=*-*-1,15 03:00
Persistent=true

[Install]
WantedBy=timers.target
```

Cron equivalent:

```cron
# Every Monday 03:00 — drill 30 files, require snapshot < 48h old
0 3 * * 1 RESTIC_REPOSITORY=/mnt/backups/laptop RESTIC_PASSWORD_FILE=/home/me/.restic-pass /usr/local/bin/dryrest drill -n 30 -m 48h
```

Windows (Task Scheduler):

```powershell
schtasks /Create /SC WEEKLY /D MON /ST 03:00 /TN "dryrest drill" /TR ^
  "cmd /c set RESTIC_REPOSITORY=H:\backups\laptop&& set RESTIC_PASSWORD_FILE=C:\Users\me\.restic-pass&& dryrest drill -n 30 -m 48h"
```

## How it works

1. `restic snapshots --json` → newest-first list; the newest one's age
   feeds the freshness status (backups that silently stopped are the most
   common failure mode).
2. `restic ls --json <snap>` → file list per snapshot.
3. Deterministic spread sampling: every snapshot gets sampled before any
   gets a second file; ordering within a snapshot is a stable hash of
   (snapshot, path), rotated by `--seed`.
4. `restic dump <snap> <path>` → stream the file bytes; hash on the fly
   (SHA-256). Drill mode mirrors the bytes into a sandbox tree
   (traversal-proof: sandbox stays inside its own directory).
5. A second, independent `restic dump` → hash again, compare. Two reads
   that disagree = FAILED, even when restic itself reports no error.
6. JSON report (with the repo name credential-masked) + human summary.

Everything is read-only with respect to your repository. The only writes
dryrest performs are its sandbox (drill mode) and its own report files.

## What dryrest is not

- Not a backup tool. It never writes to your repository.
- Not a replacement for `restic check` — different layer. dryrest proves
  *content* comes back; `restic check` proves pack/index *structure*. Use both.
- Not a restore tool. For full restores, use `restic restore` itself.

## Security & privacy

- Credentials pass through untouched: dryrest inherits your environment and
  restic reads it. Nothing is logged, stored, or forwarded.
- Report files mask any `user:password@` embedded in repository URLs.
- All verification is local. No network calls beyond what restic itself
  makes to reach your repository.

## Status & roadmap

`v0.1` — restic backend, check/drill/status, double-read verification,
freshness tracking, JSON reports.

Next: `borg` adapter (same core), exit-code hooks for healthchecks.io-style
pings, `--include/--exclude` path filters, HTML report view.

Contributions welcome — especially new repository adapters. The
`core.Repository` interface is the whole contract; `restic/` shows the
pattern end-to-end with tests.

## License

Apache-2.0. See [LICENSE](LICENSE).

---

# dryrest（中文说明）

**给你备份做"消防演习"的工具。** 从没恢复过的备份只是猜测。

`dryrest` 验证你的备份仓库真的能把文件还给你：从快照中抽样真实文件，
通过备份工具本身把字节流读出来，**独立读两次**做 SHA-256 对比；（演习
模式下）还会把它们真正提取到沙箱目录，在下次灾难替你做这件事之前。

```sh
export RESTIC_REPOSITORY=/mnt/backups/laptop
export RESTIC_PASSWORD_FILE=~/.restic-pass

dryrest drill -n 20 -m 48h   # 抽 20 个文件演习，要求快照新于 48 小时
dryrest status               # 查看各仓库最近一次演习结论
```

**设计原则：**
- **只读**：绝不写你的备份仓库；唯一写操作是演习沙箱和报告文件。
- **零依赖**：Go 标准库实现，无第三方包，离线可构建。
- **凭据零接触**：密钥只在你已有的环境变量里，restic 自己读取；
  dryrest 不读、不存、不记、不转发。
- **失败要吵**：非 OK 一律以退出码 1 结束，方便接 cron/systemd 告警；
  连运行失败本身也会留下一份 error 报告（静默失败是备份验证最大的敌人）。

用 [releases] 下载二进制，或从源码构建（Go ≥ 1.24）。欢迎贡献新的
仓库适配器（borg、kopia……）——`core.Repository` 接口就是全部契约，
`restic/` 目录是带测试的完整参考实现。

[releases]: https://github.com/Nanyuan6/dryrest/releases
