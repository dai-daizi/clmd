# clmd design

## Problem

You want to keep your own CLAUDE.md (and other Claude Code context files) for repos
you work on, have them follow you across devices, and never let them show up in
anything the repo publishes: no tracked file, no `.gitignore` entry, nothing others
can see.

## Approach

All context files live in one private git repo (the **store**), with one folder per
project that mirrors the project's file tree. `clmd` symlinks those files into every
local clone of the project and hides the links with `.git/info/exclude`, which is
local to the clone and never committed. Claude Code reads the links as ordinary
files, so CLAUDE.md, CLAUDE.md files in subfolders, `.claude/agents`, `.claude/skills`
and `/memory` all work natively.

Claude Code hooks keep things in sync: pull and link when a session starts, commit
and push when it ends.

## Non-goals (v1)

- Windows (symlinks need Developer Mode or admin rights there).
- Global `~/.claude/CLAUDE.md`. Other tools already sync it.
- Agents other than Claude Code. The linking itself is agent-agnostic, so files like
  `AGENTS.md` placed in the store would get linked anyway, but nothing is built for them.

## Store layout

```
<store>/
  github.com/me/app/
    CLAUDE.md
    backend/CLAUDE.md
    .claude/agents/reviewer.md
    .claude/skills/deploy/SKILL.md
  gitlab.com/work/api/
    CLAUDE.md
```

Each file under `<store>/<project-id>/` is linked to the same relative path in the clone.

## Local paths

| What | Where |
|---|---|
| Store clone | `$XDG_DATA_HOME/clmd/store` (default `~/.local/share/clmd/store`) |
| Machine-local config | `$XDG_CONFIG_HOME/clmd/config.json`: store path and manual `link` mappings (absolute clone path → project id). Never synced, because paths differ between devices. |
| Sync state | `$XDG_STATE_HOME/clmd/`: lock file, conflict flag, last sync log |

## Project identity

1. If the clone's path has a manual mapping from `clmd link <id>`, use it.
2. Otherwise, use the `origin` remote URL, normalized:
   - strip the scheme, `user@` and the port
   - turn the scp-style `host:owner/repo` into `host/owner/repo`
   - strip a trailing `.git` and `/`
   - lowercase the host

   For example, `git@github.com:MyOrg/App.git` and `https://github.com/MyOrg/App`
   both become `github.com/MyOrg/App`. The path keeps its case, because some hosts
   treat it as case-sensitive.
3. If there's no `origin`, there's no id: the repo is skipped, and `clmd status` suggests
   running `clmd link`.

Forks have a different `origin` and therefore their own id by default. To share one
context, run `clmd link <upstream-id>` in the fork.

## Linking ("tree folding", the way GNU Stow does it)

For each entry `E` in `<store>/<id>/`, look at the path `P` it would have in the clone:

| State of `P` in the clone | Action |
|---|---|
| doesn't exist, and the project tracks nothing at `P` | symlink `P → E` (a whole folder if `E` is a folder) |
| doesn't exist, but tracked (deleted locally, sparse checkout) | **skip and warn** |
| symlink to `E` already | nothing |
| symlink elsewhere into the store (left over from an old project id) | replace it with `P → E` |
| a real folder, and `E` is a folder | go one level down |
| anything else (a real file, or a symlink elsewhere) | **skip and warn**: never overwrite something the project owns |

So when a repo commits `.claude/settings.json`, clmd goes down into `.claude/` and links
`agents/` and `skills/` as folders instead of replacing `.claude/`. New files Claude
creates inside a folded folder land in the store automatically.

- Links are absolute, since they're recreated on each device anyway.
- **Dangling links:** a managed link whose store target has been deleted is removed,
  along with its exclude line.
- **Link replaced by a regular file:** some editors save by writing a temp file and
  renaming it, which replaces the symlink. If a managed path is now a regular file,
  clmd copies it into the store (the local edit is newer), relinks it and prints a
  warning. Claude Code's own Edit/Write tools don't do this (see *Verified behavior*).
  The exception is a path the project now tracks: a pull that adds the team's own
  `CLAUDE.md` replaces the ignored link the same way. That file belongs to the project,
  so clmd leaves both it and the store alone and reports a conflict.

## Hiding from git

clmd keeps one marked block in `$(git rev-parse --git-common-dir)/info/exclude`, which
is shared by all worktrees, and rewrites the whole block on every apply:

```
# >>> clmd managed >>>
/CLAUDE.md
/backend/CLAUDE.md
/.claude/agents
/.claude/skills
# <<< clmd managed <<<
```

The leading `/` anchors each line to the repo root, so same-named files elsewhere are
unaffected. clmd never touches lines outside the block.

**Safety:** git doesn't follow symlinks. Project git operations such as checkout,
`git clean -fdX`, or a pull that adds a tracked file at a linked path can only remove
the link, never change store content.

**When the team commits a file you keep privately** (e.g. their own `CLAUDE.md`),
`git pull` replaces your ignored link with their file without asking, because git treats
ignored files as expendable. Your copy stays in the store but no longer loads in that
repo, and `clmd status` lists it as "not linked".

