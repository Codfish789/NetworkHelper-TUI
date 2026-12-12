import test from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import vm from "node:vm";
import { execFileSync } from "node:child_process";
import { fileURLToPath } from "node:url";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const staticDir = path.join(__dirname, "static");

function loadStaticScript(ctx, filename) {
  const fullPath = path.join(staticDir, filename);
  const src = fs.readFileSync(fullPath, "utf8");
  vm.runInContext(src, ctx, { filename: fullPath });
}

function createMockEnv({ fetchImpl } = {}) {
  const elements = new Map();
  const bodyChildren = [];
  const appendedLog = [];
  const removedLog = [];
  const revokedUrls = [];

  class FakeClassList {
    constructor(el) {
      this.el = el;
      this.set = new Set();
    }
    add(...cls) { cls.forEach((c) => this.set.add(c)); }
    remove(...cls) { cls.forEach((c) => this.set.delete(c)); }
    contains(c) { return this.set.has(c); }
  }

  class FakeElement {
    constructor(tag = "div", id = "") {
      this.tagName = tag.toUpperCase();
      this.id = id;
      this.value = "";
      this.checked = false;
      this.disabled = false;
      this.textContent = "";
      this._innerHTML = "";
      this.style = {};
      this.dataset = {};
      this.className = "";
      this.classList = new FakeClassList(this);
      this.listeners = {};
      this.clicked = false;
      this.removed = false;
      this.children = [];
      this.subElements = [];
    }
    set innerHTML(html) {
      for (const prev of this.subElements) {
        if (prev.id && elements.get(prev.id) === prev) {
          elements.delete(prev.id);
        }
      }
      this._innerHTML = String(html);
      this.subElements = [];
      // Register elements with id="..." and data-* attributes found in markup for test wiring.
      const tagRe = /<(input|select|button|textarea|div|span|h3)\b([^>]*)>/gi;
      let m;
      while ((m = tagRe.exec(this._innerHTML)) !== null) {
        const tag = m[1].toLowerCase();
        const attrs = m[2] || "";
        const idMatch = attrs.match(/\bid="([^"]+)"/);
        const el = new FakeElement(tag, idMatch ? idMatch[1] : "");
        const valMatch = attrs.match(/\bvalue="([^"]*)"/);
        if (valMatch) el.value = valMatch[1];
        if (/\bchecked\b/.test(attrs)) el.checked = true;
        if (/\bdisabled\b/.test(attrs)) el.disabled = true;
        const dataRe = /\bdata-([a-z0-9-]+)="([^"]*)"/gi;
        let dm;
        while ((dm = dataRe.exec(attrs)) !== null) {
          const camel = dm[1].replace(/-([a-z])/g, (_, ch) => ch.toUpperCase());
          el.dataset[camel] = dm[2];
        }
        if (tag === "select") {
          const after = this._innerHTML.slice(m.index);
          const endIdx = after.indexOf("</select>");
          const block = endIdx >= 0 ? after.slice(0, endIdx) : after;
          const optMatch = block.match(/<option\b[^>]*value="([^"]+)"[^>]*\bselected\b/i);
          if (optMatch) el.value = optMatch[1];
        }
        if (idMatch) {
          elements.set(idMatch[1], el);
        }
        this.subElements.push(el);
      }
    }
    get innerHTML() {
      return this._innerHTML;
    }
    appendChild(child) {
      this.children.push(child);
      return child;
    }
    remove() {
      this.removed = true;
      removedLog.push(this);
    }
    click() {
      this.clicked = true;
    }
    focus() {}
    addEventListener(ev, fn) {
      (this.listeners[ev] ||= []).push(fn);
    }
    querySelectorAll(sel) {
      const m = sel.match(/^\[data-([a-z0-9-]+)\]$/);
      if (!m) return [];
      const camel = m[1].replace(/-([a-z])/g, (_, ch) => ch.toUpperCase());
      return this.subElements.filter((el) => Object.prototype.hasOwnProperty.call(el.dataset, camel));
    }
    contains() {
      return false;
    }
  }

  for (const id of [
    "viewContainer", "coreVersion", "modeBadge", "hostsBadge", "jobBanner",
    "jobTitle", "jobMessage", "jobBar", "sseBadge", "toastStack",
    "modalBackdrop", "modalTitle", "modalBody", "modalFoot",
    "tuiVersion", "btnCheckUpdate", "updateAvailableDot",
  ]) {
    elements.set(id, new FakeElement("div", id));
  }

  const storage = new Map();
  const localMap = new Map();
  const document = {
    activeElement: null,
    documentElement: { lang: "en-US", setAttribute() {} },
    body: {
      appendChild(el) {
        bodyChildren.push(el);
        appendedLog.push(el);
        return el;
      },
    },
    getElementById(id) {
      return elements.get(id) || null;
    },
    createElement(tag) {
      return new FakeElement(tag);
    },
    querySelectorAll() {
      return [];
    },
    addEventListener() {},
  };

  const sseEvents = [];
  const sseListeners = new Map();
  class FakeEventSource {
    constructor(url) {
      this.url = url;
      this.closed = false;
    }
    addEventListener(evType, fn) {
      sseEvents.push(evType);
      sseListeners.set(evType, fn);
    }
    close() { this.closed = true; }
  }

  const ctxObj = {
    console,
    setTimeout: (fn) => { return { fn }; },
    clearTimeout: () => {},
    URLSearchParams,
    Blob,
    URL: {
      createObjectURL: () => "blob:mock-download",
      revokeObjectURL: (u) => revokedUrls.push(u),
    },
    EventSource: FakeEventSource,
    document,
    navigator: { language: "en-US" },
    location: { hash: "", pathname: "/", search: "" },
    history: { replaceState() {} },
    confirm: () => true,
    sessionStorage: {
      getItem: (k) => (storage.has(k) ? storage.get(k) : null),
      setItem: (k, v) => storage.set(k, String(v)),
      removeItem: (k) => storage.delete(k),
    },
    localStorage: {
      getItem: (k) => (localMap.has(k) ? localMap.get(k) : null),
      setItem: (k, v) => localMap.set(k, String(v)),
    },
    fetch: fetchImpl || (async () => ({ ok: true, status: 200, text: async () => "{}" })),
  };
  ctxObj.window = ctxObj;
  const ctx = vm.createContext(ctxObj);
  loadStaticScript(ctx, "i18n.js");
  loadStaticScript(ctx, "api.js");
  loadStaticScript(ctx, "modals.js");
  loadStaticScript(ctx, "views_core.js");
  loadStaticScript(ctx, "views_ops.js");
  return { ctx, window: ctxObj, elements, appendedLog, removedLog, revokedUrls, storage, sseEvents, sseListeners };
}

test("all WebUI static JS files pass node --check syntax validation", () => {
  const files = fs.readdirSync(staticDir).filter((f) => f.endsWith(".js")).sort();
  assert.ok(files.length >= 6, "expected modular WebUI JS assets");
  for (const file of files) {
    execFileSync(process.execPath, ["--check", path.join(staticDir, file)], { stdio: "pipe" });
  }
});

test("4-locale WebUI i18n catalog has 100% key parity and non-empty strings", () => {
  const { window } = createMockEnv();
  const msgs = window.NH_I18N.MESSAGES;
  const baseKeys = Object.keys(msgs["en-US"]).sort();
  assert.ok(baseKeys.length > 100);
  for (const loc of ["en-US", "zh-CN", "zh-TW", "ja-JP"]) {
    const keys = Object.keys(msgs[loc]).sort();
    assert.deepEqual(keys, baseKeys, `key mismatch in locale ${loc}`);
    for (const k of keys) {
      assert.equal(typeof msgs[loc][k], "string");
      assert.ok(msgs[loc][k].trim().length > 0, `empty translation for ${loc}.${k}`);
    }
  }
});

