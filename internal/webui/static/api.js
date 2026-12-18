(() => {
  const I18N = window.NH_I18N;
  const W = (window.NH_WEBUI = window.NH_WEBUI || {});

  // Capture optional ephemeral session token from URL fragment and strip from browser history immediately.
  if (location.hash.includes("token=")) {
    const params = new URLSearchParams(location.hash.slice(1));
    const tok = params.get("token");
    if (tok) {
      sessionStorage.setItem("nh_webui_token", tok);
      history.replaceState(null, "", location.pathname + location.search);
    }
  }

  const DEFAULT_WEBUI_CFG = {
    version: "",
    listen: "127.0.0.1:35567",
    allowLan: false,
    requireAuth: false,
    authActive: false,
    tokenConfigured: false,
    tlsCertFile: "",
    tlsKeyFile: "",
    tlsEnabled: false,
    persistable: false,
    restartRequired: false,
  };

  const state = {
    lang: I18N.normalize(localStorage.getItem("nh_lang") || navigator.language || "en-US"),
    theme: localStorage.getItem("nh_theme") || "auto",
    activeView: "overview",
    logsTab: "live",
    cdnProviderTab: "cloudflare",
    snapshot: null,
    webuiCfg: { ...DEFAULT_WEBUI_CFG },
    backupsList: [],
    hostsRaw: null,
    hostsRawDirty: false,
    hostsRawStale: false,
    hostsRawDraft: null,
    hostsRawFeedback: null,
    doctorReport: null,
    jobsList: [],
    metricsText: null,
    dnsResolveResult: null,
    proxyUpstreams: null,
    proxySniCache: null,
    logsList: [],
    logsHydrated: false,
    logsReqSeq: 0,
    logsReplaceReqSeq: 0,
    logsClearSeq: 0,
    logFilterLevel: "",
    logFilterComponent: "",
    logFilterSearch: "",
    auditList: [],
    resolverBench: [],
    lastEventCursor: null,
    lastInstanceId: "",
    sessionEpoch: 0,
    snapshotReqSeq: 0,
    snapshotAppliedSeq: 0,
    backupsReqSeq: 0,
    previewReqSeq: 0,
    ownedPreviewRequestIds: new Set(),
    ownedPreviewJobIds: new Set(),
    openedPreviewJobIds: new Set(),
    pendingLocalPreviewStarts: 0,
    earlyCompletedPreviewJobs: new Map(),
    handledApplyJobIds: new Set(),
    formDrafts: {},
    refreshTimer: null,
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
  };

  const $ = (id) => document.getElementById(id);
  const t = (key, params) => I18N.t(state.lang, key, params);
  const token = () => sessionStorage.getItem("nh_webui_token") || "";
  const asArray = (v) => (Array.isArray(v) ? v : []);
  const fmtMs = (v) => (typeof v === "number" && Number.isFinite(v) ? v.toFixed(1) + " ms" : "-");
  const fmtSpeed = (v) => (typeof v === "number" && Number.isFinite(v) && v > 0 ? v.toFixed(1) + " KB/s" : "-");
  const fmtBytes = (v) => {
    const n = Number(v);
    if (!Number.isFinite(n) || n < 0) return "0 B";
    if (n < 1024) return `${Math.round(n)} B`;
    if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`;
    if (n < 1024 * 1024 * 1024) return `${(n / (1024 * 1024)).toFixed(1)} MB`;
    return `${(n / (1024 * 1024 * 1024)).toFixed(2)} GB`;
  };

  function formatLogFields(fields) {
    if (!fields || typeof fields !== "object" || Array.isArray(fields)) return "";
    const keys = Object.keys(fields).sort();
    if (keys.length === 0) return "";
    return keys.map((k) => {
      const v = fields[k];
      let vs;
      if (v === null || v === undefined) {
        vs = "null";
      } else if (typeof v === "string") {
        vs = v === "" || /[\s"=]/.test(v) ? JSON.stringify(v) : v;
      } else if (typeof v === "object") {
        try { vs = JSON.stringify(v); } catch { vs = String(v); }
      } else {
        vs = String(v);
      }
      return `${k}=${vs}`;
    }).join(" ");
  }

  function esc(s) {
    return String(s ?? "").replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]));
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

  function toast(msg, level = false) {
    const el = document.createElement("div");
    let cls = "toast";
    if (level === true || level === "err" || level === "error") {
      cls += " err";
    } else if (level === "warn") {
      cls += " warn";
    }
    el.className = cls;
    el.textContent = msg;
    $("toastStack").appendChild(el);
    setTimeout(() => el.remove(), 3800);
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

  function isVersionConflictError(err) {
    if (!err) return false;
    if (err.code === "VERSION_CONFLICT") return true;
    if (err.status === 409 && (!err.code || err.code === "CONFLICT")) return true;
    return false;
  }

  function hasAnyDirtyForm() {
    return Object.values(state.formDrafts || {}).some((d) => Boolean(d && d.dirty));
  }

  function resetPreviewOwnership() {
    state.ownedPreviewRequestIds = new Set();
    state.ownedPreviewJobIds = new Set();
    state.openedPreviewJobIds = new Set();
    state.pendingLocalPreviewStarts = 0;
    state.earlyCompletedPreviewJobs = new Map();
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
    resetPreviewOwnership();
    state.formDrafts = {};
  }

  function markDirtyOnInput(ids) {
    ids.forEach((id) => {
      const el = $(id);
      if (!el) return;
      el.addEventListener("input", () => { state.viewFormDirty = true; });
      el.addEventListener("change", () => { state.viewFormDirty = true; });
    });
  }

  function isUserEditingForm() {
    if (state.viewFormDirty || state.hostsRawDirty || state.hostsRawStale || hasAnyDirtyForm()) return true;
    const active = document.activeElement;
    const root = $("viewContainer");
    if (!active || !root || !root.contains(active)) return false;
    return active.tagName === "INPUT" || active.tagName === "TEXTAREA" || active.tagName === "SELECT";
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
    state.jobsList = [];
    state.metricsText = null;
    state.dnsResolveResult = null;
    state.proxyUpstreams = null;
    state.proxySniCache = null;
    state.logsList = [];
    state.logsHydrated = false;
    state.logFilterLevel = "";
    state.logFilterComponent = "";
    state.logFilterSearch = "";
    state.auditList = [];
    state.resolverBench = [];
    state.lastEventCursor = null;
    state.lastInstanceId = "";
    state.viewFormDirty = false;
    state.formDrafts = {};
    resetPreviewOwnership();
    state.updateInfo = null;
    state.updateChecking = false;
    state.webuiCfg = {
      ...DEFAULT_WEBUI_CFG,
      authActive: preserveAuthActive ? true : state.webuiCfg.authActive,
      requireAuth: preserveAuthActive ? true : state.webuiCfg.requireAuth,
    };
    $("coreVersion").textContent = "Disconnected";
    $("modeBadge").textContent = "MODE: --";
    $("hostsBadge").textContent = "HOSTS: --";
    $("hostsBadge").className = "badge";
    $("jobBanner").classList.add("hidden");
    $("sseBadge").textContent = t("sse_connecting");
    updateVersionBadge();
    if (W.renderView) W.renderView();
  }

  function scheduleSSEReconnect() {
    if (state.sseReconnectTimer) return;
    if (state.webuiCfg.authActive && !token()) return;
    const delay = state.sseBackoffMs;
    state.sseBackoffMs = Math.min(state.sseBackoffMs * 2, 30000);
    state.sseReconnectTimer = setTimeout(() => {
      state.sseReconnectTimer = null;
      connectSSE();
    }, delay);
  }

  async function api(method, path, body, opts = {}) {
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
    const res = await fetch(path, {
      method,
      headers,
      body: body !== undefined ? JSON.stringify(body) : undefined,
      signal: opts.signal,
    });
    const text = await res.text();
    let parsed = null;
    try { parsed = text ? JSON.parse(text) : null; } catch {}
    // Only trigger WebUI authentication lockout on genuine WebUI-originated 401 responses.
    if (res.status === 401 && parsed?.error?.code === "WEBUI_UNAUTHORIZED") {
      sessionStorage.removeItem("nh_webui_token");
      clearSessionState(true);
      if (W.openAuthModal) W.openAuthModal();
    }
    if (opts.rawText) {
      if (!res.ok) {
        const err = new Error(parsed?.error?.message || text || `HTTP ${res.status}`);
        err.status = res.status;
        err.code = parsed?.error?.code || "";
        err.details = parsed?.error?.details || null;
        err.retryable = Boolean(parsed?.error?.retryable);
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
      err.retryable = Boolean(parsed?.error?.retryable);
      throw err;
    }
    return parsed;
  }

  function updateVersionBadge() {
    const verEl = $("tuiVersion");
    const ver = state.webuiCfg?.version || state.updateInfo?.currentVersion || "";
    if (verEl) {
      verEl.textContent = ver ? (ver.startsWith("v") ? ver : `v${ver}`) : "—";
    }
    const dot = $("updateAvailableDot");
    if (dot) {
      if (state.updateInfo?.updateAvailable || state.updateInfo?.core?.updateAvailable) {
        dot.classList.remove("hidden");
      } else {
        dot.classList.add("hidden");
      }
    }
    const btn = $("btnCheckUpdate");
    if (btn) {
      btn.disabled = Boolean(state.updateChecking);
      if (state.updateChecking) {
        btn.classList.add("is-checking");
      } else {
        btn.classList.remove("is-checking");
      }
    }
  }

  async function checkForUpdates(opts = {}) {
    if (state.updateChecking) return state.updateInfo;
    if (state.webuiCfg.authActive && !token()) return null;
    state.updateChecking = true;
    updateVersionBadge();
    try {
      const url = opts.refresh ? "/webui/update/check?refresh=1" : "/webui/update/check";
      const info = await api("GET", url, undefined, { signal: opts.signal });
      if (info && typeof info === "object") {
        state.updateInfo = info;
      }
      return state.updateInfo;
    } catch (e) {
      if (!opts.silent) throw e;
      return null;
    } finally {
      state.updateChecking = false;
      updateVersionBadge();
    }
  }

  async function loadWebUIConfig(signal) {
    try {
      const cfg = await api("GET", "/webui/config", undefined, { signal });
      if (cfg) {
        state.webuiCfg = { ...DEFAULT_WEBUI_CFG, ...cfg };
        updateVersionBadge();
      }
    } catch {}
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
      fb.className = "badge inline-feedback hidden";
      return;
    }
    const lvl = feedback.level || (feedback.isErr ? "fail" : "ok");
    fb.textContent = feedback.msg;
    fb.className = "badge inline-feedback " + lvl;
  }

  async function handleHostsApplyOutcome(out, opts = {}) {
    const action = opts.action || out?.action || "apply";
    const outcome = classifyApplyOutcome(out);
    const detailText = outcome.details.join("; ");

    if (!outcome.committed) {
      const failMsg = detailText
        ? t("hosts_write_failed_detail", { detail: detailText })
        : t("hosts_write_failed");
      if (action === "manual") {
        applyHostsRawFeedbackDOM({ msg: failMsg, level: "fail", isErr: true });
      }
      toast(failMsg, true);
      return { outcome, reloadError: null };
    }

    const shouldReloadRaw = action === "manual" || state.activeView === "overview" || state.hostsRaw !== null;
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
    }

    if (reloadError) {
      const reloadMsg = outcome.partial
        ? t("hosts_committed_warn_reload_failed", { detail: detailText || t("hosts_partial_generic"), error: reloadError.message })
        : t("hosts_committed_reload_failed", { error: reloadError.message });
      applyHostsRawFeedbackDOM({ msg: reloadMsg, level: "fail", isErr: true });
      toast(reloadMsg, true);
      if (state.activeView === "overview" && W.renderView) {
        W.renderView();
      }
      return { outcome, reloadError };
    }

    if (hasUnsavedManualDraft) {
      applyHostsRawFeedbackDOM({ msg: t("hosts_raw_stale_reload_required"), level: "warn", isErr: false });
      if (state.activeView === "overview" && W.renderView) {
        W.renderView();
      }
    }

    if (outcome.partial) {
      const detail = detailText || t("hosts_partial_generic");
      let warnMsg;
      if (action === "manual") {
        warnMsg = t("toast_hosts_raw_saved_warn", { detail });
      } else if (action === "restore" || action === "backup_restore") {
        warnMsg = t("toast_hosts_restored_warn", { detail });
      } else {
        warnMsg = t("toast_hosts_committed_warn", { detail });
      }
      if (shouldReloadRaw && !hasUnsavedManualDraft) {
        applyHostsRawFeedbackDOM({ msg: warnMsg, level: "warn", isErr: false });
      }
      toast(warnMsg, "warn");
      return { outcome, reloadError: null };
    }

    const flushStatus = out?.flush?.status || "ok";
    let okMsg;
    if (action === "manual") {
      okMsg = t("toast_hosts_raw_saved");
    } else if (action === "backup_restore") {
      okMsg = t("toast_backup_restored");
    } else if (action === "restore") {
      okMsg = t("toast_hosts_restored_ok", { flush: flushStatus });
    } else {
      okMsg = t("toast_hosts_committed_ok", { count: out?.entryCount ?? 0, flush: flushStatus });
    }
    if (action === "manual") {
      applyHostsRawFeedbackDOM({ msg: okMsg, level: "ok", isErr: false });
    } else if (shouldReloadRaw && !hasUnsavedManualDraft) {
      applyHostsRawFeedbackDOM(null);
    }
    toast(okMsg);
    return { outcome, reloadError: null };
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
    // Never let a non-replacing full hydration supersede an active replace: true resync fetch.
    if (!replace && afterSeq === 0 && state.logsReplaceReqSeq > 0 && state.logsReplaceReqSeq === state.logsReqSeq) {
      return state.logsList;
    }
    const limit = typeof opts?.limit === "number" && opts.limit > 0
      ? opts.limit
      : (replace ? 1000 : 500);
    const params = new URLSearchParams();
    params.set("limit", String(limit));
    if (afterSeq > 0) {
      params.set("sinceSeq", String(afterSeq));
    }
    const reqSeq = ++state.logsReqSeq;
    const reqEpoch = state.sessionEpoch;
    if (replace) {
      state.logsReplaceReqSeq = reqSeq;
    }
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

  function generatePreviewRequestId() {
    state.previewReqSeq = (state.previewReqSeq || 0) + 1;
    let rand = "";
    if (typeof crypto !== "undefined" && typeof crypto.randomUUID === "function") {
      rand = crypto.randomUUID();
    } else {
      rand = Math.random().toString(36).slice(2, 10);
    }
    return `webui-preview-${Date.now()}-${state.previewReqSeq}-${rand}`;
  }

  function openOwnedPreviewOnce(jobId, requestId, report) {
    if (!report || !report.planId) return false;
    const dedupKey = jobId || requestId || report.planId;
    if ((jobId && state.openedPreviewJobIds.has(jobId)) ||
        (requestId && state.openedPreviewJobIds.has(requestId)) ||
        (dedupKey && state.openedPreviewJobIds.has(dedupKey))) {
      return false;
    }
    if (jobId) {
      state.ownedPreviewJobIds.delete(jobId);
      state.openedPreviewJobIds.add(jobId);
    }
    if (requestId) {
      state.ownedPreviewRequestIds.delete(requestId);
      state.openedPreviewJobIds.add(requestId);
    }
    if (dedupKey) {
      state.openedPreviewJobIds.add(dedupKey);
    }
    if (W.openPreviewModal) {
      W.openPreviewModal(report);
      return true;
    }
    return false;
  }

  async function startPreviewJob(opts = {}) {
    const requestId = generatePreviewRequestId();
    const startEpoch = state.sessionEpoch;
    const startInstance = state.lastInstanceId;
    state.ownedPreviewRequestIds.add(requestId);
    state.pendingLocalPreviewStarts++;
    try {
      const job = await api("POST", "/api/v1/apply/previews", {
        source: "webui",
        requestId,
        fresh: Boolean(opts.fresh),
        withSpeed: Boolean(opts.withSpeed),
      });
      if (startEpoch !== state.sessionEpoch || (startInstance && state.lastInstanceId && startInstance !== state.lastInstanceId)) {
        return job;
      }
      const jobId = String(job?.jobId || job?.id || "").trim();
      if (jobId && !state.openedPreviewJobIds.has(jobId)) {
        state.ownedPreviewJobIds.add(jobId);
        const early = state.earlyCompletedPreviewJobs.get(jobId);
        if (early) {
          state.earlyCompletedPreviewJobs.delete(jobId);
          openOwnedPreviewOnce(jobId, early.requestId || requestId, early.report);
        }
      }
      return job;
    } catch (e) {
      state.ownedPreviewRequestIds.delete(requestId);
      throw e;
    } finally {
      state.pendingLocalPreviewStarts = Math.max(0, state.pendingLocalPreviewStarts - 1);
      if (state.pendingLocalPreviewStarts === 0 && state.earlyCompletedPreviewJobs.size > 0) {
        state.earlyCompletedPreviewJobs.clear();
      }
    }
  }

  function updateChrome() {
    const snapshot = state.snapshot;
    if (!snapshot) return;
    $("coreVersion").textContent = `Core ${snapshot.info.version} (${snapshot.info.os}/${snapshot.info.arch})`;
    const eff = snapshot.modes?.effectiveMode || snapshot.hosts.mode;
    const modeLabels = {
      hosts_optimize: t("mode_hosts_optimize"),
      sni_guard: t("mode_sni_guard"),
      combined: t("mode_combined"),
      disabled: t("mode_disabled"),
    };
    $("modeBadge").textContent = `MODE: ${modeLabels[eff] || String(eff || "").toUpperCase()}`;
    const hb = $("hostsBadge");
    hb.textContent = `HOSTS: ${snapshot.hosts.entryCount} (${snapshot.hosts.writable ? t("status_writable") : t("status_readonly")})`;
    hb.className = "badge " + (snapshot.hosts.writable ? "ok" : "warn");

    const job = snapshot.activeJob;
    const banner = $("jobBanner");
    if (job && (job.status === "running" || job.status === "canceling")) {
      banner.classList.remove("hidden");
      $("jobTitle").textContent = `${String(job.kind || "").toUpperCase()} (${job.status})`;
      $("jobMessage").textContent = `${job.message || job.phase || ""} ${job.total ? `(${job.done}/${job.total})` : ""}`;
      const pct = job.total > 0 ? Math.max(8, Math.round((job.done / job.total) * 100)) : 35;
      $("jobBar").style.width = pct + "%";
    } else {
      banner.classList.add("hidden");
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
    next.rules = asArray(next.rules);
    next.groups = asArray(next.groups);
    next.subscriptions = asArray(next.subscriptions);
    next.lastResults = asArray(next.lastResults);
    if (next.hosts) next.hosts.entries = asArray(next.hosts.entries);
    if (next.cloudflare) {
      next.cloudflare.customIps = asArray(next.cloudflare.customIps);
      next.cloudflare.providers = asArray(next.cloudflare.providers);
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
      if (state.activeView === "overview") {
        await loadBackups();
        if (reqEpoch !== state.sessionEpoch || reqSeq < state.snapshotAppliedSeq) {
          return false;
        }
        const hostsDigestChanged = Boolean(next.hosts?.digest && state.hostsRaw?.digest !== next.hosts.digest);
        if (!isUserEditingForm() && !state.hostsRawDirty && !state.hostsRawStale && (!state.hostsRaw || hostsDigestChanged)) {
          try { await loadHostsRaw(); } catch {}
        }
        if (reqEpoch !== state.sessionEpoch || reqSeq < state.snapshotAppliedSeq) {
          return false;
        }
      }
      if (state.activeView === "logs" && state.logsTab === "live" && !state.logsHydrated && !state.logsReplaceReqSeq) {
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
        toast("Snapshot failed: " + e.message, true);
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
    if (state.activeView === "logs" && state.logsTab === "live") {
      if (W.updateLogsOutput) W.updateLogsOutput();
      else if (W.renderView) W.renderView();
    }
  }

  function scheduleLogSSEReconnect() {
    if (state.logSseReconnectTimer) return;
    if (state.activeView !== "logs" || state.logsTab !== "live") return;
    if (state.webuiCfg.authActive && !token()) return;
    const delay = state.logSseBackoffMs;
    state.logSseBackoffMs = Math.min(state.logSseBackoffMs * 2, 30000);
    state.logSseReconnectTimer = setTimeout(() => {
      state.logSseReconnectTimer = null;
      connectLogSSE();
    }, delay);
  }

  async function connectLogSSE() {
    closeLogSSE();
    if (state.activeView !== "logs" || state.logsTab !== "live") return;
    const seq = ++state.logSseConnSeq;
    let url = "/api/v1/logs/stream";
    if (state.webuiCfg.authActive) {
      if (!token()) return;
      try {
        const ticketRes = await api("POST", "/webui/sse-ticket", {});
        if (seq !== state.logSseConnSeq) return;
        url += `?ticket=${encodeURIComponent(ticketRes.ticket)}`;
      } catch {
        if (seq !== state.logSseConnSeq) return;
        scheduleLogSSEReconnect();
        return;
      }
    }
    if (seq !== state.logSseConnSeq) return;
    const es = new EventSource(url);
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
    let url = `/api/v1/events?cursor=${encodeURIComponent(String(cursor))}&includeLogs=false`;
    if (state.webuiCfg.authActive) {
      if (!token()) return;
      try {
        const ticketRes = await api("POST", "/webui/sse-ticket", {});
        if (seq !== state.sseConnSeq) return;
        url += `&ticket=${encodeURIComponent(ticketRes.ticket)}`;
      } catch {
        if (seq !== state.sseConnSeq) return;
        $("sseBadge").textContent = t("sse_reconnecting");
        scheduleSSEReconnect();
        return;
      }
    }
    if (seq !== state.sseConnSeq) return;

    const es = new EventSource(url);
    state.sse = es;
    es.onopen = () => {
      if (seq !== state.sseConnSeq) { es.close(); return; }
      state.sseBackoffMs = 1500;
      $("sseBadge").textContent = t("sse_live");
    };
    es.onerror = () => {
      if (seq !== state.sseConnSeq) { es.close(); return; }
      $("sseBadge").textContent = t("sse_reconnecting");
      es.close();
      if (state.sse === es) {
        state.sse = null;
      }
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
          // Clear stale/cleared logs immediately so concurrent non-replacing hydration cannot resurrect them.
          state.logsList = [];
          if (state.activeView === "logs" && state.logsTab === "live") {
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
        if (env.type === "job.completed" && env.payload?.kind === "preview" && env.payload?.report?.planId) {
          const jobId = extractJobId(env, env.payload);
          const requestId = String(env.payload?.requestId || "").trim();
          const alreadyOpened = (jobId && state.openedPreviewJobIds.has(jobId)) || (requestId && state.openedPreviewJobIds.has(requestId));
          if (!alreadyOpened) {
            const ownedByJobId = Boolean(jobId && state.ownedPreviewJobIds.has(jobId));
            const ownedByReqId = Boolean(requestId && state.ownedPreviewRequestIds.has(requestId));
            if (ownedByJobId || ownedByReqId) {
              openOwnedPreviewOnce(jobId, requestId, env.payload.report);
            } else if (state.pendingLocalPreviewStarts > 0 && env.payload?.source === "webui" && jobId) {
              state.earlyCompletedPreviewJobs.set(jobId, {
                jobId,
                requestId,
                report: env.payload.report,
              });
            }
          }
        }
        if (env.type === "job.completed" && env.payload?.kind === "apply" && env.payload?.report) {
          const applyJobId = extractJobId(env, env.payload);
          if (!applyJobId || !state.handledApplyJobIds.has(applyJobId)) {
            if (applyJobId) state.handledApplyJobIds.add(applyJobId);
            await handleHostsApplyOutcome(env.payload.report, { action: "apply" });
          }
        }
        if (env.type === "job.completed" && env.payload?.kind === "health" && env.payload?.source === "webui" && env.payload?.report) {
          if (W.openHealthModal) W.openHealthModal(env.payload.report);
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
          if (state.activeView === "logs" && state.logsTab === "live") {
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
      "scheduler.started", "scheduler.stopped", "scheduler.event",
      "speedtest.event",
      "subscriptions.updated", "subscription.synced",
      "ip_update.started", "ip_update.stopped", "ip_update.event",
      "log.entry", "logs.cleared", "resync_required",
    ].forEach((evType) => {
      es.addEventListener(evType, handle);
    });
    if (state.activeView === "logs" && state.logsTab === "live") {
      connectLogSSE();
    }
  }

  Object.assign(W, {
    DEFAULT_WEBUI_CFG,
    state,
    $,
    t,
    token,
    asArray,
    fmtMs,
    fmtSpeed,
    fmtBytes,
    formatLogFields,
    esc,
    isValidTimestamp,
    formatTimestamp,
    isValidHostsIP,
    isValidHostsDomain,
    mergeLogsEntries,
    downloadFile,
    toast,
    cloneValues,
    valuesEqual,
    diffFields,
    isVersionConflictError,
    hasAnyDirtyForm,
    invalidateLogQueries,
    markDirtyOnInput,
    isUserEditingForm,
    closeSSE,
    closeLogSSE,
    connectLogSSE,
    clearSessionState,
    api,
    loadWebUIConfig,
    updateVersionBadge,
    checkForUpdates,
    loadBackups,
    loadHostsRaw,
    classifyApplyOutcome,
    applyHostsRawFeedbackDOM,
    handleHostsApplyOutcome,
    fetchLogs,
    hydrateLogs,
    startPreviewJob,
    normalizeSnapshot,
    loadSnapshot,
    updateChrome,
    connectSSE,
  });
})();
