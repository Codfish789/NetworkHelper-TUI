(() => {
  const W = window.NH_WEBUI;
  const { state, $, t, esc, asArray, fmtMs, toast, api, loadWebUIConfig, handleHostsApplyOutcome, loadSnapshot, connectSSE } = W;

  function closeModal() {
    $("modalBackdrop").classList.add("hidden");
  }

  function openAuthModal() {
    $("modalTitle").textContent = t("auth_modal_title");
    $("modalBody").innerHTML = `
      <p style="margin-bottom:12px;color:var(--muted)">${esc(t("auth_modal_desc"))}</p>
      <input id="authTokenInput" type="password" placeholder="${esc(t("auth_token_ph"))}" style="width:100%" />
    `;
    $("modalFoot").innerHTML = `
      <button class="btn" id="btnAuthCancel">${esc(t("modal_close"))}</button>
      <button class="btn btn-primary" id="btnAuthSubmit">${esc(t("auth_submit"))}</button>
    `;
    $("modalBackdrop").classList.remove("hidden");
    $("btnAuthCancel").onclick = closeModal;
    const submit = async () => {
      const val = ($("authTokenInput").value || "").trim();
      if (!val) return;
      sessionStorage.setItem("nh_webui_token", val);
      closeModal();
      const ok = await loadSnapshot();
      if (!ok || !W.token()) return;
      await loadWebUIConfig();
      if (W.renderView) W.renderView();
      await connectSSE();
      if (W.checkForUpdates) W.checkForUpdates({ silent: true });
    };
    $("btnAuthSubmit").onclick = submit;
    $("authTokenInput").onkeydown = (e) => { if (e.key === "Enter") submit(); };
    setTimeout(() => { const inp = $("authTokenInput"); if (inp) inp.focus(); }, 30);
  }

  function openPreviewModal(plan) {
    $("modalTitle").textContent = t("modal_preview_title", { id: plan.planId });
    const sum = plan.summary || { added: 0, replaced: 0, removed: 0, unchanged: 0 };
    const rows = asArray(plan.changes).map((c) => `
      <tr>
        <td><span class="badge ${c.action === "add" || c.action === "replace" ? "ok" : c.action === "remove" ? "fail" : ""}">${esc(c.action)}</span></td>
        <td>${esc(c.domain)}</td>
        <td>${esc(c.oldIp || "-")}</td>
        <td>${esc(c.newIp || "-")}</td>
      </tr>`).join("");

    const skippedRules = asArray(plan.skippedRules).map((r) => String(r || "").trim()).filter(Boolean);
    const skippedCount = Number(plan.skippedNoCandidate || 0) || skippedRules.length;
    const planWarnings = asArray(plan.warnings).map((w) => String(w || "").trim()).filter(Boolean);
    const skippedBanner = skippedCount > 0
      ? `<div class="badge warn" id="previewSkippedBanner" style="display:block;margin-bottom:10px;border-radius:8px;padding:8px">${esc(t("preview_skipped_warn", { count: skippedCount }))}${skippedRules.length ? `: <code>${esc(skippedRules.join(", "))}</code>` : ""}</div>`
      : "";
    const warningsBanner = planWarnings.length > 0
      ? `<div class="badge warn" id="previewWarningsBanner" style="display:block;margin-bottom:10px;border-radius:8px;padding:8px">${planWarnings.map((w) => esc(w)).join("<br/>")}</div>`
      : "";

    $("modalBody").innerHTML = `
      <p style="margin-bottom:12px;color:var(--muted)">
        +<strong>${esc(sum.added)}</strong> · ~<strong>${esc(sum.replaced)}</strong> · -<strong>${esc(sum.removed)}</strong> · =<strong>${esc(sum.unchanged)}</strong>
      </p>
      ${skippedBanner}
      ${warningsBanner}
      <table><thead><tr><th>${esc(t("th_action"))}</th><th>${esc(t("th_domain"))}</th><th>${esc(t("th_current_ip"))}</th><th>${esc(t("th_planned_ip"))}</th></tr></thead><tbody>${rows || `<tr><td colspan="4">${esc(t("modal_no_changes"))}</td></tr>`}</tbody></table>
    `;
    $("modalFoot").innerHTML = `
      <button class="btn" id="btnCancelModal">${esc(t("modal_close"))}</button>
      <button class="btn btn-primary" id="btnConfirmCommit">${esc(t("modal_commit"))}</button>
    `;
    $("modalBackdrop").classList.remove("hidden");
    $("btnCancelModal").onclick = closeModal;
    $("btnConfirmCommit").onclick = async () => {
      try {
        const out = await api("POST", `/api/v1/apply/previews/${encodeURIComponent(plan.planId)}/commit`, {});
        const handled = await handleHostsApplyOutcome(out, { action: "commit" });
        if (handled.outcome.committed) {
          closeModal();
          await loadSnapshot(Boolean(handled.reloadError));
        }
      } catch (e) {
        toast(e.message, true);
      }
    };
  }

  function openHealthModal(rep) {
    $("modalTitle").textContent = t("health_modal_title");
    const items = asArray(rep.items);
    const rows = items.map((it) => `
      <tr>
        <td><span class="badge ${it.healthy ? "ok" : "fail"}">${it.healthy ? "OK" : "BAD"}</span></td>
        <td>${esc(it.domain)}</td>
        <td><code>${esc(it.ip || "-")}</code></td>
        <td>${esc(fmtMs(it.latencyMs))}</td>
        <td>${esc(it.error || "-")}</td>
      </tr>`).join("");
    $("modalBody").innerHTML = `
      <p style="margin-bottom:12px;color:var(--muted)">${esc(t("health_summary", { healthy: rep.healthy || 0, total: rep.total || 0 }))}</p>
      <table><thead><tr><th>${esc(t("th_status"))}</th><th>${esc(t("th_domain"))}</th><th>${esc(t("th_ip"))}</th><th>${esc(t("th_latency"))}</th><th>${esc(t("th_result_err"))}</th></tr></thead><tbody>${rows || `<tr><td colspan="5">${esc(t("modal_no_changes"))}</td></tr>`}</tbody></table>
    `;
    $("modalFoot").innerHTML = `<button class="btn" id="btnCloseHealth">${esc(t("modal_close"))}</button>`;
    $("modalBackdrop").classList.remove("hidden");
    $("btnCloseHealth").onclick = closeModal;
  }

  function openSubPreviewModal(prev) {
    $("modalTitle").textContent = t("subs_preview_title", { id: prev.subscriptionId || "" });
    const sigBadge = typeof prev.signatureValid === "boolean"
      ? ` · <span class="badge ${prev.signatureValid ? "ok" : "fail"}">${esc(prev.signatureValid ? t("subs_sig_valid") : t("subs_sig_invalid"))}</span>`
      : "";
    const listBlock = (label, arr, cls) => (Array.isArray(arr) && arr.length)
      ? `<p style="margin:6px 0"><span class="badge ${cls}">${esc(label)} (${esc(arr.length)})</span> <code>${esc(arr.join(", "))}</code></p>`
      : "";
    $("modalBody").innerHTML = `
      <p style="margin-bottom:10px;color:var(--muted)">SHA-256: <code>${esc(prev.sha256 || "-")}</code> · Incoming: <strong>${esc(prev.incomingRules || 0)}</strong>${prev.customIpsCount ? ` · Custom IPs: <strong>${esc(prev.customIpsCount)}</strong>` : ""}${sigBadge}</p>
      ${listBlock("Added", prev.addedIds, "ok")}
      ${listBlock("Updated", prev.updatedIds, "warn")}
      ${listBlock("Removed", prev.removedIds, "fail")}
      ${(!prev.addedIds?.length && !prev.updatedIds?.length && !prev.removedIds?.length) ? `<p style="color:var(--muted)">${esc(t("modal_no_changes"))}</p>` : ""}
    `;
    $("modalFoot").innerHTML = `<button class="btn" id="btnCloseSubPrev">${esc(t("modal_close"))}</button>`;
    $("modalBackdrop").classList.remove("hidden");
    $("btnCloseSubPrev").onclick = closeModal;
  }

  function openDeleteSubModal(id) {
    $("modalTitle").textContent = t("subs_del_title", { id });
    $("modalBody").innerHTML = `
      <p style="margin-bottom:12px">${esc(t("subs_del_body", { id }))}</p>
      <label style="display:flex;align-items:center;gap:8px;cursor:pointer">
        <input id="chkKeepSubRules" type="checkbox" />
        <span>${esc(t("subs_del_keep_checkbox"))}</span>
      </label>
    `;
    $("modalFoot").innerHTML = `
      <button class="btn" id="btnDelSubCancel">${esc(t("modal_close"))}</button>
      <button class="btn btn-danger" id="btnDelSubConfirm">${esc(t("subs_del_confirm_btn"))}</button>
    `;
    $("modalBackdrop").classList.remove("hidden");
    $("btnDelSubCancel").onclick = closeModal;
    $("btnDelSubConfirm").onclick = async () => {
      const keepRules = $("chkKeepSubRules").checked;
      const q = keepRules ? "?removeRules=false" : "";
      try {
        await api("DELETE", `/api/v1/subscriptions/${encodeURIComponent(id)}${q}`);
        closeModal();
        toast(t("toast_sub_deleted"));
        await loadSnapshot();
      } catch (e) {
        toast(e.message, true);
      }
    };
  }

  function openImportRulesModal() {
    $("modalTitle").textContent = t("rules_import_title");
    $("modalBody").innerHTML = `
      <div style="display:flex;flex-direction:column;gap:10px">
        <input id="impUrl" placeholder="${esc(t("rules_import_url_ph"))}" />
        <textarea id="impYaml" rows="8" placeholder="${esc(t("rules_import_yaml_ph"))}" style="width:100%;background:var(--panel-alt);color:var(--text);border:1px solid var(--border);border-radius:8px;padding:10px;font-family:monospace"></textarea>
        <input id="impSha256" placeholder="${esc(t("rules_import_sha256_ph"))}" />
        <input id="impEd25519Pub" placeholder="${esc(t("rules_import_ed25519_pub_ph"))}" />
        <input id="impEd25519Sig" placeholder="${esc(t("rules_import_ed25519_sig_ph"))}" />
        <label style="display:flex;align-items:center;gap:8px;cursor:pointer;font-size:13px">
          <input id="impAllowOverwrite" type="checkbox" />
          <span>${esc(t("rules_import_overwrite"))}</span>
        </label>
      </div>
    `;
    $("modalFoot").innerHTML = `
      <button class="btn" id="btnImpCancel">${esc(t("modal_close"))}</button>
      <button class="btn btn-primary" id="btnImpGo">${esc(t("rules_import_submit"))}</button>
    `;
    $("modalBackdrop").classList.remove("hidden");
    $("btnImpCancel").onclick = closeModal;
    $("btnImpGo").onclick = async () => {
      try {
        const payload = {
          url: $("impUrl").value.trim(),
          content: $("impYaml").value,
        };
        const sha = $("impSha256").value.trim();
        const pub = $("impEd25519Pub").value.trim();
        const sig = $("impEd25519Sig").value.trim();
        if (sha) payload.expectedSha256 = sha;
        if (pub) payload.ed25519PublicKey = pub;
        if (sig) payload.signature = sig;
        if ($("impAllowOverwrite").checked) payload.allowOverwrite = true;
        const res = await api("POST", "/api/v1/rules/import", payload);
        toast(t("toast_rules_imported", { count: res.imported || 0 }));
        closeModal();
        await loadSnapshot();
      } catch (e) { toast(e.message, true); }
    };
  }

  function openUpdateModal(info, errMsg) {
    $("modalTitle").textContent = t("update_modal_title");
    const curVer = info?.currentVersion || state.webuiCfg?.version || "";
    const curVerText = curVer ? (curVer.startsWith("v") ? curVer : `v${curVer}`) : "—";
    let statusBadge = "";
    let bodyExtra = "";
    if (errMsg) {
      statusBadge = `<span class="badge fail">${esc(t("update_status_error"))}</span>`;
      bodyExtra = `<p style="margin-top:10px;color:var(--danger);font-size:13px">${esc(errMsg)}</p>`;
    } else if (info?.noReleaseYet) {
      statusBadge = `<span class="badge">${esc(t("update_status_none"))}</span>`;
    } else if (info?.updateAvailable) {
      statusBadge = `<span class="badge warn">${esc(t("update_status_available"))}</span>`;
      const shaBadge = info.sha256Available
        ? `<span class="badge ok">${esc(t("update_sha256_verified"))}</span>`
        : `<span class="badge warn">${esc(t("update_sha256_missing"))}</span>`;
      bodyExtra = `
        <div style="margin-top:10px;display:flex;gap:8px;flex-wrap:wrap;align-items:center">
          ${shaBadge}
          ${info.assetName ? `<code>${esc(info.assetName)}</code>` : ""}
        </div>
        <p style="margin-top:12px;color:var(--muted);font-size:12.5px">${esc(t("update_cli_hint"))}</p>
        <code class="update-cmd">nhctl update apply</code>
        ${info.releaseNotes ? `<div class="update-notes">${esc(info.releaseNotes)}</div>` : ""}
      `;
    } else {
      statusBadge = `<span class="badge ok">${esc(t("update_status_uptodate"))}</span>`;
    }

    const latestText = info?.latestVersion ? `v${info.latestVersion}` : "-";
    const safeReleaseUrl = (typeof info?.releaseUrl === "string" && info.releaseUrl.startsWith("https://github.com/Codfish789/NetworkHelper-TUI/releases/"))
      ? info.releaseUrl
      : "";

    let coreSection = "";
    const coreInfo = info?.core;
    const coreErr = info?.coreError;
    if (coreInfo || coreErr) {
      const cCur = coreInfo?.currentVersion || state.snapshot?.info?.version || "";
      const cCurText = cCur ? (cCur.startsWith("v") ? cCur : `v${cCur}`) : "—";
      const cLatestText = coreInfo?.latestVersion ? `v${coreInfo.latestVersion}` : "-";
      const safeCoreUrl = (typeof coreInfo?.releaseUrl === "string" && coreInfo.releaseUrl.startsWith("https://github.com/Codfish789/NetworkHelper-Core/releases/"))
        ? coreInfo.releaseUrl
        : "";
      let cBadge = "";
      let cExtra = "";
      if (coreErr) {
        cBadge = `<span class="badge fail">${esc(t("update_status_error"))}</span>`;
        cExtra = `<p style="margin-top:6px;color:var(--danger);font-size:12px">${esc(coreErr)}</p>`;
      } else if (coreInfo?.noReleaseYet) {
        cBadge = `<span class="badge">${esc(t("update_status_none"))}</span>`;
      } else if (coreInfo?.updateAvailable) {
        cBadge = `<span class="badge warn">${esc(t("update_status_available"))}</span>`;
        cExtra = `
          <div style="margin-top:8px;display:flex;gap:8px;flex-wrap:wrap;align-items:center">
            <code class="update-cmd">nhctl core update apply</code>
            ${safeCoreUrl ? `<a class="btn btn-sm" href="${esc(safeCoreUrl)}" target="_blank" rel="noopener noreferrer">${esc(t("update_open_release"))}</a>` : ""}
          </div>
        `;
      } else {
        cBadge = `<span class="badge ok">${esc(t("update_status_uptodate"))}</span>`;
      }
      coreSection = `
        <hr style="border:none;border-top:1px solid var(--border);margin:14px 0" />
        <div id="coreUpdateSection">
          <div style="font-size:12px;font-weight:600;margin-bottom:6px">${esc(t("update_core_heading"))}</div>
          <div style="display:flex;align-items:center;justify-content:space-between;gap:10px;flex-wrap:wrap">
            <div>
              <span style="color:var(--muted);font-size:12px">${esc(t("update_current_ver"))}:</span> <strong>${esc(cCurText)}</strong>
              <span style="margin:0 8px;color:var(--muted)">·</span>
              <span style="color:var(--muted);font-size:12px">${esc(t("update_latest_ver"))}:</span> <strong>${esc(cLatestText)}</strong>
            </div>
            ${cBadge}
          </div>
          ${cExtra}
        </div>
      `;
    }

    $("modalBody").innerHTML = `
      <div style="display:flex;align-items:center;justify-content:space-between;gap:10px;flex-wrap:wrap;margin-bottom:10px">
        <div>
          <span style="color:var(--muted);font-size:12px">${esc(t("update_current_ver"))}:</span> <strong>${esc(curVerText)}</strong>
          <span style="margin:0 8px;color:var(--muted)">·</span>
          <span style="color:var(--muted);font-size:12px">${esc(t("update_latest_ver"))}:</span> <strong>${esc(latestText)}</strong>
        </div>
        ${statusBadge}
      </div>
      ${bodyExtra}
      ${coreSection}
    `;
    $("modalFoot").innerHTML = `
      ${safeReleaseUrl ? `<a class="btn" href="${esc(safeReleaseUrl)}" target="_blank" rel="noopener noreferrer">${esc(t("update_open_release"))}</a>` : ""}
      <button class="btn" id="btnUpdateRecheck">${esc(t("update_check_again"))}</button>
      <button class="btn btn-primary" id="btnCloseUpdate">${esc(t("modal_close"))}</button>
    `;
    $("modalBackdrop").classList.remove("hidden");
    $("btnCloseUpdate").onclick = closeModal;
    $("btnUpdateRecheck").onclick = async () => {
      const btn = $("btnUpdateRecheck");
      if (btn) {
        btn.disabled = true;
        btn.textContent = t("update_checking");
      }
      try {
        const nextInfo = await W.checkForUpdates({ refresh: true });
        openUpdateModal(nextInfo, "");
      } catch (e) {
        openUpdateModal(state.updateInfo, e.message);
      }
    };
  }

  function openTextModal(title, subtitle, content) {
    $("modalTitle").textContent = title;
    $("modalBody").innerHTML = `
      ${subtitle ? `<p style="margin-bottom:10px;color:var(--muted);font-size:12px">${esc(subtitle)}</p>` : ""}
      <pre class="log-box" style="max-height:420px;overflow:auto;white-space:pre-wrap;word-break:break-word">${esc(content || "")}</pre>
    `;
    $("modalFoot").innerHTML = `<button class="btn btn-primary" id="btnCloseTextModal">${esc(t("modal_close"))}</button>`;
    $("modalBackdrop").classList.remove("hidden");
    $("btnCloseTextModal").onclick = closeModal;
  }

  Object.assign(W, {
    closeModal,
    openAuthModal,
    openPreviewModal,
    openHealthModal,
    openSubPreviewModal,
    openDeleteSubModal,
    openImportRulesModal,
    openUpdateModal,
    openTextModal,
  });
})();