test("zero-time guards reject 0001-01-01 timestamps and accept valid ISO timestamps", () => {
  const { window } = createMockEnv();
  const { isValidTimestamp, formatTimestamp } = window.NH_WEBUI;
  assert.equal(isValidTimestamp("0001-01-01T00:00:00Z"), false);
  assert.equal(isValidTimestamp("0001-01-01T00:00:00+00:00"), false);
  assert.equal(isValidTimestamp(""), false);
  assert.equal(isValidTimestamp(null), false);
  assert.equal(isValidTimestamp("2026-12-05T10:20:30Z"), true);
  assert.equal(formatTimestamp("0001-01-01T00:00:00Z"), "");
  assert.equal(formatTimestamp("2026-12-05T10:20:30Z"), "2026-12-05 10:20:30");
});

test("views_core: Overview avoids empty (), Rules has Enable/Disable All (*), Subscriptions guards zero time, Export appends/removes <a>", async () => {
  const calls = [];
  const { window, elements, appendedLog, removedLog } = createMockEnv({
    fetchImpl: async (url, init = {}) => {
      calls.push({ method: init.method || "GET", url, body: init.body ? JSON.parse(init.body) : undefined });
      if (url === "/api/v1/rules/export") {
        return { ok: true, status: 200, text: async () => "rules: []\n" };
      }
      if (url === "/api/v1/snapshot") {
        return { ok: true, status: 200, text: async () => JSON.stringify(window.NH_WEBUI.state.snapshot) };
      }
      return { ok: true, status: 200, text: async () => "{}" };
    },
  });
  const W = window.NH_WEBUI;
  W.state.snapshot = {
    configVersion: 3,
    info: { version: "1.2.0", os: "linux", arch: "amd64" },
    modes: { hostsOptimize: true, sniGuard: false, effectiveMode: "hosts_optimize" },
    config: { proxy: { listen: "127.0.0.1:443", sniMode: "" } },
    hosts: { path: "/etc/hosts", mode: "ip", entryCount: 0, writable: true, entries: [] },
    proxy: { running: false, listen: "127.0.0.1:443", sniMode: "" },
    scheduler: { running: false, runCount: 0, healthCount: 0 },
    rules: [{ id: "r1", name: "Rule 1", group: "Steam", enabled: true, domains: ["example.com"] }],
    groups: [{ name: "Steam", total: 1, enabled: 1 }],
    subscriptions: [{ id: "s1", name: "Sub 1", url: "https://example.com/s.yaml", enabled: true, lastSuccessAt: "0001-01-01T00:00:00Z" }],
  };
  const root = elements.get("viewContainer");

  // Overview must NOT render "127.0.0.1:443 ()"
  W.renderOverviewView(root);
  assert.ok(!root.innerHTML.includes("()"), `unexpected empty () in Overview: ${root.innerHTML}`);

  // Subscriptions must NOT render "0001-01-01"
  W.renderSubscriptionsView(root);
  assert.ok(!root.innerHTML.includes("0001-01-01"), "zero timestamp leaked in Subscriptions view");
  assert.ok(root.innerHTML.includes("ready"), "expected ready badge for zero lastSuccessAt");

  // Rules Enable All / Disable All post group: "*"
  W.renderRulesView(root);
  await elements.get("btnRulesEnableAll").onclick();
  await elements.get("btnRulesDisableAll").onclick();
  const toggles = calls.filter((c) => c.url === "/api/v1/rules/group-toggle");
  assert.equal(toggles.length, 2);
  assert.deepEqual(toggles[0].body, { group: "*", enabled: true });
  assert.deepEqual(toggles[1].body, { group: "*", enabled: false });

  // Export YAML appends & removes temporary <a> cleanly
  await elements.get("btnRuleExport").onclick();
  assert.equal(appendedLog.length, 1);
  assert.equal(appendedLog[0].tagName, "A");
  assert.equal(appendedLog[0].clicked, true);
  assert.equal(removedLog.length, 1);
});

test("views_ops: Proxy SNI dropdown binds to config.proxy.sniMode, locks Stop under SNI Guard, guards zero CA expiry, and supports 6 CDN tabs including Bunny CDN with per-provider and all refresh", async () => {
  const patches = [];
  const postUrls = [];
  const { window, elements } = createMockEnv({
    fetchImpl: async (url, init = {}) => {
      if (init.method === "PATCH" && url === "/api/v1/config") {
        patches.push(JSON.parse(init.body));
        return { ok: true, status: 200, text: async () => `{"version":8}` };
      }
      if (init.method === "POST") {
        postUrls.push(url);
        return { ok: true, status: 200, text: async () => `{}` };
      }
      if (url === "/api/v1/snapshot") {
        return { ok: true, status: 200, text: async () => JSON.stringify(window.NH_WEBUI.state.snapshot) };
      }
      return { ok: true, status: 200, text: async () => "{}" };
    },
  });
  const W = window.NH_WEBUI;
  W.renderView = () => W.renderProxyView(elements.get("viewContainer"));
  W.state.snapshot = {
    configVersion: 7,
    info: { version: "1.3.0", os: "linux", arch: "amd64" },
    modes: { hostsOptimize: true, sniGuard: true, effectiveMode: "combined" },
    config: {
      proxy: { sniMode: "random" },
      probe: { cdnCustomIPs: { cloudflare: ["104.16.0.1"] } },
    },
    hosts: { path: "/etc/hosts", mode: "loopback", entryCount: 1, writable: true, entries: [] },
    proxy: { running: true, listen: "127.0.0.1:443", sniMode: "auto", restartRequired: true, httpsRequests: 5, tunneledConns: 1, certCacheSize: 2 },
    ca: { exists: false, systemTrusted: false, notAfter: "0001-01-01T00:00:00Z", certPath: "/tmp/ca.pem" },
    cloudflare: {
      enabled: true,
      poolSize: 20,
      source: "https://www.cloudflare.com/ips-v4",
      origin: "cache",
      customIps: ["104.16.0.1"],
      providers: [
        { id: "cloudflare", name: "Cloudflare", source: "https://www.cloudflare.com/ips-v4", origin: "cache", poolSize: 20, customIps: ["104.16.0.1"], updatedAt: "2026-12-05T10:00:00Z" },
        { id: "fastly", name: "Fastly", source: "https://api.fastly.com/public-ip-list", origin: "remote", poolSize: 12, customIps: [], updatedAt: "0001-01-01T00:00:00Z" },
        { id: "cloudfront", name: "AWS CloudFront", source: "https://d7uri8nf7uskq.cloudfront.net/tools/list-cloudfront-ips", origin: "builtin", poolSize: 10, customIps: [] },
        { id: "akamai", name: "Akamai", origin: "builtin", poolSize: 8, customIps: [] },
        { id: "gcore", name: "Gcore", source: "https://api.gcore.com/cdn/public-ip-list", origin: "remote", poolSize: 6, customIps: [] },
        { id: "bunny", name: "Bunny CDN", source: "https://api.bunny.net/system/edgeserverlist", origin: "remote", poolSize: 64, customIps: [], updatedAt: "2026-12-05T12:34:56Z" },
      ],
    },
  };
  const root = elements.get("viewContainer");
  W.renderProxyView(root);

  // M-18: SNI dropdown reflects configured snapshot.config.proxy.sniMode ("random"), NOT stale proxy.sniMode ("auto")!
  assert.equal(elements.get("selProxySniMode").value, "random");

  // M-15: Proxy Stop is disabled when modes.sniGuard && proxy.running.
  assert.equal(elements.get("pStop").disabled, true);

  // M-9: Zero CA notAfter must NOT render 0001-01-01.
  assert.ok(!root.innerHTML.includes("0001-01-01"), "zero ca.notAfter leaked");

  // All 6 CDN provider tabs exist including Bunny CDN ("bunny").
  assert.ok(root.innerHTML.includes("Cloudflare Edge IP"));
  const tabs = root.querySelectorAll("[data-cdn-tab]");
  assert.deepEqual(tabs.map((b) => b.dataset.cdnTab), ["cloudflare", "fastly", "cloudfront", "akamai", "gcore", "bunny"]);

  // Switch to Bunny CDN tab -> displays origin badge ("remote"), source URL, valid updatedAt, and refreshes ?provider=bunny + all!
  tabs.find((b) => b.dataset.cdnTab === "bunny").onclick();
  assert.ok(root.innerHTML.includes("Bunny CDN Edge IP"));
  assert.ok(root.innerHTML.includes("https://api.bunny.net/system/edgeserverlist"));
  assert.ok(root.innerHTML.includes("2026-12-05 12:34:56"));
  await elements.get("cfRefreshProvider").onclick();
  await elements.get("cfRefresh").onclick();
  assert.ok(postUrls.includes("/api/v1/cloudflare/refresh?provider=bunny"));
  assert.ok(postUrls.includes("/api/v1/cloudflare/refresh"));

  // Switch to Fastly tab -> zero updatedAt must NOT render 0001-01-01; save preserves Cloudflare in cdnCustomIPs.
  root.querySelectorAll("[data-cdn-tab]").find((b) => b.dataset.cdnTab === "fastly").onclick();
  assert.ok(root.innerHTML.includes("Fastly Edge IP"));
  assert.ok(!root.innerHTML.includes("0001-01-01"), "zero provider updatedAt leaked");
  elements.get("cfCustomIPs").value = "151.101.1.69, 199.232.69.194";
  await elements.get("cfSaveIPs").onclick();
  assert.equal(patches.length, 1);
  assert.deepEqual(patches[0], {
    expectedVersion: 7,
    cdnCustomIPs: {
      cloudflare: ["104.16.0.1"],
      fastly: ["151.101.1.69", "199.232.69.194"],
    },
  });

  // Switch back to Cloudflare tab -> saving sends BOTH cdnCustomIPs and cloudflareCustomIPs.
  root.querySelectorAll("[data-cdn-tab]").find((b) => b.dataset.cdnTab === "cloudflare").onclick();
  elements.get("cfCustomIPs").value = "104.16.0.9";
  await elements.get("cfSaveIPs").onclick();
  assert.equal(patches.length, 2);
  assert.deepEqual(patches[1].cloudflareCustomIPs, ["104.16.0.9"]);
  assert.deepEqual(patches[1].cdnCustomIPs.cloudflare, ["104.16.0.9"]);
});

