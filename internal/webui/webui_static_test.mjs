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

function decodeEntities(s) {
  return String(s ?? "")
    .replace(/&quot;/g, '"')
    .replace(/&#39;/g, "'")
    .replace(/&lt;/g, "<")
    .replace(/&gt;/g, ">")
    .replace(/&amp;/g, "&");
}

function createMockEnv({
  fetchImpl,
  loadApp = false,
  initialHash = "",
  basePath = "",
  prefersDark = false,
  localInit = {},
  sessionInit = {},
} = {}) {
  const elements = new Map();
  const bodyChildren = [];
  const appendedLog = [];
  const removedLog = [];
  const revokedUrls = [];
  const replaceStateCalls = [];
  const docListeners = {};
  const mediaListeners = [];
  let mediaDark = Boolean(prefersDark);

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
      this.attrs = {};
      this._className = "";
      this.classList = new FakeClassList(this);
      this.listeners = {};
      this.clicked = false;
      this.removed = false;
      this.children = [];
      this.subElements = [];
      this.scrollTop = 0;
      this.scrollHeight = 500;
      this.clientHeight = 500;
      this.selectionStart = null;
      this.selectionEnd = null;
    }
    set className(v) {
      this._className = String(v ?? "");
      this.classList.set = new Set(this._className.split(/\s+/).filter(Boolean));
    }
    get className() {
      return this._className;
    }
    setAttribute(name, val) {
      const k = String(name);
      const v = String(val);
      this.attrs[k] = v;
      if (k.startsWith("data-")) {
        const camel = k.slice(5).replace(/-([a-z])/g, (_, ch) => ch.toUpperCase());
        this.dataset[camel] = v;
      }
    }
    getAttribute(name) {
      const k = String(name);
      return Object.prototype.hasOwnProperty.call(this.attrs, k) ? this.attrs[k] : null;
    }
    removeAttribute(name) {
      delete this.attrs[String(name)];
    }
    set innerHTML(html) {
      for (const prev of this.subElements) {
        if (prev.id && elements.get(prev.id) === prev) {
          elements.delete(prev.id);
        }
      }
      this._innerHTML = String(html);
      this.subElements = [];
      const tagRe = /<(input|select|button|textarea|div|span|h1|h2|h3|a|p|pre)\b([^>]*)>/gi;
      let m;
      while ((m = tagRe.exec(this._innerHTML)) !== null) {
        const tag = m[1].toLowerCase();
        const attrs = m[2] || "";
        const idMatch = attrs.match(/\bid="([^"]+)"/);
        const el = new FakeElement(tag, idMatch ? idMatch[1] : "");
        const attrRe = /\b([a-zA-Z0-9_-]+)="([^"]*)"/g;
        let am;
        while ((am = attrRe.exec(attrs)) !== null) {
          const aName = am[1];
          const aVal = decodeEntities(am[2]);
          el.setAttribute(aName, aVal);
          if (aName === "value") el.value = aVal;
          if (aName === "class") el.className = aVal;
          if (aName === "title") el.title = aVal;
          if (aName === "href") el.href = aVal;
        }
        if (/\bchecked\b/.test(attrs)) el.checked = true;
        if (/\bdisabled\b/.test(attrs)) el.disabled = true;
        if (tag === "select") {
          const after = this._innerHTML.slice(m.index);
          const endIdx = after.indexOf("</select>");
          const block = endIdx >= 0 ? after.slice(0, endIdx) : after;
          const optMatch = block.match(/<option\b[^>]*value="([^"]*)"[^>]*\bselected\b/i);
          if (optMatch) el.value = decodeEntities(optMatch[1]);
        }
        if (tag === "textarea") {
          const after = this._innerHTML.slice(m.index + m[0].length);
          const endIdx = after.indexOf("</textarea>");
          if (endIdx >= 0) el.value = decodeEntities(after.slice(0, endIdx));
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
      if (typeof this.onclick === "function") this.onclick();
    }
    focus() {
      document.activeElement = this;
    }
    setSelectionRange(s, e) {
      this.selectionStart = s;
      this.selectionEnd = e;
    }
    addEventListener(ev, fn) {
      (this.listeners[ev] ||= []).push(fn);
    }
    dispatchEvent(ev) {
      const name = typeof ev === "string" ? ev : ev?.type;
      const evtObj = typeof ev === "string" ? { type: ev, target: this } : ev;
      for (const fn of (this.listeners[name] || [])) {
        fn(evtObj);
      }
      if (name === "input" && typeof this.oninput === "function") this.oninput(evtObj);
      if (name === "change" && typeof this.onchange === "function") this.onchange(evtObj);
    }
    querySelectorAll(sel) {
      const dataEq = sel.match(/^\[data-([a-z0-9-]+)="([^"]*)"\]$/);
      if (dataEq) {
        const camel = dataEq[1].replace(/-([a-z])/g, (_, ch) => ch.toUpperCase());
        return this.subElements.filter((el) => el.dataset[camel] === dataEq[2]);
      }
      const dataOnly = sel.match(/^\[data-([a-z0-9-]+)\]$/);
      if (dataOnly) {
        const camel = dataOnly[1].replace(/-([a-z])/g, (_, ch) => ch.toUpperCase());
        return this.subElements.filter((el) => Object.prototype.hasOwnProperty.call(el.dataset, camel));
      }
      if (sel.startsWith(".")) {
        const cls = sel.slice(1);
        return this.subElements.filter((el) => el.classList.contains(cls));
      }
      return [];
    }
    contains(node) {
      if (node === this) return true;
      return this.subElements.includes(node) || this.children.includes(node);
    }
  }

  // Register Desktop-aligned static shell elements matching index.html
  const shellIds = [
    "sidebar", "sidebarBackdrop", "btnMobileNav", "navMenu",
    "updateBannerWrap", "btnUpdateBanner", "updateBannerLabel",
    "tuiVersion", "sseDot", "btnSidebarSignOut", "btnTheme", "themeIconWrap",
    "reconnectBanner", "reconnectMsg", "btnReconnectNow",
    "viewScroll", "viewContainer",
    "modalBackdrop", "modalDialog", "modalTitle", "modalDesc", "modalClose", "modalBody", "modalFoot",
    "confirmBackdrop", "confirmDialog", "confirmTitle", "confirmDesc", "confirmExtra", "confirmClose", "confirmFoot",
    "toastStack",
  ];
  for (const id of shellIds) {
    const el = new FakeElement("div", id);
    if (["updateBannerWrap", "btnSidebarSignOut", "reconnectBanner", "modalBackdrop", "confirmBackdrop", "sidebarBackdrop", "modalDesc", "confirmExtra"].includes(id)) {
      el.classList.add("hidden");
    }
    elements.set(id, el);
  }

  // Populate #navMenu with the 5 exact Desktop nav items & dirty dots
  const navMenu = elements.get("navMenu");
  const navViews = ["home", "rules", "proxy", "activity", "settings"];
  const dirtyDots = [];
  for (const v of navViews) {
    const btn = new FakeElement("button");
    btn.className = v === "home" ? "nh-nav-item active" : "nh-nav-item";
    btn.setAttribute("data-view", v);
    if (v === "home") btn.setAttribute("aria-current", "page");
    navMenu.subElements.push(btn);

    const dot = new FakeElement("span");
    dot.className = "nh-dirty-dot hidden";
    dot.setAttribute("data-dirty-dot", v);
    dirtyDots.push(dot);
  }

  const storage = new Map(Object.entries(sessionInit));
  const localMap = new Map(Object.entries(localInit));
  const docElAttrs = { "data-theme": "light", "data-accent": "blue", "data-base-path": basePath };
  const document = {
    activeElement: null,
    documentElement: {
      lang: "en-US",
      dataset: { basePath },
      setAttribute(k, v) { docElAttrs[k] = String(v); },
      getAttribute(k) { return docElAttrs[k] ?? null; },
    },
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
    querySelectorAll(sel) {
      if (sel === "[data-dirty-dot]") return dirtyDots;
      if (sel === "[data-i18n]") return [];
      const root = elements.get("viewContainer");
      return root ? root.querySelectorAll(sel) : [];
    },
    addEventListener(ev, fn) {
      (docListeners[ev] ||= []).push(fn);
    },
  };

  const sseEvents = [];
  const sseListeners = new Map();
  const eventSources = [];
  class FakeEventSource {
    constructor(url) {
      this.url = url;
      this.closed = false;
      this.listeners = new Map();
      eventSources.push(this);
    }
    addEventListener(evType, fn) {
      sseEvents.push(evType);
      sseListeners.set(evType, fn);
      this.listeners.set(evType, fn);
    }
    close() { this.closed = true; }
  }

  const mediaQueryObj = {
    get matches() { return mediaDark; },
    addEventListener(ev, fn) { if (ev === "change") mediaListeners.push(fn); },
  };

  const ctxObj = {
    console,
    setTimeout: (fn) => ({ fn }),
    clearTimeout: () => {},
    AbortController,
    URLSearchParams,
    Blob,
    URL: {
      createObjectURL: () => "blob:mock-download",
      revokeObjectURL: (u) => revokedUrls.push(u),
    },
    EventSource: FakeEventSource,
    document,
    navigator: { language: "en-US", clipboard: { writeText: async () => {} } },
    location: { hash: initialHash, pathname: "/", search: "" },
    history: {
      replaceState(...args) { replaceStateCalls.push(args); },
    },
    matchMedia: () => mediaQueryObj,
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
  loadStaticScript(ctx, "backup.js");
  loadStaticScript(ctx, "modals.js");
  loadStaticScript(ctx, "views_core.js");
  loadStaticScript(ctx, "views_ops.js");
  if (loadApp) {
    loadStaticScript(ctx, "app.js");
  }

  return {
    ctx,
    window: ctxObj,
    elements,
    dirtyDots,
    docElAttrs,
    docListeners,
    appendedLog,
    removedLog,
    revokedUrls,
    replaceStateCalls,
    storage,
    localMap,
    sseEvents,
    sseListeners,
    eventSources,
    setPrefersDark(v) {
      mediaDark = Boolean(v);
      mediaListeners.forEach((fn) => fn({ matches: mediaDark }));
    },
  };
}

function makeBaseSnapshot(overrides = {}) {
  return {
    configVersion: 3,
    rulesVersion: 6,
    info: { version: "1.3.0", os: "linux", arch: "amd64", instanceId: "inst-1" },
    modes: { hostsOptimize: true, sniGuard: false, effectiveMode: "hosts_optimize" },
    config: {
      language: "en-US",
      hosts: { refreshOnStartup: false },
      proxy: { listen: "127.0.0.1:443", sniMode: "auto", responseHeaderTimeoutSec: 30, allowedDomains: [] },
      probe: { preferFamily: "dual", cdnCustomIPs: { cloudflare: ["104.16.0.1"] } },
      scheduler: { autoStart: false, refreshIntervalSec: 1800, healthCheckSec: 300 },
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
      logging: { level: "info", fileEnabled: true, maxFileMB: 10, maxBackups: 5 },
      dnsServer: { enabled: false, listen: "127.0.0.1:53" },
    },
    hosts: { path: "/etc/hosts", mode: "ip", entryCount: 1, writable: true, digest: "sha256-base", entries: [{ domain: "github.com", ip: "140.82.121.4", ruleId: "github" }] },
    proxy: { running: false, listen: "127.0.0.1:443", httpListen: "127.0.0.1:80", sniMode: "auto", allowAll: false, allowedCount: 1, activeConns: 0, httpsRequests: 0, httpRequests: 0, tunneledConns: 0, certCacheSize: 0 },
    ca: { exists: true, systemTrusted: true, nssTrusted: true, certPath: "/tmp/ca.pem", subject: "CN=NetworkHelper Root CA", notAfter: "2036-01-01T00:00:00Z", fingerprintSha256: "AA:BB:CC" },
    redirect: { supported: false, needed: false, installed: false, targetPort: 443 },
    scheduler: { running: false, refreshIntervalSec: 1800, healthCheckSec: 300, runCount: 0, healthCount: 0 },
    speedTestSchedule: { enabled: false, running: false, intervalSec: 3600, applyOnSuccess: false, runCount: 0, lastAvgKBps: 0, lastMaxKBps: 0 },
    ipAutoUpdate: { enabled: false, running: false, intervalSec: 3600, attemptsPerInterval: 3, retryBackoffSec: 30, refreshCloudflarePool: true, probeOnUpdate: true, applyOnUpdate: false, customFeedUrls: [] },
    logging: { level: "info", fileEnabled: true, filePath: "/tmp/core.log", fileSize: 1024, ringCap: 1000, ringCount: 0, totalLogged: 0, components: ["core"] },
    dnsServer: { enabled: false, running: false, listen: "127.0.0.1:53", queries: 0, ruleHits: 0 },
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
    rules: [
      { id: "github", name: "GitHub", group: "Development", enabled: true, builtin: true, domains: ["github.com"] },
      { id: "steam", name: "Steam", group: "Steam", enabled: false, builtin: true, domains: ["store.steampowered.com"] },
    ],
    groups: [
      { name: "Development", total: 1, enabled: 1 },
      { name: "Steam", total: 1, enabled: 0 },
    ],
    subscriptions: [
      { id: "s1", name: "Sub 1", url: "https://example.com/s.yaml", enabled: true, ruleCount: 3, lastSuccessAt: "0001-01-01T00:00:00Z", updateIntervalSec: 0 },
    ],
    lastResults: [],
    ...overrides,
  };
}

// ---------------------------------------------------------------------------
// 1. Static Syntax, CSP Hygiene, 5-Page Shell, and 4-Locale i18n Parity
// ---------------------------------------------------------------------------
test("all WebUI static JS files pass node --check syntax validation", () => {
  const files = fs.readdirSync(staticDir).filter((f) => f.endsWith(".js")).sort();
  assert.deepEqual(files, ["api.js", "app.js", "backup.js", "i18n.js", "modals.js", "views_core.js", "views_ops.js"]);
  for (const file of files) {
    execFileSync(process.execPath, ["--check", path.join(staticDir, file)], { stdio: "pipe" });
  }
});

