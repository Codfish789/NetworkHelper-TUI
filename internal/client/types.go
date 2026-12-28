package client

import (
	"fmt"
	"strings"
	"time"
)

// APIError matches NetworkHelper-Core Control API v1 error envelope.
type APIError struct {
	Code      string         `json:"code"`
	Message   string         `json:"message"`
	Details   map[string]any `json:"details,omitempty"`
	Retryable bool           `json:"retryable"`
	Status    int            `json:"-"`
}

func (e *APIError) Error() string {
	return fmt.Sprintf("[%s] %s", e.Code, e.Message)
}

type ErrorEnvelope struct {
	Error APIError `json:"error"`
}

type EndpointDescriptor struct {
	InstanceID       string    `json:"instanceId"`
	ProtocolVersion  string    `json:"protocolVersion"`
	PID              int       `json:"pid"`
	Mode             string    `json:"mode"`
	HTTPURL          string    `json:"httpUrl,omitempty"`
	IPCPath          string    `json:"ipcPath,omitempty"`
	Secret           string    `json:"secret,omitempty"`
	SecretConfigured bool      `json:"secretConfigured,omitempty"`
	SecretSource     string    `json:"secretSource,omitempty"`
	SecretFile       string    `json:"secretFile,omitempty"`
	StartedAt        time.Time `json:"startedAt,omitzero"`
}

type CoreInfo struct {
	Version            string       `json:"version"`
	Commit             string       `json:"commit"`
	BuildDate          string       `json:"buildDate"`
	ProtocolVersion    string       `json:"protocolVersion"`
	MinProtocolVersion string       `json:"minProtocolVersion"`
	InstanceID         string       `json:"instanceId"`
	Generation         int64        `json:"generation"`
	OS                 string       `json:"os"`
	Arch               string       `json:"arch"`
	PID                int          `json:"pid"`
	StartedAt          time.Time    `json:"startedAt"`
	Mode               string       `json:"mode"`
	Capabilities       Capabilities `json:"capabilities"`
	Paths              RuntimePaths `json:"paths"`
}

type Capabilities struct {
	HostsWritable   bool `json:"hostsWritable"`
	ProxySupported  bool `json:"proxySupported"`
	CATrustManage   bool `json:"caTrustManage"`
	RedirectSupport bool `json:"redirectSupport"`
	ICMPSupport     bool `json:"icmpSupport"`
}

type RuntimePaths struct {
	DataDir    string `json:"dataDir"`
	ConfigFile string `json:"configFile"`
	RulesFile  string `json:"rulesFile"`
	StateFile  string `json:"stateFile"`
	CADir      string `json:"caDir"`
	HostsFile  string `json:"hostsFile"`
	IPCAddress string `json:"ipcAddress,omitempty"`
}

type ResolverConfig struct {
	Type       string `yaml:"type" json:"type"` // doh | dot | udp | system
	Address    string `yaml:"address" json:"address"`
	Name       string `yaml:"name,omitempty" json:"name,omitempty"`
	ServerName string `yaml:"serverName,omitempty" json:"serverName,omitempty"`
	Enabled    *bool  `yaml:"enabled,omitempty" json:"enabled,omitempty"`
}

type DNSServerConfig struct {
	Enabled                bool     `yaml:"enabled" json:"enabled"`
	Listen                 string   `yaml:"listen" json:"listen"`
	AutoConfigureSystemDNS bool     `yaml:"autoConfigureSystemDns" json:"autoConfigureSystemDns"`
	AllowPrivateForward    bool     `yaml:"allowPrivateForward" json:"allowPrivateForward"`
	PrivateDomains         []string `yaml:"privateDomains,omitempty" json:"privateDomains,omitempty"`
}

type DNSServerPatch struct {
	Enabled                *bool     `json:"enabled,omitempty"`
	Listen                 *string   `json:"listen,omitempty"`
	AutoConfigureSystemDNS *bool     `json:"autoConfigureSystemDns,omitempty"`
	AllowPrivateForward    *bool     `json:"allowPrivateForward,omitempty"`
	PrivateDomains         *[]string `json:"privateDomains,omitempty"`
}

type DNSServerStatus struct {
	Running                bool     `json:"running"`
	Enabled                bool     `json:"enabled"`
	Listen                 string   `json:"listen"`
	AutoConfigureSystemDNS bool     `json:"autoConfigureSystemDns"`
	AllowPrivateForward    bool     `json:"allowPrivateForward"`
	PrivateDomains         []string `json:"privateDomains,omitempty"`
	SystemDNSActive        bool     `json:"systemDnsActive"`
	SystemDNSInterfaces    []string `json:"systemDnsInterfaces,omitempty"`
	SystemDNSError         string   `json:"systemDnsError,omitempty"`
	Queries                int64    `json:"queries"`
	RuleHits               int64    `json:"ruleHits"`
	HTTPSSuppressed        int64    `json:"httpsSuppressed,omitempty"`
	PrivateForwarded       int64    `json:"privateForwarded"`
	LastError              string   `json:"lastError,omitempty"`
}

type SystemDNSResult struct {
	Applied         bool     `json:"applied"`
	Restored        bool     `json:"restored"`
	Active          bool     `json:"active"`
	Interfaces      []string `json:"interfaces,omitempty"`
	OriginalServers []string `json:"originalServers,omitempty"`
	BackupPath      string   `json:"backupPath,omitempty"`
	Message         string   `json:"message,omitempty"`
	Error           string   `json:"error,omitempty"`
}

type ProbePatch struct {
	TimeoutMs            *int    `json:"timeoutMs,omitempty"`
	Concurrency          *int    `json:"concurrency,omitempty"`
	Samples              *int    `json:"samples,omitempty"`
	Rounds               *int    `json:"rounds,omitempty"`
	ResolveConcurrency   *int    `json:"resolveConcurrency,omitempty"`
	ResolveTimeoutMs     *int    `json:"resolveTimeoutMs,omitempty"`
	ResolveEarlyExitMs   *int    `json:"resolveEarlyExitMs,omitempty"`
	ICMP                 *bool   `json:"icmp,omitempty"`
	ICMPTimeoutMs        *int    `json:"icmpTimeoutMs,omitempty"`
	TLSCheck             *bool   `json:"tlsCheck,omitempty"`
	MaxCandidatesPerRule *int    `json:"maxCandidatesPerRule,omitempty"`
	MaxTLSProbes         *int    `json:"maxTlsProbes,omitempty"`
	SNIRescue            *bool   `json:"sniRescue,omitempty"`
	MaxRescueTLSProbes   *int    `json:"maxRescueTlsProbes,omitempty"`
	PreferFamily         *string `json:"preferFamily,omitempty"`
	ReuseWithinMinutes   *int    `json:"reuseWithinMinutes,omitempty"`
	CloudflareOptimize   *bool   `json:"cloudflareOptimize,omitempty"`
	CloudflareSource     *string `json:"cloudflareSource,omitempty"`
	CloudflareCacheDays  *int    `json:"cloudflareCacheDays,omitempty"`
}

type SpeedPatch struct {
	Enabled  *bool   `json:"enabled,omitempty"`
	Seconds  *int    `json:"seconds,omitempty"`
	MaxBytes *int64  `json:"maxBytes,omitempty"`
	ProbeURL *string `json:"probeUrl,omitempty"`
}

type ScorePatch struct {
	LatencyWeight *float64 `json:"latencyWeight,omitempty"`
	SpeedWeight   *float64 `json:"speedWeight,omitempty"`
}

