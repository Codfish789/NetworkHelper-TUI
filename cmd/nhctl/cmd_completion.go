package main

import (
	"fmt"
	"os"
	"strings"

	"github.com/Codfish789/NetworkHelper-TUI/internal/termutil"
)

const completionCommands = "tui webui status mode doctor diagnose history alerts health logs support-bundle test probe preview apply restore hosts backups audit rules sub config proxy redirect resolvers dns net scheduler cf ip-update speed-test ca jobs metrics state service core update completion version help"

const completionGlobalFlags = "--core-url --allow-insecure-core-url --core-ipc --secret-file --data-dir --core-bin --lang --timeout --json --webui-listen --webui-base-path --allow-lan --webui-trust-proxy --webui-auth --webui-token-file --webui-tls-cert --webui-tls-key --help --version"

const completionConfigKeys = "proxyListen proxyHttpListen forwardListen extraPorts blockQuic loopbackIP dualStackLoopback preferFamily probeTimeoutMs probeConcurrency probeSamples probeRounds scoreLatencyWeight scoreSpeedWeight proxyAllowAll refreshOnStartup logMaxFileMB logMaxBackups proxyResponseHeaderTimeoutSec dnsServerEnabled dnsServerListen autoConfigureSystemDns allowPrivateForward privateDomains outboundInterface"

func runCompletionCommand(args []string) int {
	if len(args) != 1 {
		fmt.Fprintln(os.Stderr, "usage: nhctl completion <bash|zsh|fish|powershell>")
		return 2
	}
	shell := strings.ToLower(strings.TrimSpace(args[0]))
	script, ok := renderCompletionScript(shell)
	if !ok {
		fmt.Fprintf(os.Stderr, "unsupported shell %q (use bash|zsh|fish|powershell)\n", termutil.Sanitize(shell))
		return 2
	}
	fmt.Print(script)
	return 0
}

func renderCompletionScript(shell string) (string, bool) {
	switch shell {
	case "bash":
		return bashCompletionScript, true
	case "zsh":
		return zshCompletionScript, true
	case "fish":
		return fishCompletionScript, true
	case "powershell", "pwsh":
		return powershellCompletionScript, true
	default:
		return "", false
	}
}

