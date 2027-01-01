const $ = (id) => document.getElementById(id);
const state = {
  status: null,
  results: [],
  downloads: [],
  servers: [],
  settings: null,
  me: null,
  activity: [],
  speeds: new Map(),
  lastBytes: new Map(),
  downloadSamples: new Map(),
  netHistory: [],
  netTimer: null,
  hostMetrics: null,
  hostMetricsTimer: null,
  credits: null,
  creditsTimer: null,
  torrentStatus: null,
  torrentStatusTimer: null,
  sharingTimer: null,
  sharingLoading: false,
  overviewHistory: null,
  overviewHistoryTimer: null,
  lastTick: 0,
  eventSource: null,
  pollTimer: null,
  searchSortKey: "sources",
  searchSortDir: -1,
  downloadFilter: "all",
  downloadFilterText: "",
  downloadSortKey: "",
  downloadSortDir: -1,
  searchPage: 1,
  searchPageSize: 50,
  searchTabs: [],
  activeSearchID: null,
  pendingSearch: null,
  searchFilter: "",
  pendingDelete: null,
  detailHash: null,
  downloadEvents: {},
  currentSpeeds: new Map(),
  torrentDetails: {},
  torrentDetailsAt: {},
  sourceReports: {},
  sourceModal: null,
  altSources: null,
  addTab: "ed2k",
  probes: {},
  probeTimers: {},
  sharing: null,
  users: [],
  dlna: null,
  filesPath: "",
  filesEntries: [],
  filesSearch: "",
  filesSearchResults: null,
  filesSearchSeq: 0,
  filesSearchTimer: null,
  filesOverview: null,
  filesSelected: {},
  filesExpanded: new Set([""]),
  filesDragging: [],
  filePending: null,
  subtitlesLibrary: null,
  subtitleModal: null,
  player: null,
  playerHls: null,
  playLibrary: null,
  fileConfirm: null,
  kadNodes: [],
  events: [],
  eventsTotal: 0,
  eventsPage: 1,
  eventsPageSize: 50,
  recentEvents: [],
  _downloadStates: new Map(),
};

function api(path, opts = {}) {
  const init = { ...opts, headers: { "Content-Type": "application/json", ...(opts.headers || {}) } };
  return fetch(path, init).then(async (res) => {
    const text = await res.text();
    let body = null;
    try { body = text ? JSON.parse(text) : null; } catch (_) {}
    if (res.status === 401) {
      const next = location.pathname + location.search;
      location.assign("/login?next=" + encodeURIComponent(next));
      throw new Error("sesión expirada");
    }
    if (!res.ok) {
      const err = new Error((body && body.error) || `HTTP ${res.status}`);
      err.status = res.status;
      err.code = body && body.code;
      err.body = body;
      throw err;
    }
    return body;
  });
}

function escapeHTML(value) {
  return String(value ?? "").replace(/[&<>"']/g, (c) => ({
    "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;",
  }[c]));
}

const SAFETY_LABELS = { genuine: "Genuino", caution: "Dudoso", suspect: "Sospechoso", fake: "Fake" };
function safetyBadge(s) {
  if (!s || !s.verdict || s.verdict === "unknown") return "";
  const label = SAFETY_LABELS[s.verdict];
  if (!label) return "";
  const reasons = Array.isArray(s.reasons) ? s.reasons : [];
  const title = [...reasons.map((r) => `${r.points > 0 ? "+" : ""}${r.points} ${r.text}`), s.score ? `Confianza ${s.score}/100` : ""].filter(Boolean).join(" · ");
  const score = s.verdict === "genuine" ? "" : (s.score ? ` ${s.score}` : "");
  return `<span class="safety-badge ${escapeHTML(s.verdict)}" title="${escapeHTML(title || label)}">${escapeHTML(label)}${escapeHTML(score)}</span>`;
}
function safetyPanelHTML(s, opts = {}) {
  if (!s) return `<div class="hint">Sin datos de confianza todavía.</div>`;
  const verdict = s.verdict || "unknown";
  const label = SAFETY_LABELS[verdict] || "Sin datos suficientes";
  const reasons = Array.isArray(s.reasons) ? s.reasons : [];
  const comments = Array.isArray(s.comments) ? s.comments : [];
  const checks = Array.isArray(s.checks) ? s.checks : [];
  const names = Array.isArray(s.names) ? s.names : [];
  const reasonItems = reasons.map((r) => `<li>${r.points ? `${r.points > 0 ? "+" : ""}${escapeHTML(String(r.points))} ` : ""}${escapeHTML(r.text)}${r.source ? ` <span class="hint">(${escapeHTML(r.source)})</span>` : ""}</li>`).join("");
  const commentItems = comments.slice(0, 8).map((c) => `<li>${c.label ? `<strong>${escapeHTML(c.label)}</strong>` : ""}${c.text ? `${c.label ? ": " : ""}${escapeHTML(c.text)}` : ""}</li>`).join("");
  const checkItems = checks.filter((c) => c.status && !["clear", "unknown", "not-found"].includes(c.status)).map((c) => `<div>${escapeHTML(c.name || "")}: ${escapeHTML(c.status || "")}${c.detail ? " — " + escapeHTML(c.detail) : ""}</div>`).join("");
  let links = "";
  if (opts.hash) {
    const h = encodeURIComponent(opts.hash);
    if ((opts.network || "") === "Torrent") {
      links = `<div class="safety-links"><a href="https://veriplus.org/hash/${h}" target="_blank" rel="noopener">VeriPLUS</a><a href="https://torsentinel.com/torrent-safety-check/result.php?hash=${h}" target="_blank" rel="noopener">TorSentinel</a><a href="https://torrentclaw.com/torrent-check" target="_blank" rel="noopener">TorrentClaw</a></div>`;
    } else {
      links = `<div class="safety-links"><a href="https://contentdb.emule-project.net/search.php?search_option=simple&req=${h}" target="_blank" rel="noopener">eMule ContentDB</a></div>`;
    }
  }
  return `<div class="safety-head"><strong>${escapeHTML(label)}</strong>${verdict !== "unknown" ? `<span class="safety-badge ${escapeHTML(verdict)}">${escapeHTML(label)}${s.score ? ` ${escapeHTML(String(s.score))}` : ""}</span>` : ""}<span class="hint">${s.score ? `confianza ${escapeHTML(String(s.score))}/100` : ""}</span></div>
    ${reasonItems ? `<ul class="safety-reasons">${reasonItems}</ul>` : `<div class="hint">Sin indicios negativos por ahora.</div>`}
    ${commentItems ? `<div class="safety-meta">Comentarios de usuarios (eMule)</div><ul class="safety-comments">${commentItems}</ul>` : ""}
    ${names.length > 1 ? `<div class="safety-meta">Nombres vistos: ${names.slice(0, 6).map((n) => escapeHTML(n)).join(" · ")}</div>` : ""}
    ${checkItems ? `<div class="safety-meta">${checkItems}</div>` : ""}
    ${links}`;
}

function formatBytes(n) {
  n = Number(n || 0);
  if (!n) return "0 B";
  const units = ["B", "KB", "MB", "GB", "TB"];
  let i = 0;
  while (n >= 1024 && i < units.length - 1) { n /= 1024; i++; }
  return `${n.toFixed(i === 0 ? 0 : 1)} ${units[i]}`;
}

function formatSpeed(bps) {
  if (!bps || bps < 1) return "—";
  return `${formatBytes(bps)}/s`;
}

function fmtDec(value, digits = 1) {
  const n = Number(value);
  if (!Number.isFinite(n)) return "0";
  return n.toFixed(digits).replace(".", ",");
}

function speedParts(bps) {
  if (!bps || bps < 1) return { value: "0", unit: "B/s" };
  const [value, unit] = formatBytes(bps).split(" ");
  return { value, unit: `${unit}/s` };
}

function speedStat(bps) {
  if (!bps || bps < 1) return "0 B/s";
  return formatSpeed(bps);
}

function formatInt(n) {
  return Number(n || 0).toLocaleString(mzLocale());
}

function kadNodeCount(status) {
  return status && status.kad && status.kad.contacts ? `${formatInt(status.kad.contacts)} nodos` : "—";
}

function flagEmoji(code) {
  if (!/^[A-Za-z]{2}$/.test(String(code || ""))) return "";
  return String.fromCodePoint(...String(code).toUpperCase().split("").map((c) => 0x1F1E6 + c.charCodeAt(0) - 65));
}

function shortHash(h) {
  if (!h) return "—";
  return h.length > 18 ? `${h.slice(0, 8)}…${h.slice(-4)}` : h;
}

function clock(date = new Date()) {
  return date.toLocaleTimeString(mzLocale(), { hour: "2-digit", minute: "2-digit" });
}

function addActivity(text, kind = "") {
  state.activity.unshift({ text, kind, time: clock() });
  state.activity = state.activity.slice(0, 8);
  renderActivity();
}

function eventKindLabel(kind) {
  return ({ connection: "Conexión", kad: "Kad", search: "Búsqueda", download: "Descarga", share: "Compartición", security: "Seguridad", protocol: "Protocolo", system: "Sistema" })[kind] || kind || "Sistema";
}

function eventDate(ev, long = false) {
  if (!ev || !ev.time) return "—";
  const d = new Date(ev.time);
  if (Number.isNaN(d.getTime())) return String(ev.time);
  return d.toLocaleString(mzLocale(), long
    ? { day: "2-digit", month: "2-digit", year: "numeric", hour: "2-digit", minute: "2-digit", second: "2-digit" }
    : { day: "2-digit", month: "2-digit", year: "2-digit", hour: "2-digit", minute: "2-digit", second: "2-digit" });
}

function eventSeverityClass(sev) {
  if (sev === "ok") return "ok";
  if (sev === "warn") return "warn";
  if (sev === "error" || sev === "bad") return "error";
  return "";
}

function eventIcon(sev) {
  if (sev === "ok") return "i-check";
  if (sev === "warn" || sev === "error" || sev === "bad") return "i-alert";
  return "i-activity";
}

function eventSnippet(ev) {
  const detail = String(ev.detail || "").split("\n")[0];
  return detail ? detail : "";
}

function renderActivity() {
  const el = $("activity");
  if (!el) return;
  const list = (state.recentEvents && state.recentEvents.length) ? state.recentEvents : [];
  if (!list.length) {
    el.innerHTML = `<div class="empty"><strong>Sin actividad reciente.</strong>Conecta a un servidor para empezar.</div>`;
    return;
  }
  $("activity-hint").textContent = `${list.length} eventos recientes`;
  el.innerHTML = list.slice(0, 6).map((ev) => `
    <div class="activity-row event-row" data-event-id="${ev.id}">
      <div class="activity-time">${escapeHTML(eventDate(ev))}</div>
      <div class="event-sev ${eventSeverityClass(ev.severity)}"><svg class="icon"><use href="#${eventIcon(ev.severity)}"/></svg></div>
      <div class="event-line"><strong>${escapeHTML(ev.title)}</strong>${ev.count > 1 ? ` ×${ev.count}` : ""}${eventSnippet(ev) ? " · " + escapeHTML(eventSnippet(ev)) : ""}</div>
    </div>
  `).join("");
  el.querySelectorAll("[data-event-id]").forEach((row) => {
    row.addEventListener("click", () => openEventModal(Number(row.dataset.eventId)));
  });
}

function renderEvents() {
  const list = $("events-list");
  if (!list) return;
  const events = state.events || [];
  if (!events.length) {
    list.innerHTML = `<div class="empty">No hay eventos para estos filtros.</div>`;
  } else {
    list.innerHTML = events.map((ev) => `
      <div class="event-row" data-event-id="${ev.id}">
        <div class="event-date">${escapeHTML(eventDate(ev))}</div>
        <div class="event-sev ${eventSeverityClass(ev.severity)}"><svg class="icon"><use href="#${eventIcon(ev.severity)}"/></svg></div>
        <div class="event-kind">${escapeHTML(eventKindLabel(ev.kind))}</div>
        <div class="event-line"><strong>${escapeHTML(ev.title)}</strong>${ev.count > 1 ? ` ×${ev.count}` : ""}${eventSnippet(ev) ? " · " + escapeHTML(eventSnippet(ev)) : ""}</div>
      </div>
    `).join("");
    list.querySelectorAll("[data-event-id]").forEach((row) => {
      row.addEventListener("click", () => openEventModal(Number(row.dataset.eventId)));
    });
  }
  const total = state.eventsTotal || 0;
  const start = total ? (state.eventsPage - 1) * state.eventsPageSize + 1 : 0;
  const end = Math.min(total, state.eventsPage * state.eventsPageSize);
  $("events-count").textContent = `${total} evento${total === 1 ? "" : "s"}`;
  $("events-page-info").textContent = `${start}–${end} de ${total}`;
  $("events-prev").disabled = state.eventsPage <= 1;
  $("events-next").disabled = end >= total;
  $("nav-events").textContent = total;
}

async function refreshEvents() {
  const params = new URLSearchParams({
    offset: String((state.eventsPage - 1) * state.eventsPageSize),
    limit: String(state.eventsPageSize),
    q: $("events-q") ? $("events-q").value.trim() : "",
    type: $("events-type") ? $("events-type").value : "all",
    severity: $("events-severity") ? $("events-severity").value : "all",
  });
  if ($("events-from") && $("events-from").value) params.set("from", $("events-from").value);
  if ($("events-to") && $("events-to").value) params.set("to", $("events-to").value);
  const page = await api("/api/events/history?" + params.toString());
  state.events = page.items || [];
  state.eventsTotal = page.total || 0;
  renderEvents();
}

async function refreshRecentEvents() {
  const page = await api("/api/events/history?limit=5&offset=0");
  state.recentEvents = page.items || [];
  renderActivity();
}

function openEventModal(id) {
  const ev = (state.events || []).find((x) => x.id === id) || (state.recentEvents || []).find((x) => x.id === id);
  if (!ev) return;
  $("event-modal-title").textContent = ev.title || "Evento";
  $("event-modal-sub").textContent = `${eventKindLabel(ev.kind)} · ${eventDate(ev, true)}`;
  $("event-modal-kind").textContent = eventKindLabel(ev.kind);
  $("event-modal-time").textContent = eventDate(ev, true);
  $("event-modal-detail").textContent = ev.detail || "Sin detalle adicional.";
  $("event-modal").classList.add("open");
}

function closeEventModal() { $("event-modal").classList.remove("open"); }

function statusInfo(d) {
  switch (d.state) {
    case "complete": return { label: "Completo", cls: "ok" };
    case "error": return { label: "Error", cls: "bad" };
    case "downloading": return { label: "Descargando", cls: "ok" };
    case "verifying": return { label: "Verificando", cls: "warn" };
    case "fetching_metadata": return { label: "Metadatos", cls: "info" };
    case "queued_peer": return { label: "En cola", cls: "warn" };
    case "connecting": return { label: "Conectando", cls: "info" };
    case "queued": return { label: "En cola", cls: "warn" };
    case "paused": return { label: "Pausada", cls: "warn" };
    default: return { label: d.state || "—", cls: "" };
  }
}

function progressClass(d) {
  if (d.state === "complete") return "green";
  if (d.state === "error") return "red";
  if (d.state === "queued" || d.state === "queued_peer" || d.state === "paused") return "amber";
  return "";
}

function progressPct(d) {
  if (!d.size) return 0;
  return Math.min(100, Math.max(0, Math.round((d.done / d.size) * 100)));
}

let downloadsRenderTimer = null;

function renderDownloads() {
  if (downloadsRenderTimer) return;
  downloadsRenderTimer = setTimeout(() => {
    downloadsRenderTimer = null;
    renderDownloadsNow();
  }, 240);
}

function downloadSpeed(d) {
  if (!d) return 0;
  if (d.network === "Torrent" && Number.isFinite(Number(d.speed))) return Number(d.speed);
  const v = state.currentSpeeds ? state.currentSpeeds.get(d.hash) : 0;
  return Number.isFinite(v) ? v : 0;
}

// Sample eD2k/Kad download speeds once per second with a 10 s rolling window.
// The engine only updates done bytes when a 9.5 MB part completes, so a
// one-second delta would report 0 or a huge spike; a slightly wider window
// gives a smooth figure that matches the row and KPI readouts.
function sampleDownloadSpeeds(now) {
  const speeds = new Map();
  const keepMs = 10000;
  for (const d of state.downloads || []) {
    if (d.network === "Torrent") {
      const s = Number(d.speed);
      speeds.set(d.hash, Number.isFinite(s) && s > 0 ? s : 0);
      continue;
    }
    if (d.state !== "downloading") {
      state.downloadSamples.delete(d.hash);
      speeds.set(d.hash, 0);
      continue;
    }
    let samples = state.downloadSamples.get(d.hash);
    if (!samples) {
      samples = [];
      state.downloadSamples.set(d.hash, samples);
    }
    samples.push({ t: now, bytes: Number(d.done) || 0 });
    while (samples.length > 2 && now - samples[0].t > keepMs) samples.shift();
    const first = samples[0], last = samples[samples.length - 1];
    const dt = (last.t - first.t) / 1000;
    const bps = dt > 0 && last.bytes >= first.bytes ? (last.bytes - first.bytes) / dt : 0;
    speeds.set(d.hash, bps);
  }
  if (state.downloadSamples.size > speeds.size) {
    for (const key of Array.from(state.downloadSamples.keys())) {
      if (!speeds.has(key)) state.downloadSamples.delete(key);
    }
  }
  state.currentSpeeds = speeds;
  return speeds;
}

function downloadActionsHTML(d) {
  const hash = escapeHTML(d.hash);
  const isTorrent = d.network === "Torrent";
  const alt = isTorrent ? "" : `<button class="btn small icon-only" title="Buscar fuentes alternativas" data-tip="Buscar fuentes alternativas" data-alt-sources="${hash}"><svg class="icon"><use href="#i-radar"/></svg></button>`;
  const probe = isTorrent ? "" : `<button class="btn small icon-only" title="Verificar disponibilidad" data-tip="Verificar disponibilidad" data-probe="${hash}"><svg class="icon"><use href="#i-search"/></svg></button>`;
  const copy = isTorrent ? "" : `<button class="btn small icon-only" title="Copiar enlace eD2k" data-tip="Copiar enlace" data-copy-download="${hash}"><svg class="icon"><use href="#i-link"/></svg></button>`;
  const remove = `<button class="btn small icon-only" title="Quitar descarga" data-tip="Quitar" data-remove="${hash}"><svg class="icon"><use href="#i-trash"/></svg></button>`;
  const retry = d.state === "error" ? `<button class="btn small icon-only" title="Reintentar" data-tip="Reintentar" data-retry="${hash}"><svg class="icon"><use href="#i-refresh"/></svg></button>` : "";
  const seed = isTorrent ? `<button class="btn small icon-only admin-action ${d.seeding ? "secondary" : "ghost"}" title="${d.seeding ? "Desactivar seeding" : "Activar seeding"}" data-tip="${d.seeding ? "Desactivar seeding" : "Activar seeding"}" data-seed-toggle="${hash}" data-seed="${d.seeding ? "0" : "1"}"><svg class="icon"><use href="#i-upload"/></svg></button>` : "";
  const pause = d.state === "paused"
    ? `<button class="btn small icon-only" title="Reanudar" data-tip="Reanudar" data-resume="${hash}"><svg class="icon"><use href="#i-play"/></svg></button>`
    : (d.state === "complete" || d.state === "error" ? "" : `<button class="btn small icon-only" title="Pausar" data-tip="Pausar" data-pause="${hash}"><svg class="icon"><use href="#i-pause"/></svg></button>`);
  return `${pause}${retry}${seed}${alt}${probe}${copy}${remove}`;
}

function networkTag(network) {
  const label = network || "eD2k";
  const cls = label === "Kad" ? "kad" : label === "WEB" ? "web" : label === "Torrent" ? "torrent" : "ed2k";
  return `<span class="net-tag ${cls}">${escapeHTML(label)}</span>`;
}

function networkTags(networks) {
  const list = Array.isArray(networks) ? networks : (networks ? [networks] : []);
  return list.map((n) => networkTag(n)).join("");
}

function overviewDownloadRowHTML(d, speed) {
  const pct = progressPct(d);
  const sub = d.network === "Torrent"
    ? `${formatBytes(d.size)} · ${d.peers || 0} peers · ${d.seeds || 0} seeds`
    : `${formatBytes(d.size)} · ${d.sources || 0} fuentes`;
  return `
    <div class="dl-row">
      <div><div class="dl-name" title="${escapeHTML(d.name || d.hash)}">${escapeHTML(d.name || d.hash)} ${safetyBadge(d.safety)}</div><div class="dl-sub">${escapeHTML(sub)}</div></div>
      <div><div class="bar"><span style="width:${pct}%"></span></div><div class="dl-sub" style="margin-top:4px">${formatBytes(d.done)} · ${pct}%</div></div>
      <div class="speed-current">${speed ? escapeHTML(formatSpeed(speed)) : "—"}</div>
    </div>`;
}

function downloadRow(d, compact, speed) {
  const info = statusInfo(d);
  const pct = progressPct(d);
  const parts = d.parts ? `${d.parts_done || 0}/${d.parts}` : "—";
  const sub = d.network === "Torrent"
    ? `${formatBytes(d.size)} · ${d.peers || 0} peers · ${d.seeds || 0} seeds${d.error ? " · " + d.error : ""}`
    : `${formatBytes(d.size)} · ${d.sources || 0} fuentes${compact ? "" : ` · ${parts} partes${d.error ? " · " + d.error : ""}`}`;
  const status = `<span class="status ${info.cls}"><span class="dot"></span>${info.label}</span>`;
  if (compact) {
    return `
      <tr>
        <td class="name-cell"><div class="file-name" title="${escapeHTML(d.name)}">${escapeHTML(d.name || d.hash)} ${safetyBadge(d.safety)}</div><div class="file-sub">${escapeHTML(sub)}</div></td>
        <td class="num"><div class="progress ${progressClass(d)}"><span style="width:${pct}%"></span></div><div class="progress-meta"><span>${formatBytes(d.done)}</span><span>${pct}%</span></div></td>
        <td class="num">${speed ? formatSpeed(speed) : "—"}</td>
        <td>${status}</td>
      </tr>`;
  }
  return downloadRowHTML(d, speed);
}

function downloadRowHTML(d, speed) {
  const info = statusInfo(d);
  const pct = progressPct(d);
  const parts = d.parts ? `${d.parts_done || 0}/${d.parts}` : "—";
  const sub = d.network === "Torrent"
    ? `${formatBytes(d.size)} · ${d.peers || 0} peers · ${d.seeds || 0} seeds · ${d.files || 0} archivos${d.error ? " · " + d.error : ""}`
    : `${formatBytes(d.size)} · ${d.sources || 0} fuentes · ${parts} partes${d.error ? " · " + d.error : ""}`;
  return `
      <td class="name-cell"><div class="file-name dl-name" title="${escapeHTML(d.name)}"><span class="dl-name-text">${escapeHTML(d.name || d.hash)}</span> <span class="safety-slot">${safetyBadge(d.safety)}</span></div><div class="file-sub dl-sub">${escapeHTML(sub)}</div></td>
      <td class="dl-network">${networkTag(d.network)}</td>
      <td class="num"><div class="progress dl-progress ${progressClass(d)}"><span style="width:${pct}%"></span></div><div class="progress-meta dl-meta"><span>${formatBytes(d.done)}</span><span>${pct}%</span></div></td>
      <td class="num dl-speed">${speed ? formatSpeed(speed) : "—"}</td>
      <td class="num dl-sources">${d.sources || 0}</td>
      <td><span class="status dl-status ${info.cls}"><span class="dot"></span>${info.label}</span></td>
      <td class="actions dl-actions">${downloadActionsHTML(d)}</td>`;
}

function updateDownloadRow(tr, d, speed) {
  const info = statusInfo(d);
  const pct = progressPct(d);
  const parts = d.parts ? `${d.parts_done || 0}/${d.parts}` : "—";
  const name = tr.querySelector(".dl-name-text") || tr.querySelector(".dl-name");
  const safetySlot = tr.querySelector(".safety-slot");
  const sub = tr.querySelector(".dl-sub");
  const progress = tr.querySelector(".dl-progress");
  const meta = tr.querySelector(".dl-meta");
  const status = tr.querySelector(".dl-status");
  const actions = tr.querySelector(".dl-actions");
  if (name) { name.textContent = d.name || d.hash; }
  const nameWrap = tr.querySelector(".dl-name"); if (nameWrap) nameWrap.title = d.name || d.hash;
  if (safetySlot) safetySlot.innerHTML = safetyBadge(d.safety);
  if (sub) sub.textContent = d.network === "Torrent"
    ? `${formatBytes(d.size)} · ${d.peers || 0} peers · ${d.seeds || 0} seeds · ${d.files || 0} archivos${d.error ? " · " + d.error : ""}`
    : `${formatBytes(d.size)} · ${d.sources || 0} fuentes · ${parts} partes${d.error ? " · " + d.error : ""}`;
  if (progress) { progress.className = `progress dl-progress ${progressClass(d)}`; const bar = progress.querySelector("span"); if (bar) bar.style.width = `${pct}%`; }
  if (meta) meta.innerHTML = `<span>${formatBytes(d.done)}</span><span>${pct}%</span>`;
  const network = tr.querySelector(".dl-network"); if (network) network.innerHTML = networkTag(d.network);
  const speedEl = tr.querySelector(".dl-speed"); if (speedEl) speedEl.textContent = speed ? formatSpeed(speed) : "—";
  const sources = tr.querySelector(".dl-sources"); if (sources) sources.textContent = d.sources || 0;
  if (status) { status.className = `status dl-status ${info.cls}`; status.innerHTML = `<span class="dot"></span>${info.label}`; }
  const actionState = `${d.state}:${d.seeding ? "1" : "0"}`;
  if (actions && tr.dataset.actionState !== actionState) {
    actions.innerHTML = downloadActionsHTML(d);
    tr.dataset.actionState = actionState;
  }
  tr.dataset.row = d.hash;
}

function networkTotals(speeds) {
  let down = 0;
  for (const v of (speeds || state.currentSpeeds || new Map()).values()) down += Number(v) || 0;
  const sharedUp = (state.sharing && state.sharing.upload_speed) || 0;
  let up = sharedUp;
  for (const d of state.downloads || []) {
    if (d.network === "Torrent") up += Number(d.upload_speed) || 0;
  }
  return { down, up, sharedUp };
}

function sampleNetwork() {
  const t = Date.now();
  const speeds = sampleDownloadSpeeds(t);
  const now = networkTotals(speeds);
  state.netHistory.push({ t, down: now.down, up: now.up, sharedUp: now.sharedUp });
  if (state.netHistory.length > 120) state.netHistory.splice(0, state.netHistory.length - 120);
  renderNetworkChart();
  renderDownloadSpeedChart();
  renderUploadSpeedChart();
}

function renderNetworkChart() {
  const el = $("net-chart");
  if (!el) return;
  const points = state.netHistory || [];
  if (points.length < 2) {
    el.innerHTML = `<div class="hint">Recopilando muestras…</div>`;
    if ($("net-chart-label")) $("net-chart-label").textContent = "últimos 2 min";
    return;
  }
  const w = 1000, h = 120, pad = 6;
  const down = points.map((p) => p.down || 0);
  const up = points.map((p) => p.up || 0);
  const peak = Math.max(0, ...down, ...up);
  const max = Math.max(1, peak);
  const x = (i) => pad + (i * (w - 2 * pad) / Math.max(1, points.length - 1));
  const y = (v) => h - pad - (v / max) * (h - 2 * pad);
  const line = (arr) => arr.map((v, i) => `${i ? "L" : "M"}${x(i).toFixed(1)},${y(v).toFixed(1)}`).join(" ");
  const area = `${line(down)} L${x(down.length - 1).toFixed(1)},${h - pad} L${x(0).toFixed(1)},${h - pad} Z`;
  const grid = [0.25, 0.5, 0.75].map((f) => `<line class="grid-line" x1="${pad}" x2="${w - pad}" y1="${(h * f).toFixed(1)}" y2="${(h * f).toFixed(1)}"/>`).join("");
  const last = points[points.length - 1] || { down: 0, up: 0 };
  const speedText = (v) => (v >= 1 ? formatSpeed(v) : "0 B/s");
  el.innerHTML = `<div class="legend"><span><i class="down"></i>Bajada ${speedText(last.down || 0)}</span><span><i class="up"></i>Subida ${speedText(last.up || 0)}</span><span>máx ${speedText(peak)}</span></div><svg viewBox="0 0 ${w} ${h}" preserveAspectRatio="none">${grid}<path class="down-area" d="${area}"/><path class="down-line" d="${line(down)}"/><path class="up-line" d="${line(up)}"/></svg>`;
  if ($("net-chart-label")) $("net-chart-label").textContent = `${points.length} s · últimos 2 min`;
}