test("views_core: Manual Hosts Editor loads raw hosts, quick-adds IP+Domain, saves via PUT with expectedDigest, and shows inline error feedback", async () => {
  let failSave = false;
  const putCalls = [];
  const { window, elements } = createMockEnv({
    fetchImpl: async (url, init = {}) => {
      if (url === "/api/v1/hosts/raw" && (!init.method || init.method === "GET")) {
        return {
          ok: true,
          status: 200,
          text: async () => JSON.stringify({
            path: "/etc/hosts",
            writable: true,
            digest: "sha256-initial-digest",
            sizeBytes: 20,
            content: "127.0.0.1 localhost\n",
          }),
        };
      }
      if (url === "/api/v1/hosts/raw" && init.method === "PUT") {
        putCalls.push(JSON.parse(init.body));
        if (failSave) {
          return {
            ok: false,
            status: 409,
            text: async () => JSON.stringify({ error: { code: "CONFLICT", message: "hosts digest mismatch" } }),
          };
        }
        return { ok: true, status: 200, text: async () => JSON.stringify({ action: "manual", success: true }) };
      }
      if (url === "/api/v1/snapshot") {
        return { ok: true, status: 200, text: async () => JSON.stringify(window.NH_WEBUI.state.snapshot) };
      }
      return { ok: true, status: 200, text: async () => "[]" };
    },
  });
  const W = window.NH_WEBUI;
  const root = elements.get("viewContainer");
  W.renderView = () => W.renderOverviewView(root);
  W.state.snapshot = {
    configVersion: 4,
    info: { version: "1.3.0", os: "linux", arch: "amd64" },
    modes: { hostsOptimize: true, sniGuard: false, effectiveMode: "hosts_optimize" },
    hosts: { path: "/etc/hosts", mode: "ip", entryCount: 0, writable: true, entries: [] },
    proxy: { running: false, listen: "127.0.0.1:443", sniMode: "auto" },
    scheduler: { running: false, runCount: 0, healthCount: 0 },
    rules: [],
    groups: [],
  };
  W.renderOverviewView(root);

  // Load raw hosts
  await elements.get("btnHostsRawLoad").onclick();
  assert.equal(elements.get("hostsRawContent").value, "127.0.0.1 localhost\n");

  // Quick-add appends IP + Domain
  elements.get("hostsQuickIp").value = "104.16.0.1";
  elements.get("hostsQuickDomain").value = "manual.example";
  elements.get("btnHostsQuickAdd").onclick();
  assert.equal(elements.get("hostsRawContent").value, "127.0.0.1 localhost\n104.16.0.1 manual.example\n");

  // Save sends PUT /api/v1/hosts/raw with expectedDigest + createBackup + flushDns
  await elements.get("btnHostsRawSave").onclick();
  assert.equal(putCalls.length, 1);
  assert.deepEqual(putCalls[0], {
    content: "127.0.0.1 localhost\n104.16.0.1 manual.example\n",
    expectedDigest: "sha256-initial-digest",
    createBackup: true,
    flushDns: true,
  });

  // Save error shows inline error feedback without losing edits!
  failSave = true;
  elements.get("hostsRawContent").value = "127.0.0.1 localhost\n1.2.3.4 keep-me.test\n";
  await elements.get("btnHostsRawSave").onclick();
  assert.ok(elements.get("hostsRawFeedback").textContent.includes("hosts digest mismatch"));
  assert.equal(elements.get("hostsRawContent").value, "127.0.0.1 localhost\n1.2.3.4 keep-me.test\n");
});

