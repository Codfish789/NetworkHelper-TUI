(() => {
  const I18N = window.NH_I18N;

  // Capture session token from URL fragment and strip from browser history immediately.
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

  let activeView = "overview";
  let snapshot = null;
  let doctorReport = null;
  let logsList = [];
  let resolverBench = [];
  let refreshTimer = null;
  let sse = null;

  const $ = (id) => document.getElementById(id);
  const t = (key, params) => I18N.t(lang, key, params);
  const token = () => sessionStorage.getItem("nh_webui_token") || "";

  function toast(msg, isErr = false) {
    const el = document.createElement("div");
    el.className = "toast" + (isErr ? " err" : "");
    el.textContent = msg;
    $("toastStack").appendChild(el);
    setTimeout(() => el.remove(), 3800);
  }

  async function api(method, path, body) {
    const headers = {
      Accept: "application/json",
      "Accept-Language": lang,
      Authorization: "Bearer " + token(),
    };
    if (method !== "GET" && method !== "HEAD") {
      headers["X-NH-Control"] = "1";
      headers["Content-Type"] = "application/json";
    }
    const res = await fetch(path, {
      method,
      headers,
      body: body !== undefined ? JSON.stringify(body) : undefined,
    });
    const text = await res.text();
    let parsed = null;
    try { parsed = text ? JSON.parse(text) : null; } catch {}
    if (!res.ok) {
      const msg = parsed?.error?.message || text || `HTTP ${res.status}`;
      throw new Error(msg);
    }
    return parsed;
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
      await loadSnapshot();
    }, 250);
  }

  async function loadSnapshot() {
    try {
      snapshot = await api("GET", "/api/v1/snapshot");
      updateChrome();
      renderView();
    } catch (e) {
      toast("Snapshot failed: " + e.message, true);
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
    $("modeBadge").textContent = `MODE: ${modeLabels[eff] || eff.toUpperCase()}`;
    const hb = $("hostsBadge");
    hb.textContent = `HOSTS: ${snapshot.hosts.entryCount} (${snapshot.hosts.writable ? t("status_writable") : t("status_readonly")})`;
    hb.className = "badge " + (snapshot.hosts.writable ? "ok" : "warn");

    const job = snapshot.activeJob;
    const banner = $("jobBanner");
    if (job && (job.status === "running" || job.status === "canceling")) {
      banner.classList.remove("hidden");
      $("jobTitle").textContent = `${job.kind.toUpperCase()} (${job.status})`;
      $("jobMessage").textContent = `${job.message || job.phase || ""} ${job.total ? `(${job.done}/${job.total})` : ""}`;
      const pct = job.total > 0 ? Math.max(8, Math.round((job.done / job.total) * 100)) : 35;
      $("jobBar").style.width = pct + "%";
    } else {
      banner.classList.add("hidden");
    }
  }

  function connectSSE() {
    if (sse) sse.close();
    const cursor = snapshot ? snapshot.eventCursor : 0;
    sse = new EventSource(`/api/v1/events?cursor=${cursor}&token=${encodeURIComponent(token())}`);
    sse.onopen = () => { $("sseBadge").textContent = t("sse_live"); };
    sse.onerror = () => { $("sseBadge").textContent = t("sse_reconnecting"); };
    const handle = (ev) => {
      try {
        const env = JSON.parse(ev.data);
        if (env.type === "job.completed" && env.payload?.kind === "preview" && env.payload?.report?.planId) {
          openPreviewModal(env.payload.report);
        }
        if (env.type === "job.completed" && env.payload?.kind === "resolvers" && Array.isArray(env.payload?.report)) {
          resolverBench = env.payload.report;
        }
        if (env.type === "log.entry" && env.payload) {
          logsList.push(env.payload);
          if (logsList.length > 500) logsList.shift();
          if (activeView === "logs") renderView();
          return;
        }
        scheduleRefresh();
      } catch {}
    };
    ["job.started","job.progress","job.completed","job.failed","job.canceled","rules.updated","config.updated","hosts.applied","hosts.restored","proxy.started","proxy.stopped","scheduler.event","subscriptions.updated","subscription.synced","ip_update.started","ip_update.stopped","ip_update.event","log.entry","resync_required"].forEach((evType) => {
      sse.addEventListener(evType, handle);
    });
  }

  function esc(s) {
    return String(s ?? "").replace(/[&<>"']/g, (c) => ({ "&":"&amp;","<":"&lt;",">":"&gt;",'"':"&quot;","'":"&#39;" }[c]));
  }

  function openPreviewModal(plan) {
    $("modalTitle").textContent = t("modal_preview_title", { id: plan.planId });
    const sum = plan.summary || { added: 0, replaced: 0, removed: 0, unchanged: 0 };
    const rows = (plan.changes || []).map((c) => `
      <tr>
        <td><span class="badge ${c.action === "add" || c.action === "replace" ? "ok" : c.action === "remove" ? "fail" : ""}">${esc(c.action)}</span></td>
        <td>${esc(c.domain)}</td>
        <td>${esc(c.oldIp || "-")}</td>
        <td>${esc(c.newIp || "-")}</td>
      </tr>`).join("");

    $("modalBody").innerHTML = `
      <p style="margin-bottom:12px;color:var(--muted)">
        +<strong>${sum.added}</strong> · ~<strong>${sum.replaced}</strong> · -<strong>${sum.removed}</strong> · =<strong>${sum.unchanged}</strong>
      </p>
      <table><thead><tr><th>${esc(t("th_action"))}</th><th>${esc(t("th_domain"))}</th><th>${esc(t("th_current_ip"))}</th><th>${esc(t("th_planned_ip"))}</th></tr></thead><tbody>${rows || `<tr><td colspan=4>${esc(t("modal_no_changes"))}</td></tr>`}</tbody></table>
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
        toast(`Applied ${out.entryCount} (DNS flush: ${out.flush.status})`);
        closeModal();
        await loadSnapshot();
      } catch (e) {
        toast(e.message, true);
      }
    };
  }

  function closeModal() { $("modalBackdrop").classList.add("hidden"); }

  function renderView() {
    const root = $("viewContainer");
    if (!snapshot) {
      root.innerHTML = `<div class="card">${esc(t("connecting_core"))}</div>`;
      return;
    }

    if (activeView === "overview") {
      const enabledCount = snapshot.rules.filter((r) => r.enabled).length;
      const modes = snapshot.modes || { hostsOptimize: true, sniGuard: false, effectiveMode: "hosts_optimize" };
      const entryRows = (snapshot.hosts.entries || []).map((e) => `<tr><td>${esc(e.domain)}</td><td><code>${esc(e.ip)}</code></td><td>${esc(e.ruleId || "-")}</td></tr>`).join("");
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
          <div class="card"><div class="kpi-label">${esc(t("kpi_hosts"))}</div><div class="kpi-value">${snapshot.hosts.entryCount}</div><div class="kpi-sub">${esc(snapshot.hosts.path)}</div></div>
          <div class="card"><div class="kpi-label">${esc(t("kpi_rules"))}</div><div class="kpi-value">${enabledCount} / ${snapshot.rules.length}</div><div class="kpi-sub">${esc(t("groups_count", { count: snapshot.groups.length }))}</div></div>
          <div class="card"><div class="kpi-label">${esc(t("kpi_proxy"))}</div><div class="kpi-value">${esc(snapshot.proxy.running ? t("status_running") : t("status_stopped"))}</div><div class="kpi-sub">${esc(snapshot.proxy.listen)} (${esc(snapshot.proxy.sniMode)})</div></div>
          <div class="card"><div class="kpi-label">${esc(t("kpi_scheduler"))}</div><div class="kpi-value">${esc(snapshot.scheduler.running ? t("status_running") : t("status_stopped"))}</div><div class="kpi-sub">${esc(t("sched_sub", { runs: snapshot.scheduler.runCount, health: snapshot.scheduler.healthCount }))}</div></div>
        </div>
        <div class="card">
          <h3 style="margin-bottom:12px">${esc(t("active_hosts_title"))}</h3>
          <table><thead><tr><th>${esc(t("th_domain"))}</th><th>${esc(t("th_ip"))}</th><th>${esc(t("th_rule"))}</th></tr></thead><tbody>${entryRows || `<tr><td colspan=3 style='color:var(--muted)'>${esc(t("empty_hosts"))}</td></tr>`}</tbody></table>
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
      return;
    }

    if (activeView === "rules") {
      const grpBtns = snapshot.groups.map((g) => `
        <div style="display:flex;align-items:center;gap:6px;background:var(--panel-alt);padding:6px 10px;border-radius:8px;border:1px solid var(--border)">
          <span><strong>${esc(g.name)}</strong> (${g.enabled}/${g.total})</span>
          <button class="btn btn-sm" data-grp-on="${esc(g.name)}">${esc(t("btn_on"))}</button>
          <button class="btn btn-sm" data-grp-off="${esc(g.name)}">${esc(t("btn_off"))}</button>
        </div>`).join("");
      const rows = snapshot.rules.map((r) => `
        <tr>
          <td><input type="checkbox" ${r.enabled ? "checked" : ""} data-toggle-rule="${esc(r.id)}" /></td>
          <td><strong>${esc(r.name)}</strong><div style="font-size:11px;color:var(--muted)">${esc(r.id)}</div></td>
          <td>${esc(r.group)}</td>
          <td><code>${esc((r.domains || []).slice(0, 3).join(", "))}${r.domains.length > 3 ? ` +${r.domains.length - 3}` : ""}</code></td>
        </tr>`).join("");
      root.innerHTML = `
        <div class="card">
          <h3 style="margin-bottom:10px">${esc(t("rules_groups_title"))}</h3>
          <div class="toolbar">${grpBtns}</div>
          <table><thead><tr><th>${esc(t("th_on"))}</th><th>${esc(t("th_rule"))}</th><th>${esc(t("th_group"))}</th><th>${esc(t("th_domains"))}</th></tr></thead><tbody>${rows}</tbody></table>
        </div>`;
      root.querySelectorAll("[data-toggle-rule]").forEach((cb) => {
        cb.onchange = async () => {
          try {
            await api("PATCH", `/api/v1/rules/${encodeURIComponent(cb.dataset.toggleRule)}`, { enabled: cb.checked });
            await loadSnapshot();
          } catch (e) { toast(e.message, true); }
        };
      });
      root.querySelectorAll("[data-grp-on]").forEach((b) => {
        b.onclick = async () => { await api("POST", "/api/v1/rules/group-toggle", { group: b.dataset.grpOn, enabled: true }); await loadSnapshot(); };
      });
      root.querySelectorAll("[data-grp-off]").forEach((b) => {
        b.onclick = async () => { await api("POST", "/api/v1/rules/group-toggle", { group: b.dataset.grpOff, enabled: false }); await loadSnapshot(); };
      });
      return;
    }

    if (activeView === "subscriptions") {
      const subs = snapshot.subscriptions || [];
      const rows = subs.map((s) => `
        <tr>
          <td><input type="checkbox" ${s.enabled ? "checked" : ""} data-sub-toggle="${esc(s.id)}" /></td>
          <td><strong>${esc(s.name || s.id)}</strong><div style="font-size:11px;color:var(--muted)">${esc(s.id)} ${s.groupPrefix ? `· ${esc(s.groupPrefix)}` : ""}</div></td>
          <td><code style="font-size:11px">${esc(s.url)}</code></td>
          <td>${s.updateIntervalSec > 0 ? `${s.updateIntervalSec}s` : esc(t("subs_manual"))} · ${esc(s.autoApply ? t("subs_auto_label") : t("subs_pull_label"))}</td>
          <td>${s.ruleCount || 0}</td>
          <td>${s.lastError ? `<span class="badge fail">${esc(s.lastError)}</span>` : `<span class="badge ok">${esc(s.lastSuccessAt ? s.lastSuccessAt.slice(0, 19).replace("T", " ") : t("subs_ready"))}</span>`}</td>
          <td>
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
            <input id="subId" placeholder="${esc(t("subs_ph_id"))}" style="width:140px" />
            <input id="subName" placeholder="${esc(t("subs_ph_name"))}" style="width:150px" />
            <input id="subUrl" placeholder="${esc(t("subs_ph_url"))}" style="min-width:260px;flex:1" />
            <input id="subInt" type="number" value="3600" min="0" style="width:95px" />
            <input id="subPrefix" placeholder="${esc(t("subs_ph_prefix"))}" style="width:120px" />
            <label style="display:flex;align-items:center;gap:5px"><input id="subAuto" type="checkbox" checked /> ${esc(t("subs_auto_apply"))}</label>
            <button class="btn btn-primary" id="btnSubAdd">${esc(t("subs_save"))}</button>
          </div>
          <table><thead><tr><th>${esc(t("th_on"))}</th><th>${esc(t("th_sub_name"))}</th><th>${esc(t("th_cloud_url"))}</th><th>${esc(t("th_schedule"))}</th><th>${esc(t("th_rules"))}</th><th>${esc(t("th_status"))}</th><th>${esc(t("th_actions"))}</th></tr></thead><tbody>${rows || `<tr><td colspan=7 style='color:var(--muted)'>${esc(t("subs_empty"))}</td></tr>`}</tbody></table>
        </div>`;
      $("btnSubAdd").onclick = async () => {
        try {
          await api("POST", "/api/v1/subscriptions", {
            id: $("subId").value.trim(),
            name: $("subName").value.trim(),
            url: $("subUrl").value.trim(),
            enabled: true,
            updateIntervalSec: Number($("subInt").value) || 0,
            autoApply: $("subAuto").checked,
            groupPrefix: $("subPrefix").value.trim(),
          });
          toast(t("toast_sub_saved"));
          await loadSnapshot();
        } catch (e) { toast(e.message, true); }
      };
      $("btnSubSyncAll").onclick = async () => {
        try {
          const res = await api("POST", "/api/v1/subscriptions/sync-all", {});
          toast(`Synced ${(res || []).length}`);
          await loadSnapshot();
        } catch (e) { toast(e.message, true); }
      };
      root.querySelectorAll("[data-sub-toggle]").forEach((cb) => {
        cb.onchange = async () => {
          try { await api("PATCH", `/api/v1/subscriptions/${encodeURIComponent(cb.dataset.subToggle)}`, { enabled: cb.checked }); await loadSnapshot(); }
          catch (e) { toast(e.message, true); }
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
          if (!confirm(t("subs_del_confirm", { id: b.dataset.subDel }))) return;
          try { await api("DELETE", `/api/v1/subscriptions/${encodeURIComponent(b.dataset.subDel)}`); toast(t("toast_sub_deleted")); await loadSnapshot(); }
          catch (e) { toast(e.message, true); }
        };
      });
      return;
    }

    if (activeView === "results") {
      const rows = (snapshot.lastResults || []).map((r) => `
        <tr>
          <td><strong>${esc(r.ruleName)}</strong></td>
          <td><span class="badge ${r.sniBlocked ? "fail" : r.status === "ok" || r.status === "reused" ? "ok" : "warn"}">${esc(r.status)}</span></td>
          <td><code>${esc(r.selectedIp || "-")}</code></td>
          <td>${r.bestLatencyMs ? r.bestLatencyMs.toFixed(1) + " ms" : "-"}</td>
          <td>${r.jitterMs ? r.jitterMs.toFixed(1) + " ms" : "-"}</td>
          <td>${esc(r.reason || (r.cloudflareActive ? "CF Edge" : ""))}</td>
        </tr>`).join("");
      root.innerHTML = `<div class="card"><h3 style="margin-bottom:12px">${esc(t("results_title"))}</h3><table><thead><tr><th>${esc(t("th_rule"))}</th><th>${esc(t("th_status"))}</th><th>${esc(t("th_best_ip"))}</th><th>${esc(t("th_latency"))}</th><th>${esc(t("th_jitter"))}</th><th>${esc(t("th_notes"))}</th></tr></thead><tbody>${rows || `<tr><td colspan=6 style='color:var(--muted)'>${esc(t("results_empty"))}</td></tr>`}</tbody></table></div>`;
      return;
    }

    if (activeView === "resolvers") {
      const rows = resolverBench.map((n) => `<tr><td>${esc(n.name)}</td><td>${esc(n.type.toUpperCase())}</td><td><code>${esc(n.address)}</code></td><td><span class="badge ${n.success ? "ok" : "fail"}">${n.success ? "OK" : "FAIL"}</span></td><td>${n.latencyMs.toFixed(1)} ms</td><td>${esc((n.ips || []).join(", ") || n.error || "-")}</td></tr>`).join("");
      root.innerHTML = `
        <div class="card">
          <div class="toolbar">
            <input id="benchDomain" value="store.steampowered.com" />
            <button class="btn btn-primary" id="btnRunBench">${esc(t("resolvers_bench_btn"))}</button>
          </div>
          <table><thead><tr><th>${esc(t("th_name"))}</th><th>${esc(t("th_type"))}</th><th>${esc(t("th_address"))}</th><th>${esc(t("th_status"))}</th><th>${esc(t("th_latency"))}</th><th>${esc(t("th_result_err"))}</th></tr></thead><tbody>${rows || `<tr><td colspan=6 style='color:var(--muted)'>${esc(t("resolvers_empty"))}</td></tr>`}</tbody></table>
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
      root.innerHTML = `
        <div class="grid-kpi">
          <div class="card">
            <h3>${esc(t("proxy_title"))}</h3>
            <p style="margin:8px 0;color:var(--muted)">${esc(t("th_status"))}: <strong>${esc(p.running ? t("status_running") : t("status_stopped"))}</strong> · <code>${esc(p.listen)}</code> · SNI: <strong>${esc(p.sniMode)}</strong></p>
            <p style="margin-bottom:12px;color:var(--muted)">HTTPS: ${p.httpsRequests} · Tunneled: ${p.tunneledConns} · Cert LRU: ${p.certCacheSize}</p>
            <div class="toolbar">
              <button class="btn btn-primary" id="pStart">${esc(t("proxy_start"))}</button>
              <button class="btn btn-danger" id="pStop">${esc(t("proxy_stop"))}</button>
              <button class="btn" id="pRestart">${esc(t("proxy_restart"))}</button>
            </div>
          </div>
          <div class="card">
            <h3>${esc(t("ca_title"))}</h3>
            <p style="margin:8px 0;color:var(--muted)">Exists: <strong>${ca.exists}</strong> · Trusted: <strong>${ca.systemTrusted}</strong></p>
            <p style="margin-bottom:12px;color:var(--muted);font-size:12px">${esc(ca.systemTrustDetail || ca.error || ca.certPath)}</p>
            <div class="toolbar">
              <button class="btn" id="caInit">${esc(t("ca_init"))}</button>
              <button class="btn btn-primary" id="caInstall">${esc(t("ca_install"))}</button>
              <button class="btn btn-danger" id="caRemove">${esc(t("ca_remove"))}</button>
            </div>
          </div>
        </div>`;
      $("pStart").onclick = async () => { try { await api("POST", "/api/v1/proxy/start", {}); await loadSnapshot(); toast(t("toast_proxy_started")); } catch (e) { toast(e.message, true); } };
      $("pStop").onclick = async () => { try { await api("POST", "/api/v1/proxy/stop", {}); await loadSnapshot(); toast(t("toast_proxy_stopped")); } catch (e) { toast(e.message, true); } };
      $("pRestart").onclick = async () => { try { await api("POST", "/api/v1/proxy/restart", {}); await loadSnapshot(); toast(t("toast_proxy_restarted")); } catch (e) { toast(e.message, true); } };
      $("caInit").onclick = async () => { try { await api("POST", "/api/v1/ca/init", {}); await loadSnapshot(); toast(t("toast_ca_init")); } catch (e) { toast(e.message, true); } };
      $("caInstall").onclick = async () => { try { await api("POST", "/api/v1/ca/install", {}); await loadSnapshot(); toast(t("toast_ca_installed")); } catch (e) { toast(e.message, true); } };
      $("caRemove").onclick = async () => { try { await api("POST", "/api/v1/ca/remove", {}); await loadSnapshot(); toast(t("toast_ca_removed")); } catch (e) { toast(e.message, true); } };
      return;
    }

    if (activeView === "scheduler") {
      const sc = snapshot.scheduler;
      const ipu = snapshot.ipAutoUpdate || { enabled: false, running: false, intervalSec: 3600, attemptsPerInterval: 3, attemptSpacingSec: 1200, retryBackoffSec: 30, refreshCloudflarePool: true, probeOnUpdate: true, applyOnUpdate: false, customFeedUrls: [], recentEvents: [] };
      const evRows = (sc.recentEvents || []).slice().reverse().map((e) => `<tr><td>${esc(e.timestamp)}</td><td><span class="badge">${esc(e.kind)}</span></td><td>${esc(e.message)}</td></tr>`).join("");
      const ipRows = (ipu.recentEvents || []).slice().reverse().map((e) => `<tr><td>${esc(e.timestamp)}</td><td><span class="badge ${e.kind === "error" ? "fail" : e.kind === "updated" ? "ok" : ""}">${esc(e.kind)}</span></td><td>${e.poolSize || "-"}</td><td>${esc(e.message)}</td></tr>`).join("");
      root.innerHTML = `
        <div class="card" style="margin-bottom:14px">
          <h3>${esc(t("ipup_title"))}</h3>
          <p style="margin:6px 0 12px;color:var(--muted);font-size:12px">
            <strong>${esc(ipu.running ? t("status_running") : t("status_stopped"))}</strong> · ${ipu.attemptsPerInterval}/${ipu.intervalSec}s (${ipu.attemptSpacingSec}s) · ${ipu.attemptsInWindow || 0}/${ipu.totalAttempts || 0} · Pool: ${ipu.lastPoolSize || 0}
          </p>
          <div class="toolbar" style="flex-wrap:wrap;gap:10px">
            <label style="display:flex;align-items:center;gap:5px"><input id="ipEnabled" type="checkbox" ${ipu.enabled ? "checked" : ""} /> ${esc(t("ipup_enabled"))}</label>
            <label>${esc(t("ipup_interval"))} <input id="ipInterval" type="number" min="1" value="${ipu.intervalSec}" style="width:90px" /></label>
            <label>${esc(t("ipup_attempts"))} <input id="ipAttempts" type="number" min="1" max="120" value="${ipu.attemptsPerInterval}" style="width:75px" /></label>
            <label>${esc(t("ipup_backoff"))} <input id="ipBackoff" type="number" min="1" value="${ipu.retryBackoffSec}" style="width:75px" /></label>
            <label style="display:flex;align-items:center;gap:5px"><input id="ipRefreshCF" type="checkbox" ${ipu.refreshCloudflarePool ? "checked" : ""} /> ${esc(t("ipup_refresh_cf"))}</label>
            <label style="display:flex;align-items:center;gap:5px"><input id="ipProbe" type="checkbox" ${ipu.probeOnUpdate ? "checked" : ""} /> ${esc(t("ipup_probe"))}</label>
            <label style="display:flex;align-items:center;gap:5px"><input id="ipApply" type="checkbox" ${ipu.applyOnUpdate ? "checked" : ""} /> ${esc(t("ipup_apply"))}</label>
          </div>
          <div class="toolbar" style="margin-top:8px">
            <input id="ipFeeds" value="${esc((ipu.customFeedUrls || []).join(", "))}" placeholder="${esc(t("ipup_feeds_ph"))}" style="flex:1;min-width:260px" />
            <button class="btn btn-primary" id="ipSave">${esc(t("ipup_save"))}</button>
            <button class="btn" id="ipRunNow">${esc(t("ipup_run_now"))}</button>
            <button class="btn" id="ipStart">${esc(t("ipup_start"))}</button>
            <button class="btn btn-danger" id="ipStop">${esc(t("ipup_stop"))}</button>
          </div>
          <table><thead><tr><th>${esc(t("th_time"))}</th><th>${esc(t("th_kind"))}</th><th>${esc(t("th_pool"))}</th><th>${esc(t("th_event"))}</th></tr></thead><tbody>${ipRows || `<tr><td colspan=4 style='color:var(--muted)'>${esc(t("ipup_empty"))}</td></tr>`}</tbody></table>
        </div>
        <div class="card">
          <h3>${esc(t("sched_title"))}</h3>
          <div class="toolbar" style="margin-top:12px">
            <label>${esc(t("sched_refresh"))} <input id="scRef" type="number" value="${sc.refreshIntervalSec}" style="width:100px" /></label>
            <label>${esc(t("sched_health"))} <input id="scHealth" type="number" value="${sc.healthCheckSec}" style="width:100px" /></label>
            <button class="btn btn-primary" id="scStart">${esc(t("ipup_start"))}</button>
            <button class="btn btn-danger" id="scStop">${esc(t("ipup_stop"))}</button>
          </div>
          <table><thead><tr><th>${esc(t("th_time"))}</th><th>${esc(t("th_kind"))}</th><th>${esc(t("th_event"))}</th></tr></thead><tbody>${evRows || `<tr><td colspan=3 style='color:var(--muted)'>${esc(t("sched_empty"))}</td></tr>`}</tbody></table>
        </div>`;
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
      $("scStop").onclick = async () => { await api("POST", "/api/v1/scheduler/stop", {}); await loadSnapshot(); toast(t("toast_sched_stopped")); };
      return;
    }

    if (activeView === "doctor") {
      const items = (doctorReport?.items || []).map((it) => `<tr><td><span class="badge ${it.status}">${esc(it.status.toUpperCase())}</span></td><td><strong>${esc(it.name)}</strong></td><td>${esc(it.detail)}<div style="font-size:12px;color:var(--muted)">${esc(it.hint || "")}</div></td></tr>`).join("");
      root.innerHTML = `
        <div class="card">
          <div class="toolbar"><button class="btn btn-primary" id="btnDocRun">${esc(t("doctor_run"))}</button></div>
          <table><thead><tr><th>${esc(t("th_status"))}</th><th>${esc(t("th_check"))}</th><th>${esc(t("th_detail_hint"))}</th></tr></thead><tbody>${items || `<tr><td colspan=3 style='color:var(--muted)'>${esc(t("doctor_empty"))}</td></tr>`}</tbody></table>
        </div>`;
      $("btnDocRun").onclick = async () => { doctorReport = await api("GET", `/api/v1/doctor?lang=${encodeURIComponent(lang)}`); renderView(); };
      return;
    }

    if (activeView === "logs") {
      const text = logsList.map((l) => `${l.timestamp} [${l.level.toUpperCase()}] ${l.component}: ${l.message}`).join("\n");
      root.innerHTML = `<div class="card"><h3 style="margin-bottom:10px">${esc(t("logs_title"))}</h3><div class="log-box">${esc(text || t("logs_empty"))}</div></div>`;
    }
  }

  // Wire navigation & top actions
  $("navMenu").querySelectorAll(".nav-item").forEach((btn) => {
    btn.onclick = async () => {
      $("navMenu").querySelectorAll(".nav-item").forEach((b) => b.classList.remove("active"));
      btn.classList.add("active");
      activeView = btn.dataset.view;
      if (activeView === "doctor") {
        try { doctorReport = await api("GET", `/api/v1/doctor?lang=${encodeURIComponent(lang)}`); } catch {}
      }
      if (activeView === "logs" && logsList.length === 0) {
        try { logsList = await api("GET", "/api/v1/logs?limit=200"); } catch {}
      }
      renderView();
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
  $("btnHealth").onclick = async () => { try { await api("POST", "/api/v1/jobs/health", { source: "webui" }); toast(t("toast_health_started")); } catch (e) { toast(e.message, true); } };
  $("btnProbe").onclick = async () => { try { await api("POST", "/api/v1/jobs/probe", { source: "webui" }); toast(t("toast_probe_started")); } catch (e) { toast(e.message, true); } };
  $("btnPreview").onclick = async () => { try { await api("POST", "/api/v1/apply/previews", { source: "webui" }); toast(t("toast_preview_started")); } catch (e) { toast(e.message, true); } };
  $("btnRestore").onclick = async () => {
    if (!confirm(t("restore_confirm"))) return;
    try { const out = await api("POST", "/api/v1/hosts/restore", { fromBackup: false }); toast(`Restored (DNS flush: ${out.flush.status})`); await loadSnapshot(); } catch (e) { toast(e.message, true); }
  };
  $("btnCancelJob").onclick = async () => {
    if (!snapshot?.activeJob) return;
    try { await api("POST", `/api/v1/jobs/${encodeURIComponent(snapshot.activeJob.jobId)}/cancel`, {}); toast(t("toast_cancel_sent")); } catch (e) { toast(e.message, true); }
  };

  applyLocale();
  loadSnapshot().then(connectSSE);
})();
