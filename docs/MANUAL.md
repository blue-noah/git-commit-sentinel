# git-commit-sentinel — user manual

Validates commit messages against [Conventional
Commits](https://www.conventionalcommits.org/) as a git `commit-msg` hook.

## Install

No Go toolchain needed — these scripts download the right release binary,
verify its checksum, and put it on `PATH` (no `sudo`/admin required).

Supported: macOS on Apple Silicon, Linux (x86-64 and arm64), Windows x64.
Intel Macs and Windows on ARM are **not supported** — the scripts stop
with an error there.

**macOS / Linux:**

```sh
curl --proto '=https' --tlsv1.2 -fsSL https://raw.githubusercontent.com/blue-noah/git-commit-sentinel/main/scripts/install.sh | sh
```

**Windows (PowerShell):**

```powershell
irm https://raw.githubusercontent.com/blue-noah/git-commit-sentinel/main/scripts/install.ps1 | iex
```

Installs the latest release to `~/.local/bin` (macOS/Linux) or
`%USERPROFILE%\bin` (Windows). Safe to re-run — won't duplicate a `PATH`
entry that's already there.

**Upgrade** by running the same command again: it replaces the binary in
place, and the hook keeps using it. Coming from v0.0.2 or earlier, also
re-run `git-commit-sentinel setup` once (`doctor` points this out).

The `PATH` change reaches **new** terminals only:

- **macOS / Linux**: open a new terminal before running
  `git-commit-sentinel` — or reload the shell file the installer names,
  e.g. `source ~/.zshrc`.
- **Windows**: the PowerShell window you installed from is updated right
  away; other open terminals and IDEs need a restart.

To pick a specific release or install location, set
`GIT_COMMIT_SENTINEL_VERSION` and/or `GIT_COMMIT_SENTINEL_INSTALL_DIR`. On
macOS/Linux set them on `sh`, after the pipe — before `curl` they would
only reach `curl`:

```sh
curl --proto '=https' --tlsv1.2 -fsSL https://raw.githubusercontent.com/blue-noah/git-commit-sentinel/main/scripts/install.sh | GIT_COMMIT_SENTINEL_VERSION=v0.0.4 GIT_COMMIT_SENTINEL_INSTALL_DIR="$HOME/bin" sh
```

```powershell
$env:GIT_COMMIT_SENTINEL_VERSION = "v0.0.4"; $env:GIT_COMMIT_SENTINEL_INSTALL_DIR = "C:\tools\bin"
irm https://raw.githubusercontent.com/blue-noah/git-commit-sentinel/main/scripts/install.ps1 | iex
```

<details>
<summary>Manual download, or building from source</summary>

Download a binary directly from the
[releases page](https://github.com/blue-noah/git-commit-sentinel/releases) —
pick `-darwin-arm64`, `-linux-amd64`, `-linux-arm64` or
`-windows-amd64.exe` — then `chmod +x` it (macOS/Linux) and place it on
`PATH` yourself. `SHA256SUMS.txt` in the same release lets you verify it:
`shasum -a 256 -c SHA256SUMS.txt` (macOS) or `sha256sum -c SHA256SUMS.txt`
(Linux).

With a Go toolchain instead:

```sh
go install github.com/blue-noah/git-commit-sentinel/cmd/git-commit-sentinel@latest
```

Replace `@latest` with a tag (e.g. `@v0.0.6`) to pin a version. From a
clone of this repository, `go install ./cmd/git-commit-sentinel` works
too.

Either way the binary goes to `$(go env GOBIN)`, or `$(go env GOPATH)/bin`
if `GOBIN` is unset.

</details>

## Activate

```sh
git-commit-sentinel setup
```

Installs the hook **globally** — every repository on the machine, no
per-repo step. Requires git ≥ 2.9.0.

For one repository only (different rules, or older git):

```sh
git-commit-sentinel setup -scope local
```

Safe to re-run: unchanged flags are a no-op, changed flags update the
install in place. Won't overwrite a hook it didn't create unless `-force`.

## On every commit

- **Valid** → proceeds silently.
- **`warn` violation** (e.g. trailing period) → printed, commit proceeds.
- **`error` violation** (e.g. wrong type) → commit **rejected**:

```
$ git commit -m "fixed a bug"
git-commit-sentinel: error: [format] header "fixed a bug" does not match
the expected format: <type>(<scope>)!: <description>

commit rejected — fix the errors above, or adjust a rule's level with:
  git config --global commitsentinel.rules.<rule> off|warn|error
```

Format: `<type>(<scope>)!: <description>` — scope and `!` (breaking
change) are optional. Example: `feat(auth)!: drop legacy tokens`.

## Diagnose problems

```sh
git-commit-sentinel doctor
```

Checks git version, binary on `PATH`, hook status (global + local),
effective config and telemetry delivery. `[FAIL]` = broken; `[WARN]` = worth a look, but commits
are still checked. Each line says how to fix it. Run this first whenever
the hook doesn't fire.

Under *effective configuration*, `[DIFF]` marks a setting that differs from
the built-in default: it shows the default and the gitconfig file that sets
it, and which file it overrides. Rule keys that match no rule, usually a
typo, are reported as `[WARN]`: the hook ignores them.

```text
[DIFF] header-length        off    (default warn; set in ~/.gitconfig)
[DIFF] types                [feat fix wip] (vs default: added wip; removed docs, ...; set in .git/config)
[DIFF] headerMaxLength      80     (default 100; set in .git/config, overriding ~/.gitconfig)
[WARN] commitsentinel.rules.header-lenght in ~/.gitconfig: no such rule, ignored (rules: ...)
```

To see what the hook itself does on a commit, set `GIT_COMMIT_SENTINEL_DEBUG=1`:

```sh
GIT_COMMIT_SENTINEL_DEBUG=1 git commit -m "feat: try"
```

Lines starting with `git-commit-sentinel: debug:` go to stderr. They show
the effective level of each rule, the types, every `commitsentinel` setting
with the file that sets it, and each telemetry step: the sink, whether the
http token is set (never its value), the queued event, then a delivery made
right away, in the foreground, with its outcome and `trace_id`. Without the
variable, the delivery runs in the background as usual. The author email is
never shown.

## Configuration

Lives in `git config`, section `commitsentinel` — no separate config file.
Global applies everywhere; local (inside a repo) overrides it there.

```sh
git config --global commitsentinel.types "feat,fix,docs,chore"
git config --global commitsentinel.headerMaxLength 72
git config --global commitsentinel.rules.<rule> off|warn|error
```

Or seed at setup time: `git-commit-sentinel setup -types "feat,fix" -rule
description-period=error`.

### Rules

| Rule | Default | Checks |
|---|---|---|
| `format` | error | header matches `<type>(<scope>)!: <description>` |
| `type` | error | type is in `commitsentinel.types` |
| `description-empty` | error | description is not empty |
| `description-period` | warn | description doesn't end with `.` |
| `header-length` | warn | header ≤ `commitsentinel.headerMaxLength` (100) |
| `body-blank-line` | warn | blank line separates header and body |

Default types: `feat fix docs style refactor perf test build ci chore
revert`.

## Usage telemetry

Off until your organization configures where events go; the binary never
phones home on its own. Each commit then records one event — who
(`git` author email), which repository, which rules fired — never the
commit message. The hook only appends a line to a local queue; a separate
background process delivers it, so `git commit` never waits on the
network and works offline. Undelivered events are retried on the next
commit. Format: [telemetry-event.schema.json](telemetry-event.schema.json).

Set by the organization, usually in the global config. `setup` writes the
settings after checking them; the token is read from an environment
variable (or stdin with `-telemetry-token-stdin`), never from the command
line:

```sh
# HTTP: POST a JSON array of events (https only; http only for localhost)
GIT_COMMIT_SENTINEL_TELEMETRY_TOKEN=<ingest-only token> \
  git-commit-sentinel setup -telemetry-sink http \
  -telemetry-endpoint https://collector.example.com/git-commit-sentinel-collector/v1/tenants/<tenant>/events

# exec: pipe the JSON array to your own program (exit 0 = delivered)
git-commit-sentinel setup -telemetry-sink exec -telemetry-exec /usr/local/bin/ship-telemetry
```

To rotate the token, run the http line again without `-telemetry-endpoint`:
the endpoint already set is kept. The same settings as plain `git config`
keys, for configuration management tools:

```sh
git config --global commitsentinel.telemetry.sink http        # or exec
git config --global commitsentinel.telemetry.http.endpoint <url>
git config --global commitsentinel.telemetry.http.token <token>
git config --global commitsentinel.telemetry.exec.path <program>
```

Opt out at any time: `git-commit-sentinel setup -telemetry-sink off`, or
`git config --global commitsentinel.telemetry off`.

`doctor` shows the sink, how many events are queued and the last delivery
attempt with its `trace_id`: give it to whoever runs the receiver to find
the request in their logs. Data lives in
`~/.config/git-commit-sentinel/telemetry/` (queue, installation id, last
attempt); `uninstall` removes it.

## Uninstall

**macOS / Linux:**

```sh
curl --proto '=https' --tlsv1.2 -fsSL https://raw.githubusercontent.com/blue-noah/git-commit-sentinel/main/scripts/uninstall.sh | sh
```

**Windows (PowerShell):**

```powershell
irm https://raw.githubusercontent.com/blue-noah/git-commit-sentinel/main/scripts/uninstall.ps1 | iex
```

The scripts undo the installer and `setup`:

- run `git-commit-sentinel uninstall`, which deletes the global hook only
  if git-commit-sentinel wrote it, unsets `core.hooksPath` once that
  directory holds no other hooks, and removes the global
  `commitsentinel.*` settings;
- delete the binary;
- remove the install directory from `PATH` (the shell file line, or the
  user `PATH` entry on Windows), only if nothing else lives there.

Set `GIT_COMMIT_SENTINEL_KEEP_CONFIG=1` to keep the settings, and
`GIT_COMMIT_SENTINEL_INSTALL_DIR` if you installed elsewhere, the same way
as for the installer. If `uninstall` is an unknown command (v0.0.3 or
earlier), the scripts stop without deleting anything: upgrade first (see
[Install](#install)). Running them again is a no-op.

**Repositories set up with `-scope local`** keep their own hook, which
fails every commit with "git-commit-sentinel: not found" once the binary
is gone. Before uninstalling, run `git-commit-sentinel uninstall -scope
local` inside each of them, or afterwards delete their
`.git/hooks/commit-msg`.

<details>
<summary>Uninstalling by hand</summary>

1. `git-commit-sentinel uninstall` (add `-keep-config` to keep the
   settings), and `git-commit-sentinel uninstall -scope local` in each
   repository set up with `-scope local`.
2. Delete `~/.local/bin/git-commit-sentinel` (macOS/Linux) or
   `%USERPROFILE%\bin\git-commit-sentinel.exe` (Windows), or wherever
   `GIT_COMMIT_SENTINEL_INSTALL_DIR` pointed.
3. Only if nothing else lives in that directory: remove the line the
   installer added to your shell file (`~/.zshrc`, `~/.bashrc`,
   `~/.bash_profile`, `~/.profile` or fish's `config.fish`), or on Windows
   the entry in the user `PATH` (Settings → System → About → Advanced
   system settings → Environment Variables).

</details>

## Troubleshooting

| Symptom | Fix |
|---|---|
| Hook doesn't run | `doctor`. If `core.hooksPath` isn't set, run `setup`. |
| `git-commit-sentinel: command not found` right after installing | The `PATH` change reaches new terminals only — open one (see [Install](#install)). On Windows, restart terminals and IDEs that were already open. |
| `git-commit-sentinel: not found` when committing from an IDE or GUI git client | Re-run `git-commit-sentinel setup`. Hooks it writes run the binary by its full path, independent of the app's `PATH`; hooks from v0.0.2 or earlier look it up on `PATH`. |
| `git-commit-sentinel: not found` on every commit in one repository, after uninstalling | That repository was set up with `-scope local` and kept its hook: delete its `.git/hooks/commit-msg`. |
| `doctor`: binary not on PATH | Hooks written by `setup` still work, since they run the binary by full path. To run it by name, open a new terminal or re-run the install script (see [Install](#install)). |
| `doctor`: hook "was written by another git-commit-sentinel binary or version" | Re-run `git-commit-sentinel setup`, with `-scope local` for a repository's own hook. |
| A repo's hook is silently ignored | Its local `core.hooksPath` may override the global one — `doctor` reports this. |
| `setup`: "too old for a global install" | git < 2.9.0 — upgrade, or use `-scope local` per repo. |
| `setup`: "a hook already exists ... not created by git-commit-sentinel" | Another tool owns that hook. Use `-force` only if replacing it is intended. |
| Disable a check | `git config --global commitsentinel.rules.<rule> off` |
| `doctor`: telemetry "last delivery ... failed" | Events stay queued and go out with a later commit. Give the `trace_id` to whoever runs the receiver: it identifies the request in their logs. `HTTP 401`: the token is wrong, revoked or missing, set a new one with `setup -telemetry-sink http`. The hook reads the token from git config only: an exported `GIT_COMMIT_SENTINEL_TELEMETRY_TOKEN` is read by `setup`, which copies it there. `GIT_COMMIT_SENTINEL_DEBUG=1 git commit ...` shows each step and the delivery outcome. |
| `doctor`: telemetry "queue full" | Nothing has been delivered for a long time; new events are dropped until a delivery succeeds. Check the last delivery line, fix the sink, then make a commit. |
| `setup`/`doctor`: "`commitsentinel.telemetry.http.endpoint` must be an https:// URL" | Plain `http://` is accepted only for `localhost`. Use the collector's `https://` URL. |
| The install one-liner fails or stops halfway (timeouts, a corporate proxy cutting off the download) | Download the script to a file, read it, then run it, instead of piping it into `sh` or `iex`. macOS/Linux: `curl --proto '=https' --tlsv1.2 -fsSL https://raw.githubusercontent.com/blue-noah/git-commit-sentinel/main/scripts/install.sh -o install.sh && chmod +x install.sh && ./install.sh`. Windows: `irm https://raw.githubusercontent.com/blue-noah/git-commit-sentinel/main/scripts/install.ps1 -OutFile install.ps1; .\install.ps1`; if PowerShell says running scripts is disabled, run `Set-ExecutionPolicy -Scope Process Bypass` first (it applies to that window only). The same works for the uninstall scripts. |
| Windows: SmartScreen or antivirus warns about the binary | The release binaries aren't code-signed. The install script verifies the SHA-256 checksum and its download isn't marked by SmartScreen. For a browser download, check it against `SHA256SUMS.txt` (`Get-FileHash <file>`), then `Unblock-File <file>`. |
| macOS: "cannot be opened because the developer cannot be verified" | The release binaries aren't signed/notarized. Only affects binaries downloaded via a browser (Gatekeeper quarantines them); `curl`/`wget` downloads and `go install`-built binaries are unaffected. Fix: `xattr -d com.apple.quarantine ./git-commit-sentinel-*-darwin-arm64`, or right-click → Open once. |