test("views_ops & api: Scheduled Speed Test card guards zero timestamps, saves config, runs/starts/stops, and SSE listens for speedtest.event", async () => {
  const calls = [];
  const { window, elements, sseEvents } = createMockEnv({
    fetchImpl: async (url, init = {}) => {
      calls.push({ method: init.method || "GET", url, body: init.body ? JSON.parse(init.body) : undefined });
      if (url === "/api/v1/snapshot") {
        return { ok: true, status: 200, text: async () => JSON.stringify(window.NH_WEBUI.state.snapshot) };
      }
      return { ok: true, status: 200, text: async () => "{}" };
    },
  });
  const W = window.NH_WEBUI;
  const root = elements.get("viewContainer");
  W.state.snapshot = {
    configVersion: 12,
    eventCursor: 5,
    info: { version: "1.3.0", os: "linux", arch: "amd64" },
    modes: { hostsOptimize: true, sniGuard: false, effectiveMode: "hosts_optimize" },
    hosts: { path: "/etc/hosts", mode: "ip", entryCount: 0, writable: true, entries: [] },
    scheduler: { running: false, refreshIntervalSec: 1800, healthCheckSec: 120, recentEvents: [] },
    ipAutoUpdate: { enabled: false, running: false, intervalSec: 3600, attemptsPerInterval: 3, attemptSpacingSec: 1200, retryBackoffSec: 30, recentEvents: [] },
    speedTestSchedule: {
      running: true,
      enabled: true,
      intervalSec: 1800,
      applyOnSuccess: true,
      runCount: 4,
      lastRunAt: "0001-01-01T00:00:00Z",
      nextRunAt: "2026-12-05T14:00:00Z",
      lastAvgKBps: 512.5,
      lastMaxKBps: 1024.0,
      recentEvents: [
        { timestamp: "2026-12-05T13:30:00Z", kind: "completed", avgKBps: 512.5, maxKBps: 1024.0, tested: 2, message: "ok" },
      ],
    },
  };

  // Verify SSE registers "speedtest.event" listener
  await W.connectSSE();
  assert.ok(sseEvents.includes("speedtest.event"), "expected speedtest.event SSE listener");

  // Render Automation / Scheduler view
  W.renderSchedulerView(root);
  assert.ok(!root.innerHTML.includes("0001-01-01"), "zero lastRunAt leaked in Speed Test card");
  assert.ok(root.innerHTML.includes("512.5 KB/s"));
  assert.ok(root.innerHTML.includes("1024.0 KB/s"));
  assert.ok(root.innerHTML.includes("2026-12-05 14:00:00"));

  // Save schedule -> PATCH /api/v1/config with speedTestSchedule
  elements.get("stEnabled").checked = true;
  elements.get("stInterval").value = "900";
  elements.get("stApply").checked = false;
  await elements.get("stSave").onclick();
  const patchCall = calls.find((c) => c.method === "PATCH" && c.url === "/api/v1/config");
  assert.deepEqual(patchCall.body, {
    expectedVersion: 12,
    speedTestSchedule: { enabled: true, intervalSec: 900, applyOnSuccess: false },
  });

  // Run now, Start, Stop
  await elements.get("stRunNow").onclick();
  await elements.get("stStart").onclick();
  await elements.get("stStop").onclick();
  assert.ok(calls.some((c) => c.method === "POST" && c.url === "/api/v1/speed-test/run"));
  assert.ok(calls.some((c) => c.method === "POST" && c.url === "/api/v1/speed-test/start"));
  assert.ok(calls.some((c) => c.method === "POST" && c.url === "/api/v1/speed-test/stop"));
});

test("modals: auth modal validates token via loadSnapshot() first and avoids double-counted rate-limit strikes", async () => {
  const requests = [];
  const { window, elements } = createMockEnv({
    fetchImpl: async (url) => {
      requests.push(url);
      if (url === "/api/v1/snapshot") {
        return {
          ok: false,
          status: 401,
          text: async () => JSON.stringify({ error: { code: "WEBUI_UNAUTHORIZED", message: "bad token" } }),
        };
      }
      return { ok: true, status: 200, text: async () => "{}" };
    },
  });
  const W = window.NH_WEBUI;
  W.state.webuiCfg.authActive = true;
  W.openAuthModal();
  elements.get("authTokenInput").value = "wrong-token-attempt";
  await elements.get("btnAuthSubmit").onclick();

  // MUST hit ONLY /api/v1/snapshot (single strike) — never /webui/config or /webui/sse-ticket!
  assert.deepEqual(requests, ["/api/v1/snapshot"]);
});

test("views_ops & api: Detailed Logs console renders controls/status/escaped fields, patches logLevel & logFileEnabled, filters by level/component/search, preserves search input across live SSE (1000 cap), clears, and downloads .log", async () => {
  const calls = [];
  const { window, elements, appendedLog, removedLog, sseListeners } = createMockEnv({
    fetchImpl: async (url, init = {}) => {
      calls.push({ method: init.method || "GET", url, body: init.body ? JSON.parse(init.body) : undefined });
      if (url === "/api/v1/snapshot") {
        return { ok: true, status: 200, text: async () => JSON.stringify(window.NH_WEBUI.state.snapshot) };
      }
      if (url.startsWith("/api/v1/logs") && (!init.method || init.method === "GET")) {
        return { ok: true, status: 200, text: async () => JSON.stringify(window.NH_WEBUI.state.logsList) };
      }
      return { ok: true, status: 200, text: async () => "{}" };
    },
  });

  const W = window.NH_WEBUI;
  const root = elements.get("viewContainer");
  W.state.activeView = "logs";
  W.state.logsTab = "live";
  W.renderView = () => W.renderLogsView(root);
  W.state.snapshot = {
    configVersion: 31,
    eventCursor: 20,
    info: { version: "1.4.0", os: "linux", arch: "amd64" },
    modes: { hostsOptimize: true, sniGuard: false, effectiveMode: "hosts_optimize" },
    hosts: { path: "/etc/hosts", mode: "ip", entryCount: 0, writable: true, entries: [] },
    logging: {
      level: "warn",
      fileEnabled: true,
      filePath: "/var/log/nh/core.log",
      fileSize: 2048,
      maxFileMB: 10,
      maxBackups: 3,
      ringCount: 2,
      ringCap: 2000,
      totalLogged: 55,
      components: ["control", "proxy", "probe"],
      lastError: "disk almost full",
    },
  };
  W.state.logsList = [
    {
      seq: 1,
      timestamp: "2026-12-06T12:00:00Z",
      level: "warn",
      component: "proxy",
      message: "tls <script>alert(1)</script> retry",
      fields: { z_note: "two words", a_port: 443, xss: "<b>tag</b>" },
    },
    {
      seq: 2,
      timestamp: "2026-12-06T12:00:01Z",
      level: "info",
      component: "probe",
      message: "probe finished",
      fields: { domain: "store.steampowered.com", latencyMs: 14.5 },
    },
  ];

  await W.connectSSE();
  W.renderLogsView(root);

  // 1. Controls bar displays active logLevel, fileEnabled, path/size, ring count, and lastError; structured fields are sorted & HTML-escaped!
  assert.equal(elements.get("selLogLevel").value, "warn");
  assert.equal(elements.get("chkLogFile").checked, true);
  assert.ok(root.innerHTML.includes("/var/log/nh/core.log (2.0 KB)"));
  assert.ok(root.innerHTML.includes("2/2000"));
  assert.ok(root.innerHTML.includes("disk almost full"));
  assert.ok(!root.innerHTML.includes("<script>alert(1)</script>"), "raw <script> tag must be escaped");
  assert.ok(root.innerHTML.includes("&lt;script&gt;alert(1)&lt;/script&gt;"));
  assert.ok(root.innerHTML.includes(`a_port=443 xss=&lt;b&gt;tag&lt;/b&gt; z_note=&quot;two words&quot;`));

  // 2. Changing Log Level & File Logging toggle sends PATCH /api/v1/config with logLevel / logFileEnabled.
  elements.get("selLogLevel").value = "debug";
  await elements.get("selLogLevel").onchange();
  elements.get("chkLogFile").checked = false;
  await elements.get("chkLogFile").onchange();
  const patches = calls.filter((c) => c.method === "PATCH" && c.url === "/api/v1/config");
  assert.equal(patches.length, 2);
  assert.deepEqual(patches[0].body, { expectedVersion: 31, logLevel: "debug" });
  assert.deepEqual(patches[1].body, { expectedVersion: 31, logFileEnabled: false });

  // 3. Filtering by level, component, AND search (matching inside structured fields!) updates #logBoxOutput without re-creating #logFilterSearch!
  const searchInputRef = elements.get("logFilterSearch");
  elements.get("logFilterSearch").value = "store.steampowered.com";
  elements.get("logFilterSearch").oninput();
  assert.equal(elements.get("logFilterSearch"), searchInputRef, "search input DOM element must be preserved");
  assert.ok(elements.get("logBoxOutput").innerHTML.includes("probe finished"));
  assert.ok(!elements.get("logBoxOutput").innerHTML.includes("retry"));
  assert.equal(elements.get("logMatchCount").textContent, "1 / 2");

  // 4. Live SSE log.entry updates #logBoxOutput incrementally while preserving search input element & filter state, and caps at 1000 entries!
  const sseHandler = sseListeners.get("log.entry");
  assert.equal(typeof sseHandler, "function");
  await sseHandler({
    data: JSON.stringify({
      type: "log.entry",
      seq: 30,
      payload: {
        seq: 3,
        timestamp: "2026-12-06T12:00:02Z",
        level: "error",
        component: "probe",
        message: "live timeout",
        fields: { domain: "store.steampowered.com" },
      },
    }),
  });
  assert.equal(elements.get("logFilterSearch"), searchInputRef, "SSE log.entry must NOT destroy search input element or focus");
  assert.ok(elements.get("logBoxOutput").innerHTML.includes("live timeout"));
  assert.equal(elements.get("logMatchCount").textContent, "2 / 3");

  // Verify 1000-entry retention cap + seq deduplication
  await sseHandler({
    data: JSON.stringify({
      type: "log.entry",
      seq: 31,
      payload: { seq: 3, timestamp: "2026-12-06T12:00:02Z", level: "error", component: "probe", message: "duplicate seq 3" },
    }),
  });
  assert.equal(W.state.logsList.length, 3, "duplicate seq must not be appended twice");

  for (let i = 4; i <= 1008; i++) {
    await sseHandler({
      data: JSON.stringify({
        type: "log.entry",
        seq: 30 + i,
        payload: { seq: i, timestamp: "2026-12-06T12:01:00Z", level: "info", component: "control", message: `msg-${i}` },
      }),
    });
  }
  assert.equal(W.state.logsList.length, 1000, "live SSE logs buffer must retain up to 1000 entries");
  assert.equal(W.state.logsList[W.state.logsList.length - 1].seq, 1008);

  // Filter by level=error + component=probe
  elements.get("logFilterSearch").value = "";
  elements.get("logFilterSearch").oninput();
  elements.get("logFilterLevel").value = "error";
  elements.get("logFilterLevel").onchange();
  elements.get("logFilterComponent").value = "probe";
  elements.get("logFilterComponent").onchange();
  assert.equal(W.state.logFilterLevel, "error");
  assert.equal(W.state.logFilterComponent, "probe");

  // 5. Download .log appends/clicks/removes <a> cleanly
  elements.get("btnLogsDownload").onclick();
  assert.equal(appendedLog.length, 1);
  assert.equal(appendedLog[0].download, "networkhelper-core.log");
  assert.equal(appendedLog[0].clicked, true);
  assert.equal(removedLog.length, 1);

  // 6. Clear calls DELETE /api/v1/logs and clears state.logsList
  await elements.get("btnLogsClear").onclick();
  assert.ok(calls.some((c) => c.method === "DELETE" && c.url === "/api/v1/logs"));
  assert.equal(W.state.logsList.length, 0);
});

