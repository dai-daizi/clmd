# clmd

Keep your own `CLAUDE.md` for any repo, synced across your devices, without it ever
showing up in the repo.

clmd stores your Claude Code context files (`CLAUDE.md`, `.claude/agents`,
`.claude/skills`, anything else) in one private git repo, with a folder per project.
It symlinks them into every clone of that project and hides the links with
`.git/info/exclude`, which is local to your clone and never committed. Nothing appears
in the project's history, its `.gitignore`, or anything else teammates can see.

Claude Code reads the links like ordinary files, including linked `.claude/agents` and
`.claude/skills` folders. Hooks pull your changes when a session starts and push them
when it ends.

Linux and macOS only.

## Install

Download the latest release into `~/.local/bin`:

```sh
mkdir -p ~/.local/bin && curl -fsSL "https://github.com/dai-daizi/clmd/releases/latest/download/clmd_$(uname -s | tr A-Z a-z)_$(uname -m | sed 's/x86_64/amd64/;s/aarch64/arm64/').tar.gz" | tar xz -C ~/.local/bin clmd
```

Or, with Go installed:

```sh
go install github.com/dai-daizi/clmd@latest
```

## Set up

Create an empty **private** repo for your context files (e.g. `you/claude-context`),
then on each device:

```sh
clmd init git@github.com:you/claude-context.git
```

This clones the repo to `~/.local/share/clmd/store` and adds two hooks and the store
path to `~/.claude/settings.json`.

## Use

Move a file you already have into the store:

```sh
cd ~/code/app
clmd adopt CLAUDE.md
clmd adopt .claude/agents
```

That's it. On your other devices, opening Claude Code in a clone of the same project
links the files automatically. To link every clone under a folder in one go:

```sh
clmd apply ~/code
```

Edit the files in place, or ask Claude to. Changes are pushed when the session ends.

## Commands

| Command | |
|---|---|
| `clmd init [store-url]` | Clone the store and install the Claude Code hooks |
| `clmd apply [dir]` | Link this clone's files, or those of every clone under `dir` |
| `clmd adopt <path>` | Move a file or folder into the store and link it |
| `clmd link <id>` | Use `<id>` as this clone's project id, on this device only |
| `clmd link --unset` | Go back to the id from the origin remote |
| `clmd unapply` | Remove this clone's links |
| `clmd status` | Show links, leaks and sync state |
| `clmd sync` | Commit, pull and push the store now |
| `clmd uninstall` | Remove the Claude Code hooks |

## How projects are matched

A project's id comes from its `origin` remote, so every clone of
`git@github.com:me/app.git` (or `https://github.com/me/app`) on every device uses the
store folder `github.com/me/app/`:

```
claude-context/
  github.com/me/app/
    CLAUDE.md
    backend/CLAUDE.md
    .claude/agents/reviewer.md
```

Repos without an `origin`, or forks that should share their upstream's files, can be
given an id with `clmd link`.

clmd never replaces a file the project has. If a folder exists in the project (say
`.claude/`, because the team commits `.claude/settings.json`), clmd links the files
inside it instead of the whole folder.

## Things to know

- **Conflicts.** If two devices change the same lines, auto-sync pauses and Claude will
  tell you to run `clmd sync`, which explains how to resolve it with git in the store.
- **The team adds the same file.** If the project later commits its own `CLAUDE.md`,
  `git pull` replaces your link with theirs. Your copy stays in the store but no longer
  loads in that repo; `clmd status` lists it as "not linked".
- **Editors that replace files.** Some tools (`sed -i`, for one) save by writing a new
  file over the link. clmd notices at the next session start, copies your edit into the
  store and puts the link back.
- **Approval prompts.** Claude Code asks before editing files under `.claude/`, linked
  or not.
- **First session on a new device.** Claude Code reads `CLAUDE.md` before the hook links
  it, so clmd prints the file into that first session instead. Later sessions load it
  normally.
