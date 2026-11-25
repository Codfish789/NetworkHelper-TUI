package client

import (
	"fmt"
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
	InstanceID      string    `json:"instanceId"`
	ProtocolVersion string    `json:"protocolVersion"`
	PID             int       `json:"pid"`
	Mode            string    `json:"mode"`
	HTTPURL         string    `json:"httpUrl,omitempty"`
	IPCPath         string    `json:"ipcPath,omitempty"`
	Secret          string    `json:"secret,omitempty"`
	StartedAt       time.Time `json:"startedAt,omitempty"`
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
	Note            string   `json:"note,omitempty"`
	SubscriptionID  string   `json:"subscriptionId,omitempty"`
	Builtin         bool     `json:"builtin,omitempty"`
}

type RulePatch struct {
	Name            *string   `json:"name,omitempty"`
	Group           *string   `json:"group,omitempty"`
	Enabled         *bool     `json:"enabled,omitempty"`
	Domains         *[]string `json:"domains,omitempty"`
	ResolveDomains  *[]string `json:"resolveDomains,omitempty"`
	StaticIPs       *[]string `json:"staticIPs,omitempty"`
	Port            *int      `json:"port,omitempty"`
	ProbeURL        *string   `json:"probeUrl,omitempty"`
	ForceCloudflare *bool     `json:"forceCloudflare,omitempty"`
	Note            *string   `json:"note,omitempty"`
}

