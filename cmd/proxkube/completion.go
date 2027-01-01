package main

import (
	"fmt"
	"os"
	"regexp"
	"strings"
)

func runCompletion(args []string) error {
	shell := ""
	for _, a := range args {
		if !strings.HasPrefix(a, "-") && a != "completion" {
			shell = a
			break
		}
	}
	switch shell {
	case "bash":
		fmt.Print(withCommands(bashCompletionScript))
	case "zsh":
		fmt.Print(withCommands(zshCompletionScript))
	case "fish":
		fmt.Print(withCommands(fishCompletionScript))
	case "", "help":
		fmt.Fprintln(os.Stderr, `proxkube completion — generate shell completion scripts

Usage:
  proxkube completion <shell>

Supported shells: bash, zsh, fish

Examples:
  # Bash (add to ~/.bashrc):
  source <(proxkube completion bash)

  # Zsh (add to ~/.zshrc):
  source <(proxkube completion zsh)

  # Fish:
  proxkube completion fish | source`)
	default:
		return fmt.Errorf("unknown shell %q — supported: bash, zsh, fish", shell)
	}
	return nil
}

var helpLine = regexp.MustCompile(`(?m)^  ([a-z][a-z-]*)\s+(\S.*)$`)

// withCommands fills in the commands that the help lists, so the completion
// never falls behind.
func withCommands(script string) string {
	var words, zsh, fish strings.Builder
	_, list, _ := strings.Cut(helpText, "Cluster Management:")
	for _, m := range helpLine.FindAllStringSubmatch(list, -1) {
		text, _, _ := strings.Cut(m[2], "  ") // without the arguments
		text = strings.NewReplacer("'", "", ":", " -", `"`, "").Replace(text)
		fmt.Fprintf(&words, "%s ", m[1])
		fmt.Fprintf(&zsh, "        '%s:%s'\n", m[1], text)
		fmt.Fprintf(&fish, "complete -c proxkube -n $no_sub -a %s -d '%s'\n", m[1], text)
	}
	return strings.NewReplacer("@@WORDS@@", strings.TrimSpace(words.String()), "@@ZSH@@", zsh.String(), "@@FISH@@", fish.String()).Replace(script)
}

const bashCompletionScript = `# proxkube bash completion — source <(proxkube completion bash)
_proxkube() {
    local cur prev words cword
    _init_completion 2>/dev/null || {
        COMPREPLY=()
        cur="${COMP_WORDS[COMP_CWORD]}"
        prev="${COMP_WORDS[COMP_CWORD-1]}"
    }

    local top_cmds="@@WORDS@@"

    case "${prev}" in
        proxkube)
            COMPREPLY=( $(compgen -W "${top_cmds}" -- "${cur}") )
            return 0
            ;;
        addon)
            COMPREPLY=( $(compgen -W "list install remove upgrade" -- "${cur}") )
            return 0
            ;;
        gitops)
            COMPREPLY=( $(compgen -W "status plan setup off sync follow auto history rollback values" -- "${cur}") )
            return 0
            ;;
        scale)
            COMPREPLY=( $(compgen -W "add remove" -- "${cur}") )
            return 0
            ;;
        completion)
            COMPREPLY=( $(compgen -W "bash zsh fish" -- "${cur}") )
            return 0
            ;;
        --config|-c)
            _filedir '*.env'
            return 0
            ;;
    esac

    case "${cur}" in
        --*)
            COMPREPLY=( $(compgen -W "--config --help --version" -- "${cur}") )
            return 0
            ;;
    esac

    COMPREPLY=( $(compgen -W "${top_cmds}" -- "${cur}") )
}

complete -F _proxkube proxkube
`

