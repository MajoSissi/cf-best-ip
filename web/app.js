(() => {
  "use strict";

  const $ = (sel) => document.querySelector(sel);
  const $$ = (sel) => Array.from(document.querySelectorAll(sel));

  const VIEW_TITLES = {
    sub: "订阅",
    results: "结果",
    tasks: "任务",
    sources: "来源",
    settings: "设置",
  };

  const state = {
    overview: null,
    regions: [],
    subType: "cdn",
    selectedRegions: new Set(),
    perRegion: {},
    relayPerRegion: {},
    previewSeq: 0,
    previewTimer: null,
    pollTimer: null,
    view: "sub",
    subs: [],
    subView: "list",
    editingSubId: null,
    taskView: "list",
    tasks: [],
    config: null,
    editingTask: null,
    taskRegions: new Set(),
    resultsRegions: new Set(),
    resultsType: "",
    resultsQuery: "",
    resultsStatus: "",
    resultsMinSpeed: "",
    resultsMaxLatency: "",
    regionPins: [],
    results: { page: 1, pageSize: 50, total: 0, pages: 1, sort: "speed", dir: "desc" },
    sourceList: [],
    sourceQuery: "",
    sourceState: "all",
    sourceType: "",
    sourceGroup: "",
    selectedSources: new Set(),
    sourceSig: "",
  };

  const esc = (s) => String(s ?? "").replace(/[&<>"']/g, (c) => ({
    "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;",
  }[c]));

  async function api(path, opts) {
    const res = await fetch(path, opts);
    let data = null;
    try { data = await res.json(); } catch { /* ignore */ }
    if (!res.ok) {
      throw new Error((data && data.error) || `请求失败 (${res.status})`);
    }
    return data;
  }

  let toastTimer = null;
  function toast(msg) {
    const el = $("#toast");
    el.textContent = msg;
    el.classList.add("show");
    clearTimeout(toastTimer);
    toastTimer = setTimeout(() => el.classList.remove("show"), 2200);
  }

  async function copyText(text, okMsg) {
    try {
      await navigator.clipboard.writeText(text);
      toast(okMsg);
      return;
    } catch { /* fall through */ }
    const ta = document.createElement("textarea");
    ta.value = text;
    ta.setAttribute("readonly", "");
    ta.style.position = "fixed";
    ta.style.opacity = "0";
    document.body.appendChild(ta);
    ta.select();
    try {
      document.execCommand("copy");
      toast(okMsg);
    } catch {
      toast("复制失败，请手动复制");
    }
    ta.remove();
  }

  function hasTime(iso) {
    if (!iso) return false;
    const d = new Date(iso);
    return !Number.isNaN(d.getTime()) && d.getFullYear() > 2000;
  }

  function fmtTime(iso) {
    if (!hasTime(iso)) return "–";
    const d = new Date(iso);
    const now = Date.now();
    const diff = Math.floor((now - d.getTime()) / 1000);
    if (diff < 0) {
      if (diff > -60) return "即将";
      if (diff > -3600) return `${Math.ceil(-diff / 60)} 分钟后`;
      if (diff > -86400) return `${Math.ceil(-diff / 3600)} 小时后`;
      return d.toLocaleString("zh-CN", { month: "2-digit", day: "2-digit", hour: "2-digit", minute: "2-digit" });
    }
    if (diff < 60) return "刚刚";
    if (diff < 3600) return `${Math.floor(diff / 60)} 分钟前`;
    if (diff < 86400) return `${Math.floor(diff / 3600)} 小时前`;
    return d.toLocaleDateString("zh-CN", { month: "2-digit", day: "2-digit" });
  }

  function fmtDateTime(iso) {
    if (!hasTime(iso)) return "–";
    const d = new Date(iso);
    if (Number.isNaN(d.getTime())) return "–";
    const p = (n) => String(n).padStart(2, "0");
    return `${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}`;
  }

  function regionLabel(code) {
    const r = (state.regions || []).find((x) => x.code === code);
    return r ? r.name : code;
  }

  /* ---------- views ---------- */

  function syncPageActions() {
    const view = state.view;
    const show = (id, on) => {
      const el = $(id);
      if (el) el.hidden = !on;
    };
    show("#btn-new-sub", view === "sub" && state.subView === "list");
    show("#btn-sub-save", view === "sub" && state.subView === "editor");
    show("#btn-sub-back", view === "sub" && state.subView === "editor");
    show("#btn-add-task", view === "tasks" && state.taskView === "list");
    show("#btn-task-save", view === "tasks" && state.taskView === "editor");
    show("#btn-task-back", view === "tasks" && state.taskView === "editor");
    show("#btn-refresh", view === "sources");
    show("#cfg-state", view === "settings");
  }

  function showView(name) {
    if (!VIEW_TITLES[name]) name = "sub";
    state.view = name;
    $$(".nav-item").forEach((b) => b.classList.toggle("on", b.dataset.view === name));
    $$(".view").forEach((v) => v.classList.toggle("on", v.dataset.view === name));
    $("#page-title").textContent = VIEW_TITLES[name];
    if (name === "sub") showSubView(state.subView);
    if (name === "tasks") showTaskView(state.taskView);
    syncPageActions();
    if (name === "results") loadResults();
    if (name === "tasks") loadTasks();
    if (name === "sources") loadSources();
    history.replaceState(null, "", name === "sub" ? location.pathname : `#${name}`);
  }

  /* ---------- overview / status ---------- */

  function renderStatus(ov) {
    const el = $("#status");
    const txt = $("#status-text");
    const st = ov.state || {};
    el.classList.remove("busy", "ok", "err");
    const prog = $("#status-progress");
    const bar = $("#status-progress-bar");
    const taskMetrics = $("#status-task-metrics");

    if (st.sourceRunning) {
      el.classList.add("busy");
      txt.textContent = "正在更新来源…";
      prog.hidden = false;
      prog.classList.add("indeterminate");
      bar.style.width = "";
      taskMetrics.hidden = true;
    } else if (st.taskRunning) {
      el.classList.add("busy");
      const total = st.taskTotal || 0;
      const done = st.taskDone || 0;
      txt.textContent = `正在运行：${st.taskName || "任务"}`;
      prog.hidden = false;
      prog.classList.remove("indeterminate");
      bar.style.width = total > 0 ? `${Math.min(100, Math.round(done / total * 100))}%` : "0%";
      taskMetrics.hidden = false;
      taskMetrics.innerHTML = `<span>进度 <b>${done}/${total}</b></span><span>成功 <b>${st.taskOk || 0}</b></span><span>失败 <b>${st.taskFail || 0}</b></span><span>超时 <b>${st.taskTimeout || 0}</b></span>`;
    } else {
      prog.hidden = true;
      prog.classList.remove("indeterminate");
      taskMetrics.hidden = true;
      const lastRun = [
        ["来源", st.lastSourceAt],
        ["延迟（CDN）", st.lastLatencyAt],
        ["测速（CDN）", st.lastSpeedAt],
        ["延迟（中转）", st.lastRelayAt],
      ].filter(([, t]) => hasTime(t)).sort((a, b) => new Date(b[1]) - new Date(a[1]))[0];
      if (lastRun) {
        el.classList.add("ok");
        txt.textContent = `当前空闲 · ${lastRun[0]} ${fmtTime(lastRun[1])}`;
      } else {
        txt.textContent = "等待首次运行";
      }
    }

    const ok = st.lastSourceOk || 0;
    const fail = st.lastSourceFail || 0;
    const secs = st.lastSourceSecs || 0;
    $("#sc-time").textContent = hasTime(st.lastSourceAt) ? fmtTime(st.lastSourceAt) : "从未更新";
    const cell = (v, k, cls = "") => `<div class="sc-cell"><span class="v ${cls}">${v}</span><span class="k">${k}</span></div>`;
    if (hasTime(st.lastSourceAt)) {
      $("#sc-grid").innerHTML =
        cell(ok, "成功来源", "ok") +
        cell(fail, "失败来源", fail ? "err" : "") +
        cell(st.lastSourceCount || 0, "候选条目") +
        cell(secs ? `${secs.toFixed(1)}s` : "–", "本次耗时");
    } else {
      $("#sc-grid").innerHTML = cell("–", "成功来源") + cell("–", "失败来源") + cell("–", "候选条目") + cell("–", "本次耗时");
    }
    const nextRows = [];
    if (ov.nextSourceAt) {
      nextRows.push(`<div class="sc-next-row"><span>下次来源更新</span><b>${fmtTime(ov.nextSourceAt)}</b></div>`);
    }
    if (ov.nextLatencyAt) {
      nextRows.push(`<div class="sc-next-row"><span>延迟测试（CDN）</span><b>${fmtTime(ov.nextLatencyAt)}</b></div>`);
    }
    if (ov.nextSpeedAt) {
      nextRows.push(`<div class="sc-next-row"><span>测速（CDN）</span><b>${fmtTime(ov.nextSpeedAt)}</b></div>`);
    }
    if (ov.nextRelayAt) {
      nextRows.push(`<div class="sc-next-row"><span>延迟测试（中转）</span><b>${fmtTime(ov.nextRelayAt)}</b></div>`);
    }
    const src = ov.sources || {};
    const enabledLine = `<div class="sc-next-row"><span>启用来源</span><b>${src.enabled || 0} / ${src.total || 0}</b></div>`;
    $("#sc-next").innerHTML = (enabledLine + nextRows.join("")) || "未配置定时更新";

    const anyBusy = !!st.taskRunning || !!st.sourceRunning;
    const stopAll = $("#btn-stop-all");
    if (stopAll) stopAll.disabled = !anyBusy;
    const srcBtn = $("#btn-refresh");
    if (srcBtn) srcBtn.disabled = !!st.sourceRunning;
    $$("#src-list .js-refresh").forEach((b) => { b.disabled = !!st.sourceRunning; });
  }

  function renderStats(ov) {
    $("#stat-tested").textContent = ov.tested ?? 0;
    $("#stat-relay").textContent = ov.relays ?? 0;
    $("#stat-relay-ok").textContent = ov.relaysOk ?? 0;
    $("#stat-latency").textContent = ov.avgLatencyMs ? `${ov.avgLatencyMs.toFixed(0)} ms` : "–";
    $("#stat-speed").textContent = ov.avgSpeedMbps ? `${ov.avgSpeedMbps.toFixed(1)} Mbps` : "–";
  }

  /* ---------- region chips ---------- */

  function regionMatches(r, query) {
    if (!query) return true;
    const q = query.toLowerCase();
    return String(r.name).toLowerCase().includes(q) || String(r.code).toLowerCase().includes(q);
  }

  function regionCount(r) {
    if (state.subType === "relay") return r.relay ?? 0;
    if (state.subType === "all") return `${r.tested ?? 0}/${r.relay ?? 0}`;
    return r.tested ?? 0;
  }

  function chipHTML(r, selected, type) {
    return `<button type="button" class="chip region${selected ? " on" : ""}" data-code="${esc(r.code)}"><span class="nm">${esc(r.name)}</span><span class="n">${regionCount(r)}</span></button>`;
  }

  function fillSubRegions(query) {
    const wrap = $("#region-chips");
    const regions = state.regions || [];
    const allOn = state.selectedRegions.size === 0;
    wrap.innerHTML = `<button class="chip region${allOn ? " on" : ""}" type="button" data-code=""><span class="nm">全部</span></button>` +
      regions.filter((r) => regionMatches(r, query)).map((r) => chipHTML(r, state.selectedRegions.has(r.code))).join("");
  }

  function fillResultRegions(query) {
    const wrap = $("#res-region-chips");
    const regions = state.regions || [];
    wrap.innerHTML = `<button class="chip region${state.resultsRegions.size === 0 ? " on" : ""}" type="button" data-code=""><span class="nm">全部</span></button>` +
      regions.filter((r) => regionMatches(r, query)).map((r) => {
        const n = state.resultsType === "relay" ? (r.relay ?? 0) : state.resultsType === "cdn" ? (r.tested ?? 0) : (r.count ?? 0);
        return `<button type="button" class="chip region${state.resultsRegions.has(r.code) ? " on" : ""}" data-code="${esc(r.code)}"><span class="nm">${esc(r.name)}</span><span class="n">${n}</span></button>`;
      }).join("");
  }

  function renderRegionChips() {
    const regions = state.regions || [];
    const valid = new Set(regions.map((r) => r.code));
    for (const cc of Array.from(state.selectedRegions)) {
      if (!valid.has(cc)) {
        state.selectedRegions.delete(cc);
        delete state.perRegion[cc];
        delete state.relayPerRegion[cc];
      }
    }
    for (const cc of Array.from(state.resultsRegions)) {
      if (!valid.has(cc)) state.resultsRegions.delete(cc);
    }
    fillSubRegions(($("#sub-region-search").value || "").trim());
    fillResultRegions(($("#res-region-search").value || "").trim());
    renderPerRegion();
  }

  function renderPerRegion() {
    const wrap = $("#per-region");
    const codes = Array.from(state.selectedRegions);
    if (codes.length === 0) {
      wrap.innerHTML = "";
      return;
    }
    const relayOnly = state.subType === "relay";
    const store = relayOnly ? state.relayPerRegion : state.perRegion;
    wrap.innerHTML = codes.map((cc) => `
      <div class="per-region-row">
        <span class="nm">${esc(regionLabel(cc))} <span class="cc">${esc(cc)}</span></span>
        <input type="number" min="0" max="1000" data-cc="${esc(cc)}" class="js-rn" value="${esc(store[cc] ?? "")}" placeholder="默认">
      </div>`).join("");
  }

  /* ---------- subscription builder ---------- */

  function syncSubType() {
    $$("#sub-type .seg-item").forEach((b) => b.classList.toggle("on", b.dataset.type === state.subType));
    const showCDN = state.subType !== "relay";
    const showRelay = state.subType !== "cdn";
    $("#sub-cdn-card").hidden = !showCDN;
    $("#sub-relay-card").hidden = !showRelay;
    renderRegionChips();
  }

  function collectRegionQuotaObj(store) {
    const out = {};
    for (const cc of Array.from(state.selectedRegions)) {
      const v = store[cc];
      if (v !== undefined && String(v).trim() !== "") out[cc] = Number(v);
    }
    return out;
  }

  function numValue(sel) {
    const v = $(sel).value.trim();
    return v === "" ? undefined : Number(v);
  }

  function collectConfig() {
    const cfg = { type: state.subType, regions: Array.from(state.selectedRegions) };
    if (state.subType !== "relay") {
      const n = numValue("#sub-cdn-n");
      if (n > 0) cfg.cdnN = n;
      const rn = collectRegionQuotaObj(state.perRegion);
      if (Object.keys(rn).length) cfg.cdnRn = rn;
      const ms = numValue("#sub-cdn-ms");
      if (ms !== undefined) cfg.cdnMs = ms;
      const mbps = numValue("#sub-cdn-mbps");
      if (mbps !== undefined) cfg.cdnMbps = mbps;
      cfg.cdnPorts = $("#sub-cdn-ports").value;
      cfg.cdnSort = $("#sub-cdn-sort").value;
      if ($("#sub-v6").checked) cfg.ipv6 = true;
    }
    if (state.subType !== "cdn") {
      const n = numValue("#sub-relay-n");
      if (n > 0) cfg.relayN = n;
      const rn = collectRegionQuotaObj(state.relayPerRegion);
      if (Object.keys(rn).length) cfg.relayRn = rn;
      const ms = numValue("#sub-relay-ms");
      if (ms !== undefined) cfg.relayMs = ms;
      cfg.relayPorts = $("#sub-relay-ports").value;
      cfg.relaySort = $("#sub-relay-sort").value;
    }
    const fmt = $("#sub-fmt").value.trim();
    if (fmt) cfg.fmt = fmt;
    return cfg;
  }

  function subPublicURL(id) {
    return `${location.origin}/sub/${encodeURIComponent(id)}`;
  }

  function updateSubURLBar() {
    let id = state.editingSubId;
    if (!id) {
      const typed = $("#sub-id").value.trim();
      if (/^[A-Za-z0-9_-]{1,32}$/.test(typed)) id = typed;
    }
    const url = id ? subPublicURL(id) : "";
    $("#sub-url").textContent = url || "保存后生成固定链接";
    const open = $("#open-sub");
    if (url) {
      open.href = url;
      open.hidden = false;
    } else {
      open.href = "#";
      open.hidden = true;
    }
    $("#btn-copy").disabled = !url;
  }

  async function updateSubPreview() {
    const seq = ++state.previewSeq;
    updateSubURLBar();
    if (state.subView !== "editor") return;
    try {
      const res = await api("/api/sub/preview", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(collectConfig()),
      });
      if (seq !== state.previewSeq) return;
      const parts = [];
      if (state.subType !== "relay") parts.push(`CDN ${res.cdn ?? 0} 条`);
      if (state.subType !== "cdn") parts.push(`中转 ${res.relay ?? 0} 条`);
      $("#sub-count").textContent = `将输出 ${res.total} 个节点（${parts.join(" + ")}）`;
      $("#sub-preview").textContent = (res.preview || []).join("\n");
    } catch (e) {
      if (seq !== state.previewSeq) return;
      $("#sub-count").textContent = e.message;
      $("#sub-preview").textContent = "";
    }
  }

  function scheduleSubUpdate() {
    clearTimeout(state.previewTimer);
    state.previewTimer = setTimeout(updateSubPreview, 180);
  }

  function applySubConfig(cfg) {
    state.subType = ["cdn", "relay", "all"].includes(cfg.type) ? cfg.type : "cdn";
    state.selectedRegions = new Set((cfg.regions || []).map((cc) => String(cc).toUpperCase()));
    state.perRegion = {};
    for (const [cc, v] of Object.entries(cfg.cdnRn || {})) state.perRegion[cc.toUpperCase()] = String(v);
    state.relayPerRegion = {};
    for (const [cc, v] of Object.entries(cfg.relayRn || {})) state.relayPerRegion[cc.toUpperCase()] = String(v);
    $("#sub-name").value = cfg.name || "";
    $("#sub-cdn-n").value = cfg.cdnN ?? "";
    $("#sub-relay-n").value = cfg.relayN ?? "";
    $("#sub-cdn-ms").value = cfg.cdnMs ?? "";
    $("#sub-cdn-mbps").value = cfg.cdnMbps ?? "";
    $("#sub-cdn-ports").value = cfg.cdnPorts || "all";
    $("#sub-cdn-sort").value = cfg.cdnSort === "latency" ? "latency" : "speed";
    $("#sub-relay-ms").value = cfg.relayMs ?? "";
    $("#sub-relay-ports").value = cfg.relayPorts || "all";
    $("#sub-relay-sort").value = cfg.relaySort === "source" ? "source" : "latency";
    $("#sub-fmt").value = cfg.fmt || "";
    $("#sub-v6").checked = !!cfg.ipv6;
    syncSubType();
    renderRegionChips();
  }

  async function loadOverview() {
    try {
      const ov = await api("/api/overview");
      state.overview = ov;
      renderStatus(ov);
      renderStats(ov);
      if (JSON.stringify(ov.topRegions || []) !== JSON.stringify(state.regions)) {
        state.regions = ov.topRegions || [];
        renderRegionChips();
      }
      if (state.view === "sub" && state.subView === "editor") updateSubPreview();
      if (state.view === "sources") {
        const st = ov.state || {};
        const sig = `${st.lastSourceAt || ""}|${st.sourceRunning ? 1 : 0}|${(ov.sources || {}).total || 0}`;
        if (sig !== state.sourceSig) {
          state.sourceSig = sig;
          loadSources();
        }
      }
    } catch (e) {
      $("#status-text").textContent = e.message;
      $("#status").classList.add("err");
    }
  }

  /* ---------- subscriptions ---------- */

  function showSubView(v) {
    state.subView = v;
    $("#sub-list-view").hidden = v !== "list";
    $("#sub-editor-view").hidden = v !== "editor";
    syncPageActions();
    if (v === "list") {
      state.editingSubId = null;
      loadSubs();
    }
  }

  function showTaskView(v) {
    state.taskView = v;
    $("#task-list-view").hidden = v !== "list";
    $("#task-editor-view").hidden = v !== "editor";
    if (v === "list") state.editingTask = null;
    syncPageActions();
  }

  async function loadSubs() {
    try {
      state.subs = (await api("/api/subs")) || [];
      renderSubs();
    } catch (e) {
      toast(e.message);
    }
  }

  function subSummary(s) {
    const parts = [];
    if (s.type === "relay") parts.push("中转");
    else if (s.type === "all") parts.push("CDN + 中转");
    else parts.push("CDN");
    const regions = s.regions || [];
    parts.push(regions.length ? regions.join(" ") : "全部地区");
    if (s.type !== "relay") parts.push(`CDN 每地区 ${s.cdnN || 0}`);
    if (s.type !== "cdn") parts.push(`中转 每地区 ${s.relayN || 0}`);
    if (s.fmt) parts.push(`备注 ${s.fmt}`);
    return parts.join(" · ");
  }

  function renderSubs() {
    const wrap = $("#sub-list");
    if (state.subs.length === 0) {
      wrap.innerHTML = `<p class="empty">还没有订阅，点右上角“新建订阅”。</p>`;
      return;
    }
    wrap.innerHTML = state.subs.map((s) => {
      const url = subPublicURL(s.id);
      return `<div class="sub-row" data-id="${esc(s.id)}">
        <div class="sub-main">
          <div class="sub-title">
            <span class="name">${esc(s.name || "未命名订阅")}</span>
            <span class="tag">${esc(s.id)}</span>
          </div>
          <div class="sub-meta">${esc(subSummary(s))}</div>
          <code class="sub-url">${esc(url)}</code>
        </div>
        <div class="sub-ops">
          <button class="btn small js-sub-copy" type="button">复制链接</button>
          <a class="btn small ghost" href="${esc(url)}" target="_blank" rel="noopener">打开</a>
          <button class="btn small ghost js-sub-edit" type="button">编辑</button>
          <button class="btn small ghost danger js-sub-del" type="button">删除</button>
        </div>
      </div>`;
    }).join("");
  }

  function openNewSub() {
    state.editingSubId = null;
    $("#sub-editor-title").textContent = "新建订阅";
    const idInput = $("#sub-id");
    idInput.value = "";
    idInput.readOnly = false;
    idInput.placeholder = "留空自动生成，如 hk-fast";
    applySubConfig({ name: "", type: "cdn", regions: [] });
    showSubView("editor");
    updateSubURLBar();
    scheduleSubUpdate();
  }

  function openEditSub(s) {
    state.editingSubId = s.id;
    $("#sub-editor-title").textContent = "编辑订阅";
    const idInput = $("#sub-id");
    idInput.value = s.id;
    idInput.readOnly = true;
    idInput.placeholder = "";
    applySubConfig(s);
    showSubView("editor");
    updateSubURLBar();
    scheduleSubUpdate();
  }

  async function saveSub() {
    const payload = Object.assign({ name: $("#sub-name").value.trim() }, collectConfig());
    if (!state.editingSubId) {
      const customID = $("#sub-id").value.trim();
      if (customID) payload.id = customID;
    }
    try {
      let saved;
      if (state.editingSubId) {
        saved = await api(`/api/subs/${encodeURIComponent(state.editingSubId)}`, {
          method: "PUT",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify(payload),
        });
      } else {
        saved = await api("/api/subs", {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify(payload),
        });
      }
      toast("已保存");
      state.editingSubId = saved.id;
      showSubView("list");
    } catch (e) {
      toast(e.message);
    }
  }

  /* ---------- results ---------- */

  function renderSortHeaders() {
    $$("#res-table th.sortable").forEach((th) => {
      const active = th.dataset.sort === state.results.sort;
      th.classList.toggle("on", active);
      th.setAttribute("aria-sort", active ? (state.results.dir === "asc" ? "ascending" : "descending") : "none");
      const ind = th.querySelector(".sort-ind");
      if (ind) ind.textContent = active ? (state.results.dir === "asc" ? "↑" : "↓") : "";
    });
  }

  async function loadResults() {
    renderSortHeaders();
    const q = new URLSearchParams();
    q.set("sort", state.results.sort);
    q.set("dir", state.results.dir);
    if (state.resultsType) q.set("type", state.resultsType);
    if (state.resultsStatus) q.set("status", state.resultsStatus);
    if (state.resultsQuery) q.set("q", state.resultsQuery);
    if (state.resultsMinSpeed) q.set("minSpeed", state.resultsMinSpeed);
    if (state.resultsMaxLatency) q.set("maxLatency", state.resultsMaxLatency);
    if (state.resultsRegions.size > 0) {
      q.set("regions", Array.from(state.resultsRegions).join(","));
    }
    q.set("page", String(state.results.page));
    q.set("pageSize", $("#res-page-size").value);
    try {
      const data = await api("/api/results?" + q.toString());
      renderResults(data);
    } catch (e) {
      toast(e.message);
    }
  }

  function renderResults(data) {
    const tbody = $("#res-table tbody");
    const items = data.items || [];
    state.results = { ...state.results, page: data.page, pageSize: data.pageSize, total: data.total, pages: data.pages };
    $("#res-page-info").textContent = data.total
      ? `第 ${data.page} / ${data.pages} 页 · 共 ${data.total} 条`
      : "共 0 条";
    $("#res-prev").disabled = data.page <= 1;
    $("#res-next").disabled = data.page >= data.pages;
    $("#res-page-size").value = String(data.pageSize);
    if (items.length === 0) {
      tbody.innerHTML = `<tr><td colspan="7" class="empty" style="padding-left:20px">还没有符合条件的节点。先更新来源，再测延迟或测速。</td></tr>`;
      return;
    }
    tbody.innerHTML = items.map((r) => {
      const is6 = r.kind === "ipv6" || String(r.ip).includes(":");
      const ip = is6 ? `[${esc(r.ip)}]` : esc(r.ip);
      const reg = r.region ? esc(regionLabel(r.region)) : "其他";
      const cc = r.region || "OT";
      const carrier = r.carrier ? ` <span class="cc">${esc(r.carrier)}</span>` : "";
      const relay = r.kind === "relay";
      const kindBadge = relay
        ? `<span class="badge relay">中转</span>`
        : `<span class="badge cdn">CDN</span>`;
      const lat = relay
        ? (r.relayOk ? `<span class="relay-lat" title="本机到中转的 TCP 建连耗时">${r.relayMs.toFixed(0)} ms</span>` : `<span class="muted">未检测</span>`)
        : (r.latencyOk ? `${r.latencyMs.toFixed(0)} ms` : `<span class="muted">–</span>`);
      const spd = relay
        ? `<span class="muted">–</span>`
        : (r.speedOk ? `${r.speedMbps.toFixed(1)} Mbps` : `<span class="muted">–</span>`);
      return `<tr>
        <td class="ip">${ip}:${r.port}</td>
        <td>${kindBadge}</td>
        <td><span class="reg">${reg}</span><span class="cc">${esc(cc)}</span>${carrier}</td>
        <td class="mono">${lat}</td>
        <td class="mono">${spd}</td>
        <td><span class="src" title="${esc(r.sourceName || "")}">${esc(r.sourceName || "–")}</span></td>
        <td class="mono muted">${fmtDateTime(r.testedAt)}</td>
      </tr>`;
    }).join("");
  }

  /* ---------- sources ---------- */

  async function loadSources() {
    try {
      const list = await api("/api/sources");
      state.sourceList = list || [];
      renderSources();
    } catch (e) {
      toast(e.message);
    }
  }

  function sourceType(s) {
    return s.type === "relay" ? "relay" : "cdn";
  }

  function filteredSources() {
    const q = state.sourceQuery.toLowerCase();
    return (state.sourceList || []).filter((s) => {
      if (state.sourceState === "enabled" && !s.enabled) return false;
      if (state.sourceState === "disabled" && s.enabled) return false;
      if (state.sourceState === "error" && !s.lastError) return false;
      if (state.sourceType && sourceType(s) !== state.sourceType) return false;
      if (state.sourceGroup && (s.group || "") !== state.sourceGroup) return false;
      if (q) {
        const hay = `${s.name} ${s.url} ${sourceType(s)} ${s.group || ""} ${s.format || ""} ${s.region || ""}`.toLowerCase();
        if (!hay.includes(q)) return false;
      }
      return true;
    });
  }

  function renderSourceTypes() {
    const wrap = $("#src-type");
    if (!wrap) return;
    const all = state.sourceList || [];
    const cdn = all.filter((s) => sourceType(s) === "cdn").length;
    const relay = all.length - cdn;
    const chip = (val, label, n) => `<button class="chip${state.sourceType === val ? " on" : ""}" type="button" data-type="${val}">${label} <span class="n">${n}</span></button>`;
    wrap.innerHTML = chip("", "全部", all.length) + chip("cdn", "CDN", cdn) + chip("relay", "中转", relay);
  }

  function renderSourceGroups() {
    const wrap = $("#src-group");
    if (!wrap) return;
    const pool = (state.sourceList || []).filter((s) => !state.sourceType || sourceType(s) === state.sourceType);
    const counts = new Map();
    for (const s of pool) {
      const g = s.group || "";
      counts.set(g, (counts.get(g) || 0) + 1);
    }
    const entries = Array.from(counts.entries()).sort((a, b) => b[1] - a[1]);
    wrap.innerHTML = `<button class="chip${state.sourceGroup === "" ? " on" : ""}" type="button" data-group="">全部 <span class="n">${pool.length}</span></button>` +
      entries.map(([g, n]) => `<button class="chip${state.sourceGroup === g ? " on" : ""}" type="button" data-group="${esc(g)}">${esc(g || "未分组")} <span class="n">${n}</span></button>`).join("");
  }

  function renderSources() {
    const all = state.sourceList || [];
    const valid = new Set(all.map((s) => s.id));
    for (const id of Array.from(state.selectedSources)) {
      if (!valid.has(id)) state.selectedSources.delete(id);
    }
    renderSourceTypes();
    renderSourceGroups();

    const list = filteredSources();
    const visibleIds = list.map((s) => s.id);
    const selAll = $("#src-select-all");
    const selectedVisible = visibleIds.filter((id) => state.selectedSources.has(id)).length;
    if (selAll) {
      selAll.checked = visibleIds.length > 0 && selectedVisible === visibleIds.length;
      selAll.indeterminate = selectedVisible > 0 && selectedVisible < visibleIds.length;
    }
    const selCount = $("#src-selected-count");
    if (selCount) selCount.textContent = `已选 ${state.selectedSources.size} / ${all.length}`;
    for (const id of ["#btn-src-enable", "#btn-src-disable", "#btn-src-delete"]) {
      const b = $(id);
      if (b) b.disabled = state.selectedSources.size === 0;
    }

    const wrap = $("#src-list");
    if (list.length === 0) {
      wrap.innerHTML = `<p class="empty">${all.length ? "没有符合筛选条件的来源。" : "还没有来源，在上方添加一个地址开始。"}</p>`;
      return;
    }
    const st = (state.overview && state.overview.state) || {};
    wrap.innerHTML = list.map((s) => {
      const when = hasTime(s.lastCheck) ? s.lastCheck : s.lastFetch;
      const result = s.lastError
        ? `<span class="meta err" title="${esc(s.lastError)}">失败：${esc(s.lastError)}</span>`
        : `<span class="meta">成功</span>`;
      const typ = sourceType(s);
      const tags = [
        `<span class="badge ${typ}">${typ === "relay" ? "中转" : "CDN"}</span>`,
        s.group ? `<span class="tag">${esc(s.group)}</span>` : "",
        s.format ? `<span class="tag">${esc(s.format)}</span>` : "",
        s.region ? `<span class="tag">${esc(s.region)}</span>` : "",
      ].join("");
      const selected = state.selectedSources.has(s.id);
      return `<div class="src-row${s.enabled ? "" : " src-off"}${selected ? " selected" : ""}" data-id="${esc(s.id)}">
        <div class="src-col src-main">
          <span class="src-title">
            <input type="checkbox" class="js-sel" ${selected ? "checked" : ""} aria-label="选择 ${esc(s.name)}">
            <label class="switchwrap"><input type="checkbox" class="switch js-toggle" ${s.enabled ? "checked" : ""} aria-label="启用 ${esc(s.name)}"></label>
            <span class="name">${esc(s.name)}</span>${tags}
          </span>
          <span class="url" title="${esc(s.url)}">${esc(s.url)}</span>
        </div>
        <div class="src-col src-state">
          <span class="meta">上次更新 ${esc(fmtDateTime(when))}</span>
          ${result}
        </div>
        <div class="src-col src-count">
          <span class="count">${s.count || 0}</span>
          <span class="meta">条</span>
        </div>
        <div class="src-col src-ops">
          <button class="btn small ghost js-refresh" type="button" ${st.sourceRunning ? "disabled" : ""}>更新</button>
          <button class="btn small ghost js-preview" type="button">预览</button>
          <button class="btn small ghost danger js-del" type="button">删除</button>
        </div>
      </div>`;
    }).join("");
  }

  async function previewSource(query, body) {
    try {
      const data = body
        ? await api("/api/sources/preview", {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify(body),
        })
        : await api("/api/sources/preview" + query);
      openPreview(data);
    } catch (e) {
      openPreview({ ok: false, error: e.message });
    }
  }

  function openPreview(data) {
    const modal = $("#preview-modal");
    modal.hidden = false;
    if (!data || !data.ok) {
      $("#preview-meta").textContent = `预览失败：${(data && data.error) || "未知错误"}`;
      $("#preview-samples").textContent = "";
      $("#preview-raw").textContent = "";
      return;
    }
    const sourceLabel = data.cached ? "本地缓存" : "在线抓取";
    const lineInfo = data.lineCount ? `${data.lineCount} 行 · ` : "";
    $("#preview-meta").textContent = `${sourceLabel} · 解析出 ${data.count} 条节点 · ${lineInfo}${data.size} 字节`;
    $("#preview-samples").textContent = data.count
      ? (data.samples || []).map((p) => {
        const addr = String(p.ip).includes(":") ? `[${p.ip}]:${p.port}` : `${p.ip}:${p.port}`;
        const tags = [p.kind, p.regionHint, p.carrier || p.tag].filter(Boolean).join(" ");
        return addr + (tags ? ` # ${tags}` : "");
      }).join("\n")
      : "没有解析出有效节点。";
    $("#preview-raw").textContent = (data.rawLines || []).join("\n") || "（空）";
  }

  function closePreview() {
    $("#preview-modal").hidden = true;
  }

  /* ---------- settings ---------- */

  const cfgEls = () => $$("[data-cfg]");

  function syncModeFields() {
    $$("select[data-job]").forEach((sel) => {
      const job = sel.dataset.job;
      const mode = sel.value;
      $$(`.mode-field[data-job="${job}"]`).forEach((el) => {
        el.hidden = el.dataset.mode !== mode;
      });
    });
  }

  async function loadConfig() {
    try {
      const cfg = await api("/api/config");
      state.config = cfg;
      for (const el of cfgEls()) {
        const key = el.dataset.cfg;
        if (!(key in cfg)) continue;
        if (el.type === "checkbox") el.checked = !!cfg[key];
        else el.value = cfg[key] ?? "";
      }
      state.regionPins = String(cfg.regionPins || "")
        .split(/[,，\s]+/)
        .map((s) => s.trim())
        .filter(Boolean);
      renderRegionPins();
      syncModeFields();
      if (state.view === "sub") scheduleSubUpdate();
    } catch (e) {
      toast(e.message);
    }
  }

  function syncRegionPins() {
    const hidden = $("#cfg-region-pins");
    if (hidden) hidden.value = state.regionPins.map((s) => s.trim()).filter(Boolean).join(", ");
    scheduleCfgSave();
  }

  function renderRegionPins() {
    const wrap = $("#pin-list");
    if (!wrap) return;
    if (state.regionPins.length === 0) {
      wrap.innerHTML = `<p class="empty">还没有置顶地区。点“新增”添加关键词，例如 香港、日本 或 US。</p>`;
      return;
    }
    wrap.innerHTML = state.regionPins.map((v, i) => `
      <div class="pin-row" data-idx="${i}" draggable="true">
        <span class="pin-handle" title="拖动调整顺序">⠿</span>
        <input class="pin-input" type="text" maxlength="40" value="${esc(v)}" placeholder="地区名称或代码" autocomplete="off">
        <button class="btn small ghost js-pin-up" type="button" ${i === 0 ? "disabled" : ""} aria-label="上移">↑</button>
        <button class="btn small ghost js-pin-down" type="button" ${i === state.regionPins.length - 1 ? "disabled" : ""} aria-label="下移">↓</button>
        <button class="btn small ghost danger js-pin-del" type="button">删除</button>
      </div>`).join("");
  }

  let cfgSaveTimer = null;
  let cfgSavedTimer = null;
  function scheduleCfgSave() {
    clearTimeout(cfgSaveTimer);
    cfgSaveTimer = setTimeout(saveConfig, 300);
  }

  function flashSaved() {
    const el = $("#cfg-state");
    if (!el) return;
    el.textContent = "已保存";
    el.classList.add("show");
    clearTimeout(cfgSavedTimer);
    cfgSavedTimer = setTimeout(() => el.classList.remove("show"), 1600);
  }

  async function saveConfig() {
    if (!state.config) return;
    const cfg = { ...state.config };
    for (const el of cfgEls()) {
      const key = el.dataset.cfg;
      if (el.type === "checkbox") {
        cfg[key] = el.checked;
      } else if (el.type === "number") {
        if (String(el.value).trim() === "") continue;
        const v = Number(el.value);
        if (Number.isFinite(v)) cfg[key] = v;
      } else {
        cfg[key] = el.value.trim();
      }
    }
    try {
      const saved = await api("/api/config", {
        method: "PUT",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(cfg),
      });
      state.config = saved;
      flashSaved();
      loadOverview();
    } catch (e) {
      toast(e.message);
    }
  }

  /* ---------- tasks ---------- */

  const TASK_TYPE_LABEL = { latency: "延迟测试（CDN）", speed: "测速（CDN）", relay: "延迟测试（中转）" };

  async function loadTasks() {
    try {
      state.tasks = (await api("/api/tasks")) || [];
      renderTasks();
    } catch (e) {
      toast(e.message);
    }
  }

  function taskScheduleText(t) {
    if (t.mode === "cron") return `Cron ${t.cron || "–"}`;
    return `每 ${t.intervalMin} 分钟`;
  }

  function renderTasks() {
    const wrap = $("#task-list");
    if (state.tasks.length === 0) {
      wrap.innerHTML = `<p class="empty">还没有任务，点右上角“新建任务”。</p>`;
      return;
    }
    const st = (state.overview && state.overview.state) || {};
    wrap.innerHTML = state.tasks.map((t) => {
      const regions = (t.regions || []).length ? t.regions.join(" ") : "全部地区";
      const extra = t.type === "speed"
        ? [
          `流量 ${Math.round((t.bytes || 0) / 1024)} KB`,
          t.maxLatencyMs > 0 ? `延迟 ≤ ${t.maxLatencyMs} ms` : "",
          t.requireLatency ? "仅延迟通过" : "",
        ].filter(Boolean).join(" · ")
        : "";
      const running = st.taskRunning && st.taskId === t.id;
      const done = st.taskDone || 0;
      const total = st.taskTotal || 0;
      const pct = total > 0 ? Math.min(100, Math.round(done / total * 100)) : 0;
      const progress = running
        ? `<div class="task-progress" role="progressbar" aria-valuemin="0" aria-valuemax="100" aria-valuenow="${pct}"><div class="task-progress-bar" style="width:${pct}%"></div></div>
           <div class="task-progress-meta">
             <span>${done} / ${total}${total > 0 ? ` · ${pct}%` : ""}</span>
             <span>成功 ${st.taskOk || 0}</span>
             <span>失败 ${st.taskFail || 0}</span>
             <span>超时 ${st.taskTimeout || 0}</span>
           </div>`
        : "";
      return `<div class="task-row${t.enabled ? "" : " task-off"}" data-id="${esc(t.id)}">
        <div class="task-main">
          <div class="task-title">
            <label class="switchwrap"><input type="checkbox" class="switch js-task-toggle" ${t.enabled ? "checked" : ""} aria-label="启用 ${esc(t.name)}"></label>
            <span class="name">${esc(t.name)}</span>
            <span class="tag">${esc(TASK_TYPE_LABEL[t.type] || t.type)}</span>
            ${t.proxy ? `<span class="tag">代理</span>` : ""}
            ${t.enabled ? "" : `<span class="tag">已停用</span>`}
          </div>
          <div class="task-meta">
            <span>${esc(taskScheduleText(t))}</span>
            <span>${esc(regions)}</span>
            <span>并发 ${t.concurrency}</span>
            <span>上限 ${t.limit}</span>
            ${t.minPerRegion > 0 ? `<span>每地区 ≥ ${t.minPerRegion}</span>` : ""}
            ${t.randomize ? `<span>随机</span>` : ""}
            ${extra ? `<span>${esc(extra)}</span>` : ""}
          </div>
          <div class="task-msg${running ? " running" : ""}">${running
            ? `正在运行… ${esc(st.taskMsg || "")}`
            : hasTime(t.lastRunAt)
              ? `${fmtTime(t.lastRunAt)} · ${esc(t.lastMsg || "")}`
              : "尚未运行"}</div>
          ${progress}
        </div>
        <div class="task-side">
          ${running
            ? `<button class="btn small ghost danger js-task-stop" type="button">强制停止</button>`
            : `<button class="btn small ghost js-task-run" type="button" ${st.taskRunning ? "disabled" : ""}>运行</button>`}
          <button class="btn small ghost js-task-edit" type="button">编辑</button>
          <button class="btn small ghost danger js-task-del" type="button">删除</button>
        </div>
      </div>`;
    }).join("");
  }

  function syncTaskTypeFields() {
    const type = $("#tf-type").value;
    $$(".speed-only").forEach((el) => { el.hidden = type !== "speed"; });
    $$(".speed-or-latency").forEach((el) => { el.hidden = type === "relay"; });
    if (state.view === "tasks" && !$("#task-editor-view").hidden) renderTaskRegions(state.taskRegions);
    const mode = $("#tf-mode").value;
    $$("#task-form .mode-field").forEach((el) => { el.hidden = el.dataset.mode !== mode; });
  }

  function renderTaskRegions(selected) {
    const wrap = $("#tf-regions");
    let sel = selected ? new Set(Array.from(selected, (x) => String(x).toUpperCase())) : state.taskRegions;
    state.taskRegions = sel;
    const regions = state.regions || [];
    const search = $("#tf-region-search");
    const query = (search && search.value || "").trim();
    const relayTask = $("#tf-type").value === "relay";
    const countOf = (r) => relayTask ? (r.relay ?? 0) : (r.candidates ?? 0);
    const unlabeled = relayTask ? 0 : (state.overview?.unlabeled ?? 0);
    wrap.innerHTML = `<button class="chip region${sel.size === 0 ? " on" : ""}" type="button" data-code=""><span class="nm">全部</span></button>` +
      regions.filter((r) => regionMatches(r, query)).map((r) => `<button class="chip region${sel.has(r.code) ? " on" : ""}" type="button" data-code="${esc(r.code)}"><span class="nm">${esc(r.name)}</span><span class="n">${countOf(r)}</span></button>`).join("");
    const note = $("#tf-unlabeled");
    if (note) {
      note.textContent = unlabeled > 0 ? `「其他」包含 ${unlabeled} 条未标注地区的候选，测试后按 Cloudflare 节点归属自动归类。` : "";
    }
  }

  function openTaskEditor(task) {
    state.editingTask = task ? task.id : null;
    const t = task || {
      name: "", type: "latency", regions: [], mode: "interval", intervalMin: 60,
      cron: "0 * * * *", concurrency: 16, timeoutSec: 6, limit: 800, minPerRegion: 0,
      bytes: 1000000, maxLatencyMs: 0, requireLatency: false, proxy: false, enabled: true,
    };
    $("#task-editor-title").textContent = task ? "编辑任务" : "新建任务";
    $("#tf-name").value = t.name || "";
    $("#tf-type").value = t.type || "latency";
    $("#tf-mode").value = t.mode || "interval";
    $("#tf-interval").value = t.intervalMin || 60;
    $("#tf-cron").value = t.cron || "";
    $("#tf-concurrency").value = t.concurrency || 16;
    $("#tf-timeout").value = t.timeoutSec || 6;
    $("#tf-limit").value = t.limit || 800;
    $("#tf-min-per-region").value = t.minPerRegion || 0;
    $("#tf-randomize").checked = !!t.randomize;
    $("#tf-bytes").value = Math.round((t.bytes || 1000000) / 1024);
    $("#tf-max-latency").value = t.maxLatencyMs || 0;
    $("#tf-require-latency").checked = !!t.requireLatency;
    $("#tf-proxy").checked = !!t.proxy;
    const trs = $("#tf-region-search");
    if (trs) trs.value = "";
    renderTaskRegions(t.regions || []);
    showTaskView("editor");
    syncTaskTypeFields();
    $("#tf-name").focus();
  }

  function closeTaskEditor() {
    showTaskView("list");
    loadTasks();
  }

  async function saveTask(ev) {
    ev.preventDefault();
    const existing = state.editingTask ? state.tasks.find((x) => x.id === state.editingTask) : null;
    const payload = {
      name: $("#tf-name").value.trim(),
      type: $("#tf-type").value,
      regions: Array.from(state.taskRegions || []),
      mode: $("#tf-mode").value,
      intervalMin: Number($("#tf-interval").value),
      cron: $("#tf-cron").value.trim(),
      concurrency: Number($("#tf-concurrency").value),
      timeoutSec: Number($("#tf-timeout").value),
      limit: Number($("#tf-limit").value),
      minPerRegion: Number($("#tf-min-per-region").value) || 0,
      randomize: $("#tf-randomize").checked,
      bytes: Math.round(Number($("#tf-bytes").value) * 1024),
      maxLatencyMs: Number($("#tf-max-latency").value) || 0,
      requireLatency: $("#tf-require-latency").checked,
      proxy: $("#tf-proxy").checked,
      enabled: existing ? existing.enabled !== false : true,
    };
    try {
      if (state.editingTask) {
        await api(`/api/tasks/${encodeURIComponent(state.editingTask)}`, {
          method: "PUT",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify(payload),
        });
        toast("任务已更新");
      } else {
        await api("/api/tasks", {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify(payload),
        });
        toast("任务已添加");
      }
      closeTaskEditor();
    } catch (e) {
      toast(e.message);
    }
  }

  async function runJob(path, okMsg) {
    try {
      await api(path, { method: "POST" });
      toast(okMsg);
      await loadOverview();
      setTimeout(loadOverview, 1500);
    } catch (e) {
      toast(e.message);
    }
  }

  /* ---------- events ---------- */

  function bindTips() {
    const pop = $("#tip-pop");
    let current = null;
    const show = (tip) => {
      const text = tip.dataset.tip;
      if (!text) return;
      current = tip;
      pop.textContent = text;
      pop.hidden = false;
      const r = tip.getBoundingClientRect();
      const pw = pop.offsetWidth;
      const ph = pop.offsetHeight;
      const vw = window.innerWidth;
      const vh = window.innerHeight;
      let left = r.left + r.width / 2 - pw / 2;
      left = Math.max(8, Math.min(vw - pw - 8, left));
      let top = r.bottom + 8;
      if (top + ph > vh - 8) top = r.top - ph - 8;
      pop.style.left = `${Math.round(left)}px`;
      pop.style.top = `${Math.round(Math.max(8, top))}px`;
    };
    const hide = (tip) => {
      if (!current || (tip && tip !== current)) return;
      current = null;
      pop.hidden = true;
    };
    document.addEventListener("mouseover", (ev) => {
      const tip = ev.target.closest && ev.target.closest(".tip");
      if (tip) show(tip);
    });
    document.addEventListener("mouseout", (ev) => {
      const tip = ev.target.closest && ev.target.closest(".tip");
      if (tip) hide(tip);
    });
    document.addEventListener("focusin", (ev) => {
      const tip = ev.target.closest && ev.target.closest(".tip");
      if (tip) show(tip);
    });
    document.addEventListener("focusout", (ev) => {
      const tip = ev.target.closest && ev.target.closest(".tip");
      if (tip) hide(tip);
    });
    window.addEventListener("scroll", () => hide(), true);
  }

  function bind() {
    bindTips();
    $("#nav").addEventListener("click", (ev) => {
      const item = ev.target.closest(".nav-item");
      if (item) showView(item.dataset.view);
    });
    window.addEventListener("hashchange", () => {
      const name = location.hash.replace(/^#/, "") || "sub";
      if (name !== state.view) showView(name);
    });
    $("#btn-refresh").addEventListener("click", () => runJob("/api/refresh", "已开始更新来源"));
    $("#btn-stop-all").addEventListener("click", async () => {
      try {
        await api("/api/stop", { method: "POST" });
        toast("已强制停止任务");
        await loadOverview();
        if (state.view === "tasks") renderTasks();
      } catch (e) {
        toast(e.message);
      }
    });
    $("#btn-proxy-test").addEventListener("click", async () => {
      const out = $("#proxy-test-result");
      const btn = $("#btn-proxy-test");
      if (!out) return;
      out.className = "proxy-test-result";
      out.textContent = "测试中…";
      btn.disabled = true;
      try {
        const res = await api("/api/proxy/test", {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({
            proxyUrl: ($("#cfg-proxy-url") || {}).value || "",
            testUrl: ($("#cfg-proxy-test-url") || {}).value || "",
          }),
        });
        if (res.ok) {
          out.classList.add("ok");
          out.textContent = `可用 · ${res.target} · HTTP ${res.status} · ${Math.round(res.latencyMs)} ms`;
        } else {
          out.classList.add("err");
          out.textContent = `不可用 · ${res.error || "连接失败"}`;
        }
      } catch (e) {
        out.classList.add("err");
        out.textContent = e.message;
      } finally {
        btn.disabled = false;
      }
    });
    $("#btn-copy").addEventListener("click", () => {
      const text = $("#sub-url").textContent;
      if (text) copyText(text, "订阅地址已复制");
    });

    $("#sub-type").addEventListener("click", (ev) => {
      const item = ev.target.closest(".seg-item");
      if (!item) return;
      state.subType = item.dataset.type;
      syncSubType();
      scheduleSubUpdate();
    });

    $("#region-chips").addEventListener("click", (ev) => {
      const chip = ev.target.closest(".chip");
      if (!chip) return;
      const code = chip.dataset.code;
      if (code === "") {
        state.selectedRegions.clear();
        state.perRegion = {};
        state.relayPerRegion = {};
      } else if (state.selectedRegions.has(code)) {
        state.selectedRegions.delete(code);
        delete state.perRegion[code];
        delete state.relayPerRegion[code];
      } else {
        state.selectedRegions.add(code);
      }
      renderRegionChips();
      scheduleSubUpdate();
    });

    $("#per-region").addEventListener("input", (ev) => {
      const input = ev.target.closest(".js-rn");
      if (!input) return;
      const cc = input.dataset.cc;
      const v = input.value.trim();
      const store = state.subType === "relay" ? state.relayPerRegion : state.perRegion;
      if (v === "") delete store[cc];
      else store[cc] = v;
      scheduleSubUpdate();
    });

    for (const id of ["#sub-cdn-n", "#sub-relay-n", "#sub-cdn-ms", "#sub-cdn-mbps", "#sub-cdn-ports", "#sub-cdn-sort", "#sub-relay-ms", "#sub-relay-ports", "#sub-relay-sort", "#sub-v6", "#sub-fmt"]) {
      $(id).addEventListener("input", scheduleSubUpdate);
      $(id).addEventListener("change", scheduleSubUpdate);
    }

    $("#fmt-vars").addEventListener("click", (ev) => {
      const chip = ev.target.closest(".chip[data-var]");
      if (!chip) return;
      const input = $("#sub-fmt");
      const token = chip.dataset.var;
      const start = input.selectionStart ?? input.value.length;
      const end = input.selectionEnd ?? start;
      input.value = input.value.slice(0, start) + token + input.value.slice(end);
      const caret = start + token.length;
      input.focus();
      input.setSelectionRange(caret, caret);
      scheduleSubUpdate();
    });

    $("#btn-new-sub").addEventListener("click", openNewSub);
    $("#sub-id").addEventListener("input", updateSubURLBar);
    $("#btn-sub-back").addEventListener("click", () => showSubView("list"));
    $("#btn-sub-save").addEventListener("click", saveSub);
    $("#sub-list").addEventListener("click", async (ev) => {
      const row = ev.target.closest(".sub-row");
      if (!row) return;
      const id = row.dataset.id;
      const s = state.subs.find((x) => x.id === id);
      if (!s) return;
      if (ev.target.closest(".js-sub-copy")) {
        copyText(subPublicURL(s.id), "订阅链接已复制");
        return;
      }
      if (ev.target.closest(".js-sub-edit")) {
        openEditSub(s);
        return;
      }
      if (ev.target.closest(".js-sub-del")) {
        if (!confirm(`删除订阅“${s.name || s.id}”？`)) return;
        try {
          await api(`/api/subs/${encodeURIComponent(s.id)}`, { method: "DELETE" });
          toast("已删除");
          loadSubs();
        } catch (e) {
          toast(e.message);
        }
      }
    });

    let resFilterTimer = null;
    const scheduleResults = (immediate) => {
      clearTimeout(resFilterTimer);
      const run = () => { state.results.page = 1; loadResults(); };
      if (immediate) run();
      else resFilterTimer = setTimeout(run, 220);
    };
    $("#res-q").addEventListener("input", (ev) => { state.resultsQuery = ev.target.value.trim(); scheduleResults(false); });
    $("#res-max-latency").addEventListener("input", (ev) => { state.resultsMaxLatency = ev.target.value.trim(); scheduleResults(false); });
    $("#res-min-speed").addEventListener("input", (ev) => { state.resultsMinSpeed = ev.target.value.trim(); scheduleResults(false); });
    $("#res-status").addEventListener("click", (ev) => {
      const chip = ev.target.closest(".chip");
      if (!chip) return;
      state.resultsStatus = chip.dataset.status || "";
      $$("#res-status .chip").forEach((el) => el.classList.toggle("on", el === chip));
      scheduleResults(true);
    });

    $("#res-type").addEventListener("click", (ev) => {
      const chip = ev.target.closest(".chip");
      if (!chip) return;
      state.resultsType = chip.dataset.type;
      $$("#res-type .chip").forEach((el) => el.classList.toggle("on", el === chip));
      state.results.page = 1;
      renderRegionChips();
      loadResults();
    });
    $("#res-region-chips").addEventListener("click", (ev) => {
      const chip = ev.target.closest(".chip");
      if (!chip) return;
      const code = chip.dataset.code;
      if (code === "") state.resultsRegions.clear();
      else if (state.resultsRegions.has(code)) state.resultsRegions.delete(code);
      else state.resultsRegions.add(code);
      renderRegionChips();
      state.results.page = 1;
      loadResults();
    });
    $("#res-region-search").addEventListener("input", renderRegionChips);
    $("#sub-region-search").addEventListener("input", () => fillSubRegions(($("#sub-region-search").value || "").trim()));
    $("#tf-region-search").addEventListener("input", () => renderTaskRegions(null));
    $$("#res-table th.sortable").forEach((th) => {
      const activate = () => {
        const key = th.dataset.sort;
        if (state.results.sort === key) {
          state.results.dir = state.results.dir === "asc" ? "desc" : "asc";
        } else {
          state.results.sort = key;
          state.results.dir = key === "latency" ? "asc" : "desc";
        }
        state.results.page = 1;
        loadResults();
      };
      th.addEventListener("click", activate);
      th.addEventListener("keydown", (ev) => {
        if (ev.key === "Enter" || ev.key === " ") {
          ev.preventDefault();
          activate();
        }
      });
    });
    $("#res-page-size").addEventListener("change", () => {
      state.results.page = 1;
      loadResults();
    });
    $("#res-prev").addEventListener("click", () => {
      if (state.results.page > 1) {
        state.results.page -= 1;
        loadResults();
      }
    });
    $("#res-next").addEventListener("click", () => {
      if (state.results.page < state.results.pages) {
        state.results.page += 1;
        loadResults();
      }
    });

    $("#add-src").addEventListener("submit", async (ev) => {
      ev.preventDefault();
      const payload = {
        name: $("#add-name").value.trim(),
        url: $("#add-url").value.trim(),
        type: $("#add-type").value,
        group: $("#add-group").value,
        format: $("#add-format").value,
        region: $("#add-region").value.trim().toUpperCase(),
      };
      if (!payload.url) return;
      try {
        await api("/api/sources", {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify(payload),
        });
        $("#add-name").value = "";
        $("#add-url").value = "";
        $("#add-region").value = "";
        toast("来源已添加");
        loadSources();
      } catch (e) {
        toast(e.message);
      }
    });

    $("#btn-preview-new").addEventListener("click", () => {
      const url = $("#add-url").value.trim();
      if (!url) {
        toast("请先填写地址");
        return;
      }
      previewSource("", {
        url,
        type: $("#add-type").value,
        group: $("#add-group").value,
        format: $("#add-format").value,
        region: $("#add-region").value.trim().toUpperCase(),
      });
    });

    $("#src-list").addEventListener("change", async (ev) => {
      const row = ev.target.closest(".src-row");
      if (!row) return;
      const id = row.dataset.id;
      if (ev.target.classList.contains("js-sel")) {
        if (ev.target.checked) state.selectedSources.add(id);
        else state.selectedSources.delete(id);
        renderSources();
        return;
      }
      if (!ev.target.classList.contains("js-toggle")) return;
      try {
        await api(`/api/sources/${encodeURIComponent(id)}`, {
          method: "PUT",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ enabled: ev.target.checked }),
        });
        loadSources();
      } catch (e) {
        toast(e.message);
        loadSources();
      }
    });

    $("#src-search").addEventListener("input", (ev) => { state.sourceQuery = ev.target.value.trim(); renderSources(); });
    $("#src-state").addEventListener("change", (ev) => { state.sourceState = ev.target.value; renderSources(); });
    $("#src-type").addEventListener("click", (ev) => {
      const chip = ev.target.closest(".chip");
      if (!chip) return;
      state.sourceType = chip.dataset.type || "";
      state.sourceGroup = "";
      renderSources();
    });
    $("#src-group").addEventListener("click", (ev) => {
      const chip = ev.target.closest(".chip");
      if (!chip) return;
      state.sourceGroup = chip.dataset.group || "";
      renderSources();
    });
    $("#src-select-all").addEventListener("change", (ev) => {
      const ids = filteredSources().map((s) => s.id);
      if (ev.target.checked) ids.forEach((id) => state.selectedSources.add(id));
      else ids.forEach((id) => state.selectedSources.delete(id));
      renderSources();
    });
    $("#btn-src-invert").addEventListener("click", () => {
      for (const id of filteredSources().map((s) => s.id)) {
        if (state.selectedSources.has(id)) state.selectedSources.delete(id);
        else state.selectedSources.add(id);
      }
      renderSources();
    });
    const batchSources = async (action) => {
      const ids = Array.from(state.selectedSources);
      if (ids.length === 0) { toast("请先选择来源"); return; }
      if (action === "delete" && !confirm(`确定删除所选的 ${ids.length} 个来源？`)) return;
      try {
        const res = await api("/api/sources/batch", {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ ids, action }),
        });
        toast(action === "delete"
          ? `已删除 ${res.deleted || 0} 个来源`
          : action === "enable" ? `已启用 ${res.updated || 0} 个来源` : `已停用 ${res.updated || 0} 个来源`);
        if (action === "delete") ids.forEach((id) => state.selectedSources.delete(id));
        await loadSources();
      } catch (e) {
        toast(e.message);
      }
    };
    $("#btn-src-enable").addEventListener("click", () => batchSources("enable"));
    $("#btn-src-disable").addEventListener("click", () => batchSources("disable"));
    $("#btn-src-delete").addEventListener("click", () => batchSources("delete"));

    $("#src-list").addEventListener("click", async (ev) => {
      const row = ev.target.closest(".src-row");
      if (!row) return;
      const id = row.dataset.id;
      if (ev.target.closest(".js-refresh")) {
        try {
          await api(`/api/sources/${encodeURIComponent(id)}/refresh`, { method: "POST" });
          toast("已开始更新该来源");
          await loadOverview();
          const poll = async (tries) => {
            if (tries <= 0) return;
            await new Promise((r) => setTimeout(r, 1000));
            await loadOverview();
            if ((state.overview.state || {}).sourceRunning) {
              poll(tries - 1);
            } else {
              loadSources();
            }
          };
          poll(60);
        } catch (e) {
          toast(e.message);
        }
        return;
      }
      if (ev.target.closest(".js-preview")) {
        previewSource(`?id=${encodeURIComponent(id)}`);
        return;
      }
      const del = ev.target.closest(".js-del");
      if (!del) return;
      if (!confirm("删除这个来源？")) return;
      try {
        await api(`/api/sources/${encodeURIComponent(id)}`, { method: "DELETE" });
        toast("来源已删除");
        loadSources();
      } catch (e) {
        toast(e.message);
      }
    });

    $("#preview-close").addEventListener("click", closePreview);
    $("#preview-modal").addEventListener("click", (ev) => {
      if (ev.target.closest("[data-close]") || ev.target.id === "preview-modal") closePreview();
    });
    document.addEventListener("keydown", (ev) => {
      if (ev.key === "Escape" && !$("#preview-modal").hidden) closePreview();
    });

    $$("select[data-job]").forEach((sel) => sel.addEventListener("change", () => {
      syncModeFields();
      scheduleCfgSave();
    }));
    document.addEventListener("change", (ev) => {
      const el = ev.target.closest("[data-cfg]");
      if (!el || el.matches("select[data-job]")) return;
      scheduleCfgSave();
    });
    document.addEventListener("input", (ev) => {
      const el = ev.target.closest("[data-cfg]");
      if (!el || el.tagName === "SELECT" || el.type === "checkbox") return;
      scheduleCfgSave();
    });

    $("#btn-add-pin").addEventListener("click", () => {
      state.regionPins.push("");
      renderRegionPins();
      syncRegionPins();
      const inputs = $$("#pin-list .pin-input");
      if (inputs.length) inputs[inputs.length - 1].focus();
    });
    $("#pin-list").addEventListener("input", (ev) => {
      const input = ev.target.closest(".pin-input");
      const row = ev.target.closest(".pin-row");
      if (!input || !row) return;
      state.regionPins[Number(row.dataset.idx)] = input.value.trim();
      syncRegionPins();
    });
    $("#pin-list").addEventListener("click", (ev) => {
      const row = ev.target.closest(".pin-row");
      if (!row) return;
      const i = Number(row.dataset.idx);
      if (ev.target.closest(".js-pin-del")) {
        state.regionPins.splice(i, 1);
        renderRegionPins();
        syncRegionPins();
        return;
      }
      if (ev.target.closest(".js-pin-up") && i > 0) {
        [state.regionPins[i - 1], state.regionPins[i]] = [state.regionPins[i], state.regionPins[i - 1]];
        renderRegionPins();
        syncRegionPins();
        return;
      }
      if (ev.target.closest(".js-pin-down") && i < state.regionPins.length - 1) {
        [state.regionPins[i + 1], state.regionPins[i]] = [state.regionPins[i], state.regionPins[i + 1]];
        renderRegionPins();
        syncRegionPins();
      }
    });
    let pinDragFrom = -1;
    $("#pin-list").addEventListener("dragstart", (ev) => {
      const row = ev.target.closest(".pin-row");
      if (!row) return;
      pinDragFrom = Number(row.dataset.idx);
      ev.dataTransfer.effectAllowed = "move";
      row.classList.add("dragging");
    });
    $("#pin-list").addEventListener("dragover", (ev) => {
      const row = ev.target.closest(".pin-row");
      if (!row) return;
      ev.preventDefault();
      $$("#pin-list .pin-row").forEach((r) => r.classList.toggle("drag-over", r === row && Number(r.dataset.idx) !== pinDragFrom));
    });
    $("#pin-list").addEventListener("dragend", () => {
      pinDragFrom = -1;
      $$("#pin-list .pin-row").forEach((r) => r.classList.remove("dragging", "drag-over"));
    });
    $("#pin-list").addEventListener("drop", (ev) => {
      const row = ev.target.closest(".pin-row");
      if (!row || pinDragFrom < 0) return;
      ev.preventDefault();
      const to = Number(row.dataset.idx);
      if (to === pinDragFrom) return;
      const [moved] = state.regionPins.splice(pinDragFrom, 1);
      state.regionPins.splice(to, 0, moved);
      pinDragFrom = -1;
      renderRegionPins();
      syncRegionPins();
    });

    $("#btn-add-task").addEventListener("click", () => openTaskEditor(null));
    $("#btn-task-back").addEventListener("click", closeTaskEditor);
    $("#task-form").addEventListener("submit", saveTask);
    $("#tf-type").addEventListener("change", syncTaskTypeFields);
    $("#tf-mode").addEventListener("change", syncTaskTypeFields);
    $("#tf-regions").addEventListener("click", (ev) => {
      const chip = ev.target.closest(".chip");
      if (!chip) return;
      const code = chip.dataset.code;
      if (code === "") {
        state.taskRegions = new Set();
      } else if (state.taskRegions.has(code)) {
        state.taskRegions.delete(code);
      } else {
        state.taskRegions.add(code);
      }
      renderTaskRegions(null);
    });
    $("#task-list").addEventListener("change", async (ev) => {
      const row = ev.target.closest(".task-row");
      if (!row || !ev.target.classList.contains("js-task-toggle")) return;
      const t = state.tasks.find((x) => x.id === row.dataset.id);
      if (!t) return;
      try {
        await api(`/api/tasks/${encodeURIComponent(t.id)}`, {
          method: "PUT",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ ...t, enabled: ev.target.checked }),
        });
        loadTasks();
      } catch (e) {
        toast(e.message);
        loadTasks();
      }
    });
    $("#task-list").addEventListener("click", async (ev) => {
      const row = ev.target.closest(".task-row");
      if (!row) return;
      const id = row.dataset.id;
      const t = state.tasks.find((x) => x.id === id);
      if (!t) return;
      if (ev.target.closest(".js-task-run")) {
        runJob(`/api/tasks/${encodeURIComponent(id)}/run`, `已加入队列：${t.name}`);
        return;
      }
      if (ev.target.closest(".js-task-stop")) {
        try {
          await api(`/api/tasks/${encodeURIComponent(id)}/stop`, { method: "POST" });
          toast("已强制停止任务");
          await loadOverview();
          renderTasks();
        } catch (e) {
          toast(e.message);
        }
        return;
      }
      if (ev.target.closest(".js-task-edit")) {
        openTaskEditor(t);
        return;
      }
      if (ev.target.closest(".js-task-del")) {
        if (!confirm(`删除任务“${t.name}”？`)) return;
        try {
          await api(`/api/tasks/${encodeURIComponent(id)}`, { method: "DELETE" });
          toast("任务已删除");
          loadTasks();
        } catch (e) {
          toast(e.message);
        }
      }
    });
  }

  /* ---------- boot ---------- */

  async function init() {
    bind();
    const hash = location.hash.replace(/^#/, "");
    showView(hash || "sub");
    syncSubType();
    syncModeFields();
    await loadConfig();
    await Promise.all([loadOverview(), loadSubs()]);
    renderRegionChips();
    await Promise.all([
      state.subView === "editor" ? updateSubPreview() : Promise.resolve(),
      state.view === "results" ? loadResults() : Promise.resolve(),
      state.view === "tasks" ? loadTasks() : Promise.resolve(),
      state.view === "sources" ? loadSources() : Promise.resolve(),
    ]);
    state.pollTimer = setInterval(async () => {
      await loadOverview();
      if (state.view === "tasks") renderTasks();
    }, 5000);
    setInterval(() => {
      if (state.view === "sources") loadSources();
    }, 20000);
  }

  document.addEventListener("DOMContentLoaded", init);
})();