## Sync

All store git operations take a lock file (`flock`), because several sessions can run
at once.

- **Order:** commit local changes, `git fetch` (with a deadline), `git rebase @{upstream}`,
  then push. The rebase runs only after the fetch finished, because killing git
  mid-rebase would leave the store half-rebased.
- **Fetch deadline:** 2 seconds at session start, 30 seconds otherwise. A timeout or
  offline error is not fatal: clmd works from the local copy, and `clmd status` shows
  the error.
- **Commit message:** `clmd: sync from <hostname>`.
- **Current project around a sync:** when a sync runs inside a project (session start,
  session end, `clmd sync`), clmd applies that project before and after. Before, so a
  linked file an editor replaced is copied back into the store and committed, instead of
  being overwritten by what the pull brings in. After, so files the pull added get linked.
- **Conflict:** if the rebase fails, clmd runs `git rebase --abort` and sets the
  conflict flag. While the flag is set, auto-sync is paused, and every SessionStart
  hook output says *"clmd store has a sync conflict, run `clmd sync`"*. `clmd sync`
  prints the store path so you can resolve the conflict with plain git, and clears the
  flag once the store is clean and up to date.

## Claude Code hooks

`clmd init` merges the following into `~/.claude/settings.json`, keeping all other
settings, and `clmd uninstall` removes them:

- the two hooks below, which read the hook JSON on stdin and use its `cwd` and `source`
  fields
- the store path in `permissions.additionalDirectories`. Claude's Edit/Write tools
  refuse to write through a symlink and write to its target instead. Without this
  entry, the target is outside the project and the edit is blocked.

**`SessionStart` → `clmd hook session-start`**
1. On `source == startup`, with no conflict flag set and the lock free, sync without
   pushing, applying the `cwd` project around it (see *Sync*). Otherwise only apply.
   If `cwd` isn't in a repo with an id, there's nothing to apply.
2. If this run created the link for `CLAUDE.md` or `.claude/CLAUDE.md`, print that
   file's content. Claude Code reads them before SessionStart runs, so a link created
   now only loads from the next session on. Restored files are not printed, since they
   were regular files and loaded already.
3. If the conflict flag is set, print a note telling Claude to ask the user to run
   `clmd sync`.
4. Always exit 0. A broken clmd must not break Claude Code.

**`SessionEnd` → `clmd hook session-end`**
- Start a detached (`setsid`) background `clmd sync --background` in the session's
  `cwd` and exit right away. Claude Code cancels SessionEnd hooks that run for more than
  a second or two, so the push can't run inside the hook. The background sync does
  nothing while the conflict flag is set, and logs to `$XDG_STATE_HOME/clmd/sync.log`.

## Commands

```
clmd init <store-url>   clone the store, write config, install hooks
clmd apply [dir]        link + exclude the current clone; with dir, scan it for clones
clmd adopt <path>       move an existing file into the store, link it, add exclude line
                        (refuses if the path is tracked by the project)
clmd link <id>          set a manual id for this clone (local only)
clmd link --unset       drop the manual id: back to the origin's id, or unlinked
                        if the clone has no origin
clmd unapply            remove this clone's links and its exclude block
clmd status             id, links, skipped conflicts, leak check, sync state
clmd sync               pull + push now; resolves/clears the conflict flag
clmd uninstall          remove hooks from ~/.claude/settings.json
```

**Leak check** (`clmd status`): fails if any managed path is tracked
(`git ls-files`) or shows up in `git status --porcelain`. It also lists store files for
the project that no link covers.

## Distribution

- Module: `github.com/dai-daizi/clmd`
- License: GPL-3.0-only
- Install with `go install github.com/dai-daizi/clmd@latest`. GoReleaser builds binaries
  for linux and darwin on amd64 and arm64. A Homebrew tap can come later.
- No runtime dependencies other than `git` on the PATH.

## Verified behavior (Claude Code 2.1.332, 2026-11-28)

1. Symlinked `CLAUDE.md`, `.claude/agents` and `.claude/skills` load like regular files.
2. Edit/Write refuse a symlinked path and write to the link target, which leaves the link
   intact. Writing the target needs the store in `additionalDirectories`, and with it,
   editing a symlinked CLAUDE.md works. Edits under `.claude/` still ask for approval,
   the same as for regular files there.
3. CLAUDE.md is read before `SessionStart` runs: a link the hook creates isn't loaded in
   that session. Printing the file from the hook works as a fallback.
4. A `SessionEnd` hook that sleeps 3s is cancelled. A `setsid` detached process it
   starts survives the exit.

## Testing

- Unit: remote URL normalization, exclude block rewriting, the linking decision table.
- Integration: build real git repos and a bare store remote in temp folders, then run
  `init`/`apply`/`adopt`/`sync`. Assertions: the leak check passes, and project
  checkout/clean never changes store content.
- Tests that run `claude` itself must not create projects inside a Claude Code session
  scratchpad folder: Claude Code deliberately skips CLAUDE.md files there.