type HostsConfig struct {
	Mode              string `yaml:"mode" json:"mode"`
	LoopbackIP        string `yaml:"loopbackIP" json:"loopbackIP"`
	DualStackLoopback bool   `yaml:"dualStackLoopback,omitempty" json:"dualStackLoopback,omitempty"`
	Tag               string `yaml:"tag" json:"tag"`
	FlushDNS          bool   `yaml:"flushDns" json:"flushDns"`
	FlushTimes        int    `yaml:"flushTimes" json:"flushTimes"`
	Backup            bool   `yaml:"backup" json:"backup"`
}

type HostsPatch struct {
	LoopbackIP        *string `json:"loopbackIP,omitempty"`
	DualStackLoopback *bool   `json:"dualStackLoopback,omitempty"`
	Tag               *string `json:"tag,omitempty"`
	FlushDNS          *bool   `json:"flushDns,omitempty"`
	FlushTimes        *int    `json:"flushTimes,omitempty"`
	Backup            *bool   `json:"backup,omitempty"`
}

type AlertsConfig struct {
	Enabled         bool     `yaml:"enabled" json:"enabled"`
	Provider        string   `yaml:"provider,omitempty" json:"provider,omitempty"`
	URL             string   `yaml:"url,omitempty" json:"url,omitempty"`
	Token           string   `yaml:"token,omitempty" json:"-"`
	TokenConfigured bool     `yaml:"-" json:"tokenConfigured,omitempty"`
	ChatID          string   `yaml:"chatId,omitempty" json:"chatId,omitempty"`
	Events          []string `yaml:"events,omitempty" json:"events,omitempty"`
	CooldownSec     int      `yaml:"cooldownSec,omitempty" json:"cooldownSec,omitempty"`
}

type AlertsPatch struct {
	Enabled     *bool     `json:"enabled,omitempty"`
	Provider    *string   `json:"provider,omitempty"`
	URL         *string   `json:"url,omitempty"`
	Token       *string   `json:"token,omitempty"`
	ChatID      *string   `json:"chatId,omitempty"`
	Events      *[]string `json:"events,omitempty"`
	CooldownSec *int      `json:"cooldownSec,omitempty"`
}

type AlertsStatus struct {
	Enabled         bool      `json:"enabled"`
	Provider        string    `json:"provider,omitempty"`
	URLConfigured   bool      `json:"urlConfigured"`
	TokenConfigured bool      `json:"tokenConfigured"`
	SentCount       int64     `json:"sentCount"`
	FailedCount     int64     `json:"failedCount"`
	LastSentAt      time.Time `json:"lastSentAt,omitzero"`
	LastError       string    `json:"lastError,omitempty"`
}

type AlertTestResponse struct {
	Sent       bool   `json:"sent"`
	Provider   string `json:"provider,omitempty"`
	StatusCode int    `json:"statusCode,omitempty"`
	Error      string `json:"error,omitempty"`
}

type ControlConfig struct {
	Listen           string   `yaml:"listen" json:"listen"`
	IPCPath          string   `yaml:"ipcPath,omitempty" json:"ipcPath,omitempty"`
	Secret           string   `yaml:"secret,omitempty" json:"-"`
	SecretConfigured bool     `yaml:"-" json:"secretConfigured,omitempty"`
	AllowExternal    bool     `yaml:"allowExternal,omitempty" json:"allowExternal,omitempty"`
	AllowedOrigins   []string `yaml:"allowedOrigins,omitempty" json:"allowedOrigins,omitempty"`
}

type SpeedConfig struct {
	Enabled  bool   `yaml:"enabled" json:"enabled"`
	Seconds  int    `yaml:"seconds" json:"seconds"`
	MaxBytes int64  `yaml:"maxBytes" json:"maxBytes"`
	ProbeURL string `yaml:"probeUrl" json:"probeUrl"`
}

type ScoreConfig struct {
	LatencyWeight float64 `yaml:"latencyWeight" json:"latencyWeight"`
	SpeedWeight   float64 `yaml:"speedWeight" json:"speedWeight"`
}

type SchedulerConfig struct {
	RefreshIntervalSec int  `yaml:"refreshIntervalSec" json:"refreshIntervalSec"`
	HealthCheckSec     int  `yaml:"healthCheckSec" json:"healthCheckSec"`
	RefreshOnStartup   bool `yaml:"refreshOnStartup" json:"refreshOnStartup"`
	AutoStart          bool `yaml:"autoStart" json:"autoStart"`
}

type ModeConfig struct {
	HostsOptimize bool `yaml:"hostsOptimize" json:"hostsOptimize"`
	SNIGuard      bool `yaml:"sniGuard" json:"sniGuard"`
}

// CoreConfig mirrors NetworkHelper-Core's top-level api/v1.Config schema.
type CoreConfig struct {
	SchemaVersion     int                     `yaml:"schemaVersion,omitempty" json:"schemaVersion,omitempty"`
	Language          string                  `yaml:"language" json:"language"`
	OutboundInterface string                  `yaml:"outboundInterface,omitempty" json:"outboundInterface,omitempty"`
	Modes             ModeConfig              `yaml:"modes" json:"modes"`
	Control           ControlConfig           `yaml:"control" json:"control"`
	Logging           LoggingConfig           `yaml:"logging" json:"logging"`
	Probe             ProbeConfig             `yaml:"probe" json:"probe"`
	Speed             SpeedConfig             `yaml:"speed" json:"speed"`
	Score             ScoreConfig             `yaml:"score" json:"score"`
	Hosts             HostsConfig             `yaml:"hosts" json:"hosts"`
	Proxy             ProxyConfig             `yaml:"proxy" json:"proxy"`
	DNSServer         DNSServerConfig         `yaml:"dnsServer,omitempty" json:"dnsServer"`
	Alerts            AlertsConfig            `yaml:"alerts,omitempty" json:"alerts"`
	Scheduler         SchedulerConfig         `yaml:"scheduler" json:"scheduler"`
	IPAutoUpdate      IPAutoUpdateConfig      `yaml:"ipAutoUpdate" json:"ipAutoUpdate"`
	SpeedTestSchedule SpeedTestScheduleConfig `yaml:"speedTestSchedule,omitempty" json:"speedTestSchedule,omitempty"`
	Resolvers         []ResolverConfig        `yaml:"resolvers" json:"resolvers"`
	FallbackToSystem  bool                    `yaml:"fallbackToSystem" json:"fallbackToSystem"`
}

type ProxyConfig struct {
	Enabled                  bool     `yaml:"enabled" json:"enabled"`
	Listen                   string   `yaml:"listen" json:"listen"`
	HTTPListen               string   `yaml:"httpListen" json:"httpListen"`
	ForwardListen            string   `yaml:"forwardListen,omitempty" json:"forwardListen,omitempty"`
	ExtraPorts               []int    `yaml:"extraPorts,omitempty" json:"extraPorts,omitempty"`
	BlockQUIC                bool     `yaml:"blockQuic,omitempty" json:"blockQuic,omitempty"`
	SNIMode                  string   `yaml:"sniMode" json:"sniMode"` // auto | real | random | empty | fragment | passthrough | ech
	CADir                    string   `yaml:"caDir,omitempty" json:"caDir,omitempty"`
	NSSUser                  string   `yaml:"nssUser,omitempty" json:"nssUser,omitempty"`
	NSSDataHome              string   `yaml:"nssDataHome,omitempty" json:"nssDataHome,omitempty"`
	AllowedDomains           []string `yaml:"allowedDomains,omitempty" json:"allowedDomains,omitempty"`
	AllowAll                 bool     `yaml:"allowAll" json:"allowAll"`
	IdleTimeoutSec           int      `yaml:"idleTimeoutSec" json:"idleTimeoutSec"`
	MaxConnections           int      `yaml:"maxConnections" json:"maxConnections"`
	ResponseHeaderTimeoutSec int      `yaml:"responseHeaderTimeoutSec" json:"responseHeaderTimeoutSec"`
	InsecureUpstream         bool     `yaml:"insecureUpstream" json:"insecureUpstream"`
}