function cssColor(name, fallback) {
  const value = getComputedStyle(document.documentElement).getPropertyValue(name).trim();
  return value || fallback;
}

function chartPalette() {
  return {
    blue: cssColor("--accent", "#4C8DFF"),
    green: cssColor("--green", "#00C83C"),
    amber: cssColor("--amber", "#F5A623"),
    violet: cssColor("--violet", "#A78BFA"),
    cyan: cssColor("--cyan", "#38BDF8"),
    faint: cssColor("--faint", "#7C8796"),
  };
}

function withAlpha(hex, alphaHex) {
  return /^#[0-9a-f]{6}$/i.test(hex) ? hex + alphaHex : hex;
}

function drawAreaChart(canvas, seriesList, opts = {}) {
  if (!canvas) return;
  const ctx = canvas.getContext("2d");
  if (!ctx) return;
  const rect = canvas.getBoundingClientRect();
  if (rect.width < 2 || rect.height < 2) return;
  const dpr = window.devicePixelRatio || 1;
  canvas.width = Math.floor(rect.width * dpr);
  canvas.height = Math.floor(rect.height * dpr);
  ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
  const w = rect.width, h = rect.height;
  ctx.clearRect(0, 0, w, h);
  const lists = (seriesList || []).filter((s) => s && Array.isArray(s.values) && s.values.length);
  if (!lists.length) return;
  const pad = opts.pad || { l: 2, r: 4, t: 10, b: 2 };
  const pw = w - pad.l - pad.r, ph = h - pad.t - pad.b;
  const all = lists.flatMap((s) => s.values).filter((v) => Number.isFinite(v));
  if (!all.length) return;
  let yMin = opts.yMin != null ? opts.yMin : Math.min(...all) * 0.92;
  let yMax = opts.yMax != null ? opts.yMax : Math.max(...all) * 1.08;
  if (!Number.isFinite(yMin)) yMin = 0;
  if (!Number.isFinite(yMax)) yMax = yMin + 1;
  if (yMax <= yMin) yMax = yMin + 1;
  const xOf = (i, len) => pad.l + (i / Math.max(1, len - 1)) * pw;
  const yOf = (v) => pad.t + ph - ((v - yMin) / (yMax - yMin)) * ph;
  if (opts.grid) {
    ctx.strokeStyle = withAlpha(opts.gridColor || cssColor("--faint", "#7C8796"), "26");
    ctx.lineWidth = 1;
    for (let g = 0; g <= opts.grid; g++) {
      const y = pad.t + (ph / opts.grid) * g;
      ctx.beginPath();
      ctx.moveTo(pad.l, y + 0.5);
      ctx.lineTo(pad.l + pw, y + 0.5);
      ctx.stroke();
    }
  }
  lists.forEach((s, idx) => {
    const primary = s.primary != null ? s.primary : idx === 0;
    const len = s.values.length;
    const pts = s.values.map((v, i) => [xOf(i, len), yOf(v)]);
    const color = s.color || opts.color || "#4C8DFF";
    if (opts.fill !== false && primary && pts.length > 1) {
      const grad = ctx.createLinearGradient(0, pad.t, 0, pad.t + ph);
      grad.addColorStop(0, withAlpha(color, "52"));
      grad.addColorStop(1, withAlpha(color, "00"));
      ctx.beginPath();
      ctx.moveTo(pts[0][0], pad.t + ph);
      ctx.lineTo(pts[0][0], pts[0][1]);
      for (let i = 1; i < pts.length; i++) {
        const prev = pts[i - 1], cur = pts[i], cx = (prev[0] + cur[0]) / 2;
        ctx.bezierCurveTo(cx, prev[1], cx, cur[1], cur[0], cur[1]);
      }
      ctx.lineTo(pts[pts.length - 1][0], pad.t + ph);
      ctx.closePath();
      ctx.fillStyle = grad;
      ctx.fill();
    }
    ctx.beginPath();
    pts.forEach((pt, i) => {
      if (i === 0) ctx.moveTo(pt[0], pt[1]);
      else {
        const prev = pts[i - 1], cx = (prev[0] + pt[0]) / 2;
        ctx.bezierCurveTo(cx, prev[1], cx, pt[1], pt[0], pt[1]);
      }
    });
    ctx.strokeStyle = color;
    ctx.lineWidth = primary ? (opts.lineWidth || 1.9) : (opts.subLineWidth || 1.2);
    ctx.globalAlpha = primary ? 1 : (s.alpha != null ? s.alpha : 0.55);
    ctx.lineJoin = "round";
    ctx.lineCap = "round";
    ctx.stroke();
    ctx.globalAlpha = 1;
    if (primary && opts.endDot !== false) {
      const last = pts[pts.length - 1];
      ctx.beginPath();
      ctx.arc(last[0], last[1], 2.6, 0, Math.PI * 2);
      ctx.fillStyle = color;
      ctx.fill();
      ctx.beginPath();
      ctx.arc(last[0], last[1], 6, 0, Math.PI * 2);
      ctx.fillStyle = withAlpha(color, "22");
      ctx.fill();
    }
  });
}

function summaryOf(values) {
  const arr = (values || []).filter((v) => Number.isFinite(v));
  if (!arr.length) return { empty: true, min: 0, avg: 0, max: 0, last: 0, prev: 0 };
  let min = Infinity, max = -Infinity, sum = 0;
  for (const v of arr) { if (v < min) min = v; if (v > max) max = v; sum += v; }
  return {
    empty: false, min, max, avg: sum / arr.length,
    last: arr[arr.length - 1], prev: arr.length > 1 ? arr[arr.length - 2] : arr[arr.length - 1],
  };
}

function chartCeiling(values, floor) {
  const max = (values || []).reduce((m, v) => Math.max(m, Number(v) || 0), 0);
  return Math.max(floor, max * 1.2 || floor);
}

function setMetricCard(key, opts) {
  const card = document.querySelector(`.metric-card[data-metric="${key}"]`);
  if (!card) return;
  const st = summaryOf(opts.statsValues || []);
  const valEl = card.querySelector("[data-val]");
  const subEl = card.querySelector("[data-sub]");
  const trendEl = card.querySelector("[data-trend]");
  if (valEl) valEl.textContent = st.empty ? "—" : opts.value(st);
  if (subEl) subEl.textContent = opts.sub || "";
  if (trendEl) {
    if (st.empty) {
      trendEl.textContent = "—";
      trendEl.className = "metric-trend";
    } else {
      const delta = st.last - st.prev;
      trendEl.textContent = `${delta >= 0 ? "▲" : "▼"} ${opts.trend(Math.abs(delta))}`;
      trendEl.className = `metric-trend${delta < 0 ? " down" : ""}`;
    }
  }
  const minEl = card.querySelector("[data-min]");
  const avgEl = card.querySelector("[data-avg]");
  const maxEl = card.querySelector("[data-max]");
  if (minEl) minEl.textContent = st.empty ? "—" : opts.fmtStat(st.min);
  if (avgEl) avgEl.textContent = st.empty ? "—" : opts.fmtStat(st.avg);
  if (maxEl) maxEl.textContent = st.empty ? "—" : opts.fmtStat(st.max);
  drawAreaChart(card.querySelector("canvas[data-chart]"), opts.series, {
    grid: 3,
    pad: { l: 2, r: 4, t: 10, b: 2 },
    lineWidth: 2.1,
    yMin: opts.yMin,
    yMax: opts.yMax,
  });
}

async function refreshHostMetrics() {
  try {
    const data = await api("/api/host-metrics");
    if (data && typeof data === "object") state.hostMetrics = data;
    renderHostMetrics();
  } catch (_) {}
}

function renderHostMetrics() {
  const snap = state.hostMetrics;
  if (!snap) return;
  const hist = Array.isArray(snap.history) ? snap.history : [];
  const cur = hist[hist.length - 1] || snap.current || {};
  if ($("hm-hostname")) $("hm-hostname").textContent = snap.hostname || "servidor";
  if ($("hm-cpus")) $("hm-cpus").textContent = `${snap.cpu_count || 0} vCPU`;
  if ($("hm-ram")) $("hm-ram").textContent = cur.ram_total_bytes ? `${formatBytes(cur.ram_total_bytes)} RAM` : "RAM";
  if ($("hm-updated")) {
    const updated = snap.updated_at ? new Date(snap.updated_at) : null;
    if (updated && updated.getFullYear() > 2000) {
      const sec = Math.max(0, Math.round((Date.now() - updated.getTime()) / 1000));
      $("hm-updated").textContent = sec < 60 ? `hace ${sec} s` : `hace ${Math.floor(sec / 60)} min`;
    } else {
      $("hm-updated").textContent = "—";
    }
  }
  const cpu = hist.map((h) => Number(h.cpu) || 0);
  const load1 = hist.map((h) => Number(h.load1) || 0);
  const load5 = hist.map((h) => Number(h.load5) || 0);
  const load15 = hist.map((h) => Number(h.load15) || 0);
  const ioRead = hist.map((h) => Number(h.io_read_mb_s) || 0);
  const ioWrite = hist.map((h) => Number(h.io_write_mb_s) || 0);
  const ioTotal = hist.map((_, i) => ioRead[i] + ioWrite[i]);
  const disk = hist.map((h) => Number(h.disk_used_pct) || 0);
  const ram = hist.map((h) => Number(h.ram_used_pct) || 0);
  const pal = chartPalette();
  const lastCur = cur || {};

  let diskMin = 0, diskMax = 100;
  if (disk.length) {
    const mn = Math.min(...disk), mx = Math.max(...disk);
    diskMin = Math.max(0, mn - 2);
    diskMax = Math.min(100, mx + 2);
    if (diskMax - diskMin < 2) {
      diskMin = Math.max(0, diskMin - 1);
      diskMax = Math.min(100, diskMax + 1);
    }
  }

  setMetricCard("cpu", {
    series: [{ values: cpu, color: pal.blue, primary: true }],
    statsValues: cpu,
    yMin: 0, yMax: 100,
    value: (st) => `${fmtDec(st.last, 1)}%`,
    sub: `${snap.cpu_count || 0} vCPU`,
    trend: (d) => `${fmtDec(d, 1)}%`,
    fmtStat: (v) => `${fmtDec(v, 1)}%`,
  });
  setMetricCard("load", {
    series: [
      { values: load1, color: pal.amber, primary: true },
      { values: load5, color: pal.amber, primary: false },
      { values: load15, color: pal.amber, primary: false },
    ],
    statsValues: load1,
    yMin: 0, yMax: chartCeiling([...load1, ...load5, ...load15], 4),
    value: (st) => fmtDec(st.last, 2),
    sub: `1m · 5m ${fmtDec(lastCur.load5, 2)} · 15m ${fmtDec(lastCur.load15, 2)}`,
    trend: (d) => fmtDec(d, 2),
    fmtStat: (v) => fmtDec(v, 2),
  });
  setMetricCard("io", {
    series: [
      { values: ioRead, color: pal.green, primary: true },
      { values: ioWrite, color: pal.cyan, primary: false },
    ],
    statsValues: ioTotal,
    yMin: 0, yMax: chartCeiling(ioTotal, 1),
    value: (st) => `${fmtDec(st.last, 1)} MB/s`,
    sub: `R ${fmtDec(lastCur.io_read_mb_s, 1)} · W ${fmtDec(lastCur.io_write_mb_s, 1)} MB/s`,
    trend: (d) => `${fmtDec(d, 1)} MB/s`,
    fmtStat: (v) => `${fmtDec(v, 1)} MB/s`,
  });
  setMetricCard("disk", {
    series: [],
    statsValues: disk,
    yMin: diskMin, yMax: diskMax,
    value: (st) => `${fmtDec(st.last, 1)}%`,
    sub: lastCur.disk_total_bytes ? `usado · ${formatBytes(lastCur.disk_free_bytes)} libres` : "",
    trend: (d) => `${fmtDec(d, 1)}%`,
    fmtStat: (v) => `${fmtDec(v, 1)}%`,
  });
  const diskCard = document.querySelector('.metric-card[data-metric="disk"]');
  if (diskCard) {
    const total = Number(lastCur.disk_total_bytes || 0);
    const free = Math.max(0, Math.min(total, Number(lastCur.disk_free_bytes || 0)));
    const used = total > 0 ? Math.max(0, total - free) : 0;
    const usedPct = total > 0 ? (used / total) * 100 : 0;
    const freePct = total > 0 ? (free / total) * 100 : 0;
    const usedEl = diskCard.querySelector("[data-disk-used]");
    const freeEl = diskCard.querySelector("[data-disk-free]");
    if (usedEl) usedEl.style.width = `${usedPct}%`;
    if (freeEl) freeEl.style.width = `${freePct}%`;
    const totalEl = diskCard.querySelector("[data-disk-total]");
    if (totalEl) totalEl.textContent = total > 0 ? formatBytes(total) : "—";
    const freePctEl = diskCard.querySelector("[data-disk-free-pct]");
    if (freePctEl) freePctEl.textContent = total > 0 ? `${fmtDec(freePct, 1)}%` : "—";
  }
  setMetricCard("ram", {
    series: [{ values: ram, color: pal.violet, primary: true }],
    statsValues: ram,
    yMin: 0, yMax: 100,
    value: () => lastCur.ram_total_bytes
      ? `${formatBytes(lastCur.ram_used_bytes)} / ${formatBytes(lastCur.ram_total_bytes)}`
      : "—",
    sub: `${fmtDec(lastCur.ram_used_pct, 1)}% usada`,
    trend: (d) => `${fmtDec(d, 1)}%`,
    fmtStat: (v) => `${fmtDec(v, 1)}%`,
  });
}

function renderDownloadSpeedChart() {
  const canvas = $("dl-chart");
  if (!canvas) return;
  const points = state.netHistory || [];
  const downValues = points.map((p) => Number(p.down) || 0);
  const upValues = points.map((p) => Number(p.sharedUp) || 0);
  const legend = $("dl-chart-legend");
  if (downValues.length < 2) {
    drawAreaChart(canvas, []);
    const overlay = $("dl-chart-overlay");
    if (overlay) overlay.innerHTML = '—<span>KB/s</span>';
    if (legend) legend.innerHTML = `<span><i class="down"></i>Bajada —</span><span><i class="up"></i>Subida —</span>`;
    if ($("dl-chart-stats")) $("dl-chart-stats").textContent = "min — · avg — · max —";
    return;
  }
  const lastDown = downValues[downValues.length - 1];
  const lastUp = upValues[upValues.length - 1];
  const stDown = summaryOf(downValues);
  const stUp = summaryOf(upValues);
  const pal = chartPalette();
  drawAreaChart(canvas, [
    { values: downValues, color: pal.blue, primary: true },
    { values: upValues, color: pal.green, primary: false, alpha: 0.9 },
  ], {
    grid: 4,
    pad: { l: 4, r: 4, t: 10, b: 4 },
    lineWidth: 2.1,
    subLineWidth: 1.7,
    yMin: 0,
    yMax: Math.max(Math.max(stDown.max, stUp.max) * 1.2, 1024),
  });
  const overlay = $("dl-chart-overlay");
  if (overlay) {
    const parts = speedParts(lastDown);
    overlay.innerHTML = `${escapeHTML(parts.value)}<span>${escapeHTML(parts.unit)}</span>`;
  }
  if (legend) {
    legend.innerHTML = `<span><i class="down"></i>Bajada ${escapeHTML(formatSpeed(lastDown))}</span><span><i class="up"></i>Subida ${escapeHTML(formatSpeed(lastUp))}</span>`;
  }
  if ($("dl-chart-stats")) {
    const bits = [];
    if (stDown.max >= 1) bits.push(`bajada min ${speedStat(stDown.min)} · avg ${speedStat(stDown.avg)} · max ${speedStat(stDown.max)}`);
    if (stUp.max >= 1) bits.push(`subida min ${speedStat(stUp.min)} · avg ${speedStat(stUp.avg)} · max ${speedStat(stUp.max)}`);
    $("dl-chart-stats").textContent = bits.length ? bits.join(" · ") : "min — · avg — · max —";
  }
}

function renderUploadSpeedChart() {
  const canvas = $("up-chart");
  if (!canvas) return;
  const points = state.netHistory || [];
  const values = points.map((p) => Number(p.sharedUp) || 0);
  if (values.length < 2) {
    drawAreaChart(canvas, []);
    const overlay = $("up-chart-overlay");
    if (overlay) overlay.innerHTML = '—<span>KB/s</span>';
    if ($("up-chart-stats")) $("up-chart-stats").textContent = "min — · avg — · max —";
    return;
  }
  const last = values[values.length - 1];
  const st = summaryOf(values);
  const pal = chartPalette();
  drawAreaChart(canvas, [{ values, color: pal.green, primary: true }], {
    grid: 4,
    pad: { l: 4, r: 4, t: 10, b: 4 },
    lineWidth: 2.1,
    yMin: 0,
    yMax: Math.max(st.max * 1.2, 1024),
  });
  const overlay = $("up-chart-overlay");
  if (overlay) {
    const parts = speedParts(last);
    overlay.innerHTML = `${escapeHTML(parts.value)}<span>${escapeHTML(parts.unit)}</span>`;
  }
  if ($("up-chart-stats")) {
    $("up-chart-stats").textContent = st.max < 1
      ? "min — · avg — · max —"
      : `min ${speedStat(st.min)} · avg ${speedStat(st.avg)} · max ${speedStat(st.max)}`;
  }
}

function matchesDownloadFilter(d, filter) {
  switch (filter) {
    case "downloading": return ["downloading", "verifying", "fetching_metadata"].includes(d.state);
    case "queued": return ["queued", "queued_peer", "connecting", "paused"].includes(d.state);
    case "complete": return d.state === "complete";
    case "error": return d.state === "error";
    default: return true;
  }
}

function downloadSortValue(d, key, speeds) {
  switch (key) {
    case "progress": return d.size ? (Number(d.done) || 0) / Number(d.size) : 0;
    case "speed": return (speeds && speeds.get(d.hash)) || Number(d.speed) || 0;
    case "sources": return Number(d.sources) || 0;
    default: return 0;
  }
}

function sortDownloads(key) {
  if (state.downloadSortKey === key) {
    state.downloadSortDir *= -1;
  } else {
    state.downloadSortKey = key;
    state.downloadSortDir = -1;
  }
  renderDownloadsNow();
}

function sortedFilteredDownloads(all, speeds) {
  const filter = state.downloadFilter || "all";
  let list = all.filter((d) => matchesDownloadFilter(d, filter));
  const query = String(state.downloadFilterText || "").trim().toLowerCase();
  if (query) {
    list = list.filter((d) => `${d.name || ""} ${d.hash || ""} ${d.network || ""}`.toLowerCase().includes(query));
  }
  const key = state.downloadSortKey;
  if (key) {
    const dir = state.downloadSortDir || 1;
    list = list.slice().sort((a, b) => {
      const av = downloadSortValue(a, key, speeds);
      const bv = downloadSortValue(b, key, speeds);
      if (av === bv) return String(a.name || a.hash || "").localeCompare(String(b.name || b.hash || ""));
      return (av - bv) * dir;
    });
  }
  return list;
}

function renderDownloadsNow() {
  const all = state.downloads || [];
  const speeds = new Map();
  for (const d of all) speeds.set(d.hash, downloadSpeed(d));

  if (!state._safetySeen) state._safetySeen = new Map();
  for (const d of all) {
    const verdict = (d.safety && d.safety.verdict) || "unknown";
    const prev = state._safetySeen.get(d.hash);
    if (prev === undefined) { state._safetySeen.set(d.hash, verdict); continue; }
    if (verdict !== prev) {
      state._safetySeen.set(d.hash, verdict);
      if (verdict === "suspect" || verdict === "fake") {
        const label = SAFETY_LABELS[verdict] || verdict;
        const reason = (d.safety && d.safety.reasons && d.safety.reasons.find((r) => r.points > 0) || {}).text || "";
        toast(`${label}: ${d.name || d.hash}${reason ? " — " + reason : ""}`);
        const list = state.downloadEvents[d.hash] || [];
        list.unshift({ time: clock(), text: `Confianza: ${label}${reason ? " — " + reason : ""}` });
        state.downloadEvents[d.hash] = list.slice(0, 30);
      }
    }
  }

  for (const d of all) {
    const prev = state._downloadStates && state._downloadStates.get(d.hash);
    if (prev !== d.state && (d.state === "complete" || d.state === "error" || d.state === "paused")) {
      addDownloadEvent(d, d.state);
      if (d.state === "complete" || d.state === "error") {
        addActivity(d.state === "complete"
          ? `Descarga completada: <strong>${escapeHTML(d.name)}</strong>`
          : `Error en <strong>${escapeHTML(d.name)}</strong>: ${escapeHTML(d.error || "sin fuentes")}`,
          d.state === "complete" ? "ok" : "");
      }
    }
    if (!state._downloadStates) state._downloadStates = new Map();
    state._downloadStates.set(d.hash, d.state);
  }

  const active = all.filter((d) => !["complete", "error", "paused"].includes(d.state));
  const completed = all.filter((d) => d.state === "complete");
  const queued = all.filter((d) => ["queued", "queued_peer", "connecting", "paused"].includes(d.state));
  const sources = all.reduce((n, d) => n + (d.sources || 0), 0);
  const completedBytes = completed.reduce((n, d) => n + (d.size || 0), 0);

  $("nav-downloads").textContent = active.length;
  $("downloads-hint").textContent = `${active.length} activa${active.length === 1 ? "" : "s"}`;
  $("kpi-active").textContent = active.length;
  $("kpi-active-note").textContent = `${completed.length} completadas`;
  $("kpi-sources").textContent = sources;
  $("kpi-queue").textContent = queued.length;
  $("kpi-completed").textContent = completed.length;
  $("kpi-completed-note").textContent = `${formatBytes(completedBytes)} en total`;
  const down = [...speeds.values()].reduce((n, v) => n + v, 0);
  const ed2kDown = all.reduce((n, d) => n + (d.network === "Torrent" ? 0 : (speeds.get(d.hash) || 0)), 0);
  if (ed2kDown) {
    const parts = speedParts(ed2kDown);
    $("speed-down").innerHTML = `${escapeHTML(parts.value)}<span class="unit">${escapeHTML(parts.unit)}</span>`;
  } else {
    $("speed-down").innerHTML = `—<span class="unit">MB/s</span>`;
  }
  const upSpeed = state.sharing ? state.sharing.upload_speed : 0;
  if (upSpeed) {
    const parts = speedParts(upSpeed);
    $("speed-up").innerHTML = `${escapeHTML(parts.value)}<span class="unit">${escapeHTML(parts.unit)}</span>`;
  } else {
    $("speed-up").innerHTML = `—<span class="unit">KB/s</span>`;
  }

  const pausedCount = all.filter((d) => d.state === "paused").length;
  const queueOnly = all.filter((d) => ["queued", "queued_peer", "connecting"].includes(d.state)).length;
  const dlStatus = $("downloads-status");
  if (dlStatus) {
    if (active.length > 0) {
      dlStatus.className = "status ok";
      dlStatus.innerHTML = `<span class="dot green"></span>Descargando`;
    } else if (pausedCount > 0) {
      dlStatus.className = "status paused";
      dlStatus.innerHTML = `<span class="dot amber"></span>Pausada${pausedCount === 1 ? "" : "s"}`;
    } else {
      dlStatus.className = "status";
      dlStatus.innerHTML = `<span class="dot"></span>Sin descargas`;
    }
  }
  if ($("downloads-summary")) {
    $("downloads-summary").textContent = `${active.length} activa${active.length === 1 ? "" : "s"} · ${queueOnly} en cola · ${completed.length} completada${completed.length === 1 ? "" : "s"}`;
  }
  if ($("dl-kpi-active")) $("dl-kpi-active").textContent = active.length;
  if ($("dl-kpi-active-note")) $("dl-kpi-active-note").textContent = `${queueOnly} en cola · ${pausedCount} pausada${pausedCount === 1 ? "" : "s"}`;
  if ($("dl-kpi-speed")) $("dl-kpi-speed").textContent = down ? formatSpeed(down) : "—";
  if ($("dl-kpi-speed-note")) {
    const maxDown = (state.netHistory || []).reduce((max, p) => Math.max(max, p.down || 0), 0);
    $("dl-kpi-speed-note").textContent = maxDown > 0 ? `ahora mismo · máx ${formatSpeed(maxDown)}` : "ahora mismo";
  }
  if ($("dl-kpi-sources")) $("dl-kpi-sources").textContent = sources;
  if ($("dl-kpi-completed")) $("dl-kpi-completed").textContent = completed.length;
  if ($("dl-kpi-completed-note")) $("dl-kpi-completed-note").textContent = `${formatBytes(completedBytes)} en total`;

  const overview = $("overview-downloads");
  if (overview) {
    const rows = active.slice(0, 5);
    overview.innerHTML = rows.length
      ? rows.map((d) => overviewDownloadRowHTML(d, speeds.get(d.hash))).join("")
      : `<div class="empty">Sin descargas en curso.</div>`;
  }

  const table = $("downloads-body");
  if (table) {
    document.querySelectorAll("#download-filters [data-download-filter]").forEach((btn) => {
      btn.classList.toggle("active", btn.dataset.downloadFilter === (state.downloadFilter || "all"));
    });
    document.querySelectorAll("th[data-dl-sort]").forEach((th) => {
      th.classList.toggle("asc", th.dataset.dlSort === state.downloadSortKey && state.downloadSortDir > 0);
      th.classList.toggle("desc", th.dataset.dlSort === state.downloadSortKey && state.downloadSortDir < 0);
    });
    const visible = sortedFilteredDownloads(all, speeds);
    if ($("downloads-visible-hint")) $("downloads-visible-hint").textContent = `Mostrando ${visible.length} de ${all.length}`;
    if ($("downloads-sort-hint")) {
      const labels = { progress: "Progreso", speed: "Velocidad", sources: "Fuentes" };
      $("downloads-sort-hint").textContent = state.downloadSortKey
        ? `Ordenado por ${labels[state.downloadSortKey] || state.downloadSortKey} ${state.downloadSortDir > 0 ? "↑" : "↓"}`
        : "Sin ordenar";
    }
    const existing = new Map([...table.querySelectorAll("tr[data-row]")].map((tr) => [tr.dataset.row, tr]));
    const seen = new Set();
    const empty = table.querySelector("tr.empty");
    if (!visible.length) {
      for (const [, tr] of existing) tr.remove();
      if (!empty) {
        const row = document.createElement("tr");
        row.className = "empty";
        row.innerHTML = `<td colspan="7"></td>`;
        table.appendChild(row);
      }
      const emptyRow = table.querySelector("tr.empty");
      if (emptyRow && emptyRow.firstElementChild) {
        emptyRow.firstElementChild.textContent = all.length ? "No hay descargas con este filtro." : "Sin descargas todavía.";
      }
    } else {
      if (empty) empty.remove();
      for (const d of visible) {
        const speed = speeds.get(d.hash) || 0;
        let tr = existing.get(d.hash);
        if (!tr) {
          tr = document.createElement("tr");
          tr.dataset.row = d.hash;
          tr.dataset.actionState = `${d.state}:${d.seeding ? "1" : "0"}`;
          tr.innerHTML = downloadRowHTML(d, speed);
        } else {
          updateDownloadRow(tr, d, speed);
        }
        table.appendChild(tr);
        seen.add(d.hash);
      }
      for (const [hash, tr] of existing) if (!seen.has(hash)) tr.remove();
    }
  }

  renderDownloadDetail();
}

