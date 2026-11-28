package main

import (
	"fmt"
	"os"
)

const usage = `clmd keeps private Claude Code context files (CLAUDE.md, .claude/agents, ...)
for your projects in a private git repo, and links them into every clone without
the project's git ever seeing them.

Usage:
  clmd init [store-url]   clone the store and install the Claude Code hooks
  clmd apply [dir]        link this clone's files; with dir, every clone under it
  clmd adopt <path>       move a file or folder into the store and link it
  clmd link <id>          use <id> as this clone's project id (this machine only)
  clmd link --unset       go back to the id from the origin remote
  clmd unapply            remove this clone's links
  clmd status             show links, leaks and sync state
  clmd sync               commit, pull and push the store now
  clmd uninstall          remove the Claude Code hooks
`

func main() {
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	cmd, args := os.Args[1], os.Args[2:]

	if cmd == "hook" {
		runHook(args)
		return
	}

	var err error
	switch cmd {
	case "init":
		err = cmdInit(args)
	case "apply":
		err = cmdApply(args)
	case "adopt":
		err = cmdAdopt(args)
	case "link":
		err = cmdLink(args)
	case "unapply":
		err = cmdUnapply(args)
	case "status":
		err = cmdStatus(args)
	case "sync":
		err = cmdSync(args)
	case "uninstall":
		err = cmdUninstall(args)
	case "help", "-h", "--help":
		fmt.Print(usage)
	default:
		fmt.Fprintf(os.Stderr, "clmd: unknown command %q\n\n%s", cmd, usage)
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "clmd:", err)
		os.Exit(1)
	}
}