type ProbeConfig struct {
	TimeoutMs            int                 `json:"timeoutMs"`
	Concurrency          int                 `json:"concurrency"`
	Samples              int                 `json:"samples"`
	Rounds               int                 `json:"rounds"`
	ResolveConcurrency   int                 `json:"resolveConcurrency"`
	ResolveTimeoutMs     int                 `json:"resolveTimeoutMs"`
	ResolveEarlyExitMs   int                 `json:"resolveEarlyExitMs"`
	ICMP                 bool                `json:"icmp"`
	ICMPTimeoutMs        int                 `json:"icmpTimeoutMs"`
	TLSCheck             bool                `json:"tlsCheck"`
	MaxCandidatesPerRule int                 `json:"maxCandidatesPerRule"`
	MaxTLSProbes         int                 `json:"maxTlsProbes"`
	SNIRescue            bool                `json:"sniRescue"`
	MaxRescueTLSProbes   int                 `json:"maxRescueTlsProbes"`
	PreferFamily         string              `json:"preferFamily"`
	ReuseWithinMinutes   int                 `json:"reuseWithinMinutes"`
	CloudflareOptimize   bool                `json:"cloudflareOptimize"`
	CloudflareSource     string              `json:"cloudflareSource"`
	CloudflareCustomIPs  []string            `json:"cloudflareCustomIPs,omitempty"`
	CDNCustomIPs         map[string][]string `json:"cdnCustomIPs,omitempty"`
	CDNSources           map[string]string   `json:"cdnSources,omitempty"`
	CloudflareCacheDays  int                 `json:"cloudflareCacheDays"`
}

type SpeedTestScheduleConfig struct {
	Enabled        bool `json:"enabled"`
	IntervalSec    int  `json:"intervalSec"`
	ApplyOnSuccess bool `json:"applyOnSuccess"`
}

type SpeedTestSchedulePatch struct {
	Enabled        *bool `json:"enabled,omitempty"`
	IntervalSec    *int  `json:"intervalSec,omitempty"`
	ApplyOnSuccess *bool `json:"applyOnSuccess,omitempty"`
}

type SpeedTestEvent struct {
	Timestamp time.Time `json:"timestamp"`
	Kind      string    `json:"kind"`
	AvgKBps   float64   `json:"avgKBps,omitempty"`
	MaxKBps   float64   `json:"maxKBps,omitempty"`
	Tested    int       `json:"tested,omitempty"`
	Message   string    `json:"message"`
}

type SpeedTestScheduleStatus struct {
	Running        bool             `json:"running"`
	Enabled        bool             `json:"enabled"`
	IntervalSec    int              `json:"intervalSec"`
	ApplyOnSuccess bool             `json:"applyOnSuccess"`
	RunCount       int64            `json:"runCount"`
	LastRunAt      time.Time        `json:"lastRunAt,omitzero"`
	NextRunAt      time.Time        `json:"nextRunAt,omitzero"`
	LastAvgKBps    float64          `json:"lastAvgKBps,omitempty"`
	LastMaxKBps    float64          `json:"lastMaxKBps,omitempty"`
	LastError      string           `json:"lastError,omitempty"`
	RecentEvents   []SpeedTestEvent `json:"recentEvents,omitempty"`
}

type IPAutoUpdatePatch struct {
	Enabled               *bool     `json:"enabled,omitempty"`
	IntervalSec           *int      `json:"intervalSec,omitempty"`
	AttemptsPerInterval   *int      `json:"attemptsPerInterval,omitempty"`
	RetryBackoffSec       *int      `json:"retryBackoffSec,omitempty"`
	RefreshCloudflarePool *bool     `json:"refreshCloudflarePool,omitempty"`
	ProbeOnUpdate         *bool     `json:"probeOnUpdate,omitempty"`
	ApplyOnUpdate         *bool     `json:"applyOnUpdate,omitempty"`
	CustomFeedURLs        *[]string `json:"customFeedUrls,omitempty"`
}

type ConfigPatchRequest struct {
	ExpectedVersion               *int64                  `json:"expectedVersion,omitempty"`
	Language                      *string                 `json:"language,omitempty"`
	OutboundInterface             *string                 `json:"outboundInterface,omitempty"`
	HostsOptimize                 *bool                   `json:"hostsOptimize,omitempty"`
	SNIGuard                      *bool                   `json:"sniGuard,omitempty"`
	HostsMode                     *string                 `json:"hostsMode,omitempty"`
	LoopbackIP                    *string                 `json:"loopbackIP,omitempty"`
	RefreshSec                    *int                    `json:"refreshIntervalSec,omitempty"`
	HealthSec                     *int                    `json:"healthCheckSec,omitempty"`
	RefreshStartup                *bool                   `json:"refreshOnStartup,omitempty"`
	AutoStart                     *bool                   `json:"autoStart,omitempty"`
	ProxyEnabled                  *bool                   `json:"proxyEnabled,omitempty"`
	ProxyListen                   *string                 `json:"proxyListen,omitempty"`
	ProxyHTTPListen               *string                 `json:"proxyHttpListen,omitempty"`
	ProxyForwardListen            *string                 `json:"proxyForwardListen,omitempty"`
	ProxyExtraPorts               *[]int                  `json:"proxyExtraPorts,omitempty"`
	ProxyBlockQUIC                *bool                   `json:"proxyBlockQuic,omitempty"`
	ProxySNIMode                  *string                 `json:"proxySniMode,omitempty"`
	ProxyAllowAll                 *bool                   `json:"proxyAllowAll,omitempty"`
	ProxyAllowed                  *[]string               `json:"proxyAllowedDomains,omitempty"`
	ControlAllowedOrigins         *[]string               `json:"controlAllowedOrigins,omitempty"`
	CFOptimize                    *bool                   `json:"cloudflareOptimize,omitempty"`
	CFCustomIPs                   *[]string               `json:"cloudflareCustomIPs,omitempty"`
	CDNCustomIPs                  *map[string][]string    `json:"cdnCustomIPs,omitempty"`
	CDNSources                    *map[string]string      `json:"cdnSources,omitempty"`
	SpeedEnabled                  *bool                   `json:"speedEnabled,omitempty"`
	PreferFamily                  *string                 `json:"preferFamily,omitempty"`
	IPAutoUpdate                  *IPAutoUpdatePatch      `json:"ipAutoUpdate,omitempty"`
	SpeedTestSchedule             *SpeedTestSchedulePatch `json:"speedTestSchedule,omitempty"`
	LogLevel                      *string                 `json:"logLevel,omitempty"`
	LogFileEnabled                *bool                   `json:"logFileEnabled,omitempty"`
	LogMaxFileMB                  *int                    `json:"logMaxFileMB,omitempty"`
	LogMaxBackups                 *int                    `json:"logMaxBackups,omitempty"`
	Resolvers                     *[]ResolverConfig       `json:"resolvers,omitempty"`
	FallbackToSystem              *bool                   `json:"fallbackToSystem,omitempty"`
	Probe                         *ProbePatch             `json:"probe,omitempty"`
	Speed                         *SpeedPatch             `json:"speed,omitempty"`
	Score                         *ScorePatch             `json:"score,omitempty"`
	Hosts                         *HostsPatch             `json:"hosts,omitempty"`
	ProxyIdleTimeoutSec           *int                    `json:"proxyIdleTimeoutSec,omitempty"`
	ProxyMaxConnections           *int                    `json:"proxyMaxConnections,omitempty"`
	ProxyResponseHeaderTimeoutSec *int                    `json:"proxyResponseHeaderTimeoutSec,omitempty"`
	DNSServer                     *DNSServerPatch         `json:"dnsServer,omitempty"`
	Alerts                        *AlertsPatch            `json:"alerts,omitempty"`
}