const bashCompletionScript = `# bash completion for nhctl
_nhctl_completions() {
    local cur prev cmd sub
    COMPREPLY=()
    cur="${COMP_WORDS[COMP_CWORD]}"
    prev="${COMP_WORDS[COMP_CWORD-1]}"

    local commands="` + completionCommands + `"
    local global_flags="` + completionGlobalFlags + `"

    if [[ ${cur} == -* ]]; then
        COMPREPLY=( $(compgen -W "${global_flags} --fresh --speed --commit --force --from-backup --initial --all --yes --file -o --out --bundle --id --cancel --listen --base-path --pubkey --show --limit --clear --enabled --provider --url --token-file --chat-id --events --cooldown --out-dir --hosts --sni-mode --mode --prefer-family --cdn-provider --custom-sni --exclude --tls-check --expected-version --port" -- "${cur}") )
        return 0
    fi

    cmd=""
    sub=""
    local i w
    for ((i=1; i < COMP_CWORD; i++)); do
        w="${COMP_WORDS[i]}"
        if [[ "${w}" == -* ]]; then
            continue
        fi
        if [[ -z "${cmd}" ]]; then
            cmd="${w}"
        elif [[ -z "${sub}" ]]; then
            sub="${w}"
        fi
    done

    if [[ -z "${cmd}" ]]; then
        COMPREPLY=( $(compgen -W "${commands}" -- "${cur}") )
        return 0
    fi

    case "${cmd}" in
        logs|log)
            if [[ "${sub}" == "level" ]]; then
                COMPREPLY=( $(compgen -W "debug info warn error" -- "${cur}") )
            elif [[ "${sub}" == "file" ]]; then
                COMPREPLY=( $(compgen -W "on off" -- "${cur}") )
            else
                COMPREPLY=( $(compgen -W "status level file clear download" -- "${cur}") )
            fi
            ;;
        config)
            if [[ "${sub}" == "set" ]]; then
                COMPREPLY=( $(compgen -W "` + completionConfigKeys + `" -- "${cur}") )
            else
                COMPREPLY=( $(compgen -W "show set" -- "${cur}") )
            fi
            ;;
        rules|rule)
            COMPREPLY=( $(compgen -W "list toggle group add patch edit rm reset import export" -- "${cur}") )
            ;;
        hosts|host)
            COMPREPLY=( $(compgen -W "status raw set-raw add flush apply restore backups backup" -- "${cur}") )
            ;;
        backups|backup)
            COMPREPLY=( $(compgen -W "list show restore" -- "${cur}") )
            ;;
        proxy)
            if [[ "${sub}" == "sni-mode" ]]; then
                COMPREPLY=( $(compgen -W "auto real random empty fragment passthrough ech" -- "${cur}") )
            else
                COMPREPLY=( $(compgen -W "status start stop restart sni-mode upstreams sni-cache stats" -- "${cur}") )
            fi
            ;;
        alerts|alert)
            COMPREPLY=( $(compgen -W "status set test" -- "${cur}") )
            ;;
        ca)
            if [[ "${sub}" == "firefox" ]]; then
                COMPREPLY=( $(compgen -W "policy apply remove" -- "${cur}") )
            elif [[ "${sub}" == "git" ]]; then
                COMPREPLY=( $(compgen -W "status apply remove" -- "${cur}") )
            elif [[ "${sub}" == "devtools" || "${sub}" == "dev" ]]; then
                COMPREPLY=( $(compgen -W "status apply remove git node python cargo all" -- "${cur}") )
            else
                COMPREPLY=( $(compgen -W "status init install remove rotate export bundle firefox git devtools" -- "${cur}") )
            fi
            ;;
        net|network)
            COMPREPLY=( $(compgen -W "interfaces" -- "${cur}") )
            ;;
        dns)
            if [[ "${sub}" == "cache" ]]; then
                COMPREPLY=( $(compgen -W "clear" -- "${cur}") )
            elif [[ "${sub}" == "system" ]]; then
                COMPREPLY=( $(compgen -W "status apply restore" -- "${cur}") )
            else
                COMPREPLY=( $(compgen -W "resolve cache system" -- "${cur}") )
            fi
            ;;
        state)
            COMPREPLY=( $(compgen -W "reset" -- "${cur}") )
            ;;
        sub|subs|subscription|subscriptions)
            COMPREPLY=( $(compgen -W "list add edit rm toggle preview sync sync-all" -- "${cur}") )
            ;;
        scheduler|sched)
            COMPREPLY=( $(compgen -W "status start stop" -- "${cur}") )
            ;;
        ip-update|ipupdate)
            COMPREPLY=( $(compgen -W "status start stop run config cf-ips" -- "${cur}") )
            ;;
        speed-test|speedtest)
            COMPREPLY=( $(compgen -W "status start stop run set config" -- "${cur}") )
            ;;
        service)
            COMPREPLY=( $(compgen -W "status install uninstall" -- "${cur}") )
            ;;
        webui|ui)
            if [[ "${sub}" == "service" ]]; then
                COMPREPLY=( $(compgen -W "status install uninstall restart" -- "${cur}") )
            elif [[ "${sub}" == "config" ]]; then
                COMPREPLY=( $(compgen -W "show set" -- "${cur}") )
            else
                COMPREPLY=( $(compgen -W "service config tls-init" -- "${cur}") )
            fi
            ;;
        core)
            if [[ "${sub}" == "update" ]]; then
                COMPREPLY=( $(compgen -W "check apply" -- "${cur}") )
            elif [[ "${sub}" == "persist" ]]; then
                COMPREPLY=( $(compgen -W "status on off" -- "${cur}") )
            else
                COMPREPLY=( $(compgen -W "status start stop restart persist path update" -- "${cur}") )
            fi
            ;;
        update|updates)
            COMPREPLY=( $(compgen -W "check apply" -- "${cur}") )
            ;;
        completion)
            COMPREPLY=( $(compgen -W "bash zsh fish powershell" -- "${cur}") )
            ;;
        redirect)
            COMPREPLY=( $(compgen -W "status install remove" -- "${cur}") )
            ;;
        cf|cloudflare)
            COMPREPLY=( $(compgen -W "status refresh custom custom-ips" -- "${cur}") )
            ;;
        resolvers|resolver)
            COMPREPLY=( $(compgen -W "bench" -- "${cur}") )
            ;;
    esac
}
complete -F _nhctl_completions nhctl
`