test("Live Logs explicit logsHydrated merges pre-buffered SSE logs deduplicated by seq and resets on clearSessionState, instanceId change, and resync_required", async () => {
  let logsFetchCount = 0;
  let serverLogs = [
    { seq: 1, timestamp: "2026-12-06T12:00:00Z", level: "info", component: "core", message: "hist-1" },
    { seq: 2, timestamp: "2026-12-06T12:00:01Z", level: "info", component: "core", message: "hist-2" },
    { seq: 3, timestamp: "2026-12-06T12:00:02Z", level: "warn", component: "probe", message: "overlap-3" },
  ];
  let snapInstanceId = "inst-1";
  const { window, sseListeners } = createMockEnv({
    fetchImpl: async (url) => {
      if (url === "/api/v1/logs?limit=500") {
        logsFetchCount++;
        return { ok: true, status: 200, text: async () => JSON.stringify(serverLogs) };
      }
      if (url === "/api/v1/snapshot") {
        return {
          ok: true,
          status: 200,
          text: async () => JSON.stringify({
            configVersion: 1,
            eventCursor: 10,
            info: { version: "1.4.2", os: "linux", arch: "amd64", instanceId: snapInstanceId },
            modes: { hostsOptimize: true, sniGuard: false, effectiveMode: "hosts_optimize" },
            hosts: { path: "/etc/hosts", mode: "ip", entryCount: 0, writable: true, digest: "d1", entries: [] },
            proxy: { running: false, listen: "127.0.0.1:443", sniMode: "auto" },
            scheduler: { running: false, runCount: 0, healthCount: 0 },
            rules: [],
            groups: [],
          }),
        };
      }
      return { ok: true, status: 200, text: async () => "[]" };
    },
  });
  const W = window.NH_WEBUI;
  W.state.activeView = "overview";
  await W.loadSnapshot();
  await W.connectSSE();

  // SSE delivers seq 3 & 4 BEFORE the user ever visits Live Logs.
  const logHandler = sseListeners.get("log.entry");
  await logHandler({ data: JSON.stringify({ instanceId: "inst-1", type: "log.entry", seq: 11, payload: { seq: 3, level: "warn", component: "probe", message: "overlap-3" } }) });
  await logHandler({ data: JSON.stringify({ instanceId: "inst-1", type: "log.entry", seq: 12, payload: { seq: 4, level: "error", component: "proxy", message: "live-4" } }) });
  assert.equal(W.state.logsList.length, 2);
  assert.equal(W.state.logsHydrated, false, "SSE arrivals must NOT mark logsHydrated=true");

  // Navigating to Live Logs hydrates from GET /api/v1/logs?limit=500 and merges chronologically without duplicates.
  await W.hydrateLogs();
  assert.equal(logsFetchCount, 1);
  assert.equal(W.state.logsHydrated, true);
  assert.deepEqual(Array.from(W.state.logsList, (e) => e.seq), [1, 2, 3, 4]);

  // resync_required resets logsHydrated to false (and re-hydrates when viewing Live Logs).
  const resyncHandler = sseListeners.get("resync_required");
  W.state.activeView = "overview";
  await resyncHandler({ data: JSON.stringify({ instanceId: "inst-1", type: "resync_required", seq: 50 }) });
  assert.equal(W.state.logsHydrated, false, "resync_required must reset logsHydrated=false");

  // Re-hydrate then trigger Core instanceId change -> resets logsHydrated=false & clears stale logs.
  await W.hydrateLogs();
  assert.equal(W.state.logsHydrated, true);
  snapInstanceId = "inst-2";
  await W.loadSnapshot(true);
  assert.equal(W.state.logsHydrated, false, "Core instanceId change must reset logsHydrated=false");
  assert.equal(W.state.logsList.length, 0);

  // clearSessionState also resets logsHydrated=false.
  await W.hydrateLogs();
  assert.equal(W.state.logsHydrated, true);
  W.clearSessionState();
  assert.equal(W.state.logsHydrated, false, "clearSessionState must reset logsHydrated=false");
});

