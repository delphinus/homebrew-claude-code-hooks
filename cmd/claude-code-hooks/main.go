package main

import (
	"fmt"
	"os"

	"github.com/delphinus/homebrew-claude-code-hooks/internal/backfill"
	"github.com/delphinus/homebrew-claude-code-hooks/internal/completion"
	"github.com/delphinus/homebrew-claude-code-hooks/internal/ghguard"
	"github.com/delphinus/homebrew-claude-code-hooks/internal/hookdata"
	"github.com/delphinus/homebrew-claude-code-hooks/internal/memsync"
	"github.com/delphinus/homebrew-claude-code-hooks/internal/notify"
	"github.com/delphinus/homebrew-claude-code-hooks/internal/opencmd"
	"github.com/delphinus/homebrew-claude-code-hooks/internal/save"
	"github.com/delphinus/homebrew-claude-code-hooks/internal/setup"
	"github.com/delphinus/homebrew-claude-code-hooks/internal/stamp"
)

var version = "dev"

const usage = `Usage: claude-code-hooks <command> [args]

Commands:
  save              Save Claude Code conversation to Obsidian (reads JSON from stdin)
  open [ARG]        Open a session note in Obsidian (current session if no ARG;
                    ARG is a session id, a note path, or --list [N] for JSON)
  backfill [--dry-run]  Backfill related links between session notes
  notify TITLE MSG  Show macOS notification (suppressed if the originating pane is focused)
  stamp [--clear]   Record the session id on the kitty window, so the layout can be
                    restored after kitty exits (SessionStart hook, reads JSON from
                    stdin). --clear drops it again (SessionEnd hook)
  memory-sync [--now|--dry-run]
                    Sync auto-memory with the directory in CLAUDE_MEMORY_SYNC_DIR
                    (SessionStart / Stop hook, reads JSON from stdin). --now syncs
                    at once and prints what was done; --dry-run only prints it
  gh-guard          Ask before a gh command writes to a guarded host (PreToolUse hook, reads JSON from stdin)
  setup [--diff]    Merge hooks.json into ~/.claude/settings.json
  completion SHELL  Output shell completion script (bash, zsh, fish)

Flags:
  --version, -v     Show version

Optional:
  Obsidian の Advanced URI プラグインを導入すると、ノートを新しいタブで開きます。
  未導入の場合は既存のタブで開きます。
  https://github.com/Vinzent03/obsidian-advanced-uri
`

func main() {
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(1)
	}

	switch os.Args[1] {
	case "--version", "-v":
		fmt.Println(version)
		return
	}

	var err error

	switch os.Args[1] {
	case "save":
		input, e := hookdata.ReadFromStdin()
		if e != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", e)
			os.Exit(1)
		}
		err = save.Run(input)

	case "open":
		err = opencmd.Run(os.Args[2:])

	case "backfill":
		dryRun := len(os.Args) > 2 && os.Args[2] == "--dry-run"
		err = backfill.Run(dryRun)

	case "notify":
		title := "Claude Code"
		message := "User interaction required"
		if len(os.Args) > 2 {
			title = os.Args[2]
		}
		if len(os.Args) > 3 {
			message = os.Args[3]
		}
		err = notify.Run(title, message)

	case "stamp":
		if len(os.Args) > 2 {
			if os.Args[2] != "--clear" {
				fmt.Fprintf(os.Stderr, "unknown flag for stamp: %s\n\nusage: claude-code-hooks stamp [--clear]\n", os.Args[2])
				os.Exit(1)
			}
			// SessionEnd also sends a payload, but clearing needs nothing from it.
			err = stamp.Clear()
			break
		}
		input, e := hookdata.ReadFromStdin()
		if e != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", e)
			os.Exit(1)
		}
		err = stamp.Run(input.SessionID)

	case "memory-sync":
		o, ok := memsync.FromEnv()
		if len(os.Args) > 2 {
			switch os.Args[2] {
			case "--now", "--dry-run":
				if !ok {
					fmt.Fprintf(os.Stderr, "error: %s is not set\n", memsync.EnvSharedDir)
					os.Exit(1)
				}
				o.DryRun = os.Args[2] == "--dry-run"
				err = memsync.ManualRun(o, os.Stdout)
			default:
				fmt.Fprintf(os.Stderr, "unknown flag for memory-sync: %s\n\nusage: claude-code-hooks memory-sync [--now|--dry-run]\n", os.Args[2])
				os.Exit(1)
			}
			break
		}
		input, e := hookdata.ReadFromStdin()
		if e != nil || !ok {
			// Disabled, or no payload: never get in the way of the session.
			return
		}
		memsync.HookRun(o, input.HookEventName, input.TranscriptPath, os.Stdout, os.Stderr)
		return

	case "gh-guard":
		input, e := hookdata.ReadFromStdin()
		if e != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", e)
			os.Exit(1)
		}
		err = ghguard.Run(input)

	case "setup":
		diffMode := false
		if len(os.Args) > 2 {
			switch os.Args[2] {
			case "--diff":
				diffMode = true
			default:
				fmt.Fprintf(os.Stderr, "unknown flag for setup: %s\n\nusage: claude-code-hooks setup [--diff]\n", os.Args[2])
				os.Exit(1)
			}
		}
		err = setup.Run(diffMode)

	case "_session-end-bg":
		if len(os.Args) < 3 {
			os.Exit(1)
		}
		transcriptPath := ""
		if len(os.Args) >= 4 {
			transcriptPath = os.Args[3]
		}
		save.RunSessionEndBG(os.Args[2], transcriptPath)
		return

	case "completion":
		if len(os.Args) < 3 {
			fmt.Fprintln(os.Stderr, "usage: claude-code-hooks completion <bash|zsh|fish>")
			os.Exit(1)
		}
		script, e := completion.Script(os.Args[2])
		if e != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", e)
			os.Exit(1)
		}
		fmt.Print(script)

	default:
		fmt.Fprintf(os.Stderr, "unknown command: %s\n\n", os.Args[1])
		fmt.Fprint(os.Stderr, usage)
		os.Exit(1)
	}

	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}