const zshCompletionScript = `#compdef proxkube
# proxkube zsh completion — source <(proxkube completion zsh)

_proxkube() {
    local -a top_cmds addon_cmds gitops_cmds scale_cmds shells

    top_cmds=(
@@ZSH@@    )

    addon_cmds=(
        'list:List all addons and their status'
        'install:Install an addon'
        'remove:Remove an addon'
        'upgrade:Upgrade an addon to latest chart version'
    )

    gitops_cmds=(
        'status:What follows Git and what differs'
        'plan:Show what setup would do'
        'setup:Write the add-ons into Git and connect Argo CD'
        'off:Disconnect Argo CD, all apps keep running'
    )

    scale_cmds=(
        'add:Add new worker nodes to the cluster'
        'remove:Drain and remove worker nodes'
    )

    shells=(
        'bash:Bash completion script'
        'zsh:Zsh completion script'
        'fish:Fish completion script'
    )

    local state
    _arguments -C \
        '(-h --help)'{-h,--help}'[Show help]' \
        '(-v --version)'{-v,--version}'[Show version]' \
        '--config[Path to .env config file]:config file:_files -g "*.env"' \
        '1: :->command' \
        '*:: :->args' && return 0

    case $state in
        command)
            _describe -t commands 'proxkube command' top_cmds
            ;;
        args)
            case $words[1] in
                addon)
                    _arguments '1: :->sub' && return 0
                    case $state in sub) _describe 'addon subcommand' addon_cmds ;; esac
                    ;;
                gitops)
                    _arguments '1: :->sub' && return 0
                    case $state in sub) _describe 'gitops subcommand' gitops_cmds ;; esac
                    ;;
                scale)
                    _arguments '1: :->sub' && return 0
                    case $state in sub) _describe 'scale subcommand' scale_cmds ;; esac
                    ;;
                completion)
                    _arguments '1: :->sub' && return 0
                    case $state in sub) _describe 'shell' shells ;; esac
                    ;;
            esac
            ;;
    esac
}

_proxkube "$@"
`

const fishCompletionScript = `# proxkube fish completion — proxkube completion fish | source

# Disable file completion by default
complete -c proxkube -f

# Global flags
complete -c proxkube -l config -d 'Path to .env config file' -r -F
complete -c proxkube -l help   -s h -d 'Show help'
complete -c proxkube -l version -s v -d 'Show version'

# Top-level commands (only when no subcommand given)
set -l no_sub '__fish_use_subcommand'
@@FISH@@
# addon subcommands
complete -c proxkube -n '__fish_seen_subcommand_from addon' -a list    -d 'List addons and status'
complete -c proxkube -n '__fish_seen_subcommand_from addon' -a install  -d 'Install an addon'
complete -c proxkube -n '__fish_seen_subcommand_from addon' -a remove   -d 'Remove an addon'
complete -c proxkube -n '__fish_seen_subcommand_from addon' -a upgrade  -d 'Upgrade an addon'

# gitops subcommands
complete -c proxkube -n '__fish_seen_subcommand_from gitops' -a status  -d 'What follows Git and what differs'
complete -c proxkube -n '__fish_seen_subcommand_from gitops' -a plan    -d 'Show what setup would do'
complete -c proxkube -n '__fish_seen_subcommand_from gitops' -a setup   -d 'Write the add-ons into Git and connect Argo CD'
complete -c proxkube -n '__fish_seen_subcommand_from gitops' -a off     -d 'Disconnect Argo CD, all apps keep running'

# scale subcommands
complete -c proxkube -n '__fish_seen_subcommand_from scale' -a add     -d 'Add worker nodes'
complete -c proxkube -n '__fish_seen_subcommand_from scale' -a remove  -d 'Drain and remove workers'

# completion shells
complete -c proxkube -n '__fish_seen_subcommand_from completion' -a bash  -d 'Bash completion'
complete -c proxkube -n '__fish_seen_subcommand_from completion' -a zsh   -d 'Zsh completion'
complete -c proxkube -n '__fish_seen_subcommand_from completion' -a fish  -d 'Fish completion'
`