test("Manual Hosts Editor refreshes on digest change, invalidates on commit/restore, always sends expectedDigest, validates IPv4/IPv6 in Quick-Add, and reads configVersion dynamically", async () => {
  let rawVersion = 1;
  let hostsDigest = "digest-v1";
  const putPayloads = [];
  const patchPayloads = [];

  const { window, elements } = createMockEnv({
    fetchImpl: async (url, init = {}) => {
      const method = init.method || "GET";
      if (url === "/api/v1/hosts/raw" && method === "GET") {
        return {
          ok: true,
          status: 200,
          text: async () => JSON.stringify({
            path: "/etc/hosts",
            writable: true,
            digest: hostsDigest,
            sizeBytes: 24,
            content: `127.0.0.1 localhost # v${rawVersion}\n`,
          }),
        };
      }
      if (url === "/api/v1/hosts/raw" && method === "PUT") {
        putPayloads.push(JSON.parse(init.body));
        rawVersion++;
        hostsDigest = `digest-v${rawVersion}`;
        return { ok: true, status: 200, text: async () => JSON.stringify({ action: "manual", success: true }) };
      }
      if (url === "/api/v1/config" && method === "PATCH") {
        patchPayloads.push(JSON.parse(init.body));
        return { ok: true, status: 200, text: async () => JSON.stringify({ version: 99 }) };
      }
      if (url === "/api/v1/snapshot") {
        return {
          ok: true,
          status: 200,
          text: async () => JSON.stringify({
            configVersion: window.NH_WEBUI.state.snapshot?.configVersion || 5,
            eventCursor: 1,
            info: { version: "1.4.2", os: "linux", arch: "amd64", instanceId: "inst-1" },
            modes: { hostsOptimize: true, sniGuard: false, effectiveMode: "hosts_optimize" },
            hosts: { path: "/etc/hosts", mode: "ip", entryCount: 1, writable: true, digest: hostsDigest, entries: [] },
            proxy: { running: false, listen: "127.0.0.1:443", sniMode: "auto" },
            scheduler: { running: false, runCount: 0, healthCount: 0 },
            logging: { level: "info", fileEnabled: false, ringCount: 0, ringCap: 2000, components: [] },
            rules: [],
            groups: [],
          }),
        };
      }
      if (url.startsWith("/api/v1/apply/previews/") && url.endsWith("/commit")) {
        rawVersion++;
        hostsDigest = `digest-v${rawVersion}`;
        return { ok: true, status: 200, text: async () => JSON.stringify({ entryCount: 2, flush: { status: "ok" } }) };
      }
      if (url.startsWith("/api/v1/hosts/restore/")) {
        rawVersion++;
        hostsDigest = `digest-v${rawVersion}`;
        return { ok: true, status: 200, text: async () => JSON.stringify({ success: true }) };
      }
      if (url === "/api/v1/hosts/backups") {
        return { ok: true, status: 200, text: async () => JSON.stringify([{ id: "bk-1", createdAt: "2026-12-06T12:00:00Z", sizeBytes: 24 }]) };
      }
      return { ok: true, status: 200, text: async () => "{}" };
    },
  });

  const W = window.NH_WEBUI;
  const root = elements.get("viewContainer");
  W.renderView = () => {
    if (W.state.activeView === "logs") W.renderLogsView(root);
    else W.renderOverviewView(root);
  };
  W.state.activeView = "overview";
  await W.loadSnapshot();
  assert.equal(W.state.hostsRaw.digest, "digest-v1");

  // 1. Background snapshot with changed hosts.digest auto-refreshes state.hostsRaw when not editing!
  rawVersion = 2;
  hostsDigest = "digest-v2";
  await W.loadSnapshot(true);
  assert.equal(W.state.hostsRaw.digest, "digest-v2");
  assert.ok(elements.get("hostsRawContent").value.includes("# v2"));

  // 2. When user is actively editing (viewFormDirty=true), background digest change MUST NOT clobber unsaved edits!
  W.state.viewFormDirty = true;
  rawVersion = 3;
  hostsDigest = "digest-v3";
  await W.loadSnapshot(true);
  assert.equal(W.state.hostsRaw.digest, "digest-v2", "dirty hosts editor must not be overwritten mid-edit");
  W.state.viewFormDirty = false;

  // 3. Preview Commit invalidates state.hostsRaw and loads the new hosts digest!
  W.openPreviewModal({ planId: "plan-1", summary: { added: 1, replaced: 0, removed: 0, unchanged: 0 }, changes: [] });
  await elements.get("btnConfirmCommit").onclick();
  assert.equal(W.state.hostsRaw.digest, "digest-v4");

  // 4. Restore Backup invalidates state.hostsRaw and loads the restored digest!
  const restoreBtn = root.querySelectorAll("[data-restore-backup]")[0];
  await restoreBtn.onclick();
  assert.equal(W.state.hostsRaw.digest, "digest-v5");

  // 5. When state.hostsRaw is null (unloaded), Save & Quick-Add are disabled and Save refuses to PUT (prompting Reload first)!
  W.state.hostsRaw = null;
  W.state.snapshot.hosts.digest = "digest-v5";
  W.renderOverviewView(root);
  assert.equal(elements.get("btnHostsRawSave").disabled, true, "Save must be disabled when hostsRaw is null");
  assert.equal(elements.get("btnHostsQuickAdd").disabled, true, "Quick-Add must be disabled when hostsRaw is null");
  elements.get("hostsRawContent").value = "";
  await elements.get("btnHostsRawSave").onclick();
  assert.equal(putPayloads.length, 0, "Save MUST refuse to PUT when hostsRaw is null");
  assert.ok(elements.get("hostsRawFeedback").textContent.includes("Load / Reload"));

  // Reloading populates state.hostsRaw -> Save & Quick-Add become enabled and Save sends expectedDigest!
  await elements.get("btnHostsRawLoad").onclick();
  assert.equal(elements.get("btnHostsRawSave").disabled, false);
  assert.equal(elements.get("btnHostsQuickAdd").disabled, false);
  elements.get("hostsRawContent").value = "127.0.0.1 localhost\n";
  await elements.get("btnHostsRawSave").onclick();
  assert.equal(putPayloads.length, 1);
  assert.equal(putPayloads[0].expectedDigest, "digest-v5");

  // 6. Quick-Add enforces strict IPv4/IPv6 + hostname validation!
  const beforeQuick = elements.get("hostsRawContent").value;
  for (const [badIP, badDom] of [
    ["not-an-ip", "example.com"],
    ["999.1.1.1", "example.com"],
    ["104.16.0.1/24", "example.com"],
    [":::1", "example.com"],
    ["104.16.0.1", "https://example.com"],
    ["104.16.0.1", "bad..example.com"],
  ]) {
    elements.get("hostsQuickIp").value = badIP;
    elements.get("hostsQuickDomain").value = badDom;
    elements.get("btnHostsQuickAdd").onclick();
    assert.equal(elements.get("hostsRawContent").value, beforeQuick, `invalid pair (${badIP}, ${badDom}) must be rejected`);
  }
  elements.get("hostsQuickIp").value = "2606:4700::1";
  elements.get("hostsQuickDomain").value = "ipv6.example.com";
  elements.get("btnHostsQuickAdd").onclick();
  assert.ok(elements.get("hostsRawContent").value.includes("2606:4700::1 ipv6.example.com"));

  // 7. saveModes, #selLogLevel.onchange, and #chkLogFile.onchange read state.snapshot.configVersion dynamically!
  W.state.viewFormDirty = false;
  W.state.snapshot.configVersion = 10;
  W.renderOverviewView(root);
  // Simulate background snapshot bumping configVersion without re-rendering (e.g. while input focused).
  W.state.snapshot.configVersion = 42;
  elements.get("chkSniGuard").checked = true;
  await elements.get("chkSniGuard").onchange();
  assert.equal(patchPayloads[0].expectedVersion, 42, "saveModes must read state.snapshot.configVersion dynamically");

  W.state.activeView = "logs";
  W.state.logsTab = "live";
  W.state.snapshot.configVersion = 50;
  W.renderLogsView(root);
  W.state.snapshot.configVersion = 77;
  elements.get("selLogLevel").value = "debug";
  await elements.get("selLogLevel").onchange();
  assert.equal(patchPayloads[1].expectedVersion, 77, "#selLogLevel.onchange must read state.snapshot.configVersion dynamically");
  W.state.snapshot.configVersion = 88;
  elements.get("chkLogFile").checked = true;
  await elements.get("chkLogFile").onchange();
  assert.equal(patchPayloads[2].expectedVersion, 88, "#chkLogFile.onchange must read state.snapshot.configVersion dynamically");
});

