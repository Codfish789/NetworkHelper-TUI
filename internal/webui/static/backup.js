(() => {
  const W = window.NH_WEBUI;
  const { state, t, asArray, api, toast, valuesEqual, loadSnapshot } = W;
  const MAX_BACKUP_BYTES = 5 * 1024 * 1024;
  const record = (v) => v !== null && typeof v === "object" && !Array.isArray(v);
  const bool = (v) => typeof v === "boolean";
  const integer = (v) => Number.isSafeInteger(v) && v >= 0;
  const intRange = (min, max) => (v) => integer(v) && v >= min && v <= max;
  const scheduleInterval = (v) => v === 0 || intRange(10, 604800)(v);
  const text = (v) => typeof v === "string";
  const list = (check, max = Infinity) => (v) => Array.isArray(v) && v.length <= max && v.every(check);
  const textList = (check, max) => list((v) => text(v) && check(v), max);
  const weight = (v) => Number.isFinite(v) && v >= 0 && v <= 1000;
  const identifier = (v) => text(v) && /^[a-zA-Z0-9._-]{1,64}$/.test(v);
  const https = (v) => text(v) && /^https:\/\/[^\s/]+(?:\/\S*)?$/i.test(v);
  const listen = (v) => text(v) && W.isValidLoopbackListen(v);
  const httpListen = (v) => text(v) && (v.trim().toLowerCase() === "off" || listen(v));
  const listenKey = (v) => v.trim().toLowerCase().replace(/^\[[\da-f:]+\]:/, "[::1]:");
  const systemDnsListen = (v) => W.isLoopbackPort53(v) &&
    ["127.0.0.1:53", "localhost:53", "[::1]:53"].includes(listenKey(v));
  const forwardListen = (v) => v === "" || listen(v);
  const interfaceName = (v) => text(v) && !W.validateOutboundInterface(v);
  const providerMap = (check) => (v) => record(v) &&
    Object.entries(v).every(([key, item]) => /^[a-z0-9][a-z0-9-]{1,31}$/.test(key) && check(item, key));
  const resolverKeys = ["type", "address", "name", "serverName", "enabled"];

  // One allowlist for export and import. Unlisted fields such as control,
  // credentials, webhook URLs, filesystem paths and unrestricted listeners
  // are never copied to a backup or forwarded to Core.
  const sections = {
    modes: { hostsOptimize: bool, sniGuard: bool },
    scheduler: { refreshIntervalSec: scheduleInterval, healthCheckSec: scheduleInterval, refreshOnStartup: bool, autoStart: bool },
    hosts: {
      mode: (v) => ["ip", "loopback"].includes(v),
      loopbackIP: (v) => text(v) && (v === "::1" || (v.startsWith("127.") && listen(`${v}:1`))),
      dualStackLoopback: bool, flushDns: bool, flushTimes: integer, backup: bool,
    },
    proxy: {
      enabled: bool, listen, httpListen, forwardListen,
      extraPorts: (v) => list(intRange(1, 65535), 8)(v) && new Set(v).size === v.length,
      blockQuic: bool, sniMode: (v) => ["auto", "real", "random", "empty", "fragment", "passthrough", "ech"].includes(v),
      idleTimeoutSec: integer, maxConnections: integer, responseHeaderTimeoutSec: intRange(0, 3600),
    },
    logging: {
      level: (v) => ["debug", "info", "warn", "error"].includes(v),
      maxFileMB: intRange(1, 100), maxBackups: intRange(1, 20), fileEnabled: bool,
    },
    probe: {
      timeoutMs: integer, concurrency: integer, samples: integer, rounds: integer,
      resolveConcurrency: integer, resolveTimeoutMs: integer, resolveEarlyExitMs: integer,
      icmp: bool, icmpTimeoutMs: integer, tlsCheck: bool, maxCandidatesPerRule: integer,
      maxTlsProbes: integer, sniRescue: bool, maxRescueTlsProbes: integer,
      preferFamily: (v) => ["dual", "ipv4", "ipv6", "ipv4_only", "ipv6_only"].includes(v),
      reuseWithinMinutes: integer, cloudflareOptimize: bool, cloudflareSource: (v) => v === "builtin" || https(v), cloudflareCacheDays: integer,
      cloudflareCustomIPs: textList(W.isValidPublicIP, 512),
      cdnCustomIPs: providerMap((items, provider) => list((item) => W.isValidProviderIP(provider, item), 512)(items)),
      cdnSources: providerMap(https),
    },
    speed: { enabled: bool, seconds: integer, maxBytes: integer, probeUrl: https },
    score: { latencyWeight: weight, speedWeight: weight },
    dnsServer: {
      enabled: bool, listen, autoConfigureSystemDns: bool,
      allowPrivateForward: bool, privateDomains: textList(W.isValidPrivateDomainSuffix, 64),
    },
    ipAutoUpdate: {
      enabled: bool, intervalSec: intRange(60, 604800), attemptsPerInterval: intRange(1, 120), retryBackoffSec: intRange(0, 3600),
      refreshCloudflarePool: bool, probeOnUpdate: bool, applyOnUpdate: bool, customFeedUrls: list(https, 32),
    },
    speedTestSchedule: { enabled: bool, intervalSec: intRange(60, 86400), applyOnSuccess: bool },
  };

  const scalarFields = {
    language: (v) => ["auto", "en-US", "zh-CN", "zh-TW", "ja-JP"].includes(v), outboundInterface: interfaceName, fallbackToSystem: bool,
    resolvers: list((v) => record(v) && ["doh", "dot", "udp", "system"].includes(v.type) &&
      (v.type === "system" || text(v.address)) &&
      Object.keys(v).every((k) => resolverKeys.includes(k) && (k === "enabled" ? bool(v[k]) : text(v[k])))),
  };

  function containsPlaceholder(value) {
    if (Array.isArray(value)) return value.some(containsPlaceholder);
    if (record(value)) return Object.values(value).some(containsPlaceholder);
    return text(value) && (/\[(?:REDACTED|HIDDEN)\]|\*{3,}/i.test(value) ||
      /[?&]redacted(?:[&#]|$)|\[redacted:max-depth\]/i.test(value) ||
      /:\/\/[^/\s]*@|[?&](?:token|key|password|api[_-]?key|auth|access_token|signature)=/i.test(value));
  }

  function pick(raw, fields, skipped) {
    const result = {};
    for (const [key, check] of Object.entries(fields)) {
      if (!Object.hasOwn(raw, key)) continue;
      const item = raw[key];
      if (check(item) && !containsPlaceholder(item)) result[key] = item;
      else skipped.count++;
    }
    return result;
  }

  function portableConfig(raw, skipped) {
    const out = pick(raw, scalarFields, skipped);
    for (const [section, fields] of Object.entries(sections)) {
      if (!record(raw[section])) continue;
      const safe = pick(raw[section], fields, skipped);
      // Core replaces whole lists and synchronizes the Cloudflare aliases.
      // Never clear the valid half of a pair if its companion was skipped.
      const discard = (...keys) => {
        for (const key of keys) {
          if (!Object.hasOwn(safe, key)) continue;
          delete safe[key];
          skipped.count++;
        }
      };
      if (section === "probe" && Object.hasOwn(raw.probe, "cloudflareCustomIPs") &&
          Object.hasOwn(raw.probe, "cdnCustomIPs")) {
        const legacy = safe.cloudflareCustomIPs;
        const providers = safe.cdnCustomIPs;
        if (!legacy || !providers || (providers.cloudflare !== undefined && !valuesEqual(legacy, providers.cloudflare))) {
          discard("cloudflareCustomIPs", "cdnCustomIPs");
        } else if (legacy.length && providers.cloudflare === undefined) {
          // The diff may omit an unchanged legacy list. Its values must also
          // appear in the replacement map or Core would clear the list.
          safe.cdnCustomIPs = { ...providers, cloudflare: legacy };
        }
      }
      if (section === "proxy") {
        const listeners = [safe.listen, safe.httpListen].filter(listen).map(listenKey);
        if (listeners.length === 2 && listeners[0] === listeners[1]) discard("listen", "httpListen");
        if (safe.forwardListen) {
          const key = listenKey(safe.forwardListen);
          if (listeners.includes(key)) discard("forwardListen");
          listeners.push(key);
        }
        if (safe.extraPorts && listeners.some((addr) => safe.extraPorts.includes(Number(addr.slice(addr.lastIndexOf(":") + 1))))) {
          discard("extraPorts");
        }
      }
      if (section === "dnsServer" && safe.autoConfigureSystemDns &&
          Object.hasOwn(raw.dnsServer, "listen") && !systemDnsListen(safe.listen)) {
        discard("autoConfigureSystemDns");
      }
      if (Object.keys(safe).length) out[section] = safe;
      skipped.count += Object.keys(raw[section]).filter((key) => !Object.hasOwn(fields, key)).length;
    }
    skipped.count += Object.keys(raw).filter((k) => !Object.hasOwn(sections, k) && !Object.hasOwn(scalarFields, k)).length;
    return out;
  }

  function configPatch(config, current) {
    const patch = {};
    for (const [key, value] of Object.entries(config)) {
      if (Object.hasOwn(scalarFields, key)) {
        if (!valuesEqual(current[key], value)) patch[key] = value;
        continue;
      }
      for (const [field, next] of Object.entries(value)) {
        if (valuesEqual(current[key]?.[field], next)) continue;
        const upper = field[0].toUpperCase() + field.slice(1);
        if (key === "proxy") patch[`proxy${upper}`] = next;
        else if (key === "logging") patch[`log${upper}`] = next;
        else if (key === "scheduler" || key === "modes") patch[field] = next;
        else if (key === "hosts" && field === "mode") patch.hostsMode = next;
        else if (key === "hosts" && field === "loopbackIP") patch.loopbackIP = next;
        else if (key === "probe" && ["cloudflareCustomIPs", "cdnCustomIPs", "cdnSources", "preferFamily", "cloudflareOptimize"].includes(field)) patch[field] = next;
        else (patch[key] ??= {})[field] = next;
      }
    }
    return patch;
  }

  const ruleFields = {
    id: identifier, name: text, group: text, enabled: bool, domains: textList(W.isValidRuleDomain),
    resolveDomains: textList(W.isValidExactDomain), staticIPs: textList(W.isValidPublicIP), port: (v) => integer(v) && v <= 65535,
    probeUrl: text, forceCloudflare: bool, sniMode: text, mode: text, preferFamily: text,
    tlsCheck: bool, cdnProvider: text, customSni: text, excludeDomains: textList(W.isValidRuleDomain), note: text,
  };
  const subscriptionFields = {
    id: identifier, name: text, url: https, enabled: bool, updateIntervalSec: integer, autoApply: bool,
    groupPrefix: text, expectedSha256: text, ed25519PublicKey: text, signature: text,
  };

  function cleanRecords(entries, fields, skipped, exporting = false) {
    const seen = new Set();
    const result = [];
    for (const entry of entries) {
      if (!record(entry)) throw new Error(t("settings.backupImportInvalid"));
      if (fields === ruleFields && (entry.builtin || entry.subscriptionId)) {
        if (!exporting) skipped.count++;
        continue;
      }
      const before = skipped.count;
      const clean = pick(entry, fields, skipped);
      // Never upsert a partial record that could erase omitted fields on an
      // existing rule or subscription (including redacted signing metadata).
      if (before !== skipped.count || !clean.id || !clean.name?.trim() || seen.has(clean.id) ||
          (fields === ruleFields ? (!clean.domains?.length || clean.group?.trim() === "*") : !clean.url)) {
        skipped.count = before + 1;
        continue;
      }
      clean.enabled ??= true;
      result.push(clean);
      seen.add(clean.id);
    }
    return result;
  }

  function buildConfigBackup(snapshot) {
    if (!snapshot) throw new Error(t("settings.draftExpired"));
    const skipped = { count: 0 };
    const cfg = snapshot.config || {};
    // Core omits empty/false values for these fields, but they must survive
    // a round-trip onto a target where an override is already enabled.
    const coreConfig = portableConfig({
      ...cfg, outboundInterface: cfg.outboundInterface ?? "",
      modes: cfg.modes || snapshot.modes || {},
      hosts: { dualStackLoopback: false, ...cfg.hosts },
      proxy: { forwardListen: "", extraPorts: [], blockQuic: false, ...cfg.proxy },
      ...(record(cfg.probe) && {
        probe: {
          cloudflareCustomIPs: cfg.probe.cdnCustomIPs?.cloudflare ?? [],
          cdnCustomIPs: cfg.probe.cloudflareCustomIPs?.length ? { cloudflare: cfg.probe.cloudflareCustomIPs } : {},
          cdnSources: {}, ...cfg.probe,
        },
      }),
      ...(record(cfg.dnsServer) && { dnsServer: { privateDomains: [], ...cfg.dnsServer } }),
      ...(record(cfg.ipAutoUpdate) && { ipAutoUpdate: { customFeedUrls: [], ...cfg.ipAutoUpdate } }),
    }, skipped);
    return {
      formatVersion: 1, source: "webui", exportedAt: new Date().toISOString(),
      coreConfig, customRules: cleanRecords(asArray(snapshot.rules), ruleFields, skipped, true),
      subscriptions: cleanRecords(asArray(snapshot.subscriptions), subscriptionFields, skipped, true),
      customPresets: W.loadCustomPresets(),
      webuiConfig: { basePath: W.BASE_PATH, autoCheckUpdates: state.webuiCfg.autoCheckUpdates !== false },
    };
  }

  function serializeConfigBackup(backup) {
    const pretty = JSON.stringify(backup, null, 2) + "\n";
    if (W.utf8ByteLength(pretty) <= MAX_BACKUP_BYTES) return pretty;
    const compact = JSON.stringify(backup);
    if (W.utf8ByteLength(compact) > MAX_BACKUP_BYTES) throw new Error(t("settings.backupTooLarge"));
    return compact;
  }

  function parseConfigBackup(text, snapshot) {
    const fail = () => { throw new Error(t("settings.backupImportInvalid")); };
    if (!snapshot || typeof text !== "string" || W.utf8ByteLength(text) > MAX_BACKUP_BYTES) fail();
    let root;
    try { root = JSON.parse(text); } catch { fail(); }
    if (!record(root)) fail();
    const legacy = root.formatVersion === undefined && root.schemaVersion === 1 &&
      record(root.config) && Array.isArray(root.rules);
    if (!legacy && (root.formatVersion !== 1 || (root.source !== undefined && !["webui", "desktop"].includes(root.source)))) fail();
    const cfg = legacy ? root.config : root.coreConfig;
    const rules = legacy ? root.rules : root.customRules;
    const presets = root.customPresets ?? root.desktopPrefs?.customPresets;
    if ((cfg !== undefined && !record(cfg)) || (root.desktopPrefs !== undefined && !record(root.desktopPrefs)) ||
        [rules, root.subscriptions, presets].some((v) => v !== undefined && !Array.isArray(v))) fail();
    if (cfg === undefined && rules === undefined && root.subscriptions === undefined && presets === undefined) fail();
    const skipped = { count: 0 };
    const cleanPresets = presets === undefined ? undefined : W.sanitizeCustomPresets(presets);
    if (presets && (cleanPresets.length !== presets.length || presets.some((p) =>
      [p?.groups, p?.ruleIds].some((items) => items !== undefined &&
        (!Array.isArray(items) || items.some((s) => typeof s !== "string" || /[\x00-\x1f\x7f]/.test(s))))))) fail();
    const reserved = new Set(asArray(snapshot.rules).filter((r) => r.builtin || r.subscriptionId).map((r) => r.id));
    const customRules = cleanRecords(rules || [], ruleFields, skipped).filter((r) => {
      if (!reserved.has(r.id)) return true;
      skipped.count++;
      return false;
    });
    const subscriptions = cleanRecords(root.subscriptions || [], subscriptionFields, skipped);
    const config = configPatch(portableConfig(cfg || {}, skipped), snapshot.config || {});
    const summary = {
      settings: Object.keys(config).length, rules: customRules.length, subs: subscriptions.length,
      presets: cleanPresets?.length ?? "—", skipped: skipped.count,
    };
    // Capture immutable target identifiers at preview time. A later sign-in,
    // instance restart or change of data directory invalidates this plan.
    const target = {
      epoch: state.sessionEpoch, instanceId: snapshot.info?.instanceId, key: W.customPresetsKey(snapshot),
      configVersion: snapshot.configVersion, rulesVersion: snapshot.rulesVersion,
    };
    return { config, customRules, subscriptions, presets: cleanPresets, summary, target };
  }

  async function restoreConfigBackup(plan, snapshot) {
    const { config, customRules, subscriptions, presets } = plan;
    const counts = { settings: 0, rules: 0, subs: 0, presets: 0, skipped: plan.summary.skipped };
    const { target } = plan;
    const ensureTarget = (current, versionKey) => {
      if (!target.instanceId || target.epoch !== state.sessionEpoch ||
          target.instanceId !== current?.info?.instanceId || target.key !== W.customPresetsKey(current) ||
          (versionKey && (!Number.isSafeInteger(target[versionKey]) || target[versionKey] !== current[versionKey]))) {
        throw new Error(t("settings.draftExpired"));
      }
    };
    const write = async (method, path, body, versionKey) => {
      for (let attempt = 0; ; attempt++) {
        ensureTarget(state.snapshot, versionKey);
        try {
          return await api(method, path, body);
        } catch (err) {
          // Only a confirmed quota rejection proves the write was not applied.
          // Never retry a timeout, missing reply or generic proxy error.
          const wait = err?.details?.retryAfterSec;
          if (attempt >= 2 || err?.status !== 429 || err.code !== "RATE_LIMITED" || err.retryable !== true ||
              !Number.isInteger(wait) || wait < 1 || wait > 5) throw err;
          ensureTarget(state.snapshot, versionKey);
          await new Promise((resolve) => setTimeout(resolve, wait * 1000));
          ensureTarget(state.snapshot, versionKey);
          const live = await api("GET", "/api/v1/snapshot");
          ensureTarget(live, versionKey);
        }
      }
    };
    let failure = null;
    try {
      ensureTarget(snapshot);
      ensureTarget(state.snapshot);
      // Refuse a known stale rule revision before committing unrelated settings.
      if (customRules.length) ensureTarget(state.snapshot, "rulesVersion");
      if (Object.keys(config).length) {
        await write("PATCH", "/api/v1/config", { expectedVersion: target.configVersion, ...config }, "configVersion");
        counts.settings = Object.keys(config).length;
      }
      if (customRules.length) {
        const result = await write("POST", "/api/v1/rules/restore",
          { expectedVersion: target.rulesVersion, rules: customRules }, "rulesVersion");
        if (Number.isSafeInteger(result?.imported) && result.imported >= 0 && result.imported <= customRules.length) {
          counts.rules = result.imported;
        }
        if (counts.rules !== customRules.length) throw new Error(t("settings.backupRuleCountMismatch"));
      }
      for (const sub of subscriptions) {
        await write("POST", "/api/v1/subscriptions", sub);
        counts.subs++;
      }
      ensureTarget(state.snapshot);
      if (presets !== undefined) {
        counts.presets = W.saveCustomPresets(presets).length;
      }
    } catch (err) {
      failure = err;
      counts.skipped += plan.summary.settings - counts.settings + customRules.length - counts.rules +
        subscriptions.length - counts.subs + (presets?.length || 0) - counts.presets;
    }
    const summary = t("toast.backupImported", counts);
    toast(failure ? `${summary} ${failure.message}` : summary, failure ? true : counts.skipped ? "warn" : false);
    if (target.epoch === state.sessionEpoch && target.instanceId === state.snapshot?.info?.instanceId) await loadSnapshot();
    return true;
  }

  Object.assign(W, { MAX_BACKUP_BYTES, buildConfigBackup, serializeConfigBackup, parseConfigBackup, restoreConfigBackup });
})();
