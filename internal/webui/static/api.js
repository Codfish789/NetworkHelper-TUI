(() => {
  const I18N = window.NH_I18N;
  const W = (window.NH_WEBUI = window.NH_WEBUI || {});

  function normalizeBasePath(raw) {
    const s = String(raw || "").trim().replace(/\/+$/, "");
    if (!s || s === "/") return "";
    if (!/^\/[A-Za-z0-9/_-]{1,64}$/.test(s) || s.includes("..") || s.includes("//")) return "";
    return s;
  }

  const BASE_PATH = normalizeBasePath(
    document.documentElement?.dataset?.basePath ??
    document.documentElement?.getAttribute?.("data-base-path") ??
    ""
  );

  // Callers pass internal routes only. A mount can itself be /api or /webui.
  function routeUrl(path) {
    const p = String(path || "");
    if (!BASE_PATH) return p;
    if (!p.startsWith("/")) return `${BASE_PATH}/${p}`;
    return `${BASE_PATH}${p}`;
  }

  // Keep the exported helper usable with fully composed URLs. Internal
  // requests always use routeUrl and cannot be mistaken for a mounted URL.
  function url(path) {
    const p = String(path || "");
    if (BASE_PATH && p.startsWith(BASE_PATH + "/") && /^\/(?:api\/v1|webui)\//.test(p.slice(BASE_PATH.length))) return p;
    return routeUrl(p);
  }

  // Capture optional ephemeral session token from URL fragment and strip from browser history immediately.
  // Exchanged into an HttpOnly cookie via POST /webui/login during bootstrap (falling back to sessionStorage only on legacy servers).
  let pendingFragmentToken = "";
  if (location.hash.includes("token=")) {
    const params = new URLSearchParams(location.hash.slice(1));
    const tok = params.get("token");
    if (tok) {
      pendingFragmentToken = tok;
      history.replaceState(null, "", location.pathname + location.search);
    }
  }

  const DEFAULT_WEBUI_CFG = {
    version: "",
    listen: "127.0.0.1:35567",
    basePath: "",
    allowLan: false,
    trustProxy: false,
    requireAuth: true,
    authActive: false,
    authenticated: false,
    tokenConfigured: false,
    tlsCertFile: "",
    tlsKeyFile: "",
    tlsEnabled: false,
    persistCore: false,
    autoCheckUpdates: true,
    corePersistence: null,
    persistable: false,
    restartRequired: false,
  };

  const MAX_CUSTOM_PRESETS = 16;
  const LEGACY_PRESETS_KEY = "nh_custom_presets";

  // Instance IDs rotate across Core restarts. The data directory and mount do not.
  function customPresetsKey(snapshot = state.snapshot) {
    const paths = snapshot?.info?.paths;
    return `${LEGACY_PRESETS_KEY}:${JSON.stringify([BASE_PATH, paths?.dataDir || paths?.rulesFile || ""])}`;
  }

  const LIMITS = {
    SCHEDULER_MIN_INTERVAL_SEC: 10,
    SCHEDULER_MAX_INTERVAL_SEC: 604800,
    SPEED_TEST_MIN_INTERVAL_SEC: 60,
    SPEED_TEST_MAX_INTERVAL_SEC: 86400,
    IP_UPDATE_MIN_INTERVAL_SEC: 60,
    IP_UPDATE_MAX_INTERVAL_SEC: 604800,
    IP_UPDATE_MIN_ATTEMPTS: 1,
    IP_UPDATE_MAX_ATTEMPTS: 120,
    IP_UPDATE_MIN_BACKOFF_SEC: 0,
    IP_UPDATE_MAX_BACKOFF_SEC: 3600,
    SUBSCRIPTION_MIN_INTERVAL_SEC: 60,
    SUBSCRIPTION_MAX_INTERVAL_SEC: 2592000,
    LOG_MIN_FILE_MB: 1,
    LOG_MAX_FILE_MB: 100,
    LOG_MIN_BACKUPS: 1,
    LOG_MAX_BACKUPS: 20,
    PROXY_MIN_RESPONSE_HEADER_TIMEOUT_SEC: 0,
    PROXY_MAX_RESPONSE_HEADER_TIMEOUT_SEC: 3600,
  };

  const VALID_ACCENTS = ["blue", "indigo", "emerald", "slate"];
  const savedAccent = localStorage.getItem("nh_accent") || "blue";

  const state = {
    lang: I18N.normalize(localStorage.getItem("nh_lang") || navigator.language || "en-US"),
    theme: localStorage.getItem("nh_theme") || "auto",
    resolvedTheme: "light",
    accent: VALID_ACCENTS.includes(savedAccent) ? savedAccent : "blue",

    // 5-page Desktop IA
    activeView: "home",
    homeTab: "mappings",
    homeSearch: "",
    homeQuickIp: "",
    homeQuickDomain: "",
    homeQuickError: "",

    rulesTab: "rules",
    rulesSearch: "",
    rulesStatusFilter: "all",
    rulesSort: "default",
    rulesOpenGroups: new Set(),
    rulesInitOpen: false,
    subForceSync: false,

    cdnProviderTab: "cloudflare",
    proxyNewIp: "",
    proxyIpError: "",
    proxyCustomProviderId: "",
    proxyCustomProviderError: "",
    proxyNetError: "",
    proxyListenersOpen: false,
    proxyCaHintsOpen: false,
    firefoxPolicy: null,

    activityTab: "diagnostics",
    diagFreshProbe: false,
    diagSpeedTest: false,
    diagDnsDomain: "",
    diagResolveDomain: "",
    diagResolveFresh: true,
    diagDnsResolveOpen: false,
    diagProxyDiagOpen: false,
    diagMaintenanceOpen: false,
    diagTestDomain: "",
    diagTestFresh: true,
    diagTestLoading: false,
    diagTestResult: null,
    diagTestError: "",
    proxyStats: null,
    proxyStatsSearch: "",
    diagHistory: null,
    expandedProbeRules: new Set(),

    settingsResolversOpen: false,
    settingsProbeTuningOpen: false,
    settingsAlertsOpen: false,
    settingsAdvancedOpen: false,
    settingsAboutPathsOpen: false,
    networkInterfaces: null,
    networkInterfacesLoading: false,
    networkInterfacesError: "",
    webuiFormDirty: false,
    webuiFormDraft: null,
    webuiFormBase: null,
    resolversBase: null,
    resolversDraft: null,
    resolversFallbackDraft: null,
    resolversDirty: false,
    resolversError: "",
    alertsTesting: false,
    alertsTestResult: null,

    snapshot: null,
    webuiCfg: { ...DEFAULT_WEBUI_CFG },
    backupsList: [],
    hostsRaw: null,
    hostsRawDirty: false,
    hostsRawStale: false,
    hostsRawDraft: null,
    hostsRawFeedback: null,

    doctorReport: null,
    healthReport: null,
    jobsList: [],
    metricsText: null,
    dnsResolveResult: null,
    proxyUpstreams: null,
    proxySniCache: null,
    resolverBench: [],

    logsList: [],
    logsHydrated: false,
    logsReqSeq: 0,
    logsReplaceReqSeq: 0,
    logsClearSeq: 0,
    logFilterLevel: "all",
    logFilterComponent: "",
    logFilterSearch: "",
    logAutoScroll: true,
    logScrollPaused: false,

    auditList: [],
    auditLimit: 200,
    auditOutcome: "all",
    auditQuery: "",

    lastEventCursor: null,
    lastInstanceId: "",
    sessionEpoch: 0,
    snapshotReqSeq: 0,
    snapshotAppliedSeq: 0,
    backupsReqSeq: 0,
    handledApplyJobIds: new Set(),

    formDrafts: {},
    refreshTimer: null,
    sseState: "connecting",
    sse: null,
    sseReconnectTimer: null,
    sseBackoffMs: 1500,
    sseConnSeq: 0,
    logSse: null,
    logSseReconnectTimer: null,
    logSseBackoffMs: 1500,
    logSseConnSeq: 0,
    navSeq: 0,
    navAbort: null,
    viewFormDirty: false,

    updateInfo: null,
    updateChecking: false,
    updateCheckedAt: "",
  };

  // Lucide-compatible inline SVG path dictionary (24x24 viewBox, zero external dependencies)
  const ICON_PATHS = {
    zap: '<polygon points="13 2 3 14 12 14 11 22 21 10 12 10 13 2" />',
    home: '<path d="M15 21v-8a1 1 0 0 0-1-1h-4a1 1 0 0 0-1 1v8" /><path d="M3 10a2 2 0 0 1 .709-1.528l7-5.999a2 2 0 0 1 2.582 0l7 5.999A2 2 0 0 1 21 10v9a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z" />',
    sliders: '<line x1="21" x2="14" y1="4" y2="4" /><line x1="10" x2="3" y1="4" y2="4" /><line x1="21" x2="12" y1="12" y2="12" /><line x1="8" x2="3" y1="12" y2="12" /><line x1="21" x2="16" y1="20" y2="20" /><line x1="12" x2="3" y1="20" y2="20" /><line x1="14" x2="14" y1="2" y2="6" /><line x1="8" x2="8" y1="10" y2="14" /><line x1="16" x2="16" y1="18" y2="22" />',
    shield: '<path d="M20 13c0 5-3.5 7.5-7.66 8.95a1 1 0 0 1-.67-.01C7.5 20.5 4 18 4 13V6a1 1 0 0 1 1-1c2 0 4.5-1.2 6.24-2.72a1.17 1.17 0 0 1 1.52 0C14.51 3.81 17 5 19 5a1 1 0 0 1 1 1z" />',
    shieldCheck: '<path d="M20 13c0 5-3.5 7.5-7.66 8.95a1 1 0 0 1-.67-.01C7.5 20.5 4 18 4 13V6a1 1 0 0 1 1-1c2 0 4.5-1.2 6.24-2.72a1.17 1.17 0 0 1 1.52 0C14.51 3.81 17 5 19 5a1 1 0 0 1 1 1z" /><path d="m9 12 2 2 4-4" />',
    activity: '<path d="M22 12h-2.48a2 2 0 0 0-1.93 1.46l-2.35 8.36a.25.25 0 0 1-.48 0L9.24 2.18a.25.25 0 0 0-.48 0l-2.35 8.36A2 2 0 0 1 4.49 12H2" />',
    settings: '<path d="M12.22 2h-.44a2 2 0 0 0-2 2v.18a2 2 0 0 1-1 1.73l-.43.25a2 2 0 0 1-2 0l-.15-.08a2 2 0 0 0-2.73.73l-.22.38a2 2 0 0 0 .73 2.73l.15.1a2 2 0 0 1 1 1.72v.51a2 2 0 0 1-1 1.74l-.15.09a2 2 0 0 0-.73 2.73l.22.38a2 2 0 0 0 2.73.73l.15-.08a2 2 0 0 1 2 0l.43.25a2 2 0 0 1 1 1.73V20a2 2 0 0 0 2 2h.44a2 2 0 0 0 2-2v-.18a2 2 0 0 1 1-1.73l.43-.25a2 2 0 0 1 2 0l.15.08a2 2 0 0 0 2.73-.73l.22-.39a2 2 0 0 0-.73-2.73l-.15-.08a2 2 0 0 1-1-1.74v-.5a2 2 0 0 1 1-1.74l.15-.09a2 2 0 0 0 .73-2.73l-.22-.38a2 2 0 0 0-2.73-.73l-.15.08a2 2 0 0 1-2 0l-.43-.25a2 2 0 0 1-1-1.73V4a2 2 0 0 0-2-2z" /><circle cx="12" cy="12" r="3" />',
    sun: '<circle cx="12" cy="12" r="4" /><path d="M12 2v2" /><path d="M12 20v2" /><path d="m4.93 4.93 1.41 1.41" /><path d="m17.66 17.66 1.41 1.41" /><path d="M2 12h2" /><path d="M20 12h2" /><path d="m6.34 17.66-1.41 1.41" /><path d="m19.07 4.93-1.41 1.41" />',
    moon: '<path d="M12 3a6 6 0 0 0 9 9 9 9 0 1 1-9-9Z" />',
    monitor: '<rect width="20" height="14" x="2" y="3" rx="2" /><line x1="8" x2="16" y1="21" y2="21" /><line x1="12" x2="12" y1="17" y2="21" />',
    download: '<path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4" /><polyline points="7 10 12 15 17 10" /><line x1="12" x2="12" y1="15" y2="3" />',
    arrowDownToLine: '<path d="M12 17V3" /><path d="m6 11 6 6 6-6" /><path d="M19 21H5" />',
    arrowDown: '<path d="M12 5v14" /><path d="m19 12-7 7-7-7" />',
    upload: '<path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4" /><polyline points="17 8 12 3 7 8" /><line x1="12" x2="12" y1="3" y2="15" />',
    refresh: '<path d="M21 12a9 9 0 0 0-9-9 9.75 9.75 0 0 0-6.74 2.74L3 8" /><path d="M3 3v5h5" /><path d="M3 12a9 9 0 0 0 9 9 9.75 9.75 0 0 0 6.74-2.74L21 16" /><path d="M16 16h5v5" />',
    square: '<rect width="14" height="14" x="5" y="5" rx="2" />',
    play: '<polygon points="6 3 20 12 6 21 6 3" />',
    eye: '<path d="M2.062 12.348a1 1 0 0 1 0-.696 10.75 10.75 0 0 1 19.876 0 1 1 0 0 1 0 .696 10.75 10.75 0 0 1-19.876 0" /><circle cx="12" cy="12" r="3" />',
    plus: '<path d="M5 12h14" /><path d="M12 5v14" />',
    trash: '<path d="M3 6h18" /><path d="M19 6v14c0 1-1 2-2 2H7c-1 0-2-1-2-2V6" /><path d="M8 6V4c0-1 1-2 2-2h4c1 0 2 1 2 2v2" />',
    edit: '<path d="M21.174 6.812a1 1 0 0 0-3.986-3.987L3.842 16.174a2 2 0 0 0-.5.83l-1.321 4.352a.5.5 0 0 0 .623.622l4.353-1.32a2 2 0 0 0 .83-.497z" /><path d="m15 5 4 4" />',
    rotate: '<path d="M3 12a9 9 0 1 0 9-9 9.75 9.75 0 0 0-6.74 2.74L3 8" /><path d="M3 3v5h5" />',
    copy: '<rect width="14" height="14" x="8" y="8" rx="2" ry="2" /><path d="M4 16c-1.1 0-2-.9-2-2V4c0-1.1.9-2 2-2h10c1.1 0 2 .9 2 2" />',
    check: '<path d="M20 6 9 17l-5-5" />',
    checkCircle: '<circle cx="12" cy="12" r="10" /><path d="m9 12 2 2 4-4" />',
    minus: '<path d="M5 12h14" />',
    search: '<circle cx="11" cy="11" r="8" /><path d="m21 21-4.3-4.3" />',
    x: '<path d="M18 6 6 18" /><path d="m6 6 12 12" />',
    chevronDown: '<path d="m6 9 6 6 6-6" />',
    chevronRight: '<path d="m9 18 6-6-6-6" />',
    globe: '<circle cx="12" cy="12" r="10" /><path d="M12 2a14.5 14.5 0 0 0 0 20 14.5 14.5 0 0 0 0-20" /><path d="M2 12h20" />',
    clock: '<circle cx="12" cy="12" r="10" /><polyline points="12 6 12 12 16 14" />',
    alert: '<path d="m21.73 18-8-14a2 2 0 0 0-3.48 0l-8 14A2 2 0 0 0 4 21h16a2 2 0 0 0 1.73-3" /><path d="M12 9v4" /><path d="M12 17h.01" />',
    arrowUpRight: '<path d="M7 7h10v10" /><path d="M7 17 17 7" />',
    arrowRight: '<path d="M5 12h14" /><path d="m12 5 7 7-7 7" />',
    terminal: '<polyline points="4 17 10 11 4 5" /><line x1="12" x2="20" y1="19" y2="19" />',
    fileText: '<path d="M15 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V7Z" /><path d="M14 2v4a2 2 0 0 0 2 2h4" /><path d="M10 9H8" /><path d="M16 13H8" /><path d="M16 17H8" />',
    lock: '<rect width="18" height="11" x="3" y="11" rx="2" ry="2" /><path d="M7 11V7a5 5 0 0 1 10 0v4" />',
    logOut: '<path d="M9 21H5a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h4" /><polyline points="16 17 21 12 16 7" /><line x1="21" x2="9" y1="12" y2="12" />',
    save: '<path d="M15.2 3a2 2 0 0 1 1.4.6l3.8 3.8a2 2 0 0 1 .6 1.4V19a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2z" /><path d="M17 21v-7a1 1 0 0 0-1-1H8a1 1 0 0 0-1 1v7" /><path d="M7 3v4a1 1 0 0 0 1 1h7" />',
    undo: '<path d="M9 14 4 9l5-5" /><path d="M4 9h10.5a5.5 5.5 0 0 1 5.5 5.5a5.5 5.5 0 0 1-5.5 5.5H11" />',
    history: '<path d="M3 12a9 9 0 1 0 9-9 9.75 9.75 0 0 0-6.74 2.74L3 8" /><path d="M3 3v5h5" /><path d="M12 7v5l4 2" />',
    heartPulse: '<path d="M19 14c1.49-1.46 3-3.21 3-5.5A5.5 5.5 0 0 0 16.5 3c-1.76 0-3 .5-4.5 2-1.5-1.5-2.74-2-4.5-2A5.5 5.5 0 0 0 2 8.5c0 2.3 1.5 4.05 3 5.5l7 7Z" /><path d="M3.22 12H9.5l.5-1 2 4.5 2-7 1.5 3.5h5.27" />',
    stethoscope: '<path d="M11 2v2" /><path d="M5 2v2" /><path d="M5 3H4a2 2 0 0 0-2 2v4a6 6 0 0 0 12 0V5a2 2 0 0 0-2-2h-1" /><path d="M8 15a6 6 0 0 0 12 0v-3" /><circle cx="20" cy="10" r="2" />',
    eraser: '<path d="m7 21-4.3-4.3c-1-1-1-2.5 0-3.4l9.6-9.6c1-1 2.5-1 3.4 0l5.6 5.6c1 1 1 2.5 0 3.4L13 21" /><path d="M22 21H7" /><path d="m5 11 9 9" />',
    key: '<path d="m15.5 7.5 2.3 2.3a1 1 0 0 0 1.4 0l2.1-2.1a1 1 0 0 0 0-1.4L19 4" /><path d="m21 2-9.6 9.6" /><circle cx="7.5" cy="15.5" r="5.5" />',
    code: '<polyline points="16 18 22 12 16 6" /><polyline points="8 6 2 12 8 18" />',
    gamepad: '<line x1="6" x2="10" y1="11" y2="11" /><line x1="8" x2="8" y1="9" y2="13" /><line x1="15" x2="15.01" y1="12" y2="12" /><line x1="18" x2="18.01" y1="10" y2="10" /><path d="M17.32 5H6.68a4 4 0 0 0-3.978 3.59c-.006.052-.01.101-.017.152C2.604 9.416 2 14.456 2 16a3 3 0 0 0 3 3c1 0 1.5-.5 2-1l1.414-1.414A2 2 0 0 1 9.828 16h4.344a2 2 0 0 1 1.414.586L17 18c.5.5 1 1 2 1a3 3 0 0 0 3-3c0-1.545-.604-6.584-.685-7.258-.007-.05-.011-.1-.017-.151A4 4 0 0 0 17.32 5z" />',
    cloud: '<path d="M17.5 19H9a7 7 0 1 1 6.71-9h1.79a4.5 4.5 0 1 1 0 9Z" />',
    loader: '<path d="M21 12a9 9 0 1 1-6.219-8.56" />',
    listChecks: '<path d="m3 17 2 2 4-4" /><path d="m3 7 2 2 4-4" /><path d="M13 6h8" /><path d="M13 12h8" /><path d="M13 18h8" />',
    shieldAlert: '<path d="M20 13c0 5-3.5 7.5-7.66 8.95a1 1 0 0 1-.67-.01C7.5 20.5 4 18 4 13V6a1 1 0 0 1 1-1c2 0 4.5-1.2 6.24-2.72a1.17 1.17 0 0 1 1.52 0C14.51 3.81 17 5 19 5a1 1 0 0 1 1 1z" /><path d="M12 8v4" /><path d="M12 16h.01" />',
  };

  function icon(name, cls = "", size = 14) {
    const inner = ICON_PATHS[name] || ICON_PATHS.globe;
    const classes = cls ? `nh-svg ${cls}` : "nh-svg";
    return `<svg class="${esc(classes)}" width="${size}" height="${size}" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">${inner}</svg>`;
  }

  const $ = (id) => document.getElementById(id);
  const t = (key, params) => I18N.t(state.lang, key, params);
  const token = () => sessionStorage.getItem("nh_webui_token") || "";
  const isAuthenticated = () => !state.webuiCfg.authActive || Boolean(state.webuiCfg.authenticated) || Boolean(token());
  const asArray = (v) => (Array.isArray(v) ? v : []);

  function esc(s) {
    return String(s ?? "").replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]));
  }

  function fmtMs(v) {
    return typeof v === "number" && Number.isFinite(v) ? `${v.toFixed(1)} ms` : "—";
  }

  function fmtSpeed(speedKBps) {
    if (typeof speedKBps !== "number" || !Number.isFinite(speedKBps) || speedKBps <= 0) {
      return "—";
    }
    if (speedKBps >= 1024) {
      return `${(speedKBps / 1024).toFixed(2)} MB/s`;
    }
    return `${speedKBps.toFixed(0)} KB/s`;
  }

  function fmtBytes(v) {
    const n = Number(v);
    if (!Number.isFinite(n) || n < 0) return "0 B";
    if (n < 1024) return `${Math.round(n)} B`;
    if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`;
    if (n < 1024 * 1024 * 1024) return `${(n / (1024 * 1024)).toFixed(2)} MB`;
    return `${(n / (1024 * 1024 * 1024)).toFixed(2)} GB`;
  }

  function isValidTimestamp(ts) {
    if (!ts || typeof ts !== "string") return false;
    if (ts.startsWith("0001-01-01")) return false;
    const d = new Date(ts);
    return Number.isFinite(d.getTime()) && d.getUTCFullYear() > 1;
  }

  function formatTimestamp(ts) {
    if (!isValidTimestamp(ts)) return "";
    return ts.slice(0, 19).replace("T", " ");
  }

  function formatShortTime(raw, locale) {
    if (!isValidTimestamp(raw)) return "—";
    try {
      const d = new Date(raw);
      return d.toLocaleString(locale || state.lang || undefined, {
        month: "short",
        day: "numeric",
        hour: "2-digit",
        minute: "2-digit",
      });
    } catch {
      return formatTimestamp(raw) || "—";
    }
  }

  function pickEarliestNextTime(entries, nowMs = Date.now()) {
    let bestFuture = null;
    let bestAny = null;
    for (const entry of asArray(entries)) {
      if (!entry?.running || !isValidTimestamp(entry.nextAt)) continue;
      const ms = new Date(entry.nextAt).getTime();
      if (ms >= nowMs && (!bestFuture || ms < bestFuture.ms)) {
        bestFuture = { raw: entry.nextAt, ms };
      }
      if (!bestAny || ms < bestAny.ms) {
        bestAny = { raw: entry.nextAt, ms };
      }
    }
    return bestFuture ? bestFuture.raw : (bestAny ? bestAny.raw : "");
  }

  function parseStrictInt(raw) {
    const s = String(raw ?? "").trim();
    if (s === "" || !/^-?\d+$/.test(s)) return null;
    const n = Number(s);
    return Number.isSafeInteger(n) ? n : null;
  }

  function parseStrictFloat(raw) {
    const s = String(raw ?? "").trim();
    if (s === "" || !/^-?\d+(?:\.\d+)?$/.test(s)) return null;
    const n = Number(s);
    return Number.isFinite(n) ? n : null;
  }

  function isValidCustomProviderID(raw) {
    const s = String(raw ?? "").trim();
    return /^[a-z0-9][a-z0-9-]{1,31}$/.test(s);
  }

  function parseStrictIPv4(raw) {
    const parts = raw.split(".");
    if (parts.length !== 4) return null;
    const octets = [];
    for (const part of parts) {
      if (!/^(0|[1-9]\d{0,2})$/.test(part)) return null;
      const n = Number(part);
      if (!Number.isInteger(n) || n < 0 || n > 255) return null;
      octets.push(n);
    }
    return octets;
  }

  function isRoutablePublicIPv4(octets) {
    const [a, b, c] = octets;
    if (a === 0) return false;
    if (a === 10) return false;
    if (a === 100 && b >= 64 && b <= 127) return false;
    if (a === 127) return false;
    if (a === 169 && b === 254) return false;
    if (a === 172 && b >= 16 && b <= 31) return false;
    if (a === 192 && b === 0 && c === 0) return false;
    if (a === 192 && b === 0 && c === 2) return false;
    if (a === 192 && b === 88 && c === 99) return false;
    if (a === 192 && b === 168) return false;
    if (a === 198 && (b === 18 || b === 19)) return false;
    if (a === 198 && b === 51 && c === 100) return false;
    if (a === 203 && b === 0 && c === 113) return false;
    if (a >= 224) return false;
    return true;
  }

  function parseStrictIPv6(raw) {
    if (!raw.includes(":") || raw.includes("%") || raw.includes("/") || raw.includes("[") || raw.includes("]")) {
      return null;
    }
    const doubleColonParts = raw.split("::");
    if (doubleColonParts.length > 2) return null;

    const parseSegmentList = (seg, allowTrailingV4) => {
      if (seg === "") return [];
      const tokens = seg.split(":");
      const groups = [];
      for (let i = 0; i < tokens.length; i++) {
        const tok = tokens[i];
        if (!tok) return null;
        if (allowTrailingV4 && i === tokens.length - 1 && tok.includes(".")) {
          const v4 = parseStrictIPv4(tok);
          if (!v4) return null;
          groups.push((v4[0] << 8) | v4[1], (v4[2] << 8) | v4[3]);
        } else {
          if (!/^[0-9a-fA-F]{1,4}$/.test(tok)) return null;
          groups.push(Number.parseInt(tok, 16));
        }
      }
      return groups;
    };

    if (doubleColonParts.length === 1) {
      const groups = parseSegmentList(raw, true);
      return groups && groups.length === 8 ? groups : null;
    }
    const head = parseSegmentList(doubleColonParts[0], false);
    const tail = parseSegmentList(doubleColonParts[1], true);
    if (!head || !tail) return null;
    const missing = 8 - (head.length + tail.length);
    if (missing < 1) return null;
    return [...head, ...Array(missing).fill(0), ...tail];
  }

  function isRoutablePublicIPv6(groups) {
    const [g0, g1, g2, g3, g4, g5, g6, g7] = groups;
    if (g0 === 0 && g1 === 0 && g2 === 0 && g3 === 0 && g4 === 0 && g5 === 0xffff) {
      return isRoutablePublicIPv4([(g6 >> 8) & 0xff, g6 & 0xff, (g7 >> 8) & 0xff, g7 & 0xff]);
    }
    if ((g0 & 0xe000) !== 0x2000) return false;
    if (g0 === 0x2001 && g1 === 0x0000) return false;
    if (g0 === 0x2001 && g1 === 0x0002 && g2 === 0x0000) return false;
    if (g0 === 0x2001 && g1 >= 0x0010 && g1 <= 0x002f) return false;
    if (g0 === 0x2001 && g1 === 0x0db8) return false;
    if (g0 === 0x2002) return false;
    return true;
  }

  function isValidPublicIP(raw) {
    const s = String(raw ?? "").trim();
    if (!s || /\s/.test(s) || s.includes("/")) return false;
    if (s.includes(":")) {
      const v6 = parseStrictIPv6(s);
      return v6 ? isRoutablePublicIPv6(v6) : false;
    }
    const v4 = parseStrictIPv4(s);
    return v4 ? isRoutablePublicIPv4(v4) : false;
  }

  const DEFAULT_CDN_PROVIDERS = [
    { id: "cloudflare", name: "Cloudflare", sample: "104.16.132.229", defaultSource: "https://www.cloudflare.com/ips-v4" },
    { id: "fastly", name: "Fastly", sample: "151.101.1.69", defaultSource: "https://api.fastly.com/public-ip-list" },
    { id: "cloudfront", name: "AWS CloudFront", sample: "13.32.121.1", defaultSource: "https://d7uri8nf7uskq.cloudfront.net/tools/list-cloudfront-ips" },
    { id: "akamai", name: "Akamai", sample: "23.32.240.1" },
    { id: "gcore", name: "Gcore", sample: "92.223.64.1", defaultSource: "https://api.gcore.com/cdn/public-ip-list" },
    { id: "bunny", name: "Bunny CDN", sample: "185.152.64.1", defaultSource: "https://api.bunny.net/system/edgeserverlist" },
    { id: "google-gfe", name: "Google GFE", sample: "142.250.190.46", defaultSource: "https://www.gstatic.com/ipranges/goog.json" },
    { id: "azure-frontdoor", name: "Azure Front Door", sample: "13.107.246.40" },
  ];

  function isValidProviderIP(provider, raw) {
    if (typeof raw !== "string" || /\s/.test(raw)) return false;
    if (!raw.includes("/")) return isValidPublicIP(raw);
    if (DEFAULT_CDN_PROVIDERS.some((item) => item.id === provider)) return false;
    const [address, prefix, extra] = raw.split("/");
    if (extra !== undefined || !/^\d{1,3}$/.test(prefix) || !isValidPublicIP(address)) return false;
    const bits = Number(prefix);
    return address.includes(":") ? bits >= 24 && bits <= 128 : bits >= 12 && bits <= 32;
  }

  function isValidHostsIP(raw) {
    const s = String(raw ?? "").trim();
    if (!s || /\s/.test(s) || s.includes("/")) return false;
    if (s.includes(":")) {
      const zoneIdx = s.indexOf("%");
      const addr = zoneIdx >= 0 ? s.slice(0, zoneIdx) : s;
      const zone = zoneIdx >= 0 ? s.slice(zoneIdx + 1) : "";
      if (zoneIdx >= 0 && (!zone || /[^\w.-]/.test(zone))) return false;
      return parseStrictIPv6(addr) !== null;
    }
    return parseStrictIPv4(s) !== null;
  }

  function isValidHostsDomain(raw) {
    const h = String(raw ?? "").trim();
    if (h.length === 0 || h.length > 255) return false;
    if (h === "." || h.includes("..")) return false;
    return /^[A-Za-z0-9._-]+$/.test(h);
  }

  function extractHostname(raw) {
    let s = String(raw ?? "").trim();
    if (!s) return "";
    const schemeMatch = s.match(/^[a-zA-Z][a-zA-Z0-9+.-]*:\/\/(.*)$/);
    if (schemeMatch) {
      let rest = schemeMatch[1];
      const slashIdx = rest.search(/[/?#]/);
      if (slashIdx >= 0) rest = rest.slice(0, slashIdx);
      const atIdx = rest.lastIndexOf("@");
      if (atIdx >= 0) rest = rest.slice(atIdx + 1);
      if (rest.startsWith("[")) {
        const closeIdx = rest.indexOf("]");
        if (closeIdx > 1) rest = rest.slice(1, closeIdx);
      } else {
        const colonIdx = rest.lastIndexOf(":");
        if (colonIdx > 0 && rest.indexOf(":") === colonIdx) {
          rest = rest.slice(0, colonIdx);
        }
      }
      s = rest;
    } else {
      const slashIdx = s.search(/[/?#]/);
      if (slashIdx >= 0) s = s.slice(0, slashIdx);
      const atIdx = s.lastIndexOf("@");
      if (atIdx >= 0) s = s.slice(atIdx + 1);
      if (!s.startsWith("*.") && !s.startsWith("[")) {
        const colonIdx = s.lastIndexOf(":");
        if (colonIdx > 0 && s.indexOf(":") === colonIdx) {
          s = s.slice(0, colonIdx);
        }
      }
    }
    return s.trim().toLowerCase().replace(/\.+$/, "");
  }

  function isValidExactDomain(raw) {
    const h = String(raw ?? "").trim().toLowerCase().replace(/\.+$/, "");
    if (!h || h.length > 253 || h.includes("*") || /\s/.test(h)) return false;
    if (parseStrictIPv4(h) !== null || h.includes(":")) return false;
    const labels = h.split(".");
    if (labels.length < 2) return false;
    const last = labels[labels.length - 1];
    if (last === "localhost" || last === "local" || last === "internal") return false;
    for (const label of labels) {
      if (!label || label.length > 63) return false;
      if (!/^[a-z0-9](?:[a-z0-9-]*[a-z0-9])?$/.test(label)) return false;
    }
    return true;
  }

  function utf8ByteLength(value) {
    let size = 0;
    for (const ch of value) {
      const cp = ch.codePointAt(0);
      size += cp < 0x80 ? 1 : cp < 0x800 ? 2 : cp < 0x10000 ? 3 : 4;
    }
    return size;
  }

  function normalizeRuleDomainToken(raw) {
    const trimmed = String(raw ?? "").trim();
    if (!trimmed) return "";
    if (/^re:/i.test(trimmed)) {
      return `re:${trimmed.slice(3).trim()}`;
    }
    return extractHostname(trimmed);
  }

  function isValidGlobDomain(h) {
    if (!h || h.length > 253 || /\s/.test(h)) return false;
    if (h.includes("**")) return false;
    const stars = (h.match(/\*/g) || []).length;
    if (stars < 1 || stars > 3) return false;
    const labels = h.split(".");
    if (labels.length < 3) return false;
    let firstWild = -1;
    let lastWild = -1;
    for (let i = 0; i < labels.length; i++) {
      const label = labels[i];
      if (!label || label.length > 63) return false;
      if (label.includes("*")) {
        if (firstWild === -1) firstWild = i;
        lastWild = i;
        if (!/^[a-z0-9*-]+$/.test(label)) return false;
        if (label.startsWith("-") || label.endsWith("-")) return false;
      } else {
        if (!/^[a-z0-9](?:[a-z0-9-]*[a-z0-9])?$/.test(label)) return false;
      }
    }
    const concreteTail = labels.slice(lastWild + 1);
    if (concreteTail.length < 2) return false;
    return isValidExactDomain(concreteTail.join("."));
  }

  function isValidRegexDomain(raw) {
    const expr = String(raw ?? "").slice(3).trim();
    if (!expr || utf8ByteLength(expr) > 128 || /[\x00-\x1f\x7f]/.test(expr)) return false;
    // Never compile untrusted RE2 with a JS RegExp. Core validates the full
    // grammar and catch-all policy on submit, including RE2 inline flags.
    if (/^\^?\.[*+]\$?$/.test(expr) || /^\^?\(\?(?:[=!]|<[=!])/.test(expr)) return false;
    return true;
  }

  function isValidRuleDomain(raw) {
    const trimmed = String(raw ?? "").trim();
    if (!trimmed) return false;
    if (/^re:/i.test(trimmed)) {
      return isValidRegexDomain(trimmed);
    }
    const h = trimmed.toLowerCase().replace(/\.+$/, "");
    if (!h) return false;
    if (h.startsWith("*.") && !h.slice(2).includes("*")) {
      return isValidExactDomain(h.slice(2));
    }
    if (h.includes("*")) {
      return isValidGlobDomain(h);
    }
    return isValidExactDomain(h);
  }

  function validateOutboundInterface(raw) {
    const s = String(raw ?? "").trim();
    if (!s) return "";
    if (utf8ByteLength(s) > 64) return t("settings.validationOutboundInterface");
    if (/[\x00-\x1f\x7f/\\]/.test(s)) return t("settings.validationOutboundInterface");
    return "";
  }

  function presetText(value) {
    return typeof value === "string" && !/[\x00-\x1f\x7f]/.test(value) ? value.trim() : "";
  }

  function presetEntries(items) {
    return Array.from(new Set(asArray(items).map(presetText).filter(Boolean)));
  }

  function sanitizeCustomPresets(raw) {
    const out = [];
    const seen = new Set();
    for (const item of asArray(raw)) {
      if (!item || typeof item !== "object") continue;
      const name = presetText(item.name);
      if (!name || Array.from(name).length > 48) continue;
      const id = presetText(item.id) || `custom-${out.length + 1}`;
      if (seen.has(id)) continue;
      const ruleIds = presetEntries(item.ruleIds);
      const groups = presetEntries(item.groups);
      if (groups.includes("*") || (ruleIds.length === 0 && groups.length === 0)) continue;
      seen.add(id);
      out.push({ id, name, ruleIds, groups });
      if (out.length >= MAX_CUSTOM_PRESETS) break;
    }
    return out;
  }

  function loadCustomPresets(key = customPresetsKey()) {
    try {
      const raw = localStorage.getItem(key);
      if (!raw) return [];
      return sanitizeCustomPresets(JSON.parse(raw));
    } catch {
      return [];
    }
  }

  function saveCustomPresets(list) {
    const clean = sanitizeCustomPresets(list);
    try {
      localStorage.setItem(customPresetsKey(), JSON.stringify(clean));
    } catch {
      throw new Error(t("rules.presetStorageFailed"));
    }
    return clean;
  }

  function addCustomPreset({ name, ruleIds = [], groups = [] }) {
    const cur = loadCustomPresets();
    if (cur.length >= MAX_CUSTOM_PRESETS) {
      throw new Error(t("rules.customPresetLimitReached", { max: MAX_CUSTOM_PRESETS }));
    }
    const cleanName = presetText(name);
    if (!cleanName) throw new Error(t("rules.customPresetNameRequired"));
    if (Array.from(cleanName).length > 48) throw new Error(t("rules.presetNameTooLong"));
    const cleanRules = presetEntries(ruleIds);
    const cleanGroups = presetEntries(groups);
    if (cleanGroups.includes("*") || (cleanRules.length === 0 && cleanGroups.length === 0)) {
      throw new Error(t("rules.customPresetEmpty"));
    }
    const slug = cleanName.toLowerCase().replace(/[^a-z0-9]+/g, "-").replace(/^-|-$/g, "").slice(0, 24) || "preset";
    let id = `custom-${slug}`;
    const existingIds = new Set(cur.map((p) => p.id));
    let n = 2;
    while (existingIds.has(id)) {
      id = `custom-${slug}-${n++}`;
    }
    const created = { id, name: cleanName, ruleIds: cleanRules, groups: cleanGroups };
    saveCustomPresets([...cur, created]);
    return created;
  }

  function deleteCustomPreset(id) {
    const cur = loadCustomPresets();
    return saveCustomPresets(cur.filter((p) => p.id !== id));
  }

  function isPassthroughMode(snap) {
    const cfgMode = typeof snap?.config?.proxy?.sniMode === "string" ? snap.config.proxy.sniMode.trim().toLowerCase() : "";
    const runMode = typeof snap?.proxy?.sniMode === "string" ? snap.proxy.sniMode.trim().toLowerCase() : "";
    return (cfgMode || runMode) === "passthrough";
  }

  function redactSecretsDeep(val) {
    const scrubString = (s) => {
      if (typeof s !== "string") return s;
      return s.replace(/([a-zA-Z][a-zA-Z0-9+.-]*:\/\/)([^/\s@]+)@/g, "$1***@");
    };
    if (typeof val === "string") return scrubString(val);
    if (Array.isArray(val)) return val.map((v) => redactSecretsDeep(v));
    if (val && typeof val === "object") {
      const out = {};
      for (const [k, v] of Object.entries(val)) {
        if (/secret|token|password|passwd|private.?key|api.?key|authorization|cookie|credential/i.test(k)) {
          if (typeof v === "boolean" || typeof v === "number") {
            out[k] = v;
          } else {
            out[k] = v ? "[REDACTED]" : "";
          }
        } else {
          out[k] = redactSecretsDeep(v);
        }
      }
      return out;
    }
    return val;
  }

  function isValidLoopbackListen(raw) {
    const trimmed = String(raw ?? "").trim();
    if (!trimmed || /\s/.test(trimmed)) return false;
    let host = "";
    let portStr = "";
    if (trimmed.startsWith("[")) {
      const closeIdx = trimmed.indexOf("]:");
      if (closeIdx <= 1) return false;
      host = trimmed.slice(1, closeIdx);
      portStr = trimmed.slice(closeIdx + 2);
    } else {
      const colonIdx = trimmed.lastIndexOf(":");
      if (colonIdx <= 0 || trimmed.indexOf(":") !== colonIdx) return false;
      host = trimmed.slice(0, colonIdx);
      portStr = trimmed.slice(colonIdx + 1);
    }
    const lower = host.trim().toLowerCase();
    let isLoop = false;
    if (lower === "localhost") {
      isLoop = true;
    } else if (lower.includes(":")) {
      const groups = parseStrictIPv6(lower);
      isLoop = Boolean(groups && groups.slice(0, 7).every((g) => g === 0) && groups[7] === 1);
    } else {
      const v4 = parseStrictIPv4(lower);
      isLoop = Boolean(v4 && v4[0] === 127);
    }
    if (!isLoop) return false;
    if (!/^[1-9]\d{0,4}$/.test(portStr)) return false;
    const port = Number(portStr);
    return Number.isInteger(port) && port >= 1 && port <= 65535;
  }

  function isLoopbackPort53(raw) {
    const trimmed = String(raw ?? "").trim();
    if (!isValidLoopbackListen(trimmed)) return false;
    const colonIdx = trimmed.lastIndexOf(":");
    return Number(trimmed.slice(colonIdx + 1)) === 53;
  }

  function isValidPrivateDomainSuffix(raw) {
    const s = String(raw ?? "").trim().toLowerCase().replace(/\.+$/, "");
    if (!s || s.length > 253 || s.includes("*") || /\s/.test(s)) return false;
    const labels = s.split(".");
    for (const label of labels) {
      if (!label || label.length > 63) return false;
      if (!/^[a-z0-9](?:[a-z0-9-]*[a-z0-9])?$/.test(label)) return false;
    }
    return true;
  }

  function extractLogFieldEntries(fields) {
    if (!fields || typeof fields !== "object" || Array.isArray(fields)) return [];
    const keys = Object.keys(fields).sort();
    const out = [];
    for (const k of keys) {
      const v = fields[k];
      if (v === null || v === undefined) continue;
      let vs;
      if (typeof v === "string") {
        vs = v;
      } else if (typeof v === "number" || typeof v === "boolean") {
        vs = String(v);
      } else {
        try { vs = JSON.stringify(v); } catch { vs = String(v); }
      }
      if (vs !== "") out.push([k, vs]);
    }
    return out;
  }

  function formatLogFields(fields) {
    const entries = extractLogFieldEntries(fields);
    if (entries.length === 0) return "";
    return entries.map(([k, v]) => {
      const quoted = /[\s"=]/.test(v) ? JSON.stringify(v) : v;
      return `${k}=${quoted}`;
    }).join(" ");
  }

  function mergeLogsEntries(fetched, existing) {
    const bySeq = new Map();
    const noSeq = [];
    const add = (entry) => {
      if (!entry || typeof entry !== "object") return;
      if (typeof entry.seq === "number" && entry.seq > 0) {
        if (!bySeq.has(entry.seq)) bySeq.set(entry.seq, entry);
      } else {
        noSeq.push(entry);
      }
    };
    asArray(fetched).forEach(add);
    asArray(existing).forEach(add);
    const ordered = Array.from(bySeq.keys()).sort((a, b) => a - b).map((seq) => bySeq.get(seq));
    const merged = ordered.concat(noSeq);
    return merged.length > 1000 ? merged.slice(merged.length - 1000) : merged;
  }

  function downloadFile(filename, content, mimeType) {
    const blob = new Blob([content], { type: mimeType });
    const href = URL.createObjectURL(blob);
    const a = document.createElement("a");
    a.href = href;
    a.download = filename;
    a.style.display = "none";
    document.body.appendChild(a);
    try {
      a.click();
    } finally {
      a.remove();
      setTimeout(() => URL.revokeObjectURL(href), 1000);
    }
  }

  async function copyText(text, successMsg) {
    if (!text) return false;
    try {
      if (navigator.clipboard && typeof navigator.clipboard.writeText === "function") {
        await navigator.clipboard.writeText(text);
        toast(successMsg || t("toast.copied"));
        return true;
      }
    } catch {}
    toast(t("toast.actionFailed", { error: "Clipboard unavailable" }), true);
    return false;
  }

  function toast(msg, level = false) {
    const stack = $("toastStack");
    if (!stack) return;
    const el = document.createElement("div");
    let tone = "success";
    if (level === true || level === "err" || level === "error") {
      tone = "error";
    } else if (level === "warn") {
      tone = "warn";
    } else if (level === "info") {
      tone = "info";
    }
    el.className = `nh-toast is-${tone}`;
    if (tone === "error") {
      el.setAttribute("role", "alert");
    } else {
      el.setAttribute("role", "status");
    }
    const dot = document.createElement("span");
    dot.className = "nh-toast-dot";
    const textSpan = document.createElement("span");
    textSpan.className = "nh-toast-msg";
    textSpan.textContent = String(msg ?? "");
    const bar = document.createElement("span");
    bar.className = "nh-toast-bar";
    el.appendChild(dot);
    el.appendChild(textSpan);
    el.appendChild(bar);
    stack.appendChild(el);
    setTimeout(() => {
      if (typeof el.remove === "function") el.remove();
    }, 3900);
  }

  function cloneValues(obj) {
    if (Array.isArray(obj)) return obj.map((v) => cloneValues(v));
    if (obj && typeof obj === "object") {
      const out = {};
      for (const [k, v] of Object.entries(obj)) {
        out[k] = cloneValues(v);
      }
      return out;
    }
    return obj;
  }

  function valuesEqual(a, b) {
    if (a === b) return true;
    if (Array.isArray(a) && Array.isArray(b)) {
      if (a.length !== b.length) return false;
      for (let i = 0; i < a.length; i++) {
        if (!valuesEqual(a[i], b[i])) return false;
      }
      return true;
    }
    if (a && b && typeof a === "object" && typeof b === "object") {
      const ka = Object.keys(a);
      const kb = Object.keys(b);
      if (ka.length !== kb.length) return false;
      for (const k of ka) {
        if (!Object.prototype.hasOwnProperty.call(b, k)) return false;
        if (!valuesEqual(a[k], b[k])) return false;
      }
      return true;
    }
    return false;
  }

  function diffFields(baseValues, nextValues) {
    const changed = {};
    const keys = new Set([
      ...Object.keys(baseValues || {}),
      ...Object.keys(nextValues || {}),
    ]);
    for (const k of keys) {
      if (!valuesEqual(baseValues?.[k], nextValues?.[k])) {
        changed[k] = cloneValues(nextValues?.[k]);
      }
    }
    return changed;
  }

  // Keep the original values and version alongside the draft. Rebase only
  // user-edited fields. A second explicit Save can confirm an overlapping edit
  // only while the conflicting remote revision and submitted values are stable.
  async function patchDraft(path, draft, values, readVersion, readValues, encode = (v) => v) {
    const changed = diffFields(draft.baseValues, values);
    if (!Object.keys(changed).length) return;
    for (let attempt = 0; attempt < 2; attempt++) {
      const snapshot = state.snapshot;
      const version = readVersion(snapshot);
      const current = readValues(snapshot);
      if (!current || (draft.instanceId && draft.instanceId !== snapshot?.info?.instanceId)) {
        throw new Error(t("settings.draftExpired"));
      }
      const conflicts = [];
      const pending = {};
      for (const [key, value] of Object.entries(changed)) {
        if (valuesEqual(current[key], value)) continue;
        pending[key] = value;
        if (!valuesEqual(current[key], draft.baseValues[key])) conflicts.push(key);
      }
      if (!Object.keys(pending).length) return;
      if (conflicts.length && !(draft.confirm?.version === version && valuesEqual(draft.confirm?.values, pending))) {
        draft.confirm = { version, values: cloneValues(pending) };
        throw new Error(t("settings.conflictWarning", { fields: conflicts.join(", ") }));
      }
      try {
        await api("PATCH", path, { expectedVersion: version ?? draft.baseVersion, ...encode(pending) });
        return;
      } catch (err) {
        if (attempt || !isVersionConflictError(err) || !(await loadSnapshot(true))) throw err;
      }
    }
  }

  function isVersionConflictError(err) {
    if (!err) return false;
    if (err.code === "VERSION_CONFLICT") return true;
    if (err.status === 409 && (!err.code || err.code === "CONFLICT")) return true;
    return false;
  }

  function hasAnyDirtyForm() {
    return Object.values(state.formDrafts || {}).some((d) => Boolean(d && d.dirty));
  }

  function isPageDirty(page) {
    if (page === "proxy") return Boolean(state.proxyNetDraft);
    if (page === "home") {
      return Boolean(state.hostsRawDirty);
    }
    if (page === "settings") {
      const settingsKeys = ["scheduler", "speedTestSchedule", "ipAutoUpdate", "probeTuning", "alerts", "advanced"];
      const anySettingsDraft = settingsKeys.some((k) => Boolean(state.formDrafts[k]?.dirty));
      return Boolean(anySettingsDraft || state.webuiFormDirty || state.resolversDirty);
    }
    return false;
  }

  function updateDirtyIndicators() {
    if (typeof document.querySelectorAll !== "function") return;
    document.querySelectorAll("[data-dirty-dot]").forEach((dot) => {
      const page = dot.dataset?.dirtyDot || dot.getAttribute?.("data-dirty-dot") || "";
      if (!page) return;
      if (isPageDirty(page)) {
        dot.classList.remove("hidden");
        dot.setAttribute("title", t("settings.unsavedChanges"));
      } else {
        dot.classList.add("hidden");
      }
    });
  }

  function resetApplyTracking() {
    state.handledApplyJobIds = new Set();
  }

  function invalidateLogQueries() {
    state.logsReqSeq++;
    state.logsReplaceReqSeq = 0;
  }

  function handleInstanceChange(nextInstanceId, nextCursor) {
    if (nextInstanceId) state.lastInstanceId = nextInstanceId;
    state.lastEventCursor = typeof nextCursor === "number" ? nextCursor : 0;
    state.logsReqSeq++;
    state.logsReplaceReqSeq = 0;
    state.logsList = [];
    state.logsHydrated = false;
    resetApplyTracking();
    state.formDrafts = {};
    state.proxyNetDraft = null;
    state.proxyNewIp = "";
    state.proxyIpError = "";
    state.proxyCustomProviderId = "";
    state.proxyCustomProviderError = "";
    state.webuiFormDirty = false;
    state.webuiFormDraft = null;
    state.webuiFormBase = null;
    state.resolversDirty = false;
    state.resolversBase = null;
    state.resolversDraft = null;
    state.resolversFallbackDraft = null;
    updateDirtyIndicators();
  }

  function isUserEditingForm() {
    if (state.proxyNetDraft || state.viewFormDirty || state.hostsRawDirty || state.hostsRawStale || state.webuiFormDirty || state.resolversDirty || hasAnyDirtyForm()) {
      return true;
    }
    const active = document.activeElement;
    const root = $("viewContainer");
    if (!active || !root || typeof root.contains !== "function" || !root.contains(active)) return false;
    return active.tagName === "INPUT" || active.tagName === "TEXTAREA" || active.tagName === "SELECT";
  }

  function isLogsViewActive() {
    return state.activeView === "activity" && state.activityTab === "logs";
  }

  function closeLogSSE() {
    state.logSseConnSeq++;
    if (state.logSseReconnectTimer) {
      clearTimeout(state.logSseReconnectTimer);
      state.logSseReconnectTimer = null;
    }
    if (state.logSse) {
      state.logSse.close();
      state.logSse = null;
    }
  }

  function closeSSE() {
    closeLogSSE();
    state.sseConnSeq++;
    if (state.sseReconnectTimer) {
      clearTimeout(state.sseReconnectTimer);
      state.sseReconnectTimer = null;
    }
    if (state.sse) {
      state.sse.close();
      state.sse = null;
    }
  }

  function updateSseChrome(nextState) {
    if (nextState) state.sseState = nextState;
    const dot = $("sseDot");
    const labelMap = {
      live: t("sse.live"),
      reconnecting: t("sse.reconnecting"),
      offline: t("sse.offline"),
      connecting: t("sse.connecting"),
    };
    const label = labelMap[state.sseState] || t("sse.connecting");
    if (dot) {
      dot.className = `nh-sse-dot is-${state.sseState}`;
      dot.title = label;
      dot.setAttribute("aria-label", label);
    }
    const reconnectBanner = $("reconnectBanner");
    if (reconnectBanner) {
      if (state.snapshot && (state.sseState === "reconnecting" || state.sseState === "offline")) {
        reconnectBanner.classList.remove("hidden");
      } else {
        reconnectBanner.classList.add("hidden");
      }
    }
  }

  function updateVersionBadge() {
    const verEl = $("tuiVersion");
    const ver = state.webuiCfg?.version || state.updateInfo?.currentVersion || "";
    if (verEl) {
      verEl.textContent = ver ? (ver.startsWith("v") ? ver : `v${ver}`) : "—";
    }

    const tuiAvail = Boolean(state.updateInfo?.updateAvailable);
    const coreAvail = Boolean(state.updateInfo?.core?.updateAvailable);
    const anyAvail = tuiAvail || coreAvail;
    const latestVer = tuiAvail
      ? (state.updateInfo?.latestVersion || "")
      : (coreAvail ? (state.updateInfo?.core?.latestVersion || "") : "");

    const wrap = $("updateBannerWrap");
    const btn = $("btnUpdateBanner");
    const lbl = $("updateBannerLabel");
    if (wrap) {
      if (anyAvail) {
        wrap.classList.remove("hidden");
      } else {
        wrap.classList.add("hidden");
      }
    }
    if (btn && anyAvail) {
      const text = latestVer
        ? t("update.downloadVersion", { version: latestVer.replace(/^v/, "") })
        : t("update.downloadUpdate");
      if (lbl) lbl.textContent = text;
      btn.title = text;
      btn.setAttribute("aria-label", text);
    }

    const signOutBtn = $("btnSidebarSignOut");
    if (signOutBtn) {
      if (state.webuiCfg?.authActive && isAuthenticated()) {
        signOutBtn.classList.remove("hidden");
        signOutBtn.title = t("auth.signOut");
        signOutBtn.setAttribute("aria-label", t("auth.signOut"));
      } else {
        signOutBtn.classList.add("hidden");
      }
    }
  }

  function clearSessionState(preserveAuthActive = false) {
    closeSSE();
    if (state.refreshTimer) {
      clearTimeout(state.refreshTimer);
      state.refreshTimer = null;
    }
    state.sessionEpoch++;
    state.snapshotReqSeq++;
    state.snapshotAppliedSeq = state.snapshotReqSeq;
    state.logsReqSeq++;
    state.logsReplaceReqSeq = 0;
    state.backupsReqSeq++;
    state.snapshot = null;
    state.backupsList = [];
    state.hostsRaw = null;
    state.hostsRawDirty = false;
    state.hostsRawStale = false;
    state.hostsRawDraft = null;
    state.hostsRawFeedback = null;
    state.doctorReport = null;
    state.healthReport = null;
    state.jobsList = [];
    state.metricsText = null;
    state.dnsResolveResult = null;
    state.diagTestDomain = "";
    state.diagTestFresh = true;
    state.diagTestLoading = false;
    state.diagTestResult = null;
    state.diagTestError = "";
    state.proxyStats = null;
    state.proxyStatsSearch = "";
    state.diagHistory = null;
    state.expandedProbeRules = new Set();
    state.firefoxPolicy = null;
    state.proxyCustomProviderId = "";
    state.proxyCustomProviderError = "";
    state.proxyNetError = "";
    state.proxyNewIp = "";
    state.proxyIpError = "";
    state.proxyUpstreams = null;
    state.proxySniCache = null;
    state.logsList = [];
    state.logsHydrated = false;
    state.logFilterLevel = "all";
    state.logFilterComponent = "";
    state.logFilterSearch = "";
    state.auditList = [];
    state.resolverBench = [];
    state.lastEventCursor = null;
    state.lastInstanceId = "";
    state.viewFormDirty = false;
    state.webuiFormDirty = false;
    state.webuiFormDraft = null;
    state.webuiFormBase = null;
    state.resolversBase = null;
    state.resolversDraft = null;
    state.resolversFallbackDraft = null;
    state.resolversDirty = false;
    state.resolversError = "";
    state.alertsTesting = false;
    state.alertsTestResult = null;
    state.formDrafts = {};
    state.proxyNetDraft = null;
    resetApplyTracking();
    state.updateInfo = null;
    state.updateChecking = false;
    state.webuiCfg = {
      ...DEFAULT_WEBUI_CFG,
      basePath: state.webuiCfg.basePath || BASE_PATH,
      authActive: preserveAuthActive ? true : state.webuiCfg.authActive,
      requireAuth: preserveAuthActive ? true : state.webuiCfg.requireAuth,
      authenticated: false,
    };
    state.networkInterfaces = null;
    state.networkInterfacesError = "";
    updateSseChrome("offline");
    updateVersionBadge();
    updateDirtyIndicators();
    if (W.renderView) W.renderView();
  }

  function scheduleSSEReconnect() {
    if (state.sseReconnectTimer) return;
    if (state.webuiCfg.authActive && !isAuthenticated()) return;
    const delay = state.sseBackoffMs;
    state.sseBackoffMs = Math.min(state.sseBackoffMs * 2, 30000);
    state.sseReconnectTimer = setTimeout(() => {
      state.sseReconnectTimer = null;
      connectSSE();
    }, delay);
  }

  function ensureCurrentSession(epoch) {
    if (epoch !== state.sessionEpoch) {
      const err = new Error(t("auth.sessionChanged"));
      err.name = "AbortError";
      throw err;
    }
  }

  async function api(method, path, body, opts = {}) {
    const epoch = state.sessionEpoch;
    const headers = {
      Accept: opts.rawText ? "*/*" : "application/json",
      "Accept-Language": state.lang,
    };
    const tok = token();
    if (tok) {
      headers.Authorization = "Bearer " + tok;
    }
    if (method !== "GET" && method !== "HEAD") {
      headers["X-NH-Control"] = "1";
      headers["Content-Type"] = "application/json";
    }
    const res = await fetch(routeUrl(path), {
      method,
      headers,
      credentials: "same-origin",
      body: body !== undefined ? JSON.stringify(body) : undefined,
      signal: opts.signal,
    });
    const text = await res.text();
    ensureCurrentSession(epoch);
    let parsed = null;
    try { parsed = text ? JSON.parse(text) : null; } catch {}

    // Only trigger WebUI authentication lockout on genuine WebUI-originated 401 responses.
    if (res.status === 401 && parsed?.error?.code === "WEBUI_UNAUTHORIZED") {
      sessionStorage.removeItem("nh_webui_token");
      clearSessionState(true);
    }

    if (opts.rawText) {
      if (!res.ok) {
        const err = new Error(parsed?.error?.message || text || `HTTP ${res.status}`);
        err.status = res.status;
        err.code = parsed?.error?.code || "";
        err.details = parsed?.error?.details || null;
        err.retryable = parsed?.error?.retryable === true;
        throw err;
      }
      return text;
    }
    if (!res.ok) {
      const msg = parsed?.error?.message || text || `HTTP ${res.status}`;
      const err = new Error(msg);
      err.status = res.status;
      err.code = parsed?.error?.code || "";
      err.details = parsed?.error?.details || null;
      err.retryable = parsed?.error?.retryable === true;
      throw err;
    }
    return parsed;
  }

  async function login(rawToken) {
    const tok = String(rawToken || "").trim();
    if (!tok) {
      throw new Error(t("auth.desc"));
    }
    const epoch = ++state.sessionEpoch;
    const res = await fetch(routeUrl("/webui/login"), {
      method: "POST",
      credentials: "same-origin",
      headers: {
        Accept: "application/json",
        "Accept-Language": state.lang,
        "Content-Type": "application/json",
        "X-NH-Control": "1",
      },
      body: JSON.stringify({ token: tok }),
    });
    const text = await res.text();
    ensureCurrentSession(epoch);
    let parsed = null;
    try { parsed = text ? JSON.parse(text) : null; } catch {}
    if (res.ok && parsed && parsed.authenticated !== false) {
      sessionStorage.removeItem("nh_webui_token");
      state.webuiCfg = { ...state.webuiCfg, authenticated: true };
      updateVersionBadge();
      return { ok: true, mode: "cookie" };
    }
    // Graceful fallback for legacy WebUI servers without /webui/login
    if (res.status === 404 || res.status === 405) {
      sessionStorage.setItem("nh_webui_token", tok);
      updateVersionBadge();
      return { ok: true, mode: "legacy" };
    }
    sessionStorage.removeItem("nh_webui_token");
    state.webuiCfg = { ...state.webuiCfg, authenticated: false };
    updateVersionBadge();
    const err = new Error(parsed?.error?.message || text || t("auth.desc"));
    err.status = res.status;
    err.code = parsed?.error?.code || "";
    throw err;
  }

  async function exchangeFragmentToken() {
    if (!pendingFragmentToken) return false;
    const tok = pendingFragmentToken;
    pendingFragmentToken = "";
    try {
      await login(tok);
      return true;
    } catch {
      return false;
    }
  }

  async function logout() {
    pendingFragmentToken = "";
    const epoch = ++state.sessionEpoch;
    try {
      const res = await fetch(routeUrl("/webui/logout"), {
        method: "POST",
        credentials: "same-origin",
        headers: { Accept: "application/json", "X-NH-Control": "1" },
      });
      // A legacy bearer-only server has no session cookie to clear.
      if (!res.ok && !(token() && (res.status === 404 || res.status === 405))) {
        throw new Error(`HTTP ${res.status}`);
      }
    } catch (err) {
      if (epoch === state.sessionEpoch) toast(t("auth.signOutFailed", { error: err.message }), true);
      return false;
    }
    if (epoch !== state.sessionEpoch) return false;
    sessionStorage.removeItem("nh_webui_token");
    clearSessionState(true);
    return true;
  }

  async function listNetworkInterfaces(signal) {
    return api("GET", "/api/v1/network/interfaces", undefined, { signal });
  }

  async function checkForUpdates(opts = {}) {
    if (state.updateChecking) return state.updateInfo;
    if (state.webuiCfg.authActive && !isAuthenticated()) return null;
    state.updateChecking = true;
    updateVersionBadge();
    try {
      const reqPath = opts.refresh ? "/webui/update/check?refresh=1" : "/webui/update/check";
      const info = await api("GET", reqPath, undefined, { signal: opts.signal });
      if (info && typeof info === "object") {
        state.updateInfo = info;
        state.updateCheckedAt = new Date().toISOString();
      }
      return state.updateInfo;
    } catch (e) {
      if (!opts.silent) throw e;
      return null;
    } finally {
      state.updateChecking = false;
      updateVersionBadge();
      if (state.activeView === "settings" && !isUserEditingForm() && W.renderView) {
        W.renderView();
      }
    }
  }

  async function loadWebUIConfig(signal) {
    const epoch = state.sessionEpoch;
    try {
      const cfg = await api("GET", "/webui/config", undefined, { signal });
      if (cfg && epoch === state.sessionEpoch) {
        if (cfg.authActive && !cfg.authenticated && !token() && state.webuiCfg.authenticated) {
          clearSessionState(true);
        }
        state.webuiCfg = { ...DEFAULT_WEBUI_CFG, ...cfg };
        updateVersionBadge();
      }
    } catch {}
  }

  async function proxyStats(limit = 50, signal) {
    const q = typeof limit === "number" && limit > 0 ? `?limit=${encodeURIComponent(String(limit))}` : "";
    return api("GET", `/api/v1/proxy/stats${q}`, undefined, { signal });
  }

  async function resetProxyStats() {
    return api("DELETE", "/api/v1/proxy/stats");
  }

  async function diagnosticsHistory(limit = 50, signal) {
    const q = typeof limit === "number" && limit > 0 ? `?limit=${encodeURIComponent(String(limit))}` : "";
    return api("GET", `/api/v1/diagnostics/history${q}`, undefined, { signal });
  }

  const caBundleUrl = "/api/v1/ca/bundle";

  async function caFirefoxPolicy(signal) {
    return api("GET", "/api/v1/ca/firefox-policy", undefined, { signal });
  }

  async function applyFirefoxPolicy() {
    return api("POST", "/api/v1/ca/firefox-policy/apply", {});
  }

  async function removeFirefoxPolicy() {
    return api("POST", "/api/v1/ca/firefox-policy/remove", {});
  }

  async function applySystemDNS() {
    return api("POST", "/api/v1/dns/system/apply", {});
  }

  async function restoreSystemDNS() {
    return api("POST", "/api/v1/dns/system/restore", {});
  }

  async function testAlerts() {
    return api("POST", "/api/v1/alerts/test", {});
  }

  async function restartWebUI() {
    const result = await api("POST", "/webui/restart", {});
    const epoch = ++state.sessionEpoch;
    // Let the listener switch over, then discover whether credentials changed.
    setTimeout(() => {
      if (epoch === state.sessionEpoch) loadWebUIConfig();
    }, 1500);
    return result;
  }

  async function loadBackups(signal) {
    const reqSeq = ++state.backupsReqSeq;
    const reqEpoch = state.sessionEpoch;
    try {
      const list = await api("GET", "/api/v1/hosts/backups", undefined, { signal });
      if (reqEpoch !== state.sessionEpoch || reqSeq !== state.backupsReqSeq) return;
      state.backupsList = asArray(list);
    } catch {}
  }

  async function loadHostsRaw(signal) {
    const doc = await api("GET", "/api/v1/hosts/raw", undefined, { signal });
    if (doc && typeof doc === "object") {
      state.hostsRaw = doc;
      state.hostsRawDirty = false;
      state.hostsRawStale = false;
      state.hostsRawDraft = null;
      updateDirtyIndicators();
    }
    return state.hostsRaw;
  }

  function collectApplyOutcomeDetails(out) {
    const details = [];
    asArray(out?.warnings).forEach((w) => {
      const s = String(w || "").trim();
      if (s && !details.includes(s)) details.push(s);
    });
    if (out?.flush && out.flush.status === "failed") {
      const errText = String(out.flush.error || "").trim();
      const flushDetail = errText ? `DNS flush failed: ${errText}` : "DNS flush failed";
      if (!details.some((d) => (errText ? d.includes(errText) : d.toLowerCase().includes("dns")))) {
        details.push(flushDetail);
      }
    }
    if (out?.stateError) {
      const s = String(out.stateError).trim();
      if (s && !details.some((d) => d.includes(s))) {
        details.push(`state error: ${s}`);
      }
    }
    const skippedRules = asArray(out?.skippedRules).map((r) => String(r || "").trim()).filter(Boolean);
    const skippedCount = Number(out?.skippedNoCandidate || 0) || skippedRules.length;
    if (skippedCount > 0 && !details.some((d) => d.toLowerCase().includes("skipped"))) {
      const suffix = skippedRules.length ? `: ${skippedRules.join(", ")}` : "";
      details.push(`skipped ${skippedCount} rule(s) with no candidate${suffix}`);
    }
    return details;
  }

  function classifyApplyOutcome(out) {
    if (!out || typeof out !== "object") {
      return { status: "failed", committed: false, partial: false, details: [] };
    }
    const details = collectApplyOutcomeDetails(out);
    const hasExplicitCommitted = typeof out.hostsCommitted === "boolean";
    const hasExplicitSuccess = typeof out.success === "boolean";
    const hasExplicitPartial = typeof out.partialSuccess === "boolean";

    let committed;
    if (hasExplicitCommitted) {
      committed = out.hostsCommitted;
    } else if (hasExplicitPartial && out.partialSuccess) {
      committed = true;
    } else if (hasExplicitSuccess) {
      committed = out.success;
    } else {
      committed = true;
    }

    if (!committed) {
      return { status: "failed", committed: false, partial: false, details };
    }

    const partial = Boolean(
      out.partialSuccess ||
      (hasExplicitSuccess && !out.success) ||
      details.length > 0 ||
      out.flush?.status === "failed" ||
      out.stateError
    );
    return {
      status: partial ? "partial" : "success",
      committed: true,
      partial,
      details,
    };
  }

  function applyHostsRawFeedbackDOM(feedback) {
    state.hostsRawFeedback = feedback || null;
    const fb = $("hostsRawFeedback");
    if (!fb) return;
    if (!feedback || !feedback.msg) {
      fb.textContent = "";
      fb.className = "nh-alert hidden";
      return;
    }
    const tone = feedback.level === "fail" || feedback.isErr
      ? "danger"
      : (feedback.level === "warn" ? "warn" : "success");
    fb.textContent = feedback.msg;
    fb.className = `nh-alert nh-alert-${tone}`;
  }

  async function handleHostsApplyOutcome(out, opts = {}) {
    const action = opts.action || out?.action || "apply";
    const outcome = classifyApplyOutcome(out);
    const detailText = outcome.details.join("; ");

    if (!outcome.committed) {
      const failMsg = detailText
        ? t("home.hostsWriteFailedDetail", { detail: detailText })
        : t("home.hostsWriteFailed");
      if (action === "manual") {
        applyHostsRawFeedbackDOM({ msg: failMsg, level: "fail", isErr: true });
      }
      toast(failMsg, true);
      return { outcome, reloadError: null };
    }

    const shouldReloadRaw = action === "manual" || state.hostsRaw !== null || (state.activeView === "home" && state.homeTab === "editor");
    const preservedText = opts.editorContent !== undefined
      ? String(opts.editorContent)
      : ($("hostsRawContent")
        ? String($("hostsRawContent").value || "")
        : (state.hostsRawDraft !== null ? state.hostsRawDraft : (state.hostsRaw?.content ?? "")));
    const hasUnsavedManualDraft = action !== "manual" && state.hostsRaw !== null && Boolean(state.hostsRawDirty);

    let reloadError = null;
    if (shouldReloadRaw) {
      if (hasUnsavedManualDraft) {
        state.hostsRawStale = true;
        state.hostsRawDraft = preservedText;
      } else {
        try {
          await loadHostsRaw();
          if (action === "manual") {
            state.hostsRawDirty = false;
            state.viewFormDirty = hasAnyDirtyForm();
          }
          if ($("hostsRawContent") && state.hostsRaw) {
            $("hostsRawContent").value = state.hostsRaw.content || "";
          }
        } catch (err) {
          reloadError = err;
          state.hostsRawStale = true;
          state.hostsRawDraft = preservedText;
          state.hostsRawDirty = true;
        }
      }
      updateDirtyIndicators();
    }

    if (reloadError) {
      const reloadMsg = outcome.partial
        ? t("home.hostsCommittedWarnReloadFailed", { detail: detailText || "partial", error: reloadError.message })
        : t("home.hostsCommittedReloadFailed", { error: reloadError.message });
      applyHostsRawFeedbackDOM({ msg: reloadMsg, level: "fail", isErr: true });
      toast(reloadMsg, true);
      if (state.activeView === "home" && W.renderView) {
        W.renderView();
      }
      return { outcome, reloadError };
    }

    if (hasUnsavedManualDraft) {
      applyHostsRawFeedbackDOM({ msg: t("home.hostsStaleBanner"), level: "warn", isErr: false });
      if (state.activeView === "home" && W.renderView) {
        W.renderView();
      }
    }

    if (outcome.partial) {
      const detail = detailText || "partial";
      let warnMsg;
      if (action === "manual") {
        warnMsg = t("toast.hostsSavedPartial", { detail });
      } else if (action === "restore" || action === "backup_restore") {
        warnMsg = t("toast.restoredPartial", { detail });
      } else {
        warnMsg = t("toast.appliedPartial", { detail });
      }
      if (shouldReloadRaw && !hasUnsavedManualDraft) {
        applyHostsRawFeedbackDOM({ msg: warnMsg, level: "warn", isErr: false });
      }
      toast(warnMsg, "warn");
      return { outcome, reloadError: null };
    }

    let okMsg;
    if (action === "manual") {
      okMsg = t("toast.hostsSaved");
    } else if (action === "backup_restore") {
      okMsg = t("toast.backupRestored");
    } else if (action === "restore") {
      okMsg = t("toast.optimizationStopped");
    } else {
      okMsg = t("toast.appliedSuccess", { count: out?.entryCount ?? 0, dynamic: out?.dynamicEntryCount ?? 0 });
    }
    if (action === "manual") {
      applyHostsRawFeedbackDOM({ msg: okMsg, level: "ok", isErr: false });
    } else if (shouldReloadRaw && !hasUnsavedManualDraft) {
      applyHostsRawFeedbackDOM(null);
    }
    toast(okMsg);
    return { outcome, reloadError: null };
  }

  async function ensureCaTrustedThen(actionFn) {
    if (state.snapshot?.ca?.systemTrusted || isPassthroughMode(state.snapshot)) {
      await actionFn();
      return true;
    }
    if (!W.openConfirmDialog) {
      await actionFn();
      return true;
    }
    return new Promise((resolve) => {
      W.openConfirmDialog({
        title: t("proxy.certRequiredTitle"),
        description: t("proxy.certRequiredDesc"),
        confirmLabel: t("proxy.certInstallAndEnable"),
        cancelLabel: t("common.cancel"),
        danger: false,
        onConfirm: async () => {
          const st = await api("POST", "/api/v1/ca/install", {});
          await loadSnapshot();
          if (!st?.systemTrusted && !state.snapshot?.ca?.systemTrusted) {
            toast(t("toast.caTrustRequired"), true);
            resolve(false);
            return false;
          }
          toast(t("toast.caUpdated"));
          await actionFn();
          resolve(true);
          return true;
        },
        onCancel: () => resolve(false),
      });
    });
  }

  async function startDirectApply(opts = {}) {
    const payload = {
      source: "webui",
      fresh: Boolean(opts.fresh),
      withSpeed: Boolean(opts.withSpeed),
    };
    if (opts.force === true) payload.force = true;
    if (Array.isArray(opts.ruleIds) && opts.ruleIds.length > 0) {
      payload.ruleIds = opts.ruleIds;
    }
    const job = await api("POST", "/api/v1/hosts/apply", payload);
    if (job && state.snapshot) {
      state.snapshot.activeJob = job;
      updateChrome();
    }
    toast(t("toast.applyStarted"), "info");
    return job;
  }

  async function stopOptimization() {
    const out = await api("POST", "/api/v1/hosts/restore", { fromBackup: false });
    const handled = await handleHostsApplyOutcome(out, { action: "restore" });
    if (handled.outcome.committed) {
      await loadSnapshot(Boolean(handled.reloadError));
    }
    return handled;
  }

  async function fetchLogs(signal, opts = {}) {
    if (signal && typeof signal === "object" && !("aborted" in signal)) {
      opts = signal;
      signal = undefined;
    }
    const replace = Boolean(opts && opts.replace);
    const afterSeq = typeof opts?.afterSeq === "number" && opts.afterSeq > 0
      ? opts.afterSeq
      : (typeof opts?.sinceSeq === "number" && opts.sinceSeq > 0 ? opts.sinceSeq : 0);
    if (!replace && afterSeq === 0 && state.logsReplaceReqSeq > 0 && state.logsReplaceReqSeq === state.logsReqSeq) {
      return state.logsList;
    }
    const limit = typeof opts?.limit === "number" && opts.limit > 0
      ? opts.limit
      : (replace ? 1000 : 500);
    const params = new URLSearchParams();
    params.set("limit", String(limit));
    if (afterSeq > 0) params.set("sinceSeq", String(afterSeq));
    if (opts?.component) params.set("component", String(opts.component));
    if (opts?.query) params.set("q", String(opts.query));

    const reqSeq = ++state.logsReqSeq;
    const reqEpoch = state.sessionEpoch;
    if (replace) state.logsReplaceReqSeq = reqSeq;
    try {
      const fetched = asArray(await api("GET", `/api/v1/logs?${params.toString()}`, undefined, { signal }));
      if (reqEpoch !== state.sessionEpoch || reqSeq !== state.logsReqSeq) {
        return state.logsList;
      }
      if (replace) {
        state.logsList = fetched.length > 1000 ? fetched.slice(fetched.length - 1000) : fetched;
      } else {
        state.logsList = mergeLogsEntries(fetched, state.logsList);
      }
      state.logsHydrated = true;
      return state.logsList;
    } finally {
      if (replace && state.logsReplaceReqSeq === reqSeq) {
        state.logsReplaceReqSeq = 0;
      }
    }
  }

  async function hydrateLogs(signal, opts = {}) {
    return fetchLogs(signal, opts);
  }

  function extractJobId(env, payload) {
    return String(payload?.jobId || env?.jobId || payload?.id || "").trim();
  }

  function extractDropProtectionWarning(report) {
    const warnings = asArray(report?.warnings);
    for (const raw of warnings) {
      const text = String(raw || "").trim();
      if (text && /force=true|>50%|drop/i.test(text)) {
        return text;
      }
    }
    return "";
  }

  function updateChrome() {
    updateVersionBadge();
    updateSseChrome();
    updateDirtyIndicators();
    if (W.updateActiveJobBanner) {
      W.updateActiveJobBanner();
    }
  }

  function scheduleRefresh() {
    if (state.refreshTimer) return;
    state.refreshTimer = setTimeout(async () => {
      state.refreshTimer = null;
      await loadSnapshot(true);
    }, 250);
  }

  function normalizeSnapshot(next) {
    next.config = (next.config && typeof next.config === "object") ? next.config : {};
    next.modes = next.modes || { hostsOptimize: false, sniGuard: false, effectiveMode: "disabled" };
    next.rules = asArray(next.rules).map((r) => ({
      ...r,
      domains: asArray(r.domains),
      resolveDomains: asArray(r.resolveDomains),
      staticIPs: asArray(r.staticIPs),
      excludeDomains: asArray(r.excludeDomains),
    }));
    next.groups = asArray(next.groups);
    next.subscriptions = asArray(next.subscriptions);
    next.lastResults = asArray(next.lastResults).map((r) => ({
      ...r,
      cdnProviders: asArray(r.cdnProviders),
      selections: asArray(r.selections),
      candidates: asArray(r.candidates),
    }));
    next.hosts = {
      path: "",
      mode: "ip",
      entryCount: 0,
      writable: false,
      digest: "",
      ...(next.hosts || {}),
      entries: asArray(next.hosts?.entries),
    };
    next.proxy = {
      running: false,
      listen: "",
      httpListen: "",
      forwardListen: "",
      forwardListenError: "",
      forwardConns: 0,
      blockQuic: false,
      quicBlockedCount: 0,
      bytesIn: 0,
      bytesOut: 0,
      sniMode: "auto",
      allowAll: false,
      allowedCount: 0,
      restartRequired: false,
      activeConns: 0,
      httpsRequests: 0,
      httpRequests: 0,
      tunneledConns: 0,
      certCacheSize: 0,
      ...(next.proxy || {}),
      extraPorts: asArray(next.proxy?.extraPorts),
    };
    next.alerts = {
      enabled: false,
      provider: "webhook",
      urlConfigured: false,
      tokenConfigured: false,
      sentCount: 0,
      failedCount: 0,
      ...(next.alerts || {}),
    };
    next.ca = {
      exists: false,
      systemTrusted: false,
      nssTrusted: false,
      certPath: "",
      bundlePath: "",
      firefoxPolicyInstalled: false,
      firefoxPolicyPath: "",
      ...(next.ca || {}),
    };
    if (next.dnsServer) {
      next.dnsServer = {
        running: false,
        enabled: false,
        listen: "",
        queries: 0,
        ruleHits: 0,
        httpsSuppressed: 0,
        autoConfigureSystemDns: false,
        allowPrivateForward: true,
        systemDnsActive: false,
        systemDnsError: "",
        privateForwarded: 0,
        ...(next.dnsServer || {}),
        privateDomains: asArray(next.dnsServer?.privateDomains),
        systemDnsInterfaces: asArray(next.dnsServer?.systemDnsInterfaces),
      };
    }
    next.redirect = {
      supported: false,
      needed: false,
      installed: false,
      targetPort: 443,
      ...(next.redirect || {}),
    };
    next.scheduler = {
      running: false,
      refreshIntervalSec: 1800,
      healthCheckSec: 300,
      refreshOnStartup: false,
      runCount: 0,
      healthCount: 0,
      ...(next.scheduler || {}),
      recentEvents: asArray(next.scheduler?.recentEvents),
    };
    next.cloudflare = {
      enabled: false,
      poolSize: 0,
      ...(next.cloudflare || {}),
      customIps: asArray(next.cloudflare?.customIps),
      sampleIps: asArray(next.cloudflare?.sampleIps),
      providers: asArray(next.cloudflare?.providers).map((p) => ({
        ...p,
        customIps: asArray(p.customIps),
        sampleIps: asArray(p.sampleIps),
      })),
    };
    if (next.ipAutoUpdate) {
      next.ipAutoUpdate.customFeedUrls = asArray(next.ipAutoUpdate.customFeedUrls);
      next.ipAutoUpdate.recentEvents = asArray(next.ipAutoUpdate.recentEvents);
    }
    if (next.speedTestSchedule) {
      next.speedTestSchedule.recentEvents = asArray(next.speedTestSchedule.recentEvents);
    }
    if (next.logging) {
      next.logging.components = asArray(next.logging.components);
    }
    return next;
  }

  async function loadSnapshot(fromBackground = false) {
    const reqSeq = ++state.snapshotReqSeq;
    const reqEpoch = state.sessionEpoch;
    try {
      const next = await api("GET", "/api/v1/snapshot");
      if (!next) return false;
      if (reqEpoch !== state.sessionEpoch || reqSeq < state.snapshotAppliedSeq) {
        return false;
      }
      state.snapshotAppliedSeq = reqSeq;
      normalizeSnapshot(next);

      const nextInstance = next.info?.instanceId || "";
      const instanceChanged = Boolean(state.lastInstanceId && nextInstance && nextInstance !== state.lastInstanceId);
      if (!instanceChanged && W.captureMountedFormDrafts) {
        W.captureMountedFormDrafts();
      }
      if (nextInstance) state.lastInstanceId = nextInstance;
      state.snapshot = next;
      if (instanceChanged) {
        handleInstanceChange(nextInstance, typeof next.eventCursor === "number" ? next.eventCursor : 0);
        connectSSE();
      } else if (typeof next.eventCursor === "number" && (state.lastEventCursor === null || next.eventCursor > state.lastEventCursor)) {
        state.lastEventCursor = next.eventCursor;
      }
      if (!instanceChanged && W.syncSettingsFormDrafts) {
        W.syncSettingsFormDrafts(next);
      }
      if (state.activeView === "home") {
        await loadBackups();
        if (reqEpoch !== state.sessionEpoch || reqSeq < state.snapshotAppliedSeq) {
          return false;
        }
        const hostsDigestChanged = Boolean(next.hosts?.digest && state.hostsRaw?.digest !== next.hosts.digest);
        if (state.homeTab === "editor" && !isUserEditingForm() && !state.hostsRawDirty && !state.hostsRawStale && (!state.hostsRaw || hostsDigestChanged)) {
          try { await loadHostsRaw(); } catch {}
        } else if (state.hostsRaw && hostsDigestChanged && state.hostsRawDirty) {
          state.hostsRawStale = true;
        }
        if (reqEpoch !== state.sessionEpoch || reqSeq < state.snapshotAppliedSeq) {
          return false;
        }
      }
      if (isLogsViewActive() && !state.logsHydrated && !state.logsReplaceReqSeq) {
        try { await hydrateLogs(); } catch {}
        if (reqEpoch !== state.sessionEpoch || reqSeq < state.snapshotAppliedSeq) {
          return false;
        }
      }
      updateChrome();
      if (!(fromBackground && isUserEditingForm()) && W.renderView) {
        W.renderView();
      }
      return true;
    } catch (e) {
      if (reqEpoch !== state.sessionEpoch || reqSeq < state.snapshotAppliedSeq) {
        return false;
      }
      if (!fromBackground) {
        toast(t("toast.actionFailed", { error: e.message }), true);
      }
      return false;
    }
  }

  function handleLogEntry(entry) {
    if (!entry || typeof entry !== "object") return;
    const dup = typeof entry.seq === "number" && entry.seq > 0 && state.logsList.some((x) => x && x.seq === entry.seq);
    if (!dup) {
      state.logsList.push(entry);
      if (state.logsList.length > 1000) state.logsList.splice(0, state.logsList.length - 1000);
    }
    if (isLogsViewActive()) {
      if (W.updateLogsOutput) W.updateLogsOutput();
      else if (W.renderView) W.renderView();
    }
  }

  function scheduleLogSSEReconnect() {
    if (state.logSseReconnectTimer) return;
    if (!isLogsViewActive()) return;
    if (state.webuiCfg.authActive && !isAuthenticated()) return;
    const delay = state.logSseBackoffMs;
    state.logSseBackoffMs = Math.min(state.logSseBackoffMs * 2, 30000);
    state.logSseReconnectTimer = setTimeout(() => {
      state.logSseReconnectTimer = null;
      connectLogSSE();
    }, delay);
  }

  async function connectLogSSE() {
    closeLogSSE();
    if (!isLogsViewActive()) return;
    const seq = ++state.logSseConnSeq;
    let ssePath = "/api/v1/logs/stream";
    if (state.webuiCfg.authActive) {
      if (!isAuthenticated()) return;
      try {
        const ticketRes = await api("POST", "/webui/sse-ticket", {});
        if (seq !== state.logSseConnSeq) return;
        ssePath += `?ticket=${encodeURIComponent(ticketRes.ticket)}`;
      } catch {
        if (seq !== state.logSseConnSeq) return;
        scheduleLogSSEReconnect();
        return;
      }
    }
    if (seq !== state.logSseConnSeq) return;
    const es = new EventSource(routeUrl(ssePath));
    state.logSse = es;
    es.onopen = () => {
      if (seq !== state.logSseConnSeq) { es.close(); return; }
      state.logSseBackoffMs = 1500;
    };
    es.onerror = () => {
      if (seq !== state.logSseConnSeq) { es.close(); return; }
      es.close();
      if (state.logSse === es) state.logSse = null;
      scheduleLogSSEReconnect();
    };
    es.addEventListener("log.entry", (ev) => {
      if (seq !== state.logSseConnSeq) { es.close(); return; }
      try {
        const env = JSON.parse(ev.data);
        if (env && env.payload) handleLogEntry(env.payload);
      } catch {}
    });
  }

  async function connectSSE() {
    closeSSE();
    const seq = ++state.sseConnSeq;
    const cursor = state.lastEventCursor !== null
      ? state.lastEventCursor
      : (typeof state.snapshot?.eventCursor === "number" ? state.snapshot.eventCursor : 0);
    let ssePath = `/api/v1/events?cursor=${encodeURIComponent(String(cursor))}&includeLogs=false`;
    if (state.webuiCfg.authActive) {
      if (!isAuthenticated()) return;
      try {
        const ticketRes = await api("POST", "/webui/sse-ticket", {});
        if (seq !== state.sseConnSeq) return;
        ssePath += `&ticket=${encodeURIComponent(ticketRes.ticket)}`;
      } catch {
        if (seq !== state.sseConnSeq) return;
        updateSseChrome("reconnecting");
        scheduleSSEReconnect();
        return;
      }
    }
    if (seq !== state.sseConnSeq) return;

    const es = new EventSource(routeUrl(ssePath));
    state.sse = es;
    es.onopen = () => {
      if (seq !== state.sseConnSeq) { es.close(); return; }
      state.sseBackoffMs = 1500;
      updateSseChrome("live");
    };
    es.onerror = () => {
      if (seq !== state.sseConnSeq) { es.close(); return; }
      updateSseChrome("reconnecting");
      es.close();
      if (state.sse === es) state.sse = null;
      scheduleSSEReconnect();
    };
    const handle = async (ev) => {
      if (seq !== state.sseConnSeq) { es.close(); return; }
      try {
        const env = JSON.parse(ev.data);
        if (env.instanceId && state.lastInstanceId && env.instanceId !== state.lastInstanceId) {
          handleInstanceChange(env.instanceId, typeof env.seq === "number" ? env.seq : 0);
          await loadSnapshot(true);
          if (seq !== state.sseConnSeq) return;
          connectSSE();
          return;
        }
        if (env.type === "resync_required") {
          state.lastEventCursor = typeof env.seq === "number" ? env.seq : 0;
          state.logsHydrated = false;
          state.logsList = [];
          if (isLogsViewActive()) {
            if (W.updateLogsOutput) W.updateLogsOutput();
            hydrateLogs(undefined, { replace: true }).then(() => {
              if (W.updateLogsOutput) W.updateLogsOutput();
              else if (W.renderView) W.renderView();
            }).catch(() => {});
          } else {
            invalidateLogQueries();
          }
          loadSnapshot(true);
          return;
        }
        if (typeof env.seq === "number" && (state.lastEventCursor === null || env.seq > state.lastEventCursor)) {
          state.lastEventCursor = env.seq;
        }
        if (env.type === "job.started" && env.payload && state.snapshot) {
          state.snapshot.activeJob = env.payload;
          updateChrome();
        }
        if ((env.type === "job.completed" || env.type === "job.failed" || env.type === "job.canceled") && env.payload && state.snapshot) {
          const finishedId = extractJobId(env, env.payload);
          if (!state.snapshot.activeJob || !finishedId || state.snapshot.activeJob.jobId === finishedId) {
            state.snapshot.activeJob = null;
          }
          state.snapshot.lastJob = env.payload;
          updateChrome();
        }
        if (env.type === "job.completed" && env.payload?.kind === "apply" && env.payload?.report) {
          const applyJobId = extractJobId(env, env.payload);
          if (!applyJobId || !state.handledApplyJobIds.has(applyJobId)) {
            if (applyJobId) state.handledApplyJobIds.add(applyJobId);
            await handleHostsApplyOutcome(env.payload.report, { action: "apply" });
            const src = String(env.payload?.source || "").trim();
            const isInteractive = !src || src === "webui";
            const dropWarn = isInteractive ? extractDropProtectionWarning(env.payload.report) : "";
            if (dropWarn && W.openConfirmDialog) {
              W.openConfirmDialog({
                title: t("preview.forceApplyTitle"),
                description: dropWarn,
                confirmLabel: t("preview.forceApply"),
                cancelLabel: t("common.cancel"),
                danger: true,
                onConfirm: async () => {
                  try {
                    await startDirectApply({ fresh: true, force: true });
                    return true;
                  } catch (e) {
                    toast(t("toast.actionFailed", { error: e.message }), true);
                    return false;
                  }
                },
              });
            }
          }
        }
        if (env.type === "job.completed" && env.payload?.kind === "health" && env.payload?.report) {
          state.healthReport = env.payload.report;
        }
        if (env.type === "job.completed" && env.payload?.kind === "resolvers" && Array.isArray(env.payload?.report)) {
          state.resolverBench = env.payload.report;
        }
        if (env.type === "job.failed" && env.payload) {
          const msg = env.payload.error?.message || env.payload.message || "Job failed";
          toast(`${env.payload.kind || "job"}: ${msg}`, true);
        }
        if ((env.type === "job.progress" || env.type === "job.canceling") && env.payload && state.snapshot) {
          state.snapshot.activeJob = env.payload;
          updateChrome();
          return;
        }
        if (env.type === "log.entry" && env.payload) {
          handleLogEntry(env.payload);
          return;
        }
        if (env.type === "logs.cleared") {
          invalidateLogQueries();
          state.logsClearSeq++;
          state.logsList = [];
          state.logsHydrated = true;
          if (isLogsViewActive()) {
            if (W.updateLogsOutput) W.updateLogsOutput();
            else if (W.renderView) W.renderView();
          }
          scheduleRefresh();
          return;
        }
        scheduleRefresh();
      } catch {}
    };
    [
      "job.started", "job.progress", "job.canceling", "job.completed", "job.failed", "job.canceled",
      "rule.probed", "rules.updated", "config.updated", "hosts.applied", "hosts.restored",
      "proxy.started", "proxy.stopped", "ca.updated", "redirect.updated", "cloudflare.updated",
      "dns.updated",
      "scheduler.started", "scheduler.stopped", "scheduler.event",
      "speedtest.event",
      "subscriptions.updated", "subscription.synced",
      "ip_update.started", "ip_update.stopped", "ip_update.event",
      "log.entry", "logs.cleared", "resync_required",
    ].forEach((evType) => {
      es.addEventListener(evType, handle);
    });
    if (isLogsViewActive()) {
      connectLogSSE();
    }
  }

  Object.assign(W, {
    BASE_PATH,
    normalizeBasePath,
    url,
    DEFAULT_WEBUI_CFG,
    MAX_CUSTOM_PRESETS,
    LIMITS,
    VALID_ACCENTS,
    state,
    $,
    t,
    token,
    isAuthenticated,
    icon,
    esc,
    asArray,
    fmtMs,
    fmtSpeed,
    fmtBytes,
    isValidTimestamp,
    formatTimestamp,
    formatShortTime,
    pickEarliestNextTime,
    parseStrictInt,
    parseStrictFloat,
    isValidCustomProviderID,
    isValidPublicIP,
    DEFAULT_CDN_PROVIDERS,
    isValidProviderIP,
    isRoutablePublicIP: isValidPublicIP,
    isValidHostsIP,
    isValidHostsDomain,
    extractHostname,
    normalizeRuleDomainToken,
    isValidExactDomain,
    isValidRuleDomain,
    validateOutboundInterface,
    utf8ByteLength,
    sanitizeCustomPresets,
    loadCustomPresets,
    customPresetsKey,
    loadLegacyPresets: () => loadCustomPresets(LEGACY_PRESETS_KEY),
    saveCustomPresets,
    addCustomPreset,
    deleteCustomPreset,
    isPassthroughMode,
    redactSecretsDeep,
    isValidLoopbackListen,
    isLoopbackPort53,
    isValidPrivateDomainSuffix,
    extractLogFieldEntries,
    formatLogFields,
    mergeLogsEntries,
    downloadFile,
    copyText,
    toast,
    cloneValues,
    valuesEqual,
    diffFields,
    patchDraft,
    isVersionConflictError,
    hasAnyDirtyForm,
    isPageDirty,
    updateDirtyIndicators,
    invalidateLogQueries,
    isUserEditingForm,
    isLogsViewActive,
    closeSSE,
    closeLogSSE,
    connectLogSSE,
    clearSessionState,
    api,
    login,
    exchangeFragmentToken,
    logout,
    listNetworkInterfaces,
    proxyStats,
    resetProxyStats,
    diagnosticsHistory,
    caBundleUrl,
    caFirefoxPolicy,
    applyFirefoxPolicy,
    removeFirefoxPolicy,
    applySystemDNS,
    restoreSystemDNS,
    testAlerts,
    restartWebUI,
    loadWebUIConfig,
    updateVersionBadge,
    updateSseChrome,
    checkForUpdates,
    loadBackups,
    loadHostsRaw,
    classifyApplyOutcome,
    applyHostsRawFeedbackDOM,
    handleHostsApplyOutcome,
    ensureCaTrustedThen,
    startDirectApply,
    stopOptimization,
    fetchLogs,
    hydrateLogs,
    normalizeSnapshot,
    loadSnapshot,
    updateChrome,
    connectSSE,
  });
})();
