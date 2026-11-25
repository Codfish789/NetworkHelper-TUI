(() => {
  const I18N = window.NH_I18N;

  // Capture optional ephemeral session token from URL fragment and strip from browser history immediately.
  if (location.hash.includes("token=")) {
    const params = new URLSearchParams(location.hash.slice(1));
    const tok = params.get("token");
    if (tok) {
      sessionStorage.setItem("nh_webui_token", tok);
      history.replaceState(null, "", location.pathname + location.search);
    }
  }

  let lang = I18N.normalize(localStorage.getItem("nh_lang") || navigator.language || "en-US");
  let theme = localStorage.getItem("nh_theme") || "dark";
  document.documentElement.setAttribute("data-theme", theme);
  document.documentElement.lang = lang;

  const DEFAULT_WEBUI_CFG = {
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

  let activeView = "overview";
  let logsTab = "live";
  let snapshot = null;
  let webuiCfg = { ...DEFAULT_WEBUI_CFG };
  let backupsList = [];
  let doctorReport = null;
  let logsList = [];
  let auditList = [];
  let resolverBench = [];
  let lastEventCursor = 0;
  let lastInstanceId = "";
  let refreshTimer = null;
  let sse = null;
  let sseReconnectTimer = null;
  let sseBackoffMs = 1500;
  let navSeq = 0;
  let navAbort = null;
  let viewFormDirty = false;
  let pendingBgRender = false;

  const $ = (id) => document.getElementById(id);
  const t = (key, params) => I18N.t(lang, key, params);
  const token = () => sessionStorage.getItem("nh_webui_token") || "";
  const asArray = (v) => (Array.isArray(v) ? v : []);

  function toast(msg, isErr = false) {
    const el = document.createElement("div");
    el.className = "toast" + (isErr ? " err" : "");
    el.textContent = msg;
    $("toastStack").appendChild(el);
    setTimeout(() => el.remove(), 3800);
  }

  function esc(s) {
    return String(s ?? "").replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]));
  }

  function closeModal() {
    $("modalBackdrop").classList.add("hidden");
  }

  function closeSSE() {
    if (sseReconnectTimer) {
      clearTimeout(sseReconnectTimer);
      sseReconnectTimer = null;
    }
    if (sse) {
      sse.close();
      sse = null;
    }
  }

  function clearSessionState(preserveAuthActive = false) {
    closeSSE();
    if (refreshTimer) {
      clearTimeout(refreshTimer);
      refreshTimer = null;
    }
    snapshot = null;
    backupsList = [];
    doctorReport = null;
    logsList = [];
    auditList = [];
    resolverBench = [];
    lastEventCursor = 0;
    lastInstanceId = "";
    viewFormDirty = false;
    pendingBgRender = false;
    webuiCfg = {
      ...DEFAULT_WEBUI_CFG,
      authActive: preserveAuthActive ? true : webuiCfg.authActive,
      requireAuth: preserveAuthActive ? true : webuiCfg.requireAuth,
    };
    $("coreVersion").textContent = "Disconnected";
    $("modeBadge").textContent = "MODE: --";
    $("hostsBadge").textContent = "HOSTS: --";
    $("hostsBadge").className = "badge";
    $("jobBanner").classList.add("hidden");
    $("sseBadge").textContent = t("sse_connecting");
    renderView();
  }

  function isUserEditingForm() {
    if (viewFormDirty) return true;
    const active = document.activeElement;
    const root = $("viewContainer");
    if (!active || !root || !root.contains(active)) return false;
    return active.tagName === "INPUT" || active.tagName === "TEXTAREA" || active.tagName === "SELECT";
  }

  function scheduleSSEReconnect() {
    if (sseReconnectTimer) return;
    if (webuiCfg.authActive && !token()) return;
    const delay = sseBackoffMs;
    sseBackoffMs = Math.min(sseBackoffMs * 2, 30000);
    sseReconnectTimer = setTimeout(() => {
      sseReconnectTimer = null;
      connectSSE();
    }, delay);
  }

  function openAuthModal() {
    $("modalTitle").textContent = t("auth_modal_title");
    $("modalBody").innerHTML = `
      <p style="margin-bottom:12px;color:var(--muted)">${esc(t("auth_modal_desc"))}</p>
      <input id="authTokenInput" type="password" placeholder="${esc(t("auth_token_ph"))}" style="width:100%" />
    `;
    $("modalFoot").innerHTML = `
      <button class="btn" id="btnAuthCancel">${esc(t("modal_close"))}</button>
      <button class="btn btn-primary" id="btnAuthSubmit">${esc(t("auth_submit"))}</button>
    `;
    $("modalBackdrop").classList.remove("hidden");
    $("btnAuthCancel").onclick = closeModal;
    const submit = async () => {
      const val = ($("authTokenInput").value || "").trim();
      if (!val) return;
      sessionStorage.setItem("nh_webui_token", val);
      closeModal();
      await loadWebUIConfig();
      await loadSnapshot();
      await connectSSE();
    };
    $("btnAuthSubmit").onclick = submit;
    $("authTokenInput").onkeydown = (e) => { if (e.key === "Enter") submit(); };
    setTimeout(() => { const inp = $("authTokenInput"); if (inp) inp.focus(); }, 30);
  }

  async function api(method, path, body, opts = {}) {
    const headers = {
      Accept: opts.rawText ? "*/*" : "application/json",
      "Accept-Language": lang,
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
    if (res.status === 401) {
      sessionStorage.removeItem("nh_webui_token");
      clearSessionState(true);
      openAuthModal();
    }
    if (opts.rawText) {
      if (!res.ok) throw new Error(text || `HTTP ${res.status}`);
      return text;
    }
    let parsed = null;
    try { parsed = text ? JSON.parse(text) : null; } catch {}
    if (!res.ok) {
      const msg = parsed?.error?.message || text || `HTTP ${res.status}`;
      throw new Error(msg);
    }
    return parsed;
  }

  async function loadWebUIConfig(signal) {
    try {
      const cfg = await api("GET", "/webui/config", undefined, { signal });
      if (cfg) webuiCfg = { ...DEFAULT_WEBUI_CFG, ...cfg };
    } catch {}
  }

  function applyLocale() {
    document.documentElement.lang = lang;
    const sel = $("langSelect");
    if (sel) sel.value = lang;
    document.querySelectorAll("[data-i18n]").forEach((el) => {
      const k = el.getAttribute("data-i18n");
      if (k) el.textContent = t(k);
    });
    updateChrome();
    renderView();
  }

  function scheduleRefresh() {
    if (refreshTimer) return;
    refreshTimer = setTimeout(async () => {
      refreshTimer = null;
      await loadSnapshot(true);
    }, 250);
  }

  async function loadBackups(signal) {
    try {
      const list = await api("GET", "/api/v1/hosts/backups", undefined, { signal });
      backupsList = asArray(list);
    } catch {}
  }

  async function loadSnapshot(fromBackground = false) {
    try {
      const next = await api("GET", "/api/v1/snapshot");
      if (!next) return;
      next.rules = asArray(next.rules);
      next.groups = asArray(next.groups);
      next.subscriptions = asArray(next.subscriptions);
      next.lastResults = asArray(next.lastResults);
      if (next.hosts) next.hosts.entries = asArray(next.hosts.entries);
      const nextInstance = next.info?.instanceId || "";
      const instanceChanged = Boolean(lastInstanceId && nextInstance && nextInstance !== lastInstanceId);
      if (nextInstance) lastInstanceId = nextInstance;
      snapshot = next;
      if (instanceChanged) {
        lastEventCursor = typeof snapshot.eventCursor === "number" ? snapshot.eventCursor : 0;
        connectSSE();
      } else if (typeof snapshot.eventCursor === "number" && snapshot.eventCursor > lastEventCursor) {
        lastEventCursor = snapshot.eventCursor;
      }
      if (activeView === "overview") {
        await loadBackups();
      }
      updateChrome();
      if (fromBackground && isUserEditingForm()) {
        pendingBgRender = true;
      } else {
        pendingBgRender = false;
        renderView();
      }
    } catch (e) {
      if (!fromBackground) {
        toast("Snapshot failed: " + e.message, true);
      }
    }
  }

  function updateChrome() {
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

  async function connectSSE() {
    closeSSE();
    const cursor = lastEventCursor || (snapshot ? snapshot.eventCursor : 0) || 0;
    let url = `/api/v1/events?cursor=${encodeURIComponent(String(cursor))}`;
    if (webuiCfg.authActive) {
      if (!token()) return;
      try {
        const ticketRes = await api("POST", "/webui/sse-ticket", {});
        url += `&ticket=${encodeURIComponent(ticketRes.ticket)}`;
      } catch {
        $("sseBadge").textContent = t("sse_reconnecting");
        scheduleSSEReconnect();
        return;
      }
    }

    sse = new EventSource(url);
    sse.onopen = () => {
      sseBackoffMs = 1500;
      $("sseBadge").textContent = t("sse_live");
    };
    sse.onerror = () => {
      $("sseBadge").textContent = t("sse_reconnecting");
      // Always close and reconnect manually so we advance ?cursor= to lastEventCursor
      // (avoiding stale replay) and obtain a fresh single-use ticket when auth is enabled.
      if (sse) {
        sse.close();
        sse = null;
      }
      scheduleSSEReconnect();
    };
    const handle = (ev) => {
      try {
        const env = JSON.parse(ev.data);
        if (env.instanceId && lastInstanceId && env.instanceId !== lastInstanceId) {
          lastInstanceId = env.instanceId;
          lastEventCursor = 0;
          loadSnapshot(true);
          connectSSE();
          return;
        }
        if (env.type === "resync_required") {
          lastEventCursor = 0;
          loadSnapshot(true);
          connectSSE();
          return;
        }
        if (typeof env.seq === "number" && env.seq > lastEventCursor) {
          lastEventCursor = env.seq;
        }
        if (env.type === "job.completed" && env.payload?.kind === "preview" && env.payload?.report?.planId) {
          openPreviewModal(env.payload.report);
        }
        if (env.type === "job.completed" && env.payload?.kind === "health" && env.payload?.source === "webui" && env.payload?.report) {
          openHealthModal(env.payload.report);
        }
        if (env.type === "job.completed" && env.payload?.kind === "resolvers" && Array.isArray(env.payload?.report)) {
          resolverBench = env.payload.report;
        }
        if (env.type === "job.failed" && env.payload) {
          const msg = env.payload.error?.message || env.payload.message || "Job failed";
          toast(`${env.payload.kind || "job"}: ${msg}`, true);
        }
        if ((env.type === "job.progress" || env.type === "job.canceling") && env.payload && snapshot) {
          snapshot.activeJob = env.payload;
          updateChrome();
          return;
        }
        if (env.type === "log.entry" && env.payload) {
          logsList.push(env.payload);
          if (logsList.length > 500) logsList.shift();
          if (activeView === "logs" && logsTab === "live") renderView();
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
      "subscriptions.updated", "subscription.synced",
      "ip_update.started", "ip_update.stopped", "ip_update.event",
      "log.entry", "resync_required",
    ].forEach((evType) => {
      sse.addEventListener(evType, handle);
    });
  }

  function openPreviewModal(plan) {
    $("modalTitle").textContent = t("modal_preview_title", { id: plan.planId });
    const sum = plan.summary || { added: 0, replaced: 0, removed: 0, unchanged: 0 };
    const rows = asArray(plan.changes).map((c) => `
      <tr>
        <td><span class="badge ${c.action === "add" || c.action === "replace" ? "ok" : c.action === "remove" ? "fail" : ""}">${esc(c.action)}</span></td>
        <td>${esc(c.domain)}</td>
        <td>${esc(c.oldIp || "-")}</td>
        <td>${esc(c.newIp || "-")}</td>
      </tr>`).join("");

    $("modalBody").innerHTML = `
      <p style="margin-bottom:12px;color:var(--muted)">
        +<strong>${esc(sum.added)}</strong> · ~<strong>${esc(sum.replaced)}</strong> · -<strong>${esc(sum.removed)}</strong> · =<strong>${esc(sum.unchanged)}</strong>
      </p>
      <table><thead><tr><th>${esc(t("th_action"))}</th><th>${esc(t("th_domain"))}</th><th>${esc(t("th_current_ip"))}</th><th>${esc(t("th_planned_ip"))}</th></tr></thead><tbody>${rows || `<tr><td colspan="4">${esc(t("modal_no_changes"))}</td></tr>`}</tbody></table>
    `;
    $("modalFoot").innerHTML = `
      <button class="btn" id="btnCancelModal">${esc(t("modal_close"))}</button>
      <button class="btn btn-primary" id="btnConfirmCommit">${esc(t("modal_commit"))}</button>
    `;
    $("modalBackdrop").classList.remove("hidden");
    $("btnCancelModal").onclick = closeModal;
    $("btnConfirmCommit").onclick = async () => {
      try {
        const out = await api("POST", `/api/v1/apply/previews/${encodeURIComponent(plan.planId)}/commit`, {});
        toast(`Applied ${out.entryCount} (DNS flush: ${out.flush?.status || "ok"})`);
        closeModal();
        await loadSnapshot();
      } catch (e) {
        toast(e.message, true);
      }
    };
  }

  function openHealthModal(rep) {
    $("modalTitle").textContent = t("health_modal_title");
    const items = asArray(rep.items);
    const rows = items.map((it) => `
      <tr>
        <td><span class="badge ${it.healthy ? "ok" : "fail"}">${it.healthy ? "OK" : "BAD"}</span></td>
        <td>${esc(it.domain)}</td>
        <td><code>${esc(it.ip || "-")}</code></td>
        <td>${esc(typeof it.latencyMs === "number" ? it.latencyMs.toFixed(1) + " ms" : "-")}</td>
        <td>${esc(it.error || "-")}</td>
      </tr>`).join("");
    $("modalBody").innerHTML = `
      <p style="margin-bottom:12px;color:var(--muted)">${esc(t("health_summary", { healthy: rep.healthy || 0, total: rep.total || 0 }))}</p>
      <table><thead><tr><th>${esc(t("th_status"))}</th><th>${esc(t("th_domain"))}</th><th>${esc(t("th_ip"))}</th><th>${esc(t("th_latency"))}</th><th>${esc(t("th_result_err"))}</th></tr></thead><tbody>${rows || `<tr><td colspan="5">${esc(t("modal_no_changes"))}</td></tr>`}</tbody></table>
    `;
    $("modalFoot").innerHTML = `<button class="btn" id="btnCloseHealth">${esc(t("modal_close"))}</button>`;
    $("modalBackdrop").classList.remove("hidden");
    $("btnCloseHealth").onclick = closeModal;
  }

  function openSubPreviewModal(prev) {
    $("modalTitle").textContent = t("subs_preview_title", { id: prev.subscriptionId || "" });
    const sigBadge = typeof prev.signatureValid === "boolean"
      ? ` · <span class="badge ${prev.signatureValid ? "ok" : "fail"}">${esc(prev.signatureValid ? t("subs_sig_valid") : t("subs_sig_invalid"))}</span>`
      : "";
    const listBlock = (label, arr, cls) => (Array.isArray(arr) && arr.length)
      ? `<p style="margin:6px 0"><span class="badge ${cls}">${esc(label)} (${esc(arr.length)})</span> <code>${esc(arr.join(", "))}</code></p>`
      : "";
    $("modalBody").innerHTML = `
      <p style="margin-bottom:10px;color:var(--muted)">SHA-256: <code>${esc(prev.sha256 || "-")}</code> · Incoming: <strong>${esc(prev.incomingRules || 0)}</strong>${prev.customIpsCount ? ` · Custom IPs: <strong>${esc(prev.customIpsCount)}</strong>` : ""}${sigBadge}</p>
      ${listBlock("Added", prev.addedIds, "ok")}
      ${listBlock("Updated", prev.updatedIds, "warn")}
      ${listBlock("Removed", prev.removedIds, "fail")}
      ${(!prev.addedIds?.length && !prev.updatedIds?.length && !prev.removedIds?.length) ? `<p style="color:var(--muted)">${esc(t("modal_no_changes"))}</p>` : ""}
    `;
    $("modalFoot").innerHTML = `<button class="btn" id="btnCloseSubPrev">${esc(t("modal_close"))}</button>`;
    $("modalBackdrop").classList.remove("hidden");
    $("btnCloseSubPrev").onclick = closeModal;
  }

  function openImportRulesModal() {
    $("modalTitle").textContent = t("rules_import_title");
    $("modalBody").innerHTML = `
      <div style="display:flex;flex-direction:column;gap:10px">
        <input id="impUrl" placeholder="${esc(t("rules_import_url_ph"))}" />
        <textarea id="impYaml" rows="10" placeholder="${esc(t("rules_import_yaml_ph"))}" style="width:100%;background:var(--panel-alt);color:var(--text);border:1px solid var(--border);border-radius:8px;padding:10px;font-family:monospace"></textarea>
      </div>
    `;
    $("modalFoot").innerHTML = `
      <button class="btn" id="btnImpCancel">${esc(t("modal_close"))}</button>
      <button class="btn btn-primary" id="btnImpGo">${esc(t("rules_import_submit"))}</button>
    `;
    $("modalBackdrop").classList.remove("hidden");
    $("btnImpCancel").onclick = closeModal;
    $("btnImpGo").onclick = async () => {
      try {
        const res = await api("POST", "/api/v1/rules/import", {
          url: $("impUrl").value.trim(),
          content: $("impYaml").value,
        });
        toast(t("toast_rules_imported", { count: res.imported || 0 }));
        closeModal();
        await loadSnapshot();
      } catch (e) { toast(e.message, true); }
    };
  }

  function renderView() {
    const root = $("viewContainer");
    const markDirtyOnInput = (ids) => {
      ids.forEach((id) => {
        const el = $(id);
        if (!el) return;
        el.addEventListener("input", () => { viewFormDirty = true; });
        el.addEventListener("change", () => { viewFormDirty = true; });
      });
    };

    if (activeView === "settings") {
      if (webuiCfg.authActive && !token()) {
        root.innerHTML = `
          <div class="card">
            <h3 style="margin-bottom:8px">${esc(t("auth_modal_title"))}</h3>
            <p style="margin-bottom:14px;color:var(--muted)">${esc(t("auth_required_banner"))}</p>
            <button class="btn btn-primary" id="btnSignInRecover">${esc(t("auth_submit"))}</button>
          </div>`;
        $("btnSignInRecover").onclick = openAuthModal;
        return;
      }
      const unauthLocked = !webuiCfg.authActive;
      const lockedAttr = unauthLocked ? "disabled" : "";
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
              <input id="wListen" value="${esc(webuiCfg.listen || "127.0.0.1:35567")}" />
            </label>
            <label style="display:flex;flex-direction:column;gap:4px">
              <span style="font-size:12px;color:var(--muted)">${esc(t("settings_token"))}</span>
              <input id="wToken" type="password" placeholder="${esc(t("settings_token_ph"))}" ${unauthLocked && webuiCfg.tokenConfigured ? "disabled" : ""} />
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
            <label style="display:flex;align-items:center;gap:6px"><input id="wRequireAuth" type="checkbox" ${webuiCfg.requireAuth ? "checked" : ""} /> ${esc(t("settings_require_auth"))}</label>
            <label style="display:flex;align-items:center;gap:6px"><input id="wClearToken" type="checkbox" ${lockedAttr} /> ${esc(t("settings_clear_token"))}</label>
          </div>
          <div class="toolbar" style="margin-bottom:0">
            <button class="btn btn-primary" id="btnSaveWebUI">${esc(t("settings_save"))}</button>
            ${webuiCfg.authActive ? `<button class="btn btn-danger" id="btnSignOut">${esc(t("auth_signout"))}</button>` : ""}
          </div>
        </div>`;
      markDirtyOnInput(["wListen", "wToken", "wTlsCert", "wTlsKey", "wAllowLan", "wRequireAuth", "wClearToken"]);
      $("wAllowLan").onchange = () => {
        viewFormDirty = true;
        if ($("wAllowLan").checked) {
          $("wRequireAuth").checked = true;
        }
      };
      $("btnSaveWebUI").onclick = async () => {
        try {
          const payload = {
            listen: $("wListen").value.trim(),
            requireAuth: $("wRequireAuth").checked,
          };
          if (!unauthLocked) {
            payload.allowLan = $("wAllowLan").checked;
            payload.clearToken = $("wClearToken").checked;
            payload.tlsCertFile = $("wTlsCert").value.trim();
            payload.tlsKeyFile = $("wTlsKey").value.trim();
          }
          const tokVal = $("wToken").value.trim();
          if (tokVal && !payload.clearToken) {
            payload.token = tokVal;
          }
          webuiCfg = { ...DEFAULT_WEBUI_CFG, ...(await api("PATCH", "/webui/config", payload)) };
          viewFormDirty = false;
          toast(t("toast_settings_saved"));
          renderView();
        } catch (e) { toast(e.message, true); }
      };
      if ($("btnSignOut")) {
        $("btnSignOut").onclick = () => {
          sessionStorage.removeItem("nh_webui_token");
          clearSessionState(true);
          openAuthModal();
        };
      }
      return;
    }

    if (!snapshot) {
      if (webuiCfg.authActive && !token()) {
        root.innerHTML = `
          <div class="card">
            <h3 style="margin-bottom:8px">${esc(t("auth_modal_title"))}</h3>
            <p style="margin-bottom:14px;color:var(--muted)">${esc(t("auth_required_banner"))}</p>
            <button class="btn btn-primary" id="btnSignInRecover">${esc(t("auth_submit"))}</button>
          </div>`;
        $("btnSignInRecover").onclick = openAuthModal;
        return;
      }
      root.innerHTML = `<div class="card">${esc(t("connecting_core"))}</div>`;
      return;
    }

    if (activeView === "overview") {
      const rules = asArray(snapshot.rules);
      const groups = asArray(snapshot.groups);
      const enabledCount = rules.filter((r) => r.enabled).length;
      const modes = snapshot.modes || { hostsOptimize: true, sniGuard: false, effectiveMode: "hosts_optimize" };
      const entryRows = asArray(snapshot.hosts?.entries).map((e) => `<tr><td>${esc(e.domain)}</td><td><code>${esc(e.ip)}</code></td><td>${esc(e.ruleId || "-")}</td></tr>`).join("");
      const backupRows = asArray(backupsList).map((b) => `
        <tr>
          <td><code>${esc(b.id)}</code></td>
          <td>${esc((b.createdAt || "").slice(0, 19).replace("T", " "))}</td>
          <td>${esc(Number(b.sizeBytes || 0))} B</td>
          <td><button class="btn btn-sm" data-restore-backup="${esc(b.id)}">${esc(t("backups_restore_btn"))}</button></td>
        </tr>`).join("");
      root.innerHTML = `
        <div class="card">
          <h3 style="margin-bottom:10px">${esc(t("overview_modes"))}</h3>
          <div class="toolbar" style="margin-bottom:0">
            <label style="display:flex;align-items:center;gap:8px;background:var(--panel-alt);padding:10px 14px;border-radius:8px;border:1px solid var(--border);cursor:pointer">
              <input type="checkbox" id="chkHostsOpt" ${modes.hostsOptimize ? "checked" : ""} />
              <div><strong>${esc(t("mode_ho_title"))}</strong><div style="font-size:11px;color:var(--muted)">${esc(t("mode_ho_desc"))}</div></div>
            </label>
            <label style="display:flex;align-items:center;gap:8px;background:var(--panel-alt);padding:10px 14px;border-radius:8px;border:1px solid var(--border);cursor:pointer">
              <input type="checkbox" id="chkSniGuard" ${modes.sniGuard ? "checked" : ""} />
              <div><strong>${esc(t("mode_sg_title"))}</strong><div style="font-size:11px;color:var(--muted)">${esc(t("mode_sg_desc"))}</div></div>
            </label>
          </div>
        </div>
        <div class="grid-kpi">
          <div class="card"><div class="kpi-label">${esc(t("kpi_hosts"))}</div><div class="kpi-value">${esc(snapshot.hosts.entryCount)}</div><div class="kpi-sub">${esc(snapshot.hosts.path)}</div></div>
          <div class="card"><div class="kpi-label">${esc(t("kpi_rules"))}</div><div class="kpi-value">${esc(enabledCount)} / ${esc(rules.length)}</div><div class="kpi-sub">${esc(t("groups_count", { count: groups.length }))}</div></div>
          <div class="card"><div class="kpi-label">${esc(t("kpi_proxy"))}</div><div class="kpi-value">${esc(snapshot.proxy.running ? t("status_running") : t("status_stopped"))}</div><div class="kpi-sub">${esc(snapshot.proxy.listen)} (${esc(snapshot.proxy.sniMode)})</div></div>
          <div class="card"><div class="kpi-label">${esc(t("kpi_scheduler"))}</div><div class="kpi-value">${esc(snapshot.scheduler.running ? t("status_running") : t("status_stopped"))}</div><div class="kpi-sub">${esc(t("sched_sub", { runs: snapshot.scheduler.runCount, health: snapshot.scheduler.healthCount }))}</div></div>
        </div>
        <div class="card">
          <h3 style="margin-bottom:12px">${esc(t("active_hosts_title"))}</h3>
          <table><thead><tr><th>${esc(t("th_domain"))}</th><th>${esc(t("th_ip"))}</th><th>${esc(t("th_rule"))}</th></tr></thead><tbody>${entryRows || `<tr><td colspan="3" style="color:var(--muted)">${esc(t("empty_hosts"))}</td></tr>`}</tbody></table>
        </div>
        <div class="card">
          <h3 style="margin-bottom:12px">${esc(t("backups_title"))}</h3>
          <table><thead><tr><th>${esc(t("th_backup_id"))}</th><th>${esc(t("th_time"))}</th><th>${esc(t("th_size"))}</th><th>${esc(t("th_actions"))}</th></tr></thead><tbody>${backupRows || `<tr><td colspan="4" style="color:var(--muted)">${esc(t("backups_empty"))}</td></tr>`}</tbody></table>
        </div>`;
      const saveModes = async () => {
        try {
          await api("PATCH", "/api/v1/config", {
            expectedVersion: snapshot.configVersion,
            hostsOptimize: $("chkHostsOpt").checked,
            sniGuard: $("chkSniGuard").checked,
          });
          await loadSnapshot();
          toast(t("toast_modes_updated"));
        } catch (e) { toast(e.message, true); }
      };
      $("chkHostsOpt").onchange = saveModes;
      $("chkSniGuard").onchange = saveModes;
      root.querySelectorAll("[data-restore-backup]").forEach((b) => {
        b.onclick = async () => {
          const id = b.dataset.restoreBackup;
          if (!confirm(t("backups_restore_confirm", { id }))) return;
          try {
            await api("POST", `/api/v1/hosts/restore/${encodeURIComponent(id)}`, {});
            toast(t("toast_backup_restored"));
            await loadSnapshot();
          } catch (e) { toast(e.message, true); }
        };
      });
      return;
    }

    if (activeView === "rules") {
      const rules = asArray(snapshot.rules);
      const groups = asArray(snapshot.groups);
      const grpBtns = groups.map((g) => `
        <div style="display:flex;align-items:center;gap:6px;background:var(--panel-alt);padding:6px 10px;border-radius:8px;border:1px solid var(--border)">
          <span><strong>${esc(g.name)}</strong> (${esc(g.enabled)}/${esc(g.total)})</span>
          <button class="btn btn-sm" data-grp-on="${esc(g.name)}">${esc(t("btn_on"))}</button>
          <button class="btn btn-sm" data-grp-off="${esc(g.name)}">${esc(t("btn_off"))}</button>
        </div>`).join("");
      const rows = rules.map((r) => {
        const doms = asArray(r.domains);
        return `
        <tr>
          <td><input type="checkbox" ${r.enabled ? "checked" : ""} data-toggle-rule="${esc(r.id)}" /></td>
          <td><strong>${esc(r.name)}</strong><div style="font-size:11px;color:var(--muted)">${esc(r.id)}</div></td>
          <td>${esc(r.group)}</td>
          <td><code>${esc(doms.slice(0, 3).join(", "))}${doms.length > 3 ? ` +${esc(doms.length - 3)}` : ""}</code></td>
          <td>
            <button class="btn btn-sm" data-edit-rule="${esc(r.id)}">${esc(t("rules_edit_btn"))}</button>
            <button class="btn btn-sm btn-danger" data-del-rule="${esc(r.id)}">${esc(t("rules_del_btn"))}</button>
          </td>
        </tr>`;
      }).join("");
      root.innerHTML = `
        <div class="card">
          <div style="display:flex;justify-content:space-between;align-items:center;margin-bottom:10px;flex-wrap:wrap;gap:8px">
            <h3>${esc(t("rules_groups_title"))}</h3>
            <div style="display:flex;gap:8px">
              <button class="btn" id="btnRuleImport">${esc(t("rules_import_btn"))}</button>
              <button class="btn" id="btnRuleExport">${esc(t("rules_export_btn"))}</button>
            </div>
          </div>
          <div class="toolbar" style="flex-wrap:wrap;gap:8px">
            <input id="ruleId" placeholder="${esc(t("rules_ph_id"))}" style="width:140px" />
            <input id="ruleName" placeholder="${esc(t("rules_ph_name"))}" style="width:150px" />
            <input id="ruleGroup" placeholder="${esc(t("rules_ph_group"))}" style="width:130px" />
            <input id="ruleDomains" placeholder="${esc(t("rules_ph_domains"))}" style="flex:1;min-width:220px" />
            <input id="ruleStaticIPs" placeholder="${esc(t("rules_ph_static_ips"))}" style="width:200px" />
            <input id="ruleNote" placeholder="${esc(t("rules_ph_note"))}" style="width:160px" />
            <button class="btn btn-primary" id="btnRuleSave">${esc(t("rules_save_btn"))}</button>
          </div>
          <div class="toolbar">${grpBtns}</div>
          <table><thead><tr><th>${esc(t("th_on"))}</th><th>${esc(t("th_rule"))}</th><th>${esc(t("th_group"))}</th><th>${esc(t("th_domains"))}</th><th>${esc(t("th_actions"))}</th></tr></thead><tbody>${rows}</tbody></table>
        </div>`;
      markDirtyOnInput(["ruleId", "ruleName", "ruleGroup", "ruleDomains", "ruleStaticIPs", "ruleNote"]);
      $("btnRuleImport").onclick = openImportRulesModal;
      $("btnRuleExport").onclick = async () => {
        try {
          const yamlText = await api("GET", "/api/v1/rules/export", undefined, { rawText: true });
          const blob = new Blob([yamlText], { type: "text/yaml;charset=utf-8" });
          const a = document.createElement("a");
          a.href = URL.createObjectURL(blob);
          a.download = "networkhelper-rules.yaml";
          a.click();
          setTimeout(() => URL.revokeObjectURL(a.href), 1000);
        } catch (e) { toast(e.message, true); }
      };
      $("btnRuleSave").onclick = async () => {
        try {
          const id = $("ruleId").value.trim();
          const name = $("ruleName").value.trim();
          const group = $("ruleGroup").value.trim() || "Custom";
          const doms = $("ruleDomains").value.split(",").map((s) => s.trim()).filter(Boolean);
          const staticIPs = $("ruleStaticIPs").value.split(",").map((s) => s.trim()).filter(Boolean);
          const note = $("ruleNote").value.trim();
          const existing = rules.find((x) => x.id === id);
          if (existing) {
            await api("PATCH", `/api/v1/rules/${encodeURIComponent(id)}`, {
              name,
              group,
              domains: doms,
              staticIPs,
              note,
            });
          } else {
            await api("POST", "/api/v1/rules", {
              id,
              name,
              group,
              enabled: true,
              domains: doms,
              staticIPs,
              note,
            });
          }
          viewFormDirty = false;
          toast(t("toast_rule_saved"));
          await loadSnapshot();
        } catch (e) { toast(e.message, true); }
      };
      root.querySelectorAll("[data-toggle-rule]").forEach((cb) => {
        cb.onchange = async () => {
          try {
            await api("PATCH", `/api/v1/rules/${encodeURIComponent(cb.dataset.toggleRule)}`, { enabled: cb.checked });
            await loadSnapshot();
          } catch (e) { toast(e.message, true); }
        };
      });
      root.querySelectorAll("[data-edit-rule]").forEach((b) => {
        b.onclick = () => {
          const r = rules.find((x) => x.id === b.dataset.editRule);
          if (!r) return;
          $("ruleId").value = r.id || "";
          $("ruleName").value = r.name || "";
          $("ruleGroup").value = r.group || "";
          $("ruleDomains").value = asArray(r.domains).join(", ");
          $("ruleStaticIPs").value = asArray(r.staticIPs).join(", ");
          $("ruleNote").value = r.note || "";
          viewFormDirty = true;
          $("ruleName").focus();
        };
      });
      root.querySelectorAll("[data-del-rule]").forEach((b) => {
        b.onclick = async () => {
          const id = b.dataset.delRule;
          if (!confirm(t("rules_del_confirm", { id }))) return;
          try {
            await api("DELETE", `/api/v1/rules/${encodeURIComponent(id)}`);
            toast(t("toast_rule_deleted"));
            await loadSnapshot();
          } catch (e) { toast(e.message, true); }
        };
      });
      root.querySelectorAll("[data-grp-on]").forEach((b) => {
        b.onclick = async () => {
          try { await api("POST", "/api/v1/rules/group-toggle", { group: b.dataset.grpOn, enabled: true }); await loadSnapshot(); }
          catch (e) { toast(e.message, true); }
        };
      });
      root.querySelectorAll("[data-grp-off]").forEach((b) => {
        b.onclick = async () => {
          try { await api("POST", "/api/v1/rules/group-toggle", { group: b.dataset.grpOff, enabled: false }); await loadSnapshot(); }
          catch (e) { toast(e.message, true); }
        };
      });
      return;
    }

    if (activeView === "subscriptions") {
      const subs = asArray(snapshot.subscriptions);
      const rows = subs.map((s) => `
        <tr>
          <td><input type="checkbox" ${s.enabled ? "checked" : ""} data-sub-toggle="${esc(s.id)}" /></td>
          <td><strong>${esc(s.name || s.id)}</strong><div style="font-size:11px;color:var(--muted)">${esc(s.id)} ${s.groupPrefix ? `· ${esc(s.groupPrefix)}` : ""}</div></td>
          <td><code style="font-size:11px">${esc(s.url)}</code></td>
          <td>${s.updateIntervalSec > 0 ? `${esc(s.updateIntervalSec)}s` : esc(t("subs_manual"))} · ${esc(s.autoApply ? t("subs_auto_label") : t("subs_pull_label"))}</td>
          <td>${esc(s.ruleCount || 0)}</td>
          <td>${s.lastError ? `<span class="badge fail">${esc(s.lastError)}</span>` : `<span class="badge ok">${esc(s.lastSuccessAt ? s.lastSuccessAt.slice(0, 19).replace("T", " ") : t("subs_ready"))}</span>`}</td>
          <td style="white-space:nowrap">
            <button class="btn btn-sm" data-sub-edit="${esc(s.id)}">${esc(t("subs_edit_btn"))}</button>
            <button class="btn btn-sm" data-sub-prev="${esc(s.id)}">${esc(t("subs_preview_btn"))}</button>
            <button class="btn btn-sm btn-primary" data-sub-sync="${esc(s.id)}">${esc(t("subs_sync_btn"))}</button>
            <button class="btn btn-sm btn-danger" data-sub-del="${esc(s.id)}">${esc(t("subs_del_btn"))}</button>
          </td>
        </tr>`).join("");
      root.innerHTML = `
        <div class="card">
          <div style="display:flex;justify-content:space-between;align-items:center;margin-bottom:12px">
            <h3>${esc(t("subs_title"))}</h3>
            <button class="btn btn-primary" id="btnSubSyncAll">${esc(t("subs_sync_all"))}</button>
          </div>
          <div class="toolbar" style="flex-wrap:wrap;gap:8px;margin-bottom:14px">
            <input id="subId" placeholder="${esc(t("subs_ph_id"))}" style="width:130px" />
            <input id="subName" placeholder="${esc(t("subs_ph_name"))}" style="width:130px" />
            <input id="subUrl" placeholder="${esc(t("subs_ph_url"))}" style="min-width:220px;flex:1" />
            <input id="subInt" type="number" value="3600" min="0" style="width:85px" />
            <input id="subPrefix" placeholder="${esc(t("subs_ph_prefix"))}" style="width:105px" />
            <input id="subSha" placeholder="${esc(t("subs_ph_sha256"))}" style="width:170px" />
            <input id="subPubKey" placeholder="${esc(t("subs_ph_ed25519_pub"))}" style="width:170px" />
            <input id="subSig" placeholder="${esc(t("subs_ph_ed25519_sig"))}" style="width:170px" />
            <label style="display:flex;align-items:center;gap:5px"><input id="subAuto" type="checkbox" checked /> ${esc(t("subs_auto_apply"))}</label>
            <button class="btn btn-primary" id="btnSubAdd">${esc(t("subs_save"))}</button>
          </div>
          <table><thead><tr><th>${esc(t("th_on"))}</th><th>${esc(t("th_sub_name"))}</th><th>${esc(t("th_cloud_url"))}</th><th>${esc(t("th_schedule"))}</th><th>${esc(t("th_rules"))}</th><th>${esc(t("th_status"))}</th><th>${esc(t("th_actions"))}</th></tr></thead><tbody>${rows || `<tr><td colspan="7" style="color:var(--muted)">${esc(t("subs_empty"))}</td></tr>`}</tbody></table>
        </div>`;
      markDirtyOnInput(["subId", "subName", "subUrl", "subInt", "subPrefix", "subSha", "subPubKey", "subSig", "subAuto"]);
      $("btnSubAdd").onclick = async () => {
        try {
          const id = $("subId").value.trim();
          const body = {
            name: $("subName").value.trim(),
            url: $("subUrl").value.trim(),
            updateIntervalSec: Number($("subInt").value) || 0,
            autoApply: $("subAuto").checked,
            groupPrefix: $("subPrefix").value.trim(),
            expectedSha256: $("subSha").value.trim(),
            ed25519PublicKey: $("subPubKey").value.trim(),
            signature: $("subSig").value.trim(),
          };
          const existing = subs.find((x) => x.id === id);
          if (existing) {
            await api("PATCH", `/api/v1/subscriptions/${encodeURIComponent(id)}`, body);
          } else {
            await api("POST", "/api/v1/subscriptions", { id, enabled: true, ...body });
          }
          viewFormDirty = false;
          toast(t("toast_sub_saved"));
          await loadSnapshot();
        } catch (e) { toast(e.message, true); }
      };
      $("btnSubSyncAll").onclick = async () => {
        try {
          const res = await api("POST", "/api/v1/subscriptions/sync-all", {});
          toast(`Synced ${asArray(res).length}`);
          await loadSnapshot();
        } catch (e) { toast(e.message, true); }
      };
      root.querySelectorAll("[data-sub-toggle]").forEach((cb) => {
        cb.onchange = async () => {
          try { await api("PATCH", `/api/v1/subscriptions/${encodeURIComponent(cb.dataset.subToggle)}`, { enabled: cb.checked }); await loadSnapshot(); }
          catch (e) { toast(e.message, true); }
        };
      });
      root.querySelectorAll("[data-sub-edit]").forEach((b) => {
        b.onclick = () => {
          const s = subs.find((x) => x.id === b.dataset.subEdit);
          if (!s) return;
          $("subId").value = s.id || "";
          $("subName").value = s.name || "";
          $("subUrl").value = s.url || "";
          $("subInt").value = s.updateIntervalSec ?? 3600;
          $("subPrefix").value = s.groupPrefix || "";
          $("subSha").value = s.expectedSha256 || "";
          $("subPubKey").value = s.ed25519PublicKey || "";
          $("subSig").value = s.signature || "";
          $("subAuto").checked = !!s.autoApply;
          viewFormDirty = true;
          $("subName").focus();
        };
      });
      root.querySelectorAll("[data-sub-prev]").forEach((b) => {
        b.onclick = async () => {
          try {
            const prev = await api("POST", `/api/v1/subscriptions/${encodeURIComponent(b.dataset.subPrev)}/preview`, {});
            openSubPreviewModal(prev);
          } catch (e) { toast(e.message, true); }
        };
      });
      root.querySelectorAll("[data-sub-sync]").forEach((b) => {
        b.onclick = async () => {
          try {
            const r = await api("POST", `/api/v1/subscriptions/${encodeURIComponent(b.dataset.subSync)}/sync`, { force: true });
            toast(`${r.subscriptionId}: ${r.ruleCount} (applied=${r.applied})`);
            await loadSnapshot();
          } catch (e) { toast(e.message, true); }
        };
      });
      root.querySelectorAll("[data-sub-del]").forEach((b) => {
        b.onclick = async () => {
          const id = b.dataset.subDel;
          if (!confirm(t("subs_del_confirm", { id }))) return;
          const keepRules = confirm(t("subs_keep_rules_prompt", { id }));
          const q = keepRules ? "?removeRules=false" : "";
          try { await api("DELETE", `/api/v1/subscriptions/${encodeURIComponent(id)}${q}`); toast(t("toast_sub_deleted")); await loadSnapshot(); }
          catch (e) { toast(e.message, true); }
        };
      });
      return;
    }

    if (activeView === "results") {
      const rows = asArray(snapshot.lastResults).map((r) => `
        <tr>
          <td><strong>${esc(r.ruleName)}</strong></td>
          <td><span class="badge ${r.sniBlocked ? "fail" : r.status === "ok" || r.status === "reused" ? "ok" : "warn"}">${esc(r.status)}</span></td>
          <td><code>${esc(r.selectedIp || "-")}</code></td>
          <td>${esc(r.bestLatencyMs ? r.bestLatencyMs.toFixed(1) + " ms" : "-")}</td>
          <td>${esc(r.jitterMs ? r.jitterMs.toFixed(1) + " ms" : "-")}</td>
          <td>${esc(r.reason || (r.cloudflareActive ? "CF Edge" : ""))}</td>
        </tr>`).join("");
      root.innerHTML = `<div class="card"><h3 style="margin-bottom:12px">${esc(t("results_title"))}</h3><table><thead><tr><th>${esc(t("th_rule"))}</th><th>${esc(t("th_status"))}</th><th>${esc(t("th_best_ip"))}</th><th>${esc(t("th_latency"))}</th><th>${esc(t("th_jitter"))}</th><th>${esc(t("th_notes"))}</th></tr></thead><tbody>${rows || `<tr><td colspan="6" style="color:var(--muted)">${esc(t("results_empty"))}</td></tr>`}</tbody></table></div>`;
      return;
    }

    if (activeView === "resolvers") {
      const rows = asArray(resolverBench).map((n) => `<tr><td>${esc(n.name)}</td><td>${esc(String(n.type || "").toUpperCase())}</td><td><code>${esc(n.address)}</code></td><td><span class="badge ${n.success ? "ok" : "fail"}">${n.success ? "OK" : "FAIL"}</span></td><td>${esc(Number(n.latencyMs || 0).toFixed(1))} ms</td><td>${esc(asArray(n.ips).join(", ") || n.error || "-")}</td></tr>`).join("");
      root.innerHTML = `
        <div class="card">
          <div class="toolbar">
            <input id="benchDomain" value="store.steampowered.com" />
            <button class="btn btn-primary" id="btnRunBench">${esc(t("resolvers_bench_btn"))}</button>
          </div>
          <table><thead><tr><th>${esc(t("th_name"))}</th><th>${esc(t("th_type"))}</th><th>${esc(t("th_address"))}</th><th>${esc(t("th_status"))}</th><th>${esc(t("th_latency"))}</th><th>${esc(t("th_result_err"))}</th></tr></thead><tbody>${rows || `<tr><td colspan="6" style="color:var(--muted)">${esc(t("resolvers_empty"))}</td></tr>`}</tbody></table>
        </div>`;
      $("btnRunBench").onclick = async () => {
        try {
          await api("POST", "/api/v1/jobs/resolvers", { domain: $("benchDomain").value, source: "webui" });
          toast(t("toast_bench_started"));
        } catch (e) { toast(e.message, true); }
      };
      return;
    }

    if (activeView === "proxy") {
      const p = snapshot.proxy;
      const ca = snapshot.ca;
      const redir = snapshot.redirect || { supported: false, installed: false };
      const cf = snapshot.cloudflare || { enabled: false, poolSize: 0 };
      const caExp = ca.notAfter ? ` · ${t("ca_expires", { date: String(ca.notAfter).slice(0, 10) })}` : "";
      root.innerHTML = `
        <div class="grid-kpi">
          <div class="card">
            <h3>${esc(t("proxy_title"))}</h3>
            <p style="margin:8px 0;color:var(--muted)">${esc(t("th_status"))}: <strong>${esc(p.running ? t("status_running") : t("status_stopped"))}</strong> · <code>${esc(p.listen)}</code> · SNI: <strong>${esc(p.sniMode)}</strong></p>
            <p style="margin-bottom:12px;color:var(--muted)">HTTPS: ${esc(p.httpsRequests)} · Tunneled: ${esc(p.tunneledConns)} · Cert LRU: ${esc(p.certCacheSize)}</p>
            <div class="toolbar">
              <button class="btn btn-primary" id="pStart">${esc(t("proxy_start"))}</button>
              <button class="btn btn-danger" id="pStop">${esc(t("proxy_stop"))}</button>
              <button class="btn" id="pRestart">${esc(t("proxy_restart"))}</button>
            </div>
          </div>
          <div class="card">
            <h3>${esc(t("ca_title"))}</h3>
            <p style="margin:8px 0;color:var(--muted)">Exists: <strong>${esc(ca.exists)}</strong> · Trusted: <strong>${esc(ca.systemTrusted)}</strong>${esc(caExp)}</p>
            <p style="margin-bottom:12px;color:var(--muted);font-size:12px">${esc(ca.systemTrustDetail || ca.error || ca.certPath)}</p>
            <div class="toolbar" style="flex-wrap:wrap;gap:8px">
              <button class="btn" id="caInit">${esc(t("ca_init"))}</button>
              <button class="btn btn-primary" id="caInstall">${esc(t("ca_install"))}</button>
              <button class="btn" id="caRotate">${esc(t("ca_rotate"))}</button>
              <button class="btn btn-danger" id="caRemove">${esc(t("ca_remove"))}</button>
            </div>
          </div>
          <div class="card">
            <h3>${esc(t("cf_pool_title"))}</h3>
            <p style="margin:8px 0;color:var(--muted)">Pool: <strong>${esc(cf.poolSize || 0)}</strong> · Source: <code>${esc(cf.source || "-")}</code></p>
            <p style="margin-bottom:12px;color:var(--muted);font-size:12px">${esc(cf.lastError || cf.origin || "-")}</p>
            <div class="toolbar" style="margin-bottom:0">
              <button class="btn btn-primary" id="cfRefresh">${esc(t("cf_pool_refresh"))}</button>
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
        </div>`;
      $("pStart").onclick = async () => { try { await api("POST", "/api/v1/proxy/start", {}); await loadSnapshot(); toast(t("toast_proxy_started")); } catch (e) { toast(e.message, true); } };
      $("pStop").onclick = async () => { try { await api("POST", "/api/v1/proxy/stop", {}); await loadSnapshot(); toast(t("toast_proxy_stopped")); } catch (e) { toast(e.message, true); } };
      $("pRestart").onclick = async () => { try { await api("POST", "/api/v1/proxy/restart", {}); await loadSnapshot(); toast(t("toast_proxy_restarted")); } catch (e) { toast(e.message, true); } };
      $("caInit").onclick = async () => { try { await api("POST", "/api/v1/ca/init", {}); await loadSnapshot(); toast(t("toast_ca_init")); } catch (e) { toast(e.message, true); } };
      $("caInstall").onclick = async () => { try { await api("POST", "/api/v1/ca/install", {}); await loadSnapshot(); toast(t("toast_ca_installed")); } catch (e) { toast(e.message, true); } };
      $("caRotate").onclick = async () => {
        if (!confirm(t("ca_rotate_confirm"))) return;
        try { await api("POST", "/api/v1/ca/rotate", { reinstallTrust: true }); await loadSnapshot(); toast(t("toast_ca_rotated")); } catch (e) { toast(e.message, true); }
      };
      $("caRemove").onclick = async () => { try { await api("POST", "/api/v1/ca/remove", {}); await loadSnapshot(); toast(t("toast_ca_removed")); } catch (e) { toast(e.message, true); } };
      $("cfRefresh").onclick = async () => { try { await api("POST", "/api/v1/cloudflare/refresh", {}); await loadSnapshot(); toast(t("toast_cf_refreshed")); } catch (e) { toast(e.message, true); } };
      if ($("redirInstall")) {
        $("redirInstall").onclick = async () => { try { await api("POST", "/api/v1/redirect/install", {}); await loadSnapshot(); toast(t("toast_redirect_installed")); } catch (e) { toast(e.message, true); } };
        $("redirRemove").onclick = async () => { try { await api("POST", "/api/v1/redirect/remove", {}); await loadSnapshot(); toast(t("toast_redirect_removed")); } catch (e) { toast(e.message, true); } };
      }
      return;
    }

    if (activeView === "scheduler") {
      const sc = snapshot.scheduler;
      const ipu = snapshot.ipAutoUpdate || { enabled: false, running: false, intervalSec: 3600, attemptsPerInterval: 3, attemptSpacingSec: 1200, retryBackoffSec: 30, refreshCloudflarePool: true, probeOnUpdate: true, applyOnUpdate: false, customFeedUrls: [], recentEvents: [] };
      const evRows = asArray(sc.recentEvents).slice().reverse().map((e) => `<tr><td>${esc(e.timestamp)}</td><td><span class="badge">${esc(e.kind)}</span></td><td>${esc(e.message)}</td></tr>`).join("");
      const ipRows = asArray(ipu.recentEvents).slice().reverse().map((e) => `<tr><td>${esc(e.timestamp)}</td><td><span class="badge ${e.kind === "error" ? "fail" : e.kind === "updated" ? "ok" : ""}">${esc(e.kind)}</span></td><td>${esc(e.poolSize || "-")}</td><td>${esc(e.message)}</td></tr>`).join("");
      root.innerHTML = `
        <div class="card" style="margin-bottom:14px">
          <h3>${esc(t("ipup_title"))}</h3>
          <p style="margin:6px 0 12px;color:var(--muted);font-size:12px">
            <strong>${esc(ipu.running ? t("status_running") : t("status_stopped"))}</strong> · ${esc(ipu.attemptsPerInterval)}/${esc(ipu.intervalSec)}s (${esc(ipu.attemptSpacingSec)}s) · ${esc(ipu.attemptsInWindow || 0)}/${esc(ipu.totalAttempts || 0)} · Pool: ${esc(ipu.lastPoolSize || 0)}
          </p>
          <div class="toolbar" style="flex-wrap:wrap;gap:10px">
            <label style="display:flex;align-items:center;gap:5px"><input id="ipEnabled" type="checkbox" ${ipu.enabled ? "checked" : ""} /> ${esc(t("ipup_enabled"))}</label>
            <label>${esc(t("ipup_interval"))} <input id="ipInterval" type="number" min="1" value="${esc(ipu.intervalSec)}" style="width:90px" /></label>
            <label>${esc(t("ipup_attempts"))} <input id="ipAttempts" type="number" min="1" max="120" value="${esc(ipu.attemptsPerInterval)}" style="width:75px" /></label>
            <label>${esc(t("ipup_backoff"))} <input id="ipBackoff" type="number" min="1" value="${esc(ipu.retryBackoffSec)}" style="width:75px" /></label>
            <label style="display:flex;align-items:center;gap:5px"><input id="ipRefreshCF" type="checkbox" ${ipu.refreshCloudflarePool ? "checked" : ""} /> ${esc(t("ipup_refresh_cf"))}</label>
            <label style="display:flex;align-items:center;gap:5px"><input id="ipProbe" type="checkbox" ${ipu.probeOnUpdate ? "checked" : ""} /> ${esc(t("ipup_probe"))}</label>
            <label style="display:flex;align-items:center;gap:5px"><input id="ipApply" type="checkbox" ${ipu.applyOnUpdate ? "checked" : ""} /> ${esc(t("ipup_apply"))}</label>
          </div>
          <div class="toolbar" style="margin-top:8px">
            <input id="ipFeeds" value="${esc(asArray(ipu.customFeedUrls).join(", "))}" placeholder="${esc(t("ipup_feeds_ph"))}" style="flex:1;min-width:260px" />
            <button class="btn btn-primary" id="ipSave">${esc(t("ipup_save"))}</button>
            <button class="btn" id="ipRunNow">${esc(t("ipup_run_now"))}</button>
            <button class="btn" id="ipStart">${esc(t("ipup_start"))}</button>
            <button class="btn btn-danger" id="ipStop">${esc(t("ipup_stop"))}</button>
          </div>
          <table><thead><tr><th>${esc(t("th_time"))}</th><th>${esc(t("th_kind"))}</th><th>${esc(t("th_pool"))}</th><th>${esc(t("th_event"))}</th></tr></thead><tbody>${ipRows || `<tr><td colspan="4" style="color:var(--muted)">${esc(t("ipup_empty"))}</td></tr>`}</tbody></table>
        </div>
        <div class="card">
          <h3>${esc(t("sched_title"))}</h3>
          <div class="toolbar" style="margin-top:12px">
            <label>${esc(t("sched_refresh"))} <input id="scRef" type="number" value="${esc(sc.refreshIntervalSec)}" style="width:100px" /></label>
            <label>${esc(t("sched_health"))} <input id="scHealth" type="number" value="${esc(sc.healthCheckSec)}" style="width:100px" /></label>
            <button class="btn btn-primary" id="scStart">${esc(t("ipup_start"))}</button>
            <button class="btn btn-danger" id="scStop">${esc(t("ipup_stop"))}</button>
          </div>
          <table><thead><tr><th>${esc(t("th_time"))}</th><th>${esc(t("th_kind"))}</th><th>${esc(t("th_event"))}</th></tr></thead><tbody>${evRows || `<tr><td colspan="3" style="color:var(--muted)">${esc(t("sched_empty"))}</td></tr>`}</tbody></table>
        </div>`;
      markDirtyOnInput(["ipEnabled", "ipInterval", "ipAttempts", "ipBackoff", "ipRefreshCF", "ipProbe", "ipApply", "ipFeeds", "scRef", "scHealth"]);
      $("ipSave").onclick = async () => {
        try {
          const feeds = $("ipFeeds").value.split(",").map((s) => s.trim()).filter(Boolean);
          await api("PATCH", "/api/v1/config", {
            expectedVersion: snapshot.configVersion,
            ipAutoUpdate: {
              enabled: $("ipEnabled").checked,
              intervalSec: Number($("ipInterval").value) || 3600,
              attemptsPerInterval: Number($("ipAttempts").value) || 3,
              retryBackoffSec: Number($("ipBackoff").value) || 30,
              refreshCloudflarePool: $("ipRefreshCF").checked,
              probeOnUpdate: $("ipProbe").checked,
              applyOnUpdate: $("ipApply").checked,
              customFeedUrls: feeds,
            },
          });
          viewFormDirty = false;
          toast(t("toast_ipup_saved"));
          await loadSnapshot();
        } catch (e) { toast(e.message, true); }
      };
      $("ipRunNow").onclick = async () => {
        try { await api("POST", "/api/v1/ip-update/run", {}); toast(t("toast_ipup_done")); await loadSnapshot(); }
        catch (e) { toast(e.message, true); }
      };
      $("ipStart").onclick = async () => { try { await api("POST", "/api/v1/ip-update/start", {}); await loadSnapshot(); toast(t("toast_ipup_started")); } catch (e) { toast(e.message, true); } };
      $("ipStop").onclick = async () => { try { await api("POST", "/api/v1/ip-update/stop", {}); await loadSnapshot(); toast(t("toast_ipup_stopped")); } catch (e) { toast(e.message, true); } };
      $("scStart").onclick = async () => {
        try {
          await api("POST", "/api/v1/scheduler/start", { refreshIntervalSec: Number($("scRef").value), healthCheckSec: Number($("scHealth").value) });
          await loadSnapshot(); toast(t("toast_sched_started"));
        } catch (e) { toast(e.message, true); }
      };
      $("scStop").onclick = async () => {
        try { await api("POST", "/api/v1/scheduler/stop", {}); await loadSnapshot(); toast(t("toast_sched_stopped")); }
        catch (e) { toast(e.message, true); }
      };
      return;
    }

    if (activeView === "doctor") {
      const items = asArray(doctorReport?.items).map((it) => {
        const cls = it.status === "ok" || it.status === "warn" || it.status === "fail" ? it.status : "";
        return `<tr><td><span class="badge ${cls}">${esc((it.status || "").toUpperCase())}</span></td><td><strong>${esc(it.name)}</strong></td><td>${esc(it.detail)}<div style="font-size:12px;color:var(--muted)">${esc(it.hint || "")}</div></td></tr>`;
      }).join("");
      root.innerHTML = `
        <div class="card">
          <div class="toolbar">
            <button class="btn btn-primary" id="btnDocRun">${esc(t("doctor_run"))}</button>
            <button class="btn" id="btnDocBundle">${esc(t("doctor_bundle_btn"))}</button>
          </div>
          <table><thead><tr><th>${esc(t("th_status"))}</th><th>${esc(t("th_check"))}</th><th>${esc(t("th_detail_hint"))}</th></tr></thead><tbody>${items || `<tr><td colspan="3" style="color:var(--muted)">${esc(t("doctor_empty"))}</td></tr>`}</tbody></table>
        </div>`;
      $("btnDocRun").onclick = async () => {
        try { doctorReport = await api("GET", `/api/v1/doctor?lang=${encodeURIComponent(lang)}`); renderView(); }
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
            const blob = new Blob([jsonStr], { type: "application/json" });
            const a = document.createElement("a");
            a.href = URL.createObjectURL(blob);
            a.download = "networkhelper-support-bundle.json";
            a.click();
            setTimeout(() => URL.revokeObjectURL(a.href), 1000);
          }
        } catch (e) { toast(e.message, true); }
      };
      return;
    }

    if (activeView === "logs") {
      const text = logsTab === "audit"
        ? asArray(auditList).map((a) => `${a.timestamp} [${a.outcome || ""}] ${a.action} (${a.actor || "api"}) ${a.detail || ""}`).join("\n")
        : asArray(logsList).map((l) => `${l.timestamp} [${(l.level || "").toUpperCase()}] ${l.component}: ${l.message}`).join("\n");
      const emptyMsg = logsTab === "audit" ? t("audit_empty") : t("logs_empty");
      root.innerHTML = `
        <div class="card">
          <div style="display:flex;justify-content:space-between;align-items:center;margin-bottom:10px;flex-wrap:wrap;gap:8px">
            <h3>${esc(t("logs_title"))}</h3>
            <div style="display:flex;gap:8px">
              <button class="btn btn-sm ${logsTab === "live" ? "btn-primary" : ""}" id="tabLiveLogs">${esc(t("logs_tab_live"))}</button>
              <button class="btn btn-sm ${logsTab === "audit" ? "btn-primary" : ""}" id="tabAuditLogs">${esc(t("logs_tab_audit"))}</button>
            </div>
          </div>
          <div class="log-box">${esc(text || emptyMsg)}</div>
        </div>`;
      $("tabLiveLogs").onclick = async () => {
        logsTab = "live";
        try { logsList = asArray(await api("GET", "/api/v1/logs?limit=200")); } catch {}
        renderView();
      };
      $("tabAuditLogs").onclick = async () => {
        logsTab = "audit";
        try { auditList = asArray(await api("GET", "/api/v1/audit?limit=100")); } catch {}
        renderView();
      };
    }
  }

  // Wire navigation & top actions
  $("navMenu").querySelectorAll(".nav-item").forEach((btn) => {
    btn.onclick = async () => {
      const seq = ++navSeq;
      if (navAbort) {
        navAbort.abort();
      }
      navAbort = new AbortController();
      const { signal } = navAbort;
      viewFormDirty = false;
      pendingBgRender = false;
      $("navMenu").querySelectorAll(".nav-item").forEach((b) => {
        b.classList.remove("active");
        b.removeAttribute("aria-current");
      });
      btn.classList.add("active");
      btn.setAttribute("aria-current", "page");
      activeView = btn.dataset.view;
      renderView();
      if (activeView === "overview") {
        await loadBackups(signal);
      }
      if (activeView === "doctor") {
        try { doctorReport = await api("GET", `/api/v1/doctor?lang=${encodeURIComponent(lang)}`, undefined, { signal }); } catch {}
      }
      if (activeView === "logs") {
        try {
          if (logsTab === "audit") auditList = asArray(await api("GET", "/api/v1/audit?limit=100", undefined, { signal }));
          else if (logsList.length === 0) logsList = asArray(await api("GET", "/api/v1/logs?limit=200", undefined, { signal }));
        } catch {}
      }
      if (activeView === "settings") {
        await loadWebUIConfig(signal);
      }
      if (seq === navSeq) {
        renderView();
      }
    };
  });

  $("langSelect").onchange = async (e) => {
    lang = I18N.normalize(e.target.value);
    localStorage.setItem("nh_lang", lang);
    applyLocale();
    if (snapshot) {
      try {
        await api("PATCH", "/api/v1/config", { expectedVersion: snapshot.configVersion, language: lang });
      } catch {}
    }
    if (activeView === "doctor") {
      try { doctorReport = await api("GET", `/api/v1/doctor?lang=${encodeURIComponent(lang)}`); renderView(); } catch {}
    }
    toast(t("toast_lang_updated"));
  };
  $("btnTheme").onclick = () => { theme = theme === "dark" ? "light" : "dark"; localStorage.setItem("nh_theme", theme); document.documentElement.setAttribute("data-theme", theme); };
  $("modalClose").onclick = closeModal;
  $("modalBackdrop").onclick = (e) => { if (e.target === $("modalBackdrop")) closeModal(); };
  document.addEventListener("keydown", (e) => { if (e.key === "Escape") closeModal(); });
  $("btnHealth").onclick = async () => { try { await api("POST", "/api/v1/jobs/health", { source: "webui" }); toast(t("toast_health_started")); } catch (e) { toast(e.message, true); } };
  $("btnProbe").onclick = async () => { try { await api("POST", "/api/v1/jobs/probe", { source: "webui" }); toast(t("toast_probe_started")); } catch (e) { toast(e.message, true); } };
  $("btnPreview").onclick = async () => { try { await api("POST", "/api/v1/apply/previews", { source: "webui" }); toast(t("toast_preview_started")); } catch (e) { toast(e.message, true); } };
  $("btnRestore").onclick = async () => {
    if (!confirm(t("restore_confirm"))) return;
    try { const out = await api("POST", "/api/v1/hosts/restore", { fromBackup: false }); toast(`Restored (DNS flush: ${out.flush?.status || "ok"})`); await loadSnapshot(); } catch (e) { toast(e.message, true); }
  };
  $("btnCancelJob").onclick = async () => {
    if (!snapshot?.activeJob) return;
    try { await api("POST", `/api/v1/jobs/${encodeURIComponent(snapshot.activeJob.jobId)}/cancel`, {}); toast(t("toast_cancel_sent")); } catch (e) { toast(e.message, true); }
  };

  (async () => {
    applyLocale();
    await loadWebUIConfig();
    if (webuiCfg.authActive && !token()) {
      openAuthModal();
      return;
    }
    await loadSnapshot();
    await connectSSE();
  })();
})();