const zshCompletionScript = `#compdef nhctl

_nhctl() {
  local -a commands subcommands
  commands=(
    'tui:Launch interactive terminal UI'
    'webui:Start embedded WebUI or manage its service'
    'status:Show Core status summary'
    'mode:View or update acceleration modes'
    'doctor:Run diagnostics'
    'diagnose:Diagnose connectivity and TLS SNI strategies for a domain'
    'history:Show historical probe latency and speed trend'
    'alerts:Inspect, configure, or test headless webhook/push alerts'
    'health:Run active hosts health check'
    'logs:View, stream, configure, or download Core logs'
    'support-bundle:Print redacted diagnostic bundle'
    'test:Probe enabled or specified rules'
    'probe:Probe enabled or specified rules'
    'preview:Preview hosts changes and optionally commit'
    'apply:Probe and apply optimal hosts entries'
    'restore:Restore hosts entries'
    'hosts:Inspect, edit, flush, apply, or restore hosts'
    'backups:List, show, or restore hosts backups'
    'audit:Show audit trail'
    'rules:Manage acceleration rules'
    'sub:Manage cloud rule subscriptions'
    'config:Show or update safe Core configuration knobs'
    'proxy:Manage local anti-SNI proxy'
    'redirect:Manage loopback port redirection'
    'resolvers:Benchmark DNS resolvers'
    'dns:Resolve domains or clear DNS cache'
    'net:Inspect network interfaces for outbound binding'
    'scheduler:Manage background refresh scheduler'
    'cf:Inspect or refresh CDN edge IP pools'
    'ip-update:Manage automatic IP list updates'
    'speed-test:Manage periodic download speed tests'
    'ca:Manage and export local Root CA'
    'jobs:List, inspect, or cancel async jobs'
    'metrics:Print Prometheus metrics'
    'state:Reset runtime state'
    'service:Manage OS background Core service'
    'core:Control or update networkhelper-core binary'
    'update:Check or apply nhctl updates'
    'completion:Generate shell completion script'
    'version:Print nhctl version'
    'help:Show usage help'
  )

  _arguments -C \
    '--core-url[Core HTTP(S) origin URL]:url:' \
    '--allow-insecure-core-url[Allow cleartext non-loopback HTTP Core URL]' \
    '--core-ipc[Core Unix socket or Named Pipe path]:path:_files' \
    '--secret-file[Core Bearer secret file]:file:_files' \
    '--data-dir[Core data directory]:dir:_files -/' \
    '--core-bin[Path to networkhelper-core binary]:file:_files' \
    '--lang[UI language]:lang:(auto en-US zh-CN zh-TW ja-JP)' \
    '--timeout[Default request timeout]:duration:' \
    '--json[Emit JSON output]' \
    '--webui-listen[WebUI listen address]:addr:' \
    '--webui-base-path[WebUI sub-path prefix behind reverse proxy]:path:' \
    '--allow-lan[Allow non-loopback WebUI bind]' \
    '--webui-trust-proxy[Trust forwarded headers from loopback reverse proxies]' \
    '--webui-auth[Require WebUI authentication]' \
    '--webui-token-file[WebUI token file]:file:_files' \
    '--webui-tls-cert[WebUI TLS cert file]:file:_files' \
    '--webui-tls-key[WebUI TLS key file]:file:_files' \
    '1: :->cmd' \
    '2: :->sub' \
    '*::arg:->args'

  case "$state" in
    cmd)
      _describe 'command' commands
      ;;
    sub)
      case "$words[1]" in
        logs|log) _values 'action' status level file clear download ;;
        config) _values 'action' show set ;;
        rules|rule) _values 'action' list toggle group add patch edit rm reset import export ;;
        hosts|host) _values 'action' status raw set-raw add flush apply restore backups backup ;;
        backups|backup) _values 'action' list show restore ;;
        proxy) _values 'action' status start stop restart sni-mode upstreams sni-cache stats ;;
        alerts|alert) _values 'action' status set test ;;
        ca) _values 'action' status init install remove rotate export bundle firefox git devtools ;;
        dns) _values 'action' resolve cache system ;;
        net|network) _values 'action' interfaces ;;
        state) _values 'action' reset ;;
        sub|subs|subscription|subscriptions) _values 'action' list add edit rm toggle preview sync sync-all ;;
        scheduler|sched) _values 'action' status start stop ;;
        ip-update|ipupdate) _values 'action' status start stop run config cf-ips ;;
        speed-test|speedtest) _values 'action' status start stop run set config ;;
        service) _values 'action' status install uninstall ;;
        webui|ui) _values 'action' service config tls-init ;;
        core) _values 'action' status start stop restart persist path update ;;
        update|updates) _values 'action' check apply ;;
        completion) _values 'shell' bash zsh fish powershell ;;
        redirect) _values 'action' status install remove ;;
        cf|cloudflare) _values 'action' status refresh custom custom-ips ;;
        resolvers|resolver) _values 'action' bench ;;
      esac
      ;;
    args)
      case "$words[1]:$words[2]" in
        logs:level|log:level) _values 'level' debug info warn error ;;
        logs:file|log:file) _values 'state' on off ;;
        config:set) _values 'key' ` + completionConfigKeys + ` ;;
        proxy:sni-mode) _values 'mode' auto real random empty fragment passthrough ech ;;
        ca:firefox) _values 'action' policy apply remove ;;
        ca:git) _values 'action' status apply remove ;;
        ca:devtools|ca:dev) _values 'action' status apply remove git node python cargo all ;;
        dns:cache) _values 'action' clear ;;
        dns:system) _values 'action' status apply restore ;;
        core:update) _values 'action' check apply ;;
        core:persist) _values 'action' status on off ;;
        webui:service|ui:service) _values 'action' status install uninstall restart ;;
        webui:config|ui:config) _values 'action' show set ;;
      esac
      ;;
  esac
}

compdef _nhctl nhctl
`

