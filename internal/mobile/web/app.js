"use strict";

const DE = (navigator.language || "de").toLowerCase().startsWith("de");
const t = (de, en) => (DE ? de : en);
const $ = (id) => document.getElementById(id);
const view = $("view"), tabs = $("tabs"), sheet = $("sheet");
document.documentElement.lang = t("de", "en");

// h("div.card", {onclick}, child, …) – text is always set as text, never as HTML.
function h(tag, ...args) {
  const [name, ...cls] = tag.split(".");
  const el = document.createElement(name);
  if (cls.length) el.className = cls.join(" ");
  if (args[0] && args[0].constructor === Object) {
    for (const [k, v] of Object.entries(args.shift())) {
      if (k.startsWith("on")) el.addEventListener(k.slice(2), v);
      else if (v === true) el.setAttribute(k, "");
      else if (v !== false && v != null) el.setAttribute(k, v);
    }
  }
  el.append(...args.flat(Infinity).filter((c) => c != null && c !== false));
  return el;
}

const PATHS = {
  home: "M3 11.5 12 4l9 7.5M5.5 10v9.5h13V10",
  apps: "M4 4h7v7H4zM13 4h7v7h-7zM4 13h7v7H4zM13 13h7v7h-7z",
  nodes: "M4 5h16v5H4zM4 14h16v5H4zM7.5 7.5h.01M7.5 16.5h.01",
  pve: "M12 3l8 4.5v9L12 21l-8-4.5v-9zM12 12l8-4.5M12 12v9M12 12L4 7.5",
  more: "M5 12h.01M12 12h.01M19 12h.01",
  check: "M5 12.5l4.5 4.5L19 7.5",
  bang: "M12 6v7M12 17.5h.01",
  close: "M6 6l12 12M18 6L6 18",
};
function icon(name) {
  const svg = document.createElementNS("http://www.w3.org/2000/svg", "svg");
  svg.setAttribute("viewBox", "0 0 24 24");
  svg.setAttribute("aria-hidden", "true");
  const p = document.createElementNS("http://www.w3.org/2000/svg", "path");
  p.setAttribute("d", PATHS[name]);
  svg.append(p);
  return svg;
}

// ── server ───────────────────────────────────────────────────────────────────

class ApiError extends Error {
  constructor(status, msg) { super(msg); this.status = status; }
}

async function api(path, body) {
  const opts = { redirect: "manual", credentials: "same-origin" };
  if (body !== undefined) Object.assign(opts, { method: "POST", headers: { "Content-Type": "application/json", "X-Proxkube": "1" }, body: JSON.stringify(body) });
  const res = await fetch("/api/" + path, opts);
  // a login page in front of the app (Authentik) wants to be shown
  if (res.type === "opaqueredirect") { location.reload(); throw new ApiError(0, "redirect"); }
  if (res.ok) return res;
  const err = await res.json().catch(() => ({}));
  if (res.status === 401 && path !== "login") showLogin();
  throw new ApiError(res.status, err.error || String(res.status));
}

let S = null; // last state
let offline = false;
let tab = "home";
let query = "";

async function refresh() {
  try {
    S = await (await api("state")).json();
    offline = false;
    try { localStorage.setItem("state", JSON.stringify(S)); } catch { /* storage full: no offline copy */ }
  } catch (e) {
    if (e.status === 401 || e.status === 0) return;
    offline = true;
    if (!S) { try { S = JSON.parse(localStorage.getItem("state")); } catch { /* none */ } }
  }
  render();
}

// ── formatting ───────────────────────────────────────────────────────────────

const nf = (n, d = 0) => n.toLocaleString(DE ? "de-DE" : "en-US", { maximumFractionDigits: d });
function bytes(b) {
  const g = b / 2 ** 30;
  if (g >= 1000) return nf(g / 1024, 1) + " TB";
  return g >= 1 ? nf(g, g < 10 ? 1 : 0) + " GB" : nf(b / 2 ** 20) + " MB";
}
const pct = (a, b) => (b > 0 ? Math.round((a / b) * 100) : 0);
const level = (p, warn = 80, err = 92) => (p >= err ? "err" : p >= warn ? "warn" : "");
const isDate = (s) => s && !s.startsWith("0001");
function ago(s) {
  const min = Math.max(0, Math.round((Date.now() - new Date(s)) / 60000));
  if (min < 1) return t("gerade eben", "just now");
  if (min < 60) return t(`vor ${min} Min.`, `${min} min ago`);
  if (min < 48 * 60) return t(`vor ${Math.round(min / 60)} Std.`, `${Math.round(min / 60)} h ago`);
  return t(`vor ${Math.round(min / 1440)} Tagen`, `${Math.round(min / 1440)} days ago`);
}
function uptime(sec) {
  const d = Math.floor(sec / 86400);
  return d > 0 ? t(d === 1 ? "1 Tag" : `${d} Tagen`, d === 1 ? "1 day" : `${d} days`) : t(`${Math.floor(sec / 3600)} Std.`, `${Math.floor(sec / 3600)} h`);
}

