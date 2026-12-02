#compdef claude-code-hooks

_claude_code_hooks() {
    local -a commands
    commands=(
        'save:Save Claude Code conversation to Obsidian'
        'open:Open a session note in Obsidian'
        'backfill:Backfill related links between session notes'
        'notify:Show macOS notification'
        'memory-sync:Sync auto-memory with the shared directory'
        'setup:Merge hooks.json into settings.json'
        'completion:Output shell completion script'
    )

    _arguments -C \
        '1:command:->command' \
        '*::arg:->args'

    case "$state" in
        command)
            _describe 'command' commands
            ;;
        args)
            case "${words[1]}" in
                open)
                    _arguments '--list[List recent session notes as JSON]'
                    ;;
                backfill)
                    _arguments '--dry-run[Show what would be changed without modifying files]'
                    ;;
                memory-sync)
                    _arguments '(--dry-run)--now[Sync now and print what was done]' '(--now)--dry-run[Print what would be synced without changing anything]'
                    ;;
                setup)
                    _arguments '--diff[Show diff without applying changes]'
                    ;;
                completion)
                    _values 'shell' bash zsh fish
                    ;;
            esac
            ;;
    esac
}

_claude_code_hooks "$@"
