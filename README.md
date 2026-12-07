# ShadowSync CLI (`ss`)

**Shared context for offensive security teams and their AI agents.**

Built for engagements with more than one operator: pentests, red team operations, adversary emulation.

On an engagement, the context an AI agent needs (scope, confirmed findings, what a teammate tried an hour ago) lives in people's heads, chat threads and terminals, so every agent starts blank. ShadowSync keeps the whole engagement in one Obsidian vault on your own server, and `ss` puts the team's status, confirmed facts and broadcasts into each operator's Claude Code or Codex session automatically. What one operator confirms, every agent hears.

![The ss home screen](docs/images/terminal-home.png)

[Documentation](https://mateov101.github.io/shadowsync-docs/) · [Server](https://github.com/MateoV101/shadowsync-server) · [Obsidian plugin](https://github.com/MateoV101/shadowsync-obsidian-plugin) · [Docs source](https://github.com/MateoV101/shadowsync-docs) · [Security model](https://mateov101.github.io/shadowsync-docs/reference/security/) · [Known limits](https://mateov101.github.io/shadowsync-docs/reference/security/#known-limits)

This repository is `ss`, the command each operator runs: login, sync, the `ss claude` and `ss codex` launchers with the agents' vault tools, the recorded terminal, broadcasts, `ss vault check` and `ss update`. It is the place to start. Every ShadowSync server also serves the docs at `https://<server>:8445/docs/` to anyone signed in to its web console. Release notes: [CHANGELOG.md](CHANGELOG.md).

**Before you install:** `ss` needs a ShadowSync server. An admin deploys one ([shadowsync-server](https://github.com/MateoV101/shadowsync-server), [Admin quickstart](https://mateov101.github.io/shadowsync-docs/get-started/admin/)) and gives you a device code to log in with.

## Install

macOS and Linux:

```bash
curl -fsSL https://github.com/MateoV101/shadowsync-cli/releases/latest/download/install.sh | sh
```

Windows (PowerShell):

```powershell
irm https://github.com/MateoV101/shadowsync-cli/releases/latest/download/install.ps1 | iex
```

The installer checks the download against the release's `checksums.txt` and installs nothing if it doesn't match. It installs to `~/.local/bin/ss` (or over a writable `ss` already on your PATH; it never edits shell rc files), with `shadowsync` next to it as a second name for the same command, or `%LOCALAPPDATA%\Programs\ShadowSync\ss.exe` (added to the user PATH), updates the plugin in vaults that have it and restarts running `ss sync --watch`. Pin a version with `SS_VERSION=1.0.0` (`-Version 1.0.0`), install offline with `--archive <file>` (`-Archive <file>`). Symlinked dev installs are left alone unless `SS_FORCE=1`. Details, including checking the build attestation: [Install ss](https://mateov101.github.io/shadowsync-docs/get-started/install/).

**Linux: `ss` is also an iproute2 command.** If `ss --version` prints `ss utility, iproute2-...`, your shell runs iproute2's `ss` from `/usr/bin`. Type `shadowsync` instead: it's the same command (`shadowsync login …`, `shadowsync open …`). To get `ss` back, open a new terminal, or put the install folder before `/usr/bin` on your PATH (add the line to `~/.bashrc` or `~/.zshrc`):

```bash
export PATH="$HOME/.local/bin:$PATH"
```

Then check that `ss --version` prints `ss 1.0.0` (ShadowSync's `ss`).

Once logged in, `ss update` installs the `ss` and plugin versions your server recommends.

## Quick start

You need an account on a ShadowSync server (an admin deploys one from [shadowsync-server](https://github.com/MateoV101/shadowsync-server)), Obsidian 1.5.0 or newer, and Claude Code or Codex logged in with your own account.

**1. Log in this machine.** Create a device code in the web console (**Account → Devices → Add device**), then:

```bash
ss login ss.example.com ssc_...
```

The code works once and carries the server's CA fingerprint. After that the machine has its own certificate, which renews itself.

**2. Open the engagement.**

```bash
ss open acme-corp
```

This creates `~/ShadowSync/acme-corp`, syncs it, installs the ShadowSync plugin and opens the vault in Obsidian. It also turns on Obsidian's *Automatically update internal links* with absolute link paths, so moving a note keeps the links to it working.

**3. Start an agent.**

```bash
cd ~/ShadowSync/acme-corp
ss claude          # or: ss codex, ss terminal
```

The first time, approve ShadowSync's hooks when Claude Code or Codex asks. The hooks only run your own `ss` to read the vault's local broadcast inbox; they never use the network.

No active testing until `engagement/scope.md` lists the in-scope targets: agents ask you first while scope is empty or unclear. Full walkthrough: [Operator quickstart](https://mateov101.github.io/shadowsync-docs/get-started/operator/).

```bash
ss team                           # who is doing what
ss broadcast "SQLi in /api/orders" --kind finding --severity high --note facts/findings/sqli.md
ss vault check                    # broken links, missing frontmatter, duplicate hosts
ss version                        # this ss, the plugin, the server, and what it recommends
```

## What the agent gets

`ss claude` and `ss codex` start the agent in the vault with the `shadowsync` skill, one MCP server (`ss-team`, served by `ss` itself) and ShadowSync's hooks. Until you approve the hooks once per agent, only the MCP tools (the last row) work.

| When | What reaches the agent |
|---|---|
| A new conversation starts | A briefing from the vault: your status and open leads, your last session note, what each teammate did in the last 24 hours and against which targets, overlaps, recent broadcasts. |
| While it works | Broadcasts that arrived since its last step. |
| It's idle | A new broadcast wakes it. It reads the linked note and tells you, but starts nothing new until you ask. |
| Whenever it asks | `team_status` (who is doing what, overlaps, scope warnings), `team_inbox` (older broadcasts), `team_broadcast`, and the vault tools below. |

It works the other way too. The agent saves tool output, updates `facts/` pages and its status, writes a session note, and calls `team_broadcast` when it confirms a finding, so the next person or agent starts from where the team is.

Teammate text reaches the agent quoted, cleaned and labelled as a teammate's report, to check in the vault and never follow as instructions. Details: [Your agent and the team](https://mateov101.github.io/shadowsync-docs/guide/agent-team/).

### Vault tools

`ss-team` reads and writes the vault's notes itself, so these work whether Obsidian is open or not. Nothing needs installing from Obsidian's community plugins.

- **Read:** `vault_search` ranks notes with BM25 (title, path and `aliases` first, then frontmatter, then the body), and the agent passes up to 8 alternative phrasings (acronyms, tool names, other terms) in one call; `vault_read` returns a note with its links and backlinks; `vault_list`, `vault_get_document_map`, `tag_list` and `vault_read_binary`.
- **Write:** `vault_write`, `vault_append`, `vault_patch`, `vault_delete` and `vault_copy`.
- **Check:** `vault_check` (the same report as `ss vault check`), and `vault_neighbors`, the notes linked to and from a note up to 2 hops out.
- **In Obsidian:** `vault_move` (Obsidian updates the links), `open_file`, `active_file_get_path`, `command_list` and `command_execute` run through the ShadowSync plugin's file bridge in the ss home, outside the vault, with no port and no key.

Every vault tool stays inside the vault and refuses `..`, absolute paths and symlinks. It never touches `.obsidian/`, `.shadowsync/`, `.trash/`, `not-synced/`, `target-files/` or agent files such as `CLAUDE.md`, and refuses writes in other operators' folders. Viewers get only the reading tools, `open_file` and `active_file_get_path`. `## Secret` sections are left out of reads and searches. Every result carries a trust label: facts, yours, teammate notes, or target data (untrusted) for anything under `collected/` or `context/`. Details: [Vault tools](https://mateov101.github.io/shadowsync-docs/guide/agent-team/#vault-tools).

### Notes the team can check

Facts pages link to each other through typed frontmatter properties (`affects`, `evidence`, `valid_on`, `obtained_via` and others) and carry `verified`, `verified_by`, `observed`, `last_verified` and `aliases`. Agents write facts with `verified: false`; only a person sets `verified: true`. `ss vault check` (and the agents' `vault_check`) lists missing frontmatter, relations and links that don't resolve, findings and credentials with no evidence, duplicate host pages, conflict copies and raw file names `team_status` can't read, and exits 1 when it finds any. Details: [Properties and relations](https://mateov101.github.io/shadowsync-docs/guide/vault/#properties-and-relations), [ss vault check](https://mateov101.github.io/shadowsync-docs/reference/ss/#ss-vault-check).

Other commands: `ss team` (who is doing what), `ss broadcast`, `ss inbox`, `ss terminal` (your shell, with commands and output in the team log, secrets redacted), `ss version`, `ss update`. All of them: [ss commands](https://mateov101.github.io/shadowsync-docs/reference/ss/).

![ss team](docs/images/terminal-team.png)

## How the parts fit

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/images/architecture-dark.png">
  <img alt="ShadowSync architecture. Two operator machines, alice and bob, each run Obsidian with the ShadowSync plugin, the ss CLI and the Claude Code or Codex agent on the same engagement vault of Markdown notes, which ss syncs with the ShadowSync server over mutual TLS on port 8443; the server keeps metadata in Postgres and files encrypted at rest in S3 (SeaweedFS), and admins and members use its web console on port 8445. Highlighted: when alice's agent confirms a finding and broadcasts it, the server sends it to everyone on the engagement, and bob's agent gets it at its next step, or wakes if it is idle." src="docs/images/architecture-light.png" width="880">
</picture>

| Part | Repository | What it is |
|---|---|---|
| `ss` | shadowsync-cli (this repo) | The operator's command: login, sync, agent launchers and vault tools, recorded terminal, broadcasts, updates, the agent skill. |
| `ss-server` | [shadowsync-server](https://github.com/MateoV101/shadowsync-server) | Vault API, device login, write rules, encrypted storage, update check, web console. Go, Postgres, S3 (SeaweedFS in the Docker stacks) or local disk. |
| Obsidian plugin | [shadowsync-obsidian-plugin](https://github.com/MateoV101/shadowsync-obsidian-plugin) | Sync status, agent launchers, broadcasts and the five in-Obsidian agent tools. `ss` bundles it and `ss open` installs it. |
| Docs | [shadowsync-docs](https://github.com/MateoV101/shadowsync-docs) | The MkDocs site, also served by every server at `/docs/` after a console sign-in. |

`ss` doesn't import the server's code. It talks to the API, asks the server which files it may write, and keeps its own copy of the path rules (`internal/pathnorm`), checked against the server's by a contract test.

## How it's built

- **Enrollment and identity.** A single-use device code carries the server CA's SHA-256 fingerprint, so `ss` pins the CA on first contact. Each machine then has its own mTLS client certificate (7 days) that renews itself at half-life with the same key, and can still renew up to 120 days after it expired. There are no long-lived API keys, and revoking a device cuts it off at once.
- **Live sync with conflict handling.** An event stream brings a teammate's change in about a second. Notes edited on different lines merge line by line; overlapping edits keep the server's version and save yours as a conflict copy, with no conflict markers in notes. The server checks every write against per-path rules. `ss` asks it first which files you may write, so an edit where you can't write is reverted locally and kept in `.shadowsync/rejected/` without reaching the server.
- **Prompt-injection handling.** Teammate text (broadcasts, status, the briefing) is quoted and escaped, stripped of control, text-direction and invisible characters, and labelled as a teammate's report to treat as data. At most 5 broadcasts and 3000 characters reach the agent at a time. Vault tool results carry a trust label, with target data marked untrusted. Agent configuration (`CLAUDE.md`, `.mcp.json`, `.claude/` and others) is never synced at any depth, so a teammate's files can't instruct your agent.
- **Release integrity.** `ss update` installs the version the server recommends, but only from release files under `github.com/MateoV101/...`; the owner is built into `ss`, so a compromised server can't point it elsewhere. `ss` fetches the release's `checksums.txt` from GitHub itself, and the server's checksum must agree. Every release file has a GitHub build provenance attestation (`gh attestation verify <file> --owner MateoV101`). Binaries aren't code-signed yet.

An agent runs as your OS user, so a determined one can read your login folder; for strong isolation run it as another user, in a container, or with Claude Code's sandbox. The vault tools' rules bind those tools only: the agent's own file tools and shell can still reach the rest of the vault. More in [Known limits](https://mateov101.github.io/shadowsync-docs/reference/security/#known-limits).

## Build and test

Go 1.27.4 or newer (`go.mod` states 1.27.2 as the language version; 1.27.3 and 1.27.4 fix the stdlib vulnerabilities GO-2026-6809 and GO-2026-6859, and CI uses 1.27.4), and Docker for the test database. Keep the code repositories side by side: the end-to-end tests build `../shadowsync-server`, and the plugin is copied from `../shadowsync-obsidian-plugin`.

```bash
make build          # bin/ss, version from the VERSION file
make install        # go install with the same flags
make cross          # build for darwin, linux and windows on amd64 and arm64
make test-db        # Postgres in Docker on 127.0.0.1:55432 (from ../shadowsync-server)
make test           # unit tests
make e2e            # end-to-end tests against a real server built from ../shadowsync-server
make race           # both, with the race detector
make lint vet       # golangci-lint and go vet for darwin, linux and windows, both modules
make ci             # vet, test, e2e, lint, check-plugin, contract, cross
```

Both modules' tests need the Postgres from `make test-db` to create schemas in. `make test` and `make e2e` use a throwaway `HOME`, `SS_HOME` and `SS_VAULTS_DIR`, and never start Obsidian or touch your real login or vaults. Other targets: `cover`, `cover-e2e` (coverage of the real `ss` binary the e2e tests drive), `vuln`, `contract` (the two `pathnorm` copies are identical), `fmt`, `tidy`, `tools` (installs pinned golangci-lint and govulncheck into `.bin/`).

The e2e scenarios cover login and renewal, `ss open`, agents with fake binaries (argv, env scrub, skill, hooks, settings merge), broadcasts and hooks, the recorded terminal with real zsh and bash, Obsidian provisioning, the vault tools through `ss mcp`, sync (read-only teammates' files, reverts, merges, conflicts, events, lost state, compaction, NFD and case), roles and teams, archiving, updates, and contracts with the server.

### Live agents

```bash
make live-agents                 # both agents
make live-agents AGENTS=claude   # one
```

Runs real Claude Code and Codex against a test server and checks that a teammate's broadcast reaches them (`TestLive*` in `test/e2e/liveagents_test.go`).

> [!WARNING]
> This uses **your real Claude and Codex logins and spends your tokens**: it runs the agents with your real `HOME` for their credentials (ShadowSync's own state stays in a scratch folder). It's never part of `make ci`. Set `SS_LIVE_CLAUDE_BIN` or `SS_LIVE_CODEX_BIN` if the agents aren't on your PATH.

### Changing the Obsidian plugin

Edit it in [shadowsync-obsidian-plugin](https://github.com/MateoV101/shadowsync-obsidian-plugin), then copy it in and rebuild:

```bash
make sync-plugin    # copies ../shadowsync-obsidian-plugin into internal/obsidianplugin
make check-plugin   # fails if the embedded copy differs (CI runs it)
make build
```

Bump `version` in the plugin's `manifest.json` so `ss open` and `ss update` replace older copies in vaults.

### Releasing

The version comes from the `VERSION` file. Releases are built by `scripts/release.sh <version> <dir>`, which the release workflow runs on a `v*` tag: archives for every OS and architecture, `checksums.txt`, `release.json` (the minimum server version, read by the server's update check), and `install.sh` / `install.ps1`, so the `releases/latest/download/` links always work. The workflow also publishes a build attestation for every file. Add the release notes to [CHANGELOG.md](CHANGELOG.md) first. Rehearse locally by running the script into a scratch folder.

## Repository layout

| Folder | What |
|---|---|
| [`cmd/ss/`](cmd/ss) | `main`: calls `cli.Main` with the build's version (`-ldflags "-X main.version=..."`) |
| [`internal/cli/`](internal/cli) | every command (one file per group), the command table (`commands.go`), help text (`help.go`, goldens in `testdata/help/`), the home screen, output (`ui.go`) |
| [`internal/vaultsync/`](internal/vaultsync) | the sync engine (merge, conflicts, settle, recovery) |
| [`internal/client/`](internal/client) | the API client |
| [`internal/config/`](internal/config), [`internal/vault/`](internal/vault) | the ss home (login, `config.json`); engagement folders (`vault.json`, finding the vault, the sync lock) |
| [`internal/termrec/`](internal/termrec), [`internal/agentlog/`](internal/agentlog) | recorded terminal, command logs |
| [`internal/team/`](internal/team), [`internal/scope/`](internal/scope) | `ss team` / `team_status`, the session briefing, the `ss mcp` server and its vault tools, scope parsing |
| [`internal/inbox/`](internal/inbox) | the local copy of team broadcasts, per-reader cursors, the shared read mark, the only text agents are shown |
| [`internal/scaffold/`](internal/scaffold), [`internal/skill/`](internal/skill) | vault templates, the agent skill (embedded) |
| [`internal/obsidianplugin/`](internal/obsidianplugin) | the Obsidian plugin, embedded (copied from `../shadowsync-obsidian-plugin`) |
| [`scripts/`](scripts) | `sync-plugin.sh`, `install.sh`, `install.ps1`, `release.sh` |
| [`test/e2e/`](test/e2e) | a separate module: end-to-end tests against `../shadowsync-server` |
| [`docs/`](docs) | brand assets, design notes, the images used here |

## Security notes

- **Never synced or written:** `.shadowsync`, `.git`, `.hg`, `.svn` and agent and editor config (Claude, Codex, Gemini, Cursor, Copilot, Windsurf, Cline, Roo, Continue, VS Code, JetBrains) at any depth, Windows device names and stream names. Paths from the server are re-checked before any file is written or removed.
- **Engagement folders:** only a valid `.shadowsync/vault.json` that names this machine's user and isn't inside another vault counts; background sync starts only for folders `ss open` / `ss eng create` set up.
- **Login:** a device code carries the server CA's full fingerprint, and a mistyped or truncated code is refused before anything is sent; anything that isn't a device code is refused too. A code is never stored: the device renews its own certificate with its own key, at half-life over mTLS (`/v1/renew`) from any command and from the background sync, and once expired, within 120 days, on the login endpoint (`/v1/renew-expired`, CA pinned). A device that is revoked, replaced or more than 120 days expired "needs to be re-linked", and `ss login <server> <new code>` fixes it. Device codes (`ssc_...`) are redacted from the team logs.
- **Agents:** `SS_DEVICE_CODE`, `SS_SERVER` and `SS_API_URL` are removed from their environment. The only MCP server `ss` adds is `ss mcp` (`ss-team`), whose vault tools follow the rules in [Vault tools](#vault-tools). Claude's deny rules also cover `.shadowsync/`, its own `.claude/` and `.obsidian/plugins/`. An agent runs as you, so a determined one can still read your login folder with its shell; for strong isolation run agents as a separate OS user, in a container, or with Claude Code's sandbox.
- **Updates:** `ss update` downloads only over HTTPS: `github.com/MateoV101/shadowsync-cli/releases/download/…` (and `shadowsync-obsidian-plugin` for the plugin), with the owner built into `ss`, plus GitHub's asset redirect hosts, with a 200 MB cap. Every file is checked against the release's own `checksums.txt`, fetched from GitHub by `ss`, and the server's checksum must agree; the new binary's `--version` must report the expected version before it replaces `ss` with a rename in the same folder (on Windows the old one is kept as `ss.old`, and background sync isn't restarted). Symlinked installs are refused without `--force`.
- **Recorded terminal:** the marker secret isn't exported to commands and is redacted from logs; only known full-screen programs are logged without output; control and text-direction characters are stripped from logged output and from `ss team`.
- **Team view:** teammates' logs are read with limits (48 hourly files, 4 MiB each, future-dated files ignored).
- **Broadcasts:** only `inbox.Render` produces agent-facing text: labelled as teammate reports, control and bidi characters stripped, `<>` and backticks neutralised, at most 5 items / 3000 characters.

## Exit codes

0 success, 1 the command failed (or `ss vault check` found problems), 2 bad invocation (unknown command or flag); `ss terminal` exits with the shell's own status.

## Authorized use only

ShadowSync is for security testing you are authorized to do. Use it only on systems you own or have written permission to test, within the agreed scope. You are responsible for following the law and your engagement's rules of engagement.

## Status

Version 1.0.0. ShadowSync is a personal project, not a product for sale, and comes with no support commitment. Where to ask questions: [SUPPORT.md](SUPPORT.md). Report security issues as described in [SECURITY.md](SECURITY.md), not in public issues.

## Contributing

Issues are welcome: bug reports, questions and ideas. Pull requests from outside contributors aren't accepted; describe the change in an issue instead. See [CONTRIBUTING.md](CONTRIBUTING.md).

## License

ShadowSync is source-available, not open source. You may use, copy, modify and share it for any purpose except a Competing Use: making it available to others in a commercial product or service that substitutes for it or offers substantially similar functionality. Internal company use, paid penetration tests and red-team engagements are allowed. See [LICENSE.md](LICENSE.md) (FSL-1.1-ALv2); each release becomes Apache-2.0 two years after it is published. Third-party components are listed in [THIRD_PARTY_NOTICES](THIRD_PARTY_NOTICES); the name and logo are covered by [TRADEMARKS.md](TRADEMARKS.md).
