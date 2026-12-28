(() => {
  const W = window.NH_WEBUI;
  const {
    MAX_CUSTOM_PRESETS,
    state,
    $,
    t,
    icon,
    esc,
    asArray,
    fmtMs,
    fmtSpeed,
    fmtBytes,
    formatShortTime,
    pickEarliestNextTime,
    isValidHostsIP,
    isValidHostsDomain,
    isValidLoopbackListen,
    isValidCustomProviderID,
    isPassthroughMode,
    loadCustomPresets,
    deleteCustomPreset,
    parseStrictInt,
    downloadFile,
    copyText,
    toast,
    api,
    caBundleUrl,
    caFirefoxPolicy,
    applyFirefoxPolicy,
    removeFirefoxPolicy,
    hasAnyDirtyForm,
    updateDirtyIndicators,
    loadBackups,
    loadHostsRaw,
    applyHostsRawFeedbackDOM,
    handleHostsApplyOutcome,
    ensureCaTrustedThen,
    startDirectApply,
    stopOptimization,
    loadSnapshot,
    updateChrome,
  } = W;

  const SCENE_PRESETS = [
    {
      id: "dev",
      labelKey: "rules.presetDev",
      groups: new Set(["Development", "Public CDN", "Knowledge", "Cloud Storage", "Productivity", "Developer", "CDN"]),
    },
    {
      id: "gaming",
      labelKey: "rules.presetGaming",
      groups: new Set(["Steam", "Steam CDN", "Gaming Platforms", "Consoles", "Mods", "Gaming"]),
    },
    {
      id: "ai",
      labelKey: "rules.presetAi",
      groups: new Set(["AI"]),
    },
    {
      id: "all",
      labelKey: "rules.presetAll",
      groups: new Set(["*"]),
    },
  ];

  const { DEFAULT_CDN_PROVIDERS } = W;

  function renderJobCardHtml(job) {
    if (!job || (job.status !== "running" && job.status !== "queued" && job.status !== "canceling")) {
      return "";
    }
    const label = job.message || t("home.runningJob", { kind: job.kind || "job" });
    const hasTotal = typeof job.total === "number" && job.total > 0;
    const pct = hasTotal ? Math.min(100, Math.round((Number(job.done || 0) / job.total) * 100)) : 35;
    return `
      <div class="nh-card nh-banner" id="activeJobCard" style="padding:12px 16px;border:1px solid var(--primary-soft-hover)">
        <div class="nh-flex-between">
          <div class="nh-flex-row" style="min-width:0;gap:12px;flex:1">
            <span class="nh-dot nh-pulse-dot" style="width:8px;height:8px;background:var(--primary)"></span>
            <div style="min-width:0;flex:1">
              <div class="nh-flex-row" style="gap:8px">
                <span id="activeJobMessage" class="truncate" style="font-size:13px;font-weight:500">${esc(label)}</span>
                ${hasTotal ? `<span id="activeJobCount" class="mono tabular-nums" style="font-size:11.5px;color:var(--muted)">${esc(job.done || 0)}/${esc(job.total)}</span>` : ""}
              </div>
              <div class="nh-progress" style="margin-top:6px" role="progressbar" aria-label="${esc(label)}" aria-valuemin="0" aria-valuemax="100" aria-valuenow="${pct}">
                <div class="nh-progress-fill" id="activeJobBar" style="width:${pct}%"></div>
              </div>
            </div>
          </div>
          <button type="button" class="nh-btn nh-btn-ghost nh-btn-sm" id="btnCancelActiveJob">
            ${icon("square", "", 12)}
            <span>${esc(t("home.cancelJob"))}</span>
          </button>
        </div>
      </div>
    `;
  }

  function wireActiveJobCancel() {
    const btn = $("btnCancelActiveJob");
    if (!btn) return;
    btn.onclick = async () => {
      const jobId = state.snapshot?.activeJob?.jobId;
      if (!jobId) return;
      try {
        await api("POST", `/api/v1/jobs/${encodeURIComponent(jobId)}/cancel`, {});
        toast(t("toast.jobCanceled"), "info");
      } catch (e) {
        toast(t("toast.actionFailed", { error: e.message }), true);
      }
    };
  }

  function updateActiveJobBanner() {
    const host = $("activeJobSlot");
    if (!host) return;
    host.innerHTML = renderJobCardHtml(state.snapshot?.activeJob);
    wireActiveJobCancel();
  }

  function deriveMode(snapshot) {
    const m = snapshot?.modes || {};
    if (m.hostsOptimize && m.sniGuard) return "both";
    if (m.hostsOptimize) return "hosts";
    if (m.sniGuard) return "sni";
    return "off";
  }

  function formatProbeStatus(status) {
    switch (String(status || "").toLowerCase()) {
      case "ok": return t("activity.statusOk");
      case "warn":
      case "warning": return t("activity.statusWarn");
      case "fail":
      case "failed":
      case "error": return t("activity.statusFail");
      case "skip":
      case "skipped": return t("activity.statusSkip");
      case "no_candidate": return t("activity.statusNoCandidate");
      case "sni_blocked": return t("activity.statusSniBlocked");
      case "reused": return t("activity.statusReused");
      default: return String(status || "");
    }
  }

  function probeStatusTone(status, sniRescued) {
    const s = String(status || "").toLowerCase();
    if (s === "ok" || s === "reused") return "success";
    if (sniRescued) return "primary";
    if (s === "fail" || s === "failed" || s === "error") return "danger";
    return "warn";
  }

  function buildMappingsTableHtml(entries, query) {
    const q = String(query || "").trim().toLowerCase();
    const filtered = q
      ? entries.filter((e) =>
          String(e.domain || "").toLowerCase().includes(q) ||
          String(e.ip || "").toLowerCase().includes(q) ||
          String(e.ruleId || "").toLowerCase().includes(q))
      : entries;

    if (filtered.length === 0) {
      return `
        <div class="nh-empty">
          <div class="nh-empty-icon">${icon("globe", "", 22)}</div>
          <p class="nh-empty-msg">${esc(entries.length === 0 ? t("home.noHosts") : t("rules.noRules"))}</p>
        </div>
      `;
    }
    return `
      <div class="nh-table-wrap select-text">
        <table class="nh-table">
          <thead>
            <tr>
              <th>${esc(t("activity.colDomain"))}</th>
              <th>${esc(t("activity.colIp"))}</th>
              <th>${esc(t("activity.colRule"))}</th>
            </tr>
          </thead>
          <tbody>
            ${filtered.map((e) => `
              <tr>
                <td class="mono" style="color:var(--text)">${esc(e.domain)}</td>
                <td class="mono tabular-nums" style="color:var(--text-secondary)">${esc(e.ip)}</td>
                <td style="color:var(--muted);font-size:12px">${esc(e.ruleId || "—")}</td>
              </tr>
            `).join("")}
          </tbody>
        </table>
      </div>
    `;
  }

  /* ==========================================================================
     1. HOME VIEW
     ========================================================================== */
  function renderHomeView(root) {
    const snap = state.snapshot;
    if (!snap) return;
    const mode = deriveMode(snap);
    const modeDesc = mode === "both"
      ? t("home.modeDescBoth")
      : mode === "hosts"
        ? t("home.modeDescHosts")
        : mode === "sni"
          ? t("home.modeDescSni")
          : t("home.modeDescOff");

    const hostEntries = asArray(snap.hosts?.entries);
    const rules = asArray(snap.rules);
    const enabledRules = rules.filter((r) => r.enabled).length;
    const safeBackups = asArray(state.backupsList);
    const staticCount = Number(snap.hosts?.entryCount || 0);
    const dynamicCount = Number(snap.hosts?.dynamicEntryCount || 0);
    const isActivated = staticCount + dynamicCount > 0;
    const activeJob = snap.activeJob;
    const isWorking = activeJob && (activeJob.kind === "preview" || activeJob.kind === "apply");
    const hasActiveJob = Boolean(activeJob && (activeJob.status === "running" || activeJob.status === "queued" || activeJob.status === "canceling"));
    const proxyLockedOn = Boolean(snap.modes?.sniGuard && snap.proxy?.running);
    const passthroughActive = isPassthroughMode(snap);
    const homeCaBadgeCls = snap.ca?.systemTrusted ? "nh-badge-success" : (passthroughActive ? "nh-badge-primary" : "nh-badge-warn");
    const homeCaBadgeText = snap.ca?.systemTrusted ? t("home.trusted") : (passthroughActive ? t("proxy.passthroughNoCa") : t("home.untrusted"));

    const autoUpdateActive = Boolean(
      snap.scheduler?.running ||
      snap.ipAutoUpdate?.running ||
      snap.speedTestSchedule?.running
    );
    const nextAutoRaw = pickEarliestNextTime([
      { running: snap.scheduler?.running, nextAt: snap.scheduler?.nextRefreshAt },
      { running: snap.ipAutoUpdate?.running, nextAt: snap.ipAutoUpdate?.nextAttemptAt },
      { running: snap.speedTestSchedule?.running, nextAt: snap.speedTestSchedule?.nextRunAt },
    ]);
    const nextAutoTime = formatShortTime(nextAutoRaw);

    let statusBadgeHtml;
    if (isWorking) {
      statusBadgeHtml = `<span class="nh-badge nh-badge-primary"><span class="nh-dot nh-pulse-dot"></span>${esc(t("home.statusStarting"))}</span>`;
    } else if (isActivated) {
      statusBadgeHtml = `<span class="nh-badge nh-badge-success"><span class="nh-dot nh-pulse-dot"></span>${esc(t("home.statusActivated"))}</span>`;
    } else {
      statusBadgeHtml = `<span class="nh-badge nh-badge-neutral"><span class="nh-dot"></span>${esc(t("home.statusInactive"))}</span>`;
    }

    const heroActionsHtml = isActivated
      ? `
        <button type="button" class="nh-btn nh-btn-secondary" id="btnHomeUpdate" ${mode === "off" || hasActiveJob ? "disabled" : ""}>
          ${icon("refresh", "", 14)}
          <span>${esc(t("home.updateNow"))}</span>
        </button>
        <button type="button" class="nh-btn nh-btn-danger" id="btnHomeStop" ${isWorking ? "disabled" : ""}>
          ${icon("square", "", 14)}
          <span>${esc(t("home.stopNow"))}</span>
        </button>
      `
      : `
        <button type="button" class="nh-btn nh-btn-primary" id="btnHomeStart" ${mode === "off" || hasActiveJob ? "disabled" : ""}>
          ${icon("zap", "", 14)}
          <span>${esc(t("home.optimizeNow"))}</span>
        </button>
      `;

    let bottomBodyHtml = "";
    if (state.homeTab === "mappings") {
      bottomBodyHtml = `
        <div class="nh-tab-panel">
          <div style="padding:12px 20px;border-bottom:1px solid var(--divider)" class="nh-flex-between">
            <div class="nh-search-wrap" style="flex:1;min-width:180px;max-width:320px">
              <span class="nh-search-icon">${icon("search", "", 14)}</span>
              <input id="homeMappingsSearch" class="nh-input nh-input-sm nh-search-input" value="${esc(state.homeSearch)}" placeholder="${esc(t("home.searchMappings"))}" aria-label="${esc(t("home.searchMappings"))}" />
              ${state.homeSearch ? `<button type="button" class="nh-search-clear" id="btnHomeSearchClear" aria-label="${esc(t("common.clearSearch"))}">${icon("x", "", 13)}</button>` : ""}
            </div>
            <button type="button" class="nh-btn nh-btn-secondary nh-btn-sm" id="btnHomeFlushDns">
              ${icon("refresh", "", 13)}
              <span>${esc(t("activity.flushDns"))}</span>
            </button>
          </div>
          <div id="homeMappingsTable">${buildMappingsTableHtml(hostEntries, state.homeSearch)}</div>
        </div>
      `;
    } else if (state.homeTab === "backups") {
      bottomBodyHtml = `
        <div class="nh-tab-panel">
          ${safeBackups.length === 0
            ? `<div class="nh-empty"><div class="nh-empty-icon">${icon("history", "", 22)}</div><p class="nh-empty-msg">${esc(t("home.noBackups"))}</p></div>`
            : `<div class="nh-list">
                ${safeBackups.map((b) => `
                  <div class="nh-list-row">
                    <div class="select-text" style="min-width:0;flex:1">
                      <div class="mono truncate" style="font-size:12.5px;color:var(--text)">${esc(b.id)}</div>
                      <div class="tabular-nums" style="font-size:11.5px;color:var(--muted)">
                        ${esc(formatShortTime(b.createdAt))} · ${esc(fmtBytes(b.sizeBytes || 0))}${typeof b.entryCount === "number" ? ` · ${esc(t("home.entriesCount", { count: b.entryCount }))}` : ""}
                      </div>
                    </div>
                    <div class="nh-flex-row">
                      <button type="button" class="nh-btn nh-btn-ghost nh-btn-sm" data-preview-backup="${esc(b.id)}">
                        ${icon("eye", "", 14)}
                        <span>${esc(t("rules.subPreview"))}</span>
                      </button>
                      <button type="button" class="nh-btn nh-btn-secondary nh-btn-sm" data-restore-backup="${esc(b.id)}">
                        ${esc(t("home.restoreAction"))}
                      </button>
                    </div>
                  </div>
                `).join("")}
              </div>`}
        </div>
      `;
    } else {
      const rawDoc = state.hostsRaw;
      const editorLoaded = Boolean(rawDoc);
      const editorWritable = Boolean(rawDoc ? rawDoc.writable : snap.hosts?.writable);
      const hasValidDigest = Boolean(rawDoc && rawDoc.digest);
      const canEdit = editorLoaded && editorWritable && hasValidDigest && !state.hostsRawStale;
      const digestShort = rawDoc?.digest ? String(rawDoc.digest).slice(0, 12) : "";
      const editorPath = rawDoc?.path || snap.hosts?.path || "—";
      const fb = state.hostsRawFeedback;
      const fbTone = fb ? (fb.level === "fail" || fb.isErr ? "danger" : (fb.level === "warn" ? "warn" : "success")) : "";

      bottomBodyHtml = `
        <div class="nh-tab-panel nh-card-pad nh-stack-sm">
          <div class="nh-flex-between">
            <div class="nh-flex-row" style="min-width:0">
              <span class="mono truncate select-text" title="${esc(editorPath)}" style="font-size:12px;color:var(--text-secondary);max-width:300px">${esc(editorPath)}</span>
              <span class="nh-badge ${editorWritable ? "nh-badge-success" : "nh-badge-warn"}"><span class="nh-dot"></span>${esc(editorWritable ? t("home.writable") : t("home.readOnly"))}</span>
              ${digestShort ? `<span class="nh-badge nh-badge-neutral mono" id="hostsRawDigest">${esc(digestShort)}</span>` : ""}
            </div>
            <div class="nh-flex-row">
              ${state.hostsRawDirty ? `
                <span class="nh-badge nh-badge-warn nh-chip-in">${esc(t("settings.unsavedChanges"))}</span>
                <button type="button" class="nh-btn nh-btn-ghost nh-btn-sm" id="btnHostsRawDiscard" ${!rawDoc ? "disabled" : ""}>
                  ${icon("undo", "", 13)}
                  <span>${esc(t("common.discard"))}</span>
                </button>
              ` : ""}
              <button type="button" class="nh-btn nh-btn-secondary nh-btn-sm" id="btnHostsRawLoad">
                ${icon("refresh", "", 13)}
                <span>${esc(t("home.hostsReload"))}</span>
              </button>
              <button type="button" class="nh-btn nh-btn-primary nh-btn-sm" id="btnHostsRawSave" ${!state.hostsRawDirty || !canEdit ? "disabled" : ""}>
                ${icon("save", "", 13)}
                <span>${esc(t("common.save"))}</span>
              </button>
            </div>
          </div>

          ${state.hostsRawStale ? `<div class="nh-alert nh-alert-warn" id="hostsStaleBanner" role="alert">${icon("alert", "", 15)}<span>${esc(t("home.hostsStaleBanner"))}</span></div>` : ""}

          <div class="nh-stack-sm" style="gap:6px">
            <div class="nh-flex-row">
              <input id="hostsQuickIp" class="nh-input nh-input-sm mono" style="width:176px" value="${esc(state.homeQuickIp)}" placeholder="${esc(t("home.hostsQuickIpPlaceholder"))}" aria-label="${esc(t("home.hostsQuickIpPlaceholder"))}" ${canEdit ? "" : "disabled"} />
              <input id="hostsQuickDomain" class="nh-input nh-input-sm mono" style="flex:1;min-width:180px" value="${esc(state.homeQuickDomain)}" placeholder="${esc(t("home.hostsQuickDomainPlaceholder"))}" aria-label="${esc(t("home.hostsQuickDomainPlaceholder"))}" ${canEdit ? "" : "disabled"} />
              <button type="button" class="nh-btn nh-btn-secondary nh-btn-sm" id="btnHostsQuickAdd" ${canEdit ? "" : "disabled"}>
                ${icon("plus", "", 13)}
                <span>${esc(t("home.hostsQuickAdd"))}</span>
              </button>
            </div>
            <div id="hostsQuickError" class="nh-alert nh-alert-danger ${state.homeQuickError ? "" : "hidden"}" role="alert">${esc(state.homeQuickError)}</div>
          </div>

          <div id="hostsRawFeedback" class="nh-alert ${fb ? `nh-alert-${fbTone}` : "hidden"}" role="${fbTone === "danger" ? "alert" : "status"}">${fb ? esc(fb.msg) : ""}</div>

          <textarea id="hostsRawContent" class="nh-textarea mono select-text" rows="11" spellcheck="false" aria-label="${esc(t("home.editHosts"))}" placeholder="${esc(t("home.hostsEditorPlaceholder"))}" ${canEdit ? "" : "readonly"} ${editorLoaded ? "" : "disabled"}></textarea>
        </div>
      `;
    }

    root.innerHTML = `
      <div class="nh-page-shell nh-page">
        <header class="nh-page-header">
          <h1 class="nh-page-title">${esc(t("home.title"))}</h1>
        </header>

        ${snap.hosts?.writeError ? `
          <div class="nh-alert nh-alert-warn nh-banner" role="alert">
            ${icon("alert", "", 15)}
            <span>${esc(snap.hosts.writeError)}</span>
          </div>
        ` : ""}

        <div id="activeJobSlot">${renderJobCardHtml(activeJob)}</div>

        <div class="nh-card nh-hero-card ${isActivated ? "nh-hero-active" : ""}">
          <div class="nh-flex-between" style="align-items:flex-start">
            <div class="nh-stack-sm" style="gap:6px;min-width:0">
              <div class="nh-flex-row" style="gap:10px">
                ${statusBadgeHtml}
                <span class="tabular-nums" style="font-size:12px;color:var(--muted)">${esc(snap.hosts?.writable ? t("home.writable") : t("home.readOnly"))}</span>
                ${isActivated ? `<span class="tabular-nums nh-chip-in" style="font-size:12px;font-weight:500;color:var(--success)">· ${esc(t("home.mappingCounts", { count: staticCount, dynamic: dynamicCount }))}</span>` : ""}
              </div>
              <p style="font-size:13.5px;color:var(--text-secondary);max-width:540px">${esc(modeDesc)}</p>
              ${isActivated ? `<p style="font-size:12px;color:var(--muted)">${esc(t("home.restoreHint"))}</p>` : ""}
            </div>
            <div class="nh-flex-row" style="flex-shrink:0">${heroActionsHtml}</div>
          </div>

          <div class="nh-segmented is-full" role="tablist" aria-label="${esc(t("home.title"))}">
            <button type="button" class="nh-seg-btn" role="tab" data-mode="hosts" aria-selected="${mode === "hosts" ? "true" : "false"}">${esc(t("home.modeHosts"))}</button>
            <button type="button" class="nh-seg-btn" role="tab" data-mode="sni" aria-selected="${mode === "sni" ? "true" : "false"}">${esc(t("home.modeSni"))}</button>
            <button type="button" class="nh-seg-btn" role="tab" data-mode="both" aria-selected="${mode === "both" ? "true" : "false"}">${esc(t("home.modeBoth"))}</button>
          </div>
        </div>

        <div class="nh-grid-3">
          <div class="nh-card nh-card-interactive nh-metric-card">
            <div class="nh-metric-top">
              <span class="nh-metric-label">${icon("globe", "", 14)}${esc(t("home.acceleratedHosts"))}</span>
              <button type="button" class="nh-link-btn" id="btnHomeGoRules">${esc(t("home.viewAll"))}${icon("arrowUpRight", "", 12)}</button>
            </div>
            <div class="nh-metric-bottom">
              <span class="nh-metric-num tabular-nums">${esc(staticCount + dynamicCount)}</span>
              <span class="nh-metric-sub tabular-nums">${esc(t("home.rulesSummary", { enabled: enabledRules, total: rules.length }))}</span>
            </div>
          </div>

          <div class="nh-card nh-card-interactive nh-metric-card">
            <div class="nh-metric-top">
              <span class="nh-metric-label">${icon("shield", "", 14)}${esc(t("home.sniProxy"))}</span>
              <span title="${proxyLockedOn ? esc(t("proxy.lockedBySniGuard")) : ""}">
                <button type="button" role="switch" id="btnHomeProxySwitch" class="nh-switch" aria-checked="${snap.proxy?.running ? "true" : "false"}" aria-label="${esc(t("home.sniProxy"))}" ${proxyLockedOn ? "disabled" : ""}>
                  <span class="nh-switch-thumb"></span>
                </button>
              </span>
            </div>
            <div class="nh-metric-bottom" style="align-items:center">
              <div style="min-width:0">
                <div class="nh-metric-status">${esc(snap.proxy?.running ? t("common.running") : t("common.stopped"))}</div>
                <div class="mono nh-metric-sub truncate">${esc(snap.proxy?.listen || "—")}</div>
              </div>
              <div class="nh-flex-row" style="gap:6px;flex-shrink:0">
                <span class="nh-badge ${homeCaBadgeCls}"><span class="nh-dot"></span>${esc(homeCaBadgeText)}</span>
                <button type="button" class="nh-link-btn" id="btnHomeGoProxy" aria-label="${esc(t("home.goProxy"))}">${icon("arrowUpRight", "", 14)}</button>
              </div>
            </div>
          </div>

          <div class="nh-card nh-card-interactive nh-metric-card">
            <div class="nh-metric-top">
              <span class="nh-metric-label">${icon("clock", "", 14)}${esc(t("home.autoUpdate"))}</span>
              <button type="button" class="nh-link-btn" id="btnHomeGoSettings">${esc(t("home.configure"))}${icon("arrowUpRight", "", 12)}</button>
            </div>
            <div class="nh-metric-bottom" style="align-items:center">
              <span class="nh-metric-status">${esc(autoUpdateActive ? t("common.active") : t("common.paused"))}</span>
              <span class="nh-metric-sub tabular-nums truncate">${esc(nextAutoTime !== "—" ? nextAutoTime : t("common.off"))}</span>
            </div>
          </div>
        </div>

        <div class="nh-card nh-card-clip">
          <div class="nh-card-head">
            <div class="nh-segmented" role="tablist" aria-label="${esc(t("home.managedHosts"))}">
              <button type="button" class="nh-seg-btn" role="tab" data-home-tab="mappings" aria-selected="${state.homeTab === "mappings" ? "true" : "false"}">${esc(t("home.managedHosts"))} (${hostEntries.length})</button>
              <button type="button" class="nh-seg-btn" role="tab" data-home-tab="backups" aria-selected="${state.homeTab === "backups" ? "true" : "false"}">${esc(t("home.backups"))} (${safeBackups.length})</button>
              <button type="button" class="nh-seg-btn" role="tab" data-home-tab="editor" aria-selected="${state.homeTab === "editor" ? "true" : "false"}">${esc(t("home.editHosts"))}</button>
            </div>
          </div>
          ${bottomBodyHtml}
        </div>
      </div>
    `;

    wireActiveJobCancel();

    // Hero actions
    const runOptimize = async () => {
      try {
        await startDirectApply();
      } catch (e) {
        toast(t("toast.actionFailed", { error: e.message }), true);
      }
    };
    if ($("btnHomeStart")) {
      $("btnHomeStart").onclick = async () => {
        if (snap.modes?.sniGuard && !snap.ca?.systemTrusted && !isPassthroughMode(snap)) {
          await ensureCaTrustedThen(runOptimize);
        } else {
          await runOptimize();
        }
      };
    }
    if ($("btnHomeUpdate")) {
      $("btnHomeUpdate").onclick = async () => {
        if (snap.modes?.sniGuard && !snap.ca?.systemTrusted && !isPassthroughMode(snap)) {
          await ensureCaTrustedThen(runOptimize);
        } else {
          await runOptimize();
        }
      };
    }
    if ($("btnHomeStop")) {
      $("btnHomeStop").onclick = async () => {
        try {
          await stopOptimization();
        } catch (e) {
          toast(t("toast.actionFailed", { error: e.message }), true);
        }
      };
    }

    // 3-way Mode SegmentedControl
    root.querySelectorAll("[data-mode]").forEach((btn) => {
      btn.onclick = async () => {
        const nextMode = btn.dataset.mode;
        const hostsOptimize = nextMode === "hosts" || nextMode === "both";
        const sniGuard = nextMode === "sni" || nextMode === "both";
        const applyMode = async () => {
          try {
            await api("PATCH", "/api/v1/config", {
              expectedVersion: state.snapshot?.configVersion,
              hostsOptimize,
              sniGuard,
            });
            toast(t("toast.modeUpdated"));
            await loadSnapshot();
          } catch (e) {
            toast(t("toast.actionFailed", { error: e.message }), true);
          }
        };
        if (sniGuard && !state.snapshot?.ca?.systemTrusted && !isPassthroughMode(state.snapshot)) {
          await ensureCaTrustedThen(applyMode);
        } else {
          await applyMode();
        }
      };
    });

    // Metric quick nav & proxy switch
    if ($("btnHomeGoRules")) $("btnHomeGoRules").onclick = () => W.navigateTo && W.navigateTo("rules");
    if ($("btnHomeGoProxy")) $("btnHomeGoProxy").onclick = () => W.navigateTo && W.navigateTo("proxy");
    if ($("btnHomeGoSettings")) $("btnHomeGoSettings").onclick = () => W.navigateTo && W.navigateTo("settings");
    if ($("btnHomeProxySwitch")) {
      $("btnHomeProxySwitch").onclick = async () => {
        if (proxyLockedOn) return;
        const enable = !snap.proxy?.running;
        const runToggle = async () => {
          try {
            await api("POST", enable ? "/api/v1/proxy/start" : "/api/v1/proxy/stop", {});
            toast(t("toast.proxyUpdated"));
            await loadSnapshot();
          } catch (e) {
            toast(t("toast.actionFailed", { error: e.message }), true);
          }
        };
        if (enable && !snap.ca?.systemTrusted && !isPassthroughMode(snap)) {
          await ensureCaTrustedThen(runToggle);
        } else {
          await runToggle();
        }
      };
    }

    // Bottom tabs
    root.querySelectorAll("[data-home-tab]").forEach((btn) => {
      btn.onclick = async () => {
        const next = btn.dataset.homeTab;
        if (!next || next === state.homeTab) return;
        state.homeTab = next;
        if (next === "backups") {
          await loadBackups();
        } else if (next === "editor" && (!state.hostsRaw || !state.hostsRawDirty)) {
          try { await loadHostsRaw(); } catch (e) {
            state.hostsRawFeedback = { msg: e.message, level: "fail", isErr: true };
          }
        }
        if (W.renderView) W.renderView();
      };
    });

    // Mappings tab controls
    if ($("homeMappingsSearch")) {
      $("homeMappingsSearch").oninput = (e) => {
        state.homeSearch = String(e?.target?.value ?? $("homeMappingsSearch").value ?? "");
        const tbl = $("homeMappingsTable");
        if (tbl) tbl.innerHTML = buildMappingsTableHtml(hostEntries, state.homeSearch);
      };
    }
    if ($("btnHomeSearchClear")) {
      $("btnHomeSearchClear").onclick = () => {
        state.homeSearch = "";
        if (W.renderView) W.renderView();
      };
    }
    if ($("btnHomeFlushDns")) {
      $("btnHomeFlushDns").onclick = async () => {
        try {
          const res = await api("POST", "/api/v1/hosts/flush", {});
          const st = res?.status || "ok";
          toast(t("toast.hostsFlushed", { status: st }), st === "failed");
        } catch (e) {
          toast(t("toast.actionFailed", { error: e.message }), true);
        }
      };
    }

    // Backups tab controls
    root.querySelectorAll("[data-preview-backup]").forEach((b) => {
      b.onclick = async () => {
        const id = b.dataset.previewBackup;
        try {
          const doc = await api("GET", `/api/v1/hosts/backups/${encodeURIComponent(id)}`);
          if (W.openBackupPreviewModal) W.openBackupPreviewModal(doc);
        } catch (e) {
          toast(t("toast.actionFailed", { error: e.message }), true);
        }
      };
    });
    root.querySelectorAll("[data-restore-backup]").forEach((b) => {
      b.onclick = () => {
        const id = b.dataset.restoreBackup;
        W.openConfirmDialog({
          title: t("home.restoreBackupTitle"),
          description: t("home.restoreBackupDesc", { id }),
          confirmLabel: t("home.restoreAction"),
          cancelLabel: t("common.cancel"),
          danger: true,
          onConfirm: async () => {
            const out = await api("POST", `/api/v1/hosts/restore/${encodeURIComponent(id)}`, {});
            const handled = await handleHostsApplyOutcome(out, { action: "backup_restore" });
            if (handled.outcome.committed) {
              await loadSnapshot(Boolean(handled.reloadError));
            }
            return true;
          },
        });
      };
    });

    // Editor tab controls
    if ($("hostsRawContent")) {
      $("hostsRawContent").value = state.hostsRawDraft !== null ? state.hostsRawDraft : (state.hostsRaw?.content || "");
      const markEditorDirty = () => {
        const wasDirty = state.hostsRawDirty;
        state.hostsRawDraft = String($("hostsRawContent").value || "");
        state.hostsRawDirty = true;
        state.viewFormDirty = true;
        updateDirtyIndicators();
        if (!wasDirty && $("btnHostsRawSave")) {
          $("btnHostsRawSave").disabled = false;
        }
      };
      $("hostsRawContent").addEventListener("input", markEditorDirty);
      $("hostsRawContent").addEventListener("change", markEditorDirty);
    }
    if ($("hostsQuickIp")) {
      $("hostsQuickIp").oninput = () => {
        state.homeQuickIp = $("hostsQuickIp").value;
        state.homeQuickError = "";
        if ($("hostsQuickError")) $("hostsQuickError").classList.add("hidden");
      };
    }
    if ($("hostsQuickDomain")) {
      $("hostsQuickDomain").oninput = () => {
        state.homeQuickDomain = $("hostsQuickDomain").value;
        state.homeQuickError = "";
        if ($("hostsQuickError")) $("hostsQuickError").classList.add("hidden");
      };
    }
    if ($("btnHostsRawLoad")) {
      $("btnHostsRawLoad").onclick = async () => {
        try {
          await loadHostsRaw();
          state.hostsRawFeedback = null;
          state.homeQuickError = "";
          state.viewFormDirty = hasAnyDirtyForm();
          toast(t("toast.hostsLoaded"));
          if (W.renderView) W.renderView();
        } catch (e) {
          applyHostsRawFeedbackDOM({ msg: e.message, level: "fail", isErr: true });
          toast(t("toast.actionFailed", { error: e.message }), true);
        }
      };
    }
    if ($("btnHostsRawDiscard")) {
      $("btnHostsRawDiscard").onclick = () => {
        if (!state.hostsRaw) return;
        state.hostsRawDirty = false;
        state.hostsRawDraft = null;
        state.hostsRawFeedback = null;
        state.homeQuickError = "";
        state.viewFormDirty = hasAnyDirtyForm();
        updateDirtyIndicators();
        if (W.renderView) W.renderView();
      };
    }
    if ($("btnHostsQuickAdd")) {
      $("btnHostsQuickAdd").onclick = () => {
        if (!state.hostsRaw) {
          applyHostsRawFeedbackDOM({ msg: t("home.hostsReloadRequired"), level: "fail", isErr: true });
          return;
        }
        if (state.hostsRawStale) {
          applyHostsRawFeedbackDOM({ msg: t("home.hostsStaleBanner"), level: "fail", isErr: true });
          return;
        }
        if (!state.hostsRaw.writable) {
          applyHostsRawFeedbackDOM({ msg: t("home.hostsReadOnlyError"), level: "fail", isErr: true });
          return;
        }
        const ip = ($("hostsQuickIp")?.value || "").trim();
        const domain = ($("hostsQuickDomain")?.value || "").trim();
        if (!isValidHostsIP(ip)) {
          state.homeQuickError = t("home.hostsInvalidIp");
          if ($("hostsQuickError")) {
            $("hostsQuickError").textContent = state.homeQuickError;
            $("hostsQuickError").classList.remove("hidden");
          }
          return;
        }
        if (!isValidHostsDomain(domain)) {
          state.homeQuickError = t("home.hostsInvalidDomain");
          if ($("hostsQuickError")) {
            $("hostsQuickError").textContent = state.homeQuickError;
            $("hostsQuickError").classList.remove("hidden");
          }
          return;
        }
        state.homeQuickError = "";
        if ($("hostsQuickError")) $("hostsQuickError").classList.add("hidden");
        const ta = $("hostsRawContent");
        const cur = ta ? String(ta.value || "") : "";
        const sep = cur.includes("\r\n") ? "\r\n" : "\n";
        const prefix = cur && !cur.endsWith("\n") ? cur + sep : cur;
        const nextContent = prefix + `${ip} ${domain}${sep}`;
        if (ta) ta.value = nextContent;
        state.hostsRawDraft = nextContent;
        state.hostsRawDirty = true;
        state.viewFormDirty = true;
        state.homeQuickIp = "";
        state.homeQuickDomain = "";
        if ($("hostsQuickIp")) $("hostsQuickIp").value = "";
        if ($("hostsQuickDomain")) $("hostsQuickDomain").value = "";
        updateDirtyIndicators();
        applyHostsRawFeedbackDOM({ msg: t("home.hostsQuickAdded", { ip, domain }), level: "ok", isErr: false });
        if ($("btnHostsRawSave")) $("btnHostsRawSave").disabled = false;
      };
    }
    if ($("btnHostsRawSave")) {
      $("btnHostsRawSave").onclick = async () => {
        if (!state.hostsRaw || !String(state.hostsRaw.digest || "").trim()) {
          applyHostsRawFeedbackDOM({ msg: t("home.hostsReloadRequired"), level: "fail", isErr: true });
          return;
        }
        if (state.hostsRawStale) {
          applyHostsRawFeedbackDOM({ msg: t("home.hostsStaleBanner"), level: "fail", isErr: true });
          return;
        }
        if (!state.hostsRaw.writable) {
          applyHostsRawFeedbackDOM({ msg: t("home.hostsReadOnlyError"), level: "fail", isErr: true });
          return;
        }
        const content = $("hostsRawContent") ? String($("hostsRawContent").value || "") : "";
        try {
          const out = await api("PUT", "/api/v1/hosts/raw", {
            content,
            expectedDigest: String(state.hostsRaw.digest).trim(),
            createBackup: true,
            flushDns: true,
          });
          const handled = await handleHostsApplyOutcome(out, { action: "manual", editorContent: content });
          if (handled.outcome.committed) {
            await loadSnapshot(Boolean(handled.reloadError));
          }
        } catch (e) {
          applyHostsRawFeedbackDOM({ msg: e.message, level: "fail", isErr: true });
          toast(t("toast.actionFailed", { error: e.message }), true);
        }
      };
    }
  }

  /* ==========================================================================
     2. RULES PAGE (RULES + SUBSCRIPTIONS SUB-TABS)
     ========================================================================== */
  function groupIconName(groupName) {
    const g = String(groupName || "").toLowerCase();
    if (g.includes("steam") || g.includes("gaming") || g.includes("console")) return "gamepad";
    if (g.includes("dev") || g.includes("code") || g.includes("git")) return "code";
    if (g.includes("cdn") || g.includes("cloud")) return "cloud";
    if (g.includes("security") || g.includes("captcha") || g.includes("auth")) return "shieldCheck";
    return "globe";
  }

  function matchesRuleStatusFilter(rule, res, statusFilter) {
    if (!statusFilter || statusFilter === "all") return true;
    if (statusFilter === "disabled") return !rule.enabled;
    if (!rule.enabled) return false;
    const st = String(res?.status || "").toLowerCase();
    if (statusFilter === "ok") {
      return st === "ok" || st === "reused" || Boolean(res?.sniRescued);
    }
    if (statusFilter === "no_candidate") {
      return st === "no_candidate" || st === "fail" || st === "failed" || st === "error" || st === "sni_blocked";
    }
    return true;
  }

  function buildGroupedRules(rules, query, resultByRule = new Map(), statusFilter = "all", sortMode = "default") {
    const q = String(query || "").trim().toLowerCase();
    const order = [];
    const byName = new Map();
    const counts = new Map();

    for (const rule of rules) {
      const groupName = rule.group || "Custom";
      const st = counts.get(groupName) || { total: 0, enabled: 0 };
      st.total += 1;
      if (rule.enabled) st.enabled += 1;
      counts.set(groupName, st);

      const res = resultByRule.get(rule.id);
      if (!matchesRuleStatusFilter(rule, res, statusFilter)) continue;

      if (q) {
        const matches =
          String(rule.name || "").toLowerCase().includes(q) ||
          String(rule.id || "").toLowerCase().includes(q) ||
          groupName.toLowerCase().includes(q) ||
          asArray(rule.domains).some((d) => String(d || "").toLowerCase().includes(q));
        if (!matches) continue;
      }
      if (!byName.has(groupName)) {
        order.push(groupName);
        byName.set(groupName, []);
      }
      byName.get(groupName).push(rule);
    }

    return order.map((name) => {
      const list = byName.get(name);
      if (sortMode === "latency") {
        list.sort((a, b) => {
          const ra = resultByRule.get(a.id);
          const rb = resultByRule.get(b.id);
          const la = (typeof ra?.bestLatencyMs === "number" && Number.isFinite(ra.bestLatencyMs) && ra.bestLatencyMs > 0) ? ra.bestLatencyMs : Infinity;
          const lb = (typeof rb?.bestLatencyMs === "number" && Number.isFinite(rb.bestLatencyMs) && rb.bestLatencyMs > 0) ? rb.bestLatencyMs : Infinity;
          if (la !== lb) return la - lb;
          return String(a.name || a.id || "").localeCompare(String(b.name || b.id || ""));
        });
      } else if (sortMode === "name") {
        list.sort((a, b) => String(a.name || a.id || "").localeCompare(String(b.name || b.id || "")));
      }
      const st = counts.get(name) || { total: list.length, enabled: 0 };
      return { name, rules: list, totalCount: st.total, enabledCount: st.enabled };
    });
  }

  function renderRulesListContent(snap) {
    const rules = asArray(snap.rules);
    const resultByRule = new Map();
    asArray(snap.lastResults).forEach((r) => {
      if (r && r.ruleId) resultByRule.set(r.ruleId, r);
    });
    const sections = buildGroupedRules(rules, state.rulesSearch, resultByRule, state.rulesStatusFilter, state.rulesSort);
    if (!state.rulesInitOpen && sections.length > 0) {
      state.rulesOpenGroups = new Set([sections[0].name]);
      state.rulesInitOpen = true;
    }

    const searching = state.rulesSearch.trim().length > 0 || state.rulesStatusFilter !== "all";
    const hasActiveJob = Boolean(snap.activeJob && (snap.activeJob.status === "running" || snap.activeJob.status === "queued" || snap.activeJob.status === "canceling"));

    if (sections.length === 0) {
      return `
        <div class="nh-card nh-card-clip">
          <div class="nh-empty">
            <div class="nh-empty-icon">${icon("sliders", "", 22)}</div>
            <p class="nh-empty-msg">${esc(t("rules.noRules"))}</p>
          </div>
        </div>
      `;
    }

    return `
      <div class="nh-stack-sm">
        ${sections.map((grp) => {
          const allEnabled = grp.totalCount > 0 && grp.enabledCount === grp.totalCount;
          const indet = grp.enabledCount > 0 && grp.enabledCount < grp.totalCount;
          const isOpen = searching || state.rulesOpenGroups.has(grp.name);
          const checkIcon = indet ? icon("minus", "", 11) : (allEnabled ? icon("check", "", 11) : "");
          return `
            <div class="nh-card nh-card-clip">
              <div class="nh-group-header">
                <button type="button" role="checkbox" class="nh-checkbox" aria-checked="${indet ? "mixed" : (allEnabled ? "true" : "false")}" aria-label="${esc(grp.name)}" data-toggle-group="${esc(grp.name)}" data-group-next="${allEnabled ? "false" : "true"}">
                  ${checkIcon}
                </button>
                <button type="button" class="nh-group-toggle" aria-expanded="${isOpen ? "true" : "false"}" data-drawer-group="${esc(grp.name)}">
                  <div class="nh-flex-row" style="min-width:0;gap:10px">
                    <span class="nh-group-icon">${icon(groupIconName(grp.name), "", 15)}</span>
                    <span class="truncate" style="font-size:13.5px;font-weight:600;color:var(--text)">${esc(grp.name)}</span>
                    <span class="tabular-nums" style="font-size:12px;color:var(--muted)">${grp.enabledCount}/${grp.totalCount}</span>
                  </div>
                  <span class="nh-group-chevron ${isOpen ? "is-open" : ""}">${icon("chevronDown", "", 16)}</span>
                </button>
              </div>
              ${isOpen ? `
                <div class="nh-group-body nh-drawer-enter">
                  ${grp.rules.map((rule) => {
                    const doms = asArray(rule.domains);
                    const primaryDom = doms[0] || "";
                    const extraDom = doms.length > 1 ? ` +${doms.length - 1}` : "";
                    const res = resultByRule.get(rule.id);
                    const sourceBadge = rule.builtin
                      ? `<span class="nh-badge nh-badge-primary">${esc(t("rules.builtin"))}</span>`
                      : rule.subscriptionId
                        ? `<span class="nh-badge nh-badge-neutral">${esc(t("rules.subscribed"))}</span>`
                        : `<span class="nh-badge nh-badge-neutral">${esc(t("rules.custom"))}</span>`;

                    let telemetryHtml = "";
                    if (res) {
                      const tags = [];
                      if (res.cloudflareActive) tags.push(`<span class="nh-badge nh-badge-primary">${esc(t("activity.badgeCloudflare"))}</span>`);
                      if (res.selectedIpv6) tags.push(`<span class="nh-badge nh-badge-neutral">IPv6</span>`);
                      if (res.sniBlocked || res.sniRescued) tags.push(`<span class="nh-badge nh-badge-warn">${esc(t("activity.badgeSniBlocked"))}</span>`);
                      const speedStr = fmtSpeed(res.speedKBps);
                      telemetryHtml = `
                        <span class="nh-badge nh-badge-${probeStatusTone(res.status, res.sniRescued)}">${esc(res.sniRescued ? t("home.modeSni") : formatProbeStatus(res.status))}</span>
                        ${typeof res.bestLatencyMs === "number" ? `<span class="mono tabular-nums" style="font-size:11.5px;color:var(--success)">${esc(fmtMs(res.bestLatencyMs))}</span>` : ""}
                        ${speedStr !== "—" ? `<span class="mono tabular-nums" style="font-size:11.5px;color:var(--text-secondary)">${esc(speedStr)}</span>` : ""}
                        ${tags.join("")}
                      `;
                    }

                    return `
                      <div class="nh-rule-row">
                        <div class="nh-flex-row" style="min-width:0;flex:1;gap:10px">
                          <button type="button" role="switch" class="nh-switch" aria-checked="${rule.enabled ? "true" : "false"}" aria-label="${esc(rule.name)}" data-toggle-rule="${esc(rule.id)}">
                            <span class="nh-switch-thumb"></span>
                          </button>
                          <span class="truncate" style="font-size:13px;font-weight:500;color:var(--text)">${esc(rule.name)}</span>
                          ${sourceBadge}
                        </div>
                        <div class="nh-flex-row" style="gap:8px;flex-shrink:0">
                          ${telemetryHtml}
                          ${primaryDom ? `<span class="mono truncate select-text" title="${esc(doms.join(", "))}" style="font-size:12px;color:var(--text-secondary);max-width:190px">${esc(primaryDom)}${extraDom ? `<span style="color:var(--muted)">${esc(extraDom)}</span>` : ""}</span>` : ""}
                          <button type="button" class="nh-icon-btn is-primary" data-probe-rule="${esc(rule.id)}" aria-label="${esc(t("common.probe"))} ${esc(rule.name)}" title="${esc(t("common.probe"))}" ${hasActiveJob ? "disabled" : ""}>${icon("play", "", 14)}</button>
                          <button type="button" class="nh-icon-btn" data-edit-rule="${esc(rule.id)}" aria-label="${esc(t("common.edit"))} ${esc(rule.name)}" title="${esc(t("common.edit"))}">${icon("edit", "", 14)}</button>
                          ${rule.builtin ? `<button type="button" class="nh-icon-btn" data-reset-rule="${esc(rule.id)}" aria-label="${esc(t("rules.resetRule"))} ${esc(rule.name)}" title="${esc(t("rules.resetRule"))}">${icon("rotate", "", 14)}</button>` : ""}
                          ${!rule.builtin ? `<button type="button" class="nh-icon-btn is-danger" data-del-rule="${esc(rule.id)}" aria-label="${esc(t("common.delete"))} ${esc(rule.name)}" title="${esc(t("common.delete"))}">${icon("trash", "", 14)}</button>` : ""}
                        </div>
                      </div>
                    `;
                  }).join("")}
                </div>
              ` : ""}
            </div>
          `;
        }).join("")}
      </div>
    `;
  }

  function wireRulesDrawerEvents(container, rules, rulesVersion) {
    container.querySelectorAll("[data-drawer-group]").forEach((btn) => {
      btn.onclick = () => {
        const name = btn.dataset.drawerGroup;
        if (state.rulesOpenGroups.has(name)) state.rulesOpenGroups.delete(name);
        else state.rulesOpenGroups.add(name);
        if (W.renderView) W.renderView();
      };
    });
    container.querySelectorAll("[data-toggle-group]").forEach((cb) => {
      cb.onclick = async (e) => {
        if (e && typeof e.stopPropagation === "function") e.stopPropagation();
        const group = cb.dataset.toggleGroup;
        if (group === "*") return toast(t("rules.reservedGroup"), true);
        const enabled = cb.dataset.groupNext === "true";
        try {
          await api("POST", "/api/v1/rules/group-toggle", { group, enabled });
          toast(t("toast.groupUpdated"));
          await loadSnapshot();
        } catch (err) {
          toast(t("toast.actionFailed", { error: err.message }), true);
        }
      };
    });
    container.querySelectorAll("[data-toggle-rule]").forEach((sw) => {
      sw.onclick = async () => {
        const id = sw.dataset.toggleRule;
        const next = sw.getAttribute("aria-checked") !== "true";
        try {
          await api("PATCH", `/api/v1/rules/${encodeURIComponent(id)}`, { expectedVersion: rulesVersion, enabled: next });
          await loadSnapshot();
        } catch (err) {
          toast(t("toast.actionFailed", { error: err.message }), true);
        }
      };
    });
    container.querySelectorAll("[data-probe-rule]").forEach((btn) => {
      btn.onclick = async () => {
        const id = btn.dataset.probeRule;
        try {
          await api("POST", "/api/v1/jobs/probe", { source: "webui", ruleIds: [id], fresh: false, withSpeed: false });
          toast(t("toast.probeStarted"), "info");
        } catch (err) {
          toast(t("toast.actionFailed", { error: err.message }), true);
        }
      };
    });
    container.querySelectorAll("[data-edit-rule]").forEach((btn) => {
      btn.onclick = () => {
        const rule = rules.find((r) => r.id === btn.dataset.editRule);
        if (rule && W.openRuleEditorModal) W.openRuleEditorModal(rule);
      };
    });
    container.querySelectorAll("[data-reset-rule]").forEach((btn) => {
      btn.onclick = () => {
        const rule = rules.find((r) => r.id === btn.dataset.resetRule);
        if (!rule) return;
        W.openConfirmDialog({
          title: t("rules.resetRuleTitle"),
          description: t("rules.resetRuleDesc", { name: rule.name || rule.id }),
          confirmLabel: t("rules.resetRule"),
          cancelLabel: t("common.cancel"),
          danger: false,
          onConfirm: async () => {
            await api("POST", `/api/v1/rules/${encodeURIComponent(rule.id)}/reset`, {});
            toast(t("toast.ruleReset"));
            await loadSnapshot();
            return true;
          },
        });
      };
    });
    container.querySelectorAll("[data-del-rule]").forEach((btn) => {
      btn.onclick = () => {
        const rule = rules.find((r) => r.id === btn.dataset.delRule);
        if (!rule) return;
        W.openConfirmDialog({
          title: t("rules.deleteRuleTitle"),
          description: t("rules.deleteRuleDesc", { name: rule.name || rule.id }),
          confirmLabel: t("common.delete"),
          cancelLabel: t("common.cancel"),
          danger: true,
          onConfirm: async () => {
            await api("DELETE", `/api/v1/rules/${encodeURIComponent(rule.id)}`);
            toast(t("toast.ruleDeleted"));
            await loadSnapshot();
            return true;
          },
        });
      };
    });
  }

  async function applyPreset(snap, preset, isBuiltin = false) {
    const rules = asArray(snap?.rules);
    if (!rules.length || !preset) return;
    const ids = new Set(asArray(preset.ruleIds));
    const groups = new Set(preset.groups || []);
    const enabledRuleIds = [];
    let enable = 0, disable = 0;
    const matchedGroups = new Set();
    const matchedIds = new Set();
    for (const rule of rules) {
      const group = rule.group || "Custom";
      if (groups.has(group)) matchedGroups.add(group);
      if (ids.has(rule.id)) matchedIds.add(rule.id);
      const want = groups.has(group) || ids.has(rule.id);
      if (want) enabledRuleIds.push(rule.id);
      if (want && !rule.enabled) enable++;
      if (!want && rule.enabled) disable++;
    }
    if (!enabledRuleIds.length) {
      toast(t("rules.presetNoMatches"), true);
      return;
    }
    const missing = isBuiltin ? 0 : groups.size - matchedGroups.size + ids.size - matchedIds.size;
    const apply = async () => {
      if (snap.info?.instanceId !== state.snapshot?.info?.instanceId || snap.rulesVersion !== state.snapshot?.rulesVersion) {
        throw new Error(t("settings.draftExpired"));
      }
      if (enable || disable) {
        if (!Number.isSafeInteger(snap.rulesVersion)) throw new Error(t("settings.draftExpired"));
        await api("POST", "/api/v1/rules/selection", { expectedVersion: snap.rulesVersion, enabledRuleIds });
        toast(t("toast.groupUpdated"));
      }
      await loadSnapshot();
      return true;
    };
    if (missing) {
      W.openConfirmDialog({
        title: isBuiltin ? t(preset.labelKey) : preset.name,
        description: t("rules.presetPreview", { enable, disable, missing }),
        confirmLabel: t("common.apply"), cancelLabel: t("common.cancel"),
        danger: Boolean(disable), onConfirm: apply,
      });
      return;
    }
    await apply();
  }

  function renderRulesPageView(root) {
    const snap = state.snapshot;
    if (!snap) return;
    const isSubs = state.rulesTab === "subscriptions";
    const rules = asArray(snap.rules);
    const subs = asArray(snap.subscriptions);
    const allEnabled = rules.length > 0 && rules.every((r) => r.enabled);
    const hasEnabledRules = rules.some((r) => r.enabled);
    const customPresets = loadCustomPresets();
    const hasBuiltins = rules.some((r) => r.builtin);
    const hasActiveJob = Boolean(snap.activeJob && (snap.activeJob.status === "running" || snap.activeJob.status === "queued" || snap.activeJob.status === "canceling"));

    let bodyHtml = "";
    if (!isSubs) {
      bodyHtml = `
        <div class="nh-tab-panel nh-stack">
          <div id="activeJobSlot">${renderJobCardHtml(snap.activeJob)}</div>

          <div class="nh-flex-between">
            <div class="nh-search-wrap" style="flex:1;min-width:200px;max-width:340px">
              <span class="nh-search-icon">${icon("search", "", 14)}</span>
              <input id="rulesSearchInput" class="nh-input nh-input-surface nh-input-sm nh-search-input" value="${esc(state.rulesSearch)}" placeholder="${esc(t("rules.searchPlaceholder"))}" aria-label="${esc(t("rules.searchPlaceholder"))}" />
              ${state.rulesSearch ? `<button type="button" class="nh-search-clear" id="btnRulesSearchClear" aria-label="${esc(t("common.clearSearch"))}">${icon("x", "", 13)}</button>` : ""}
            </div>
            <div class="nh-flex-row">
              <button type="button" class="nh-btn nh-btn-secondary nh-btn-sm" id="btnRulesProbe" ${hasActiveJob ? "disabled" : ""}>
                ${icon("play", "", 13)}
                <span>${esc(t("common.probe"))}</span>
              </button>
              <button type="button" class="nh-btn nh-btn-secondary nh-btn-sm" id="btnRulesToggleAll" ${rules.length === 0 ? "disabled" : ""}>
                ${icon(allEnabled ? "square" : "check", "", 13)}
                <span>${esc(allEnabled ? t("rules.disableAll") : t("rules.enableAll"))}</span>
              </button>
              ${hasBuiltins ? `
                <button type="button" class="nh-btn nh-btn-ghost nh-btn-sm" id="btnRulesResetBuiltins">
                  ${icon("rotate", "", 13)}
                  <span>${esc(t("rules.resetBuiltins"))}</span>
                </button>
              ` : ""}
              <button type="button" class="nh-btn nh-btn-ghost nh-btn-sm" id="btnRuleImport">
                ${icon("upload", "", 13)}
                <span>${esc(t("common.import"))}</span>
              </button>
              <button type="button" class="nh-btn nh-btn-ghost nh-btn-sm" id="btnRuleExport">
                ${icon("download", "", 13)}
                <span>${esc(t("rules.exportYaml"))}</span>
              </button>
              <button type="button" class="nh-btn nh-btn-primary nh-btn-sm" id="btnRuleAdd">
                ${icon("plus", "", 13)}
                <span>${esc(t("rules.addRule"))}</span>
              </button>
            </div>
          </div>

          ${rules.length > 0 ? `
            <div class="nh-rules-filterbar">
              <div class="nh-flex-row" style="gap:6px;font-size:12px;flex-wrap:wrap">
                <span style="color:var(--muted);margin-right:2px">${esc(t("rules.presetsLabel"))}</span>
                ${SCENE_PRESETS.map((p) => `
                  <button type="button" class="nh-btn nh-btn-secondary nh-btn-xs" data-preset="${esc(p.id)}">${esc(t(p.labelKey))}</button>
                `).join("")}
                ${customPresets.map((cp) => `
                  <span class="nh-preset-chip">
                    <button type="button" class="nh-preset-chip-btn" data-custom-preset="${esc(cp.id)}">${esc(cp.name)}</button>
                    <button type="button" class="nh-preset-chip-del" data-delete-preset="${esc(cp.id)}" aria-label="${esc(t("common.delete"))} ${esc(cp.name)}" title="${esc(t("common.delete"))}">${icon("x", "", 11)}</button>
                  </span>
                `).join("")}
                <button type="button" class="nh-btn nh-btn-ghost nh-btn-xs" id="btnSaveCustomPreset" title="${esc(t("rules.savePresetTitle"))}" aria-label="${esc(t("rules.savePresetTitle"))}" ${customPresets.length >= MAX_CUSTOM_PRESETS || !hasEnabledRules ? "disabled" : ""}>${icon("plus", "", 12)}</button>
              </div>
              <div class="nh-flex-row" style="gap:8px">
                <div class="nh-flex-row" style="gap:4px" role="group" aria-label="${esc(t("rules.filterStatusLabel"))}">
                  ${[
                    { id: "all", label: t("rules.filterAll") },
                    { id: "ok", label: t("rules.filterOk") },
                    { id: "no_candidate", label: t("rules.filterNoCandidate") },
                    { id: "disabled", label: t("rules.filterDisabled") },
                  ].map((f) => `
                    <button type="button" class="nh-filter-pill" data-rules-status="${f.id}" aria-pressed="${state.rulesStatusFilter === f.id ? "true" : "false"}">${esc(f.label)}</button>
                  `).join("")}
                </div>
                <select id="rulesSortSelect" class="nh-select nh-select-surface nh-input-sm" aria-label="${esc(t("rules.sortLabel"))}">
                  <option value="default" ${state.rulesSort === "default" ? "selected" : ""}>${esc(t("rules.sortDefault"))}</option>
                  <option value="latency" ${state.rulesSort === "latency" ? "selected" : ""}>${esc(t("rules.sortLatency"))}</option>
                  <option value="name" ${state.rulesSort === "name" ? "selected" : ""}>${esc(t("rules.sortName"))}</option>
                </select>
              </div>
            </div>
          ` : ""}

          <div id="rulesDrawersHost">${renderRulesListContent(snap)}</div>
        </div>
      `;
    } else {
      bodyHtml = `
        <div class="nh-tab-panel nh-stack">
          <div class="nh-flex-row" style="justify-content:flex-end;gap:12px">
            ${subs.length > 0 ? `
              <label class="nh-flex-row" style="font-size:12px;color:var(--text-secondary);cursor:pointer;gap:6px">
                <input type="checkbox" id="chkSubForceSync" ${state.subForceSync ? "checked" : ""} />
                <span>${esc(t("rules.subForceSync"))}</span>
              </label>
              <button type="button" class="nh-btn nh-btn-secondary nh-btn-sm" id="btnSubSyncAll">
                ${icon("refresh", "", 13)}
                <span>${esc(t("rules.syncAll"))}</span>
              </button>
            ` : ""}
            <button type="button" class="nh-btn nh-btn-primary nh-btn-sm" id="btnSubAdd">
              ${icon("plus", "", 13)}
              <span>${esc(t("rules.addSub"))}</span>
            </button>
          </div>

          <div class="nh-card nh-card-clip">
            ${subs.length === 0
              ? `<div class="nh-empty"><div class="nh-empty-icon">${icon("cloud", "", 22)}</div><p class="nh-empty-msg">${esc(t("rules.subNoItems"))}</p></div>`
              : `<div class="nh-list">
                  ${subs.map((sub) => {
                    const lastSync = formatShortTime(sub.lastSuccessAt);
                    return `
                      <div class="nh-list-row" style="padding:14px 20px">
                        <div class="select-text" style="min-width:0;flex:1">
                          <div class="nh-flex-row" style="gap:8px">
                            <span class="truncate" style="font-size:13.5px;font-weight:500;color:var(--text)">${esc(sub.name || sub.id)}</span>
                            <span class="nh-badge nh-badge-neutral">${esc(t("rules.subRulesCount", { count: sub.ruleCount || 0 }))}</span>
                            ${sub.updateIntervalSec === 0 ? `<span class="nh-badge nh-badge-neutral">${esc(t("rules.subManualOnly"))}</span>` : ""}
                            ${sub.lastError ? `<span class="nh-badge nh-badge-danger">${esc(sub.lastError)}</span>` : (lastSync === "—" ? `<span class="nh-badge nh-badge-success">${esc(t("rules.subReady"))}</span>` : "")}
                          </div>
                          <div class="mono truncate" style="margin-top:3px;font-size:12px;color:var(--text-secondary)">${esc(sub.url)}</div>
                          ${lastSync !== "—" ? `<div class="tabular-nums" style="margin-top:2px;font-size:11px;color:var(--muted)">${esc(t("rules.subLastSync", { time: lastSync }))}</div>` : ""}
                        </div>
                        <div class="nh-flex-row" style="gap:8px;flex-shrink:0">
                          <button type="button" class="nh-btn nh-btn-ghost nh-btn-sm" data-sub-prev="${esc(sub.id)}">${icon("eye", "", 13)}<span>${esc(t("rules.subPreview"))}</span></button>
                          <button type="button" class="nh-btn nh-btn-secondary nh-btn-sm" data-sub-sync="${esc(sub.id)}">${icon("refresh", "", 13)}<span>${esc(t("rules.subSync"))}</span></button>
                          <button type="button" class="nh-icon-btn" data-sub-edit="${esc(sub.id)}" aria-label="${esc(t("common.edit"))} ${esc(sub.name || sub.id)}">${icon("edit", "", 14)}</button>
                          <button type="button" class="nh-icon-btn is-danger" data-sub-del="${esc(sub.id)}" aria-label="${esc(t("common.delete"))} ${esc(sub.name || sub.id)}">${icon("trash", "", 14)}</button>
                          <button type="button" role="switch" class="nh-switch" aria-checked="${sub.enabled ? "true" : "false"}" aria-label="${esc(sub.name || sub.id)}" data-sub-toggle="${esc(sub.id)}"><span class="nh-switch-thumb"></span></button>
                        </div>
                      </div>
                    `;
                  }).join("")}
                </div>`}
          </div>
        </div>
      `;
    }

    root.innerHTML = `
      <div class="nh-page-shell nh-page">
        <header class="nh-page-header">
          <h1 class="nh-page-title">${esc(t("rules.title"))}</h1>
          <div class="nh-page-header-actions">
            <div class="nh-segmented" role="tablist" aria-label="${esc(t("rules.title"))}">
              <button type="button" class="nh-seg-btn" role="tab" data-rules-tab="rules" aria-selected="${!isSubs ? "true" : "false"}">${esc(t("rules.tabRules"))}</button>
              <button type="button" class="nh-seg-btn" role="tab" data-rules-tab="subscriptions" aria-selected="${isSubs ? "true" : "false"}">${esc(t("rules.tabSubscriptions"))}</button>
            </div>
          </div>
        </header>
        ${bodyHtml}
      </div>
    `;

    wireActiveJobCancel();

    root.querySelectorAll("[data-rules-tab]").forEach((btn) => {
      btn.onclick = () => {
        const next = btn.dataset.rulesTab;
        if (!next || next === state.rulesTab) return;
        state.rulesTab = next;
        if (W.renderView) W.renderView();
      };
    });

    if (!isSubs) {
      const drawersHost = $("rulesDrawersHost");
      if (drawersHost) wireRulesDrawerEvents(drawersHost, rules, snap.rulesVersion);

      if ($("rulesSearchInput")) {
        $("rulesSearchInput").oninput = (e) => {
          state.rulesSearch = String(e?.target?.value ?? $("rulesSearchInput").value ?? "");
          if (drawersHost) {
            drawersHost.innerHTML = renderRulesListContent(snap);
            wireRulesDrawerEvents(drawersHost, rules, snap.rulesVersion);
          }
        };
      }
      if ($("btnRulesSearchClear")) {
        $("btnRulesSearchClear").onclick = () => {
          state.rulesSearch = "";
          if (W.renderView) W.renderView();
        };
      }
      root.querySelectorAll("[data-rules-status]").forEach((btn) => {
        btn.onclick = () => {
          const next = btn.dataset.rulesStatus || "all";
          if (next === state.rulesStatusFilter) return;
          state.rulesStatusFilter = next;
          root.querySelectorAll("[data-rules-status]").forEach((b) => {
            b.setAttribute("aria-pressed", b === btn ? "true" : "false");
          });
          if (drawersHost) {
            drawersHost.innerHTML = renderRulesListContent(snap);
            wireRulesDrawerEvents(drawersHost, rules, snap.rulesVersion);
          }
        };
      });
      if ($("rulesSortSelect")) {
        $("rulesSortSelect").onchange = () => {
          state.rulesSort = $("rulesSortSelect").value || "default";
          if (drawersHost) {
            drawersHost.innerHTML = renderRulesListContent(snap);
            wireRulesDrawerEvents(drawersHost, rules, snap.rulesVersion);
          }
        };
      }
      if ($("btnRulesProbe")) {
        $("btnRulesProbe").onclick = async () => {
          try {
            await api("POST", "/api/v1/jobs/probe", { source: "webui", fresh: false, withSpeed: false });
            toast(t("toast.probeStarted"), "info");
          } catch (e) {
            toast(t("toast.actionFailed", { error: e.message }), true);
          }
        };
      }
      if ($("btnRulesToggleAll")) {
        $("btnRulesToggleAll").onclick = async () => {
          const next = !allEnabled;
          try {
            await api("POST", "/api/v1/rules/group-toggle", { group: "*", enabled: next });
            toast(next ? t("toast.allRulesEnabled") : t("toast.allRulesDisabled"));
            await loadSnapshot();
          } catch (e) {
            toast(t("toast.actionFailed", { error: e.message }), true);
          }
        };
      }
      if ($("btnRulesResetBuiltins")) {
        $("btnRulesResetBuiltins").onclick = () => {
          W.openConfirmDialog({
            title: t("rules.resetBuiltinsTitle"),
            description: t("rules.resetBuiltinsDesc"),
            confirmLabel: t("rules.resetBuiltins"),
            cancelLabel: t("common.cancel"),
            danger: true,
            onConfirm: async () => {
              await api("POST", "/api/v1/rules/reset-builtins", {});
              toast(t("toast.rulesResetBuiltins"));
              await loadSnapshot();
              return true;
            },
          });
        };
      }
      if ($("btnRuleImport")) {
        $("btnRuleImport").onclick = () => W.openImportRulesModal && W.openImportRulesModal();
      }
      if ($("btnRuleExport")) {
        $("btnRuleExport").onclick = async () => {
          try {
            const yamlText = await api("GET", "/api/v1/rules/export", undefined, { rawText: true });
            downloadFile("networkhelper-rules.yaml", yamlText, "text/yaml;charset=utf-8");
          } catch (e) {
            toast(t("toast.actionFailed", { error: e.message }), true);
          }
        };
      }
      if ($("btnRuleAdd")) {
        $("btnRuleAdd").onclick = () => W.openRuleEditorModal && W.openRuleEditorModal(null);
      }

      if ($("btnSaveCustomPreset")) {
        $("btnSaveCustomPreset").onclick = () => W.openSavePresetModal && W.openSavePresetModal();
      }
      root.querySelectorAll("[data-delete-preset]").forEach((btn) => {
        btn.onclick = (e) => {
          if (e && typeof e.stopPropagation === "function") e.stopPropagation();
          const pid = btn.dataset.deletePreset;
          if (!pid) return;
          try { deleteCustomPreset(pid); }
          catch (err) { toast(err.message, true); return; }
          toast(t("toast.presetDeleted"));
          if (W.renderView) W.renderView();
        };
      });
      root.querySelectorAll("[data-custom-preset]").forEach((btn) => {
        btn.onclick = async () => {
          const cp = loadCustomPresets().find((x) => x.id === btn.dataset.customPreset);
          if (!cp || rules.length === 0) return;
          try {
            await applyPreset(snap, cp);
          } catch (e) {
            toast(t("toast.actionFailed", { error: e.message }), true);
          }
        };
      });

      root.querySelectorAll("[data-preset]").forEach((btn) => {
        btn.onclick = async () => {
          const preset = SCENE_PRESETS.find((p) => p.id === btn.dataset.preset);
          if (!preset || rules.length === 0) return;
          try {
            if (preset.id === "all") {
              await api("POST", "/api/v1/rules/group-toggle", { group: "*", enabled: true });
            } else {
              await applyPreset(snap, preset, true);
              return;
            }
            toast(t("toast.groupUpdated"));
            await loadSnapshot();
          } catch (e) {
            toast(t("toast.actionFailed", { error: e.message }), true);
          }
        };
      });
    } else {
      if ($("chkSubForceSync")) {
        $("chkSubForceSync").onchange = () => {
          state.subForceSync = Boolean($("chkSubForceSync").checked);
        };
      }
      if ($("btnSubSyncAll")) {
        $("btnSubSyncAll").onclick = async () => {
          try {
            await api("POST", "/api/v1/subscriptions/sync-all", { force: Boolean(state.subForceSync) });
            toast(t("toast.subSynced"));
            await loadSnapshot();
          } catch (e) {
            toast(t("toast.actionFailed", { error: e.message }), true);
          }
        };
      }
      if ($("btnSubAdd")) {
        $("btnSubAdd").onclick = () => W.openSubscriptionModal && W.openSubscriptionModal(null);
      }
      root.querySelectorAll("[data-sub-toggle]").forEach((sw) => {
        sw.onclick = async () => {
          const id = sw.dataset.subToggle;
          const enabled = sw.getAttribute("aria-checked") !== "true";
          try {
            await api("PATCH", `/api/v1/subscriptions/${encodeURIComponent(id)}`, { enabled });
            await loadSnapshot();
          } catch (e) {
            toast(t("toast.actionFailed", { error: e.message }), true);
          }
        };
      });
      root.querySelectorAll("[data-sub-edit]").forEach((btn) => {
        btn.onclick = () => {
          const sub = subs.find((s) => s.id === btn.dataset.subEdit);
          if (sub && W.openSubscriptionModal) W.openSubscriptionModal(sub);
        };
      });
      root.querySelectorAll("[data-sub-prev]").forEach((btn) => {
        btn.onclick = async () => {
          try {
            const prev = await api("POST", `/api/v1/subscriptions/${encodeURIComponent(btn.dataset.subPrev)}/preview`, {});
            if (W.openSubPreviewModal) W.openSubPreviewModal(prev);
          } catch (e) {
            toast(t("toast.actionFailed", { error: e.message }), true);
          }
        };
      });
      root.querySelectorAll("[data-sub-sync]").forEach((btn) => {
        btn.onclick = async () => {
          try {
            await api("POST", `/api/v1/subscriptions/${encodeURIComponent(btn.dataset.subSync)}/sync`, { force: Boolean(state.subForceSync) });
            toast(t("toast.subSynced"));
            await loadSnapshot();
          } catch (e) {
            toast(t("toast.actionFailed", { error: e.message }), true);
          }
        };
      });
      root.querySelectorAll("[data-sub-del]").forEach((btn) => {
        btn.onclick = () => {
          const sub = subs.find((s) => s.id === btn.dataset.subDel);
          if (sub && W.openDeleteSubModal) W.openDeleteSubModal(sub);
        };
      });
    }
  }

  /* ==========================================================================
     3. PROXY VIEW
     ========================================================================== */
  function configuredProviderIPs(snap) {
    const probe = snap?.config?.probe;
    const configured = { ...(probe?.cdnCustomIPs || {}) };
    if (!probe) {
      // Older snapshots exposed the custom lists only through runtime status.
      for (const p of asArray(snap?.cloudflare?.providers)) {
        if (p.customIps?.length) configured[p.id] = p.customIps;
      }
    }
    const cloudflare = probe ? probe.cloudflareCustomIPs : snap?.cloudflare?.customIps;
    if (!configured.cloudflare && cloudflare?.length) configured.cloudflare = cloudflare;
    return configured;
  }

  function buildProviderList(snap) {
    const cf = snap.cloudflare || {};
    const fromCore = asArray(cf.providers);
    const cfgCdnMap = configuredProviderIPs(snap);
    let list;
    if (fromCore.length > 0) {
      list = fromCore.map((p) => {
        const meta = DEFAULT_CDN_PROVIDERS.find((m) => m.id === p.id);
        return {
          ...p,
          source: typeof p.source === "string" ? p.source : (meta?.defaultSource || ""),
          origin: typeof p.origin === "string" ? p.origin : "builtin",
          customIps: asArray(cfgCdnMap[p.id]),
          sampleIps: asArray(p.sampleIps),
        };
      });
    } else {
      list = DEFAULT_CDN_PROVIDERS.map((meta) => (
        meta.id === "cloudflare"
          ? {
              id: meta.id,
              name: meta.name,
              source: cf.source || meta.defaultSource || "",
              origin: cf.origin || "builtin",
              poolSize: cf.poolSize || 0,
              customIps: asArray(cfgCdnMap.cloudflare),
              sampleIps: asArray(cf.sampleIps),
              updatedAt: cf.updatedAt,
              lastError: cf.lastError,
            }
          : {
              id: meta.id,
              name: meta.name,
              source: meta.defaultSource || "",
              origin: "builtin",
              poolSize: 0,
              customIps: asArray(cfgCdnMap[meta.id]),
              sampleIps: [],
            }
      ));
    }
    const seen = new Set(list.map((item) => item.id));
    for (const key of Object.keys(cfgCdnMap).sort()) {
      const id = String(key || "").trim().toLowerCase();
      if (!id || seen.has(id)) continue;
      seen.add(id);
      list.push({
        id,
        name: id,
        source: "",
        origin: "custom",
        poolSize: asArray(cfgCdnMap[key]).length,
        customIps: asArray(cfgCdnMap[key]),
        sampleIps: [],
        custom: true,
      });
    }
    if (state.proxyCustomProviderId && !seen.has(state.proxyCustomProviderId)) {
      list.push({
        id: state.proxyCustomProviderId,
        name: state.proxyCustomProviderId,
        source: "",
        origin: "custom",
        poolSize: 0,
        customIps: [],
        sampleIps: [],
        custom: true,
      });
    }
    return list;
  }

  function readConfiguredSniMode(snap) {
    const raw = (typeof snap.config?.proxy?.sniMode === "string" && snap.config.proxy.sniMode)
      ? snap.config.proxy.sniMode
      : snap.proxy?.sniMode;
    return ["auto", "real", "random", "empty", "fragment", "passthrough", "ech"].includes(raw) ? raw : "auto";
  }

  function renderProxyView(root) {
    const snap = state.snapshot;
    if (!snap) return;
    const p = snap.proxy || {};
    const ca = snap.ca || {};
    const redir = snap.redirect || {};
    const strategy = readConfiguredSniMode(snap);
    const passthroughActive = strategy === "passthrough";
    const proxyLockedOn = Boolean(snap.modes?.sniGuard && p.running);
    const caRemoveBlocked = Boolean(snap.modes?.sniGuard && !passthroughActive);
    const certTone = !ca.exists ? "neutral" : (ca.systemTrusted ? "success" : "warn");
    const certLabel = !ca.exists ? t("proxy.certMissing") : (ca.systemTrusted ? t("proxy.certTrusted") : t("proxy.certUntrusted"));
    const caCertPath = ca.certPath || "networkhelper-root-ca.pem";
    const caBundlePath = ca.bundlePath || "";
    const runtimeCaPath = caBundlePath || caCertPath;
    const caExpiryStr = formatShortTime(ca.notAfter);

    const allowedDomains = asArray(snap.config?.proxy?.allowedDomains)
      .map((d) => String(d ?? "").trim())
      .filter(Boolean);

    const providers = buildProviderList(snap);
    const activeProvider = providers.find((item) => item.id === state.cdnProviderTab) || providers[0];
    const customIps = [...asArray(activeProvider.customIps)];
    const metaSample = DEFAULT_CDN_PROVIDERS.find((m) => m.id === activeProvider.id)?.sample || "104.16.132.229";
    const sampleIp = activeProvider.sampleIps?.[0] || metaSample;
    const providerOrigin = String(activeProvider.origin || "builtin").toLowerCase();
    const originTone = providerOrigin === "remote" ? "success" : (providerOrigin === "cache" ? "primary" : "neutral");
    const originLabel = providerOrigin === "remote" ? t("proxy.originRemote") : (providerOrigin === "cache" ? t("proxy.originCache") : t("proxy.originBuiltin"));
    const providerSource = String(activeProvider.source || "").trim();
    const providerUpdated = formatShortTime(activeProvider.updatedAt);
    const listenerValues = (snapshot) => {
      if (!snapshot) return null;
      const cfg = snapshot.config?.proxy || snapshot.proxy || {};
      return {
        proxyForwardListen: String(cfg.forwardListen || "").trim(),
        proxyExtraPorts: asArray(cfg.extraPorts).map(Number).filter((n) => Number.isInteger(n) && n > 0),
        proxyBlockQuic: Boolean(cfg.blockQuic),
      };
    };
    const listenerDraft = state.proxyNetDraft || {
      baseVersion: snap.configVersion, baseValues: listenerValues(snap), instanceId: snap.info?.instanceId,
    };
    const cfgForwardListen = listenerDraft.raw?.forward ?? listenerDraft.baseValues.proxyForwardListen;
    const cfgExtraPorts = listenerDraft.baseValues.proxyExtraPorts;
    const cfgBlockQuic = listenerDraft.raw?.quic ?? listenerDraft.baseValues.proxyBlockQuic;
    const ffPolicy = state.firefoxPolicy;

    const caHints = [
      { label: "Python (requests / pip)", cmd: `REQUESTS_CA_BUNDLE="${runtimeCaPath}"` },
      { label: "Node.js", cmd: `NODE_EXTRA_CA_CERTS="${runtimeCaPath}"` },
      { label: "Git", cmd: `git config --global http.sslCAInfo "${runtimeCaPath}"` },
      { label: "Firefox (policies.json)", cmd: '{"policies":{"Certificates":{"ImportEnterpriseRoots":true}}}' },
    ];

    root.innerHTML = `
      <div class="nh-page-shell max-w-780 nh-page">
        <header class="nh-page-header">
          <h1 class="nh-page-title">${esc(t("proxy.title"))}</h1>
        </header>

        ${p.lastError ? `<div class="nh-alert nh-alert-danger nh-banner" role="alert">${icon("alert", "", 15)}<span>${esc(p.lastError)}</span></div>` : ""}
        ${p.httpListenError ? `<div class="nh-alert nh-alert-warn nh-banner" id="proxyHttpListenError" role="alert">${icon("alert", "", 15)}<span>${esc(t("proxy.httpListenErrorBanner", { error: p.httpListenError }))}</span></div>` : ""}
        ${p.forwardListenError ? `<div class="nh-alert nh-alert-warn nh-banner" id="proxyForwardListenError" role="alert">${icon("alert", "", 15)}<span>${esc(t("proxy.forwardListenErrorBanner", { error: p.forwardListenError }))}</span></div>` : ""}
        ${ca.error ? `<div class="nh-alert nh-alert-warn nh-banner" role="alert">${icon("alert", "", 15)}<span>${esc(ca.error)}</span></div>` : ""}
        ${p.restartRequired ? `
          <div class="nh-alert nh-alert-warn nh-banner nh-flex-between" style="align-items:center">
            <span style="font-weight:500">${esc(t("proxy.restartNeeded"))}</span>
            <button type="button" class="nh-btn nh-btn-secondary nh-btn-sm" id="btnProxyRestartBanner">${esc(t("proxy.restartNow"))}</button>
          </div>
        ` : ""}

        <div class="nh-card nh-card-clip">
          <div class="nh-setting-row">
            <div class="nh-setting-info">
              <div class="nh-flex-row" style="gap:8px">
                <span class="nh-setting-title">${esc(t("proxy.masterTitle"))}</span>
                <span class="nh-badge ${p.running ? "nh-badge-success" : "nh-badge-neutral"}"><span class="nh-dot ${p.running ? "nh-pulse-dot" : ""}"></span>${esc(p.running ? t("common.running") : t("common.stopped"))}</span>
              </div>
              <div class="nh-setting-desc">${esc(proxyLockedOn ? t("proxy.lockedBySniGuard") : t("proxy.masterDesc"))}</div>
            </div>
            <div class="nh-setting-ctrl">
              <button type="button" class="nh-btn nh-btn-secondary nh-btn-sm" id="btnProxyRestart">
                ${icon("refresh", "", 13)}
                <span>${esc(t("proxy.restartNow"))}</span>
              </button>
              <span title="${proxyLockedOn ? esc(t("proxy.lockedBySniGuard")) : ""}">
                <button type="button" role="switch" id="btnProxyToggle" class="nh-switch" aria-checked="${p.running ? "true" : "false"}" aria-label="${esc(t("proxy.masterTitle"))}" ${proxyLockedOn ? "disabled" : ""}>
                  <span class="nh-switch-thumb"></span>
                </button>
              </span>
            </div>
          </div>

          <div class="nh-grid-4-strip select-text">
            <div>
              <div style="font-size:11px;color:var(--muted)">${esc(t("proxy.listenAddress"))}</div>
              <div class="mono tabular-nums" style="font-size:13px;font-weight:500;margin-top:2px">${esc(p.listen || "—")}</div>
              ${p.httpListen ? `<div class="mono tabular-nums" style="font-size:11px;color:var(--muted);margin-top:2px">HTTP ${esc(p.httpListen)}</div>` : ""}
            </div>
            <div>
              <div style="font-size:11px;color:var(--muted)">${esc(t("proxy.activeConns"))}</div>
              <div class="tabular-nums" style="font-size:13px;font-weight:600;margin-top:2px">${esc(p.activeConns || 0)}</div>
              <div class="tabular-nums" style="font-size:11px;color:var(--muted);margin-top:2px">${esc(t("proxy.tunneledConns", { count: p.tunneledConns || 0 }))}</div>
            </div>
            <div>
              <div style="font-size:11px;color:var(--muted)">${esc(t("proxy.requests"))}</div>
              <div class="tabular-nums" style="font-size:13px;font-weight:600;margin-top:2px">${esc((p.httpsRequests || 0) + (p.httpRequests || 0))}</div>
              <div class="tabular-nums" style="font-size:11px;color:var(--muted);margin-top:2px">${(p.bytesIn || p.bytesOut) ? `${esc(fmtBytes(p.bytesIn || 0))} ↓ / ${esc(fmtBytes(p.bytesOut || 0))} ↑` : esc(t("proxy.certCacheSize", { count: p.certCacheSize || 0 }))}</div>
            </div>
            <div>
              <div style="font-size:11px;color:var(--muted)">${esc(t("proxy.allowlist"))}</div>
              <div class="tabular-nums" style="font-size:13px;font-weight:600;margin-top:2px">${esc(p.allowAll ? t("proxy.allowAll") : t("proxy.allowedCount", { count: p.allowedCount || 0 }))}</div>
              ${p.lastUpstreamIp ? `<div class="mono truncate tabular-nums" title="${esc(p.lastUpstreamIp)}" style="font-size:11px;color:var(--muted);margin-top:2px">${esc(p.lastUpstreamIp)}</div>` : ""}
            </div>
          </div>

          ${allowedDomains.length > 0 && !p.allowAll ? `
            <div class="nh-flex-row select-text" style="padding:10px 20px;border-top:1px solid var(--divider);background:var(--surface-subtle);font-size:11px">
              <span style="color:var(--muted)">${esc(t("proxy.allowlistCustom"))}</span>
              ${allowedDomains.map((dom) => `<span class="nh-chip mono" style="font-size:11px;padding:2px 6px">${esc(dom)}</span>`).join("")}
            </div>
          ` : ""}
        </div>

        <div class="nh-card nh-card-clip" id="proxyPhase3Card">
          <button type="button" class="nh-card-disclosure" id="btnToggleProxyListeners" aria-expanded="${state.proxyListenersOpen ? "true" : "false"}">
            <div class="nh-flex-row" style="gap:8px;min-width:0;flex-wrap:wrap">
              <span class="nh-card-title">${esc(t("proxy.listenersTitle"))}</span>
              <span class="nh-badge ${cfgForwardListen ? "nh-badge-primary" : "nh-badge-neutral"} mono">${esc(cfgForwardListen || t("common.off"))}</span>
              ${cfgExtraPorts.length > 0 ? `<span class="nh-badge nh-badge-neutral tabular-nums">+${cfgExtraPorts.length}</span>` : ""}
              ${cfgBlockQuic ? `<span class="nh-badge nh-badge-success">QUIC</span>` : ""}
            </div>
            ${icon(state.proxyListenersOpen ? "chevronDown" : "chevronRight", "", 16)}
          </button>
          <div id="proxyPhase3Body" class="nh-card-subtle nh-stack-sm ${state.proxyListenersOpen ? "" : "hidden"}" style="padding:14px 20px;border-top:1px solid var(--divider)">
            <p style="font-size:12px;color:var(--text-secondary)">${esc(t("proxy.listenersDesc"))}</p>
            <div class="nh-grid-2" style="gap:12px">
              <label class="nh-field">
                <span class="nh-field-label">${esc(t("proxy.forwardListenLabel"))}</span>
                <input id="proxyForwardListen" class="nh-input nh-input-sm mono" value="${esc(cfgForwardListen)}" placeholder="127.0.0.1:10808" />
                <span style="font-size:11px;color:var(--muted)">${esc(t("proxy.forwardListenHint"))}${p.forwardConns > 0 ? ` · ${esc(t("proxy.forwardConnsCount", { count: p.forwardConns }))}` : ""}</span>
              </label>
              <label class="nh-field">
                <span class="nh-field-label">${esc(t("proxy.extraPortsLabel"))}</span>
                <input id="proxyExtraPorts" class="nh-input nh-input-sm mono" value="${esc(listenerDraft.raw?.extra ?? cfgExtraPorts.join(", "))}" placeholder="8443, 9443" />
                <span style="font-size:11px;color:var(--muted)">${esc(t("proxy.extraPortsHint"))}</span>
              </label>
            </div>
            <div class="nh-flex-between" style="padding-top:4px">
              <div>
                <div style="font-size:12.5px;font-weight:500">${esc(t("proxy.blockQuicTitle"))}</div>
                <div style="font-size:11.5px;color:var(--text-secondary)">${esc(t("proxy.blockQuicDesc"))}${p.quicBlockedCount > 0 ? ` · ${esc(t("proxy.quicBlockedCount", { count: p.quicBlockedCount }))}` : ""}</div>
              </div>
              <button type="button" role="switch" id="proxyBlockQuic" class="nh-switch" aria-checked="${cfgBlockQuic ? "true" : "false"}" aria-label="${esc(t("proxy.blockQuicTitle"))}">
                <span class="nh-switch-thumb"></span>
              </button>
            </div>
            <div id="proxyNetError" class="nh-alert nh-alert-danger ${state.proxyNetError ? "" : "hidden"}" role="alert">${esc(state.proxyNetError)}</div>
            <div class="nh-flex-row" style="justify-content:flex-end;padding-top:6px;border-top:1px solid var(--divider)">
              <button type="button" class="nh-btn nh-btn-ghost nh-btn-sm" id="btnProxyNetDiscard">${esc(t("common.discard"))}</button>
              <button type="button" class="nh-btn nh-btn-primary nh-btn-sm" id="btnProxyNetSave">${icon("save", "", 13)}<span>${esc(t("common.save"))}</span></button>
            </div>
          </div>
        </div>

        <div class="nh-card nh-card-clip">
          <div class="nh-setting-row">
            <div class="nh-setting-info">
              <div class="nh-setting-title">${esc(t("proxy.strategyTitle"))}</div>
              <div class="nh-setting-desc">${esc(t("proxy.strategyDesc"))}</div>
            </div>
            <div class="nh-setting-ctrl">
              <div class="nh-segmented nh-segmented-responsive" role="tablist" aria-label="${esc(t("proxy.strategyTitle"))}">
                ${[
                  { id: "auto", label: t("proxy.strategyAuto") },
                  { id: "real", label: t("proxy.strategyReal"), disabled: Boolean(snap.modes?.sniGuard), title: snap.modes?.sniGuard ? t("proxy.strategyRealDisabled") : "" },
                  { id: "random", label: t("proxy.strategyRandom") },
                  { id: "empty", label: t("proxy.strategyEmpty") },
                  { id: "fragment", label: t("proxy.strategyFragment") },
                  { id: "passthrough", label: t("proxy.strategyPassthrough"), title: t("proxy.strategyPassthroughHint") },
                  { id: "ech", label: t("proxy.strategyEch"), title: t("proxy.strategyEchHint") },
                ].map((opt) => `
                  <button type="button" class="nh-seg-btn" role="tab" data-sni-strategy="${esc(opt.id)}" aria-selected="${strategy === opt.id ? "true" : "false"}" ${opt.disabled ? "disabled" : ""} ${opt.title ? `title="${esc(opt.title)}"` : ""}>${esc(opt.label)}</button>
                `).join("")}
              </div>
            </div>
          </div>

          ${passthroughActive ? `
            <div style="padding:10px 20px;border-bottom:1px solid var(--divider);background:var(--surface-subtle)">
              <div class="nh-alert nh-alert-primary" style="padding:8px 12px" role="status">
                ${icon("shieldCheck", "", 14)}
                <span>${esc(t("proxy.passthroughCaNote"))}</span>
              </div>
            </div>
          ` : ""}

          <div class="nh-setting-row">
            <div class="nh-setting-info">
              <div class="nh-setting-title">${esc(t("proxy.certTitle"))}</div>
              <div class="nh-setting-desc">${esc(t("proxy.certDesc"))}</div>
            </div>
            <div class="nh-setting-ctrl">
              <span class="nh-badge nh-badge-${certTone}"><span class="nh-dot"></span>${esc(certLabel)}</span>
              ${!ca.exists ? `<button type="button" class="nh-btn nh-btn-secondary nh-btn-sm" id="caInit">${icon("key", "", 13)}<span>${esc(t("proxy.certInit"))}</span></button>` : ""}
              ${ca.exists ? `<button type="button" class="nh-btn nh-btn-ghost nh-btn-sm" id="caDownload">${icon("download", "", 13)}<span>${esc(t("proxy.certDownloadPem"))}</span></button>` : ""}
              ${ca.exists ? `<button type="button" class="nh-btn nh-btn-ghost nh-btn-sm" id="caDownloadBundle">${icon("download", "", 13)}<span>${esc(t("proxy.certDownloadBundle"))}</span></button>` : ""}
              ${!ca.systemTrusted
                ? `<button type="button" class="nh-btn nh-btn-primary nh-btn-sm" id="caInstall">${icon("shieldCheck", "", 13)}<span>${esc(t("proxy.certInstall"))}</span></button>`
                : `
                  <button type="button" class="nh-btn nh-btn-secondary nh-btn-sm" id="caRotate">${icon("rotate", "", 13)}<span>${esc(t("proxy.certRotate"))}</span></button>
                  <span title="${caRemoveBlocked ? esc(t("proxy.certLockedBySniGuard")) : ""}">
                    <button type="button" class="nh-btn nh-btn-ghost nh-btn-sm" id="caRemove" ${caRemoveBlocked ? "disabled" : ""}>${esc(t("proxy.certRemove"))}</button>
                  </span>
                `}
            </div>
          </div>

          ${ca.exists ? `
            <div class="nh-card-subtle nh-stack-sm select-text" style="padding:12px 20px;border-bottom:1px solid var(--divider);font-size:11.5px;color:var(--text-secondary)">
              <div class="nh-flex-row" style="gap:14px">
                ${ca.subject ? `<span><strong style="color:var(--text);font-weight:500">${esc(t("proxy.certSubject"))}:</strong> <span class="mono">${esc(ca.subject)}</span></span>` : ""}
                ${caExpiryStr !== "—" ? `<span><strong style="color:var(--text);font-weight:500">${esc(t("proxy.certExpires"))}:</strong> <span class="tabular-nums">${esc(caExpiryStr)}</span></span>` : ""}
                <span class="nh-badge ${ca.nssTrusted ? "nh-badge-success" : "nh-badge-neutral"}">${esc(ca.nssTrusted ? t("proxy.certNssTrusted") : t("proxy.certNssUntrusted"))}</span>
              </div>
              ${ca.fingerprintSha256 ? `
                <div class="nh-flex-between">
                  <span class="mono truncate" title="${esc(ca.fingerprintSha256)}" style="font-size:11px">SHA-256: ${esc(ca.fingerprintSha256)}</span>
                  <button type="button" class="nh-btn nh-btn-ghost nh-btn-xs" id="btnCopyCaFingerprint">${icon("copy", "", 12)}<span>${esc(t("common.copy"))}</span></button>
                </div>
              ` : ""}
              <div>
                <button type="button" class="nh-inline-disclosure" id="btnToggleCaHints" aria-expanded="${state.proxyCaHintsOpen ? "true" : "false"}">
                  ${icon(state.proxyCaHintsOpen ? "chevronDown" : "chevronRight", "", 14)}
                  <span>${esc(t("proxy.certRuntimeHintsToggle"))}</span>
                </button>
                ${state.proxyCaHintsOpen ? `
                  <div class="nh-stack-sm" style="margin-top:8px;gap:6px">
                    <p style="font-size:11.5px;color:var(--text-secondary)">${esc(t("proxy.certRuntimeHintsDesc"))}</p>
                    ${caHints.map((item, idx) => `
                      <div class="nh-flex-between" style="padding:6px 10px;border-radius:6px;background:var(--bg);border:1px solid var(--divider)">
                        <div style="min-width:0;flex:1">
                          <div style="font-size:10.5px;color:var(--muted)">${esc(item.label)}</div>
                          <div class="mono truncate" style="font-size:11px;color:var(--text)">${esc(item.cmd)}</div>
                        </div>
                        <button type="button" class="nh-btn nh-btn-ghost nh-btn-xs" data-copy-hint="${idx}">${icon("copy", "", 12)}<span>${esc(t("common.copy"))}</span></button>
                      </div>
                    `).join("")}
                  </div>
                ` : ""}
              </div>
              ${caBundlePath ? `
                <div class="nh-flex-between" id="caBundlePathRow">
                  <span class="mono truncate" title="${esc(caBundlePath)}" style="font-size:11px"><strong style="color:var(--text);font-weight:500">${esc(t("proxy.certBundlePath"))}:</strong> ${esc(caBundlePath)}</span>
                  <button type="button" class="nh-btn nh-btn-ghost nh-btn-xs" id="btnCopyCaBundlePath">${icon("copy", "", 12)}<span>${esc(t("common.copy"))}</span></button>
                </div>
              ` : ""}
              <div class="nh-stack-sm" style="padding-top:4px;border-top:1px solid var(--divider)">
                <div class="nh-flex-between">
                  <div class="nh-flex-row" style="gap:8px;min-width:0">
                    <span style="font-size:11.5px;font-weight:500;color:var(--text)">${esc(t("proxy.firefoxPolicyTitle"))}</span>
                    <span id="firefoxPolicyBadge" class="nh-badge ${ca.firefoxPolicyInstalled ? "nh-badge-success" : "nh-badge-neutral"}"><span class="nh-dot"></span>${esc(ca.firefoxPolicyInstalled ? t("proxy.firefoxPolicyInstalled") : t("proxy.firefoxPolicyNotInstalled"))}</span>
                  </div>
                  <div class="nh-flex-row" style="gap:6px">
                    <button type="button" class="nh-btn ${ca.firefoxPolicyInstalled ? "nh-btn-secondary" : "nh-btn-primary"} nh-btn-xs" id="btnApplyFirefoxPolicy">${icon("shieldCheck", "", 12)}<span>${esc(ca.firefoxPolicyInstalled ? t("proxy.firefoxPolicyReinstall") : t("proxy.firefoxPolicyApply"))}</span></button>
                    ${ca.firefoxPolicyInstalled ? `<button type="button" class="nh-btn nh-btn-ghost nh-btn-xs" id="btnRemoveFirefoxPolicy">${icon("trash", "", 12)}<span>${esc(t("proxy.firefoxPolicyRemove"))}</span></button>` : ""}
                    <button type="button" class="nh-btn nh-btn-secondary nh-btn-xs" id="btnLoadFirefoxPolicy">${icon("code", "", 12)}<span>${esc(t("proxy.firefoxPolicyLoad"))}</span></button>
                    ${ffPolicy?.policyJson ? `<button type="button" class="nh-btn nh-btn-ghost nh-btn-xs" id="btnCopyFirefoxPolicy">${icon("copy", "", 12)}<span>${esc(t("common.copy"))}</span></button>` : ""}
                  </div>
                </div>
                ${ca.firefoxPolicyPath ? `
                  <div id="firefoxPolicyPathRow" class="mono truncate" title="${esc(ca.firefoxPolicyPath)}" style="font-size:11px;color:var(--text-secondary)">
                    <strong style="color:var(--text);font-weight:500">${esc(t("proxy.firefoxPolicyPathLabel"))}:</strong> ${esc(ca.firefoxPolicyPath)}
                  </div>
                ` : ""}
                ${ffPolicy?.policyJson ? `
                  <div id="firefoxPolicyBox" class="nh-stack-sm" style="gap:6px">
                    <pre class="nh-pre-box" style="max-height:140px;padding:8px 10px;font-size:11px">${esc(ffPolicy.policyJson)}</pre>
                    ${ffPolicy.paths && typeof ffPolicy.paths === "object" ? `
                      <div class="nh-stack-sm" style="gap:3px;font-size:11px;color:var(--text-secondary)">
                        ${Object.entries(ffPolicy.paths).map(([osName, pathVal]) => `
                          <div><strong style="text-transform:capitalize">${esc(osName)}:</strong> <span class="mono">${esc(pathVal)}</span></div>
                        `).join("")}
                      </div>
                    ` : ""}
                  </div>
                ` : ""}
              </div>
            </div>
          ` : ""}

          ${redir.supported || redir.needed ? `
            <div class="nh-setting-row">
              <div class="nh-setting-info">
                <div class="nh-setting-title">${esc(t("proxy.redirectTitle"))}</div>
                <div class="nh-setting-desc">${esc(t("proxy.redirectDesc", { port: redir.targetPort || 443 }))}</div>
              </div>
              <div class="nh-setting-ctrl">
                ${redir.installed
                  ? `<button type="button" class="nh-btn nh-btn-secondary nh-btn-sm" id="redirRemove">${esc(t("proxy.redirectRemove"))}</button>`
                  : `<button type="button" class="nh-btn nh-btn-primary nh-btn-sm" id="redirInstall">${esc(t("proxy.redirectInstall"))}</button>`}
              </div>
            </div>
          ` : ""}
        </div>

        <div class="nh-card nh-card-pad nh-stack">
          <div class="nh-flex-between" style="align-items:flex-start">
            <div>
              <h2 class="nh-card-title">${esc(t("proxy.edgeIpsTitle"))}</h2>
              <p style="font-size:12px;color:var(--text-secondary);margin-top:2px">${esc(t("proxy.edgeIpsDesc"))}</p>
            </div>
            <button type="button" class="nh-btn nh-btn-secondary nh-btn-sm" id="cfRefreshAll">
              ${icon("refresh", "", 13)}
              <span>${esc(t("proxy.edgeIpsRefresh"))}</span>
            </button>
          </div>

          <div class="nh-flex-row" role="tablist" aria-label="${esc(t("proxy.edgeIpsTitle"))}">
            ${providers.map((prov) => `
              <button type="button" class="nh-pill-tab" role="tab" data-cdn-tab="${esc(prov.id)}" aria-selected="${prov.id === activeProvider.id ? "true" : "false"}">
                <span>${esc(prov.name)}</span>
                <span class="tabular-nums" style="font-size:11px;opacity:0.75">${esc(prov.poolSize || 0)}</span>
              </button>
            `).join("")}
          </div>

          <div class="nh-tab-panel nh-stack-sm" style="padding-top:12px;border-top:1px solid var(--divider)">
            <div class="nh-flex-between" style="align-items:flex-start">
              <div class="nh-stack-sm" style="gap:6px;min-width:0">
                <div style="font-size:13px;font-weight:600">${esc(t("proxy.providerEdgeIpTitle", { provider: activeProvider.name }))}</div>
                <div class="nh-flex-row">
                  <span class="nh-badge nh-badge-${originTone}"><span class="nh-dot"></span>${esc(originLabel)}</span>
                  ${providerSource ? `<span class="nh-chip mono truncate select-text" title="${esc(providerSource)}" style="font-size:11px;padding:2px 8px;max-width:340px;color:var(--muted)">${esc(providerSource)}</span>` : ""}
                  ${providerUpdated !== "—" ? `<span class="tabular-nums" style="font-size:11.5px;color:var(--muted)">${esc(t("proxy.providerUpdatedAt", { time: providerUpdated }))}</span>` : ""}
                </div>
                <p style="font-size:12px;color:var(--text-secondary)">${esc(t("proxy.providerEdgeIpDesc", { provider: activeProvider.name, count: activeProvider.poolSize || 0 }))}</p>
              </div>
              ${providerSource ? `
                <button type="button" class="nh-btn nh-btn-ghost nh-btn-sm" id="cfRefreshProvider">
                  ${icon("refresh", "", 13)}
                  <span>${esc(t("proxy.edgeIpsRefreshProvider", { provider: activeProvider.name }))}</span>
                </button>
              ` : ""}
            </div>

            ${activeProvider.lastError ? `<div class="nh-alert nh-alert-warn" role="alert">${icon("alert", "", 14)}<span>${esc(activeProvider.lastError)}</span></div>` : ""}

            <div class="nh-stack-sm" style="gap:6px">
              <div class="nh-flex-row">
                <input id="proxyEdgeIpInput" class="nh-input nh-input-sm mono" style="flex:1;min-width:180px" value="${esc(state.proxyNewIp)}" placeholder="${esc(t("proxy.edgeIpsPlaceholder", { sample: sampleIp }))}" aria-label="${esc(t("proxy.providerEdgeIpTitle", { provider: activeProvider.name }))}" />
                <button type="button" class="nh-btn nh-btn-secondary nh-btn-sm" id="btnProxyEdgeIpAdd">
                  ${icon("plus", "", 13)}
                  <span>${esc(t("proxy.edgeIpsAdd"))}</span>
                </button>
              </div>
              <div id="proxyEdgeIpError" class="nh-alert nh-alert-danger ${state.proxyIpError ? "" : "hidden"}" role="alert">${esc(state.proxyIpError)}</div>
            </div>

            ${customIps.length === 0
              ? `<p style="font-size:12px;color:var(--muted)">${esc(t("proxy.edgeIpsEmpty", { provider: activeProvider.name }))}</p>`
              : `<div class="nh-flex-row select-text">
                  ${customIps.map((ip) => `
                    <span class="nh-chip mono nh-chip-in">
                      <span>${esc(ip)}</span>
                      <button type="button" class="nh-icon-btn is-danger" style="padding:1px" data-remove-edge-ip="${esc(ip)}" aria-label="${esc(t("common.delete"))} ${esc(ip)}">${icon("x", "", 12)}</button>
                    </span>
                  `).join("")}
                </div>`}

            <div class="nh-stack-sm" style="padding-top:10px;border-top:1px solid var(--divider);gap:6px">
              <div class="nh-flex-row">
                <input id="proxyCustomProviderInput" class="nh-input nh-input-sm mono" style="flex:1;min-width:180px" placeholder="${esc(t("proxy.customProviderPlaceholder"))}" aria-label="${esc(t("proxy.customProviderAdd"))}" />
                <button type="button" class="nh-btn nh-btn-ghost nh-btn-sm" id="btnAddCustomProvider">
                  ${icon("plus", "", 13)}
                  <span>${esc(t("proxy.customProviderAdd"))}</span>
                </button>
              </div>
              <div id="proxyCustomProviderError" class="nh-alert nh-alert-danger ${state.proxyCustomProviderError ? "" : "hidden"}" role="alert">${esc(state.proxyCustomProviderError)}</div>
            </div>
          </div>
        </div>
      </div>
    `;

    // Proxy toggle & restart
    const doRestart = async () => {
      try {
        await api("POST", "/api/v1/proxy/restart", {});
        toast(t("toast.proxyUpdated"));
        await loadSnapshot();
      } catch (e) {
        toast(t("toast.actionFailed", { error: e.message }), true);
      }
    };
    if ($("btnProxyRestart")) $("btnProxyRestart").onclick = doRestart;
    if ($("btnProxyRestartBanner")) $("btnProxyRestartBanner").onclick = doRestart;

    // Phase-3 Forward Proxy, Extra Ports & Block QUIC
    const captureListenerDraft = () => {
      const raw = {
        forward: $("proxyForwardListen").value,
        extra: $("proxyExtraPorts").value,
        quic: $("proxyBlockQuic").getAttribute("aria-checked") === "true",
      };
      const base = listenerDraft.baseValues;
      listenerDraft.raw = raw;
      const dirty = raw.forward !== base.proxyForwardListen || raw.extra !== base.proxyExtraPorts.join(", ") || raw.quic !== base.proxyBlockQuic;
      state.proxyNetDraft = dirty ? listenerDraft : null;
      W.updateDirtyIndicators();
    };
    for (const id of ["proxyForwardListen", "proxyExtraPorts"]) {
      if ($(id)) $(id).addEventListener("input", captureListenerDraft);
    }
    if ($("btnProxyNetDiscard")) $("btnProxyNetDiscard").onclick = () => {
      state.proxyNetDraft = null;
      state.proxyNetError = "";
      W.updateDirtyIndicators();
      if (W.renderView) W.renderView();
    };
    if ($("btnToggleProxyListeners")) {
      $("btnToggleProxyListeners").onclick = () => {
        if (state.proxyListenersOpen) captureListenerDraft();
        state.proxyListenersOpen = !state.proxyListenersOpen;
        if (W.renderView) W.renderView();
      };
    }
    if ($("proxyBlockQuic")) {
      $("proxyBlockQuic").onclick = () => {
        const next = $("proxyBlockQuic").getAttribute("aria-checked") !== "true";
        $("proxyBlockQuic").setAttribute("aria-checked", next ? "true" : "false");
        captureListenerDraft();
      };
    }
    if ($("btnProxyNetSave")) {
      $("btnProxyNetSave").onclick = async () => {
        const showErr = (m) => {
          state.proxyNetError = m;
          if ($("proxyNetError")) {
            $("proxyNetError").textContent = m;
            if (m) $("proxyNetError").classList.remove("hidden");
            else $("proxyNetError").classList.add("hidden");
          }
        };
        const rawFwd = String($("proxyForwardListen")?.value || "").trim();
        const fwdVal = rawFwd.toLowerCase() === "off" ? "" : rawFwd;
        if (fwdVal && !isValidLoopbackListen(fwdVal)) {
          showErr(t("proxy.forwardListenInvalid"));
          return;
        }
        const rawExtra = String($("proxyExtraPorts")?.value || "").trim();
        const extraPorts = [];
        const seenPorts = new Set();
        if (rawExtra && rawExtra.toLowerCase() !== "none" && rawExtra !== "-") {
          for (const tok of rawExtra.split(/[,\s]+/).filter(Boolean)) {
            const port = parseStrictInt(tok);
            if (port === null || port < 1 || port > 65535) {
              showErr(t("proxy.extraPortsInvalid"));
              return;
            }
            if (!seenPorts.has(port)) {
              seenPorts.add(port);
              extraPorts.push(port);
            }
          }
        }
        if (extraPorts.length > 8) {
          showErr(t("proxy.extraPortsInvalid"));
          return;
        }
        const blockQuic = $("proxyBlockQuic")?.getAttribute("aria-checked") === "true";
        showErr("");
        try {
          captureListenerDraft();
          await W.patchDraft("/api/v1/config", listenerDraft, {
            proxyForwardListen: fwdVal, proxyExtraPorts: extraPorts, proxyBlockQuic: blockQuic,
          }, (snapshot) => snapshot?.configVersion, listenerValues);
          state.proxyNetDraft = null;
          W.updateDirtyIndicators();
          toast(t("toast.proxyUpdated"));
          await loadSnapshot();
        } catch (e) {
          showErr(e.message);
          toast(t("toast.actionFailed", { error: e.message }), true);
        }
      };
    }

    // Firefox Enterprise Policy snippet & one-click apply/remove
    if ($("btnApplyFirefoxPolicy")) {
      $("btnApplyFirefoxPolicy").onclick = async () => {
        const btn = $("btnApplyFirefoxPolicy");
        btn.disabled = true;
        try {
          const res = await applyFirefoxPolicy();
          toast(res?.restartRequired ? t("toast.firefoxPolicyAppliedRestart") : t("toast.firefoxPolicyApplied"));
          await loadSnapshot();
        } catch (e) {
          toast(t("toast.actionFailed", { error: e.message }), true);
        } finally {
          btn.disabled = false;
        }
      };
    }
    if ($("btnRemoveFirefoxPolicy")) {
      $("btnRemoveFirefoxPolicy").onclick = async () => {
        const btn = $("btnRemoveFirefoxPolicy");
        btn.disabled = true;
        try {
          await removeFirefoxPolicy();
          toast(t("toast.firefoxPolicyRemoved"));
          await loadSnapshot();
        } catch (e) {
          toast(t("toast.actionFailed", { error: e.message }), true);
        } finally {
          btn.disabled = false;
        }
      };
    }
    if ($("btnLoadFirefoxPolicy")) {
      $("btnLoadFirefoxPolicy").onclick = async () => {
        try {
          state.firefoxPolicy = await caFirefoxPolicy();
          if (W.renderView) W.renderView();
        } catch (e) {
          toast(t("toast.actionFailed", { error: e.message }), true);
        }
      };
    }
    if ($("btnCopyFirefoxPolicy")) {
      $("btnCopyFirefoxPolicy").onclick = () => copyText(state.firefoxPolicy?.policyJson || "", t("common.copied"));
    }

    if ($("btnProxyToggle")) {
      $("btnProxyToggle").onclick = async () => {
        if (proxyLockedOn) return;
        const enable = !p.running;
        const runToggle = async () => {
          try {
            await api("POST", enable ? "/api/v1/proxy/start" : "/api/v1/proxy/stop", {});
            toast(t("toast.proxyUpdated"));
            await loadSnapshot();
          } catch (e) {
            toast(t("toast.actionFailed", { error: e.message }), true);
          }
        };
        if (enable && !ca.systemTrusted && !passthroughActive) {
          await ensureCaTrustedThen(runToggle);
        } else {
          await runToggle();
        }
      };
    }

    // SNI Strategy 5-way SegmentedControl
    root.querySelectorAll("[data-sni-strategy]").forEach((btn) => {
      btn.onclick = async () => {
        if (btn.disabled) return;
        const nextMode = btn.dataset.sniStrategy;
        if (!nextMode || nextMode === strategy) return;
        try {
          await api("PATCH", "/api/v1/config", {
            expectedVersion: state.snapshot?.configVersion,
            proxySniMode: nextMode,
          });
          toast(t("toast.sniUpdated"));
          await loadSnapshot();
        } catch (e) {
          toast(t("toast.actionFailed", { error: e.message }), true);
        }
      };
    });

    // Root CA controls
    if ($("caInit")) {
      $("caInit").onclick = async () => {
        try {
          await api("POST", "/api/v1/ca/init", {});
          toast(t("toast.caUpdated"));
          await loadSnapshot();
        } catch (e) {
          toast(t("toast.actionFailed", { error: e.message }), true);
        }
      };
    }
    if ($("caInstall")) {
      $("caInstall").onclick = async () => {
        try {
          await api("POST", "/api/v1/ca/install", {});
          toast(t("toast.caUpdated"));
          await loadSnapshot();
        } catch (e) {
          toast(t("toast.actionFailed", { error: e.message }), true);
        }
      };
    }
    if ($("caDownload")) {
      $("caDownload").onclick = async () => {
        try {
          const pem = await api("GET", "/api/v1/ca/cert", undefined, { rawText: true });
          downloadFile("networkhelper-root-ca.pem", pem, "application/x-pem-file");
        } catch (e) {
          toast(t("toast.actionFailed", { error: e.message }), true);
        }
      };
    }
    if ($("caDownloadBundle")) {
      $("caDownloadBundle").onclick = async () => {
        try {
          const pem = await api("GET", caBundleUrl, undefined, { rawText: true });
          downloadFile("networkhelper-ca-bundle.pem", pem, "application/x-pem-file");
        } catch (e) {
          toast(t("toast.actionFailed", { error: e.message }), true);
        }
      };
    }
    if ($("btnCopyCaBundlePath")) {
      $("btnCopyCaBundlePath").onclick = () => copyText(caBundlePath, t("common.copied"));
    }
    if ($("caRotate")) {
      $("caRotate").onclick = () => {
        W.openConfirmDialog({
          title: t("proxy.certRotateTitle"),
          description: t("proxy.certRotateDesc"),
          confirmLabel: t("proxy.certRotate"),
          cancelLabel: t("common.cancel"),
          danger: true,
          onConfirm: async () => {
            await api("POST", "/api/v1/ca/rotate", { reinstallTrust: true });
            toast(t("toast.caRotated"));
            await loadSnapshot();
            return true;
          },
        });
      };
    }
    if ($("caRemove")) {
      $("caRemove").onclick = () => {
        if (caRemoveBlocked) return;
        W.openConfirmDialog({
          title: t("proxy.certRemoveTitle"),
          description: t("proxy.certRemoveDesc"),
          confirmLabel: t("proxy.certRemove"),
          cancelLabel: t("common.cancel"),
          danger: true,
          onConfirm: async () => {
            await api("POST", "/api/v1/ca/remove", {});
            toast(t("toast.caUpdated"));
            await loadSnapshot();
            return true;
          },
        });
      };
    }
    if ($("btnCopyCaFingerprint")) {
      $("btnCopyCaFingerprint").onclick = () => copyText(ca.fingerprintSha256 || "", t("common.copied"));
    }
    if ($("btnToggleCaHints")) {
      $("btnToggleCaHints").onclick = () => {
        state.proxyCaHintsOpen = !state.proxyCaHintsOpen;
        if (W.renderView) W.renderView();
      };
    }
    root.querySelectorAll("[data-copy-hint]").forEach((btn) => {
      btn.onclick = () => {
        const idx = Number(btn.dataset.copyHint);
        const hint = caHints[idx];
        if (hint) copyText(hint.cmd, t("common.copied"));
      };
    });

    if ($("redirInstall")) {
      $("redirInstall").onclick = async () => {
        try {
          await api("POST", "/api/v1/redirect/install", {});
          toast(t("toast.redirectUpdated"));
          await loadSnapshot();
        } catch (e) {
          toast(t("toast.actionFailed", { error: e.message }), true);
        }
      };
    }
    if ($("redirRemove")) {
      $("redirRemove").onclick = async () => {
        try {
          await api("POST", "/api/v1/redirect/remove", {});
          toast(t("toast.redirectUpdated"));
          await loadSnapshot();
        } catch (e) {
          toast(t("toast.actionFailed", { error: e.message }), true);
        }
      };
    }

    // CDN Edge IP provider tabs & mutation
    const saveProviderIp = async (ip, remove = false) => {
      const id = activeProvider.id;
      // Core replaces the entire map. Derive both the map and its version from
      // one current snapshot, then replay only this single add/remove on 409.
      for (let attempt = 0; attempt < 2; attempt++) {
        const current = state.snapshot;
        if (snap.info?.instanceId !== current?.info?.instanceId || !Number.isSafeInteger(current?.configVersion)) {
          throw new Error(t("settings.draftExpired"));
        }
        const nextMap = configuredProviderIPs(current);
        const ips = asArray(nextMap[id]);
        if (ips.includes(ip) !== remove) {
          if (remove) await loadSnapshot();
          return remove;
        }
        if (!W.valuesEqual(customIps, ips)) {
          // Other providers are independent. A changed target must be shown to
          // the user before retrying the operation, preserving the typed IP.
          if (W.renderView) W.renderView();
          throw new Error(t("proxy.edgeIpsChanged", { provider: activeProvider.name }));
        }
        const nextList = remove ? ips.filter((item) => item !== ip) : [...ips, ip];
        if (nextList.length) nextMap[id] = nextList;
        else delete nextMap[id];
        const patch = { expectedVersion: current.configVersion, cdnCustomIPs: nextMap };
        if (id === "cloudflare") patch.cloudflareCustomIPs = nextList;
        try {
          await api("PATCH", "/api/v1/config", patch);
          toast(t("toast.edgeIpsUpdated", { provider: activeProvider.name }));
          await loadSnapshot();
          return true;
        } catch (err) {
          if (attempt || !W.isVersionConflictError(err) || !(await loadSnapshot(true))) throw err;
        }
      }
    };

    root.querySelectorAll("[data-cdn-tab]").forEach((btn) => {
      btn.onclick = () => {
        state.cdnProviderTab = btn.dataset.cdnTab;
        state.proxyNewIp = "";
        state.proxyIpError = "";
        if (W.renderView) W.renderView();
      };
    });

    const handleAddEdgeIp = async () => {
      const inp = $("proxyEdgeIpInput");
      const raw = String(inp?.value ?? state.proxyNewIp ?? "").trim();
      state.proxyNewIp = raw;
      if (!raw) return;
      if (!W.isValidProviderIP(activeProvider.id, raw)) {
        state.proxyIpError = t("proxy.edgeIpInvalid");
        if ($("proxyEdgeIpError")) {
          $("proxyEdgeIpError").textContent = state.proxyIpError;
          $("proxyEdgeIpError").classList.remove("hidden");
        }
        return;
      }
      state.proxyIpError = "";
      if ($("proxyEdgeIpError")) $("proxyEdgeIpError").classList.add("hidden");
      try {
        if (!(await saveProviderIp(raw))) {
          state.proxyIpError = t("proxy.edgeIpDuplicate");
          if ($("proxyEdgeIpError")) {
            $("proxyEdgeIpError").textContent = state.proxyIpError;
            $("proxyEdgeIpError").classList.remove("hidden");
          }
          return;
        }
        state.proxyNewIp = "";
        if (W.renderView) W.renderView();
      } catch (e) {
        toast(t("toast.actionFailed", { error: e.message }), true);
      }
    };

    if ($("proxyEdgeIpInput")) {
      $("proxyEdgeIpInput").oninput = () => {
        state.proxyNewIp = $("proxyEdgeIpInput").value;
        state.proxyIpError = "";
        if ($("proxyEdgeIpError")) $("proxyEdgeIpError").classList.add("hidden");
      };
      $("proxyEdgeIpInput").onkeydown = (e) => {
        if (e.key === "Enter") handleAddEdgeIp();
      };
    }
    if ($("btnProxyEdgeIpAdd")) {
      $("btnProxyEdgeIpAdd").onclick = handleAddEdgeIp;
    }
    root.querySelectorAll("[data-remove-edge-ip]").forEach((btn) => {
      btn.onclick = async () => {
        const ip = btn.dataset.removeEdgeIp;
        try {
          await saveProviderIp(ip, true);
        } catch (e) {
          toast(t("toast.actionFailed", { error: e.message }), true);
        }
      };
    });
    if ($("cfRefreshProvider")) {
      $("cfRefreshProvider").onclick = async () => {
        try {
          await api("POST", `/api/v1/cloudflare/refresh?provider=${encodeURIComponent(activeProvider.id)}`, {});
          toast(t("toast.edgePoolRefreshed"));
          await loadSnapshot();
        } catch (e) {
          toast(t("toast.actionFailed", { error: e.message }), true);
        }
      };
    }
    if ($("cfRefreshAll")) {
      $("cfRefreshAll").onclick = async () => {
        try {
          await api("POST", "/api/v1/cloudflare/refresh", {});
          toast(t("toast.edgePoolRefreshed"));
          await loadSnapshot();
        } catch (e) {
          toast(t("toast.actionFailed", { error: e.message }), true);
        }
      };
    }
    if ($("btnAddCustomProvider")) {
      $("btnAddCustomProvider").onclick = () => {
        const raw = String($("proxyCustomProviderInput")?.value || "").trim().toLowerCase();
        if (!isValidCustomProviderID(raw)) {
          state.proxyCustomProviderError = t("proxy.customProviderInvalid");
          if ($("proxyCustomProviderError")) {
            $("proxyCustomProviderError").textContent = state.proxyCustomProviderError;
            $("proxyCustomProviderError").classList.remove("hidden");
          }
          return;
        }
        state.proxyCustomProviderError = "";
        state.proxyCustomProviderId = raw;
        state.cdnProviderTab = raw;
        state.proxyNewIp = "";
        state.proxyIpError = "";
        if (W.renderView) W.renderView();
      };
    }
  }

  Object.assign(W, {
    updateActiveJobBanner,
    renderHomeView,
    renderRulesPageView,
    renderProxyView,
  });
})();
