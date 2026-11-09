const $ = (id) => document.getElementById(id);

const state = {
  status: null,
  results: [],
  downloads: [],
  eventSource: null,
  pollTimer: null,
};

function api(path, opts = {}) {
  const init = { ...opts, headers: { "Content-Type": "application/json", ...(opts.headers || {}) } };
  return fetch(path, init).then(async (res) => {
    const body = await res.json().catch(() => ({}));
    if (!res.ok) throw new Error(body.error || `HTTP ${res.status}`);
    return body;
  });
}

function setError(el, msg) {
  el.textContent = msg || "";
}

function renderStatus(s) {
  state.status = s;
  const pill = $("status-pill");
  const kind = $("fact-kind");
  const badge = $("server-badge");

  pill.className = "pill";
  if (s.error) {
    pill.classList.add("pill-error");
    pill.textContent = "error";
  } else if (s.connected) {
    pill.classList.add("pill-on");
    pill.textContent = s.low_id ? "LowID" : "HighID";
  } else {
    pill.classList.add("pill-off");
    pill.textContent = "desconectado";
  }

  $("fact-name").textContent = s.server_name || "—";
  $("fact-id").textContent = s.client_id_hex || "—";
  $("fact-users").textContent = s.connected ? String(s.users ?? "—") : "—";
  $("fact-files").textContent = s.connected ? String(s.files ?? "—") : "—";
  $("fact-updated").textContent = s.updated ? new Date(s.updated).toLocaleTimeString() : "—";

  if (s.connected) {
    kind.textContent = s.low_id ? "LowID (callback)" : "HighID";
    badge.textContent = s.server_addr || "conectado";
  } else {
    kind.textContent = "—";
    badge.textContent = s.error ? "error" : "sin conexión";
  }

  $("connect-btn").disabled = s.connected;
  $("disconnect-btn").disabled = !s.connected;
  $("search-btn").disabled = !s.connected;
  $("server-addr").disabled = s.connected;
  $("connection-hint").textContent = s.error
    ? s.error
    : s.connected
      ? `${s.server_name || s.server_addr} · ${s.low_id ? "LowID" : "HighID"}`
      : "conecta al fake server para empezar";

  if (s.error) setError($("connect-error"), s.error);
  else setError($("connect-error"), "");
}

function renderResults(results) {
  state.results = results || [];
  const body = $("results-body");
  $("result-count").textContent = `${state.results.length} resultado${state.results.length === 1 ? "" : "s"}`;

  if (state.results.length === 0) {
    body.innerHTML = `<tr class="empty"><td colspan="4">${
      state.status && state.status.connected ? "Sin resultados todavía." : "Conecta a un servidor y busca algo."
    }</td></tr>`;
    return;
  }

  body.innerHTML = state.results.map((r, i) => `
    <tr>
      <td title="${escapeAttr(r.name)}">${escapeHTML(r.name || "(sin nombre)")}</td>
      <td class="num">${formatSize(r.size)}</td>
      <td><span class="mono" title="${escapeAttr(r.hash)}">${escapeHTML(shortHash(r.hash))}</span></td>
      <td class="actions">
        <button class="btn small ghost" data-copy="${i}">Copiar link</button>
        <button class="btn small primary" data-download="${i}">Descargar</button>
      </td>
    </tr>
  `).join("");

  body.querySelectorAll("[data-copy]").forEach((btn) => {
    btn.addEventListener("click", () => copyLink(Number(btn.dataset.copy), btn));
  });
  body.querySelectorAll("[data-download]").forEach((btn) => {
    btn.addEventListener("click", () => downloadFile(Number(btn.dataset.download), btn));
  });
}

function copyLink(index, btn) {
  const r = state.results[index];
  if (!r) return;
  const name = (r.name || "file.bin").replace(/\|/g, "_");
  const link = `ed2k://|file|${name}|${r.size}|${r.hash}|/`;
  navigator.clipboard.writeText(link).then(() => {
    const old = btn.textContent;
    btn.textContent = "Copiado";
    setTimeout(() => (btn.textContent = old), 1200);
  });
}


async function downloadFile(index, btn) {
  const r = state.results[index];
  if (!r) return;
  setError($("download-error"), "");
  btn.disabled = true;
  try {
    await api("/api/downloads", {
      method: "POST",
      body: JSON.stringify({ hash: r.hash, size: r.size, name: r.name, client_id: r.client_id, port: r.port }),
    });
    btn.textContent = "Añadida";
  } catch (err) {
    setError($("download-error"), err.message);
    btn.disabled = false;
  }
}

