package main

import (
	"fmt"
)

func runCompletion(args []string) error {
	if len(args) == 0 {
		fmt.Print(`synth completion — generate shell completion scripts

Usage:
  synth completion <shell>

Shells:
  bash        Bash completion
  zsh         Zsh completion
  fish        Fish completion

Examples:
  synth completion bash > /etc/bash_completion.d/synth
  synth completion zsh > ~/.zsh/completions/_synth
  synth completion fish > ~/.config/fish/completions/synth.fish
`)
		return nil
	}

	shell := args[0]
	switch shell {
	case "bash":
		fmt.Print(bashCompletion)
	case "zsh":
		fmt.Print(zshCompletion)
	case "fish":
		fmt.Print(fishCompletion)
	default:
		return fmt.Errorf("unsupported shell %q, supported: bash, zsh, fish", shell)
	}
	return nil
}

const bashCompletion = `# Bash completion for synth
_synth() {
    local cur prev commands
    COMPREPLY=()
    cur="${COMP_WORDS[COMP_CWORD]}"
    prev="${COMP_WORDS[COMP_CWORD-1]}"
    commands="start init run studio loop test config mcp plugin skill profile a2a wasm migrate create-edge-agent doctor completion version"

    if [[ ${COMP_CWORD} -eq 1 ]]; then
        COMPREPLY=($(compgen -W "${commands}" -- ${cur}))
        return 0
    fi

    case "${prev}" in
        init)
            COMPREPLY=($(compgen -W "--template --dry-run --help -t -h" -- ${cur}))
            return 0
            ;;
        run)
            COMPREPLY=($(compgen -W "--watch --prompt --help -w -p -h" -- ${cur}))
            return 0
            ;;
        studio)
            COMPREPLY=($(compgen -W "--addr --token --demo --checkpoint-db --eval-dir --wasm-dir --help -h" -- ${cur}))
            return 0
            ;;
        test)
            COMPREPLY=($(compgen -W "--verbose --help -v -h" -- ${cur}))
            return 0
            ;;
        mcp)
            COMPREPLY=($(compgen -W "list add remove start stop test tools --help" -- ${cur}))
            return 0
            ;;
        plugin)
            COMPREPLY=($(compgen -W "install list create remove --help" -- ${cur}))
            return 0
            ;;
        completion)
            COMPREPLY=($(compgen -W "bash zsh fish" -- ${cur}))
            return 0
            ;;
        --template|-t)
            COMPREPLY=($(compgen -W "quickstart basic with-tools multi-agent agent-with-cache agent-with-rag agent-with-metrics" -- ${cur}))
            return 0
            ;;
        --port|-p)
            COMPREPLY=($(compgen -W "6060 8080 3000" -- ${cur}))
            return 0
            ;;
    esac
}
complete -F _synth synth
`

const zshCompletion = `#compdef synth

_synth() {
    local -a commands
    commands=(
        'start:create and run an agent in one step'
        'init:create a new agent project'
        'run:build and run the current project'
        'studio:start offline DevUI'
        'loop:ReAct loop engineering'
        'test:run eval test suite'
        'config:manage configuration'
        'mcp:manage MCP servers'
        'plugin:manage plugins'
        'skill:manage evolved skills'
        'profile:display agent growth profile'
        'a2a:A2A protocol interop'
        'wasm:WASM plugin supply-chain toolchain'
        'migrate:rewrite module import paths for next major'
        'create-edge-agent:create an Edge Agent project'
        'doctor:health check'
        'completion:generate shell completion scripts'
        'version:show version'
    )

    _arguments -C \
        '1: :->cmd' \
        '*: :->args'

    case $state in
        cmd)
            _describe 'command' commands
            ;;
        args)
            case $words[1] in
                init)
                    _arguments \
                        '(-t --template)'{-t,--template}'[template name]:template:(quickstart basic with-tools multi-agent agent-with-cache agent-with-rag agent-with-metrics)' \
                        '--dry-run[preview files without creating]' \
                        '(-h --help)'{-h,--help}'[show help]'
                    ;;
                run)
                    _arguments \
                        '(-w --watch)'{-w,--watch}'[auto-rebuild on file changes]' \
                        '(-p --prompt)'{-p,--prompt}'[send message to agent]:message:' \
                        '(-h --help)'{-h,--help}'[show help]'
                    ;;
                studio)
                    _arguments \
                        '--addr[listen address]:addr:' \
                        '--token[optional bearer token]:token:' \
                        '--demo[run with demo data]' \
                        '--checkpoint-db[read-only sqlite checkpoint db]:path:_files' \
                        '--eval-dir[eval json reports directory]:dir:_directories' \
                        '--wasm-dir[local wasm artifacts directory]:dir:_directories' \
                        '(-h --help)'{-h,--help}'[show help]'
                    ;;
                test)
                    _arguments \
                        '(-v --verbose)'{-v,--verbose}'[show detailed output]' \
                        '(-h --help)'{-h,--help}'[show help]'
                    ;;
                mcp)
                    _arguments \
                        '1:subcommand:(list add remove start stop test tools)' \
                        '*::arg:->mcp_args'
                    ;;
                plugin)
                    _arguments \
                        '1:subcommand:(install list create remove)' \
                        '*::arg:->plugin_args'
                    ;;
                completion)
                    _arguments '1:shell:(bash zsh fish)'
                    ;;
            esac
            ;;
    esac
}

_synth "$@"
`

