# Report format (v0.1)

Every `dryrest check` / `dryrest drill` run writes one JSON file:

```
<report-dir>/<command>-<UTC timestamp>-<repo name hash>.json
```

`<report-dir>` defaults to `~/.dryrest/reports`. The repo-name hash is a
stable 8-hex digest of the credential-masked repository string, so repeated
runs against one repository produce a queryable history (`dryrest status`
reads exactly these files, newest first).

## Schema

| Field | Type | Meaning |
|---|---|---|
| `version` | string | dryrest version that produced the report |
| `started_at` / `finished_at` | ISO 8601 | run bracket (UTC) |
| `command` | `"check"` \| `"drill"` | subcommand |
| `kind` | `"restic"` | backend adapter |
| `repository` | string | masked repo as printed to the user |
| `masked_repository` | string | credential-masked repository id |
| `drill` | bool | true when files were extracted to a sandbox |
| `snapshots` | array | snapshots considered, newest first |
| `files_checked` / `files_failed` | int | counts over `files` |
| `bytes_read` | int | total bytes streamed from the repo |
| `newest_snapshot_age_ns` | int | age of newest snapshot at run time |
| `freshness_limit_ns` | int | configured `-m` threshold (0 = none) |
| `fresh` | bool | false ⇒ status degrades to `degraded` |
| `status` | `ok` \| `degraded` \| `failed` \| `error` | overall verdict |
| `files[]` | array | per-file results (see below) |
| `error` | string | fatal error text when status = `error` |

Per-file entries (`files[]`):

| Field | Type | Meaning |
|---|---|---|
| `path` | string | path inside the snapshot (forward slashes) |
| `snapshot_id` | string | snapshot the file was sampled from |
| `extracted_to` | string | sandbox path (drill only) |
| `read_ok` | bool | first stream completed |
| `expected_sha256` | string | first-pass digest |
| `second_pass_sha256` | string | second independent read digest |
| `hash_mismatch` | bool | the two digests differ ⇒ failed |
| `bytes_read` | int | first-pass byte count |
| `error` | string | human-readable failure reason |

## Consuming reports

- Alert on `status != "ok"` (or on the process exit code: non-zero means
  degraded / failed / error).
- Trend `newest_snapshot_age_ns` across runs to catch backup jobs that
  silently stopped.
- Share safely: `repository` masks `user:password@`; file paths are as
  stored in the snapshot. Review before sharing a report publicly.
