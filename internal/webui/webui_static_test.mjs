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
      this._className = "";
      this.classList = new FakeClassList(this);
      this.listeners = {};
      this.clicked = false;
      this.removed = false;
      this.children = [];
      this.subElements = [];
    }
    set className(v) {
      this._className = String(v ?? "");
      this.classList.set = new Set(this._className.split(/\s+/).filter(Boolean));
    }
    get className() {
      return this._className;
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
        const clsMatch = attrs.match(/\bclass="([^"]*)"/);
        if (clsMatch) {
          el.className = clsMatch[1];
          clsMatch[1].split(/\s+/).filter(Boolean).forEach((c) => el.classList.add(c));
        }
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
    dispatchEvent(ev) {
      const name = typeof ev === "string" ? ev : ev?.type;
      for (const fn of (this.listeners[name] || [])) {
        fn(typeof ev === "string" ? { type: ev, target: this } : ev);
      }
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
  const eventSources = [];
  class FakeEventSource {
    constructor(url) {
      this.url = url;
      this.closed = false;
      eventSources.push(this);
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
  return { ctx, window: ctxObj, elements, appendedLog, removedLog, revokedUrls, storage, sseEvents, sseListeners, eventSources };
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

  // Save schedule -> PATCH /api/v1/config with minimal modified speedTestSchedule fields
  elements.get("stEnabled").checked = true;
  elements.get("stInterval").value = "900";
  elements.get("stApply").checked = false;
  await elements.get("stSave").onclick();
  const patchCall = calls.find((c) => c.method === "PATCH" && c.url === "/api/v1/config");
  assert.deepEqual(patchCall.body, {
    expectedVersion: 12,
    speedTestSchedule: { intervalSec: 900, applyOnSuccess: false },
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

test("Settings draft concurrency: disjoint edits auto-rebase across background refresh, same-field edits prompt conflict without overwriting, and Scheduler reads config when stopped and preserves zero intervals", async () => {
  // Simulate live Core state with optimistic configVersion concurrency control.
  let serverState = {
    configVersion: 12,
    eventCursor: 120,
    speedTestSchedule: { enabled: false, intervalSec: 3600, applyOnSuccess: false },
    ipAutoUpdate: {
      enabled: false,
      intervalSec: 3600,
      attemptsPerInterval: 3,
      retryBackoffSec: 30,
      refreshCloudflarePool: true,
      probeOnUpdate: true,
      applyOnUpdate: false,
      customFeedUrls: [],
    },
    schedulerRunning: false,
    schedulerRuntime: { refreshIntervalSec: 123, healthCheckSec: 456 },
    schedulerConfig: { refreshIntervalSec: 0, healthCheckSec: 600, autoStart: true, refreshOnStartup: false },
    logging: { level: "info", fileEnabled: false },
  };
  const patchLog = [];

  const makeSnap = () => ({
    configVersion: serverState.configVersion,
    eventCursor: serverState.eventCursor,
    info: { version: "1.5.0", os: "linux", arch: "amd64", instanceId: "inst-cfg-1" },
    modes: { hostsOptimize: true, sniGuard: false, effectiveMode: "hosts_optimize" },
    hosts: { path: "/etc/hosts", mode: "ip", entryCount: 0, writable: true, entries: [] },
    proxy: { running: false, listen: "127.0.0.1:443", sniMode: "auto" },
    config: {
      scheduler: { ...serverState.schedulerConfig },
      speedTestSchedule: { ...serverState.speedTestSchedule },
      ipAutoUpdate: { ...serverState.ipAutoUpdate, customFeedUrls: [...serverState.ipAutoUpdate.customFeedUrls] },
      logging: { ...serverState.logging },
    },
    scheduler: {
      running: serverState.schedulerRunning,
      refreshIntervalSec: serverState.schedulerRuntime.refreshIntervalSec,
      healthCheckSec: serverState.schedulerRuntime.healthCheckSec,
      autoStart: serverState.schedulerConfig.autoStart,
      refreshOnStartup: serverState.schedulerConfig.refreshOnStartup,
      runCount: 0,
      healthCount: 0,
      recentEvents: [],
    },
    ipAutoUpdate: {
      running: false,
      attemptSpacingSec: 1200,
      recentEvents: [],
      ...serverState.ipAutoUpdate,
      customFeedUrls: [...serverState.ipAutoUpdate.customFeedUrls],
    },
    speedTestSchedule: {
      running: false,
      runCount: 0,
      lastAvgKBps: 0,
      lastMaxKBps: 0,
      recentEvents: [],
      ...serverState.speedTestSchedule,
    },
    logging: {
      ...serverState.logging,
      ringCount: 0,
      ringCap: 2000,
      components: [],
    },
    rules: [],
    groups: [],
  });

  const { window, elements } = createMockEnv({
    fetchImpl: async (url, init = {}) => {
      const method = init.method || "GET";
      if (url === "/api/v1/snapshot") {
        return { ok: true, status: 200, text: async () => JSON.stringify(makeSnap()) };
      }
      if (url === "/api/v1/config" && method === "PATCH") {
        const body = JSON.parse(init.body);
        patchLog.push(body);
        if (body.expectedVersion !== serverState.configVersion) {
          return {
            ok: false,
            status: 409,
            text: async () => JSON.stringify({
              error: {
                code: "VERSION_CONFLICT",
                message: `expected version ${body.expectedVersion}, actual ${serverState.configVersion}`,
                retryable: true,
              },
            }),
          };
        }
        if (body.speedTestSchedule) {
          serverState.speedTestSchedule = { ...serverState.speedTestSchedule, ...body.speedTestSchedule };
        }
        if (body.ipAutoUpdate) {
          serverState.ipAutoUpdate = { ...serverState.ipAutoUpdate, ...body.ipAutoUpdate };
        }
        if (body.refreshIntervalSec !== undefined) serverState.schedulerConfig.refreshIntervalSec = body.refreshIntervalSec;
        if (body.healthCheckSec !== undefined) serverState.schedulerConfig.healthCheckSec = body.healthCheckSec;
        if (body.autoStart !== undefined) serverState.schedulerConfig.autoStart = body.autoStart;
        if (body.refreshOnStartup !== undefined) serverState.schedulerConfig.refreshOnStartup = body.refreshOnStartup;
        if (body.logLevel !== undefined) serverState.logging.level = body.logLevel;
        if (body.logFileEnabled !== undefined) serverState.logging.fileEnabled = body.logFileEnabled;
        serverState.configVersion++;
        serverState.eventCursor += 10;
        return { ok: true, status: 200, text: async () => JSON.stringify({ version: serverState.configVersion }) };
      }
      return { ok: true, status: 200, text: async () => "{}" };
    },
  });

  const W = window.NH_WEBUI;
  const root = elements.get("viewContainer");
  W.state.activeView = "scheduler";
  W.renderView = () => {
    if (W.state.activeView === "logs") W.renderLogsView(root);
    else W.renderSchedulerView(root);
  };

  await W.loadSnapshot();

  // Scheduler stopped -> reads persisted config.scheduler (0/600), NOT stale runtime override (123/456), and never rewrites 0.
  assert.equal(elements.get("scRef").value, "0");
  assert.equal(elements.get("scHealth").value, "600");
  assert.equal(elements.get("scAutoStart").checked, true);

  // 1. Disjoint edits across v12 -> v13 with background refresh in between:
  //    Client A edits ONLY intervalSec (3600 -> 1800) while Client B sets applyOnSuccess=true in v13.
  elements.get("stInterval").value = "1800";
  elements.get("stInterval").dispatchEvent("input");
  assert.equal(W.state.formDrafts.speedTestSchedule.baseVersion, 12);
  assert.equal(W.state.formDrafts.speedTestSchedule.dirty, true);

  // Client B commits v13 concurrently.
  serverState.speedTestSchedule.applyOnSuccess = true;
  serverState.configVersion = 13;
  serverState.eventCursor = 130;

  // Background snapshot refresh MUST preserve dirty draft's baseVersion (12) and input value ("1800")!
  await W.loadSnapshot(true);
  assert.equal(W.state.formDrafts.speedTestSchedule.baseVersion, 12, "background refresh must not advance dirty draft baseVersion");
  assert.equal(elements.get("stInterval").value, "1800", "background refresh must preserve user draft value");

  // Saving submits ONLY { intervalSec: 1800 } against v12 -> 409 VERSION_CONFLICT -> auto-rebases to v13 and retries!
  await elements.get("stSave").onclick();
  assert.equal(patchLog.length, 2);
  assert.deepEqual(patchLog[0], { expectedVersion: 12, speedTestSchedule: { intervalSec: 1800 } });
  assert.deepEqual(patchLog[1], { expectedVersion: 13, speedTestSchedule: { intervalSec: 1800 } });
  assert.equal(serverState.configVersion, 14);
  assert.equal(serverState.speedTestSchedule.intervalSec, 1800, "local intervalSec edit preserved");
  assert.equal(serverState.speedTestSchedule.applyOnSuccess, true, "remote applyOnSuccess edit preserved");
  assert.equal(elements.get("stApply").checked, true);

  // 2. True conflict (both clients edit intervalSec on speedTestSchedule):
  //    v14 has intervalSec=1800. Local edits to 2400; remote changes to 900 in v15.
  patchLog.length = 0;
  elements.get("stInterval").value = "2400";
  elements.get("stInterval").dispatchEvent("input");
  serverState.speedTestSchedule.intervalSec = 900;
  serverState.configVersion = 15;
  serverState.eventCursor = 150;

  await elements.get("stSave").onclick();
  assert.equal(patchLog.length, 1, "conflicting edit must NOT auto-retry and overwrite remote value");
  assert.deepEqual(patchLog[0], { expectedVersion: 14, speedTestSchedule: { intervalSec: 2400 } });
  assert.equal(serverState.speedTestSchedule.intervalSec, 900, "remote value must remain untouched on conflict");
  assert.equal(elements.get("stInterval").value, "2400", "user draft value must be preserved for review");
  assert.equal(W.state.formDrafts.speedTestSchedule.baseVersion, 15, "baseVersion updated to latest for explicit re-save");
  assert.ok(!elements.get("stConflictBanner").classList.contains("hidden") && elements.get("stConflictBanner").textContent.includes("Interval"), "conflict banner must name conflicting field");

  // Explicit second Save after reviewing conflict submits against v15 and succeeds.
  await elements.get("stSave").onclick();
  assert.equal(patchLog.length, 2);
  assert.deepEqual(patchLog[1], { expectedVersion: 15, speedTestSchedule: { intervalSec: 2400 } });
  assert.equal(serverState.speedTestSchedule.intervalSec, 2400);

  // 3. Scheduler validation & minimal patch: 600/0 with autoStart=true allowed, 0/0 with autoStart=true rejected, 0/0 with autoStart=false allowed.
  patchLog.length = 0;
  elements.get("scRef").value = "0";
  elements.get("scHealth").value = "0";
  elements.get("scAutoStart").checked = true;
  await elements.get("scSave").onclick();
  assert.equal(patchLog.length, 0, "0/0 with autoStart=true must be rejected client-side");

  elements.get("scRef").value = "600";
  elements.get("scHealth").value = "0";
  elements.get("scAutoStart").checked = true;
  await elements.get("scSave").onclick();
  assert.equal(patchLog.length, 1);
  assert.deepEqual(patchLog[0], { expectedVersion: 16, refreshIntervalSec: 600, healthCheckSec: 0 });
  assert.equal(serverState.schedulerConfig.refreshIntervalSec, 600);
  assert.equal(serverState.schedulerConfig.healthCheckSec, 0);

  // 4. IP Auto-Update disjoint edit auto-rebases across concurrent update.
  patchLog.length = 0;
  elements.get("ipBackoff").value = "0";
  elements.get("ipBackoff").dispatchEvent("input");
  serverState.ipAutoUpdate.probeOnUpdate = false;
  serverState.configVersion = 18;
  await elements.get("ipSave").onclick();
  assert.equal(patchLog.length, 2);
  assert.deepEqual(patchLog[0], { expectedVersion: 17, ipAutoUpdate: { retryBackoffSec: 0 } });
  assert.deepEqual(patchLog[1], { expectedVersion: 18, ipAutoUpdate: { retryBackoffSec: 0 } });
  assert.equal(serverState.ipAutoUpdate.retryBackoffSec, 0);
  assert.equal(serverState.ipAutoUpdate.probeOnUpdate, false);

  // 5. Logging settings disjoint auto-rebase vs same-field conflict.
  patchLog.length = 0;
  W.state.activeView = "logs";
  W.state.logsTab = "live";
  W.state.logsHydrated = true;
  W.renderLogsView(root);
  // Remote flips logFileEnabled=true while local changes logLevel="debug" -> disjoint, auto-rebases!
  serverState.logging.fileEnabled = true;
  serverState.configVersion = 20;
  elements.get("selLogLevel").value = "debug";
  await elements.get("selLogLevel").onchange();
  assert.equal(patchLog.length, 2);
  assert.deepEqual(patchLog[0], { expectedVersion: 19, logLevel: "debug" });
  assert.deepEqual(patchLog[1], { expectedVersion: 20, logLevel: "debug" });
  assert.equal(serverState.logging.level, "debug");
  assert.equal(serverState.logging.fileEnabled, true);

  // Remote changes logLevel="error" while local picks "warn" -> true conflict, preserves selection & warns!
  patchLog.length = 0;
  serverState.logging.level = "error";
  serverState.configVersion = 22;
  elements.get("selLogLevel").value = "warn";
  await elements.get("selLogLevel").onchange();
  assert.equal(patchLog.length, 1);
  assert.equal(serverState.logging.level, "error", "remote logLevel must not be silently overwritten on conflict");
  assert.equal(elements.get("selLogLevel").value, "warn");
  assert.ok(elements.get("logConflictBanner").textContent.includes("Log Level"));
});

test("Hosts ApplyOutcome handling: distinguishes write failure, partial success, full success, and post-commit reload failure across manual save, restore, preview commit, and async apply", async () => {
  let rawDigest = "digest-1";
  let rawContent = "127.0.0.1 localhost # 1\n";
  let failRawGet = false;
  let nextOutcome = { hostsCommitted: true, partialSuccess: false, success: true, entryCount: 1, flush: { status: "ok" } };
  let rawGetCount = 0;

  const { window, elements, sseListeners } = createMockEnv({
    fetchImpl: async (url, init = {}) => {
      const method = init.method || "GET";
      if (url === "/api/v1/hosts/raw" && method === "GET") {
        rawGetCount++;
        if (failRawGet) {
          return { ok: false, status: 500, text: async () => JSON.stringify({ error: { code: "INTERNAL_ERROR", message: "hosts read I/O error" } }) };
        }
        return {
          ok: true,
          status: 200,
          text: async () => JSON.stringify({
            path: "/etc/hosts",
            writable: true,
            digest: rawDigest,
            sizeBytes: rawContent.length,
            content: rawContent,
          }),
        };
      }
      if ((url === "/api/v1/hosts/raw" && method === "PUT") ||
          (url === "/api/v1/hosts/restore" && method === "POST") ||
          (url.startsWith("/api/v1/hosts/restore/") && method === "POST") ||
          (url.startsWith("/api/v1/apply/previews/") && url.endsWith("/commit") && method === "POST")) {
        if (nextOutcome.hostsCommitted) {
          rawDigest = `digest-next-${rawGetCount + 1}`;
          rawContent = `127.0.0.1 localhost # ${rawDigest}\n`;
        }
        return { ok: true, status: 200, text: async () => JSON.stringify(nextOutcome) };
      }
      if (url === "/api/v1/hosts/backups") {
        return { ok: true, status: 200, text: async () => JSON.stringify([{ id: "bk-9", createdAt: "2026-12-12T10:00:00Z", sizeBytes: 24 }]) };
      }
      if (url === "/api/v1/snapshot") {
        return {
          ok: true,
          status: 200,
          text: async () => JSON.stringify({
            configVersion: 1,
            eventCursor: 10,
            info: { version: "1.5.0", os: "linux", arch: "amd64", instanceId: "inst-hosts" },
            modes: { hostsOptimize: true, sniGuard: false, effectiveMode: "hosts_optimize" },
            hosts: { path: "/etc/hosts", mode: "ip", entryCount: 1, writable: true, digest: rawDigest, entries: [] },
            proxy: { running: false, listen: "127.0.0.1:443", sniMode: "auto" },
            scheduler: { running: false, runCount: 0, healthCount: 0 },
            rules: [],
            groups: [],
          }),
        };
      }
      return { ok: true, status: 200, text: async () => "{}" };
    },
  });

  const W = window.NH_WEBUI;
  const root = elements.get("viewContainer");
  W.renderView = () => W.renderOverviewView(root);
  W.state.activeView = "overview";
  await W.loadSnapshot();
  await W.connectSSE();

  const lastToast = () => {
    const list = elements.get("toastStack").children;
    return list[list.length - 1];
  };

  // --- 1. Manual hosts save ---
  // 1a. Write failed (hostsCommitted=false) -> error shown, editor text & old digest kept.
  const digestBeforeFail = W.state.hostsRaw.digest;
  const rawGetsBefore = rawGetCount;
  nextOutcome = { hostsCommitted: false, partialSuccess: false, success: false, warnings: ["permission denied"] };
  elements.get("hostsRawContent").value = "127.0.0.1 localhost\n9.9.9.9 keep.me\n";
  await elements.get("btnHostsRawSave").onclick();
  assert.equal(W.state.hostsRaw.digest, digestBeforeFail, "write failure must retain old digest");
  assert.equal(rawGetCount, rawGetsBefore, "write failure must not reload raw hosts");
  assert.equal(elements.get("hostsRawContent").value, "127.0.0.1 localhost\n9.9.9.9 keep.me\n");
  assert.ok(lastToast().className.includes("err"));
  assert.ok(elements.get("hostsRawFeedback").textContent.includes("permission denied"));

  // 1b. Partial success (hostsCommitted=true, partialSuccess=true, success=false) -> warning toast/notice AND reloads digest!
  nextOutcome = {
    hostsCommitted: true,
    partialSuccess: true,
    success: false,
    entryCount: 2,
    flush: { status: "failed", error: "dns service offline" },
    stateError: "state.json read-only",
    warnings: ["state.json update failed: state.json read-only"],
  };
  await elements.get("btnHostsRawSave").onclick();
  assert.notEqual(W.state.hostsRaw.digest, digestBeforeFail, "partial success MUST reload raw hosts digest");
  assert.ok(lastToast().className.includes("warn"), "partial success should show warning toast");
  assert.ok(lastToast().textContent.includes("state.json read-only"));
  assert.ok(elements.get("hostsRawFeedback").className.includes("warn"));

  // 1c. Full success -> success toast & refreshed digest.
  const digestBeforeOk = W.state.hostsRaw.digest;
  nextOutcome = { hostsCommitted: true, partialSuccess: false, success: true, entryCount: 2, flush: { status: "ok" } };
  await elements.get("btnHostsRawSave").onclick();
  assert.notEqual(W.state.hostsRaw.digest, digestBeforeOk);
  assert.equal(lastToast().className, "toast");

  // 1d. Post-commit reload failure -> preserves editor text, marks digest stale, disables Save until clean reload!
  failRawGet = true;
  nextOutcome = { hostsCommitted: true, partialSuccess: false, success: true, entryCount: 2, flush: { status: "ok" } };
  elements.get("hostsRawContent").value = "127.0.0.1 localhost\n10.0.0.1 preserve-on-reload-fail\n";
  await elements.get("btnHostsRawSave").onclick();
  assert.equal(W.state.hostsRawStale, true);
  assert.equal(elements.get("btnHostsRawSave").disabled, true, "Save must be disabled when post-commit reload fails");
  assert.equal(elements.get("hostsRawContent").value, "127.0.0.1 localhost\n10.0.0.1 preserve-on-reload-fail\n", "editor text must be preserved on reload failure");
  assert.ok(lastToast().className.includes("err"));
  assert.ok(lastToast().textContent.includes("hosts read I/O error"));

  // Recover via Load / Reload -> re-enables Save with fresh digest.
  failRawGet = false;
  await elements.get("btnHostsRawLoad").onclick();
  assert.equal(W.state.hostsRawStale, false);
  assert.equal(elements.get("btnHostsRawSave").disabled, false);

  // --- 2. Backup restore ---
  const digestBeforeRestoreFail = W.state.hostsRaw.digest;
  nextOutcome = { hostsCommitted: false, partialSuccess: false, success: false, warnings: ["backup corrupt"] };
  await root.querySelectorAll("[data-restore-backup]")[0].onclick();
  assert.equal(W.state.hostsRaw.digest, digestBeforeRestoreFail);
  assert.ok(lastToast().className.includes("err"));

  nextOutcome = { hostsCommitted: true, partialSuccess: true, success: false, flush: { status: "failed", error: "flush err" } };
  await root.querySelectorAll("[data-restore-backup]")[0].onclick();
  assert.notEqual(W.state.hostsRaw.digest, digestBeforeRestoreFail);
  assert.ok(lastToast().className.includes("warn"));

  failRawGet = true;
  elements.get("hostsRawContent").value = "keep-across-restore-reload-fail\n";
  W.state.viewFormDirty = false;
  nextOutcome = { hostsCommitted: true, partialSuccess: false, success: true, flush: { status: "ok" } };
  await root.querySelectorAll("[data-restore-backup]")[0].onclick();
  assert.equal(W.state.hostsRawStale, true);
  assert.equal(elements.get("btnHostsRawSave").disabled, true);
  assert.equal(elements.get("hostsRawContent").value, "keep-across-restore-reload-fail\n");
  failRawGet = false;
  await elements.get("btnHostsRawLoad").onclick();

  // --- 3. Preview commit ---
  W.openPreviewModal({ planId: "plan-commit-1", summary: { added: 1, replaced: 0, removed: 0, unchanged: 0 }, changes: [] });
  const digestBeforeCommitFail = W.state.hostsRaw.digest;
  nextOutcome = { hostsCommitted: false, partialSuccess: false, success: false, warnings: ["lock busy"] };
  await elements.get("btnConfirmCommit").onclick();
  assert.equal(elements.get("modalBackdrop").classList.contains("hidden"), false, "modal stays open on uncommitted write failure");
  assert.equal(W.state.hostsRaw.digest, digestBeforeCommitFail);

  nextOutcome = { hostsCommitted: true, partialSuccess: true, success: false, entryCount: 3, stateError: "state write failed" };
  await elements.get("btnConfirmCommit").onclick();
  assert.equal(elements.get("modalBackdrop").classList.contains("hidden"), true, "modal closes once hosts are committed");
  assert.notEqual(W.state.hostsRaw.digest, digestBeforeCommitFail);
  assert.ok(lastToast().className.includes("warn"));
  assert.ok(lastToast().textContent.includes("state write failed"));

  failRawGet = true;
  elements.get("hostsRawContent").value = "keep-across-commit-reload-fail\n";
  W.state.viewFormDirty = false;
  W.openPreviewModal({ planId: "plan-commit-2", summary: { added: 1, replaced: 0, removed: 0, unchanged: 0 }, changes: [] });
  nextOutcome = { hostsCommitted: true, partialSuccess: false, success: true, entryCount: 3, flush: { status: "ok" } };
  await elements.get("btnConfirmCommit").onclick();
  assert.equal(W.state.hostsRawStale, true);
  assert.equal(elements.get("btnHostsRawSave").disabled, true);
  assert.equal(elements.get("hostsRawContent").value, "keep-across-commit-reload-fail\n");
  failRawGet = false;
  await elements.get("btnHostsRawLoad").onclick();

  // --- 3b. Topbar hosts restore outcome handling ---
  const digestBeforeTopRestore = W.state.hostsRaw.digest;
  const restoreFail = await W.handleHostsApplyOutcome(
    { hostsCommitted: false, partialSuccess: false, success: false, warnings: ["restore blocked"] },
    { action: "restore" },
  );
  assert.equal(restoreFail.outcome.committed, false);
  assert.equal(W.state.hostsRaw.digest, digestBeforeTopRestore);
  assert.ok(lastToast().className.includes("err"));

  rawDigest = "digest-after-top-restore";
  rawContent = "127.0.0.1 localhost # restored\n";
  const restoreWarn = await W.handleHostsApplyOutcome(
    { hostsCommitted: true, partialSuccess: true, success: false, flush: { status: "failed", error: "dns cache busy" } },
    { action: "restore" },
  );
  assert.equal(restoreWarn.outcome.status, "partial");
  assert.equal(W.state.hostsRaw.digest, "digest-after-top-restore");
  assert.ok(lastToast().className.includes("warn"));
  assert.ok(lastToast().textContent.includes("dns cache busy"));

  failRawGet = true;
  elements.get("hostsRawContent").value = "keep-across-top-restore-reload-fail\n";
  W.state.viewFormDirty = false;
  const restoreReloadFail = await W.handleHostsApplyOutcome(
    { hostsCommitted: true, partialSuccess: false, success: true, flush: { status: "ok" } },
    { action: "restore" },
  );
  assert.ok(restoreReloadFail.reloadError);
  assert.equal(W.state.hostsRawStale, true);
  assert.equal(elements.get("btnHostsRawSave").disabled, true);
  assert.equal(elements.get("hostsRawContent").value, "keep-across-top-restore-reload-fail\n");
  failRawGet = false;
  await elements.get("btnHostsRawLoad").onclick();

  // --- 4. Async apply job completion via SSE ---
  const jobHandler = sseListeners.get("job.completed");
  const digestBeforeApply = W.state.hostsRaw.digest;
  await jobHandler({
    data: JSON.stringify({
      instanceId: "inst-hosts",
      seq: 21,
      type: "job.completed",
      jobId: "job-apply-fail",
      payload: {
        jobId: "job-apply-fail",
        kind: "apply",
        status: "completed",
        report: { hostsCommitted: false, partialSuccess: false, success: false, warnings: ["no writable hosts"] },
      },
    }),
  });
  assert.equal(W.state.hostsRaw.digest, digestBeforeApply);
  assert.ok(lastToast().className.includes("err"));

  rawDigest = "digest-after-async-partial";
  rawContent = "127.0.0.1 localhost # async-partial\n";
  await jobHandler({
    data: JSON.stringify({
      instanceId: "inst-hosts",
      seq: 22,
      type: "job.completed",
      jobId: "job-apply-partial",
      payload: {
        jobId: "job-apply-partial",
        kind: "apply",
        status: "completed",
        report: { hostsCommitted: true, partialSuccess: true, success: false, entryCount: 4, stateError: "disk quota exceeded" },
      },
    }),
  });
  assert.equal(W.state.hostsRaw.digest, "digest-after-async-partial");
  assert.ok(lastToast().className.includes("warn"));
  assert.ok(lastToast().textContent.includes("disk quota exceeded"));

  failRawGet = true;
  elements.get("hostsRawContent").value = "keep-across-async-apply-reload-fail\n";
  W.state.viewFormDirty = false;
  await jobHandler({
    data: JSON.stringify({
      instanceId: "inst-hosts",
      seq: 23,
      type: "job.completed",
      jobId: "job-apply-reload-fail",
      payload: {
        jobId: "job-apply-reload-fail",
        kind: "apply",
        status: "completed",
        report: { hostsCommitted: true, partialSuccess: false, success: true, entryCount: 4, flush: { status: "ok" } },
      },
    }),
  });
  assert.equal(W.state.hostsRawStale, true);
  assert.equal(elements.get("btnHostsRawSave").disabled, true);
  assert.equal(elements.get("hostsRawContent").value, "keep-across-async-apply-reload-fail\n");
});

test("IP Auto-Update run displays lastError toast on HTTP 200 failure instead of generic success", async () => {
  let runResponse = { totalAttempts: 2, lastPoolSize: 0, lastError: "refresh failed" };
  const { window, elements } = createMockEnv({
    fetchImpl: async (url, init = {}) => {
      if (url === "/api/v1/ip-update/run" && init.method === "POST") {
        return { ok: true, status: 200, text: async () => JSON.stringify(runResponse) };
      }
      if (url === "/api/v1/snapshot") {
        return { ok: true, status: 200, text: async () => JSON.stringify(window.NH_WEBUI.state.snapshot) };
      }
      return { ok: true, status: 200, text: async () => "{}" };
    },
  });
  const W = window.NH_WEBUI;
  const root = elements.get("viewContainer");
  W.state.activeView = "scheduler";
  W.state.snapshot = {
    configVersion: 3,
    eventCursor: 1,
    info: { version: "1.5.0", os: "linux", arch: "amd64", instanceId: "inst-ipup" },
    modes: { hostsOptimize: true, sniGuard: false, effectiveMode: "hosts_optimize" },
    hosts: { path: "/etc/hosts", mode: "ip", entryCount: 0, writable: true, entries: [] },
    scheduler: { running: false, refreshIntervalSec: 0, healthCheckSec: 0, recentEvents: [] },
    ipAutoUpdate: { enabled: true, running: false, intervalSec: 3600, attemptsPerInterval: 3, retryBackoffSec: 30, lastError: "", recentEvents: [] },
    speedTestSchedule: { running: false, enabled: false, intervalSec: 3600, applyOnSuccess: false, recentEvents: [] },
    rules: [],
    groups: [],
  };
  W.renderSchedulerView(root);

  await elements.get("ipRunNow").onclick();
  const errToast = elements.get("toastStack").children.at(-1);
  assert.ok(errToast.className.includes("err"), "lastError must trigger an error toast");
  assert.ok(errToast.textContent.includes("refresh failed"), `expected error toast to include lastError, got: ${errToast.textContent}`);

  runResponse = { totalAttempts: 3, lastPoolSize: 20, lastError: "" };
  await elements.get("ipRunNow").onclick();
  const okToast = elements.get("toastStack").children.at(-1);
  assert.equal(okToast.className, "toast");
  assert.ok(okToast.textContent.includes("finished"));
});

test("Snapshot monotonic sequencing discards out-of-order stale snapshots and resets cursor and state on Core instanceId switch", async () => {
  const pending = [];
  const { window, eventSources } = createMockEnv({
    fetchImpl: async (url) => {
      if (url === "/api/v1/snapshot") {
        return new Promise((resolve) => pending.push(resolve));
      }
      return { ok: true, status: 200, text: async () => "[]" };
    },
  });
  const W = window.NH_WEBUI;
  W.state.activeView = "rules";

  const makeResp = (configVersion, eventCursor, instanceId) => ({
    ok: true,
    status: 200,
    text: async () => JSON.stringify({
      configVersion,
      eventCursor,
      info: { version: "1.5.0", os: "linux", arch: "amd64", instanceId },
      modes: { hostsOptimize: true, sniGuard: false, effectiveMode: "hosts_optimize" },
      hosts: { path: "/etc/hosts", mode: "ip", entryCount: 0, writable: true, entries: [] },
      proxy: { running: false, listen: "127.0.0.1:443", sniMode: "auto" },
      scheduler: { running: false, runCount: 0, healthCount: 0 },
      rules: [],
      groups: [],
    }),
  });

  // Start req #1 (v12, cursor 120) then req #2 (v13, cursor 130); resolve v13 FIRST, then v12 LATE!
  const p1 = W.loadSnapshot();
  const p2 = W.loadSnapshot();
  assert.equal(pending.length, 2);

  pending[1](makeResp(13, 130, "inst-A"));
  assert.equal(await p2, true);
  assert.equal(W.state.snapshot.configVersion, 13);
  assert.equal(W.state.lastEventCursor, 130);

  pending[0](makeResp(12, 120, "inst-A"));
  assert.equal(await p1, false, "late v12 snapshot must be discarded");
  assert.equal(W.state.snapshot.configVersion, 13, "configVersion must remain 13");
  assert.equal(W.state.lastEventCursor, 130, "cursor must stay consistent with v13");

  // Seed owned preview job and logsReqSeq, then switch to a new Core instanceId whose eventCursor starts LOWER (3 < 130).
  W.state.ownedPreviewJobIds.add("job-old-inst");
  const logsSeqBefore = W.state.logsReqSeq;
  const p3 = W.loadSnapshot();
  pending[2](makeResp(1, 3, "inst-B"));
  assert.equal(await p3, true);

  assert.equal(W.state.lastInstanceId, "inst-B");
  assert.equal(W.state.lastEventCursor, 3, "new Core instanceId must reset cursor downward cleanly");
  assert.ok(W.state.logsReqSeq > logsSeqBefore, "instance switch must invalidate pending log queries");
  assert.equal(W.state.ownedPreviewJobIds.size, 0, "instance switch must clear owned preview job IDs");
  assert.ok(eventSources.length >= 1 && eventSources.at(-1).url.includes("cursor=3"), `expected SSE reconnect with cursor=3, got ${eventSources.at(-1)?.url}`);
});

test("Preview confirmation modal opens strictly for the initiating tab's own preview jobs across Desktop, sibling tab, early completion, and SSE replay", async () => {
  let pendingPostResolve = null;
  let nextPostJob = { jobId: "job-tab-a-1", kind: "preview", status: "running" };
  let holdPost = false;

  const { window, sseListeners } = createMockEnv({
    fetchImpl: async (url, init = {}) => {
      if (url === "/api/v1/apply/previews" && init.method === "POST") {
        if (holdPost) {
          return new Promise((resolve) => {
            pendingPostResolve = (job) => resolve({ ok: true, status: 202, text: async () => JSON.stringify(job) });
          });
        }
        return { ok: true, status: 202, text: async () => JSON.stringify(nextPostJob) };
      }
      return { ok: true, status: 200, text: async () => "{}" };
    },
  });

  const W = window.NH_WEBUI;
  const openedPlans = [];
  W.openPreviewModal = (plan) => openedPlans.push(plan.planId);
  W.state.snapshot = {
    configVersion: 1,
    eventCursor: 1,
    info: { version: "1.5.0", os: "linux", arch: "amd64", instanceId: "inst-prev" },
    modes: { hostsOptimize: true, sniGuard: false, effectiveMode: "hosts_optimize" },
    hosts: { path: "/etc/hosts", mode: "ip", entryCount: 0, writable: true, entries: [] },
    activeJob: { jobId: "job-desktop-1", kind: "preview", source: "desktop", status: "running" },
    rules: [],
    groups: [],
  };
  await W.connectSSE();
  const onJobCompleted = sseListeners.get("job.completed");

  // 1. Desktop preview completes -> updates activeJob/lastJob, MUST NOT open WebUI preview modal.
  await onJobCompleted({
    data: JSON.stringify({
      instanceId: "inst-prev",
      seq: 10,
      type: "job.completed",
      jobId: "job-desktop-1",
      payload: {
        jobId: "job-desktop-1",
        kind: "preview",
        source: "desktop",
        status: "completed",
        report: { planId: "plan-desktop-1" },
      },
    }),
  });
  assert.equal(W.state.snapshot.activeJob, null, "job status must still synchronize");
  assert.equal(W.state.snapshot.lastJob.jobId, "job-desktop-1");
  assert.deepEqual(openedPlans, [], "Desktop preview must not open WebUI modal");

  // 2. Sibling WebUI tab preview completes (source="webui", unowned jobId) -> MUST NOT open modal.
  await onJobCompleted({
    data: JSON.stringify({
      instanceId: "inst-prev",
      seq: 11,
      type: "job.completed",
      jobId: "job-other-tab",
      payload: {
        jobId: "job-other-tab",
        kind: "preview",
        source: "webui",
        status: "completed",
        report: { planId: "plan-other-tab" },
      },
    }),
  });
  assert.deepEqual(openedPlans, [], "another WebUI tab's preview must not open this tab's modal");

  // 3. Initiating tab's own preview completing normally -> opens modal once.
  holdPost = false;
  nextPostJob = { jobId: "job-own-1", kind: "preview", status: "running" };
  await W.startPreviewJob({ fresh: false, withSpeed: false });
  await onJobCompleted({
    data: JSON.stringify({
      instanceId: "inst-prev",
      seq: 12,
      type: "job.completed",
      jobId: "job-own-1",
      payload: {
        jobId: "job-own-1",
        kind: "preview",
        source: "webui",
        status: "completed",
        report: { planId: "plan-own-1" },
      },
    }),
  });
  assert.deepEqual(openedPlans, ["plan-own-1"]);

  // 4. SSE reconnect replays the exact same completed preview event -> MUST NOT re-open modal!
  await onJobCompleted({
    data: JSON.stringify({
      instanceId: "inst-prev",
      seq: 12,
      type: "job.completed",
      jobId: "job-own-1",
      payload: {
        jobId: "job-own-1",
        kind: "preview",
        source: "webui",
        status: "completed",
        report: { planId: "plan-own-1" },
      },
    }),
  });
  assert.deepEqual(openedPlans, ["plan-own-1"], "replayed preview completion must not reopen modal");

  // 5. Initiating tab's own preview completes BEFORE POST /api/v1/apply/previews resolves (without requestId echo)
  //    while another tab's completion ALSO arrives in flight -> only matching jobId opens when POST resolves!
  holdPost = true;
  const postPromise = W.startPreviewJob({ fresh: true, withSpeed: false });
  await onJobCompleted({
    data: JSON.stringify({
      instanceId: "inst-prev",
      seq: 13,
      type: "job.completed",
      jobId: "job-other-in-flight",
      payload: {
        jobId: "job-other-in-flight",
        kind: "preview",
        source: "webui",
        status: "completed",
        report: { planId: "plan-other-in-flight" },
      },
    }),
  });
  await onJobCompleted({
    data: JSON.stringify({
      instanceId: "inst-prev",
      seq: 14,
      type: "job.completed",
      jobId: "job-own-early",
      payload: {
        jobId: "job-own-early",
        kind: "preview",
        source: "webui",
        status: "completed",
        report: { planId: "plan-own-early" },
      },
    }),
  });
  assert.deepEqual(openedPlans, ["plan-own-1"], "early completion without requestId must wait until POST confirms ownership");
  pendingPostResolve({ jobId: "job-own-early", kind: "preview", status: "running" });
  await postPromise;
  assert.deepEqual(openedPlans, ["plan-own-1", "plan-own-early"], "matching stashed preview must open as soon as POST resolves");
});

test("Logs query sequencing discards delayed full and incremental fetchLogs after logs.cleared and manual clear while preserving new live SSE entries", async () => {
  const pendingLogs = [];
  const { window, elements, sseListeners } = createMockEnv({
    fetchImpl: async (url, init = {}) => {
      const method = init.method || "GET";
      if (url.startsWith("/api/v1/logs") && method === "GET") {
        return new Promise((resolve) => pendingLogs.push({ url, resolve }));
      }
      if (url === "/api/v1/logs" && method === "DELETE") {
        return { ok: true, status: 200, text: async () => JSON.stringify({ cleared: true }) };
      }
      if (url === "/api/v1/snapshot") {
        return { ok: true, status: 200, text: async () => JSON.stringify(window.NH_WEBUI.state.snapshot) };
      }
      return { ok: true, status: 200, text: async () => "{}" };
    },
  });

  const W = window.NH_WEBUI;
  const root = elements.get("viewContainer");
  W.state.activeView = "logs";
  W.state.logsTab = "live";
  W.state.snapshot = {
    configVersion: 1,
    eventCursor: 10,
    info: { version: "1.5.0", os: "linux", arch: "amd64", instanceId: "inst-logs" },
    modes: { hostsOptimize: true, sniGuard: false, effectiveMode: "hosts_optimize" },
    hosts: { path: "/etc/hosts", mode: "ip", entryCount: 0, writable: true, entries: [] },
    logging: { level: "info", fileEnabled: false, ringCount: 1, ringCap: 2000, components: ["core"] },
    rules: [],
    groups: [],
  };
  await W.connectSSE();
  W.renderLogsView(root);

  const onLogsCleared = sseListeners.get("logs.cleared");
  const onLogEntry = sseListeners.get("log.entry");

  // 1. Start delayed full fetchLogs AND delayed incremental fetchLogs({ afterSeq: 5 }).
  const fullPromise = W.fetchLogs(undefined, { replace: true });
  const incPromise = W.fetchLogs(undefined, { afterSeq: 5 });
  assert.equal(pendingLogs.length, 2);
  assert.ok(pendingLogs[1].url.includes("sinceSeq=5"));

  // SSE logs.cleared arrives, followed immediately by a brand-new live SSE entry.
  await onLogsCleared({ data: JSON.stringify({ instanceId: "inst-logs", seq: 20, type: "logs.cleared" }) });
  await onLogEntry({
    data: JSON.stringify({
      instanceId: "inst-logs",
      seq: 21,
      type: "log.entry",
      payload: { seq: 1, timestamp: "2026-12-12T12:00:01Z", level: "info", component: "core", message: "live-after-sse-clear" },
    }),
  });

  // Resolve both delayed pre-clear responses -> BOTH must be discarded while live-after-sse-clear stays!
  pendingLogs[0].resolve({
    ok: true,
    status: 200,
    text: async () => JSON.stringify([{ seq: 1, level: "warn", component: "core", message: "stale-full-before-clear" }]),
  });
  pendingLogs[1].resolve({
    ok: true,
    status: 200,
    text: async () => JSON.stringify([{ seq: 6, level: "warn", component: "core", message: "stale-inc-before-clear" }]),
  });
  await Promise.all([fullPromise, incPromise]);
  assert.deepEqual(Array.from(W.state.logsList, (e) => e.message), ["live-after-sse-clear"]);

  // 2. Start another delayed full + incremental fetch, then trigger manual Clear button (#btnLogsClear) + new live SSE entry!
  const manualFull = W.fetchLogs(undefined, { replace: false });
  const manualInc = W.fetchLogs(undefined, { afterSeq: 10 });
  assert.equal(pendingLogs.length, 4);

  await elements.get("btnLogsClear").onclick();
  await onLogEntry({
    data: JSON.stringify({
      instanceId: "inst-logs",
      seq: 25,
      type: "log.entry",
      payload: { seq: 1, timestamp: "2026-12-12T12:00:05Z", level: "info", component: "core", message: "live-after-manual-clear" },
    }),
  });

  pendingLogs[2].resolve({
    ok: true,
    status: 200,
    text: async () => JSON.stringify([{ seq: 99, level: "error", component: "core", message: "stale-before-manual-clear" }]),
  });
  pendingLogs[3].resolve({
    ok: true,
    status: 200,
    text: async () => JSON.stringify([{ seq: 100, level: "error", component: "core", message: "stale-inc-before-manual-clear" }]),
  });
  await Promise.all([manualFull, manualInc]);
  assert.deepEqual(Array.from(W.state.logsList, (e) => e.message), ["live-after-manual-clear"]);
});

test("resync_required clears stale logs immediately and prevents concurrent loadSnapshot from superseding replace:true hydration", async () => {
  const logFetches = [];
  const snapResolvers = [];
  const { window, elements, sseListeners } = createMockEnv({
    fetchImpl: async (url) => {
      if (url.startsWith("/api/v1/logs")) {
        return new Promise((resolve) => logFetches.push({ url, resolve }));
      }
      if (url === "/api/v1/snapshot") {
        return new Promise((resolve) => snapResolvers.push(resolve));
      }
      return { ok: true, status: 200, text: async () => "{}" };
    },
  });
  const W = window.NH_WEBUI;
  const root = elements.get("viewContainer");
  W.state.activeView = "logs";
  W.state.logsTab = "live";
  W.state.logsHydrated = true;
  W.state.logsList = [
    { seq: 1, level: "warn", component: "core", message: "stale-cleared-1" },
    { seq: 2, level: "error", component: "core", message: "stale-cleared-2" },
  ];
  W.state.snapshot = {
    configVersion: 1,
    eventCursor: 10,
    info: { version: "1.5.0", os: "linux", arch: "amd64", instanceId: "inst-resync" },
    modes: { hostsOptimize: true, sniGuard: false, effectiveMode: "hosts_optimize" },
    hosts: { path: "/etc/hosts", mode: "ip", entryCount: 0, writable: true, entries: [] },
    logging: { level: "info", fileEnabled: false, ringCount: 2, ringCap: 2000, components: ["core"] },
    rules: [],
    groups: [],
  };
  await W.connectSSE();
  W.renderLogsView(root);

  const onResync = sseListeners.get("resync_required");
  await onResync({ data: JSON.stringify({ instanceId: "inst-resync", type: "resync_required", seq: 40 }) });

  // Stale logs must be cleared immediately and a single replace:true (limit=1000) fetch started.
  assert.deepEqual(Array.from(W.state.logsList), [], "resync_required must clear state.logsList immediately");
  assert.equal(logFetches.length, 1);
  assert.ok(logFetches[0].url.includes("limit=1000"));
  assert.equal(snapResolvers.length, 1);

  // Resolve concurrent loadSnapshot FIRST while replace:true log fetch is still in flight.
  snapResolvers[0]({
    ok: true,
    status: 200,
    text: async () => JSON.stringify({ ...W.state.snapshot, eventCursor: 41 }),
  });
  await new Promise((r) => setImmediate(r));

  // loadSnapshot MUST NOT issue a competing replace:false /api/v1/logs fetch.
  assert.equal(logFetches.length, 1, "concurrent loadSnapshot must not supersede active replace:true fetch");

  // Direct non-replacing hydrateLogs must also be skipped while replace:true is in flight.
  await W.hydrateLogs();
  assert.equal(logFetches.length, 1);

  // Now resolve the replace:true resync fetch -> fresh logs appear with no stale logs resurrected.
  logFetches[0].resolve({
    ok: true,
    status: 200,
    text: async () => JSON.stringify([{ seq: 10, level: "info", component: "core", message: "fresh-after-resync" }]),
  });
  await new Promise((r) => setImmediate(r));

  assert.equal(W.state.logsHydrated, true);
  assert.equal(W.state.logsReplaceReqSeq, 0);
  assert.deepEqual(Array.from(W.state.logsList, (e) => e.message), ["fresh-after-resync"]);
});

test("Logging instant conflict banner provides Apply Selection button and preserves logLevel draft when toggling chkLogFile", async () => {
  const patches = [];
  const server = {
    configVersion: 10,
    logging: { level: "info", fileEnabled: true },
  };
  const { window, elements } = createMockEnv({
    fetchImpl: async (url, init = {}) => {
      const method = init.method || "GET";
      if (url === "/api/v1/config" && method === "PATCH") {
        const body = JSON.parse(init.body);
        patches.push(body);
        if (body.expectedVersion !== server.configVersion) {
          return {
            ok: false,
            status: 409,
            text: async () => JSON.stringify({ error: { code: "VERSION_CONFLICT", message: "stale version" } }),
          };
        }
        server.configVersion++;
        if (body.logLevel !== undefined) server.logging.level = body.logLevel;
        if (body.logFileEnabled !== undefined) server.logging.fileEnabled = body.logFileEnabled;
        return { ok: true, status: 200, text: async () => JSON.stringify({ version: server.configVersion }) };
      }
      if (url === "/api/v1/snapshot") {
        return {
          ok: true,
          status: 200,
          text: async () => JSON.stringify({
            configVersion: server.configVersion,
            eventCursor: server.configVersion,
            info: { version: "1.5.0", os: "linux", arch: "amd64", instanceId: "inst-log-cfg" },
            modes: { hostsOptimize: true, sniGuard: false, effectiveMode: "hosts_optimize" },
            hosts: { path: "/etc/hosts", mode: "ip", entryCount: 0, writable: true, entries: [] },
            logging: { level: server.logging.level, fileEnabled: server.logging.fileEnabled, ringCount: 0, ringCap: 2000, components: [] },
            rules: [],
            groups: [],
          }),
        };
      }
      return { ok: true, status: 200, text: async () => "[]" };
    },
  });

  const W = window.NH_WEBUI;
  const root = elements.get("viewContainer");
  W.renderView = () => W.renderLogsView(root);
  W.state.activeView = "logs";
  W.state.logsTab = "live";
  W.state.logsHydrated = true;
  await W.loadSnapshot();

  // Remote changes logLevel to "error" (v11) while local selects "warn" -> conflict!
  server.logging.level = "error";
  server.configVersion = 11;
  elements.get("selLogLevel").value = "warn";
  await elements.get("selLogLevel").onchange();

  assert.equal(server.logging.level, "error");
  assert.equal(elements.get("selLogLevel").value, "warn");
  assert.equal(elements.get("logConflictBanner").classList.contains("hidden"), false);
  assert.equal(elements.get("btnLogConflictApply").classList.contains("hidden"), false);

  // Toggling chkLogFile while logLevel has an active conflict patches ONLY logFileEnabled and preserves logLevel draft & banner!
  patches.length = 0;
  elements.get("chkLogFile").checked = false;
  await elements.get("chkLogFile").onchange();

  assert.deepEqual(patches, [{ expectedVersion: 11, logFileEnabled: false }]);
  assert.equal(server.logging.fileEnabled, false);
  assert.equal(server.logging.level, "error", "toggling chkLogFile must not overwrite remote logLevel without confirmation");
  assert.equal(elements.get("selLogLevel").value, "warn", "pending logLevel draft must be preserved across chkLogFile toggle");
  assert.equal(elements.get("chkLogFile").checked, false);
  assert.equal(elements.get("logConflictBanner").classList.contains("hidden"), false);
  assert.equal(elements.get("btnLogConflictApply").classList.contains("hidden"), false);

  // Clicking Apply Selection confirms the kept logLevel ("warn") using the updated version (12) and clears the conflict banner!
  patches.length = 0;
  await elements.get("btnLogConflictApply").onclick();

  assert.deepEqual(patches, [{ expectedVersion: 12, logLevel: "warn" }]);
  assert.equal(server.logging.level, "warn");
  assert.equal(elements.get("logConflictBanner").classList.contains("hidden"), true);
  assert.equal(elements.get("btnLogConflictApply").classList.contains("hidden"), true);
});

test("Dedicated hostsRawDirty flag prevents dirty state on another tab from falsely marking manual hosts editor stale", async () => {
  let rawDigest = "d-1";
  let rawContent = "127.0.0.1 localhost\n";
  const { window, elements } = createMockEnv({
    fetchImpl: async (url) => {
      if (url === "/api/v1/hosts/raw") {
        return {
          ok: true,
          status: 200,
          text: async () => JSON.stringify({ path: "/etc/hosts", writable: true, digest: rawDigest, sizeBytes: rawContent.length, content: rawContent }),
        };
      }
      if (url === "/api/v1/hosts/backups") {
        return { ok: true, status: 200, text: async () => "[]" };
      }
      if (url === "/api/v1/snapshot") {
        return {
          ok: true,
          status: 200,
          text: async () => JSON.stringify({
            configVersion: 1,
            eventCursor: 1,
            info: { version: "1.5.0", os: "linux", arch: "amd64", instanceId: "inst-dirty" },
            modes: { hostsOptimize: true, sniGuard: false, effectiveMode: "hosts_optimize" },
            hosts: { path: "/etc/hosts", mode: "ip", entryCount: 0, writable: true, digest: rawDigest, entries: [] },
            proxy: { running: false, listen: "127.0.0.1:443", sniMode: "auto" },
            scheduler: { running: false, runCount: 0, healthCount: 0 },
            rules: [{ id: "r1", name: "R1", group: "G", enabled: true, domains: ["example.com"] }],
            groups: [{ name: "G", total: 1, enabled: 1 }],
            subscriptions: [{ id: "s1", name: "S1", url: "https://example.com/s.yaml", enabled: true }],
          }),
        };
      }
      return { ok: true, status: 200, text: async () => "{}" };
    },
  });

  const W = window.NH_WEBUI;
  const root = elements.get("viewContainer");
  W.state.activeView = "overview";
  await W.loadSnapshot();
  assert.equal(W.state.hostsRawDirty, false);
  assert.equal(W.state.hostsRawStale, false);

  // Switch to Rules tab and click Edit (sets viewFormDirty=true, must NOT set hostsRawDirty).
  W.state.activeView = "rules";
  W.renderRulesView(root);
  root.querySelectorAll("[data-edit-rule]")[0].onclick();
  assert.equal(W.state.viewFormDirty, true);
  assert.equal(W.state.hostsRawDirty, false);

  // External hosts apply/restore completes while viewFormDirty=true on Rules tab -> hostsRaw reloads cleanly, NOT stale!
  rawDigest = "d-2";
  rawContent = "127.0.0.1 localhost # updated\n";
  await W.handleHostsApplyOutcome({ hostsCommitted: true, success: true, entryCount: 1, flush: { status: "ok" } }, { action: "apply" });
  assert.equal(W.state.hostsRawStale, false, "dirty state on another tab must NOT mark hostsRawStale");
  assert.equal(W.state.hostsRaw.digest, "d-2");

  // Subscriptions edit also must NOT set hostsRawDirty.
  W.renderSubscriptionsView(root);
  root.querySelectorAll("[data-sub-edit]")[0].onclick();
  assert.equal(W.state.viewFormDirty, true);
  assert.equal(W.state.hostsRawDirty, false);

  // Back on Overview: editing hostsRawContent DOES set hostsRawDirty and preserves draft as stale on external apply.
  W.state.activeView = "overview";
  W.state.viewFormDirty = false;
  W.renderOverviewView(root);
  elements.get("hostsRawContent").value = "127.0.0.1 localhost # unsaved-local-edit\n";
  elements.get("hostsRawContent").dispatchEvent("input");
  assert.equal(W.state.hostsRawDirty, true);

  rawDigest = "d-3";
  rawContent = "127.0.0.1 localhost # external-3\n";
  await W.handleHostsApplyOutcome({ hostsCommitted: true, success: true, entryCount: 1, flush: { status: "ok" } }, { action: "restore" });
  assert.equal(W.state.hostsRawStale, true, "genuine unsaved manual hosts draft MUST mark hostsRawStale");
  assert.equal(W.state.hostsRawDraft, "127.0.0.1 localhost # unsaved-local-edit\n");

  // Load / Reload clears hostsRawDirty and hostsRawStale.
  await elements.get("btnHostsRawLoad").onclick();
  assert.equal(W.state.hostsRawDirty, false);
  assert.equal(W.state.hostsRawStale, false);
});

test("Extended WebUI features: Core update, skipped rules, rule fields & reset, DNS resolve, proxy inspect, CA download, jobs/metrics, state reset, log file download, advanced settings, split SSE, and i18n key coverage", async () => {
  const calls = [];
  const mockSnap = {
    configVersion: 4,
    eventCursor: 12,
    info: { version: "1.4.0", os: "linux", arch: "amd64", instanceId: "i1" },
    modes: { hostsOptimize: true, sniGuard: false, effectiveMode: "hosts_optimize" },
    hosts: { path: "/etc/hosts", mode: "ip", entryCount: 0, writable: true, digest: "d1", entries: [] },
    proxy: { running: true, listen: "127.0.0.1:443", sniMode: "fragment", httpListenError: "port 80 busy" },
    ca: { exists: true, systemTrusted: false, certPath: "/etc/nh/ca.pem" },
    scheduler: { running: false, runCount: 0, healthCount: 0 },
    dnsServer: { running: false, enabled: false, listen: "127.0.0.1:53" },
    config: { probe: { preferFamily: "ipv4_only" }, proxy: { sniMode: "fragment", responseHeaderTimeoutSec: 30 }, dnsServer: { enabled: false, listen: "127.0.0.1:53" } },
    rules: [{ id: "gh", name: "GitHub", group: "Dev", enabled: true, builtin: true, domains: ["github.com"], resolveDomains: ["r.github.com"], forceCloudflare: true, probeUrl: "https://github.com", port: 443 }],
    groups: [{ name: "Dev", total: 1, enabled: 1 }],
  };
  const { window, elements, appendedLog, eventSources } = createMockEnv({
    fetchImpl: async (url, init = {}) => {
      calls.push({ method: init.method || "GET", url, body: init.body });
      if (url === "/api/v1/snapshot") return { ok: true, status: 200, text: async () => JSON.stringify(mockSnap) };
      if (url === "/api/v1/hosts/flush") return { ok: true, status: 200, text: async () => JSON.stringify({ status: "ok" }) };
      if (url === "/api/v1/hosts/backups/bk1") return { ok: true, status: 200, text: async () => JSON.stringify({ id: "bk1", sizeBytes: 5, content: "1.1.1.1 a" }) };
      if (url === "/api/v1/dns/resolve?domain=github.com&fresh=true") return { ok: true, status: 200, text: async () => JSON.stringify({ domain: "github.com", ips: ["140.82.121.4"], durationMs: 4 }) };
      if (url === "/api/v1/ca/cert") return { ok: true, status: 200, text: async () => "-----BEGIN CERTIFICATE-----\nX\n-----END CERTIFICATE-----\n" };
      if (url === "/api/v1/proxy/upstreams") return { ok: true, status: 200, text: async () => JSON.stringify({ upstreams: { "github.com": ["140.82.121.4"] } }) };
      if (url === "/api/v1/proxy/sni-cache") return { ok: true, status: 200, text: async () => JSON.stringify({ entries: [{ host: "github.com", mode: "fragment" }] }) };
      if (url === "/api/v1/metrics") return { ok: true, status: 200, text: async () => "nh_up 1\n" };
      if (url === "/api/v1/logs/download?file=core.log") return { ok: true, status: 200, text: async () => "logline\n" };
      if (url === "/api/v1/jobs") return { ok: true, status: 200, text: async () => JSON.stringify([{ jobId: "j1", kind: "probe", status: "completed", done: 1, total: 1 }]) };
      return { ok: true, status: 200, text: async () => JSON.stringify({}) };
    },
  });
  window.confirm = () => true;
  const W = window.NH_WEBUI;

  // Verify every static t("key") call exists in en-US catalog.
  const msgs = window.NH_I18N.MESSAGES["en-US"];
  for (const fname of ["api.js", "app.js", "modals.js", "views_core.js", "views_ops.js"]) {
    const src = fs.readFileSync(path.join(staticDir, fname), "utf8");
    for (const m of src.matchAll(/\bt\("([a-z0-9_]+)"/g)) {
      assert.ok(Object.prototype.hasOwnProperty.call(msgs, m[1]), `missing i18n key ${m[1]} referenced in ${fname}`);
    }
  }

  // Update modal shows Core section; preview modal shows skippedNoCandidate; classifyApplyOutcome records skipped.
  W.openUpdateModal({ currentVersion: "1.4.3", latestVersion: "1.4.3", updateAvailable: false, core: { currentVersion: "1.4.0", latestVersion: "1.5.0", updateAvailable: true } }, "");
  assert.ok(elements.get("modalBody").innerHTML.includes("nhctl core update apply"));
  W.openPreviewModal({ planId: "p1", summary: { added: 1, replaced: 0, removed: 0, unchanged: 0 }, skippedNoCandidate: 2, skippedRules: ["r-a", "r-b"], warnings: ["warn-1"], changes: [] });
  assert.ok(elements.get("modalBody").innerHTML.includes("r-a, r-b"));
  assert.ok(elements.get("modalBody").innerHTML.includes("warn-1"));
  const cls = W.classifyApplyOutcome({ hostsCommitted: true, success: true, skippedNoCandidate: 1, skippedRules: ["r-x"] });
  assert.ok(cls.details.some((d) => d.includes("r-x")));

  W.state.snapshot = {
    configVersion: 4,
    eventCursor: 12,
    info: { version: "1.4.0", os: "linux", arch: "amd64", instanceId: "i1" },
    modes: { hostsOptimize: true, sniGuard: false, effectiveMode: "hosts_optimize" },
    hosts: { path: "/etc/hosts", mode: "ip", entryCount: 0, writable: true, digest: "d1", entries: [] },
    proxy: { running: true, listen: "127.0.0.1:443", sniMode: "fragment", httpListenError: "port 80 busy" },
    ca: { exists: true, systemTrusted: false, certPath: "/etc/nh/ca.pem" },
    scheduler: { running: false, runCount: 0, healthCount: 0 },
    dnsServer: { running: false, enabled: false, listen: "127.0.0.1:53" },
    config: { probe: { preferFamily: "ipv4_only" }, proxy: { sniMode: "fragment", responseHeaderTimeoutSec: 30 }, dnsServer: { enabled: false, listen: "127.0.0.1:53" } },
    rules: [{ id: "gh", name: "GitHub", group: "Dev", enabled: true, builtin: true, domains: ["github.com"], resolveDomains: ["r.github.com"], forceCloudflare: true, probeUrl: "https://github.com", port: 443 }],
    groups: [{ name: "Dev", total: 1, enabled: 1 }],
  };
  W.state.backupsList = [{ id: "bk1", sizeBytes: 5, createdAt: "2026-12-01T00:00:00Z" }];
  const root = elements.get("viewContainer");

  // Overview flush & backup view
  W.renderOverviewView(root);
  await elements.get("btnHostsFlush").onclick();
  await root.querySelectorAll("[data-view-backup]")[0].onclick();
  assert.ok(calls.some((c) => c.method === "POST" && c.url === "/api/v1/hosts/flush"));
  assert.ok(calls.some((c) => c.url === "/api/v1/hosts/backups/bk1"));

  // Rules extended fields & reset buttons
  W.renderRulesView(root);
  root.querySelectorAll("[data-edit-rule]")[0].onclick();
  assert.equal(elements.get("ruleResolveDomains").value, "r.github.com");
  assert.equal(elements.get("ruleForceCF").checked, true);
  assert.equal(elements.get("ruleProbeUrl").value, "https://github.com");
  assert.equal(elements.get("rulePort").value, "443");
  await root.querySelectorAll("[data-reset-rule]")[0].onclick();
  await elements.get("btnRulesResetAll").onclick();
  assert.ok(calls.some((c) => c.method === "POST" && c.url === "/api/v1/rules/gh/reset"));
  assert.ok(calls.some((c) => c.method === "POST" && c.url === "/api/v1/rules/reset-builtins"));

  // Resolvers DNS resolve & clear
  W.renderResolversView(root);
  elements.get("dnsResolveDomain").value = "github.com";
  elements.get("dnsResolveFresh").checked = true;
  await elements.get("btnDnsResolve").onclick();
  await elements.get("btnDnsCacheClear").onclick();
  assert.ok(calls.some((c) => c.url === "/api/v1/dns/resolve?domain=github.com&fresh=true"));
  assert.ok(calls.some((c) => c.method === "POST" && c.url === "/api/v1/dns/cache/clear"));

  // Proxy httpListenError, fragment, CA download, hints, inspect
  W.renderProxyView(root);
  assert.ok(root.innerHTML.includes("port 80 busy"));
  assert.ok(root.innerHTML.includes("REQUESTS_CA_BUNDLE"));
  assert.ok(root.innerHTML.includes("NODE_EXTRA_CA_CERTS"));
  assert.ok(root.innerHTML.includes("ImportEnterpriseRoots"));
  assert.equal(elements.get("selProxySniMode").value, "fragment");
  await elements.get("caDownload").onclick();
  await elements.get("btnProxyInspectLoad").onclick();
  assert.ok(appendedLog.some((a) => a.download === "networkhelper-root-ca.pem"));
  assert.ok(calls.some((c) => c.url === "/api/v1/proxy/upstreams"));
  assert.ok(calls.some((c) => c.url === "/api/v1/proxy/sni-cache"));

  // Doctor jobs, metrics, state reset
  W.renderDoctorView(root);
  await elements.get("btnJobsRefresh").onclick();
  await elements.get("btnMetricsLoad").onclick();
  await elements.get("btnStateReset").onclick();
  assert.ok(calls.some((c) => c.url === "/api/v1/metrics"));
  assert.ok(calls.some((c) => c.method === "POST" && c.url === "/api/v1/state/reset"));

  // Logs file download & split SSE streams
  W.state.activeView = "logs";
  W.state.logsTab = "live";
  W.renderLogsView(root);
  await elements.get("btnLogsDownloadFile").onclick();
  assert.ok(appendedLog.some((a) => a.download === "core.log"));
  await W.connectSSE();
  assert.ok(eventSources.some((es) => es.url.includes("/api/v1/events?cursor=12&includeLogs=false")));
  assert.ok(eventSources.some((es) => es.url.includes("/api/v1/logs/stream")));

  // Settings advanced card
  W.renderSettingsView(root);
  assert.equal(elements.get("advPreferFamily").value, "ipv4_only");
  elements.get("advDnsEnabled").checked = true;
  await elements.get("btnSaveAdvanced").onclick();
  const advPatch = calls.find((c) => c.method === "PATCH" && c.url === "/api/v1/config");
  assert.ok(advPatch && advPatch.body.includes('"proxyResponseHeaderTimeoutSec":30') && advPatch.body.includes('"dnsServer"'));
});