function addDownloadEvent(d, nextState) {
  const label = statusInfo({ state: nextState }).label;
  const list = state.downloadEvents[d.hash] || [];
  const last = list[0];
  if (last && last.text === `Estado: ${label}`) return;
  list.unshift({ time: clock(), text: `Estado: ${label}` });
  state.downloadEvents[d.hash] = list.slice(0, 30);
}

function setDetailTab(tab) {
  document.querySelectorAll(".detail-tab").forEach((b) => b.classList.toggle("active", b.dataset.detailTab === tab));
  document.querySelectorAll(".detail-panel").forEach((p) => p.classList.toggle("active", p.dataset.detailPanel === tab));
}

async function loadPeerProbes(hash) {
  const status = await api(`/api/downloads/${encodeURIComponent(hash)}/peers`);
  if (status.probing || (status.results || []).length) state.probes[hash] = status;
  if (status.probing) pollPeerProbes(hash);
  if (state.detailHash === hash) renderDownloadDetail();
  return status;
}

async function probeDownload(hash) {
  try {
    const status = await api(`/api/downloads/${encodeURIComponent(hash)}/probe`, { method: "POST" });
    state.probes[hash] = status;
    if (state.detailHash === hash) setDetailTab("sources");
    renderDownloadDetail();
    pollPeerProbes(hash);
    toast("Verificando disponibilidad de fuentes…");
  } catch (err) { toast(err.message); }
}

function pollPeerProbes(hash) {
  if (state.probeTimers[hash]) return;
  state.probeTimers[hash] = setInterval(async () => {
    try {
      const status = await api(`/api/downloads/${encodeURIComponent(hash)}/peers`);
      state.probes[hash] = status;
      if (state.detailHash === hash) renderDownloadDetail();
      if (!status.probing) {
        clearInterval(state.probeTimers[hash]);
        delete state.probeTimers[hash];
      }
    } catch (_) {
      clearInterval(state.probeTimers[hash]);
      delete state.probeTimers[hash];
    }
  }, 1000);
}

function openAltSources(hash) {
  const d = state.downloads.find((x) => x.hash === hash);
  state.altSources = { hash, name: d ? d.name : "", loading: true, data: null, error: "" };
  $("alt-sources-modal").classList.add("open");
  renderAltSources();
  api(`/api/downloads/${encodeURIComponent(hash)}/alternatives`, { method: "POST" })
    .then((data) => {
      if (!state.altSources || state.altSources.hash !== hash) return;
      state.altSources.loading = false;
      state.altSources.data = data;
      renderAltSources();
      refreshDownloads().catch(() => {});
    })
    .catch((err) => {
      if (!state.altSources || state.altSources.hash !== hash) return;
      state.altSources.loading = false;
      state.altSources.error = err.message;
      renderAltSources();
    });
}

function closeAltSources() {
  $("alt-sources-modal").classList.remove("open");
  state.altSources = null;
}

function renderAltSources() {
  const a = state.altSources;
  if (!a) return;
  $("alt-sources-file").textContent = a.name || a.hash;
  const status = $("alt-sources-status");
  const wrap = $("alt-sources-wrap");
  const body = $("alt-sources-body");
  if (a.loading) {
    status.textContent = "Consultando servidores y Kad. Puede tardar unos segundos…";
    wrap.hidden = true;
    return;
  }
  if (a.error) {
    status.textContent = a.error;
    wrap.hidden = true;
    return;
  }
  const r = a.data || {};
  const sources = r.sources || 0;
  const fresh = r.new_sources || 0;
  let text = `${sources} fuente${sources === 1 ? "" : "s"} conocida${sources === 1 ? "" : "s"}`;
  if (fresh) text += ` · ${fresh} nueva${fresh === 1 ? "" : "s"}`;
  const errText = r.error === "not connected to a server" ? "sin servidor eD2k conectado" : r.error;
  if (errText) text += ` · ${errText}`;
  if (sources > 0) {
    text += ". Pulsa «Verificar disponibilidad» para comprobar si responden.";
  } else {
    text += ". No hay fuentes para este hash; estas son otras copias encontradas en Kad.";
  }
  const alts = r.alternatives || [];
  if (sources === 0 && !alts.length) {
    text = "No hay fuentes para este hash ni otras copias con fuentes en Kad.";
  }
  status.textContent = text;
  wrap.hidden = !alts.length;
  body.innerHTML = alts.map((alt) => `
    <tr>
      <td><div class="file-name" title="${escapeHTML(alt.name)}">${escapeHTML(alt.name || "(sin nombre)")}</div><div class="file-sub mono">${escapeHTML(shortHash(alt.hash))}</div></td>
      <td class="num">${formatBytes(alt.size)}</td>
      <td class="num">${alt.sources > 0 ? formatInt(alt.sources) : "—"}</td>
      <td>${networkTag(alt.network)}</td>
      <td class="actions"><button class="btn small primary" data-alt-download="${escapeHTML(alt.hash)}"><svg class="icon"><use href="#i-download"/></svg>Descargar</button></td>
    </tr>`).join("");
  body.querySelectorAll("[data-alt-download]").forEach((btn) => {
    btn.addEventListener("click", () => addAltDownload(btn.dataset.altDownload));
  });
}

async function addAltDownload(hash) {
  const alt = ((state.altSources && state.altSources.data && state.altSources.data.alternatives) || []).find((x) => x.hash === hash);
  if (!alt) return;
  try {
    await api("/api/downloads", {
      method: "POST",
      body: JSON.stringify({
        hash: alt.hash, size: alt.size, name: alt.name,
        client_id: alt.client_id, port: alt.port, network: alt.network || "Kad",
        dir: state.settings ? state.settings.download_dir : "",
      }),
    });
    toast("Copia añadida a descargas");
    closeAltSources();
    refreshDownloads().catch(() => {});
  } catch (err) { toast(err.message); }
}

function openDownload(hash) {
  const target = state.downloads.find((d) => d.hash === hash);
  if (!target) return;
  state.detailHash = hash;
  if (!state.downloadEvents[hash]) {
    state.downloadEvents[hash] = [{ time: clock(), text: `Estado: ${statusInfo(target).label}` }];
  }
  setDetailTab("summary");
  $("download-modal").classList.add("open");
  renderDownloadDetail();
  if (target.network === "Torrent") loadTorrentDetails(hash).catch(() => {});
  else loadPeerProbes(hash).catch(() => {});
}

async function loadTorrentDetails(hash) {
  const d = state.downloads.find((x) => x.hash === hash);
  if (!d) return;
  const id = d.id || `torrent:${d.hash}`;
  const base = `/api/torrents/${encodeURIComponent(id)}`;
  const [files, peers, trackers] = await Promise.all([
    api(`${base}/files`).catch(() => []),
    api(`${base}/peers`).catch(() => []),
    api(`${base}/trackers`).catch(() => []),
  ]);
  state.torrentDetails[hash] = { files: files || [], peers: peers || [], trackers: trackers || [] };
  state.torrentDetailsAt[hash] = Date.now();
  if (state.detailHash === hash) renderDownloadDetail();
}

function openTorrentSourceModal(kind) {
  const d = state.downloads.find((x) => x.hash === state.detailHash);
  if (!d) return;
  state.sourceModal = { kind, hash: d.hash };
  const tracker = kind === "tracker";
  $("torrent-source-title").textContent = tracker ? "Añadir tracker" : "Añadir peer";
  $("torrent-source-label").textContent = tracker ? "URL del tracker" : "Dirección IP:puerto";
  $("torrent-source-input").placeholder = tracker ? "udp://tracker.example:6969/announce" : "1.2.3.4:51413";
  $("torrent-source-input").value = "";
  $("torrent-source-help").textContent = tracker
    ? "Puedes pegar varias URLs separadas por líneas o comas. Se añadirán al torrent y se persistirán."
    : "Puedes pegar varias direcciones IP:puerto separadas por líneas o comas.";
  $("torrent-source-modal").classList.add("open");
  $("torrent-source-input").focus();
}

function closeTorrentSourceModal() {
  $("torrent-source-modal").classList.remove("open");
  state.sourceModal = null;
}

async function submitTorrentSource() {
  const modal = state.sourceModal;
  if (!modal) return;
  const d = state.downloads.find((x) => x.hash === modal.hash);
  if (!d) return;
  const values = $("torrent-source-input").value.split(/[\n,]+/).map((v) => v.trim()).filter(Boolean);
  if (!values.length) { toast("Escribe al menos un valor."); return; }
  try {
    const id = d.id || `torrent:${d.hash}`;
    if (modal.kind === "tracker") {
      await api(`/api/torrents/${encodeURIComponent(id)}/trackers`, { method: "POST", body: JSON.stringify({ trackers: values }) });
    } else {
      await api(`/api/torrents/${encodeURIComponent(id)}/peers`, { method: "POST", body: JSON.stringify({ peers: values }) });
    }
    toast(modal.kind === "tracker" ? "Tracker añadido" : "Peer añadido");
    closeTorrentSourceModal();
    loadTorrentDetails(d.hash).catch(() => {});
  } catch (err) { toast(err.message); }
}

async function findTorrentSources(hash) {
  const d = state.downloads.find((x) => x.hash === hash);
  if (!d) return;
  const id = d.id || `torrent:${d.hash}`;
  const button = $("detail-find-sources");
  if (button) { button.disabled = true; button.textContent = "Buscando…"; }
  try {
    const report = await api(`/api/torrents/${encodeURIComponent(id)}/sources`, { method: "POST" });
    state.sourceReports[hash] = report;
    const bits = [`${report.trackers_ok}/${report.trackers} trackers`, `${report.seeders} seeds`, `${report.leechers} leechers`, `${report.peers_added} peers añadidos`];
    toast(bits.join(" · "));
    if (state.detailHash === hash) renderDownloadDetail();
    loadTorrentDetails(hash).catch(() => {});
  } catch (err) {
    toast(err.message);
  } finally {
    if (button) { button.disabled = false; button.innerHTML = '<svg class="icon"><use href="#i-search"/></svg>Buscar más fuentes'; }
  }
}

function closeDownload() {
  $("download-modal").classList.remove("open");
  state.detailHash = null;
}

function renderSpeedChart(d) {
  const el = $("detail-speed-chart");
  if (!el) return;
  const isTorrent = d.network === "Torrent";
  if (!isTorrent) {
    el.innerHTML = `<div class="hint">Historial disponible solo para torrents.</div>`;
    if ($("detail-speed-chart-label")) $("detail-speed-chart-label").textContent = "—";
    return;
  }
  const points = (d.speed_history || []).filter((p) => p && Number.isFinite(Number(p.download)) || Number.isFinite(Number(p.upload)));
  if (points.length < 2) {
    el.innerHTML = `<div class="hint">Recopilando muestras…</div>`;
    if ($("detail-speed-chart-label")) $("detail-speed-chart-label").textContent = "1 s";
    return;
  }
  const w = 600, h = 100, pad = 5;
  const down = points.map((p) => Number(p.download) || 0);
  const up = points.map((p) => Number(p.upload) || 0);
  const peak = Math.max(0, ...down, ...up);
  const max = Math.max(1, peak);
  const x = (i) => pad + (i * (w - 2 * pad) / Math.max(1, points.length - 1));
  const y = (v) => h - pad - (v / max) * (h - 2 * pad);
  const line = (arr) => arr.map((v, i) => `${i ? "L" : "M"}${x(i).toFixed(1)},${y(v).toFixed(1)}`).join(" ");
  const grid = [0.25, 0.5, 0.75].map((f) => `<line class="grid-line" x1="${pad}" x2="${w - pad}" y1="${(h * f).toFixed(1)}" y2="${(h * f).toFixed(1)}"/>`).join("");
  el.innerHTML = `<div class="legend"><span><i class="down"></i>Bajada</span><span><i class="up"></i>Subida</span><span>máx ${formatSpeed(max)}</span></div><svg viewBox="0 0 ${w} ${h}" preserveAspectRatio="none">${grid}<path class="down-line" d="${line(down)}"/><path class="up-line" d="${line(up)}"/></svg>`;
  if ($("detail-speed-chart-label")) $("detail-speed-chart-label").textContent = `${points.length} muestras · ${Math.max(1, Math.round(points.length))} s`;
}

function renderDownloadDetail() {
  const hash = state.detailHash;
  if (!hash || !$("download-modal").classList.contains("open")) return;
  const d = state.downloads.find((x) => x.hash === hash);
  if (!d) { closeDownload(); return; }
  const info = statusInfo(d);
  const pct = progressPct(d);
  const speed = state.currentSpeeds.get(hash) || 0;
  const isTorrent = d.network === "Torrent";

  $("detail-title").textContent = d.name || d.hash;
  $("detail-sub").textContent = `${formatBytes(d.size)} · ${d.network || "eD2k"} · ${shortHash(d.hash)}`;
  const safetyEl = $("detail-safety");
  if (safetyEl) {
    const s = d.safety;
    const hasInfo = s && (s.verdict !== "unknown" || (s.reasons && s.reasons.length) || (s.checks && s.checks.length));
    if (hasInfo) {
      safetyEl.hidden = false;
      safetyEl.className = `safety-banner ${s.verdict || ""}`;
      safetyEl.innerHTML = safetyPanelHTML(s, { hash: d.hash, network: d.network });
    } else {
      safetyEl.hidden = true;
      safetyEl.innerHTML = "";
    }
  }
  $("detail-done").innerHTML = `${formatBytes(d.done)}<small>de ${formatBytes(d.size)}</small>`;
  $("detail-pct").textContent = `${pct}%`;
  $("detail-progress-bar").style.width = `${pct}%`;
  $("detail-done-2").textContent = formatBytes(d.done);
  $("detail-size").textContent = formatBytes(d.size);
  const progress = document.querySelector(".detail-progress");
  if (progress) progress.className = `progress detail-progress ${progressClass(d)}`;
  $("detail-speed").textContent = speed ? formatSpeed(speed) : "—";
  if ($("detail-upload-speed")) $("detail-upload-speed").textContent = isTorrent && d.upload_speed ? formatSpeed(d.upload_speed) : "—";
  $("detail-sources").textContent = isTorrent
    ? `${d.peers || 0} peers · ${d.seeds || 0} seeds`
    : `${d.sources || 0} · ${d.active || 0} activas`;
  $("detail-network").textContent = d.network || "eD2k";
  $("detail-active").textContent = d.active || 0;
  $("detail-parts").textContent = isTorrent
    ? `${d.files || 0} archivos · ${d.parts_done || 0}/${d.parts || 0} piezas`
    : `${d.parts_done || 0} / ${d.parts || 0}`;
  $("detail-state").className = `status ${info.cls}`;
  $("detail-state").innerHTML = `<span class="dot"></span>${info.label}`;
  $("detail-hash").textContent = d.hash;
  $("detail-dir").textContent = d.dir || "—";
  $("detail-path").textContent = d.path || "—";
  if ($("detail-priority-row")) $("detail-priority-row").style.display = isTorrent ? "none" : "";
  if ($("detail-priority")) $("detail-priority").value = d.priority || "normal";
  $("detail-added").textContent = d.added_at ? new Date(d.added_at).toLocaleString(mzLocale()) : "—";
  $("detail-actions").innerHTML = downloadActionsHTML(d);
  renderSpeedChart(d);

  const chunksTab = document.querySelector('[data-detail-tab="chunks"]');
  const sourcesTab = document.querySelector('[data-detail-tab="sources"]');
  if (chunksTab) chunksTab.textContent = isTorrent ? "Archivos" : "Chunks";
  if (sourcesTab) sourcesTab.textContent = isTorrent ? "Peers" : "Fuentes";
  const chunksEl = $("detail-chunks");
  if (chunksEl) chunksEl.className = isTorrent ? "file-list" : "chunk-grid";
  if (isTorrent) {
    const detail = state.torrentDetails[hash] || { files: [], peers: [], trackers: [] };
    const files = detail.files || [];
    $("detail-chunks-label").textContent = `${files.length} archivos`;
    let done = 0, active = 0, pending = 0;
    $("detail-chunks").innerHTML = files.length
      ? files.map((f, i) => {
          const p = f.size ? Math.min(100, Math.round((f.done / f.size) * 100)) : 0;
          if (p >= 100) done++; else if (p > 0) active++; else pending++;
          const partMap = Array.isArray(f.parts_map) ? f.parts_map : [];
          let partsHTML = "";
          if (partMap.length) {
            partsHTML = `<div class="file-parts" aria-label="${f.parts_done || 0} de ${f.parts || partMap.length} partes completas">${partMap.map((v, pi) => `<span class="file-part ${v === 1 ? "done" : v === 2 ? "active" : ""}" title="Parte ${pi + 1}: ${v === 1 ? "completa" : v === 2 ? "descargando" : "pendiente"}"></span>`).join("")}</div>`;
          } else if (f.parts) {
            partsHTML = `<div class="file-part-bar"><span style="width:${p}%"></span></div>`;
          }
          return `<label class="file-row">
            <input type="checkbox" data-file-select="${i}" ${f.selected ? "checked" : ""} title="Descargar este archivo">
            <span class="file-row-main">
              <span class="file-row-title"><strong class="mono" title="${escapeHTML(f.path || f.name)}">${escapeHTML(f.name || f.path)}</strong><span class="hint">${formatBytes(f.size)}</span></span>
              ${partsHTML}
              <span class="file-row-meta"><span>${f.parts_done || 0} / ${f.parts || partMap.length || 0} partes</span><span>${formatBytes(f.done)} descargados</span></span>
            </span>
            <span class="status ${p >= 100 ? "ok" : p > 0 ? "warn" : ""}"><span class="dot"></span>${p}%</span>
          </label>`;
        }).join("")
      : `<div class="hint">Metadatos aún no disponibles.</div>`;
    $("detail-chunks-done").textContent = done;
    $("detail-chunks-active").textContent = active;
    $("detail-chunks-pending").textContent = pending;
    $("detail-chunks-total").textContent = files.length;
  } else {
    const map = Array.isArray(d.parts_map) && d.parts_map.length
      ? d.parts_map
      : Array.from({ length: d.parts || 0 }, (_, i) => (i < (d.parts_done || 0) ? 1 : 0));
    const chunkSize = d.parts ? Math.ceil(d.size / d.parts) : 0;
    $("detail-chunks-label").textContent = `${map.length} chunks${chunkSize ? " · " + formatBytes(chunkSize) : ""}`;
    let done = 0, active = 0, pending = 0;
    const chunks = map.map((v, i) => {
      let cls = "";
      let label = "pendiente";
      if (v === 1) { cls = "done"; label = "completo"; done++; }
      else if (v === 2) { cls = "active"; label = "descargando"; active++; }
      else pending++;
      return `<div class="chunk ${cls}" data-tip="Chunk ${i + 1} · ${label}"></div>`;
    });
    $("detail-chunks").innerHTML = chunks.join("") || `<div class="empty">Sin mapa de chunks.</div>`;
    $("detail-chunks-done").textContent = done;
    $("detail-chunks-active").textContent = active;
    $("detail-chunks-pending").textContent = pending;
    $("detail-chunks-total").textContent = map.length;
  }

  const addresses = d.source_addrs || [];
  const probe = state.probes[d.hash];
  const probeButton = $("detail-probe");
  probeButton.style.display = isTorrent ? "none" : "";
  const altButton = $("detail-alt-sources");
  if (altButton) altButton.style.display = isTorrent ? "none" : "";
  for (const id of ["detail-find-sources", "detail-add-peer", "detail-add-tracker"]) {
    const b = $(id); if (b) b.style.display = isTorrent ? "" : "none";
  }
  const report = isTorrent ? state.sourceReports[hash] : null;
  if (isTorrent) {
    const detail = state.torrentDetails[hash] || { peers: [], trackers: [] };
    const peers = detail.peers || [];
    const trackers = detail.trackers || [];
    $("detail-sources-label").textContent = `${peers.length} peers · ${trackers.length} trackers`;
    $("detail-probe-status").textContent = report
      ? `Última búsqueda: ${report.trackers_ok}/${report.trackers} trackers · ${report.seeders} seeds · ${report.leechers} leechers · ${report.peers_added} peers añadidos · caché ${report.cache_size}`
      : "";
    const peerRows = peers.map((p) => {
      const pct = Math.round((p.progress || 0) * 100);
      return `<div class="detail-source"><span class="mono">${escapeHTML(p.addr)}</span><span>${escapeHTML(p.client || "cliente desconocido")}</span><span class="status ${pct >= 100 ? "ok" : pct > 0 ? "warn" : ""}"><span class="dot"></span>${pct}% · ${formatSpeed(p.download_rate)}</span></div>`;
    }).join("");
    const trackerRows = trackers.map((t) => {
      const cls = t.status === "ok" ? "ok" : t.status === "error" ? "bad" : "warn";
      const when = t.last_response ? new Date(t.last_response).toLocaleTimeString(mzLocale()) : "—";
      const extra = t.error ? ` · ${escapeHTML(t.error)}` : "";
      const counts = (t.seeders || t.leechers) ? ` · ${t.seeders || 0} seeds / ${t.leechers || 0} leechers` : "";
      return `<div class="detail-source"><span class="mono" title="${escapeHTML(t.url)}">${escapeHTML(t.url)}</span><span class="status ${cls}"><span class="dot"></span>${escapeHTML(t.status || "unknown")}${extra}${counts}</span><span>${escapeHTML(when)}</span></div>`;
    }).join("");
    $("detail-source-list").innerHTML = peerRows || trackerRows
      ? `${peerRows}${trackerRows}`
      : `<div class="hint">Sin peers conectados todavía.</div>`;
  } else if (probe) {
    const results = probe.results || [];
    const withFile = results.filter((x) => x.has_file).length;
    const complete = results.filter((x) => x.complete).length;
    $("detail-sources-label").textContent = `${results.length || addresses.length} sondeados · ${withFile} con archivo · ${complete} completos`;
    probeButton.disabled = !!probe.probing;
    probeButton.innerHTML = `<svg class="icon"><use href="#i-search"/></svg>${probe.probing ? "Verificando…" : "Volver a verificar"}`;
    $("detail-probe-status").textContent = probe.probing
      ? "Sondeando fuentes: TCP, hello y disponibilidad del archivo…"
      : (probe.finished_at ? `Último sondeo: ${new Date(probe.finished_at).toLocaleString(mzLocale())}` : "");
    $("detail-source-list").innerHTML = results.length
      ? results.map((x) => {
          let status = "Sin conexión", cls = "bad";
          if (x.complete) { status = "Completo"; cls = "ok"; }
          else if (x.has_file) { status = `${x.available_parts}/${x.parts} partes`; cls = "warn"; }
          else if (x.tcp) { status = "Sin archivo"; cls = "bad"; }
          return `<div class="detail-source"><span class="mono">${escapeHTML(x.addr)}</span><span class="status ${cls}"><span class="dot"></span>${escapeHTML(status)}</span><span>${x.latency_ms ? x.latency_ms + " ms" : "—"}</span></div>`;
        }).join("")
      : `<div class="hint">No hay resultados todavía.</div>`;
  } else {
    $("detail-sources-label").textContent = `${addresses.length || d.sources || 0} fuentes conocidas · ${d.active || 0} activas`;
    probeButton.disabled = false;
    probeButton.innerHTML = `<svg class="icon"><use href="#i-search"/></svg>Verificar disponibilidad`;
    $("detail-probe-status").textContent = "";
    $("detail-source-list").innerHTML = addresses.length
      ? addresses.map((addr) => `<div class="detail-source"><span class="mono">${escapeHTML(addr)}</span><span class="pill">Sin verificar</span><span>—</span></div>`).join("")
      : `<div class="hint">No hay direcciones de fuentes disponibles para esta descarga.</div>`;
  }

  if (isTorrent) {
    const last = state.torrentDetailsAt[hash] || 0;
    if (Date.now() - last > 2000) {
      state.torrentDetailsAt[hash] = Date.now();
      loadTorrentDetails(hash).catch(() => {});
    }
  }

  const events = state.downloadEvents[d.hash] || [];
  $("detail-events").innerHTML = events.length
    ? events.map((e) => `<div class="detail-event"><span class="mono">${escapeHTML(e.time)}</span><span>${escapeHTML(e.text)}</span><span class="pill">UI</span></div>`).join("")
    : `<div class="hint">Sin eventos registrados desde que abriste la web.</div>`;
}

function handleDownloadAction(btn) {
  if (!btn) return;
  if (btn.dataset.seedToggle) return setTorrentSeed(btn.dataset.seedToggle, btn.dataset.seed === "1");
  if (btn.dataset.remove) return openDelete(btn.dataset.remove);
  if (btn.dataset.pause) return pauseDownload(btn.dataset.pause);
  if (btn.dataset.resume) return resumeDownload(btn.dataset.resume);
  if (btn.dataset.retry) return retryDownload(btn.dataset.retry);
  if (btn.dataset.altSources) return openAltSources(btn.dataset.altSources);
  if (btn.dataset.probe) { openDownload(btn.dataset.probe); setDetailTab("sources"); return probeDownload(btn.dataset.probe); }
  if (btn.dataset.copyDownload) return copyDownloadLink(btn.dataset.copyDownload);
}

async function setTorrentSeed(hash, enabled) {
  const d = state.downloads.find((x) => x.hash === hash);
  if (!d) return;
  try {
    const id = d.id || `torrent:${d.hash}`;
    await api(`/api/torrents/${encodeURIComponent(id)}/seed`, { method: "POST", body: JSON.stringify({ seed: enabled }) });
    toast(enabled ? "Seeding activado para este torrent" : "Seeding desactivado para este torrent");
    refreshDownloads();
    if (state.detailHash === hash) loadTorrentDetails(hash).catch(() => {});
  } catch (err) { toast(err.message); }
}

async function saveTorrentSelection(hash) {
  const d = state.downloads.find((x) => x.hash === hash);
  const detail = state.torrentDetails[hash];
  if (!d || !detail) return;
  try {
    const id = d.id || `torrent:${d.hash}`;
    const selected = (detail.files || []).filter((f) => f.selected).map((f) => f.path);
    await api(`/api/torrents/${encodeURIComponent(id)}/files`, { method: "PUT", body: JSON.stringify({ selected }) });
    toast("Selección de archivos actualizada");
    loadTorrentDetails(hash).catch(() => {});
  } catch (err) { toast(err.message); }
}

function attachCopyActions() {
  document.querySelectorAll("[data-copy]").forEach((btn) => {
    btn.addEventListener("click", () => {
      const d = state.downloads.find((x) => x.hash === btn.dataset.copy);
      if (!d) return;
      const link = `ed2k://|file|${String(d.name || "file.bin").replace(/\|/g, "_")}|${d.size}|${d.hash}|/`;
      navigator.clipboard.writeText(link).then(() => toast("Enlace copiado"));
    });
  });
}

function torrentNodeMode(t) {
  if (!t || !t.enabled) return "off";
  if (!t.running) return "error";
  if (t.inbound_seen || t.inbound_peers > 0) return "online";
  if (t.peers > 0) return "outbound";
  return "idle";
}

function torrentSpeedText(bps) {
  return bps > 0 ? formatSpeed(bps) : "0 B/s";
}

