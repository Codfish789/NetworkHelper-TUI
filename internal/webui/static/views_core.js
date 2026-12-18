(() => {
  const W = window.NH_WEBUI;
  const { state, $, t, esc, isValidTimestamp, formatTimestamp, isValidHostsIP, isValidHostsDomain, downloadFile, asArray, fmtMs, toast, api, hasAnyDirtyForm, loadHostsRaw, applyHostsRawFeedbackDOM, handleHostsApplyOutcome, loadSnapshot, markDirtyOnInput } = W;

  function renderOverviewView(root) {
    const snapshot = state.snapshot;
    const rules = asArray(snapshot.rules);
    const groups = asArray(snapshot.groups);
    const enabledCount = rules.filter((r) => r.enabled).length;
    const modes = snapshot.modes || { hostsOptimize: true, sniGuard: false, effectiveMode: "hosts_optimize" };
    const proxyListen = snapshot.proxy?.listen || snapshot.config?.proxy?.listen || "-";
    const proxySni = snapshot.config?.proxy?.sniMode || snapshot.proxy?.sniMode || "";
    const proxySub = proxySni ? `${proxyListen} (${proxySni})` : proxyListen;
    const rawDoc = state.hostsRaw;
    const rawDigestShort = rawDoc?.digest ? String(rawDoc.digest).slice(0, 12) : "";
    const rawWritable = rawDoc ? Boolean(rawDoc.writable) : Boolean(snapshot.hosts?.writable);
    const rawStale = Boolean(state.hostsRawStale);
    const canEditRaw = Boolean(rawDoc && rawWritable && !rawStale);
    const rawEditDisabled = canEditRaw ? "" : "disabled";
    const rawFeedback = state.hostsRawFeedback;
    const rawFeedbackClass = rawFeedback ? (rawFeedback.level || (rawFeedback.isErr ? "fail" : "ok")) : "hidden";
    const entryRows = asArray(snapshot.hosts?.entries).map((e) => `<tr><td>${esc(e.domain)}</td><td><code>${esc(e.ip)}</code></td><td>${esc(e.ruleId || "-")}</td></tr>`).join("");
    const backupRows = asArray(state.backupsList).map((b) => `
      <tr>
        <td><code>${esc(b.id)}</code></td>
        <td>${esc(formatTimestamp(b.createdAt) || "-")}</td>
        <td>${esc(Number(b.sizeBytes || 0))} B</td>
        <td style="white-space:nowrap">
          <button class="btn btn-sm" data-view-backup="${esc(b.id)}">${esc(t("backups_view_btn"))}</button>
          <button class="btn btn-sm" data-restore-backup="${esc(b.id)}">${esc(t("backups_restore_btn"))}</button>
        </td>
      </tr>`).join("");
    root.innerHTML = `
      <div class="card">
        <h3 style="margin-bottom:10px">${esc(t("overview_modes"))}</h3>
        <div class="toolbar" style="margin-bottom:0">
          <label style="display:flex;align-items:center;gap:8px;background:var(--panel-alt);padding:10px 14px;border-radius:8px;border:1px solid var(--border);cursor:pointer">
            <input type="checkbox" id="chkHostsOpt" ${modes.hostsOptimize ? "checked" : ""} />
            <div><strong>${esc(t("mode_ho_title"))}</strong><div style="font-size:11px;color:var(--muted)">${esc(t("mode_ho_desc"))}</div></div>
          </label>
          <label style="display:flex;align-items:center;gap:8px;background:var(--panel-alt);padding:10px 14px;border-radius:8px;border:1px solid var(--border);cursor:pointer">
            <input type="checkbox" id="chkSniGuard" ${modes.sniGuard ? "checked" : ""} />
            <div><strong>${esc(t("mode_sg_title"))}</strong><div style="font-size:11px;color:var(--muted)">${esc(t("mode_sg_desc"))}</div></div>
          </label>
        </div>
      </div>
      <div class="grid-kpi">
        <div class="card"><div class="kpi-label">${esc(t("kpi_hosts"))}</div><div class="kpi-value">${esc(snapshot.hosts.entryCount)}</div><div class="kpi-sub">${esc(snapshot.hosts.path)}</div></div>
        <div class="card"><div class="kpi-label">${esc(t("kpi_rules"))}</div><div class="kpi-value">${esc(enabledCount)} / ${esc(rules.length)}</div><div class="kpi-sub">${esc(t("groups_count", { count: groups.length }))}</div></div>
        <div class="card"><div class="kpi-label">${esc(t("kpi_proxy"))}</div><div class="kpi-value">${esc(snapshot.proxy.running ? t("status_running") : t("status_stopped"))}</div><div class="kpi-sub">${esc(proxySub)}</div></div>
        <div class="card"><div class="kpi-label">${esc(t("kpi_scheduler"))}</div><div class="kpi-value">${esc(snapshot.scheduler.running ? t("status_running") : t("status_stopped"))}</div><div class="kpi-sub">${esc(t("sched_sub", { runs: snapshot.scheduler.runCount, health: snapshot.scheduler.healthCount }))}</div></div>
      </div>
      <div class="card">
        <div style="display:flex;justify-content:space-between;align-items:center;margin-bottom:12px;flex-wrap:wrap;gap:8px">
          <h3>${esc(t("active_hosts_title"))}</h3>
          <button class="btn btn-sm" id="btnHostsFlush">${esc(t("hosts_flush_btn"))}</button>
        </div>
        <table><thead><tr><th>${esc(t("th_domain"))}</th><th>${esc(t("th_ip"))}</th><th>${esc(t("th_rule"))}</th></tr></thead><tbody>${entryRows || `<tr><td colspan="3" style="color:var(--muted)">${esc(t("empty_hosts"))}</td></tr>`}</tbody></table>
      </div>
      <div class="card" id="hostsRawCard">
        <div style="display:flex;justify-content:space-between;align-items:center;margin-bottom:10px;flex-wrap:wrap;gap:8px">
          <div style="display:flex;align-items:center;gap:8px;flex-wrap:wrap">
            <h3>${esc(t("hosts_raw_title"))}</h3>
            <span class="badge ${rawWritable ? "ok" : "warn"}">${esc(rawWritable ? t("status_writable") : t("status_readonly"))}</span>
            ${rawDigestShort ? `<span class="badge" id="hostsRawDigest">${esc(rawDigestShort)}</span>` : ""}
          </div>
          <button class="btn btn-sm" id="btnHostsRawLoad">${esc(t("hosts_raw_reload"))}</button>
        </div>
        <p style="margin-bottom:10px;color:var(--muted);font-size:12px"><code>${esc(rawDoc?.path || snapshot.hosts?.path || "")}</code>${rawDoc ? ` · ${esc(Number(rawDoc.sizeBytes || 0))} B` : ""}</p>
        <div class="toolbar" style="margin-bottom:10px">
          <input id="hostsQuickIp" placeholder="${esc(t("hosts_raw_ph_ip"))}" style="width:180px" ${rawEditDisabled} />
          <input id="hostsQuickDomain" placeholder="${esc(t("hosts_raw_ph_domain"))}" style="flex:1;min-width:200px" ${rawEditDisabled} />
          <button class="btn" id="btnHostsQuickAdd" ${rawEditDisabled}>${esc(t("hosts_raw_quick_add"))}</button>
        </div>
        <textarea id="hostsRawContent" class="hosts-editor" rows="12" spellcheck="false" placeholder="${esc(t("hosts_raw_ph_content"))}" ${canEditRaw ? "" : "readonly"}></textarea>
        <div id="hostsRawFeedback" class="badge inline-feedback ${rawFeedbackClass}">${rawFeedback ? esc(rawFeedback.msg) : ""}</div>
        <div class="toolbar" style="margin-bottom:0">
          <label style="display:flex;align-items:center;gap:5px;font-size:12px;color:var(--muted)"><input id="chkHostsRawBackup" type="checkbox" checked /> ${esc(t("hosts_raw_backup_opt"))}</label>
          <label style="display:flex;align-items:center;gap:5px;font-size:12px;color:var(--muted)"><input id="chkHostsRawFlush" type="checkbox" checked /> ${esc(t("hosts_raw_flush_opt"))}</label>
          <button class="btn btn-primary" id="btnHostsRawSave" ${rawEditDisabled}>${esc(t("hosts_raw_save"))}</button>
        </div>
      </div>
      <div class="card">
        <h3 style="margin-bottom:12px">${esc(t("backups_title"))}</h3>
        <table><thead><tr><th>${esc(t("th_backup_id"))}</th><th>${esc(t("th_time"))}</th><th>${esc(t("th_size"))}</th><th>${esc(t("th_actions"))}</th></tr></thead><tbody>${backupRows || `<tr><td colspan="4" style="color:var(--muted)">${esc(t("backups_empty"))}</td></tr>`}</tbody></table>
      </div>`;
    if ($("hostsRawContent")) {
      $("hostsRawContent").value = state.hostsRawDraft !== null ? state.hostsRawDraft : (rawDoc?.content || "");
    }
    markDirtyOnInput(["hostsQuickIp", "hostsQuickDomain"]);
    if ($("hostsRawContent")) {
      const markHostsRawDirty = () => {
        state.hostsRawDirty = true;
        state.viewFormDirty = true;
      };
      $("hostsRawContent").addEventListener("input", markHostsRawDirty);
      $("hostsRawContent").addEventListener("change", markHostsRawDirty);
    }
    const setHostsRawFeedback = (msg, levelOrErr) => {
      if (!msg) {
        applyHostsRawFeedbackDOM(null);
        return;
      }
      const level = levelOrErr === true || levelOrErr === "fail" || levelOrErr === "err"
        ? "fail"
        : (levelOrErr === "warn" ? "warn" : "ok");
      applyHostsRawFeedbackDOM({ msg, level, isErr: level === "fail" });
    };
    const saveModes = async (field) => {
      try {
        const patch = { expectedVersion: state.snapshot?.configVersion };
        if (field === "hostsOptimize") {
          patch.hostsOptimize = $("chkHostsOpt").checked;
        } else if (field === "sniGuard") {
          patch.sniGuard = $("chkSniGuard").checked;
        } else {
          patch.hostsOptimize = $("chkHostsOpt").checked;
          patch.sniGuard = $("chkSniGuard").checked;
        }
        await api("PATCH", "/api/v1/config", patch);
        await loadSnapshot();
        toast(t("toast_modes_updated"));
      } catch (e) { toast(e.message, true); }
    };
    $("chkHostsOpt").onchange = () => saveModes("hostsOptimize");
    $("chkSniGuard").onchange = () => saveModes("sniGuard");
    $("btnHostsRawLoad").onclick = async () => {
      try {
        const doc = await loadHostsRaw();
        state.hostsRawDirty = false;
        state.viewFormDirty = hasAnyDirtyForm();
        setHostsRawFeedback("", false);
        if ($("hostsRawContent")) $("hostsRawContent").value = doc?.content || "";
        toast(t("toast_hosts_raw_loaded"));
        if (W.renderView) W.renderView();
      } catch (e) {
        setHostsRawFeedback(e.message, true);
        toast(e.message, true);
      }
    };
    $("btnHostsQuickAdd").onclick = () => {
      if (!state.hostsRaw) {
        const msg = t("hosts_raw_reload_required");
        setHostsRawFeedback(msg, true);
        toast(msg, true);
        return;
      }
      if (state.hostsRawStale) {
        const msg = t("hosts_raw_stale_reload_required");
        setHostsRawFeedback(msg, true);
        toast(msg, true);
        return;
      }
      if (!state.hostsRaw.writable) {
        const msg = t("hosts_raw_readonly_error");
        setHostsRawFeedback(msg, true);
        toast(msg, true);
        return;
      }
      const ip = ($("hostsQuickIp")?.value || "").trim();
      const domain = ($("hostsQuickDomain")?.value || "").trim();
      if (!isValidHostsIP(ip) || !isValidHostsDomain(domain)) {
        const msg = t("hosts_raw_quick_invalid");
        setHostsRawFeedback(msg, true);
        toast(msg, true);
        return;
      }
      const ta = $("hostsRawContent");
      const cur = ta ? String(ta.value || "") : "";
      const sep = cur.includes("\r\n") ? "\r\n" : "\n";
      const prefix = cur && !cur.endsWith("\n") ? cur + sep : cur;
      if (ta) ta.value = prefix + `${ip} ${domain}${sep}`;
      if ($("hostsQuickIp")) $("hostsQuickIp").value = "";
      if ($("hostsQuickDomain")) $("hostsQuickDomain").value = "";
      state.hostsRawDirty = true;
      state.viewFormDirty = true;
      setHostsRawFeedback(t("hosts_raw_quick_added", { ip, domain }), false);
    };
    $("btnHostsRawSave").onclick = async () => {
      if (!state.hostsRaw) {
        const msg = t("hosts_raw_reload_required");
        setHostsRawFeedback(msg, true);
        toast(msg, true);
        return;
      }
      if (state.hostsRawStale) {
        const msg = t("hosts_raw_stale_reload_required");
        setHostsRawFeedback(msg, true);
        toast(msg, true);
        return;
      }
      if (!state.hostsRaw.writable) {
        const msg = t("hosts_raw_readonly_error");
        setHostsRawFeedback(msg, true);
        toast(msg, true);
        return;
      }
      const expectedDigest = String(state.hostsRaw.digest || "").trim();
      if (!expectedDigest) {
        const msg = t("hosts_raw_reload_required");
        setHostsRawFeedback(msg, true);
        toast(msg, true);
        return;
      }
      try {
        const content = $("hostsRawContent") ? String($("hostsRawContent").value || "") : "";
        const payload = {
          content,
          expectedDigest,
          createBackup: $("chkHostsRawBackup") ? Boolean($("chkHostsRawBackup").checked) : true,
          flushDns: $("chkHostsRawFlush") ? Boolean($("chkHostsRawFlush").checked) : true,
        };
        const out = await api("PUT", "/api/v1/hosts/raw", payload);
        const handled = await handleHostsApplyOutcome(out, { action: "manual", editorContent: content });
        if (handled.outcome.committed) {
          await loadSnapshot(Boolean(handled.reloadError));
        }
      } catch (e) {
        setHostsRawFeedback(e.message, true);
        toast(e.message, true);
      }
    };
    if ($("btnHostsFlush")) {
      $("btnHostsFlush").onclick = async () => {
        try {
          const res = await api("POST", "/api/v1/hosts/flush", {});
          const st = res?.status || "ok";
          toast(t("toast_hosts_flushed", { status: st }), st === "failed");
        } catch (e) { toast(e.message, true); }
      };
    }
    root.querySelectorAll("[data-view-backup]").forEach((b) => {
      b.onclick = async () => {
        const id = b.dataset.viewBackup;
        try {
          const doc = await api("GET", `/api/v1/hosts/backups/${encodeURIComponent(id)}`);
          const sub = `${formatTimestamp(doc?.createdAt) || "-"} · ${Number(doc?.sizeBytes || 0)} B`;
          if (W.openTextModal) W.openTextModal(t("backups_view_title", { id }), sub, doc?.content || "");
        } catch (e) { toast(e.message, true); }
      };
    });
    root.querySelectorAll("[data-restore-backup]").forEach((b) => {
      b.onclick = async () => {
        const id = b.dataset.restoreBackup;
        if (!confirm(t("backups_restore_confirm", { id }))) return;
        try {
          const out = await api("POST", `/api/v1/hosts/restore/${encodeURIComponent(id)}`, {});
          const handled = await handleHostsApplyOutcome(out, { action: "backup_restore" });
          if (handled.outcome.committed) {
            await loadSnapshot(Boolean(handled.reloadError));
          }
        } catch (e) { toast(e.message, true); }
      };
    });
  }

  function renderRulesView(root) {
    const snapshot = state.snapshot;
    const rules = asArray(snapshot.rules);
    const groups = asArray(snapshot.groups);
    const grpBtns = groups.map((g) => `
      <div style="display:flex;align-items:center;gap:6px;background:var(--panel-alt);padding:6px 10px;border-radius:8px;border:1px solid var(--border)">
        <span><strong>${esc(g.name)}</strong> (${esc(g.enabled)}/${esc(g.total)})</span>
        <button class="btn btn-sm" data-grp-on="${esc(g.name)}">${esc(t("btn_on"))}</button>
        <button class="btn btn-sm" data-grp-off="${esc(g.name)}">${esc(t("btn_off"))}</button>
      </div>`).join("");
    const rows = rules.map((r) => {
      const doms = asArray(r.domains);
      return `
      <tr>
        <td><input type="checkbox" ${r.enabled ? "checked" : ""} data-toggle-rule="${esc(r.id)}" /></td>
        <td><strong>${esc(r.name)}</strong>${r.builtin ? ` <span class="badge" style="font-size:10px">${esc(t("rules_builtin_badge"))}</span>` : ""}<div style="font-size:11px;color:var(--muted)">${esc(r.id)}</div></td>
        <td>${esc(r.group)}</td>
        <td><code>${esc(doms.slice(0, 3).join(", "))}${doms.length > 3 ? ` +${esc(doms.length - 3)}` : ""}</code></td>
        <td style="white-space:nowrap">
          <button class="btn btn-sm" data-edit-rule="${esc(r.id)}">${esc(t("rules_edit_btn"))}</button>
          ${r.builtin ? `<button class="btn btn-sm" data-reset-rule="${esc(r.id)}">${esc(t("rules_reset_btn"))}</button>` : ""}
          <button class="btn btn-sm btn-danger" data-del-rule="${esc(r.id)}">${esc(t("rules_del_btn"))}</button>
        </td>
      </tr>`;
    }).join("");
    root.innerHTML = `
      <div class="card">
        <div style="display:flex;justify-content:space-between;align-items:center;margin-bottom:10px;flex-wrap:wrap;gap:8px">
          <h3>${esc(t("rules_groups_title"))}</h3>
          <div style="display:flex;gap:8px;flex-wrap:wrap">
            <button class="btn btn-sm" id="btnRulesEnableAll">${esc(t("rules_enable_all"))}</button>
            <button class="btn btn-sm" id="btnRulesDisableAll">${esc(t("rules_disable_all"))}</button>
            <button class="btn btn-sm" id="btnRulesResetAll">${esc(t("rules_reset_all_btn"))}</button>
            <button class="btn" id="btnRuleImport">${esc(t("rules_import_btn"))}</button>
            <button class="btn" id="btnRuleExport">${esc(t("rules_export_btn"))}</button>
          </div>
        </div>
        <div class="toolbar" style="flex-wrap:wrap;gap:8px">
          <input id="ruleId" placeholder="${esc(t("rules_ph_id"))}" style="width:140px" />
          <input id="ruleName" placeholder="${esc(t("rules_ph_name"))}" style="width:150px" />
          <input id="ruleGroup" placeholder="${esc(t("rules_ph_group"))}" style="width:130px" />
          <input id="ruleDomains" placeholder="${esc(t("rules_ph_domains"))}" style="flex:1;min-width:220px" />
          <input id="ruleResolveDomains" placeholder="${esc(t("rules_ph_resolve_domains"))}" style="width:200px" />
          <input id="ruleStaticIPs" placeholder="${esc(t("rules_ph_static_ips"))}" style="width:200px" />
          <input id="ruleProbeUrl" placeholder="${esc(t("rules_ph_probe_url"))}" style="width:200px" />
          <input id="rulePort" type="number" min="0" max="65535" placeholder="${esc(t("rules_ph_port"))}" style="width:95px" />
          <label style="display:flex;align-items:center;gap:5px;font-size:12px"><input id="ruleForceCF" type="checkbox" /> ${esc(t("rules_force_cf"))}</label>
          <input id="ruleNote" placeholder="${esc(t("rules_ph_note"))}" style="width:160px" />
          <button class="btn btn-primary" id="btnRuleSave">${esc(t("rules_save_btn"))}</button>
        </div>
        <div class="toolbar">${grpBtns}</div>
        <table><thead><tr><th>${esc(t("th_on"))}</th><th>${esc(t("th_rule"))}</th><th>${esc(t("th_group"))}</th><th>${esc(t("th_domains"))}</th><th>${esc(t("th_actions"))}</th></tr></thead><tbody>${rows}</tbody></table>
      </div>`;
    markDirtyOnInput(["ruleId", "ruleName", "ruleGroup", "ruleDomains", "ruleResolveDomains", "ruleStaticIPs", "ruleProbeUrl", "rulePort", "ruleForceCF", "ruleNote"]);
    $("btnRulesEnableAll").onclick = async () => {
      try {
        await api("POST", "/api/v1/rules/group-toggle", { group: "*", enabled: true });
        await loadSnapshot();
        toast(t("toast_rules_all_enabled"));
      } catch (e) { toast(e.message, true); }
    };
    $("btnRulesDisableAll").onclick = async () => {
      try {
        await api("POST", "/api/v1/rules/group-toggle", { group: "*", enabled: false });
        await loadSnapshot();
        toast(t("toast_rules_all_disabled"));
      } catch (e) { toast(e.message, true); }
    };
    $("btnRulesResetAll").onclick = async () => {
      if (!confirm(t("rules_reset_all_confirm"))) return;
      try {
        await api("POST", "/api/v1/rules/reset-builtins", {});
        toast(t("toast_rules_reset_all"));
        await loadSnapshot();
      } catch (e) { toast(e.message, true); }
    };
    $("btnRuleImport").onclick = W.openImportRulesModal;
    $("btnRuleExport").onclick = async () => {
      try {
        const yamlText = await api("GET", "/api/v1/rules/export", undefined, { rawText: true });
        downloadFile("networkhelper-rules.yaml", yamlText, "text/yaml;charset=utf-8");
      } catch (e) { toast(e.message, true); }
    };
    $("btnRuleSave").onclick = async () => {
      try {
        const id = $("ruleId").value.trim();
        const name = $("ruleName").value.trim();
        const group = $("ruleGroup").value.trim() || "Custom";
        const doms = $("ruleDomains").value.split(",").map((s) => s.trim()).filter(Boolean);
        const resolveDomains = ($("ruleResolveDomains")?.value || "").split(",").map((s) => s.trim()).filter(Boolean);
        const staticIPs = $("ruleStaticIPs").value.split(",").map((s) => s.trim()).filter(Boolean);
        const probeUrl = ($("ruleProbeUrl")?.value || "").trim();
        const rawPort = String($("rulePort")?.value ?? "").trim();
        const port = rawPort === "" ? 0 : Number(rawPort);
        if (!Number.isInteger(port) || port < 0 || port > 65535) {
          toast("Invalid port (0-65535)", true);
          return;
        }
        const forceCloudflare = Boolean($("ruleForceCF")?.checked);
        const note = $("ruleNote").value.trim();
        const existing = rules.find((x) => x.id === id);
        if (existing) {
          await api("PATCH", `/api/v1/rules/${encodeURIComponent(id)}`, { name, group, domains: doms, resolveDomains, staticIPs, probeUrl, port, forceCloudflare, note });
        } else {
          await api("POST", "/api/v1/rules", { id, name, group, enabled: true, domains: doms, resolveDomains, staticIPs, probeUrl, port, forceCloudflare, note });
        }
        state.viewFormDirty = false;
        toast(t("toast_rule_saved"));
        await loadSnapshot();
      } catch (e) { toast(e.message, true); }
    };
    root.querySelectorAll("[data-toggle-rule]").forEach((cb) => {
      cb.onchange = async () => {
        try {
          await api("PATCH", `/api/v1/rules/${encodeURIComponent(cb.dataset.toggleRule)}`, { enabled: cb.checked });
          await loadSnapshot();
        } catch (e) { toast(e.message, true); }
      };
    });
    root.querySelectorAll("[data-edit-rule]").forEach((b) => {
      b.onclick = () => {
        const r = rules.find((x) => x.id === b.dataset.editRule);
        if (!r) return;
        $("ruleId").value = r.id || "";
        $("ruleName").value = r.name || "";
        $("ruleGroup").value = r.group || "";
        $("ruleDomains").value = asArray(r.domains).join(", ");
        if ($("ruleResolveDomains")) $("ruleResolveDomains").value = asArray(r.resolveDomains).join(", ");
        $("ruleStaticIPs").value = asArray(r.staticIPs).join(", ");
        if ($("ruleProbeUrl")) $("ruleProbeUrl").value = r.probeUrl || "";
        if ($("rulePort")) $("rulePort").value = r.port ? String(r.port) : "";
        if ($("ruleForceCF")) $("ruleForceCF").checked = Boolean(r.forceCloudflare);
        $("ruleNote").value = r.note || "";
        state.viewFormDirty = true;
        $("ruleName").focus();
      };
    });
    root.querySelectorAll("[data-reset-rule]").forEach((b) => {
      b.onclick = async () => {
        const id = b.dataset.resetRule;
        if (!confirm(t("rules_reset_confirm", { id }))) return;
        try {
          await api("POST", `/api/v1/rules/${encodeURIComponent(id)}/reset`, {});
          toast(t("toast_rule_reset", { id }));
          await loadSnapshot();
        } catch (e) { toast(e.message, true); }
      };
    });
    root.querySelectorAll("[data-del-rule]").forEach((b) => {
      b.onclick = async () => {
        const id = b.dataset.delRule;
        if (!confirm(t("rules_del_confirm", { id }))) return;
        try {
          await api("DELETE", `/api/v1/rules/${encodeURIComponent(id)}`);
          toast(t("toast_rule_deleted"));
          await loadSnapshot();
        } catch (e) { toast(e.message, true); }
      };
    });
    root.querySelectorAll("[data-grp-on]").forEach((b) => {
      b.onclick = async () => {
        try { await api("POST", "/api/v1/rules/group-toggle", { group: b.dataset.grpOn, enabled: true }); await loadSnapshot(); }
        catch (e) { toast(e.message, true); }
      };
    });
    root.querySelectorAll("[data-grp-off]").forEach((b) => {
      b.onclick = async () => {
        try { await api("POST", "/api/v1/rules/group-toggle", { group: b.dataset.grpOff, enabled: false }); await loadSnapshot(); }
        catch (e) { toast(e.message, true); }
      };
    });
  }

  function renderSubscriptionsView(root) {
    const subs = asArray(state.snapshot.subscriptions);
    const rows = subs.map((s) => `
      <tr>
        <td><input type="checkbox" ${s.enabled ? "checked" : ""} data-sub-toggle="${esc(s.id)}" /></td>
        <td><strong>${esc(s.name || s.id)}</strong><div style="font-size:11px;color:var(--muted)">${esc(s.id)} ${s.groupPrefix ? `· ${esc(s.groupPrefix)}` : ""}</div></td>
        <td><code style="font-size:11px">${esc(s.url)}</code></td>
        <td>${s.updateIntervalSec > 0 ? `${esc(s.updateIntervalSec)}s` : esc(t("subs_manual"))} · ${esc(s.autoApply ? t("subs_auto_label") : t("subs_pull_label"))}</td>
        <td>${esc(s.ruleCount || 0)}</td>
        <td>${s.lastError ? `<span class="badge fail">${esc(s.lastError)}</span>` : `<span class="badge ok">${esc(isValidTimestamp(s.lastSuccessAt) ? formatTimestamp(s.lastSuccessAt) : t("subs_ready"))}</span>`}</td>
        <td style="white-space:nowrap">
          <button class="btn btn-sm" data-sub-edit="${esc(s.id)}">${esc(t("subs_edit_btn"))}</button>
          <button class="btn btn-sm" data-sub-prev="${esc(s.id)}">${esc(t("subs_preview_btn"))}</button>
          <button class="btn btn-sm btn-primary" data-sub-sync="${esc(s.id)}">${esc(t("subs_sync_btn"))}</button>
          <button class="btn btn-sm btn-danger" data-sub-del="${esc(s.id)}">${esc(t("subs_del_btn"))}</button>
        </td>
      </tr>`).join("");
    root.innerHTML = `
      <div class="card">
        <div style="display:flex;justify-content:space-between;align-items:center;margin-bottom:12px">
          <h3>${esc(t("subs_title"))}</h3>
          <button class="btn btn-primary" id="btnSubSyncAll">${esc(t("subs_sync_all"))}</button>
        </div>
        <div class="toolbar" style="flex-wrap:wrap;gap:8px;margin-bottom:14px">
          <input id="subId" placeholder="${esc(t("subs_ph_id"))}" style="width:130px" />
          <input id="subName" placeholder="${esc(t("subs_ph_name"))}" style="width:130px" />
          <input id="subUrl" placeholder="${esc(t("subs_ph_url"))}" style="min-width:220px;flex:1" />
          <input id="subInt" type="number" value="3600" min="0" max="2592000" style="width:85px" />
          <input id="subPrefix" placeholder="${esc(t("subs_ph_prefix"))}" style="width:105px" />
          <input id="subSha" placeholder="${esc(t("subs_ph_sha256"))}" style="width:170px" />
          <input id="subPubKey" placeholder="${esc(t("subs_ph_ed25519_pub"))}" style="width:170px" />
          <input id="subSig" placeholder="${esc(t("subs_ph_ed25519_sig"))}" style="width:170px" />
          <label style="display:flex;align-items:center;gap:5px"><input id="subAuto" type="checkbox" checked /> ${esc(t("subs_auto_apply"))}</label>
          <button class="btn btn-primary" id="btnSubAdd">${esc(t("subs_save"))}</button>
        </div>
        <table><thead><tr><th>${esc(t("th_on"))}</th><th>${esc(t("th_sub_name"))}</th><th>${esc(t("th_cloud_url"))}</th><th>${esc(t("th_schedule"))}</th><th>${esc(t("th_rules"))}</th><th>${esc(t("th_status"))}</th><th>${esc(t("th_actions"))}</th></tr></thead><tbody>${rows || `<tr><td colspan="7" style="color:var(--muted)">${esc(t("subs_empty"))}</td></tr>`}</tbody></table>
      </div>`;
    markDirtyOnInput(["subId", "subName", "subUrl", "subInt", "subPrefix", "subSha", "subPubKey", "subSig", "subAuto"]);
    $("btnSubAdd").onclick = async () => {
      try {
        const id = $("subId").value.trim();
        const rawInt = String($("subInt").value ?? "").trim();
        const updateIntervalSec = rawInt === "" ? 0 : Number(rawInt);
        if (!Number.isInteger(updateIntervalSec) || (updateIntervalSec !== 0 && (updateIntervalSec < 60 || updateIntervalSec > 2592000))) {
          toast(t("err_sub_interval_range"), true);
          return;
        }
        const body = {
          name: $("subName").value.trim(),
          url: $("subUrl").value.trim(),
          updateIntervalSec,
          autoApply: $("subAuto").checked,
          groupPrefix: $("subPrefix").value.trim(),
          expectedSha256: $("subSha").value.trim(),
          ed25519PublicKey: $("subPubKey").value.trim(),
          signature: $("subSig").value.trim(),
        };
        const existing = subs.find((x) => x.id === id);
        if (existing) {
          await api("PATCH", `/api/v1/subscriptions/${encodeURIComponent(id)}`, body);
        } else {
          await api("POST", "/api/v1/subscriptions", { id, enabled: true, ...body });
        }
        state.viewFormDirty = false;
        toast(t("toast_sub_saved"));
        await loadSnapshot();
      } catch (e) { toast(e.message, true); }
    };
    $("btnSubSyncAll").onclick = async () => {
      try {
        const res = await api("POST", "/api/v1/subscriptions/sync-all", {});
        toast(`Synced ${asArray(res).length}`);
        await loadSnapshot();
      } catch (e) { toast(e.message, true); }
    };
    root.querySelectorAll("[data-sub-toggle]").forEach((cb) => {
      cb.onchange = async () => {
        try { await api("PATCH", `/api/v1/subscriptions/${encodeURIComponent(cb.dataset.subToggle)}`, { enabled: cb.checked }); await loadSnapshot(); }
        catch (e) { toast(e.message, true); }
      };
    });
    root.querySelectorAll("[data-sub-edit]").forEach((b) => {
      b.onclick = () => {
        const s = subs.find((x) => x.id === b.dataset.subEdit);
        if (!s) return;
        $("subId").value = s.id || "";
        $("subName").value = s.name || "";
        $("subUrl").value = s.url || "";
        $("subInt").value = s.updateIntervalSec ?? 3600;
        $("subPrefix").value = s.groupPrefix || "";
        $("subSha").value = s.expectedSha256 || "";
        $("subPubKey").value = s.ed25519PublicKey || "";
        $("subSig").value = s.signature || "";
        $("subAuto").checked = !!s.autoApply;
        state.viewFormDirty = true;
        $("subName").focus();
      };
    });
    root.querySelectorAll("[data-sub-prev]").forEach((b) => {
      b.onclick = async () => {
        try {
          const prev = await api("POST", `/api/v1/subscriptions/${encodeURIComponent(b.dataset.subPrev)}/preview`, {});
          W.openSubPreviewModal(prev);
        } catch (e) { toast(e.message, true); }
      };
    });
    root.querySelectorAll("[data-sub-sync]").forEach((b) => {
      b.onclick = async () => {
        try {
          const r = await api("POST", `/api/v1/subscriptions/${encodeURIComponent(b.dataset.subSync)}/sync`, { force: true });
          toast(`${r.subscriptionId}: ${r.ruleCount} (applied=${r.applied})`);
          await loadSnapshot();
        } catch (e) { toast(e.message, true); }
      };
    });
    root.querySelectorAll("[data-sub-del]").forEach((b) => {
      b.onclick = () => {
        W.openDeleteSubModal(b.dataset.subDel);
      };
    });
  }

  function renderResultsView(root) {
    const rows = asArray(state.snapshot.lastResults).map((r) => `
      <tr>
        <td><strong>${esc(r.ruleName)}</strong></td>
        <td><span class="badge ${r.sniBlocked ? "fail" : r.status === "ok" || r.status === "reused" ? "ok" : "warn"}">${esc(r.status)}</span></td>
        <td><code>${esc(r.selectedIp || "-")}</code></td>
        <td>${esc(fmtMs(r.bestLatencyMs))}</td>
        <td>${esc(fmtMs(r.jitterMs))}</td>
        <td>${esc(r.reason || (r.cloudflareActive ? "CF Edge" : ""))}</td>
      </tr>`).join("");
    root.innerHTML = `<div class="card"><h3 style="margin-bottom:12px">${esc(t("results_title"))}</h3><table><thead><tr><th>${esc(t("th_rule"))}</th><th>${esc(t("th_status"))}</th><th>${esc(t("th_best_ip"))}</th><th>${esc(t("th_latency"))}</th><th>${esc(t("th_jitter"))}</th><th>${esc(t("th_notes"))}</th></tr></thead><tbody>${rows || `<tr><td colspan="6" style="color:var(--muted)">${esc(t("results_empty"))}</td></tr>`}</tbody></table></div>`;
  }

  function renderResolversView(root) {
    const rows = asArray(state.resolverBench).map((n) => `<tr><td>${esc(n.name)}</td><td>${esc(String(n.type || "").toUpperCase())}</td><td><code>${esc(n.address)}</code></td><td><span class="badge ${n.success ? "ok" : "fail"}">${n.success ? "OK" : "FAIL"}</span></td><td>${esc(fmtMs(n.latencyMs))}</td><td>${esc(asArray(n.ips).join(", ") || n.error || "-")}</td></tr>`).join("");
    const dnsRes = state.dnsResolveResult;
    const dnsResHtml = dnsRes
      ? `<div id="dnsResolveOutput" style="margin-top:10px;font-size:13px">
          <span class="badge ok">${esc(dnsRes.domain || "")}</span>
          <span style="margin-left:8px;color:var(--muted)">${esc(Number(dnsRes.durationMs || 0))} ms${dnsRes.systemFallback ? " · system fallback" : ""}</span>
          <div style="margin-top:6px"><code>${esc(asArray(dnsRes.ips).join(", ") || "-")}</code></div>
        </div>`
      : `<div id="dnsResolveOutput" style="margin-top:8px;color:var(--muted);font-size:12px"></div>`;
    root.innerHTML = `
      <div class="card" style="margin-bottom:14px">
        <div class="toolbar">
          <input id="benchDomain" value="store.steampowered.com" />
          <button class="btn btn-primary" id="btnRunBench">${esc(t("resolvers_bench_btn"))}</button>
        </div>
        <table><thead><tr><th>${esc(t("th_name"))}</th><th>${esc(t("th_type"))}</th><th>${esc(t("th_address"))}</th><th>${esc(t("th_status"))}</th><th>${esc(t("th_latency"))}</th><th>${esc(t("th_result_err"))}</th></tr></thead><tbody>${rows || `<tr><td colspan="6" style="color:var(--muted)">${esc(t("resolvers_empty"))}</td></tr>`}</tbody></table>
      </div>
      <div class="card">
        <h3 style="margin-bottom:10px">${esc(t("dns_resolve_title"))}</h3>
        <div class="toolbar" style="margin-bottom:0;flex-wrap:wrap;gap:8px">
          <input id="dnsResolveDomain" placeholder="${esc(t("dns_resolve_ph"))}" style="min-width:220px;flex:1" />
          <label style="display:flex;align-items:center;gap:5px;font-size:12px"><input id="dnsResolveFresh" type="checkbox" /> ${esc(t("dns_resolve_fresh"))}</label>
          <button class="btn btn-primary" id="btnDnsResolve">${esc(t("dns_resolve_btn"))}</button>
          <button class="btn" id="btnDnsCacheClear">${esc(t("dns_cache_clear_btn"))}</button>
        </div>
        ${dnsResHtml}
      </div>`;
    $("btnRunBench").onclick = async () => {
      try {
        await api("POST", "/api/v1/jobs/resolvers", { domain: $("benchDomain").value, source: "webui" });
        toast(t("toast_bench_started"));
      } catch (e) { toast(e.message, true); }
    };
    $("btnDnsResolve").onclick = async () => {
      const domain = ($("dnsResolveDomain")?.value || "").trim();
      if (!domain) return;
      const fresh = Boolean($("dnsResolveFresh")?.checked);
      const q = new URLSearchParams({ domain });
      if (fresh) q.set("fresh", "true");
      try {
        state.dnsResolveResult = await api("GET", `/api/v1/dns/resolve?${q.toString()}`);
        W.renderView();
      } catch (e) { toast(e.message, true); }
    };
    $("btnDnsCacheClear").onclick = async () => {
      try {
        await api("POST", "/api/v1/dns/cache/clear", {});
        toast(t("toast_dns_cache_cleared"));
      } catch (e) { toast(e.message, true); }
    };
  }

  Object.assign(W, {
    renderOverviewView,
    renderRulesView,
    renderSubscriptionsView,
    renderResultsView,
    renderResolversView,
  });
})();