const fishCompletion = `# Fish completion for synth

# Subcommands
complete -c synth -n '__fish_use_subcommand' -a start -d 'create and run an agent in one step'
complete -c synth -n '__fish_use_subcommand' -a init -d 'create a new agent project'
complete -c synth -n '__fish_use_subcommand' -a run -d 'build and run the current project'
complete -c synth -n '__fish_use_subcommand' -a studio -d 'start offline DevUI'
complete -c synth -n '__fish_use_subcommand' -a loop -d 'ReAct loop engineering'
complete -c synth -n '__fish_use_subcommand' -a test -d 'run eval test suite'
complete -c synth -n '__fish_use_subcommand' -a config -d 'manage configuration'
complete -c synth -n '__fish_use_subcommand' -a mcp -d 'manage MCP servers'
complete -c synth -n '__fish_use_subcommand' -a plugin -d 'manage plugins'
complete -c synth -n '__fish_use_subcommand' -a skill -d 'manage evolved skills'
complete -c synth -n '__fish_use_subcommand' -a profile -d 'display agent growth profile'
complete -c synth -n '__fish_use_subcommand' -a a2a -d 'A2A protocol interop'
complete -c synth -n '__fish_use_subcommand' -a wasm -d 'WASM plugin supply-chain toolchain'
complete -c synth -n '__fish_use_subcommand' -a migrate -d 'rewrite module import paths for next major'
complete -c synth -n '__fish_use_subcommand' -a create-edge-agent -d 'create an Edge Agent project'
complete -c synth -n '__fish_use_subcommand' -a doctor -d 'health check'
complete -c synth -n '__fish_use_subcommand' -a completion -d 'generate shell completions'
complete -c synth -n '__fish_use_subcommand' -a version -d 'show version'

# init options
complete -c synth -n '__fish_seen_subcommand_from init' -s t -l template -d 'template name' -a 'quickstart basic with-tools multi-agent agent-with-cache agent-with-rag agent-with-metrics'
complete -c synth -n '__fish_seen_subcommand_from init' -l dry-run -d 'preview files without creating'
complete -c synth -n '__fish_seen_subcommand_from init' -s h -l help -d 'show help'

# run options
complete -c synth -n '__fish_seen_subcommand_from run' -s w -l watch -d 'auto-rebuild on file changes'
complete -c synth -n '__fish_seen_subcommand_from run' -s p -l prompt -d 'send message to agent'
complete -c synth -n '__fish_seen_subcommand_from run' -s h -l help -d 'show help'

# studio options
complete -c synth -n '__fish_seen_subcommand_from studio' -l addr -d 'listen address'
complete -c synth -n '__fish_seen_subcommand_from studio' -l token -d 'optional bearer token'
complete -c synth -n '__fish_seen_subcommand_from studio' -l demo -d 'run with demo data'
complete -c synth -n '__fish_seen_subcommand_from studio' -l checkpoint-db -d 'read-only sqlite checkpoint db'
complete -c synth -n '__fish_seen_subcommand_from studio' -l eval-dir -d 'eval json reports directory'
complete -c synth -n '__fish_seen_subcommand_from studio' -l wasm-dir -d 'local wasm artifacts directory'
complete -c synth -n '__fish_seen_subcommand_from studio' -s h -l help -d 'show help'

# test options
complete -c synth -n '__fish_seen_subcommand_from test' -s v -l verbose -d 'show detailed output'
complete -c synth -n '__fish_seen_subcommand_from test' -s h -l help -d 'show help'

# mcp subcommands
complete -c synth -n '__fish_seen_subcommand_from mcp' -a list -d 'list registered MCP servers'
complete -c synth -n '__fish_seen_subcommand_from mcp' -a add -d 'register a new MCP server'
complete -c synth -n '__fish_seen_subcommand_from mcp' -a remove -d 'remove MCP server'
complete -c synth -n '__fish_seen_subcommand_from mcp' -a start -d 'start MCP server'
complete -c synth -n '__fish_seen_subcommand_from mcp' -a stop -d 'stop MCP server'
complete -c synth -n '__fish_seen_subcommand_from mcp' -a test -d 'test MCP server connectivity'
complete -c synth -n '__fish_seen_subcommand_from mcp' -a tools -d 'list tools provided by MCP server'

# plugin subcommands
complete -c synth -n '__fish_seen_subcommand_from plugin' -a install -d 'install plugin from Go module'
complete -c synth -n '__fish_seen_subcommand_from plugin' -a list -d 'list installed plugins'
complete -c synth -n '__fish_seen_subcommand_from plugin' -a create -d 'create plugin project scaffold'
complete -c synth -n '__fish_seen_subcommand_from plugin' -a remove -d 'remove plugin'

# completion shells
complete -c synth -n '__fish_seen_subcommand_from completion' -a 'bash zsh fish'
`