// ── building blocks ──────────────────────────────────────────────────────────

const meter = (p) => { const i = h("i." + (level(p) || "x")); i.style.width = Math.min(100, p) + "%"; return h("div.meter", i); };
const section = (title, rows) => (rows.length ? [h("h2", title), h("div.card", rows)] : []);
function row({ dot, title, sub, value, onclick, href }) {
  const inner = [
    dot && h("span.dot." + dot),
    h("div.main", h("div.t", title), sub && h("div.s", sub)),
    value && h("span.v", value),
    (onclick || href) && h("span.chev", "›"),
  ];
  if (href) return h("a.row", { href, target: "_blank", rel: "noopener" }, inner);
  return onclick ? h("button.row", { onclick }, inner) : h("div.row", inner);
}
const usage = (label, p, text) => h("div", `${label} ${text || nf(p) + " %"}`, meter(p));
const appLevel = (a) => (a.ready >= a.want ? "ok" : a.ready === 0 ? "err" : "warn");

// ── pages ────────────────────────────────────────────────────────────────────

const pages = {
  home() {
    const bad = S.problems.some((p) => p.critical), n = S.problems.length;
    const cls = bad ? "err" : n ? "warn" : "ok";
    const sum = (list, k) => list.reduce((a, x) => a + Math.max(0, x[k]), 0);
    const metrics = S.nodes.some((x) => x.cpu >= 0);
    const cpu = pct(sum(S.nodes, "cpu"), sum(S.nodes, "maxCpu")), mem = pct(sum(S.nodes, "mem"), sum(S.nodes, "maxMem"));
    const running = S.apps.filter((a) => a.ready >= a.want).length;
    return [
      h("h1", S.cluster || "proxkube"),
      h("div.card.status",
        h("div.big." + cls, icon(n ? "bang" : "check")),
        h("div", h("b", n ? t(n === 1 ? "1 Problem" : `${n} Probleme`, n === 1 ? "1 problem" : `${n} problems`) : t("Alles läuft", "All good")),
          h("div.sub", t("Stand: ", "Updated ") + ago(S.time)))),
      section(t("Probleme", "Problems"), S.problems.map((p) => row({ dot: p.critical ? "err" : "warn", title: t(p.de, p.en) }))),
      h("div.tiles",
        tile("Nodes", S.nodes.filter((x) => x.ready).length, S.nodes.length),
        tile("Apps", running, S.apps.length),
        metrics && tile("CPU", cpu + " %", null, cpu),
        metrics && tile("RAM", mem + " %", null, mem)),
      section(t("Öffnen", "Open"), links(S.links)),
      section(t("Letzte Warnungen", "Recent warnings"), S.events.slice(0, 6).map((e) =>
        row({ title: e.reason, sub: `${e.object} · ${ago(e.time)}`, onclick: () => openSheet(e.reason, `${e.ns} · ${e.object}`, h("div.note", e.text)) }))),
    ];
  },

  apps() {
    const list = h("div");
    const fill = () => {
      const q = query.trim().toLowerCase();
      const apps = S.apps.filter((a) => !q || (a.ns + "/" + a.name).toLowerCase().includes(q));
      const broken = apps.filter((a) => appLevel(a) !== "ok");
      list.replaceChildren(...[
        section(t("Nicht bereit", "Not ready"), broken.map(appRow)),
        section(broken.length ? t("Laufen", "Running") : t("Alle laufen", "All running"), apps.filter((a) => !broken.includes(a)).map(appRow)),
        !apps.length && h("div.note", t("Nichts gefunden.", "Nothing found.")),
      ].flat(Infinity).filter(Boolean));
    };
    const search = h("input", { type: "search", placeholder: t("Suchen", "Search"), "aria-label": t("Apps suchen", "Search apps"), oninput: (e) => { query = e.target.value; fill(); } });
    search.value = query;
    fill();
    return [h("h1", "Apps"), search, list];
  },

  nodes() {
    return [
      h("h1", "Nodes"), h("div.sub", "Kubernetes " + S.k8s),
      [["control-plane", "Control-Plane"], ["worker", "Worker"]].map(([role, label]) => section(label, S.nodes.filter((n) => n.role === role).map((n) =>
        h("div.row", h("span.dot." + (!n.ready ? "err" : n.warn.length || n.cordon ? "warn" : "ok")), h("div.main",
          h("div.t", n.name),
          h("div.s", [n.ip, `${n.pods} Pods`, n.cordon && t("gesperrt", "cordoned"), !n.ready && t("ausgefallen", "down"), ...n.warn].filter(Boolean).join(" · ")),
          n.cpu >= 0 && h("div.meters", usage("CPU", pct(n.cpu, n.maxCpu)), usage("RAM", pct(n.mem, n.maxMem), `${bytes(n.mem)} / ${bytes(n.maxMem)}`))))))),
      S.errors.metrics && h("div.note", t("Auslastung fehlt: Das Add-on metrics-server ist nicht installiert.", "No usage data: the metrics-server add-on is not installed.")),
      section("Volumes", S.volumes.map((v) => row({ dot: v.phase === "Bound" ? "ok" : v.phase === "Lost" ? "err" : "warn", title: v.name, sub: `${v.ns} · ${v.class || "–"}`, value: bytes(v.size) }))),
    ].filter(Boolean);
  },

  pve() {
    const p = S.pve;
    if (!p) return [h("h1", "Proxmox"), h("div.note", S.errors.pve ? t("Proxmox ist nicht erreichbar: ", "Proxmox cannot be reached: ") + S.errors.pve
      : t("Kein Zugang eingerichtet. Installiere das Add-on „mobile“ mit proxkube neu.", "No access configured. Reinstall the “mobile” add-on with proxkube."))];
    return [
      h("h1", "Proxmox"),
      section("Hosts", p.hosts.map((x) =>
        h("div.row", h("span.dot." + (x.online ? "ok" : "err")), h("div.main",
          h("div.t", x.name), h("div.s", x.online ? t("Läuft seit ", "Up ") + uptime(x.uptime) : t("ausgefallen", "down")),
          x.online && h("div.meters", usage("CPU", Math.round(x.cpu * 100)), usage("RAM", pct(x.mem, x.maxMem), `${bytes(x.mem)} / ${bytes(x.maxMem)}`)))))),
      section(t("VMs und Container", "VMs and containers"), p.guests.map((g) => row({
        dot: g.running ? "ok" : "x", title: g.name, sub: `${g.id} · ${g.host} · ` + (g.running ? `CPU ${nf(g.cpu * 100)} %` : t("aus", "off")),
        value: g.running ? bytes(g.mem) : "", onclick: () => guestSheet(g) }))),
      section(t("Speicher", "Storage"), p.storages.map((s) => h("div.row", h("div.main", h("div.t", s.name + (s.host ? ` (${s.host})` : "")),
        h("div.s", `${bytes(s.used)} / ${bytes(s.max)}`), meter(pct(s.used, s.max)))))),
    ];
  },

  more() {
    const days = (d) => Math.floor((new Date(d) - Date.now()) / 864e5);
    return [
      h("h1", t("Mehr", "More")),
      pushCard(),
      section("Updates", S.updates.map((u) => row({ title: u.addon, sub: t("Aktualisieren mit: ", "Update with: ") + `proxkube addon upgrade ${u.addon}`, value: `${u.installed} → ${u.latest}` }))),
      section(t("Zertifikate", "Certificates"), S.certs.map((c) => { const d = isDate(c.expires) ? days(c.expires) : null;
        return row({ dot: d === null || !c.ready || d < 14 ? "warn" : "ok", title: c.name, value: d === null ? "–" : t(`${d} Tage`, `${d} days`) }); })),
      section("Backups", S.backups.length ? S.backups.map((b) => row({ dot: b.phase === "Completed" ? "ok" : b.phase.includes("Failed") ? "err" : "warn", title: b.name, value: ago(b.time) }))
        : [row({ title: t("Keine Velero-Backups", "No Velero backups") })]),
      h("h2", t("Dieses Gerät", "This device")),
      h("div.card", row({ title: "proxkube Mobile", value: S.version }), h("button.row", { onclick: logout }, h("span.err", t("Abmelden", "Log out")))),
    ];
  },
};