const fishCompletionScript = `# fish completion for nhctl
complete -c nhctl -f
complete -c nhctl -n '__fish_use_subcommand' -a '` + completionCommands + `'
complete -c nhctl -n '__fish_seen_subcommand_from logs log' -a 'status level file clear download'
complete -c nhctl -n '__fish_seen_subcommand_from logs log; and __fish_seen_subcommand_from level' -a 'debug info warn error'
complete -c nhctl -n '__fish_seen_subcommand_from logs log; and __fish_seen_subcommand_from file' -a 'on off'
complete -c nhctl -n '__fish_seen_subcommand_from config' -a 'show set'
complete -c nhctl -n '__fish_seen_subcommand_from config; and __fish_seen_subcommand_from set' -a '` + completionConfigKeys + `'
complete -c nhctl -n '__fish_seen_subcommand_from rules' -a 'list toggle group add patch edit rm reset import export'
complete -c nhctl -n '__fish_seen_subcommand_from hosts' -a 'status raw set-raw add flush apply restore backups backup'
complete -c nhctl -n '__fish_seen_subcommand_from backups backup' -a 'list show restore'
complete -c nhctl -n '__fish_seen_subcommand_from proxy' -a 'status start stop restart sni-mode upstreams sni-cache stats'
complete -c nhctl -n '__fish_seen_subcommand_from proxy; and __fish_seen_subcommand_from sni-mode' -a 'auto real random empty fragment passthrough ech'
complete -c nhctl -n '__fish_seen_subcommand_from alerts alert' -a 'status set test'
complete -c nhctl -n '__fish_seen_subcommand_from ca' -a 'status init install remove rotate export bundle firefox git devtools'
complete -c nhctl -n '__fish_seen_subcommand_from ca; and __fish_seen_subcommand_from firefox' -a 'policy apply remove'
complete -c nhctl -n '__fish_seen_subcommand_from ca; and __fish_seen_subcommand_from git' -a 'status apply remove'
complete -c nhctl -n '__fish_seen_subcommand_from ca; and __fish_seen_subcommand_from devtools' -a 'status apply remove git node python cargo all'
complete -c nhctl -n '__fish_seen_subcommand_from net' -a 'interfaces'
complete -c nhctl -n '__fish_seen_subcommand_from dns' -a 'resolve cache system'
complete -c nhctl -n '__fish_seen_subcommand_from dns; and __fish_seen_subcommand_from cache' -a 'clear'
complete -c nhctl -n '__fish_seen_subcommand_from dns; and __fish_seen_subcommand_from system' -a 'status apply restore'
complete -c nhctl -n '__fish_seen_subcommand_from state' -a 'reset'
complete -c nhctl -n '__fish_seen_subcommand_from sub' -a 'list add edit rm toggle preview sync sync-all'
complete -c nhctl -n '__fish_seen_subcommand_from scheduler' -a 'status start stop'
complete -c nhctl -n '__fish_seen_subcommand_from ip-update' -a 'status start stop run config cf-ips'
complete -c nhctl -n '__fish_seen_subcommand_from speed-test' -a 'status start stop run set config'
complete -c nhctl -n '__fish_seen_subcommand_from service' -a 'status install uninstall'
complete -c nhctl -n '__fish_seen_subcommand_from webui' -a 'service config tls-init'
complete -c nhctl -n '__fish_seen_subcommand_from webui; and __fish_seen_subcommand_from service' -a 'status install uninstall restart'
complete -c nhctl -n '__fish_seen_subcommand_from webui; and __fish_seen_subcommand_from config' -a 'show set'
complete -c nhctl -n '__fish_seen_subcommand_from core' -a 'status start stop restart persist path update'
complete -c nhctl -n '__fish_seen_subcommand_from core; and __fish_seen_subcommand_from persist' -a 'status on off'
complete -c nhctl -n '__fish_seen_subcommand_from core; and __fish_seen_subcommand_from update' -a 'check apply'
complete -c nhctl -n '__fish_seen_subcommand_from update' -a 'check apply'
complete -c nhctl -n '__fish_seen_subcommand_from completion' -a 'bash zsh fish powershell'
complete -c nhctl -n '__fish_seen_subcommand_from redirect' -a 'status install remove'
complete -c nhctl -n '__fish_seen_subcommand_from cf' -a 'status refresh custom custom-ips'
complete -c nhctl -n '__fish_seen_subcommand_from resolvers' -a 'bench'
complete -c nhctl -l json -d 'Emit machine-readable JSON output'
complete -c nhctl -l lang -r -a 'auto en-US zh-CN zh-TW ja-JP' -d 'UI language'
complete -c nhctl -l core-url -r -d 'Core HTTP(S) origin URL'
complete -c nhctl -l core-ipc -r -d 'Core Unix socket or Named Pipe path'
complete -c nhctl -l data-dir -r -d 'Core data directory'
complete -c nhctl -l timeout -r -d 'Default request timeout'
complete -c nhctl -l webui-listen -r -d 'Built-in WebUI listen address'
complete -c nhctl -l webui-base-path -r -d 'Built-in WebUI sub-path prefix'
complete -c nhctl -l allow-lan -d 'Allow non-loopback WebUI bind'
complete -c nhctl -l webui-trust-proxy -d 'Trust forwarded headers from loopback reverse proxies'
complete -c nhctl -l webui-auth -d 'Require WebUI token authentication'
complete -c nhctl -l commit -d 'Commit previewed hosts plan'
complete -c nhctl -l yes -d 'Skip confirmation prompt'
complete -c nhctl -l force -d 'Bypass drastic-drop protection'
complete -c nhctl -l fresh -d 'Bypass cache'
complete -c nhctl -l initial -d 'Restore initial hosts snapshot'
complete -c nhctl -l help -d 'Show usage help'
complete -c nhctl -l version -d 'Print version'
`