type Rule struct {
	ID              string   `json:"id"`
	Name            string   `json:"name"`
	Group           string   `json:"group"`
	Enabled         bool     `json:"enabled"`
	Domains         []string `json:"domains"`
	ResolveDomains  []string `json:"resolveDomains,omitempty"`
	StaticIPs       []string `json:"staticIPs,omitempty"`
	Port            int      `json:"port,omitempty"`
	ProbeURL        string   `json:"probeUrl,omitempty"`
	ForceCloudflare bool     `json:"forceCloudflare,omitempty"`
	SNIMode         string   `json:"sniMode,omitempty"`
	Mode            string   `json:"mode,omitempty"`
	PreferFamily    string   `json:"preferFamily,omitempty"`
	TLSCheck        *bool    `json:"tlsCheck,omitempty"`
	CDNProvider     string   `json:"cdnProvider,omitempty"`
	CustomSNI       string   `json:"customSni,omitempty"`
	ExcludeDomains  []string `json:"excludeDomains,omitempty"`
	Note            string   `json:"note,omitempty"`
	SubscriptionID  string   `json:"subscriptionId,omitempty"`
	Builtin         bool     `json:"builtin,omitempty"`
}

type RulePatch struct {
	ExpectedVersion *int64    `json:"expectedVersion,omitempty"`
	ClearTLSCheck   bool      `json:"clearTlsCheck,omitempty"`
	Name            *string   `json:"name,omitempty"`
	Group           *string   `json:"group,omitempty"`
	Enabled         *bool     `json:"enabled,omitempty"`
	Domains         *[]string `json:"domains,omitempty"`
	ResolveDomains  *[]string `json:"resolveDomains,omitempty"`
	StaticIPs       *[]string `json:"staticIPs,omitempty"`
	Port            *int      `json:"port,omitempty"`
	ProbeURL        *string   `json:"probeUrl,omitempty"`
	ForceCloudflare *bool     `json:"forceCloudflare,omitempty"`
	SNIMode         *string   `json:"sniMode,omitempty"`
	Mode            *string   `json:"mode,omitempty"`
	PreferFamily    *string   `json:"preferFamily,omitempty"`
	TLSCheck        *bool     `json:"tlsCheck,omitempty"`
	CDNProvider     *string   `json:"cdnProvider,omitempty"`
	CustomSNI       *string   `json:"customSni,omitempty"`
	ExcludeDomains  *[]string `json:"excludeDomains,omitempty"`
	Note            *string   `json:"note,omitempty"`
}

type RuleGroup struct {
	Name    string `json:"name"`
	Total   int    `json:"total"`
	Enabled int    `json:"enabled"`
}

type RuleSelectionRequest struct {
	ExpectedVersion int64    `json:"expectedVersion"`
	EnabledRuleIDs  []string `json:"enabledRuleIds"`
}

type RulesResponse struct {
	Version int64       `json:"version"`
	Rules   []Rule      `json:"rules"`
	Groups  []RuleGroup `json:"groups"`
}

type GroupToggleResponse struct {
	Version int64 `json:"version"`
	Changed int   `json:"changed"`
	Total   int   `json:"total"`
}

type RuleRestoreRequest struct {
	ExpectedVersion int64  `json:"expectedVersion"`
	Rules           []Rule `json:"rules"`
}

type RuleImportRequest struct {
	Content          string `json:"content,omitempty"`
	URL              string `json:"url,omitempty"`
	ExpectedSHA256   string `json:"expectedSha256,omitempty"`
	Ed25519PublicKey string `json:"ed25519PublicKey,omitempty"`
	Signature        string `json:"signature,omitempty"`
	AllowOverwrite   bool   `json:"allowOverwrite,omitempty"`
}

type RuleImportResponse struct {
	Version           int64    `json:"version"`
	Imported          int      `json:"imported"`
	Total             int      `json:"total"`
	CustomIPsImported int      `json:"customIpsImported,omitempty"`
	IPFeedsImported   int      `json:"ipFeedsImported,omitempty"`
	Warnings          []string `json:"warnings,omitempty"`
}

type HostsEntry struct {
	Domain string `json:"domain"`
	IP     string `json:"ip"`
	RuleID string `json:"ruleId,omitempty"`
}

type HostsStatus struct {
	DynamicEntryCount int          `json:"dynamicEntryCount"`
	Path              string       `json:"path"`
	Tag               string       `json:"tag"`
	Mode              string       `json:"mode"`
	LoopbackIP        string       `json:"loopbackIP"`
	Writable          bool         `json:"writable"`
	WriteError        string       `json:"writeError,omitempty"`
	HasBackup         bool         `json:"hasBackup"`
	Digest            string       `json:"digest"`
	EntryCount        int          `json:"entryCount"`
	Entries           []HostsEntry `json:"entries"`
	LockHolder        string       `json:"lockHolder,omitempty"`
}

type HostsRawDocument struct {
	Path      string `json:"path"`
	Writable  bool   `json:"writable"`
	Digest    string `json:"digest"`
	SizeBytes int64  `json:"sizeBytes"`
	Content   string `json:"content"`
}

type HostsRawWriteRequest struct {
	Content        string `json:"content"`
	ExpectedDigest string `json:"expectedDigest,omitempty"`
	CreateBackup   *bool  `json:"createBackup,omitempty"`
	FlushDNS       *bool  `json:"flushDns,omitempty"`
}

type ResolverNodeResult struct {
	Name      string   `json:"name"`
	Type      string   `json:"type"`
	Address   string   `json:"address"`
	Success   bool     `json:"success"`
	LatencyMs float64  `json:"latencyMs"`
	IPs       []string `json:"ips,omitempty"`
	Error     string   `json:"error,omitempty"`
}

type CandidateMetric struct {
	IP              string          `json:"ip"`
	Family          string          `json:"family"`
	Source          string          `json:"source"`
	TCPReachable    bool            `json:"tcpReachable"`
	TCPLatencyMs    float64         `json:"tcpLatencyMs"`
	JitterMs        float64         `json:"jitterMs"`
	TCPSuccesses    int             `json:"tcpSuccesses,omitempty"`
	TCPAttempts     int             `json:"tcpAttempts,omitempty"`
	PacketLoss      float64         `json:"packetLoss,omitempty"`
	ICMPLatencyMs   float64         `json:"icmpLatencyMs,omitempty"`
	TLSChecked      bool            `json:"tlsChecked"`
	TLSValid        bool            `json:"tlsValid"`
	TLSLatencyMs    float64         `json:"tlsLatencyMs,omitempty"`
	TLSErrorKind    string          `json:"tlsErrorKind,omitempty"`
	TLSError        string          `json:"tlsError,omitempty"`
	HTTPStatus      int             `json:"httpStatus,omitempty"`
	DomainTLSValid  map[string]bool `json:"domainTlsValid,omitempty"`
	ResolvedDomains []string        `json:"resolvedDomains,omitempty"`
	SpeedBytesSec   float64         `json:"speedBytesSec,omitempty"`
	Score           float64         `json:"score"`
}

type DomainSelection struct {
	Domain      string  `json:"domain"`
	IPv4        string  `json:"ipv4,omitempty"`
	IPv6        string  `json:"ipv6,omitempty"`
	LatencyMs   float64 `json:"latencyMs"`
	JitterMs    float64 `json:"jitterMs"`
	SpeedKBps   float64 `json:"speedKBps,omitempty"`
	TLSVerified bool    `json:"tlsVerified"`
	Source      string  `json:"source,omitempty"`
}