test("index.html and static assets comply with strict CSP, Desktop 5-page shell, and repo hygiene", () => {
  const html = fs.readFileSync(path.join(staticDir, "index.html"), "utf8");
  const navViews = [...html.matchAll(/data-view="([^"]+)"/g)].map((m) => m[1]);
  assert.deepEqual(navViews, ["home", "rules", "proxy", "activity", "settings"]);

  // No old global topbar, no Preview Changes button, no Check for Updates button in sidebar
  assert.ok(!html.includes("topbar"), "legacy global topbar must be removed");
  assert.ok(!html.includes("btnPreview"), "legacy topbar btnPreview must be removed");
  assert.ok(!html.includes("btnCheckUpdate"), "manual check button must only live inside Settings");
  assert.ok(html.includes('id="updateBannerWrap"') && html.includes('id="btnUpdateBanner"'), "bottom-left update download CTA must exist");
  assert.ok(html.includes('id="tuiVersion"') && html.includes('id="sseDot"') && html.includes('id="btnTheme"'), "minimal sidebar footer must exist");

  // Strict CSP & hygiene across all static files
  const allStatic = fs.readdirSync(staticDir);
  for (const file of allStatic) {
    const raw = fs.readFileSync(path.join(staticDir, file));
    assert.ok(!(raw[0] === 0xEF && raw[1] === 0xBB && raw[2] === 0xBF), `UTF-8 BOM found in ${file}`);
    const text = raw.toString("utf8");
    const forbiddenPathRe = new RegExp(["Users", "PC"].join("\\\\"), "i");
    const forbiddenTagRe = new RegExp(["Pass" + "-11", "Pass" + "-12", "audit_report" + "_v12"].join("|"), "i");
    assert.ok(!forbiddenPathRe.test(text), `local user path leaked in ${file}`);
    assert.ok(!forbiddenTagRe.test(text), `internal audit tag leaked in ${file}`);
    if (file.endsWith(".html") || file.endsWith(".js")) {
      assert.ok(!/\bonclick\s*=\s*["']/i.test(text), `inline onclick attribute found in ${file}`);
      assert.ok(!/\bonchange\s*=\s*["']/i.test(text), `inline onchange attribute found in ${file}`);
    }
  }
});

test("4-locale WebUI i18n catalog has 100% key parity, non-empty strings, and zero unresolved t() keys", () => {
  const { window } = createMockEnv();
  const msgs = window.NH_I18N.MESSAGES;
  const baseKeys = Object.keys(msgs["en-US"]).sort();
  assert.ok(baseKeys.length >= 300);
  for (const loc of ["en-US", "zh-CN", "zh-TW", "ja-JP"]) {
    const keys = Object.keys(msgs[loc]).sort();
    assert.deepEqual(keys, baseKeys, `key mismatch in locale ${loc}`);
    for (const k of keys) {
      assert.equal(typeof msgs[loc][k], "string");
      assert.ok(msgs[loc][k].trim().length > 0, `empty translation for ${loc}.${k}`);
    }
  }
  const jsFiles = ["api.js", "backup.js", "modals.js", "views_core.js", "views_ops.js", "app.js"];
  for (const file of jsFiles) {
    const src = fs.readFileSync(path.join(staticDir, file), "utf8");
    for (const m of src.matchAll(/\bt\(\s*["']([a-zA-Z0-9_.-]+)["']/g)) {
      assert.ok(m[1] in msgs["en-US"], `missing i18n key ${m[1]} referenced in ${file}`);
    }
  }
});

test("zero-time guards, speed formatting, and IP/domain validators behave accurately", () => {
  const { window } = createMockEnv();
  const {
    isValidTimestamp, formatTimestamp, formatShortTime, fmtSpeed,
    isValidPublicIP, isValidHostsIP, isValidHostsDomain, pickEarliestNextTime,
  } = window.NH_WEBUI;

  assert.equal(isValidTimestamp("0001-01-01T00:00:00Z"), false);
  assert.equal(isValidTimestamp("0001-01-01T00:00:00+00:00"), false);
  assert.equal(isValidTimestamp(""), false);
  assert.equal(isValidTimestamp(null), false);
  assert.equal(isValidTimestamp("2026-12-05T10:20:30Z"), true);
  assert.equal(formatTimestamp("0001-01-01T00:00:00Z"), "");
  assert.equal(formatTimestamp("2026-12-05T10:20:30Z"), "2026-12-05 10:20:30");
  assert.equal(formatShortTime("0001-01-01T00:00:00Z"), "—");

  assert.equal(fmtSpeed(0), "—");
  assert.equal(fmtSpeed(512), "512 KB/s");
  assert.equal(fmtSpeed(2048), "2.00 MB/s");

  assert.equal(isValidPublicIP("104.16.132.229"), true);
  assert.equal(isValidPublicIP("2606:4700:4700::1111"), true);
  assert.equal(isValidPublicIP("127.0.0.1"), false);
  assert.equal(isValidPublicIP("192.168.1.1"), false);
  assert.equal(isValidPublicIP("10.0.0.1"), false);
  assert.equal(isValidPublicIP("104.16.0.0/24"), false);
  assert.equal(isValidPublicIP("not-an-ip"), false);

  assert.equal(isValidHostsIP("127.0.0.1"), true);
  assert.equal(isValidHostsIP("2606:4700::1"), true);
  assert.equal(isValidHostsIP("999.1.1.1"), false);
  assert.equal(isValidHostsDomain("github.com"), true);
  assert.equal(isValidHostsDomain("bad domain"), false);

  const earliest = pickEarliestNextTime([
    { running: true, nextAt: "0001-01-01T00:00:00Z" },
    { running: false, nextAt: "2026-12-05T09:00:00Z" },
    { running: true, nextAt: "2026-12-05T12:00:00Z" },
    { running: true, nextAt: "2026-12-05T10:30:00Z" },
    { running: true, nextAt: null },
  ], new Date("2026-12-05T08:00:00Z").getTime());
  assert.equal(earliest, "2026-12-05T10:30:00Z");
});

// ---------------------------------------------------------------------------
// 2. Token Fragment Stripping, HttpOnly Cookie Exchange, Auth Gate, and Single-Strike Validation
// ---------------------------------------------------------------------------
test("URL #token= fragment is stripped immediately via history.replaceState and exchanged into HttpOnly cookie without keeping raw token in sessionStorage", async () => {
  const loginBodies = [];
  const { window, storage, replaceStateCalls } = createMockEnv({
    initialHash: "#token=secret-session-token-123",
    fetchImpl: async (url, init = {}) => {
      if (url === "/webui/login" && init.method === "POST") {
        loginBodies.push({ body: JSON.parse(init.body), credentials: init.credentials });
        return { ok: true, status: 200, text: async () => JSON.stringify({ authenticated: true }) };
      }
      return { ok: true, status: 200, text: async () => "{}" };
    },
  });
  assert.equal(replaceStateCalls.length, 1);
  assert.equal(replaceStateCalls[0][2], "/");
  // Raw token is held in closure pending exchange, never prematurely persisted to sessionStorage
  assert.equal(storage.has("nh_webui_token"), false);
  const ok = await window.NH_WEBUI.exchangeFragmentToken();
  assert.equal(ok, true);
  assert.equal(loginBodies.length, 1);
  assert.equal(loginBodies[0].body.token, "secret-session-token-123");
  assert.equal(loginBodies[0].credentials, "same-origin");
  assert.equal(storage.has("nh_webui_token"), false, "raw token must not stay in sessionStorage after HttpOnly cookie login");
  assert.equal(window.NH_WEBUI.state.webuiCfg.authenticated, true);
});

test("Auth Gate & Auth Modal validate token via POST /webui/login first (single strike) and support legacy 404 fallback", async () => {
  const calls = [];
  const { window, elements, storage } = createMockEnv({
    loadApp: true,
    fetchImpl: async (url) => {
      calls.push(url);
      if (url === "/webui/config") {
        return { ok: true, status: 200, text: async () => JSON.stringify({ authActive: true, requireAuth: true, authenticated: false, listen: "127.0.0.1:35567" }) };
      }
      if (url === "/webui/login") {
        return { ok: false, status: 401, text: async () => JSON.stringify({ error: { code: "WEBUI_UNAUTHORIZED", message: "invalid token" } }) };
      }
      if (url === "/api/v1/snapshot") {
        return { ok: false, status: 401, text: async () => JSON.stringify({ error: { code: "WEBUI_UNAUTHORIZED", message: "invalid token" } }) };
      }
      return { ok: true, status: 200, text: async () => "{}" };
    },
  });
  await new Promise((r) => setTimeout(r, 15));

  // Initial bootstrap detected authActive && !isAuthenticated() and rendered centered Auth Gate card
  assert.ok(elements.get("authGateTokenInput"), "expected centered Auth Gate token input");
  calls.length = 0;

  // Submitting wrong token on Auth Gate hits ONLY /webui/login (single strike)
  elements.get("authGateTokenInput").value = "wrong-token";
  await elements.get("btnAuthGateSubmit").onclick();
  assert.deepEqual(calls, ["/webui/login"]);
  assert.equal(storage.has("nh_webui_token"), false);

  // Submitting wrong token via openAuthModal also hits ONLY /webui/login (single strike)
  calls.length = 0;
  window.NH_WEBUI.openAuthModal();
  elements.get("authTokenInput").value = "wrong-token-2";
  await elements.get("btnAuthSubmit").onclick();
  assert.deepEqual(calls, ["/webui/login"]);
});

// ---------------------------------------------------------------------------
// 3. Theme Auto/Light/Dark Engine, Accent Presets, and Dirty-Navigation Guard
// ---------------------------------------------------------------------------
test("app.js: theme cycles light->dark->auto->light, auto follows matchMedia live changes, accents persist, and dirty-nav guard confirms before discarding", async () => {
  const { window, elements, docElAttrs, localMap, setPrefersDark } = createMockEnv({
    loadApp: true,
    prefersDark: false,
    fetchImpl: async (url) => {
      if (url === "/webui/config") return { ok: true, status: 200, text: async () => JSON.stringify({ version: "1.5.0", authActive: false }) };
      if (url === "/api/v1/snapshot") return { ok: true, status: 200, text: async () => JSON.stringify(makeBaseSnapshot()) };
      if (url === "/api/v1/hosts/backups") return { ok: true, status: 200, text: async () => "[]" };
      if (url === "/webui/update/check") return { ok: true, status: 200, text: async () => JSON.stringify({ updateAvailable: false }) };
      return { ok: true, status: 200, text: async () => "{}" };
    },
  });
  await new Promise((r) => setTimeout(r, 20));
  const W = window.NH_WEBUI;

  // Default theme = auto, prefersDark = false -> resolved light
  assert.equal(W.state.theme, "auto");
  assert.equal(docElAttrs["data-theme"], "light");

  // OS switches to dark while theme === auto -> live updates to dark!
  setPrefersDark(true);
  assert.equal(docElAttrs["data-theme"], "dark");

  // Sidebar theme button cycles: auto -> light -> dark -> auto
  elements.get("btnTheme").onclick();
  assert.equal(W.state.theme, "light");
  assert.equal(docElAttrs["data-theme"], "light");
  elements.get("btnTheme").onclick();
  assert.equal(W.state.theme, "dark");
  assert.equal(docElAttrs["data-theme"], "dark");
  elements.get("btnTheme").onclick();
  assert.equal(W.state.theme, "auto");
  assert.equal(docElAttrs["data-theme"], "dark");

  // Accent presets persist and set data-accent
  W.setAccentPreference("emerald");
  assert.equal(docElAttrs["data-accent"], "emerald");
  assert.equal(localMap.get("nh_accent"), "emerald");

  // Dirty-navigation guard: mark home dirty, attempt navigateTo("rules") -> opens ConfirmDialog
  W.state.hostsRawDirty = true;
  W.navigateTo("rules");
  assert.equal(W.state.activeView, "home", "must remain on home while confirm dialog is open");
  assert.equal(elements.get("confirmBackdrop").classList.contains("hidden"), false);

  // Cancel keeps home active and preserves dirty flag
  elements.get("btnConfirmCancel").onclick();
  assert.equal(W.state.activeView, "home");
  assert.equal(W.state.hostsRawDirty, true);

  // Confirm discards draft and switches to rules
  W.navigateTo("rules");
  await elements.get("btnConfirmOk").onclick();
  assert.equal(W.state.activeView, "rules");
  assert.equal(W.state.hostsRawDirty, false);
});

// ---------------------------------------------------------------------------
// 4. Home View: Start/Update/Stop without Preview Changes, CA Trust Prompt, Backups & Editor
// ---------------------------------------------------------------------------
test("Home view: Start/Update/Stop flow without Preview Changes button, DEFAULT_WEBUI_CFG defaults, SNI Guard CA trust prompt, Backups Preview, and Manual Hosts Editor", async () => {
  const calls = [];
  let rawContent = "127.0.0.1 localhost\n";
  let rawDigest = "sha256-raw-1";
  let failSave = false;

  const { window, elements } = createMockEnv({
    fetchImpl: async (url, init = {}) => {
      const body = init.body ? JSON.parse(init.body) : undefined;
      calls.push({ method: init.method || "GET", url, body });
      if (url === "/api/v1/hosts/raw" && (!init.method || init.method === "GET")) {
        return { ok: true, status: 200, text: async () => JSON.stringify({ path: "/etc/hosts", writable: true, digest: rawDigest, sizeBytes: rawContent.length, content: rawContent }) };
      }
      if (url === "/api/v1/hosts/raw" && init.method === "PUT") {
        if (failSave) {
          return { ok: false, status: 409, text: async () => JSON.stringify({ error: { code: "CONFLICT", message: "hosts digest mismatch" } }) };
        }
        rawContent = body.content;
        rawDigest = "sha256-raw-2";
        return { ok: true, status: 200, text: async () => JSON.stringify({ action: "manual", success: true, hostsCommitted: true }) };
      }
      if (url === "/api/v1/hosts/backups") {
        return { ok: true, status: 200, text: async () => JSON.stringify([{ id: "bk-1", sizeBytes: 42, createdAt: "2026-12-05T10:00:00Z" }]) };
      }
      if (url === "/api/v1/hosts/backups/bk-1") {
        return { ok: true, status: 200, text: async () => JSON.stringify({ id: "bk-1", path: "/tmp/bk-1", sizeBytes: 42, createdAt: "2026-12-05T10:00:00Z", content: "140.82.121.4 github.com\n" }) };
      }
      if (url === "/api/v1/ca/install") {
        window.NH_WEBUI.state.snapshot.ca.systemTrusted = true;
        return { ok: true, status: 200, text: async () => JSON.stringify({ exists: true, systemTrusted: true }) };
      }
      if (url === "/api/v1/snapshot") {
        return { ok: true, status: 200, text: async () => JSON.stringify(window.NH_WEBUI.state.snapshot) };
      }
      return { ok: true, status: 200, text: async () => JSON.stringify({ success: true, hostsCommitted: true }) };
    },
  });

  const W = window.NH_WEBUI;
  const root = elements.get("viewContainer");
  W.renderView = () => W.renderHomeView(root);
  W.state.snapshot = makeBaseSnapshot({
    hosts: { path: "/etc/hosts", mode: "ip", entryCount: 0, writable: true, digest: rawDigest, entries: [] },
    ca: { exists: true, systemTrusted: false },
  });
  W.state.backupsList = [{ id: "bk-1", sizeBytes: 42, createdAt: "2026-12-05T10:00:00Z" }];

  // Default WebUI config fails closed: requireAuth=true, trustProxy=false, allowLan=false
  assert.equal(W.DEFAULT_WEBUI_CFG.requireAuth, true, "DEFAULT_WEBUI_CFG.requireAuth must default to true");
  assert.equal(W.DEFAULT_WEBUI_CFG.trustProxy, false, "DEFAULT_WEBUI_CFG.trustProxy must default to false");
  assert.equal(W.DEFAULT_WEBUI_CFG.allowLan, false, "DEFAULT_WEBUI_CFG.allowLan must default to false");

  // Inactive state: shows Start button, NO Preview Changes button!
  W.renderHomeView(root);
  assert.ok(elements.get("btnHomeStart"), "expected Start button when inactive");
  assert.ok(!elements.get("btnHomePreview") && !elements.get("btnPreview"), "Home must NOT have Preview Changes button");
  assert.ok(!root.innerHTML.includes("Preview Changes"), "Home must NOT render Preview Changes copy");
  assert.equal(W.startPreviewJob, undefined, "dead startPreviewJob helper must be removed");
  assert.equal(W.openPreviewModal, undefined, "dead openPreviewModal helper must be removed");

  await elements.get("btnHomeStart").onclick();
  assert.ok(calls.some((c) => c.method === "POST" && c.url === "/api/v1/hosts/apply"));

  // Switching to SNI Guard while !ca.systemTrusted prompts CA install ConfirmDialog first
  calls.length = 0;
  const modeBtns = root.querySelectorAll("[data-mode]");
  modeBtns.find((b) => b.dataset.mode === "both").onclick();
  assert.equal(elements.get("confirmBackdrop").classList.contains("hidden"), false, "expected CA trust prompt");
  assert.equal(calls.filter((c) => c.url === "/api/v1/config").length, 0, "must not patch mode before CA trust confirmed");
  await elements.get("btnConfirmOk").onclick();
  assert.ok(calls.some((c) => c.method === "POST" && c.url === "/api/v1/ca/install"));
  assert.ok(calls.some((c) => c.method === "PATCH" && c.url === "/api/v1/config" && c.body.sniGuard === true && c.body.hostsOptimize === true));

  // Active state: shows Update + Stop buttons (no Preview Changes)
  W.state.snapshot.hosts.entryCount = 2;
  W.renderHomeView(root);
  assert.ok(!elements.get("btnHomePreview") && elements.get("btnHomeUpdate") && elements.get("btnHomeStop"));
  calls.length = 0;
  await elements.get("btnHomeStop").onclick();
  assert.ok(calls.some((c) => c.method === "POST" && c.url === "/api/v1/hosts/restore" && c.body.fromBackup === false));

  // Backups tab -> Preview modal opens with backup content
  W.state.homeTab = "backups";
  W.renderHomeView(root);
  await root.querySelectorAll("[data-preview-backup]")[0].onclick();
  assert.equal(elements.get("modalBackdrop").classList.contains("hidden"), false);
  assert.ok(elements.get("modalBody").innerHTML.includes("140.82.121.4 github.com"));

  // Edit Hosts tab -> loads raw hosts, validates Quick-Add, saves with expectedDigest, handles 409 error
  W.state.homeTab = "editor";
  await W.loadHostsRaw();
  W.renderHomeView(root);
  elements.get("hostsQuickIp").value = "bad-ip";
  elements.get("hostsQuickDomain").value = "github.com";
  elements.get("btnHostsQuickAdd").onclick();
  assert.ok(!elements.get("hostsQuickError").classList.contains("hidden"));

  elements.get("hostsQuickIp").value = "140.82.121.4";
  elements.get("hostsQuickDomain").value = "github.com";
  elements.get("btnHostsQuickAdd").onclick();
  assert.ok(elements.get("hostsRawContent").value.includes("140.82.121.4 github.com"));

  calls.length = 0;
  await elements.get("btnHostsRawSave").onclick();
  const put = calls.find((c) => c.method === "PUT" && c.url === "/api/v1/hosts/raw");
  assert.equal(put.body.expectedDigest, "sha256-raw-1");
  assert.ok(put.body.content.includes("140.82.121.4 github.com"));

  failSave = true;
  elements.get("hostsRawContent").value += "\n1.1.1.1 one.one.one.one\n";
  elements.get("hostsRawContent").dispatchEvent("input");
  await elements.get("btnHostsRawSave").onclick();
  assert.ok(elements.get("hostsRawFeedback").textContent.includes("hosts digest mismatch"));
});

// ---------------------------------------------------------------------------
// 5. Rules & Subscriptions Page
// ---------------------------------------------------------------------------
test("Rules page: collapsible drawers, Enable/Disable All (*), Export YAML <a>, Import warnings, and Subscriptions validation & signature block", async () => {
  const calls = [];
  const { window, elements, appendedLog, removedLog } = createMockEnv({
    fetchImpl: async (url, init = {}) => {
      const body = init.body ? JSON.parse(init.body) : undefined;
      calls.push({ method: init.method || "GET", url, body });
      if (url === "/api/v1/rules/export") return { ok: true, status: 200, text: async () => "rules: []\n" };
      if (url === "/api/v1/rules/import") return { ok: true, status: 200, text: async () => JSON.stringify({ imported: 2, customIpsImported: 1, ipFeedsImported: 1, warnings: ["skipped dup"] }) };
      if (url === "/api/v1/subscriptions/s1/preview") {
        return { ok: true, status: 200, text: async () => JSON.stringify({ subscription: { id: "s1", name: "Sub 1" }, addedIds: ["r-new"], updatedIds: [], removedIds: [], signatureVerified: true, signatureValid: false, signatureError: "bad ed25519 sig" }) };
      }
      if (url === "/api/v1/snapshot") return { ok: true, status: 200, text: async () => JSON.stringify(window.NH_WEBUI.state.snapshot) };
      return { ok: true, status: 200, text: async () => "{}" };
    },
  });
  const W = window.NH_WEBUI;
  const root = elements.get("viewContainer");
  W.renderView = () => W.renderRulesPageView(root);
  W.state.snapshot = makeBaseSnapshot();

  // Rules tab: first group expanded by default, Enable/Disable All posts group "*"
  W.renderRulesPageView(root);
  assert.ok(W.state.rulesOpenGroups.has("Development"));
  await elements.get("btnRulesToggleAll").onclick(); // toggles to enable all (since 1/2 enabled)
  assert.ok(calls.some((c) => c.url === "/api/v1/rules/group-toggle" && c.body.group === "*" && c.body.enabled === true));

  // Export YAML appends & removes <a>
  await elements.get("btnRuleExport").onclick();
  assert.equal(appendedLog.length, 1);
  assert.equal(appendedLog[0].tagName, "A");
  assert.equal(appendedLog[0].clicked, true);
  assert.equal(removedLog.length, 1);

  // Import modal surfaces customIpsImported, ipFeedsImported, warnings
  W.openImportRulesModal();
  elements.get("impYaml").value = "rules: []";
  await elements.get("btnImpGo").onclick();
  assert.ok(calls.some((c) => c.url === "/api/v1/rules/import"));

  // Subscriptions tab: zero timestamp guarded, Force Sync defaults false
  W.state.rulesTab = "subscriptions";
  W.renderRulesPageView(root);
  assert.ok(!root.innerHTML.includes("0001-01-01"), "zero timestamp leaked in Subscriptions");
  assert.equal(W.state.subForceSync, false);

  calls.length = 0;
  await elements.get("btnSubSyncAll").onclick();
  assert.deepEqual(calls.find((c) => c.url === "/api/v1/subscriptions/sync-all").body, { force: false });

  // Preview modal blocks Sync & Apply Now when signatureValid === false
  await root.querySelectorAll("[data-sub-prev]")[0].onclick();
  assert.equal(elements.get("btnSubSyncApplyNow").disabled, true);
  assert.ok(elements.get("modalBody").innerHTML.includes("bad ed25519 sig"));

  // Subscription editor strict interval validation: rejects 30 (must be 0 or 60..2592000) without clamping
  calls.length = 0;
  W.openSubscriptionModal(null);
  elements.get("smName").value = "Test Sub";
  elements.get("smUrl").value = "https://example.com/sub.yaml";
  elements.get("smInterval").value = "30";
  await elements.get("btnSubModalSave").onclick();
  assert.equal(calls.filter((c) => c.url === "/api/v1/subscriptions").length, 0, "invalid interval 30 must be rejected");
  assert.ok(!elements.get("subModalError").classList.contains("hidden"));

  elements.get("smInterval").value = "0";
  await elements.get("btnSubModalSave").onclick();
  assert.equal(calls.find((c) => c.url === "/api/v1/subscriptions").body.updateIntervalSec, 0);
});

// ---------------------------------------------------------------------------
// 6. Proxy View: SNI Strategy, CA Guards, and 6-Provider CDN Edge IPs
// ---------------------------------------------------------------------------
test("Proxy view: binds SNI strategy to config.proxy.sniMode, disables Real & Proxy Off & CA Remove under SNI Guard, guards zero CA expiry, and validates 6 CDN providers", async () => {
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
        return { ok: true, status: 200, text: async () => "{}" };
      }
      if (url === "/api/v1/snapshot") return { ok: true, status: 200, text: async () => JSON.stringify(window.NH_WEBUI.state.snapshot) };
      return { ok: true, status: 200, text: async () => "{}" };
    },
  });
  const W = window.NH_WEBUI;
  const root = elements.get("viewContainer");
  W.renderView = () => W.renderProxyView(root);
  W.state.snapshot = makeBaseSnapshot({
    configVersion: 7,
    modes: { hostsOptimize: true, sniGuard: true, effectiveMode: "combined" },
    config: {
      proxy: { sniMode: "random" },
      probe: { cdnCustomIPs: { cloudflare: ["104.16.0.1"] } },
    },
    proxy: { running: true, listen: "127.0.0.1:443", sniMode: "auto", httpListenError: "port 80 busy", restartRequired: true },
    ca: { exists: true, systemTrusted: true, notAfter: "0001-01-01T00:00:00Z", certPath: "/tmp/ca.pem" },
  });

  W.renderProxyView(root);

  // Binds to config.proxy.sniMode ("random") instead of proxy.sniMode ("auto")
  const stratBtns = root.querySelectorAll("[data-sni-strategy]");
  assert.equal(stratBtns.find((b) => b.dataset.sniStrategy === "random").getAttribute("aria-selected"), "true");
  // Real disabled under SNI Guard
  assert.equal(stratBtns.find((b) => b.dataset.sniStrategy === "real").disabled, true);
  // Proxy toggle & CA Remove disabled under SNI Guard
  assert.equal(elements.get("btnProxyToggle").disabled, true);
  assert.equal(elements.get("caRemove").disabled, true);
  // httpListenError banner shown; zero CA expiry NOT leaked
  assert.ok(elements.get("proxyHttpListenError"));
  assert.ok(!root.innerHTML.includes("0001-01-01"), "zero ca.notAfter leaked");

  // 6 CDN tabs including Bunny CDN
  const tabs = root.querySelectorAll("[data-cdn-tab]");
  assert.deepEqual(tabs.map((b) => b.dataset.cdnTab), ["cloudflare", "fastly", "cloudfront", "akamai", "gcore", "bunny"]);

  // Switch to Bunny CDN -> refresh provider & refresh all
  tabs.find((b) => b.dataset.cdnTab === "bunny").onclick();
  assert.ok(root.innerHTML.includes("https://api.bunny.net/system/edgeserverlist"));
  await elements.get("cfRefreshProvider").onclick();
  await elements.get("cfRefreshAll").onclick();
  assert.ok(postUrls.includes("/api/v1/cloudflare/refresh?provider=bunny"));
  assert.ok(postUrls.includes("/api/v1/cloudflare/refresh"));

  // Inline Add IP rejects private/CIDR while preserving user input; accepts public IP
  elements.get("proxyEdgeIpInput").value = "192.168.1.5";
  await elements.get("btnProxyEdgeIpAdd").onclick();
  assert.equal(patches.length, 0);
  assert.ok(!elements.get("proxyEdgeIpError").classList.contains("hidden"));
  assert.equal(W.state.proxyNewIp, "192.168.1.5");

  elements.get("proxyEdgeIpInput").value = "185.152.64.1";
  await elements.get("btnProxyEdgeIpAdd").onclick();
  assert.equal(patches.length, 1);
  assert.deepEqual(patches[0], {
    expectedVersion: 7,
    cdnCustomIPs: { cloudflare: ["104.16.0.1"], bunny: ["185.152.64.1"] },
  });
});

// ---------------------------------------------------------------------------
// 7. Activity Page: Diagnostics, Split SSE Logs, Audit, and Jobs
// ---------------------------------------------------------------------------
test("Activity Diagnostics: DNS resolve, cache clear, Proxy upstreams & SNI cache, Metrics modal, Restore Initial Hosts, Reset State", async () => {
  const calls = [];
  const { window, elements } = createMockEnv({
    fetchImpl: async (url, init = {}) => {
      calls.push({ method: init.method || "GET", url, body: init.body ? JSON.parse(init.body) : undefined });
      if (url.startsWith("/api/v1/dns/resolve")) {
        return { ok: true, status: 200, text: async () => JSON.stringify({ domain: "github.com", resolver: "DoH-CF", latencyMs: 14.2, ips: ["140.82.121.4"] }) };
      }
      if (url === "/api/v1/proxy/upstreams") {
        return { ok: true, status: 200, text: async () => JSON.stringify({ upstreams: { "github.com": ["140.82.121.4"] } }) };
      }
      if (url === "/api/v1/proxy/sni-cache") {
        return { ok: true, status: 200, text: async () => JSON.stringify({ entries: [{ host: "github.com", mode: "fragment" }] }) };
      }
      if (url === "/api/v1/metrics") return { ok: true, status: 200, text: async () => "# TYPE nh_up gauge\nnh_up 1\n" };
      if (url === "/api/v1/snapshot") return { ok: true, status: 200, text: async () => JSON.stringify(window.NH_WEBUI.state.snapshot) };
      return { ok: true, status: 200, text: async () => JSON.stringify({ success: true, hostsCommitted: true }) };
    },
  });
  const W = window.NH_WEBUI;
  const root = elements.get("viewContainer");
  W.renderView = () => W.renderActivityPageView(root);
  W.state.activeView = "activity";
  W.state.activityTab = "diagnostics";
  W.state.snapshot = makeBaseSnapshot();

  W.renderActivityPageView(root);

  elements.get("diagResolveDomain").value = "github.com";
  await elements.get("btnDiagResolveDns").onclick();
  assert.ok(root.innerHTML.includes("140.82.121.4"));

  await elements.get("btnDiagClearDnsCache").onclick();
  assert.ok(calls.some((c) => c.method === "POST" && c.url === "/api/v1/dns/cache/clear"));

  await elements.get("btnDiagProxyRefresh").onclick();
  assert.ok(root.innerHTML.includes("fragment"));

  await elements.get("btnDiagMetrics").onclick();
  assert.ok(elements.get("modalBody").innerHTML.includes("nh_up 1"));

  elements.get("btnDiagRestoreInitial").onclick();
  await elements.get("btnConfirmOk").onclick();
  assert.ok(calls.some((c) => c.url === "/api/v1/hosts/restore" && c.body.fromBackup === true && c.body.restoreInitial === true));

  elements.get("btnDiagResetState").onclick();
  await elements.get("btnConfirmOk").onclick();
  assert.ok(calls.some((c) => c.method === "POST" && c.url === "/api/v1/state/reset"));
});

test("Activity Logs: split SSE (/api/v1/events?includeLogs=false + /api/v1/logs/stream), XSS escaping, 1000 cap, search preservation, DELETE /api/v1/logs, and resync_required reset", async () => {
  const calls = [];
  const { window, elements, eventSources } = createMockEnv({
    fetchImpl: async (url, init = {}) => {
      calls.push({ method: init.method || "GET", url, body: init.body ? JSON.parse(init.body) : undefined });
      if (url === "/webui/sse-ticket") return { ok: true, status: 200, text: async () => JSON.stringify({ ticket: "tk-1" }) };
      if (url.startsWith("/api/v1/logs/download")) return { ok: true, status: 200, text: async () => "raw core log line\n" };
      if (url.startsWith("/api/v1/logs") && (!init.method || init.method === "GET")) {
        return {
          ok: true,
          status: 200,
          text: async () => JSON.stringify([
            { seq: 1, timestamp: "2026-12-05T10:00:00Z", level: "info", component: "proxy", message: "started <script>alert(1)</script>", fields: { host: "<b>evil</b>" } },
          ]),
        };
      }
      if (url === "/api/v1/snapshot") return { ok: true, status: 200, text: async () => JSON.stringify(window.NH_WEBUI.state.snapshot) };
      return { ok: true, status: 200, text: async () => "{}" };
    },
  });
  const W = window.NH_WEBUI;
  const root = elements.get("viewContainer");
  W.renderView = () => W.renderActivityPageView(root);
  W.state.activeView = "activity";
  W.state.activityTab = "logs";
  W.state.snapshot = makeBaseSnapshot();
  W.state.lastEventCursor = 5;

  await W.hydrateLogs();
  await W.connectSSE();

  const mainEs = eventSources.find((es) => es.url.includes("/api/v1/events"));
  const logEs = eventSources.find((es) => es.url.includes("/api/v1/logs/stream"));
  assert.ok(mainEs && mainEs.url.includes("includeLogs=false"), `expected includeLogs=false in ${mainEs?.url}`);
  assert.ok(logEs, "expected dedicated /api/v1/logs/stream EventSource");

  W.renderActivityPageView(root);
  assert.ok(!root.innerHTML.includes("<script>"), "raw <script> must be escaped");
  assert.ok(!root.innerHTML.includes("<b>evil</b>"), "field chip HTML must be escaped");
  assert.ok(root.innerHTML.includes("&lt;script&gt;alert(1)&lt;/script&gt;"));

  // Preserve search input across live SSE entry & enforce 1000 cap
  const searchEl = elements.get("logFilterSearch");
  searchEl.value = "started";
  searchEl.oninput({ target: searchEl });
  const logBox = elements.get("logBoxOutput");
  assert.ok(logBox.innerHTML.includes("&lt;script&gt;alert(1)&lt;/script&gt;"));
  const logHandler = logEs.listeners.get("log.entry");
  logHandler({ data: JSON.stringify({ type: "log.entry", payload: { seq: 2, timestamp: "2026-12-05T10:00:01Z", level: "error", component: "dns", message: "started error" } }) });
  assert.equal(elements.get("logFilterSearch"), searchEl, "search input node must be preserved on live SSE update");
  assert.equal(W.state.logsList.length, 2);

  // Clear logs via ConfirmDialog -> DELETE /api/v1/logs
  elements.get("btnLogsClear").onclick();
  await elements.get("btnConfirmOk").onclick();
  assert.ok(calls.some((c) => c.method === "DELETE" && c.url === "/api/v1/logs"));
  assert.equal(W.state.logsList.length, 0);

  // clearSessionState resets logsHydrated
  W.clearSessionState();
  assert.equal(W.state.logsHydrated, false);
});

// ---------------------------------------------------------------------------
// 8. Settings Page: Automation, SpeedTest Max 86400, 3-Way Conflict Rebase, WebUI Locks, Updates CTA
// ---------------------------------------------------------------------------
test("Settings page: 3-way conflict rebasing, Speed Test max 86400, IP Auto-Update retryBackoffSec=0 & HTTP 200 lastError toast, WebUI locks, and bottom-left red Update CTA", async () => {
  const patches = [];
  let conflictOnce = true;
  const { window, elements } = createMockEnv({
    fetchImpl: async (url, init = {}) => {
      const body = init.body ? JSON.parse(init.body) : undefined;
      if (init.method === "PATCH" && url === "/api/v1/config") {
        patches.push(body);
        if (conflictOnce) {
          conflictOnce = false;
          return { ok: false, status: 409, text: async () => JSON.stringify({ error: { code: "VERSION_CONFLICT", message: "version mismatch" } }) };
        }
        return { ok: true, status: 200, text: async () => JSON.stringify({ version: (body.expectedVersion || 1) + 1 }) };
      }
      if (url === "/api/v1/ip-update/run") {
        return { ok: true, status: 200, text: async () => JSON.stringify({ lastError: "upstream timeout" }) };
      }
      if (url === "/webui/update/check?refresh=1") {
        return {
          ok: true,
          status: 200,
          text: async () => JSON.stringify({
            currentVersion: "1.4.0",
            latestVersion: "1.5.0",
            updateAvailable: true,
            releaseUrl: "https://github.com/example/repo/releases/tag/v1.5.0",
            core: { currentVersion: "1.3.0", latestVersion: "1.4.0", updateAvailable: true },
          }),
        };
      }
      if (url === "/api/v1/snapshot") {
        const snap = makeBaseSnapshot({
          configVersion: 11,
          config: {
            ...makeBaseSnapshot().config,
            scheduler: { autoStart: false, refreshIntervalSec: 1800, healthCheckSec: 900 },
          },
        });
        return { ok: true, status: 200, text: async () => JSON.stringify(snap) };
      }
      return { ok: true, status: 200, text: async () => "{}" };
    },
  });
  const W = window.NH_WEBUI;
  const root = elements.get("viewContainer");
  W.renderView = () => W.renderSettingsView(root);
  W.state.activeView = "settings";
  W.state.webuiCfg = { ...W.DEFAULT_WEBUI_CFG, version: "1.4.0", authActive: false, requireAuth: false };
  W.state.snapshot = makeBaseSnapshot({ configVersion: 10 });

  W.renderSettingsView(root);

  // Unauth WebUI locks allowLan / trustProxy / token / tlsCert / tlsKey
  assert.equal(elements.get("wAllowLan").disabled, true);
  assert.equal(elements.get("wTrustProxy").disabled, true);
  assert.equal(elements.get("wToken").disabled, true);

  // Scheduler 3-way disjoint conflict rebase: user edits refreshIntervalSec, remote edited healthCheckSec -> auto-rebases & retries!
  elements.get("scRef").value = "2400";
  elements.get("scRef").dispatchEvent("input");
  await elements.get("scSave").onclick();
  assert.equal(patches.length, 2, "expected initial attempt + auto-rebased retry");
  assert.equal(patches[1].expectedVersion, 11);
  assert.equal(patches[1].refreshIntervalSec, 2400);
  assert.equal(patches[1].healthCheckSec, undefined, "non-edited remote field must NOT be overwritten");
  assert.equal(elements.get("scHealth").value, "900", "rebased remote field value must be preserved in DOM");

  // Speed Test rejects intervalSec > 86400
  const beforePatches = patches.length;
  elements.get("stInterval").value = "86401";
  elements.get("stInterval").dispatchEvent("input");
  await elements.get("stSave").onclick();
  assert.equal(patches.length, beforePatches, "interval > 86400 must be rejected");
  assert.ok(!elements.get("stErrorBanner").classList.contains("hidden"));

  // IP Auto-Update preserves retryBackoffSec = 0 and shows HTTP 200 lastError toast
  elements.get("ipBackoff").value = "0";
  elements.get("ipBackoff").dispatchEvent("input");
  await elements.get("ipSave").onclick();
  assert.equal(patches[patches.length - 1].ipAutoUpdate.retryBackoffSec, 0);

  await elements.get("ipRunNow").onclick();
  const lastToast = elements.get("toastStack").children[elements.get("toastStack").children.length - 1];
  assert.ok(lastToast && lastToast.className.includes("is-error"), "HTTP 200 lastError must raise error toast");

  // Manual Check for Updates in Settings lights up bottom-left red Update CTA and opens Update Modal
  assert.equal(elements.get("updateBannerWrap").classList.contains("hidden"), true);
  await elements.get("btnSettingsCheckUpdates").onclick();
  assert.equal(elements.get("updateBannerWrap").classList.contains("hidden"), false, "bottom-left red CTA must become visible when update available");
  assert.equal(elements.get("modalBackdrop").classList.contains("hidden"), false, "Update modal must open");
  assert.ok(elements.get("modalBody").innerHTML.includes("1.5.0"));
});

// ---------------------------------------------------------------------------
// 9. ApplyOutcome, Monotonic Snapshots, Preview Ownership, and hostsRawDirty Isolation
// ---------------------------------------------------------------------------
test("Hosts ApplyOutcome distinguishes write failure, partial success, full success, and post-commit reload failure", async () => {
  let rawFails = false;
  const { window, elements } = createMockEnv({
    fetchImpl: async (url) => {
      if (url === "/api/v1/hosts/raw") {
        if (rawFails) return { ok: false, status: 500, text: async () => JSON.stringify({ error: { message: "disk busy" } }) };
        return { ok: true, status: 200, text: async () => JSON.stringify({ path: "/etc/hosts", writable: true, digest: "sha256-next", content: "updated\n" }) };
      }
      return { ok: true, status: 200, text: async () => "{}" };
    },
  });
  const W = window.NH_WEBUI;

  const failed = await W.handleHostsApplyOutcome({ action: "apply", hostsCommitted: false, warnings: ["permission denied"] }, { action: "apply" });
  assert.equal(failed.outcome.status, "failed");

  const partial = await W.handleHostsApplyOutcome({ action: "apply", hostsCommitted: true, partialSuccess: true, flush: { status: "failed", error: "dns timeout" } }, { action: "apply" });
  assert.equal(partial.outcome.status, "partial");

  rawFails = true;
  W.state.hostsRaw = { digest: "sha256-old", content: "old\n" };
  const reloadErr = await W.handleHostsApplyOutcome({ action: "manual", hostsCommitted: true, success: true }, { action: "manual", editorContent: "my draft\n" });
  assert.ok(reloadErr.reloadError);
  assert.equal(W.state.hostsRawStale, true);
  assert.equal(W.state.hostsRawDraft, "my draft\n");
  assert.ok(elements.get("toastStack").children.length >= 3);
});

test("Snapshot monotonic sequencing, drop-protection Force Apply prompt, and dedicated hostsRawDirty flag", async () => {
  const resolvers = [];
  const calls = [];
  const { window, elements, sseListeners } = createMockEnv({
    fetchImpl: async (url, init = {}) => {
      calls.push({ method: init.method || "GET", url, body: init.body ? JSON.parse(init.body) : undefined });
      if (url === "/api/v1/snapshot") {
        return new Promise((resolve) => resolvers.push(resolve));
      }
      if (url === "/api/v1/hosts/apply" && init.method === "POST") {
        return { ok: true, status: 200, text: async () => JSON.stringify({ jobId: "job-force-1", kind: "apply", status: "running" }) };
      }
      if (url === "/webui/sse-ticket") return { ok: true, status: 200, text: async () => JSON.stringify({ ticket: "tk-2" }) };
      return { ok: true, status: 200, text: async () => "[]" };
    },
  });
  const W = window.NH_WEBUI;
  W.renderView = () => {};

  // Monotonic snapshot ordering: slower older request must NOT overwrite newer applied snapshot
  const p1 = W.loadSnapshot();
  const p2 = W.loadSnapshot();
  resolvers[1]({ ok: true, status: 200, text: async () => JSON.stringify(makeBaseSnapshot({ configVersion: 20, eventCursor: 10 })) });
  await p2;
  assert.equal(W.state.snapshot.configVersion, 20);
  resolvers[0]({ ok: true, status: 200, text: async () => JSON.stringify(makeBaseSnapshot({ configVersion: 5, eventCursor: 2 })) });
  await p1;
  assert.equal(W.state.snapshot.configVersion, 20, "out-of-order older snapshot must be discarded");

  // Drop-protection warning on interactive apply opens Force Apply confirmation and dispatches force: true
  await W.connectSSE();
  const handleCompleted = sseListeners.get("job.completed");
  let confirmOpts = null;
  W.openConfirmDialog = (opts) => { confirmOpts = opts; };

  await handleCompleted({
    data: JSON.stringify({
      type: "job.completed",
      payload: {
        kind: "apply",
        source: "webui",
        jobId: "job-drop-1",
        report: {
          action: "apply",
          success: true,
          hostsCommitted: true,
          partialSuccess: true,
          entryCount: 4,
          warnings: ["full apply yielded 4/12 entries (>50% drop); pass force=true to shrink"],
        },
      },
    }),
  });
  assert.ok(confirmOpts, "expected Force Apply confirmation dialog on >50% drop warning");
  assert.equal(confirmOpts.confirmLabel, "Force Apply");
  await confirmOpts.onConfirm();
  const forceCall = calls.find((c) => c.method === "POST" && c.url === "/api/v1/hosts/apply");
  assert.ok(forceCall && forceCall.body.force === true && forceCall.body.fresh === true);

  // Dedicated hostsRawDirty isolation: dirty settings form must NOT mark hostsRaw stale on apply
  W.state.hostsRaw = { digest: "sha256-a", content: "orig\n" };
  W.state.hostsRawDirty = false;
  W.state.formDrafts.scheduler = { dirty: true };
  assert.equal(W.isPageDirty("home"), false);
  assert.equal(W.isPageDirty("settings"), true);
});

// ---------------------------------------------------------------------------
// 10. Rule Editor Advanced Fields, Subscription Delete removeRules, Audit/Jobs, Advanced DNS Forwarder, Logs Conflict & Resync
// ---------------------------------------------------------------------------
test("Modals: Rule Editor submits advanced fields, Reset Built-ins confirms, and Subscription Delete honors Keep imported rules", async () => {
  const calls = [];
  const { window, elements } = createMockEnv({
    fetchImpl: async (url, init = {}) => {
      calls.push({ method: init.method || "GET", url, body: init.body ? JSON.parse(init.body) : undefined });
      if (url === "/api/v1/snapshot") return { ok: true, status: 200, text: async () => JSON.stringify(window.NH_WEBUI.state.snapshot) };
      return { ok: true, status: 200, text: async () => "{}" };
    },
  });
  const W = window.NH_WEBUI;
  const root = elements.get("viewContainer");
  W.renderView = () => W.renderRulesPageView(root);
  W.state.snapshot = makeBaseSnapshot();

  // Rule Editor with advanced fields
  W.openRuleEditorModal(null);
  elements.get("rmId").value = "custom-cdn";
  elements.get("rmName").value = "Custom CDN";
  elements.get("rmGroup").value = "Custom";
  elements.get("rmDomains").value = "cdn.example.com";
  elements.get("rmResolveDomains").value = "edge.example.com";
  elements.get("rmStaticIps").value = "104.16.132.229";
  elements.get("rmProbeUrl").value = "https://cdn.example.com/ping";
  elements.get("rmPort").value = "8443";
  elements.get("rmForceCF").onclick();
  await elements.get("btnRuleModalSave").onclick();

  const created = calls.find((c) => c.method === "POST" && c.url === "/api/v1/rules");
  assert.ok(created, "expected POST /api/v1/rules");
  assert.deepEqual(created.body.resolveDomains, ["edge.example.com"]);
  assert.deepEqual(created.body.staticIPs, ["104.16.132.229"]);
  assert.equal(created.body.probeUrl, "https://cdn.example.com/ping");
  assert.equal(created.body.port, 8443);
  assert.equal(created.body.forceCloudflare, true);

  // Reset Built-ins ConfirmDialog
  W.renderRulesPageView(root);
  elements.get("btnRulesResetBuiltins").onclick();
  await elements.get("btnConfirmOk").onclick();
  assert.ok(calls.some((c) => c.method === "POST" && c.url === "/api/v1/rules/reset-builtins"));

  // Subscription Delete with Keep imported rules checked -> removeRules=false
  W.openDeleteSubModal({ id: "s1", name: "Sub 1" });
  elements.get("chkKeepSubRules").checked = true;
  await elements.get("btnConfirmOk").onclick();
  assert.ok(calls.some((c) => c.method === "DELETE" && c.url === "/api/v1/subscriptions/s1?removeRules=false"));
});

test("Activity Audit & Jobs tabs, Logs resync_required replacement, and Settings Advanced Local DNS Forwarder validation", async () => {
  const calls = [];
  const { window, elements, sseListeners } = createMockEnv({
    fetchImpl: async (url, init = {}) => {
      calls.push({ method: init.method || "GET", url, body: init.body ? JSON.parse(init.body) : undefined });
      if (url.startsWith("/api/v1/logs")) {
        return { ok: true, status: 200, text: async () => JSON.stringify([{ seq: 99, timestamp: "2026-12-05T11:00:00Z", level: "warn", component: "core", message: "resynced" }]) };
      }
      if (url === "/api/v1/jobs") {
        return { ok: true, status: 200, text: async () => JSON.stringify([{ jobId: "j-1", kind: "probe", status: "running", done: 1, total: 5, startedAt: "2026-12-05T10:00:00Z" }]) };
      }
      if (url === "/api/v1/snapshot") return { ok: true, status: 200, text: async () => JSON.stringify(window.NH_WEBUI.state.snapshot) };
      if (url === "/webui/sse-ticket") return { ok: true, status: 200, text: async () => JSON.stringify({ ticket: "tk-3" }) };
      return { ok: true, status: 200, text: async () => "{}" };
    },
  });
  const W = window.NH_WEBUI;
  const root = elements.get("viewContainer");
  W.state.snapshot = makeBaseSnapshot();

  // Audit tab renders and filters
  W.state.activeView = "activity";
  W.state.activityTab = "audit";
  W.state.auditList = [
    { timestamp: "2026-12-05T10:00:00Z", action: "hosts.apply", actor: "webui", outcome: "ok", detail: "applied 5" },
    { timestamp: "2026-12-05T10:01:00Z", action: "ca.remove", actor: "webui", outcome: "error", detail: "sni active" },
  ];
  W.renderView = () => W.renderActivityPageView(root);
  W.renderActivityPageView(root);
  assert.ok(root.innerHTML.includes("hosts.apply"));
  root.querySelectorAll("[data-audit-outcome]").find((b) => b.dataset.auditOutcome === "error").onclick();
  assert.ok(elements.get("auditTableHost").innerHTML.includes("ca.remove"));
  assert.ok(!elements.get("auditTableHost").innerHTML.includes("hosts.apply"));

  // Jobs tab renders running job & cancels
  W.state.activityTab = "jobs";
  W.state.jobsList = [{ jobId: "j-1", kind: "probe", status: "running", done: 1, total: 5, startedAt: "2026-12-05T10:00:00Z" }];
  W.renderActivityPageView(root);
  await root.querySelectorAll("[data-cancel-job]")[0].onclick();
  assert.ok(calls.some((c) => c.method === "POST" && c.url === "/api/v1/jobs/j-1/cancel"));

  // resync_required replaces stale logs with fresh /api/v1/logs snapshot
  W.state.activityTab = "logs";
  W.state.logsList = [{ seq: 1, message: "stale" }];
  W.state.logsHydrated = true;
  W.renderActivityPageView(root);
  await W.connectSSE();
  await sseListeners.get("resync_required")({ data: JSON.stringify({ type: "resync_required", seq: 100 }) });
  await new Promise((r) => setTimeout(r, 15));
  assert.equal(W.state.logsList.length, 1);
  assert.equal(W.state.logsList[0].seq, 99);

  // Settings Collapsible Advanced Settings: validates loopback listen for Local DNS Forwarder & saves valid advanced fields
  W.state.activeView = "settings";
  W.state.settingsAdvancedOpen = true;
  W.state.webuiCfg = { ...W.DEFAULT_WEBUI_CFG, authActive: true, requireAuth: true };
  W.renderView = () => W.renderSettingsView(root);
  W.renderSettingsView(root);
  assert.ok(elements.get("btnChangeToken") && elements.get("btnSignOut"), "expected Change Session Token & Sign Out buttons when authActive");

  calls.length = 0;
  elements.get("advDnsEnabled").onclick();
  elements.get("advDnsListen").value = "0.0.0.0:53";
  elements.get("advDnsListen").dispatchEvent("input");
  await elements.get("advSave").onclick();
  assert.equal(calls.filter((c) => c.method === "PATCH").length, 0, "non-loopback DNS listen must be rejected");
  assert.ok(!elements.get("advErrorBanner").classList.contains("hidden"));

  elements.get("advDnsListen").value = "127.0.0.1:5353";
  elements.get("advDnsListen").dispatchEvent("input");
  elements.get("advLogMaxMB").value = "25";
  elements.get("advLogMaxMB").dispatchEvent("input");
  elements.get("advLogBackups").value = "8";
  elements.get("advLogBackups").dispatchEvent("input");
  elements.get("advProxyRespTimeout").value = "45";
  elements.get("advProxyRespTimeout").dispatchEvent("input");
  await elements.get("advSave").onclick();
  const advPatch = calls.find((c) => c.method === "PATCH" && c.url === "/api/v1/config");
  assert.ok(advPatch, "expected PATCH /api/v1/config for advanced settings");
  assert.deepEqual(advPatch.body.dnsServer, { enabled: true, listen: "127.0.0.1:5353" });
  assert.equal(advPatch.body.logMaxFileMB, 25);
  assert.equal(advPatch.body.logMaxBackups, 8);
  assert.equal(advPatch.body.proxyResponseHeaderTimeoutSec, 45);

  // Authenticated Settings: toggling Trust Reverse Proxy submits trustProxy: true to PATCH /webui/config
  calls.length = 0;
  assert.equal(elements.get("wTrustProxy").disabled, false);
  assert.equal(elements.get("wTrustProxy").getAttribute("aria-checked"), "false");
  elements.get("wTrustProxy").onclick();
  assert.equal(elements.get("wTrustProxy").getAttribute("aria-checked"), "true");
  await elements.get("btnSaveWebUI").onclick();
  const webuiPatch = calls.find((c) => c.method === "PATCH" && c.url === "/webui/config");
  assert.ok(webuiPatch, "expected PATCH /webui/config");
  assert.deepEqual(webuiPatch.body, { trustProxy: true });
});

// ---------------------------------------------------------------------------
// 11. Phase-2 Parity: Zero-MITM passthrough, per-rule overrides/wildcards, Test a Domain, Doctor quick-fix, About paths, Export Backup & In-WebUI Update Apply
// ---------------------------------------------------------------------------
test("Phase-2 Parity: passthrough strategy, disabled rule probe, RuleEditor overrides, Test a Domain, Doctor fixes, About paths, Export Backup, and in-WebUI update apply", async () => {
  const calls = [];
  let exportedBlob = null;
  const { window, elements, appendedLog, removedLog } = createMockEnv({
    fetchImpl: async (url, init = {}) => {
      calls.push({ method: init.method || "GET", url, body: init.body ? JSON.parse(init.body) : undefined });
      if (url === "/api/v1/diagnostics/domain" && init.method === "POST") {
        return {
          ok: true,
          status: 200,
          text: async () => JSON.stringify({
            domain: "github.com",
            matchedRuleId: "r1",
            matchedRuleName: "GitHub",
            effectiveMode: "combined",
            effectiveSniMode: "auto",
            hostsMappedIp: "127.0.0.1",
            resolvedIps: ["140.82.121.4"],
            selectedIp: "140.82.121.4",
            tcpLatencyMs: 28.4,
            httpStatus: 200,
            verdict: "sni_blocked",
            recommendedAction: "use_passthrough",
            summary: "Real SNI reset; passthrough succeeded.",
            durationMs: 120,
            strategies: [
              { strategy: "real", ok: false, errorKind: "reset" },
              { strategy: "passthrough", ok: true, latencyMs: 39.2 },
            ],
          }),
        };
      }
      if (url === "/webui/update/apply" && init.method === "POST") {
        return {
          ok: true,
          status: 200,
          text: async () => JSON.stringify({
            target: "tui",
            previousVersion: "1.6.1",
            newVersion: "1.6.2",
            updated: true,
            restartRequired: true,
            message: "updated nhctl v1.6.1 -> v1.6.2",
          }),
        };
      }
      if (url === "/api/v1/snapshot") {
        return { ok: true, status: 200, text: async () => JSON.stringify(window.NH_WEBUI.state.snapshot) };
      }
      return { ok: true, status: 200, text: async () => "{}" };
    },
  });
  const W = window.NH_WEBUI;
  const origCreateObjectURL = window.URL.createObjectURL;
  window.URL.createObjectURL = (blob) => {
    exportedBlob = blob;
    return origCreateObjectURL(blob);
  };
  const root = elements.get("viewContainer");

  const snap = makeBaseSnapshot({
    rules: [
      { id: "r1", name: "GitHub", group: "Development", enabled: true, domains: ["github.com"], builtin: true },
      { id: "r-off", name: "Disabled Site", group: "Development", enabled: false, domains: ["off.example.com"], builtin: false },
    ],
  });
  snap.info.paths = {
    dataDir: "/var/lib/networkhelper-core",
    configFile: "/var/lib/networkhelper-core/config.yaml",
    rulesFile: "/var/lib/networkhelper-core/rules.yaml",
    stateFile: "/var/lib/networkhelper-core/state.json",
    caDir: "/var/lib/networkhelper-core/ca",
    hostsFile: "/etc/hosts",
    ipcAddress: "/run/networkhelper-core/core.sock",
  };
  snap.hosts.entryCount = 0;
  snap.hosts.entries = [];
  snap.ca.systemTrusted = false;
  snap.proxy.sniMode = "passthrough";
  snap.config.proxy.sniMode = "passthrough";
  W.state.snapshot = snap;
  W.state.webuiCfg = { ...W.DEFAULT_WEBUI_CFG, authActive: true, requireAuth: true, autoCheckUpdates: true };

  // 1. Proxy view renders passthrough strategy button, and Home Start skips CA-install modal in passthrough mode
  W.renderProxyView(root);
  assert.ok(root.querySelectorAll('[data-sni-strategy="passthrough"]').length === 1, "expected passthrough button in Proxy view");
  let confirmOpened = false;
  W.openConfirmDialog = () => { confirmOpened = true; };
  W.renderHomeView(root);
  await elements.get("btnHomeStart").onclick();
  assert.equal(confirmOpened, false, "passthrough mode must NOT block Start with CA trust confirmation");
  assert.ok(calls.some((c) => c.method === "POST" && c.url === "/api/v1/hosts/apply"));

  // 2. Rules tab enables Probe on disabled rules & RuleEditor submits Phase-2 overrides + *.example.com wildcard
  W.state.rulesTab = "rules";
  W.renderRulesPageView(root);
  const probeOffBtn = root.querySelectorAll("[data-probe-rule]").find((b) => b.dataset.probeRule === "r-off");
  assert.ok(probeOffBtn && !probeOffBtn.disabled, "disabled rule Probe button must be enabled");

  calls.length = 0;
  W.openRuleEditorModal(null);
  elements.get("rmId").value = "wild-1";
  elements.get("rmName").value = "Wildcard Rule";
  elements.get("rmDomains").value = "https://Sub.Example.com/path\n*.example.org";
  elements.get("rmMode").value = "combined";
  elements.get("rmSniMode").value = "passthrough";
  elements.get("rmCdnProvider").value = "fastly";
  elements.get("rmPreferFamily").value = "ipv4";
  elements.get("rmCustomSni").value = "cdn.example.org";
  elements.get("rmExcludeDomains").value = "auth.example.org";
  await elements.get("btnRuleModalSave").onclick();
  const upsertRuleCall = calls.find((c) => c.method === "POST" && c.url === "/api/v1/rules");
  assert.ok(upsertRuleCall, "expected POST /api/v1/rules");
  assert.deepEqual(upsertRuleCall.body.domains, ["sub.example.com", "*.example.org"]);
  assert.equal(upsertRuleCall.body.sniMode, "passthrough");
  assert.equal(upsertRuleCall.body.mode, "combined");
  assert.equal(upsertRuleCall.body.cdnProvider, "fastly");
  assert.equal(upsertRuleCall.body.customSni, "cdn.example.org");
  assert.deepEqual(upsertRuleCall.body.excludeDomains, ["auth.example.org"]);

  // 3. Activity -> Diagnostics: Test a Domain extracts hostname from URL, shows strategies, and applies recommended fix
  W.state.activeView = "activity";
  W.state.activityTab = "diagnostics";
  W.state.doctorReport = {
    checkedAt: "2026-12-22T09:00:00Z",
    problems: 1,
    warnings: 1,
    items: [
      { id: "ca-trust", name: "OS CA Trust", status: "warn", detail: "Not trusted" },
      { id: "proxy-state", name: "Proxy", status: "fail", detail: "Stopped" },
    ],
  };
  W.state.snapshot.proxy.running = false;
  W.renderView = () => W.renderActivityPageView(root);
  W.renderActivityPageView(root);
  assert.ok(root.querySelectorAll('[data-doctor-fix="ca-install"]').length === 1);
  assert.ok(root.querySelectorAll('[data-doctor-fix="proxy-start"]').length === 1);

  calls.length = 0;
  elements.get("diagDomainInput").value = "https://GitHub.com/org/repo";
  elements.get("diagDomainInput").dispatchEvent("input");
  await elements.get("btnDiagDomainRun").onclick();
  const diagCall = calls.find((c) => c.method === "POST" && c.url === "/api/v1/diagnostics/domain");
  assert.ok(diagCall && diagCall.body.domain === "github.com");
  assert.ok(root.innerHTML.includes("Real SNI reset; passthrough succeeded."));
  assert.ok(elements.get("btnDiagRecommendedAction"), "expected recommended action button");

  // 4. Settings: full snap.info.paths in About, autoCheckUpdates toggle, and redacted Export Full Config Backup
  W.state.activeView = "settings";
  W.state.settingsAboutPathsOpen = true;
  W.state.snapshot.config.control = { token: "super-secret-token" };
  W.renderView = () => W.renderSettingsView(root);
  W.renderSettingsView(root);
  assert.ok(root.innerHTML.includes("/var/lib/networkhelper-core/config.yaml"), "About paths must include configFile");
  assert.ok(root.innerHTML.includes("/run/networkhelper-core/core.sock"), "About paths must include ipcAddress");
  assert.ok(elements.get("wAutoCheckUpdates"), "expected wAutoCheckUpdates switch");
  assert.ok(elements.get("btnExportFullBackup"), "expected Export Full Config Backup button");
  elements.get("btnExportFullBackup").onclick();
  assert.equal(appendedLog.length, 1);
  assert.equal(appendedLog[0].download, "networkhelper-backup.json");
  assert.equal(appendedLog[0].clicked, true);
  assert.equal(removedLog.length, 1);
  assert.ok(exportedBlob, "expected Blob passed to URL.createObjectURL");
  const backupText = await exportedBlob.text();
  const backupObj = JSON.parse(backupText);
  assert.equal(backupObj.formatVersion, 1);
  assert.equal(backupObj.source, "webui");
  assert.ok(Array.isArray(backupObj.customRules));
  assert.ok(!backupText.includes("super-secret-token"), "exported backup must redact secrets");

  // 5. UpdateModal: authenticated Update Now triggers POST /webui/update/apply
  calls.length = 0;
  W.openUpdateModal({
    currentVersion: "1.6.1",
    latestVersion: "1.6.2",
    updateAvailable: true,
    releaseUrl: "https://github.com/Codfish789/NetworkHelper-TUI/releases/tag/v1.6.2",
  });
  assert.ok(elements.get("btnApplyTuiUpdate"), "expected authenticated Update Now button");
  await elements.get("btnApplyTuiUpdate").onclick();
  const applyCall = calls.find((c) => c.method === "POST" && c.url === "/webui/update/apply");
  assert.ok(applyCall && applyCall.body.target === "tui");
});

// ---------------------------------------------------------------------------
// 12. Phase-3 Parity: Live Domain Traffic, SVG Trend Chart, Expandable Probe Details,
//     Rules Filter/Sort/Datalist/Multi-format Import, Proxy Forward/ExtraPorts/BlockQUIC/8+CDN/Firefox Policy,
//     Settings Resolvers/Probe Tuning/Alerts/Test Alert/Restart WebUI
// ---------------------------------------------------------------------------
test("Phase-3 Parity: Live Domain Traffic, SVG Trend Chart, expandable probe candidates, Rules filter/sort, Proxy Phase-3 & Settings Resolvers/Probe/Alerts/Restart", async () => {
  const calls = [];
  const { window, elements } = createMockEnv({
    fetchImpl: async (url, init = {}) => {
      calls.push({ method: init.method || "GET", url, body: init.body ? JSON.parse(init.body) : undefined });
      if (url === "/api/v1/snapshot") return { ok: true, status: 200, text: async () => JSON.stringify(window.NH_WEBUI.state.snapshot) };
      if (url.startsWith("/api/v1/proxy/stats") && (init.method || "GET") === "GET") {
        return {
          ok: true,
          status: 200,
          text: async () => JSON.stringify({
            totalBytesIn: 16384,
            totalBytesOut: 4096,
            sniHits: { passthrough: 12, fragment: 3 },
            items: [
              { host: "github.com", requests: 12, errors: 1, caTrustErrors: 2, bytesIn: 12000, bytesOut: 3000, avgLatencyMs: 19.5, lastSniMode: "passthrough", lastUpstreamIp: "140.82.121.4" },
              { host: "api.openai.com", requests: 3, errors: 0, caTrustErrors: 0, bytesIn: 4384, bytesOut: 1096, avgLatencyMs: 32.1, lastSniMode: "fragment", lastUpstreamIp: "104.18.7.192" },
            ],
          }),
        };
      }
      if (url === "/api/v1/proxy/stats" && init.method === "DELETE") {
        return { ok: true, status: 200, text: async () => JSON.stringify({ reset: true }) };
      }
      if (url.startsWith("/api/v1/diagnostics/history")) {
        return {
          ok: true,
          status: 200,
          text: async () => JSON.stringify({
            points: [
              { timestamp: "2026-12-25T10:00:00Z", kind: "probe", totalRules: 8, okRules: 8, avgLatencyMs: 28.0, avgSpeedKBps: 1024 },
              { timestamp: "2026-12-25T10:30:00Z", kind: "speedtest", totalRules: 8, okRules: 8, avgLatencyMs: 18.5, avgSpeedKBps: 2048 },
            ],
          }),
        };
      }
      if (url === "/api/v1/ca/firefox-policy") {
        return {
          ok: true,
          status: 200,
          text: async () => JSON.stringify({
            policyJson: '{"policies":{"Certificates":{"ImportEnterpriseRoots":true}}}',
            paths: { linux: "/etc/firefox/policies/policies.json", windows: "C:\\Program Files\\Mozilla Firefox\\distribution\\policies.json" },
            certPath: "/var/lib/networkhelper/ca/root.pem",
          }),
        };
      }
      if (url === "/api/v1/alerts/test" && init.method === "POST") {
        return { ok: true, status: 200, text: async () => JSON.stringify({ sent: true, provider: "telegram", statusCode: 200 }) };
      }
      if (url === "/webui/restart" && init.method === "POST") {
        return { ok: true, status: 202, text: async () => JSON.stringify({ restarting: true, mode: "in-process" }) };
      }
      if (url === "/api/v1/diagnostics/domain" && init.method === "POST") {
        return {
          ok: true,
          status: 200,
          text: async () => JSON.stringify({
            domain: "cloudflare.com",
            verdict: "healthy",
            echSupported: true,
            durationMs: 42,
            resolvedIps: ["104.16.132.229"],
            strategies: [{ strategy: "passthrough", ok: true, latencyMs: 14.2 }],
          }),
        };
      }
      return { ok: true, status: 200, text: async () => "{}" };
    },
  });

  const W = window.NH_WEBUI;
  const root = elements.get("viewContainer");
  const snap = makeBaseSnapshot();
  snap.rules = [
    { id: "r-slow", name: "Zeta Service", group: "Dev", enabled: true, domains: ["zeta.example.com"] },
    { id: "r-fast", name: "Alpha Service", group: "Dev", enabled: true, domains: ["alpha.example.com"] },
    { id: "r-fail", name: "Beta Missing", group: "Dev", enabled: true, domains: ["beta.example.com"] },
    { id: "r-off", name: "Gamma Off", group: "Dev", enabled: false, domains: ["gamma.example.com"] },
  ];
  snap.lastResults = [
    {
      ruleId: "r-slow",
      ruleName: "Zeta Service",
      status: "ok",
      selectedIp: "104.16.0.2",
      bestLatencyMs: 65.0,
      selections: [{ domain: "zeta.example.com", ipv4: "104.16.0.2", latencyMs: 65.0, tlsVerified: true, source: "cloudflare" }],
      candidates: [
        { ip: "104.16.0.2", family: "ipv4", source: "cloudflare", tcpReachable: true, tcpLatencyMs: 65.0, packetLoss: 0.1, tlsChecked: true, tlsValid: false, tlsErrorKind: "reset", httpStatus: 503, score: 42.1 },
      ],
    },
    { ruleId: "r-fast", ruleName: "Alpha Service", status: "ok", selectedIp: "104.16.0.1", bestLatencyMs: 12.0 },
    { ruleId: "r-fail", ruleName: "Beta Missing", status: "no_candidate", reason: "all timed out" },
  ];
  snap.cloudflare.providers = [];
  snap.config.resolvers = [{ name: "Cloudflare DoH", type: "doh", address: "https://1.1.1.1/dns-query", enabled: true }];
  snap.config.fallbackToSystem = true;
  snap.config.probe = { ...(snap.config.probe || {}), timeoutMs: 2500, concurrency: 16, samples: 3, rounds: 1 };
  snap.config.score = { latencyWeight: 0.7, speedWeight: 0.3 };
  snap.config.hosts = { dualStackLoopback: false };
  snap.config.alerts = { enabled: false, provider: "webhook", url: "", events: ["health_fail"], cooldownSec: 300 };
  snap.alerts = { enabled: false, provider: "webhook", urlConfigured: false, tokenConfigured: false, sentCount: 0, failedCount: 0 };
  W.state.snapshot = snap;
  W.state.webuiCfg = { ...W.DEFAULT_WEBUI_CFG, authActive: true, requireAuth: true };

  // 1. Rules page: status filter chips, sort dropdown, RuleEditor <datalist> + 8 CDN providers, Import multi-format hint
  W.state.activeView = "rules";
  W.state.rulesTab = "rules";
  W.state.rulesOpenGroups = new Set(["Dev"]);
  W.renderView = () => W.renderRulesPageView(root);
  W.renderRulesPageView(root);

  // Filter: disabled
  root.querySelectorAll("[data-rules-status]").find((b) => b.dataset.rulesStatus === "disabled").onclick();
  assert.ok(elements.get("rulesDrawersHost").innerHTML.includes("Gamma Off"));
  assert.ok(!elements.get("rulesDrawersHost").innerHTML.includes("Alpha Service"));

  // Filter: no_candidate
  root.querySelectorAll("[data-rules-status]").find((b) => b.dataset.rulesStatus === "no_candidate").onclick();
  assert.ok(elements.get("rulesDrawersHost").innerHTML.includes("Beta Missing"));
  assert.ok(!elements.get("rulesDrawersHost").innerHTML.includes("Gamma Off"));

  // Filter: all + sort by fastest latency puts Alpha (12ms) before Zeta (65ms)
  root.querySelectorAll("[data-rules-status]").find((b) => b.dataset.rulesStatus === "all").onclick();
  elements.get("rulesSortSelect").value = "latency";
  elements.get("rulesSortSelect").onchange();
  const sortedHtml = elements.get("rulesDrawersHost").innerHTML;
  assert.ok(sortedHtml.indexOf("Alpha Service") < sortedHtml.indexOf("Zeta Service"), "expected latency sort to place 12ms before 65ms");

  // RuleEditorModal has <datalist id="rmGroupList"> & 8 built-in CDN providers
  W.openRuleEditorModal(null);
  assert.ok(elements.get("modalBody").innerHTML.includes('id="rmGroupList"'), "expected group datalist in RuleEditorModal");
  assert.ok(elements.get("modalBody").innerHTML.includes('value="google-gfe"'), "expected google-gfe provider option");
  assert.ok(elements.get("modalBody").innerHTML.includes('value="azure-frontdoor"'), "expected azure-frontdoor provider option");

  // ImportRulesModal shows multi-format import hint (YAML/JSON/Hosts/Clash/geosite)
  W.openImportRulesModal();
  const impHtml = elements.get("modalBody").innerHTML;
  assert.ok(impHtml.includes("YAML") && impHtml.includes("Clash") && impHtml.includes("geosite"), "expected multi-format import hint");

  // 2. Proxy page: forwardListen validation + save, extraPorts, blockQuic, 8 built-in + custom CDN provider, Firefox Enterprise Policy
  W.state.activeView = "proxy";
  W.renderView = () => W.renderProxyView(root);
  W.renderProxyView(root);
  const tabIds = root.querySelectorAll("[data-cdn-tab]").map((b) => b.dataset.cdnTab);
  assert.equal(tabIds.length, 8, "expected 8 built-in CDN providers when Core providers list is empty");
  assert.ok(tabIds.includes("google-gfe") && tabIds.includes("azure-frontdoor"));

  // Add custom provider
  elements.get("proxyCustomProviderInput").value = "my-custom-cdn";
  elements.get("btnAddCustomProvider").onclick();
  assert.equal(W.state.cdnProviderTab, "my-custom-cdn");
  assert.ok(root.querySelectorAll("[data-cdn-tab]").some((b) => b.dataset.cdnTab === "my-custom-cdn"));

  // Reject non-loopback forwardListen
  calls.length = 0;
  elements.get("proxyForwardListen").value = "0.0.0.0:10808";
  await elements.get("btnProxyNetSave").onclick();
  assert.equal(calls.filter((c) => c.method === "PATCH").length, 0, "non-loopback forwardListen must be rejected");

  // Save valid loopback forwardListen, extraPorts, blockQuic
  elements.get("proxyForwardListen").value = "127.0.0.1:10808";
  elements.get("proxyExtraPorts").value = "8443, 9443";
  elements.get("proxyBlockQuic").onclick();
  await elements.get("btnProxyNetSave").onclick();
  const pxPatch = calls.find((c) => c.method === "PATCH" && c.url === "/api/v1/config");
  assert.ok(pxPatch, "expected PATCH /api/v1/config for proxy listeners");
  assert.equal(pxPatch.body.proxyForwardListen, "127.0.0.1:10808");
  assert.deepEqual(pxPatch.body.proxyExtraPorts, [8443, 9443]);
  assert.equal(pxPatch.body.proxyBlockQuic, true);

  // Firefox Enterprise Policy snippet
  await elements.get("btnLoadFirefoxPolicy").onclick();
  assert.ok(root.innerHTML.includes("ImportEnterpriseRoots"), "expected Firefox policyJson rendered");
  assert.ok(root.innerHTML.includes("/etc/firefox/policies/policies.json"), "expected Firefox policy paths rendered");

  // 3. Activity -> Diagnostics: Live Domain Traffic, SVG Trend Chart, Expandable Probe Details, ECH badge
  W.state.activeView = "activity";
  W.state.activityTab = "diagnostics";
  W.renderView = () => W.renderActivityPageView(root);
  W.renderActivityPageView(root);

  // Expand probe candidates row
  const expandBtn = root.querySelectorAll("[data-expand-probe-rule]").find((b) => b.dataset.expandProbeRule === "r-slow");
  assert.ok(expandBtn, "expected expand toggle button on probe result with candidates");
  expandBtn.onclick();
  assert.ok(root.innerHTML.includes("zeta.example.com"), "expected expanded DomainSelection");
  assert.ok(root.innerHTML.includes("reset") && root.innerHTML.includes("HTTP 503") && root.innerHTML.includes("10%"), "expected expanded CandidateMetric tlsErrorKind/httpStatus/packetLoss");

  // SVG Trend Chart
  await elements.get("btnDiagHistoryRefresh").onclick();
  assert.ok(root.innerHTML.includes('class="nh-trend-svg"') && root.innerHTML.includes("<polyline"), "expected inline SVG latency & speed trend chart");

  // Live Domain Traffic: refresh, search, reset
  await elements.get("btnDiagTrafficRefresh").onclick();
  assert.ok(root.innerHTML.includes("github.com"));
  assert.ok(root.innerHTML.includes("api.openai.com"));
  elements.get("proxyStatsSearch").value = "openai";
  elements.get("proxyStatsSearch").oninput();
  assert.ok(elements.get("diagTrafficTableHost").innerHTML.includes("api.openai.com"));
  assert.ok(!elements.get("diagTrafficTableHost").innerHTML.includes("github.com"));
  await elements.get("btnDiagTrafficReset").onclick();
  assert.ok(calls.some((c) => c.method === "DELETE" && c.url === "/api/v1/proxy/stats"));

  // Domain diagnose ECH badge
  elements.get("diagDomainInput").value = "cloudflare.com";
  elements.get("diagDomainInput").dispatchEvent("input");
  await elements.get("btnDiagDomainRun").onclick();
  assert.ok(root.innerHTML.includes('id="diagDomainEchBadge"'), "expected ECH badge when echSupported=true");

  // 4. Settings: Upstream Resolvers editor, Probe & Scoring Tuning, Webhook/Push Alerts + Send Test Alert, Restart WebUI
  W.state.activeView = "settings";
  W.renderView = () => W.renderSettingsView(root);
  W.renderSettingsView(root);

  // Resolvers: add one, fill address, save
  calls.length = 0;
  elements.get("btnAddResolver").onclick();
  const addrInputs = root.querySelectorAll('[data-res-field="address"]');
  addrInputs[1].value = "https://dns.google/dns-query";
  addrInputs[1].dispatchEvent("input");
  await elements.get("resSave").onclick();
  const resPatch = calls.find((c) => c.method === "PATCH" && c.url === "/api/v1/config");
  assert.ok(resPatch && Array.isArray(resPatch.body.resolvers) && resPatch.body.resolvers.length === 2);

  // Probe & Scoring Tuning: edit timeout, weights, dualStackLoopback -> save
  calls.length = 0;
  elements.get("ptTimeoutMs").value = "3500";
  elements.get("ptTimeoutMs").dispatchEvent("input");
  elements.get("ptLatencyWeight").value = "0.8";
  elements.get("ptLatencyWeight").dispatchEvent("input");
  elements.get("ptSpeedWeight").value = "0.2";
  elements.get("ptSpeedWeight").dispatchEvent("input");
  elements.get("ptDualStackLoopback").onclick();
  await elements.get("ptSave").onclick();
  const ptPatch = calls.find((c) => c.method === "PATCH" && c.url === "/api/v1/config");
  assert.ok(ptPatch, "expected PATCH /api/v1/config for probe tuning");
  assert.equal(ptPatch.body.probe.timeoutMs, 3500);
  assert.equal(ptPatch.body.score.latencyWeight, 0.8);
  assert.equal(ptPatch.body.hosts.dualStackLoopback, true);

  // Alerts: enable, set provider/url/token/chatId/events -> save + Send Test Alert
  calls.length = 0;
  elements.get("alEnabled").onclick();
  elements.get("alProvider").value = "telegram";
  elements.get("alProvider").dispatchEvent("change");
  elements.get("alUrl").value = "https://api.telegram.org/bot";
  elements.get("alUrl").dispatchEvent("input");
  elements.get("alToken").value = "secret-bot-tok";
  elements.get("alToken").dispatchEvent("input");
  elements.get("alChatId").value = "-100123";
  elements.get("alChatId").dispatchEvent("input");
  await elements.get("alSave").onclick();
  const alPatch = calls.find((c) => c.method === "PATCH" && c.url === "/api/v1/config");
  assert.ok(alPatch && alPatch.body.alerts.provider === "telegram" && alPatch.body.alerts.enabled === true && alPatch.body.alerts.token === "secret-bot-tok");

  await elements.get("btnAlertsTest").onclick();
  assert.ok(calls.some((c) => c.method === "POST" && c.url === "/api/v1/alerts/test"));
  assert.ok(root.innerHTML.includes("HTTP 200"), "expected test alert success banner");

  // Restart WebUI button (authenticated)
  calls.length = 0;
  elements.get("btnRestartWebUI").onclick();
  await elements.get("btnConfirmOk").onclick();
  assert.ok(calls.some((c) => c.method === "POST" && c.url === "/webui/restart"));

  // Unauthenticated disables Restart WebUI button
  W.state.webuiCfg = { ...W.DEFAULT_WEBUI_CFG, authActive: false, requireAuth: false };
  W.renderSettingsView(root);
  assert.equal(elements.get("btnRestartWebUI").disabled, true, "Restart WebUI button must be disabled when unauthenticated");
});

// ---------------------------------------------------------------------------
// 13. Phase-4 Parity: ECH Strategy & Diagnose use_ech, Combined CA Bundle & One-Click Firefox Policy,
//     System DNS Auto-Switch (loopback :53), Private/LAN DNS Forwarding & 3-Way Conflict Rebase
// ---------------------------------------------------------------------------
test("Phase-4 Parity: ECH strategy, Diagnostics use_ech, CA bundle & Firefox Policy apply/remove, System DNS & Private Forwarding + 3-way rebase", async () => {
  const calls = [];
  let configVersion = 20;
  let ffInstalled = false;
  let sysDnsActive = false;
  let sysDnsInterfaces = [];
  let conflictOnce = false;
  const sampleBundle = "-----BEGIN CERTIFICATE-----\nMIIBUNDLETEST==\n-----END CERTIFICATE-----\n";

  const { window, elements, sseListeners, appendedLog } = createMockEnv({
    fetchImpl: async (url, init = {}) => {
      const method = init.method || "GET";
      const parsedBody = init.body ? JSON.parse(init.body) : undefined;
      calls.push({ method, url, body: parsedBody });
      if (url === "/api/v1/snapshot") {
        const snap = window.NH_WEBUI.state.snapshot;
        snap.configVersion = configVersion;
        snap.ca.firefoxPolicyInstalled = ffInstalled;
        snap.dnsServer.systemDnsActive = sysDnsActive;
        snap.dnsServer.systemDnsInterfaces = sysDnsInterfaces;
        return { ok: true, status: 200, text: async () => JSON.stringify(snap) };
      }
      if (url === "/api/v1/ca/bundle" && method === "GET") {
        return { ok: true, status: 200, text: async () => sampleBundle };
      }
      if (url === "/api/v1/ca/firefox-policy/apply" && method === "POST") {
        ffInstalled = true;
        return {
          ok: true,
          status: 200,
          text: async () => JSON.stringify({
            applied: true,
            installed: true,
            path: "/etc/firefox/policies/policies.json",
            certPath: "/var/lib/networkhelper/ca.crt",
            restartRequired: true,
          }),
        };
      }
      if (url === "/api/v1/ca/firefox-policy/remove" && method === "POST") {
        ffInstalled = false;
        return {
          ok: true,
          status: 200,
          text: async () => JSON.stringify({
            removed: true,
            installed: false,
            path: "/etc/firefox/policies/policies.json",
          }),
        };
      }
      if (url === "/api/v1/dns/system/apply" && method === "POST") {
        sysDnsActive = true;
        sysDnsInterfaces = ["eth0", "wlan0"];
        return {
          ok: true,
          status: 200,
          text: async () => JSON.stringify({ applied: true, active: true, interfaces: sysDnsInterfaces }),
        };
      }
      if (url === "/api/v1/dns/system/restore" && method === "POST") {
        sysDnsActive = false;
        sysDnsInterfaces = [];
        return {
          ok: true,
          status: 200,
          text: async () => JSON.stringify({ restored: true, active: false }),
        };
      }
      if (url === "/api/v1/diagnostics/domain" && method === "POST") {
        return {
          ok: true,
          status: 200,
          text: async () => JSON.stringify({
            domain: "crypto.cloudflare.com",
            verdict: "sni_blocked",
            echSupported: true,
            recommendedAction: "use_ech",
            durationMs: 55,
            resolvedIps: ["162.159.135.42"],
            strategies: [
              { strategy: "real", ok: false, errorKind: "reset" },
              { strategy: "ech", ok: true, latencyMs: 21.3 },
            ],
          }),
        };
      }
      if (url === "/api/v1/config" && method === "PATCH") {
        if (conflictOnce) {
          conflictOnce = false;
          configVersion++;
          window.NH_WEBUI.state.snapshot.configVersion = configVersion;
          window.NH_WEBUI.state.snapshot.config.logging.maxFileMB = 33;
          return {
            ok: false,
            status: 409,
            text: async () => JSON.stringify({ error: { code: "VERSION_CONFLICT", message: "version mismatch" } }),
          };
        }
        configVersion++;
        if (parsedBody?.proxySniMode) {
          window.NH_WEBUI.state.snapshot.config.proxy.sniMode = parsedBody.proxySniMode;
          window.NH_WEBUI.state.snapshot.proxy.sniMode = parsedBody.proxySniMode;
        }
        if (parsedBody?.dnsServer) {
          window.NH_WEBUI.state.snapshot.config.dnsServer = {
            ...(window.NH_WEBUI.state.snapshot.config.dnsServer || {}),
            ...parsedBody.dnsServer,
          };
          window.NH_WEBUI.state.snapshot.dnsServer = {
            ...(window.NH_WEBUI.state.snapshot.dnsServer || {}),
            ...parsedBody.dnsServer,
          };
        }
        return { ok: true, status: 200, text: async () => JSON.stringify({ version: configVersion }) };
      }
      if (url === "/webui/sse-ticket") {
        return { ok: true, status: 200, text: async () => JSON.stringify({ ticket: "tk-p4" }) };
      }
      return { ok: true, status: 200, text: async () => "{}" };
    },
  });

  const W = window.NH_WEBUI;
  const root = elements.get("viewContainer");

  // 1. api.js Phase-4 helpers & SSE dns.updated registration
  assert.equal(W.caBundleUrl, "/api/v1/ca/bundle");
  assert.equal(W.isLoopbackPort53("127.0.0.1:53"), true);
  assert.equal(W.isLoopbackPort53("[::1]:53"), true);
  assert.equal(W.isLoopbackPort53("127.0.0.1:5353"), false);
  assert.equal(W.isLoopbackPort53("0.0.0.0:53"), false);
  assert.equal(W.isValidPrivateDomainSuffix("home.arpa"), true);
  assert.equal(W.isValidPrivateDomainSuffix("*.lan"), false);
  assert.equal(W.isValidPrivateDomainSuffix("bad..label"), false);

  const snap = makeBaseSnapshot();
  snap.configVersion = configVersion;
  snap.ca.bundlePath = "/var/lib/networkhelper/ca-bundle.pem";
  snap.ca.firefoxPolicyInstalled = false;
  snap.ca.firefoxPolicyPath = "/etc/firefox/policies/policies.json";
  snap.config.logging = { ...(snap.config.logging || {}), maxFileMB: 10, maxBackups: 5 };
  snap.config.dnsServer = {
    enabled: true,
    listen: "127.0.0.1:5353",
    autoConfigureSystemDns: false,
    allowPrivateForward: true,
    privateDomains: ["local", "lan"],
  };
  snap.dnsServer = {
    running: true,
    enabled: true,
    listen: "127.0.0.1:5353",
    queries: 120,
    ruleHits: 30,
    httpsSuppressed: 6,
    autoConfigureSystemDns: false,
    allowPrivateForward: true,
    privateDomains: ["local", "lan"],
    systemDnsActive: false,
    systemDnsInterfaces: [],
    privateForwarded: 19,
  };
  W.state.snapshot = snap;
  await W.connectSSE();
  assert.ok(sseListeners.has("dns.updated"), "SSE must subscribe to dns.updated");

  // 2. Proxy View: 7 SNI strategies including ECH, combined CA bundle hints + download, one-click Firefox Policy apply/remove
  W.state.activeView = "proxy";
  W.state.proxyCaHintsOpen = true;
  W.renderView = () => W.renderProxyView(root);
  W.renderProxyView(root);

  const strategyBtns = root.querySelectorAll("[data-sni-strategy]").map((b) => b.dataset.sniStrategy);
  assert.deepEqual(strategyBtns, ["auto", "real", "random", "empty", "fragment", "passthrough", "ech"]);
  assert.ok(root.innerHTML.includes("/var/lib/networkhelper/ca-bundle.pem"), "Proxy CA hints must display combined bundlePath");
  assert.ok(root.innerHTML.includes("REQUESTS_CA_BUNDLE=&quot;/var/lib/networkhelper/ca-bundle.pem&quot;"));
  assert.ok(root.innerHTML.includes("NODE_EXTRA_CA_CERTS=&quot;/var/lib/networkhelper/ca-bundle.pem&quot;"));
  assert.ok(root.innerHTML.includes("git config --global http.sslCAInfo &quot;/var/lib/networkhelper/ca-bundle.pem&quot;"));
  assert.ok(root.innerHTML.includes("/etc/firefox/policies/policies.json"));

  // Click ECH strategy
  calls.length = 0;
  await root.querySelectorAll('[data-sni-strategy="ech"]')[0].onclick();
  assert.ok(calls.some((c) => c.method === "PATCH" && c.url === "/api/v1/config" && c.body.proxySniMode === "ech"));

  // Download combined CA bundle
  await elements.get("caDownloadBundle").onclick();
  assert.ok(calls.some((c) => c.method === "GET" && c.url === "/api/v1/ca/bundle"));
  assert.ok(appendedLog.some((a) => a.download === "networkhelper-ca-bundle.pem"));

  // One-click Install & Remove Firefox Policy
  await elements.get("btnApplyFirefoxPolicy").onclick();
  assert.ok(calls.some((c) => c.method === "POST" && c.url === "/api/v1/ca/firefox-policy/apply"));
  assert.ok(elements.get("btnRemoveFirefoxPolicy"), "expected Remove Policy button after install");
  await elements.get("btnRemoveFirefoxPolicy").onclick();
  assert.ok(calls.some((c) => c.method === "POST" && c.url === "/api/v1/ca/firefox-policy/remove"));

  // 3. Rule Editor Modal: ECH option selectable and submitted
  calls.length = 0;
  W.openRuleEditorModal(null);
  assert.ok(elements.get("modalBody").innerHTML.includes('value="ech"'), "Rule Editor must include ech SNI option");
  elements.get("rmId").value = "ech-rule";
  elements.get("rmName").value = "ECH Site";
  elements.get("rmDomains").value = "ech.example.com";
  elements.get("rmSniMode").value = "ech";
  await elements.get("btnRuleModalSave").onclick();
  const echRuleCall = calls.find((c) => c.method === "POST" && c.url === "/api/v1/rules");
  assert.ok(echRuleCall && echRuleCall.body.sniMode === "ech");

  // 4. Activity -> Diagnostics: ech strategy table & recommendedAction === "use_ech" one-click apply
  W.state.activeView = "activity";
  W.state.activityTab = "diagnostics";
  W.state.snapshot.config.proxy.sniMode = "auto";
  W.state.snapshot.proxy.sniMode = "auto";
  W.renderView = () => W.renderActivityPageView(root);
  W.renderActivityPageView(root);

  calls.length = 0;
  elements.get("diagDomainInput").value = "crypto.cloudflare.com";
  elements.get("diagDomainInput").dispatchEvent("input");
  await elements.get("btnDiagDomainRun").onclick();
  assert.ok(root.innerHTML.includes("ech 21.3 ms"), "expected ech strategy latency in Test a Domain output");
  assert.equal(elements.get("btnDiagRecommendedAction")?.dataset?.diagAction, "use_ech");
  await elements.get("btnDiagRecommendedAction").onclick();
  assert.ok(calls.some((c) => c.method === "PATCH" && c.url === "/api/v1/config" && c.body.proxySniMode === "ech"));

  // 5. Settings -> Local DNS Forwarder: loopback :53 validation, Private/LAN forwarding, System DNS Apply/Restore, 3-way rebase
  W.state.activeView = "settings";
  W.state.settingsAdvancedOpen = true;
  W.renderView = () => W.renderSettingsView(root);
  W.renderSettingsView(root);
  assert.ok(root.innerHTML.includes("19 private forwarded"), "expected privateForwarded counter rendered");

  // Reject autoConfigureSystemDns when listen is :5353
  calls.length = 0;
  elements.get("advDnsAutoSystem").onclick();
  await elements.get("advSave").onclick();
  assert.equal(calls.filter((c) => c.method === "PATCH").length, 0, "autoConfigureSystemDns must reject port 5353");
  assert.ok(!elements.get("advErrorBanner").classList.contains("hidden"));

  // Reject autoConfigureSystemDns when listen is 0.0.0.0:53 (non-loopback)
  elements.get("advDnsListen").value = "0.0.0.0:53";
  elements.get("advDnsListen").dispatchEvent("input");
  await elements.get("advSave").onclick();
  assert.equal(calls.filter((c) => c.method === "PATCH").length, 0, "autoConfigureSystemDns must reject non-loopback 0.0.0.0:53");

  // Reject wildcard private domain suffix *.lan
  elements.get("advDnsListen").value = "127.0.0.1:53";
  elements.get("advDnsListen").dispatchEvent("input");
  elements.get("advDnsPrivateDomains").value = "*.lan, corp";
  elements.get("advDnsPrivateDomains").dispatchEvent("input");
  await elements.get("advSave").onclick();
  assert.equal(calls.filter((c) => c.method === "PATCH").length, 0, "privateDomains must reject wildcard *.lan");

  // Save valid loopback :53 + autoConfigureSystemDns + allowPrivateForward + privateDomains with 3-way conflict rebase!
  conflictOnce = true;
  elements.get("advDnsAllowPrivate").onclick();
  elements.get("advDnsPrivateDomains").value = "corp, intranet, home.arpa";
  elements.get("advDnsPrivateDomains").dispatchEvent("input");
  await elements.get("advSave").onclick();

  const dnsPatches = calls.filter((c) => c.method === "PATCH" && c.url === "/api/v1/config");
  assert.equal(dnsPatches.length, 2, "expected 409 conflict followed by automatic non-conflicting 3-way rebase retry");
  assert.deepEqual(dnsPatches[1].body.dnsServer, {
    listen: "127.0.0.1:53",
    autoConfigureSystemDns: true,
    allowPrivateForward: false,
    privateDomains: ["corp", "intranet", "home.arpa"],
  });

  // Apply & Restore System DNS buttons update live badge & interfaces
  calls.length = 0;
  await elements.get("btnDnsSystemApply").onclick();
  assert.ok(calls.some((c) => c.method === "POST" && c.url === "/api/v1/dns/system/apply"));
  assert.ok(root.innerHTML.includes("eth0, wlan0"), "expected live System DNS interfaces rendered");
  await elements.get("btnDnsSystemRestore").onclick();
  assert.ok(calls.some((c) => c.method === "POST" && c.url === "/api/v1/dns/system/restore"));

  // 6. Hard Invariant: Home still has ZERO Preview Changes button
  W.renderHomeView(root);
  assert.ok(!root.innerHTML.includes("Preview Changes"), "Home must never render a Preview Changes button");
});

// ---------------------------------------------------------------------------
// 14. Phase-5 Parity: Relative Assets & BASE_PATH Prefixing, HttpOnly Cookie Login/Logout,
//     Custom Presets (+ Backup Round-Trip), Outbound Interface + 3-Way Rebase,
//     Mid-Label Globs & Controlled RE2 Regexes, Collapsible Secondary Panels & Decluttered Copy
// ---------------------------------------------------------------------------
test("Phase-5 Parity: BASE_PATH prefixing, cookie login/logout, custom presets, outbound interface, glob/regex validation & decluttered collapsible UI", async () => {
  // 1. index.html uses relative ./ asset paths, CSP-safe data-base-path, #btnSidebarSignOut, zero inline scripts
  const html = fs.readFileSync(path.join(staticDir, "index.html"), "utf8");
  assert.ok(html.includes('data-base-path=""'), "index.html must carry CSP-safe data-base-path attribute on <html>");
  assert.ok(html.includes('href="./styles.css"'), "styles.css must use relative ./ path");
  for (const js of ["./i18n.js", "./api.js", "./backup.js", "./modals.js", "./views_core.js", "./views_ops.js", "./app.js"]) {
    assert.ok(html.includes(`src="${js}"`), `index.html must load ${js} via relative path`);
  }
  assert.ok(html.includes('id="btnSidebarSignOut"'), "sidebar footer must include Sign Out button");
  assert.ok(!/<script(?![^>]*\bsrc=)[^>]*>/i.test(html), "index.html must contain zero inline scripts");

  // 2. BASE_PATH prefixing on fetch & EventSource + HttpOnly cookie login/logout
  const calls = [];
  let configVersion = 30;
  let outboundIface = "";
  let conflictOnce = false;
  let cookieAuthed = false;
  const downloads = [];

  const { window, elements, eventSources, localMap } = createMockEnv({
    basePath: "/nh",
    loadApp: true,
    fetchImpl: async (url, init = {}) => {
      const method = init.method || "GET";
      const parsedBody = init.body ? JSON.parse(init.body) : undefined;
      calls.push({ method, url, body: parsedBody, credentials: init.credentials });

      if (url === "/nh/webui/config" && method === "GET") {
        return {
          ok: true,
          status: 200,
          text: async () => JSON.stringify({
            version: "1.9.0",
            listen: "127.0.0.1:35567",
            basePath: "/nh",
            authActive: true,
            requireAuth: true,
            authenticated: cookieAuthed,
          }),
        };
      }
      if (url === "/nh/webui/login" && method === "POST") {
        if (parsedBody?.token === "valid-secret-token-123456") {
          cookieAuthed = true;
          return { ok: true, status: 200, text: async () => JSON.stringify({ authenticated: true }) };
        }
        return { ok: false, status: 401, text: async () => JSON.stringify({ error: { code: "WEBUI_UNAUTHORIZED", message: "invalid" } }) };
      }
      if (url === "/nh/webui/logout" && method === "POST") {
        cookieAuthed = false;
        return { ok: true, status: 200, text: async () => JSON.stringify({ authenticated: false }) };
      }
      if (url === "/nh/webui/sse-ticket" && method === "POST") {
        return { ok: true, status: 200, text: async () => JSON.stringify({ ticket: "tk-p5" }) };
      }
      if (url === "/nh/webui/update/check") {
        return { ok: true, status: 200, text: async () => JSON.stringify({ updateAvailable: false }) };
      }
      if (url === "/nh/api/v1/snapshot") {
        const snap = makeBaseSnapshot({ configVersion });
        snap.config.outboundInterface = outboundIface;
        return { ok: true, status: 200, text: async () => JSON.stringify(snap) };
      }
      if (url === "/nh/api/v1/hosts/backups") {
        return { ok: true, status: 200, text: async () => "[]" };
      }
      if (url === "/nh/api/v1/network/interfaces") {
        return {
          ok: true,
          status: 200,
          text: async () => JSON.stringify({
            configured: outboundIface,
            interfaces: [
              { name: "eth0", index: 2, ipv4: ["192.168.1.50"], up: true, virtual: false },
              { name: "tun0", index: 5, ipv4: ["10.8.0.2"], up: true, virtual: true },
            ],
          }),
        };
      }
      if (url === "/nh/api/v1/config" && method === "PATCH") {
        if (conflictOnce) {
          conflictOnce = false;
          configVersion++;
          window.NH_WEBUI.state.snapshot.configVersion = configVersion;
          window.NH_WEBUI.state.snapshot.config.logging.maxFileMB = 25;
          return { ok: false, status: 409, text: async () => JSON.stringify({ error: { code: "VERSION_CONFLICT", message: "stale" } }) };
        }
        configVersion++;
        if (parsedBody && Object.prototype.hasOwnProperty.call(parsedBody, "outboundInterface")) {
          outboundIface = parsedBody.outboundInterface;
        }
        return { ok: true, status: 200, text: async () => JSON.stringify({ version: configVersion }) };
      }
      if (url.startsWith("/nh/api/v1/rules")) {
        return { ok: true, status: 200, text: async () => JSON.stringify({ version: 9 }) };
      }
      return { ok: true, status: 200, text: async () => "{}" };
    },
  });

  await new Promise((r) => setTimeout(r, 20));
  const W = window.NH_WEBUI;
  const root = elements.get("viewContainer");

  assert.equal(W.BASE_PATH, "/nh");
  assert.equal(W.url("/api/v1/snapshot"), "/nh/api/v1/snapshot");
  assert.equal(W.url("/nh/api/v1/snapshot"), "/nh/api/v1/snapshot");
  assert.ok(calls.every((c) => c.url.startsWith("/nh/") && c.credentials === "same-origin"), "every fetch must be prefixed with BASE_PATH and send credentials: same-origin");

  // Sign in via Auth Gate using HttpOnly cookie session
  elements.get("authGateTokenInput").value = "valid-secret-token-123456";
  await elements.get("btnAuthGateSubmit").onclick();
  assert.equal(cookieAuthed, true);
  assert.equal(elements.get("btnSidebarSignOut").classList.contains("hidden"), false, "sidebar Sign Out button must be visible when authenticated");
  assert.ok(eventSources.some((es) => es.url.startsWith("/nh/api/v1/events")), "EventSource must be prefixed with BASE_PATH");

  // 3. Flexible Rule Domain Pattern Validation (mid-label globs + controlled RE2 regex)
  assert.equal(W.isValidRuleDomain("github.com"), true);
  assert.equal(W.isValidRuleDomain("*.example.com"), true);
  assert.equal(W.isValidRuleDomain("cdn-*.example.com"), true);
  assert.equal(W.isValidRuleDomain("img-*-eu-*.example.com"), true);
  assert.equal(W.isValidRuleDomain("a**b.example.com"), false, "adjacent ** must be rejected");
  assert.equal(W.isValidRuleDomain("a-*-*-*-*.example.com"), false, ">3 stars must be rejected");
  assert.equal(W.isValidRuleDomain("foo*.com"), false, "single-label tail must be rejected");
  assert.equal(W.isValidRuleDomain("re:^api-[0-9]+\\.example\\.com$"), true);
  assert.equal(W.isValidRuleDomain("re:.*"), false, "catch-all regex must be rejected");
  assert.equal(W.isValidRuleDomain("re:(?=foo)bar\\.example\\.com"), false, "JS-only lookahead must be rejected");
  assert.equal(W.normalizeRuleDomainToken("re:^Api-[0-9]+\\.Example\\.com$"), "re:^Api-[0-9]+\\.Example\\.com$", "re: pattern case & colons must be preserved");
  assert.equal(W.normalizeRuleDomainToken("https://cdn-*.example.com/path"), "cdn-*.example.com");

  // Rule Editor submits glob + re: patterns cleanly
  calls.length = 0;
  W.openRuleEditorModal(null);
  elements.get("rmId").value = "flex-p5";
  elements.get("rmName").value = "Flexible P5";
  elements.get("rmDomains").value = "cdn-*.example.com\nre:^api-[0-9]+\\.example\\.com$";
  await elements.get("btnRuleModalSave").onclick();
  const addRuleCall = calls.find((c) => c.method === "POST" && c.url === "/nh/api/v1/rules");
  assert.ok(addRuleCall, "expected POST /nh/api/v1/rules");
  assert.deepEqual(addRuleCall.body.domains, ["cdn-*.example.com", "re:^api-[0-9]+\\.example\\.com$"]);

  // 4. Custom Scenario Presets: create, apply, delete, max 16 cap, backup export/import
  W.state.activeView = "rules";
  W.renderRulesPageView(root);
  elements.get("btnSaveCustomPreset").onclick();
  elements.get("presetNameInput").value = "Work Stack";
  elements.get("btnPresetModalSave").onclick();
  const savedPresets = W.loadCustomPresets();
  assert.equal(savedPresets.length, 1);
  assert.equal(savedPresets[0].name, "Work Stack");
  assert.ok(root.innerHTML.includes("Work Stack"), "custom preset chip must render in Rules toolbar");

  // Apply custom preset
  calls.length = 0;
  const applyChip = root.querySelectorAll("[data-custom-preset]").find((b) => b.dataset.customPreset === savedPresets[0].id);
  assert.ok(applyChip);
  await applyChip.onclick();
  assert.ok(calls.some((c) => c.url === "/nh/api/v1/snapshot"), "applying custom preset refreshes snapshot");

  // Delete custom preset
  const delChip = root.querySelectorAll("[data-delete-preset]").find((b) => b.dataset.deletePreset === savedPresets[0].id);
  delChip.onclick();
  assert.equal(W.loadCustomPresets().length, 0);

  // Max 16 cap
  const many = Array.from({ length: 20 }, (_, i) => ({ id: `p${i}`, name: `Preset ${i}`, ruleIds: ["github"], groups: [] }));
  assert.equal(W.saveCustomPresets(many).length, 16, "custom presets must be capped at 16");
  assert.throws(() => W.addCustomPreset({ name: "Overflow", ruleIds: ["github"] }), /16/);
  W.saveCustomPresets([{ id: "custom-dev", name: "My Dev", ruleIds: ["github"], groups: ["Development"] }]);

  // 5. Collapsible Secondary Panels Default Collapsed (Proxy, Activity, Settings)
  W.state.activeView = "proxy";
  W.renderProxyView(root);
  assert.equal(elements.get("btnToggleProxyListeners").getAttribute("aria-expanded"), "false");
  assert.equal(elements.get("proxyPhase3Body").classList.contains("hidden"), true);

  W.state.activeView = "activity";
  W.state.activityTab = "diagnostics";
  W.renderActivityPageView(root);
  assert.equal(elements.get("btnToggleDiagDnsResolve").getAttribute("aria-expanded"), "false");
  assert.equal(elements.get("diagDnsResolveBody").classList.contains("hidden"), true);
  assert.equal(elements.get("btnToggleDiagProxyDiag").getAttribute("aria-expanded"), "false");
  assert.equal(elements.get("diagProxyDiagBody").classList.contains("hidden"), true);
  assert.equal(elements.get("btnToggleDiagMaintenance").getAttribute("aria-expanded"), "false");
  assert.equal(elements.get("diagMaintenanceBody").classList.contains("hidden"), true);

  // 6. Settings: collapsed secondary panels, Outbound Interface selector + 3-way rebase, backup export/import with customPresets
  W.state.activeView = "settings";
  W.state.settingsAdvancedOpen = false;
  W.renderSettingsView(root);
  assert.equal(elements.get("btnToggleSettingsResolvers").getAttribute("aria-expanded"), "false");
  assert.equal(elements.get("settingsResolversBody").classList.contains("hidden"), true);
  assert.equal(elements.get("btnToggleSettingsProbeTuning").getAttribute("aria-expanded"), "false");
  assert.equal(elements.get("settingsProbeTuningBody").classList.contains("hidden"), true);
  assert.equal(elements.get("btnToggleSettingsAlerts").getAttribute("aria-expanded"), "false");
  assert.equal(elements.get("settingsAlertsBody").classList.contains("hidden"), true);

  // Open Advanced -> auto-loads /nh/api/v1/network/interfaces
  elements.get("btnToggleAdvanced").onclick();
  await new Promise((r) => setTimeout(r, 15));
  assert.ok(calls.some((c) => c.method === "GET" && c.url === "/nh/api/v1/network/interfaces"));
  assert.ok(root.innerHTML.includes("eth0") && root.innerHTML.includes("tun0"), "outbound interface options must render");

  // Select eth0 with 3-way 409 conflict rebase!
  calls.length = 0;
  conflictOnce = true;
  elements.get("advOutboundInterface").value = "eth0";
  elements.get("advOutboundInterface").dispatchEvent("change");
  await elements.get("advSave").onclick();
  const ifacePatches = calls.filter((c) => c.method === "PATCH" && c.url === "/nh/api/v1/config");
  assert.equal(ifacePatches.length, 2, "expected 409 conflict rebase retry on outboundInterface");
  assert.equal(ifacePatches[1].body.outboundInterface, "eth0");
  assert.equal(outboundIface, "eth0");

  // Clear outboundInterface back to OS default ""
  calls.length = 0;
  elements.get("advOutboundInterface").value = "";
  elements.get("advOutboundInterface").dispatchEvent("change");
  await elements.get("advSave").onclick();
  assert.equal(outboundIface, "");

  // Backup Export includes customPresets & Backup Import restores customPresets
  const origBlob = window.Blob;
  window.Blob = class MockBlob {
    constructor(parts) { downloads.push(parts.join("")); }
  };
  elements.get("btnExportFullBackup").onclick();
  window.Blob = origBlob;
  assert.ok(downloads.length >= 1);
  const exported = JSON.parse(downloads[downloads.length - 1]);
  assert.equal(exported.customPresets.length, 1);
  assert.equal(exported.customPresets[0].name, "My Dev");
  assert.equal(exported.webuiConfig.basePath, "/nh");

  localMap.set(W.customPresetsKey(), "[]");
  assert.equal(W.loadCustomPresets().length, 0);
  await elements.get("backupImportFileInput").onchange({
    target: { files: [{ text: async () => JSON.stringify({ formatVersion: 1, source: "desktop", customPresets: [{ id: "imp-1", name: "Restored", ruleIds: ["github"], groups: [] }] }) }] },
  });
  assert.equal(W.loadCustomPresets().length, 0, "preview does not mutate storage");
  await elements.get("btnConfirmOk").onclick();
  assert.equal(W.loadCustomPresets().length, 1);
  assert.equal(W.loadCustomPresets()[0].name, "Restored");

  // 7. Sign Out via sidebar button calls POST /nh/webui/logout and returns to Auth Gate
  calls.length = 0;
  await elements.get("btnSidebarSignOut").onclick();
  assert.ok(calls.some((c) => c.method === "POST" && c.url === "/nh/webui/logout"));
  assert.equal(cookieAuthed, false);
  assert.ok(elements.get("authGateTokenInput"), "must render Auth Gate after sign out");

  // 8. Hard Invariant: Home still has ZERO Preview Changes button & concise decluttered copy
  W.state.webuiCfg.authActive = false;
  W.state.snapshot = makeBaseSnapshot();
  W.renderHomeView(root);
  assert.ok(!root.innerHTML.includes("Preview Changes"), "Home must never render a Preview Changes button");
  assert.ok(W.t("home.modeDescBoth").length <= 50, "decluttered mode copy must stay concise");
});


function mockJSON(status, value) {
  return { status, ok: status >= 200 && status < 300, text: async () => JSON.stringify(value) };
}

test("internal routes work under /api, /api/v1 and /webui including cookie, ticket, SSE and download", async () => {
  for (const basePath of ["/api", "/api/v1", "/webui", "/nh"]) {
    const calls = [];
    const { window, eventSources } = createMockEnv({ basePath, fetchImpl: async (path) => {
      calls.push(path);
      if (path.endsWith("/login")) return mockJSON(200, { authenticated: true });
      if (path.endsWith("/sse-ticket")) return mockJSON(200, { ticket: "mock" });
      if (path.endsWith("/snapshot")) return mockJSON(200, makeBaseSnapshot());
      return mockJSON(200, {});
    }});
    const W = window.NH_WEBUI;
    W.state.activeView = "rules";
    W.state.webuiCfg.authActive = true;
    await W.login("mock-token");
    await W.loadSnapshot();
    await W.connectSSE();
    await W.api("GET", W.caBundleUrl, undefined, { rawText: true });
    await W.logout();
    assert.deepEqual(calls, ["/webui/login", "/api/v1/snapshot", "/webui/sse-ticket", "/api/v1/ca/bundle", "/webui/logout"].map((path) => basePath + path));
    assert.ok(eventSources[0].url.startsWith(basePath + "/api/v1/events?"));
  }
});

test("late 401/config replies cannot replace a newer login or a confirmed logout", async () => {
  const auth = { authActive: true, requireAuth: true, authenticated: true };
  let finishSnapshot, finishConfig;
  const { window } = createMockEnv({ fetchImpl: async (path) => {
    if (path === "/api/v1/snapshot") return new Promise((resolve) => { finishSnapshot = resolve; });
    if (path === "/webui/config") return new Promise((resolve) => { finishConfig = resolve; });
    if (path === "/webui/logout") return mockJSON(200, { authenticated: false });
    if (path === "/webui/login") return mockJSON(200, auth);
    throw Error("unexpected route " + path);
  }});
  const W = window.NH_WEBUI;
  W.state.webuiCfg = { ...auth };
  const oldSnapshot = W.loadSnapshot();
  await W.logout();
  await W.login("new-token");
  finishSnapshot(mockJSON(401, { error: { code: "WEBUI_UNAUTHORIZED" } }));
  await oldSnapshot;
  assert.equal(W.isAuthenticated(), true);
  const oldConfig = W.loadWebUIConfig();
  await W.logout();
  finishConfig(mockJSON(200, auth));
  await oldConfig;
  assert.equal(W.isAuthenticated(), false);
});

test("offline and HTTP 503 logout leave current session intact for retry", async () => {
  for (const mode of ["offline", "503"]) {
    let attempts = 0;
    const { window } = createMockEnv({ fetchImpl: async () => {
      if (++attempts > 1) return mockJSON(200, { authenticated: false });
      if (mode === "offline") throw Error("offline");
      return mockJSON(503, {});
    }});
    const W = window.NH_WEBUI;
    W.state.webuiCfg = { authActive: true, authenticated: true };
    assert.equal(await W.logout(), false);
    assert.equal(W.isAuthenticated(), true);
    assert.equal(await W.logout(), true);
    assert.equal(W.isAuthenticated(), false);
  }
});

test("proxy draft survives disclosure and applies sparse, rebased patches including explicit conflict confirmation", async () => {
  for (const overlap of [false, true]) {
    const initial = makeBaseSnapshot({ configVersion: 7 });
    initial.config.proxy.forwardListen = "127.0.0.1:10808";
    initial.config.proxy.extraPorts = [10443];
    const fresh = structuredClone(initial);
    fresh.configVersion++;
    fresh.config.proxy.extraPorts = [11443];
    if (overlap) fresh.config.proxy.forwardListen = "127.0.0.1:12999";
    const patches = [];
    const { window, elements } = createMockEnv({ fetchImpl: async (path, init) => {
      if (path === "/api/v1/config") patches.push(JSON.parse(init.body));
      return mockJSON(200, path.endsWith("/snapshot") ? fresh : {});
    }});
    const W = window.NH_WEBUI;
    W.state.activeView = "proxy";
    W.state.snapshot = initial;
    W.state.proxyListenersOpen = true;
    W.renderView = () => W.renderProxyView(elements.get("viewContainer"));
    W.renderView();
    const input = elements.get("proxyForwardListen");
    input.value = "127.0.0.1:11999";
    input.dispatchEvent("input");
    elements.get("btnToggleProxyListeners").onclick();
    elements.get("btnToggleProxyListeners").onclick();
    assert.equal(elements.get("proxyForwardListen").value, input.value);
    assert.equal(W.isPageDirty("proxy"), true);
    elements.get("proxyForwardListen").focus();
    await W.loadSnapshot(true);
    assert.equal(W.state.snapshot.configVersion, 8);
    await elements.get("btnProxyNetSave").onclick();
    if (overlap) {
      assert.equal(patches.length, 0);
      assert.match(elements.get("proxyNetError").textContent, /proxyForwardListen/);
      await elements.get("btnProxyNetSave").onclick();
    }
    assert.deepEqual(patches, [{ expectedVersion: 8, proxyForwardListen: input.value }]);
    assert.equal(W.isPageDirty("proxy"), false);
  }
});

test("rule edits keep RE2, TLS inheritance and the other client's enabled flag after a version conflict", async () => {
  const regex = String.raw`re:(?i)^cdn-[0-9]{1,3}\.example\.test$`;
  const rule = { id: "custom", name: "Old", group: "Custom", enabled: true, domains: [regex, "*.img-*.example.test"], tlsCheck: false };
  const initial = makeBaseSnapshot({ rules: [rule], rulesVersion: 42 });
  const changed = makeBaseSnapshot({ rules: [{ ...rule, enabled: false }], rulesVersion: 43 });
  const patches = [];
  const { window, elements } = createMockEnv({ fetchImpl: async (path, init) => {
    if (path === "/api/v1/rules/custom") {
      patches.push(JSON.parse(init.body));
      if (patches.length === 1) return mockJSON(409, { error: { code: "VERSION_CONFLICT" } });
    }
    return mockJSON(200, changed);
  }});
  const W = window.NH_WEBUI;
  W.state.activeView = "rules";
  W.state.snapshot = initial;
  W.openRuleEditorModal(rule);
  assert.equal(elements.get("rmTlsCheck").value, "false");
  elements.get("rmTlsCheck").value = "";
  elements.get("rmName").value = "New";
  const withComma = String.raw`re:^(foo,bar|cdn)\.example\.test$`;
  elements.get("rmExcludeDomains").value = [regex, withComma].join("\n");
  await elements.get("btnRuleModalSave").onclick();
  assert.deepEqual(patches, [42, 43].map((expectedVersion) => ({
    expectedVersion, name: "New", clearTlsCheck: true, excludeDomains: [regex, withComma],
  })));
  assert.equal(W.validateOutboundInterface("网".repeat(21)), "");
  assert.ok(W.validateOutboundInterface("网".repeat(22)));
  assert.equal(W.isValidRuleDomain("re:(?P<host>abc)\\.example\\.test$"), true);
});

test("presets stay scoped, preview missing entries, and replace rule selection in one versioned request", async () => {
  const source = createMockEnv({ basePath: "/work" });
  const first = source.window.NH_WEBUI;
  first.state.snapshot = makeBaseSnapshot();
  first.state.snapshot.info.paths = { dataDir: "/example" };
  first.addCustomPreset({ name: "Work", ruleIds: ["github"] });
  const calls = [];
  const snapshot = makeBaseSnapshot({ rulesVersion: 33 });
  snapshot.info.paths = { dataDir: "/example" };
  const { window, elements } = createMockEnv({ basePath: "/home", localInit: Object.fromEntries(source.localMap), fetchImpl: async (url, init) => {
    if (init.method === "POST") calls.push([url, JSON.parse(init.body)]);
    return mockJSON(200, snapshot);
  }});
  const W = window.NH_WEBUI;
  W.state.snapshot = snapshot;
  W.state.activeView = "rules";
  assert.equal(W.loadCustomPresets().length, 0);
  W.addCustomPreset({ name: "Expired", ruleIds: ["deleted"] });
  W.addCustomPreset({ name: "Mixed", groups: ["Steam", "Missing"] });
  W.addCustomPreset({ name: "Fresh", groups: ["Steam"] });
  snapshot.info.paths.dataDir = "/another";
  assert.equal(W.loadCustomPresets().length, 0);
  snapshot.info.paths.dataDir = "/example";
  const root = elements.get("viewContainer");
  W.renderRulesPageView(root);
  const choices = root.querySelectorAll("[data-custom-preset]");
  await choices[0].onclick();
  assert.equal(calls.length, 0);
  await choices[1].onclick();
  assert.equal(calls.length, 0);
  assert.match(elements.get("confirmDesc").textContent, /1/);
  await elements.get("btnConfirmOk").onclick();
  const expected = [["/home/api/v1/rules/selection", { expectedVersion: 33, enabledRuleIds: ["steam"] }]];
  assert.deepEqual(calls, expected);
  calls.length = 0;
  await choices[2].onclick();
  assert.deepEqual(calls, expected, "a fully matched preset should not prompt");

});

test("preset storage errors surface, 48 Unicode characters survive and partial groups store exact IDs", () => {
  const { window, elements } = createMockEnv();
  const W = window.NH_WEBUI;
  const snap = makeBaseSnapshot();
  snap.rules[1].group = snap.rules[0].group;
  W.state.snapshot = snap;
  const name = "🚀".repeat(48);
  W.openSavePresetModal();
  elements.get("presetNameInput").value = name;
  elements.get("btnPresetModalSave").onclick();
  const saved = W.loadCustomPresets()[0];
  assert.equal(saved.name, name);
  assert.deepEqual([...saved.ruleIds], ["github"]);
  assert.deepEqual([...saved.groups], []);
  assert.throws(() => W.addCustomPreset({ name: name + "X", groups: ["Steam"] }));
  window.localStorage.setItem = () => { throw Error("quota"); };
  assert.throws(() => W.addCustomPreset({ name: "Full", groups: ["Steam"] }), /storage/);
});

test("dynamic-only mappings are visible and offer restoration independently of proxy and DNS", () => {
  const { window, elements } = createMockEnv();
  const W = window.NH_WEBUI;
  W.state.snapshot = makeBaseSnapshot({ hosts: { entryCount: 0, dynamicEntryCount: 2, writable: true } });
  W.renderHomeView(elements.get("viewContainer"));
  assert.ok(elements.get("btnHomeStop"));
  assert.match(elements.get("viewContainer").innerHTML, /2 dynamic/);
  assert.match(elements.get("viewContainer").innerHTML, /Restore mappings/);
  assert.match(elements.get("viewContainer").innerHTML, /DNS/);
});

test("Desktop and legacy WebUI backups restore allowlisted settings, owned rules, subscriptions and presets", async () => {
  const calls = [];
  const snapshot = makeBaseSnapshot();
  const { window } = createMockEnv({ fetchImpl: async (path, opts) => {
    if (opts.method !== "GET") calls.push([opts.method, path, JSON.parse(opts.body)]);
    if (path === "/api/v1/rules/restore") return mockJSON(200, { version: 7, imported: 1 });
    return mockJSON(200, snapshot);
  }});
  const W = window.NH_WEBUI;
  W.state.snapshot = snapshot;
  W.state.activeView = "settings";
  const config = {
    outboundInterface: "Ethernet 2", control: { secret: "do-not-forward" }, alerts: { token: "[REDACTED]" },
    hosts: { dualStackLoopback: true }, proxy: { forwardListen: "127.0.0.1:10808", extraPorts: [8443], blockQuic: true, allowAll: true },
  };
  const rule = { id: "mine", name: "Mine", group: "Custom", enabled: true, domains: [String.raw`re:(?i)^cdn-[0-9]{1,3}\.example\.test$`] };
  const sub = { id: "fresh", name: "Fresh", url: "https://example.com/sub.yaml", enabled: true };
  const presets = [{ id: "preset", name: "Test", groups: [], ruleIds: ["mine"] }];
  const legacy = { schemaVersion: 1, config, rules: [...snapshot.rules, rule], subscriptions: [sub], customPresets: presets };
  const desktop = { formatVersion: 1, source: "desktop", coreConfig: config, customRules: [rule], subscriptions: [sub], desktopPrefs: { customPresets: presets } };
  for (const backup of [desktop, legacy]) {
    calls.length = 0;
    const plan = W.parseConfigBackup(JSON.stringify(backup), snapshot);
    assert.ok(plan.summary.skipped >= 2);
    await W.restoreConfigBackup(plan, snapshot);
    assert.deepEqual(calls, [
      ["PATCH", "/api/v1/config", { expectedVersion: 3, outboundInterface: "Ethernet 2", hosts: { dualStackLoopback: true },
        proxyForwardListen: "127.0.0.1:10808", proxyExtraPorts: [8443], proxyBlockQuic: true }],
      ["POST", "/api/v1/rules/restore", { expectedVersion: 6, rules: [rule] }],
      ["POST", "/api/v1/subscriptions", sub],
    ]);
    assert.equal(W.loadCustomPresets()[0].name, "Test");
  }
  const roundTrip = W.buildConfigBackup({ ...snapshot, config, rules: [...snapshot.rules, rule] });
  assert.equal(roundTrip.customRules.length, 1);
  assert.equal(roundTrip.coreConfig.proxy.blockQuic, true);
  assert.equal(JSON.stringify(roundTrip).includes("do-not-forward"), false);
  for (const invalid of [{}, { customPresets: [] }, { formatVersion: 2 }, { formatVersion: 1, customRules: {} }, { formatVersion: 1, source: "other", coreConfig: {} }]) {
    assert.throws(() => W.parseConfigBackup(JSON.stringify(invalid), snapshot));
  }
});

test("backup round-trip preserves off, empty forwarding, and custom provider CIDRs while excluding redacted URLs", () => {
  const { window } = createMockEnv();
  const W = window.NH_WEBUI;
  const snapshot = makeBaseSnapshot();
  W.state.snapshot = snapshot;
  const cdnCustomIPs = { fastly: ["151.101.1.69"], "custom-edge": ["104.16.0.0/16", "2606:4700::/32"] };
  const config = {
    probe: { cdnCustomIPs }, proxy: { httpListen: "off", forwardListen: "" },
    speed: { probeUrl: "https://example.com/path?redacted" },
  };
  const bundle = W.buildConfigBackup({ ...snapshot, config, subscriptions: [
    { id: "hidden", name: "Hidden", url: "https://example.com/path?key=[redacted]" },
  ] });
  const plan = W.parseConfigBackup(JSON.stringify(bundle), snapshot);
  assert.equal(plan.config.proxyHttpListen, "off");
  assert.equal(plan.config.proxyForwardListen, "");
  assert.deepEqual(JSON.parse(JSON.stringify(plan.config.cdnCustomIPs)), cdnCustomIPs);
  assert.equal(plan.config.speed, undefined);
  assert.equal(bundle.subscriptions.length, 0);
  assert.equal(W.isValidProviderIP("cloudflare", "104.16.0.0/16"), false);
  assert.equal(W.isValidProviderIP("custom-edge", "104.16.0.0/8"), false);
  assert.equal(W.isValidProviderIP("custom-edge", "10.0.0.0/16"), false);
});

test("persistence badges follow the running process and failed transition retries without changing the preference", async () => {
  const snapshot = makeBaseSnapshot();
  const attempts = [];
  const { window, elements } = createMockEnv({fetchImpl: async (path, opts) => {
    if (path === "/webui/config") {
      if (opts.method === "PATCH") {
        attempts.push(JSON.parse(opts.body));
        if (attempts.length === 1) return mockJSON(500, { error: { code: "PERSIST_TRANSITION_FAILED" } });
      }
      return mockJSON(200, {
        persistCore: attempts.length > 1,
        corePersistence: { effectiveMode: attempts.length === 1 ? "pending" : "detached" },
      });
    }
    return mockJSON(200, snapshot);
  }});
  const W = window.NH_WEBUI;
  const root = elements.get("viewContainer");
  W.state.snapshot = snapshot;
  W.state.activeView = "settings";
  W.state.webuiCfg = { ...W.state.webuiCfg, persistCore: false, corePersistence: { effectiveMode: "attached" } };
  W.renderView = () => W.renderSettingsView(root);
  W.renderView();
  assert.match(root.innerHTML, /Managed elsewhere/);
  await elements.get("wPersistCore").onclick();
  assert.equal(W.state.webuiCfg.persistCore, false);
  assert.match(root.innerHTML, /Scheduler needs retry/);
  await elements.get("wPersistCore").onclick();
  assert.deepEqual(attempts, [{ persistCore: true }, { persistCore: true }]);
  assert.equal(W.state.webuiCfg.persistCore, true);
  assert.match(root.innerHTML, /Background/);
});

test("CDN operations retain concurrent provider edits on focus, rebase a 409 and reject a new instance", async () => {
  const initial = makeBaseSnapshot({ configVersion: 7 });
  initial.config.probe.cdnCustomIPs.bunny = ["185.152.64.2"];
  const changed = structuredClone(initial);
  changed.configVersion = 8;
  changed.config.probe.cdnCustomIPs.fastly = ["151.101.1.69"];
  changed.cloudflare.providers.find((p) => p.id === "fastly").customIps = ["151.101.1.69"];
  const patches = [];
  const { window, elements } = createMockEnv({ fetchImpl: async (url, init) => {
    if (init.method === "PATCH") {
      patches.push(JSON.parse(init.body));
      if (patches.length === 1) {
        changed.configVersion = 9;
        changed.config.probe.cdnCustomIPs["custom-edge"] = ["104.16.0.0/16"];
        return mockJSON(409, { error: { code: "VERSION_CONFLICT" } });
      }
      changed.config.probe.cdnCustomIPs = patches.at(-1).cdnCustomIPs;
    }
    return mockJSON(200, changed);
  }});
  const W = window.NH_WEBUI;
  W.state.activeView = "proxy";
  W.state.snapshot = initial;
  W.state.cdnProviderTab = "bunny";
  const root = elements.get("viewContainer");
  W.renderView = () => W.renderProxyView(root);
  W.renderView();
  const input = elements.get("proxyEdgeIpInput");
  input.value = "185.152.64.1";
  input.oninput();
  input.focus();
  await W.loadSnapshot(true);
  await elements.get("btnProxyEdgeIpAdd").onclick();
  const expected = { cloudflare: ["104.16.0.1"], fastly: ["151.101.1.69"], bunny: ["185.152.64.2", "185.152.64.1"] };
  assert.deepEqual(patches[0], { expectedVersion: 8, cdnCustomIPs: expected });
  assert.deepEqual(patches[1], { expectedVersion: 9, cdnCustomIPs: { ...expected, "custom-edge": ["104.16.0.0/16"] } });
  const remove = root.querySelectorAll("[data-remove-edge-ip]")[0];
  W.state.snapshot.configVersion = 10;
  W.state.snapshot.config.probe.cdnCustomIPs.bunny.push("185.152.64.4");
  await remove.onclick();
  assert.equal(patches.length, 2, "a changed provider requires review");
  await root.querySelectorAll("[data-remove-edge-ip]")[0].onclick();
  assert.equal(patches[2].expectedVersion, 10);
  assert.deepEqual(patches[2].cdnCustomIPs.bunny, ["185.152.64.1", "185.152.64.4"]);
  const freshInput = elements.get("proxyEdgeIpInput");
  freshInput.value = "185.152.64.5";
  freshInput.oninput();
  W.state.snapshot.config.probe.cdnCustomIPs.bunny.push("185.152.64.6");
  await elements.get("btnProxyEdgeIpAdd").onclick();
  assert.equal(patches.length, 3);
  assert.equal(elements.get("proxyEdgeIpInput").value, "185.152.64.5");
  W.state.snapshot = structuredClone(changed);
  W.state.snapshot.info.instanceId = "replacement";
  await remove.onclick();
  assert.equal(patches.length, 3);
});

test("resolver drafts merge separate fallback edits and require confirmation for overlapping list edits", async () => {
  const initial = makeBaseSnapshot({ configVersion: 7 });
  initial.config.resolvers = [{ type: "udp", address: "1.1.1.1", enabled: true }];
  initial.config.fallbackToSystem = true;
  const changed = structuredClone(initial);
  changed.configVersion = 8;
  changed.config.resolvers[0].address = "1.0.0.1";
  const patches = [];
  const { window, elements } = createMockEnv({ fetchImpl: async (url, init) => {
    if (init.method === "PATCH") patches.push(JSON.parse(init.body));
    return mockJSON(200, changed);
  }});
  const W = window.NH_WEBUI;
  W.state.activeView = "settings";
  W.state.snapshot = initial;
  const root = elements.get("viewContainer");
  W.renderView = () => W.renderSettingsView(root);
  W.renderView();
  elements.get("resFallbackSystem").onclick();
  await W.loadSnapshot(true);
  await elements.get("resSave").onclick();
  assert.deepEqual(patches, [{ expectedVersion: 8, fallbackToSystem: false }]);
  const address = root.querySelectorAll('[data-res-field="address"]')[0];
  address.value = "8.8.8.8";
  address.dispatchEvent("input");
  changed.configVersion = 9;
  changed.config.resolvers[0].address = "8.8.4.4";
  changed.config.fallbackToSystem = false;
  await W.loadSnapshot(true);
  await elements.get("resSave").onclick();
  assert.equal(patches.length, 1);
  assert.ok(W.state.resolversError.includes("resolvers"));
  await elements.get("resSave").onclick();
  assert.deepEqual(patches[1], { expectedVersion: 9, resolvers: [{ type: "udp", address: "8.8.8.8", enabled: true }] });
});

test("backup restores omitted Core lists, Cloudflare aliases and the builtin source without partial clears", () => {
  const { window } = createMockEnv();
  const W = window.NH_WEBUI;
  const snapshot = makeBaseSnapshot();
  W.state.snapshot = snapshot;
  const source = { probe: { cloudflareSource: "builtin" }, ipAutoUpdate: {}, dnsServer: {} };
  const target = { config: {
    probe: { cloudflareCustomIPs: ["104.16.0.1"], cdnCustomIPs: { cloudflare: ["104.16.0.1"] },
      cloudflareSource: "https://mirror.example.com/cf", cdnSources: { bunny: "https://mirror.example.com/b" } },
    ipAutoUpdate: { customFeedUrls: ["https://mirror.example.com/feed"] },
    dnsServer: { privateDomains: ["private.test"] },
  } };
  const bundle = W.buildConfigBackup({ ...snapshot, config: source });
  const plan = W.parseConfigBackup(W.serializeConfigBackup(bundle), target);
  assert.equal(plan.config.probe.cloudflareSource, "builtin");
  for (const value of [plan.config.cloudflareCustomIPs, plan.config.ipAutoUpdate.customFeedUrls, plan.config.dnsServer.privateDomains]) {
    assert.equal(JSON.stringify(value), "[]");
  }
  for (const value of [plan.config.cdnCustomIPs, plan.config.cdnSources]) assert.equal(JSON.stringify(value), "{}");
  source.probe.cdnCustomIPs = { cloudflare: ["104.16.0.2"] };
  const populated = W.buildConfigBackup({ ...snapshot, config: source });
  assert.equal(JSON.stringify(populated.coreConfig.probe.cloudflareCustomIPs), '["104.16.0.2"]');
  populated.coreConfig.probe.cdnCustomIPs.bunny = ["invalid"];
  const bad = W.parseConfigBackup(JSON.stringify(populated), target);
  assert.equal(bad.config.cdnCustomIPs, undefined);
  assert.equal(bad.config.cloudflareCustomIPs, undefined);
  assert.ok(bad.summary.skipped >= 2);
});

test("backup export falls back to compact JSON and refuses oversize UTF-8 data", () => {
  const { window } = createMockEnv();
  const W = window.NH_WEBUI;
  const borderline = { value: "a".repeat(W.MAX_BACKUP_BYTES - 12) };
  const output = W.serializeConfigBackup(borderline);
  assert.equal(output, JSON.stringify(borderline));
  assert.equal(Buffer.byteLength(output), W.MAX_BACKUP_BYTES);
  assert.throws(() => W.serializeConfigBackup({ value: "测".repeat(1800000) }), /5 MiB/);
});

test("WebUI listener form saves only edited fields and reviews concurrent edits across renders", async () => {
  const writes = [];
  const { window, elements } = createMockEnv({ fetchImpl: async (url, init) => {
    if (init.method === "PATCH") writes.push(JSON.parse(init.body));
    return mockJSON(200, { ...window.NH_WEBUI.state.webuiCfg, ...writes.at(-1) });
  }});
  const W = window.NH_WEBUI;
  W.state.snapshot = makeBaseSnapshot();
  W.state.activeView = "settings";
  W.state.webuiCfg = { ...W.DEFAULT_WEBUI_CFG, authActive: true, authenticated: true };
  W.renderView = () => W.renderSettingsView(elements.get("viewContainer"));
  W.renderView();
  const input = elements.get("wListen");
  input.value = "127.0.0.1:40001";
  input.dispatchEvent("input");
  W.state.webuiCfg = { ...W.state.webuiCfg, autoCheckUpdates: false, listen: "127.0.0.1:40002" };
  W.renderView();
  await elements.get("btnSaveWebUI").onclick();
  assert.equal(writes.length, 0);
  assert.equal(W.state.webuiFormDraft.listen, "127.0.0.1:40001");
  await elements.get("btnSaveWebUI").onclick();
  assert.deepEqual(writes, [{ listen: "127.0.0.1:40001" }]);
  assert.equal(W.state.webuiCfg.autoCheckUpdates, false);
  assert.equal(W.state.webuiFormBase, null);
});

test("legacy CDN alias survives a map-only diff and conflicting listener fields are skipped", () => {
  const { window } = createMockEnv();
  const W = window.NH_WEBUI;
  const legacy = ["104.16.0.1"];
  const snapshot = { config: { probe: { cloudflareCustomIPs: legacy } } };
  const config = {
    probe: { cloudflareCustomIPs: legacy, cdnCustomIPs: { fastly: ["151.101.1.69"] } },
    proxy: { listen: "127.0.0.1:443", forwardListen: "127.0.0.1:443", extraPorts: [443, 8443] },
  };
  const parse = () => W.parseConfigBackup(JSON.stringify({ schemaVersion: 1, config, rules: [] }), snapshot);
  const parsed = parse();
  assert.equal(parsed.config.cloudflareCustomIPs, undefined);
  assert.deepEqual([...parsed.config.cdnCustomIPs.cloudflare], legacy);
  assert.equal(parsed.config.proxyForwardListen, undefined);
  assert.equal(parsed.config.proxyExtraPorts, undefined);
  config.probe.cdnCustomIPs.cloudflare = ["104.16.0.2"];
  config.proxy.extraPorts = [8443, 8443];
  const invalid = parse();
  assert.equal(invalid.config.cdnCustomIPs, undefined);
  assert.equal(invalid.config.cloudflareCustomIPs, undefined);
  assert.equal(invalid.config.proxyExtraPorts, undefined);
  assert.ok(invalid.summary.skipped >= 4);
});

function backupRestoreEnv({ onWrite, onWait, onRead } = {}) {
  const snapshot = makeBaseSnapshot();
  const writes = [], waits = [], reads = [];
  const { window, elements } = createMockEnv({ fetchImpl: async (path, opts) => {
    if (opts.method === "GET") {
      reads.push(path);
      return mockJSON(200, onRead?.(W, reads.length) ?? snapshot);
    }
    const request = { path, method: opts.method, body: JSON.parse(opts.body) };
    writes.push(request);
    return onWrite?.(request, W, writes.length) ?? mockJSON(200, { imported: request.body.rules?.length });
  }});
  const W = window.NH_WEBUI;
  W.state.snapshot = snapshot;
  W.state.activeView = "settings";
  const timer = window.setTimeout;
  window.setTimeout = (fn, ms) => {
    if (ms === 3900 || ms < 1000) return timer(fn, ms);
    waits.push(ms);
    onWait?.(W);
    queueMicrotask(fn);
  };
  const preview = (data) => W.parseConfigBackup(JSON.stringify({ formatVersion: 1, source: "desktop", ...data }), snapshot);
  const restore = (data) => W.restoreConfigBackup(preview(data), snapshot);
  const toast = () => elements.get("toastStack").children.at(-1);
  return { W, snapshot, writes, waits, reads, elements, preview, restore, toast };
}

const sampleRestoreRules = Array.from({ length: 41 }, (_, i) => ({
  id: `mine-${i}`, name: `Local ${i}`, group: "Custom", enabled: i % 2 === 0, domains: [`r${i}.example.com`],
}));
const sampleRestoreData = {
  coreConfig: { outboundInterface: "Ethernet 2" },
  customRules: sampleRestoreRules,
  subscriptions: [{ id: "mine", name: "Primary", url: "https://example.com/sub.yaml", enabled: true }],
  customPresets: [{ id: "restore", name: "Restored", groups: ["Custom"], ruleIds: [] }],
};
const quotaResponse = (retryAfterSec) => mockJSON(429, {
  error: { code: "RATE_LIMITED", retryable: true, details: { retryAfterSec } },
});

test("restoring more than 30 rules sends one atomic write against the preview version", async () => {
  const env = backupRestoreEnv();
  await env.restore({ customRules: sampleRestoreRules });
  assert.deepEqual(env.writes, [{
    path: "/api/v1/rules/restore", method: "POST", body: { expectedVersion: 6, rules: sampleRestoreRules },
  }]);
  assert.match(env.toast().className, /is-success/);
});

test("a rule conflict, unsupported endpoint or unconfirmed count stops import and preserves partial totals", async () => {
  for (const [reply, confirmed] of [
    [mockJSON(409, { error: { code: "VERSION_CONFLICT" } }), 0],
    [mockJSON(404, { error: { code: "NOT_FOUND" } }), 0],
    [mockJSON(200, { imported: 9 }), 9], [mockJSON(200, { imported: "41" }), 0],
    [mockJSON(200, { imported: 42 }), 0], [mockJSON(200, {}), 0],
  ]) {
    const env = backupRestoreEnv({ onWrite: ({ path }) => path.endsWith("/restore") ? reply : undefined });
    await env.restore(sampleRestoreData);
    assert.deepEqual(env.writes.map((w) => w.path), ["/api/v1/config", "/api/v1/rules/restore"]);
    assert.deepEqual(env.waits, []);
    assert.equal(env.W.loadCustomPresets().length, 0);
    assert.match(env.toast().className, /is-error/);
    const expected = env.W.t("toast.backupImported", {
      settings: 1, rules: confirmed, subs: 0, presets: 0, skipped: 43 - confirmed,
    });
    assert.ok(env.toast().children[1].textContent.startsWith(expected), env.toast().children[1].textContent);
  }
});

test("explicit quota errors retry each backup write at most twice after checking the live target", async () => {
  const live = makeBaseSnapshot();
  const env = backupRestoreEnv({
    onWrite: ({ path }, W, number) => {
      if (number % 3 !== 0) return quotaResponse(number % 3 === 1 ? 1 : 5);
      if (path.endsWith("/config")) live.configVersion++;
      if (path.endsWith("/restore")) live.rulesVersion++;
    },
    onRead: () => live,
  });
  await env.restore(sampleRestoreData);
  assert.deepEqual(env.waits, [1000, 5000, 1000, 5000, 1000, 5000]);
  assert.equal(env.reads.filter((path) => path === "/api/v1/snapshot").length, 7);
  assert.equal(env.writes.length, 9);
  for (let i = 0; i < env.writes.length; i += 3) {
    assert.deepEqual(env.writes[i], env.writes[i + 1]);
    assert.deepEqual(env.writes[i], env.writes[i + 2]);
  }
  assert.equal(env.W.loadCustomPresets()[0].id, "restore");
  const limited = backupRestoreEnv({ onWrite: ({ body }) => body.id === "secondary" ? quotaResponse(2) : undefined });
  const second = { ...sampleRestoreData.subscriptions[0], id: "secondary", name: "Secondary" };
  await limited.restore({ ...sampleRestoreData, subscriptions: [...sampleRestoreData.subscriptions, second] });
  assert.deepEqual(limited.waits, [2000, 2000]);
  assert.equal(limited.writes.filter((item) => item.body.id === "secondary").length, 3);
  assert.equal(limited.W.loadCustomPresets().length, 0);
  const message = limited.W.t("toast.backupImported", { settings: 1, rules: 41, subs: 1, presets: 0, skipped: 2 });
  assert.ok(limited.toast().children[1].textContent.startsWith(message));
});

test("backup restore never retries ambiguous failures or incomplete quota metadata", async () => {
  const valid = { code: "RATE_LIMITED", retryable: true, details: { retryAfterSec: 1 } };
  for (const reply of [
    ...[undefined, 0, -1, 1.5, "1", 6].map(quotaResponse),
    mockJSON(503, { error: valid }), mockJSON(429, { error: { ...valid, code: "OTHER" } }),
    mockJSON(429, { error: { ...valid, retryable: "true" } }),
    mockJSON(429, { error: { ...valid, retryable: false } }), null,
  ]) {
    const env = backupRestoreEnv({ onWrite: () => {
      if (!reply) throw new TypeError("connection closed after write");
      return reply;
    }});
    await env.restore(sampleRestoreData);
    assert.equal(env.writes.length, 1);
    assert.deepEqual(env.waits, []);
    assert.match(env.toast().className, /is-error/);
  }
});

test("backup preview and retry cancel on sign-in, target switches or stale versions", async () => {
  for (const change of ["login", "instance", "rulesVersion", "directory"]) {
    const env = backupRestoreEnv();
    const plan = env.preview(sampleRestoreData);
    if (change === "login") env.W.state.sessionEpoch++;
    if (change === "instance") env.snapshot.info.instanceId = "new";
    if (change === "directory") env.snapshot.info.paths = { dataDir: "/other" };
    if (change === "rulesVersion") env.snapshot.rulesVersion++;
    await env.W.restoreConfigBackup(plan, env.snapshot);
    assert.equal(env.writes.length, 0, change);
    assert.equal(env.W.loadCustomPresets().length, 0);
  }
  for (const change of ["login", "instance", "remote instance", "configVersion", "rulesVersion"]) {
    const live = makeBaseSnapshot();
    const env = backupRestoreEnv({
      onWrite: () => quotaResponse(1),
      onWait: (W) => {
        if (change === "login") W.state.sessionEpoch++;
        if (change === "instance") W.state.snapshot = makeBaseSnapshot({ info: { instanceId: "other" } });
        if (change === "remote instance") live.info.instanceId = "other";
        if (change.includes("Version")) live[change]++;
      },
      onRead: () => live,
    });
    await env.restore(change === "rulesVersion" ? { customRules: sampleRestoreRules } : sampleRestoreData);
    assert.equal(env.writes.length, 1, change);
    assert.deepEqual(env.waits, [1000]);
    assert.equal(env.W.loadCustomPresets().length, 0);
  }
  const mid = backupRestoreEnv({ onWrite: (_request, W) => {
    W.state.snapshot = makeBaseSnapshot({ info: { instanceId: "replaced" } });
  }});
  await mid.restore(sampleRestoreData);
  assert.deepEqual(mid.writes.map((item) => item.path), ["/api/v1/config"]);
});

test("backup files above 5 MiB are rejected before file.text and a login during file reading cancels preview", async () => {
  const env = backupRestoreEnv();
  const { W, elements } = env;
  W.renderSettingsView(elements.get("viewContainer"));
  let reads = 0, previews = 0;
  W.openConfirmDialog = () => { previews++; };
  const read = async () => { reads++; W.state.sessionEpoch++; return JSON.stringify({ formatVersion: 1, customRules: sampleRestoreRules }); };
  const input = elements.get("backupImportFileInput");
  await input.onchange({ target: { files: [{ size: 5 * 1024 * 1024 + 1, text: read }] } });
  assert.equal(reads, 0);
  await input.onchange({ target: { files: [{ size: 1234, text: read }] } });
  assert.equal(reads, 1);
  assert.equal(previews, 0);
  assert.equal(env.writes.length, 0);
});