type RuleGroup struct {
	Name    string `json:"name"`
	Total   int    `json:"total"`
	Enabled int    `json:"enabled"`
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

type RuleImportResponse struct {
	Version  int64 `json:"version"`
	Imported int   `json:"imported"`
	Total    int   `json:"total"`
}

type HostsEntry struct {
	Domain string `json:"domain"`
	IP     string `json:"ip"`
	RuleID string `json:"ruleId,omitempty"`
}

type HostsStatus struct {
	Path       string       `json:"path"`
	Tag        string       `json:"tag"`
	Mode       string       `json:"mode"`
	LoopbackIP string       `json:"loopbackIP"`
	Writable   bool         `json:"writable"`
	WriteError string       `json:"writeError,omitempty"`
	HasBackup  bool         `json:"hasBackup"`
	Digest     string       `json:"digest"`
	EntryCount int          `json:"entryCount"`
	Entries    []HostsEntry `json:"entries"`
	LockHolder string       `json:"lockHolder,omitempty"`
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
	RuleID           string            `json:"ruleId"`
	RuleName         string            `json:"ruleName"`
	Group            string            `json:"group"`
	Status           string            `json:"status"`
	Reused           bool              `json:"reused,omitempty"`
	SNIBlocked       bool              `json:"sniBlocked,omitempty"`
	SNIRescued       bool              `json:"sniRescued,omitempty"`
	SystemFallback   bool              `json:"systemFallback,omitempty"`
	CloudflareActive bool              `json:"cloudflareActive,omitempty"`
	Reason           string            `json:"reason,omitempty"`
	SelectedIP       string            `json:"selectedIp,omitempty"`
	SelectedIPv6     string            `json:"selectedIpv6,omitempty"`
	BestLatencyMs    float64           `json:"bestLatencyMs,omitempty"`
	JitterMs         float64           `json:"jitterMs,omitempty"`
	SpeedKBps        float64           `json:"speedKBps,omitempty"`
	Selections       []DomainSelection `json:"selections,omitempty"`
	DurationMs       int64             `json:"durationMs"`
	MeasuredAt       time.Time         `json:"measuredAt"`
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
	PlanID        string            `json:"planId"`
	CreatedAt     time.Time         `json:"createdAt"`
	ExpiresAt     time.Time         `json:"expiresAt"`
	Mode          string            `json:"mode"`
	Modes         ModeStatus        `json:"modes"`
	ConfigVersion int64             `json:"configVersion"`
	RulesVersion  int64             `json:"rulesVersion"`
	HostsDigest   string            `json:"hostsDigest"`
	Consumed      bool              `json:"consumed"`
	Entries       []HostsEntry      `json:"entries"`
	Changes       []HostsDiffEntry  `json:"changes"`
	Results       []RuleProbeResult `json:"results"`
	Summary       PlanSummary       `json:"summary"`
}

type FlushResult struct {
	Status    string   `json:"status"`
	Attempts  int      `json:"attempts"`
	Successes int      `json:"successes"`
	Commands  []string `json:"commands,omitempty"`
	Error     string   `json:"error,omitempty"`
}

type ApplyOutcome struct {
	Action         string            `json:"action"`
	Success        bool              `json:"success"`
	PartialSuccess bool              `json:"partialSuccess"`
	HostsCommitted bool              `json:"hostsCommitted"`
	EntryCount     int               `json:"entryCount"`
	Flush          FlushResult       `json:"flush"`
	StateUpdated   bool              `json:"stateUpdated"`
	StateError     string            `json:"stateError,omitempty"`
	PlanID         string            `json:"planId,omitempty"`
	Results        []RuleProbeResult `json:"results,omitempty"`
	Warnings       []string          `json:"warnings,omitempty"`
	AppliedAt      time.Time         `json:"appliedAt"`
}

type HealthCheckItem struct {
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
	Running         bool      `json:"running"`
	Listen          string    `json:"listen"`
	HTTPListen      string    `json:"httpListen"`
	SNIMode         string    `json:"sniMode"`
	AllowAll        bool      `json:"allowAll"`
	AllowedCount    int       `json:"allowedCount"`
	RestartRequired bool      `json:"restartRequired"`
	ActiveConns     int64     `json:"activeConns"`
	HTTPSRequests   int64     `json:"httpsRequests"`
	HTTPRequests    int64     `json:"httpRequests"`
	TunneledConns   int64     `json:"tunneledConns"`
	CertCacheSize   int       `json:"certCacheSize"`
	StartedAt       time.Time `json:"startedAt,omitempty"`
	LastUpstreamIP  string    `json:"lastUpstreamIp,omitempty"`
	LastError       string    `json:"lastError,omitempty"`
}

type CAStatus struct {
	CADir             string    `json:"caDir"`
	CertPath          string    `json:"certPath"`
	KeyPath           string    `json:"keyPath"`
	Exists            bool      `json:"exists"`
	Valid             bool      `json:"valid"`
	PermissionsSafe   bool      `json:"permissionsSafe"`
	Subject           string    `json:"subject,omitempty"`
	NotBefore         time.Time `json:"notBefore,omitempty"`
	NotAfter          time.Time `json:"notAfter,omitempty"`
	FingerprintSHA256 string    `json:"fingerprintSha256,omitempty"`
	SystemTrusted     bool      `json:"systemTrusted"`
	SystemUntrusted   bool      `json:"systemUntrusted,omitempty"`
	SystemTrustDetail string    `json:"systemTrustDetail,omitempty"`
	NSSTrusted        bool      `json:"nssTrusted"`
	NSSDetail         string    `json:"nssDetail,omitempty"`
	Error             string    `json:"error,omitempty"`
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
	LastRefreshAt      time.Time        `json:"lastRefreshAt,omitempty"`
	NextRefreshAt      time.Time        `json:"nextRefreshAt,omitempty"`
	LastHealthAt       time.Time        `json:"lastHealthAt,omitempty"`
	LastError          string           `json:"lastError,omitempty"`
	RecentEvents       []SchedulerEvent `json:"recentEvents,omitempty"`
}

type CloudflarePoolStatus struct {
	Enabled   bool      `json:"enabled"`
	Source    string    `json:"source"`
	Origin    string    `json:"origin"`
	PoolSize  int       `json:"poolSize"`
	CustomIPs []string  `json:"customIps,omitempty"`
	SampleIPs []string  `json:"sampleIps,omitempty"`
	UpdatedAt time.Time `json:"updatedAt,omitempty"`
	LastError string    `json:"lastError,omitempty"`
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
	CompletedAt time.Time `json:"completedAt,omitempty"`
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
	LastAttemptAt         time.Time           `json:"lastAttemptAt,omitempty"`
	NextAttemptAt         time.Time           `json:"nextAttemptAt,omitempty"`
	LastSuccessAt         time.Time           `json:"lastSuccessAt,omitempty"`
	LastPoolSize          int                 `json:"lastPoolSize,omitempty"`
	LastError             string              `json:"lastError,omitempty"`
	RecentEvents          []IPAutoUpdateEvent `json:"recentEvents,omitempty"`
}

type Subscription struct {
	ID                string    `json:"id"`
	Name              string    `json:"name"`
	URL               string    `json:"url"`
	Enabled           bool      `json:"enabled"`
	UpdateIntervalSec int       `json:"updateIntervalSec"`
	AutoApply         bool      `json:"autoApply"`
	GroupPrefix       string    `json:"groupPrefix,omitempty"`
	ExpectedSHA256    string    `json:"expectedSha256,omitempty"`
	Ed25519PublicKey  string    `json:"ed25519PublicKey,omitempty"`
	Signature         string    `json:"signature,omitempty"`
	LastSyncAt        time.Time `json:"lastSyncAt,omitempty"`
	LastSuccessAt     time.Time `json:"lastSuccessAt,omitempty"`
	NextSyncAt        time.Time `json:"nextSyncAt,omitempty"`
	LastAppliedAt     time.Time `json:"lastAppliedAt,omitempty"`
	LastETag          string    `json:"lastEtag,omitempty"`
	LastHash          string    `json:"lastHash,omitempty"`
	RuleCount         int       `json:"ruleCount,omitempty"`
	LastError         string    `json:"lastError,omitempty"`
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
	Info          CoreInfo             `json:"info"`
	Modes         ModeStatus           `json:"modes"`
	ActiveLocale  string               `json:"activeLocale,omitempty"`
	ConfigVersion int64                `json:"configVersion"`
	RulesVersion  int64                `json:"rulesVersion"`
	EventCursor   int64                `json:"eventCursor"`
	Config        map[string]any       `json:"config"`
	Rules         []Rule               `json:"rules"`
	Groups        []RuleGroup          `json:"groups"`
	Hosts         HostsStatus          `json:"hosts"`
	Proxy         ProxyStatus          `json:"proxy"`
	CA            CAStatus             `json:"ca"`
	Redirect      RedirectStatus       `json:"redirect"`
	Scheduler     SchedulerStatus      `json:"scheduler"`
	IPAutoUpdate  IPAutoUpdateStatus   `json:"ipAutoUpdate"`
	Subscriptions []Subscription       `json:"subscriptions,omitempty"`
	Cloudflare    CloudflarePoolStatus `json:"cloudflare"`
	ActiveJob     *JobSnapshot         `json:"activeJob,omitempty"`
	LastJob       *JobSnapshot         `json:"lastJob,omitempty"`
	LastResults   []RuleProbeResult    `json:"lastResults,omitempty"`
	LastAppliedAt time.Time            `json:"lastAppliedAt,omitempty"`
}