type RuleProbeResult struct {
	RuleID           string               `json:"ruleId"`
	RuleName         string               `json:"ruleName"`
	Group            string               `json:"group"`
	Signature        string               `json:"signature,omitempty"`
	Status           string               `json:"status"`
	Reused           bool                 `json:"reused,omitempty"`
	SNIBlocked       bool                 `json:"sniBlocked,omitempty"`
	SNIRescued       bool                 `json:"sniRescued,omitempty"`
	SystemFallback   bool                 `json:"systemFallback,omitempty"`
	CloudflareActive bool                 `json:"cloudflareActive,omitempty"`
	CDNProviders     []string             `json:"cdnProviders,omitempty"`
	Reason           string               `json:"reason,omitempty"`
	SelectedIP       string               `json:"selectedIp,omitempty"`
	SelectedIPv6     string               `json:"selectedIpv6,omitempty"`
	BestLatencyMs    float64              `json:"bestLatencyMs,omitempty"`
	JitterMs         float64              `json:"jitterMs,omitempty"`
	SpeedKBps        float64              `json:"speedKBps,omitempty"`
	Selections       []DomainSelection    `json:"selections,omitempty"`
	Candidates       []CandidateMetric    `json:"candidates,omitempty"`
	ResolverStats    []ResolverNodeResult `json:"resolverStats,omitempty"`
	DurationMs       int64                `json:"durationMs"`
	MeasuredAt       time.Time            `json:"measuredAt"`
}

type HostsDiffEntry struct {
	Action string `json:"action"`
	Domain string `json:"domain"`
	OldIP  string `json:"oldIp,omitempty"`
	NewIP  string `json:"newIp,omitempty"`
	RuleID string `json:"ruleId,omitempty"`
}

type PlanSummary struct {
	Added     int `json:"added"`
	Replaced  int `json:"replaced"`
	Removed   int `json:"removed"`
	Unchanged int `json:"unchanged"`
}

type ApplyPlan struct {
	PlanID             string            `json:"planId"`
	CreatedAt          time.Time         `json:"createdAt"`
	ExpiresAt          time.Time         `json:"expiresAt"`
	Mode               string            `json:"mode"`
	Modes              ModeStatus        `json:"modes"`
	ConfigVersion      int64             `json:"configVersion"`
	RulesVersion       int64             `json:"rulesVersion"`
	HostsDigest        string            `json:"hostsDigest"`
	Consumed           bool              `json:"consumed"`
	Entries            []HostsEntry      `json:"entries"`
	Changes            []HostsDiffEntry  `json:"changes"`
	Results            []RuleProbeResult `json:"results"`
	Summary            PlanSummary       `json:"summary"`
	SkippedNoCandidate int               `json:"skippedNoCandidate,omitempty"`
	SkippedRules       []string          `json:"skippedRules,omitempty"`
	Warnings           []string          `json:"warnings,omitempty"`
}

type FlushResult struct {
	Status    string   `json:"status"`
	Attempts  int      `json:"attempts"`
	Successes int      `json:"successes"`
	Commands  []string `json:"commands,omitempty"`
	Error     string   `json:"error,omitempty"`
}

type ApplyOutcome struct {
	DynamicEntryCount  int               `json:"dynamicEntryCount"`
	Action             string            `json:"action"`
	Success            bool              `json:"success"`
	PartialSuccess     bool              `json:"partialSuccess"`
	HostsCommitted     bool              `json:"hostsCommitted"`
	EntryCount         int               `json:"entryCount"`
	SkippedNoCandidate int               `json:"skippedNoCandidate,omitempty"`
	SkippedRules       []string          `json:"skippedRules,omitempty"`
	Flush              FlushResult       `json:"flush"`
	StateUpdated       bool              `json:"stateUpdated"`
	StateError         string            `json:"stateError,omitempty"`
	PlanID             string            `json:"planId,omitempty"`
	Results            []RuleProbeResult `json:"results,omitempty"`
	Warnings           []string          `json:"warnings,omitempty"`
	AppliedAt          time.Time         `json:"appliedAt"`
}

// Failed reports whether the apply operation either did not commit hosts or did not fully succeed.
func (o ApplyOutcome) Failed() bool {
	return !o.HostsCommitted || !o.Success
}

// OutcomeDetails returns deduplicated, trimmed warning and error messages recorded on the outcome.
func (o ApplyOutcome) OutcomeDetails() []string {
	var details []string
	containsSubstr := func(needle string) bool {
		for _, existing := range details {
			if strings.Contains(existing, needle) {
				return true
			}
		}
		return false
	}
	for _, w := range o.Warnings {
		if s := strings.TrimSpace(w); s != "" && !containsSubstr(s) {
			details = append(details, s)
		}
	}
	flushStatus := strings.TrimSpace(o.Flush.Status)
	flushErr := strings.TrimSpace(o.Flush.Error)
	if strings.EqualFold(flushStatus, "failed") || flushErr != "" {
		if flushErr != "" {
			if !containsSubstr(flushErr) {
				details = append(details, "DNS flush failed: "+flushErr)
			}
		} else {
			hasDNS := false
			for _, existing := range details {
				if strings.Contains(strings.ToLower(existing), "dns") {
					hasDNS = true
					break
				}
			}
			if !hasDNS {
				details = append(details, "DNS flush failed")
			}
		}
	}
	if se := strings.TrimSpace(o.StateError); se != "" && !containsSubstr(se) {
		details = append(details, "state error: "+se)
	}
	if o.SkippedNoCandidate > 0 || len(o.SkippedRules) > 0 {
		count := o.SkippedNoCandidate
		if count <= 0 {
			count = len(o.SkippedRules)
		}
		var names []string
		for _, r := range o.SkippedRules {
			if s := strings.TrimSpace(r); s != "" {
				names = append(names, s)
			}
		}
		msg := fmt.Sprintf("skipped %d rule(s) with no candidate", count)
		if len(names) > 0 {
			msg += ": " + strings.Join(names, ", ")
		}
		hasSkipped := false
		for _, existing := range details {
			if strings.Contains(strings.ToLower(existing), "skipped") {
				hasSkipped = true
				break
			}
		}
		if !hasSkipped {
			details = append(details, msg)
		}
	}
	return details
}

type HealthCheckItem struct {
	RuleID       string  `json:"ruleId,omitempty"`
	Domain       string  `json:"domain"`
	IP           string  `json:"ip"`
	Port         int     `json:"port"`
	LoopbackOnly bool    `json:"loopbackOnly"`
	TCPReachable bool    `json:"tcpReachable"`
	TLSValid     bool    `json:"tlsValid"`
	LatencyMs    float64 `json:"latencyMs"`
	Healthy      bool    `json:"healthy"`
	Error        string  `json:"error,omitempty"`
}

type HealthReport struct {
	CheckedAt time.Time         `json:"checkedAt"`
	Total     int               `json:"total"`
	Healthy   int               `json:"healthy"`
	Unhealthy int               `json:"unhealthy"`
	Items     []HealthCheckItem `json:"items"`
}

