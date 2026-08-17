# dokoker

English | [日本語](README.ja.md)

**Find Docker images that are no longer needed—without guessing what still uses
them.**

`dokoker` wraps `docker compose` and remembers the images used by each Compose
project. It then combines those records with the containers currently known to
Docker, so you can review and remove images that nothing references anymore.

The name combines Docker with the Japanese _dokokā_ (どこかー): “Wasn't that
image used somewhere?”

## Quick start

### 1. Install

You need `docker`, `docker compose`, and `docker context`.

Download a binary from [Releases](https://github.com/yukitaka/dokoker/releases),
or install with Go:

```sh
go install github.com/yukitaka/dokoker@latest
```

Nix users can run or install the flake:

```sh
nix run github:yukitaka/dokoker -- orphans
nix profile install github:yukitaka/dokoker
```

To build the current checkout instead:

```sh
go build -o dokoker .
```

### 2. Use it in place of `docker compose`

```sh
dokoker compose up -d
```

Everything after `compose` is passed through unchanged, including `-f`, `-p`,
and profiles. The wrapped command's exit code is preserved.

```sh
dokoker compose -f compose.yml -f compose.gpu.yml --profile gpu up -d
```

After successful `up`, `create`, `start`, `restart`, `run`, `build`, and `pull`
commands, dokoker updates that project's image references automatically.

### 3. Review your images

For an interactive view:

```sh
dokoker tui
```

The TUI shows every image, its status, and the evidence for keeping it. Press
`a` to select all orphans, then `d` to review and confirm deletion.

Prefer a regular command?

```sh
dokoker images                  # all images and their status
dokoker orphans                 # only deletion candidates
dokoker orphans --min-age 24h   # ignore recently created images
dokoker prune                   # review and confirm removal
```

`images` and `orphans` never delete anything. `prune` asks for confirmation; use
`-f` only when you intentionally want to skip it.

## Before your first cleanup

Dokoker can observe Compose configuration, built tags, and containers, but it
cannot see images used only inside a Dockerfile, such as a `FROM` image kept as
build cache. Pin anything you want to protect:

```sh
dokoker pin golang:1.26
dokoker unpin golang:1.26
```

Records remain after `compose down`, so a temporarily stopped project stays
protected. When a project is gone for good, remove its records explicitly:

```sh
dokoker forget my-project
```

Its images are then eligible to become orphans if nothing else references them.

## Common workflows

### Build outside Compose

Use the build wrappers to keep images built for testing or pushing from being
mistaken for orphans:

```sh
dokoker build -t myapp:latest .
dokoker buildx build -t registry.example.com/myapp:latest --push .
```

Each `-t`/`--tag` is recorded with the image ID it produced. If the tag later
points to a new image or is removed, the old image can become an orphan.

### Use the TUI

| Key       | Action                            |
| --------- | --------------------------------- |
| `↑` / `↓` | Move                              |
| `space`   | Toggle selection                  |
| `a`       | Select all orphans                |
| `n`       | Clear selection                   |
| `o`       | Show only orphans                 |
| `p`       | Pin or unpin the current image    |
| `d`       | Review and delete selected images |
| `r`       | Refresh                           |
| `q`       | Quit                              |

Deletion always requires an explicit selection and confirmation.

### Use scripts or agents

Read commands support `--json`; `images --json` provides the same image and
reference evidence as the TUI without requiring a terminal.

```sh
dokoker images --json
dokoker orphans --json
dokoker refs --json
dokoker prune -f --json
```

Every JSON payload includes `"schema_version": 1` and the Docker `"context"` it
describes. Collections are always arrays and are sorted for stable output. New
fields may be added without changing the schema version; incompatible changes
will increment it. Image evidence has one of these kinds: `container`,
`service`, `config`, `build`, or `pin`.

For CI, `--exit-code` distinguishes “orphans found” from an error:

```sh
dokoker orphans -q --exit-code
# 0: no orphans, 3: orphans found, 1: runtime error, 2: usage error
```

When stdin is not a terminal, `prune` requires `-f`. `prune --json` also
requires `-f`, keeping confirmation text out of the JSON stream.

To give a coding agent dokoker-specific operating instructions:

```sh
dokoker skill --install
```

This writes `.claude/skills/dokoker/SKILL.md`. Use `--dir` to choose another
directory, or `--force` to overwrite an existing file.

## Command reference

| Command                                                      | Purpose                                               |
| ------------------------------------------------------------ | ----------------------------------------------------- |
| `dokoker compose [ARGS...]`                                  | Run Docker Compose and record its image references    |
| `dokoker build [ARGS...]`                                    | Run `docker build` and record tagged outputs          |
| `dokoker buildx [ARGS...]`                                   | Run `docker buildx` and record tagged outputs         |
| `dokoker tui`                                                | Interactively inspect, pin, and delete images         |
| `dokoker images [--json]`                                    | List every image with status and evidence             |
| `dokoker refs [--json]`                                      | Show the recorded project-to-image graph              |
| `dokoker orphans [-q\|--json] [--min-age DUR] [--exit-code]` | List orphan images                                    |
| `dokoker prune [-f] [--json] [--min-age DUR]`                | Remove orphan images                                  |
| `dokoker pin IMAGE...`                                       | Protect images that automatic tracking cannot observe |
| `dokoker unpin IMAGE...`                                     | Remove protection                                     |
| `dokoker forget PROJECT`                                     | Remove one project's records                          |
| `dokoker skill [--install]`                                  | Print or install the agent skill                      |

Run `dokoker help` for the complete built-in help.

## How orphan detection works

Dokoker records several independent kinds of evidence:

| Evidence                         | Where it comes from                                   | Matched by            |
| -------------------------------- | ----------------------------------------------------- | --------------------- |
| Images actually run by a service | `docker inspect` on project containers                | Image ID              |
| Images declared by the project   | `compose config --images`, with every profile enabled | Normalized image name |
| Images built outside Compose     | Tags passed to `dokoker build` or `dokoker buildx`    | Image ID              |
| Explicit exceptions              | `dokoker pin`                                         | Name or ID            |

An image is an orphan only when all of the following are true:

```text
its ID is not recorded
AND none of its repository tags matches a recorded name
AND no container, including a stopped container, uses it
AND it is not pinned
```

Service observations are replaced the next time that service starts, allowing an
image superseded by a rebuild to become an orphan. Compose configuration is
stored per `-f` combination, so configurations used at different times remain
protected until the project is forgotten. Image names are normalized by adding
`:latest` where needed and ignoring the `docker.io/library/` prefix.

If reference recording fails, dokoker prints a warning but preserves the wrapped
Docker command's result.

## Data and Docker contexts

Records are separated by Docker context because image IDs belong to a specific
daemon. `images`, `orphans`, and `prune` operate on the current context only.

`records.json` is stored in the first available location:

1. `$DOKOKER_DATA_DIR`
2. `$XDG_DATA_HOME/dokoker`
3. The platform data directory:
   - Linux: `~/.local/share/dokoker`
   - macOS: `~/Library/Application Support/dokoker`
   - Windows: `%LocalAppData%\dokoker`

`--min-age` uses the image creation time, like Docker's `--filter until`.
Reproducible images may have a deliberately old creation time, so this option
does not necessarily protect a newly pulled image. Use `pin` when protection
must be explicit.

## License

MIT — see [LICENSE](LICENSE).