function renderDownloads(downloads) {
  state.downloads = downloads || [];
  const body = $("downloads-body");
  $("download-count").textContent = `${state.downloads.length} archivo${state.downloads.length === 1 ? "" : "s"}`;
  if (state.downloads.length === 0) {
    body.innerHTML = `<tr class="empty"><td colspan="5">Todavía no hay descargas.</td></tr>`;
    return;
  }
  body.innerHTML = state.downloads.map((d) => {
    const pct = d.size ? Math.min(100, Math.round((d.done / d.size) * 100)) : 0;
    const stateClass = ["complete", "error", "downloading", "verifying"].includes(d.state) ? d.state : "";
    return `
      <tr>
        <td title="${escapeAttr(d.name)}">${escapeHTML(d.name)}<br><span class="mono">${escapeHTML(shortHash(d.hash))}</span></td>
        <td class="num">${formatSize(d.size)}</td>
        <td>
          <div class="progress" title="${pct}%"><span style="width:${pct}%"></span></div>
          <span class="mono">${formatSize(d.done)} · ${pct}%</span>
        </td>
        <td><span class="state ${stateClass}">${escapeHTML(d.state)}</span>${d.error ? `<br><span class="mono" title="${escapeAttr(d.error)}">${escapeHTML(d.error)}</span>` : ""}</td>
        <td class="mono" title="${escapeAttr(d.path || "")}">${escapeHTML(d.path || "—")}</td>
      </tr>
    `;
  }).join("");
}

function formatSize(n) {
  if (!n && n !== 0) return "—";
  const units = ["B", "KB", "MB", "GB", "TB"];
  let v = Number(n);
  let i = 0;
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024;
    i++;
  }
  return `${v.toFixed(i === 0 ? 0 : 1)} ${units[i]}`;
}

function shortHash(h) {
  if (!h) return "—";
  return h.length > 16 ? `${h.slice(0, 8)}…${h.slice(-4)}` : h;
}

function escapeHTML(s) {
  return String(s ?? "").replace(/[&<>"']/g, (c) => ({
    "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;",
  }[c]));
}

function escapeAttr(s) {
  return escapeHTML(s).replace(/`/g, "&#96;");
}

async function connect(event) {
  event.preventDefault();
  setError($("connect-error"), "");
  const addr = $("server-addr").value.trim();
  if (!addr) {
    setError($("connect-error"), "Escribe la dirección del servidor.");
    return;
  }
  $("connect-btn").disabled = true;
  try {
    const s = await api("/api/connect", { method: "POST", body: JSON.stringify({ addr }) });
    renderStatus(s);
  } catch (err) {
    setError($("connect-error"), err.message);
    $("connect-btn").disabled = false;
  }
}

async function disconnect() {
  try {
    const s = await api("/api/disconnect", { method: "POST" });
    renderStatus(s);
    renderResults([]);
  } catch (err) {
    setError($("connect-error"), err.message);
  }
}

async function search(event) {
  event.preventDefault();
  setError($("search-error"), "");
  const query = $("search-query").value.trim();
  if (!query) {
    setError($("search-error"), "Escribe algo que buscar.");
    return;
  }
  $("search-btn").disabled = true;
  try {
    await api("/api/search", { method: "POST", body: JSON.stringify({ query }) });
  } catch (err) {
    setError($("search-error"), err.message);
  } finally {
    $("search-btn").disabled = !(state.status && state.status.connected);
  }
}

async function loadInitial() {
  try {
    const [status, results, downloads] = await Promise.all([
      api("/api/status"),
      api("/api/results"),
      api("/api/downloads"),
    ]);
    renderStatus(status);
    renderResults(results);
    renderDownloads(downloads);
  } catch (err) {
    setError($("connect-error"), err.message);
  }
}

function subscribe() {
  if (!("EventSource" in window)) {
    startPolling();
    return;
  }
  const es = new EventSource("/api/events");
  state.eventSource = es;
  es.onmessage = (msg) => {
    let ev;
    try {
      ev = JSON.parse(msg.data);
    } catch {
      return;
    }
    if (ev.type === "status" && ev.status) renderStatus(ev.status);
    if (ev.type === "results") renderResults(ev.results || []);
    if (ev.type === "downloads") renderDownloads(ev.downloads || []);
  };
  es.onerror = () => {
    es.close();
    state.eventSource = null;
    startPolling();
    setTimeout(() => {
      stopPolling();
      subscribe();
    }, 5000);
  };
}

function startPolling() {
  if (state.pollTimer) return;
  state.pollTimer = setInterval(async () => {
    try {
      const [status, results, downloads] = await Promise.all([
        api("/api/status"),
        api("/api/results"),
        api("/api/downloads"),
      ]);
      renderStatus(status);
      renderResults(results);
      renderDownloads(downloads);
    } catch {
      // daemon not ready yet
    }
  }, 3000);
}

function stopPolling() {
  if (state.pollTimer) {
    clearInterval(state.pollTimer);
    state.pollTimer = null;
  }
}

$("connect-form").addEventListener("submit", connect);
$("disconnect-btn").addEventListener("click", disconnect);
$("search-form").addEventListener("submit", search);

loadInitial();
subscribe();