function renderTorrentStatus() {
  const t = state.torrentStatus;
  const row = $("sb-torrent");
  const panel = $("torrent-panel");
  if (!row || !panel) return;
  const mode = torrentNodeMode(t);
  const port = (t && t.port) || 0;
  const peers = (t && t.peers) || 0;
  const inbound = (t && t.inbound_peers) || 0;
  const outbound = (t && t.outbound_peers) || 0;
  const active = (t && t.active) || 0;
  const seeding = (t && t.seeding) || 0;
  const totalTorrents = (t && t.torrents) || 0;
  const dhtEnabled = !!(t && t.dht_enabled);
  const dhtNodes = (t && (t.dht_good_nodes || t.dht_nodes)) || 0;
  const dhtText = !t || !t.enabled ? "—" : (!dhtEnabled ? "desactivado" : (t.running ? (t.dht_active ? `${formatInt(dhtNodes)} nodos · activo` : "buscando nodos") : "—"));
  const torrentsText = !t || !t.enabled ? "—" : `${active} activo${active === 1 ? "" : "s"} · ${seeding} sembrando${totalTorrents > active + seeding ? ` · ${totalTorrents} en total` : ""}`;
  const speedText = !t || !t.enabled ? "—" : `${torrentSpeedText(t.download_speed)} ↓ · ${torrentSpeedText(t.upload_speed)} ↑`;

  let tone = "grey", rowVal = "Desactivado", stateCls = "", stateText = "Desactivado", stateDot = "", portSub = "cliente apagado";
  let recvCls = "", recvDot = "", recvText = "—";
  let tip = "BitTorrent desactivado · actívalo en Ajustes y reinicia el daemon";
  if (mode === "online") {
    tone = "green";
    rowVal = `:${port} · ${peers} peer${peers === 1 ? "" : "s"}`;
    stateCls = "ok"; stateDot = "green"; stateText = "Operativo";
    portSub = "abierto · TCP/UDP";
    recvCls = "ok"; recvDot = "green"; recvText = "Entrantes OK";
    tip = `BitTorrent: escuchando TCP/UDP ${port} · puerto accesible (peer entrante detectado) · DHT ${dhtNodes} nodos · ${peers} peers · ${active} torrents activos · ${seeding} sembrando`;
  } else if (mode === "outbound") {
    tone = "amber";
    rowVal = `Solo saliente · ${peers}`;
    stateCls = "warn"; stateDot = "amber"; stateText = "Solo saliente";
    portSub = "sin verificar · TCP/UDP";
    recvCls = "warn"; recvDot = "amber"; recvText = "Sin entrantes";
    tip = `BitTorrent: escuchando en ${port}, pero sin conexiones entrantes · posible NAT/firewall cerrado · DHT ${dhtNodes} nodos · ${peers} peers salientes`;
  } else if (mode === "idle") {
    tone = "amber";
    rowVal = `Sin peers · :${port}`;
    stateCls = "warn"; stateDot = "amber"; stateText = "Escuchando";
    portSub = "escuchando · TCP/UDP";
    recvCls = ""; recvDot = ""; recvText = "Sin entrantes todavía";
    tip = `BitTorrent: escuchando TCP/UDP ${port} · sin peers conectados · DHT ${dhtNodes} nodos · ${totalTorrents} torrents`;
  } else if (mode === "error") {
    tone = "red";
    rowVal = "Sin escucha";
    stateCls = "bad"; stateDot = ""; stateText = "Sin escucha";
    portSub = "no disponible";
    tip = "BitTorrent activado pero el cliente no está escuchando";
  }
  row.className = `net-row sidebar-torrent tone-${tone}`;
  row.title = tip;
  if ($("sb-torrent-val")) $("sb-torrent-val").textContent = rowVal;
  panel.classList.toggle("is-off", mode === "off");
  const stateEl = $("torrent-state");
  if (stateEl) {
    stateEl.className = `status ${stateCls}`;
    stateEl.innerHTML = `<span class="dot ${stateDot}"></span>${stateText}`;
  }
  if ($("torrent-port")) $("torrent-port").textContent = (!t || !t.enabled) ? "—" : String(port || "—");
  if ($("torrent-port-sub")) $("torrent-port-sub").textContent = portSub;
  if ($("torrent-peers")) $("torrent-peers").textContent = String(peers);
  if ($("torrent-peers-sub")) $("torrent-peers-sub").textContent = `${inbound} entrante${inbound === 1 ? "" : "s"} · ${outbound} saliente${outbound === 1 ? "" : "s"}`;
  if ($("torrent-dht")) $("torrent-dht").textContent = dhtText;
  if ($("torrents-summary")) $("torrents-summary").textContent = torrentsText;
  if ($("torrent-traffic")) $("torrent-traffic").textContent = speedText;
  const recvEl = $("torrent-recv");
  if (recvEl) {
    recvEl.className = `status ${recvCls}`;
    recvEl.innerHTML = `<span class="dot ${recvDot}"></span>${recvText}`;
  }
}

async function refreshTorrentStatus() {
  try {
    const data = await api("/api/torrents/status");
    if (data && typeof data === "object") state.torrentStatus = data;
    renderTorrentStatus();
  } catch (_) {}
}

function renderOverviewCharts() {
  const data = state.overviewHistory;
  const history = data && Array.isArray(data.history) ? data.history : [];
  const pal = chartPalette();
  const specs = [
    { key: "active", color: pal.blue, values: history.map((s) => Number(s.active_downloads) || 0) },
    { key: "sources", color: pal.green, values: history.map((s) => Number(s.sources) || 0) },
    { key: "queue", color: pal.amber, values: history.map((s) => Number(s.queue) || 0) },
    { key: "completed", color: pal.violet, values: history.map((s) => Number(s.completed) || 0) },
  ];
  for (const spec of specs) {
    const canvas = document.querySelector(`canvas[data-kpi-chart="${spec.key}"]`);
    if (!canvas) continue;
    if (spec.values.length < 2) {
      drawAreaChart(canvas, []);
      continue;
    }
    const max = Math.max(1, ...spec.values);
    drawAreaChart(canvas, [{ values: spec.values, color: spec.color, primary: true }], {
      grid: 2,
      pad: { l: 0, r: 0, t: 36, b: 6 },
      lineWidth: 1.8,
      yMin: 0,
      yMax: Math.max(max * 1.18, 2),
    });
  }
}

async function refreshOverviewHistory() {
  try {
    const data = await api("/api/overview-history");
    if (data && typeof data === "object") state.overviewHistory = data;
    renderOverviewCharts();
  } catch (_) {}
}

function renderStatus() {
  const s = state.status || {};
  const connected = !!s.connected;
  const name = s.server_name || s.server_addr || "sin conexión";
  const low = !!s.low_id;

  $("hero-title").textContent = connected ? `Conectado a ${name}` : "Sin conexión";
  if ($("hero-sub")) {
    const subText = connected ? (s.error || "") : (s.error || "Conecta a un servidor eD2k para empezar.");
    $("hero-sub").textContent = subText;
    $("hero-sub").style.display = subText ? "" : "none";
  }

  $("conn-kind").textContent = connected ? (low ? "LowID" : "HighID") : "—";
  $("conn-server").textContent = connected ? name : "sin conexión";
  $("conn-kad").textContent = `Kad ${kadNodeCount(s)}`;
  $("conn-dot").className = "dot " + (connected ? (low ? "amber" : "green") : "");
  $("conn-pill").className = "conn-pill";

  const chip = $("chip-id");
  chip.className = "chip " + (connected ? (low ? "amber" : "green") : "");
  chip.innerHTML = `<span class="dot ${connected ? (low ? "amber" : "green") : ""}"></span>${connected ? (low ? "LowID" : "HighID") : "—"}`;
  $("chip-tcp").textContent = (state.settings && state.settings.listen_addr) ? state.settings.listen_addr.split(":").pop() : "—";
  $("chip-udp").textContent = s.udp_port || "—";
  $("chip-users").textContent = connected ? formatInt(s.users) : "—";
  $("chip-files").textContent = connected ? formatInt(s.files) : "—";

  $("server-status").innerHTML = `<span class="dot ${connected ? "green" : ""}"></span>${connected ? "Online" : "Sin conexión"}`;
  $("server-name").textContent = connected ? name : "Sin conexión";
  $("server-addr").textContent = connected ? (s.server_addr || "") : "Conecta a un servidor eD2k.";
  $("server-client-id").textContent = connected ? (s.client_id_hex || "—") : "—";
  $("server-kind").textContent = connected ? (low ? "LowID" : "HighID") : "—";
  $("server-users").textContent = connected ? formatInt(s.users) : "—";
  $("server-files").textContent = connected ? formatInt(s.files) : "—";
  $("server-ping").textContent = connected && s.ping_ms ? `${s.ping_ms} ms` : "—";
  $("server-version").textContent = connected ? (s.version || "—") : "—";
  $("server-flag").textContent = connected ? flagEmoji(s.country_code) : "";
  $("conn-flag").textContent = connected ? flagEmoji(s.country_code) : "";
  $("server-description").textContent = connected ? (s.description || "Sin descripción.") : "Sin conexión.";
  $("server-message").textContent = connected ? (s.message || "Sin mensaje de bienvenida.") : "Conecta a un servidor eD2k para ver su mensaje.";
  $("disconnect-btn").disabled = !connected;
  if ($("app-version")) $("app-version").textContent = `v${s.app_version || "dev"} · motor MuleZ`;

  const kad = s.kad || {};
  $("kad-state").textContent = kad.bootstrapped
    ? `${formatInt(kad.contacts)} nodos`
    : (kad.running ? "buscando nodos" : "no disponible");
  $("kad-dot").className = "dot " + (kad.bootstrapped ? "green" : (kad.running ? "amber" : ""));
  $("ed2k-state").textContent = connected ? (low ? "LowID" : "HighID") : "—";

  const ed2kState = $("ed2k-net-state");
  ed2kState.className = `status ${connected ? "ok" : ""}`;
  ed2kState.innerHTML = `<span class="dot ${connected ? "green" : ""}"></span>${connected ? "Conectado" : "Sin conexión"}`;
  if ($("ed2k-net-sub")) $("ed2k-net-sub").textContent = connected ? name : "Sin servidor eD2k";
  $("ed2k-net-server").textContent = connected ? (s.server_addr || "—") : "—";
  $("ed2k-net-client").textContent = connected ? (s.client_id_hex || "—") : "—";
  $("ed2k-net-ping").textContent = connected && s.ping_ms ? `${s.ping_ms} ms` : "—";
  const kadState = $("kad-net-state");
  const kadOK = !!kad.bootstrapped;
  kadState.className = `status ${kadOK ? "ok" : (kad.running ? "warn" : "")}`;
  kadState.innerHTML = `<span class="dot ${kadOK ? "green" : (kad.running ? "amber" : "")}"></span>${kadOK ? "Conectado" : (kad.running ? "Bootstrapping" : "No iniciado")}`;
  $("kad-net-sub").textContent = kad.running ? `UDP ${kad.udp_port || "—"} · ${kadOK ? "bootstrapped" : "buscando nodos"}` : "Kad no iniciado";
  $("kad-net-contacts").textContent = kad.contacts ? `${formatInt(kad.contacts)} nodos` : "—";
  $("kad-net-id").textContent = kad.node_id ? shortHash(kad.node_id) : "—";
  $("kad-net-searches").textContent = kad.searches ? `${kad.searches} activas` : "0";

  const key = `${connected}|${s.server_addr || ""}|${s.client_id_hex || ""}|${low}`;
  if (state._statusKey !== key) {
    state._statusKey = key;
    if (connected) {
      addActivity(`Conectado a <strong>${escapeHTML(name)}</strong>${s.client_id_hex ? " · " + escapeHTML(s.client_id_hex) : ""}`, "ok");
    } else if (state.status) {
      addActivity("Sin servidor eD2k", "info");
    }
  }
}

function sizeFromOption(value) {
  const text = String(value || "").toUpperCase().replace(",", ".");
  const match = text.match(/([0-9.]+)\s*(KB|MB|GB|TB)?/);
  if (!match) return 0;
  const n = Number(match[1]) || 0;
  const unit = match[2] || "B";
  const mult = { B: 1, KB: 1024, MB: 1024 ** 2, GB: 1024 ** 3, TB: 1024 ** 4 }[unit] || 1;
  return Math.round(n * mult);
}

function findSearchTab(id) {
  return (state.searchTabs || []).find((t) => t.id === id) || null;
}

function activeSearchTab() {
  return findSearchTab(state.activeSearchID);
}

function ensureSearchTab(id) {
  id = id || "current";
  let tab = findSearchTab(id);
  if (tab) return tab;
  const pending = state.pendingSearch || {};
  tab = {
    id,
    query: pending.query || (id === "current" ? "Resultados actuales" : "Búsqueda"),
    network: pending.network || "all",
    includeTorrents: !!pending.includeTorrents,
    engineResults: [],
    torrentResults: [],
    torrentLoading: false,
    torrentError: "",
    results: [],
    filter: "",
    page: 1,
    loading: false,
    error: "",
  };
  state.searchTabs.push(tab);
  return tab;
}

function renderSearchTabs() {
  const panel = $("search-tabs-panel");
  const box = $("search-tabs");
  if (!panel || !box) return;
  panel.hidden = !state.searchTabs.length;
  box.innerHTML = state.searchTabs.map((tab) => `
    <button class="search-tab ${tab.id === state.activeSearchID ? "active" : ""}" data-search-tab="${escapeHTML(tab.id)}" title="${escapeHTML(tab.query)}">
      <span class="tab-label">${escapeHTML(tab.query)}</span>
      <span class="tab-count">${(tab.loading || tab.torrentLoading) ? "…" : tab.results.length}</span>
      <span class="tab-close" role="button" aria-label="Cerrar búsqueda" data-close-search="${escapeHTML(tab.id)}">×</span>
    </button>`).join("");
}

function activateSearchTab(id) {
  const tab = findSearchTab(id);
  if (!tab) return;
  state.activeSearchID = tab.id;
  state.results = tab.results || [];
  state.searchFilter = tab.filter || "";
  state.searchPage = tab.page || 1;
  if ($("search-filter")) $("search-filter").value = state.searchFilter;
  renderSearchTabs();
  renderResults();
}

function closeSearchTab(id) {
  const idx = state.searchTabs.findIndex((t) => t.id === id);
  if (idx < 0) return;
  state.searchTabs.splice(idx, 1);
  if (state.activeSearchID === id) {
    const next = state.searchTabs[Math.min(idx, state.searchTabs.length - 1)];
    if (next) activateSearchTab(next.id);
    else {
      state.activeSearchID = null;
      state.results = [];
      state.searchFilter = "";
      if ($("search-filter")) $("search-filter").value = "";
      renderSearchTabs();
      renderResults();
    }
  } else {
    renderSearchTabs();
  }
}

