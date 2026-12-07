"use strict";
(() => {
  const $ = (s, el = document) => el.querySelector(s);
  const state = { config: null, cards: new Map(), timer: null };

  // ---------- api ----------
  async function api(method, path, body) {
    const res = await fetch(path, {
      method,
      headers: body ? { "Content-Type": "application/json" } : {},
      body: body ? JSON.stringify(body) : undefined,
      credentials: "same-origin",
    });
    if (res.status === 401 && path !== "/api/login") { showLogin(); throw new Error("401"); }
    const data = await res.json().catch(() => ({}));
    if (!res.ok) throw new Error(data.error || res.statusText);
    return data;
  }

  // ---------- helpers ----------
  function toast(msg) {
    const t = $("#toast");
    t.textContent = msg; t.hidden = false;
    clearTimeout(toast.t); toast.t = setTimeout(() => (t.hidden = true), 1600);
  }
  async function copy(text) {
    try { await navigator.clipboard.writeText(text); }
    catch {
      // http without TLS: the clipboard API is blocked, use the old way
      const ta = document.createElement("textarea");
      ta.value = text; ta.style.position = "fixed"; ta.style.opacity = "0";
      document.body.appendChild(ta); ta.select(); document.execCommand("copy"); ta.remove();
    }
    toast("Kopiert");
  }
  const host = () => (state.config && state.config.public_host) || location.hostname;
  function fmtKbps(k) {
    if (k == null) return "–";
    return k >= 1000
      ? (k / 1000).toLocaleString("de-DE", { minimumFractionDigits: 1, maximumFractionDigits: 1 }) + " Mbit/s"
      : Math.round(k).toLocaleString("de-DE") + " kbit/s";
  }
  function fmtDur(sec) {
    sec = Math.max(0, Math.floor(sec));
    const h = Math.floor(sec / 3600), m = Math.floor((sec % 3600) / 60), s = sec % 60;
    return h ? `${h}:${String(m).padStart(2, "0")}:${String(s).padStart(2, "0")}` : `${m}:${String(s).padStart(2, "0")}`;
  }
  function el(tag, cls, text) {
    const e = document.createElement(tag);
    if (cls) e.className = cls;
    if (text != null) e.textContent = text;
    return e;
  }

  // ---------- login ----------
  function showLogin() {
    clearInterval(state.timer);
    $("#app").hidden = true; $("#login").hidden = false; $("#pw").focus();
  }
  $("#login-form").addEventListener("submit", async (e) => {
    e.preventDefault();
    const err = $("#login-error"); err.hidden = true;
    try {
      await api("POST", "/api/login", { password: $("#pw").value });
      $("#pw").value = "";
      start();
    } catch (x) { err.textContent = x.message === "401" ? "Falsches Passwort" : x.message; err.hidden = false; }
  });
  $("#logout").addEventListener("click", async () => { await api("POST", "/api/logout").catch(() => {}); showLogin(); });

  // ---------- reveal keys ----------
  const reveal = $("#reveal");
  reveal.checked = localStorage.getItem("reveal") === "1";
  const applyReveal = () => document.body.classList.toggle("revealed", reveal.checked);
  reveal.addEventListener("change", () => { try { localStorage.setItem("reveal", reveal.checked ? "1" : "0"); } catch {} applyReveal(); });
  applyReveal();

  // ---------- create ----------
  $("#create-form").addEventListener("submit", async (e) => {
    e.preventDefault();
    const inp = $("#create-name");
    try {
      await api("POST", "/api/streams", { name: inp.value });
      inp.value = "";
      await refresh();
      toast("Stream angelegt");
    } catch (x) { if (x.message !== "401") alert(x.message); }
  });

  // ---------- cards ----------
  function urlRows(s) {
    const p = state.config.ports, h = host();
    return [
      ["SRTla", "Moblin · BELABOX · IRL Pro", `srtla://${h}:${p.srtla}?streamid=`, s.publish_key, true],
      ["SRT senden", "Kiloview · OBS · Larix", `srt://${h}:${p.srt_publish}?streamid=`, s.publish_key, true],
      ["Stream-ID senden", "für Geräte mit eigenem Feld", "", s.publish_key, true],
      ["SRT abspielen", "OBS Medienquelle · vMix", `srt://${h}:${p.srt_play}?streamid=`, s.play_key, true],
      ["NOALBS Stats", "Typ „OpenIRL“", `http://${h}:${p.stats}/stats/`, s.play_key, true],
      ["NOALBS Stats (alt)", "Typ „SrtLiveServer“, NOALBS < 2.14", `http://${h}:${p.stats}/stats/`, s.play_key + "?legacy=1", true],
    ];
  }

  function buildCard(s) {
    const node = $("#tpl-stream").content.firstElementChild.cloneNode(true);
    node.dataset.id = s.id;
    node.addEventListener("click", (e) => {
      const b = e.target.closest("button[data-act]");
      if (b) action(b.dataset.act, node.dataset.id);
    });
    $("#streams").appendChild(node);
    const card = { node, urlKey: "" };
    state.cards.set(s.id, card);
    return card;
  }

  function renderUrls(card, s) {
    const key = s.publish_key + s.play_key + host();
    if (card.urlKey === key) return;
    card.urlKey = key;
    const grid = $("[data-urls]", card.node);
    grid.replaceChildren();
    for (const [title, sub, prefix, secret] of urlRows(s)) {
      const row = el("div", "url secret");
      const lbl = el("div", "lbl"); lbl.append(el("b", null, title), document.createTextNode(sub));
      const code = el("code");
      if (prefix) code.append(document.createTextNode(prefix));
      code.append(el("span", "key", secret));
      const btn = el("button", "btn sm", "Kopieren");
      btn.type = "button";
      btn.addEventListener("click", () => copy(prefix + secret));
      row.append(lbl, code, btn);
      grid.append(row);
    }
  }

  function setMetric(card, name, text, cls) {
    const v = $(`[data-m="${name}"]`, card.node);
    v.textContent = text; v.className = "v" + (cls ? " " + cls : "");
  }

  function renderCard(card, s) {
    const n = card.node, live = s.live;
    n.classList.toggle("live", !!live);
    $(".name", n).textContent = s.name;
    $(".badge", n).textContent = live ? "LIVE " + fmtDur((Date.now() - Date.parse(live.since)) / 1000) : "offline";
    const st = live ? live.stats : null;
    setMetric(card, "kbps", st ? fmtKbps(st.kbps) : "–");
    setMetric(card, "rtt", st ? Math.round(st.rtt_ms) + " ms" : "–", st && st.rtt_ms > 500 ? "warn" : "");
    setMetric(card, "retrans", st ? String(st.retrans_pkts) : "–", st && st.retrans_pkts > 50 ? "warn" : "");
    // packets that never arrived can only be counted for SRTla senders
    const miss = s.bonding ? s.bonding.missing_pkts : null;
    if (card.prevMissing == null || !live) card.prevMissing = miss;
    setMetric(card, "missing", miss == null ? "–" : miss.toLocaleString("de-DE"),
      miss != null && miss > (card.prevMissing ?? miss) ? "bad" : (miss > 0 ? "warn" : ""));
    card.prevMissing = miss;
    setMetric(card, "latency", st && st.latency_ms ? st.latency_ms.toLocaleString("de-DE") + " ms" : "–");
    setMetric(card, "players", live ? String(live.players) : "–");

    const box = $("[data-links]", n), list = $("[data-linklist]", n);
    const links = (s.bonding && s.bonding.links) || [];
    box.hidden = links.length === 0;
    if (links.length) {
      $("h3", box).textContent = `Bonding-Verbindungen · ${s.bonding.active_links}/${links.length} aktiv · ${fmtKbps(s.bonding.kbps)} · Laufzeitausgleich ${Math.round(s.bonding.nak_hold_ms)} ms`;
      list.replaceChildren(...links.map((l) => {
        const row = el("div", "link-row" + (l.last_seen_ms > 2000 ? " stale" : ""));
        const bar = el("div", "bar"), fill = el("i");
        fill.style.width = Math.round((l.share || 0) * 100) + "%";
        bar.append(fill);
        const delay = el("span", "num muted", l.delay_ms >= 1 ? "+" + Math.round(l.delay_ms) + " ms" : "schnellste");
        row.append(el("span", "addr", l.addr), bar, el("span", "num", fmtKbps(l.kbps)), el("span", "num muted", Math.round((l.share || 0) * 100) + " %"), delay);
        row.title = `verbunden seit ${new Date(l.connected_at).toLocaleTimeString()} · Laufzeit gegenüber der schnellsten Leitung, Schwankung ±${Math.round(l.jitter_ms)} ms`;
        return row;
      }));
    }
    renderUrls(card, s);
  }

  async function action(act, id) {
    const card = state.cards.get(id);
    const name = card ? $(".name", card.node).textContent : "";
    try {
      if (act === "rename") {
        const nn = prompt("Neuer Name", name);
        if (nn == null || !nn.trim()) return;
        await api("PATCH", `/api/streams/${id}`, { name: nn });
      } else if (act === "kick") {
        await api("POST", `/api/streams/${id}/kick`);
        toast("Verbindung getrennt");
      } else if (act === "regen") {
        if (!confirm(`Neue Keys für „${name}“ erzeugen?\n\nDie alten Links funktionieren danach nicht mehr – Sender und OBS müssen die neuen bekommen.`)) return;
        await api("POST", `/api/streams/${id}/regenerate`);
        toast("Neue Keys erzeugt");
      } else if (act === "delete") {
        if (!confirm(`Stream „${name}“ wirklich löschen?`)) return;
        await api("DELETE", `/api/streams/${id}`);
      }
      await refresh();
    } catch (x) { if (x.message !== "401") alert(x.message); }
  }

  async function refresh() {
    const list = await api("GET", "/api/streams");
    const seen = new Set();
    for (const s of list) {
      seen.add(s.id);
      renderCard(state.cards.get(s.id) || buildCard(s), s);
    }
    for (const [id, c] of state.cards) if (!seen.has(id)) { c.node.remove(); state.cards.delete(id); }
    // keep the order of the list
    for (const s of list) $("#streams").appendChild(state.cards.get(s.id).node);
    const live = list.filter((s) => s.live).length;
    $("#summary").textContent = `${list.length} Stream${list.length === 1 ? "" : "s"} · ${live} live`;
    $("#empty").hidden = list.length > 0;
  }

  async function start() {
    try {
      state.config = await api("GET", "/api/config");
    } catch { return; }
    $("#version").textContent = state.config.version;
    $("#login").hidden = true; $("#app").hidden = false;
    await refresh().catch(() => {});
    clearInterval(state.timer);
    state.timer = setInterval(() => refresh().catch(() => {}), 1000);
  }

  start();
})();