type ProxyStatus struct {
	Running            bool      `json:"running"`
	Listen             string    `json:"listen"`
	HTTPListen         string    `json:"httpListen"`
	HTTPListenError    string    `json:"httpListenError,omitempty"`
	ForwardListen      string    `json:"forwardListen,omitempty"`
	ForwardListenError string    `json:"forwardListenError,omitempty"`
	ForwardConns       int64     `json:"forwardConns"`
	ExtraPorts         []int     `json:"extraPorts,omitempty"`
	BlockQUIC          bool      `json:"blockQuic,omitempty"`
	QUICBlockedCount   int64     `json:"quicBlockedCount,omitempty"`
	SNIMode            string    `json:"sniMode"`
	AllowAll           bool      `json:"allowAll"`
	AllowedCount       int       `json:"allowedCount"`
	RestartRequired    bool      `json:"restartRequired"`
	ActiveConns        int64     `json:"activeConns"`
	HTTPSRequests      int64     `json:"httpsRequests"`
	HTTPRequests       int64     `json:"httpRequests"`
	TunneledConns      int64     `json:"tunneledConns"`
	BytesIn            int64     `json:"bytesIn,omitempty"`
	BytesOut           int64     `json:"bytesOut,omitempty"`
	CertCacheSize      int       `json:"certCacheSize"`
	StartedAt          time.Time `json:"startedAt,omitzero"`
	LastUpstreamIP     string    `json:"lastUpstreamIp,omitempty"`
	LastError          string    `json:"lastError,omitempty"`
}

type DomainTrafficStat struct {
	Host           string    `json:"host"`
	Requests       int64     `json:"requests"`
	Successes      int64     `json:"successes"`
	Errors         int64     `json:"errors"`
	CATrustErrors  int64     `json:"caTrustErrors"`
	BytesIn        int64     `json:"bytesIn"`
	BytesOut       int64     `json:"bytesOut"`
	AvgLatencyMs   float64   `json:"avgLatencyMs"`
	LastLatencyMs  float64   `json:"lastLatencyMs"`
	LastSNIMode    string    `json:"lastSniMode,omitempty"`
	LastUpstreamIP string    `json:"lastUpstreamIp,omitempty"`
	LastStatus     int       `json:"lastStatus,omitempty"`
	LastError      string    `json:"lastError,omitempty"`
	LastSeenAt     time.Time `json:"lastSeenAt,omitzero"`
}

type ProxyDomainStatsResponse struct {
	Items         []DomainTrafficStat `json:"items"`
	TotalBytesIn  int64               `json:"totalBytesIn"`
	TotalBytesOut int64               `json:"totalBytesOut"`
	SNIHits       map[string]int64    `json:"sniHits"`
}

type FirefoxPolicyResponse struct {
	PolicyJSON string            `json:"policyJson"`
	Paths      map[string]string `json:"paths"`
	CertPath   string            `json:"certPath"`
}

type FirefoxPolicyApplyResponse struct {
	Applied         bool   `json:"applied"`
	Removed         bool   `json:"removed"`
	Installed       bool   `json:"installed"`
	Path            string `json:"path,omitempty"`
	CertPath        string `json:"certPath,omitempty"`
	Message         string `json:"message,omitempty"`
	RestartRequired bool   `json:"restartRequired"`
}

type ProbeHistoryPoint struct {
	Timestamp    time.Time `json:"timestamp"`
	Kind         string    `json:"kind"` // probe | apply | speedtest | health
	TotalRules   int       `json:"totalRules"`
	OKRules      int       `json:"okRules"`
	NoCandidate  int       `json:"noCandidate"`
	AvgLatencyMs float64   `json:"avgLatencyMs"`
	AvgSpeedKBps float64   `json:"avgSpeedKBps,omitempty"`
	EntryCount   int       `json:"entryCount,omitempty"`
}

type DiagnosticsHistoryResponse struct {
	Points []ProbeHistoryPoint `json:"points"`
}

type CAStatus struct {
	CADir                  string    `json:"caDir"`
	CertPath               string    `json:"certPath"`
	KeyPath                string    `json:"keyPath"`
	BundlePath             string    `json:"bundlePath,omitempty"`
	Exists                 bool      `json:"exists"`
	Valid                  bool      `json:"valid"`
	PermissionsSafe        bool      `json:"permissionsSafe"`
	Subject                string    `json:"subject,omitempty"`
	NotBefore              time.Time `json:"notBefore,omitzero"`
	NotAfter               time.Time `json:"notAfter,omitzero"`
	FingerprintSHA256      string    `json:"fingerprintSha256,omitempty"`
	SystemTrusted          bool      `json:"systemTrusted"`
	SystemUntrusted        bool      `json:"systemUntrusted,omitempty"`
	SystemTrustDetail      string    `json:"systemTrustDetail,omitempty"`
	NSSTrusted             bool      `json:"nssTrusted"`
	NSSDetail              string    `json:"nssDetail,omitempty"`
	FirefoxPolicyInstalled bool      `json:"firefoxPolicyInstalled"`
	FirefoxPolicyPath      string    `json:"firefoxPolicyPath,omitempty"`
	Error                  string    `json:"error,omitempty"`
}

type RedirectStatus struct {
	Supported  bool   `json:"supported"`
	Needed     bool   `json:"needed"`
	Installed  bool   `json:"installed"`
	LoopbackIP string `json:"loopbackIP"`
	TargetPort int    `json:"targetPort"`
	Command    string `json:"command,omitempty"`
	Detail     string `json:"detail,omitempty"`
}

type SchedulerEvent struct {
	Timestamp time.Time `json:"timestamp"`
	Kind      string    `json:"kind"`
	Message   string    `json:"message"`
}

type SchedulerStatus struct {
	Running            bool             `json:"running"`
	RefreshIntervalSec int              `json:"refreshIntervalSec"`
	HealthCheckSec     int              `json:"healthCheckSec"`
	RefreshOnStartup   bool             `json:"refreshOnStartup"`
	RunCount           int64            `json:"runCount"`
	HealthCount        int64            `json:"healthCount"`
	LastRefreshAt      time.Time        `json:"lastRefreshAt,omitzero"`
	NextRefreshAt      time.Time        `json:"nextRefreshAt,omitzero"`
	LastHealthAt       time.Time        `json:"lastHealthAt,omitzero"`
	LastError          string           `json:"lastError,omitempty"`
	RecentEvents       []SchedulerEvent `json:"recentEvents,omitempty"`
}

type CDNProviderStatus struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Source    string    `json:"source,omitempty"`
	Origin    string    `json:"origin,omitempty"`
	PoolSize  int       `json:"poolSize"`
	CustomIPs []string  `json:"customIps,omitempty"`
	SampleIPs []string  `json:"sampleIps,omitempty"`
	UpdatedAt time.Time `json:"updatedAt,omitzero"`
	LastError string    `json:"lastError,omitempty"`
}

type CloudflarePoolStatus struct {
	Enabled   bool                `json:"enabled"`
	Source    string              `json:"source"`
	Origin    string              `json:"origin"`
	PoolSize  int                 `json:"poolSize"`
	CustomIPs []string            `json:"customIps,omitempty"`
	SampleIPs []string            `json:"sampleIps,omitempty"`
	Providers []CDNProviderStatus `json:"providers,omitempty"`
	UpdatedAt time.Time           `json:"updatedAt,omitzero"`
	LastError string              `json:"lastError,omitempty"`
}

type JobSnapshot struct {
	JobID       string    `json:"jobId"`
	RequestID   string    `json:"requestId,omitempty"`
	Kind        string    `json:"kind"`
	Source      string    `json:"source"`
	Status      string    `json:"status"`
	Seq         int64     `json:"seq"`
	Phase       string    `json:"phase,omitempty"`
	Message     string    `json:"message,omitempty"`
	Done        int       `json:"done"`
	Total       int       `json:"total"`
	StartedAt   time.Time `json:"startedAt"`
	UpdatedAt   time.Time `json:"updatedAt"`
	CompletedAt time.Time `json:"completedAt,omitzero"`
	Error       *APIError `json:"error,omitempty"`
	Report      any       `json:"report,omitempty"`
}

type DoctorItem struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Status string `json:"status"`
	Detail string `json:"detail"`
	Hint   string `json:"hint,omitempty"`
}