function normalizeSearchText(value) {
  return String(value || "").normalize("NFD").replace(/[\u0300-\u036f]/g, "").toLowerCase()
    .replace(/[._\-+/\\|:;,\[\]{}'`"!?*&]/g, " ")
    .replace(/\s+/g, " ").trim();
}

function searchFilterTokens(value) {
  const tokens = [];
  let current = "";
  let quoted = false;
  for (const ch of String(value || "")) {
    if (ch === '"') { quoted = !quoted; continue; }
    if (!quoted && /\s/.test(ch)) {
      if (current) { tokens.push(current); current = ""; }
    } else current += ch;
  }
  if (current) tokens.push(current);
  return tokens;
}

function filteredResults() {
  const type = ($("type") && $("type").value) || "Todos";
  const minSize = sizeFromOption(($("min") && $("min").value) || "Cualquiera");
  const maxSize = sizeFromOption(($("max") && $("max").value) || "Cualquiera");
  const minSources = Number(($("src") && $("src").value) || 0) || 0;
  const filterInput = $("search-filter");
  const rawFilter = filterInput ? filterInput.value : state.searchFilter;
  state.searchFilter = rawFilter;
  const tokens = searchFilterTokens(rawFilter);
  return (state.results || []).filter((r) => {
    if (tokens.length) {
      const haystack = normalizeSearchText(`${r.name || ""} ${r.hash || ""} ${r.type || ""}`);
      for (const raw of tokens) {
        const negative = raw.startsWith("-") && raw.length > 1;
        const token = normalizeSearchText(negative ? raw.slice(1) : raw);
        if (!token) continue;
        if (negative ? haystack.includes(token) : !haystack.includes(token)) return false;
      }
    }
    if (type !== "Todos" && (r.type || "Otro") !== type) return false;
    if (minSize && (r.size || 0) < minSize) return false;
    if (maxSize && (r.size || 0) > maxSize) return false;
    if (minSources && (r.sources || 0) < minSources) return false;
    return true;
  });
}

function mergeSearchResults(engineResults, torrentResults) {
  const out = [];
  const seen = new Set();
  for (const item of [...(engineResults || []), ...(torrentResults || [])]) {
    const key = `${item.network || ""}:${item.hash || ""}`;
    if (seen.has(key)) continue;
    seen.add(key);
    out.push(item);
  }
  return out;
}

function syncTabResults(tab) {
  if (!tab) return;
  if (tab.network === "torrent") {
    tab.results = (tab.torrentResults || []).slice();
    return;
  }
  tab.results = mergeSearchResults(tab.engineResults || [], tab.torrentResults || []);
}

function sortedResults(list) {
  const key = state.searchSortKey;
  const dir = state.searchSortDir;
  const copy = list.slice();
  copy.sort((a, b) => {
    let cmp = 0;
    if (key === "size") cmp = (a.size || 0) - (b.size || 0);
    else if (key === "sources") cmp = (a.sources || 0) - (b.sources || 0);
    else cmp = String(a[key] || "").localeCompare(String(b[key] || ""), "es", { numeric: true, sensitivity: "base" });
    if (cmp === 0) cmp = String(a.name || "").localeCompare(String(b.name || ""), "es", { numeric: true, sensitivity: "base" });
    return cmp * dir;
  });
  return copy;
}

function resultDownloadStarted(r) {
  const h = String((r && r.hash) || "").toLowerCase();
  if (!h) return false;
  return (state.downloads || []).some((d) => {
    if (!d) return false;
    const dh = String(d.hash || "").toLowerCase();
    const id = String(d.id || "").toLowerCase();
    return dh === h || id === `torrent:${h}`;
  });
}

function renderResults() {
  const tab = activeSearchTab();
  if (tab) { tab.page = state.searchPage; tab.filter = state.searchFilter; }
  const all = filteredResults();
  const results = sortedResults(all);
  const pageSize = state.searchPageSize || 50;
  const pages = Math.max(1, Math.ceil(results.length / pageSize));
  if (state.searchPage > pages) state.searchPage = pages;
  if (state.searchPage < 1) state.searchPage = 1;
  const start = (state.searchPage - 1) * pageSize;
  const page = results.slice(start, start + pageSize);

  const suffix = all.length !== (state.results || []).length ? ` de ${state.results.length}` : "";
  const byNet = (net) => all.filter((r) => (r.network || "eD2k") === net).length;
  const netParts = [`eD2k ${byNet("eD2k")}`, `Kad ${byNet("Kad")}`];
  if (byNet("Torrent") || (tab && (tab.network === "torrent" || tab.includeTorrents))) netParts.push(`Torrent ${byNet("Torrent")}`);
  $("search-count").textContent = `${all.length} resultado${all.length === 1 ? "" : "s"}${suffix} · ${netParts.join(" · ")}`;
  $("search-page-info").textContent = results.length ? `${start + 1}–${Math.min(start + pageSize, results.length)} de ${results.length}` : "0–0 de 0";
  $("search-prev").disabled = state.searchPage <= 1;
  $("search-next").disabled = state.searchPage >= pages;

  document.querySelectorAll("th[data-sort]").forEach((th) => {
    th.classList.toggle("asc", th.dataset.sort === state.searchSortKey && state.searchSortDir > 0);
    th.classList.toggle("desc", th.dataset.sort === state.searchSortKey && state.searchSortDir < 0);
  });

  const body = $("search-results");
  if (!body) return;
  if (tab && (tab.loading || tab.torrentLoading) && !state.results.length) {
    const label = tab.includeTorrents && tab.network !== "torrent" ? "Buscando en eD2k, Kad y torrents…" : "Buscando en índices de torrents…";
    body.innerHTML = `<tr class="empty"><td colspan="7">${label}</td></tr>`;
    return;
  }
  if (tab && tab.error && !state.results.length) {
    body.innerHTML = `<tr class="empty"><td colspan="7">${escapeHTML(tab.error)}</td></tr>`;
    return;
  }
  body.innerHTML = page.length
    ? page.map((r) => {
      const isTorrent = r.network === "Torrent";
      const src = isTorrent
        ? `${r.seeders || r.sources || 0}<span class="hint"> / ${r.leechers || 0}</span>`
        : (r.sources > 0 ? formatInt(r.sources) : "—");
      const srcTitle = isTorrent ? `title="Seeders / leechers"` : "";
      const subBits = [shortHash(r.hash)];
      if (r.type) subBits.push(r.type);
      if (r.provider) subBits.push(r.provider);
      const started = resultDownloadStarted(r);
      const action = started ? "" : `<button class="btn small primary" data-download="${escapeHTML(r.hash)}"><svg class="icon"><use href="#i-download"/></svg>Descargar</button>`;
      return `
      <tr>
        <td class="name-cell"><div class="file-name" title="${escapeHTML(r.name)}">${escapeHTML(r.name || "(sin nombre)")} ${safetyBadge(r.safety)}</div><div class="file-sub">${escapeHTML(subBits.join(" · "))}</div></td>
        <td class="num">${formatBytes(r.size)}</td>
        <td class="num" ${srcTitle}>${src}</td>
        <td>${escapeHTML(r.type || "Otro")}</td>
        <td>${networkTag(r.network)}</td>
        <td><span class="mono" title="${escapeHTML(r.hash)}">${escapeHTML(shortHash(r.hash))}</span></td>
        <td class="actions">${action}</td>
      </tr>`;
    }).join("")
    : `<tr class="empty"><td colspan="7">${(state.results || []).length ? "No hay resultados con estos filtros." : "Busca un archivo para ver resultados."}</td></tr>`;
  body.querySelectorAll("[data-download]").forEach((btn) => {
    btn.addEventListener("click", () => addResultDownload(btn.dataset.download));
  });
}

function sortResults(key) {
  if (state.searchSortKey === key) {
    state.searchSortDir *= -1;
  } else {
    state.searchSortKey = key;
    state.searchSortDir = (key === "size" || key === "sources") ? -1 : 1;
  }
  state.searchPage = 1;
  renderResults();
}

function renderShared() {
  const s = state.sharing;
  if (!s) return;
  const files = s.files || [];
  const uploads = s.uploads || [];
  const enabled = !!s.enabled;
  const stateEl = $("sharing-state");
  stateEl.className = `status ${enabled ? "ok" : "paused"}`;
  stateEl.innerHTML = `<span class="dot"></span>${enabled ? "Compartiendo" : "Pausada"}`;
  $("sharing-summary").textContent = `${files.length} archivos · ${uploads.length} subidas activas`;
  const toggle = $("sharing-toggle");
  toggle.classList.toggle("on", !enabled);
  toggle.innerHTML = `<svg class="icon"><use href="#${enabled ? "i-pause" : "i-play"}"/></svg><span>${enabled ? "Pausar compartición" : "Reanudar compartición"}</span>`;
  $("shared-count").textContent = files.length;
  $("shared-uploaded").textContent = formatBytes(s.uploaded || 0);
  $("shared-speed").textContent = s.upload_speed ? formatSpeed(s.upload_speed) : "—";
  $("shared-peers").textContent = uploads.length;
  const scan = s.scan || {};
  if (scan.scanning) {
    const current = scan.current ? ` · ${String(scan.current).split("/").pop()}` : "";
    $("shared-hint").textContent = `Analizando… ${scan.files || 0} archivos${current}`;
  } else {
    const when = scan.last_scan ? new Date(scan.last_scan).toLocaleTimeString(mzLocale(), { hour: "2-digit", minute: "2-digit" }) : "";
    const errors = scan.errors ? ` · ${scan.errors} errores` : "";
    $("shared-hint").textContent = `${files.length} archivo${files.length === 1 ? "" : "s"} · ${enabled ? "publicados" : "pausados"}${when ? ` · revisado ${when}` : ""}${errors}`;
  }
  const uploadBox = $("shared-uploads");
  uploadBox.innerHTML = uploads.length
    ? uploads.map((u) => `<div class="upload-row"><div><div class="upload-name">${networkTag(u.network || "eD2k")}<span>${escapeHTML(u.name || u.hash)}</span></div><div class="upload-sub">peer <span class="mono">${escapeHTML(u.peer)}</span></div></div><div class="peer-list"><span class="peer">${escapeHTML((u.peer || "").split(":")[0])}</span></div><div class="upload-speed">${u.speed ? formatSpeed(u.speed) : "—"}</div><div class="hint">${formatBytes(u.bytes)} enviados</div></div>`).join("")
    : `<div class="empty">No hay subidas activas.</div>`;

  const body = $("shared-body");
  body.innerHTML = files.length
    ? files.map((f) => `<tr class="${f.paused ? "shared-paused" : ""}"><td><div class="shared-name">${escapeHTML(f.name)}</div><div class="shared-sub mono">${f.source === "disco" ? "disco" : "eD2k"} · ${escapeHTML(shortHash(f.hash))}</div></td><td class="dl-network">${networkTags(f.networks) || '<span class="hint">—</span>'}</td><td class="num">${formatBytes(f.size)}</td><td><span class="status ${f.paused ? "paused" : ""}"><span class="dot"></span>${f.paused ? "Pausado" : "Compartido"}</span></td><td class="num" style="color:${f.upload_speed ? "var(--green)" : "var(--faint)"};font-weight:700">${f.upload_speed ? formatSpeed(f.upload_speed) : "—"}</td><td>${(f.peers && f.peers.length) ? `<div class="peer-list">${f.peers.slice(0, 3).map((p) => `<span class="peer">${escapeHTML(p.split(":")[0])}</span>`).join("")}${f.peers.length > 3 ? `<span class="peer">+${f.peers.length - 3}</span>` : ""}</div>` : `<span class="hint">—</span>`}</td><td class="num">${formatBytes(f.uploaded || 0)}</td><td class="actions"><button class="btn small icon-only" data-share-toggle="${escapeHTML(f.hash)}" data-share-paused="${f.paused ? "1" : "0"}" title="${f.paused ? "Reanudar" : "Pausar"}" data-tip="${f.paused ? "Reanudar" : "Pausar"}"><svg class="icon"><use href="#${f.paused ? "i-play" : "i-pause"}"/></svg></button></td></tr>`).join("")
    : `<tr class="empty"><td colspan="8">No hay archivos completos para compartir.</td></tr>`;
}

async function refreshShared() {
  if (state.sharingLoading) return;
  state.sharingLoading = true;
  try {
    state.sharing = await api("/api/shared");
  } finally {
    state.sharingLoading = false;
  }
  renderShared();
  renderUploadSpeedChart();
}

async function toggleSharing() {
  if (!state.sharing) return;
  try {
    state.sharing = await api("/api/sharing", { method: "POST", body: JSON.stringify({ enabled: !state.sharing.enabled }) });
    renderShared();
    toast(state.sharing.enabled ? "Compartición reanudada" : "Compartición pausada");
  } catch (err) { toast(err.message); }
}

async function toggleSharedFile(hash, paused) {
  try {
    state.sharing = await api(`/api/shared/${encodeURIComponent(hash)}/${paused ? "resume" : "pause"}`, { method: "POST" });
    renderShared();
    toast(paused ? "Archivo compartido de nuevo" : "Archivo pausado");
  } catch (err) { toast(err.message); }
}

function creditDate(value) {
  if (!value) return "—";
  const d = new Date(value);
  if (Number.isNaN(d.getTime()) || d.getFullYear() < 2000) return "—";
  return d.toLocaleString(mzLocale(), { day: "2-digit", month: "2-digit", hour: "2-digit", minute: "2-digit" });
}

function renderCredits() {
  const c = state.credits;
  if (!c) return;
  const peers = c.peers || [];
  const filterEl = $("credits-filter");
  const filter = ((filterEl && filterEl.value) || "").trim().toLowerCase();
  const shown = peers.filter((p) => !filter ||
    String(p.user || "").toLowerCase().includes(filter) ||
    String(p.key_fingerprint || "").toLowerCase().includes(filter));
  if ($("credits-summary")) {
    $("credits-summary").textContent = `${peers.length} peer${peers.length === 1 ? "" : "s"} · ${c.identified_count || 0} SUI · ${c.powershare ? "PowerShare activo" : "PowerShare desactivado"}`;
  }
  const stateEl = $("credits-state");
  if (stateEl) {
    const active = !!c.public_key_fingerprint;
    stateEl.className = `status ${active ? "ok" : "warn"}`;
    stateEl.innerHTML = `<span class="dot ${active ? "green" : "amber"}"></span>${active ? "SUI activo" : "SUI sin clave"}`;
  }
  if ($("credits-uploaded")) $("credits-uploaded").textContent = formatBytes(c.total_uploaded || 0);
  if ($("credits-downloaded")) $("credits-downloaded").textContent = formatBytes(c.total_downloaded || 0);
  if ($("credits-verified")) $("credits-verified").textContent = c.identified_count || 0;
  if ($("credits-friends")) $("credits-friends").textContent = c.friend_count || 0;
  if ($("credits-key-fp")) {
    $("credits-key-fp").textContent = c.public_key_fingerprint ? shortHash(c.public_key_fingerprint) : "—";
    $("credits-key-fp").title = c.public_key_fingerprint || "";
  }
  if ($("credits-user-hash")) {
    $("credits-user-hash").textContent = c.user_hash ? shortHash(c.user_hash) : "—";
    $("credits-user-hash").title = c.user_hash || "";
  }
  if ($("credits-strict")) {
    $("credits-strict").innerHTML = c.require_sui
      ? `<span class="status ok"><span class="dot green"></span>Solo SUI verificado</span>`
      : `<span class="status"><span class="dot"></span>Todos los peers</span>`;
  }
  if ($("credits-peers-hint")) $("credits-peers-hint").textContent = `${shown.length} de ${peers.length} peers`;
  const body = $("credits-body");
  if (!body) return;
  body.innerHTML = shown.length
    ? shown.map((p) => {
      const identity = p.identified
        ? `<span class="status ok"><span class="dot"></span>SUI verificado</span>`
        : (p.has_public_key ? `<span class="status warn"><span class="dot"></span>Pendiente SUI</span>` : `<span class="status"><span class="dot"></span>Sin SUI</span>`);
      const friendTag = p.friend ? `<span class="pill">Amigo</span>` : "";
      const keyText = p.key_fingerprint ? `clave ${shortHash(p.key_fingerprint)}` : "sin clave SUI";
      return `<tr class="${p.friend ? "friend" : ""}">
        <td><div class="credit-main" title="${escapeHTML(p.user)}">${escapeHTML(shortHash(p.user))}</div><div class="credit-sub">${escapeHTML(keyText)}</div></td>
        <td><div class="credit-peer">${identity}${friendTag}</div></td>
        <td class="num">${formatBytes(p.uploaded || 0)}</td>
        <td class="num">${formatBytes(p.downloaded || 0)}</td>
        <td class="num">${fmtDec(p.ratio || 1, 2)}×</td>
        <td class="num" style="color:${p.friend ? "var(--accent)" : "var(--text)"};font-weight:700">${fmtDec(p.queue_factor || 1, 2)}×</td>
        <td class="num">${escapeHTML(creditDate(p.last_seen))}</td>
        <td class="actions"><button class="btn small ghost admin-action" data-credit-friend="${escapeHTML(p.user)}" data-friend="${p.friend ? "1" : "0"}">${p.friend ? "Quitar amigo" : "Hacer amigo"}</button></td>
      </tr>`;
    }).join("")
    : `<tr class="empty"><td colspan="8">${peers.length ? "No hay peers que coincidan con el filtro." : "Sin créditos registrados todavía."}</td></tr>`;
}

async function refreshCredits() {
  try {
    state.credits = await api("/api/credits");
    renderCredits();
  } catch (_) {}
}

async function toggleCreditFriend(user, friend) {
  try {
    state.credits = await api("/api/credits/friend", {
      method: "POST",
      body: JSON.stringify({ user, friend: !friend }),
    });
    renderCredits();
    toast(friend ? "Amigo eliminado" : "Amigo añadido");
  } catch (err) { toast(err.message); }
}


const SUBTITLE_LANG_NAMES = {
  es: "Español", en: "English", fr: "Français", it: "Italiano", de: "Deutsch",
  pt: "Português", ru: "Русский", ja: "日本語", zh: "中文", ar: "العربية",
};
const SUBTITLE_LANGS = Object.keys(SUBTITLE_LANG_NAMES);

function preferredSubtitleLangs() {
  const lib = state.subtitlesLibrary;
  if (lib && Array.isArray(lib.languages) && lib.languages.length) return lib.languages;
  const list = state.settings && Array.isArray(state.settings.subtitle_languages) ? state.settings.subtitle_languages : [];
  return list.length ? list : ["es", "en"];
}

function subtitleLangLabel(code) {
  const c = String(code || "").toLowerCase();
  if (c === "und") return "—";
  const name = SUBTITLE_LANG_NAMES[c];
  return name ? `${name} (${c.toUpperCase()})` : c.toUpperCase();
}

function subtitleBadge(code, cls) {
  return `<span class="sub-lang ${cls || ""}">${escapeHTML(String(code || "").toUpperCase() || "—")}</span>`;
}

function subtitleLangMatches(candidate, requested) {
  const c = String(candidate || "").toLowerCase();
  const r = String(requested || "").toLowerCase();
  return c === r || c.startsWith(r + "-") || r.startsWith(c + "-");
}

function subtitleLangCheckboxes(selected) {
  const set = new Set((selected || []).map((x) => String(x).toLowerCase()));
  const codes = Array.from(new Set([...SUBTITLE_LANGS, ...set]));
  return codes.map((code) => `<label><input type="checkbox" value="${escapeHTML(code)}" ${set.has(code) ? "checked" : ""}> ${escapeHTML(subtitleLangLabel(code))}</label>`).join("");
}

async function refreshSubtitles() {
  const body = $("subs-library-body");
  if (body) body.innerHTML = `<tr class="empty"><td colspan="5">Cargando…</td></tr>`;
  try {
    state.subtitlesLibrary = await api("/api/subtitles/library");
    renderSubtitlesLibrary();
  } catch (err) {
    if (body) body.innerHTML = `<tr class="empty"><td colspan="5">${escapeHTML(err.message)}</td></tr>`;
    toast(err.message);
  }
}

function renderSubtitlesLibrary() {
  const lib = state.subtitlesLibrary;
  if (!lib) return;
  const videos = lib.videos || [];
  const missingCount = lib.missing || 0;
  if ($("subs-summary")) $("subs-summary").textContent = `${videos.length} vídeo${videos.length === 1 ? "" : "s"} · ${missingCount} con subtítulos pendientes`;
  if ($("subs-hint")) {
    $("subs-hint").textContent = !lib.api_key_configured
      ? "API key no configurada"
      : (lib.auto ? "Búsqueda automática activada" : "Búsqueda manual");
  }
  const findBtn = $("subs-find-all");
  if (findBtn) findBtn.disabled = !lib.api_key_configured || missingCount === 0;
  const body = $("subs-library-body");
  if (!body) return;
  if (!videos.length) {
    body.innerHTML = `<tr class="empty"><td colspan="5">No hay vídeos en la carpeta de descargas.</td></tr>`;
    return;
  }
  body.innerHTML = videos.map((v) => {
    const existing = (v.existing_languages || []).map((l) => subtitleBadge(l, "ok")).join("") || `<span class="hint">—</span>`;
    const missing = (v.missing_languages || []).map((l) => subtitleBadge(l, "missing")).join("") || `<span class="hint">—</span>`;
    const meta = [];
    if (v.title) meta.push(v.title);
    if (v.season && v.episode) meta.push(`S${String(v.season).padStart(2, "0")}E${String(v.episode).padStart(2, "0")}`);
    else if (v.year) meta.push(String(v.year));
    return `<tr>
      <td><div class="file-name" title="${escapeHTML(v.path)}">${escapeHTML(v.name)}</div><div class="file-sub">${escapeHTML(v.path)}${meta.length ? " · " + escapeHTML(meta.join(" · ")) : ""}</div></td>
      <td class="num">${formatBytes(v.size)}</td>
      <td><div class="sub-langs">${existing}</div></td>
      <td><div class="sub-langs">${missing}</div></td>
      <td class="actions"><button class="btn small primary" data-play-video="${escapeHTML(v.path)}"><svg class="icon"><use href="#i-play"/></svg>Reproducir</button><button class="btn small ghost" data-subs-search="${escapeHTML(v.path)}"><svg class="icon"><use href="#i-search"/></svg>Buscar</button></td>
    </tr>`;
  }).join("");
}

function subtitleVideoInfoHTML(v) {
  const bits = [];
  if (v.title) bits.push(`<strong>${escapeHTML(v.title)}</strong>`);
  if (v.year) bits.push(`Año: ${v.year}`);
  if (v.season && v.episode) bits.push(`Temporada ${v.season} · Episodio ${v.episode}`);
  bits.push(`Fichero: ${escapeHTML(v.name)}`);
  bits.push(`Existentes: ${(v.existing_languages || []).length ? (v.existing_languages || []).map((l) => escapeHTML(l.toUpperCase())).join(" ") : "ninguno"}`);
  bits.push(`Faltan: ${(v.missing_languages || []).length ? (v.missing_languages || []).map((l) => escapeHTML(l.toUpperCase())).join(" ") : "ninguno"}`);
  return bits.join(" · ");
}


const PLAYER_VIDEO_RE = /\.(mkv|mp4|m4v|avi|mov|webm|ts|m2ts|mpg|mpeg|wmv|flv)$/i;

function isVideoName(name) {
  return PLAYER_VIDEO_RE.test(String(name || ""));
}

function subtitleOptionLabel(sub) {
  return `${subtitleLangLabel(sub.language)}${sub.forced ? " · forzados" : ""}`;
}

async function refreshPlayLibrary() {
  const body = $("play-library-body");
  if (body) body.innerHTML = `<tr class="empty"><td colspan="4">Cargando…</td></tr>`;
  try {
    state.playLibrary = await api("/api/subtitles/library");
    renderPlayLibrary();
  } catch (err) {
    if (body) body.innerHTML = `<tr class="empty"><td colspan="4">${escapeHTML(err.message)}</td></tr>`;
    toast(err.message);
  }
}

function renderPlayLibrary() {
  const lib = state.playLibrary;
  if (!lib) return;
  const videos = lib.videos || [];
  if ($("play-summary")) $("play-summary").textContent = `${videos.length} vídeo${videos.length === 1 ? "" : "s"} disponibles`;
  if ($("play-hint")) {
    $("play-hint").textContent = lib.api_key_configured
      ? (lib.auto ? "Búsqueda automática activada" : "Subtítulos automáticos al reproducir")
      : "API key no configurada";
  }
  const body = $("play-library-body");
  if (!body) return;
  if (!videos.length) {
    body.innerHTML = `<tr class="empty"><td colspan="4">No hay vídeos en la carpeta de descargas.</td></tr>`;
    return;
  }
  body.innerHTML = videos.map((v) => {
    const existing = (v.existing_languages || []).map((l) => subtitleBadge(l, "ok")).join("") || `<span class="hint">—</span>`;
    const missing = (v.missing_languages || []).map((l) => subtitleBadge(l, "missing")).join("");
    const meta = [];
    if (v.title) meta.push(v.title);
    if (v.season && v.episode) meta.push(`S${String(v.season).padStart(2, "0")}E${String(v.episode).padStart(2, "0")}`);
    else if (v.year) meta.push(String(v.year));
    return `<tr>
      <td><div class="file-name" title="${escapeHTML(v.path)}">${escapeHTML(v.name)}</div><div class="file-sub">${escapeHTML(v.path)}${meta.length ? " · " + escapeHTML(meta.join(" · ")) : ""}</div></td>
      <td class="num">${formatBytes(v.size)}</td>
      <td><div class="sub-langs">${existing}${missing}</div></td>
      <td class="actions"><button class="btn small primary" data-play-video="${escapeHTML(v.path)}"><svg class="icon"><use href="#i-play"/></svg>Reproducir</button></td>
    </tr>`;
  }).join("");
}

function setPlayerOverlay(text, isError) {
  const el = $("player-overlay");
  if (!el) return;
  el.textContent = text || "";
  el.classList.toggle("show", !!text);
  el.classList.toggle("error", !!isError);
}

function applyPlayerSubtitleSelection(path) {
  document.querySelectorAll("#player-video track").forEach((track) => {
    const tt = track.track;
    if (tt) tt.mode = (path && track.dataset.subPath === path) ? "showing" : "disabled";
  });
}

function applyPlayerSubtitles(videoInfo, auto) {
  const p = state.player;
  if (!p) return;
  const videoEl = $("player-video");
  const select = $("player-sub-select");
  if (!videoEl || !select) return;
  const previous = select.value;
  const subtitles = (videoInfo && videoInfo.subtitles) ? videoInfo.subtitles : [];
  videoEl.querySelectorAll("track").forEach((t) => t.remove());
  select.innerHTML = '<option value="">Desactivados</option>';
  for (const sub of subtitles) {
    const opt = document.createElement("option");
    opt.value = sub.path;
    opt.textContent = subtitleOptionLabel(sub);
    select.appendChild(opt);
    const track = document.createElement("track");
    track.kind = "subtitles";
    track.label = subtitleOptionLabel(sub);
    track.srclang = sub.language || "und";
    track.src = `/api/player/subtitle?path=${encodeURIComponent(sub.path)}`;
    track.dataset.subPath = sub.path;
    track.addEventListener("load", () => {
      if (!state.player) return;
      applyPlayerSubtitleSelection($("player-sub-select") ? $("player-sub-select").value : "");
    });
    videoEl.appendChild(track);
  }
  let chosen = "";
  if (p.userPickedSubtitle) {
    if (previous && subtitles.some((s) => s.path === previous)) chosen = previous;
  } else {
    const preferred = p.preferred || ["es", "en"];
    for (const lang of preferred) {
      const match = subtitles.find((s) => !s.forced && subtitleLangMatches(s.language, lang))
        || subtitles.find((s) => subtitleLangMatches(s.language, lang));
      if (match) { chosen = match.path; break; }
    }
  }
  select.value = chosen;
  applyPlayerSubtitleSelection(chosen);
}

async function setupPlayerHLS(hlsUrl, path, token) {
  const videoEl = $("player-video");
  const alive = () => state.player && state.player.token === token;
  setPlayerOverlay("Preparando transcodificación…", false);
  try {
    const res = await fetch(hlsUrl);
    const text = await res.text();
    if (!res.ok) {
      let msg = `HTTP ${res.status}`;
      try { const body = JSON.parse(text); if (body && body.error) msg = body.error; } catch (_) {}
      throw new Error(msg);
    }
  } catch (err) {
    if (alive()) setPlayerOverlay(`No se pudo preparar el vídeo: ${err.message}`, true);
    return;
  }
  if (!alive()) return;
  setPlayerOverlay("Transcodificando en tiempo real…", false);
  videoEl.onplaying = () => {
    if (alive()) setPlayerOverlay("", false);
  };
  videoEl.onerror = () => {
    if (alive()) setPlayerOverlay("No se pudo reproducir el vídeo", true);
  };
  const nativeHls = videoEl.canPlayType("application/vnd.apple.mpegurl");
  if (window.Hls && window.Hls.isSupported()) {
    const hls = new window.Hls({ enableWorker: true, lowLatencyMode: false, backBufferLength: 90 });
    state.playerHls = hls;
    hls.on(window.Hls.Events.ERROR, (_evt, data) => {
      if (!data || !data.fatal) return;
      if (alive()) {
        if (data.type === window.Hls.ErrorTypes.MEDIA_ERROR) {
          try { hls.recoverMediaError(); return; } catch (_) {}
        }
        if (data.type === window.Hls.ErrorTypes.NETWORK_ERROR && data.details !== "manifestLoadError") {
          try { hls.startLoad(); return; } catch (_) {}
        }
        setPlayerOverlay(`Error de reproducción: ${data.details || "HLS"}`, true);
      }
    });
    hls.on(window.Hls.Events.MANIFEST_PARSED, () => { videoEl.play().catch(() => {}); });
    hls.loadSource(hlsUrl);
    hls.attachMedia(videoEl);
  } else if (nativeHls) {
    videoEl.src = hlsUrl;
    videoEl.play().catch(() => {});
  } else {
    setPlayerOverlay("El navegador no soporta HLS", true);
  }
}

async function openPlayer(path) {
  const videoEl = $("player-video");
  if (!videoEl) return;
  if (state.playerHls) {
    try { state.playerHls.destroy(); } catch (_) {}
    state.playerHls = null;
  }
  const token = Date.now() + Math.random();
  state.player = { path, token, video: null, playback: null, preferred: ["es", "en"], autoSubtitles: false, userPickedSubtitle: false };
  $("player-title").textContent = String(path).split("/").pop();
  $("player-file").textContent = path;
  $("player-info").textContent = "Preparando reproducción…";
  $("player-status").textContent = "";
  $("player-sub-select").innerHTML = '<option value="">Desactivados</option>';
  videoEl.onplaying = null;
  videoEl.onerror = null;
  videoEl.pause();
  videoEl.removeAttribute("src");
  videoEl.querySelectorAll("track").forEach((t) => t.remove());
  videoEl.load();
  setPlayerOverlay("Preparando reproducción…", false);
  $("player-modal").classList.add("open");
  let res;
  try {
    res = await api(`/api/player/open?path=${encodeURIComponent(path)}`);
  } catch (err) {
    if (state.player && state.player.token === token) setPlayerOverlay(err.message, true);
    return;
  }
  if (!state.player || state.player.token !== token) return;
  const p = state.player;
  p.video = res.video || {};
  p.playback = res.playback || {};
  p.preferred = res.preferred_languages || ["es", "en"];
  p.autoSubtitles = !!res.auto_subtitles;
  const pb = p.playback;
  const infoBits = [pb.mode === "hls" ? "HLS" : "Directo"];
  if (pb.reason) infoBits.push(pb.reason);
  if (pb.video_codec) infoBits.push(`${pb.video_codec}${pb.audio_codec ? " / " + pb.audio_codec : ""}`);
  if (pb.width && pb.height) infoBits.push(`${pb.width}×${pb.height}`);
  $("player-info").textContent = infoBits.join(" · ");
  applyPlayerSubtitles(p.video, false);
  if (pb.mode === "direct") {
    videoEl.onplaying = () => { if (state.player && state.player.token === token) setPlayerOverlay("", false); };
    videoEl.onerror = () => { if (state.player && state.player.token === token) setPlayerOverlay("No se pudo reproducir el vídeo", true); };
    videoEl.src = pb.direct_url;
    setPlayerOverlay("", false);
    videoEl.play().catch(() => {});
  } else if (pb.mode === "hls" && pb.hls_url) {
    setupPlayerHLS(pb.hls_url, path, token);
  } else {
    setPlayerOverlay("El servidor no devolvió una fuente de reproducción", true);
  }
  const missing = p.video.missing_languages || [];
  if (missing.length && p.autoSubtitles) {
    $("player-status").textContent = `Buscando subtítulos ${missing.map((l) => String(l).toUpperCase()).join(", ")}…`;
    api("/api/player/subtitles/ensure", { method: "POST", body: JSON.stringify({ path, languages: p.preferred }) })
      .then((r) => {
        if (!state.player || state.player.token !== token) return;
        state.player.video = r.video || state.player.video;
        applyPlayerSubtitles(state.player.video, true);
        const added = (r.downloaded || []).map((d) => String(d.language || "").toUpperCase()).filter(Boolean);
        if (added.length) $("player-status").textContent = `Subtítulos añadidos: ${added.join(", ")}`;
        else if (r.error) $("player-status").textContent = `Subtítulos: ${r.error}`;
        else $("player-status").textContent = "Sin subtítulos para los idiomas que faltan";
      })
      .catch((err) => {
        if (state.player && state.player.token === token) $("player-status").textContent = `Subtítulos: ${err.message}`;
      });
  } else if (missing.length) {
    $("player-status").textContent = `Faltan subtítulos: ${missing.map((l) => String(l).toUpperCase()).join(", ")} (API key no configurada)`;
  }
}

function closePlayer() {
  const videoEl = $("player-video");
  if (state.playerHls) {
    try { state.playerHls.destroy(); } catch (_) {}
    state.playerHls = null;
  }
  if (videoEl) {
    videoEl.onplaying = null;
    videoEl.onerror = null;
    videoEl.pause();
    videoEl.removeAttribute("src");
    videoEl.querySelectorAll("track").forEach((t) => t.remove());
    videoEl.load();
  }
  state.player = null;
  const modal = $("player-modal");
  if (modal) modal.classList.remove("open");
  setPlayerOverlay("", false);
  $("player-sub-select").innerHTML = '<option value="">Desactivados</option>';
  $("player-status").textContent = "";
}

function openSubtitleModal(path) {
  const lib = state.subtitlesLibrary || {};
  const video = (lib.videos || []).find((v) => v.path === path);
  if (!video) return;
  const preferred = preferredSubtitleLangs();
  const missing = video.missing_languages || [];
  const selected = missing.filter((l) => preferred.includes(l));
  state.subtitleModal = { video, candidates: [], loading: false, searched: false, error: "", selected: selected.length ? selected : preferred };
  $("subtitle-modal-info").innerHTML = subtitleVideoInfoHTML(video);
  $("subtitle-modal-langs").innerHTML = subtitleLangCheckboxes(state.subtitleModal.selected);
  $("subtitle-candidates-wrap").hidden = true;
  $("subtitle-candidates-body").innerHTML = "";
  $("subtitle-modal-status").textContent = "";
  $("subtitle-modal").classList.add("open");
  searchSubtitlesModal();
}

function closeSubtitleModal() {
  $("subtitle-modal").classList.remove("open");
  state.subtitleModal = null;
}

function renderSubtitleModal() {
  const modal = state.subtitleModal;
  if (!modal) return;
  $("subtitle-modal-info").innerHTML = subtitleVideoInfoHTML(modal.video);
  const status = $("subtitle-modal-status");
  const wrap = $("subtitle-candidates-wrap");
  const body = $("subtitle-candidates-body");
  if (modal.loading) {
    status.textContent = "Buscando subtítulos…";
    wrap.hidden = true;
    return;
  }
  if (modal.error) {
    status.textContent = modal.error;
    wrap.hidden = true;
    return;
  }
  const candidates = modal.candidates || [];
  if (!modal.searched) {
    status.textContent = "";
    wrap.hidden = true;
    return;
  }
  if (!candidates.length) {
    status.textContent = "Sin resultados para estos idiomas.";
    wrap.hidden = true;
    return;
  }
  status.textContent = `${candidates.length} resultado${candidates.length === 1 ? "" : "s"}`;
  wrap.hidden = false;
  body.innerHTML = candidates.map((c) => {
    const flags = [];
    if (c.hash_match) flags.push(subtitleBadge("HASH", "ok"));
    if (c.hearing_impaired) flags.push(subtitleBadge("HI", ""));
    if (c.ai_translated) flags.push(subtitleBadge("AI", ""));
    return `<tr>
      <td>${subtitleBadge(c.language, "ok")}</td>
      <td><div class="file-name" title="${escapeHTML(c.release || c.file_name || "")}">${escapeHTML(c.release || c.file_name || "—")}</div><div class="file-sub mono">${escapeHTML(c.file_name || "")}</div></td>
      <td class="num">${c.downloads ? formatInt(c.downloads) : "—"}</td>
      <td><div class="sub-langs">${flags.join("") || '<span class="hint">—</span>'}</div></td>
      <td class="actions"><button class="btn small primary" data-sub-download="${Number(c.file_id)}" data-sub-lang="${escapeHTML(c.language)}"><svg class="icon"><use href="#i-download"/></svg>Descargar</button></td>
    </tr>`;
  }).join("");
}

async function searchSubtitlesModal() {
  const modal = state.subtitleModal;
  if (!modal) return;
  const langs = Array.from(document.querySelectorAll("#subtitle-modal-langs input[type=checkbox]:checked")).map((cb) => cb.value);
  if (!langs.length) { toast("Elige al menos un idioma."); return; }
  modal.loading = true; modal.error = ""; modal.searched = false;
  $("subtitle-search-btn").disabled = true;
  renderSubtitleModal();
  try {
    const res = await api("/api/subtitles/search", { method: "POST", body: JSON.stringify({ path: modal.video.path, languages: langs }) });
    if (!state.subtitleModal || state.subtitleModal !== modal) return;
    modal.video = res.video || modal.video;
    modal.candidates = res.candidates || [];
    modal.loading = false; modal.searched = true;
    renderSubtitleModal();
    const lib = state.subtitlesLibrary;
    if (lib) {
      const idx = (lib.videos || []).findIndex((v) => v.path === modal.video.path);
      if (idx >= 0) { lib.videos[idx] = { ...lib.videos[idx], ...modal.video }; renderSubtitlesLibrary(); }
    }
  } catch (err) {
    if (!state.subtitleModal || state.subtitleModal !== modal) return;
    modal.loading = false; modal.error = err.message;
    renderSubtitleModal();
    toast(err.message);
  } finally {
    $("subtitle-search-btn").disabled = false;
  }
}

async function downloadSubtitleCandidate(fileId, language, overwrite = false) {
  const modal = state.subtitleModal;
  if (!modal) return;
  try {
    const saved = await api("/api/subtitles/download", {
      method: "POST",
      body: JSON.stringify({ path: modal.video.path, provider: "opensubtitles", file_id: Number(fileId), language, overwrite: !!overwrite }),
    });
    toast(`Subtítulo ${saved.language.toUpperCase()} descargado`);
    await refreshSubtitles();
    if (state.subtitleModal === modal) {
      const fresh = ((state.subtitlesLibrary && state.subtitlesLibrary.videos) || []).find((v) => v.path === modal.video.path);
      if (fresh) modal.video = { ...modal.video, ...fresh };
      renderSubtitleModal();
      $("subtitle-modal-status").textContent = `Descargado: ${saved.path}`;
    }
  } catch (err) {
    if ((err.status === 409 || err.code === "exists") && !overwrite) {
      const target = err.body && err.body.path ? err.body.path : "ese subtítulo";
      if (window.confirm(`Ya existe ${target}.\n¿Sobrescribir?`)) return downloadSubtitleCandidate(fileId, language, true);
      return;
    }
    toast(err.message);
  }
}

async function findMissingSubtitles() {
  const lib = state.subtitlesLibrary;
  if (!lib) return;
  if (!lib.api_key_configured) { toast("Configura la API key de OpenSubtitles en Ajustes."); return; }
  const pending = (lib.videos || []).filter((v) => (v.missing_languages || []).length > 0);
  if (!pending.length) { toast("No faltan subtítulos."); return; }
  if (!window.confirm(`Se buscarán y descargarán los mejores subtítulos para ${pending.length} vídeo(s) con idiomas pendientes.\n¿Continuar?`)) return;
  const btn = $("subs-find-all");
  if (btn) btn.disabled = true;
  let downloaded = 0, skipped = 0, failed = 0;
  for (let i = 0; i < pending.length; i++) {
    const v = pending[i];
    if ($("subs-hint")) $("subs-hint").textContent = `Buscando ${i + 1}/${pending.length}: ${v.name}`;
    const missing = v.missing_languages || [];
    try {
      const res = await api("/api/subtitles/search", { method: "POST", body: JSON.stringify({ path: v.path, languages: missing }) });
      const candidates = res.candidates || [];
      for (const lang of missing) {
        const cand = candidates.find((c) => subtitleLangMatches(c.language, lang));
        if (!cand) { skipped++; continue; }
        try {
          await api("/api/subtitles/download", { method: "POST", body: JSON.stringify({ path: v.path, provider: cand.provider, file_id: cand.file_id, language: lang, overwrite: false }) });
          downloaded++;
        } catch (err) {
          if (err.status === 409) skipped++; else failed++;
        }
      }
    } catch (err) {
      failed++;
    }
  }
  await refreshSubtitles();
  toast(`Subtítulos: ${downloaded} descargados · ${skipped} sin resultado · ${failed} errores`);
}

function renderKad() {
  const kad = (state.status && state.status.kad) || {};
  const ok = !!kad.bootstrapped;
  $("kad-page-title").textContent = ok ? "Kad conectado" : (kad.running ? "Kad iniciando" : "Kad no iniciado");
  $("kad-page-sub").textContent = kad.node_id ? `Nodo ${shortHash(kad.node_id)} · UDP ${kad.udp_port || "—"}${kad.last_error ? " · " + kad.last_error : ""}` : "Kad no está disponible.";
  $("kad-page-status").className = `chip ${ok ? "green" : (kad.running ? "amber" : "")}`;
  $("kad-page-status").innerHTML = `<span class="dot ${ok ? "green" : (kad.running ? "amber" : "")}"></span>${ok ? "Bootstrapped" : (kad.running ? "Iniciando" : "No iniciado")}`;
  $("kad-page-contacts").textContent = formatInt(kad.contacts || 0);
  $("kad-page-udp").textContent = kad.udp_port || "—";
  $("kad-page-bootstrap").textContent = kad.bootstrapped ? "bootstrap OK" : "sin bootstrap";
  $("kad-kpi-contacts").textContent = formatInt(kad.contacts || 0);
  $("kad-kpi-contacts-note").textContent = `${formatInt(kad.verified || 0)} verificados · ${formatInt(kad.pending || 0)} pendientes`;
  $("kad-kpi-searches").textContent = formatInt(kad.searches || 0);
  $("kad-kpi-io").textContent = `${formatInt(kad.requests || 0)} / ${formatInt(kad.responses || 0)}`;
  $("kad-kpi-results").textContent = formatInt(kad.results || 0);
  $("kad-health-bootstrap").className = `status ${ok ? "ok" : (kad.running ? "warn" : "")}`;
  $("kad-health-bootstrap").innerHTML = `<span class="dot"></span>${ok ? "OK" : (kad.running ? "Pendiente" : "No iniciado")}`;
  $("kad-health-verified").textContent = `${formatInt(kad.verified || 0)} verificados`;
  $("kad-health-pending").textContent = `${formatInt(kad.pending || 0)} pendientes`;
  const tcpFW = !!kad.tcp_firewalled;
  $("kad-health-tcp").className = `status ${tcpFW ? "warn" : "ok"}`;
  $("kad-health-tcp").innerHTML = `<span class="dot"></span>${tcpFW ? "LowID" : "Abierto"}`;
  const udpFW = !!kad.udp_firewalled;
  $("kad-health-udp").className = `status ${udpFW ? "warn" : "ok"}`;
  $("kad-health-udp").innerHTML = `<span class="dot"></span>${udpFW ? "Bloqueado" : "Abierto"}`;
  $("kad-health-pubs").textContent = formatInt(kad.publish_acks || 0);
  $("kad-health-id").textContent = kad.node_id ? shortHash(kad.node_id) : "—";
  $("kad-health-error").textContent = kad.last_error || "—";
  $("kad-health-bar").style.width = `${Math.min(100, ((kad.contacts || 0) / 400) * 100)}%`;
  const buckets = kad.buckets || [];
  $("kad-buckets").innerHTML = Array.from({ length: 32 }, (_, i) => {
    const n = buckets[i] || 0;
    return `<div class="bucket ${n >= 4 ? "l2" : n ? "l1" : ""}" data-tip="Bucket ${i} · ${n} contactos"></div>`;
  }).join("");
  const last = kad.last_search_at ? new Date(kad.last_search_at) : null;
  $("kad-last-query").textContent = kad.last_search_query || "—";
  $("kad-last-at").textContent = last && last.getFullYear() > 2000 ? last.toLocaleString(mzLocale()) : "—";
  $("kad-diag-requests").textContent = formatInt(kad.requests || 0);
  $("kad-diag-responses").textContent = formatInt(kad.responses || 0);
  $("kad-diag-results").textContent = formatInt(kad.results || 0);
  $("kad-search-status").className = `status ${kad.results ? "ok" : (kad.requests ? "warn" : "")}`;
  $("kad-search-status").innerHTML = `<span class="dot"></span>${kad.results ? `${formatInt(kad.results)} resultados` : (kad.requests ? "0 resultados" : "sin búsquedas")}`;
  $("kad-nodes-count").textContent = `${state.kadNodes.length} nodos`;
  renderKadNodes();
}

function renderKadNodes() {
  const body = $("kad-nodes-body");
  if (!body) return;
  const q = ($("kad-node-filter") && $("kad-node-filter").value || "").toLowerCase();
  const nodes = (state.kadNodes || []).filter((n) => !q || `${n.id} ${n.ip} ${n.udp_port} ${n.bucket}`.toLowerCase().includes(q));
  $("kad-nodes-count").textContent = `${nodes.length} / ${state.kadNodes.length} nodos`;
  body.innerHTML = nodes.length ? nodes.slice(0, 500).map((n) => `
    <tr><td><div class="file-name mono" title="${escapeHTML(n.id)}">${escapeHTML(shortHash(n.id))}</div></td><td class="mono">${escapeHTML(n.ip)}:${n.udp_port}</td><td class="num">${n.version}</td><td class="num">${n.bucket}</td><td><span class="status ${n.verified ? "ok" : "warn"}"><span class="dot"></span>${n.verified ? "Verificado" : "Pendiente"}</span></td><td class="num">${n.last_seen ? new Date(n.last_seen).toLocaleTimeString(mzLocale()) : "—"}</td></tr>`).join("") : `<tr class="empty"><td colspan="6">No hay nodos que coincidan.</td></tr>`;
}

async function refreshKadNodes() {
  state.kadNodes = await api("/api/kad/nodes") || [];
  renderKad();
}

async function kadAction(path, label) {
  try {
    await api(path, { method: "POST" });
    toast(label);
    await refreshStatus();
    await refreshKadNodes();
  } catch (err) { toast(err.message); }
}

async function testKadSources() {
  const hash = ($("kad-source-hash") && $("kad-source-hash").value || "").trim();
  const size = Number(($("kad-source-size") && $("kad-source-size").value) || 0);
  if (!hash || !size) { toast("Indica hash y tamaño."); return; }
  try {
    await api("/api/kad/sources", { method: "POST", body: JSON.stringify({ hash, size }) });
    toast("Búsqueda de fuentes Kad enviada");
    setTimeout(() => refreshStatus(), 800);
  } catch (err) { toast(err.message); }
}

async function testKadSearch() {
  const q = ($("kad-test-query") && $("kad-test-query").value || "").trim();
  if (!q) { toast("Escribe una keyword para Kad."); return; }
  try {
    await api("/api/search", { method: "POST", body: JSON.stringify({ query: q, network: "kad" }) });
    toast(`Búsqueda Kad enviada: ${q}`);
    setTimeout(() => refreshStatus(), 800);
  } catch (err) { toast(err.message); }
}

function renderServers() {
  const s = state.status || {};
  const servers = state.servers || [];
  $("servers-count").textContent = `${servers.length} servidor${servers.length === 1 ? "" : "es"}`;
  const body = $("servers-body");
  if (!body) return;
  const connected = s.connected ? s.server_addr : "";
  const ordered = servers.slice().sort((a, b) => {
    if (a.addr === connected) return -1;
    if (b.addr === connected) return 1;
    return String(a.name || a.addr).localeCompare(String(b.name || b.addr), "es", { sensitivity: "base" });
  });
  body.innerHTML = ordered.length
    ? ordered.map((srv) => {
        const isConn = srv.addr === connected;
        const desc = srv.description ? ` · ${escapeHTML(srv.description)}` : "";
        return `
          <tr>
            <td><div class="file-name"><span class="flag">${flagEmoji(srv.country_code)}</span> ${escapeHTML(srv.name || "Servidor sin identificar")}</div><div class="file-sub" title="${escapeHTML(srv.addr)}${escapeHTML(srv.description ? " · " + srv.description : "")}">${escapeHTML(srv.addr)}${desc}</div></td>
            <td class="num">${srv.users ? formatInt(srv.users) : "—"}</td>
            <td class="num">${srv.files ? formatInt(srv.files) : "—"}</td>
            <td class="num">${srv.ping_ms ? `${srv.ping_ms} ms` : "—"}</td>
            <td><span class="status ${isConn ? "ok" : ""}"><span class="dot ${isConn ? "green" : ""}"></span>${isConn ? "Conectado" : "Disponible"}</span></td>
            <td class="actions">${isConn ? '<button class="btn small ghost" disabled>Conectado</button>' : `<button class="btn small ghost" data-connect="${escapeHTML(srv.addr)}">Conectar</button>`}</td>
          </tr>`;
      }).join("")
    : `<tr class="empty"><td colspan="6">No hay servidores conocidos. Añade uno abajo.</td></tr>`;
  body.querySelectorAll("[data-connect]").forEach((btn) => {
    btn.addEventListener("click", () => connectServer(btn.dataset.connect));
  });
}

function renderDLNAStatus() {
  const d = state.dlna || {};
  if ($("dlna-status")) {
    $("dlna-status").textContent = d.running ? `${d.files || 0} archivos · activo` : (d.enabled ? "no iniciado" : "desactivado");
  }
  if ($("dlna-url")) $("dlna-url").textContent = d.url || "—";
}

async function refreshDLNA() {
  try {
    state.dlna = await api("/api/dlna");
    renderDLNAStatus();
  } catch (_) {}
}

function renderSettings() {
  const s = state.settings;
  if (!s) return;
  $("set-name").value = s.client_name || "";
  $("set-listen").value = s.listen_addr || "";
  $("set-udp").value = s.udp_port || "";
  $("set-api").value = s.api_addr || "";
  $("set-peers").value = s.max_peers_per_file || 4;
  $("set-reask").value = s.reask_interval_seconds || 60;
  $("set-max-incoming").value = s.max_incoming_connections || 128;
  $("set-max-per-ip").value = s.max_incoming_per_ip || 8;
  $("set-server").value = s.server || "";
  $("set-download-dir").value = s.download_dir || "";
  if ($("set-temp-dir")) $("set-temp-dir").value = s.temp_dir || "";
  $("set-dl-limit").value = s.download_limit_kbps || 0;
  $("set-ul-limit").value = s.upload_limit_kbps || 0;
  $("set-upload-slots").value = s.max_upload_slots || 8;
  $("set-uploads-per-ip").value = s.max_uploads_per_ip || 2;
  $("set-share").classList.toggle("on", !!s.share_completed);
  if ($("set-powershare")) $("set-powershare").classList.toggle("on", s.powershare !== false);
  if ($("set-credits-sui")) $("set-credits-sui").classList.toggle("on", !!s.credits_require_sui);
  if ($("set-torrent-enabled")) $("set-torrent-enabled").classList.toggle("on", !!s.torrent_enabled);
  if ($("set-torrent-dir")) $("set-torrent-dir").value = s.torrent_download_dir || "";
  if ($("set-torrent-port")) $("set-torrent-port").value = s.torrent_listen_port || 51413;
  if ($("set-torrent-peers")) $("set-torrent-peers").value = s.torrent_max_peers || 50;
  if ($("set-torrent-ipfilter")) $("set-torrent-ipfilter").value = s.torrent_ip_filter_path || "";
  if ($("set-torrent-dht")) $("set-torrent-dht").classList.toggle("on", s.torrent_dht !== false);
  if ($("set-torrent-pex")) $("set-torrent-pex").classList.toggle("on", s.torrent_pex !== false);
  if ($("set-torrent-utp")) $("set-torrent-utp").classList.toggle("on", s.torrent_utp !== false);
  if ($("set-torrent-seed")) $("set-torrent-seed").classList.toggle("on", !!s.torrent_seed);
  if ($("set-dlna-enabled")) $("set-dlna-enabled").classList.toggle("on", !!s.dlna_enabled);
  if ($("set-dlna-name")) $("set-dlna-name").value = s.dlna_friendly_name || "MuleZ";
  if ($("set-dlna-port")) $("set-dlna-port").value = s.dlna_port || 8200;
  renderDLNAStatus();
  const language = ["es", "en"].includes(s.language) ? s.language : "es";
  $("set-language").value = language;
  setMulezLanguage(language);
  $("settings-theme").value = ["dark", "light", "auto"].includes(s.theme) ? s.theme : "dark";
  $("set-tls-cert").value = s.tls_cert || "";
  $("set-tls-key").value = s.tls_key || "";
  $("service-api").textContent = s.api_addr || "—";
  $("account-user").textContent = state.me ? state.me.username : "—";
  setTheme(s.theme || "dark", false);
  if (s.language) $("drawer-lang").value = ["es", "en"].includes(s.language) ? s.language : "es";
  if ($("set-subtitles-key")) $("set-subtitles-key").value = s.open_subtitles_api_key || "";
  const subLangs = new Set(Array.isArray(s.subtitle_languages) && s.subtitle_languages.length ? s.subtitle_languages : ["es", "en"]);
  document.querySelectorAll("#set-subtitle-langs input[type=checkbox]").forEach((cb) => { cb.checked = subLangs.has(cb.value); });
  if ($("set-subtitles-auto")) $("set-subtitles-auto").classList.toggle("on", !!s.subtitles_auto);
  if ($("subtitles-settings-state")) $("subtitles-settings-state").textContent = s.open_subtitles_api_key ? "API configurada" : "API no configurada";
}

function readSettingsForm() {
  const base = state.settings || {};
  return {
    ...base,
    client_name: $("set-name").value.trim(),
    listen_addr: $("set-listen").value.trim(),
    udp_port: Number($("set-udp").value) || 0,
    api_addr: $("set-api").value.trim(),
    max_peers_per_file: Number($("set-peers").value) || 4,
    reask_interval_seconds: Number($("set-reask").value) || 60,
    max_incoming_connections: Number($("set-max-incoming").value) || 128,
    max_incoming_per_ip: Number($("set-max-per-ip").value) || 8,
    server: $("set-server").value.trim(),
    download_dir: $("set-download-dir").value.trim(),
    temp_dir: $("set-temp-dir") ? $("set-temp-dir").value.trim() : (base.temp_dir || ""),
    download_limit_kbps: Number($("set-dl-limit").value) || 0,
    upload_limit_kbps: Number($("set-ul-limit").value) || 0,
    max_upload_slots: Number($("set-upload-slots").value) || 8,
    max_uploads_per_ip: Number($("set-uploads-per-ip").value) || 2,
    share_completed: $("set-share").classList.contains("on"),
    powershare: $("set-powershare") ? $("set-powershare").classList.contains("on") : base.powershare !== false,
    credits_require_sui: $("set-credits-sui") ? $("set-credits-sui").classList.contains("on") : !!base.credits_require_sui,
    torrent_enabled: $("set-torrent-enabled") ? $("set-torrent-enabled").classList.contains("on") : !!base.torrent_enabled,
    torrent_download_dir: $("set-torrent-dir") ? $("set-torrent-dir").value.trim() : (base.torrent_download_dir || ""),
    torrent_listen_port: $("set-torrent-port") ? Number($("set-torrent-port").value) || 51413 : (base.torrent_listen_port || 51413),
    torrent_max_peers: $("set-torrent-peers") ? Number($("set-torrent-peers").value) || 50 : (base.torrent_max_peers || 50),
    torrent_ip_filter_path: $("set-torrent-ipfilter") ? $("set-torrent-ipfilter").value.trim() : (base.torrent_ip_filter_path || ""),
    torrent_dht: $("set-torrent-dht") ? $("set-torrent-dht").classList.contains("on") : (base.torrent_dht !== false),
    torrent_pex: $("set-torrent-pex") ? $("set-torrent-pex").classList.contains("on") : (base.torrent_pex !== false),
    torrent_utp: $("set-torrent-utp") ? $("set-torrent-utp").classList.contains("on") : (base.torrent_utp !== false),
    torrent_seed: $("set-torrent-seed") ? $("set-torrent-seed").classList.contains("on") : !!base.torrent_seed,
    dlna_enabled: $("set-dlna-enabled") ? $("set-dlna-enabled").classList.contains("on") : !!base.dlna_enabled,
    dlna_port: $("set-dlna-port") ? Number($("set-dlna-port").value) || 8200 : (base.dlna_port || 8200),
    dlna_friendly_name: $("set-dlna-name") ? $("set-dlna-name").value.trim() : (base.dlna_friendly_name || "MuleZ"),
    theme: $("settings-theme").value || "dark",
    language: $("set-language").value,
    open_subtitles_api_key: $("set-subtitles-key") ? $("set-subtitles-key").value.trim() : (base.open_subtitles_api_key || ""),
    subtitle_languages: Array.from(document.querySelectorAll("#set-subtitle-langs input[type=checkbox]:checked")).map((cb) => cb.value),
    subtitles_auto: $("set-subtitles-auto") ? $("set-subtitles-auto").classList.contains("on") : !!base.subtitles_auto,
    tls_cert: $("set-tls-cert").value.trim(),
    tls_key: $("set-tls-key").value.trim(),
  };
}

async function saveSettings() {
  try {
    const next = readSettingsForm();
    const res = await api("/api/settings", { method: "PUT", body: JSON.stringify(next) });
    state.settings = res.settings || next;
    renderSettings();
    const restart = res.restart_required || [];
    toast(restart.length ? `Guardado. Requiere reinicio: ${restart.join(", ")}` : "Ajustes guardados");
  } catch (err) {
    toast(`No se pudo guardar: ${err.message}`);
  }
}

function setTheme(choice, save = true) {
  const root = document.documentElement;
  root.dataset.themeChoice = choice;
  let resolved = choice;
  if (choice === "auto") {
    resolved = window.matchMedia("(prefers-color-scheme: light)").matches ? "light" : "dark";
  }
  root.dataset.theme = resolved;
  if (typeof renderHostMetrics === "function") renderHostMetrics();
  if (typeof renderDownloadSpeedChart === "function") renderDownloadSpeedChart();
  if (typeof renderOverviewCharts === "function") renderOverviewCharts();
  document.querySelectorAll('[data-options="theme"] button').forEach((b) => b.classList.toggle("active", b.dataset.value === choice));
  const quick = document.querySelector("#theme-quick use");
  if (quick) quick.setAttribute("href", resolved === "light" ? "#i-sun" : "#i-moon");
  const sel = $("settings-theme");
  if (sel) sel.value = choice;
  try { localStorage.setItem("mulez-theme", choice); } catch (_) {}
  if (save && state.settings) {
    state.settings.theme = choice;
    api("/api/settings", { method: "PUT", body: JSON.stringify(state.settings) }).catch(() => {});
  }
}

function setDensity(density) {
  document.documentElement.dataset.density = density;
  document.querySelectorAll('[data-options="density"] button').forEach((b) => b.classList.toggle("active", b.dataset.value === density));
  $("settings-density").value = density;
  try { localStorage.setItem("mulez-density", density); } catch (_) {}
}

function openDrawer() { $("drawer").classList.add("open"); $("scrim").classList.add("show"); }
function closeDrawer() { $("drawer").classList.remove("open"); $("scrim").classList.remove("show"); }
function setAddTab(tab) {
  state.addTab = tab === "torrent" ? "torrent" : "ed2k";
  document.querySelectorAll("[data-add-tab]").forEach((b) => b.classList.toggle("active", b.dataset.addTab === state.addTab));
  document.querySelectorAll("[data-add-panel]").forEach((p) => { p.hidden = p.dataset.addPanel !== state.addTab; });
  $("add-title").textContent = state.addTab === "torrent" ? "Añadir torrent" : "Añadir enlace eD2k";
  if (state.addTab === "torrent") $("add-magnet").focus();
  else $("add-link").focus();
}
function openAdd() {
  const dir = state.settings ? (state.settings.download_dir || "") : "";
  const tdir = state.settings ? (state.settings.torrent_download_dir || "") : "";
  if ($("add-dir") && !$("add-dir").value) $("add-dir").value = dir;
  if ($("add-torrent-dir") && !$("add-torrent-dir").value) $("add-torrent-dir").value = tdir || dir;
  setAddTab(state.addTab);
  $("add-modal").classList.add("open");
}
function closeAdd() { $("add-modal").classList.remove("open"); }

let toastTimer;
function toast(message) {
  const el = $("toast");
  el.textContent = message;
  el.classList.add("show");
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => el.classList.remove("show"), 3200);
}

async function connectServer(addr) {
  if (!addr) return;
  try {
    toast(`Conectando a ${addr}…`);
    const s = await api("/api/connect", { method: "POST", body: JSON.stringify({ addr }) });
    state.status = s;
    renderStatus();
    const servers = await api("/api/servers");
    state.servers = servers || [];
    renderServers();
    addActivity(`Conexión iniciada con <strong>${escapeHTML(s.server_name || addr)}</strong>`, "ok");
  } catch (err) {
    toast(err.message);
  }
}

async function disconnectServer() {
  try {
    state.status = await api("/api/disconnect", { method: "POST" });
    renderStatus();
    addActivity("Desconectado del servidor eD2k", "info");
  } catch (err) { toast(err.message); }
}

async function loadTorrentResults(tab, query, notify = true) {
  if (!tab) return;
  tab.torrentLoading = true;
  tab.torrentError = "";
  renderSearchTabs();
  if (state.activeSearchID === tab.id) renderResults();
  try {
    const res = await api(`/api/torrents/search?q=${encodeURIComponent(query)}`);
    tab.torrentLoading = false;
    tab.torrentResults = res.results || [];
    syncTabResults(tab);
    const failed = (res.providers || []).filter((p) => p.error);
    if (state.activeSearchID === tab.id) {
      state.results = tab.results;
      renderResults();
    }
    renderSearchTabs();
    if (notify) {
      if (failed.length) {
        toast(`Torrents: ${tab.torrentResults.length} resultados · falló ${failed.map((p) => p.name).join(", ")}`);
      } else if (!tab.torrentResults.length) {
        toast("Sin resultados en los índices de torrents");
      } else {
        toast(`Torrents: ${tab.torrentResults.length} resultados`);
      }
    }
  } catch (err) {
    tab.torrentLoading = false;
    tab.torrentError = err.message;
    tab.loading = false;
    if (state.activeSearchID === tab.id) {
      state.results = tab.results;
      renderResults();
    }
    renderSearchTabs();
    if (notify) toast(`No se pudo buscar en torrents: ${err.message}`);
  }
}

async function searchTorrents(query, reuseTabId) {
  let tab = reuseTabId ? findSearchTab(reuseTabId) : null;
  if (!tab) {
    const id = `torrent-${Date.now()}-${Math.floor(Math.random() * 1000)}`;
    tab = { id, query, network: "torrent", includeTorrents: true, engineResults: [], torrentResults: [], torrentLoading: false, torrentError: "", results: [], filter: "", page: 1, loading: false, error: "" };
    state.searchTabs.push(tab);
  }
  tab.query = query;
  tab.network = "torrent";
  tab.includeTorrents = true;
  tab.engineResults = [];
  tab.torrentResults = [];
  tab.results = [];
  tab.loading = true;
  tab.error = "";
  state.activeSearchID = tab.id;
  state.results = [];
  state.searchFilter = "";
  state.searchPage = 1;
  if ($("search-filter")) $("search-filter").value = "";
  renderSearchTabs();
  renderResults();
  toast("Buscando en índices de torrents…");
  try {
    const res = await api(`/api/torrents/search?q=${encodeURIComponent(query)}`);
    tab.loading = false;
    tab.torrentResults = res.results || [];
    syncTabResults(tab);
    const failed = (res.providers || []).filter((p) => p.error);
    if (state.activeSearchID === tab.id) {
      state.results = tab.results;
      renderResults();
    }
    renderSearchTabs();
    if (failed.length) {
      toast(`Torrents: ${tab.torrentResults.length} resultados · falló ${failed.map((p) => p.name).join(", ")}`);
    } else if (!tab.torrentResults.length) {
      toast("Sin resultados en los índices de torrents");
    } else {
      toast(`Torrents: ${tab.torrentResults.length} resultados`);
    }
  } catch (err) {
    tab.loading = false;
    tab.error = `No se pudo buscar en torrents: ${err.message}`;
    if (state.activeSearchID === tab.id) {
      state.results = [];
      renderResults();
    }
    renderSearchTabs();
    toast(tab.error);
  }
}

async function search(event) {
  event.preventDefault();
  const query = $("q").value.trim();
  if (!query) { toast("Escribe algo que buscar."); return; }
  const selectedNetwork = $("network") ? $("network").value : "all";
  if (selectedNetwork === "torrent") { return searchTorrents(query); }
  const network = selectedNetwork === "ed2k_kad" ? "all" : selectedNetwork;
  const includeTorrents = selectedNetwork === "all";
  state.pendingSearch = { query, network, includeTorrents };
  try {
    const res = await api("/api/search", { method: "POST", body: JSON.stringify({ query, network }) });
    const id = res.search_id || `search-local-${Date.now()}`;
    const tab = ensureSearchTab(id);
    const existingEngine = tab.engineResults || [];
    tab.query = query;
    tab.network = network;
    tab.includeTorrents = includeTorrents;
    tab.engineResults = existingEngine;
    tab.torrentResults = tab.torrentResults || [];
    tab.page = 1;
    tab.loading = !existingEngine.length;
    syncTabResults(tab);
    state.searchTabs = state.searchTabs.filter((t) => t.id === id || t.id !== "current");
    state.pendingSearch = null;
    activateSearchTab(id);
    if (includeTorrents) loadTorrentResults(tab, query, false);
    toast(includeTorrents ? "Buscando en eD2k, Kad y torrents…" : "Búsqueda iniciada");
  } catch (err) {
    state.pendingSearch = null;
    toast(err.message);
  }
}

let safetyModalResolve = null;
function confirmSafetyReport(report, item) {
  return new Promise((resolve) => {
    safetyModalResolve = resolve;
    $("safety-modal-title").textContent = report.verdict === "fake" ? "Posible fake detectado" : "Resultado sospechoso";
    $("safety-modal-body").innerHTML = `<p class="hint" style="margin:0 0 8px">${escapeHTML(item.name || item.hash)}</p>` + safetyPanelHTML(report, { hash: item.hash, network: item.network || "eD2k" });
    $("safety-modal").classList.add("open");
  });
}
function closeSafetyModal(proceed) {
  $("safety-modal").classList.remove("open");
  const r = safetyModalResolve;
  safetyModalResolve = null;
  if (r) r(!!proceed);
}
async function precheckResultSafety(r) {
  try {
    const report = await api("/api/safety/check", {
      method: "POST",
      body: JSON.stringify({ hash: r.hash, network: r.network || "eD2k", name: r.name || "", size: r.size || 0 }),
    });
    if (report && (report.verdict === "suspect" || report.verdict === "fake")) {
      return await confirmSafetyReport(report, r);
    }
  } catch (_) {}
  return true;
}

async function addResultDownload(hash) {
  const r = state.results.find((x) => x.hash === hash);
  if (!r) return;
  const buttons = Array.from(document.querySelectorAll(`[data-download="${hash}"]`));
  buttons.forEach((b) => { b.disabled = true; });
  const safe = await precheckResultSafety(r);
  if (!safe) {
    buttons.forEach((b) => { b.disabled = false; });
    return;
  }
  const finish = async () => {
    await refreshDownloads().catch(() => {});
    // The result button disappears as soon as the download exists.
    renderResults();
  };
  if (r.network === "Torrent" || r.magnet) {
    if (!r.magnet) {
      buttons.forEach((b) => { b.disabled = false; });
      toast("Resultado sin magnet");
      return;
    }
    try {
      await api("/api/torrents", {
        method: "POST",
        body: JSON.stringify({
          magnet: r.magnet,
          dir: (state.settings && state.settings.torrent_download_dir) || "",
        }),
      });
      toast("Torrent añadido");
      await finish();
    } catch (err) {
      buttons.forEach((b) => { b.disabled = false; });
      toast(err.message);
    }
    return;
  }
  try {
    await api("/api/downloads", {
      method: "POST",
      body: JSON.stringify({
        hash: r.hash, size: r.size, name: r.name,
        client_id: r.client_id, port: r.port, network: r.network || "eD2k",
        dir: state.settings ? state.settings.download_dir : "",
      }),
    });
    toast("Añadido a descargas");
    await finish();
  } catch (err) {
    buttons.forEach((b) => { b.disabled = false; });
    toast(err.message);
  }
}

async function addLinkFromModal() {
  if (state.addTab === "torrent") return addTorrentFromModal();
  const link = $("add-link").value.trim();
  if (!link) { toast("Pega un enlace eD2k."); return; }
  try {
    await api("/api/downloads", {
      method: "POST",
      body: JSON.stringify({
        link,
        dir: $("add-dir").value.trim() || (state.settings && state.settings.download_dir) || "",
        priority: $("add-priority") ? $("add-priority").value : "normal",
      }),
    });
    closeAdd();
    $("add-link").value = "";
    toast("Enlace añadido");
    refreshDownloads();
  } catch (err) { toast(err.message); }
}

async function uploadTorrentFile(file, dir) {
  const fd = new FormData();
  fd.append("file", file);
  if (dir) fd.append("dir", dir);
  const res = await fetch("/api/torrents/file", { method: "POST", body: fd });
  const text = await res.text();
  let body = null;
  try { body = text ? JSON.parse(text) : null; } catch (_) {}
  if (res.status === 401) {
    location.assign("/login?next=" + encodeURIComponent(location.pathname + location.search));
    throw new Error("sesión expirada");
  }
  if (!res.ok) throw new Error((body && body.error) || `HTTP ${res.status}`);
  return body;
}

async function addTorrentFromModal() {
  const magnet = $("add-magnet").value.trim();
  const file = $("add-torrent-file").files && $("add-torrent-file").files[0];
  const dir = $("add-torrent-dir").value.trim() || (state.settings && (state.settings.torrent_download_dir || state.settings.download_dir)) || "";
  if (!magnet && !file) { toast("Pega un magnet o elige un .torrent."); return; }
  try {
    if (file) await uploadTorrentFile(file, dir);
    else await api("/api/torrents", { method: "POST", body: JSON.stringify({ magnet, dir }) });
    closeAdd();
    $("add-magnet").value = "";
    $("add-torrent-file").value = "";
    toast("Torrent añadido");
    refreshDownloads();
    setTimeout(refreshDownloads, 1200);
  } catch (err) { toast(err.message); }
}

function ed2kLink(d) {
  const name = String(d.name || "file.bin").replace(/\|/g, "_");
  return `ed2k://|file|${name}|${d.size}|${d.hash}|/`;
}

async function copyDownloadLink(hash) {
  const d = state.downloads.find((x) => x.hash === hash);
  if (!d) return;
  try {
    await navigator.clipboard.writeText(ed2kLink(d));
    toast("Enlace eD2k copiado");
  } catch (_) { toast("No se pudo copiar el enlace"); }
}

function openDelete(hash) {
  const d = state.downloads.find((x) => x.hash === hash);
  if (!d) return;
  state.pendingDelete = hash;
  $("delete-name").textContent = d.name || d.hash;
  $("delete-file-hint").textContent = d.network === "Torrent"
    ? (d.state === "complete" ? "Se eliminarán también los archivos completados del torrent." : "Se eliminarán también los archivos parciales del torrent.")
    : (d.state === "complete"
      ? "Se eliminará también el archivo completado del disco."
      : "Se eliminará también el archivo parcial del disco.");
  $("delete-files").classList.remove("on");
  $("delete-modal").classList.add("open");
}

function closeDelete() {
  $("delete-modal").classList.remove("open");
  state.pendingDelete = null;
}

async function confirmDelete() {
  const hash = state.pendingDelete;
  if (!hash) return;
  const deleteFiles = $("delete-files").classList.contains("on");
  try {
    await api(`/api/downloads/${encodeURIComponent(hash)}?delete_files=${deleteFiles ? "1" : "0"}`, { method: "DELETE" });
    closeDelete();
    if (state.detailHash === hash) closeDownload();
    toast(deleteFiles ? "Descarga y archivo eliminados" : "Descarga quitada de la lista");
    refreshDownloads();
  } catch (err) { toast(err.message); }
}

async function pauseDownload(hash) {
  try {
    await api(`/api/downloads/${encodeURIComponent(hash)}/pause`, { method: "POST" });
    toast("Descarga pausada");
    refreshDownloads();
  } catch (err) { toast(err.message); }
}

async function pauseAllDownloads() {
  const list = (state.downloads || []).filter((d) => !["complete", "error", "paused"].includes(d.state));
  if (!list.length) { toast("No hay descargas activas"); return; }
  try {
    await Promise.all(list.map((d) => api(`/api/downloads/${encodeURIComponent(d.hash)}/pause`, { method: "POST" })));
    toast("Descargas pausadas");
    refreshDownloads();
  } catch (err) { toast(err.message); }
}

async function resumeDownload(hash) {
  try {
    await api(`/api/downloads/${encodeURIComponent(hash)}/resume`, { method: "POST" });
    toast("Descarga reanudada");
    refreshDownloads();
  } catch (err) { toast(err.message); }
}

async function retryDownload(hash) {
  try {
    await api(`/api/downloads/${encodeURIComponent(hash)}/retry`, { method: "POST" });
    toast("Reintentando descarga");
    refreshDownloads();
  } catch (err) { toast(err.message); }
}

async function addServer(event) {
  event.preventDefault();
  let value = $("server-link").value.trim();
  if (!value) return;
  if (value.toLowerCase().startsWith("ed2k://|server|")) {
    const parts = value.split("|");
    if (parts.length >= 5) value = `${parts[2]}:${parts[3]}`;
  }
  await connectServer(value);
  $("server-link").value = "";
}

async function changePassword() {
  const current = $("auth-current").value;
  const next = $("auth-new").value;
  if (!current || !next) { toast("Rellena la contraseña actual y la nueva."); return; }
  try {
    await api("/api/auth/password", { method: "POST", body: JSON.stringify({ current_password: current, new_password: next }) });
    $("auth-current").value = "";
    $("auth-new").value = "";
    toast("Contraseña actualizada");
  } catch (err) { toast(err.message); }
}

async function logout() {
  try { await api("/api/logout", { method: "POST" }); } catch (_) {}
  location.assign("/login");
}

function isAdmin() {
  return !!state.me && state.me.role === "admin";
}

function applyRole() {
  document.body.classList.toggle("is-admin", isAdmin());
  const active = document.querySelector(".screen.active")?.dataset.screen;
  if (!isAdmin() && ["settings", "servers", "shared"].includes(active)) setView("overview");
}

async function refreshUsers() {
  if (!isAdmin()) return;
  state.users = await api("/api/users") || [];
  renderUsers();
}

function renderUsers() {
  const box = $("users-list");
  if (!box) return;
  if ($("users-count")) $("users-count").textContent = `${state.users.length} usuario${state.users.length === 1 ? "" : "s"}`;
  box.innerHTML = state.users.length
    ? state.users.map((u) => {
        const current = state.me && state.me.username === u.username;
        const role = u.role === "admin" ? "Administrador" : "Normal";
        return `<div class="user-row">
          <div class="user-name">${escapeHTML(u.username)}${current ? ' <span class="pill">tú</span>' : ""}<small>${escapeHTML(role)}</small></div>
          <select data-user-role="${escapeHTML(u.username)}" ${current ? "disabled" : ""}>
            <option value="normal" ${u.role === "normal" ? "selected" : ""}>Normal</option>
            <option value="admin" ${u.role === "admin" ? "selected" : ""}>Administrador</option>
          </select>
          <button class="btn small icon-only danger" title="Borrar usuario" data-tip="Borrar usuario" data-delete-user="${escapeHTML(u.username)}" ${current ? "disabled" : ""}><svg class="icon"><use href="#i-trash"/></svg></button>
        </div>`;
      }).join("")
    : `<div class="hint">No hay usuarios.</div>`;
}

async function createUser(event) {
  event.preventDefault();
  const username = $("user-create-name").value.trim();
  const password = $("user-create-password").value;
  const role = $("user-create-role").value;
  if (!username || !password) { toast("Usuario y contraseña son obligatorios."); return; }
  try {
    await api("/api/users", { method: "POST", body: JSON.stringify({ username, password, role }) });
    $("user-create-name").value = "";
    $("user-create-password").value = "";
    toast("Usuario creado");
    await refreshUsers();
  } catch (err) { toast(err.message); }
}

async function updateUserRole(username, role) {
  try {
    await api(`/api/users/${encodeURIComponent(username)}`, { method: "PUT", body: JSON.stringify({ role }) });
    toast("Perfil actualizado");
    await refreshUsers();
  } catch (err) { toast(err.message); await refreshUsers(); }
}

async function deleteUser(username) {
  if (!window.confirm(`¿Borrar el usuario "${username}"?`)) return;
  try {
    await api(`/api/users/${encodeURIComponent(username)}`, { method: "DELETE" });
    toast("Usuario borrado");
    await refreshUsers();
  } catch (err) { toast(err.message); }
}

async function loadMe() {
  try {
    state.me = await api("/api/me");
    if (state.me) {
      $("user-name").textContent = state.me.username;
      $("account-user").textContent = state.me.username;
    }
    applyRole();
  } catch (_) {}
}

async function refreshStatus() {
  state.status = await api("/api/status");
  renderStatus();
}
async function refreshDownloads() {
  state.downloads = await api("/api/downloads") || [];
  renderDownloads();
}
async function refreshResults() {
  const tab = activeSearchTab();
  if (tab && tab.network === "torrent") return;
  const id = tab && tab.id !== "current" ? `?search_id=${encodeURIComponent(tab.id)}` : "";
  const results = await api(`/api/results${id}`) || [];
  if (tab) {
    tab.engineResults = results;
    tab.loading = false;
    syncTabResults(tab);
    state.results = tab.results;
  } else {
    state.results = results;
  }
  renderSearchTabs();
  renderResults();
}
async function updateServerList() {
  const btn = $("servers-refresh");
  if (btn) { btn.disabled = true; btn.textContent = "Buscando…"; }
  try {
    const r = await api("/api/servers/update", { method: "POST" });
    const visible = Math.max(0, (r.total || 0) - (r.unknown || 0));
    toast(`${r.added} nuevos · ${visible} servidores con datos · ${r.unknown || 0} por identificar (${r.source})`);
    await refreshServers();
  } catch (err) {
    toast(err.message);
  } finally {
    if (btn) {
      btn.disabled = false;
      btn.innerHTML = '<svg class="icon"><use href="#i-refresh"/></svg>Buscar en la red';
    }
  }
}

async function refreshServers() {
  state.servers = await api("/api/servers") || [];
  renderServers();
}
async function refreshSettings() {
  state.settings = await api("/api/settings");
  renderSettings();
}

async function refreshAll() {
  await loadMe();
  const tasks = [refreshStatus(), refreshDownloads(), refreshResults(), refreshServers(), refreshShared(), refreshRecentEvents(), refreshKadNodes(), refreshDLNA(), refreshHostMetrics(), refreshCredits(), refreshTorrentStatus(), refreshOverviewHistory()];
  if (isAdmin()) tasks.push(refreshSettings(), refreshUsers());
  await Promise.all(tasks);
  if (document.querySelector('[data-screen="events"]').classList.contains("active")) await refreshEvents();
}

function subscribeEvents() {
  if (!("EventSource" in window)) { startPolling(); return; }
  const es = new EventSource("/api/events");
  state.eventSource = es;
  es.onmessage = (msg) => {
    let ev;
    try { ev = JSON.parse(msg.data); } catch (_) { return; }
    if (ev.type === "status" && ev.status) { state.status = ev.status; renderStatus(); }
    if (ev.type === "results") {
      if (!ev.search_id && !state.activeSearchID && !(ev.results || []).length) {
        state.results = [];
        return;
      }
      const id = ev.search_id || state.activeSearchID || "current";
      const tab = ensureSearchTab(id);
      tab.engineResults = ev.results || [];
      tab.loading = false;
      syncTabResults(tab);
      if (!tab.query || tab.query === "Búsqueda") tab.query = (state.pendingSearch && state.pendingSearch.query) || tab.query;
      if (!state.activeSearchID || state.activeSearchID === id) {
        state.activeSearchID = id;
        state.results = tab.results;
        renderResults();
      }
      renderSearchTabs();
    }
    if (ev.type === "downloads") { state.downloads = ev.downloads || []; renderDownloads(); }
    if (ev.type === "event") {
      refreshRecentEvents().catch(() => {});
      if (document.querySelector('[data-screen="events"]').classList.contains("active")) refreshEvents().catch(() => {});
    }
  };
  es.onerror = () => {
    es.close();
    state.eventSource = null;
    startPolling();
    setTimeout(() => { stopPolling(); subscribeEvents(); }, 5000);
  };
}

function startPolling() {
  if (state.pollTimer) return;
  state.pollTimer = setInterval(async () => {
    try {
      await refreshStatus();
      await refreshDownloads();
      await refreshResults();
      await refreshServers();
      await refreshShared();
      await refreshKadNodes();
      await refreshHostMetrics();
      await refreshCredits();
      await refreshTorrentStatus();
      await refreshOverviewHistory();
    } catch (_) {}
  }, 4000);
}

function stopPolling() {
  if (state.pollTimer) clearInterval(state.pollTimer);
  state.pollTimer = null;
}

function fileBreadcrumb(path) {
  const parts = String(path || "").split("/").filter(Boolean);
  const out = [`<button data-file-crumb="" title="Raíz de descargas">downloads</button>`];
  let acc = "";
  parts.forEach((part, i) => {
    acc = acc ? `${acc}/${part}` : part;
    out.push(`<span class="sep">/</span>`);
    out.push(i === parts.length - 1
      ? `<span class="current">${escapeHTML(part)}</span>`
      : `<button data-file-crumb="${escapeHTML(acc)}">${escapeHTML(part)}</button>`);
  });
  return out.join("");
}

function fileSelectedPaths() {
  return Object.keys(state.filesSelected || {}).filter((p) => state.filesSelected[p]);
}

function filesSearchActive() {
  return String(state.filesSearch || "").trim().length > 0;
}

function displayedFileEntries() {
  return filesSearchActive() ? (state.filesSearchResults || []) : (state.filesEntries || []);
}

function fileSelectedSize() {
  const selected = new Set(fileSelectedPaths());
  return displayedFileEntries().filter((e) => selected.has(e.path)).reduce((n, e) => n + (e.size || 0), 0);
}

function updateFilesBulkBar() {
  const selected = fileSelectedPaths();
  const bar = $("files-bulkbar");
  if (bar) bar.classList.toggle("show", selected.length > 0);
  if ($("files-bulk-count")) $("files-bulk-count").textContent = `${selected.length} seleccionado${selected.length === 1 ? "" : "s"}`;
  if ($("files-bulk-size")) $("files-bulk-size").textContent = selected.length ? `· ${formatBytes(fileSelectedSize())}` : "";
  const all = $("files-select-all");
  if (all) {
    const total = displayedFileEntries().length;
    all.checked = total > 0 && selected.length === total;
    all.indeterminate = selected.length > 0 && selected.length < total;
  }
}

function clearFilesSearch() {
  if (state.filesSearchTimer) {
    clearTimeout(state.filesSearchTimer);
    state.filesSearchTimer = null;
  }
  state.filesSearchSeq = (state.filesSearchSeq || 0) + 1;
  state.filesSearch = "";
  state.filesSearchResults = null;
  const input = $("files-tree-filter");
  if (input && input.value) input.value = "";
}

async function runFilesSearch(query) {
  const q = String(query || "").trim();
  if (!q || q !== String(state.filesSearch || "").trim()) return;
  const seq = (state.filesSearchSeq || 0) + 1;
  state.filesSearchSeq = seq;
  try {
    const data = await api(`/api/files/search?q=${encodeURIComponent(q)}`);
    if (seq !== state.filesSearchSeq || !filesSearchActive()) return;
    state.filesSearchResults = data.entries || [];
  } catch (err) {
    if (seq !== state.filesSearchSeq) return;
    state.filesSearchResults = [];
    toast(err.message);
  }
  renderFileTree();
  renderFiles();
}

function onFilesSearchInput() {
  const input = $("files-tree-filter");
  const q = input ? input.value : "";
  if (state.filesSearchTimer) {
    clearTimeout(state.filesSearchTimer);
    state.filesSearchTimer = null;
  }
  state.filesSearch = q;
  state.filesSearchResults = null;
  state.filesSelected = {};
  state.filesSearchSeq = (state.filesSearchSeq || 0) + 1;
  if (!String(q || "").trim()) {
    renderFileTree();
    renderFiles();
    return;
  }
  renderFileTree();
  renderFiles();
  state.filesSearchTimer = setTimeout(() => {
    state.filesSearchTimer = null;
    runFilesSearch(q);
  }, 180);
}

function expandFileAncestors(path) {
  const parts = String(path || "").split("/").filter(Boolean);
  let acc = "";
  state.filesExpanded.add("");
  for (const part of parts) {
    acc = acc ? `${acc}/${part}` : part;
    state.filesExpanded.add(acc);
  }
}

function renderFileHero() {
  const o = state.filesOverview || {};
  const types = o.types || [];
  const total = types.reduce((n, t) => n + (t.bytes || 0), 0) || o.used || 0;
  if ($("files-summary")) $("files-summary").textContent = `· ${formatInt(o.files || 0)} archivos · ${formatInt(o.folders || 0)} carpetas`;
  if ($("files-used")) $("files-used").textContent = formatBytes(o.used || 0);
  if ($("files-used-sub")) $("files-used-sub").textContent = `ocupados · ${formatInt(o.files || 0)} archivos`;
  const disk = o.disk || {};
  if ($("files-disk-free")) $("files-disk-free").textContent = formatBytes(disk.available || disk.free || 0);
  if ($("files-disk-sub")) {
    $("files-disk-sub").textContent = disk.total
      ? `de ${formatBytes(disk.total)} · ${Math.round(disk.used_percent || 0)}% usado`
      : "espacio no disponible";
  }
  const colors = ["video", "audio", "image", "doc", "other"];
  const colorMap = { video: "var(--accent)", audio: "#a78bfa", image: "#F472B6", doc: "var(--amber, #d9a441)", other: "#64748b", system: "#334155", free: "var(--green)" };
  const diskTotal = Number(disk.total || 0);
  const diskFree = Number(disk.available || disk.free || 0);
  const libraryUsed = types.reduce((n, t) => n + (t.bytes || 0), 0) || o.used || 0;
  const segments = [];
  if (diskTotal > 0) {
    const scale = diskTotal;
    const diskUsed = Math.max(0, diskTotal - diskFree);
    const libraryInDisk = Math.min(libraryUsed, diskUsed);
    const typeScale = libraryUsed > 0 && libraryInDisk < libraryUsed ? libraryInDisk / libraryUsed : 1;
    types.forEach((t, i) => {
      const bytes = Math.max(0, (t.bytes || 0) * typeScale);
      segments.push({ cls: colors[i] || "other", label: t.name, bytes, pct: (bytes / scale) * 100, color: colorMap[colors[i]] || colorMap.other });
    });
    const systemUsed = Math.max(0, diskUsed - libraryInDisk);
    if (systemUsed > 0) segments.push({ cls: "system", label: "Resto del disco", bytes: systemUsed, pct: (systemUsed / scale) * 100, color: colorMap.system });
    segments.push({ cls: "free", label: "Libre", bytes: Math.max(0, diskFree), pct: (Math.max(0, diskFree) / scale) * 100, color: colorMap.free });
  } else {
    types.forEach((t, i) => {
      const bytes = Math.max(0, t.bytes || 0);
      segments.push({ cls: colors[i] || "other", label: t.name, bytes, pct: total ? (bytes / total) * 100 : 0, color: colorMap[colors[i]] || colorMap.other });
    });
  }
  if ($("files-storage-bar")) {
    $("files-storage-bar").innerHTML = segments.map((seg) => `<span class="${seg.cls}" style="width:${Math.max(0, seg.pct)}%"></span>`).join("");
  }
  if ($("files-legend")) {
    $("files-legend").innerHTML = segments.map((seg) => `<span><i style="background:${seg.color}"></i>${escapeHTML(seg.label)} ${formatBytes(seg.bytes || 0)}</span>`).join("");
  }
}

function renderFileTree() {
  const box = $("files-tree");
  if (!box) return;
  const tree = state.filesOverview && state.filesOverview.tree ? state.filesOverview.tree : [];
  const searching = filesSearchActive();
  const filter = searching ? String(state.filesSearch || "").trim().toLowerCase() : "";
  const selected = state.filesPath;
  const visiblePaths = new Set([""]);
  if (searching) {
    for (const e of state.filesSearchResults || []) {
      const parts = String(e.path || "").split("/").filter(Boolean);
      const limit = e.is_dir ? parts.length : parts.length - 1;
      let acc = "";
      for (let i = 0; i < limit; i++) {
        acc = acc ? `${acc}/${parts[i]}` : parts[i];
        visiblePaths.add(acc);
      }
    }
  }
  const nodeVisible = (node) => {
    if (!searching) return true;
    if (visiblePaths.has(node.path)) return true;
    if (String(node.name || "").toLowerCase().includes(filter)) return true;
    return (node.children || []).some(nodeVisible);
  };
  const rootActive = selected === "" ? " active" : "";
  const rootExpanded = searching ? tree.some(nodeVisible) : state.filesExpanded.has("");
  const rootChev = rootExpanded ? "▾" : "▸";
  const rootCount = state.filesOverview ? state.filesOverview.files : 0;
  const parts = [`<div class="file-tree-node${rootActive}" data-tree-path=""><button class="chev" data-tree-toggle="">${rootChev}</button><svg class="icon folder"><use href="#i-folder"/></svg><span class="tree-name">downloads</span><span class="count">${formatInt(rootCount)}</span></div>`];
  const walk = (nodes, depth) => {
    for (const node of nodes) {
      if (!nodeVisible(node)) continue;
      const hasChildren = searching ? (node.children || []).some(nodeVisible) : (node.children && node.children.length > 0);
      const expanded = searching ? hasChildren : state.filesExpanded.has(node.path);
      const active = selected === node.path ? " active" : "";
      const pad = 7 + (depth + 1) * 15;
      parts.push(`<div class="file-tree-node${active}" data-tree-path="${escapeHTML(node.path)}" style="padding-left:${pad}px"><button class="chev" data-tree-toggle="${escapeHTML(node.path)}">${hasChildren ? (expanded ? "▾" : "▸") : "·"}</button><svg class="icon folder"><use href="#i-folder"/></svg><span class="tree-name" title="${escapeHTML(node.path)}">${escapeHTML(node.name)}</span><span class="count">${formatInt(node.files || 0)}</span></div>`);
      if (expanded && hasChildren) walk(node.children, depth + 1);
    }
  };
  if (rootExpanded) walk(tree, 0);
  box.innerHTML = parts.join("");
}

function renderFiles() {
  const searching = filesSearchActive();
  const loading = searching && state.filesSearchResults === null;
  const entries = searching ? (state.filesSearchResults || []) : (state.filesEntries || []);
  const dirs = entries.filter((e) => e.is_dir).length;
  const files = entries.length - dirs;
  if ($("files-breadcrumb")) {
    $("files-breadcrumb").innerHTML = searching
      ? `${fileBreadcrumb("")}<span class="sep">/</span><span class="current">Buscando “${escapeHTML(String(state.filesSearch || "").trim())}”</span>`
      : fileBreadcrumb(state.filesPath);
  }
  if ($("files-count")) {
    $("files-count").textContent = searching
      ? (loading ? "Buscando…" : `${entries.length} coincidencia${entries.length === 1 ? "" : "s"} · ${dirs} carpeta${dirs === 1 ? "" : "s"} · ${files} archivo${files === 1 ? "" : "s"}`)
      : `${entries.length} elementos · ${dirs} carpetas · ${files} archivos`;
  }
  const body = $("files-body");
  if (!body) return;
  if (loading) {
    body.innerHTML = `<tr class="empty"><td colspan="6">Buscando…</td></tr>`;
    updateFilesBulkBar();
    return;
  }
  const selected = state.filesSelected || {};
  body.innerHTML = entries.length
    ? entries.map((e) => {
        const path = escapeHTML(e.path);
        const kind = e.is_dir ? "Carpeta" : (e.part ? "Parcial" : "Archivo");
        const size = e.is_dir ? "—" : formatBytes(e.size);
        const date = e.mod_time ? new Date(e.mod_time).toLocaleString(mzLocale()) : "—";
        const parent = searching && e.path.includes("/") ? e.path.slice(0, e.path.lastIndexOf("/")) : "";
        return `<tr class="${selected[e.path] ? "selected" : ""}" data-file-path="${path}" data-file-dir="${e.is_dir ? "1" : "0"}" draggable="true">
          <td><input class="file-select" type="checkbox" data-file-check="${path}" ${selected[e.path] ? "checked" : ""}></td>
          <td class="name-cell"><button class="file-link ${e.is_dir ? "dir" : ""}" data-file-open="${path}"><svg class="icon"><use href="#${e.is_dir ? "i-folder" : "i-download"}"/></svg><span>${escapeHTML(e.name)}</span>${e.part ? '<span class="file-part-badge">.part</span>' : ""}</button>${parent ? `<div class="file-sub" title="${escapeHTML(e.path)}">${escapeHTML(parent)}</div>` : ""}</td>
          <td class="file-kind">${kind}</td>
          <td class="num">${size}</td>
          <td>${escapeHTML(date)}</td>
          <td class="actions file-actions">
            <button class="btn small icon-only admin-action" title="Mover o renombrar" data-tip="Mover o renombrar" data-file-move="${path}"><svg class="icon"><use href="#i-move"/></svg></button>
            ${e.is_dir ? "" : (isVideoName(e.name) ? `<button class="btn small icon-only primary" title="Reproducir" data-tip="Reproducir" data-file-play="${path}"><svg class="icon"><use href="#i-play"/></svg></button>` : "")}
            ${e.is_dir ? "" : `<button class="btn small icon-only" title="Descargar" data-tip="Descargar" data-file-download="${path}"><svg class="icon"><use href="#i-download"/></svg></button>`}
            <button class="btn small icon-only admin-action" title="Borrar" data-tip="Borrar" data-file-delete="${path}"><svg class="icon"><use href="#i-trash"/></svg></button>
          </td>
        </tr>`;
      }).join("")
    : `<tr class="empty"><td colspan="6">${searching ? `Sin resultados para “${escapeHTML(String(state.filesSearch || "").trim())}”.` : "Esta carpeta está vacía."}</td></tr>`;
  updateFilesBulkBar();
}

async function refreshFiles(path = state.filesPath) {
  const next = path === undefined ? state.filesPath : path;
  const [data, overview] = await Promise.all([
    api(`/api/files?path=${encodeURIComponent(next || "")}`),
    api("/api/files/overview").catch(() => state.filesOverview || {}),
  ]);
  const resolved = data.path || "";
  if (resolved !== state.filesPath) state.filesSelected = {};
  state.filesPath = resolved;
  state.filesEntries = data.entries || [];
  state.filesOverview = overview || {};
  expandFileAncestors(resolved);
  renderFileHero();
  if (filesSearchActive()) {
    state.filesSearchResults = null;
    renderFileTree();
    renderFiles();
    await runFilesSearch(state.filesSearch);
    return;
  }
  renderFileTree();
  renderFiles();
}

function openFileEntry(path, isDir) {
  if (isDir) {
    clearFilesSearch();
    refreshFiles(path).catch((err) => toast(err.message));
    return;
  }
  downloadFile(path);
}

function downloadFile(path) {
  window.open(`/api/files/download?path=${encodeURIComponent(path)}`, "_blank", "noopener");
}

function openFileModal(op, entry) {
  const bulk = op === "bulk-move";
  state.filePending = { op, path: entry ? entry.path : "", paths: bulk ? fileSelectedPaths() : [] };
  const mkdir = op === "mkdir";
  $("file-modal-title").textContent = mkdir ? "Nueva carpeta" : bulk ? "Mover seleccionados" : "Mover o renombrar";
  $("file-modal-label").textContent = mkdir ? "Ruta de la nueva carpeta" : bulk ? "Carpeta de destino" : "Nueva ruta";
  $("file-modal-input").value = mkdir ? (state.filesPath ? `${state.filesPath}/` : "") : bulk ? (state.filesPath ? `${state.filesPath}/` : "") : (entry ? entry.path : "");
  $("file-modal-help").textContent = mkdir
    ? "Ruta relativa dentro de downloads. Puedes crear varios niveles: Películas/Acción."
    : bulk ? `Se moverán ${state.filePending.paths.length} elementos. Escribe la carpeta de destino relativa a downloads.`
    : "Puedes moverlo a otra carpeta o cambiarle el nombre. La ruta debe quedar dentro de downloads.";
  $("file-modal").classList.add("open");
  $("file-modal-input").focus();
  $("file-modal-input").select();
}

function closeFileModal() {
  $("file-modal").classList.remove("open");
  state.filePending = null;
}

async function submitFileModal() {
  const pending = state.filePending;
  if (!pending) return;
  const value = $("file-modal-input").value.trim();
  if (!value) { toast("Escribe una ruta."); return; }
  try {
    if (pending.op === "mkdir") {
      await api("/api/files/mkdir", { method: "POST", body: JSON.stringify({ path: value }) });
      toast("Carpeta creada");
    } else if (pending.op === "bulk-move") {
      for (const from of pending.paths) {
        await api("/api/files/move", { method: "POST", body: JSON.stringify({ from, to: value }) });
      }
      state.filesSelected = {};
      toast("Elementos movidos");
    } else {
      await api("/api/files/move", { method: "POST", body: JSON.stringify({ from: pending.path, to: value }) });
      toast("Elemento movido");
    }
    closeFileModal();
    refreshFiles().catch((err) => toast(err.message));
  } catch (err) { toast(err.message); }
}

function openMoveConfirm(paths, target) {
  if (!paths.length) return;
  state.fileConfirm = { op: "move", paths: [...paths], target };
  $("file-confirm-card").className = "modal-card";
  $("file-confirm-icon").innerHTML = '<svg class="icon"><use href="#i-move"/></svg>';
  $("file-confirm-title").textContent = "Mover archivos";
  $("file-confirm-text").textContent = `Se moverán ${paths.length} elemento${paths.length === 1 ? "" : "s"} a la carpeta de destino.`;
  $("file-confirm-target").className = "file-confirm-target";
  $("file-confirm-target").innerHTML = `<svg class="icon"><use href="#i-folder"/></svg><span>${escapeHTML(target || "downloads")}</span>`;
  $("file-confirm-ok").textContent = "Mover";
  $("file-confirm-ok").className = "btn primary";
  $("file-confirm-modal").classList.add("open");
}

function openDeleteConfirm(paths) {
  if (!paths.length) return;
  state.fileConfirm = { op: "delete", paths: [...paths], target: "" };
  $("file-confirm-card").className = "modal-card danger";
  $("file-confirm-icon").innerHTML = '<svg class="icon"><use href="#i-trash"/></svg>';
  $("file-confirm-title").textContent = "Borrar archivos";
  $("file-confirm-text").textContent = `Se eliminarán ${paths.length} elemento${paths.length === 1 ? "" : "s"} de forma permanente. Esta acción no se puede deshacer.`;
  $("file-confirm-target").className = "file-confirm-target danger";
  $("file-confirm-target").innerHTML = `<svg class="icon"><use href="#i-trash"/></svg><span>${paths.length} elemento${paths.length === 1 ? "" : "s"} seleccionado${paths.length === 1 ? "" : "s"}</span>`;
  $("file-confirm-ok").textContent = "Sí, borrar";
  $("file-confirm-ok").className = "btn danger";
  $("file-confirm-modal").classList.add("open");
}

function closeFileConfirm() {
  $("file-confirm-modal").classList.remove("open");
  state.fileConfirm = null;
}

async function confirmFileAction() {
  const c = state.fileConfirm;
  if (!c) return;
  try {
    for (const path of c.paths) {
      if (c.op === "move") {
        await api("/api/files/move", { method: "POST", body: JSON.stringify({ from: path, to: c.target }) });
      } else {
        await api("/api/files/delete", { method: "POST", body: JSON.stringify({ path }) });
      }
    }
    state.filesSelected = {};
    closeFileConfirm();
    toast(c.op === "move" ? "Elementos movidos" : "Elementos borrados");
    refreshFiles().catch((err) => toast(err.message));
  } catch (err) { toast(err.message); }
}

function setView(view) {
  const titles = {
    overview: ["Resumen", "Estado de la conexión y actividad reciente"],
    search: ["Buscar", "Busca archivos en eD2k, Kad o índices de torrents"],
    downloads: ["Descargas", "Progreso, fuentes y cola de transferencia"],
    files: ["Archivos", "Clasifica, mueve y renombra los archivos descargados"],
    subtitles: ["Subtítulos", "Busca subtítulos para tus películas y series"],
    play: ["Reproducir", "Reproduce los vídeos descargados con subtítulos automáticos"],
    shared: ["Compartidos", "Archivos que MuleZ publica en la red"],
    credits: ["Créditos", "Secure Identification, ratios y amigos"],
    servers: ["Servidores", "Conexión eD2k y lista de servidores"],
    events: ["Eventos", "Actividad completa del sistema"],
    settings: ["Ajustes", "Red, descargas, interfaz y servicio"],
  };
  document.querySelectorAll(".nav-item").forEach((b) => b.classList.toggle("active", b.dataset.view === view));
  document.querySelectorAll(".screen").forEach((s) => s.classList.toggle("active", s.dataset.screen === view));
  const [title, sub] = titles[view] || titles.overview;
  $("page-title").textContent = title;
  $("page-sub").textContent = sub;
  if (view === "overview") { renderHostMetrics(); renderDownloadSpeedChart(); renderOverviewCharts(); refreshOverviewHistory(); }
  if (view === "shared") {
    renderUploadSpeedChart();
    refreshShared().catch(() => {});
  }
  if (view === "credits") refreshCredits();
  if (view === "events") refreshEvents().catch((err) => toast(err.message));
  if (view === "files") refreshFiles().catch((err) => toast(err.message));
  if (view === "subtitles") refreshSubtitles().catch((err) => toast(err.message));
  if (view === "play") refreshPlayLibrary().catch((err) => toast(err.message));
  window.scrollTo({ top: 0, behavior: "smooth" });
}

// Bind controls
document.querySelectorAll(".nav-item").forEach((b) => b.addEventListener("click", () => setView(b.dataset.view)));
$("files-refresh").addEventListener("click", () => refreshFiles().catch((err) => toast(err.message)));
$("files-new-folder").addEventListener("click", () => openFileModal("mkdir", null));
$("files-tree-new").addEventListener("click", () => openFileModal("mkdir", null));
$("files-tree-filter").addEventListener("input", onFilesSearchInput);
$("files-breadcrumb").addEventListener("click", (e) => {
  const crumb = e.target.closest("[data-file-crumb]");
  if (crumb) {
    clearFilesSearch();
    refreshFiles(crumb.dataset.fileCrumb).catch((err) => toast(err.message));
  }
});
$("files-body").addEventListener("click", (e) => {
  const action = e.target.closest("[data-file-move],[data-file-delete],[data-file-download],[data-file-play]");
  if (action) {
    e.stopPropagation();
    if (action.dataset.filePlay !== undefined) return openPlayer(action.dataset.filePlay);
    if (action.dataset.fileMove !== undefined) return openFileModal("move", { path: action.dataset.fileMove });
    if (action.dataset.fileDownload !== undefined) return downloadFile(action.dataset.fileDownload);
    if (action.dataset.fileDelete !== undefined) return openDeleteConfirm([action.dataset.fileDelete]);
  }
  const open = e.target.closest("[data-file-open]");
  if (open) {
    const row = open.closest("tr");
    openFileEntry(open.dataset.fileOpen, row && row.dataset.fileDir === "1");
  }
});
$("files-body").addEventListener("change", (e) => {
  const check = e.target.closest("[data-file-check]");
  if (!check) return;
  const path = check.dataset.fileCheck;
  if (check.checked) state.filesSelected[path] = true; else delete state.filesSelected[path];
  const row = check.closest("tr");
  if (row) row.classList.toggle("selected", check.checked);
  updateFilesBulkBar();
});
$("files-select-all").addEventListener("change", (e) => {
  state.filesSelected = {};
  if (e.target.checked) for (const entry of displayedFileEntries()) state.filesSelected[entry.path] = true;
  renderFiles();
});
$("files-bulk-move").addEventListener("click", () => {
  if (fileSelectedPaths().length) openFileModal("bulk-move", null);
});
$("files-bulk-delete").addEventListener("click", () => {
  const paths = fileSelectedPaths();
  if (paths.length) openDeleteConfirm(paths);
});
$("files-bulk-clear").addEventListener("click", () => { state.filesSelected = {}; renderFiles(); });
$("files-body").addEventListener("dragstart", (e) => {
  const row = e.target.closest("tr[data-file-path]");
  if (!row) return;
  const path = row.dataset.filePath;
  const selected = fileSelectedPaths();
  state.filesDragging = selected.includes(path) ? selected : [path];
  if (e.dataTransfer) { e.dataTransfer.effectAllowed = "move"; e.dataTransfer.setData("text/plain", path); }
  row.classList.add("dragging");
});
$("files-body").addEventListener("dragend", (e) => {
  const row = e.target.closest("tr[data-file-path]");
  if (row) row.classList.remove("dragging");
  state.filesDragging = [];
});
$("files-tree").addEventListener("click", (e) => {
  const toggle = e.target.closest("[data-tree-toggle]");
  if (toggle) {
    e.stopPropagation();
    const path = toggle.dataset.treeToggle;
    if (state.filesExpanded.has(path)) state.filesExpanded.delete(path); else state.filesExpanded.add(path);
    renderFileTree();
    return;
  }
  const node = e.target.closest("[data-tree-path]");
  if (node) {
    clearFilesSearch();
    refreshFiles(node.dataset.treePath).catch((err) => toast(err.message));
  }
});
$("files-tree").addEventListener("dragover", (e) => {
  const node = e.target.closest("[data-tree-path]");
  if (!node) return;
  e.preventDefault();
  node.classList.add("drop-target");
  if (e.dataTransfer) e.dataTransfer.dropEffect = "move";
});
$("files-tree").addEventListener("dragleave", (e) => {
  const node = e.target.closest("[data-tree-path]");
  if (node) node.classList.remove("drop-target");
});
$("files-tree").addEventListener("drop", (e) => {
  const node = e.target.closest("[data-tree-path]");
  if (!node) return;
  e.preventDefault();
  node.classList.remove("drop-target");
  const paths = state.filesDragging && state.filesDragging.length ? state.filesDragging : [];
  if (paths.length) openMoveConfirm(paths, node.dataset.treePath);
  state.filesDragging = [];
});
$("file-modal-close").addEventListener("click", closeFileModal);
$("file-modal-cancel").addEventListener("click", closeFileModal);
$("file-modal-ok").addEventListener("click", submitFileModal);
$("file-modal").addEventListener("click", (e) => { if (e.target === $("file-modal")) closeFileModal(); });
$("file-modal-input").addEventListener("keydown", (e) => { if (e.key === "Enter") submitFileModal(); });
$("file-confirm-cancel").addEventListener("click", closeFileConfirm);
$("file-confirm-ok").addEventListener("click", confirmFileAction);
$("file-confirm-modal").addEventListener("click", (e) => { if (e.target === $("file-confirm-modal")) closeFileConfirm(); });
$("theme-quick").addEventListener("click", () => {
  const current = document.documentElement.dataset.theme;
  setTheme(current === "dark" ? "light" : "dark");
});
$("options-btn").addEventListener("click", openDrawer);
$("drawer-close").addEventListener("click", closeDrawer);
$("drawer-cancel").addEventListener("click", closeDrawer);
$("drawer-apply").addEventListener("click", async () => {
  const theme = document.querySelector('[data-options="theme"] button.active')?.dataset.value || "dark";
  const density = document.querySelector('[data-options="density"] button.active')?.dataset.value || "comfortable";
  setTheme(theme, false);
  setDensity(density);
  if (state.settings) {
    state.settings.theme = theme;
    state.settings.language = $("drawer-lang").value;
    setMulezLanguage(state.settings.language);
    try { await api("/api/settings", { method: "PUT", body: JSON.stringify(state.settings) }); } catch (_) {}
  }
  closeDrawer();
  toast("Preferencias aplicadas");
});
$("scrim").addEventListener("click", closeDrawer);
document.querySelectorAll('[data-options="theme"] button').forEach((b) => b.addEventListener("click", () => setTheme(b.dataset.value, false)));
document.querySelectorAll('[data-options="density"] button').forEach((b) => b.addEventListener("click", () => setDensity(b.dataset.value)));
document.querySelectorAll("[data-layout]").forEach((b) => b.addEventListener("click", () => toast("Vista superior: pendiente en la versión final")));
$("settings-theme").addEventListener("change", (e) => setTheme(e.target.value || "dark", false));
$("set-language").addEventListener("change", (e) => {
  setMulezLanguage(e.target.value);
  persistLanguage(e.target.value);
});
$("drawer-lang").addEventListener("change", (e) => {
  setMulezLanguage(e.target.value);
  persistLanguage(e.target.value);
});

async function persistLanguage(lang) {
  if (!state.settings) return;
  state.settings.language = lang;
  try { await api("/api/settings", { method: "PUT", body: JSON.stringify(state.settings) }); } catch (_) {}
}
$("settings-density").addEventListener("change", (e) => setDensity(e.target.value));
$("settings-save").addEventListener("click", saveSettings);
$("detail-priority")?.addEventListener("change", async (e) => {
  if (!state.detailHash) return;
  try {
    await api(`/api/downloads/${encodeURIComponent(state.detailHash)}/priority`, {
      method: "POST",
      body: JSON.stringify({ priority: e.target.value }),
    });
    toast("Prioridad actualizada");
    await refreshDownloads();
    if (state.detailHash) renderDownloadDetail();
  } catch (err) { toast(err.message); }
});
$("user-create-form")?.addEventListener("submit", createUser);
$("users-list")?.addEventListener("change", (e) => {
  const sel = e.target.closest("[data-user-role]");
  if (sel) updateUserRole(sel.dataset.userRole, sel.value);
});
$("users-list")?.addEventListener("click", (e) => {
  const btn = e.target.closest("[data-delete-user]");
  if (btn && !btn.disabled) deleteUser(btn.dataset.deleteUser);
});
$("dlna-rescan")?.addEventListener("click", async () => {
  try {
    state.dlna = await api("/api/dlna/rescan", { method: "POST" });
    renderDLNAStatus();
    toast("Biblioteca DLNA actualizada");
  } catch (err) { toast(err.message); }
});
$("settings-discard").addEventListener("click", () => { if (state.settings) renderSettings(); toast("Cambios descartados"); });
$("auth-change").addEventListener("click", changePassword);
$("logout-btn").addEventListener("click", logout);
$("mobile-menu").addEventListener("click", () => toast("Usa la navegación lateral en pantallas grandes"));
$("search-form").addEventListener("submit", search);
$("type").addEventListener("change", () => { state.searchPage = 1; renderResults(); });
$("min").addEventListener("change", () => { state.searchPage = 1; renderResults(); });
$("max").addEventListener("change", () => { state.searchPage = 1; renderResults(); });
$("src").addEventListener("change", () => { state.searchPage = 1; renderResults(); });
$("search-page-size").addEventListener("change", (e) => { state.searchPageSize = Number(e.target.value) || 50; state.searchPage = 1; renderResults(); });
$("search-prev").addEventListener("click", () => { if (state.searchPage > 1) { state.searchPage--; renderResults(); } });
$("search-next").addEventListener("click", () => { state.searchPage++; renderResults(); });
$("search-refresh").addEventListener("click", () => {
  const tab = activeSearchTab();
  if (tab && tab.network === "torrent") { searchTorrents(tab.query, tab.id); return; }
  if (tab && tab.includeTorrents) loadTorrentResults(tab, tab.query, false);
  refreshResults().catch((err) => toast(err.message));
});
$("search-filter").addEventListener("input", () => {
  state.searchFilter = $("search-filter").value;
  const tab = activeSearchTab();
  if (tab) tab.filter = state.searchFilter;
  state.searchPage = 1;
  renderResults();
});
$("search-filter").addEventListener("keydown", (e) => {
  if (e.key === "Escape") {
    e.preventDefault();
    $("search-filter").value = "";
    state.searchFilter = "";
    state.searchPage = 1;
    renderResults();
  }
});
$("search-tabs").addEventListener("click", (e) => {
  const close = e.target.closest("[data-close-search]");
  if (close) { e.preventDefault(); e.stopPropagation(); closeSearchTab(close.dataset.closeSearch); return; }
  const tab = e.target.closest("[data-search-tab]");
  if (tab) activateSearchTab(tab.dataset.searchTab);
});
document.querySelectorAll("th[data-sort]").forEach((th) => th.addEventListener("click", () => sortResults(th.dataset.sort)));
$("open-add").addEventListener("click", openAdd);
$("downloads-pause-all").addEventListener("click", pauseAllDownloads);
$("add-close").addEventListener("click", closeAdd);
$("add-cancel").addEventListener("click", closeAdd);
$("add-submit").addEventListener("click", addLinkFromModal);
document.querySelectorAll("[data-add-tab]").forEach((b) => b.addEventListener("click", () => setAddTab(b.dataset.addTab)));
$("delete-close").addEventListener("click", closeDelete);
$("delete-cancel").addEventListener("click", closeDelete);
$("delete-confirm").addEventListener("click", confirmDelete);
$("delete-modal").addEventListener("click", (e) => { if (e.target === $("delete-modal")) closeDelete(); });
$("disconnect-btn").addEventListener("click", disconnectServer);
$("server-add-form").addEventListener("submit", addServer);
$("downloads-body").addEventListener("click", (e) => {
  const btn = e.target.closest("button");
  if (btn) { handleDownloadAction(btn); return; }
  const row = e.target.closest("tr[data-row]");
  if (row) openDownload(row.dataset.row);
});
document.querySelectorAll("#download-filters [data-download-filter]").forEach((btn) => btn.addEventListener("click", () => {
  state.downloadFilter = btn.dataset.downloadFilter || "all";
  renderDownloadsNow();
}));
if ($("downloads-text-filter")) $("downloads-text-filter").addEventListener("input", (e) => {
  state.downloadFilterText = e.target.value || "";
  renderDownloadsNow();
});
document.querySelectorAll("th[data-dl-sort]").forEach((th) => th.addEventListener("click", () => sortDownloads(th.dataset.dlSort)));
$("download-modal").addEventListener("click", (e) => {
  if (e.target === $("download-modal")) { closeDownload(); return; }
  const btn = e.target.closest("button");
  if (btn) handleDownloadAction(btn);
});
$("download-modal").addEventListener("change", (e) => {
  const cb = e.target.closest("[data-file-select]");
  if (!cb || !state.detailHash) return;
  const detail = state.torrentDetails[state.detailHash];
  if (!detail || !detail.files) return;
  const f = detail.files[Number(cb.dataset.fileSelect)];
  if (!f) return;
  f.selected = cb.checked;
  saveTorrentSelection(state.detailHash);
});
$("activity-all").addEventListener("click", () => setView("events"));
$("events-q").addEventListener("input", () => { state.eventsPage = 1; refreshEvents().catch(() => {}); });
$("events-type").addEventListener("change", () => { state.eventsPage = 1; refreshEvents().catch(() => {}); });
$("events-severity").addEventListener("change", () => { state.eventsPage = 1; refreshEvents().catch(() => {}); });
$("events-from").addEventListener("change", () => { state.eventsPage = 1; refreshEvents().catch(() => {}); });
$("events-to").addEventListener("change", () => { state.eventsPage = 1; refreshEvents().catch(() => {}); });
$("events-range").addEventListener("change", () => {
  const v = $("events-range").value;
  const now = new Date();
  const iso = (d) => d.toISOString().slice(0, 10);
  let from = "";
  if (v === "today") from = iso(now);
  if (v === "24h") { const d = new Date(now); d.setDate(d.getDate() - 1); from = iso(d); }
  if (v === "7d") { const d = new Date(now); d.setDate(d.getDate() - 7); from = iso(d); }
  $("events-from").value = from;
  $("events-to").value = "";
  state.eventsPage = 1;
  refreshEvents().catch(() => {});
});
$("events-clear").addEventListener("click", () => {
  $("events-q").value = ""; $("events-type").value = "all"; $("events-severity").value = "all"; $("events-from").value = ""; $("events-to").value = ""; $("events-range").value = "";
  state.eventsPage = 1; refreshEvents().catch(() => {});
});
$("events-page-size").addEventListener("change", (e) => { state.eventsPageSize = Number(e.target.value) || 50; state.eventsPage = 1; refreshEvents().catch(() => {}); });
$("events-prev").addEventListener("click", () => { if (state.eventsPage > 1) { state.eventsPage--; refreshEvents().catch(() => {}); } });
$("events-next").addEventListener("click", () => { state.eventsPage++; refreshEvents().catch(() => {}); });
$("event-modal-close").addEventListener("click", closeEventModal);
$("event-modal-ok").addEventListener("click", closeEventModal);
$("event-modal").addEventListener("click", (e) => { if (e.target === $("event-modal")) closeEventModal(); });
$("event-modal-copy").addEventListener("click", () => { navigator.clipboard?.writeText($("event-modal-detail").textContent); });
document.querySelectorAll("[data-server-tab]").forEach((btn) => btn.addEventListener("click", () => {
  document.querySelectorAll("[data-server-tab]").forEach((b) => b.classList.toggle("active", b === btn));
  document.querySelectorAll("[data-server-view]").forEach((v) => v.classList.toggle("active", v.dataset.serverView === btn.dataset.serverTab));
}));
$("kad-bootstrap").addEventListener("click", () => kadAction("/api/kad/bootstrap", "Bootstrap Kad solicitado"));
$("kad-reload").addEventListener("click", () => kadAction("/api/kad/reload", "Recargando nodes.dat…"));
$("kad-reload-2").addEventListener("click", () => kadAction("/api/kad/reload", "Recargando nodes.dat…"));
$("kad-test-search").addEventListener("click", testKadSearch);
if ($("kad-source-search")) $("kad-source-search").addEventListener("click", testKadSources);
$("kad-node-filter").addEventListener("input", renderKadNodes);
$("sharing-toggle").addEventListener("click", toggleSharing);
$("shared-body").addEventListener("click", (e) => {
  const btn = e.target.closest("[data-share-toggle]");
  if (btn) toggleSharedFile(btn.dataset.shareToggle, btn.dataset.sharePaused === "1");
});
if ($("credits-refresh")) $("credits-refresh").addEventListener("click", () => refreshCredits());
if ($("credits-filter")) $("credits-filter").addEventListener("input", renderCredits);
if ($("credits-body")) $("credits-body").addEventListener("click", (e) => {
  const btn = e.target.closest("[data-credit-friend]");
  if (btn) toggleCreditFriend(btn.dataset.creditFriend, btn.dataset.friend === "1");
});
$("detail-probe").addEventListener("click", () => { if (state.detailHash) probeDownload(state.detailHash); });
$("detail-alt-sources").addEventListener("click", () => { if (state.detailHash) openAltSources(state.detailHash); });
$("detail-find-sources").addEventListener("click", () => { if (state.detailHash) findTorrentSources(state.detailHash); });
$("detail-add-peer").addEventListener("click", () => openTorrentSourceModal("peer"));
$("detail-add-tracker").addEventListener("click", () => openTorrentSourceModal("tracker"));
$("torrent-source-close").addEventListener("click", closeTorrentSourceModal);
$("torrent-source-cancel").addEventListener("click", closeTorrentSourceModal);
$("torrent-source-ok").addEventListener("click", submitTorrentSource);
$("torrent-source-modal").addEventListener("click", (e) => { if (e.target === $("torrent-source-modal")) closeTorrentSourceModal(); });
$("torrent-source-input").addEventListener("keydown", (e) => { if (e.key === "Enter") submitTorrentSource(); });
$("alt-sources-close").addEventListener("click", closeAltSources);
$("alt-sources-cancel").addEventListener("click", closeAltSources);
$("alt-sources-modal").addEventListener("click", (e) => { if (e.target === $("alt-sources-modal")) closeAltSources(); });
$("alt-sources-probe").addEventListener("click", () => {
  const hash = state.altSources && state.altSources.hash;
  closeAltSources();
  if (!hash) return;
  openDownload(hash);
  setDetailTab("sources");
  probeDownload(hash);
});
$("detail-close").addEventListener("click", closeDownload);
$("detail-close-2").addEventListener("click", closeDownload);
document.querySelectorAll(".detail-tab").forEach((tab) => tab.addEventListener("click", () => setDetailTab(tab.dataset.detailTab)));
$("servers-refresh").addEventListener("click", updateServerList);
document.querySelectorAll(".switch").forEach((s) => s.addEventListener("click", () => s.classList.toggle("on")));

try { setMulezLanguage(localStorage.getItem("mulez-language") || "es"); } catch (_) { setMulezLanguage("es"); }

const params = new URLSearchParams(location.search);
const hashTheme = location.hash.replace("#", "");
let theme = params.get("theme") || (["light", "dark", "auto"].includes(hashTheme) ? hashTheme : null);
let density = params.get("density");
try {
  if (!theme) theme = localStorage.getItem("mulez-theme");
  if (!density) density = localStorage.getItem("mulez-density");
} catch (_) {}
setTheme(theme || "dark", false);
setDensity(density || "comfortable");

$("subs-refresh").addEventListener("click", () => refreshSubtitles().catch((err) => toast(err.message)));
$("subs-find-all").addEventListener("click", () => findMissingSubtitles());
$("subs-library-body").addEventListener("click", (e) => {
  const play = e.target.closest("[data-play-video]");
  if (play) return openPlayer(play.dataset.playVideo);
  const btn = e.target.closest("[data-subs-search]");
  if (btn) return openSubtitleModal(btn.dataset.subsSearch);
});
if ($("play-refresh")) $("play-refresh").addEventListener("click", () => refreshPlayLibrary().catch((err) => toast(err.message)));
if ($("play-library-body")) $("play-library-body").addEventListener("click", (e) => {
  const btn = e.target.closest("[data-play-video]");
  if (btn) openPlayer(btn.dataset.playVideo);
});
if ($("player-close")) $("player-close").addEventListener("click", closePlayer);
if ($("player-modal")) $("player-modal").addEventListener("click", (e) => { if (e.target === $("player-modal")) closePlayer(); });
if ($("player-sub-select")) $("player-sub-select").addEventListener("change", () => {
  if (state.player) state.player.userPickedSubtitle = true;
  applyPlayerSubtitleSelection($("player-sub-select").value);
});
document.addEventListener("keydown", (e) => {
  if (e.key === "Escape" && $("player-modal") && $("player-modal").classList.contains("open")) closePlayer();
});
$("subtitle-modal-close").addEventListener("click", closeSubtitleModal);
$("subtitle-modal-cancel").addEventListener("click", closeSubtitleModal);
$("subtitle-modal").addEventListener("click", (e) => { if (e.target === $("subtitle-modal")) closeSubtitleModal(); });
$("subtitle-search-btn").addEventListener("click", () => searchSubtitlesModal());
$("subtitle-candidates-body").addEventListener("click", (e) => {
  const btn = e.target.closest("[data-sub-download]");
  if (btn) downloadSubtitleCandidate(btn.dataset.subDownload, btn.dataset.subLang, false);
});

if ($("safety-cancel")) $("safety-cancel").addEventListener("click", () => closeSafetyModal(false));
if ($("safety-close")) $("safety-close").addEventListener("click", () => closeSafetyModal(false));
if ($("safety-continue")) $("safety-continue").addEventListener("click", () => closeSafetyModal(true));
if ($("safety-modal")) $("safety-modal").addEventListener("click", (e) => { if (e.target === $("safety-modal")) closeSafetyModal(false); });

if (!state.netTimer) state.netTimer = setInterval(sampleNetwork, 1000);
if (!state.hostMetricsTimer) {
  state.hostMetricsTimer = setInterval(() => {
    const overview = document.querySelector('[data-screen="overview"]');
    if (!overview || overview.classList.contains("active")) refreshHostMetrics();
  }, 5000);
}
if (!state.creditsTimer) {
  state.creditsTimer = setInterval(() => {
    const credits = document.querySelector('[data-screen="credits"]');
    if (credits && credits.classList.contains("active")) refreshCredits();
  }, 5000);
}
if (!state.torrentStatusTimer) {
  state.torrentStatusTimer = setInterval(refreshTorrentStatus, 5000);
}
if (!state.sharingTimer) {
  state.sharingTimer = setInterval(() => {
    refreshShared().catch(() => {});
  }, 1000);
}
if (!state.overviewHistoryTimer) {
  state.overviewHistoryTimer = setInterval(() => {
    const overview = document.querySelector('[data-screen="overview"]');
    if (overview && overview.classList.contains("active")) refreshOverviewHistory();
  }, 60000);
}
window.addEventListener("resize", () => { renderHostMetrics(); renderDownloadSpeedChart(); renderUploadSpeedChart(); renderOverviewCharts(); });

refreshAll().catch((err) => {
  toast(err.message);
  if (err.message === "sesión expirada") return;
});
subscribeEvents();