function tile(label, n, of, p) {
  return h("div.tile", h("div.l", label), h("div.n", String(n), of != null && h("small", " / " + of)), p != null && meter(p));
}
function links(list) {
  return list.map((l) => { const host = l.url.replace("https://", ""); return row({ title: host.split(".")[0], sub: host, href: l.url }); });
}
const appRow = (a) => row({
  dot: appLevel(a), title: a.name, sub: [a.ns !== a.name && a.ns, a.reason].filter(Boolean).join(" · "), value: `${a.ready}/${a.want}`, onclick: () => appSheet(a),
});

// ── sheets ───────────────────────────────────────────────────────────────────

let returnFocus = null;
function openSheet(title, sub, ...content) {
  if (sheet.hidden) returnFocus = document.activeElement;
  const close = h("button", { onclick: closeSheet, "aria-label": t("Schließen", "Close") }, icon("close"));
  sheet.replaceChildren(h("div.panel", { role: "dialog", "aria-modal": "true", "aria-label": title }, h("header", h("div", h("b", title), sub && h("div.sub", sub)), close), content));
  sheet.hidden = false;
  document.body.style.overflow = "hidden";
  close.focus({ preventScroll: true });
}
function closeSheet() {
  sheet.hidden = true;
  sheet.replaceChildren();
  document.body.style.overflow = "";
  if (returnFocus && returnFocus.isConnected) returnFocus.focus({ preventScroll: true });
  if (S) render();
}
sheet.addEventListener("click", (e) => { if (e.target === sheet) closeSheet(); });
document.addEventListener("keydown", (e) => { if (e.key === "Escape" && !sheet.hidden) closeSheet(); });

