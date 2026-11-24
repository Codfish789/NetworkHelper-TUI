(() => {
  const I18N = {
    en: {
      nav_overview: "Overview", nav_rules: "Rules & Groups", nav_subs: "Subscriptions", nav_results: "Probe Results",
      nav_resolvers: "DNS Resolvers", nav_proxy: "Local Proxy & CA", nav_scheduler: "Scheduler & IP Update",
      nav_doctor: "Doctor", nav_logs: "Live Logs",
      act_health: "Health Check", act_probe: "Probe Only", act_preview: "Preview & Apply",
      act_restore: "Restore Hosts", act_cancel: "Cancel",
    },
    zh: {
      nav_overview: "总览", nav_rules: "加速规则", nav_subs: "云端订阅", nav_results: "测速结果",
      nav_resolvers: "解析节点", nav_proxy: "本地代理与 CA", nav_scheduler: "定时与 IP 更新",
      nav_doctor: "系统自检", nav_logs: "运行日志",
      act_health: "健康检查", act_probe: "仅测速", act_preview: "预览并优化",
      act_restore: "还原 Hosts", act_cancel: "取消任务",
    },
  };

  // Capture session token from URL fragment and strip from browser history immediately.
  if (location.hash.includes("token=")) {
    const params = new URLSearchParams(location.hash.slice(1));
    const tok = params.get("token");
    if (tok) {
      sessionStorage.setItem("nh_webui_token", tok);
      history.replaceState(null, "", location.pathname + location.search);
    }
  }

  let lang = localStorage.getItem("nh_lang") || (navigator.language.startsWith("zh") ? "zh" : "en");
  let theme = localStorage.getItem("nh_theme") || "dark";
  document.documentElement.setAttribute("data-theme", theme);

  let activeView = "overview";
  let snapshot = null;
  let doctorReport = null;
  let logsList = [];
  let resolverBench = [];
  let refreshTimer = null;
  let sse = null;

  const $ = (id) => document.getElementById(id);
  const token = () => sessionStorage.getItem("nh_webui_token") || "";

  function toast(msg, isErr = false) {
    const el = document.createElement("div");
    el.className = "toast" + (isErr ? " err" : "");
    el.textContent = msg;
    $("toastStack").appendChild(el);
    setTimeout(() => el.remove(), 3800);
  }

  async function api(method, path, body) {
    const headers = { Accept: "application/json", Authorization: "Bearer " + token() };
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
    const dict = I18N[lang] || I18N.en;
    document.querySelectorAll("[data-i18n]").forEach((el) => {
      const k = el.getAttribute("data-i18n");
      if (dict[k]) el.textContent = dict[k];
    });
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
    const modeLabels = { hosts_optimize: "HOSTS OPTIMIZE", sni_guard: "SNI GUARD", combined: "OPTIMIZE + SNI GUARD", disabled: "DISABLED" };
    $("modeBadge").textContent = `MODE: ${modeLabels[eff] || eff.toUpperCase()}`;
    const hb = $("hostsBadge");
    hb.textContent = `HOSTS: ${snapshot.hosts.entryCount} (${snapshot.hosts.writable ? "WRITABLE" : "READ-ONLY"})`;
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
    sse.onopen = () => { $("sseBadge").textContent = "SSE: live"; };
    sse.onerror = () => { $("sseBadge").textContent = "SSE: reconnecting…"; };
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
    ["job.started","job.progress","job.completed","job.failed","job.canceled","rules.updated","config.updated","hosts.applied","hosts.restored","proxy.started","proxy.stopped","scheduler.event","subscriptions.updated","subscription.synced","ip_update.started","ip_update.stopped","ip_update.event","log.entry","resync_required"].forEach((t) => {
      sse.addEventListener(t, handle);
    });
  }

  function esc(s) {
    return String(s ?? "").replace(/[&<>"']/g, (c) => ({ "&":"&amp;","<":"&lt;",">":"&gt;",'"':"&quot;","'":"&#39;" }[c]));
  }

  function openPreviewModal(plan) {
    $("modalTitle").textContent = `Preview Optimization Plan (${plan.planId})`;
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
        Added: <strong>${sum.added}</strong> · Replaced: <strong>${sum.replaced}</strong> · Removed: <strong>${sum.removed}</strong> · Unchanged: <strong>${sum.unchanged}</strong>
      </p>
      <table><thead><tr><th>Action</th><th>Domain</th><th>Current IP</th><th>Planned IP</th></tr></thead><tbody>${rows || "<tr><td colspan=4>No changes</td></tr>"}</tbody></table>
    `;
    $("modalFoot").innerHTML = `
      <button class="btn" id="btnCancelModal">Close</button>
      <button class="btn btn-primary" id="btnConfirmCommit">Commit Plan to Hosts</button>
    `;
    $("modalBackdrop").classList.remove("hidden");
    $("btnCancelModal").onclick = closeModal;
    $("btnConfirmCommit").onclick = async () => {
      try {
        const out = await api("POST", `/api/v1/apply/previews/${encodeURIComponent(plan.planId)}/commit`, {});
        toast(`Applied ${out.entryCount} entries (DNS flush: ${out.flush.status})`);
        closeModal();
        await loadSnapshot();
      } catch (e) {
        toast("Commit failed: " + e.message, true);
      }
    };
  }

  function closeModal() { $("modalBackdrop").classList.add("hidden"); }

  function renderView() {
    const root = $("viewContainer");
    if (!snapshot) {
      root.innerHTML = `<div class="card">Connecting to NetworkHelper-Core… Ensure launch URL contains <code>#token=...</code>.</div>`;
      return;
    }

    if (activeView === "overview") {
      const enabledCount = snapshot.rules.filter((r) => r.enabled).length;
      const modes = snapshot.modes || { hostsOptimize: true, sniGuard: false, effectiveMode: "hosts_optimize" };
      const entryRows = (snapshot.hosts.entries || []).map((e) => `<tr><td>${esc(e.domain)}</td><td><code>${esc(e.ip)}</code></td><td>${esc(e.ruleId || "-")}</td></tr>`).join("");
      root.innerHTML = `
        <div class="card">
          <h3 style="margin-bottom:10px">Operating Modes</h3>
          <div class="toolbar" style="margin-bottom:0">
            <label style="display:flex;align-items:center;gap:8px;background:var(--panel-alt);padding:10px 14px;border-radius:8px;border:1px solid var(--border);cursor:pointer">
              <input type="checkbox" id="chkHostsOpt" ${modes.hostsOptimize ? "checked" : ""} />
              <div><strong>Hosts Optimize</strong><div style="font-size:11px;color:var(--muted)">Select fastest IPs for acceleration</div></div>
            </label>
            <label style="display:flex;align-items:center;gap:8px;background:var(--panel-alt);padding:10px 14px;border-radius:8px;border:1px solid var(--border);cursor:pointer">
              <input type="checkbox" id="chkSniGuard" ${modes.sniGuard ? "checked" : ""} />
              <div><strong>SNI Guard</strong><div style="font-size:11px;color:var(--muted)">Anti-SNI blocking via local TLS proxy</div></div>
            </label>
          </div>
        </div>
        <div class="grid-kpi">
          <div class="card"><div class="kpi-label">Active Hosts Entries</div><div class="kpi-value">${snapshot.hosts.entryCount}</div><div class="kpi-sub">${esc(snapshot.hosts.path)}</div></div>
          <div class="card"><div class="kpi-label">Enabled Rules</div><div class="kpi-value">${enabledCount} / ${snapshot.rules.length}</div><div class="kpi-sub">${snapshot.groups.length} groups</div></div>
          <div class="card"><div class="kpi-label">Local MITM Proxy</div><div class="kpi-value">${snapshot.proxy.running ? "Running" : "Stopped"}</div><div class="kpi-sub">${esc(snapshot.proxy.listen)} (${esc(snapshot.proxy.sniMode)})</div></div>
          <div class="card"><div class="kpi-label">Scheduler</div><div class="kpi-value">${snapshot.scheduler.running ? "Running" : "Stopped"}</div><div class="kpi-sub">Runs: ${snapshot.scheduler.runCount} · Health: ${snapshot.scheduler.healthCount}</div></div>
        </div>
        <div class="card">
          <h3 style="margin-bottom:12px">Active Managed Hosts Mappings</h3>
          <table><thead><tr><th>Domain</th><th>IP Address</th><th>Rule</th></tr></thead><tbody>${entryRows || "<tr><td colspan=3 style='color:var(--muted)'>No managed entries written yet. Click Preview & Apply to optimize.</td></tr>"}</tbody></table>
        </div>`;
      const saveModes = async () => {
        try {
          await api("PATCH", "/api/v1/config", {
            expectedVersion: snapshot.configVersion,
            hostsOptimize: $("chkHostsOpt").checked,
            sniGuard: $("chkSniGuard").checked,
          });
          await loadSnapshot();
          toast("Operating modes updated");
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
          <button class="btn btn-sm" data-grp-on="${esc(g.name)}">On</button>
          <button class="btn btn-sm" data-grp-off="${esc(g.name)}">Off</button>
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
          <h3 style="margin-bottom:10px">Rule Groups</h3>
          <div class="toolbar">${grpBtns}</div>
          <table><thead><tr><th>On</th><th>Rule</th><th>Group</th><th>Domains</th></tr></thead><tbody>${rows}</tbody></table>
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
          <td><strong>${esc(s.name || s.id)}</strong><div style="font-size:11px;color:var(--muted)">${esc(s.id)} ${s.groupPrefix ? `· prefix: ${esc(s.groupPrefix)}` : ""}</div></td>
          <td><code style="font-size:11px">${esc(s.url)}</code></td>
          <td>${s.updateIntervalSec > 0 ? `${s.updateIntervalSec}s` : "manual"} · ${s.autoApply ? "auto-apply" : "pull-only"}</td>
          <td>${s.ruleCount || 0}</td>
          <td>${s.lastError ? `<span class="badge fail">${esc(s.lastError)}</span>` : `<span class="badge ok">${esc(s.lastSuccessAt ? s.lastSuccessAt.slice(0, 19).replace("T", " ") : "ready")}</span>`}</td>
          <td>
            <button class="btn btn-sm btn-primary" data-sub-sync="${esc(s.id)}">Sync</button>
            <button class="btn btn-sm btn-danger" data-sub-del="${esc(s.id)}">Del</button>
          </td>
        </tr>`).join("");
      root.innerHTML = `
        <div class="card">
          <div style="display:flex;justify-content:space-between;align-items:center;margin-bottom:12px">
            <h3>Cloud Subscription Sources</h3>
            <button class="btn btn-primary" id="btnSubSyncAll">Sync All Enabled</button>
          </div>
          <div class="toolbar" style="flex-wrap:wrap;gap:8px;margin-bottom:14px">
            <input id="subId" placeholder="ID (e.g. cloud-pack)" style="width:140px" />
            <input id="subName" placeholder="Display name" style="width:150px" />
            <input id="subUrl" placeholder="https://example.com/rules.yaml" style="min-width:260px;flex:1" />
            <input id="subInt" type="number" value="3600" min="0" style="width:95px" title="Interval seconds (0=manual)" />
            <input id="subPrefix" placeholder="Group prefix" style="width:120px" />
            <label style="display:flex;align-items:center;gap:5px"><input id="subAuto" type="checkbox" checked /> Auto-apply</label>
            <button class="btn btn-primary" id="btnSubAdd">Save Subscription</button>
          </div>
          <table><thead><tr><th>On</th><th>Name / ID</th><th>Cloud URL</th><th>Schedule</th><th>Rules</th><th>Status</th><th>Actions</th></tr></thead><tbody>${rows || "<tr><td colspan=7 style='color:var(--muted)'>No cloud subscriptions configured yet. Add an HTTP(S) YAML/JSON rule pack URL above.</td></tr>"}</tbody></table>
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
          toast("Subscription saved");
          await loadSnapshot();
        } catch (e) { toast(e.message, true); }
      };
      $("btnSubSyncAll").onclick = async () => {
        try {
          const res = await api("POST", "/api/v1/subscriptions/sync-all", {});
          toast(`Synced ${(res || []).length} subscription(s)`);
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
            toast(`Synced ${r.subscriptionId}: ${r.ruleCount} rules (applied=${r.applied})`);
            await loadSnapshot();
          } catch (e) { toast(e.message, true); }
        };
      });
      root.querySelectorAll("[data-sub-del]").forEach((b) => {
        b.onclick = async () => {
          if (!confirm(`Delete subscription '${b.dataset.subDel}' and its imported rules?`)) return;
          try { await api("DELETE", `/api/v1/subscriptions/${encodeURIComponent(b.dataset.subDel)}`); toast("Subscription deleted"); await loadSnapshot(); }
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
      root.innerHTML = `<div class="card"><h3 style="margin-bottom:12px">Latest Probe Results &amp; SNI Diagnostics</h3><table><thead><tr><th>Rule</th><th>Status</th><th>Best IP</th><th>Latency</th><th>Jitter</th><th>Notes</th></tr></thead><tbody>${rows || "<tr><td colspan=6 style='color:var(--muted)'>Run Probe Only or Preview & Apply to see measurements.</td></tr>"}</tbody></table></div>`;
      return;
    }

    if (activeView === "resolvers") {
      const rows = resolverBench.map((n) => `<tr><td>${esc(n.name)}</td><td>${esc(n.type.toUpperCase())}</td><td><code>${esc(n.address)}</code></td><td><span class="badge ${n.success ? "ok" : "fail"}">${n.success ? "OK" : "FAIL"}</span></td><td>${n.latencyMs.toFixed(1)} ms</td><td>${esc((n.ips || []).join(", ") || n.error || "-")}</td></tr>`).join("");
      root.innerHTML = `
        <div class="card">
          <div class="toolbar">
            <input id="benchDomain" value="store.steampowered.com" placeholder="Target domain" />
            <button class="btn btn-primary" id="btnRunBench">Benchmark All Resolvers</button>
          </div>
          <table><thead><tr><th>Name</th><th>Type</th><th>Address</th><th>Status</th><th>Latency</th><th>Result / Error</th></tr></thead><tbody>${rows || "<tr><td colspan=6 style='color:var(--muted)'>Click Benchmark All Resolvers to test DoH / DoT / UDP / System upstreams.</td></tr>"}</tbody></table>
        </div>`;
      $("btnRunBench").onclick = async () => {
        try {
          await api("POST", "/api/v1/jobs/resolvers", { domain: $("benchDomain").value, source: "webui" });
          toast("Resolver benchmark started");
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
            <h3>Local MITM Reverse Proxy</h3>
            <p style="margin:8px 0;color:var(--muted)">Status: <strong>${p.running ? "Running" : "Stopped"}</strong> · Listen: <code>${esc(p.listen)}</code> · SNI: <strong>${esc(p.sniMode)}</strong></p>
            <p style="margin-bottom:12px;color:var(--muted)">HTTPS Reqs: ${p.httpsRequests} · Tunneled (bypass allowlist): ${p.tunneledConns} · Leaf Cert Cache: ${p.certCacheSize}</p>
            <div class="toolbar">
              <button class="btn btn-primary" id="pStart">Start Proxy</button>
              <button class="btn btn-danger" id="pStop">Stop Proxy</button>
              <button class="btn" id="pRestart">Restart</button>
            </div>
          </div>
          <div class="card">
            <h3>Local Root CA &amp; OS Trust</h3>
            <p style="margin:8px 0;color:var(--muted)">Exists: <strong>${ca.exists}</strong> · System Trusted: <strong>${ca.systemTrusted}</strong></p>
            <p style="margin-bottom:12px;color:var(--muted);font-size:12px">${esc(ca.systemTrustDetail || ca.error || ca.certPath)}</p>
            <div class="toolbar">
              <button class="btn" id="caInit">Init CA</button>
              <button class="btn btn-primary" id="caInstall">Install OS Trust</button>
              <button class="btn btn-danger" id="caRemove">Remove OS Trust</button>
            </div>
          </div>
        </div>`;
      $("pStart").onclick = async () => { try { await api("POST", "/api/v1/proxy/start", {}); await loadSnapshot(); toast("Proxy started"); } catch (e) { toast(e.message, true); } };
      $("pStop").onclick = async () => { try { await api("POST", "/api/v1/proxy/stop", {}); await loadSnapshot(); toast("Proxy stopped"); } catch (e) { toast(e.message, true); } };
      $("pRestart").onclick = async () => { try { await api("POST", "/api/v1/proxy/restart", {}); await loadSnapshot(); toast("Proxy restarted"); } catch (e) { toast(e.message, true); } };
      $("caInit").onclick = async () => { try { await api("POST", "/api/v1/ca/init", {}); await loadSnapshot(); toast("CA initialized"); } catch (e) { toast(e.message, true); } };
      $("caInstall").onclick = async () => { try { await api("POST", "/api/v1/ca/install", {}); await loadSnapshot(); toast("CA installed"); } catch (e) { toast(e.message, true); } };
      $("caRemove").onclick = async () => { try { await api("POST", "/api/v1/ca/remove", {}); await loadSnapshot(); toast("CA removed"); } catch (e) { toast(e.message, true); } };
      return;
    }

    if (activeView === "scheduler") {
      const sc = snapshot.scheduler;
      const ipu = snapshot.ipAutoUpdate || { enabled: false, running: false, intervalSec: 3600, attemptsPerInterval: 3, attemptSpacingSec: 1200, retryBackoffSec: 30, refreshCloudflarePool: true, probeOnUpdate: true, applyOnUpdate: false, customFeedUrls: [], recentEvents: [] };
      const evRows = (sc.recentEvents || []).slice().reverse().map((e) => `<tr><td>${esc(e.timestamp)}</td><td><span class="badge">${esc(e.kind)}</span></td><td>${esc(e.message)}</td></tr>`).join("");
      const ipRows = (ipu.recentEvents || []).slice().reverse().map((e) => `<tr><td>${esc(e.timestamp)}</td><td><span class="badge ${e.kind === "error" ? "fail" : e.kind === "updated" ? "ok" : ""}">${esc(e.kind)}</span></td><td>${e.poolSize || "-"}</td><td>${esc(e.message)}</td></tr>`).join("");
      root.innerHTML = `
        <div class="card" style="margin-bottom:14px">
          <h3>Scheduled IP-List Auto-Update</h3>
          <p style="margin:6px 0 12px;color:var(--muted);font-size:12px">
            Status: <strong>${ipu.running ? "Running" : "Stopped"}</strong> · Schedule: <strong>${ipu.attemptsPerInterval} attempts / ${ipu.intervalSec}s</strong> (every ${ipu.attemptSpacingSec}s) · Window attempts: ${ipu.attemptsInWindow || 0} · Total: ${ipu.totalAttempts || 0} · Pool: ${ipu.lastPoolSize || 0}
          </p>
          <div class="toolbar" style="flex-wrap:wrap;gap:10px">
            <label style="display:flex;align-items:center;gap:5px"><input id="ipEnabled" type="checkbox" ${ipu.enabled ? "checked" : ""} /> Enabled</label>
            <label>Interval (s): <input id="ipInterval" type="number" min="1" value="${ipu.intervalSec}" style="width:90px" /></label>
            <label>Attempts / Interval: <input id="ipAttempts" type="number" min="1" max="120" value="${ipu.attemptsPerInterval}" style="width:75px" /></label>
            <label>Retry Backoff (s): <input id="ipBackoff" type="number" min="1" value="${ipu.retryBackoffSec}" style="width:75px" /></label>
            <label style="display:flex;align-items:center;gap:5px"><input id="ipRefreshCF" type="checkbox" ${ipu.refreshCloudflarePool ? "checked" : ""} /> Refresh CF Pool</label>
            <label style="display:flex;align-items:center;gap:5px"><input id="ipProbe" type="checkbox" ${ipu.probeOnUpdate ? "checked" : ""} /> Probe on Update</label>
            <label style="display:flex;align-items:center;gap:5px"><input id="ipApply" type="checkbox" ${ipu.applyOnUpdate ? "checked" : ""} /> Auto-Apply IPs</label>
          </div>
          <div class="toolbar" style="margin-top:8px">
            <input id="ipFeeds" value="${esc((ipu.customFeedUrls || []).join(", "))}" placeholder="Custom IP/CIDR feed URLs (comma-separated, optional)" style="flex:1;min-width:260px" />
            <button class="btn btn-primary" id="ipSave">Save Schedule</button>
            <button class="btn" id="ipRunNow">Run Attempt Now</button>
            <button class="btn" id="ipStart">Start</button>
            <button class="btn btn-danger" id="ipStop">Stop</button>
          </div>
          <table><thead><tr><th>Time</th><th>Kind</th><th>Pool</th><th>Event</th></tr></thead><tbody>${ipRows || "<tr><td colspan=4 style='color:var(--muted)'>No IP auto-update events yet.</td></tr>"}</tbody></table>
        </div>
        <div class="card">
          <h3>Dual-Cycle Background Scheduler</h3>
          <div class="toolbar" style="margin-top:12px">
            <label>Refresh (s): <input id="scRef" type="number" value="${sc.refreshIntervalSec}" style="width:100px" /></label>
            <label>Health (s): <input id="scHealth" type="number" value="${sc.healthCheckSec}" style="width:100px" /></label>
            <button class="btn btn-primary" id="scStart">Start</button>
            <button class="btn btn-danger" id="scStop">Stop</button>
          </div>
          <table><thead><tr><th>Time</th><th>Kind</th><th>Event</th></tr></thead><tbody>${evRows || "<tr><td colspan=3 style='color:var(--muted)'>No scheduler events yet.</td></tr>"}</tbody></table>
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
          toast("IP Auto-Update schedule saved");
          await loadSnapshot();
        } catch (e) { toast(e.message, true); }
      };
      $("ipRunNow").onclick = async () => {
        try { await api("POST", "/api/v1/ip-update/run", {}); toast("IP update attempt finished"); await loadSnapshot(); }
        catch (e) { toast(e.message, true); }
      };
      $("ipStart").onclick = async () => { try { await api("POST", "/api/v1/ip-update/start", {}); await loadSnapshot(); toast("IP Auto-Update started"); } catch (e) { toast(e.message, true); } };
      $("ipStop").onclick = async () => { try { await api("POST", "/api/v1/ip-update/stop", {}); await loadSnapshot(); toast("IP Auto-Update stopped"); } catch (e) { toast(e.message, true); } };
      $("scStart").onclick = async () => {
        try {
          await api("POST", "/api/v1/scheduler/start", { refreshIntervalSec: Number($("scRef").value), healthCheckSec: Number($("scHealth").value) });
          await loadSnapshot(); toast("Scheduler started");
        } catch (e) { toast(e.message, true); }
      };
      $("scStop").onclick = async () => { await api("POST", "/api/v1/scheduler/stop", {}); await loadSnapshot(); toast("Scheduler stopped"); };
      return;
    }

    if (activeView === "doctor") {
      const items = (doctorReport?.items || []).map((it) => `<tr><td><span class="badge ${it.status}">${esc(it.status.toUpperCase())}</span></td><td><strong>${esc(it.name)}</strong></td><td>${esc(it.detail)}<div style="font-size:12px;color:var(--muted)">${esc(it.hint || "")}</div></td></tr>`).join("");
      root.innerHTML = `
        <div class="card">
          <div class="toolbar"><button class="btn btn-primary" id="btnDocRun">Run Diagnostics</button></div>
          <table><thead><tr><th>Status</th><th>Check</th><th>Detail &amp; Hint</th></tr></thead><tbody>${items || "<tr><td colspan=3 style='color:var(--muted)'>Click Run Diagnostics.</td></tr>"}</tbody></table>
        </div>`;
      $("btnDocRun").onclick = async () => { doctorReport = await api("GET", "/api/v1/doctor"); renderView(); };
      return;
    }

    if (activeView === "logs") {
      const text = logsList.map((l) => `${l.timestamp} [${l.level.toUpperCase()}] ${l.component}: ${l.message}`).join("\n");
      root.innerHTML = `<div class="card"><h3 style="margin-bottom:10px">Real-Time Core Logs</h3><div class="log-box">${esc(text || "No logs yet.")}</div></div>`;
    }
  }

  // Wire navigation & top actions
  $("navMenu").querySelectorAll(".nav-item").forEach((btn) => {
    btn.onclick = async () => {
      $("navMenu").querySelectorAll(".nav-item").forEach((b) => b.classList.remove("active"));
      btn.classList.add("active");
      activeView = btn.dataset.view;
      if (activeView === "doctor" && !doctorReport) {
        try { doctorReport = await api("GET", "/api/v1/doctor"); } catch {}
      }
      if (activeView === "logs" && logsList.length === 0) {
        try { logsList = await api("GET", "/api/v1/logs?limit=200"); } catch {}
      }
      renderView();
    };
  });

  $("btnLang").onclick = () => { lang = lang === "en" ? "zh" : "en"; localStorage.setItem("nh_lang", lang); applyLocale(); };
  $("btnTheme").onclick = () => { theme = theme === "dark" ? "light" : "dark"; localStorage.setItem("nh_theme", theme); document.documentElement.setAttribute("data-theme", theme); };
  $("modalClose").onclick = closeModal;
  $("btnHealth").onclick = async () => { try { await api("POST", "/api/v1/jobs/health", { source: "webui" }); toast("Health check started"); } catch (e) { toast(e.message, true); } };
  $("btnProbe").onclick = async () => { try { await api("POST", "/api/v1/jobs/probe", { source: "webui" }); toast("Probe started"); } catch (e) { toast(e.message, true); } };
  $("btnPreview").onclick = async () => { try { await api("POST", "/api/v1/apply/previews", { source: "webui" }); toast("Generating preview plan…"); } catch (e) { toast(e.message, true); } };
  $("btnRestore").onclick = async () => {
    if (!confirm("Restore hosts by removing NetworkHelper managed block?")) return;
    try { const out = await api("POST", "/api/v1/hosts/restore", { fromBackup: false }); toast(`Restored (DNS flush: ${out.flush.status})`); await loadSnapshot(); } catch (e) { toast(e.message, true); }
  };
  $("btnCancelJob").onclick = async () => {
    if (!snapshot?.activeJob) return;
    try { await api("POST", `/api/v1/jobs/${encodeURIComponent(snapshot.activeJob.jobId)}/cancel`, {}); toast("Cancel requested"); } catch (e) { toast(e.message, true); }
  };

  applyLocale();
  loadSnapshot().then(connectSSE);
})();
