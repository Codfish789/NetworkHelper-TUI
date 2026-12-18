(() => {
  const I18N = window.NH_I18N;
  const W = window.NH_WEBUI;
  const { state, $, t, token, asArray, esc, toast, api, loadWebUIConfig, checkForUpdates, loadBackups, loadHostsRaw, handleHostsApplyOutcome, hydrateLogs, startPreviewJob, loadSnapshot, updateChrome, connectSSE } = W;

  function applyTheme() {
    if (!["auto", "dark", "light"].includes(state.theme)) {
      state.theme = "auto";
    }
    document.documentElement.setAttribute("data-theme", state.theme);
    const btn = $("btnTheme");
    if (btn) {
      btn.title = state.theme;
    }
  }

  function renderView() {
    const root = $("viewContainer");
    if (state.activeView === "settings") {
      W.renderSettingsView(root);
      return;
    }
    if (!state.snapshot) {
      if (state.webuiCfg.authActive && !token()) {
        root.innerHTML = `
          <div class="card">
            <h3 style="margin-bottom:8px">${esc(t("auth_modal_title"))}</h3>
            <p style="margin-bottom:14px;color:var(--muted)">${esc(t("auth_required_banner"))}</p>
            <button class="btn btn-primary" id="btnSignInRecover">${esc(t("auth_submit"))}</button>
          </div>`;
        $("btnSignInRecover").onclick = W.openAuthModal;
        return;
      }
      root.innerHTML = `<div class="card">${esc(t("connecting_core"))}</div>`;
      return;
    }

    switch (state.activeView) {
      case "overview":
        W.renderOverviewView(root);
        break;
      case "rules":
        W.renderRulesView(root);
        break;
      case "subscriptions":
        W.renderSubscriptionsView(root);
        break;
      case "results":
        W.renderResultsView(root);
        break;
      case "resolvers":
        W.renderResolversView(root);
        break;
      case "proxy":
        W.renderProxyView(root);
        break;
      case "scheduler":
        W.renderSchedulerView(root);
        break;
      case "doctor":
        W.renderDoctorView(root);
        break;
      case "logs":
        W.renderLogsView(root);
        break;
    }
  }

  W.renderView = renderView;

  function applyLocale() {
    document.documentElement.lang = state.lang;
    const sel = $("langSelect");
    if (sel) sel.value = state.lang;
    document.querySelectorAll("[data-i18n]").forEach((el) => {
      const k = el.getAttribute("data-i18n");
      if (k) el.textContent = t(k);
    });
    document.querySelectorAll("[data-i18n-title]").forEach((el) => {
      const k = el.getAttribute("data-i18n-title");
      if (k) {
        const label = t(k);
        el.title = label;
        el.setAttribute("aria-label", label);
      }
    });
    updateChrome();
    renderView();
  }

  // Wire navigation & top actions
  $("navMenu").querySelectorAll(".nav-item").forEach((btn) => {
    btn.onclick = async () => {
      const seq = ++state.navSeq;
      if (state.navAbort) {
        state.navAbort.abort();
      }
      state.navAbort = new AbortController();
      const { signal } = state.navAbort;
      state.viewFormDirty = false;
      if (!state.hostsRawStale) {
        state.hostsRawDirty = false;
        state.hostsRawDraft = null;
      }
      state.formDrafts = {};
      $("navMenu").querySelectorAll(".nav-item").forEach((b) => {
        b.classList.remove("active");
        b.removeAttribute("aria-current");
      });
      btn.classList.add("active");
      btn.setAttribute("aria-current", "page");
      state.activeView = btn.dataset.view;
      renderView();
      if (state.activeView === "overview") {
        await loadBackups(signal);
        const hostsDigestChanged = Boolean(state.snapshot?.hosts?.digest && state.hostsRaw?.digest !== state.snapshot.hosts.digest);
        if (!state.hostsRawStale && !state.hostsRawDirty && (!state.hostsRaw || hostsDigestChanged)) {
          try { await loadHostsRaw(signal); } catch {}
        }
      }
      if (state.activeView === "doctor") {
        try { state.doctorReport = await api("GET", `/api/v1/doctor?lang=${encodeURIComponent(state.lang)}`, undefined, { signal }); } catch {}
        try { state.jobsList = asArray(await api("GET", "/api/v1/jobs", undefined, { signal })); } catch {}
      }
      if (state.activeView === "logs") {
        try {
          if (state.logsTab === "audit") {
            if (W.closeLogSSE) W.closeLogSSE();
            state.auditList = asArray(await api("GET", "/api/v1/audit?limit=100", undefined, { signal }));
          } else {
            if (!state.logsHydrated) await hydrateLogs(signal);
            if (W.connectLogSSE) W.connectLogSSE();
          }
        } catch {}
      } else if (W.closeLogSSE) {
        W.closeLogSSE();
      }
      if (state.activeView === "settings") {
        await loadWebUIConfig(signal);
      }
      if (seq === state.navSeq) {
        renderView();
      }
    };
  });

  $("langSelect").onchange = async (e) => {
    state.lang = I18N.normalize(e.target.value);
    localStorage.setItem("nh_lang", state.lang);
    applyLocale();
    if (state.snapshot) {
      try {
        await api("PATCH", "/api/v1/config", { expectedVersion: state.snapshot.configVersion, language: state.lang });
      } catch {}
    }
    if (state.activeView === "doctor") {
      try { state.doctorReport = await api("GET", `/api/v1/doctor?lang=${encodeURIComponent(state.lang)}`); renderView(); } catch {}
    }
    toast(t("toast_lang_updated"));
  };

  $("btnTheme").onclick = () => {
    const order = ["auto", "dark", "light"];
    state.theme = order[(order.indexOf(state.theme) + 1) % order.length];
    localStorage.setItem("nh_theme", state.theme);
    applyTheme();
  };

  if ($("btnCheckUpdate")) {
    $("btnCheckUpdate").onclick = async () => {
      try {
        const info = await checkForUpdates();
        if (W.openUpdateModal) W.openUpdateModal(info, "");
      } catch (e) {
        if (W.openUpdateModal) W.openUpdateModal(state.updateInfo, e.message);
      }
    };
  }

  $("modalClose").onclick = W.closeModal;
  $("modalBackdrop").onclick = (e) => { if (e.target === $("modalBackdrop")) W.closeModal(); };
  document.addEventListener("keydown", (e) => { if (e.key === "Escape") W.closeModal(); });

  $("btnHealth").onclick = async () => {
    try { await api("POST", "/api/v1/jobs/health", { source: "webui" }); toast(t("toast_health_started")); }
    catch (e) { toast(e.message, true); }
  };
  $("btnProbe").onclick = async () => {
    try {
      await api("POST", "/api/v1/jobs/probe", {
        source: "webui",
        fresh: Boolean($("chkFreshProbe")?.checked),
        withSpeed: Boolean($("chkSpeedProbe")?.checked),
      });
      toast(t("toast_probe_started"));
    } catch (e) { toast(e.message, true); }
  };
  $("btnPreview").onclick = async () => {
    try {
      await startPreviewJob({
        fresh: Boolean($("chkFreshProbe")?.checked),
        withSpeed: Boolean($("chkSpeedProbe")?.checked),
      });
      toast(t("toast_preview_started"));
    } catch (e) { toast(e.message, true); }
  };
  $("btnRestore").onclick = async () => {
    if (!confirm(t("restore_confirm"))) return;
    try {
      const out = await api("POST", "/api/v1/hosts/restore", { fromBackup: false });
      const handled = await handleHostsApplyOutcome(out, { action: "restore" });
      if (handled.outcome.committed) {
        await loadSnapshot(Boolean(handled.reloadError));
      }
    }
    catch (e) { toast(e.message, true); }
  };
  $("btnCancelJob").onclick = async () => {
    if (!state.snapshot?.activeJob) return;
    try { await api("POST", `/api/v1/jobs/${encodeURIComponent(state.snapshot.activeJob.jobId)}/cancel`, {}); toast(t("toast_cancel_sent")); }
    catch (e) { toast(e.message, true); }
  };

  (async () => {
    applyTheme();
    applyLocale();
    await loadWebUIConfig();
    if (state.webuiCfg.authActive && !token()) {
      W.openAuthModal();
      return;
    }
    await loadSnapshot();
    await connectSSE();
    checkForUpdates({ silent: true });
  })();
})();