function appSheet(a) {
  const own = S.links.filter((l) => l.ns === a.ns);
  openSheet(a.name, `${a.ns} · ${a.kind}`,
    h("div.card", row({ dot: appLevel(a), title: a.ready >= a.want ? t("Läuft", "Running") : a.reason || t("Nicht bereit", "Not ready"), value: `${a.ready}/${a.want}` }),
      row({ title: "Image", sub: a.image })),
    section(t("Öffnen", "Open"), links(own)),
    section("Pods – " + t("tippen für Logs", "tap for logs"), a.pods.map((p) => row({
      dot: p.ready ? "ok" : "warn", title: p.name, sub: [p.status, p.node, p.restarts > 0 && t(`${p.restarts} Neustarts`, `${p.restarts} restarts`)].filter(Boolean).join(" · "),
      onclick: () => logSheet(a, p, p.containers[0]) }))),
    S.actions && a.pods.length > 0 && action(t("Neu starten", "Restart"),
      a.want > 1 ? t(`${a.name} neu starten? Die Pods werden nacheinander ersetzt.`, `Restart ${a.name}? Its pods are replaced one after the other.`)
        : t(`${a.name} neu starten? Die App ist währenddessen kurz nicht erreichbar.`, `Restart ${a.name}? It is unavailable for a moment.`),
      async () => { await api("restart", { ns: a.ns, kind: a.kind, name: a.name }); return t("Neustart läuft.", "Restarting."); }));
}

async function logSheet(a, p, container, previous = false) {
  const out = h("pre", t("Lädt …", "Loading …"));
  openSheet(p.name, container,
    p.containers.length > 1 && section("Container", p.containers.map((c) => row({ dot: c === container ? "ok" : "x", title: c, onclick: () => logSheet(a, p, c) }))),
    p.restarts > 0 && h("button.btn.plain", { onclick: () => logSheet(a, p, container, !previous) }, previous ? t("Aktuelle Logs", "Current logs") : t("Logs vor dem letzten Neustart", "Logs before the last restart")),
    h("h2", t("Letzte Zeilen", "Last lines")), out,
    h("button.btn.plain", { onclick: () => appSheet(a) }, t("Zurück", "Back")));
  try {
    const q = new URLSearchParams({ ns: a.ns, pod: p.name, container, previous: previous ? "1" : "" });
    out.textContent = (await (await api("logs?" + q)).text()) || t("Keine Ausgabe.", "No output.");
  } catch (e) { out.textContent = e.message; }
}