const powershellCompletionScript = `# PowerShell completion for nhctl
Register-ArgumentCompleter -Native -CommandName nhctl -ScriptBlock {
    param($wordToComplete, $commandAst, $cursorPosition)
    $commands = @('tui','webui','status','mode','doctor','diagnose','history','alerts','health','logs','support-bundle','test','probe','preview','apply','restore','hosts','backups','audit','rules','sub','config','proxy','redirect','resolvers','dns','net','scheduler','cf','ip-update','speed-test','ca','jobs','metrics','state','service','core','update','completion','version','help')
    $globalFlags = @('--core-url','--allow-insecure-core-url','--core-ipc','--secret-file','--data-dir','--core-bin','--lang','--timeout','--json','--webui-listen','--webui-base-path','--allow-lan','--webui-trust-proxy','--webui-auth','--webui-token-file','--webui-tls-cert','--webui-tls-key','--help','--version','--fresh','--speed','--commit','--force','--from-backup','--initial','--all','--yes','--file','-o','--out','--bundle','--id','--cancel','--listen','--base-path','--pubkey','--show','--limit','--clear','--enabled','--provider','--url','--token-file','--chat-id','--events','--cooldown','--out-dir','--hosts','--sni-mode','--mode','--prefer-family','--cdn-provider','--custom-sni','--exclude','--tls-check','--expected-version','--port')
    $tokens = @($commandAst.CommandElements | Select-Object -Skip 1 | ForEach-Object { $_.Extent.Text } | Where-Object { $_ -and $_ -notlike '-*' })
    if ($wordToComplete -and $tokens.Count -gt 0 -and $tokens[-1] -eq $wordToComplete) {
        if ($tokens.Count -eq 1) { $tokens = @() } else { $tokens = $tokens[0..($tokens.Count - 2)] }
    }
    $candidates = @()
    if ($wordToComplete -like '-*') {
        $candidates = $globalFlags
    } elseif ($tokens.Count -eq 0) {
        $candidates = $commands
    } else {
        $cmd = $tokens[0].ToLowerInvariant()
        $sub = if ($tokens.Count -ge 2) { $tokens[1].ToLowerInvariant() } else { '' }
        switch ($cmd) {
            'logs'       { $candidates = if ($sub -eq 'level') { @('debug','info','warn','error') } elseif ($sub -eq 'file') { @('on','off') } else { @('status','level','file','clear','download') } }
            'log'        { $candidates = if ($sub -eq 'level') { @('debug','info','warn','error') } elseif ($sub -eq 'file') { @('on','off') } else { @('status','level','file','clear','download') } }
            'config'     { $candidates = if ($sub -eq 'set') { @('proxyListen','proxyHttpListen','forwardListen','extraPorts','blockQuic','loopbackIP','dualStackLoopback','preferFamily','probeTimeoutMs','probeConcurrency','probeSamples','probeRounds','scoreLatencyWeight','scoreSpeedWeight','proxyAllowAll','refreshOnStartup','logMaxFileMB','logMaxBackups','proxyResponseHeaderTimeoutSec','dnsServerEnabled','dnsServerListen','autoConfigureSystemDns','allowPrivateForward','privateDomains','outboundInterface') } else { @('show','set') } }
            'rules'      { $candidates = @('list','toggle','group','add','patch','edit','rm','reset','import','export') }
            'hosts'      { $candidates = @('status','raw','set-raw','add','flush','apply','restore','backups','backup') }
            'backups'    { $candidates = @('list','show','restore') }
            'backup'     { $candidates = @('list','show','restore') }
            'proxy'      { $candidates = if ($sub -eq 'sni-mode') { @('auto','real','random','empty','fragment','passthrough','ech') } else { @('status','start','stop','restart','sni-mode','upstreams','sni-cache','stats') } }
            'alerts'     { $candidates = @('status','set','test') }
            'alert'      { $candidates = @('status','set','test') }
            'ca'         { $candidates = if ($sub -eq 'firefox') { @('policy','apply','remove') } elseif ($sub -eq 'git') { @('status','apply','remove') } elseif ($sub -eq 'devtools' -or $sub -eq 'dev') { @('status','apply','remove','git','node','python','cargo','all') } else { @('status','init','install','remove','rotate','export','bundle','firefox','git','devtools') } }
            'net'        { $candidates = @('interfaces') }
            'dns'        { $candidates = if ($sub -eq 'cache') { @('clear') } elseif ($sub -eq 'system') { @('status','apply','restore') } else { @('resolve','cache','system') } }
            'state'      { $candidates = @('reset') }
            'sub'        { $candidates = @('list','add','edit','rm','toggle','preview','sync','sync-all') }
            'scheduler'  { $candidates = @('status','start','stop') }
            'ip-update'  { $candidates = @('status','start','stop','run','config','cf-ips') }
            'speed-test' { $candidates = @('status','start','stop','run','set','config') }
            'service'    { $candidates = @('status','install','uninstall') }
            'webui'      { $candidates = if ($sub -eq 'service') { @('status','install','uninstall','restart') } elseif ($sub -eq 'config') { @('show','set') } else { @('service','config','tls-init') } }
            'core'       { $candidates = if ($sub -eq 'update') { @('check','apply') } elseif ($sub -eq 'persist') { @('status','on','off') } else { @('status','start','stop','restart','persist','path','update') } }
            'update'     { $candidates = @('check','apply') }
            'completion' { $candidates = @('bash','zsh','fish','powershell') }
            'redirect'   { $candidates = @('status','install','remove') }
            'cf'         { $candidates = @('status','refresh','custom','custom-ips') }
            'resolvers'  { $candidates = @('bench') }
        }
    }
    $candidates | Where-Object { $_ -like "$wordToComplete*" } | ForEach-Object {
        [System.Management.Automation.CompletionResult]::new($_, $_, 'ParameterValue', $_)
    }
}
`
