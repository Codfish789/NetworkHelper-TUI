(() => {
  const W = window.NH_WEBUI;
  const {
    LIMITS,
    state,
    $,
    t,
    icon,
    esc,
    asArray,
    fmtBytes,
    formatShortTime,
    parseStrictInt,
    extractHostname,
    normalizeRuleDomainToken,
    isValidExactDomain,
    isValidRuleDomain,
    isAuthenticated,
    addCustomPreset,
    isPassthroughMode,
    downloadFile,
    copyText,
    toast,
    api,
    login,
    loadWebUIConfig,
    handleHostsApplyOutcome,
    startDirectApply,
    ensureCaTrustedThen,
    loadSnapshot,
    connectSSE,
  } = W;

  const FOCUSABLE_SELECTOR =
    'button:not([disabled]), [href], input:not([disabled]), select:not([disabled]), textarea:not([disabled]), [tabindex]:not([tabindex="-1"])';

  const modalState = {
    mainOpen: false,
    mainDisableClose: false,
    mainPrevFocus: null,
    confirmOpen: false,
    confirmDisableClose: false,
    confirmPrevFocus: null,
    confirmOnCancel: null,
  };

  function getFocusableList(container) {
    if (!container || typeof container.querySelectorAll !== "function") return [];
    return Array.from(container.querySelectorAll(FOCUSABLE_SELECTOR));
  }

  function focusDialogInitial(dialogEl, bodyEl, mode = "body") {
    if (!dialogEl) return;
    setTimeout(() => {
      if (mode === "container") {
        if (typeof dialogEl.focus === "function") dialogEl.focus();
        return;
      }
      const list = getFocusableList(bodyEl);
      if (list.length > 0 && typeof list[0].focus === "function") {
        list[0].focus();
      } else if (typeof dialogEl.focus === "function") {
        dialogEl.focus();
      }
    }, 20);
  }

  function trapTabKey(e, container) {
    if (e.key !== "Tab" || !container) return;
    const list = getFocusableList(container);
    if (list.length === 0) {
      e.preventDefault();
      if (typeof container.focus === "function") container.focus();
      return;
    }
    const first = list[0];
    const last = list[list.length - 1];
    const active = document.activeElement;
    if (!active || (typeof container.contains === "function" && !container.contains(active)) || active === container) {
      e.preventDefault();
      const target = e.shiftKey ? last : first;
      if (typeof target.focus === "function") target.focus();
      return;
    }
    if (e.shiftKey && active === first) {
      e.preventDefault();
      if (typeof last.focus === "function") last.focus();
    } else if (!e.shiftKey && active === last) {
      e.preventDefault();
      if (typeof first.focus === "function") first.focus();
    }
  }

  function handleGlobalModalKeydown(e) {
    if (modalState.confirmOpen) {
      if (e.key === "Escape") {
        e.preventDefault();
        if (!modalState.confirmDisableClose) closeConfirmDialog(true);
        return;
      }
      trapTabKey(e, $("confirmDialog"));
      return;
    }
    if (modalState.mainOpen) {
      if (e.key === "Escape") {
        e.preventDefault();
        if (!modalState.mainDisableClose) closeModal();
        return;
      }
      trapTabKey(e, $("modalDialog"));
    }
  }

  function setModalSize(size) {
    const dlg = $("modalDialog");
    if (!dlg || !dlg.classList) return;
    dlg.classList.remove("nh-modal-sm", "nh-modal-lg");
    if (size === "sm") dlg.classList.add("nh-modal-sm");
    if (size === "lg") dlg.classList.add("nh-modal-lg");
  }

  function setModalHeader(title, description = "") {
    const titleEl = $("modalTitle");
    const descEl = $("modalDesc");
    const dlg = $("modalDialog");
    if (titleEl) titleEl.textContent = title || "";
    if (descEl) {
      if (description) {
        descEl.textContent = description;
        descEl.classList.remove("hidden");
        if (dlg && typeof dlg.setAttribute === "function") {
          dlg.setAttribute("aria-describedby", "modalDesc");
        }
      } else {
        descEl.textContent = "";
        descEl.classList.add("hidden");
        if (dlg && typeof dlg.removeAttribute === "function") {
          dlg.removeAttribute("aria-describedby");
        }
      }
    }
  }

  function showMainModal(opts = {}) {
    modalState.mainPrevFocus = document.activeElement || null;
    modalState.mainOpen = true;
    modalState.mainDisableClose = Boolean(opts.disableClose);
    setModalSize(opts.size || "md");
    const closeBtn = $("modalClose");
    if (closeBtn) {
      closeBtn.disabled = modalState.mainDisableClose;
      closeBtn.setAttribute("aria-label", t("common.close"));
    }
    const backdrop = $("modalBackdrop");
    if (backdrop) backdrop.classList.remove("hidden");
    focusDialogInitial($("modalDialog"), $("modalBody"), opts.initialFocus || "body");
  }

  function closeModal(force = false) {
    if (!force && modalState.mainDisableClose) return;
    modalState.mainOpen = false;
    modalState.mainDisableClose = false;
    const backdrop = $("modalBackdrop");
    if (backdrop) backdrop.classList.add("hidden");
    const prev = modalState.mainPrevFocus;
    modalState.mainPrevFocus = null;
    if (!modalState.confirmOpen && prev && typeof prev.focus === "function") {
      try { prev.focus(); } catch {}
    }
  }

  function closeConfirmDialog(cancelled = false) {
    if (modalState.confirmDisableClose) return;
    modalState.confirmOpen = false;
    const backdrop = $("confirmBackdrop");
    if (backdrop) backdrop.classList.add("hidden");
    const cb = modalState.confirmOnCancel;
    modalState.confirmOnCancel = null;
    if (cancelled && typeof cb === "function") {
      cb();
    }
    const prev = modalState.confirmPrevFocus;
    modalState.confirmPrevFocus = null;
    if (prev && typeof prev.focus === "function") {
      try { prev.focus(); } catch {}
    }
  }

  function openConfirmDialog({
    title,
    description,
    confirmLabel,
    cancelLabel,
    danger = false,
    bodyHtml = "",
    onConfirm,
    onCancel,
  }) {
    modalState.confirmPrevFocus = document.activeElement || null;
    modalState.confirmOpen = true;
    modalState.confirmDisableClose = false;
    modalState.confirmOnCancel = onCancel || null;

    if ($("confirmTitle")) $("confirmTitle").textContent = title || "";
    if ($("confirmDesc")) $("confirmDesc").textContent = description || "";
    const extraEl = $("confirmExtra");
    if (extraEl) {
      if (bodyHtml) {
        extraEl.innerHTML = bodyHtml;
        extraEl.classList.remove("hidden");
      } else {
        extraEl.innerHTML = "";
        extraEl.classList.add("hidden");
      }
    }
    const closeBtn = $("confirmClose");
    if (closeBtn) {
      closeBtn.disabled = false;
      closeBtn.setAttribute("aria-label", t("common.close"));
    }

    const confirmCls = danger ? "nh-btn nh-btn-danger-solid nh-btn-sm" : "nh-btn nh-btn-primary nh-btn-sm";
    $("confirmFoot").innerHTML = `
      <button type="button" class="nh-btn nh-btn-ghost nh-btn-sm" id="btnConfirmCancel">${esc(cancelLabel || t("common.cancel"))}</button>
      <button type="button" class="${confirmCls}" id="btnConfirmOk">${esc(confirmLabel || t("common.save"))}</button>
    `;
    $("confirmBackdrop").classList.remove("hidden");

    $("btnConfirmCancel").onclick = () => closeConfirmDialog(true);
    $("btnConfirmOk").onclick = async () => {
      const okBtn = $("btnConfirmOk");
      const cancelBtn = $("btnConfirmCancel");
      modalState.confirmDisableClose = true;
      if (okBtn) okBtn.disabled = true;
      if (cancelBtn) cancelBtn.disabled = true;
      if (closeBtn) closeBtn.disabled = true;
      try {
        const res = onConfirm ? await onConfirm() : true;
        modalState.confirmDisableClose = false;
        if (res !== false) {
          closeConfirmDialog(false);
        } else {
          if (okBtn) okBtn.disabled = false;
          if (cancelBtn) cancelBtn.disabled = false;
          if (closeBtn) closeBtn.disabled = false;
        }
      } catch (e) {
        modalState.confirmDisableClose = false;
        if (okBtn) okBtn.disabled = false;
        if (cancelBtn) cancelBtn.disabled = false;
        if (closeBtn) closeBtn.disabled = false;
        toast(t("toast.actionFailed", { error: e.message }), true);
      }
    };

    focusDialogInitial($("confirmDialog"), $("confirmDialog"), "container");
  }

  function openAuthModal() {
    setModalHeader(t("auth.title"), t("auth.desc"));
    $("modalBody").innerHTML = `
      <div class="nh-stack-sm">
        <input id="authTokenInput" type="password" class="nh-input mono" style="width:100%" placeholder="${esc(t("auth.placeholder"))}" />
        <div id="authModalErr" class="nh-alert nh-alert-danger hidden" role="alert"></div>
      </div>
    `;
    $("modalFoot").innerHTML = `
      <button type="button" class="nh-btn nh-btn-ghost nh-btn-sm" id="btnAuthCancel">${esc(t("common.close"))}</button>
      <button type="button" class="nh-btn nh-btn-primary nh-btn-sm" id="btnAuthSubmit">${esc(t("auth.submit"))}</button>
    `;
    showMainModal({ size: "sm" });
    $("btnAuthCancel").onclick = () => closeModal();
    const submit = async () => {
      const val = ($("authTokenInput")?.value || "").trim();
      const errEl = $("authModalErr");
      const btn = $("btnAuthSubmit");
      if (!val || btn?.disabled) return;
      if (errEl) {
        errEl.textContent = "";
        errEl.classList.add("hidden");
      }
      if (btn) btn.disabled = true;
      try {
        const res = await login(val);
        closeModal();
        if (res.mode === "legacy") {
          const ok = await loadSnapshot();
          if (!ok || !isAuthenticated()) return;
          await loadWebUIConfig();
        } else {
          await loadWebUIConfig();
          const ok = await loadSnapshot();
          if (!ok || !isAuthenticated()) return;
        }
        if (W.renderView) W.renderView();
        await connectSSE();
        if (state.webuiCfg.autoCheckUpdates !== false && W.checkForUpdates) {
          W.checkForUpdates({ silent: true });
        }
      } catch (e) {
        if (errEl) {
          errEl.textContent = e?.message || t("auth.desc");
          errEl.classList.remove("hidden");
        }
        if (btn) btn.disabled = false;
      }
    };
    $("btnAuthSubmit").onclick = submit;
    $("authTokenInput").onkeydown = (e) => { if (e.key === "Enter") submit(); };
  }

  function openSavePresetModal() {
    const presetTarget = W.customPresetsKey();
    const sessionEpoch = state.sessionEpoch;
    const rules = asArray(state.snapshot?.rules);
    const enabledRules = rules.filter((r) => r.enabled);
    const groupTotals = new Map();
    for (const r of rules) {
      const g = r.group || "Custom";
      const st = groupTotals.get(g) || { total: 0, enabled: 0 };
      st.total++;
      if (r.enabled) st.enabled++;
      groupTotals.set(g, st);
    }
    const fullGroups = [];
    for (const [g, st] of groupTotals.entries()) {
      if (st.total > 0 && st.enabled === st.total) fullGroups.push(g);
    }

    setModalHeader(t("rules.savePresetTitle"), t("rules.savePresetDesc", { count: enabledRules.length }));
    $("modalBody").innerHTML = `
      <div class="nh-stack-sm">
        <div id="presetModalError" class="nh-alert nh-alert-danger hidden" role="alert"></div>
        <label class="nh-field">
          <span class="nh-field-label">${esc(t("rules.presetNameLabel"))}</span>
          <input id="presetNameInput" class="nh-input" placeholder="${esc(t("rules.presetNamePlaceholder"))}" />
        </label>
      </div>
    `;
    $("modalFoot").innerHTML = `
      <button type="button" class="nh-btn nh-btn-ghost nh-btn-sm" id="btnPresetModalCancel">${esc(t("common.cancel"))}</button>
      <button type="button" class="nh-btn nh-btn-primary nh-btn-sm" id="btnPresetModalSave">${esc(t("common.save"))}</button>
    `;
    showMainModal({ size: "sm" });
    $("btnPresetModalCancel").onclick = () => closeModal();
    const save = () => {
      const errBox = $("presetModalError");
      const name = String($("presetNameInput")?.value || "").trim();
      try {
        if (presetTarget !== W.customPresetsKey() || sessionEpoch !== state.sessionEpoch) throw new Error(t("settings.draftExpired"));
        addCustomPreset({
          name,
          ruleIds: enabledRules.filter((r) => !fullGroups.includes(r.group || "Custom")).map((r) => r.id),
          groups: fullGroups,
        });
        closeModal(true);
        toast(t("toast.presetSaved"));
        if (W.renderView) W.renderView();
      } catch (e) {
        if (errBox) {
          errBox.textContent = e.message;
          errBox.classList.remove("hidden");
        }
      }
    };
    $("btnPresetModalSave").onclick = save;
    if ($("presetNameInput")) {
      $("presetNameInput").onkeydown = (e) => { if (e.key === "Enter") save(); };
    }
  }

  function openBackupPreviewModal(doc) {
    if (!doc) return;
    const desc = `${doc.id || ""} · ${formatShortTime(doc.createdAt)} · ${fmtBytes(doc.sizeBytes || 0)}`;
    setModalHeader(t("home.backupPreviewTitle"), desc);
    $("modalBody").innerHTML = `<pre class="nh-pre-box">${esc(doc.content || "")}</pre>`;
    $("modalFoot").innerHTML = `
      <button type="button" class="nh-btn nh-btn-ghost nh-btn-sm" id="btnBackupCopy">${icon("copy", "", 13)}${esc(t("common.copy"))}</button>
      <button type="button" class="nh-btn nh-btn-secondary nh-btn-sm" id="btnBackupSave">${icon("download", "", 13)}${esc(t("common.saveFile"))}</button>
      <button type="button" class="nh-btn nh-btn-primary nh-btn-sm" id="btnBackupClose">${esc(t("common.close"))}</button>
    `;
    showMainModal({ size: "lg", initialFocus: "container" });
    $("btnBackupCopy").onclick = () => copyText(doc.content || "", t("common.copied"));
    $("btnBackupSave").onclick = () => {
      const safeName = `${String(doc.id || "backup").replace(/[^a-zA-Z0-9._-]/g, "_")}.hosts`;
      downloadFile(safeName, doc.content || "", "text/plain;charset=utf-8");
    };
    $("btnBackupClose").onclick = () => closeModal();
  }

  function parseTokenList(raw) {
    return String(raw || "").split(/[\n,]+/).map((s) => s.trim()).filter(Boolean);
  }

  // A regex owns the rest of its line. This preserves every literal comma,
  // RE2 repetition and character class without parsing the grammar in JS.
  function domainTokens(raw) {
    return String(raw || "").split(/\r?\n/).flatMap((line) => {
      const firstRegex = line.search(/(?:^|,)\s*re:/i);
      const plain = firstRegex < 0 ? line : line.slice(0, firstRegex);
      const items = plain.split(",");
      if (firstRegex >= 0) items.push(line.slice(firstRegex).replace(/^,/, ""));
      return items;
    });
  }

  function normalizeDomainTokenList(raw) {
    const out = [];
    const seen = new Set();
    for (const tok of domainTokens(raw)) {
      const norm = normalizeRuleDomainToken(tok);
      if (norm && !seen.has(norm)) {
        seen.add(norm);
        out.push(norm);
      }
    }
    return out;
  }

  function editableRuleValues(rule) {
    if (!rule) return null;
    return {
      name: rule.name || "", group: rule.group || "Custom",
      domains: asArray(rule.domains), staticIPs: asArray(rule.staticIPs),
      resolveDomains: asArray(rule.resolveDomains), probeUrl: rule.probeUrl || "",
      port: rule.port || 0, forceCloudflare: Boolean(rule.forceCloudflare),
      mode: rule.mode || "", sniMode: rule.sniMode || "", cdnProvider: rule.cdnProvider || "",
      preferFamily: rule.preferFamily || "", customSni: rule.customSni || "",
      excludeDomains: asArray(rule.excludeDomains), note: rule.note || "",
      tlsCheck: rule.tlsCheck ?? null,
    };
  }

  function openRuleEditorModal(initialRule = null) {
    const draft = {
      baseVersion: state.snapshot?.rulesVersion,
      baseValues: W.cloneValues(editableRuleValues(initialRule)),
      instanceId: state.snapshot?.info?.instanceId,
    };
    const isEdit = Boolean(initialRule);
    let showAdv = Boolean(
      initialRule && (
        initialRule.port ||
        initialRule.probeUrl ||
        asArray(initialRule.resolveDomains).length > 0 ||
        initialRule.note ||
        initialRule.forceCloudflare ||
        initialRule.tlsCheck != null ||
        initialRule.mode ||
        initialRule.sniMode ||
        initialRule.cdnProvider ||
        initialRule.preferFamily ||
        initialRule.customSni ||
        asArray(initialRule.excludeDomains).length > 0
      )
    );
    let forceCF = Boolean(initialRule?.forceCloudflare);
    const initMode = String(initialRule?.mode || "").trim();
    const initSniMode = String(initialRule?.sniMode || "").trim();
    const initCdnProvider = String(initialRule?.cdnProvider || "").trim();
    const initPreferFamily = String(initialRule?.preferFamily || "").trim();
    const groupSuggestions = Array.from(new Set([
      "Custom",
      ...asArray(state.snapshot?.rules).map((r) => String(r.group || "").trim()).filter(Boolean),
    ])).sort((a, b) => a.localeCompare(b));
    const builtinProviderOpts = W.DEFAULT_CDN_PROVIDERS;
    const seenProvIds = new Set(builtinProviderOpts.map((p) => p.id));
    const customProviderOpts = [];
    const cfgCdnMap = state.snapshot?.config?.probe?.cdnCustomIPs || {};
    for (const id of Object.keys(cfgCdnMap).sort()) {
      const clean = String(id || "").trim().toLowerCase();
      if (clean && !seenProvIds.has(clean)) {
        seenProvIds.add(clean);
        customProviderOpts.push({ id: clean, name: clean });
      }
    }
    if (initCdnProvider && !seenProvIds.has(initCdnProvider)) {
      customProviderOpts.push({ id: initCdnProvider, name: initCdnProvider });
    }
    const allProviderOpts = [...builtinProviderOpts, ...customProviderOpts];

    setModalHeader(isEdit ? t("rules.editorTitleEdit") : t("rules.editorTitleNew"));
    $("modalBody").innerHTML = `
      <div class="nh-stack-sm">
        <div id="ruleModalError" class="nh-alert nh-alert-danger hidden" role="alert"></div>
        <div class="nh-grid-2" style="gap:10px">
          <label class="nh-field">
            <span class="nh-field-label">${esc(t("rules.fieldId"))}</span>
            <input id="rmId" class="nh-input mono" value="${esc(initialRule?.id || "")}" placeholder="my-service" ${isEdit ? "disabled" : ""} />
          </label>
          <label class="nh-field">
            <span class="nh-field-label">${esc(t("rules.fieldGroup"))}</span>
            <input id="rmGroup" list="rmGroupList" class="nh-input" value="${esc(initialRule?.group || "Custom")}" placeholder="Custom" />
            <datalist id="rmGroupList">
              ${groupSuggestions.map((g) => `<option value="${esc(g)}"></option>`).join("")}
            </datalist>
          </label>
        </div>
        <label class="nh-field">
          <span class="nh-field-label">${esc(t("rules.fieldName"))}</span>
          <input id="rmName" class="nh-input" value="${esc(initialRule?.name || "")}" placeholder="My Service" />
        </label>
        <label class="nh-field">
          <span class="nh-field-label">${esc(t("rules.fieldDomains"))}</span>
          <textarea id="rmDomains" class="nh-textarea mono" rows="3" placeholder="example.com&#10;*.example.com">${esc(asArray(initialRule?.domains).join("\n"))}</textarea>
          <span style="font-size:11px;color:var(--muted)">${esc(t("rules.fieldDomainsHint"))}</span>
        </label>
        <label class="nh-field">
          <span class="nh-field-label">${esc(t("rules.fieldStaticIps"))}</span>
          <input id="rmStaticIps" class="nh-input mono" value="${esc(asArray(initialRule?.staticIPs).join(", "))}" placeholder="104.16.132.229" />
        </label>
        <div style="padding-top:4px">
          <button type="button" class="nh-inline-disclosure" id="rmAdvToggle" aria-expanded="${showAdv ? "true" : "false"}">
            <span id="rmAdvChevron">${icon(showAdv ? "chevronDown" : "chevronRight", "", 14)}</span>
            <span>${esc(t("rules.advancedToggle"))}</span>
          </button>
          <div id="rmAdvPanel" class="nh-stack-sm ${showAdv ? "" : "hidden"}" style="margin-top:10px;padding-top:10px;border-top:1px solid var(--divider)">
            <label class="nh-field">
              <span class="nh-field-label">${esc(t("rules.fieldTlsCheck"))}</span>
              <select id="rmTlsCheck" class="nh-select">
                <option value="">${esc(t("rules.optionInherit"))}</option>
                <option value="true">${esc(t("rules.tlsOn"))}</option>
                <option value="false">${esc(t("common.off"))}</option>
              </select>
            </label>
            <div class="nh-grid-2" style="gap:10px">
              <label class="nh-field">
                <span class="nh-field-label">${esc(t("rules.fieldMode"))}</span>
                <select id="rmMode" class="nh-select">
                  <option value="" ${initMode === "" ? "selected" : ""}>${esc(t("rules.optionInherit"))}</option>
                  <option value="hosts_optimize" ${initMode === "hosts_optimize" ? "selected" : ""}>${esc(t("home.modeHosts"))}</option>
                  <option value="sni_guard" ${initMode === "sni_guard" ? "selected" : ""}>${esc(t("home.modeSni"))}</option>
                  <option value="combined" ${initMode === "combined" ? "selected" : ""}>${esc(t("home.modeBoth"))}</option>
                </select>
              </label>
              <label class="nh-field">
                <span class="nh-field-label">${esc(t("rules.fieldSniMode"))}</span>
                <select id="rmSniMode" class="nh-select">
                  <option value="" ${initSniMode === "" ? "selected" : ""}>${esc(t("rules.optionInherit"))}</option>
                  <option value="auto" ${initSniMode === "auto" ? "selected" : ""}>${esc(t("proxy.strategyAuto"))}</option>
                  <option value="real" ${initSniMode === "real" ? "selected" : ""}>${esc(t("proxy.strategyReal"))}</option>
                  <option value="random" ${initSniMode === "random" ? "selected" : ""}>${esc(t("proxy.strategyRandom"))}</option>
                  <option value="empty" ${initSniMode === "empty" ? "selected" : ""}>${esc(t("proxy.strategyEmpty"))}</option>
                  <option value="fragment" ${initSniMode === "fragment" ? "selected" : ""}>${esc(t("proxy.strategyFragment"))}</option>
                  <option value="passthrough" ${initSniMode === "passthrough" ? "selected" : ""}>${esc(t("proxy.strategyPassthrough"))}</option>
                  <option value="ech" ${initSniMode === "ech" ? "selected" : ""}>${esc(t("proxy.strategyEch"))}</option>
                </select>
              </label>
            </div>
            <div class="nh-grid-2" style="gap:10px">
              <label class="nh-field">
                <span class="nh-field-label">${esc(t("rules.fieldCdnProvider"))}</span>
                <select id="rmCdnProvider" class="nh-select">
                  <option value="" ${initCdnProvider === "" ? "selected" : ""}>${esc(t("rules.optionAuto"))}</option>
                  ${allProviderOpts.map((p) => `<option value="${esc(p.id)}" ${initCdnProvider === p.id ? "selected" : ""}>${esc(p.name)}</option>`).join("")}
                </select>
              </label>
              <label class="nh-field">
                <span class="nh-field-label">${esc(t("rules.fieldPreferFamily"))}</span>
                <select id="rmPreferFamily" class="nh-select">
                  <option value="" ${initPreferFamily === "" ? "selected" : ""}>${esc(t("rules.optionInherit"))}</option>
                  <option value="dual" ${initPreferFamily === "dual" ? "selected" : ""}>${esc(t("settings.familyDual"))}</option>
                  <option value="ipv4" ${initPreferFamily === "ipv4" ? "selected" : ""}>${esc(t("settings.familyIpv4"))}</option>
                  <option value="ipv6" ${initPreferFamily === "ipv6" ? "selected" : ""}>${esc(t("settings.familyIpv6"))}</option>
                  <option value="ipv4_only" ${initPreferFamily === "ipv4_only" ? "selected" : ""}>${esc(t("settings.familyIpv4Only"))}</option>
                  <option value="ipv6_only" ${initPreferFamily === "ipv6_only" ? "selected" : ""}>${esc(t("settings.familyIpv6Only"))}</option>
                </select>
              </label>
            </div>
            <div class="nh-grid-2" style="gap:10px">
              <label class="nh-field">
                <span class="nh-field-label">${esc(t("rules.fieldPort"))}</span>
                <input id="rmPort" class="nh-input tabular-nums" inputmode="numeric" value="${esc(initialRule?.port ? String(initialRule.port) : "")}" placeholder="443" />
              </label>
              <label class="nh-field">
                <span class="nh-field-label">${esc(t("rules.fieldCustomSni"))}</span>
                <input id="rmCustomSni" class="nh-input mono" value="${esc(initialRule?.customSni || "")}" placeholder="cdn.example.com" />
              </label>
            </div>
            <label class="nh-field">
              <span class="nh-field-label">${esc(t("rules.fieldProbeUrl"))}</span>
              <input id="rmProbeUrl" class="nh-input" value="${esc(initialRule?.probeUrl || "")}" placeholder="https://example.com/" />
            </label>
            <label class="nh-field">
              <span class="nh-field-label">${esc(t("rules.fieldResolveDomains"))}</span>
              <input id="rmResolveDomains" class="nh-input mono" value="${esc(asArray(initialRule?.resolveDomains).join(", "))}" placeholder="edge.example.com" />
            </label>
            <label class="nh-field">
              <span class="nh-field-label">${esc(t("rules.fieldExcludeDomains"))}</span>
              <textarea id="rmExcludeDomains" class="nh-textarea mono" rows="2" placeholder="status.example.com">${esc(asArray(initialRule?.excludeDomains).join("\n"))}</textarea>
            </label>
            <label class="nh-field">
              <span class="nh-field-label">${esc(t("rules.fieldNote"))}</span>
              <input id="rmNote" class="nh-input" value="${esc(initialRule?.note || "")}" />
            </label>
            <div class="nh-flex-between" style="padding-top:2px">
              <span style="font-size:12.5px">${esc(t("rules.fieldForceCloudflare"))}</span>
              <button type="button" role="switch" id="rmForceCF" class="nh-switch" aria-checked="${forceCF ? "true" : "false"}" aria-label="${esc(t("rules.fieldForceCloudflare"))}">
                <span class="nh-switch-thumb"></span>
              </button>
            </div>
          </div>
        </div>
      </div>
    `;
    $("modalFoot").innerHTML = `
      <button type="button" class="nh-btn nh-btn-ghost nh-btn-sm" id="btnRuleModalCancel">${esc(t("common.cancel"))}</button>
      <button type="button" class="nh-btn nh-btn-primary nh-btn-sm" id="btnRuleModalSave">${esc(t("common.save"))}</button>
    `;
    showMainModal({ size: "md" });

    $("rmTlsCheck").value = initialRule?.tlsCheck == null ? "" : String(initialRule.tlsCheck);
    if ($("rmDomains")) {
      $("rmDomains").onblur = () => {
        const cleaned = normalizeDomainTokenList($("rmDomains").value || "");
        if (cleaned.length > 0 && /https?:\/\//i.test($("rmDomains").value || "")) {
          $("rmDomains").value = cleaned.join("\n");
        }
      };
    }
    if ($("rmExcludeDomains")) {
      $("rmExcludeDomains").onblur = () => {
        const cleaned = normalizeDomainTokenList($("rmExcludeDomains").value || "");
        if (cleaned.length > 0 && /https?:\/\//i.test($("rmExcludeDomains").value || "")) {
          $("rmExcludeDomains").value = cleaned.join("\n");
        }
      };
    }
    if ($("rmCustomSni")) {
      $("rmCustomSni").onblur = () => {
        const raw = $("rmCustomSni").value || "";
        if (/https?:\/\//i.test(raw)) {
          $("rmCustomSni").value = extractHostname(raw);
        }
      };
    }

    $("rmAdvToggle").onclick = () => {
      showAdv = !showAdv;
      $("rmAdvToggle").setAttribute("aria-expanded", showAdv ? "true" : "false");
      $("rmAdvChevron").innerHTML = icon(showAdv ? "chevronDown" : "chevronRight", "", 14);
      if (showAdv) $("rmAdvPanel").classList.remove("hidden");
      else $("rmAdvPanel").classList.add("hidden");
    };
    $("rmForceCF").onclick = () => {
      forceCF = !forceCF;
      $("rmForceCF").setAttribute("aria-checked", forceCF ? "true" : "false");
    };
    $("btnRuleModalCancel").onclick = () => closeModal();
    $("btnRuleModalSave").onclick = async () => {
      const errBox = $("ruleModalError");
      const showErr = (m) => {
        if (errBox) {
          errBox.textContent = m;
          errBox.classList.remove("hidden");
        }
      };
      const cleanId = ($("rmId")?.value || "").trim();
      const cleanName = ($("rmName")?.value || "").trim();
      const cleanGroup = ($("rmGroup")?.value || "").trim() || "Custom";
      const cleanDomains = normalizeDomainTokenList($("rmDomains")?.value || "");
      if (!cleanId || !cleanName || cleanDomains.length === 0) {
        showErr(t("rules.invalidRequired"));
        return;
      }
      if (cleanGroup === "*") {
        showErr(t("rules.reservedGroup"));
        return;
      }
      if (!isEdit && asArray(state.snapshot?.rules).some((r) => r.id === cleanId)) {
        showErr(t("rules.duplicateId"));
        return;
      }
      for (const dom of cleanDomains) {
        if (!isValidRuleDomain(dom)) {
          showErr(t("rules.invalidDomain", { domain: dom }));
          return;
        }
      }
      const cleanExcludeDomains = normalizeDomainTokenList($("rmExcludeDomains")?.value || "");
      for (const dom of cleanExcludeDomains) {
        if (!isValidRuleDomain(dom)) {
          showErr(t("rules.invalidDomain", { domain: dom }));
          return;
        }
      }
      const rawCustomSni = ($("rmCustomSni")?.value || "").trim();
      const cleanCustomSni = rawCustomSni ? extractHostname(rawCustomSni) : "";
      if (cleanCustomSni && !isValidExactDomain(cleanCustomSni)) {
        showErr(t("rules.invalidCustomSni", { domain: cleanCustomSni }));
        return;
      }
      const rawPort = ($("rmPort")?.value || "").trim();
      let parsedPort = 0;
      if (rawPort) {
        const n = parseStrictInt(rawPort);
        if (n === null || n < 1 || n > 65535) {
          showErr(t("rules.invalidPort"));
          return;
        }
        parsedPort = n;
      }
      const payload = {
        name: cleanName,
        group: cleanGroup,
        domains: cleanDomains,
        staticIPs: parseTokenList($("rmStaticIps")?.value || ""),
        resolveDomains: normalizeDomainTokenList($("rmResolveDomains")?.value || ""),
        probeUrl: ($("rmProbeUrl")?.value || "").trim(),
        port: parsedPort,
        forceCloudflare: forceCF,
        mode: ($("rmMode")?.value || "").trim(),
        sniMode: ($("rmSniMode")?.value || "").trim(),
        cdnProvider: ($("rmCdnProvider")?.value || "").trim(),
        preferFamily: ($("rmPreferFamily")?.value || "").trim(),
        customSni: cleanCustomSni,
        excludeDomains: cleanExcludeDomains,
        note: ($("rmNote")?.value || "").trim(),
        tlsCheck: $("rmTlsCheck").value === "" ? null : $("rmTlsCheck").value === "true",
      };
      const saveBtn = $("btnRuleModalSave");
      if (saveBtn) saveBtn.disabled = true;
      modalState.mainDisableClose = true;
      try {
        if (isEdit) {
          await W.patchDraft(`/api/v1/rules/${encodeURIComponent(cleanId)}`, draft, payload,
            (snap) => snap?.rulesVersion,
            (snap) => editableRuleValues(asArray(snap?.rules).find((r) => r.id === cleanId)),
            (patch) => {
              if (patch.tlsCheck === null) {
                delete patch.tlsCheck;
                patch.clearTlsCheck = true;
              }
              return patch;
            });
        } else {
          if (payload.tlsCheck === null) delete payload.tlsCheck;
          await api("POST", "/api/v1/rules", { id: cleanId, enabled: true, ...payload });
        }
        modalState.mainDisableClose = false;
        closeModal(true);
        toast(t("toast.ruleSaved"));
        await loadSnapshot();
      } catch (e) {
        modalState.mainDisableClose = false;
        if (saveBtn) saveBtn.disabled = false;
        showErr(e.message);
      }
    };
  }

  function openImportRulesModal() {
    let mode = "paste";
    let showVerify = false;
    let allowOverwrite = false;

    setModalHeader(t("rules.importTitle"));
    $("modalBody").innerHTML = `
      <div class="nh-stack-sm">
        <div id="impError" class="nh-alert nh-alert-danger hidden" role="alert"></div>
        <div class="nh-segmented is-full" role="tablist" aria-label="${esc(t("rules.importTitle"))}">
          <button type="button" class="nh-seg-btn" role="tab" id="impTabPaste" aria-selected="true">${esc(t("rules.importModePaste"))}</button>
          <button type="button" class="nh-seg-btn" role="tab" id="impTabUrl" aria-selected="false">${esc(t("rules.importModeUrl"))}</button>
        </div>

        <div id="impPasteBox" class="nh-stack-sm">
          <div class="nh-flex-between">
            <input id="impFileInput" type="file" accept=".yaml,.yml,.json,.txt,.list,.hosts,.conf" class="hidden" />
            <button type="button" class="nh-btn nh-btn-secondary nh-btn-sm" id="btnImpChooseFile">${icon("upload", "", 13)}${esc(t("rules.importChooseFile"))}</button>
            <span id="impFileName" class="mono truncate" style="font-size:11.5px;color:var(--text-secondary)"></span>
          </div>
          <textarea id="impYaml" class="nh-textarea mono" rows="6" placeholder="${esc(t("rules.importPlaceholder"))}"></textarea>
          <span id="impFormatsHint" style="font-size:11px;color:var(--muted)">${esc(t("rules.importFormatsHint"))}</span>
        </div>

        <div id="impUrlBox" class="hidden">
          <input id="impUrl" class="nh-input mono" style="width:100%" placeholder="${esc(t("rules.importUrlPlaceholder"))}" />
        </div>

        <div style="padding-top:4px">
          <button type="button" class="nh-inline-disclosure" id="impVerifyToggle" aria-expanded="false">
            <span id="impVerifyChevron">${icon("chevronRight", "", 14)}</span>
            <span>${esc(t("rules.importVerifyToggle"))}</span>
          </button>
          <div id="impVerifyPanel" class="nh-stack-sm hidden" style="margin-top:10px;padding-top:10px;border-top:1px solid var(--divider)">
            <label class="nh-field">
              <span class="nh-field-label">${esc(t("rules.fieldSha256"))}</span>
              <input id="impSha256" class="nh-input mono" placeholder="64-hex SHA-256" />
            </label>
            <label class="nh-field">
              <span class="nh-field-label">${esc(t("rules.fieldEd25519Key"))}</span>
              <input id="impEd25519Pub" class="nh-input mono" placeholder="hex / base64" />
            </label>
            <label class="nh-field">
              <span class="nh-field-label">${esc(t("rules.fieldSignature"))}</span>
              <input id="impEd25519Sig" class="nh-input mono" placeholder="hex / base64" />
            </label>
            <div class="nh-flex-between">
              <span style="font-size:12.5px">${esc(t("rules.fieldAllowOverwrite"))}</span>
              <button type="button" role="switch" id="impAllowOverwrite" class="nh-switch" aria-checked="false" aria-label="${esc(t("rules.fieldAllowOverwrite"))}">
                <span class="nh-switch-thumb"></span>
              </button>
            </div>
          </div>
        </div>
      </div>
    `;
    $("modalFoot").innerHTML = `
      <button type="button" class="nh-btn nh-btn-ghost nh-btn-sm" id="btnImpCancel">${esc(t("common.cancel"))}</button>
      <button type="button" class="nh-btn nh-btn-primary nh-btn-sm" id="btnImpGo">${esc(t("rules.importBtn"))}</button>
    `;
    showMainModal({ size: "md" });

    const setMode = (next) => {
      mode = next;
      $("impTabPaste").setAttribute("aria-selected", mode === "paste" ? "true" : "false");
      $("impTabUrl").setAttribute("aria-selected", mode === "url" ? "true" : "false");
      if (mode === "paste") {
        $("impPasteBox").classList.remove("hidden");
        $("impUrlBox").classList.add("hidden");
      } else {
        $("impPasteBox").classList.add("hidden");
        $("impUrlBox").classList.remove("hidden");
      }
    };
    $("impTabPaste").onclick = () => setMode("paste");
    $("impTabUrl").onclick = () => setMode("url");
    $("btnImpChooseFile").onclick = () => {
      const fi = $("impFileInput");
      if (fi && typeof fi.click === "function") fi.click();
    };
    $("impFileInput").onchange = async (e) => {
      const file = e?.target?.files?.[0];
      if (!file) return;
      try {
        const text = await file.text();
        if ($("impYaml")) $("impYaml").value = text;
        if ($("impFileName")) $("impFileName").textContent = file.name || "";
      } catch {}
    };
    $("impVerifyToggle").onclick = () => {
      showVerify = !showVerify;
      $("impVerifyToggle").setAttribute("aria-expanded", showVerify ? "true" : "false");
      $("impVerifyChevron").innerHTML = icon(showVerify ? "chevronDown" : "chevronRight", "", 14);
      if (showVerify) $("impVerifyPanel").classList.remove("hidden");
      else $("impVerifyPanel").classList.add("hidden");
    };
    $("impAllowOverwrite").onclick = () => {
      allowOverwrite = !allowOverwrite;
      $("impAllowOverwrite").setAttribute("aria-checked", allowOverwrite ? "true" : "false");
    };
    $("btnImpCancel").onclick = () => closeModal();
    $("btnImpGo").onclick = async () => {
      const errBox = $("impError");
      const payload = {};
      if (mode === "paste") {
        payload.content = ($("impYaml")?.value || "").trim();
      } else {
        payload.url = ($("impUrl")?.value || "").trim();
      }
      if (!payload.content && !payload.url) return;
      const sha = ($("impSha256")?.value || "").trim();
      const pub = ($("impEd25519Pub")?.value || "").trim();
      const sig = ($("impEd25519Sig")?.value || "").trim();
      if (sha) payload.expectedSha256 = sha;
      if (pub) payload.ed25519PublicKey = pub;
      if (sig) payload.signature = sig;
      if (allowOverwrite) payload.allowOverwrite = true;

      const btn = $("btnImpGo");
      if (btn) btn.disabled = true;
      modalState.mainDisableClose = true;
      try {
        const res = await api("POST", "/api/v1/rules/import", payload);
        modalState.mainDisableClose = false;
        closeModal(true);
        const imported = Number(res?.imported || 0);
        const customIps = Number(res?.customIpsImported || 0);
        const ipFeeds = Number(res?.ipFeedsImported || 0);
        if (customIps > 0 || ipFeeds > 0) {
          toast(t("toast.rulesImportedDetail", { imported, customIps, ipFeeds }));
        } else {
          toast(t("toast.rulesImported", { count: imported }));
        }
        const warns = asArray(res?.warnings).map((w) => String(w || "").trim()).filter(Boolean);
        if (warns.length > 0) {
          toast(warns.join("; "), "warn");
        }
        await loadSnapshot();
      } catch (e) {
        modalState.mainDisableClose = false;
        if (btn) btn.disabled = false;
        if (errBox) {
          errBox.textContent = e.message;
          errBox.classList.remove("hidden");
        }
      }
    };
  }

  function generateUniqueSubId(name, existingIds) {
    const base = String(name || "")
      .toLowerCase()
      .replace(/[^a-z0-9]+/g, "-")
      .replace(/^-|-$/g, "")
      .slice(0, 44) || `sub-${Date.now()}`;
    if (!existingIds.has(base)) return base;
    for (let i = 2; i < 1000; i++) {
      const suffix = `-${i}`;
      const cand = `${base.slice(0, 48 - suffix.length)}${suffix}`;
      if (!existingIds.has(cand)) return cand;
    }
    return `sub-${Date.now()}`;
  }

  function openSubscriptionModal(editingSub = null) {
    const isEdit = Boolean(editingSub);
    let autoApply = Boolean(editingSub?.autoApply);
    let showVerify = Boolean(editingSub?.expectedSha256 || editingSub?.ed25519PublicKey || editingSub?.signature);
    const intervalVal = isEdit ? String(editingSub.updateIntervalSec ?? 0) : "3600";

    setModalHeader(isEdit ? t("rules.editSub") : t("rules.addSub"));
    $("modalBody").innerHTML = `
      <div class="nh-stack-sm">
        <div id="subModalError" class="nh-alert nh-alert-danger hidden" role="alert"></div>
        <label class="nh-field">
          <span class="nh-field-label">${esc(t("rules.subName"))}</span>
          <input id="smName" class="nh-input" value="${esc(editingSub?.name || "")}" />
        </label>
        <label class="nh-field">
          <span class="nh-field-label">${esc(t("rules.subUrl"))}</span>
          <input id="smUrl" class="nh-input mono" value="${esc(editingSub?.url || "")}" placeholder="https://..." />
        </label>
        <div class="nh-grid-2" style="gap:10px">
          <label class="nh-field">
            <span class="nh-field-label">${esc(t("rules.subInterval"))}</span>
            <input id="smInterval" type="number" min="0" max="${LIMITS.SUBSCRIPTION_MAX_INTERVAL_SEC}" step="1" class="nh-input tabular-nums" value="${esc(intervalVal)}" />
          </label>
          <label class="nh-field">
            <span class="nh-field-label">${esc(t("rules.subGroupPrefix"))}</span>
            <input id="smPrefix" class="nh-input" value="${esc(editingSub?.groupPrefix || "")}" />
          </label>
        </div>
        <div class="nh-flex-between" style="padding-top:2px">
          <span style="font-size:12.5px">${esc(t("rules.subAutoApply"))}</span>
          <button type="button" role="switch" id="smAutoApply" class="nh-switch" aria-checked="${autoApply ? "true" : "false"}" aria-label="${esc(t("rules.subAutoApply"))}">
            <span class="nh-switch-thumb"></span>
          </button>
        </div>
        <div style="padding-top:4px">
          <button type="button" class="nh-inline-disclosure" id="smVerifyToggle" aria-expanded="${showVerify ? "true" : "false"}">
            <span id="smVerifyChevron">${icon(showVerify ? "chevronDown" : "chevronRight", "", 14)}</span>
            <span>${esc(t("rules.importVerifyToggle"))}</span>
          </button>
          <div id="smVerifyPanel" class="nh-stack-sm ${showVerify ? "" : "hidden"}" style="margin-top:10px;padding-top:10px;border-top:1px solid var(--divider)">
            <label class="nh-field">
              <span class="nh-field-label">${esc(t("rules.fieldSha256"))}</span>
              <input id="smSha256" class="nh-input mono" value="${esc(editingSub?.expectedSha256 || "")}" placeholder="64-hex SHA-256" />
            </label>
            <label class="nh-field">
              <span class="nh-field-label">${esc(t("rules.fieldEd25519Key"))}</span>
              <input id="smEd25519Key" class="nh-input mono" value="${esc(editingSub?.ed25519PublicKey || "")}" placeholder="hex / base64" />
            </label>
            <label class="nh-field">
              <span class="nh-field-label">${esc(t("rules.fieldSignature"))}</span>
              <input id="smSignature" class="nh-input mono" value="${esc(editingSub?.signature || "")}" placeholder="hex / base64" />
            </label>
          </div>
        </div>
      </div>
    `;
    $("modalFoot").innerHTML = `
      <button type="button" class="nh-btn nh-btn-ghost nh-btn-sm" id="btnSubModalCancel">${esc(t("common.cancel"))}</button>
      <button type="button" class="nh-btn nh-btn-primary nh-btn-sm" id="btnSubModalSave">${esc(t("common.save"))}</button>
    `;
    showMainModal({ size: "md" });

    $("smAutoApply").onclick = () => {
      autoApply = !autoApply;
      $("smAutoApply").setAttribute("aria-checked", autoApply ? "true" : "false");
    };
    $("smVerifyToggle").onclick = () => {
      showVerify = !showVerify;
      $("smVerifyToggle").setAttribute("aria-expanded", showVerify ? "true" : "false");
      $("smVerifyChevron").innerHTML = icon(showVerify ? "chevronDown" : "chevronRight", "", 14);
      if (showVerify) $("smVerifyPanel").classList.remove("hidden");
      else $("smVerifyPanel").classList.add("hidden");
    };
    $("btnSubModalCancel").onclick = () => closeModal();
    $("btnSubModalSave").onclick = async () => {
      const errBox = $("subModalError");
      const showErr = (m) => {
        if (errBox) {
          errBox.textContent = m;
          errBox.classList.remove("hidden");
        }
      };
      const cleanName = ($("smName")?.value || "").trim();
      const cleanUrl = ($("smUrl")?.value || "").trim();
      if (!cleanName || !cleanUrl) return;
      const parsedInterval = parseStrictInt($("smInterval")?.value ?? "");
      const validInt = parsedInterval !== null && (
        parsedInterval === 0 ||
        (parsedInterval >= LIMITS.SUBSCRIPTION_MIN_INTERVAL_SEC && parsedInterval <= LIMITS.SUBSCRIPTION_MAX_INTERVAL_SEC)
      );
      if (!validInt) {
        showErr(t("rules.subIntervalInvalid"));
        return;
      }
      const patch = {
        name: cleanName,
        url: cleanUrl,
        updateIntervalSec: parsedInterval,
        autoApply,
        groupPrefix: ($("smPrefix")?.value || "").trim(),
        expectedSha256: ($("smSha256")?.value || "").trim(),
        ed25519PublicKey: ($("smEd25519Key")?.value || "").trim(),
        signature: ($("smSignature")?.value || "").trim(),
      };
      const btn = $("btnSubModalSave");
      if (btn) btn.disabled = true;
      modalState.mainDisableClose = true;
      try {
        if (isEdit) {
          await api("PATCH", `/api/v1/subscriptions/${encodeURIComponent(editingSub.id)}`, patch);
        } else {
          const existingIds = new Set(asArray(state.snapshot?.subscriptions).map((s) => s.id));
          const slug = generateUniqueSubId(cleanName, existingIds);
          await api("POST", "/api/v1/subscriptions", { id: slug, enabled: true, ...patch });
        }
        modalState.mainDisableClose = false;
        closeModal(true);
        toast(t("toast.subSaved"));
        await loadSnapshot();
      } catch (e) {
        modalState.mainDisableClose = false;
        if (btn) btn.disabled = false;
        showErr(e.message);
      }
    };
  }

  function openSubPreviewModal(prev) {
    if (!prev) return;
    const sigInvalid = prev.signatureValid === false;
    const added = asArray(prev.addedIds);
    const updated = asArray(prev.updatedIds);
    const removed = asArray(prev.removedIds);

    const renderGroup = (label, ids, toneColor) => {
      if (ids.length === 0) return "";
      return `
        <div class="nh-stack-sm" style="gap:6px">
          <div style="font-size:11.5px;font-weight:500;color:${toneColor}">${esc(label)} (${ids.length})</div>
          <div class="nh-flex-row" style="padding:8px;border-radius:8px;background:var(--bg);border:1px solid var(--divider);max-height:110px;overflow-y:auto">
            ${ids.map((id) => `<span class="nh-chip mono" style="font-size:11px;padding:2px 6px">${esc(id)}</span>`).join("")}
          </div>
        </div>
      `;
    };

    setModalHeader(t("rules.subPreviewTitle"), prev.subscriptionId || "");
    $("modalBody").innerHTML = `
      <div class="nh-stack-sm select-text">
        ${sigInvalid ? `<div class="nh-alert nh-alert-danger" id="subSigInvalidAlert" role="alert">${icon("alert", "", 15)}<span>${esc(t("rules.subSigInvalidBlocked"))}${prev.signatureError ? ` (${esc(prev.signatureError)})` : ""}</span></div>` : ""}
        <div class="nh-flex-row">
          <span class="nh-badge nh-badge-success">${esc(t("rules.subPreviewAdded"))}: ${added.length}</span>
          <span class="nh-badge nh-badge-primary">${esc(t("rules.subPreviewUpdated"))}: ${updated.length}</span>
          <span class="nh-badge nh-badge-danger">${esc(t("rules.subPreviewRemoved"))}: ${removed.length}</span>
          ${typeof prev.signatureValid === "boolean"
            ? `<span class="nh-badge ${prev.signatureValid ? "nh-badge-success" : "nh-badge-danger"}">${esc(prev.signatureValid ? t("rules.subSigValid") : t("rules.subSigInvalid"))}</span>`
            : ""}
        </div>
        ${renderGroup(t("rules.subPreviewAdded"), added, "var(--success)")}
        ${renderGroup(t("rules.subPreviewUpdated"), updated, "var(--primary-text)")}
        ${renderGroup(t("rules.subPreviewRemoved"), removed, "var(--danger)")}
        ${prev.sha256 ? `<div class="mono" style="font-size:11.5px;color:var(--muted);word-break:break-all">SHA-256: ${esc(prev.sha256)}</div>` : ""}
      </div>
    `;
    $("modalFoot").innerHTML = `
      <button type="button" class="nh-btn nh-btn-ghost nh-btn-sm" id="btnCloseSubPrev">${esc(t("common.close"))}</button>
      <button type="button" class="nh-btn nh-btn-primary nh-btn-sm" id="btnSubSyncApplyNow" ${sigInvalid ? "disabled" : ""}>${esc(t("rules.subSyncApply"))}</button>
    `;
    showMainModal({ size: "md", initialFocus: "container" });

    $("btnCloseSubPrev").onclick = () => closeModal();
    $("btnSubSyncApplyNow").onclick = async () => {
      if (sigInvalid || !prev.subscriptionId) return;
      const runSyncApply = async () => {
        const btn = $("btnSubSyncApplyNow");
        if (btn) btn.disabled = true;
        modalState.mainDisableClose = true;
        try {
          const res = await api("POST", `/api/v1/subscriptions/${encodeURIComponent(prev.subscriptionId)}/sync`, {
            force: Boolean(state.subForceSync),
            apply: true,
          });
          modalState.mainDisableClose = false;
          closeModal(true);
          if (res?.applyOutcome) {
            await handleHostsApplyOutcome(res.applyOutcome, { action: "apply" });
          } else {
            toast(t("toast.subSynced"));
          }
          await loadSnapshot();
        } catch (e) {
          modalState.mainDisableClose = false;
          if (btn) btn.disabled = false;
          toast(t("toast.actionFailed", { error: e.message }), true);
        }
      };
      if (state.snapshot?.modes?.sniGuard && !state.snapshot?.ca?.systemTrusted && !isPassthroughMode(state.snapshot)) {
        await ensureCaTrustedThen(runSyncApply);
      } else {
        await runSyncApply();
      }
    };
  }

  function openDeleteSubModal(sub) {
    const id = typeof sub === "string" ? sub : sub.id;
    const name = typeof sub === "string" ? sub : (sub.name || sub.id);
    openConfirmDialog({
      title: t("rules.deleteSubTitle"),
      description: t("rules.deleteSubDesc", { name }),
      confirmLabel: t("common.delete"),
      cancelLabel: t("common.cancel"),
      danger: true,
      bodyHtml: `
        <label class="nh-flex-row" style="cursor:pointer;font-size:12.5px">
          <input id="chkKeepSubRules" type="checkbox" />
          <span>${esc(t("rules.keepImportedRules"))}</span>
        </label>
      `,
      onConfirm: async () => {
        const keepRules = Boolean($("chkKeepSubRules")?.checked);
        const q = keepRules ? "?removeRules=false" : "?removeRules=true";
        await api("DELETE", `/api/v1/subscriptions/${encodeURIComponent(id)}${q}`);
        toast(t("toast.subDeleted"));
        await loadSnapshot();
        return true;
      },
    });
  }

  function openMetricsModal(metricsText) {
    setModalHeader(t("activity.metricsTitle"), "/api/v1/metrics");
    $("modalBody").innerHTML = `<pre class="nh-pre-box" id="metricsModalPre">${esc(metricsText || "")}</pre>`;
    $("modalFoot").innerHTML = `
      <button type="button" class="nh-btn nh-btn-ghost nh-btn-sm" id="btnMetricsRefresh">${icon("refresh", "", 13)}${esc(t("common.refresh"))}</button>
      <button type="button" class="nh-btn nh-btn-ghost nh-btn-sm" id="btnMetricsCopy">${icon("copy", "", 13)}${esc(t("common.copy"))}</button>
      <button type="button" class="nh-btn nh-btn-secondary nh-btn-sm" id="btnMetricsDownload">${icon("download", "", 13)}${esc(t("common.saveFile"))}</button>
      <button type="button" class="nh-btn nh-btn-primary nh-btn-sm" id="btnMetricsClose">${esc(t("common.close"))}</button>
    `;
    showMainModal({ size: "lg", initialFocus: "container" });
    $("btnMetricsRefresh").onclick = async () => {
      try {
        const txt = await api("GET", "/api/v1/metrics", undefined, { rawText: true });
        state.metricsText = txt;
        if ($("metricsModalPre")) $("metricsModalPre").textContent = txt || "";
      } catch (e) {
        toast(t("toast.actionFailed", { error: e.message }), true);
      }
    };
    $("btnMetricsCopy").onclick = () => copyText($("metricsModalPre")?.textContent || "", t("common.copied"));
    $("btnMetricsDownload").onclick = () => {
      downloadFile("networkhelper-metrics.txt", $("metricsModalPre")?.textContent || "", "text/plain;charset=utf-8");
    };
    $("btnMetricsClose").onclick = () => closeModal();
  }

  function openUpdateModal(info, errMsg = "", applyFeedback = null) {
    const canApplyInWebUI = Boolean(state.webuiCfg?.authActive);
    const curVer = info?.currentVersion || state.webuiCfg?.version || "";
    const curVerText = curVer ? (curVer.startsWith("v") ? curVer : `v${curVer}`) : "—";
    const latestText = info?.latestVersion ? (String(info.latestVersion).startsWith("v") ? info.latestVersion : `v${info.latestVersion}`) : "—";
    const pubDate = formatShortTime(info?.publishedAt);
    const safeTuiUrl = (typeof info?.releaseUrl === "string" && info.releaseUrl.startsWith("https://github.com/Codfish789/NetworkHelper-TUI/releases/"))
      ? info.releaseUrl
      : "";

    let tuiBadge = `<span class="nh-badge nh-badge-success">${icon("checkCircle", "", 12)}${esc(t("update.upToDate"))}</span>`;
    if (errMsg) {
      tuiBadge = `<span class="nh-badge nh-badge-danger">${esc(t("update.failed"))}</span>`;
    } else if (info?.updateAvailable) {
      tuiBadge = `<span class="nh-badge nh-badge-danger"><span class="nh-dot nh-pulse-dot"></span>${esc(t("update.availableBadge", { version: String(info.latestVersion || "").replace(/^v/, "") }))}</span>`;
    } else if (info?.noReleaseYet) {
      tuiBadge = `<span class="nh-badge nh-badge-neutral">${esc(t("update.noReleaseYet"))}</span>`;
    }

    const metaChips = [];
    if (pubDate !== "—") metaChips.push(`<span>${esc(t("update.publishedAt", { date: pubDate }))}</span>`);
    if (info?.assetName) {
      const sizeStr = info.assetSize ? ` (${fmtBytes(info.assetSize)})` : "";
      metaChips.push(`<span class="nh-chip mono" style="font-size:11px;padding:2px 6px">${esc(info.assetName + sizeStr)}</span>`);
    }
    if (info?.updateAvailable) {
      if (info.sha256Available || info.sha256) {
        metaChips.push(`<span class="nh-badge nh-badge-success">${icon("shieldCheck", "", 12)}${esc(t("update.sha256Provided"))}</span>`);
      } else {
        metaChips.push(`<span class="nh-badge nh-badge-warn">${esc(t("update.sha256Missing"))}</span>`);
      }
      if (info.signatureVerified || info.signatureAvailable) {
        metaChips.push(`<span class="nh-badge nh-badge-success">${icon("shieldCheck", "", 12)}${esc(t("update.signatureVerified"))}</span>`);
      }
    }

    let coreHtml = "";
    const coreInfo = info?.core;
    const coreErr = info?.coreError;
    if (coreInfo || coreErr) {
      const cCur = coreInfo?.currentVersion || state.snapshot?.info?.version || "";
      const cCurText = cCur ? (cCur.startsWith("v") ? cCur : `v${cCur}`) : "—";
      const cLatest = coreInfo?.latestVersion ? (String(coreInfo.latestVersion).startsWith("v") ? coreInfo.latestVersion : `v${coreInfo.latestVersion}`) : "—";
      const safeCoreUrl = (typeof coreInfo?.releaseUrl === "string" && coreInfo.releaseUrl.startsWith("https://github.com/Codfish789/NetworkHelper-Core/releases/"))
        ? coreInfo.releaseUrl
        : "";
      let cBadge = `<span class="nh-badge nh-badge-success">${icon("checkCircle", "", 12)}${esc(t("update.upToDate"))}</span>`;
      if (coreErr) cBadge = `<span class="nh-badge nh-badge-danger">${esc(t("update.failed"))}</span>`;
      else if (coreInfo?.updateAvailable) cBadge = `<span class="nh-badge nh-badge-danger"><span class="nh-dot nh-pulse-dot"></span>${esc(t("update.availableBadge", { version: String(coreInfo.latestVersion || "").replace(/^v/, "") }))}</span>`;
      else if (coreInfo?.noReleaseYet) cBadge = `<span class="nh-badge nh-badge-neutral">${esc(t("update.noReleaseYet"))}</span>`;

      coreHtml = `
        <div class="nh-card-subtle nh-divider-box select-text" id="coreUpdateSection" style="padding:14px">
          <div class="nh-flex-between" style="margin-bottom:8px">
            <span style="font-size:12.5px;font-weight:600">${esc(t("update.coreHeading"))}</span>
            ${cBadge}
          </div>
          <div class="nh-flex-row" style="gap:12px;font-size:12.5px">
            <div><span style="color:var(--muted);font-size:11px;display:block">${esc(t("update.currentVersion"))}</span><span class="mono tabular-nums" style="font-weight:600">${esc(cCurText)}</span></div>
            ${!coreInfo?.noReleaseYet ? `<span style="color:var(--muted)">→</span><div><span style="color:var(--muted);font-size:11px;display:block">${esc(t("update.latestVersion"))}</span><span class="mono tabular-nums" style="font-weight:600">${esc(cLatest)}</span></div>` : ""}
          </div>
          ${coreErr ? `<div class="nh-alert nh-alert-danger" style="margin-top:8px" role="alert">${icon("alert", "", 14)}<span>${esc(coreErr)}</span></div>` : ""}
          ${coreInfo?.updateAvailable ? `
            <div style="margin-top:10px" class="nh-stack-sm">
              ${canApplyInWebUI ? `
                <div class="nh-flex-row" style="gap:8px">
                  <button type="button" class="nh-btn nh-btn-primary nh-btn-sm" id="btnApplyCoreUpdate">${icon("download", "", 13)}<span>${esc(t("update.updateNow"))}</span></button>
                  ${safeCoreUrl ? `<a class="nh-btn nh-btn-secondary nh-btn-xs" href="${esc(safeCoreUrl)}" target="_blank" rel="noopener noreferrer">${icon("arrowUpRight", "", 12)}${esc(t("update.openRelease"))}</a>` : ""}
                </div>
              ` : `
                <div style="font-size:12px;color:var(--text-secondary)">${esc(t("update.authRequiredHint"))}</div>
                <div style="font-size:12px;color:var(--text-secondary)">${esc(t("update.cliHintCore"))}</div>
                <div class="nh-flex-row">
                  <code class="nh-code-cmd">nhctl core update apply</code>
                  <button type="button" class="nh-btn nh-btn-ghost nh-btn-xs" id="btnCopyCoreUpdateCmd">${icon("copy", "", 12)}<span>${esc(t("common.copy"))}</span></button>
                  ${safeCoreUrl ? `<a class="nh-btn nh-btn-secondary nh-btn-xs" href="${esc(safeCoreUrl)}" target="_blank" rel="noopener noreferrer">${icon("arrowUpRight", "", 12)}${esc(t("update.openRelease"))}</a>` : ""}
                </div>
              `}
            </div>` : ""}
        </div>
      `;
    }

    let feedbackHtml = "";
    if (applyFeedback && applyFeedback.message) {
      const tone = applyFeedback.isError ? "danger" : "success";
      feedbackHtml = `
        <div id="updateApplyBanner" class="nh-alert nh-alert-${tone}" role="${applyFeedback.isError ? "alert" : "status"}">
          ${icon(applyFeedback.isError ? "alert" : "checkCircle", "", 15)}
          <div>
            <div>${esc(applyFeedback.message)}</div>
            ${applyFeedback.restartRequired ? `<div style="margin-top:4px;font-weight:500">${esc(t("update.restartHint"))}</div>` : ""}
          </div>
        </div>
      `;
    }

    setModalHeader(t("update.title"));
    $("modalBody").innerHTML = `
      <div class="nh-stack select-text">
        ${feedbackHtml}
        <div class="nh-card-subtle nh-divider-box" style="padding:14px">
          <div class="nh-flex-between" style="margin-bottom:8px">
            <span style="font-size:12.5px;font-weight:600">${esc(t("update.tuiHeading"))}</span>
            ${tuiBadge}
          </div>
          <div class="nh-flex-row" style="gap:12px;font-size:12.5px">
            <div><span style="color:var(--muted);font-size:11px;display:block">${esc(t("update.currentVersion"))}</span><span class="mono tabular-nums" style="font-weight:600">${esc(curVerText)}</span></div>
            ${info && !info.noReleaseYet ? `<span style="color:var(--muted)">→</span><div><span style="color:var(--muted);font-size:11px;display:block">${esc(t("update.latestVersion"))}</span><span class="mono tabular-nums" style="font-weight:600">${esc(latestText)}</span></div>` : ""}
          </div>
          ${metaChips.length > 0 ? `<div class="nh-flex-row" style="margin-top:10px;padding-top:10px;border-top:1px solid var(--divider);font-size:11.5px;color:var(--text-secondary)">${metaChips.join("")}</div>` : ""}
          ${info?.updateAvailable ? `
            <div style="margin-top:10px" class="nh-stack-sm">
              ${canApplyInWebUI ? `
                <div class="nh-flex-row" style="gap:8px">
                  <button type="button" class="nh-btn nh-btn-primary nh-btn-sm" id="btnApplyTuiUpdate">${icon("download", "", 13)}<span>${esc(t("update.updateNow"))}</span></button>
                </div>
              ` : `
                <div style="font-size:12px;color:var(--text-secondary)">${esc(t("update.authRequiredHint"))}</div>
                <div style="font-size:12px;color:var(--text-secondary)">${esc(t("update.cliHintTui"))}</div>
                <div class="nh-flex-row">
                  <code class="nh-code-cmd">nhctl update apply</code>
                  <button type="button" class="nh-btn nh-btn-ghost nh-btn-xs" id="btnCopyTuiUpdateCmd">${icon("copy", "", 12)}<span>${esc(t("common.copy"))}</span></button>
                </div>
              `}
            </div>` : ""}
        </div>

        ${errMsg ? `<div class="nh-alert nh-alert-danger" role="alert">${icon("alert", "", 15)}<span>${esc(errMsg)}</span></div>` : ""}

        ${info?.releaseNotes ? `
          <div class="nh-stack-sm" style="gap:6px">
            <div class="nh-section-title">${esc(t("update.releaseNotes"))}</div>
            <pre class="nh-pre-box" style="max-height:190px">${esc(info.releaseNotes)}</pre>
          </div>` : ""}

        ${coreHtml}
      </div>
    `;
    $("modalFoot").innerHTML = `
      <button type="button" class="nh-btn nh-btn-ghost nh-btn-sm" id="btnCloseUpdate">${esc(t("common.close"))}</button>
      ${safeTuiUrl ? `<a class="nh-btn nh-btn-secondary nh-btn-sm" href="${esc(safeTuiUrl)}" target="_blank" rel="noopener noreferrer">${icon("arrowUpRight", "", 13)}${esc(t("update.openRelease"))}</a>` : ""}
      <button type="button" class="nh-btn nh-btn-primary nh-btn-sm" id="btnUpdateRecheck">${icon("refresh", "", 13)}${esc(t("update.checkForUpdates"))}</button>
    `;
    showMainModal({ size: "md", initialFocus: "container" });

    const runApplyTarget = async (target, btnEl) => {
      const recheckBtn = $("btnUpdateRecheck");
      const otherBtn = target === "tui" ? $("btnApplyCoreUpdate") : $("btnApplyTuiUpdate");
      modalState.mainDisableClose = true;
      if (btnEl) {
        btnEl.disabled = true;
        btnEl.innerHTML = `${icon("loader", "nh-spin", 13)}<span>${esc(t("update.applying"))}</span>`;
      }
      if (otherBtn) otherBtn.disabled = true;
      if (recheckBtn) recheckBtn.disabled = true;
      try {
        const res = await api("POST", "/webui/update/apply", { target });
        modalState.mainDisableClose = false;
        const nextInfo = info ? { ...info, core: info.core ? { ...info.core } : undefined } : info;
        if (res?.updated && nextInfo) {
          if (target === "tui") {
            nextInfo.updateAvailable = false;
            if (res.newVersion) nextInfo.currentVersion = res.newVersion;
          } else if (target === "core" && nextInfo.core) {
            nextInfo.core.updateAvailable = false;
            if (res.newVersion) nextInfo.core.currentVersion = res.newVersion;
          }
          state.updateInfo = nextInfo;
          if (W.updateVersionBadge) W.updateVersionBadge();
        }
        if (target === "core") {
          await loadSnapshot(true).catch(() => {});
        }
        toast(t("toast.updateApplied"));
        openUpdateModal(nextInfo, "", {
          isError: false,
          message: res?.message || t("update.appliedSuccess"),
          restartRequired: Boolean(res?.restartRequired),
        });
      } catch (e) {
        modalState.mainDisableClose = false;
        toast(t("toast.actionFailed", { error: e.message }), true);
        openUpdateModal(info, "", {
          isError: true,
          message: e.message,
          restartRequired: false,
        });
      }
    };

    if ($("btnApplyTuiUpdate")) {
      $("btnApplyTuiUpdate").onclick = () => runApplyTarget("tui", $("btnApplyTuiUpdate"));
    }
    if ($("btnApplyCoreUpdate")) {
      $("btnApplyCoreUpdate").onclick = () => runApplyTarget("core", $("btnApplyCoreUpdate"));
    }
    if ($("btnCopyTuiUpdateCmd")) {
      $("btnCopyTuiUpdateCmd").onclick = () => copyText("nhctl update apply", t("common.copied"));
    }
    if ($("btnCopyCoreUpdateCmd")) {
      $("btnCopyCoreUpdateCmd").onclick = () => copyText("nhctl core update apply", t("common.copied"));
    }

    $("btnCloseUpdate").onclick = () => closeModal();
    $("btnUpdateRecheck").onclick = async () => {
      const btn = $("btnUpdateRecheck");
      if (btn) {
        btn.disabled = true;
        btn.textContent = t("update.checking");
      }
      try {
        const nextInfo = await W.checkForUpdates({ refresh: true });
        openUpdateModal(nextInfo, "");
      } catch (e) {
        openUpdateModal(state.updateInfo, e.message);
      }
    };
  }

  Object.assign(W, {
    handleGlobalModalKeydown,
    closeModal,
    closeConfirmDialog,
    openConfirmDialog,
    openAuthModal,
    openSavePresetModal,
    openBackupPreviewModal,
    openRuleEditorModal,
    openImportRulesModal,
    openSubscriptionModal,
    openSubPreviewModal,
    openDeleteSubModal,
    openMetricsModal,
    openUpdateModal,
  });
})();