async function guestSheet(g) {
  const snaps = h("div");
  openSheet(g.name, `${g.type === "lxc" ? "Container" : "VM"} ${g.id} · ${g.host}`,
    h("div.card", row({ dot: g.running ? "ok" : "x", title: g.running ? t("Läuft seit ", "Up ") + uptime(g.uptime) : t("Ausgeschaltet", "Off") }),
      g.running && h("div.row", h("div.main", h("div.meters", usage("CPU", Math.round(g.cpu * 100), `${nf(g.cpu * 100)} % · ${g.cpus} vCPU`), usage("RAM", pct(g.mem, g.maxMem), `${bytes(g.mem)} / ${bytes(g.maxMem)}`))))),
    snaps,
    S.actions && g.snapshot && action(t("Snapshot anlegen", "Create snapshot"), t(`Snapshot von ${g.name} anlegen? Er belegt Speicher, bis du ihn in Proxmox löschst.`, `Create a snapshot of ${g.name}? It uses storage until you delete it in Proxmox.`),
      async () => { await api("snapshot", { id: g.id }); load(); return t("Snapshot angelegt.", "Snapshot created."); }));
  async function load() {
    try {
      const list = await (await api("snapshots?id=" + g.id)).json();
      snaps.replaceChildren(...section("Snapshots", list.length ? list.map((s) => row({ title: s.name, sub: s.desc, value: ago(s.time * 1000) })) : [row({ title: t("Keine", "None") })]));
    } catch { /* the token may not list them */ }
  }
  if (g.type === "qemu") load();
}

// action is a button that asks before it runs.
function action(label, question, run) {
  const box = h("div");
  const start = h("button.btn", { onclick: ask }, label);
  function ask() {
    const yes = h("button.btn", { onclick: go }, label);
    const no = h("button.btn.plain", { onclick: () => box.replaceChildren(start) }, t("Abbrechen", "Cancel"));
    box.replaceChildren(h("div.note", question), yes, no);
    no.scrollIntoView({ block: "end" });
    async function go() {
      yes.disabled = no.disabled = true;
      try { box.replaceChildren(h("div.note", { role: "status" }, await run())); } catch (e) {
        box.replaceChildren(h("div.note.bad", { role: "alert" }, t("Fehlgeschlagen: ", "Failed: ") + e.message), start);
      }
      setTimeout(refresh, 4000);
    }
  }
  box.append(start);
  return box;
}

// ── notifications ────────────────────────────────────────────────────────────

let pushSub; // undefined = unknown yet, null = off
const standalone = navigator.standalone || matchMedia("(display-mode: standalone)").matches;

function pushCard() {
  const title = h("h2", t("Mitteilungen", "Notifications"));
  if (!("serviceWorker" in navigator) || !("PushManager" in window)) {
    return [title, h("div.note", standalone ? t("Dieses Gerät unterstützt keine Mitteilungen (iOS ab 16.4).", "This device does not support notifications (needs iOS 16.4).")
      : t("Mitteilungen gibt es in der installierten App: in Safari auf Teilen tippen, dann „Zum Home-Bildschirm“.", "Notifications need the installed app: tap Share in Safari, then “Add to Home Screen”."))];
  }
  const msg = h("div");
  const guard = (fn) => async (e) => {
    e.target.disabled = true;
    try { await fn(); } catch (err) { msg.replaceChildren(h("div.note.bad", { role: "alert" }, err.message)); }
    e.target.disabled = false;
  };
  const test = guard(async () => { await api("push/test", {}); msg.replaceChildren(h("div.note", t("Gesendet.", "Sent."))); });
  return [title, h("div.card",
    row({ dot: pushSub ? "ok" : "x", title: pushSub ? t("Eingeschaltet", "On") : t("Ausgeschaltet", "Off"), sub: t("Bei Ausfällen und wenn sie behoben sind", "When something fails and when it is solved") })),
  pushSub ? [h("button.btn.plain", { onclick: test }, t("Testen", "Send a test")), h("button.btn.plain", { onclick: guard(disablePush) }, t("Ausschalten", "Turn off"))]
    : h("button.btn", { onclick: guard(enablePush) }, t("Einschalten", "Turn on")), msg];
}
async function enablePush() {
  if ((await Notification.requestPermission()) !== "granted") throw new Error(t("In den iOS-Einstellungen unter Mitteilungen erlauben.", "Allow notifications in the iOS settings."));
  const reg = await navigator.serviceWorker.ready;
  const { key } = await (await api("push")).json();
  const raw = Uint8Array.from(atob(key.replace(/-/g, "+").replace(/_/g, "/")), (c) => c.charCodeAt(0));
  const old = await reg.pushManager.getSubscription();
  if (old) await old.unsubscribe();
  const sub = await reg.pushManager.subscribe({ userVisibleOnly: true, applicationServerKey: raw });
  await api("push/subscribe", { ...sub.toJSON(), lang: t("de", "en") });
  pushSub = sub;
  render();
}
async function disablePush() {
  await api("push/unsubscribe", { endpoint: pushSub.endpoint });
  await pushSub.unsubscribe();
  pushSub = null;
  render();
}

