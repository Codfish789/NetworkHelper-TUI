(() => {
  const W = window.NH_WEBUI;
  const { DEFAULT_WEBUI_CFG, state, $, t, token, esc, isValidTimestamp, formatTimestamp, downloadFile, asArray, fmtSpeed, fmtBytes, formatLogFields, toast, cloneValues, valuesEqual, diffFields, isVersionConflictError, hasAnyDirtyForm, invalidateLogQueries, api, fetchLogs, hydrateLogs, normalizeSnapshot, loadSnapshot, updateChrome, clearSessionState, markDirtyOnInput } = W;

  const CDN_PROVIDERS = [
    { id: "cloudflare", name: "Cloudflare", placeholder: "e.g. 104.16.0.1, 172.64.0.1" },
    { id: "fastly", name: "Fastly", placeholder: "e.g. 151.101.1.69, 199.232.69.194" },
    { id: "cloudfront", name: "AWS CloudFront", placeholder: "e.g. 13.224.2.1, 18.64.1.1" },
    { id: "akamai", name: "Akamai", placeholder: "e.g. 23.32.0.1, 104.64.0.1" },
    { id: "gcore", name: "Gcore", placeholder: "e.g. 92.223.97.1, 5.188.184.1" },
    { id: "bunny", name: "Bunny CDN", placeholder: "e.g. 185.152.64.1, 185.172.148.1" },
  ];

  function renderProxyView(root) {
    const snapshot = state.snapshot;
    const p = snapshot.proxy;
    const ca = snapshot.ca;
    const redir = snapshot.redirect || { supported: false, installed: false };
    const cf = snapshot.cloudflare || { enabled: false, poolSize: 0, customIps: [], providers: [] };
    const caExp = isValidTimestamp(ca.notAfter) ? ` · ${t("ca_expires", { date: String(ca.notAfter).slice(0, 10) })}` : "";
    const curSni = snapshot.config?.proxy?.sniMode || p.sniMode || "auto";
    const stopLocked = Boolean(snapshot.modes?.sniGuard && p.running);

    const providerMap = new Map(asArray(cf.providers).map((item) => [String(item.id || "").toLowerCase(), item]));
    const cfgCdnMap = (snapshot.config?.probe?.cdnCustomIPs && typeof snapshot.config.probe.cdnCustomIPs === "object")
      ? snapshot.config.probe.cdnCustomIPs
      : {};
    const activeProviderId = CDN_PROVIDERS.some((item) => item.id === state.cdnProviderTab)
      ? state.cdnProviderTab
      : "cloudflare";
    const activeMeta = CDN_PROVIDERS.find((item) => item.id === activeProviderId) || CDN_PROVIDERS[0];
    const providerCustomIPs = (provId) => {
      const st = providerMap.get(provId);
      if (st && Array.isArray(st.customIps)) return st.customIps;
      if (provId === "cloudflare") return asArray(cf.customIps);
      return asArray(cfgCdnMap[provId]);
    };
    const activeStatus = providerMap.get(activeProviderId);
    const activePoolSize = activeStatus
      ? (activeStatus.poolSize || 0)
      : (activeProviderId === "cloudflare" ? (cf.poolSize || 0) : 0);
    const activeOrigin = activeStatus?.origin || (activeProviderId === "cloudflare" ? cf.origin : "") || "builtin";
    const activeSource = activeStatus?.source || (activeProviderId === "cloudflare" ? cf.source : "") || "";
    const activeUpdatedAt = activeStatus?.updatedAt || (activeProviderId === "cloudflare" ? cf.updatedAt : "");
    const activeLastError = activeStatus?.lastError || (activeProviderId === "cloudflare" ? cf.lastError : "") || "";
    const originCls = activeOrigin === "remote" ? "ok" : activeOrigin === "cache" ? "warn" : "";
    const activeCustomIPs = providerCustomIPs(activeProviderId);
    const cdnTabsHtml = CDN_PROVIDERS.map((prov) => {
      const count = providerCustomIPs(prov.id).length;
      const isActive = prov.id === activeProviderId;
      return `<button class="btn btn-sm ${isActive ? "btn-primary" : ""}" role="tab" aria-selected="${isActive ? "true" : "false"}" data-cdn-tab="${esc(prov.id)}">${esc(prov.name)}${count ? ` (${esc(count)})` : ""}</button>`;
    }).join("");

    const upstreamEntries = state.proxyUpstreams && typeof state.proxyUpstreams === "object"
      ? Object.entries(state.proxyUpstreams).sort((a, b) => a[0].localeCompare(b[0]))
      : [];
    const upstreamRows = upstreamEntries.map(([host, ips]) => `<tr><td><code>${esc(host)}</code></td><td><code>${esc(asArray(ips).join(", "))}</code></td></tr>`).join("");
    const sniCacheRows = asArray(state.proxySniCache).map((e) => `<tr><td><code>${esc(e.host)}</code></td><td><span class="badge">${esc(e.mode)}</span></td><td>${esc(isValidTimestamp(e.expiresAt) ? formatTimestamp(e.expiresAt) : "-")}</td></tr>`).join("");
    const caPathHint = ca.certPath || "networkhelper-root-ca.pem";

    root.innerHTML = `
      <div class="grid-kpi">
        <div class="card">
          <h3>${esc(t("proxy_title"))}</h3>
          <p style="margin:8px 0;color:var(--muted)">${esc(t("th_status"))}: <strong>${esc(p.running ? t("status_running") : t("status_stopped"))}</strong> · <code>${esc(p.listen)}</code> · SNI: <strong>${esc(curSni)}</strong></p>
          <p style="margin-bottom:10px;color:var(--muted)">HTTPS: ${esc(p.httpsRequests)} · Tunneled: ${esc(p.tunneledConns)} · Cert LRU: ${esc(p.certCacheSize)}</p>
          ${p.httpListenError ? `<div class="badge fail" id="proxyHttpListenError" style="display:block;margin-bottom:10px;border-radius:8px;padding:8px">HTTP listen error: ${esc(p.httpListenError)}</div>` : ""}
          ${p.lastError ? `<div class="badge fail" style="display:block;margin-bottom:10px;border-radius:8px;padding:8px">${esc(p.lastError)}</div>` : ""}
          ${p.restartRequired ? `<div class="badge warn" style="display:block;margin-bottom:10px;border-radius:8px;padding:8px">${esc(t("proxy_restart_required"))}</div>` : ""}
          <div class="toolbar" style="margin-bottom:10px">
            <label style="display:flex;align-items:center;gap:6px;font-size:12px;color:var(--muted)">
              <span>${esc(t("proxy_sni_mode"))}:</span>
              <select id="selProxySniMode" aria-label="${esc(t("proxy_sni_mode"))}">
                <option value="auto" ${curSni === "auto" ? "selected" : ""}>auto</option>
                <option value="real" ${curSni === "real" ? "selected" : ""}>real</option>
                <option value="random" ${curSni === "random" ? "selected" : ""}>random</option>
                <option value="empty" ${curSni === "empty" ? "selected" : ""}>empty</option>
                <option value="fragment" ${curSni === "fragment" ? "selected" : ""}>fragment</option>
              </select>
            </label>
            <button class="btn btn-sm" id="btnSaveSniMode">${esc(t("proxy_sni_save"))}</button>
          </div>
          <div class="toolbar" style="margin-bottom:${stopLocked ? "8px" : "0"}">
            <button class="btn btn-primary" id="pStart">${esc(t("proxy_start"))}</button>
            <button class="btn btn-danger" id="pStop" ${stopLocked ? `disabled title="${esc(t("proxy_stop_locked_hint"))}"` : ""}>${esc(t("proxy_stop"))}</button>
            <button class="btn" id="pRestart">${esc(t("proxy_restart"))}</button>
          </div>
          ${stopLocked ? `<div style="font-size:12px;color:var(--warn)" id="pStopLockedHint">${esc(t("proxy_stop_locked_hint"))}</div>` : ""}
        </div>
        <div class="card">
          <h3>${esc(t("ca_title"))}</h3>
          <p style="margin:8px 0;color:var(--muted)">Exists: <strong>${esc(ca.exists)}</strong> · Trusted: <strong>${esc(ca.systemTrusted)}</strong>${esc(caExp)}</p>
          <p style="margin-bottom:12px;color:var(--muted);font-size:12px">${esc(ca.systemTrustDetail || ca.error || ca.certPath)}</p>
          <div class="toolbar" style="flex-wrap:wrap;gap:8px;margin-bottom:10px">
            <button class="btn" id="caInit">${esc(t("ca_init"))}</button>
            <button class="btn btn-primary" id="caInstall">${esc(t("ca_install"))}</button>
            <button class="btn" id="caDownload">${esc(t("ca_download"))}</button>
            <button class="btn" id="caRotate">${esc(t("ca_rotate"))}</button>
            <button class="btn btn-danger" id="caRemove">${esc(t("ca_remove"))}</button>
          </div>
          <div style="font-size:11.5px;color:var(--muted);line-height:1.6" id="caTrustHints">
            <div style="font-weight:600;margin-bottom:4px">${esc(t("ca_trust_hints_title"))}</div>
            <div>Python: <code>REQUESTS_CA_BUNDLE=${esc(caPathHint)}</code></div>
            <div>Node.js: <code>NODE_EXTRA_CA_CERTS=${esc(caPathHint)}</code></div>
            <div>Git: <code>git config --global http.sslCAInfo ${esc(caPathHint)}</code></div>
            <div>Firefox: <code>about:config</code> -> <code>security.enterprise_roots.enabled=true</code> (<code>ImportEnterpriseRoots</code>)</div>
          </div>
        </div>
        <div class="card">
          <h3 id="cdnProviderHeading">${esc(t("cdn_provider_heading", { provider: activeMeta.name }))}</h3>
          <div class="toolbar" style="gap:6px;margin:8px 0 10px" role="tablist" aria-label="${esc(t("cdn_tabs_label"))}">${cdnTabsHtml}</div>
          <p style="margin:0 0 6px;color:var(--muted);display:flex;align-items:center;gap:8px;flex-wrap:wrap">
            <span>Pool: <strong>${esc(activePoolSize)}</strong></span>
            <span class="badge ${originCls}" id="cdnOriginBadge">${esc(activeOrigin)}</span>
            ${isValidTimestamp(activeUpdatedAt) ? `<span style="font-size:12px" id="cdnUpdatedAt">${esc(t("cdn_updated_label"))}: ${esc(formatTimestamp(activeUpdatedAt))}</span>` : ""}
          </p>
          <p style="margin:0 0 8px;color:var(--muted);font-size:12px;word-break:break-all">${esc(t("cdn_source_label"))}: <code id="cdnSourceUrl">${esc(activeSource || t("cdn_origin_builtin"))}</code></p>
          ${activeLastError ? `<p style="margin-bottom:10px;color:var(--danger);font-size:12px" id="cdnLastError">${esc(activeLastError)}</p>` : ""}
          <label style="display:flex;flex-direction:column;gap:4px;margin-bottom:10px">
            <span style="font-size:12px;color:var(--muted)">${esc(t("cdn_custom_ips_label", { provider: activeMeta.name }))}</span>
            <input id="cfCustomIPs" value="${esc(activeCustomIPs.join(", "))}" placeholder="${esc(activeMeta.placeholder)}" />
          </label>
          <div class="toolbar" style="margin-bottom:0">
            <button class="btn" id="cfSaveIPs">${esc(t("cf_custom_ips_save"))}</button>
            <button class="btn" id="cfRefreshProvider">${esc(t("cdn_refresh_provider", { provider: activeMeta.name }))}</button>
            <button class="btn btn-primary" id="cfRefresh">${esc(t("cdn_refresh_all"))}</button>
          </div>
        </div>
        ${redir.supported ? `
        <div class="card">
          <h3>${esc(t("redirect_title"))}</h3>
          <p style="margin:8px 0;color:var(--muted)">Installed: <strong>${esc(redir.installed)}</strong> · <code>${esc(redir.loopbackIP || "127.0.0.1")}:443 -> ${esc(redir.targetPort || 0)}</code></p>
          <p style="margin-bottom:12px;color:var(--muted);font-size:12px">${esc(redir.detail || redir.command || "-")}</p>
          <div class="toolbar" style="margin-bottom:0">
            <button class="btn btn-primary" id="redirInstall">${esc(t("redirect_install"))}</button>
            <button class="btn btn-danger" id="redirRemove">${esc(t("redirect_remove"))}</button>
          </div>
        </div>` : ""}
      </div>
      <div class="card" style="margin-top:14px">
        <div style="display:flex;justify-content:space-between;align-items:center;margin-bottom:10px;flex-wrap:wrap;gap:8px">
          <h3>${esc(t("proxy_inspect_title"))}</h3>
          <button class="btn btn-sm" id="btnProxyInspectLoad">${esc(t("proxy_inspect_load"))}</button>
        </div>
        <div style="font-size:12px;font-weight:600;margin-bottom:6px">${esc(t("proxy_upstreams_title"))}</div>
        <table style="margin-bottom:14px"><thead><tr><th>${esc(t("th_domain"))}</th><th>${esc(t("th_upstreams"))}</th></tr></thead><tbody>${upstreamRows || `<tr><td colspan="2" style="color:var(--muted)">${esc(t("proxy_upstreams_empty"))}</td></tr>`}</tbody></table>
        <div style="font-size:12px;font-weight:600;margin-bottom:6px">${esc(t("proxy_sni_cache_title"))}</div>
        <table><thead><tr><th>${esc(t("th_host"))}</th><th>${esc(t("th_mode"))}</th><th>${esc(t("th_expires"))}</th></tr></thead><tbody>${sniCacheRows || `<tr><td colspan="3" style="color:var(--muted)">${esc(t("proxy_sni_cache_empty"))}</td></tr>`}</tbody></table>
      </div>`;
    markDirtyOnInput(["selProxySniMode", "cfCustomIPs"]);
    root.querySelectorAll("[data-cdn-tab]").forEach((btn) => {
      btn.onclick = () => {
        state.cdnProviderTab = btn.dataset.cdnTab;
        state.viewFormDirty = false;
        W.renderView();
      };
    });
    $("btnSaveSniMode").onclick = async () => {
      try {
        await api("PATCH", "/api/v1/config", {
          expectedVersion: state.snapshot?.configVersion,
          proxySniMode: $("selProxySniMode").value,
        });
        state.viewFormDirty = false;
        toast(t("toast_sni_updated"));
        await loadSnapshot();
      } catch (e) { toast(e.message, true); }
    };
    $("cfSaveIPs").onclick = async () => {
      try {
        const ips = $("cfCustomIPs").value.split(",").map((s) => s.trim()).filter(Boolean);
        const nextMap = {};
        for (const prov of CDN_PROVIDERS) {
          const existing = providerCustomIPs(prov.id);
          if (existing.length > 0) {
            nextMap[prov.id] = [...existing];
          }
        }
        if (ips.length > 0) {
          nextMap[activeProviderId] = ips;
        } else {
          delete nextMap[activeProviderId];
        }
        const patch = {
          expectedVersion: state.snapshot?.configVersion,
          cdnCustomIPs: nextMap,
        };
        if (activeProviderId === "cloudflare") {
          patch.cloudflareCustomIPs = ips;
        }
        await api("PATCH", "/api/v1/config", patch);
        state.viewFormDirty = false;
        toast(t("toast_cdn_ips_saved", { provider: activeMeta.name }));
        await loadSnapshot();
      } catch (e) { toast(e.message, true); }
    };
    $("pStart").onclick = async () => { try { await api("POST", "/api/v1/proxy/start", {}); await loadSnapshot(); toast(t("toast_proxy_started")); } catch (e) { toast(e.message, true); } };
    $("pStop").onclick = async () => {
      if (stopLocked) return;
      try { await api("POST", "/api/v1/proxy/stop", {}); await loadSnapshot(); toast(t("toast_proxy_stopped")); } catch (e) { toast(e.message, true); }
    };
    $("pRestart").onclick = async () => { try { await api("POST", "/api/v1/proxy/restart", {}); await loadSnapshot(); toast(t("toast_proxy_restarted")); } catch (e) { toast(e.message, true); } };
    $("caInit").onclick = async () => { try { await api("POST", "/api/v1/ca/init", {}); await loadSnapshot(); toast(t("toast_ca_init")); } catch (e) { toast(e.message, true); } };
    $("caInstall").onclick = async () => { try { await api("POST", "/api/v1/ca/install", {}); await loadSnapshot(); toast(t("toast_ca_installed")); } catch (e) { toast(e.message, true); } };
    if ($("caDownload")) {
      $("caDownload").onclick = async () => {
        try {
          const pem = await api("GET", "/api/v1/ca/cert", undefined, { rawText: true });
          downloadFile("networkhelper-root-ca.pem", pem, "application/x-pem-file");
        } catch (e) { toast(e.message, true); }
      };
    }
    if ($("btnProxyInspectLoad")) {
      $("btnProxyInspectLoad").onclick = async () => {
        try {
          const [up, sc] = await Promise.all([
            api("GET", "/api/v1/proxy/upstreams"),
            api("GET", "/api/v1/proxy/sni-cache"),
          ]);
          state.proxyUpstreams = up?.upstreams || {};
          state.proxySniCache = asArray(sc?.entries);
          W.renderView();
        } catch (e) { toast(e.message, true); }
      };
    }
    $("caRotate").onclick = async () => {
      if (!confirm(t("ca_rotate_confirm"))) return;
      try { await api("POST", "/api/v1/ca/rotate", { reinstallTrust: true }); await loadSnapshot(); toast(t("toast_ca_rotated")); } catch (e) { toast(e.message, true); }
    };
    $("caRemove").onclick = async () => { try { await api("POST", "/api/v1/ca/remove", {}); await loadSnapshot(); toast(t("toast_ca_removed")); } catch (e) { toast(e.message, true); } };
    if ($("cfRefreshProvider")) {
      $("cfRefreshProvider").onclick = async () => {
        try {
          await api("POST", `/api/v1/cloudflare/refresh?provider=${encodeURIComponent(activeProviderId)}`, {});
          await loadSnapshot();
          toast(t("toast_cdn_provider_refreshed", { provider: activeMeta.name }));
        } catch (e) { toast(e.message, true); }
      };
    }
    if ($("cfRefresh")) {
      $("cfRefresh").onclick = async () => { try { await api("POST", "/api/v1/cloudflare/refresh", {}); await loadSnapshot(); toast(t("toast_cf_refreshed")); } catch (e) { toast(e.message, true); } };
    }
    if ($("redirInstall")) {
      $("redirInstall").onclick = async () => { try { await api("POST", "/api/v1/redirect/install", {}); await loadSnapshot(); toast(t("toast_redirect_installed")); } catch (e) { toast(e.message, true); } };
      $("redirRemove").onclick = async () => { try { await api("POST", "/api/v1/redirect/remove", {}); await loadSnapshot(); toast(t("toast_redirect_removed")); } catch (e) { toast(e.message, true); } };
    }
  }

  const parseStrictInt = (raw) => {
    const s = String(raw ?? "").trim();
    if (s === "" || !/^-?\d+$/.test(s)) return NaN;
    return Number(s);
  };

  const validSchedInterval = (v) => Number.isInteger(v) && (v === 0 || (v >= 10 && v <= 604800));

  const SETTINGS_FORMS = {
    ipAutoUpdate: {
      bannerId: "ipConflictBanner",
      instant: false,
      successToastKey: "toast_ipup_saved",
      fieldKeys: {
        enabled: "field_enabled",
        intervalSec: "field_interval_sec",
        attemptsPerInterval: "field_attempts_per_interval",
        retryBackoffSec: "field_retry_backoff_sec",
        refreshCloudflarePool: "field_refresh_cf",
        probeOnUpdate: "field_probe_on_update",
        applyOnUpdate: "field_apply_on_update",
        customFeedUrls: "field_custom_feeds",
      },
      extractFromSnapshot(snap) {
        const cfg = snap?.config?.ipAutoUpdate;
        const st = snap?.ipAutoUpdate || {};
        const pick = (k, def) => (cfg && cfg[k] !== undefined ? cfg[k] : (st[k] !== undefined ? st[k] : def));
        return {
          enabled: Boolean(pick("enabled", false)),
          intervalSec: typeof pick("intervalSec", 3600) === "number" ? pick("intervalSec", 3600) : Number(pick("intervalSec", 3600)),
          attemptsPerInterval: typeof pick("attemptsPerInterval", 3) === "number" ? pick("attemptsPerInterval", 3) : Number(pick("attemptsPerInterval", 3)),
          retryBackoffSec: typeof pick("retryBackoffSec", 30) === "number" ? pick("retryBackoffSec", 30) : Number(pick("retryBackoffSec", 30)),
          refreshCloudflarePool: Boolean(pick("refreshCloudflarePool", true)),
          probeOnUpdate: Boolean(pick("probeOnUpdate", true)),
          applyOnUpdate: Boolean(pick("applyOnUpdate", false)),
          customFeedUrls: asArray(pick("customFeedUrls", [])).map((s) => String(s).trim()).filter(Boolean),
        };
      },
      isMounted() {
        return Boolean($("ipEnabled") && $("ipInterval") && $("ipAttempts") && $("ipBackoff") && $("ipRefreshCF") && $("ipProbe") && $("ipApply") && $("ipFeeds"));
      },
      readDOM() {
        return {
          enabled: Boolean($("ipEnabled").checked),
          intervalSec: parseStrictInt($("ipInterval").value),
          attemptsPerInterval: parseStrictInt($("ipAttempts").value),
          retryBackoffSec: parseStrictInt($("ipBackoff").value),
          refreshCloudflarePool: Boolean($("ipRefreshCF").checked),
          probeOnUpdate: Boolean($("ipProbe").checked),
          applyOnUpdate: Boolean($("ipApply").checked),
          customFeedUrls: String($("ipFeeds").value || "").split(",").map((s) => s.trim()).filter(Boolean),
        };
      },
      validate(v) {
        if (!Number.isInteger(v.intervalSec) || v.intervalSec < 60 || v.intervalSec > 604800) {
          return t("err_ipup_interval_range");
        }
        if (!Number.isInteger(v.attemptsPerInterval) || v.attemptsPerInterval < 1 || v.attemptsPerInterval > 120) {
          return t("err_ipup_attempts_range");
        }
        if (!Number.isInteger(v.retryBackoffSec) || v.retryBackoffSec < 0 || v.retryBackoffSec > 3600) {
          return t("err_ipup_backoff_range");
        }
        return "";
      },
      applyToDOM(v) {
        if ($("ipEnabled")) $("ipEnabled").checked = Boolean(v.enabled);
        if ($("ipInterval")) $("ipInterval").value = String(v.intervalSec ?? 3600);
        if ($("ipAttempts")) $("ipAttempts").value = String(v.attemptsPerInterval ?? 3);
        if ($("ipBackoff")) $("ipBackoff").value = String(v.retryBackoffSec ?? 0);
        if ($("ipRefreshCF")) $("ipRefreshCF").checked = Boolean(v.refreshCloudflarePool);
        if ($("ipProbe")) $("ipProbe").checked = Boolean(v.probeOnUpdate);
        if ($("ipApply")) $("ipApply").checked = Boolean(v.applyOnUpdate);
        if ($("ipFeeds")) $("ipFeeds").value = asArray(v.customFeedUrls).join(", ");
      },
      buildPatch(changed, expectedVersion) {
        return { expectedVersion, ipAutoUpdate: changed };
      },
    },
    speedTestSchedule: {
      bannerId: "stConflictBanner",
      instant: false,
      successToastKey: "toast_speedtest_saved",
      fieldKeys: {
        enabled: "field_enabled",
        intervalSec: "field_interval_sec",
        applyOnSuccess: "field_apply_on_success",
      },
      extractFromSnapshot(snap) {
        const cfg = snap?.config?.speedTestSchedule;
        const st = snap?.speedTestSchedule || {};
        const pick = (k, def) => (cfg && cfg[k] !== undefined ? cfg[k] : (st[k] !== undefined ? st[k] : def));
        const rawInt = pick("intervalSec", 3600);
        return {
          enabled: Boolean(pick("enabled", false)),
          intervalSec: typeof rawInt === "number" && rawInt > 0 ? rawInt : 3600,
          applyOnSuccess: Boolean(pick("applyOnSuccess", false)),
        };
      },
      isMounted() {
        return Boolean($("stEnabled") && $("stInterval") && $("stApply"));
      },
      readDOM() {
        return {
          enabled: Boolean($("stEnabled").checked),
          intervalSec: parseStrictInt($("stInterval").value),
          applyOnSuccess: Boolean($("stApply").checked),
        };
      },
      validate(v) {
        if (!Number.isInteger(v.intervalSec) || v.intervalSec < 60 || v.intervalSec > 86400) {
          return t("err_speedtest_interval_range");
        }
        return "";
      },
      applyToDOM(v) {
        if ($("stEnabled")) $("stEnabled").checked = Boolean(v.enabled);
        if ($("stInterval")) $("stInterval").value = String(v.intervalSec ?? 3600);
        if ($("stApply")) $("stApply").checked = Boolean(v.applyOnSuccess);
      },
      buildPatch(changed, expectedVersion) {
        return { expectedVersion, speedTestSchedule: changed };
      },
    },
    scheduler: {
      bannerId: "scConflictBanner",
      instant: false,
      successToastKey: "toast_sched_saved",
      fieldKeys: {
        refreshIntervalSec: "field_sched_refresh",
        healthCheckSec: "field_sched_health",
        autoStart: "field_sched_auto_start",
        refreshOnStartup: "field_sched_refresh_startup",
      },
      extractFromSnapshot(snap) {
        const sc = snap?.scheduler || {};
        const scCfg = snap?.config?.scheduler || {};
        // When scheduler is stopped, read intervals from persisted config.scheduler;
        // report runtime overrides only while running. Preserve explicit 0 values.
        const intervalSrc = sc.running ? sc : scCfg;
        const refreshIntervalSec = typeof intervalSrc.refreshIntervalSec === "number"
          ? intervalSrc.refreshIntervalSec
          : (typeof sc.refreshIntervalSec === "number" ? sc.refreshIntervalSec : 0);
        const healthCheckSec = typeof intervalSrc.healthCheckSec === "number"
          ? intervalSrc.healthCheckSec
          : (typeof sc.healthCheckSec === "number" ? sc.healthCheckSec : 0);
        const autoStart = typeof scCfg.autoStart === "boolean"
          ? scCfg.autoStart
          : Boolean(sc.autoStart);
        const refreshOnStartup = typeof scCfg.refreshOnStartup === "boolean"
          ? scCfg.refreshOnStartup
          : Boolean(sc.refreshOnStartup);
        return {
          refreshIntervalSec,
          healthCheckSec,
          autoStart,
          refreshOnStartup,
        };
      },
      isMounted() {
        return Boolean($("scRef") && $("scHealth") && $("scAutoStart") && $("scRefreshStartup"));
      },
      readDOM() {
        return {
          refreshIntervalSec: parseStrictInt($("scRef").value),
          healthCheckSec: parseStrictInt($("scHealth").value),
          autoStart: Boolean($("scAutoStart").checked),
          refreshOnStartup: Boolean($("scRefreshStartup").checked),
        };
      },
      validate(v) {
        if (!validSchedInterval(v.refreshIntervalSec) || !validSchedInterval(v.healthCheckSec)) {
          return t("err_sched_interval_value");
        }
        if (v.autoStart && v.refreshIntervalSec === 0 && v.healthCheckSec === 0) {
          return t("err_sched_autostart_zero");
        }
        return "";
      },
      applyToDOM(v) {
        if ($("scRef")) $("scRef").value = String(v.refreshIntervalSec ?? 0);
        if ($("scHealth")) $("scHealth").value = String(v.healthCheckSec ?? 0);
        if ($("scAutoStart")) $("scAutoStart").checked = Boolean(v.autoStart);
        if ($("scRefreshStartup")) $("scRefreshStartup").checked = Boolean(v.refreshOnStartup);
      },
      buildPatch(changed, expectedVersion) {
        return { expectedVersion, ...changed };
      },
    },
    logging: {
      bannerId: "logConflictBanner",
      bannerRowId: "logConflictRow",
      confirmBtnId: "btnLogConflictApply",
      instant: true,
      successToastKey: "toast_log_file_updated",
      fieldKeys: {
        logLevel: "field_log_level",
        logFileEnabled: "field_log_file",
      },
      extractFromSnapshot(snap) {
        const logging = snap?.logging || {};
        const cfgLog = snap?.config?.logging || {};
        const rawLevel = String(logging.level || cfgLog.level || "info").toLowerCase();
        const logLevel = ["debug", "info", "warn", "error"].includes(rawLevel) ? rawLevel : "info";
        const logFileEnabled = typeof logging.fileEnabled === "boolean"
          ? logging.fileEnabled
          : Boolean(cfgLog.fileEnabled);
        return { logLevel, logFileEnabled };
      },
      isMounted() {
        return Boolean($("selLogLevel") && $("chkLogFile"));
      },
      readDOM() {
        return {
          logLevel: String($("selLogLevel").value || "info").toLowerCase(),
          logFileEnabled: Boolean($("chkLogFile").checked),
        };
      },
      validate(v) {
        if (!["debug", "info", "warn", "error"].includes(v.logLevel)) {
          return "Invalid log level";
        }
        return "";
      },
      applyToDOM(v) {
        if ($("selLogLevel")) $("selLogLevel").value = v.logLevel || "info";
        if ($("chkLogFile")) $("chkLogFile").checked = Boolean(v.logFileEnabled);
      },
      buildPatch(changed, expectedVersion) {
        return { expectedVersion, ...changed };
      },
    },
  };

  function formatConflictMessage(formId, conflict) {
    if (!conflict || !asArray(conflict.fields).length) return "";
    const spec = SETTINGS_FORMS[formId];
    const fields = conflict.fields.map((k) => t(spec.fieldKeys[k] || k)).join(", ");
    return t(spec.instant ? "conflict_banner_instant" : "conflict_banner", {
      version: conflict.remoteVersion ?? "",
      fields,
    });
  }

  function renderConflictBannerDOM(formId, conflict) {
    const spec = SETTINGS_FORMS[formId];
    if (!spec || !spec.bannerId) return;
    const el = $(spec.bannerId);
    const row = spec.bannerRowId ? $(spec.bannerRowId) : null;
    const btn = spec.confirmBtnId ? $(spec.confirmBtnId) : null;
    const msg = formatConflictMessage(formId, conflict);
    if (!msg) {
      if (el) {
        el.textContent = "";
        if (!row) el.className = "badge warn inline-feedback hidden";
        if (el.classList) el.classList.add("hidden");
      }
      if (row && row.classList) row.classList.add("hidden");
      if (btn && btn.classList) btn.classList.add("hidden");
      return;
    }
    if (el) {
      el.textContent = msg;
      if (!row) el.className = "badge warn inline-feedback";
      if (el.classList) el.classList.remove("hidden");
    }
    if (row && row.classList) row.classList.remove("hidden");
    if (btn && btn.classList) btn.classList.remove("hidden");
  }

  function ensureFormDraft(formId, snap) {
    const spec = SETTINGS_FORMS[formId];
    let entry = state.formDrafts[formId];
    if (!entry) {
      entry = {
        baseVersion: snap?.configVersion,
        baseValues: spec.extractFromSnapshot(snap),
        draftValues: null,
        dirty: false,
        conflict: null,
      };
      state.formDrafts[formId] = entry;
    } else if (!entry.dirty && !entry.conflict && snap) {
      entry.baseVersion = snap.configVersion;
      entry.baseValues = spec.extractFromSnapshot(snap);
      entry.draftValues = null;
    }
    return entry;
  }

  function captureMountedFormDrafts() {
    for (const [formId, spec] of Object.entries(SETTINGS_FORMS)) {
      if (spec.instant || !spec.isMounted()) continue;
      const entry = state.formDrafts[formId];
      if (!entry) continue;
      const domVals = spec.readDOM();
      if (entry.dirty) {
        entry.draftValues = domVals;
      } else if (!valuesEqual(entry.baseValues, domVals)) {
        entry.dirty = true;
        entry.draftValues = domVals;
        state.viewFormDirty = true;
      }
    }
  }

  function syncSettingsFormDrafts(nextSnap) {
    if (!nextSnap) return;
    for (const [formId, spec] of Object.entries(SETTINGS_FORMS)) {
      const entry = state.formDrafts[formId];
      if (!entry) {
        state.formDrafts[formId] = {
          baseVersion: nextSnap.configVersion,
          baseValues: spec.extractFromSnapshot(nextSnap),
          draftValues: null,
          dirty: false,
          conflict: null,
        };
        continue;
      }
      if (entry.dirty || entry.conflict) {
        continue;
      }
      entry.baseVersion = nextSnap.configVersion;
      entry.baseValues = spec.extractFromSnapshot(nextSnap);
      entry.draftValues = null;
      if (spec.isMounted()) {
        spec.applyToDOM(entry.baseValues);
      }
    }
  }

  function bindSettingsFormInputs(formId, ids) {
    const spec = SETTINGS_FORMS[formId];
    const onEdit = () => {
      const entry = ensureFormDraft(formId, state.snapshot);
      const domVals = spec.readDOM();
      entry.draftValues = domVals;
      entry.dirty = Boolean(!valuesEqual(entry.baseValues, domVals) || entry.conflict);
      state.viewFormDirty = hasAnyDirtyForm();
    };
    ids.forEach((id) => {
      const el = $(id);
      if (!el) return;
      el.addEventListener("input", onEdit);
      el.addEventListener("change", onEdit);
    });
  }

  async function fetchFreshSnapshotForRebase() {
    const reqSeq = ++state.snapshotReqSeq;
    const reqEpoch = state.sessionEpoch;
    const fresh = await api("GET", "/api/v1/snapshot");
    if (!fresh) throw new Error("Empty snapshot response");
    normalizeSnapshot(fresh);
    if (reqEpoch === state.sessionEpoch && reqSeq >= state.snapshotAppliedSeq) {
      state.snapshotAppliedSeq = reqSeq;
      state.snapshot = fresh;
      if (typeof fresh.eventCursor === "number" && (state.lastEventCursor === null || fresh.eventCursor > state.lastEventCursor)) {
        state.lastEventCursor = fresh.eventCursor;
      }
      syncSettingsFormDrafts(fresh);
      updateChrome();
    }
    return fresh;
  }

  async function saveSettingsForm(formId, opts = {}) {
    const spec = SETTINGS_FORMS[formId];
    const entry = ensureFormDraft(formId, state.snapshot);

    let baseVersion;
    let baseValues;
    let draftValues;

    const priorConflictFields = entry.conflict ? [...asArray(entry.conflict.fields)] : [];
    const priorDraftValues = entry.draftValues ? cloneValues(entry.draftValues) : null;
    const isPartialOverride = Boolean(spec.instant && entry.conflict && opts.overrideValues && !opts.confirmConflict);
    const targetKeys = isPartialOverride ? Object.keys(opts.overrideValues) : null;

    if (spec.instant) {
      if (entry.conflict) {
        baseVersion = entry.baseVersion;
        baseValues = cloneValues(entry.baseValues);
        if (opts.confirmConflict) {
          draftValues = priorDraftValues ? cloneValues(priorDraftValues) : spec.readDOM();
        } else if (opts.overrideValues) {
          draftValues = { ...cloneValues(entry.baseValues), ...cloneValues(opts.overrideValues) };
        } else {
          draftValues = spec.readDOM();
        }
      } else {
        baseVersion = state.snapshot?.configVersion;
        baseValues = spec.extractFromSnapshot(state.snapshot);
        entry.baseVersion = baseVersion;
        entry.baseValues = cloneValues(baseValues);
        draftValues = opts.overrideValues
          ? { ...cloneValues(baseValues), ...cloneValues(opts.overrideValues) }
          : spec.readDOM();
      }
    } else {
      draftValues = spec.readDOM();
      const validationErr = spec.validate(draftValues);
      if (validationErr) {
        toast(validationErr, true);
        return false;
      }
      baseVersion = entry.baseVersion;
      baseValues = cloneValues(entry.baseValues);
    }

    const withPreservedDraft = (values, newBase) => {
      const out = cloneValues(values);
      if (!isPartialOverride || !priorDraftValues) return out;
      const handled = new Set(targetKeys || []);
      for (const k of priorConflictFields) {
        if (!handled.has(k) && Object.prototype.hasOwnProperty.call(priorDraftValues, k) && !valuesEqual(priorDraftValues[k], newBase[k])) {
          out[k] = cloneValues(priorDraftValues[k]);
        }
      }
      return out;
    };

    const finalizeResolvedState = (newVersion, newBaseValues, submittedKeys) => {
      entry.baseValues = cloneValues(newBaseValues);
      if (typeof newVersion === "number") {
        entry.baseVersion = newVersion;
      }
      if (isPartialOverride) {
        const handled = new Set([...(targetKeys || []), ...(submittedKeys || [])]);
        const remainingFields = priorConflictFields.filter((k) => {
          if (handled.has(k)) return false;
          if (!priorDraftValues || !Object.prototype.hasOwnProperty.call(priorDraftValues, k)) return false;
          return !valuesEqual(priorDraftValues[k], newBaseValues[k]);
        });
        if (remainingFields.length > 0) {
          const preserved = withPreservedDraft(newBaseValues, newBaseValues);
          entry.draftValues = preserved;
          entry.dirty = true;
          entry.conflict = { fields: remainingFields, remoteVersion: entry.baseVersion };
          state.viewFormDirty = true;
          if (spec.isMounted()) {
            spec.applyToDOM(preserved);
            renderConflictBannerDOM(formId, entry.conflict);
          }
          return true;
        }
      }
      entry.dirty = false;
      entry.draftValues = null;
      entry.conflict = null;
      state.viewFormDirty = hasAnyDirtyForm();
      renderConflictBannerDOM(formId, null);
      return false;
    };

    let changed = diffFields(baseValues, draftValues);
    if (Object.keys(changed).length === 0) {
      finalizeResolvedState(baseVersion, baseValues, []);
      if (!spec.instant) {
        toast(t("toast_config_no_changes"));
      }
      return true;
    }

    for (let attempt = 0; attempt < 3; attempt++) {
      try {
        const patchBody = spec.buildPatch(changed, baseVersion);
        const patchRes = await api("PATCH", "/api/v1/config", patchBody);
        const submittedKeys = Object.keys(changed);
        const stillConflicted = finalizeResolvedState(patchRes?.version, draftValues, submittedKeys);
        let okToast = opts.successToast || t(spec.successToastKey);
        if (opts.confirmConflict && !opts.successToast && formId === "logging" && submittedKeys.length === 1 && submittedKeys[0] === "logLevel") {
          okToast = t("toast_log_level_updated", { level: draftValues.logLevel });
        }
        toast(attempt > 0 ? t("toast_config_rebased_saved") : okToast);
        await loadSnapshot();
        if (stillConflicted && typeof patchRes?.version !== "number" && typeof state.snapshot?.configVersion === "number" && entry.conflict) {
          entry.baseVersion = state.snapshot.configVersion;
          entry.conflict = { ...entry.conflict, remoteVersion: state.snapshot.configVersion };
          if (spec.isMounted()) {
            renderConflictBannerDOM(formId, entry.conflict);
          }
        }
        return true;
      } catch (err) {
        if (!isVersionConflictError(err) || attempt >= 2) {
          toast(err.message, true);
          if (spec.instant && !entry.conflict && W.renderView) {
            W.renderView();
          }
          return false;
        }
        let freshSnap;
        try {
          freshSnap = await fetchFreshSnapshotForRebase();
        } catch (snapErr) {
          toast(snapErr.message, true);
          return false;
        }
        const currentVersion = freshSnap.configVersion;
        const currentValues = spec.extractFromSnapshot(freshSnap);
        const conflicts = [];
        for (const k of Object.keys(changed)) {
          const remoteChanged = !valuesEqual(currentValues[k], baseValues[k]);
          const differsFromDraft = !valuesEqual(currentValues[k], draftValues[k]);
          if (remoteChanged && differsFromDraft) {
            conflicts.push(k);
          }
        }
        const merged = cloneValues(currentValues);
        for (const k of Object.keys(changed)) {
          merged[k] = cloneValues(draftValues[k]);
        }

        if (conflicts.length > 0) {
          const displayMerged = withPreservedDraft(merged, currentValues);
          const allConflicts = [...conflicts];
          if (isPartialOverride && priorDraftValues) {
            const handled = new Set(targetKeys || []);
            for (const k of priorConflictFields) {
              if (!handled.has(k) && !allConflicts.includes(k) && Object.prototype.hasOwnProperty.call(priorDraftValues, k) && !valuesEqual(priorDraftValues[k], currentValues[k])) {
                allConflicts.push(k);
              }
            }
          }
          entry.baseVersion = currentVersion;
          entry.baseValues = cloneValues(currentValues);
          entry.draftValues = displayMerged;
          entry.dirty = true;
          entry.conflict = { fields: allConflicts, remoteVersion: currentVersion };
          state.viewFormDirty = true;
          if (spec.isMounted()) {
            spec.applyToDOM(displayMerged);
            renderConflictBannerDOM(formId, entry.conflict);
          }
          toast(formatConflictMessage(formId, entry.conflict), "warn");
          return false;
        }

        const nextChanged = diffFields(currentValues, merged);
        const displayMerged = withPreservedDraft(merged, currentValues);
        baseVersion = currentVersion;
        baseValues = cloneValues(currentValues);
        draftValues = merged;
        entry.baseVersion = currentVersion;
        entry.baseValues = cloneValues(currentValues);
        entry.draftValues = displayMerged;
        if (spec.isMounted()) {
          spec.applyToDOM(displayMerged);
        }
        if (Object.keys(nextChanged).length === 0) {
          finalizeResolvedState(currentVersion, currentValues, Object.keys(changed));
          toast(t("toast_config_rebased_saved"));
          await loadSnapshot();
          return true;
        }
        changed = nextChanged;
      }
    }
    return false;
  }

  function renderSchedulerView(root) {
    const snapshot = state.snapshot;
    const sc = snapshot.scheduler || {};
    const ipu = snapshot.ipAutoUpdate || { enabled: false, running: false, intervalSec: 3600, attemptsPerInterval: 3, attemptSpacingSec: 1200, retryBackoffSec: 30, refreshCloudflarePool: true, probeOnUpdate: true, applyOnUpdate: false, customFeedUrls: [], recentEvents: [] };
    const st = snapshot.speedTestSchedule || { running: false, enabled: false, intervalSec: 3600, applyOnSuccess: false, runCount: 0, lastAvgKBps: 0, lastMaxKBps: 0, lastError: "", recentEvents: [] };

    const ipEntry = ensureFormDraft("ipAutoUpdate", snapshot);
    const stEntry = ensureFormDraft("speedTestSchedule", snapshot);
    const scEntry = ensureFormDraft("scheduler", snapshot);
    const ipForm = (ipEntry.dirty && ipEntry.draftValues) ? ipEntry.draftValues : ipEntry.baseValues;
    const stForm = (stEntry.dirty && stEntry.draftValues) ? stEntry.draftValues : stEntry.baseValues;
    const scForm = (scEntry.dirty && scEntry.draftValues) ? scEntry.draftValues : scEntry.baseValues;

    const ipConflictMsg = formatConflictMessage("ipAutoUpdate", ipEntry.conflict);
    const stConflictMsg = formatConflictMessage("speedTestSchedule", stEntry.conflict);
    const scConflictMsg = formatConflictMessage("scheduler", scEntry.conflict);

    const evRows = asArray(sc.recentEvents).slice().reverse().map((e) => `<tr><td>${esc(formatTimestamp(e.timestamp) || "-")}</td><td><span class="badge">${esc(e.kind)}</span></td><td>${esc(e.message)}</td></tr>`).join("");
    const ipRows = asArray(ipu.recentEvents).slice().reverse().map((e) => `<tr><td>${esc(formatTimestamp(e.timestamp) || "-")}</td><td><span class="badge ${e.kind === "error" ? "fail" : e.kind === "updated" ? "ok" : ""}">${esc(e.kind)}</span></td><td>${esc(e.poolSize || "-")}</td><td>${esc(e.message)}</td></tr>`).join("");
    const stRows = asArray(st.recentEvents).slice().reverse().map((e) => `<tr><td>${esc(formatTimestamp(e.timestamp) || "-")}</td><td><span class="badge ${e.kind === "error" ? "fail" : e.kind === "completed" ? "ok" : ""}">${esc(e.kind)}</span></td><td>${esc(fmtSpeed(e.avgKBps))} / ${esc(fmtSpeed(e.maxKBps))}</td><td>${esc(e.message)}</td></tr>`).join("");
    const stLastRun = isValidTimestamp(st.lastRunAt) ? formatTimestamp(st.lastRunAt) : "-";
    const stNextRun = isValidTimestamp(st.nextRunAt) ? formatTimestamp(st.nextRunAt) : "-";
    root.innerHTML = `
      <div class="card" style="margin-bottom:14px">
        <h3>${esc(t("ipup_title"))}</h3>
        <p style="margin:6px 0 12px;color:var(--muted);font-size:12px">
          <strong>${esc(ipu.running ? t("status_running") : t("status_stopped"))}</strong> · ${esc(ipu.attemptsPerInterval)}/${esc(ipu.intervalSec)}s (${esc(ipu.attemptSpacingSec)}s) · ${esc(ipu.attemptsInWindow || 0)}/${esc(ipu.totalAttempts || 0)} · Pool: ${esc(ipu.lastPoolSize || 0)}
        </p>
        ${ipu.lastError ? `<div class="badge fail inline-feedback" id="ipLastError">${esc(ipu.lastError)}</div>` : ""}
        <div id="ipConflictBanner" class="badge warn inline-feedback ${ipConflictMsg ? "" : "hidden"}">${esc(ipConflictMsg)}</div>
        <div class="toolbar" style="flex-wrap:wrap;gap:10px">
          <label style="display:flex;align-items:center;gap:5px"><input id="ipEnabled" type="checkbox" ${ipForm.enabled ? "checked" : ""} /> ${esc(t("ipup_enabled"))}</label>
          <label>${esc(t("ipup_interval"))} <input id="ipInterval" type="number" min="60" max="604800" value="${esc(ipForm.intervalSec)}" style="width:90px" /></label>
          <label>${esc(t("ipup_attempts"))} <input id="ipAttempts" type="number" min="1" max="120" value="${esc(ipForm.attemptsPerInterval)}" style="width:75px" /></label>
          <label>${esc(t("ipup_backoff"))} <input id="ipBackoff" type="number" min="0" max="3600" value="${esc(ipForm.retryBackoffSec)}" style="width:75px" /></label>
          <label style="display:flex;align-items:center;gap:5px"><input id="ipRefreshCF" type="checkbox" ${ipForm.refreshCloudflarePool ? "checked" : ""} /> ${esc(t("ipup_refresh_cf"))}</label>
          <label style="display:flex;align-items:center;gap:5px"><input id="ipProbe" type="checkbox" ${ipForm.probeOnUpdate ? "checked" : ""} /> ${esc(t("ipup_probe"))}</label>
          <label style="display:flex;align-items:center;gap:5px"><input id="ipApply" type="checkbox" ${ipForm.applyOnUpdate ? "checked" : ""} /> ${esc(t("ipup_apply"))}</label>
        </div>
        <div class="toolbar" style="margin-top:8px">
          <input id="ipFeeds" value="${esc(asArray(ipForm.customFeedUrls).join(", "))}" placeholder="${esc(t("ipup_feeds_ph"))}" style="flex:1;min-width:260px" />
          <button class="btn btn-primary" id="ipSave">${esc(t("ipup_save"))}</button>
          <button class="btn" id="ipRunNow">${esc(t("ipup_run_now"))}</button>
          <button class="btn" id="ipStart">${esc(t("ipup_start"))}</button>
          <button class="btn btn-danger" id="ipStop">${esc(t("ipup_stop"))}</button>
        </div>
        <table><thead><tr><th>${esc(t("th_time"))}</th><th>${esc(t("th_kind"))}</th><th>${esc(t("th_pool"))}</th><th>${esc(t("th_event"))}</th></tr></thead><tbody>${ipRows || `<tr><td colspan="4" style="color:var(--muted)">${esc(t("ipup_empty"))}</td></tr>`}</tbody></table>
      </div>
      <div class="card" style="margin-bottom:14px" id="speedTestCard">
        <div style="display:flex;justify-content:space-between;align-items:center;margin-bottom:6px;flex-wrap:wrap;gap:8px">
          <h3>${esc(t("speedtest_title"))}</h3>
          <span class="badge ${st.running ? "ok" : ""}" id="stStatusBadge">${esc(st.running ? t("status_running") : t("status_stopped"))}</span>
        </div>
        <p style="margin:0 0 12px;color:var(--muted);font-size:12px" id="stTelemetry">
          ${esc(t("speedtest_runs"))}: <strong>${esc(st.runCount || 0)}</strong> · ${esc(t("speedtest_avg"))}: <strong>${esc(fmtSpeed(st.lastAvgKBps))}</strong> · ${esc(t("speedtest_max"))}: <strong>${esc(fmtSpeed(st.lastMaxKBps))}</strong> · ${esc(t("speedtest_last_run"))}: <strong>${esc(stLastRun)}</strong> · ${esc(t("speedtest_next_run"))}: <strong>${esc(stNextRun)}</strong>
        </p>
        ${st.lastError ? `<div class="badge fail inline-feedback" id="stLastError">${esc(st.lastError)}</div>` : ""}
        <div id="stConflictBanner" class="badge warn inline-feedback ${stConflictMsg ? "" : "hidden"}">${esc(stConflictMsg)}</div>
        <div class="toolbar" style="flex-wrap:wrap;gap:10px">
          <label style="display:flex;align-items:center;gap:5px"><input id="stEnabled" type="checkbox" ${stForm.enabled ? "checked" : ""} /> ${esc(t("speedtest_enabled"))}</label>
          <label>${esc(t("speedtest_interval"))} <input id="stInterval" type="number" min="60" max="86400" value="${esc(stForm.intervalSec)}" style="width:95px" /></label>
          <label style="display:flex;align-items:center;gap:5px"><input id="stApply" type="checkbox" ${stForm.applyOnSuccess ? "checked" : ""} /> ${esc(t("speedtest_apply"))}</label>
        </div>
        <div class="toolbar">
          <button class="btn btn-primary" id="stSave">${esc(t("speedtest_save"))}</button>
          <button class="btn" id="stRunNow">${esc(t("speedtest_run_now"))}</button>
          <button class="btn" id="stStart">${esc(t("ipup_start"))}</button>
          <button class="btn btn-danger" id="stStop">${esc(t("ipup_stop"))}</button>
        </div>
        <table><thead><tr><th>${esc(t("th_time"))}</th><th>${esc(t("th_kind"))}</th><th>${esc(t("speedtest_avg"))} / ${esc(t("speedtest_max"))}</th><th>${esc(t("th_event"))}</th></tr></thead><tbody>${stRows || `<tr><td colspan="4" style="color:var(--muted)">${esc(t("speedtest_empty"))}</td></tr>`}</tbody></table>
      </div>
      <div class="card">
        <div style="display:flex;justify-content:space-between;align-items:center;margin-bottom:6px;flex-wrap:wrap;gap:8px">
          <h3>${esc(t("sched_title"))}</h3>
          <span class="badge ${sc.running ? "ok" : ""}" id="scStatusBadge">${esc(sc.running ? t("status_running") : t("status_stopped"))}</span>
        </div>
        <div id="scConflictBanner" class="badge warn inline-feedback ${scConflictMsg ? "" : "hidden"}">${esc(scConflictMsg)}</div>
        <div class="toolbar" style="margin-top:8px;flex-wrap:wrap;gap:10px">
          <label>${esc(t("sched_refresh"))} <input id="scRef" type="number" min="0" max="604800" value="${esc(scForm.refreshIntervalSec)}" style="width:100px" /></label>
          <label>${esc(t("sched_health"))} <input id="scHealth" type="number" min="0" max="604800" value="${esc(scForm.healthCheckSec)}" style="width:100px" /></label>
          <label style="display:flex;align-items:center;gap:5px"><input id="scAutoStart" type="checkbox" ${scForm.autoStart ? "checked" : ""} /> ${esc(t("sched_auto_start"))}</label>
          <label style="display:flex;align-items:center;gap:5px"><input id="scRefreshStartup" type="checkbox" ${scForm.refreshOnStartup ? "checked" : ""} /> ${esc(t("sched_refresh_startup"))}</label>
        </div>
        <div class="toolbar">
          <button class="btn btn-primary" id="scSave">${esc(t("sched_save"))}</button>
          <button class="btn" id="scStart">${esc(t("ipup_start"))}</button>
          <button class="btn btn-danger" id="scStop">${esc(t("ipup_stop"))}</button>
        </div>
        <table><thead><tr><th>${esc(t("th_time"))}</th><th>${esc(t("th_kind"))}</th><th>${esc(t("th_event"))}</th></tr></thead><tbody>${evRows || `<tr><td colspan="3" style="color:var(--muted)">${esc(t("sched_empty"))}</td></tr>`}</tbody></table>
      </div>`;
    bindSettingsFormInputs("ipAutoUpdate", ["ipEnabled", "ipInterval", "ipAttempts", "ipBackoff", "ipRefreshCF", "ipProbe", "ipApply", "ipFeeds"]);
    bindSettingsFormInputs("speedTestSchedule", ["stEnabled", "stInterval", "stApply"]);
    bindSettingsFormInputs("scheduler", ["scRef", "scHealth", "scAutoStart", "scRefreshStartup"]);
    $("stSave").onclick = async () => {
      await saveSettingsForm("speedTestSchedule");
    };
    $("stRunNow").onclick = async () => {
      try {
        await api("POST", "/api/v1/speed-test/run", {});
        toast(t("toast_speedtest_run_started"));
        await loadSnapshot();
      } catch (e) { toast(e.message, true); }
    };
    $("stStart").onclick = async () => {
      try { await api("POST", "/api/v1/speed-test/start", {}); await loadSnapshot(); toast(t("toast_speedtest_started")); }
      catch (e) { toast(e.message, true); }
    };
    $("stStop").onclick = async () => {
      try { await api("POST", "/api/v1/speed-test/stop", {}); await loadSnapshot(); toast(t("toast_speedtest_stopped")); }
      catch (e) { toast(e.message, true); }
    };
    $("ipSave").onclick = async () => {
      await saveSettingsForm("ipAutoUpdate");
    };
    $("ipRunNow").onclick = async () => {
      try {
        const res = await api("POST", "/api/v1/ip-update/run", {});
        const lastErr = String(res?.lastError || "").trim();
        if (lastErr) {
          toast(t("toast_ipup_failed", { error: lastErr }), true);
        } else {
          toast(t("toast_ipup_done"));
        }
        await loadSnapshot();
      } catch (e) { toast(e.message, true); }
    };
    $("ipStart").onclick = async () => { try { await api("POST", "/api/v1/ip-update/start", {}); await loadSnapshot(); toast(t("toast_ipup_started")); } catch (e) { toast(e.message, true); } };
    $("ipStop").onclick = async () => { try { await api("POST", "/api/v1/ip-update/stop", {}); await loadSnapshot(); toast(t("toast_ipup_stopped")); } catch (e) { toast(e.message, true); } };
    $("scSave").onclick = async () => {
      await saveSettingsForm("scheduler");
    };
    $("scStart").onclick = async () => {
      try {
        const refreshIntervalSec = parseStrictInt($("scRef").value);
        const healthCheckSec = parseStrictInt($("scHealth").value);
        if (!validSchedInterval(refreshIntervalSec) || !validSchedInterval(healthCheckSec) || (refreshIntervalSec === 0 && healthCheckSec === 0)) {
          toast(t("err_sched_interval_range"), true);
          return;
        }
        await api("POST", "/api/v1/scheduler/start", { refreshIntervalSec, healthCheckSec });
        await loadSnapshot(); toast(t("toast_sched_started"));
      } catch (e) { toast(e.message, true); }
    };
    $("scStop").onclick = async () => {
      try { await api("POST", "/api/v1/scheduler/stop", {}); await loadSnapshot(); toast(t("toast_sched_stopped")); }
      catch (e) { toast(e.message, true); }
    };
  }

  function renderDoctorView(root) {
    const items = asArray(state.doctorReport?.items).map((it) => {
      const cls = it.status === "ok" || it.status === "warn" || it.status === "fail" ? it.status : "";
      return `<tr><td><span class="badge ${cls}">${esc((it.status || "").toUpperCase())}</span></td><td><strong>${esc(it.name)}</strong></td><td>${esc(it.detail)}<div style="font-size:12px;color:var(--muted)">${esc(it.hint || "")}</div></td></tr>`;
    }).join("");
    const jobRows = asArray(state.jobsList).map((j) => {
      const active = j.status === "running" || j.status === "queued" || j.status === "canceling";
      const cls = j.status === "completed" ? "ok" : j.status === "failed" ? "fail" : (active ? "warn" : "");
      return `<tr>
        <td><code>${esc(j.jobId)}</code></td>
        <td>${esc(j.kind)}</td>
        <td><span class="badge ${cls}">${esc(j.status)}</span></td>
        <td>${esc(j.done || 0)}/${esc(j.total || 0)}</td>
        <td>${esc(j.message || j.error?.message || "-")}</td>
        <td>${active ? `<button class="btn btn-sm btn-danger" data-cancel-job="${esc(j.jobId)}">${esc(t("jobs_cancel_btn"))}</button>` : ""}</td>
      </tr>`;
    }).join("");
    root.innerHTML = `
      <div class="card" style="margin-bottom:14px">
        <div class="toolbar">
          <button class="btn btn-primary" id="btnDocRun">${esc(t("doctor_run"))}</button>
          <button class="btn" id="btnDocBundle">${esc(t("doctor_bundle_btn"))}</button>
          <button class="btn btn-danger" id="btnStateReset">${esc(t("state_reset_btn"))}</button>
        </div>
        <table><thead><tr><th>${esc(t("th_status"))}</th><th>${esc(t("th_check"))}</th><th>${esc(t("th_detail_hint"))}</th></tr></thead><tbody>${items || `<tr><td colspan="3" style="color:var(--muted)">${esc(t("doctor_empty"))}</td></tr>`}</tbody></table>
      </div>
      <div class="card" style="margin-bottom:14px">
        <div style="display:flex;justify-content:space-between;align-items:center;margin-bottom:10px;flex-wrap:wrap;gap:8px">
          <h3>${esc(t("jobs_title"))}</h3>
          <button class="btn btn-sm" id="btnJobsRefresh">${esc(t("jobs_refresh"))}</button>
        </div>
        <table><thead><tr><th>${esc(t("th_job_id"))}</th><th>${esc(t("th_kind"))}</th><th>${esc(t("th_status"))}</th><th>${esc(t("th_progress"))}</th><th>${esc(t("th_event"))}</th><th>${esc(t("th_actions"))}</th></tr></thead><tbody>${jobRows || `<tr><td colspan="6" style="color:var(--muted)">${esc(t("jobs_empty"))}</td></tr>`}</tbody></table>
      </div>
      <div class="card">
        <div style="display:flex;justify-content:space-between;align-items:center;margin-bottom:10px;flex-wrap:wrap;gap:8px">
          <h3>${esc(t("metrics_title"))}</h3>
          <button class="btn btn-sm" id="btnMetricsLoad">${esc(t("metrics_load"))}</button>
        </div>
        <div class="log-box" id="metricsOutput" style="max-height:280px;overflow:auto;white-space:pre;font-family:monospace;font-size:11.5px">${esc(state.metricsText !== null ? state.metricsText : t("metrics_empty"))}</div>
      </div>`;
    $("btnDocRun").onclick = async () => {
      try { state.doctorReport = await api("GET", `/api/v1/doctor?lang=${encodeURIComponent(state.lang)}`); W.renderView(); }
      catch (e) { toast(e.message, true); }
    };
    $("btnDocBundle").onclick = async () => {
      try {
        const bundle = await api("GET", "/api/v1/support-bundle");
        const jsonStr = JSON.stringify(bundle, null, 2);
        if (navigator.clipboard?.writeText) {
          await navigator.clipboard.writeText(jsonStr);
          toast(t("toast_bundle_copied"));
        } else {
          downloadFile("networkhelper-support-bundle.json", jsonStr, "application/json");
        }
      } catch (e) { toast(e.message, true); }
    };
    $("btnStateReset").onclick = async () => {
      if (!confirm(t("state_reset_confirm"))) return;
      try {
        await api("POST", "/api/v1/state/reset", {});
        toast(t("toast_state_reset"));
        await loadSnapshot();
      } catch (e) { toast(e.message, true); }
    };
    $("btnJobsRefresh").onclick = async () => {
      try { state.jobsList = asArray(await api("GET", "/api/v1/jobs")); W.renderView(); }
      catch (e) { toast(e.message, true); }
    };
    root.querySelectorAll("[data-cancel-job]").forEach((b) => {
      b.onclick = async () => {
        try {
          await api("POST", `/api/v1/jobs/${encodeURIComponent(b.dataset.cancelJob)}/cancel`, {});
          toast(t("toast_cancel_sent"));
          state.jobsList = asArray(await api("GET", "/api/v1/jobs"));
          W.renderView();
        } catch (e) { toast(e.message, true); }
      };
    });
    $("btnMetricsLoad").onclick = async () => {
      try {
        state.metricsText = await api("GET", "/api/v1/metrics", undefined, { rawText: true });
        W.renderView();
      } catch (e) { toast(e.message, true); }
    };
  }

  function collectLogComponents(snapshot, logsList) {
    const set = new Set();
    asArray(snapshot?.logging?.components).forEach((c) => {
      const s = String(c || "").trim();
      if (s) set.add(s);
    });
    asArray(logsList).forEach((l) => {
      const s = String(l?.component || "").trim();
      if (s) set.add(s);
    });
    if (state.logFilterComponent) {
      set.add(state.logFilterComponent);
    }
    return Array.from(set).sort((a, b) => a.localeCompare(b));
  }

  function formatLogEntryText(l) {
    const ts = formatTimestamp(l?.timestamp) || "-";
    const lvl = String(l?.level || "info").toUpperCase();
    const comp = l?.component || "core";
    const msg = l?.message || "";
    const fields = formatLogFields(l?.fields);
    return fields ? `${ts} [${lvl}] ${comp}: ${msg}  ${fields}` : `${ts} [${lvl}] ${comp}: ${msg}`;
  }

  function getFilteredLogs() {
    const lvlFilter = String(state.logFilterLevel || "").trim().toLowerCase();
    const compFilter = String(state.logFilterComponent || "").trim().toLowerCase();
    const q = String(state.logFilterSearch || "").trim().toLowerCase();
    return asArray(state.logsList).filter((l) => {
      if (!l || typeof l !== "object") return false;
      if (lvlFilter && String(l.level || "").toLowerCase() !== lvlFilter) return false;
      if (compFilter && String(l.component || "").toLowerCase() !== compFilter) return false;
      if (q) {
        const msg = String(l.message || "").toLowerCase();
        const comp = String(l.component || "").toLowerCase();
        const lvl = String(l.level || "").toLowerCase();
        const fields = formatLogFields(l.fields).toLowerCase();
        if (!msg.includes(q) && !comp.includes(q) && !lvl.includes(q) && !fields.includes(q)) {
          return false;
        }
      }
      return true;
    });
  }

  function renderLogEntryHTML(l) {
    const ts = formatTimestamp(l?.timestamp) || "-";
    const lvlRaw = String(l?.level || "info").toLowerCase();
    const lvlCls = ["debug", "info", "warn", "error"].includes(lvlRaw) ? lvlRaw : "info";
    const fields = formatLogFields(l?.fields);
    return `<div class="log-line log-lvl-${lvlCls}">` +
      `<span class="log-ts">${esc(ts)}</span> ` +
      `<span class="log-lvl">[${esc(lvlRaw.toUpperCase())}]</span> ` +
      `<span class="log-comp">${esc(l?.component || "core")}</span>: ` +
      `<span class="log-msg">${esc(l?.message || "")}</span>` +
      (fields ? ` <span class="log-fields">${esc(fields)}</span>` : "") +
      `</div>`;
  }

  function buildLogsOutputHTML(filtered, total) {
    if (filtered.length > 0) {
      return filtered.map(renderLogEntryHTML).join("");
    }
    if (total > 0) {
      return `<div class="log-empty">${esc(t("logs_no_match"))}</div>`;
    }
    return `<div class="log-empty">${esc(t("logs_empty"))}</div>`;
  }

  function updateLogsOutput() {
    if (state.logsTab !== "live") return;
    const box = $("logBoxOutput");
    if (!box) return;
    const total = asArray(state.logsList).length;
    const filtered = getFilteredLogs();
    box.innerHTML = buildLogsOutputHTML(filtered, total);
    const countEl = $("logMatchCount");
    if (countEl) {
      countEl.textContent = t("logs_count_label", { shown: filtered.length, total });
    }
    const compSel = $("logFilterComponent");
    if (compSel && compSel.options && typeof compSel.appendChild === "function") {
      const existing = new Set(Array.from(compSel.options).map((o) => o.value));
      collectLogComponents(state.snapshot, state.logsList).forEach((comp) => {
        if (!existing.has(comp)) {
          const opt = document.createElement("option");
          opt.value = comp;
          opt.textContent = comp;
          compSel.appendChild(opt);
          existing.add(comp);
        }
      });
    }
  }

  function renderLogsView(root) {
    const snapshot = state.snapshot || {};
    const isAudit = state.logsTab === "audit";
    const tabsHeader = `
      <div style="display:flex;justify-content:space-between;align-items:center;margin-bottom:10px;flex-wrap:wrap;gap:8px">
        <h3>${esc(t("logs_title"))}</h3>
        <div style="display:flex;gap:8px">
          <button class="btn btn-sm ${!isAudit ? "btn-primary" : ""}" id="tabLiveLogs">${esc(t("logs_tab_live"))}</button>
          <button class="btn btn-sm ${isAudit ? "btn-primary" : ""}" id="tabAuditLogs">${esc(t("logs_tab_audit"))}</button>
        </div>
      </div>`;

    if (isAudit) {
      const text = asArray(state.auditList)
        .map((a) => `${formatTimestamp(a.timestamp) || "-"} [${a.outcome || ""}] ${a.action} (${a.actor || "api"}) ${a.detail || ""}`)
        .join("\n");
      root.innerHTML = `
        <div class="card">
          ${tabsHeader}
          <div class="log-box">${esc(text || t("audit_empty"))}</div>
        </div>`;
      $("tabLiveLogs").onclick = async () => {
        state.logsTab = "live";
        try { await hydrateLogs(); } catch {}
        if (W.connectLogSSE) W.connectLogSSE();
        W.renderView();
      };
      $("tabAuditLogs").onclick = async () => {
        state.logsTab = "audit";
        if (W.closeLogSSE) W.closeLogSSE();
        try { state.auditList = asArray(await api("GET", "/api/v1/audit?limit=100")); } catch {}
        W.renderView();
      };
      return;
    }

    const logging = snapshot.logging || {};
    const logEntry = ensureFormDraft("logging", snapshot);
    const logForm = (logEntry.dirty && logEntry.draftValues) ? logEntry.draftValues : logEntry.baseValues;
    const curLevel = logForm.logLevel;
    const fileEnabled = Boolean(logForm.logFileEnabled);
    const logConflictMsg = formatConflictMessage("logging", logEntry.conflict);
    const fileBadgeText = logging.fileEnabled
      ? `${logging.filePath || t("logs_file_on")} (${fmtBytes(logging.fileSize || 0)})`
      : t("logs_file_off");
    const ringBadgeText = `${t("logs_ring_label")}: ${logging.ringCount || 0}/${logging.ringCap || 0}` +
      (logging.totalLogged ? ` · ${t("logs_total_label")}: ${logging.totalLogged}` : "");

    const components = collectLogComponents(snapshot, state.logsList);
    const compOptionsHtml = `<option value="" ${state.logFilterComponent === "" ? "selected" : ""}>${esc(t("logs_filter_all_comp"))}</option>` +
      components.map((c) => `<option value="${esc(c)}" ${state.logFilterComponent === c ? "selected" : ""}>${esc(c)}</option>`).join("");

    const totalCount = asArray(state.logsList).length;
    const filtered = getFilteredLogs();
    const logsHtml = buildLogsOutputHTML(filtered, totalCount);

    root.innerHTML = `
      <div class="card">
        ${tabsHeader}
        <div id="logConflictRow" class="badge warn inline-feedback conflict-banner-row ${logConflictMsg ? "" : "hidden"}">
          <span id="logConflictBanner" class="${logConflictMsg ? "" : "hidden"}">${esc(logConflictMsg)}</span>
          <button class="btn btn-sm btn-primary ${logConflictMsg ? "" : "hidden"}" id="btnLogConflictApply" type="button">${esc(t("conflict_apply_btn"))}</button>
        </div>
        <div class="log-controls-bar" id="logControlsBar">
          <label class="log-ctrl-field">
            <span>${esc(t("logs_level_label"))}:</span>
            <select id="selLogLevel" aria-label="${esc(t("logs_level_label"))}">
              <option value="debug" ${curLevel === "debug" ? "selected" : ""}>debug</option>
              <option value="info" ${curLevel === "info" ? "selected" : ""}>info</option>
              <option value="warn" ${curLevel === "warn" ? "selected" : ""}>warn</option>
              <option value="error" ${curLevel === "error" ? "selected" : ""}>error</option>
            </select>
          </label>
          <label class="log-ctrl-field">
            <input id="chkLogFile" type="checkbox" ${fileEnabled ? "checked" : ""} />
            <span>${esc(t("logs_file_logging"))}</span>
          </label>
          <div class="log-status-meta" id="logStatusMeta">
            <span class="badge ${logging.fileEnabled ? "ok" : ""}" id="logFileBadge">${esc(fileBadgeText)}</span>
            <span class="badge" id="logRingBadge">${esc(ringBadgeText)}</span>
            ${logging.lastError ? `<span class="badge fail" id="logLastError">${esc(logging.lastError)}</span>` : ""}
          </div>
        </div>
        <div class="toolbar log-filter-bar" id="logFilterBar">
          <select id="logFilterLevel" aria-label="${esc(t("logs_level_label"))}">
            <option value="" ${state.logFilterLevel === "" ? "selected" : ""}>${esc(t("logs_filter_all"))}</option>
            <option value="debug" ${state.logFilterLevel === "debug" ? "selected" : ""}>${esc(t("logs_filter_debug"))}</option>
            <option value="info" ${state.logFilterLevel === "info" ? "selected" : ""}>${esc(t("logs_filter_info"))}</option>
            <option value="warn" ${state.logFilterLevel === "warn" ? "selected" : ""}>${esc(t("logs_filter_warn"))}</option>
            <option value="error" ${state.logFilterLevel === "error" ? "selected" : ""}>${esc(t("logs_filter_error"))}</option>
          </select>
          <select id="logFilterComponent" aria-label="${esc(t("logs_filter_all_comp"))}">
            ${compOptionsHtml}
          </select>
          <input id="logFilterSearch" type="search" value="${esc(state.logFilterSearch)}" placeholder="${esc(t("logs_search_ph"))}" style="flex:1;min-width:180px" />
          <span class="badge" id="logMatchCount">${esc(t("logs_count_label", { shown: filtered.length, total: totalCount }))}</span>
          <button class="btn btn-sm" id="btnLogsRefresh">${esc(t("logs_refresh"))}</button>
          <button class="btn btn-sm btn-danger" id="btnLogsClear">${esc(t("logs_clear"))}</button>
          <button class="btn btn-sm" id="btnLogsDownload">${esc(t("logs_download"))}</button>
          <button class="btn btn-sm" id="btnLogsDownloadFile">${esc(t("logs_download_file"))}</button>
        </div>
        <div class="log-box" id="logBoxOutput">${logsHtml}</div>
      </div>`;

    if ($("logConflictBanner")) {
      $("logConflictBanner").textContent = logConflictMsg;
    }
    if ($("btnLogConflictApply")) {
      $("btnLogConflictApply").onclick = async () => {
        await saveSettingsForm("logging", { confirmConflict: true });
      };
    }
    $("tabLiveLogs").onclick = async () => {
      state.logsTab = "live";
      try { await hydrateLogs(); } catch {}
      if (W.connectLogSSE) W.connectLogSSE();
      W.renderView();
    };
    $("tabAuditLogs").onclick = async () => {
      state.logsTab = "audit";
      if (W.closeLogSSE) W.closeLogSSE();
      try { state.auditList = asArray(await api("GET", "/api/v1/audit?limit=100")); } catch {}
      W.renderView();
    };
    $("selLogLevel").onchange = async (e) => {
      const nextLevel = String(e?.target?.value ?? $("selLogLevel").value ?? "").toLowerCase();
      await saveSettingsForm("logging", {
        overrideValues: { logLevel: nextLevel },
        successToast: t("toast_log_level_updated", { level: nextLevel }),
      });
    };
    $("chkLogFile").onchange = async (e) => {
      const nextEnabled = e?.target ? Boolean(e.target.checked) : Boolean($("chkLogFile").checked);
      await saveSettingsForm("logging", {
        overrideValues: { logFileEnabled: nextEnabled },
        successToast: t("toast_log_file_updated"),
      });
    };
    $("logFilterLevel").onchange = (e) => {
      state.logFilterLevel = String(e?.target?.value ?? $("logFilterLevel").value ?? "").toLowerCase();
      updateLogsOutput();
    };
    $("logFilterComponent").onchange = (e) => {
      state.logFilterComponent = String(e?.target?.value ?? $("logFilterComponent").value ?? "");
      updateLogsOutput();
    };
    $("logFilterSearch").oninput = (e) => {
      state.logFilterSearch = String(e?.target?.value ?? $("logFilterSearch").value ?? "");
      updateLogsOutput();
    };
    $("btnLogsRefresh").onclick = async () => {
      try {
        await fetchLogs(undefined, { replace: true, limit: 500 });
        updateLogsOutput();
        await loadSnapshot();
      } catch (err) { toast(err.message, true); }
    };
    $("btnLogsClear").onclick = async () => {
      try {
        const clearSeqBefore = state.logsClearSeq;
        invalidateLogQueries();
        await api("DELETE", "/api/v1/logs");
        invalidateLogQueries();
        if (state.logsClearSeq === clearSeqBefore) {
          state.logsList = [];
        }
        state.logsHydrated = true;
        updateLogsOutput();
        toast(t("toast_logs_cleared"));
        await loadSnapshot();
      } catch (err) { toast(err.message, true); }
    };
    $("btnLogsDownload").onclick = () => {
      const lines = getFilteredLogs().map(formatLogEntryText).join("\n");
      downloadFile("networkhelper-core.log", lines ? lines + "\n" : "", "text/plain;charset=utf-8");
    };
    if ($("btnLogsDownloadFile")) {
      $("btnLogsDownloadFile").onclick = async () => {
        try {
          const text = await api("GET", "/api/v1/logs/download?file=core.log", undefined, { rawText: true });
          downloadFile("core.log", text, "text/plain;charset=utf-8");
        } catch (err) { toast(err.message, true); }
      };
    }
  }

  function renderSettingsView(root) {
    const webuiCfg = state.webuiCfg;
    if (webuiCfg.authActive && !token()) {
      root.innerHTML = `
        <div class="card">
          <h3 style="margin-bottom:8px">${esc(t("auth_modal_title"))}</h3>
          <p style="margin-bottom:14px;color:var(--muted)">${esc(t("auth_required_banner"))}</p>
          <button class="btn btn-primary" id="btnSignInRecover">${esc(t("auth_submit"))}</button>
        </div>`;
      $("btnSignInRecover").onclick = W.openAuthModal;
      return;
    }
    const unauthLocked = !webuiCfg.authActive;
    const lockedAttr = unauthLocked ? "disabled" : "";
    const snap = state.snapshot;
    let advCard = "";
    if (snap) {
      const preferFamily = snap.config?.probe?.preferFamily || "dual";
      const proxySniMode = snap.config?.proxy?.sniMode || snap.proxy?.sniMode || "auto";
      const respTimeout = typeof snap.config?.proxy?.responseHeaderTimeoutSec === "number" ? snap.config.proxy.responseHeaderTimeoutSec : 0;
      const dnsCfg = snap.config?.dnsServer || snap.dnsServer || {};
      const dnsEnabled = Boolean(dnsCfg.enabled);
      const dnsListen = dnsCfg.listen || "127.0.0.1:53";
      const dnsSt = snap.dnsServer || {};
      const dnsBadge = dnsSt.running
        ? `<span class="badge ok">${esc(t("status_running"))} (${esc(dnsSt.queries || 0)} q / ${esc(dnsSt.ruleHits || 0)} hit)</span>`
        : `<span class="badge">${esc(t("status_stopped"))}</span>`;
      advCard = `
      <div class="card" style="margin-top:14px" id="advancedSettingsCard">
        <div style="display:flex;justify-content:space-between;align-items:center;margin-bottom:8px;flex-wrap:wrap;gap:8px">
          <h3>${esc(t("adv_title"))}</h3>
          ${dnsBadge}
        </div>
        <p style="margin-bottom:12px;color:var(--muted);font-size:12.5px">${esc(t("adv_subtitle"))}</p>
        ${dnsSt.lastError ? `<div class="badge fail" style="display:block;margin-bottom:10px;border-radius:8px;padding:8px">${esc(dnsSt.lastError)}</div>` : ""}
        <div style="display:grid;grid-template-columns:repeat(auto-fit,minmax(240px,1fr));gap:12px;margin-bottom:12px">
          <label style="display:flex;flex-direction:column;gap:4px">
            <span style="font-size:12px;color:var(--muted)">${esc(t("adv_prefer_family"))}</span>
            <select id="advPreferFamily">
              <option value="dual" ${preferFamily === "dual" ? "selected" : ""}>dual</option>
              <option value="ipv4" ${preferFamily === "ipv4" ? "selected" : ""}>ipv4</option>
              <option value="ipv6" ${preferFamily === "ipv6" ? "selected" : ""}>ipv6</option>
              <option value="ipv4_only" ${preferFamily === "ipv4_only" ? "selected" : ""}>ipv4_only</option>
              <option value="ipv6_only" ${preferFamily === "ipv6_only" ? "selected" : ""}>ipv6_only</option>
            </select>
          </label>
          <label style="display:flex;flex-direction:column;gap:4px">
            <span style="font-size:12px;color:var(--muted)">${esc(t("adv_proxy_sni_mode"))}</span>
            <select id="advProxySniMode">
              <option value="auto" ${proxySniMode === "auto" ? "selected" : ""}>auto</option>
              <option value="real" ${proxySniMode === "real" ? "selected" : ""}>real</option>
              <option value="random" ${proxySniMode === "random" ? "selected" : ""}>random</option>
              <option value="empty" ${proxySniMode === "empty" ? "selected" : ""}>empty</option>
              <option value="fragment" ${proxySniMode === "fragment" ? "selected" : ""}>fragment</option>
            </select>
          </label>
          <label style="display:flex;flex-direction:column;gap:4px">
            <span style="font-size:12px;color:var(--muted)">${esc(t("adv_proxy_resp_timeout"))}</span>
            <input id="advProxyRespTimeout" type="number" min="0" max="86400" value="${esc(respTimeout)}" />
          </label>
          <label style="display:flex;flex-direction:column;gap:4px">
            <span style="font-size:12px;color:var(--muted)">${esc(t("adv_dns_listen"))}</span>
            <input id="advDnsListen" value="${esc(dnsListen)}" placeholder="127.0.0.1:53" />
          </label>
        </div>
        <div class="toolbar" style="margin-bottom:0;flex-wrap:wrap;gap:10px">
          <label style="display:flex;align-items:center;gap:6px"><input id="advDnsEnabled" type="checkbox" ${dnsEnabled ? "checked" : ""} /> ${esc(t("adv_dns_enabled"))}</label>
          <button class="btn btn-primary" id="btnSaveAdvanced">${esc(t("adv_save"))}</button>
        </div>
      </div>`;
    }
    root.innerHTML = `
      <div class="card">
        <div style="display:flex;justify-content:space-between;align-items:center;margin-bottom:8px">
          <h3>${esc(t("settings_title"))}</h3>
          <span class="badge ${webuiCfg.authActive ? "warn" : "ok"}">${esc(webuiCfg.authActive ? t("settings_status_auth_on") : t("settings_status_auth_off"))}</span>
        </div>
        <p style="margin-bottom:10px;color:var(--muted);font-size:13px">${esc(t("settings_subtitle"))}</p>
        <p style="margin-bottom:14px;color:var(--muted);font-size:12px">${esc(unauthLocked ? t("settings_lan_step_hint") : t("settings_lan_auth_note"))}</p>
        ${webuiCfg.restartRequired ? `<div class="badge warn" style="display:block;margin-bottom:14px;border-radius:8px;padding:10px">${esc(t("settings_restart_banner"))}</div>` : ""}
        <div style="display:grid;grid-template-columns:repeat(auto-fit,minmax(260px,1fr));gap:12px;margin-bottom:14px">
          <label style="display:flex;flex-direction:column;gap:4px">
            <span style="font-size:12px;color:var(--muted)">${esc(t("settings_listen"))}</span>
            <input id="wListen" value="${esc(webuiCfg.listen || "127.0.0.1:35567")}" ${unauthLocked && webuiCfg.allowLan ? "disabled" : ""} />
          </label>
          <label style="display:flex;flex-direction:column;gap:4px">
            <span style="font-size:12px;color:var(--muted)">${esc(t("settings_token"))}</span>
            <input id="wToken" type="password" placeholder="${esc(t("settings_token_ph"))}" ${lockedAttr} />
          </label>
          <label style="display:flex;flex-direction:column;gap:4px">
            <span style="font-size:12px;color:var(--muted)">${esc(t("settings_tls_cert"))}</span>
            <input id="wTlsCert" value="${esc(webuiCfg.tlsCertFile || "")}" ${lockedAttr} />
          </label>
          <label style="display:flex;flex-direction:column;gap:4px">
            <span style="font-size:12px;color:var(--muted)">${esc(t("settings_tls_key"))}</span>
            <input id="wTlsKey" value="${esc(webuiCfg.tlsKeyFile || "")}" ${lockedAttr} />
          </label>
        </div>
        <div class="toolbar">
          <label style="display:flex;align-items:center;gap:6px"><input id="wAllowLan" type="checkbox" ${webuiCfg.allowLan ? "checked" : ""} ${lockedAttr} /> ${esc(t("settings_allow_lan"))}</label>
          <label style="display:flex;align-items:center;gap:6px"><input id="wRequireAuth" type="checkbox" ${webuiCfg.requireAuth ? "checked" : ""} ${unauthLocked && webuiCfg.requireAuth ? "disabled" : ""} /> ${esc(t("settings_require_auth"))}</label>
          <label style="display:flex;align-items:center;gap:6px"><input id="wClearToken" type="checkbox" ${lockedAttr} /> ${esc(t("settings_clear_token"))}</label>
        </div>
        <div class="toolbar" style="margin-bottom:0">
          <button class="btn btn-primary" id="btnSaveWebUI">${esc(t("settings_save"))}</button>
          ${webuiCfg.authActive ? `<button class="btn btn-danger" id="btnSignOut">${esc(t("auth_signout"))}</button>` : ""}
        </div>
      </div>${advCard}`;
    markDirtyOnInput(["wListen", "wToken", "wTlsCert", "wTlsKey", "wAllowLan", "wRequireAuth", "wClearToken"]);
    $("wAllowLan").onchange = () => {
      state.viewFormDirty = true;
      if ($("wAllowLan").checked) {
        $("wRequireAuth").checked = true;
      }
    };
    $("btnSaveWebUI").onclick = async () => {
      try {
        const payload = {};
        if (!(unauthLocked && webuiCfg.allowLan)) {
          payload.listen = $("wListen").value.trim();
        }
        if (!(unauthLocked && webuiCfg.requireAuth)) {
          payload.requireAuth = $("wRequireAuth").checked;
        }
        if (!unauthLocked) {
          payload.allowLan = $("wAllowLan").checked;
          payload.clearToken = $("wClearToken").checked;
          payload.tlsCertFile = $("wTlsCert").value.trim();
          payload.tlsKeyFile = $("wTlsKey").value.trim();
        }
        const tokVal = $("wToken").value.trim();
        if (tokVal && !payload.clearToken && !unauthLocked) {
          payload.token = tokVal;
        }
        state.webuiCfg = { ...DEFAULT_WEBUI_CFG, ...(await api("PATCH", "/webui/config", payload)) };
        state.viewFormDirty = false;
        toast(t("toast_settings_saved"));
        W.renderView();
      } catch (e) { toast(e.message, true); }
    };
    if ($("btnSaveAdvanced")) {
      markDirtyOnInput(["advPreferFamily", "advProxySniMode", "advProxyRespTimeout", "advDnsEnabled", "advDnsListen"]);
      $("btnSaveAdvanced").onclick = async () => {
        try {
          const timeoutSec = parseStrictInt($("advProxyRespTimeout").value);
          if (!Number.isInteger(timeoutSec) || timeoutSec < 0 || timeoutSec > 86400) {
            toast(t("err_adv_timeout_range"), true);
            return;
          }
          const dnsListen = ($("advDnsListen").value || "").trim() || "127.0.0.1:53";
          await api("PATCH", "/api/v1/config", {
            expectedVersion: state.snapshot?.configVersion,
            preferFamily: $("advPreferFamily").value,
            proxySniMode: $("advProxySniMode").value,
            proxyResponseHeaderTimeoutSec: timeoutSec,
            dnsServer: {
              enabled: Boolean($("advDnsEnabled").checked),
              listen: dnsListen,
            },
          });
          state.viewFormDirty = false;
          toast(t("toast_adv_saved"));
          await loadSnapshot();
        } catch (e) { toast(e.message, true); }
      };
    }
    if ($("btnSignOut")) {
      $("btnSignOut").onclick = () => {
        sessionStorage.removeItem("nh_webui_token");
        clearSessionState(true);
        W.openAuthModal();
      };
    }
  }

  Object.assign(W, {
    captureMountedFormDrafts,
    syncSettingsFormDrafts,
    saveSettingsForm,
    renderProxyView,
    renderSchedulerView,
    renderDoctorView,
    renderLogsView,
    updateLogsOutput,
    renderSettingsView,
  });
})();
