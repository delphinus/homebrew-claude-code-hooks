_claude_code_hooks() {
    local cur prev
    cur="${COMP_WORDS[COMP_CWORD]}"
    prev="${COMP_WORDS[COMP_CWORD-1]}"

    case "$prev" in
        claude-code-hooks)
            COMPREPLY=($(compgen -W "save open backfill notify memory-sync setup completion" -- "$cur"))
            return
            ;;
        open)
            COMPREPLY=($(compgen -W "--list" -- "$cur"))
            return
            ;;
        backfill)
            COMPREPLY=($(compgen -W "--dry-run" -- "$cur"))
            return
            ;;
        memory-sync)
            COMPREPLY=($(compgen -W "--now --dry-run" -- "$cur"))
            return
            ;;
        setup)
            COMPREPLY=($(compgen -W "--diff" -- "$cur"))
            return
            ;;
        completion)
            COMPREPLY=($(compgen -W "bash zsh fish" -- "$cur"))
            return
            ;;
    esac
}

complete -F _claude_code_hooks claude-code-hooks