// ── login ────────────────────────────────────────────────────────────────────

function showLogin() {
  S = null;
  localStorage.removeItem("state");
  tabs.hidden = true;
  if (!sheet.hidden) closeSheet();
  if (view.querySelector("form")) return;
  const input = h("input", { "aria-label": t("Zugangscode", "Access code"), placeholder: "XXXX-XXXX-XXXX-XXXX", autocomplete: "current-password", autocapitalize: "characters", autocorrect: "off", spellcheck: "false", required: true });
  const err = h("div");
  const btn = h("button.btn", t("Anmelden", "Log in"));
  view.replaceChildren(h("form.login", { onsubmit: async (e) => {
    e.preventDefault();
    btn.disabled = true;
    try { await api("login", { code: input.value }); await refresh(); } catch (x) {
      err.replaceChildren(h("div.note.bad", { role: "alert" }, x.status === 429 ? t("Zu viele Versuche. Bitte in 10 Minuten noch einmal.", "Too many attempts. Try again in 10 minutes.")
        : x.status === 401 ? t("Der Code stimmt nicht.", "Wrong code.") : t("Keine Verbindung.", "No connection.")));
    }
    btn.disabled = false;
  } }, h("img", { src: "/icon-192.png", alt: "" }), h("h1", "proxkube"),
  h("div.sub", t("Den Zugangscode zeigt „proxkube mobile“ oder die Desktop-App unter Zugänge.", "Find the access code with “proxkube mobile” or in the desktop app under Access.")), input, btn, err));
}
async function logout() {
  try { if (pushSub) await disablePush(); } catch { /* offline: the server drops it later */ }
  try { await api("logout", {}); } catch { /* cookie expires on its own */ }
  showLogin();
}

// ── frame ────────────────────────────────────────────────────────────────────

const TABS = [["home", t("Übersicht", "Overview")], ["apps", "Apps"], ["nodes", "Nodes"], ["pve", "Proxmox"], ["more", t("Mehr", "More")]];
tabs.append(...TABS.map(([id, label]) => h("button", { "data-tab": id, onclick: () => { tab = id; render(); scrollTo(0, 0); } }, icon(id), label)));

function render() {
  if (!S) {
    view.replaceChildren(h("div.login", h("h1", "proxkube"), h("div.note", offline ? t("Keine Verbindung zum Cluster. Ist Tailscale eingeschaltet?", "No connection to the cluster. Is Tailscale on?") : t("Lädt …", "Loading …"))));
    return;
  }
  if (!sheet.hidden) return; // keep the open sheet and its page as they are
  if (document.activeElement && document.activeElement.type === "search") return; // do not close the keyboard
  tabs.hidden = false;
  for (const b of tabs.children) b.dataset.tab === tab ? b.setAttribute("aria-current", "page") : b.removeAttribute("aria-current");
  const y = scrollY;
  const old = (offline || S.stale) && h("div.note.bad", { role: "status" }, offline ? t("Keine Verbindung – Stand ", "No connection – state from ") + ago(S.time) : t("Der Cluster antwortet nicht – Stand ", "The cluster does not answer – state from ") + ago(S.time));
  view.replaceChildren(...[pages[tab]()].flat(Infinity).filter(Boolean));
  if (old) view.firstChild.after(old);
  scrollTo(0, y);
}

if ("serviceWorker" in navigator) {
  navigator.serviceWorker.register("/sw.js").catch(() => {});
  navigator.serviceWorker.ready.then((r) => r.pushManager && r.pushManager.getSubscription()).then((s) => { pushSub = s || null; if (S && tab === "more") render(); });
}
document.addEventListener("visibilitychange", () => { if (!document.hidden && !view.querySelector("form")) refresh(); });
setInterval(() => { if (!document.hidden && !view.querySelector("form")) refresh(); }, 15000);
render();
refresh();
