# dokoker

English | [日本語](README.ja.md)

> The name is a pun on Japanese *dokokā*どこかー, "somewhere… now where was it?") and docker. As in: wasn't that image used somewhere?

A `docker compose` wrapper that records which images each compose project
uses, builds a reference graph from those records, and lets you detect and
remove images nothing references anymore (orphans).

The goal is to find images that nobody uses but that never get cleaned up —
like base images left behind even after `down --rmi all`.

## Prerequisites

- `docker`, `docker compose`, and `docker context` available

## Install

Grab a binary from [Releases](https://github.com/yukitaka/dokoker/releases), or:

```sh
go install github.com/yukitaka/dokoker@latest
```

From source:

```sh
go build -o dokoker .
```

Nix (flake):

```sh
nix run github:yukitaka/dokoker -- orphans
nix profile install github:yukitaka/dokoker
```

## Usage

```sh
# Passes straight through to docker compose (exit code preserved)
dokoker compose up -d
dokoker compose -f other.yml -p myproj --profile debug up -d

# TUI: browse every image with its reference evidence (which
# project/config/container/pin references it and when), multi-select
# deletion and pinning
dokoker tui

# Wrap docker build / buildx: records each -t/--tag with the image ID
# it produced, so push/test tags built outside compose are not orphans
dokoker build -t myapp:latest .
dokoker buildx build -t registry.example.com/myapp:latest --push .

# Show the recorded project -> image reference graph
dokoker refs

# Detect orphan images
dokoker orphans
dokoker orphans -q                # image IDs only (for xargs docker rmi etc.)
dokoker orphans --min-age 24h     # skip recently created images

# Remove orphan images (with confirmation; -f to skip)
dokoker prune

# Explicitly protect images that references can't observe
# (e.g. build-only base images)
dokoker pin golang:1.26
dokoker unpin golang:1.26

# Drop a project's records
dokoker forget myproj
```

## How references are recorded (inspect × compose model analysis)

After a successful `up` / `create` / `start` / `restart` / `run` / `build` /
`pull`, references are recorded two ways:

| Reference class | Source | Match key |
|---|---|---|
| What actually ran | `docker inspect` of the project's containers | image ID (sha256) |
| What the project would use | `compose config --images` with **every profile enabled** | image name (normalized) |
| Built outside compose | `-t`/`--tag` of `dokoker build` / `dokoker buildx build` | image ID (sha256) |
| Build-only / exceptions | `dokoker pin` | name or ID |

Record hierarchy:

```
docker context
  └─ compose project
       ├─ observed configuration A  (compose.yml)          ← per -f combination
       ├─ observed configuration B  (compose.yml+gpu.yml)
       └─ services                                          ← runtime observations (incl. run)
references = image names of all observed configurations
           ∪ IDs/names of all services ∪ pins
```

- Inspect records are **replaced per service**. An image ID made stale by a
  rebuild drops out of the record the next time that service starts, and
  becomes an orphan. Services not part of this invocation (other profiles)
  keep their records.
- Config sweeps are **replaced per configuration** (per `-f` combination).
  Starting the project with a different `-f` set preserves previously
  observed configurations; references are the union across all of them.
- The config sweep first enumerates profiles via `config --profiles`, so
  image names of profile-only services that have never started are still
  recorded. The sweep runs right after your command in the same shell
  environment, so `${TAG}`-style interpolation resolves exactly as it did
  for the command itself.
- Name matching is normalized (`:latest` completion, `docker.io/library/`
  stripping).
- Build records are **replaced per tag** and match by image ID, so every
  tag sharing that ID (e.g. a registry tag added with `docker tag`) is
  protected too. A record counts as evidence only while the tag still
  points at the image it produced: rebuilding the tag (via dokoker or not)
  or removing it lets the superseded image become an orphan.

Orphan detection:

```
orphan = image ID not recorded
       AND repo:tag matches no recorded name
       AND used by no container (including stopped ones)
       AND not pinned
```

## TUI

`dokoker tui` lists every image with its status (ORPHAN / in-use / pinned /
refs:N) and last referenced date. The bottom pane shows the cursor row's
reference evidence — which project's which configuration referenced it, and
when. **Deletion always goes through your selection and confirmation.**

Keys: `↑/↓` move · `space` select · `a` select all orphans · `n` clear ·
`o` orphans only · `p` pin/unpin · `d` delete selection (with confirmation) ·
`r` refresh · `q` quit

## Where records are stored

In order of precedence:

1. `$DOKOKER_DATA_DIR`
2. `$XDG_DATA_HOME/dokoker`
3. The platform's standard data directory
   - Linux: `~/.local/share/dokoker`
   - macOS: `~/Library/Application Support/dokoker`
   - Windows: `%LocalAppData%\dokoker`

`records.json` is keyed docker context → project → services/configurations
(image IDs differ per daemon, hence the per-context split).

## Behavior notes and limitations

- `compose down` keeps the project's records. For projects you no longer
  use, `dokoker forget` drops the records and their images become orphan
  candidates.
- Recording failures never affect the wrapped command's result (only a
  warning on stderr).
- `orphans` / `prune` operate on the current docker context only.
- Base images used only at build time (Dockerfile `FROM`) appear in neither
  containers nor `config --images`, so they cannot be observed. Pin them
  with `dokoker pin` if you want to keep them as cache (if you *want* them
  detected, that's the default behavior).
- `--min-age` is based on the image **creation time** (same as docker
  prune's `--filter until`). Reproducibly built images have their creation
  time fixed to e.g. 1980-01-01, so they are not excluded even right after
  a pull.

## License

MIT — see [LICENSE](LICENSE).
