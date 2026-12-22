(() => {
  const W = window.NH_WEBUI;
  const {
    DEFAULT_WEBUI_CFG,
    LIMITS,
    state,
    $,
    t,
    token,
    icon,
    esc,
    asArray,
    fmtMs,
    fmtSpeed,
    fmtBytes,
    formatTimestamp,
    formatShortTime,
    parseStrictInt,
    extractHostname,
    isPassthroughMode,
    redactSecretsDeep,
    isValidLoopbackListen,
    extractLogFieldEntries,
    formatLogFields,
    downloadFile,
    copyText,
    toast,
    cloneValues,
    valuesEqual,
    diffFields,
    isVersionConflictError,
    hasAnyDirtyForm,
    updateDirtyIndicators,
    invalidateLogQueries,
    api,
    fetchLogs,
    hydrateLogs,
    normalizeSnapshot,
    loadSnapshot,
    updateChrome,
    clearSessionState,
  } = W;

  function normalizeLogLevel(raw) {
    const lv = String(raw ?? "info").toLowerCase();
    if (lv === "debug" || lv === "trace") return "debug";
    if (lv === "warn" || lv === "warning") return "warn";
    if (lv === "error") return "error";
    return "info";
  }

  function validSchedInterval(v) {
    return v !== null && Number.isInteger(v) && (v === 0 || (v >= LIMITS.SCHEDULER_MIN_INTERVAL_SEC && v <= LIMITS.SCHEDULER_MAX_INTERVAL_SEC));
  }

  function formatStatusLabel(status) {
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

  function statusTone(status, sniRescued) {
    const s = String(status || "").toLowerCase();
    if (s === "ok" || s === "reused") return "success";
    if (sniRescued) return "primary";
    if (s === "fail" || s === "failed" || s === "error") return "danger";
    return "warn";
  }

  function formatLogTimestampShort(ts) {
    const raw = String(ts || "");
    const tIdx = raw.indexOf("T");
    if (tIdx > 0 && raw.length > tIdx + 8) {
      return raw.slice(tIdx + 1).replace(/Z$/, "").slice(0, 12);
    }
    return formatTimestamp(raw) || "—";
  }

  function readSwitchChecked(id) {
    const el = $(id);
    if (!el) return false;
    if (el.tagName === "INPUT") return Boolean(el.checked);
    return el.getAttribute("aria-checked") === "true";
  }

  function writeSwitchChecked(id, checked) {
    const el = $(id);
    if (!el) return;
    if (el.tagName === "INPUT") {
      el.checked = Boolean(checked);
    } else {
      el.setAttribute("aria-checked", checked ? "true" : "false");
    }
  }

  /* ==========================================================================
     Settings Form Drafts & 3-Way Optimistic Concurrency Rebasing
     ========================================================================== */
  const SETTINGS_FORMS = {
    scheduler: {
      bannerId: "scConflictBanner",
      errorId: "scErrorBanner",
      instant: false,
      successToastKey: "toast.settingsSaved",
      fieldKeys: {
        autoStart: "settings.schedAutoStart",
        refreshIntervalSec: "settings.schedInterval",
        healthCheckSec: "settings.schedHealthInterval",
      },
      extractFromSnapshot(snap) {
        const sc = snap?.scheduler || {};
        const scCfg = snap?.config?.scheduler || {};
        const refreshIntervalSec = typeof scCfg.refreshIntervalSec === "number"
          ? scCfg.refreshIntervalSec
          : (typeof sc.refreshIntervalSec === "number" ? sc.refreshIntervalSec : 1800);
        const healthCheckSec = typeof scCfg.healthCheckSec === "number"
          ? scCfg.healthCheckSec
          : (typeof sc.healthCheckSec === "number" ? sc.healthCheckSec : 300);
        const autoStart = typeof scCfg.autoStart === "boolean"
          ? scCfg.autoStart
          : Boolean(sc.autoStart);
        return { autoStart, refreshIntervalSec, healthCheckSec };
      },
      isMounted() {
        return Boolean($("scAutoStart") && $("scRef") && $("scHealth"));
      },
      readDOM() {
        return {
          autoStart: readSwitchChecked("scAutoStart"),
          refreshIntervalSec: parseStrictInt($("scRef")?.value ?? ""),
          healthCheckSec: parseStrictInt($("scHealth")?.value ?? ""),
        };
      },
      validate(v) {
        if (!validSchedInterval(v.refreshIntervalSec)) return t("settings.validationSchedRefreshRange");
        if (!validSchedInterval(v.healthCheckSec)) return t("settings.validationSchedHealthRange");
        if (v.autoStart && v.refreshIntervalSec === 0 && v.healthCheckSec === 0) return t("settings.validationSchedBothZero");
        return "";
      },
      applyToDOM(v) {
        writeSwitchChecked("scAutoStart", v.autoStart);
        if ($("scRef")) $("scRef").value = String(v.refreshIntervalSec ?? 0);
        if ($("scHealth")) $("scHealth").value = String(v.healthCheckSec ?? 0);
      },
      buildPatch(changed, expectedVersion) {
        return { expectedVersion, ...changed };
      },
    },

    speedTestSchedule: {
      bannerId: "stConflictBanner",
      errorId: "stErrorBanner",
      instant: false,
      successToastKey: "toast.settingsSaved",
      fieldKeys: {
        enabled: "settings.speedTestTitle",
        intervalSec: "settings.speedTestInterval",
        applyOnSuccess: "settings.speedTestApply",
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
          enabled: readSwitchChecked("stEnabled"),
          intervalSec: parseStrictInt($("stInterval")?.value ?? ""),
          applyOnSuccess: readSwitchChecked("stApply"),
        };
      },
      validate(v) {
        if (v.intervalSec === null || v.intervalSec < LIMITS.SPEED_TEST_MIN_INTERVAL_SEC || v.intervalSec > LIMITS.SPEED_TEST_MAX_INTERVAL_SEC) {
          return t("settings.validationSpeedIntervalRange");
        }
        return "";
      },
      applyToDOM(v) {
        writeSwitchChecked("stEnabled", v.enabled);
        if ($("stInterval")) $("stInterval").value = String(v.intervalSec ?? 3600);
        writeSwitchChecked("stApply", v.applyOnSuccess);
      },
      buildPatch(changed, expectedVersion) {
        return { expectedVersion, speedTestSchedule: changed };
      },
    },

    ipAutoUpdate: {
      bannerId: "ipConflictBanner",
      errorId: "ipErrorBanner",
      instant: false,
      successToastKey: "toast.settingsSaved",
      fieldKeys: {
        enabled: "settings.ipUpdateTitle",
        intervalSec: "settings.ipUpdateInterval",
        attemptsPerInterval: "settings.ipUpdateAttempts",
        retryBackoffSec: "settings.ipUpdateBackoff",
        refreshCloudflarePool: "settings.ipUpdateRefreshCf",
        probeOnUpdate: "settings.ipUpdateProbe",
        applyOnUpdate: "settings.ipUpdateApply",
        customFeedUrls: "settings.ipUpdateCustomFeeds",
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
          enabled: readSwitchChecked("ipEnabled"),
          intervalSec: parseStrictInt($("ipInterval")?.value ?? ""),
          attemptsPerInterval: parseStrictInt($("ipAttempts")?.value ?? ""),
          retryBackoffSec: parseStrictInt($("ipBackoff")?.value ?? ""),
          refreshCloudflarePool: readSwitchChecked("ipRefreshCF"),
          probeOnUpdate: readSwitchChecked("ipProbe"),
          applyOnUpdate: readSwitchChecked("ipApply"),
          customFeedUrls: String($("ipFeeds")?.value || "").split(/[\n,]+/).map((s) => s.trim()).filter(Boolean),
        };
      },
      validate(v) {
        if (v.intervalSec === null || v.intervalSec < LIMITS.IP_UPDATE_MIN_INTERVAL_SEC || v.intervalSec > LIMITS.IP_UPDATE_MAX_INTERVAL_SEC) {
          return t("settings.validationIpIntervalRange");
        }
        if (v.attemptsPerInterval === null || v.attemptsPerInterval < LIMITS.IP_UPDATE_MIN_ATTEMPTS || v.attemptsPerInterval > LIMITS.IP_UPDATE_MAX_ATTEMPTS) {
          return t("settings.validationIpAttemptsRange");
        }
        if (v.retryBackoffSec === null || v.retryBackoffSec < LIMITS.IP_UPDATE_MIN_BACKOFF_SEC || v.retryBackoffSec > LIMITS.IP_UPDATE_MAX_BACKOFF_SEC) {
          return t("settings.validationIpBackoffRange");
        }
        for (const u of asArray(v.customFeedUrls)) {
          if (!/^https:\/\/\S+$/i.test(u)) return t("settings.validationCustomFeedUrls");
        }
        return "";
      },
      applyToDOM(v) {
        writeSwitchChecked("ipEnabled", v.enabled);
        if ($("ipInterval")) $("ipInterval").value = String(v.intervalSec ?? 3600);
        if ($("ipAttempts")) $("ipAttempts").value = String(v.attemptsPerInterval ?? 3);
        if ($("ipBackoff")) $("ipBackoff").value = String(v.retryBackoffSec ?? 30);
        writeSwitchChecked("ipRefreshCF", v.refreshCloudflarePool);
        writeSwitchChecked("ipProbe", v.probeOnUpdate);
        writeSwitchChecked("ipApply", v.applyOnUpdate);
        if ($("ipFeeds")) $("ipFeeds").value = asArray(v.customFeedUrls).join("\n");
      },
      buildPatch(changed, expectedVersion) {
        return { expectedVersion, ipAutoUpdate: changed };
      },
    },

    advanced: {
      bannerId: "advConflictBanner",
      errorId: "advErrorBanner",
      instant: false,
      successToastKey: "toast.settingsSaved",
      fieldKeys: {
        refreshOnStartup: "settings.advRefreshOnStartup",
        preferFamily: "settings.advPreferFamily",
        logMaxFileMB: "settings.advLogMaxFileMB",
        logMaxBackups: "settings.advLogMaxBackups",
        proxyResponseHeaderTimeoutSec: "settings.advResponseHeaderTimeout",
        dnsServerEnabled: "settings.advDnsServerTitle",
        dnsServerListen: "settings.advDnsServerListen",
      },
      extractFromSnapshot(snap) {
        const cfgSched = snap?.config?.scheduler || {};
        const cfgProbe = snap?.config?.probe || {};
        const cfgLog = snap?.config?.logging || {};
        const cfgProxy = snap?.config?.proxy || {};
        const cfgDns = snap?.config?.dnsServer || {};
        const rawFam = String(cfgProbe.preferFamily || "dual").toLowerCase();
        const preferFamily = ["dual", "ipv4", "ipv6", "ipv4_only", "ipv6_only"].includes(rawFam) ? rawFam : "dual";
        return {
          refreshOnStartup: typeof cfgSched.refreshOnStartup === "boolean" ? cfgSched.refreshOnStartup : Boolean(snap?.scheduler?.refreshOnStartup),
          preferFamily,
          logMaxFileMB: typeof cfgLog.maxFileMB === "number" && cfgLog.maxFileMB >= 1 ? cfgLog.maxFileMB : (snap?.logging?.maxFileMB ?? 10),
          logMaxBackups: typeof cfgLog.maxBackups === "number" && cfgLog.maxBackups >= 1 ? cfgLog.maxBackups : (snap?.logging?.maxBackups ?? 5),
          proxyResponseHeaderTimeoutSec: typeof cfgProxy.responseHeaderTimeoutSec === "number" && cfgProxy.responseHeaderTimeoutSec >= 0 ? cfgProxy.responseHeaderTimeoutSec : 120,
          dnsServerEnabled: typeof cfgDns.enabled === "boolean" ? cfgDns.enabled : Boolean(snap?.dnsServer?.enabled),
          dnsServerListen: String(cfgDns.listen || snap?.dnsServer?.listen || "127.0.0.1:53").trim() || "127.0.0.1:53",
        };
      },
      isMounted() {
        return Boolean($("advRefreshStartup") && $("advPreferFamily") && $("advLogMaxMB") && $("advLogBackups") && $("advProxyRespTimeout") && $("advDnsEnabled") && $("advDnsListen"));
      },
      readDOM() {
        return {
          refreshOnStartup: readSwitchChecked("advRefreshStartup"),
          preferFamily: String($("advPreferFamily")?.value || "dual"),
          logMaxFileMB: parseStrictInt($("advLogMaxMB")?.value ?? ""),
          logMaxBackups: parseStrictInt($("advLogBackups")?.value ?? ""),
          proxyResponseHeaderTimeoutSec: parseStrictInt($("advProxyRespTimeout")?.value ?? ""),
          dnsServerEnabled: readSwitchChecked("advDnsEnabled"),
          dnsServerListen: String($("advDnsListen")?.value || "").trim(),
        };
      },
      validate(v) {
        if (v.logMaxFileMB === null || v.logMaxFileMB < LIMITS.LOG_MIN_FILE_MB || v.logMaxFileMB > LIMITS.LOG_MAX_FILE_MB) {
          return t("settings.validationLogMaxFileMBRange");
        }
        if (v.logMaxBackups === null || v.logMaxBackups < LIMITS.LOG_MIN_BACKUPS || v.logMaxBackups > LIMITS.LOG_MAX_BACKUPS) {
          return t("settings.validationLogMaxBackupsRange");
        }
        if (v.proxyResponseHeaderTimeoutSec === null || v.proxyResponseHeaderTimeoutSec < LIMITS.PROXY_MIN_RESPONSE_HEADER_TIMEOUT_SEC || v.proxyResponseHeaderTimeoutSec > LIMITS.PROXY_MAX_RESPONSE_HEADER_TIMEOUT_SEC) {
          return t("settings.validationResponseHeaderTimeoutRange");
        }
        const listen = String(v.dnsServerListen || "").trim();
        if (v.dnsServerEnabled) {
          if (!isValidLoopbackListen(listen)) return t("settings.validationDnsServerListen");
        } else if (listen && !isValidLoopbackListen(listen)) {
          return t("settings.validationDnsServerListen");
        }
        return "";
      },
      applyToDOM(v) {
        writeSwitchChecked("advRefreshStartup", v.refreshOnStartup);
        if ($("advPreferFamily")) $("advPreferFamily").value = v.preferFamily || "dual";
        if ($("advLogMaxMB")) $("advLogMaxMB").value = String(v.logMaxFileMB ?? 10);
        if ($("advLogBackups")) $("advLogBackups").value = String(v.logMaxBackups ?? 5);
        if ($("advProxyRespTimeout")) $("advProxyRespTimeout").value = String(v.proxyResponseHeaderTimeoutSec ?? 120);
        writeSwitchChecked("advDnsEnabled", v.dnsServerEnabled);
        if ($("advDnsListen")) $("advDnsListen").value = v.dnsServerListen || "127.0.0.1:53";
      },
      buildPatch(changed, expectedVersion) {
        const patch = { expectedVersion };
        if (changed.refreshOnStartup !== undefined) patch.refreshOnStartup = changed.refreshOnStartup;
        if (changed.preferFamily !== undefined) patch.preferFamily = changed.preferFamily;
        if (changed.logMaxFileMB !== undefined) patch.logMaxFileMB = changed.logMaxFileMB;
        if (changed.logMaxBackups !== undefined) patch.logMaxBackups = changed.logMaxBackups;
        if (changed.proxyResponseHeaderTimeoutSec !== undefined) patch.proxyResponseHeaderTimeoutSec = changed.proxyResponseHeaderTimeoutSec;
        if (changed.dnsServerEnabled !== undefined || changed.dnsServerListen !== undefined) {
          patch.dnsServer = {};
          if (changed.dnsServerEnabled !== undefined) patch.dnsServer.enabled = changed.dnsServerEnabled;
          if (changed.dnsServerListen !== undefined) patch.dnsServer.listen = changed.dnsServerListen || "127.0.0.1:53";
        }
        return patch;
      },
    },

    logging: {
      bannerId: "logConflictBanner",
      bannerRowId: "logConflictRow",
      confirmBtnId: "btnLogConflictApply",
      instant: true,
      successToastKey: "toast.loggingUpdated",
      fieldKeys: {
        logLevel: "activity.logsVerbosity",
        logFileEnabled: "activity.logsPersist",
      },
      extractFromSnapshot(snap) {
        const logging = snap?.logging || {};
        const cfgLog = snap?.config?.logging || {};
        const logLevel = normalizeLogLevel(logging.level || cfgLog.level || "info");
        const logFileEnabled = typeof logging.fileEnabled === "boolean"
          ? logging.fileEnabled
          : Boolean(cfgLog.fileEnabled ?? true);
        return { logLevel, logFileEnabled };
      },
      isMounted() {
        return Boolean($("chkLogFile") && $("logVerbosityGroup"));
      },
      readDOM() {
        const activeBtn = $("logVerbosityGroup")?.querySelector?.('[aria-selected="true"]');
        const lv = activeBtn?.dataset?.logVerbosity || normalizeLogLevel(state.snapshot?.logging?.level);
        return {
          logLevel: normalizeLogLevel(lv),
          logFileEnabled: readSwitchChecked("chkLogFile"),
        };
      },
      validate(v) {
        return ["debug", "info", "warn", "error"].includes(v.logLevel) ? "" : "Invalid log level";
      },
      applyToDOM(v) {
        writeSwitchChecked("chkLogFile", v.logFileEnabled);
        const grp = $("logVerbosityGroup");
        if (grp && typeof grp.querySelectorAll === "function") {
          grp.querySelectorAll("[data-log-verbosity]").forEach((btn) => {
            btn.setAttribute("aria-selected", btn.dataset.logVerbosity === v.logLevel ? "true" : "false");
          });
        }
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
    return t(spec.instant ? "settings.conflictLoggingWarning" : "settings.conflictWarning", { fields });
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
        if (!row && el.classList) el.classList.add("hidden");
      }
      if (row && row.classList) row.classList.add("hidden");
      if (btn && btn.classList) btn.classList.add("hidden");
      return;
    }
    if (el) {
      el.textContent = msg;
      if (!row && el.classList) el.classList.remove("hidden");
    }
    if (row && row.classList) row.classList.remove("hidden");
    if (btn && btn.classList) btn.classList.remove("hidden");
  }

  function showFormErrorDOM(formId, msg) {
    const spec = SETTINGS_FORMS[formId];
    if (!spec || !spec.errorId) return;
    const el = $(spec.errorId);
    if (!el) return;
    if (!msg) {
      el.textContent = "";
      el.classList.add("hidden");
    } else {
      el.textContent = msg;
      el.classList.remove("hidden");
    }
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
      if (entry.dirty || entry.conflict) continue;
      entry.baseVersion = nextSnap.configVersion;
      entry.baseValues = spec.extractFromSnapshot(nextSnap);
      entry.draftValues = null;
      if (spec.isMounted()) {
        spec.applyToDOM(entry.baseValues);
      }
    }
  }

  function syncFormDirtyControls(formId, dirty) {
    const map = {
      scheduler: { badge: "scDirtyBadge", discard: "scDiscard", save: "scSave" },
      speedTestSchedule: { badge: "stDirtyBadge", discard: "stDiscard", save: "stSave" },
      ipAutoUpdate: { badge: "ipDirtyBadge", discard: "ipDiscard", save: "ipSave" },
      advanced: { badge: "advDirtyBadge", discard: "advDiscard", save: "advSave" },
    };
    const ids = map[formId];
    if (!ids) return;
    if ($(ids.badge)) {
      if (dirty) $(ids.badge).classList.remove("hidden");
      else $(ids.badge).classList.add("hidden");
    }
    if ($(ids.discard)) {
      if (dirty) $(ids.discard).classList.remove("hidden");
      else $(ids.discard).classList.add("hidden");
    }
    if ($(ids.save)) {
      $(ids.save).disabled = !dirty;
    }
  }

  function bindSettingsFormControls(formId, inputIds, switchIds) {
    const spec = SETTINGS_FORMS[formId];
    const onEdit = () => {
      showFormErrorDOM(formId, "");
      const entry = ensureFormDraft(formId, state.snapshot);
      const domVals = spec.readDOM();
      entry.draftValues = domVals;
      entry.dirty = Boolean(!valuesEqual(entry.baseValues, domVals) || entry.conflict);
      state.viewFormDirty = hasAnyDirtyForm();
      syncFormDirtyControls(formId, entry.dirty);
      updateDirtyIndicators();
    };
    asArray(inputIds).forEach((id) => {
      const el = $(id);
      if (!el) return;
      el.addEventListener("input", onEdit);
      el.addEventListener("change", onEdit);
    });
    asArray(switchIds).forEach((id) => {
      const sw = $(id);
      if (!sw) return;
      sw.onclick = () => {
        const next = sw.getAttribute("aria-checked") !== "true";
        sw.setAttribute("aria-checked", next ? "true" : "false");
        onEdit();
      };
    });
  }

  function discardSettingsForm(formId) {
    const spec = SETTINGS_FORMS[formId];
    if (!spec) return;
    const entry = ensureFormDraft(formId, state.snapshot);
    entry.dirty = false;
    entry.draftValues = null;
    entry.conflict = null;
    entry.baseVersion = state.snapshot?.configVersion;
    entry.baseValues = spec.extractFromSnapshot(state.snapshot);
    state.viewFormDirty = hasAnyDirtyForm();
    if (spec.isMounted()) {
      spec.applyToDOM(entry.baseValues);
    }
    showFormErrorDOM(formId, "");
    renderConflictBannerDOM(formId, null);
    syncFormDirtyControls(formId, false);
    updateDirtyIndicators();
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
        showFormErrorDOM(formId, validationErr);
        toast(validationErr, true);
        return false;
      }
      showFormErrorDOM(formId, "");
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
      if (typeof newVersion === "number") entry.baseVersion = newVersion;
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
          updateDirtyIndicators();
          return true;
        }
      }
      entry.dirty = false;
      entry.draftValues = null;
      entry.conflict = null;
      state.viewFormDirty = hasAnyDirtyForm();
      renderConflictBannerDOM(formId, null);
      syncFormDirtyControls(formId, false);
      updateDirtyIndicators();
      return false;
    };

    let changed = diffFields(baseValues, draftValues);
    if (Object.keys(changed).length === 0) {
      finalizeResolvedState(baseVersion, baseValues, []);
      if (!spec.instant) toast(t("toast.settingsNoChanges"), "info");
      return true;
    }

    for (let attempt = 0; attempt < 3; attempt++) {
      try {
        const patchBody = spec.buildPatch(changed, baseVersion);
        const patchRes = await api("PATCH", "/api/v1/config", patchBody);
        const submittedKeys = Object.keys(changed);
        const stillConflicted = finalizeResolvedState(patchRes?.version, draftValues, submittedKeys);
        const okToast = opts.successToast || t(spec.successToastKey);
        toast(attempt > 0 ? t("toast.settingsRebased") : okToast);
        await loadSnapshot();
        if (stillConflicted && typeof patchRes?.version !== "number" && typeof state.snapshot?.configVersion === "number" && entry.conflict) {
          entry.baseVersion = state.snapshot.configVersion;
          entry.conflict = { ...entry.conflict, remoteVersion: state.snapshot.configVersion };
          if (spec.isMounted()) renderConflictBannerDOM(formId, entry.conflict);
        }
        return true;
      } catch (err) {
        if (!isVersionConflictError(err) || attempt >= 2) {
          showFormErrorDOM(formId, err.message);
          toast(t("toast.actionFailed", { error: err.message }), true);
          if (spec.instant && !entry.conflict && W.renderView) W.renderView();
          return false;
        }
        let freshSnap;
        try {
          freshSnap = await fetchFreshSnapshotForRebase();
        } catch (snapErr) {
          toast(t("toast.actionFailed", { error: snapErr.message }), true);
          return false;
        }
        const currentVersion = freshSnap.configVersion;
        const currentValues = spec.extractFromSnapshot(freshSnap);
        const conflicts = [];
        for (const k of Object.keys(changed)) {
          const remoteChanged = !valuesEqual(currentValues[k], baseValues[k]);
          const differsFromDraft = !valuesEqual(currentValues[k], draftValues[k]);
          if (remoteChanged && differsFromDraft) conflicts.push(k);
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
            syncFormDirtyControls(formId, true);
          }
          updateDirtyIndicators();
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
        if (spec.isMounted()) spec.applyToDOM(displayMerged);
        if (Object.keys(nextChanged).length === 0) {
          finalizeResolvedState(currentVersion, currentValues, Object.keys(changed));
          toast(t("toast.settingsRebased"));
          await loadSnapshot();
          return true;
        }
        changed = nextChanged;
      }
    }
    return false;
  }

  /* ==========================================================================
     4. ACTIVITY PAGE (DIAGNOSTICS + LOGS + AUDIT + JOBS)
     ========================================================================== */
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
    if (state.logFilterComponent) set.add(state.logFilterComponent);
    return Array.from(set).sort((a, b) => a.localeCompare(b));
  }

  function getMatchedBaseLogs() {
    const compFilter = String(state.logFilterComponent || "").trim().toLowerCase();
    const q = String(state.logFilterSearch || "").trim().toLowerCase();
    return asArray(state.logsList).filter((l) => {
      if (!l || typeof l !== "object") return false;
      const comp = String(l.component || "").trim();
      if (compFilter && comp.toLowerCase() !== compFilter) return false;
      if (!q) return true;
      if (String(l.message || "").toLowerCase().includes(q) || comp.toLowerCase().includes(q)) return true;
      return extractLogFieldEntries(l.fields).some(
        ([k, v]) => k.toLowerCase().includes(q) || v.toLowerCase().includes(q) || `${k}=${v}`.toLowerCase().includes(q)
      );
    });
  }

  function getFilteredLogs() {
    const base = getMatchedBaseLogs();
    const lvFilter = String(state.logFilterLevel || "all").toLowerCase();
    if (!lvFilter || lvFilter === "all") return base;
    return base.filter((l) => normalizeLogLevel(l.level) === lvFilter);
  }

  function countLogLevels(baseLogs) {
    const counts = { all: 0, error: 0, warn: 0, info: 0, debug: 0 };
    for (const entry of baseLogs) {
      const lv = normalizeLogLevel(entry?.level);
      counts.all += 1;
      counts[lv] += 1;
    }
    return counts;
  }

  function formatLogEntryText(l) {
    const ts = formatTimestamp(l?.timestamp) || "-";
    const lvl = normalizeLogLevel(l?.level).toUpperCase();
    const comp = l?.component || "core";
    const msg = l?.message || "";
    const fields = formatLogFields(l?.fields);
    return fields ? `${ts} [${lvl}] ${comp}: ${msg} ${fields}` : `${ts} [${lvl}] ${comp}: ${msg}`;
  }

  function renderLogEntryHTML(l) {
    const lv = normalizeLogLevel(l?.level);
    const tsFull = String(l?.timestamp || "");
    const tsShort = formatLogTimestampShort(tsFull);
    const comp = String(l?.component || "core");
    const msg = String(l?.message || "");
    const fieldEntries = extractLogFieldEntries(l?.fields);
    const chipsHtml = fieldEntries.length > 0
      ? `<span class="nh-log-fields">${fieldEntries.map(([k, v]) =>
          `<span class="nh-log-field-chip" title="${esc(`${k}=${v}`)}"><span class="nh-log-fk">${esc(k)}=</span><span class="nh-log-fv">${esc(v)}</span></span>`
        ).join("")}</span>`
      : "";
    return `
      <div class="nh-log-line">
        <span class="nh-log-ts" title="${esc(tsFull)}">${esc(tsShort)}</span>
        <span class="nh-log-lvl nh-log-lvl-${lv}">${esc(lv)}</span>
        <span class="nh-log-comp">${esc(comp)}</span>
        <div class="nh-log-body">
          <span class="nh-log-msg">${esc(msg)}</span>
          ${chipsHtml}
        </div>
      </div>
    `;
  }

  let programmaticLogScroll = false;

  function updateLogsOutput() {
    if (!(state.activeView === "activity" && state.activityTab === "logs")) return;
    const baseLogs = getMatchedBaseLogs();
    const counts = countLogLevels(baseLogs);
    const lvFilter = String(state.logFilterLevel || "all").toLowerCase();
    const filtered = (!lvFilter || lvFilter === "all")
      ? baseLogs
      : baseLogs.filter((l) => normalizeLogLevel(l.level) === lvFilter);

    ["all", "error", "warn", "info", "debug"].forEach((lv) => {
      const cntEl = $(`logCount_${lv}`);
      if (cntEl) cntEl.textContent = String(counts[lv]);
    });

    const box = $("logBoxOutput");
    if (box) {
      if (filtered.length === 0) {
        box.innerHTML = `<div style="padding:28px 16px;text-align:center;color:#94a3b8">${esc(t("activity.logsEmpty"))}</div>`;
      } else {
        box.innerHTML = filtered.map(renderLogEntryHTML).join("");
      }
      if (state.logAutoScroll && !state.logScrollPaused) {
        programmaticLogScroll = true;
        box.scrollTop = box.scrollHeight;
        programmaticLogScroll = false;
      }
    }

    const resumeWrap = $("logScrollResumeWrap");
    if (resumeWrap) {
      if (state.logScrollPaused && filtered.length > 0) resumeWrap.classList.remove("hidden");
      else resumeWrap.classList.add("hidden");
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

  function formatDomainVerdict(verdict) {
    switch (String(verdict || "").toLowerCase()) {
      case "healthy": return { label: t("activity.domainDiagVerdictHealthy"), tone: "success" };
      case "sni_blocked": return { label: t("activity.domainDiagVerdictSniBlocked"), tone: "warn" };
      case "tcp_unreachable": return { label: t("activity.domainDiagVerdictTcpUnreachable"), tone: "danger" };
      case "dns_failed": return { label: t("activity.domainDiagVerdictDnsFailed"), tone: "danger" };
      case "http_error": return { label: t("activity.domainDiagVerdictHttpError"), tone: "warn" };
      case "no_candidate": return { label: t("activity.domainDiagVerdictNoCandidate"), tone: "warn" };
      default: return { label: String(verdict || "—"), tone: "neutral" };
    }
  }

  function domainRecommendedActionMeta(action) {
    switch (String(action || "").toLowerCase()) {
      case "use_passthrough": return { id: "use_passthrough", label: t("activity.domainActionUsePassthrough"), cls: "nh-btn-primary" };
      case "use_fragment": return { id: "use_fragment", label: t("activity.domainActionUseFragment"), cls: "nh-btn-primary" };
      case "enable_sni_guard": return { id: "enable_sni_guard", label: t("activity.domainActionEnableSniGuard"), cls: "nh-btn-primary" };
      case "refresh_cdn_pool": return { id: "refresh_cdn_pool", label: t("activity.domainActionRefreshCdn"), cls: "nh-btn-secondary" };
      case "check_network": return { id: "check_network", label: t("activity.domainActionCheckNetwork"), cls: "nh-btn-secondary" };
      default: return null;
    }
  }

  function getDoctorQuickFix(item, snap) {
    if (!item || item.status === "ok") return null;
    const id = String(item.id || "").toLowerCase();
    if (id === "ca-files") {
      return { action: "ca-init", label: t("proxy.certInit"), cls: "nh-btn-secondary" };
    }
    if (id === "ca-trust") {
      return { action: "ca-install", label: t("proxy.certInstall"), cls: "nh-btn-primary" };
    }
    if (id === "proxy-state") {
      if (snap?.proxy?.restartRequired || /restart/i.test(String(item.detail || ""))) {
        return { action: "proxy-restart", label: t("proxy.restartNow"), cls: "nh-btn-secondary" };
      }
      if (!snap?.proxy?.running) {
        return { action: "proxy-start", label: t("settings.schedStart"), cls: "nh-btn-primary" };
      }
      return null;
    }
    if (id === "redirect") {
      return { action: "redirect-install", label: t("proxy.redirectInstall"), cls: "nh-btn-secondary" };
    }
    return null;
  }

  function renderDiagnosticsTab(snap) {
    const results = asArray(snap.lastResults);
    const health = state.healthReport;
    const healthItems = asArray(health?.items);
    const doctor = state.doctorReport;
    const doctorItems = asArray(doctor?.items);
    const resolvers = asArray(state.resolverBench);
    const dnsRes = state.dnsResolveResult;
    const domainRep = state.diagTestResult;
    const domainVerdict = domainRep ? formatDomainVerdict(domainRep.verdict) : null;
    const domainAction = domainRep ? domainRecommendedActionMeta(domainRep.recommendedAction) : null;
    const upstreamEntries = state.proxyUpstreams && typeof state.proxyUpstreams === "object"
      ? Object.entries(state.proxyUpstreams).sort((a, b) => a[0].localeCompare(b[0]))
      : [];
    const sniEntries = asArray(state.proxySniCache);
    const proxyDiagLoaded = state.proxyUpstreams !== null || state.proxySniCache !== null;
    const hasActiveJob = Boolean(snap.activeJob && (snap.activeJob.status === "running" || snap.activeJob.status === "queued" || snap.activeJob.status === "canceling"));

    return `
      <div class="nh-tab-panel nh-stack">
        <!-- Action Bar -->
        <div class="nh-card nh-card-pad-sm nh-flex-between">
          <div class="nh-flex-row">
            <button type="button" class="nh-btn nh-btn-primary nh-btn-sm" id="btnDiagProbe" ${hasActiveJob ? "disabled" : ""}>${icon("play", "", 13)}<span>${esc(t("common.probe"))}</span></button>
            <button type="button" class="nh-btn nh-btn-secondary nh-btn-sm" id="btnDiagHealth" ${hasActiveJob ? "disabled" : ""}>${icon("heartPulse", "", 13)}<span>${esc(t("activity.healthCheck"))}</span></button>
            <button type="button" class="nh-btn nh-btn-secondary nh-btn-sm" id="btnDiagDoctor">${icon("stethoscope", "", 13)}<span>${esc(t("activity.runCheckup"))}</span></button>
            <button type="button" class="nh-btn nh-btn-secondary nh-btn-sm" id="btnDiagFlushDns">${icon("refresh", "", 13)}<span>${esc(t("activity.flushDns"))}</span></button>
            <button type="button" class="nh-btn nh-btn-ghost nh-btn-sm" id="btnDiagMetrics">${icon("terminal", "", 13)}<span>${esc(t("activity.metrics"))}</span></button>
          </div>
          <div class="nh-flex-row" style="gap:14px;font-size:12px;color:var(--text-secondary)">
            <div class="nh-flex-row" style="gap:6px">
              <span>${esc(t("activity.freshProbe"))}</span>
              <button type="button" role="switch" id="swDiagFresh" class="nh-switch" aria-checked="${state.diagFreshProbe ? "true" : "false"}" aria-label="${esc(t("activity.freshProbe"))}"><span class="nh-switch-thumb"></span></button>
            </div>
            <div class="nh-flex-row" style="gap:6px">
              <span>${esc(t("activity.speedTest"))}</span>
              <button type="button" role="switch" id="swDiagSpeed" class="nh-switch" aria-checked="${state.diagSpeedTest ? "true" : "false"}" aria-label="${esc(t("activity.speedTest"))}"><span class="nh-switch-thumb"></span></button>
            </div>
          </div>
        </div>

        <!-- Test a Domain (Interactive Single-Domain Diagnostics) -->
        <div class="nh-card nh-card-pad-sm nh-stack-sm" id="diagDomainCard">
          <div>
            <h2 class="nh-card-title">${esc(t("activity.domainDiagTitle"))}</h2>
            <p style="font-size:12px;color:var(--text-secondary);margin-top:2px">${esc(t("activity.domainDiagDesc"))}</p>
          </div>
          <div class="nh-flex-row">
            <input id="diagDomainInput" class="nh-input nh-input-sm mono" style="flex:1;min-width:200px" value="${esc(state.diagTestDomain)}" placeholder="${esc(t("activity.domainDiagPlaceholder"))}" aria-label="${esc(t("activity.domainDiagPlaceholder"))}" ${state.diagTestLoading ? "disabled" : ""} />
            <div class="nh-flex-row" style="gap:6px;font-size:12px;color:var(--text-secondary)">
              <span>${esc(t("activity.domainDiagFresh"))}</span>
              <button type="button" role="switch" id="swDiagDomainFresh" class="nh-switch" aria-checked="${state.diagTestFresh ? "true" : "false"}" aria-label="${esc(t("activity.domainDiagFresh"))}" ${state.diagTestLoading ? "disabled" : ""}><span class="nh-switch-thumb"></span></button>
            </div>
            <button type="button" class="nh-btn nh-btn-primary nh-btn-sm" id="btnDiagDomainRun" ${state.diagTestLoading ? "disabled" : ""}>
              ${icon(state.diagTestLoading ? "loader" : "stethoscope", state.diagTestLoading ? "nh-spin" : "", 13)}
              <span>${esc(state.diagTestLoading ? t("activity.domainDiagRunning") : t("activity.domainDiagRun"))}</span>
            </button>
          </div>
          ${state.diagTestError ? `<div class="nh-alert nh-alert-danger" id="diagDomainError" role="alert">${icon("alert", "", 14)}<span>${esc(state.diagTestError)}</span></div>` : ""}
          ${domainRep ? `
            <div class="nh-card-subtle nh-divider-box select-text nh-stack-sm" id="diagDomainOutput" style="padding:12px;font-size:12px">
              <div class="nh-flex-between">
                <div class="nh-flex-row" style="gap:8px">
                  <span class="mono" style="font-weight:600;font-size:13px">${esc(domainRep.domain || "")}</span>
                  <span class="nh-badge nh-badge-${domainVerdict.tone}"><span class="nh-dot"></span>${esc(domainVerdict.label)}</span>
                  ${domainRep.httpStatus ? `<span class="nh-badge nh-badge-neutral mono">HTTP ${esc(domainRep.httpStatus)}</span>` : ""}
                  <span class="nh-badge nh-badge-neutral tabular-nums">${esc(Number(domainRep.durationMs || 0))} ms</span>
                </div>
                ${domainAction ? `
                  <button type="button" class="nh-btn ${domainAction.cls} nh-btn-xs" id="btnDiagRecommendedAction" data-diag-action="${esc(domainAction.id)}">
                    ${icon("zap", "", 12)}
                    <span>${esc(domainAction.label)}</span>
                  </button>
                ` : ""}
              </div>
              <div class="nh-flex-row" style="gap:12px;font-size:11.5px;color:var(--text-secondary)">
                ${domainRep.matchedRuleName || domainRep.matchedRuleId ? `<span><strong>${esc(t("activity.domainDiagMatchedRule"))}:</strong> ${esc(domainRep.matchedRuleName || domainRep.matchedRuleId)}</span>` : ""}
                <span><strong>${esc(t("activity.domainDiagEffective"))}:</strong> <span class="mono">${esc(domainRep.effectiveMode || "—")} / ${esc(domainRep.effectiveSniMode || "—")}</span></span>
                ${domainRep.selectedIp ? `<span><strong>${esc(t("activity.domainDiagSelected"))}:</strong> <span class="mono">${esc(domainRep.selectedIp)}</span>${typeof domainRep.tcpLatencyMs === "number" && domainRep.tcpLatencyMs > 0 ? ` (${esc(fmtMs(domainRep.tcpLatencyMs))})` : ""}</span>` : ""}
              </div>
              ${asArray(domainRep.resolvedIps).length > 0 ? `
                <div class="nh-flex-row" style="gap:6px;font-size:11.5px">
                  <span style="color:var(--muted)">${esc(t("activity.domainDiagResolved"))}:</span>
                  ${asArray(domainRep.resolvedIps).map((ip) => `<span class="nh-chip mono" style="font-size:11px;padding:1px 7px">${esc(ip)}</span>`).join("")}
                </div>
              ` : ""}
              ${asArray(domainRep.strategies).length > 0 ? `
                <div class="nh-flex-row" style="gap:6px;font-size:11.5px">
                  <span style="color:var(--muted)">${esc(t("activity.domainDiagStrategies"))}:</span>
                  ${asArray(domainRep.strategies).map((st) => {
                    const detail = st.ok ? (typeof st.latencyMs === "number" && st.latencyMs > 0 ? ` ${fmtMs(st.latencyMs)}` : "") : (st.errorKind ? ` (${st.errorKind})` : "");
                    const titleAttr = !st.ok && st.error ? ` title="${esc(st.error)}"` : "";
                    return `<span class="nh-badge ${st.ok ? "nh-badge-success" : "nh-badge-danger"} mono"${titleAttr}>${esc(st.strategy)}${esc(detail)}</span>`;
                  }).join("")}
                </div>
              ` : ""}
              ${domainRep.summary ? `<div style="color:var(--text-secondary);line-height:1.45">${esc(domainRep.summary)}</div>` : ""}
            </div>
          ` : ""}
        </div>

        <!-- Latest Probe Results -->
        <div class="nh-card nh-card-clip">
          <div class="nh-card-head">
            <h2 class="nh-card-title">${esc(t("activity.probeResults"))}</h2>
            ${health ? `<span class="nh-badge ${health.unhealthy === 0 ? "nh-badge-success" : "nh-badge-warn"}"><span class="nh-dot"></span>${esc(t("activity.healthOkCount", { healthy: health.healthy || 0, total: health.total || 0 }))}</span>` : ""}
          </div>
          ${results.length === 0
            ? `<div class="nh-empty"><div class="nh-empty-icon">${icon("activity", "", 22)}</div><p class="nh-empty-msg">${esc(t("activity.noProbeResults"))}</p></div>`
            : `<div class="nh-table-wrap select-text">
                <table class="nh-table">
                  <thead>
                    <tr>
                      <th>${esc(t("activity.colRule"))}</th>
                      <th>${esc(t("activity.colIp"))}</th>
                      <th class="ta-right">${esc(t("activity.colLatency"))}</th>
                      <th class="ta-right">${esc(t("activity.colJitter"))}</th>
                      <th class="ta-right">${esc(t("activity.colSpeed"))}</th>
                      <th class="ta-right">${esc(t("activity.colStatus"))}</th>
                    </tr>
                  </thead>
                  <tbody>
                    ${results.map((r) => `
                      <tr>
                        <td>
                          <div style="font-weight:500">${esc(r.ruleName || r.ruleId)}</div>
                          ${r.reason ? `<div style="font-size:11px;color:var(--text-secondary);margin-top:2px;word-break:break-word">${esc(r.reason)}</div>` : ""}
                          ${(r.sniBlocked || r.cloudflareActive || r.reused || r.selectedIpv6 || asArray(r.cdnProviders).length > 0) ? `
                            <div class="nh-flex-row" style="margin-top:4px;gap:4px">
                              ${r.sniBlocked ? `<span class="nh-badge nh-badge-warn">${esc(t("activity.badgeSniBlocked"))}</span>` : ""}
                              ${r.cloudflareActive ? `<span class="nh-badge nh-badge-primary">${esc(t("activity.badgeCloudflare"))}</span>` : ""}
                              ${r.reused ? `<span class="nh-badge nh-badge-neutral">${esc(t("activity.statusReused"))}</span>` : ""}
                              ${r.selectedIpv6 ? `<span class="nh-badge nh-badge-neutral">IPv6</span>` : ""}
                              ${asArray(r.cdnProviders).map((prov) => `<span class="nh-badge nh-badge-neutral">${esc(prov)}</span>`).join("")}
                            </div>
                          ` : ""}
                        </td>
                        <td class="mono" style="font-size:12px;color:var(--text-secondary)">
                          <div>${esc(r.selectedIp || "—")}</div>
                          ${r.selectedIpv6 ? `<div style="font-size:11px;color:var(--muted)">${esc(r.selectedIpv6)}</div>` : ""}
                        </td>
                        <td class="ta-right mono tabular-nums">${esc(fmtMs(r.bestLatencyMs))}</td>
                        <td class="ta-right mono tabular-nums" style="color:var(--text-secondary)">${esc(fmtMs(r.jitterMs))}</td>
                        <td class="ta-right mono tabular-nums" style="color:var(--text-secondary)">${esc(fmtSpeed(r.speedKBps))}</td>
                        <td class="ta-right"><span class="nh-badge nh-badge-${statusTone(r.status, r.sniRescued)}">${esc(r.sniRescued ? t("home.modeSni") : formatStatusLabel(r.status))}</span></td>
                      </tr>
                    `).join("")}
                  </tbody>
                </table>
              </div>`}
        </div>

        <!-- Health Check Details -->
        ${health && healthItems.length > 0 ? `
          <div class="nh-card nh-card-clip">
            <div class="nh-card-head">
              <h2 class="nh-card-title">${esc(t("activity.healthItemsTitle"))}</h2>
              <span class="tabular-nums" style="font-size:11.5px;color:var(--muted)">${esc(formatShortTime(health.checkedAt))}</span>
            </div>
            <div class="nh-table-wrap select-text">
              <table class="nh-table">
                <thead>
                  <tr>
                    <th>${esc(t("activity.colDomain"))}</th>
                    <th>${esc(t("activity.colIp"))}</th>
                    <th>TCP / TLS</th>
                    <th class="ta-right">${esc(t("activity.colLatency"))}</th>
                    <th class="ta-right">${esc(t("activity.colStatus"))}</th>
                  </tr>
                </thead>
                <tbody>
                  ${healthItems.map((it) => `
                    <tr>
                      <td class="mono">
                        <div>${esc(it.domain)}</div>
                        ${it.error ? `<div style="font-size:11px;color:var(--danger);word-break:break-word">${esc(it.error)}</div>` : ""}
                      </td>
                      <td class="mono" style="color:var(--text-secondary)">${esc(it.ip)}:${esc(it.port || 443)}</td>
                      <td>
                        <div class="nh-flex-row" style="gap:4px">
                          <span class="nh-badge ${it.tcpReachable ? "nh-badge-success" : "nh-badge-danger"}">TCP</span>
                          ${typeof it.tlsValid === "boolean" ? `<span class="nh-badge ${it.tlsValid ? "nh-badge-success" : "nh-badge-warn"}">TLS</span>` : ""}
                          ${it.loopbackOnly ? `<span class="nh-badge nh-badge-neutral">Loopback</span>` : ""}
                        </div>
                      </td>
                      <td class="ta-right mono tabular-nums" style="color:var(--text-secondary)">${esc(fmtMs(it.latencyMs))}</td>
                      <td class="ta-right"><span class="nh-badge ${it.healthy ? "nh-badge-success" : "nh-badge-danger"}">${esc(it.healthy ? t("activity.statusOk") : t("activity.statusFail"))}</span></td>
                    </tr>
                  `).join("")}
                </tbody>
              </table>
            </div>
          </div>
        ` : ""}

        <!-- Checkup + Upstream DNS Grid -->
        <div class="nh-grid-2">
          <div class="nh-card nh-card-clip">
            <div class="nh-card-head">
              <h2 class="nh-card-title">${esc(t("activity.checkupTitle"))}</h2>
              ${doctor ? `
                <div class="nh-flex-row" style="gap:6px">
                  ${doctor.problems > 0 ? `<span class="nh-badge nh-badge-danger">${esc(t("activity.checkupProblems", { count: doctor.problems }))}</span>` : ""}
                  ${doctor.warnings > 0 ? `<span class="nh-badge nh-badge-warn">${esc(t("activity.checkupWarnings", { count: doctor.warnings }))}</span>` : ""}
                  ${doctor.problems === 0 && doctor.warnings === 0 ? `<span class="nh-badge nh-badge-success">${esc(t("activity.statusOk"))}</span>` : ""}
                </div>
              ` : ""}
            </div>
            ${!doctor || doctorItems.length === 0
              ? `<div class="nh-empty"><p class="nh-empty-msg">${esc(t("activity.noCheckup"))}</p></div>`
              : `<div class="nh-list select-text">
                  ${doctorItems.map((it) => {
                    const fix = getDoctorQuickFix(it, snap);
                    return `
                      <div class="nh-list-row" style="align-items:flex-start">
                        <div style="min-width:0;flex:1">
                          <div style="font-size:12.5px;font-weight:500">${esc(it.name)}</div>
                          <div style="font-size:11.5px;color:var(--text-secondary);margin-top:2px;word-break:break-word">${esc(it.detail)}</div>
                          ${it.hint ? `<div style="font-size:11px;color:var(--primary-text);margin-top:4px;word-break:break-word">${esc(t("activity.hintPrefix"))}: ${esc(it.hint)}</div>` : ""}
                        </div>
                        <div class="nh-flex-row" style="gap:6px;flex-shrink:0">
                          ${fix ? `<button type="button" class="nh-btn ${fix.cls} nh-btn-xs" data-doctor-fix="${esc(fix.action)}">${esc(fix.label)}</button>` : ""}
                          <span class="nh-badge nh-badge-${it.status === "ok" ? "success" : (it.status === "warn" ? "warn" : (it.status === "fail" ? "danger" : "neutral"))}">${esc(formatStatusLabel(it.status))}</span>
                        </div>
                      </div>
                    `;
                  }).join("")}
                </div>`}
          </div>

          <div class="nh-card nh-card-clip">
            <div class="nh-card-head" style="flex-direction:column;align-items:stretch">
              <h2 class="nh-card-title">${esc(t("activity.dnsTitle"))}</h2>
              <div class="nh-flex-row">
                <input id="diagDnsDomain" class="nh-input nh-input-sm" style="flex:1;min-width:0" value="${esc(state.diagDnsDomain)}" placeholder="${esc(t("activity.dnsDomainPlaceholder"))}" aria-label="${esc(t("activity.dnsDomainPlaceholder"))}" />
                <button type="button" class="nh-btn nh-btn-secondary nh-btn-sm" id="btnDiagTestDns" ${hasActiveJob ? "disabled" : ""}>${icon("globe", "", 13)}<span>${esc(t("activity.testDns"))}</span></button>
              </div>
            </div>
            ${resolvers.length === 0
              ? `<div class="nh-empty"><p class="nh-empty-msg">${esc(t("activity.noDns"))}</p></div>`
              : `<div class="nh-list select-text">
                  ${resolvers.map((node) => `
                    <div class="nh-list-row" style="align-items:flex-start">
                      <div style="min-width:0;flex:1">
                        <div class="nh-flex-row" style="gap:6px">
                          <span class="truncate" style="font-size:12.5px;font-weight:500">${esc(node.name)}</span>
                          ${node.type ? `<span class="nh-badge nh-badge-neutral" style="text-transform:uppercase;font-size:10px">${esc(node.type)}</span>` : ""}
                        </div>
                        <div class="mono truncate" style="font-size:11px;color:var(--muted)">${esc(node.address)}</div>
                        ${asArray(node.ips).length > 0 ? `<div class="mono" style="font-size:11px;color:var(--text-secondary);margin-top:2px;word-break:break-all">${esc(asArray(node.ips).join(", "))}</div>` : ""}
                        ${node.error ? `<div style="font-size:11px;color:var(--danger);margin-top:2px;word-break:break-word">${esc(node.error)}</div>` : ""}
                      </div>
                      <span class="mono tabular-nums" style="font-size:12px;color:var(--text-secondary);white-space:nowrap">${esc(node.success ? fmtMs(node.latencyMs) : t("activity.statusFail"))}</span>
                    </div>
                  `).join("")}
                </div>`}
          </div>
        </div>

        <!-- DNS Lookup -->
        <div class="nh-card nh-card-pad-sm nh-stack-sm">
          <div class="nh-flex-between">
            <h2 class="nh-card-title">${esc(t("activity.dnsResolveTitle"))}</h2>
            <button type="button" class="nh-btn nh-btn-ghost nh-btn-sm" id="btnDiagClearDnsCache">${icon("eraser", "", 13)}<span>${esc(t("activity.clearDnsCache"))}</span></button>
          </div>
          <div class="nh-flex-row">
            <input id="diagResolveDomain" class="nh-input nh-input-sm mono" style="flex:1;min-width:200px" value="${esc(state.diagResolveDomain)}" placeholder="${esc(t("activity.dnsResolvePlaceholder"))}" aria-label="${esc(t("activity.dnsResolvePlaceholder"))}" />
            <div class="nh-flex-row" style="gap:6px;font-size:12px;color:var(--text-secondary)">
              <span>${esc(t("activity.dnsResolveFresh"))}</span>
              <button type="button" role="switch" id="swDiagResolveFresh" class="nh-switch" aria-checked="${state.diagResolveFresh ? "true" : "false"}" aria-label="${esc(t("activity.dnsResolveFresh"))}"><span class="nh-switch-thumb"></span></button>
            </div>
            <button type="button" class="nh-btn nh-btn-secondary nh-btn-sm" id="btnDiagResolveDns">${icon("search", "", 13)}<span>${esc(t("activity.dnsResolveBtn"))}</span></button>
          </div>
          ${dnsRes ? `
            <div class="nh-card-subtle nh-divider-box select-text nh-stack-sm" id="dnsResolveOutput" style="padding:12px;font-size:12px">
              <div class="nh-flex-row">
                <span class="mono" style="font-weight:600">${esc(dnsRes.domain || "")}</span>
                <span class="nh-badge nh-badge-neutral tabular-nums">${esc(Number(dnsRes.durationMs || 0))} ms</span>
                ${dnsRes.systemFallback ? `<span class="nh-badge nh-badge-warn">${esc(t("activity.dnsSystemFallback"))}</span>` : ""}
              </div>
              <div class="nh-flex-row">
                ${asArray(dnsRes.ips).length === 0
                  ? `<span style="color:var(--muted)">${esc(t("activity.dnsNoIps"))}</span>`
                  : asArray(dnsRes.ips).map((ip) => `<span class="nh-chip mono" style="font-size:11.5px;padding:2px 8px">${esc(ip)}</span>`).join("")}
              </div>
            </div>
          ` : ""}
        </div>

        <!-- Proxy Upstreams & SNI Cache -->
        <div class="nh-card nh-card-clip">
          <div class="nh-card-head">
            <h2 class="nh-card-title">${esc(t("activity.proxyDiagTitle"))}</h2>
            <button type="button" class="nh-btn nh-btn-secondary nh-btn-sm" id="btnDiagProxyRefresh">${icon("refresh", "", 13)}<span>${esc(t("common.refresh"))}</span></button>
          </div>
          ${!proxyDiagLoaded
            ? `<div class="nh-empty"><p class="nh-empty-msg">${esc(t("activity.proxyDiagEmpty"))}</p></div>`
            : `<div class="nh-grid-2 select-text" style="gap:0">
                <div style="padding:16px" class="nh-stack-sm nh-split-pane-first">
                  <div style="font-size:11.5px;font-weight:600;color:var(--text-secondary)">${esc(t("activity.proxyUpstreamsTitle"))} (${upstreamEntries.length})</div>
                  ${upstreamEntries.length === 0
                    ? `<p style="font-size:12px;color:var(--muted)">${esc(t("activity.noneRecorded"))}</p>`
                    : `<div class="nh-divider-box" style="max-height:200px;overflow-y:auto;font-size:11.5px">
                        ${upstreamEntries.map(([host, ips]) => `
                          <div class="nh-list-row" style="padding:6px 10px">
                            <span class="mono truncate">${esc(host)}</span>
                            <span class="mono" style="color:var(--text-secondary);word-break:break-all">${esc(asArray(ips).join(", "))}</span>
                          </div>
                        `).join("")}
                      </div>`}
                </div>
                <div style="padding:16px" class="nh-stack-sm">
                  <div style="font-size:11.5px;font-weight:600;color:var(--text-secondary)">${esc(t("activity.proxySniCacheTitle"))} (${sniEntries.length})</div>
                  ${sniEntries.length === 0
                    ? `<p style="font-size:12px;color:var(--muted)">${esc(t("activity.noneRecorded"))}</p>`
                    : `<div class="nh-divider-box" style="max-height:200px;overflow-y:auto;font-size:11.5px">
                        ${sniEntries.map((entry) => `
                          <div class="nh-list-row" style="padding:6px 10px">
                            <span class="mono truncate">${esc(entry.host)}</span>
                            <div class="nh-flex-row" style="gap:6px">
                              <span class="nh-badge nh-badge-primary">${esc(entry.mode)}</span>
                              ${formatShortTime(entry.expiresAt) !== "—" ? `<span class="tabular-nums" style="font-size:10.5px;color:var(--muted)">${esc(formatShortTime(entry.expiresAt))}</span>` : ""}
                            </div>
                          </div>
                        `).join("")}
                      </div>`}
                </div>
              </div>`}
        </div>

        <!-- Maintenance & Recovery -->
        <div class="nh-card nh-card-pad-sm nh-flex-between">
          <h2 class="nh-card-title">${esc(t("activity.maintenanceTitle"))}</h2>
          <div class="nh-flex-row">
            <button type="button" class="nh-btn nh-btn-ghost nh-btn-sm" id="btnDiagBundle">${icon("fileText", "", 13)}<span>${esc(t("activity.exportSupportBundle"))}</span></button>
            <button type="button" class="nh-btn nh-btn-secondary nh-btn-sm" id="btnDiagRestoreInitial">${icon("rotate", "", 13)}<span>${esc(t("activity.restoreInitialHosts"))}</span></button>
            <button type="button" class="nh-btn nh-btn-danger nh-btn-sm" id="btnDiagResetState">${icon("trash", "", 13)}<span>${esc(t("activity.resetState"))}</span></button>
          </div>
        </div>
      </div>
    `;
  }

  function renderLogsTab(snap) {
    const logging = snap.logging || {};
    const logEntry = ensureFormDraft("logging", snap);
    const logForm = (logEntry.dirty && logEntry.draftValues) ? logEntry.draftValues : logEntry.baseValues;
    const curLevel = logForm.logLevel;
    const fileEnabled = Boolean(logForm.logFileEnabled);
    const logConflictMsg = formatConflictMessage("logging", logEntry.conflict);

    const baseLogs = getMatchedBaseLogs();
    const counts = countLogLevels(baseLogs);
    const filtered = getFilteredLogs();
    const components = collectLogComponents(snap, state.logsList);

    const verbosityOpts = [
      { id: "error", label: t("activity.levelError") },
      { id: "warn", label: t("activity.levelWarn") },
      { id: "info", label: t("activity.levelInfo") },
      { id: "debug", label: t("activity.levelDebug") },
    ];
    const filterPills = [
      { id: "all", label: t("activity.levelAll") },
      { id: "error", label: t("activity.levelError") },
      { id: "warn", label: t("activity.levelWarn") },
      { id: "info", label: t("activity.levelInfo") },
      { id: "debug", label: t("activity.levelDebug") },
    ];

    return `
      <div class="nh-tab-panel nh-stack">
        <!-- Verbosity, Persistence & Buffer Metadata -->
        <div class="nh-card nh-card-pad-sm nh-stack-sm">
          <div class="nh-flex-between">
            <div class="nh-flex-row" style="gap:14px">
              <div class="nh-flex-row" style="gap:8px">
                <span style="font-size:12px;font-weight:500;color:var(--text-secondary)">${esc(t("activity.logsVerbosity"))}</span>
                <div class="nh-segmented" id="logVerbosityGroup" role="tablist" aria-label="${esc(t("activity.logsVerbosity"))}">
                  ${verbosityOpts.map((opt) => `
                    <button type="button" class="nh-seg-btn" role="tab" data-log-verbosity="${opt.id}" aria-selected="${curLevel === opt.id ? "true" : "false"}">${esc(opt.label)}</button>
                  `).join("")}
                </div>
              </div>
              <div class="nh-flex-row" style="gap:8px">
                <span style="font-size:12px;font-weight:500;color:var(--text-secondary)">${esc(t("activity.logsPersist"))}</span>
                <button type="button" role="switch" id="chkLogFile" class="nh-switch" aria-checked="${fileEnabled ? "true" : "false"}" aria-label="${esc(t("activity.logsPersist"))}"><span class="nh-switch-thumb"></span></button>
              </div>
            </div>
            <button type="button" class="nh-btn nh-btn-ghost nh-btn-sm" id="btnLogsDownloadCore">${icon("download", "", 13)}<span>${esc(t("activity.logsDownloadFile"))}</span></button>
          </div>

          <div id="logConflictRow" class="nh-alert nh-alert-warn nh-flex-between ${logConflictMsg ? "" : "hidden"}" role="alert">
            <span id="logConflictBanner">${esc(logConflictMsg)}</span>
            <button type="button" class="nh-btn nh-btn-primary nh-btn-xs ${logConflictMsg ? "" : "hidden"}" id="btnLogConflictApply">${esc(t("settings.conflictApplyBtn"))}</button>
          </div>

          <div class="nh-flex-row select-text" style="padding-top:10px;border-top:1px solid var(--divider);font-size:11.5px;color:var(--text-secondary)">
            ${!logging.fileEnabled
              ? `<span class="nh-badge nh-badge-neutral">${esc(t("activity.logsFileOff"))}</span>`
              : (logging.filePath
                ? `<span class="nh-chip mono truncate" title="${esc(logging.filePath)}" style="font-size:11px;padding:2px 8px;max-width:360px">${esc(logging.filePath)}</span><span class="nh-badge nh-badge-neutral tabular-nums">${esc(fmtBytes(logging.fileSize || 0))}</span>`
                : "")}
            ${typeof logging.ringCap === "number" && logging.ringCap > 0 ? `<span class="nh-badge nh-badge-neutral tabular-nums">${esc(t("activity.logsBufferStats", { count: logging.ringCount || state.logsList.length, cap: logging.ringCap }))}</span>` : ""}
            ${typeof logging.totalLogged === "number" ? `<span class="nh-badge nh-badge-neutral tabular-nums">${esc(t("activity.logsTotalLogged", { total: logging.totalLogged }))}</span>` : ""}
            ${logging.lastError ? `<span class="nh-badge nh-badge-warn" role="alert">${icon("alert", "", 12)}<span>${esc(logging.lastError)}</span></span>` : ""}
          </div>
        </div>

        <!-- Filter & Action Toolbar -->
        <div class="nh-flex-between">
          <div class="nh-flex-row">
            <div class="nh-flex-row" style="gap:4px">
              ${filterPills.map((opt) => `
                <button type="button" class="nh-filter-pill" data-log-level-filter="${opt.id}" aria-pressed="${state.logFilterLevel === opt.id ? "true" : "false"}">
                  <span>${esc(opt.label)}</span>
                  <span class="nh-filter-pill-count tabular-nums" id="logCount_${opt.id}">${counts[opt.id]}</span>
                </button>
              `).join("")}
            </div>
            <select id="logFilterComponent" class="nh-select nh-select-surface nh-input-sm" aria-label="${esc(t("activity.logsComponentFilter"))}">
              <option value="" ${state.logFilterComponent === "" ? "selected" : ""}>${esc(t("activity.logsAllComponents"))}</option>
              ${components.map((c) => `<option value="${esc(c)}" ${state.logFilterComponent === c ? "selected" : ""}>${esc(c)}</option>`).join("")}
            </select>
            <div class="nh-search-wrap" style="width:210px">
              <span class="nh-search-icon">${icon("search", "", 13)}</span>
              <input id="logFilterSearch" class="nh-input nh-input-surface nh-input-sm nh-search-input" value="${esc(state.logFilterSearch)}" placeholder="${esc(t("common.search"))}" aria-label="${esc(t("common.search"))}" />
            </div>
          </div>

          <div class="nh-flex-row">
            <div class="nh-flex-row" style="gap:6px;font-size:12px;color:var(--text-secondary)">
              <span>${esc(t("activity.logsAutoScroll"))}</span>
              <button type="button" role="switch" id="swLogAutoScroll" class="nh-switch" aria-checked="${state.logAutoScroll ? "true" : "false"}" aria-label="${esc(t("activity.logsAutoScroll"))}"><span class="nh-switch-thumb"></span></button>
            </div>
            <button type="button" class="nh-btn nh-btn-ghost nh-btn-sm" id="btnLogsCopy">${icon("copy", "", 13)}<span>${esc(t("common.copy"))}</span></button>
            <button type="button" class="nh-btn nh-btn-ghost nh-btn-sm" id="btnLogsExportFiltered">${icon("download", "", 13)}<span>${esc(t("activity.logsExportFiltered"))}</span></button>
            <button type="button" class="nh-btn nh-btn-ghost nh-btn-sm" id="btnLogsRefresh">${icon("refresh", "", 13)}<span>${esc(t("common.refresh"))}</span></button>
            <button type="button" class="nh-btn nh-btn-ghost nh-btn-sm" id="btnLogsClear">${icon("trash", "", 13)}<span>${esc(t("activity.logsClear"))}</span></button>
          </div>
        </div>

        <!-- Dark Monospace Console -->
        <div class="nh-card nh-card-clip nh-console-wrap">
          <div class="nh-console" id="logBoxOutput" data-testid="logs-console">
            ${filtered.length === 0
              ? `<div style="padding:28px 16px;text-align:center;color:#94a3b8">${esc(t("activity.logsEmpty"))}</div>`
              : filtered.map(renderLogEntryHTML).join("")}
          </div>
          <div class="nh-scroll-resume ${state.logScrollPaused && filtered.length > 0 ? "" : "hidden"}" id="logScrollResumeWrap">
            <button type="button" class="nh-btn nh-btn-primary nh-btn-sm" id="btnResumeAutoScroll">${icon("arrowDown", "", 13)}<span>${esc(t("activity.logsResumeAutoScroll"))}</span></button>
          </div>
        </div>
      </div>
    `;
  }

  function buildAuditTableHtml() {
    const q = String(state.auditQuery || "").trim().toLowerCase();
    const filtered = asArray(state.auditList).filter((e) => {
      if (state.auditOutcome !== "all" && String(e.outcome || "").toLowerCase() !== state.auditOutcome) return false;
      if (!q) return true;
      return String(e.action || "").toLowerCase().includes(q) ||
        String(e.actor || "").toLowerCase().includes(q) ||
        String(e.detail || "").toLowerCase().includes(q);
    });
    if (filtered.length === 0) {
      return `<div class="nh-empty"><div class="nh-empty-icon">${icon("shieldAlert", "", 22)}</div><p class="nh-empty-msg">${esc(t("activity.auditEmpty"))}</p></div>`;
    }
    return `
      <div class="nh-table-wrap select-text">
        <table class="nh-table">
          <thead>
            <tr>
              <th>${esc(t("activity.colTime"))}</th>
              <th>${esc(t("activity.colAction"))}</th>
              <th>${esc(t("activity.colActor"))}</th>
              <th>${esc(t("activity.colDetail"))}</th>
              <th class="ta-right">${esc(t("activity.colOutcome"))}</th>
            </tr>
          </thead>
          <tbody>
            ${filtered.map((entry) => `
              <tr>
                <td class="tabular-nums" style="font-size:11.5px;color:var(--muted);white-space:nowrap">${esc(formatShortTime(entry.timestamp))}</td>
                <td class="mono" style="white-space:nowrap">${esc(entry.action)}</td>
                <td style="color:var(--text-secondary);white-space:nowrap">${esc(entry.actor)}</td>
                <td style="color:var(--text-secondary);word-break:break-word">${esc(entry.detail || "—")}</td>
                <td class="ta-right"><span class="nh-badge ${entry.outcome === "ok" ? "nh-badge-success" : "nh-badge-danger"}">${esc(entry.outcome === "ok" ? t("activity.statusOk") : t("activity.statusFail"))}</span></td>
              </tr>
            `).join("")}
          </tbody>
        </table>
      </div>
    `;
  }

  function renderAuditTab() {
    return `
      <div class="nh-tab-panel nh-stack">
        <div class="nh-flex-between">
          <div class="nh-flex-row">
            <div class="nh-segmented" role="tablist" aria-label="${esc(t("activity.tabAudit"))}">
              <button type="button" class="nh-seg-btn" role="tab" data-audit-outcome="all" aria-selected="${state.auditOutcome === "all" ? "true" : "false"}">${esc(t("activity.levelAll"))}</button>
              <button type="button" class="nh-seg-btn" role="tab" data-audit-outcome="ok" aria-selected="${state.auditOutcome === "ok" ? "true" : "false"}">${esc(t("activity.statusOk"))}</button>
              <button type="button" class="nh-seg-btn" role="tab" data-audit-outcome="error" aria-selected="${state.auditOutcome === "error" ? "true" : "false"}">${esc(t("activity.levelError"))}</button>
            </div>
            <div class="nh-search-wrap" style="width:210px">
              <span class="nh-search-icon">${icon("search", "", 13)}</span>
              <input id="auditSearchInput" class="nh-input nh-input-surface nh-input-sm nh-search-input" value="${esc(state.auditQuery)}" placeholder="${esc(t("common.search"))}" aria-label="${esc(t("common.search"))}" />
            </div>
          </div>
          <div class="nh-flex-row">
            <select id="auditLimitSelect" class="nh-select nh-select-surface nh-input-sm tabular-nums" aria-label="${esc(t("activity.auditLimit"))}">
              ${[50, 200, 500, 1000].map((n) => `<option value="${n}" ${state.auditLimit === n ? "selected" : ""}>${n}</option>`).join("")}
            </select>
            <button type="button" class="nh-btn nh-btn-secondary nh-btn-sm" id="btnAuditRefresh">${icon("refresh", "", 13)}<span>${esc(t("common.refresh"))}</span></button>
          </div>
        </div>

        <div class="nh-card nh-card-clip" id="auditTableHost">${buildAuditTableHtml()}</div>
      </div>
    `;
  }

  function renderJobsTab() {
    const jobs = asArray(state.jobsList);
    const jobTone = (st) => {
      if (st === "completed") return "success";
      if (st === "running" || st === "queued") return "primary";
      if (st === "canceling") return "warn";
      if (st === "failed") return "danger";
      return "neutral";
    };
    return `
      <div class="nh-tab-panel nh-stack">
        <div class="nh-flex-row" style="justify-content:flex-end">
          <button type="button" class="nh-btn nh-btn-secondary nh-btn-sm" id="btnJobsRefresh">${icon("refresh", "", 13)}<span>${esc(t("common.refresh"))}</span></button>
        </div>

        <div class="nh-card nh-card-clip">
          ${jobs.length === 0
            ? `<div class="nh-empty"><div class="nh-empty-icon">${icon("listChecks", "", 22)}</div><p class="nh-empty-msg">${esc(t("activity.jobsEmpty"))}</p></div>`
            : `<div class="nh-table-wrap select-text">
                <table class="nh-table">
                  <thead>
                    <tr>
                      <th>${esc(t("activity.colJobId"))}</th>
                      <th>${esc(t("activity.colKind"))}</th>
                      <th>${esc(t("activity.colStatus"))}</th>
                      <th>${esc(t("activity.colProgress"))}</th>
                      <th>${esc(t("activity.colStarted"))}</th>
                      <th>${esc(t("activity.colCompleted"))}</th>
                      <th class="ta-right"></th>
                    </tr>
                  </thead>
                  <tbody>
                    ${jobs.map((job) => {
                      const active = job.status === "queued" || job.status === "running";
                      const pct = job.total > 0 ? Math.min(100, Math.round(((job.done || 0) / job.total) * 100)) : 0;
                      return `
                        <tr>
                          <td class="mono" style="font-size:11.5px;color:var(--muted)">${esc(job.jobId)}</td>
                          <td class="mono" style="font-weight:600">${esc(job.kind)}</td>
                          <td>
                            <span class="nh-badge nh-badge-${jobTone(job.status)}"><span class="nh-dot ${active ? "nh-pulse-dot" : ""}"></span>${esc(job.status)}</span>
                            ${job.error?.message ? `<div style="font-size:11px;color:var(--danger);margin-top:2px">${esc(job.error.message)}</div>` : ""}
                          </td>
                          <td>
                            ${job.total > 0 ? `
                              <div class="nh-flex-row" style="gap:6px">
                                <div class="nh-progress" style="width:90px"><div class="nh-progress-fill" style="width:${pct}%"></div></div>
                                <span class="mono tabular-nums" style="font-size:11px;color:var(--muted)">${esc(job.done || 0)}/${esc(job.total)}</span>
                              </div>
                            ` : `<span style="color:var(--muted);font-size:11.5px">${esc(job.message || "—")}</span>`}
                          </td>
                          <td class="tabular-nums" style="font-size:11.5px;color:var(--muted);white-space:nowrap">${esc(formatShortTime(job.startedAt))}</td>
                          <td class="tabular-nums" style="font-size:11.5px;color:var(--muted);white-space:nowrap">${esc(formatShortTime(job.completedAt))}</td>
                          <td class="ta-right">
                            ${active ? `<button type="button" class="nh-btn nh-btn-ghost nh-btn-xs" data-cancel-job="${esc(job.jobId)}">${icon("square", "", 11)}<span>${esc(t("home.cancelJob"))}</span></button>` : ""}
                          </td>
                        </tr>
                      `;
                    }).join("")}
                  </tbody>
                </table>
              </div>`}
        </div>
      </div>
    `;
  }

  function renderActivityPageView(root) {
    const snap = state.snapshot;
    if (!snap) return;
    const tab = state.activityTab || "diagnostics";

    let bodyHtml = "";
    if (tab === "diagnostics") bodyHtml = renderDiagnosticsTab(snap);
    else if (tab === "logs") bodyHtml = renderLogsTab(snap);
    else if (tab === "audit") bodyHtml = renderAuditTab();
    else bodyHtml = renderJobsTab();

    root.innerHTML = `
      <div class="nh-page-shell nh-page">
        <header class="nh-page-header">
          <h1 class="nh-page-title">${esc(t("activity.title"))}</h1>
          <div class="nh-page-header-actions">
            <div class="nh-segmented" role="tablist" aria-label="${esc(t("activity.title"))}">
              <button type="button" class="nh-seg-btn" role="tab" data-activity-tab="diagnostics" aria-selected="${tab === "diagnostics" ? "true" : "false"}">${esc(t("activity.tabDiagnostics"))}</button>
              <button type="button" class="nh-seg-btn" role="tab" data-activity-tab="logs" aria-selected="${tab === "logs" ? "true" : "false"}">${esc(t("activity.tabLogs"))}</button>
              <button type="button" class="nh-seg-btn" role="tab" data-activity-tab="audit" aria-selected="${tab === "audit" ? "true" : "false"}">${esc(t("activity.tabAudit"))}</button>
              <button type="button" class="nh-seg-btn" role="tab" data-activity-tab="jobs" aria-selected="${tab === "jobs" ? "true" : "false"}">${esc(t("activity.tabJobs"))}</button>
            </div>
          </div>
        </header>
        ${bodyHtml}
      </div>
    `;

    root.querySelectorAll("[data-activity-tab]").forEach((btn) => {
      btn.onclick = async () => {
        const next = btn.dataset.activityTab;
        if (!next || next === state.activityTab) return;
        state.activityTab = next;
        if (next === "logs") {
          try { if (!state.logsHydrated) await hydrateLogs(); } catch {}
          if (W.connectLogSSE) W.connectLogSSE();
        } else {
          if (W.closeLogSSE) W.closeLogSSE();
          if (next === "audit") {
            try { state.auditList = asArray(await api("GET", `/api/v1/audit?limit=${state.auditLimit}`)); } catch {}
          } else if (next === "jobs") {
            try { state.jobsList = asArray(await api("GET", "/api/v1/jobs")); } catch {}
          }
        }
        if (W.renderView) W.renderView();
      };
    });

    if (tab === "diagnostics") {
      if ($("swDiagFresh")) {
        $("swDiagFresh").onclick = () => {
          state.diagFreshProbe = !state.diagFreshProbe;
          $("swDiagFresh").setAttribute("aria-checked", state.diagFreshProbe ? "true" : "false");
        };
      }
      if ($("swDiagSpeed")) {
        $("swDiagSpeed").onclick = () => {
          state.diagSpeedTest = !state.diagSpeedTest;
          $("swDiagSpeed").setAttribute("aria-checked", state.diagSpeedTest ? "true" : "false");
        };
      }
      if ($("btnDiagProbe")) {
        $("btnDiagProbe").onclick = async () => {
          try {
            await api("POST", "/api/v1/jobs/probe", {
              source: "webui",
              fresh: Boolean(state.diagFreshProbe),
              withSpeed: Boolean(state.diagSpeedTest),
            });
            toast(t("toast.probeStarted"), "info");
          } catch (e) { toast(t("toast.actionFailed", { error: e.message }), true); }
        };
      }
      if ($("btnDiagHealth")) {
        $("btnDiagHealth").onclick = async () => {
          try {
            await api("POST", "/api/v1/jobs/health", { source: "webui" });
            toast(t("toast.healthStarted"), "info");
          } catch (e) { toast(t("toast.actionFailed", { error: e.message }), true); }
        };
      }
      if ($("btnDiagDoctor")) {
        $("btnDiagDoctor").onclick = async () => {
          try {
            state.doctorReport = await api("GET", `/api/v1/doctor?lang=${encodeURIComponent(state.lang)}`);
            if (W.renderView) W.renderView();
          } catch (e) { toast(t("toast.actionFailed", { error: e.message }), true); }
        };
      }
      root.querySelectorAll("[data-doctor-fix]").forEach((btn) => {
        btn.onclick = async () => {
          const action = btn.dataset.doctorFix;
          btn.disabled = true;
          try {
            if (action === "ca-init") {
              await api("POST", "/api/v1/ca/init", {});
              toast(t("toast.caUpdated"));
            } else if (action === "ca-install") {
              await api("POST", "/api/v1/ca/install", {});
              toast(t("toast.caUpdated"));
            } else if (action === "proxy-start") {
              await api("POST", "/api/v1/proxy/start", {});
              toast(t("toast.proxyUpdated"));
            } else if (action === "proxy-restart") {
              await api("POST", "/api/v1/proxy/restart", {});
              toast(t("toast.proxyUpdated"));
            } else if (action === "redirect-install") {
              await api("POST", "/api/v1/redirect/install", {});
              toast(t("toast.redirectUpdated"));
            } else {
              toast(t("activity.doctorFixDone"));
            }
            await loadSnapshot();
            state.doctorReport = await api("GET", `/api/v1/doctor?lang=${encodeURIComponent(state.lang)}`);
            if (W.renderView) W.renderView();
          } catch (e) {
            btn.disabled = false;
            toast(t("toast.actionFailed", { error: e.message }), true);
          }
        };
      });
      if ($("diagDomainInput")) {
        $("diagDomainInput").oninput = () => {
          state.diagTestDomain = $("diagDomainInput").value;
          state.diagTestError = "";
        };
        $("diagDomainInput").onkeydown = (e) => {
          if (e.key === "Enter") $("btnDiagDomainRun")?.onclick?.();
        };
      }
      if ($("swDiagDomainFresh")) {
        $("swDiagDomainFresh").onclick = () => {
          state.diagTestFresh = !state.diagTestFresh;
          $("swDiagDomainFresh").setAttribute("aria-checked", state.diagTestFresh ? "true" : "false");
        };
      }
      if ($("btnDiagDomainRun")) {
        $("btnDiagDomainRun").onclick = async () => {
          const raw = ($("diagDomainInput")?.value || state.diagTestDomain || "").trim();
          const domain = extractHostname(raw);
          if (!domain) return;
          state.diagTestDomain = domain;
          state.diagTestLoading = true;
          state.diagTestError = "";
          if (W.renderView) W.renderView();
          try {
            state.diagTestResult = await api("POST", "/api/v1/diagnostics/domain", {
              domain,
              fresh: Boolean(state.diagTestFresh),
            });
          } catch (e) {
            state.diagTestError = e.message;
            toast(t("toast.actionFailed", { error: e.message }), true);
          } finally {
            state.diagTestLoading = false;
            if (W.renderView) W.renderView();
          }
        };
      }
      if ($("btnDiagRecommendedAction")) {
        $("btnDiagRecommendedAction").onclick = async () => {
          const act = $("btnDiagRecommendedAction").dataset.diagAction;
          if (!act) return;
          const btn = $("btnDiagRecommendedAction");
          btn.disabled = true;
          try {
            if (act === "use_passthrough" || act === "use_fragment") {
              const sniMode = act === "use_passthrough" ? "passthrough" : "fragment";
              await api("PATCH", "/api/v1/config", {
                expectedVersion: state.snapshot?.configVersion,
                proxySniMode: sniMode,
              });
              if (state.snapshot?.proxy?.running) {
                await api("POST", "/api/v1/proxy/restart", {});
              }
              toast(t("toast.sniUpdated"));
              await loadSnapshot();
            } else if (act === "enable_sni_guard") {
              const applySniGuard = async () => {
                await api("PATCH", "/api/v1/config", {
                  expectedVersion: state.snapshot?.configVersion,
                  sniGuard: true,
                });
                toast(t("toast.modeUpdated"));
                await loadSnapshot();
              };
              if (!state.snapshot?.ca?.systemTrusted && !isPassthroughMode(state.snapshot) && W.ensureCaTrustedThen) {
                await W.ensureCaTrustedThen(applySniGuard);
              } else {
                await applySniGuard();
              }
            } else if (act === "refresh_cdn_pool") {
              await api("POST", "/api/v1/cloudflare/refresh", {});
              toast(t("toast.edgePoolRefreshed"));
              await loadSnapshot();
            } else if (act === "check_network") {
              state.doctorReport = await api("GET", `/api/v1/doctor?lang=${encodeURIComponent(state.lang)}`);
              if (W.renderView) W.renderView();
            }
          } catch (e) {
            toast(t("toast.actionFailed", { error: e.message }), true);
          } finally {
            btn.disabled = false;
          }
        };
      }
      if ($("btnDiagFlushDns")) {
        $("btnDiagFlushDns").onclick = async () => {
          try {
            const res = await api("POST", "/api/v1/hosts/flush", {});
            const st = res?.status || "ok";
            toast(t("toast.hostsFlushed", { status: st }), st === "failed");
          } catch (e) { toast(t("toast.actionFailed", { error: e.message }), true); }
        };
      }
      if ($("btnDiagMetrics")) {
        $("btnDiagMetrics").onclick = async () => {
          try {
            const text = await api("GET", "/api/v1/metrics", undefined, { rawText: true });
            state.metricsText = text;
            if (W.openMetricsModal) W.openMetricsModal(text);
          } catch (e) { toast(t("toast.actionFailed", { error: e.message }), true); }
        };
      }
      if ($("diagDnsDomain")) {
        $("diagDnsDomain").oninput = () => { state.diagDnsDomain = $("diagDnsDomain").value; };
      }
      if ($("btnDiagTestDns")) {
        $("btnDiagTestDns").onclick = async () => {
          try {
            const domain = ($("diagDnsDomain")?.value || "").trim() || "store.steampowered.com";
            await api("POST", "/api/v1/jobs/resolvers", { domain, source: "webui" });
            toast(t("toast.dnsBenchStarted"), "info");
          } catch (e) { toast(t("toast.actionFailed", { error: e.message }), true); }
        };
      }
      if ($("diagResolveDomain")) {
        $("diagResolveDomain").oninput = () => { state.diagResolveDomain = $("diagResolveDomain").value; };
        $("diagResolveDomain").onkeydown = (e) => { if (e.key === "Enter") $("btnDiagResolveDns")?.onclick?.(); };
      }
      if ($("swDiagResolveFresh")) {
        $("swDiagResolveFresh").onclick = () => {
          state.diagResolveFresh = !state.diagResolveFresh;
          $("swDiagResolveFresh").setAttribute("aria-checked", state.diagResolveFresh ? "true" : "false");
        };
      }
      if ($("btnDiagResolveDns")) {
        $("btnDiagResolveDns").onclick = async () => {
          const domain = ($("diagResolveDomain")?.value || "").trim();
          if (!domain) return;
          const q = new URLSearchParams({ domain });
          if (state.diagResolveFresh) q.set("fresh", "true");
          try {
            state.dnsResolveResult = await api("GET", `/api/v1/dns/resolve?${q.toString()}`);
            if (W.renderView) W.renderView();
          } catch (e) { toast(t("toast.actionFailed", { error: e.message }), true); }
        };
      }
      if ($("btnDiagClearDnsCache")) {
        $("btnDiagClearDnsCache").onclick = async () => {
          try {
            await api("POST", "/api/v1/dns/cache/clear", {});
            toast(t("toast.dnsCacheCleared"));
          } catch (e) { toast(t("toast.actionFailed", { error: e.message }), true); }
        };
      }
      if ($("btnDiagProxyRefresh")) {
        $("btnDiagProxyRefresh").onclick = async () => {
          try {
            const [up, sc] = await Promise.all([
              api("GET", "/api/v1/proxy/upstreams"),
              api("GET", "/api/v1/proxy/sni-cache"),
            ]);
            state.proxyUpstreams = up?.upstreams || {};
            state.proxySniCache = asArray(sc?.entries);
            if (W.renderView) W.renderView();
          } catch (e) { toast(t("toast.actionFailed", { error: e.message }), true); }
        };
      }
      if ($("btnDiagBundle")) {
        $("btnDiagBundle").onclick = async () => {
          try {
            const bundle = await api("GET", "/api/v1/support-bundle");
            const jsonStr = JSON.stringify(bundle, null, 2);
            if (navigator.clipboard && typeof navigator.clipboard.writeText === "function") {
              await navigator.clipboard.writeText(jsonStr);
              toast(t("toast.bundleCopied"));
            } else {
              downloadFile("networkhelper-support-bundle.json", jsonStr, "application/json");
            }
          } catch (e) { toast(t("toast.actionFailed", { error: e.message }), true); }
        };
      }
      if ($("btnDiagRestoreInitial")) {
        $("btnDiagRestoreInitial").onclick = () => {
          W.openConfirmDialog({
            title: t("activity.restoreInitialTitle"),
            description: t("activity.restoreInitialDesc"),
            confirmLabel: t("home.restoreAction"),
            cancelLabel: t("common.cancel"),
            danger: true,
            onConfirm: async () => {
              const out = await api("POST", "/api/v1/hosts/restore", { fromBackup: true, restoreInitial: true });
              const handled = await W.handleHostsApplyOutcome(out, { action: "restore" });
              if (handled.outcome.committed) await loadSnapshot(Boolean(handled.reloadError));
              return true;
            },
          });
        };
      }
      if ($("btnDiagResetState")) {
        $("btnDiagResetState").onclick = () => {
          W.openConfirmDialog({
            title: t("activity.resetStateTitle"),
            description: t("activity.resetStateDesc"),
            confirmLabel: t("activity.resetState"),
            cancelLabel: t("common.cancel"),
            danger: true,
            onConfirm: async () => {
              await api("POST", "/api/v1/state/reset", {});
              toast(t("toast.stateReset"));
              await loadSnapshot();
              return true;
            },
          });
        };
      }
    } else if (tab === "logs") {
      root.querySelectorAll("[data-log-verbosity]").forEach((btn) => {
        btn.onclick = async () => {
          const nextLevel = btn.dataset.logVerbosity;
          if (!nextLevel) return;
          root.querySelectorAll("[data-log-verbosity]").forEach((b) => {
            b.setAttribute("aria-selected", b === btn ? "true" : "false");
          });
          await saveSettingsForm("logging", {
            overrideValues: { logLevel: nextLevel },
            successToast: t("toast.loggingUpdated"),
          });
        };
      });
      if ($("chkLogFile")) {
        $("chkLogFile").onclick = async () => {
          const nextEnabled = !readSwitchChecked("chkLogFile");
          writeSwitchChecked("chkLogFile", nextEnabled);
          await saveSettingsForm("logging", {
            overrideValues: { logFileEnabled: nextEnabled },
            successToast: t("toast.loggingUpdated"),
          });
        };
      }
      if ($("btnLogConflictApply")) {
        $("btnLogConflictApply").onclick = async () => {
          await saveSettingsForm("logging", { confirmConflict: true });
        };
      }
      root.querySelectorAll("[data-log-level-filter]").forEach((btn) => {
        btn.onclick = () => {
          state.logFilterLevel = btn.dataset.logLevelFilter || "all";
          root.querySelectorAll("[data-log-level-filter]").forEach((b) => {
            b.setAttribute("aria-pressed", b === btn ? "true" : "false");
          });
          updateLogsOutput();
        };
      });
      if ($("logFilterComponent")) {
        $("logFilterComponent").onchange = (e) => {
          state.logFilterComponent = String(e?.target?.value ?? $("logFilterComponent").value ?? "");
          updateLogsOutput();
        };
      }
      if ($("logFilterSearch")) {
        $("logFilterSearch").oninput = (e) => {
          state.logFilterSearch = String(e?.target?.value ?? $("logFilterSearch").value ?? "");
          updateLogsOutput();
        };
      }
      if ($("swLogAutoScroll")) {
        $("swLogAutoScroll").onclick = () => {
          state.logAutoScroll = !state.logAutoScroll;
          state.logScrollPaused = !state.logAutoScroll;
          $("swLogAutoScroll").setAttribute("aria-checked", state.logAutoScroll ? "true" : "false");
          const box = $("logBoxOutput");
          if (state.logAutoScroll && box) {
            programmaticLogScroll = true;
            box.scrollTop = box.scrollHeight;
            programmaticLogScroll = false;
          }
          const resumeWrap = $("logScrollResumeWrap");
          if (resumeWrap) {
            if (state.logScrollPaused && getFilteredLogs().length > 0) resumeWrap.classList.remove("hidden");
            else resumeWrap.classList.add("hidden");
          }
        };
      }
      const box = $("logBoxOutput");
      if (box) {
        if (state.logAutoScroll && !state.logScrollPaused) {
          programmaticLogScroll = true;
          box.scrollTop = box.scrollHeight;
          programmaticLogScroll = false;
        }
        box.onscroll = () => {
          if (programmaticLogScroll) return;
          const distance = box.scrollHeight - box.scrollTop - box.clientHeight;
          if (distance > 24) {
            state.logAutoScroll = false;
            state.logScrollPaused = true;
            writeSwitchChecked("swLogAutoScroll", false);
            if ($("logScrollResumeWrap")) $("logScrollResumeWrap").classList.remove("hidden");
          } else if (state.logScrollPaused) {
            state.logScrollPaused = false;
            state.logAutoScroll = true;
            writeSwitchChecked("swLogAutoScroll", true);
            if ($("logScrollResumeWrap")) $("logScrollResumeWrap").classList.add("hidden");
          }
        };
      }
      if ($("btnResumeAutoScroll")) {
        $("btnResumeAutoScroll").onclick = () => {
          state.logAutoScroll = true;
          state.logScrollPaused = false;
          writeSwitchChecked("swLogAutoScroll", true);
          if ($("logScrollResumeWrap")) $("logScrollResumeWrap").classList.add("hidden");
          const b = $("logBoxOutput");
          if (b) {
            programmaticLogScroll = true;
            b.scrollTop = b.scrollHeight;
            programmaticLogScroll = false;
          }
        };
      }
      if ($("btnLogsCopy")) {
        $("btnLogsCopy").onclick = () => {
          const text = getFilteredLogs().map(formatLogEntryText).join("\n");
          copyText(text, t("common.copied"));
        };
      }
      if ($("btnLogsExportFiltered")) {
        $("btnLogsExportFiltered").onclick = () => {
          const text = getFilteredLogs().map(formatLogEntryText).join("\n");
          downloadFile("networkhelper-core.log", text ? `${text}\n` : "", "text/plain;charset=utf-8");
        };
      }
      if ($("btnLogsDownloadCore")) {
        $("btnLogsDownloadCore").onclick = async () => {
          try {
            const text = await api("GET", "/api/v1/logs/download?file=core.log", undefined, { rawText: true });
            downloadFile("core.log", text, "text/plain;charset=utf-8");
          } catch (e) { toast(t("toast.actionFailed", { error: e.message }), true); }
        };
      }
      if ($("btnLogsRefresh")) {
        $("btnLogsRefresh").onclick = async () => {
          try {
            await fetchLogs(undefined, { replace: true, limit: 500 });
            updateLogsOutput();
            await loadSnapshot();
          } catch (e) { toast(t("toast.actionFailed", { error: e.message }), true); }
        };
      }
      if ($("btnLogsClear")) {
        $("btnLogsClear").onclick = () => {
          W.openConfirmDialog({
            title: t("activity.logsClearTitle"),
            description: t("activity.logsClearDesc"),
            confirmLabel: t("activity.logsClear"),
            cancelLabel: t("common.cancel"),
            danger: true,
            onConfirm: async () => {
              const clearSeqBefore = state.logsClearSeq;
              invalidateLogQueries();
              await api("DELETE", "/api/v1/logs");
              invalidateLogQueries();
              if (state.logsClearSeq === clearSeqBefore) state.logsList = [];
              state.logsHydrated = true;
              updateLogsOutput();
              toast(t("toast.logsCleared"));
              await loadSnapshot();
              return true;
            },
          });
        };
      }
    } else if (tab === "audit") {
      root.querySelectorAll("[data-audit-outcome]").forEach((btn) => {
        btn.onclick = () => {
          state.auditOutcome = btn.dataset.auditOutcome || "all";
          root.querySelectorAll("[data-audit-outcome]").forEach((b) => {
            b.setAttribute("aria-selected", b === btn ? "true" : "false");
          });
          if ($("auditTableHost")) $("auditTableHost").innerHTML = buildAuditTableHtml();
        };
      });
      if ($("auditSearchInput")) {
        $("auditSearchInput").oninput = () => {
          state.auditQuery = $("auditSearchInput").value;
          if ($("auditTableHost")) $("auditTableHost").innerHTML = buildAuditTableHtml();
        };
      }
      if ($("auditLimitSelect")) {
        $("auditLimitSelect").onchange = async () => {
          state.auditLimit = Number($("auditLimitSelect").value) || 200;
          try {
            state.auditList = asArray(await api("GET", `/api/v1/audit?limit=${state.auditLimit}`));
            if ($("auditTableHost")) $("auditTableHost").innerHTML = buildAuditTableHtml();
          } catch (e) { toast(t("toast.actionFailed", { error: e.message }), true); }
        };
      }
      if ($("btnAuditRefresh")) {
        $("btnAuditRefresh").onclick = async () => {
          try {
            state.auditList = asArray(await api("GET", `/api/v1/audit?limit=${state.auditLimit}`));
            if ($("auditTableHost")) $("auditTableHost").innerHTML = buildAuditTableHtml();
          } catch (e) { toast(t("toast.actionFailed", { error: e.message }), true); }
        };
      }
    } else if (tab === "jobs") {
      if ($("btnJobsRefresh")) {
        $("btnJobsRefresh").onclick = async () => {
          try {
            state.jobsList = asArray(await api("GET", "/api/v1/jobs"));
            if (W.renderView) W.renderView();
          } catch (e) { toast(t("toast.actionFailed", { error: e.message }), true); }
        };
      }
      root.querySelectorAll("[data-cancel-job]").forEach((btn) => {
        btn.onclick = async () => {
          try {
            await api("POST", `/api/v1/jobs/${encodeURIComponent(btn.dataset.cancelJob)}/cancel`, {});
            toast(t("toast.jobCanceled"), "info");
            state.jobsList = asArray(await api("GET", "/api/v1/jobs"));
            if (W.renderView) W.renderView();
          } catch (e) { toast(t("toast.actionFailed", { error: e.message }), true); }
        };
      });
    }
  }

  /* ==========================================================================
     5. SETTINGS VIEW
     ========================================================================== */
  function renderSettingsView(root) {
    const snap = state.snapshot;
    const webuiCfg = state.webuiCfg;
    const unauthLocked = !webuiCfg.authActive;
    const lockedAttr = unauthLocked ? "disabled" : "";

    const accents = [
      { id: "blue", cls: "nh-swatch-blue", labelKey: "settings.accentBlue" },
      { id: "indigo", cls: "nh-swatch-indigo", labelKey: "settings.accentIndigo" },
      { id: "emerald", cls: "nh-swatch-emerald", labelKey: "settings.accentEmerald" },
      { id: "slate", cls: "nh-swatch-slate", labelKey: "settings.accentSlate" },
    ];

    let automationHtml = "";
    let advancedHtml = "";
    let aboutPathsHtml = "";

    if (snap) {
      const sc = snap.scheduler || {};
      const st = snap.speedTestSchedule || { running: false, enabled: false, intervalSec: 3600, applyOnSuccess: false, runCount: 0, lastAvgKBps: 0, lastMaxKBps: 0 };
      const ipu = snap.ipAutoUpdate || { enabled: false, running: false, intervalSec: 3600, attemptsPerInterval: 3, retryBackoffSec: 30, refreshCloudflarePool: true, probeOnUpdate: true, applyOnUpdate: false, customFeedUrls: [] };

      const scEntry = ensureFormDraft("scheduler", snap);
      const stEntry = ensureFormDraft("speedTestSchedule", snap);
      const ipEntry = ensureFormDraft("ipAutoUpdate", snap);
      const advEntry = ensureFormDraft("advanced", snap);

      const scForm = (scEntry.dirty && scEntry.draftValues) ? scEntry.draftValues : scEntry.baseValues;
      const stForm = (stEntry.dirty && stEntry.draftValues) ? stEntry.draftValues : stEntry.baseValues;
      const ipForm = (ipEntry.dirty && ipEntry.draftValues) ? ipEntry.draftValues : ipEntry.baseValues;
      const advForm = (advEntry.dirty && advEntry.draftValues) ? advEntry.draftValues : advEntry.baseValues;

      const scConflictMsg = formatConflictMessage("scheduler", scEntry.conflict);
      const stConflictMsg = formatConflictMessage("speedTestSchedule", stEntry.conflict);
      const ipConflictMsg = formatConflictMessage("ipAutoUpdate", ipEntry.conflict);
      const advConflictMsg = formatConflictMessage("advanced", advEntry.conflict);

      const hasSchedOverride = Boolean(
        sc.running && (sc.refreshIntervalSec !== scEntry.baseValues.refreshIntervalSec || sc.healthCheckSec !== scEntry.baseValues.healthCheckSec)
      );
      const stLastRun = formatShortTime(st.lastRunAt);
      const stNextRun = formatShortTime(st.nextRunAt);
      const hasSpeedMetrics = (typeof st.lastAvgKBps === "number" && st.lastAvgKBps > 0) || (typeof st.lastMaxKBps === "number" && st.lastMaxKBps > 0);
      const showSpeedStatus = Boolean(st.runCount > 0 || st.running || st.lastError);
      const hasActiveJob = Boolean(snap.activeJob && (snap.activeJob.status === "running" || snap.activeJob.status === "queued" || snap.activeJob.status === "canceling"));

      automationHtml = `
        <section class="nh-section">
          <h2 class="nh-section-title">${esc(t("settings.sectionAutomation"))}</h2>

          <!-- Scheduler -->
          <div class="nh-card nh-card-clip">
            <div class="nh-setting-row">
              <div class="nh-setting-info">
                <div class="nh-setting-title">${esc(t("settings.schedTitle"))}</div>
                <div class="nh-setting-desc">${esc(t("settings.schedDesc"))}</div>
              </div>
              <div class="nh-setting-ctrl">
                <span class="nh-badge ${sc.running ? "nh-badge-success" : "nh-badge-neutral"}"><span class="nh-dot"></span>${esc(sc.running ? t("common.running") : t("common.stopped"))}</span>
                <button type="button" class="nh-btn nh-btn-ghost nh-btn-sm" id="btnSchedToggleRuntime">
                  ${icon(sc.running ? "square" : "play", "", 12)}
                  <span>${esc(sc.running ? t("settings.schedStop") : t("settings.schedStart"))}</span>
                </button>
                <div class="nh-flex-row" style="gap:6px;font-size:12px;color:var(--text-secondary)">
                  <span>${esc(t("settings.schedAutoStart"))}</span>
                  <button type="button" role="switch" id="scAutoStart" class="nh-switch" aria-checked="${scForm.autoStart ? "true" : "false"}" aria-label="${esc(t("settings.schedAutoStart"))}"><span class="nh-switch-thumb"></span></button>
                </div>
              </div>
            </div>

            <div class="nh-card-subtle nh-stack-sm" style="padding:14px 20px">
              <div class="nh-flex-between">
                <div class="nh-flex-row" style="gap:16px">
                  <label class="nh-flex-row" style="font-size:12px;color:var(--text-secondary)">
                    <span>${esc(t("settings.schedInterval"))}</span>
                    <input id="scRef" type="number" min="0" max="${LIMITS.SCHEDULER_MAX_INTERVAL_SEC}" step="1" class="nh-input nh-input-sm nh-input-num" value="${esc(scForm.refreshIntervalSec)}" />
                  </label>
                  <label class="nh-flex-row" style="font-size:12px;color:var(--text-secondary)">
                    <span>${esc(t("settings.schedHealthInterval"))}</span>
                    <input id="scHealth" type="number" min="0" max="${LIMITS.SCHEDULER_MAX_INTERVAL_SEC}" step="1" class="nh-input nh-input-sm nh-input-num" value="${esc(scForm.healthCheckSec)}" />
                  </label>
                </div>
                <div class="nh-flex-row">
                  <span id="scDirtyBadge" class="nh-badge nh-badge-warn nh-chip-in ${scEntry.dirty ? "" : "hidden"}">${esc(t("settings.unsavedChanges"))}</span>
                  <button type="button" class="nh-btn nh-btn-ghost nh-btn-sm ${scEntry.dirty ? "" : "hidden"}" id="scDiscard">${icon("undo", "", 13)}<span>${esc(t("common.discard"))}</span></button>
                  <button type="button" class="nh-btn nh-btn-primary nh-btn-sm" id="scSave" ${scEntry.dirty ? "" : "disabled"}>${esc(t("common.save"))}</button>
                </div>
              </div>
              ${hasSchedOverride ? `<div><span class="nh-badge nh-badge-primary">${esc(t("settings.schedRuntimeOverride", { refresh: sc.refreshIntervalSec, health: sc.healthCheckSec }))}</span></div>` : ""}
              <div id="scErrorBanner" class="nh-alert nh-alert-danger hidden" role="alert"></div>
              <div id="scConflictBanner" class="nh-alert nh-alert-warn ${scConflictMsg ? "" : "hidden"}" role="alert">${esc(scConflictMsg)}</div>
            </div>
          </div>

          <!-- Scheduled Speed Test -->
          <div class="nh-card nh-card-clip" id="speedTestCard">
            <div class="nh-setting-row">
              <div class="nh-setting-info">
                <div class="nh-setting-title">${esc(t("settings.speedTestTitle"))}</div>
                <div class="nh-setting-desc">${esc(t("settings.speedTestDesc"))}</div>
              </div>
              <div class="nh-setting-ctrl">
                <button type="button" class="nh-btn nh-btn-ghost nh-btn-sm" id="stRunNow" ${hasActiveJob ? "disabled" : ""}>${icon("play", "", 12)}<span>${esc(t("settings.runNow"))}</span></button>
                <button type="button" role="switch" id="stEnabled" class="nh-switch" aria-checked="${stForm.enabled ? "true" : "false"}" aria-label="${esc(t("settings.speedTestTitle"))}"><span class="nh-switch-thumb"></span></button>
              </div>
            </div>

            <div class="nh-card-subtle nh-stack-sm" style="padding:14px 20px">
              <div class="nh-flex-row" style="gap:18px">
                <label class="nh-flex-row" style="font-size:12px;color:var(--text-secondary)">
                  <span>${esc(t("settings.speedTestInterval"))}</span>
                  <input id="stInterval" type="number" min="${LIMITS.SPEED_TEST_MIN_INTERVAL_SEC}" max="${LIMITS.SPEED_TEST_MAX_INTERVAL_SEC}" step="1" class="nh-input nh-input-sm nh-input-num" value="${esc(stForm.intervalSec)}" />
                </label>
                <div class="nh-flex-row" style="gap:6px;font-size:12px;color:var(--text-secondary)">
                  <span>${esc(t("settings.speedTestApply"))}</span>
                  <button type="button" role="switch" id="stApply" class="nh-switch" aria-checked="${stForm.applyOnSuccess ? "true" : "false"}" aria-label="${esc(t("settings.speedTestApply"))}"><span class="nh-switch-thumb"></span></button>
                </div>
              </div>
              ${showSpeedStatus ? `
                <div class="nh-flex-row tabular-nums select-text" style="gap:14px;font-size:11.5px;color:var(--muted)">
                  ${stLastRun !== "—" ? `<span>${esc(t("settings.speedTestLastRun", { time: stLastRun }))}</span>` : ""}
                  ${st.running && stNextRun !== "—" ? `<span>${esc(t("settings.speedTestNextRun", { time: stNextRun }))}</span>` : ""}
                  ${hasSpeedMetrics ? `<span class="mono" style="color:var(--text-secondary)">${esc(t("settings.speedTestMetrics", { avg: fmtSpeed(st.lastAvgKBps), peak: fmtSpeed(st.lastMaxKBps) }))}</span>` : ""}
                </div>
              ` : ""}
              ${st.lastError ? `<div class="nh-alert nh-alert-warn" role="alert">${icon("alert", "", 14)}<span>${esc(st.lastError)}</span></div>` : ""}
              <div id="stErrorBanner" class="nh-alert nh-alert-danger hidden" role="alert"></div>
              <div id="stConflictBanner" class="nh-alert nh-alert-warn ${stConflictMsg ? "" : "hidden"}" role="alert">${esc(stConflictMsg)}</div>
              <div class="nh-flex-row" style="justify-content:flex-end;padding-top:8px;border-top:1px solid var(--divider)">
                <span id="stDirtyBadge" class="nh-badge nh-badge-warn nh-chip-in ${stEntry.dirty ? "" : "hidden"}">${esc(t("settings.unsavedChanges"))}</span>
                <button type="button" class="nh-btn nh-btn-ghost nh-btn-sm ${stEntry.dirty ? "" : "hidden"}" id="stDiscard">${icon("undo", "", 13)}<span>${esc(t("common.discard"))}</span></button>
                <button type="button" class="nh-btn nh-btn-primary nh-btn-sm" id="stSave" ${stEntry.dirty ? "" : "disabled"}>${esc(t("common.save"))}</button>
              </div>
            </div>
          </div>

          <!-- Edge IP Auto-Update -->
          <div class="nh-card nh-card-clip">
            <div class="nh-setting-row">
              <div class="nh-setting-info">
                <div class="nh-setting-title">${esc(t("settings.ipUpdateTitle"))}</div>
                <div class="nh-setting-desc">${esc(t("settings.ipUpdateDesc"))}</div>
              </div>
              <div class="nh-setting-ctrl">
                <span class="nh-badge ${ipu.running ? "nh-badge-success" : "nh-badge-neutral"}"><span class="nh-dot"></span>${esc(ipu.running ? t("common.running") : t("common.stopped"))}</span>
                <button type="button" class="nh-btn nh-btn-ghost nh-btn-sm" id="btnIpToggleRuntime">${icon(ipu.running ? "square" : "play", "", 12)}<span>${esc(ipu.running ? t("settings.schedStop") : t("settings.schedStart"))}</span></button>
                <button type="button" class="nh-btn nh-btn-ghost nh-btn-sm" id="ipRunNow">${icon("play", "", 12)}<span>${esc(t("settings.runNow"))}</span></button>
                <button type="button" role="switch" id="ipEnabled" class="nh-switch" aria-checked="${ipForm.enabled ? "true" : "false"}" aria-label="${esc(t("settings.ipUpdateTitle"))}"><span class="nh-switch-thumb"></span></button>
              </div>
            </div>

            <div class="nh-card-subtle nh-stack-sm" style="padding:14px 20px">
              <div class="nh-flex-row" style="gap:14px">
                <label class="nh-flex-row" style="font-size:12px;color:var(--text-secondary)">
                  <span>${esc(t("settings.ipUpdateInterval"))}</span>
                  <input id="ipInterval" type="number" min="${LIMITS.IP_UPDATE_MIN_INTERVAL_SEC}" max="${LIMITS.IP_UPDATE_MAX_INTERVAL_SEC}" step="1" class="nh-input nh-input-sm nh-input-num" value="${esc(ipForm.intervalSec)}" />
                </label>
                <label class="nh-flex-row" style="font-size:12px;color:var(--text-secondary)">
                  <span>${esc(t("settings.ipUpdateAttempts"))}</span>
                  <input id="ipAttempts" type="number" min="${LIMITS.IP_UPDATE_MIN_ATTEMPTS}" max="${LIMITS.IP_UPDATE_MAX_ATTEMPTS}" step="1" class="nh-input nh-input-sm nh-input-num" style="width:78px" value="${esc(ipForm.attemptsPerInterval)}" />
                </label>
                <label class="nh-flex-row" style="font-size:12px;color:var(--text-secondary)">
                  <span>${esc(t("settings.ipUpdateBackoff"))}</span>
                  <input id="ipBackoff" type="number" min="${LIMITS.IP_UPDATE_MIN_BACKOFF_SEC}" max="${LIMITS.IP_UPDATE_MAX_BACKOFF_SEC}" step="1" class="nh-input nh-input-sm nh-input-num" style="width:78px" value="${esc(ipForm.retryBackoffSec)}" />
                </label>
              </div>
              <div class="nh-flex-row" style="gap:18px;font-size:12px;color:var(--text-secondary)">
                <div class="nh-flex-row" style="gap:6px">
                  <span>${esc(t("settings.ipUpdateRefreshCf"))}</span>
                  <button type="button" role="switch" id="ipRefreshCF" class="nh-switch" aria-checked="${ipForm.refreshCloudflarePool ? "true" : "false"}" aria-label="${esc(t("settings.ipUpdateRefreshCf"))}"><span class="nh-switch-thumb"></span></button>
                </div>
                <div class="nh-flex-row" style="gap:6px">
                  <span>${esc(t("settings.ipUpdateProbe"))}</span>
                  <button type="button" role="switch" id="ipProbe" class="nh-switch" aria-checked="${ipForm.probeOnUpdate ? "true" : "false"}" aria-label="${esc(t("settings.ipUpdateProbe"))}"><span class="nh-switch-thumb"></span></button>
                </div>
                <div class="nh-flex-row" style="gap:6px">
                  <span>${esc(t("settings.ipUpdateApply"))}</span>
                  <button type="button" role="switch" id="ipApply" class="nh-switch" aria-checked="${ipForm.applyOnUpdate ? "true" : "false"}" aria-label="${esc(t("settings.ipUpdateApply"))}"><span class="nh-switch-thumb"></span></button>
                </div>
              </div>
              <label class="nh-field">
                <span class="nh-field-label">${esc(t("settings.ipUpdateCustomFeeds"))}</span>
                <textarea id="ipFeeds" class="nh-textarea mono" rows="2" placeholder="https://example.com/ips.txt">${esc(asArray(ipForm.customFeedUrls).join("\n"))}</textarea>
              </label>
              ${ipu.lastError ? `<div class="nh-alert nh-alert-warn" role="alert">${icon("alert", "", 14)}<span>${esc(ipu.lastError)}</span></div>` : ""}
              <div id="ipErrorBanner" class="nh-alert nh-alert-danger hidden" role="alert"></div>
              <div id="ipConflictBanner" class="nh-alert nh-alert-warn ${ipConflictMsg ? "" : "hidden"}" role="alert">${esc(ipConflictMsg)}</div>
              <div class="nh-flex-row" style="justify-content:flex-end;padding-top:8px;border-top:1px solid var(--divider)">
                <span id="ipDirtyBadge" class="nh-badge nh-badge-warn nh-chip-in ${ipEntry.dirty ? "" : "hidden"}">${esc(t("settings.unsavedChanges"))}</span>
                <button type="button" class="nh-btn nh-btn-ghost nh-btn-sm ${ipEntry.dirty ? "" : "hidden"}" id="ipDiscard">${icon("undo", "", 13)}<span>${esc(t("common.discard"))}</span></button>
                <button type="button" class="nh-btn nh-btn-primary nh-btn-sm" id="ipSave" ${ipEntry.dirty ? "" : "disabled"}>${esc(t("common.save"))}</button>
              </div>
            </div>
          </div>
        </section>
      `;

      const dnsSt = snap.dnsServer;
      advancedHtml = `
        <section class="nh-section">
          <div class="nh-card nh-card-clip" id="advancedSettingsCard">
            <button type="button" class="nh-disclosure-btn" id="btnToggleAdvanced" aria-expanded="${state.settingsAdvancedOpen ? "true" : "false"}">
              <div>
                <div class="nh-setting-title" style="font-weight:600">${esc(t("settings.sectionAdvanced"))}</div>
                <div class="nh-setting-desc">${esc(t("settings.sectionAdvancedDesc"))}</div>
              </div>
              ${icon(state.settingsAdvancedOpen ? "chevronDown" : "chevronRight", "", 16)}
            </button>
            ${state.settingsAdvancedOpen ? `
              <div style="border-top:1px solid var(--divider)">
                <div class="nh-setting-row">
                  <div class="nh-setting-info">
                    <div class="nh-setting-title">${esc(t("settings.advRefreshOnStartup"))}</div>
                    <div class="nh-setting-desc">${esc(t("settings.advRefreshOnStartupDesc"))}</div>
                  </div>
                  <div class="nh-setting-ctrl">
                    <button type="button" role="switch" id="advRefreshStartup" class="nh-switch" aria-checked="${advForm.refreshOnStartup ? "true" : "false"}" aria-label="${esc(t("settings.advRefreshOnStartup"))}"><span class="nh-switch-thumb"></span></button>
                  </div>
                </div>
                <div class="nh-setting-row">
                  <div class="nh-setting-info">
                    <div class="nh-setting-title">${esc(t("settings.advPreferFamily"))}</div>
                    <div class="nh-setting-desc">${esc(t("settings.advPreferFamilyDesc"))}</div>
                  </div>
                  <div class="nh-setting-ctrl">
                    <select id="advPreferFamily" class="nh-select" aria-label="${esc(t("settings.advPreferFamily"))}">
                      <option value="dual" ${advForm.preferFamily === "dual" ? "selected" : ""}>${esc(t("settings.familyDual"))}</option>
                      <option value="ipv4" ${advForm.preferFamily === "ipv4" ? "selected" : ""}>${esc(t("settings.familyIpv4"))}</option>
                      <option value="ipv6" ${advForm.preferFamily === "ipv6" ? "selected" : ""}>${esc(t("settings.familyIpv6"))}</option>
                      <option value="ipv4_only" ${advForm.preferFamily === "ipv4_only" ? "selected" : ""}>${esc(t("settings.familyIpv4Only"))}</option>
                      <option value="ipv6_only" ${advForm.preferFamily === "ipv6_only" ? "selected" : ""}>${esc(t("settings.familyIpv6Only"))}</option>
                    </select>
                  </div>
                </div>
                <div class="nh-flex-row" style="padding:14px 20px;border-bottom:1px solid var(--divider);gap:14px;font-size:12px;color:var(--text-secondary)">
                  <label class="nh-flex-row">
                    <span>${esc(t("settings.advLogMaxFileMB"))}</span>
                    <input id="advLogMaxMB" type="number" min="${LIMITS.LOG_MIN_FILE_MB}" max="${LIMITS.LOG_MAX_FILE_MB}" step="1" class="nh-input nh-input-sm nh-input-num" value="${esc(advForm.logMaxFileMB)}" />
                  </label>
                  <label class="nh-flex-row">
                    <span>${esc(t("settings.advLogMaxBackups"))}</span>
                    <input id="advLogBackups" type="number" min="${LIMITS.LOG_MIN_BACKUPS}" max="${LIMITS.LOG_MAX_BACKUPS}" step="1" class="nh-input nh-input-sm nh-input-num" value="${esc(advForm.logMaxBackups)}" />
                  </label>
                  <label class="nh-flex-row">
                    <span>${esc(t("settings.advResponseHeaderTimeout"))}</span>
                    <input id="advProxyRespTimeout" type="number" min="0" max="${LIMITS.PROXY_MAX_RESPONSE_HEADER_TIMEOUT_SEC}" step="1" class="nh-input nh-input-sm nh-input-num" value="${esc(advForm.proxyResponseHeaderTimeoutSec)}" />
                  </label>
                </div>
                <div class="nh-setting-row">
                  <div class="nh-setting-info">
                    <div class="nh-setting-title">${esc(t("settings.advDnsServerTitle"))}</div>
                    <div class="nh-setting-desc">${esc(t("settings.advDnsServerDesc"))}</div>
                  </div>
                  <div class="nh-setting-ctrl">
                    <button type="button" role="switch" id="advDnsEnabled" class="nh-switch" aria-checked="${advForm.dnsServerEnabled ? "true" : "false"}" aria-label="${esc(t("settings.advDnsServerTitle"))}"><span class="nh-switch-thumb"></span></button>
                  </div>
                </div>
                <div class="nh-card-subtle nh-stack-sm" style="padding:12px 20px;border-bottom:1px solid var(--divider)">
                  <label class="nh-flex-row" style="font-size:12px;color:var(--text-secondary)">
                    <span>${esc(t("settings.advDnsServerListen"))}</span>
                    <input id="advDnsListen" class="nh-input nh-input-sm mono" style="width:180px" value="${esc(advForm.dnsServerListen)}" placeholder="127.0.0.1:53" />
                  </label>
                  ${dnsSt ? `
                    <div class="nh-flex-row tabular-nums select-text" style="font-size:11.5px;color:var(--text-secondary)">
                      <span class="nh-badge ${dnsSt.running ? "nh-badge-success" : "nh-badge-neutral"}"><span class="nh-dot"></span>${esc(dnsSt.running ? t("common.running") : t("common.off"))}</span>
                      <span class="mono">${esc(dnsSt.listen || "—")}</span>
                      <span>${esc(t("settings.advDnsServerStats", { queries: dnsSt.queries || 0, hits: dnsSt.ruleHits || 0 }))}</span>
                      ${dnsSt.lastError ? `<span style="color:var(--danger)" role="alert">${esc(dnsSt.lastError)}</span>` : ""}
                    </div>
                  ` : ""}
                </div>
                <div class="nh-card-subtle nh-stack-sm" style="padding:12px 20px">
                  <div id="advErrorBanner" class="nh-alert nh-alert-danger hidden" role="alert"></div>
                  <div id="advConflictBanner" class="nh-alert nh-alert-warn ${advConflictMsg ? "" : "hidden"}" role="alert">${esc(advConflictMsg)}</div>
                  <div class="nh-flex-row" style="justify-content:flex-end">
                    <span id="advDirtyBadge" class="nh-badge nh-badge-warn nh-chip-in ${advEntry.dirty ? "" : "hidden"}">${esc(t("settings.unsavedChanges"))}</span>
                    <button type="button" class="nh-btn nh-btn-ghost nh-btn-sm ${advEntry.dirty ? "" : "hidden"}" id="advDiscard">${icon("undo", "", 13)}<span>${esc(t("common.discard"))}</span></button>
                    <button type="button" class="nh-btn nh-btn-primary nh-btn-sm" id="advSave" ${advEntry.dirty ? "" : "disabled"}>${esc(t("common.save"))}</button>
                  </div>
                </div>
              </div>
            ` : ""}
          </div>
        </section>
      `;

      const rp = snap.info?.paths || {};
      const aboutPaths = [
        { label: t("settings.pathDataDir"), value: rp.dataDir },
        { label: t("settings.pathConfigFile"), value: rp.configFile },
        { label: t("settings.pathRulesFile"), value: rp.rulesFile },
        { label: t("settings.pathStateFile"), value: rp.stateFile },
        { label: t("settings.pathCaDir"), value: rp.caDir },
        { label: t("settings.pathHostsFile"), value: rp.hostsFile || snap.hosts?.path },
        { label: t("settings.pathIpcAddress"), value: rp.ipcAddress },
        { label: "Root CA", value: snap.ca?.certPath },
        { label: "Core Log", value: snap.logging?.filePath },
      ].filter((p) => Boolean(p.value));
      if (aboutPaths.length > 0) {
        aboutPathsHtml = `
          <div style="border-top:1px solid var(--divider)">
            <button type="button" class="nh-disclosure-btn" id="btnToggleAboutPaths" aria-expanded="${state.settingsAboutPathsOpen ? "true" : "false"}" style="padding:10px 20px">
              <span style="font-size:12px;font-weight:500;color:var(--text-secondary)">${esc(t("settings.aboutPathsToggle"))}</span>
              ${icon(state.settingsAboutPathsOpen ? "chevronDown" : "chevronRight", "", 15)}
            </button>
            ${state.settingsAboutPathsOpen ? `
              <div class="nh-card-subtle nh-stack-sm select-text" style="padding:10px 20px 14px;gap:6px">
                ${aboutPaths.map((item, idx) => `
                  <div class="nh-flex-between" style="padding:6px 10px;border-radius:6px;background:var(--bg);border:1px solid var(--divider)">
                    <div style="min-width:0;flex:1">
                      <div style="font-size:10.5px;color:var(--muted)">${esc(item.label)}</div>
                      <div class="mono truncate" style="font-size:11px">${esc(item.value)}</div>
                    </div>
                    <button type="button" class="nh-btn nh-btn-ghost nh-btn-xs" data-copy-path="${idx}">${icon("copy", "", 12)}<span>${esc(t("common.copy"))}</span></button>
                  </div>
                `).join("")}
              </div>
            ` : ""}
          </div>
        `;
      }
    }

    // Update badge in Settings -> Software Updates
    const upd = state.updateInfo;
    const anyUpdAvail = Boolean(upd?.updateAvailable || upd?.core?.updateAvailable);
    const updVer = upd?.updateAvailable ? upd.latestVersion : (upd?.core?.updateAvailable ? upd.core.latestVersion : "");
    let updStatusBadge = "";
    if (state.updateChecking) {
      updStatusBadge = `<span class="nh-badge nh-badge-primary"><span class="nh-dot nh-pulse-dot"></span>${esc(t("update.checking"))}</span>`;
    } else if (anyUpdAvail) {
      updStatusBadge = `<span class="nh-badge nh-badge-danger"><span class="nh-dot nh-pulse-dot"></span>${esc(t("update.availableBadge", { version: String(updVer || "").replace(/^v/, "") }))}</span>`;
    } else if (upd?.noReleaseYet) {
      updStatusBadge = `<span class="nh-badge nh-badge-neutral">${esc(t("update.noReleaseYet"))}</span>`;
    } else if (upd) {
      updStatusBadge = `<span class="nh-badge nh-badge-success">${esc(t("update.upToDate"))}</span>`;
    }
    const nhctlVer = webuiCfg.version ? (webuiCfg.version.startsWith("v") ? webuiCfg.version : `v${webuiCfg.version}`) : "—";
    const coreVer = snap?.info?.version ? (String(snap.info.version).startsWith("v") ? snap.info.version : `v${snap.info.version}`) : "—";
    const platformStr = snap?.info?.os ? `${snap.info.os}/${snap.info.arch || ""}` : "—";
    const wDraft = state.webuiFormDraft || {
      listen: webuiCfg.listen || "127.0.0.1:35567",
      allowLan: Boolean(webuiCfg.allowLan),
      trustProxy: Boolean(webuiCfg.trustProxy),
      requireAuth: Boolean(webuiCfg.requireAuth),
      autoCheckUpdates: webuiCfg.autoCheckUpdates !== false,
      clearToken: false,
      tlsCertFile: webuiCfg.tlsCertFile || "",
      tlsKeyFile: webuiCfg.tlsKeyFile || "",
      token: "",
    };

    const cpStatus = webuiCfg.corePersistence || null;
    const isServiceCore = Boolean(
      (cpStatus && cpStatus.effectiveMode === "service") ||
      (snap?.info?.mode === "service")
    );
    const persistChecked = Boolean(webuiCfg.persistCore);
    const persistBadgeHtml = isServiceCore
      ? `<span class="nh-badge nh-badge-success"><span class="nh-badge-dot"></span>${esc(t("settings.prefPersistCoreServiceBadge"))}</span>`
      : (persistChecked
        ? `<span class="nh-badge nh-badge-success"><span class="nh-badge-dot"></span>${esc(t("settings.prefPersistCoreActiveBadge"))}</span>`
        : `<span class="nh-badge nh-badge-neutral">${esc(t("settings.prefPersistCoreSessionBadge"))}</span>`);

    root.innerHTML = `
      <div class="nh-page-shell max-w-680 nh-page">
        <header class="nh-page-header">
          <h1 class="nh-page-title">${esc(t("settings.title"))}</h1>
        </header>

        <!-- Appearance -->
        <section class="nh-section">
          <h2 class="nh-section-title">${esc(t("settings.sectionAppearance"))}</h2>
          <div class="nh-card nh-card-clip">
            <div class="nh-setting-row">
              <div class="nh-setting-info">
                <div class="nh-setting-title">${esc(t("settings.theme"))}</div>
                <div class="nh-setting-desc">${esc(t("settings.themeDesc"))}</div>
              </div>
              <div class="nh-setting-ctrl">
                <div class="nh-segmented" role="tablist" aria-label="${esc(t("settings.theme"))}">
                  <button type="button" class="nh-seg-btn" role="tab" data-theme-pref="auto" aria-selected="${state.theme === "auto" ? "true" : "false"}">${esc(t("settings.themeAuto"))}</button>
                  <button type="button" class="nh-seg-btn" role="tab" data-theme-pref="light" aria-selected="${state.theme === "light" ? "true" : "false"}">${esc(t("settings.themeLight"))}</button>
                  <button type="button" class="nh-seg-btn" role="tab" data-theme-pref="dark" aria-selected="${state.theme === "dark" ? "true" : "false"}">${esc(t("settings.themeDark"))}</button>
                </div>
              </div>
            </div>

            <div class="nh-setting-row">
              <div class="nh-setting-info">
                <div class="nh-setting-title">${esc(t("settings.accent"))}</div>
                <div class="nh-setting-desc">${esc(t("settings.accentDesc"))}</div>
              </div>
              <div class="nh-setting-ctrl">
                <div class="nh-swatch-group" role="radiogroup" aria-label="${esc(t("settings.accent"))}">
                  ${accents.map((sw) => `
                    <button type="button" role="radio" class="nh-swatch ${sw.cls}" data-accent-pick="${sw.id}" aria-checked="${state.accent === sw.id ? "true" : "false"}" aria-label="${esc(t(sw.labelKey))}" title="${esc(t(sw.labelKey))}"></button>
                  `).join("")}
                </div>
              </div>
            </div>

            <div class="nh-setting-row">
              <div class="nh-setting-info">
                <div class="nh-setting-title">${esc(t("settings.language"))}</div>
                <div class="nh-setting-desc">${esc(t("settings.languageDesc"))}</div>
              </div>
              <div class="nh-setting-ctrl">
                <select id="settingsLangSelect" class="nh-select" aria-label="${esc(t("settings.language"))}">
                  ${window.NH_I18N.SUPPORTED.map((loc) => `<option value="${esc(loc.code)}" ${state.lang === loc.code ? "selected" : ""}>${esc(loc.label)}</option>`).join("")}
                </select>
              </div>
            </div>
          </div>
        </section>

        <!-- Core Persistence -->
        <section class="nh-section">
          <h2 class="nh-section-title">${esc(t("settings.sectionCorePersist"))}</h2>
          <div class="nh-card nh-card-clip">
            <div class="nh-setting-row">
              <div class="nh-setting-info">
                <div class="nh-setting-title">${esc(t("settings.prefPersistCore"))}</div>
                <div class="nh-setting-desc">${esc(isServiceCore ? t("settings.prefPersistCoreServiceDesc") : t("settings.prefPersistCoreDesc"))}</div>
              </div>
              <div class="nh-setting-ctrl">
                ${persistBadgeHtml}
                <button type="button" role="switch" id="wPersistCore" class="nh-switch" aria-checked="${persistChecked ? "true" : "false"}" aria-label="${esc(t("settings.prefPersistCore"))}"><span class="nh-switch-thumb"></span></button>
              </div>
            </div>
          </div>
        </section>

        ${automationHtml}
        ${advancedHtml}

        <!-- WebUI Server & Auth -->
        <section class="nh-section">
          <h2 class="nh-section-title">${esc(t("settings.sectionWebui"))}</h2>
          <div class="nh-card nh-card-clip" id="webuiServerCard">
            <div class="nh-setting-row">
              <div class="nh-setting-info">
                <div class="nh-setting-title">${esc(t("settings.sectionWebui"))}</div>
                <div class="nh-setting-desc">${esc(t("settings.webuiDesc"))}</div>
              </div>
              <div class="nh-setting-ctrl">
                <span class="nh-badge ${webuiCfg.authActive ? "nh-badge-warn" : "nh-badge-success"}">${esc(webuiCfg.authActive ? t("settings.webuiAuthOn") : t("settings.webuiAuthOff"))}</span>
                ${webuiCfg.restartRequired ? `<span class="nh-badge nh-badge-warn">${esc(t("settings.webuiRestartRequired"))}</span>` : ""}
              </div>
            </div>

            <div class="nh-card-subtle nh-stack-sm" style="padding:14px 20px">
              ${webuiCfg.restartRequired ? `<div class="nh-alert nh-alert-warn" role="status">${icon("alert", "", 14)}<span>${esc(t("settings.webuiRestartBanner"))}</span></div>` : ""}
              <p style="font-size:12px;color:var(--muted)">${esc(unauthLocked ? t("settings.webuiUnauthHint") : t("settings.webuiLanNote"))}</p>

              <div class="nh-grid-2" style="gap:10px">
                <label class="nh-field">
                  <span class="nh-field-label">${esc(t("settings.webuiListen"))}</span>
                  <input id="wListen" class="nh-input nh-input-sm mono" value="${esc(wDraft.listen)}" ${unauthLocked && webuiCfg.allowLan ? "disabled" : ""} />
                </label>
                <label class="nh-field">
                  <span class="nh-field-label">${esc(t("settings.webuiToken"))}</span>
                  <input id="wToken" type="password" class="nh-input nh-input-sm mono" value="${esc(wDraft.token)}" placeholder="${esc(t("settings.webuiTokenPlaceholder"))}" ${lockedAttr} />
                </label>
                <label class="nh-field">
                  <span class="nh-field-label">${esc(t("settings.webuiTlsCert"))}</span>
                  <input id="wTlsCert" class="nh-input nh-input-sm mono" value="${esc(wDraft.tlsCertFile)}" ${lockedAttr} />
                </label>
                <label class="nh-field">
                  <span class="nh-field-label">${esc(t("settings.webuiTlsKey"))}</span>
                  <input id="wTlsKey" class="nh-input nh-input-sm mono" value="${esc(wDraft.tlsKeyFile)}" ${lockedAttr} />
                </label>
              </div>

              <div class="nh-flex-row" style="gap:18px;font-size:12px;color:var(--text-secondary);padding-top:4px;flex-wrap:wrap">
                <div class="nh-flex-row" style="gap:6px">
                  <span>${esc(t("settings.webuiAllowLan"))}</span>
                  <button type="button" role="switch" id="wAllowLan" class="nh-switch" aria-checked="${wDraft.allowLan ? "true" : "false"}" aria-label="${esc(t("settings.webuiAllowLan"))}" ${lockedAttr}><span class="nh-switch-thumb"></span></button>
                </div>
                <div class="nh-flex-row" style="gap:6px">
                  <span>${esc(t("settings.webuiTrustProxy"))}</span>
                  <button type="button" role="switch" id="wTrustProxy" class="nh-switch" aria-checked="${wDraft.trustProxy ? "true" : "false"}" aria-label="${esc(t("settings.webuiTrustProxy"))}" ${lockedAttr}><span class="nh-switch-thumb"></span></button>
                </div>
                <div class="nh-flex-row" style="gap:6px">
                  <span>${esc(t("settings.webuiRequireAuth"))}</span>
                  <button type="button" role="switch" id="wRequireAuth" class="nh-switch" aria-checked="${wDraft.requireAuth ? "true" : "false"}" aria-label="${esc(t("settings.webuiRequireAuth"))}" ${unauthLocked && webuiCfg.requireAuth ? "disabled" : ""}><span class="nh-switch-thumb"></span></button>
                </div>
                <div class="nh-flex-row" style="gap:6px">
                  <span>${esc(t("settings.webuiClearToken"))}</span>
                  <button type="button" role="switch" id="wClearToken" class="nh-switch" aria-checked="${wDraft.clearToken ? "true" : "false"}" aria-label="${esc(t("settings.webuiClearToken"))}" ${lockedAttr}><span class="nh-switch-thumb"></span></button>
                </div>
                <div class="nh-flex-row" style="gap:6px">
                  <span>${esc(t("settings.webuiAutoCheckUpdates"))}</span>
                  <button type="button" role="switch" id="wAutoCheckUpdates" class="nh-switch" aria-checked="${wDraft.autoCheckUpdates !== false ? "true" : "false"}" aria-label="${esc(t("settings.webuiAutoCheckUpdates"))}"><span class="nh-switch-thumb"></span></button>
                </div>
              </div>

              <div class="nh-flex-between" style="padding-top:10px;border-top:1px solid var(--divider)">
                <div class="nh-flex-row">
                  ${webuiCfg.authActive ? `
                    <button type="button" class="nh-btn nh-btn-secondary nh-btn-sm" id="btnChangeToken">${icon("key", "", 13)}<span>${esc(t("auth.changeToken"))}</span></button>
                    <button type="button" class="nh-btn nh-btn-danger nh-btn-sm" id="btnSignOut">${icon("logOut", "", 13)}<span>${esc(t("auth.signOut"))}</span></button>
                  ` : ""}
                </div>
                <div class="nh-flex-row">
                  <span id="wDirtyBadge" class="nh-badge nh-badge-warn nh-chip-in ${state.webuiFormDirty ? "" : "hidden"}">${esc(t("settings.unsavedChanges"))}</span>
                  <button type="button" class="nh-btn nh-btn-primary nh-btn-sm" id="btnSaveWebUI">${esc(t("common.save"))}</button>
                </div>
              </div>
            </div>
          </div>
        </section>

        <!-- Software Updates (ONLY location for manual Check for Updates) -->
        <section class="nh-section">
          <h2 class="nh-section-title">${esc(t("update.title"))}</h2>
          <div class="nh-card nh-card-clip">
            <div class="nh-setting-row">
              <div class="nh-setting-info">
                <div class="nh-setting-title">nhctl ${esc(nhctlVer)} · Core ${esc(coreVer)}</div>
                <div class="nh-setting-desc">${esc(state.updateCheckedAt ? `${t("update.lastChecked", { time: formatShortTime(state.updateCheckedAt) })} · ${t("update.desc")}` : t("update.desc"))}</div>
              </div>
              <div class="nh-setting-ctrl">
                ${updStatusBadge}
                <button type="button" class="nh-btn ${anyUpdAvail ? "nh-btn-secondary" : "nh-btn-primary"} nh-btn-sm" id="btnSettingsCheckUpdates" ${state.updateChecking ? "disabled" : ""}>
                  ${icon("refresh", state.updateChecking ? "nh-spin" : "", 13)}
                  <span>${esc(t("update.checkForUpdates"))}</span>
                </button>
                ${anyUpdAvail ? `
                  <button type="button" class="nh-btn nh-btn-danger-solid nh-btn-sm" id="btnSettingsDownloadUpdate">
                    ${icon("arrowDownToLine", "", 13)}
                    <span>${esc(t("update.downloadUpdate"))}</span>
                  </button>
                ` : ""}
              </div>
            </div>
          </div>
        </section>

        <!-- About -->
        <section class="nh-section">
          <h2 class="nh-section-title">${esc(t("settings.sectionAbout"))}</h2>
          <div class="nh-card nh-card-clip">
            <div class="nh-setting-row">
              <div class="nh-setting-info">
                <div class="nh-setting-title">NetworkHelper</div>
                <div class="nh-setting-desc">${esc(t("settings.aboutDesc"))}</div>
              </div>
            </div>
            <div class="nh-setting-row">
              <span class="nh-setting-title">${esc(t("settings.nhctlVersionLabel"))}</span>
              <span class="mono tabular-nums select-text" style="color:var(--text-secondary)">${esc(nhctlVer)}</span>
            </div>
            <div class="nh-setting-row">
              <span class="nh-setting-title">${esc(t("settings.coreVersionLabel"))}</span>
              <span class="mono tabular-nums select-text" style="color:var(--text-secondary)">${esc(coreVer)}</span>
            </div>
            <div class="nh-setting-row">
              <span class="nh-setting-title">${esc(t("settings.platformLabel"))}</span>
              <span class="mono select-text" style="color:var(--text-secondary)">${esc(platformStr)}</span>
            </div>
            <div class="nh-setting-row">
              <span class="nh-setting-title">${esc(t("settings.sseStatusLabel"))}</span>
              <span class="nh-badge ${state.sseState === "live" ? "nh-badge-success" : "nh-badge-warn"}">${esc(t(`sse.${state.sseState}`))}</span>
            </div>
            <div class="nh-setting-row">
              <span class="nh-setting-title">${esc(t("settings.licenseLabel"))}</span>
              <span style="color:var(--text-secondary)">MITNC-1.0</span>
            </div>
            <div class="nh-setting-row">
              <div class="nh-setting-info">
                <div class="nh-setting-title">${esc(t("settings.backupTitle"))}</div>
                <div class="nh-setting-desc">${esc(t("settings.backupDesc"))}</div>
              </div>
              <div class="nh-setting-ctrl">
                <button type="button" class="nh-btn nh-btn-secondary nh-btn-sm" id="btnExportFullBackup">
                  ${icon("download", "", 13)}
                  <span>${esc(t("settings.backupExportBtn"))}</span>
                </button>
              </div>
            </div>
            ${aboutPathsHtml}
          </div>
        </section>
      </div>
    `;

    // Wire Appearance controls
    root.querySelectorAll("[data-theme-pref]").forEach((btn) => {
      btn.onclick = () => {
        if (W.setThemePreference) W.setThemePreference(btn.dataset.themePref);
        if (W.renderView) W.renderView();
      };
    });
    root.querySelectorAll("[data-accent-pick]").forEach((btn) => {
      btn.onclick = () => {
        if (W.setAccentPreference) W.setAccentPreference(btn.dataset.accentPick);
        if (W.renderView) W.renderView();
      };
    });
    if ($("settingsLangSelect")) {
      $("settingsLangSelect").onchange = async (e) => {
        const nextLang = String(e?.target?.value ?? $("settingsLangSelect").value ?? "en-US");
        if (W.setLanguagePreference) await W.setLanguagePreference(nextLang);
      };
    }

    // Wire Automation & Advanced forms
    if (snap) {
      bindSettingsFormControls("scheduler", ["scRef", "scHealth"], ["scAutoStart"]);
      if ($("scDiscard")) $("scDiscard").onclick = () => discardSettingsForm("scheduler");
      if ($("scSave")) $("scSave").onclick = () => saveSettingsForm("scheduler");
      if ($("btnSchedToggleRuntime")) {
        $("btnSchedToggleRuntime").onclick = async () => {
          const running = Boolean(state.snapshot?.scheduler?.running);
          if (running) {
            try {
              await api("POST", "/api/v1/scheduler/stop", {});
              toast(t("toast.schedulerUpdated"));
              await loadSnapshot();
            } catch (e) { toast(t("toast.actionFailed", { error: e.message }), true); }
          } else {
            const refSec = parseStrictInt($("scRef")?.value ?? "");
            const healthSec = parseStrictInt($("scHealth")?.value ?? "");
            if (!validSchedInterval(refSec) || !validSchedInterval(healthSec) || (refSec === 0 && healthSec === 0)) {
              showFormErrorDOM("scheduler", t("settings.validationSchedBothZero"));
              toast(t("settings.validationSchedBothZero"), true);
              return;
            }
            try {
              await api("POST", "/api/v1/scheduler/start", { refreshIntervalSec: refSec, healthCheckSec: healthSec });
              toast(t("toast.schedulerUpdated"));
              await loadSnapshot();
            } catch (e) { toast(t("toast.actionFailed", { error: e.message }), true); }
          }
        };
      }

      bindSettingsFormControls("speedTestSchedule", ["stInterval"], ["stEnabled", "stApply"]);
      if ($("stDiscard")) $("stDiscard").onclick = () => discardSettingsForm("speedTestSchedule");
      if ($("stSave")) $("stSave").onclick = () => saveSettingsForm("speedTestSchedule");
      if ($("stRunNow")) {
        $("stRunNow").onclick = async () => {
          try {
            await api("POST", "/api/v1/speed-test/run", {});
            toast(t("toast.speedTestStarted"), "info");
            await loadSnapshot();
          } catch (e) { toast(t("toast.actionFailed", { error: e.message }), true); }
        };
      }

      bindSettingsFormControls("ipAutoUpdate", ["ipInterval", "ipAttempts", "ipBackoff", "ipFeeds"], ["ipEnabled", "ipRefreshCF", "ipProbe", "ipApply"]);
      if ($("ipDiscard")) $("ipDiscard").onclick = () => discardSettingsForm("ipAutoUpdate");
      if ($("ipSave")) $("ipSave").onclick = () => saveSettingsForm("ipAutoUpdate");
      if ($("btnIpToggleRuntime")) {
        $("btnIpToggleRuntime").onclick = async () => {
          const running = Boolean(state.snapshot?.ipAutoUpdate?.running);
          try {
            await api("POST", running ? "/api/v1/ip-update/stop" : "/api/v1/ip-update/start", {});
            toast(t("toast.ipUpdateUpdated"));
            await loadSnapshot();
          } catch (e) { toast(t("toast.actionFailed", { error: e.message }), true); }
        };
      }
      if ($("ipRunNow")) {
        $("ipRunNow").onclick = async () => {
          try {
            const res = await api("POST", "/api/v1/ip-update/run", {});
            const lastErr = String(res?.lastError || "").trim();
            if (lastErr) toast(t("toast.actionFailed", { error: lastErr }), true);
            else toast(t("toast.ipUpdateDone"));
            await loadSnapshot();
          } catch (e) { toast(t("toast.actionFailed", { error: e.message }), true); }
        };
      }

      if ($("btnToggleAdvanced")) {
        $("btnToggleAdvanced").onclick = () => {
          state.settingsAdvancedOpen = !state.settingsAdvancedOpen;
          if (W.renderView) W.renderView();
        };
      }
      if (state.settingsAdvancedOpen) {
        bindSettingsFormControls("advanced", ["advPreferFamily", "advLogMaxMB", "advLogBackups", "advProxyRespTimeout", "advDnsListen"], ["advRefreshStartup", "advDnsEnabled"]);
        if ($("advDiscard")) $("advDiscard").onclick = () => discardSettingsForm("advanced");
        if ($("advSave")) $("advSave").onclick = () => saveSettingsForm("advanced");
      }

      if ($("btnToggleAboutPaths")) {
        $("btnToggleAboutPaths").onclick = () => {
          state.settingsAboutPathsOpen = !state.settingsAboutPathsOpen;
          if (W.renderView) W.renderView();
        };
      }
      const rpCopy = snap.info?.paths || {};
      const pathVals = [
        rpCopy.dataDir,
        rpCopy.configFile,
        rpCopy.rulesFile,
        rpCopy.stateFile,
        rpCopy.caDir,
        rpCopy.hostsFile || snap.hosts?.path,
        rpCopy.ipcAddress,
        snap.ca?.certPath,
        snap.logging?.filePath,
      ].filter(Boolean);
      root.querySelectorAll("[data-copy-path]").forEach((btn) => {
        btn.onclick = () => {
          const val = pathVals[Number(btn.dataset.copyPath)];
          if (val) copyText(val, t("common.copied"));
        };
      });
    }

    // Wire Core Persistence toggle (instant save & live detach transition)
    if ($("wPersistCore")) {
      $("wPersistCore").onclick = async () => {
        const sw = $("wPersistCore");
        if (!sw || sw.disabled) return;
        const next = !readSwitchChecked("wPersistCore");
        sw.disabled = true;
        try {
          state.webuiCfg = { ...DEFAULT_WEBUI_CFG, ...(await api("PATCH", "/webui/config", { persistCore: next })) };
          toast(t("toast.webuiSaved"));
          if (W.loadSnapshot) await W.loadSnapshot().catch(() => {});
          if (W.renderView) W.renderView();
        } catch (e) {
          toast(t("toast.actionFailed", { error: e.message }), true);
          sw.disabled = false;
        }
      };
    }

    // Wire WebUI Server & Auth controls
    const syncWebuiDraft = () => {
      state.webuiFormDraft = {
        listen: $("wListen")?.value ?? webuiCfg.listen,
        token: $("wToken")?.value ?? "",
        tlsCertFile: $("wTlsCert")?.value ?? "",
        tlsKeyFile: $("wTlsKey")?.value ?? "",
        allowLan: readSwitchChecked("wAllowLan"),
        trustProxy: readSwitchChecked("wTrustProxy"),
        requireAuth: readSwitchChecked("wRequireAuth"),
        autoCheckUpdates: readSwitchChecked("wAutoCheckUpdates"),
        clearToken: readSwitchChecked("wClearToken"),
      };
      state.webuiFormDirty = true;
      if ($("wDirtyBadge")) $("wDirtyBadge").classList.remove("hidden");
      updateDirtyIndicators();
    };
    ["wListen", "wToken", "wTlsCert", "wTlsKey"].forEach((id) => {
      const el = $(id);
      if (el) el.addEventListener("input", syncWebuiDraft);
    });
    if ($("wAllowLan")) {
      $("wAllowLan").onclick = () => {
        if ($("wAllowLan").disabled) return;
        const next = !readSwitchChecked("wAllowLan");
        writeSwitchChecked("wAllowLan", next);
        if (next) writeSwitchChecked("wRequireAuth", true);
        syncWebuiDraft();
      };
    }
    if ($("wTrustProxy")) {
      $("wTrustProxy").onclick = () => {
        if ($("wTrustProxy").disabled) return;
        writeSwitchChecked("wTrustProxy", !readSwitchChecked("wTrustProxy"));
        syncWebuiDraft();
      };
    }
    if ($("wRequireAuth")) {
      $("wRequireAuth").onclick = () => {
        if ($("wRequireAuth").disabled) return;
        writeSwitchChecked("wRequireAuth", !readSwitchChecked("wRequireAuth"));
        syncWebuiDraft();
      };
    }
    if ($("wClearToken")) {
      $("wClearToken").onclick = () => {
        if ($("wClearToken").disabled) return;
        writeSwitchChecked("wClearToken", !readSwitchChecked("wClearToken"));
        syncWebuiDraft();
      };
    }
    if ($("wAutoCheckUpdates")) {
      $("wAutoCheckUpdates").onclick = () => {
        writeSwitchChecked("wAutoCheckUpdates", !readSwitchChecked("wAutoCheckUpdates"));
        syncWebuiDraft();
      };
    }
    if ($("btnSaveWebUI")) {
      $("btnSaveWebUI").onclick = async () => {
        try {
          const payload = {
            autoCheckUpdates: readSwitchChecked("wAutoCheckUpdates"),
          };
          if (!(unauthLocked && webuiCfg.allowLan)) {
            payload.listen = ($("wListen")?.value || "").trim();
          }
          if (!(unauthLocked && webuiCfg.requireAuth)) {
            payload.requireAuth = readSwitchChecked("wRequireAuth");
          }
          if (!unauthLocked) {
            payload.allowLan = readSwitchChecked("wAllowLan");
            payload.trustProxy = readSwitchChecked("wTrustProxy");
            payload.clearToken = readSwitchChecked("wClearToken");
            payload.tlsCertFile = ($("wTlsCert")?.value || "").trim();
            payload.tlsKeyFile = ($("wTlsKey")?.value || "").trim();
          }
          const tokVal = ($("wToken")?.value || "").trim();
          if (tokVal && !payload.clearToken && !unauthLocked) {
            payload.token = tokVal;
          }
          state.webuiCfg = { ...DEFAULT_WEBUI_CFG, ...(await api("PATCH", "/webui/config", payload)) };
          state.webuiFormDirty = false;
          state.webuiFormDraft = null;
          updateDirtyIndicators();
          toast(t("toast.webuiSaved"));
          if (W.renderView) W.renderView();
        } catch (e) {
          toast(t("toast.actionFailed", { error: e.message }), true);
        }
      };
    }
    if ($("btnChangeToken")) {
      $("btnChangeToken").onclick = () => {
        if (W.openAuthModal) W.openAuthModal();
      };
    }
    if ($("btnSignOut")) {
      $("btnSignOut").onclick = () => {
        sessionStorage.removeItem("nh_webui_token");
        clearSessionState(true);
      };
    }

    // Wire Software Updates (Manual Check button)
    if ($("btnSettingsCheckUpdates")) {
      $("btnSettingsCheckUpdates").onclick = async () => {
        try {
          const info = await W.checkForUpdates({ refresh: true });
          if (W.openUpdateModal) W.openUpdateModal(info, "");
        } catch (e) {
          if (W.openUpdateModal) W.openUpdateModal(state.updateInfo, e.message);
        }
      };
    }
    if ($("btnSettingsDownloadUpdate")) {
      $("btnSettingsDownloadUpdate").onclick = () => {
        if (W.openUpdateModal) W.openUpdateModal(state.updateInfo, "");
      };
    }
    if ($("btnExportFullBackup")) {
      $("btnExportFullBackup").onclick = () => {
        const cfgSnap = state.snapshot?.config || {};
        const backupPayload = {
          schemaVersion: 1,
          exportedAt: new Date().toISOString(),
          nhctlVersion: state.webuiCfg?.version || "",
          coreVersion: state.snapshot?.info?.version || "",
          config: redactSecretsDeep(cfgSnap),
          rules: asArray(state.snapshot?.rules),
          subscriptions: redactSecretsDeep(asArray(state.snapshot?.subscriptions)),
          webuiConfig: redactSecretsDeep({
            listen: state.webuiCfg?.listen || "",
            allowLan: Boolean(state.webuiCfg?.allowLan),
            trustProxy: Boolean(state.webuiCfg?.trustProxy),
            requireAuth: Boolean(state.webuiCfg?.requireAuth),
            tokenConfigured: Boolean(state.webuiCfg?.tokenConfigured),
            tlsCertFile: state.webuiCfg?.tlsCertFile || "",
            tlsKeyFile: state.webuiCfg?.tlsKeyFile || "",
            persistCore: Boolean(state.webuiCfg?.persistCore),
            autoCheckUpdates: state.webuiCfg?.autoCheckUpdates !== false,
          }),
        };
        downloadFile("networkhelper-backup.json", JSON.stringify(backupPayload, null, 2) + "\n", "application/json;charset=utf-8");
        toast(t("toast.backupExported"));
      };
    }
  }

  Object.assign(W, {
    captureMountedFormDrafts,
    syncSettingsFormDrafts,
    saveSettingsForm,
    discardSettingsForm,
    updateLogsOutput,
    renderActivityPageView,
    renderSettingsView,
  });
})();
