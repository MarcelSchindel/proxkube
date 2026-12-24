package main

import (
	"fmt"
	"os"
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
		fmt.Print(bashCompletionScript)
	case "zsh":
		fmt.Print(zshCompletionScript)
	case "fish":
		fmt.Print(fishCompletionScript)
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

const bashCompletionScript = `# proxkube bash completion — source <(proxkube completion bash)
_proxkube() {
    local cur prev words cword
    _init_completion 2>/dev/null || {
        COMPREPLY=()
        cur="${COMP_WORDS[COMP_CWORD]}"
        prev="${COMP_WORDS[COMP_CWORD-1]}"
    }

    local top_cmds="install reinstall destroy status health list addon gitops logs diagram secrets update completion cost scale upgrade vm-snap etcd-snap check-urls check-updates version help"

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
            COMPREPLY=( $(compgen -W "status setup" -- "${cur}") )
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
        'install:Create a new Kubernetes cluster on Proxmox'
        'reinstall:Tear down and recreate the cluster from scratch'
        'destroy:Permanently delete all cluster VMs and config'
        'status:Show nodes and running workloads'
        'health:Run health checks'
        'list:List known clusters'
        'addon:Manage addons (install/remove/upgrade/list)'
        'gitops:Manage GitOps with Gitea and ArgoCD'
        'logs:Stream addon logs'
        'diagram:Print ASCII cluster diagram'
        'secrets:Show addon credentials, URLs and tokens'
        'update:Update proxkube binary to latest release'
        'completion:Generate shell completion script'
        'cost:Show Proxmox resource usage per VM'
        'scale:Add or remove worker nodes'
        'upgrade:Guided Kubernetes version upgrade pipeline'
        'vm-snap:Manage Proxmox VM snapshots (create/rollback/delete)'
        'etcd-snap:Create and manage etcd backups'
        'check-urls:Validate addon ingress URLs'
        'check-updates:Check for Kubernetes version updates'
        'version:Print version'
        'help:Show help'
    )

    addon_cmds=(
        'list:List all addons and their status'
        'install:Install an addon'
        'remove:Remove an addon'
        'upgrade:Upgrade an addon to latest chart version'
    )

    gitops_cmds=(
        'status:Show ArgoCD sync/health status'
        'setup:Bootstrap Gitea repo and ArgoCD app-of-apps'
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
complete -c proxkube -n $no_sub -a install       -d 'Create a new Kubernetes cluster'
complete -c proxkube -n $no_sub -a reinstall      -d 'Tear down and recreate the cluster'
complete -c proxkube -n $no_sub -a destroy        -d 'Delete all cluster VMs'
complete -c proxkube -n $no_sub -a status         -d 'Show nodes and workloads'
complete -c proxkube -n $no_sub -a health         -d 'Run health checks'
complete -c proxkube -n $no_sub -a list           -d 'List known clusters'
complete -c proxkube -n $no_sub -a addon          -d 'Manage addons'
complete -c proxkube -n $no_sub -a gitops         -d 'Manage GitOps (Gitea + ArgoCD)'
complete -c proxkube -n $no_sub -a logs           -d 'Stream addon logs'
complete -c proxkube -n $no_sub -a diagram        -d 'Print ASCII cluster diagram'
complete -c proxkube -n $no_sub -a secrets        -d 'Show addon credentials and tokens'
complete -c proxkube -n $no_sub -a update         -d 'Update proxkube binary'
complete -c proxkube -n $no_sub -a completion     -d 'Generate shell completion script'
complete -c proxkube -n $no_sub -a cost           -d 'Show Proxmox resource usage per VM'
complete -c proxkube -n $no_sub -a scale          -d 'Add or remove worker nodes'
complete -c proxkube -n $no_sub -a upgrade        -d 'Guided Kubernetes version upgrade'
complete -c proxkube -n $no_sub -a vm-snap        -d 'Manage VM snapshots (create/rollback/delete)'
complete -c proxkube -n $no_sub -a etcd-snap      -d 'Create and manage etcd backups'
complete -c proxkube -n $no_sub -a check-urls     -d 'Validate addon ingress URLs'
complete -c proxkube -n $no_sub -a check-updates  -d 'Check for Kubernetes version updates'
complete -c proxkube -n $no_sub -a version        -d 'Print version'
complete -c proxkube -n $no_sub -a help           -d 'Show help'

# addon subcommands
complete -c proxkube -n '__fish_seen_subcommand_from addon' -a list    -d 'List addons and status'
complete -c proxkube -n '__fish_seen_subcommand_from addon' -a install  -d 'Install an addon'
complete -c proxkube -n '__fish_seen_subcommand_from addon' -a remove   -d 'Remove an addon'
complete -c proxkube -n '__fish_seen_subcommand_from addon' -a upgrade  -d 'Upgrade an addon'

# gitops subcommands
complete -c proxkube -n '__fish_seen_subcommand_from gitops' -a status  -d 'ArgoCD sync/health status'
complete -c proxkube -n '__fish_seen_subcommand_from gitops' -a setup   -d 'Bootstrap Gitea + ArgoCD'

# scale subcommands
complete -c proxkube -n '__fish_seen_subcommand_from scale' -a add     -d 'Add worker nodes'
complete -c proxkube -n '__fish_seen_subcommand_from scale' -a remove  -d 'Drain and remove workers'

# completion shells
complete -c proxkube -n '__fish_seen_subcommand_from completion' -a bash  -d 'Bash completion'
complete -c proxkube -n '__fish_seen_subcommand_from completion' -a zsh   -d 'Zsh completion'
complete -c proxkube -n '__fish_seen_subcommand_from completion' -a fish  -d 'Fish completion'
`