type DoctorReport struct {
	CheckedAt time.Time    `json:"checkedAt"`
	Problems  int          `json:"problems"`
	Warnings  int          `json:"warnings"`
	Items     []DoctorItem `json:"items"`
}

type DomainDiagnoseRequest struct {
	Domain string `json:"domain"`
	Fresh  bool   `json:"fresh,omitempty"`
}

type DomainStrategyCheck struct {
	Strategy  string  `json:"strategy"`
	OK        bool    `json:"ok"`
	LatencyMs float64 `json:"latencyMs,omitempty"`
	ErrorKind string  `json:"errorKind,omitempty"`
	Error     string  `json:"error,omitempty"`
}

type DomainDiagnoseReport struct {
	AppliedIPs        []string              `json:"appliedIps,omitempty"`
	Domain            string                `json:"domain"`
	MatchedRuleID     string                `json:"matchedRuleId,omitempty"`
	MatchedRuleName   string                `json:"matchedRuleName,omitempty"`
	EffectiveMode     string                `json:"effectiveMode"`
	EffectiveSNIMode  string                `json:"effectiveSniMode"`
	HostsMappedIP     string                `json:"hostsMappedIp,omitempty"`
	ResolvedIPs       []string              `json:"resolvedIps"`
	SelectedIP        string                `json:"selectedIp,omitempty"`
	TCPLatencyMs      float64               `json:"tcpLatencyMs,omitempty"`
	Strategies        []DomainStrategyCheck `json:"strategies"`
	HTTPStatus        int                   `json:"httpStatus,omitempty"`
	ECHSupported      bool                  `json:"echSupported,omitempty"`
	Verdict           string                `json:"verdict"`
	RecommendedAction string                `json:"recommendedAction,omitempty"`
	Summary           string                `json:"summary"`
	DurationMs        int64                 `json:"durationMs"`
}

type LoggingConfig struct {
	Level       string `json:"level"`
	FileEnabled bool   `json:"fileEnabled"`
	MaxFileMB   int    `json:"maxFileMB"`
	MaxBackups  int    `json:"maxBackups"`
}

type LoggingStatus struct {
	Level       string   `json:"level"`
	FileEnabled bool     `json:"fileEnabled"`
	FilePath    string   `json:"filePath,omitempty"`
	FileSize    int64    `json:"fileSize"`
	MaxFileMB   int      `json:"maxFileMB"`
	MaxBackups  int      `json:"maxBackups"`
	RingCount   int      `json:"ringCount"`
	RingCap     int      `json:"ringCap"`
	TotalLogged int64    `json:"totalLogged"`
	Components  []string `json:"components,omitempty"`
	LastError   string   `json:"lastError,omitempty"`
}

type LogsQuery struct {
	Level     string
	MinLevel  string
	Component string
	Query     string
	Limit     int
	SinceSeq  int64
}

type LogEntry struct {
	Seq       int64          `json:"seq"`
	Timestamp time.Time      `json:"timestamp"`
	Level     string         `json:"level"`
	Component string         `json:"component"`
	Message   string         `json:"message"`
	Fields    map[string]any `json:"fields,omitempty"`
}

type EventEnvelope struct {
	InstanceID string    `json:"instanceId"`
	Generation int64     `json:"generation"`
	Seq        int64     `json:"seq"`
	Type       string    `json:"type"`
	JobID      string    `json:"jobId,omitempty"`
	Timestamp  time.Time `json:"timestamp"`
	Payload    any       `json:"payload,omitempty"`
}

type IPAutoUpdateConfig struct {
	Enabled               bool     `json:"enabled"`
	IntervalSec           int      `json:"intervalSec"`
	AttemptsPerInterval   int      `json:"attemptsPerInterval"`
	RetryBackoffSec       int      `json:"retryBackoffSec"`
	RefreshCloudflarePool bool     `json:"refreshCloudflarePool"`
	ProbeOnUpdate         bool     `json:"probeOnUpdate"`
	ApplyOnUpdate         bool     `json:"applyOnUpdate"`
	CustomFeedURLs        []string `json:"customFeedUrls,omitempty"`
}

type IPAutoUpdateEvent struct {
	Timestamp  time.Time `json:"timestamp"`
	Kind       string    `json:"kind"`
	AttemptNum int       `json:"attemptNum,omitempty"`
	PoolSize   int       `json:"poolSize,omitempty"`
	Message    string    `json:"message"`
}

type IPAutoUpdateStatus struct {
	Running               bool                `json:"running"`
	Enabled               bool                `json:"enabled"`
	IntervalSec           int                 `json:"intervalSec"`
	AttemptsPerInterval   int                 `json:"attemptsPerInterval"`
	AttemptSpacingSec     int                 `json:"attemptSpacingSec"`
	RetryBackoffSec       int                 `json:"retryBackoffSec"`
	RefreshCloudflarePool bool                `json:"refreshCloudflarePool"`
	ProbeOnUpdate         bool                `json:"probeOnUpdate"`
	ApplyOnUpdate         bool                `json:"applyOnUpdate"`
	CustomFeedURLs        []string            `json:"customFeedUrls,omitempty"`
	AttemptsInWindow      int                 `json:"attemptsInWindow"`
	TotalAttempts         int64               `json:"totalAttempts"`
	LastAttemptAt         time.Time           `json:"lastAttemptAt,omitzero"`
	NextAttemptAt         time.Time           `json:"nextAttemptAt,omitzero"`
	LastSuccessAt         time.Time           `json:"lastSuccessAt,omitzero"`
	LastPoolSize          int                 `json:"lastPoolSize,omitempty"`
	LastError             string              `json:"lastError,omitempty"`
	RecentEvents          []IPAutoUpdateEvent `json:"recentEvents,omitempty"`
}

type Subscription struct {
	ID                 string              `json:"id"`
	Name               string              `json:"name"`
	URL                string              `json:"url"`
	Enabled            bool                `json:"enabled"`
	UpdateIntervalSec  int                 `json:"updateIntervalSec"`
	AutoApply          bool                `json:"autoApply"`
	GroupPrefix        string              `json:"groupPrefix,omitempty"`
	ExpectedSHA256     string              `json:"expectedSha256,omitempty"`
	Ed25519PublicKey   string              `json:"ed25519PublicKey,omitempty"`
	Signature          string              `json:"signature,omitempty"`
	LastSyncAt         time.Time           `json:"lastSyncAt,omitzero"`
	LastSuccessAt      time.Time           `json:"lastSuccessAt,omitzero"`
	NextSyncAt         time.Time           `json:"nextSyncAt,omitzero"`
	LastAppliedAt      time.Time           `json:"lastAppliedAt,omitzero"`
	LastETag           string              `json:"lastEtag,omitempty"`
	LastHash           string              `json:"lastHash,omitempty"`
	RuleCount          int                 `json:"ruleCount,omitempty"`
	CachedCustomIPs    []string            `json:"cachedCustomIps,omitempty"`
	CachedCDNCustomIPs map[string][]string `json:"cachedCDNCustomIPs,omitempty"`
	CachedIPFeeds      []string            `json:"cachedIpFeeds,omitempty"`
	LastError          string              `json:"lastError,omitempty"`
}

type SubscriptionPatch struct {
	Name              *string `json:"name,omitempty"`
	URL               *string `json:"url,omitempty"`
	Enabled           *bool   `json:"enabled,omitempty"`
	UpdateIntervalSec *int    `json:"updateIntervalSec,omitempty"`
	AutoApply         *bool   `json:"autoApply,omitempty"`
	GroupPrefix       *string `json:"groupPrefix,omitempty"`
	ExpectedSHA256    *string `json:"expectedSha256,omitempty"`
	Ed25519PublicKey  *string `json:"ed25519PublicKey,omitempty"`
	Signature         *string `json:"signature,omitempty"`
}