test("Scheduler, Hosts read-only guard, Logs resync replacement, and Update UI: preserves retryBackoffSec=0, validates bounds, disables read-only hosts save, replaces logs on resync_required, and renders update indicator/modal", async () => {
  const apiCalls = [];
  let logsResponse = [
    { seq: 10, timestamp: "2026-12-06T12:10:00Z", level: "info", component: "core", message: "fresh-after-clear" },
  ];
  let updatePayload = {
    currentVersion: "1.4.3",
    latestVersion: "1.5.0",
    updateAvailable: true,
    releaseUrl: "https://github.com/Codfish789/NetworkHelper-TUI/releases/tag/v1.5.0",
    releaseNotes: "Release <script>xss</script> notes",
    assetName: "nhctl-linux-amd64",
    sha256Available: true,
  };

  const { window, elements, sseListeners } = createMockEnv({
    fetchImpl: async (url, init = {}) => {
      const method = init.method || "GET";
      const body = init.body ? JSON.parse(init.body) : undefined;
      apiCalls.push({ method, url, body });
      if (url === "/webui/update/check") {
        return { ok: true, status: 200, text: async () => JSON.stringify(updatePayload) };
      }
      if (url.startsWith("/api/v1/logs")) {
        return { ok: true, status: 200, text: async () => JSON.stringify(logsResponse) };
      }
      if (url === "/api/v1/snapshot") {
        return { ok: true, status: 200, text: async () => JSON.stringify(window.NH_WEBUI.state.snapshot) };
      }
      return { ok: true, status: 200, text: async () => "{}" };
    },
  });

  const W = window.NH_WEBUI;
  const root = elements.get("viewContainer");
  W.renderView = () => {
    if (W.state.activeView === "logs") W.renderLogsView(root);
    else if (W.state.activeView === "scheduler") W.renderSchedulerView(root);
    else if (W.state.activeView === "subscriptions") W.renderSubscriptionsView(root);
    else W.renderOverviewView(root);
  };
  W.state.snapshot = {
    configVersion: 15,
    eventCursor: 20,
    info: { version: "1.4.3", os: "linux", arch: "amd64", instanceId: "inst-p8" },
    modes: { hostsOptimize: true, sniGuard: false, effectiveMode: "hosts_optimize" },
    hosts: { path: "/etc/hosts", mode: "ip", entryCount: 0, writable: false, digest: "d-ro", entries: [] },
    proxy: { running: false, listen: "127.0.0.1:443", sniMode: "auto" },
    scheduler: { running: false, refreshIntervalSec: 1800, healthCheckSec: 120, recentEvents: [] },
    ipAutoUpdate: { enabled: true, running: false, intervalSec: 3600, attemptsPerInterval: 3, retryBackoffSec: 30, refreshCloudflarePool: true, probeOnUpdate: true, applyOnUpdate: false, customFeedUrls: [], recentEvents: [] },
    speedTestSchedule: { running: false, enabled: false, intervalSec: 3600, applyOnSuccess: false, recentEvents: [] },
    logging: { level: "info", fileEnabled: false, ringCount: 1, ringCap: 2000, components: [] },
    rules: [],
    groups: [],
    subscriptions: [],
  };

  // 1. Read-only loaded hosts disables Save & Quick-Add and refuses PUT.
  W.state.hostsRaw = { path: "/etc/hosts", writable: false, digest: "d-ro", content: "127.0.0.1 localhost\n" };
  W.renderOverviewView(root);
  assert.equal(elements.get("btnHostsRawSave").disabled, true);
  assert.equal(elements.get("btnHostsQuickAdd").disabled, true);
  await elements.get("btnHostsRawSave").onclick();
  assert.equal(apiCalls.filter((c) => c.method === "PUT").length, 0);

  // 2. Scheduler/IP Auto-Update/SpeedTest bounds & retryBackoffSec = 0 preservation!
  W.state.activeView = "scheduler";
  W.renderSchedulerView(root);
  assert.ok(root.innerHTML.includes('id="ipBackoff" type="number" min="0" max="3600"'));
  assert.ok(root.innerHTML.includes('id="ipInterval" type="number" min="60" max="604800"'));

  // Explicit 0 for ipBackoff MUST send retryBackoffSec: 0 (NOT 30!).
  elements.get("ipInterval").value = "3600";
  elements.get("ipAttempts").value = "3";
  elements.get("ipBackoff").value = "0";
  await elements.get("ipSave").onclick();
  const ipPatches = apiCalls.filter((c) => c.method === "PATCH" && c.url === "/api/v1/config" && c.body?.ipAutoUpdate);
  assert.equal(ipPatches.length, 1);
  assert.equal(ipPatches[0].body.ipAutoUpdate.retryBackoffSec, 0, "retryBackoffSec=0 must not fall back to 30");

  // Out-of-range values MUST be rejected client-side without calling fetch.
  const callsBeforeBad = apiCalls.length;
  elements.get("ipInterval").value = "59";
  await elements.get("ipSave").onclick();
  elements.get("ipInterval").value = "3600";
  elements.get("ipBackoff").value = "3601";
  await elements.get("ipSave").onclick();
  elements.get("ipBackoff").value = "0";
  elements.get("ipAttempts").value = "121";
  await elements.get("ipSave").onclick();
  elements.get("scRef").value = "0";
  elements.get("scHealth").value = "0";
  await elements.get("scStart").onclick();
  elements.get("scRef").value = "5";
  elements.get("scHealth").value = "60";
  await elements.get("scStart").onclick();
  elements.get("stInterval").value = "59";
  await elements.get("stSave").onclick();
  assert.equal(apiCalls.length, callsBeforeBad, "out-of-range Scheduler/IPUpdate/SpeedTest values must be rejected locally");

  // Valid scheduler start with refresh=0, health=60 succeeds.
  elements.get("scRef").value = "0";
  elements.get("scHealth").value = "60";
  await elements.get("scStart").onclick();
  const scCall = apiCalls.find((c) => c.url === "/api/v1/scheduler/start");
  assert.deepEqual(scCall.body, { refreshIntervalSec: 0, healthCheckSec: 60 });

  // Subscriptions interval validation: reject 59 and 2592001, allow 0.
  W.state.activeView = "subscriptions";
  W.renderSubscriptionsView(root);
  assert.ok(root.innerHTML.includes('id="subInt" type="number" value="3600" min="0" max="2592000"'));
  const callsBeforeSub = apiCalls.length;
  elements.get("subId").value = "s1";
  elements.get("subUrl").value = "https://example.com/s.yaml";
  elements.get("subInt").value = "59";
  await elements.get("btnSubAdd").onclick();
  elements.get("subInt").value = "2592001";
  await elements.get("btnSubAdd").onclick();
  assert.equal(apiCalls.length, callsBeforeSub, "out-of-range subscription interval must be rejected locally");
  elements.get("subInt").value = "0";
  await elements.get("btnSubAdd").onclick();
  const subCall = apiCalls.find((c) => c.method === "POST" && c.url === "/api/v1/subscriptions");
  assert.equal(subCall.body.updateIntervalSec, 0);

  // 3. resync_required replaces state.logsList from GET /api/v1/logs?limit=1000 instead of merging back pre-clear entries!
  W.state.activeView = "logs";
  W.state.logsTab = "live";
  W.state.logsList = [
    { seq: 1, timestamp: "2026-12-06T12:00:00Z", level: "info", component: "core", message: "stale-before-clear" },
  ];
  W.state.logsHydrated = true;
  await W.connectSSE();
  const resyncHandler = sseListeners.get("resync_required");
  await resyncHandler({ data: JSON.stringify({ instanceId: "inst-p8", type: "resync_required", seq: 40 }) });
  // Allow hydrateLogs promise chain to settle.
  await new Promise((resolve) => setImmediate(resolve));
  assert.ok(apiCalls.some((c) => c.url === "/api/v1/logs?limit=1000"), "resync_required must query /api/v1/logs?limit=1000");
  assert.deepEqual(Array.from(W.state.logsList, (e) => e.seq), [10], "stale pre-clear seq=1 must NOT be merged back");

  // 4. WebUI Update Check indicator dot & modal escaping + release URL guard.
  const info = await W.checkForUpdates();
  assert.equal(info.latestVersion, "1.5.0");
  assert.equal(elements.get("updateAvailableDot").classList.contains("hidden"), false, "pulsing dot must be visible when updateAvailable=true");
  W.openUpdateModal(info, "");
  assert.ok(elements.get("modalBody").innerHTML.includes("v1.5.0"));
  assert.ok(elements.get("modalBody").innerHTML.includes("nhctl update apply"));
  assert.ok(!elements.get("modalBody").innerHTML.includes("<script>xss</script>"), "release notes must be HTML-escaped");
  assert.ok(elements.get("modalFoot").innerHTML.includes("https://github.com/Codfish789/NetworkHelper-TUI/releases/tag/v1.5.0"));

  // Untrusted releaseUrl must NOT be rendered as an anchor.
  updatePayload = { currentVersion: "1.4.3", latestVersion: "1.4.3", updateAvailable: false, releaseUrl: "https://evil.example/pwn" };
  const upToDate = await W.checkForUpdates();
  assert.equal(elements.get("updateAvailableDot").classList.contains("hidden"), true, "pulsing dot must hide when up to date");
  W.openUpdateModal(upToDate, "");
  assert.ok(!elements.get("modalFoot").innerHTML.includes("evil.example"), "non-GitHub releaseUrl must be stripped");
});

