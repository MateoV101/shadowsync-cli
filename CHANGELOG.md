# Changelog

All notable changes to `ss`. Versions follow [semantic versioning](https://semver.org). The release notes for every ShadowSync component are also in the [docs changelog](https://github.com/MateoV101/shadowsync-docs/blob/main/docs/changelog/index.md).

## 1.0.1

- **`shadowsync update` works on macOS.** `ss update` refused to run through any symlink on macOS, including the `shadowsync` link the installer adds, and never noticed symlinks on Linux. It now checks the path it was started from on every system and only refuses links other than `shadowsync` → `ss` (development installs), unless you pass `--force`.

## 1.0.0

The first release.

- **Install and update:** one-line installers for macOS, Linux (`install.sh`) and Windows (`install.ps1`) that verify the SHA-256, pin a version (`SS_VERSION` / `-Version`) or install offline (`--archive` / `-Archive`). On macOS and Linux they also add `shadowsync`, the same command under a name that doesn't clash with iproute2's `ss`. `ss version [--json] [--offline]` shows this `ss`, the plugin, the server and what it recommends; `ss update [--check] [--yes] [--force]` installs the version the server recommends (going back if the server doesn't accept this one), updates the plugin in your vaults and restarts background sync.
- **Login:** `ss login <server> <code>` with a single-use device code that pins the server's CA; device certificates renew themselves, also up to 120 days after they expired.
- **Engagements:** `ss open` creates, syncs and opens an engagement's vault in Obsidian and installs the ShadowSync plugin; `ss eng` creates engagements and manages members and teams; `ss user create [--admin]`; `ss team list|create|add|remove|delete`.
- **Sync:** background `ss sync --watch` with live updates, settle times for files that keep changing, line-by-line merge of notes, conflict copies, reverted writes kept in `.shadowsync/rejected/`, and recovery from lost sync state.
- **Agents:** `ss claude` and `ss codex` with the `shadowsync` skill, the `ss-team` MCP server (`team_status`, `team_broadcast`, `team_inbox` and the vault tools below), environment instructions, a scrubbed environment and Claude deny rules; `--dry-run`, `--no-sync`.
- **Vault tools in `ss-team`:** `vault_search`, `vault_read` (with backlinks), `vault_list`, `vault_get_document_map`, `tag_list`, `vault_read_binary`, `vault_write`, `vault_append`, `vault_patch`, `vault_delete` and `vault_copy`, served by `ss mcp` without Obsidian. They stay inside the vault, skip ignored folders, `target-files/` and symlinks, never write to another operator's folder, and leave `## Secret` sections out of reads and searches. Viewers get the read tools only.
- **Obsidian through the ShadowSync plugin:** `vault_move`, `open_file`, `active_file_get_path`, `command_list` and `command_execute` run in Obsidian through a folder in the ss home, outside the vault; they answer "Obsidian isn't open on this vault" when it isn't.
- **Links follow moves:** `ss open` turns on Obsidian's *Automatically update internal links*, so moving or renaming a note (in Obsidian, or with `vault_move`) updates the links to it, and sets *New link format* to absolute paths, so updated links keep the vault's full-path form.
- **`vault_search` ranking:** BM25 over title, path, `aliases`, frontmatter and body (in that order of weight). Any word matches by default, with all-word matches far ahead; `match: "all"` keeps strict matching. `alternatives` (up to 8 phrasings of up to 8 words) widen one search, and `matched_by` says which phrasing hit. `fields` take `>`, `>=`, `<`, `<=` on ISO dates and severities. Misses and truncated searches are appended to `.shadowsync/search-misses.jsonl` (local, capped at about 1 MB).
- **Link resolution:** backlinks and the new tools resolve links like Obsidian: a full path matches exactly, a bare name only when it's unique in the vault. Frontmatter properties' wikilinks count, with the property name.
- **`ss vault check [--json] [--vault <dir>]`** and the `vault_check` tool: missing frontmatter, unresolved or off-limits relations and links, findings and credentials with no `evidence`, duplicate host pages, conflict copies and raw names `team_status` can't parse. Read-only; exits 1 when it finds problems.
- **`vault_neighbors`:** a note's links one or two hops out, as nodes and labelled edges, without note text.
- **Skill templates:** asset, finding and credential relations live in frontmatter properties, with `verified: false`, `verified_by`, `observed`, `last_verified` and `aliases`.
- **Team broadcasts:** `ss broadcast`, `ss inbox`; hooks that deliver broadcasts at each agent step, wake idle Claude Code sessions (`ss inbox --wait`) and idle Codex sessions (`codex queue`, off with `SS_NO_CODEX_QUEUE`), and brief new conversations; a read mark shared with Obsidian; `ss hooks status`.
- **Recorded terminal:** `ss terminal` records zsh or bash on macOS and Linux, with secrets redacted.
- **Team status:** `ss team` and `team_status`: statuses, recent commands and targets, overlaps, scope warnings and recent broadcasts.
- **Settings:** `ss config` for where vaults go and how agents and the terminal start, shared with the Obsidian plugin.
- **Platforms:** macOS, Linux and Windows on amd64 and arm64; on Windows there's no recorded terminal.
