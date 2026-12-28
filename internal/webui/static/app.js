(() => {
  const I18N = window.NH_I18N;
  const W = window.NH_WEBUI;
  const {
    VALID_ACCENTS,
    state,
    $,
    t,
    isAuthenticated,
    icon,
    asArray,
    esc,
    toast,
    api,
    login,
    exchangeFragmentToken,
    logout,
    isPageDirty,
    isUserEditingForm,
    updateDirtyIndicators,
    loadWebUIConfig,
    checkForUpdates,
    loadBackups,
    loadHostsRaw,
    hydrateLogs,
    loadSnapshot,
    updateChrome,
    connectSSE,
  } = W;

  const VALID_VIEWS = ["home", "rules", "proxy", "activity", "settings"];
  const THEME_CYCLE = ["light", "dark", "auto"];

  let colorSchemeMedia = null;

  function resolveTheme(pref) {
    if (pref === "light" || pref === "dark") return pref;
    if (typeof window !== "undefined" && typeof window.matchMedia === "function") {
      try {
        return window.matchMedia("(prefers-color-scheme: dark)")?.matches ? "dark" : "light";
      } catch {}
    }
    return "light";
  }

  function applyTheme() {
    if (!["auto", "light", "dark"].includes(state.theme)) {
      state.theme = "auto";
    }
    const resolved = resolveTheme(state.theme);
    document.documentElement.setAttribute("data-theme", resolved);
    document.documentElement.setAttribute("data-theme-pref", state.theme);

    const btn = $("btnTheme");
    const iconWrap = $("themeIconWrap");
    const themeLabelKey = state.theme === "light"
      ? "settings.themeLight"
      : (state.theme === "dark" ? "settings.themeDark" : "settings.themeAuto");
    const label = t(themeLabelKey);
    if (iconWrap) {
      const iconName = state.theme === "light" ? "sun" : (state.theme === "dark" ? "moon" : "monitor");
      iconWrap.innerHTML = icon(iconName, "", 15);
    }
    if (btn) {
      btn.title = `${t("settings.theme")}: ${label}`;
      btn.setAttribute("aria-label", `${t("settings.theme")}: ${label}`);
    }
  }

  function setThemePreference(pref) {
    const next = ["auto", "light", "dark"].includes(pref) ? pref : "auto";
    state.theme = next;
    try { localStorage.setItem("nh_theme", next); } catch {}
    applyTheme();
  }

  function applyAccent() {
    if (!VALID_ACCENTS.includes(state.accent)) {
      state.accent = "blue";
    }
    document.documentElement.setAttribute("data-accent", state.accent);
  }

  function setAccentPreference(accent) {
    const next = VALID_ACCENTS.includes(accent) ? accent : "blue";
    state.accent = next;
    try { localStorage.setItem("nh_accent", next); } catch {}
    applyAccent();
  }

  function initSystemThemeListener() {
    if (typeof window === "undefined" || typeof window.matchMedia !== "function") return;
    try {
      colorSchemeMedia = window.matchMedia("(prefers-color-scheme: dark)");
      if (!colorSchemeMedia) return;
      const onChange = () => {
        if (state.theme === "auto") {
          applyTheme();
        }
      };
      if (typeof colorSchemeMedia.addEventListener === "function") {
        colorSchemeMedia.addEventListener("change", onChange);
      } else if (typeof colorSchemeMedia.addListener === "function") {
        colorSchemeMedia.addListener(onChange);
      }
    } catch {}
  }

  function closeMobileDrawer() {
    const sidebar = $("sidebar");
    const backdrop = $("sidebarBackdrop");
    const btn = $("btnMobileNav");
    if (sidebar && sidebar.classList) sidebar.classList.remove("is-open");
    if (backdrop && backdrop.classList) backdrop.classList.add("hidden");
    if (btn && typeof btn.setAttribute === "function") btn.setAttribute("aria-expanded", "false");
  }

  function toggleMobileDrawer() {
    const sidebar = $("sidebar");
    const backdrop = $("sidebarBackdrop");
    const btn = $("btnMobileNav");
    if (!sidebar || !sidebar.classList) return;
    const willOpen = !sidebar.classList.contains("is-open");
    if (willOpen) {
      sidebar.classList.add("is-open");
      if (backdrop && backdrop.classList) backdrop.classList.remove("hidden");
      if (btn && typeof btn.setAttribute === "function") btn.setAttribute("aria-expanded", "true");
    } else {
      closeMobileDrawer();
    }
  }

  function renderAuthGate(root) {
    root.innerHTML = `
      <div class="nh-center-state nh-page">
        <div class="nh-card nh-auth-card">
          <div class="nh-flex-row" style="gap:12px">
            <div class="nh-brand-mark" style="width:36px;height:36px;border-radius:10px">${icon("lock", "", 18)}</div>
            <div>
              <h1 style="font-size:16px;font-weight:600;color:var(--text)">${esc(t("auth.title"))}</h1>
              <p style="font-size:12px;color:var(--muted);margin-top:2px">NetworkHelper</p>
            </div>
          </div>
          <p style="font-size:12.5px;color:var(--text-secondary);line-height:1.55">${esc(t("auth.desc"))}</p>
          <div class="nh-stack-sm">
            <input id="authGateTokenInput" type="password" class="nh-input mono" placeholder="${esc(t("auth.placeholder"))}" autocomplete="off" aria-label="${esc(t("auth.placeholder"))}" />
            <div id="authGateErr" class="nh-alert nh-alert-danger hidden" role="alert"></div>
          </div>
          <button type="button" class="nh-btn nh-btn-primary" id="btnAuthGateSubmit" style="width:100%">
            ${icon("key", "", 14)}
            <span>${esc(t("auth.submit"))}</span>
          </button>
        </div>
      </div>
    `;

    const submitGate = async () => {
      const inp = $("authGateTokenInput");
      const errEl = $("authGateErr");
      const btn = $("btnAuthGateSubmit");
      const val = String(inp?.value || "").trim();
      if (!val) return;
      if (errEl) {
        errEl.textContent = "";
        errEl.classList.add("hidden");
      }
      if (btn) btn.disabled = true;
      try {
        const res = await login(val);
        if (res.mode === "legacy") {
          const ok = await loadSnapshot();
          if (!ok || !isAuthenticated()) {
            if (errEl) {
              errEl.textContent = t("auth.desc");
              errEl.classList.remove("hidden");
            }
            if (btn) btn.disabled = false;
            return;
          }
          await loadWebUIConfig();
        } else {
          await loadWebUIConfig();
          const ok = await loadSnapshot();
          if (!ok || !isAuthenticated()) {
            if (errEl) {
              errEl.textContent = t("auth.desc");
              errEl.classList.remove("hidden");
            }
            if (btn) btn.disabled = false;
            return;
          }
        }
        renderView();
        await connectSSE();
        if (state.webuiCfg.autoCheckUpdates !== false) {
          checkForUpdates({ silent: true });
        }
      } catch (e) {
        if (errEl) {
          errEl.textContent = e?.message || t("auth.desc");
          errEl.classList.remove("hidden");
        }
        if (btn) btn.disabled = false;
      }
    };

    if ($("btnAuthGateSubmit")) $("btnAuthGateSubmit").onclick = submitGate;
    if ($("authGateTokenInput")) {
      $("authGateTokenInput").onkeydown = (e) => {
        if (e.key === "Enter") submitGate();
      };
    }
  }

  function renderConnectingState(root) {
    root.innerHTML = `
      <div class="nh-center-state nh-page">
        <div class="nh-boot-icon">${icon("zap", "", 22)}</div>
        <h2 style="font-size:15px;font-weight:600;color:var(--text);margin-top:16px">${esc(t("common.connecting"))}</h2>
        <p style="font-size:12.5px;color:var(--muted);margin-top:4px">${esc(t("common.connectingDesc"))}</p>
        <button type="button" class="nh-btn nh-btn-secondary nh-btn-sm" id="btnBootRetry" style="margin-top:16px">
          ${icon("refresh", "", 13)}
          <span>${esc(t("common.retry"))}</span>
        </button>
      </div>
    `;
    if ($("btnBootRetry")) {
      $("btnBootRetry").onclick = async () => {
        await loadWebUIConfig();
        if (state.webuiCfg.authActive && !isAuthenticated()) {
          renderView();
          return;
        }
        await loadSnapshot();
        if (state.snapshot) {
          if (state.activeView === "home") await loadBackups();
          renderView();
          await connectSSE();
        }
      };
    }
  }

  function renderView() {
    const root = $("viewContainer");
    if (!root) return;

    if (state.webuiCfg.authActive && !isAuthenticated()) {
      renderAuthGate(root);
      return;
    }

    if (state.activeView === "settings") {
      W.renderSettingsView(root);
      return;
    }

    if (!state.snapshot) {
      renderConnectingState(root);
      return;
    }

    switch (state.activeView) {
      case "home":
        W.renderHomeView(root);
        break;
      case "rules":
        W.renderRulesPageView(root);
        break;
      case "proxy":
        W.renderProxyView(root);
        break;
      case "activity":
        W.renderActivityPageView(root);
        break;
      default:
        state.activeView = "home";
        W.renderHomeView(root);
        break;
    }
  }

  function discardPageDrafts(page) {
    if (page === "home") {
      if (!state.hostsRawStale) {
        state.hostsRawDirty = false;
        state.hostsRawDraft = null;
      } else {
        state.hostsRawDirty = false;
        state.hostsRawStale = false;
        state.hostsRawDraft = null;
      }
      state.hostsRawFeedback = null;
    } else if (page === "proxy") {
      state.proxyNetDraft = null;
      state.proxyNetError = "";
    } else if (page === "settings") {
      ["scheduler", "speedTestSchedule", "ipAutoUpdate", "probeTuning", "alerts", "advanced"].forEach((k) => {
        delete state.formDrafts[k];
      });
      state.webuiFormDirty = false;
      state.webuiFormDraft = null;
      state.webuiFormBase = null;
      state.resolversDirty = false;
      state.resolversBase = null;
      state.resolversDraft = null;
      state.resolversFallbackDraft = null;
      state.resolversError = "";
    }
    state.viewFormDirty = false;
    updateDirtyIndicators();
  }

  function updateSidebarActive(page) {
    const nav = $("navMenu");
    if (!nav || typeof nav.querySelectorAll !== "function") return;
    nav.querySelectorAll(".nh-nav-item").forEach((item) => {
      const view = item.dataset?.view || item.getAttribute?.("data-view");
      if (view === page) {
        item.classList.add("active");
        item.setAttribute("aria-current", "page");
      } else {
        item.classList.remove("active");
        item.removeAttribute("aria-current");
      }
    });
  }

  async function performNavigation(nextPage) {
    const seq = ++state.navSeq;
    if (state.navAbort) {
      state.navAbort.abort();
    }
    state.navAbort = new AbortController();
    const { signal } = state.navAbort;

    closeMobileDrawer();
    updateSidebarActive(nextPage);
    state.activeView = nextPage;

    const scrollEl = $("viewScroll");
    if (scrollEl) scrollEl.scrollTop = 0;

    if (!(nextPage === "activity" && state.activityTab === "logs") && W.closeLogSSE) {
      W.closeLogSSE();
    }

    renderView();

    if (state.webuiCfg.authActive && !isAuthenticated()) return;

    if (nextPage === "home") {
      await loadBackups(signal);
      const hostsDigestChanged = Boolean(state.snapshot?.hosts?.digest && state.hostsRaw?.digest !== state.snapshot.hosts.digest);
      if (state.homeTab === "editor" && !state.hostsRawStale && !state.hostsRawDirty && (!state.hostsRaw || hostsDigestChanged)) {
        try { await loadHostsRaw(signal); } catch {}
      }
    } else if (nextPage === "activity") {
      if (state.activityTab === "logs") {
        try {
          if (!state.logsHydrated) await hydrateLogs(signal);
          if (seq === state.navSeq && W.connectLogSSE) W.connectLogSSE();
        } catch {}
      } else if (state.activityTab === "audit") {
        try {
          state.auditList = asArray(await api("GET", `/api/v1/audit?limit=${state.auditLimit}`, undefined, { signal }));
        } catch {}
      } else if (state.activityTab === "jobs") {
        try {
          state.jobsList = asArray(await api("GET", "/api/v1/jobs", undefined, { signal }));
        } catch {}
      }
    } else if (nextPage === "settings") {
      await loadWebUIConfig(signal);
    }

    if (seq === state.navSeq && !isUserEditingForm()) {
      renderView();
    }
  }

  function navigateTo(nextPage, opts = {}) {
    if (!VALID_VIEWS.includes(nextPage)) return;
    if (nextPage === state.activeView && !opts.force) {
      closeMobileDrawer();
      return;
    }
    if (!opts.force && isPageDirty(state.activeView)) {
      const leavingPage = state.activeView;
      if (W.openConfirmDialog) {
        W.openConfirmDialog({
          title: t("common.unsavedNavTitle"),
          description: t("common.unsavedNavDesc"),
          confirmLabel: t("common.unsavedNavConfirm"),
          cancelLabel: t("common.cancel"),
          danger: true,
          onConfirm: async () => {
            discardPageDrafts(leavingPage);
            await performNavigation(nextPage);
            return true;
          },
        });
        return;
      }
      discardPageDrafts(leavingPage);
    }
    return performNavigation(nextPage);
  }

  function applyLocale() {
    document.documentElement.lang = state.lang;
    if (typeof document.querySelectorAll === "function") {
      document.querySelectorAll("[data-i18n]").forEach((el) => {
        const k = el.getAttribute("data-i18n");
        if (k) el.textContent = t(k);
      });
    }
    const nav = $("navMenu");
    if (nav && typeof nav.setAttribute === "function") {
      nav.setAttribute("aria-label", t("nav.primary"));
    }
    const modalClose = $("modalClose");
    if (modalClose && typeof modalClose.setAttribute === "function") {
      modalClose.setAttribute("aria-label", t("common.close"));
    }
    const confirmClose = $("confirmClose");
    if (confirmClose && typeof confirmClose.setAttribute === "function") {
      confirmClose.setAttribute("aria-label", t("common.close"));
    }
    applyTheme();
    updateChrome();
    renderView();
  }

  async function setLanguagePreference(lang) {
    state.lang = I18N.normalize(lang);
    try { localStorage.setItem("nh_lang", state.lang); } catch {}
    applyLocale();
    if (state.snapshot) {
      try {
        await api("PATCH", "/api/v1/config", {
          expectedVersion: state.snapshot.configVersion,
          language: state.lang,
        });
      } catch {}
    }
    if (state.activeView === "activity" && state.activityTab === "diagnostics" && state.doctorReport) {
      try {
        state.doctorReport = await api("GET", `/api/v1/doctor?lang=${encodeURIComponent(state.lang)}`);
        renderView();
      } catch {}
    }
    toast(t("toast.langUpdated"));
  }

  Object.assign(W, {
    resolveTheme,
    applyTheme,
    setThemePreference,
    applyAccent,
    setAccentPreference,
    applyLocale,
    setLanguagePreference,
    renderView,
    navigateTo,
  });

  // Wire Sidebar Navigation
  const navMenu = $("navMenu");
  if (navMenu && typeof navMenu.querySelectorAll === "function") {
    navMenu.querySelectorAll(".nh-nav-item").forEach((btn) => {
      btn.onclick = () => {
        const target = btn.dataset?.view || btn.getAttribute?.("data-view");
        if (target) navigateTo(target);
      };
    });
  }

  // Wire Mobile Drawer
  if ($("btnMobileNav")) $("btnMobileNav").onclick = toggleMobileDrawer;
  if ($("sidebarBackdrop")) $("sidebarBackdrop").onclick = closeMobileDrawer;

  // Wire Sidebar Footer Sign Out Button
  if ($("btnSidebarSignOut")) {
    $("btnSidebarSignOut").onclick = async () => {
      await logout();
    };
  }

  // Wire Sidebar Footer Theme Cycle (light -> dark -> auto -> light)
  if ($("btnTheme")) {
    $("btnTheme").onclick = () => {
      const idx = THEME_CYCLE.indexOf(state.theme);
      const next = THEME_CYCLE[(idx + 1) % THEME_CYCLE.length];
      setThemePreference(next);
      if (state.activeView === "settings" && typeof document.querySelectorAll === "function") {
        document.querySelectorAll("[data-theme-pref]").forEach((b) => {
          const pref = b.dataset?.themePref || b.getAttribute?.("data-theme-pref");
          b.setAttribute("aria-selected", pref === state.theme ? "true" : "false");
        });
      }
    };
  }

  // Wire Bottom-left Red Update Download CTA
  if ($("btnUpdateBanner")) {
    $("btnUpdateBanner").onclick = () => {
      if (W.openUpdateModal) W.openUpdateModal(state.updateInfo, "");
    };
  }

  // Wire Reconnect Strip Retry Button
  if ($("btnReconnectNow")) {
    $("btnReconnectNow").onclick = async () => {
      await connectSSE();
      await loadSnapshot(true);
    };
  }

  // Wire Modal & Confirm Dialog Close / Backdrop / Global Keydown
  if ($("modalClose")) $("modalClose").onclick = () => W.closeModal && W.closeModal();
  if ($("modalBackdrop")) {
    $("modalBackdrop").onclick = (e) => {
      if (e.target === $("modalBackdrop") && W.closeModal) W.closeModal();
    };
  }
  if ($("confirmClose")) $("confirmClose").onclick = () => W.closeConfirmDialog && W.closeConfirmDialog(true);
  if ($("confirmBackdrop")) {
    $("confirmBackdrop").onclick = (e) => {
      if (e.target === $("confirmBackdrop") && W.closeConfirmDialog) W.closeConfirmDialog(true);
    };
  }
  document.addEventListener("keydown", (e) => {
    if (W.handleGlobalModalKeydown) W.handleGlobalModalKeydown(e);
  });

  // Bootstrap Application
  (async () => {
    initSystemThemeListener();
    applyTheme();
    applyAccent();
    applyLocale();
    await exchangeFragmentToken();
    await loadWebUIConfig();
    if (state.webuiCfg.authActive && !isAuthenticated()) {
      renderView();
      return;
    }
    const ok = await loadSnapshot();
    if (!ok || (state.webuiCfg.authActive && !isAuthenticated())) {
      renderView();
      return;
    }
    await connectSSE();
    if (state.webuiCfg.autoCheckUpdates !== false) {
      checkForUpdates({ silent: true });
    }
  })();
})();