test("Pass-9 WebUI static checks: neutral version placeholder, removed legacy cf_* keys, refresh=1 recheck, and settings lock under unauth", async () => {
  // 1. index.html must use neutral placeholder "—" instead of hardcoded version "v1.4.3".
  const indexHTML = fs.readFileSync(path.join(staticDir, "index.html"), "utf8");
  assert.ok(!indexHTML.includes("v1.4.3"), "index.html must not hardcode v1.4.3");
  assert.ok(indexHTML.includes('id="tuiVersion">—</span>'), "index.html must render neutral — placeholder");

  // 2. Unused legacy cf_* keys are completely removed across all 4 locales.
  const fetchedUrls = [];
  const { window, elements } = createMockEnv({
    fetchImpl: async (url) => {
      fetchedUrls.push(url);
      if (url.startsWith("/webui/update/check")) {
        return { ok: true, status: 200, text: async () => JSON.stringify({ currentVersion: "1.5.0", latestVersion: "1.5.0", updateAvailable: false }) };
      }
      return { ok: true, status: 200, text: async () => "{}" };
    },
  });
  const removedKeys = ["cf_pool_title", "cf_pool_refresh", "cf_custom_ips_label", "cf_custom_ips_ph", "toast_cf_ips_saved"];
  for (const loc of ["en-US", "zh-CN", "zh-TW", "ja-JP"]) {
    for (const k of removedKeys) {
      assert.equal(Object.prototype.hasOwnProperty.call(window.NH_I18N.MESSAGES[loc], k), false, `legacy key ${k} must be removed from ${loc}`);
    }
  }

  // 3. Version badge and update modal render "—" (never "1.4.3") when backend version is absent.
  const W = window.NH_WEBUI;
  W.state.webuiCfg = { ...W.state.webuiCfg, version: "" };
  W.state.updateInfo = null;
  W.updateVersionBadge();
  assert.equal(elements.get("tuiVersion").textContent, "—");
  W.openUpdateModal({}, "");
  assert.ok(!elements.get("modalBody").innerHTML.includes("1.4.3"), "update modal must not hardcode fallback 1.4.3");
  assert.ok(elements.get("modalBody").innerHTML.includes("<strong>—</strong>"));

  // 4. Recheck button passes refresh=1 to bypass backend cache.
  await elements.get("btnUpdateRecheck").onclick();
  assert.ok(fetchedUrls.includes("/webui/update/check?refresh=1"), `expected /webui/update/check?refresh=1, got ${JSON.stringify(fetchedUrls)}`);

  // 5. Settings UI disables wToken whenever unauthLocked (!authActive), even when requireAuth=false,
  //    and disables wListen when unauthLocked && allowLan.
  W.state.webuiCfg = {
    listen: "0.0.0.0:35567",
    allowLan: true,
    requireAuth: true,
    authActive: false,
    tokenConfigured: false,
    persistable: true,
    restartRequired: false,
  };
  W.renderSettingsView(elements.get("viewContainer"));
  assert.equal(elements.get("wToken").disabled, true, "wToken must be disabled under unauthLocked when requireAuth=true");
  assert.equal(elements.get("wListen").disabled, true, "wListen must be disabled under unauthLocked when allowLan=true");

  W.state.webuiCfg = {
    listen: "127.0.0.1:35567",
    allowLan: false,
    requireAuth: false,
    authActive: false,
    tokenConfigured: false,
    persistable: true,
    restartRequired: false,
  };
  W.renderSettingsView(elements.get("viewContainer"));
  assert.equal(elements.get("wToken").disabled, true, "wToken must be disabled under unauthLocked even when requireAuth=false");

  // 6. safeReleaseUrl scopes GitHub release links strictly to Codfish789/NetworkHelper-TUI/releases/.
  W.openUpdateModal({ currentVersion: "1.4.3", latestVersion: "1.5.0", updateAvailable: true, releaseUrl: "https://github.com/attacker/other-repo/releases/tag/v1.5.0" }, "");
  assert.ok(!elements.get("modalFoot").innerHTML.includes("attacker/other-repo"), "other GitHub repo releaseUrl must be stripped");
  W.openUpdateModal({ currentVersion: "1.4.3", latestVersion: "1.5.0", updateAvailable: true, releaseUrl: "https://github.com/Codfish789/NetworkHelper-TUI/issues/1" }, "");
  assert.ok(!elements.get("modalFoot").innerHTML.includes("/issues/1"), "non-releases GitHub URL must be stripped");
  W.openUpdateModal({ currentVersion: "1.4.3", latestVersion: "1.5.0", updateAvailable: true, releaseUrl: "https://github.com/Codfish789/NetworkHelper-TUI/releases/tag/v1.5.0" }, "");
  assert.ok(elements.get("modalFoot").innerHTML.includes("https://github.com/Codfish789/NetworkHelper-TUI/releases/tag/v1.5.0"), "official repo release URL must be rendered");
});
