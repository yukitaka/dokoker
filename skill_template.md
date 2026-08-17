---
name: dokoker
description: Find and remove Docker images that nothing references anymore, using dokoker's recorded compose reference graph. Use when asked to free disk space taken by Docker images, to check whether an image is still needed or safe to delete, or to find which compose project uses a given image.
---

# dokoker

`dokoker` wraps `docker compose` and records which images each compose project
uses. From those records it builds a reference graph, so an image with **no
reference evidence at all** — no recorded project (by image ID or name), no
container, no pin — is an _orphan_ and is safe to delete.

Records are stored per docker context in `records.json`, under
`$DOKOKER_DATA_DIR`, `$XDG_DATA_HOME/dokoker`, or `~/.local/share/dokoker`.
Never edit that file by hand; use the commands below.

## Read commands — always pass `--json`

| Goal                                         | Command                                |
| -------------------------------------------- | -------------------------------------- |
| Every image with the evidence for/against it | `dokoker images --json`                |
| Only the deletable ones                      | `dokoker orphans --json`               |
| Only orphans older than a day                | `dokoker orphans --json --min-age 24h` |
| Just the IDs, to pipe                        | `dokoker orphans -q`                   |
| The recorded project → image graph           | `dokoker refs --json`                  |

`dokoker tui` is an interactive full-screen browser. **Never run it** — it will
hang a non-interactive session. `dokoker images --json` has the same data.

## Write commands

| Goal                                                                 | Command                           |
| -------------------------------------------------------------------- | --------------------------------- |
| Delete every orphan                                                  | `dokoker prune -f --json`         |
| Protect an image references can't see (e.g. a build-only base image) | `dokoker pin golang:1.26`         |
| Undo that                                                            | `dokoker unpin golang:1.26`       |
| Drop a project's records (after deleting the project)                | `dokoker forget myproj`           |
| Record references while running compose                              | `dokoker compose up -d`           |
| Record a tag built outside compose                                   | `dokoker build -t myapp:latest .` |

`dokoker compose ARGS...` passes straight through to `docker compose ARGS...`
and preserves its exit code, so it is a drop-in replacement — but only runs
recorded through `dokoker` become evidence.

## Safety rules

1. **Deleting images is destructive and not undoable** (the image must be pulled
   or rebuilt again). Do not run `prune` unless the user asked for removal. Show
   `dokoker orphans` output and confirm first.
2. Prefer `--min-age 24h` so an image built or pulled minutes ago — possibly by
   work in progress — is not swept up.
3. If the user says an orphan is actually needed, `dokoker pin` it rather than
   excluding it by hand; the pin is what makes the protection stick.
4. An image can be an orphan simply because its project was never run through
   `dokoker compose`. Before recommending deletion, check `dokoker refs --json`
   for whether the relevant project is recorded at all.
5. In-use images (`"in_use": true`) are never orphans and `docker rmi` would
   fail on them.

## JSON contract

Every `--json` payload has `"schema_version": 1` and `"context"` (the docker
context the answer is about). The version is bumped only on incompatible
changes.

`dokoker images --json` → `"images"`, and `dokoker orphans --json` →
`"orphans"`, both arrays of:

```json
{
  "id": "sha256:...",
  "short_id": "a1b2c3d4e5f6",
  "repository": "myapp",
  "tag": "latest",
  "ref": "myapp:latest",
  "rmi_target": "myapp:latest",
  "size": "412MB",
  "created": "2026-08-17T14:26:41Z",
  "last_referenced": "2026-08-17T14:30:00Z",
  "dangling": false,
  "orphan": false,
  "in_use": true,
  "pinned": false,
  "evidence": [
    { "kind": "container", "detail": "used by container myproj-web-1" },
    {
      "kind": "config",
      "detail": "config myproj [compose.yml]",
      "last_seen": "2026-08-17T14:30:00Z"
    }
  ]
}
```

`evidence[].kind` is one of:

- `container` — a container (running or stopped) uses this image right now
- `service` — a recorded compose service ran this exact image ID
- `config` — a recorded `compose config --images` sweep names this image
- `build` — `dokoker build`/`buildx` produced this image for a tag that still
  points at it
- `pin` — the user explicitly protected it

An empty `evidence` array is exactly what `"orphan": true` means, so `evidence`
is the answer to "why is this image being kept?".

`dokoker prune --json` → `{"removed": [...], "failed": [...]}`, each entry
`{"id", "ref", "target", "output", "error"}`. Check `failed`: a non-empty
`failed` also makes the exit code 1.

`dokoker refs --json` → `"projects"` (each with `services`, `configs`),
`"builds"`, `"pins"` — all arrays, sorted, so output is stable across runs.

## Exit codes

| Code | Meaning                                                                      |
| ---- | ---------------------------------------------------------------------------- |
| 0    | success                                                                      |
| 1    | runtime error (docker unavailable, `rmi` failed, …)                          |
| 2    | usage error (bad flag, or `prune` without `-f` when stdin is not a terminal) |
| 3    | `orphans --exit-code` only: orphans were found                               |

`dokoker orphans --exit-code -q` is the cheapest "is there anything to clean
up?" check: exit 0 means nothing to do, exit 3 means there is.
