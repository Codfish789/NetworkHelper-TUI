package i18n

import (
	"os"
	"strings"
)

// Lang represents a supported UI locale.
type Lang string

const (
	EN Lang = "en-US"
	ZH Lang = "zh-CN"
)

// Detect resolves the active language from explicit flag, env var, or OS locale.
func Detect(explicit string) Lang {
	cand := strings.TrimSpace(explicit)
	if cand == "" || strings.EqualFold(cand, "auto") {
		cand = strings.TrimSpace(os.Getenv("NETWORKHELPER_LANG"))
	}
	if cand == "" || strings.EqualFold(cand, "auto") {
		for _, env := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
			if v := strings.TrimSpace(os.Getenv(env)); v != "" {
				cand = v
				break
			}
		}
	}
	low := strings.ToLower(cand)
	if strings.HasPrefix(low, "zh") {
		return ZH
	}
	return EN
}

// T returns the localized phrase for key, falling back to EN.
func T(lang Lang, key string) string {
	if lang == ZH {
		if v, ok := zhCatalog[key]; ok {
			return v
		}
	}
	if v, ok := enCatalog[key]; ok {
		return v
	}
	return key
}

var enCatalog = map[string]string{
	"title":            "NetworkHelper-TUI (nhctl)",
	"core_status":      "Core Daemon",
	"modes_status":     "Operating Modes",
	"connected":        "Connected",
	"disconnected":     "Disconnected",
	"hosts_status":     "Hosts",
	"proxy_status":     "Local Proxy",
	"scheduler_status": "Scheduler",
	"ipupdate_status":  "IP Auto-Update",
	"subs_status":      "Subscriptions",
	"rules_status":     "Active Rules",
	"webui_status":     "Built-in WebUI",
	"running":          "Running",
	"stopped":          "Stopped",
	"writable":         "Writable",
	"readonly":         "Read-only (elevate Core)",
	"menu_rules":       "1) Rules & Groups (toggle/add/edit/del/import)",
	"menu_probe":       "2) Probe Latency (dry test, no hosts write)",
	"menu_optimize":    "3) Preview & Apply Optimization (safe diff)",
	"menu_results":     "4) View Last Probe Results & SNI Status",
	"menu_scheduler":   "5) Dual-Cycle Scheduler",
	"menu_resolvers":   "6) DNS Resolvers Benchmark",
	"menu_health":      "7) Health Check & Active Hosts",
	"menu_restore":     "8) Restore Hosts",
	"menu_proxy":       "9) Local MITM Proxy, Root CA & Redirect",
	"menu_core":        "0) Core Daemon & OS Service Manager",
	"menu_extra":       "m) Modes  s) Subscriptions  u) IP Auto-Update  d) Doctor  l) Logs  w) WebUI  g) EN/中  r) Refresh  q) Quit",
	"prompt_choice":    "Select option> ",
	"press_enter":      "Press Enter to continue...",
	"canceled":         "Operation canceled.",
	"confirm_commit":   "Commit these hosts changes now? (y/N): ",
	"no_core_hint":     "NetworkHelper-Core is not reachable. Press 0 to start Core or configure endpoint.",
}

var zhCatalog = map[string]string{
	"title":            "NetworkHelper-TUI 终端控制台 (nhctl)",
	"core_status":      "Core 核心",
	"modes_status":     "运行模式",
	"connected":        "已连接",
	"disconnected":     "未连接",
	"hosts_status":     "Hosts 状态",
	"proxy_status":     "本地反代",
	"scheduler_status": "定时守护",
	"ipupdate_status":  "IP 自动更新",
	"subs_status":      "云端订阅",
	"rules_status":     "已启用规则",
	"webui_status":     "内置 WebUI",
	"running":          "运行中",
	"stopped":          "已停止",
	"writable":         "可写",
	"readonly":         "只读（需提权运行 Core）",
	"menu_rules":       "1) 加速规则与分组（开关/增删改/导入导出）",
	"menu_probe":       "2) 测速评估（仅测速，不写入 hosts）",
	"menu_optimize":    "3) 预览并应用优化（先审变更再写入）",
	"menu_results":     "4) 查看上次测速结果与 SNI 诊断",
	"menu_scheduler":   "5) 定时刷新与健康检查守护",
	"menu_resolvers":   "6) DNS 解析节点实测",
	"menu_health":      "7) 生效条目健康检查",
	"menu_restore":     "8) 还原 Hosts",
	"menu_proxy":       "9) 本地反代 / 根证书 CA / 回环重定向",
	"menu_core":        "0) Core 核心与系统服务管理",
	"menu_extra":       "m) 模式  s) 云端订阅  u) IP自动更新  d) 自检  l) 日志  w) WebUI  g) EN/中  r) 刷新  q) 退出",
	"prompt_choice":    "请输入编号> ",
	"press_enter":      "按回车继续...",
	"canceled":         "操作已取消。",
	"confirm_commit":   "确认写入上述 hosts 变更？(y/N): ",
	"no_core_hint":     "未能连接到 NetworkHelper-Core，请按 0 启动 Core 或配置连接端点。",
}