type SubscriptionPreviewResult struct {
	SubscriptionID string    `json:"subscriptionId"`
	SHA256         string    `json:"sha256"`
	SignatureValid *bool     `json:"signatureValid,omitempty"`
	IncomingRules  int       `json:"incomingRules"`
	AddedIDs       []string  `json:"addedIds,omitempty"`
	UpdatedIDs     []string  `json:"updatedIds,omitempty"`
	RemovedIDs     []string  `json:"removedIds,omitempty"`
	CustomIPsCount int       `json:"customIpsCount,omitempty"`
	CheckedAt      time.Time `json:"checkedAt"`
}

type HostsBackupInfo struct {
	ID         string    `json:"id"`
	CreatedAt  time.Time `json:"createdAt"`
	SizeBytes  int64     `json:"sizeBytes"`
	EntryCount int       `json:"entryCount"`
}

type HostsBackupDocument struct {
	ID        string    `json:"id"`
	CreatedAt time.Time `json:"createdAt"`
	SizeBytes int64     `json:"sizeBytes"`
	Content   string    `json:"content"`
}

type ProbeJobRequest struct {
	RequestID string   `json:"requestId,omitempty"`
	RuleIDs   []string `json:"ruleIds,omitempty"`
	Fresh     bool     `json:"fresh,omitempty"`
	WithSpeed bool     `json:"withSpeed,omitempty"`
	Force     bool     `json:"force,omitempty"`
	Source    string   `json:"source,omitempty"`
}

type RestoreRequest struct {
	FromBackup     bool `json:"fromBackup,omitempty"`
	RestoreInitial bool `json:"restoreInitial,omitempty"`
}

type SpeedTestRunRequest struct {
	RequestID      string   `json:"requestId,omitempty"`
	RuleIDs        []string `json:"ruleIds,omitempty"`
	ApplyOnSuccess *bool    `json:"applyOnSuccess,omitempty"`
	Source         string   `json:"source,omitempty"`
}

type DNSResolveResponse struct {
	Domain         string               `json:"domain"`
	IPs            []string             `json:"ips"`
	SystemFallback bool                 `json:"systemFallback,omitempty"`
	Stats          []ResolverNodeResult `json:"stats,omitempty"`
	DurationMs     int64                `json:"durationMs"`
}

type ProxyUpstreamsResponse struct {
	Upstreams map[string][]string `json:"upstreams"`
}

type ProxySNICacheEntry struct {
	Host      string    `json:"host"`
	Mode      string    `json:"mode"`
	ExpiresAt time.Time `json:"expiresAt,omitzero"`
}

type ProxySNICacheResponse struct {
	Entries []ProxySNICacheEntry `json:"entries"`
}

type StateResetResponse struct {
	Reset      bool   `json:"reset"`
	BackupPath string `json:"backupPath,omitempty"`
}

// NetworkInterfaceInfo describes a host network adapter eligible for outbound interface binding.
type NetworkInterfaceInfo struct {
	Name    string   `json:"name"`
	Index   int      `json:"index"`
	IPv4    []string `json:"ipv4,omitempty"`
	IPv6    []string `json:"ipv6,omitempty"`
	Up      bool     `json:"up"`
	Virtual bool     `json:"virtual"`
}

// NetworkInterfacesResponse lists host network interfaces and the currently configured outboundInterface.
type NetworkInterfacesResponse struct {
	Interfaces []NetworkInterfaceInfo `json:"interfaces"`
	Configured string                 `json:"configured,omitempty"`
}

type AuditEntry struct {
	Timestamp time.Time      `json:"timestamp"`
	Action    string         `json:"action"`
	Actor     string         `json:"actor"`
	Outcome   string         `json:"outcome"`
	Detail    string         `json:"detail,omitempty"`
	Meta      map[string]any `json:"meta,omitempty"`
}

type SubscriptionsResponse struct {
	Version       int64          `json:"version"`
	Subscriptions []Subscription `json:"subscriptions"`
}

type SubscriptionSyncRequest struct {
	Force bool `json:"force,omitempty"`
	Apply bool `json:"apply,omitempty"`
}

type SubscriptionSyncResult struct {
	SubscriptionID string        `json:"subscriptionId"`
	Changed        bool          `json:"changed"`
	NotModified    bool          `json:"notModified,omitempty"`
	RuleCount      int           `json:"ruleCount"`
	Applied        bool          `json:"applied"`
	ApplyOutcome   *ApplyOutcome `json:"applyOutcome,omitempty"`
	SyncedAt       time.Time     `json:"syncedAt"`
	Error          string        `json:"error,omitempty"`
}

type ModeStatus struct {
	HostsOptimize bool   `json:"hostsOptimize"`
	SNIGuard      bool   `json:"sniGuard"`
	EffectiveMode string `json:"effectiveMode"`
}

type Snapshot struct {
	Info              CoreInfo                `json:"info"`
	Modes             ModeStatus              `json:"modes"`
	ActiveLocale      string                  `json:"activeLocale,omitempty"`
	ConfigVersion     int64                   `json:"configVersion"`
	RulesVersion      int64                   `json:"rulesVersion"`
	EventCursor       int64                   `json:"eventCursor"`
	Config            map[string]any          `json:"config"`
	Rules             []Rule                  `json:"rules"`
	Groups            []RuleGroup             `json:"groups"`
	Hosts             HostsStatus             `json:"hosts"`
	Proxy             ProxyStatus             `json:"proxy"`
	DNSServer         DNSServerStatus         `json:"dnsServer"`
	Alerts            AlertsStatus            `json:"alerts"`
	CA                CAStatus                `json:"ca"`
	Redirect          RedirectStatus          `json:"redirect"`
	Scheduler         SchedulerStatus         `json:"scheduler"`
	IPAutoUpdate      IPAutoUpdateStatus      `json:"ipAutoUpdate"`
	SpeedTestSchedule SpeedTestScheduleStatus `json:"speedTestSchedule"`
	Subscriptions     []Subscription          `json:"subscriptions,omitempty"`
	Cloudflare        CloudflarePoolStatus    `json:"cloudflare"`
	Logging           LoggingStatus           `json:"logging"`
	ActiveJob         *JobSnapshot            `json:"activeJob,omitempty"`
	LastJob           *JobSnapshot            `json:"lastJob,omitempty"`
	LastResults       []RuleProbeResult       `json:"lastResults,omitempty"`
	LastAppliedAt     time.Time               `json:"lastAppliedAt,omitzero"`
}

// ConfiguredProxySNIMode returns the persisted config.proxy.sniMode value if present,
// falling back to the runtime Proxy.SNIMode.
func (s Snapshot) ConfiguredProxySNIMode() string {
	if proxyCfg, ok := s.Config["proxy"].(map[string]any); ok {
		if v, ok := proxyCfg["sniMode"].(string); ok {
			if trimmed := strings.TrimSpace(v); trimmed != "" {
				return trimmed
			}
		}
	}
	return strings.TrimSpace(s.Proxy.SNIMode)
}

// DisplayProxySNIMode returns the persisted config.proxy.sniMode, and when the running
// proxy currently has a different active SNI mode (restart pending), formats both values
// as "<configured> (active: <active>)".
func (s Snapshot) DisplayProxySNIMode() string {
	configured := s.ConfiguredProxySNIMode()
	active := strings.TrimSpace(s.Proxy.SNIMode)
	if configured == "" {
		return active
	}
	if s.Proxy.Running && active != "" && !strings.EqualFold(active, configured) {
		return fmt.Sprintf("%s (active: %s)", configured, active)
	}
	return configured
}
