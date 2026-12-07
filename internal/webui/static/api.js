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
    hostsRawFeedback: null,
    doctorReport: null,
    logsList: [],
    logsHydrated: false,
    logFilterLevel: "",
    logFilterComponent: "",
    logFilterSearch: "",
    auditList: [],
    resolverBench: [],
    lastEventCursor: null,
    lastInstanceId: "",
    refreshTimer: null,
    sse: null,
    sseReconnectTimer: null,
    sseBackoffMs: 1500,
    sseConnSeq: 0,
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

  function toast(msg, isErr = false) {
    const el = document.createElement("div");
    el.className = "toast" + (isErr ? " err" : "");
    el.textContent = msg;
    $("toastStack").appendChild(el);
    setTimeout(() => el.remove(), 3800);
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
    if (state.viewFormDirty) return true;
    const active = document.activeElement;
    const root = $("viewContainer");
    if (!active || !root || !root.contains(active)) return false;
    return active.tagName === "INPUT" || active.tagName === "TEXTAREA" || active.tagName === "SELECT";
  }

  function closeSSE() {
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
    state.snapshot = null;
    state.backupsList = [];
    state.hostsRaw = null;
    state.hostsRawFeedback = null;
    state.doctorReport = null;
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
      if (!res.ok) throw new Error(parsed?.error?.message || text || `HTTP ${res.status}`);
      return text;
    }
    if (!res.ok) {
      const msg = parsed?.error?.message || text || `HTTP ${res.status}`;
      throw new Error(msg);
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
      if (state.updateInfo?.updateAvailable) {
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
    try {
      const list = await api("GET", "/api/v1/hosts/backups", undefined, { signal });
      state.backupsList = asArray(list);
    } catch {}
  }

  async function loadHostsRaw(signal) {
    const doc = await api("GET", "/api/v1/hosts/raw", undefined, { signal });
    if (doc && typeof doc === "object") {
      state.hostsRaw = doc;
    }
    return state.hostsRaw;
  }

  async function hydrateLogs(signal, opts = {}) {
    if (signal && typeof signal === "object" && "replace" in signal && !("aborted" in signal)) {
      opts = signal;
      signal = undefined;
    }
    const replace = Boolean(opts && opts.replace);
    const limit = replace ? 1000 : 500;
    const fetched = asArray(await api("GET", `/api/v1/logs?limit=${limit}`, undefined, { signal }));
    if (replace) {
      state.logsList = fetched.length > 1000 ? fetched.slice(fetched.length - 1000) : fetched;
    } else {
      state.logsList = mergeLogsEntries(fetched, state.logsList);
    }
    state.logsHydrated = true;
    return state.logsList;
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

  async function loadSnapshot(fromBackground = false) {
    try {
      const next = await api("GET", "/api/v1/snapshot");
      if (!next) return false;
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
      const nextInstance = next.info?.instanceId || "";
      const instanceChanged = Boolean(state.lastInstanceId && nextInstance && nextInstance !== state.lastInstanceId);
      if (nextInstance) state.lastInstanceId = nextInstance;
      state.snapshot = next;
      if (instanceChanged) {
        state.lastEventCursor = typeof next.eventCursor === "number" ? next.eventCursor : 0;
        state.logsList = [];
        state.logsHydrated = false;
        connectSSE();
      } else if (typeof next.eventCursor === "number" && (state.lastEventCursor === null || next.eventCursor > state.lastEventCursor)) {
        state.lastEventCursor = next.eventCursor;
      }
      if (state.activeView === "overview") {
        await loadBackups();
        const hostsDigestChanged = Boolean(next.hosts?.digest && state.hostsRaw?.digest !== next.hosts.digest);
        if (!isUserEditingForm() && (!state.hostsRaw || hostsDigestChanged)) {
          try { await loadHostsRaw(); } catch {}
        }
      }
      if (state.activeView === "logs" && state.logsTab === "live" && !state.logsHydrated) {
        try { await hydrateLogs(); } catch {}
      }
      updateChrome();
      if (!(fromBackground && isUserEditingForm()) && W.renderView) {
        W.renderView();
      }
      return true;
    } catch (e) {
      if (!fromBackground) {
        toast("Snapshot failed: " + e.message, true);
      }
      return false;
    }
  }

  async function connectSSE() {
    closeSSE();
    const seq = ++state.sseConnSeq;
    const cursor = state.lastEventCursor !== null
      ? state.lastEventCursor
      : (typeof state.snapshot?.eventCursor === "number" ? state.snapshot.eventCursor : 0);
    let url = `/api/v1/events?cursor=${encodeURIComponent(String(cursor))}`;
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
          state.lastInstanceId = env.instanceId;
          state.lastEventCursor = typeof env.seq === "number" ? env.seq : 0;
          state.logsList = [];
          state.logsHydrated = false;
          await loadSnapshot(true);
          if (seq !== state.sseConnSeq) return;
          connectSSE();
          return;
        }
        if (env.type === "resync_required") {
          state.lastEventCursor = typeof env.seq === "number" ? env.seq : 0;
          state.logsHydrated = false;
          if (state.activeView === "logs" && state.logsTab === "live") {
            hydrateLogs(undefined, { replace: true }).then(() => {
              if (W.updateLogsOutput) W.updateLogsOutput();
              else if (W.renderView) W.renderView();
            }).catch(() => {});
          } else {
            state.logsList = [];
          }
          loadSnapshot(true);
          return;
        }
        if (typeof env.seq === "number" && (state.lastEventCursor === null || env.seq > state.lastEventCursor)) {
          state.lastEventCursor = env.seq;
        }
        if (env.type === "job.completed" && env.payload?.kind === "preview" && env.payload?.report?.planId) {
          if (W.openPreviewModal) W.openPreviewModal(env.payload.report);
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
          const entry = env.payload;
          const dup = typeof entry.seq === "number" && entry.seq > 0 && state.logsList.some((x) => x && x.seq === entry.seq);
          if (!dup) {
            state.logsList.push(entry);
            if (state.logsList.length > 1000) state.logsList.splice(0, state.logsList.length - 1000);
          }
          if (state.activeView === "logs" && state.logsTab === "live") {
            if (W.updateLogsOutput) W.updateLogsOutput();
            else if (W.renderView) W.renderView();
          }
          return;
        }
        if (env.type === "logs.cleared") {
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
    markDirtyOnInput,
    isUserEditingForm,
    closeSSE,
    clearSessionState,
    api,
    loadWebUIConfig,
    updateVersionBadge,
    checkForUpdates,
    loadBackups,
    loadHostsRaw,
    hydrateLogs,
    loadSnapshot,
    updateChrome,
    connectSSE,
  });
})();
