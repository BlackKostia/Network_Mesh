"use strict";
let moving = "", state = null, host = {}, lastJSON = "", page = "home", selected = "", bridgeView = "list", lost = false, noToken = false, closed = false;


const $ = (id) => document.getElementById(id);
const t = (key, ...args) => {
  const s = STRINGS[(own || state)?.settings.language || browserLanguage()]?.[key] ?? STRINGS.en[key] ?? key;
  return s.replace(/\{(\d)\}/g, (_, i) => args[i]);
};

// region is how dates and times are written: as in the user's country, if the
// system has the language of the program too.
const region = () => navigator.languages.find((l) => l.toLowerCase().split("-")[0] === state.settings.language) || state.settings.language;

// h builds an element. Text always goes in as text, never as HTML, because
// device and network names come from other people.
function h(tag, props, ...kids) {
  const e = document.createElement(tag);
  for (const [k, v] of Object.entries(props || {})) {
    if (v == null || v === false) continue;
    if (k.startsWith("on")) e.addEventListener(k.slice(2), v);
    else if (k === "color") e.style.setProperty("--c", v);
    else if (k in e && k !== "list") e[k] = v;
    else e.setAttribute(k, v);
  }
  e.append(...kids.flat(9).filter((c) => c != null && c !== false && c !== ""));
  return e;
}

// In a browser the address brings a token after #. It stays with this page: other
// local ports cannot read it. The window of the program needs none.
const token = (() => {
  const m = /^#token=([\w-]+)$/.exec(location.hash);
  try {
    if (m) localStorage.setItem("token", m[1]);
    return m ? m[1] : localStorage.getItem("token");
  } catch { return m && m[1]; }
})();
addEventListener("hashchange", () => location.reload()); // a newer address in the same tab
if (location.hash) history.replaceState(null, "", location.pathname);
const ask = (url, options) => fetch(url, { ...options, headers: { ...options?.headers, ...token && { "Network-Mesh-Token": token } } });

async function api(path, body) {
  const r = await ask(apiPath(path), body === undefined ? {} : {
    method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body),
  });
  const data = await r.json().catch(() => { throw new Error(t("lost")); });
  if (!r.ok) throw Object.assign(new Error(data.code && t("e_" + data.code, data.detail) !== "e_" + data.code ? t("e_" + data.code, data.detail) : data.error), { code: data.code, detail: data.detail });
  return data;
}

async function act(path, body, done) {
  try {
    await api(path, body);
    if (done) toast(done);
  } catch (e) { toast(e.message); }
  await refresh(true);
}

// permit has the administrator set up what bridges and other programs need. The
// system shows its own password prompt.
let asking = false;
async function permit(force) {
  if (asking) return;
  asking = true;
  render();
  try { await api("host/permit", { force: force === true }); }
  catch (e) { toast(e.message); }
  asking = false;
  await refresh(true);
}

// saveBridge asks for the password only if this bridge cannot work without it.
async function saveBridge(b) {
  const { id } = await api("bridge/save", b);
  await refresh(true);
  if (host.window && state.bridges.find((x) => x.id === id)?.state === "permit") permit();
}

const toastBox = $("toast");
let toastTimer;
function toast(text) {
  // An open dialog covers everything outside it.
  (document.querySelector("dialog[open]") || document.body).append(toastBox);
  toastBox.textContent = text;
  toastBox.classList.add("show");
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => toastBox.classList.remove("show"), Math.min(12000, Math.max(3000, text.length * 70)));
}

async function copy(text) {
  try { await navigator.clipboard.writeText(text); }
  catch {
    const a = h("textarea", { value: text });
    (document.querySelector("dialog[open]") || document.body).append(a);
    a.select();
    document.execCommand("copy");
    a.remove();
  }
  toast(t("copied", text.length > 80 ? text.slice(0, 80).trim() + "…" : text));
}

async function openURL(url) {
  // A browser blocks windows opened after waiting, so open one right away
  // when the UI is itself in a browser.
  if (!host.window) window.open(url, "_blank", "noopener");
  else await act("open", { url });
}

// busy says that a redraw now would swallow a click, a half-typed port number
// or an open list.
let pointerDown = false;
addEventListener("pointerdown", () => { pointerDown = true; }, true);
for (const e of ["pointerup", "pointercancel", "blur"]) addEventListener(e, () => setTimeout(() => { pointerDown = false; }), true);
// Marked text would lose its marking, but the page must not stay old for long.
let marked = 0;
addEventListener("selectionchange", () => { marked = Date.now(); });
const marking = () => { const s = getSelection(); return !s.isCollapsed && $("main").contains(s.anchorNode) && Date.now() - marked < 20000; };
const typing = (e) => $("main").contains(e) && (e.matches("select") || e.matches("input[type=number]") && e.value !== e.dataset.was);
const busy = () => pointerDown || marking() || typing(document.activeElement);

let asked = 0; // counts the questions, so that a late answer does not undo a newer one

async function refresh(force) {
  if (closed || document.hidden && state && !force) return; // nobody looks
  let text, next, around;
  const mine = ++asked;
  try {
    if (far) next = { sites: [], forwards: [], modes: [], reserves: [], conflicts: [], ...await api("state"), invites: [], programs: [], computers: own.computers };
    else {
      const r = await ask("/api/state");
      noToken = r.status === 401;
      if (!r.ok) throw new Error(r.status);
      next = await r.json();
    }
    text = JSON.stringify(next);
    around = far ? {} : await api("host");
    text += JSON.stringify(around);
    if (page === "stats") {
      host = around;
      await loadStats();
      text += JSON.stringify(stats);
    }
  } catch (e) {
    if (mine !== asked) return;
    // One lost answer is no reason to take the page away.
    if (far && (++farMisses > 1 || !state) && farProblem !== e.message) { farProblem = e.message; state = null; lastJSON = ""; render(); }
    if (!far && !lost && !moving) { lost = true; render(); }
    return;
  }
  if (mine !== asked) return;
  farProblem = "";
  farMisses = 0;
  if (far) next.settings = own.settings;
  else own = next;
  if (!force && (busy() || text === lastJSON && !lost)) return;
  lost = false;
  lastJSON = text;
  host = around;
  state = next;
  render();
  shareLive?.();
}

const netOf = (id) => state.profiles.find((p) => p.id === id);
const PILL = { on: "ok", login: "warn", approval: "warn", permit: "warn", noroute: "warn", error: "bad" };
const pill = (st, prefix) => h("span", { className: "pill " + (PILL[st] || "") }, t(prefix + st));
// The color of a dot always means the state, here and on the map: green works,
// yellow waits, red is broken, an empty ring is off.
const LOOK = { on: "on", off: "off", stopping: "off", error: "error" };
const look = (st) => LOOK[st] || "wait";
const dot = (st) => h("span", { className: "dot " + look(st) });
const status = (st, ...text) => h("span", { className: "status small " + look(st) }, ...text);
const sysKind = (name) => [
  [/^tailscale/i, "Tailscale"], [/^(wg|wireguard)/i, "WireGuard"], [/^zt/i, "ZeroTier"], [/^wt\d/i, "NetBird"], [/^(tun|tap|ppp|openvpn|utun)/i, "VPN"],
  [/^(docker|br-)/i, "Docker"], [/^(virbr|vmnet|vboxnet|vEthernet|bridge\d)/i, t("sys_vm")], [/^wl/i, "Wi-Fi"], [/^(en|eth)[a-z]*\d/i, "Ethernet"],
].find(([re]) => re.test(name))?.[1];
const bytes = (n) => {
  const u = ["B", "KB", "MB", "GB", "TB"];
  let i = 0;
  while (n >= 1000 && i < 4) { n /= 1000; i++; }
  return (i ? n.toFixed(1) : n) + " " + u[i];
};

// The menu goes from what there is, over how to use it, to the rest.
const MENU = ["home", null, "networks", "devices", "house", null, "access", "bridges", null, "stats", "check", "settings", "help"];
const ICONS = {
  wifi: "M4 10a12 12 0 0 1 16 0M7 13.5a7.5 7.5 0 0 1 10 0M10 17a3 3 0 0 1 4 0M12 20h.01",
  home: "M4 11l8-7 8 7v8a1 1 0 0 1-1 1h-5v-6h-4v6H5a1 1 0 0 1-1-1z",
  networks: "M12 4a2 2 0 1 0 0 4 2 2 0 0 0 0-4zM5 16a2 2 0 1 0 0 4 2 2 0 0 0 0-4zM19 16a2 2 0 1 0 0 4 2 2 0 0 0 0-4zM11 8l-5 8M13 8l5 8M7 18h10",
  devices: "M4 5h16v10H4zM9 19h6M12 15v4",
  access: "M4 12h11M11 8l4 4-4 4M14 4h5v16h-5",
  bridges: "M3 18h18M6 18V7M18 18V7M6 8c3 6 9 6 12 0M2 12l4-4M22 12l-4-4",
  auto: "M20 12a8 8 0 1 1-2.6-5.9M20 3v4.5h-4.5M12 8v4.2l2.8 1.8",
  stats: "M4 4v16h16M8 16v-5M12.5 16V7M17 16v-8",
  check: "M3 12h4l3-7 4 14 3-7h4",
  settings: "M4 7h9M19 7h1M4 17h1M11 17h9M16 4.5v5M8 14.5v5",
  globe: "M12 3a9 9 0 1 0 0 18 9 9 0 0 0 0-18zM3 12h18M12 3c3 3 3.5 6 3.5 9s-.5 6-3.5 9c-3-3-3.5-6-3.5-9s.5-6 3.5-9",
  k_router: "M4 14h16v5H4zM8 16.5h.1M12 16.5h.1M12 14v-3M8.5 8.5a5 5 0 0 1 7 0M6 6a8.5 8.5 0 0 1 12 0",
  k_phone: "M8 3h8a1 1 0 0 1 1 1v16a1 1 0 0 1-1 1H8a1 1 0 0 1-1-1V4a1 1 0 0 1 1-1zM11 18h2",
  k_tablet: "M5 3h14a1 1 0 0 1 1 1v16a1 1 0 0 1-1 1H5a1 1 0 0 1-1-1V4a1 1 0 0 1 1-1zM11 18h2",
  k_computer: "M5 5h14v10H5zM2.5 19h19",
  k_printer: "M7 9V4h10v5M7 17H4V9h16v8h-3M7 14h10v6H7z",
  k_camera: "M3 6h12v7H3zM15 9l5-2v5l-5-1M8 13v3M4 20h8l-4-4z",
  k_tv: "M3 5h18v12H3zM8 20h8",
  k_audio: "M7 3h10v18H7zM12 11a3 3 0 1 0 0 6 3 3 0 0 0 0-6zM12 7h.1",
  k_storage: "M4 4h16v7H4zM4 13h16v7H4zM7.5 7.5h.1M7.5 16.5h.1",
  k_console: "M7 8h10a4 4 0 0 1 4 4v2a3 3 0 0 1-5.5 1.5h-7A3 3 0 0 1 3 14v-2a4 4 0 0 1 4-4zM8 10.5v3M6.5 12h3M16 11.5h.1",
  k_home: "M9 18h6M10 21h4M12 3a6 6 0 0 0-3.5 10.9V15h7v-1.1A6 6 0 0 0 12 3z",
  k_device: "M5 5h14v14H5zM12 15.5v.1M10.2 10a1.9 1.9 0 1 1 2.6 1.8c-.5.2-.8.6-.8 1.2",
  house: "M4 14h16v5H4zM8 16.5h.1M12 16.5h.1M12 14v-3M8.5 8.5a5 5 0 0 1 7 0M6 6a8.5 8.5 0 0 1 12 0",
  help: "M12 3a9 9 0 1 0 0 18 9 9 0 0 0 0-18zM9.6 9.2a2.5 2.5 0 1 1 3.4 2.3c-.7.4-1 .9-1 1.7M12 16.5v.1",
};
function icon(name) {
  const make = (tag, props) => {
    const e = document.createElementNS("http://www.w3.org/2000/svg", tag);
    for (const [k, v] of Object.entries(props)) e.setAttribute(k, v);
    return e;
  };
  const svg = make("svg", { viewBox: "0 0 24 24", class: "icon", "aria-hidden": "true" });
  svg.append(make("path", { d: ICONS[name] }));
  return svg;
}
function go(p, then) {
  if (far && !FAR_PAGES.includes(p)) showComputer("");
  if (p !== page) query = ""; // the search of the other list
  page = p;
  if (p === "help" && then === undefined) helpTopic = "";
  then?.();
  render();
  if (p === "stats") refresh(true);
}
// about opens the help topic that belongs to what is on the screen.
const about = (topic) => h("button", { className: "about", title: t("help"), "aria-label": t("help"), onclick: () => go("help", () => { helpTopic = topic; helpQuery = ""; }) }, "?");
const title = (key, text, topic, ...buttons) => h("div", { className: "head" },
  h("div", { className: "grow" }, h("div", { className: "row" }, h("h1", {}, t(key)), topic && about(topic)), text && h("p", { className: "dim" }, text)), buttons);

function render() {
  $("nav").classList.toggle("wait", !state);
  if (!state) {
    if (noToken) return $("main").replaceChildren(h("div", { className: "page" }, empty("Netmost", t("e_no_token"))));
    $("main").replaceChildren(...(far ? [farNote(), h("div", { className: "page" }, farWait())] : [h("div", { className: "page" }, empty(t("starting"), t("starting_t")))]));
    return;
  }
  // Redrawing must not disturb typing or scrolling.
  const active = document.activeElement, focus = active?.id;
  const place = $("main").contains(active) && !focus ? [...$("main").querySelectorAll(active.tagName)].indexOf(active) : -1;
  const caret = focus?.endsWith("search") ? document.activeElement.selectionStart : null;
  const scroll = [...document.querySelectorAll("[data-scroll]")].map((e) => [e.dataset.scroll, e.scrollTop]);

  document.documentElement.lang = state.settings.language;
  useTheme((own || state).settings.theme || "", host);
  const todo = attention().length;
  $("nav").replaceChildren(
    h("div", { className: "brand row" }, h("img", { src: "icon.png", width: 26, height: 26, alt: "" }), wordmark()),
    computerSelect() || "",
    ...MENU.map((p) => !p ? h("hr") : far && !FAR_PAGES.includes(p) ? "" :
      h("button", { id: "nav-" + p, "aria-current": page === p ? "page" : null, onclick: () => go(p) },
        icon(p), h("span", { className: "grow cut" }, t(p)), p === "home" && todo > 0 && h("span", { className: "count", title: t("h_todo") }, String(todo)))).filter(Boolean));

  document.body.classList.toggle("mini", mini());
  document.documentElement.classList.toggle("round", mini() && !!host.round);
  if (mini()) {
    $("nav").replaceChildren();
    $("main").replaceChildren(...[lost && h("div", { className: "note bad" }, t("lost")), trialNote(), miniPage()].filter(Boolean));
    return;
  }
  const show = { home: homePage, networks: networksPage, devices: devicesPage, house: housePage, access: accessPage, bridges: bridgesPage, stats: statsPage, check: checkPage, settings: settingsPage, help: helpPage }[page];
  let body;
  try { body = show(); } catch (e) { // the other pages still work
    console.error(e);
    body = h("div", { className: "page" }, empty(t("broken"), t("broken_t"), h("div", { className: "row middle" }, primary(t("i_report"), () => showReport(e)))));
  }
  const next = host.update?.new;
  const news = next && page !== "settings" && later !== next.version ? updateNote(next, true) : !far && state.updatedFrom && newsNote();
  $("main").replaceChildren(...[farNote(), lost && h("div", { className: "note bad" }, t(noToken ? "e_no_token" : "lost")), news, trialNote(), body].filter(Boolean));
  drawMap();
  drawChart();
  for (const [k, top] of scroll) {
    const e = document.querySelector(`[data-scroll="${k}"]`);
    if (e) e.scrollTop = top;
  }
  if (place >= 0) {
    // The same button of the new page, if it is still there.
    const e = $("main").querySelectorAll(active.tagName)[place];
    if (e?.textContent === active.textContent) e.focus({ preventScroll: true });
  } else if (focus && $(focus) && $(focus) !== document.activeElement && !$(focus).matches("select")) {
    $(focus).focus({ preventScroll: true });
    if (caret != null) $(focus).setSelectionRange(caret, caret);
  }
}

const empty = (title, text, button) => h("div", { className: "empty" }, h("h2", {}, title), h("p", { className: "dim" }, text), button);
const primary = (label, onclick, disabled) => h("button", { className: "primary", onclick, disabled }, label);
const toggle = (id, checked, onchange, label) =>
  h("input", { type: "checkbox", className: "switch", role: "switch", id, checked, "aria-label": label, onchange: (e) => onchange(e.target.checked), onclick: (e) => e.stopPropagation() });

/* Overview */

// attention lists what the user has to do something about.
function attention() {
  const list = [], add = (bad, text, label, onclick) => list.push({ bad, text, label, onclick });
  const gone = state.profiles.filter((p) => p.offline), r = !far && state.recovery;
  if (r) add(true, t(r.kind === "restored" ? "t_restored" : "t_reset", r.file || state.dataDir), t("t_seen"), () => act("recovery/seen", {}));
  // If all of them are cut off, it is hardly their servers.
  if (gone.length > 1 && gone.length === state.profiles.filter((p) => p.state === "on").length) add(false, t("t_no_internet"), t("check"), () => go("check"));
  else for (const p of gone) add(false, t("t_offline", p.name), t("t_show"), () => showNetwork(p.id));
  for (const p of state.profiles) {
    if (p.state === "starting" && trouble(p)) add(false, t("t_net", p.name), t("t_show"), () => showNetwork(p.id));
    const days = p.keyEnds && (new Date(p.keyEnds) - Date.now()) / 864e5;
    if (p.state === "login") add(false, t("t_login", p.name), t("login"), () => openURL(p.authURL));
    else if (p.state === "approval") add(false, t("t_approval", p.name), t("t_show"), () => showNetwork(p.id));
    else if (p.state === "error") add(true, t("t_net", p.name), t("t_show"), () => showNetwork(p.id));
    else if (p.state === "on" && days && days < 7) add(false, t("t_key", p.name, new Date(p.keyEnds).toLocaleDateString(region())), t("t_show"), () => showNetwork(p.id));
  }
  for (const x of !far && host.vpn?.vpns || []) if (x.asks) add(false, t("t_login", x.name), t("vq_enter"), () => answerVPN(x));
  for (const x of !far && host.vpn?.vpns || []) {
    const c = careOf(x);
    if (c && !x.asks) add(!!c.stuck, t(c.silent ? "t_silent" : c.stuck ? "t_lost" : "t_returning", x.name), t("t_show"), () => showNetwork(x.id));
  }
  for (const w of state.watches || []) if (w.state === "bad" && !careOf(vpnOf(w.net))) add(true, t("t_shut", w.name), t("t_show"), () => showNetwork(w.net));
  const a = state.allApps;
  if (!far && (a.state === "permit" || a.state === "error" || a.names === "blocked")) add(a.state !== "permit", t(a.state === "permit" ? "t_apps_permit" : a.state === "error" ? "t_apps_error" : "t_apps_names"), t("t_show"), () => go("access"));
  for (const b of state.bridges)
    if (["permit", "approval", "noroute", "error"].includes(b.state)) add(b.state === "error", t("t_bridge", bridgeTitle(b), t("l_" + b.state).toLowerCase()), t("t_show"), () => go("bridges", () => { bridgeView = "list"; }));
  for (const p of state.programs) if (["permit", "greedy", "error"].includes(p.state)) add(p.state === "error", t("t_program", p.name, t("gs_" + p.state)), t("t_show"), () => go("access"));
  if (!far && ["down", "part", "names", "error", "open"].includes(lockState())) add(lockState() !== "open", t("t_lock_" + lockState()), t("t_show"), () => go("access"));
  if (["down", "open", "moved", "greedy", "rules", "stopped", "failed"].includes(sharingState())) add(!["open", "moved"].includes(sharingState()), t("t_home_" + (["greedy", "rules"].includes(sharingState()) ? "failed" : sharingState())), t("t_show"), () => openHouse("vpn"));
  if (watchOn() && ["permit", "page", "error"].includes(state.visits.state)) add(true, t("t_sites"), t("t_show"), openSites);
  for (const v of state.invites) if (v.state === "error") add(true, t("t_invite", inviteName(v)), t("t_show"), () => go("bridges", () => { bridgeView = "invites"; }));
  const together = clashes();
  for (const l of together) if (l.some(conflictBad)) add(false, t("tg_notice", vpnNames(clashVPNs(l))), t("tg_choose"), () => togetherForm(clashVPNs(l)));
  for (const c of state.conflicts.filter((c) => conflictBad(c) && !together.some((l) => l.includes(c)))) add(false, conflictText(c), t("x_solve"), () => conflictDialog(c));
  // A network that the user turned off is no trouble.
  const wanted = (w) => netOf(w.net)?.enabled ?? !(vpnOf(w.net) && !vpnOf(w.net).on);
  for (const x of state.reserves) if (x.enabled && (x.active > 0 ? wanted(x.ways[0]) : x.active < 0 && x.ways.some(wanted))) add(x.active < 0, x.active < 0 ? t("t_reserve_down", x.name) : t("t_reserve", x.name, sideOf(x.ways[x.active].net).name), t("t_show"), () => go("devices", () => { deviceView = "spare"; }));
  for (const x of !far && state.secrets?.damaged || []) if (!damageSeen.has(x)) add(true, t("vk_damaged_" + x), t("t_seen"), () => { damageSeen.add(x); render(); });
  if (secretsState()) add(secretsState() === "lost", t("vk_" + secretsState() + "_t", state.secrets.open || state.secrets.unsaved), t("t_show"), showSecrets);
  if (state.proxyErr && !far) add(true, t("proxy_err"), t("t_show"), () => go("settings"));
  return list;
}

function homePage() {
  const nets = networks(), list = nets.filter((n) => !n.computer), todo = attention();
  const notes = todo.length > 0 && h("div", { className: "list todo" }, todo.map((x) => h("div", { className: "note row " + (x.bad ? "bad" : "warn") }, h("span", { className: "grow" }, x.text), h("button", { onclick: x.onclick }, x.label))));
  if (!list.length)
    return h("div", { className: "page", "data-scroll": "home" }, h("div", { className: "hero" },
      h("img", { src: "icon.png", width: 72, height: 72, alt: "" }), h("h1", {}, t("h_hello")), h("p", { className: "dim" }, t("h_hello_t")),
      h("div", { className: "row" }, primary(t("add_network"), addNetwork), h("button", { onclick: () => go("help") }, t("h_how")))), notes, firstSteps());
  const on = list.filter((n) => n.state === "on");
  const devices = on.flatMap(devicesOf).filter((d) => d.peer?.online).length;
  const starting = list.some((n) => n.state === "starting"), sum = (k) => speed(on.reduce((x, n) => x + (n[k] || 0), 0));
  const all = todo.some((x) => x.bad) ? "error" : todo.length || starting ? "wait" : on.length ? "on" : "off";
  return h("div", { className: "page", "data-scroll": "home" },
    title("home", "", "start", h("button", { onclick: () => { go("check"); $("why-text")?.focus(); } }, t("why_title"))),
    h("div", { className: "sum " + all }, dot(all),
      h("div", { className: "grow" }, h("strong", {}, t(todo.length ? "h_attention" : starting ? "h_starting" : on.length ? "h_good" : "h_off")),
        h("div", { className: "dim small" }, t("h_count", on.length, list.length), devices > 0 && t("h_online", devices))),
      on.length > 0 && h("button", { className: "quiet flows", title: t("stats"), onclick: () => go("stats") }, inOut(sum("in"), sum("out")))),
    notes,
    !far && firstSteps(),
    h("div", { className: "tiles" },
      h("section", { className: "tile" }, h("div", { className: "row" }, h("h2", { className: "grow" }, t("networks")), h("button", { className: "small", onclick: addNetwork }, t("add"))),
        list.map((n) => h("div", { className: "line" }, dot(shown(n)),
          h("button", { className: "link cut", title: n.name, onclick: () => showNetwork(n.id) }, n.name), kindTag(n), ofSystem(n), h("span", { className: "grow" }),
          shown(n) !== "on" && n.state !== "off" && h("span", { className: "dim small" }, stateText(n)),
          netSwitch(n, "home-") || h("span", { className: "dim small" }, t("v_fixed"))))),
      !far && h("div", { className: "stack" }, h("section", { className: "tile" }, h("div", { className: "row" }, h("h2", { className: "grow" }, t("access")), h("button", { className: "small", onclick: () => go("access") }, t("t_show"))),
        state.allApps.supported && h("div", { className: "line" }, dot(appsLook()), h("span", { className: "grow" }, t("a_all")), appsToggle("home-apps")),
        host.canProxy && h("div", { className: "line" }, dot(host.browser ? "on" : "off"), h("span", { className: "grow" }, t("a_browser")), browserToggle("home-browser")),
        h("div", { className: "line" }, dot(state.forwards.some((f) => f.enabled) ? "on" : "off"), h("span", { className: "grow" }, t("ports")), h("span", { className: "dim small" }, t("h_of", state.forwards.filter((f) => f.enabled).length, state.forwards.length)))), houseTile()),
      h("section", { className: "tile" }, h("div", { className: "row" }, h("h2", { className: "grow" }, t("bridges")), h("button", { className: "small", onclick: () => go("bridges") }, t("t_show"))),
        state.bridges.slice(0, 6).map((b) => h("div", { className: "line" }, dot(bridgeLook(b)), h("span", { className: "grow cut", title: bridgeTitle(b) }, bridgeTitle(b)), h("span", { className: "dim small" }, t("l_" + b.state)))),
        !state.bridges.length && h("p", { className: "dim small" }, t("h_no_bridges"))),
      modesTile(), !far && computersTile()));
}

// firstSteps leads a new user until the networks can really be used.
function firstSteps() {
  const list = networks().filter((n) => !n.computer);
  // A VPN of the system needs nothing more. A tailnet has to be let in first.
  const usable = state.allApps.state === "on" || host.browser || state.forwards.length > 0 || list.every((n) => !n.p) && list.some((n) => n.state === "on");
  const steps = [
    [list.length > 0, "1", addNetwork],
    [list.some((n) => n.state === "on"), "2", () => go("networks")],
    [usable, "3", () => go("access")],
  ];
  if (steps.every(([done]) => done)) return "";
  const now = steps.findIndex(([done]) => !done);
  return h("ol", { className: "first" }, steps.map(([done, n, onclick], i) => h("li", { className: done ? "done" : i === now ? "now" : "" },
    h("span", { className: "num", "aria-hidden": "true" }, done ? "✓" : n),
    h("div", { className: "grow" }, h("strong", {}, t("h_step" + n)), h("div", { className: "dim small" }, t("h_step" + n + "_t"))),
    i === now && list.length > 0 && h("button", { onclick }, t("t_show")))));
}

/* Networks */

// choose makes a line of the list open its details.
const choose = (id) => ({
  tabIndex: 0, id: "net-" + id, role: "button", "aria-pressed": String(id === selected),
  onclick: () => {
    selected = id;
    render();
    if (vpnInfo[id]?.id && !vpnInfo[id].basic) loadVPN({ id }); // it may have changed elsewhere
  },
  onkeydown: pressed,
});
// pressed lets the keyboard press what only looks like a button.
const pressed = (e) => {
  if (e.key !== "Enter" && e.key !== " " || e.target !== e.currentTarget) return;
  e.preventDefault();
  e.currentTarget.click();
};

// vpnInfo holds the settings that were read, by the connection's id. ZeroTier
// has a list of networks there, once the administrator has shown it.
const vpnInfo = {};
async function loadVPN(x) {
  if (!vpnInfo[x.id]?.id) vpnInfo[x.id] = {};
  else vpnInfo[x.id].trial = false; // or drawing would ask again
  try { vpnInfo[x.id] = await api("host/vpnget", { id: x.id }); }
  catch (e) { vpnInfo[x.id] = { error: e.message }; }
  render();
}
// loadPeers reads the settings of all WireGuard networks once, because the
// addresses of their devices are only there.
function loadPeers() {
  for (const x of host.vpn?.vpns || []) if (x.kind === "WireGuard" && x.edit && !x.ask && !vpnInfo[x.id]) loadVPN(x);
}

const chips = (l) => !!l?.length && h("div", { className: "tags" }, l.map((v) => h("span", { className: "tag mono" }, v)));

function vpnFacts(s) {
  const fact = (k, v) => v && [h("dt", {}, t(k)), h("dd", {}, v)];
  const mono = (v) => v && h("span", { className: "mono" }, v);
  const w = s.wireguard, yes = (b) => t(b ? "yes" : "no");
  return [
    h("dl", { className: "facts" },
      fact("v_kind", s.kind),
      fact("v_remote", mono(s.remote)), fact("v_user", s.user),
      fact("address", chips(w?.addresses)), fact("v_dns", chips(s.dns)),
      fact("v_routes", chips(s.routes)), !w && fact("v_default", yes(s.default)),
      w && fact("v_auto", yes(s.auto))),
    w && [h("h2", {}, t("v_peers")), (w.peers || []).map((p) => h("dl", { className: "facts" },
      fact("v_endpoint", p.endpoint && copyable(mono(p.endpoint), p.endpoint)),
      fact("v_public", copyable(mono(p.publicKey), p.publicKey)),
      p.allowedIPs?.length > 0 && [h("dt", {}, t("v_allowed"), h("div", { className: "small" }, t("n_of", p.allowedIPs.length))), h("dd", {}, chips(p.allowedIPs))]))],
  ];
}

const v4 = (s) => /^\d+(\.\d+){3}$/.test(s) && s.split(".").every((x) => +x < 256) ? s.split(".").reduce((n, x) => n * 256 + +x, 0) : null;
// inNet reports whether an IPv4 address belongs to a network such as 10.1.0.0/16.
function inNet(ip, net) {
  const [base, bits = 32] = net.split(" ")[0].split("/"), a = v4(ip), b = v4(base), size = 2 ** (32 - bits);
  return a !== null && b !== null && Math.floor(a / size) === Math.floor(b / size);
}
function isAddress(s, single) {
  const [ip, bits, more] = s.split("/");
  if (more !== undefined || single && bits !== undefined || bits !== undefined && !/^\d+$/.test(bits)) return false;
  return v4(ip) !== null ? !bits || +bits <= 32 : ip.includes(":") && /^[0-9a-f:.]+$/i.test(ip) && (!bits || +bits <= 128);
}
const isRoute = (s) => { const [net, via, more] = s.split(" via "); return !more && isAddress(net) && (via === undefined || isAddress(via, true)); };

// listEditor edits a list of addresses. Its field adds one or a whole pasted
// list, and finds: also the network that an address belongs to. value() is null
// if something in the list is wrong.
function listEditor(label, values, { valid = isAddress, split = words, hint, placeholder = "10.0.0.0/24", networks = false } = {}) {
  let items = [...(values || [])], asText = false;
  const count = h("span", { className: "dim small" });
  const box = h("div", { className: "tags" });
  const area = h("textarea", { className: "mono", rows: 8, spellcheck: false, "aria-label": label });
  const input = h("input", { type: "text", className: "mono", autocomplete: "off", spellcheck: false, placeholder, "aria-label": label });
  // In a list of networks, a single address that one of them holds is a question,
  // not a new item.
  const question = () => networks && !asText && v4(input.value.trim()) !== null && items.some((v) => inNet(input.value.trim(), v));
  const take = () => {
    if (question()) return;
    const more = split(asText ? area.value : input.value);
    items = [...new Set(asText ? more : [...items, ...more])];
    input.value = "";
  };
  const draw = () => {
    const q = input.value.trim().toLowerCase();
    const shown = items.filter((v) => !q || v.toLowerCase().includes(q) || inNet(q, v));
    // While a new address is being typed that matches nothing, all stay visible.
    box.replaceChildren(...(shown.length ? shown : items).map((v) => h("span", { className: "tag mono" + (valid(v) ? "" : " wrong") }, v,
      h("button", { type: "button", title: t("remove"), "aria-label": `${t("remove")} ${v}`, onclick: () => { items = items.filter((x) => x !== v); draw(); input.focus(); } }, "×"))));
    box.hidden = asText || !items.length;
    area.hidden = !asText;
    line.hidden = asText;
    count.textContent = q && shown.length && !asText ? t("l_found", shown.length, items.length) : items.length > 3 ? t("n_of", items.length) : "";
    mode.textContent = t(asText ? "l_done" : "l_text");
    mode.hidden = !asText && items.length < 2;
  };
  const mode = h("button", { type: "button", className: "quiet small", onclick: () => { take(); asText = !asText; area.value = items.join("\n"); draw(); (asText ? area : input).focus(); } });
  const line = h("div", { className: "add" }, input, h("button", { type: "button", onclick: () => { take(); draw(); input.focus(); } }, t("add")));
  input.addEventListener("input", draw);
  input.addEventListener("keydown", (e) => { if (e.key === "Enter") { e.preventDefault(); take(); draw(); } });
  input.addEventListener("paste", (e) => {
    const text = e.clipboardData?.getData("text") || "";
    if (split(text).length < 2) return;
    e.preventDefault(); input.value = text; take(); draw();
  });
  const el = h("div", { className: "field listed" }, h("div", { className: "row" }, h("span", { className: "grow" }, label, " ", count), mode), box, area, line,
    hint && h("span", { className: "dim small" }, hint));
  draw();
  return {
    el,
    has: (v) => items.includes(v),
    set: (v, on) => { take(); items = items.filter((x) => x !== v); if (on) items.push(v); area.value = items.join("\n"); draw(); },
    value() {
      take(); asText = false; input.value = ""; draw();
      const wrong = items.find((v) => !valid(v));
      if (wrong) { el.scrollIntoView({ block: "center" }); throw new Error(t("e_vpn_address", wrong)); }
      return items;
    },
  };
}

const ALL = ["0.0.0.0/0", "::/0"];

function vpnForm(s, x) {
  const w = s.wireguard, ov = s.kind === "OpenVPN";
  const secret = (name) => h("input", { type: "password", name, autocomplete: "off", className: "mono", placeholder: t("v_secret") });
  const number = (name, value, max, placeholder) => h("input", { type: "number", name, value: value || "", min: 0, max, placeholder });
  const section = (title, ...rows) => h("section", {}, h("h2", {}, title), rows);
  let keys = null; // the secrets, once the user wants to see them
  const peers = h("div", { className: "peers" });
  const addPeer = (p, focus) => {
    const nets = listEditor(t("v_allowed"), p.allowedIPs, { networks: true, hint: t("v_allowed_h") });
    const all = h("input", { type: "checkbox", className: "switch", role: "switch", checked: nets.has(ALL[0]), onchange: () => ALL.forEach((a) => nets.set(a, all.checked)) });
    const box = h("fieldset", {},
      h("div", { className: "two endpoint" },
        field(t("v_endpoint"), text("endpoint", p.endpoint, { className: "mono", placeholder: "vpn.example.com:51820" })),
        field(t("v_alive"), number("alive", p.keepAlive, 65535, t("v_none")), t("v_alive_h"))),
      nets.el,
      h("label", { className: "check" }, all, h("span", {}, t("v_all_net"))),
      field(t("v_public"), text("public", p.publicKey, { className: "mono", required: true })),
      field(t("v_shared"), secret("shared"), t("v_shared_h")),
      h("button", { type: "button", className: "quiet danger", onclick: () => box.remove() }, t("v_peer_del")));
    box.read = () => {
      const v = (n) => box.querySelector(`[name=${n}]`).value.trim();
      const shared = v("shared");
      return { was: p.was || "", publicKey: v("public"), sharedKey: shared === keys?.shared[p.was] ? "" : shared, endpoint: v("endpoint"), allowedIPs: nets.value(), keepAlive: +v("alive") };
    };
    box.was = p.was;
    peers.append(box);
    if (focus) box.querySelector("input").focus();
  };
  (w?.peers || []).forEach((p) => addPeer(p));

  const addresses = w && listEditor(t("v_addresses"), w.addresses, { placeholder: "10.0.0.2/24" });
  const dns = listEditor(t("v_dns"), s.dns, { valid: (v) => isAddress(v, true), placeholder: "10.0.0.1", hint: !w && t("v_dns_h") });
  const search = listEditor(t("v_search"), (s.search || []).filter((d) => d !== "~"), { valid: (v) => /^~?[a-z0-9_.-]+$/i.test(v), placeholder: "corp.example.com", hint: t(s.basic ? "v_search_basic" : "v_search_h") });
  const extra = listEditor(t(w ? "v_more_routes" : "v_routes"), s.routes, { networks: true, valid: isRoute, split: routes, placeholder: "10.1.0.0/16", hint: t("v_routes_h") });

  const mine = h("div", {});
  const showKeys = async (e) => {
    const b = e.currentTarget;
    b.disabled = true;
    try { keys = await api("host/vpnkeys", { id: s.id }); }
    catch (err) { toast(err.message); b.disabled = false; return; }
    const put = (input, value) => { if (value && !input.value) input.value = value; input.type = "text"; };
    put(f.querySelector("[name=private]"), keys.private);
    for (const p of peers.children) put(p.querySelector("[name=shared]"), keys.shared[p.was]);
    mine.replaceChildren(field(t("v_mine"), h("div", { className: "copy" }, h("code", { className: "mono" }, keys.public), h("button", { type: "button", onclick: () => copy(keys.public) }, t("copy"))), t("v_mine_h")));
    b.remove();
  };
  const system = x.open && h("button", { type: "button", className: "quiet small", style: "justify-self:start", onclick: () => { $("dialog").close(); act("host/vpnopen", { id: s.id }); } }, t("v_system"));
  const metric = field(t("v_metric"), number("metric", s.metric > 0 ? s.metric : "", 4294967295, t("v_any")), t("v_metric_h"));

  const f = dialog(s.name, [
    section(t("v_main"),
      !s.basic && field(t("f_name"), text("name", s.name, { required: true })),
      ov && [
        field(t("v_remote"), text("remote", s.remote, { className: "mono", required: true }), t("v_remote_h")),
        h("div", { className: "two" }, field(t("v_user"), text("user", s.user)), field(t("v_password"), secret("password")))],
      w && [addresses.el, !s.basic && check("auto", s.auto, t("v_auto"))]), // NetworkManager ignores it for the others
    w && section(t("v_peers"), peers, h("button", { type: "button", style: "justify-self:start", onclick: () => addPeer({}, true) }, t("v_peer_add"))),
    !w && section(t("v_traffic"),
      check("default", s.default, t("v_default"), t("v_default_h")),
      extra.el,
      check("takeRoutes", !s.ignoreRoutes, t("v_take_routes"))),
    section("DNS", dns.el, !w && check("takeDNS", !s.ignoreDNS, t("v_take_dns")),
      !s.basic && check("allDNS", s.search?.includes("~"), t("v_all_dns"), t("v_all_dns_h")), search.el),
    h("details", {}, h("summary", {}, t("f_more")), h("div", {},
      w && [
        field(t("v_private"), secret("private")), mine,
        h("button", { type: "button", style: "justify-self:start", onclick: showKeys }, t("v_show_keys")),
        h("div", { className: "two" },
          field(t("v_port"), number("port", w.port, 65535, t("v_any"))),
          field("MTU", number("mtu", w.mtu, 65535, t("v_any")))),
        !s.basic && [h("div", { className: "two" },
          field(t("v_interface"), text("interface", w.interface, { className: "mono", maxLength: 15 })),
          field("Fwmark", number("fwmark", w.fwmark, 4294967295, t("v_none")))),
        check("peerRoutes", w.peerRoutes, t("v_peer_routes"), t("v_peer_routes_h")),
        extra.el]],
      !s.basic && metric,
      ov && [
        field(t("v_cert_password"), secret("certPassword")),
        s.basic ? field(t("v_file_rest"), h("textarea", { name: "text", className: "mono", rows: 8, spellcheck: false }, s.text || ""), t("v_file_rest_h")) : field(t("v_options"), h("textarea", { name: "options", className: "mono", rows: 8, spellcheck: false },
          Object.entries(s.options || {}).sort().map(([k, v]) => `${k} = ${v}`).join("\n")), t("v_options_h"))],
      system)),
    h("p", { className: "dim small" }, t("v_save_h")),
  ], async (d) => {
    const str = (k) => d.get(k)?.trim() ?? "";
    const out = {
      id: s.id, kind: s.kind, name: str("name"), auto: w ? d.has("auto") : s.auto, dns: dns.value(),
      search: [...(d.has("allDNS") ? ["~"] : []), ...search.value()], routes: extra.value(), metric: +str("metric") || (s.metric === 0 ? 0 : -1),
    };
    if (w) out.wireguard = {
      interface: str("interface"), addresses: addresses.value(), port: +str("port"), mtu: +str("mtu"), fwmark: +str("fwmark"), peerRoutes: d.has("peerRoutes"),
      privateKey: str("private") === keys?.private ? "" : str("private"), peers: [...peers.children].map((p) => p.read()),
    };
    else Object.assign(out, { default: d.has("default"), ignoreRoutes: !d.has("takeRoutes"), ignoreDNS: !d.has("takeDNS") });
    if (ov) Object.assign(out, {
      remote: str("remote"), user: str("user"), password: d.get("password"), certPassword: d.get("certPassword"),
      options: Object.fromEntries(str("options").split("\n").filter((l) => l.trim()).map((l) => { const [k, ...v] = l.split("="); return [k.trim(), v.join("=").trim()]; })),
    });
    // The name is that of the adapter, and the rest is not in WireGuard's file.
    if (s.basic) { out.name = s.name; if (w) out.wireguard.peerRoutes = w.peerRoutes; else out.text = d.get("text"); }
    const b = f.querySelector(".actions .primary");
    b.textContent = t("v_wait");
    let saved = false;
    try { await api("host/vpnsave", out); saved = true; }
    finally { b.textContent = t("save"); if (saved || !s.basic) loadVPN(s); }
  }, removeVPN(x));
  f.classList.add("long");
  $("dialog").classList.add("wide");
}
// removeVPN deletes the connection from the system, and what leads through it here.
const removeVPN = (x) => h("button", { type: "button", className: "danger", onclick: () => {
  confirmBox(t("ad_remove_t", x.name), t("remove"), async () => {
    await api("host/vpnremove", { id: x.id });
    delete vpnInfo[x.id];
    selected = "";
  });
  $("dialog").querySelector(".primary").classList.add("danger");
} }, t("remove"));
// A route can have spaces in it: "10.1.0.0/16 via 10.0.0.1".
const routes = (s) => s.split(/[,;\n]+/).map((r) => r.trim().replace(/\s+/g, " ")).filter(Boolean);

function zeroTier(x) {
  const run = async (...args) => {
    vpnBusy.add(x.id); render();
    try { vpnInfo[x.id] = { networks: await api("host/vpnzt", { args }) }; }
    catch (e) { toast(e.message); }
    vpnBusy.delete(x.id);
    await refresh(true); render();
  };
  const join = () => dialog(t("zt_join"), [field(t("zt_id"), text("id", "", { className: "mono", required: true, placeholder: "8056c2e21c000001" }), t("zt_id_h"))],
    async (d) => { vpnInfo[x.id] = { networks: await api("host/vpnzt", { args: ["join", d.get("id").trim().toLowerCase()] }) }; render(); });
  const list = vpnInfo[x.id]?.networks, busy = vpnBusy.has(x.id);
  const option = (n, o) => {
    const sw = toggle(`zt-${n.id}-${o}`, n[o], (on) => run(o, n.id, on ? "1" : "0"), t("zt_" + o));
    sw.disabled = busy;
    return h("label", { className: "check" }, sw, h("span", {}, t("zt_" + o)));
  };
  if (!x.on) return h("div", { className: "note" }, t("zt_off"));
  if (!list) return [h("p", { className: "dim" }, t("zt_t")), h("p", {}, h("button", { disabled: busy, onclick: () => run() }, t("zt_show")))];
  return [
    h("div", { className: "row" }, h("h2", { className: "grow" }, t("networks")), h("button", { disabled: busy, onclick: join }, t("zt_join"))),
    !list.length && h("p", { className: "dim" }, t("zt_none")),
    h("div", { className: "list" }, list.map((n) => h("div", { className: "item" },
      h("div", { className: "row" }, h("strong", { className: "grow cut" }, n.name || n.id),
        h("button", { className: "quiet danger", disabled: busy, onclick: () => confirmBox(t("zt_leave_t", n.name || n.id), t("zt_leave"), async () => { vpnInfo[x.id] = { networks: await api("host/vpnzt", { args: ["leave", n.id] }) }; render(); }) }, t("zt_leave"))),
      h("div", { className: "meta small dim" }, h("span", { className: "mono" }, n.id), h("span", {}, STRINGS.en["zt_" + n.status] ? t("zt_" + n.status) : n.status), h("span", { className: "mono" }, (n.assignedAddresses || []).join(", "))),
      h("div", { className: "options" }, ["allowManaged", "allowGlobal", "allowDefault", "allowDNS"].map((o) => option(n, o)))))),
  ];
}

const copyable = (label, value) => h("button", { type: "button", className: "copyable", title: t("copy_it", value), onclick: () => copy(value) }, label, h("span", { className: "dim", "aria-hidden": "true" }, "⧉"));

async function showLogs(n) {
  const pre = h("pre", { className: "mono" });
  const load = async () => {
    const { lines } = await api(n.p ? "profile/logs" : "host/vpnlog", { id: n.id });
    pre.textContent = lines?.length ? lines.join("\n") : t("no_logs");
    pre.scrollTop = pre.scrollHeight; // the newest line
  };
  try { await load(); } catch (e) { return toast(e.message); }
  dialog(t("logs") + ": " + n.name, [pre], null, [
    h("button", { type: "button", onclick: () => load().catch((e) => toast(e.message)) }, t("reload")),
    h("button", { type: "button", className: "left", onclick: () => copy(pre.textContent) }, t("copy"))]);
  $("dialog").classList.add("wide");
  pre.scrollTop = pre.scrollHeight;
}

/* Dialogs */

function dialog(title, fields, save, extra) {
  const err = h("p", { className: "err", role: "alert" });
  const d = $("dialog");
  d.classList.remove("wide", "medium");
  const form = h("form", {
    onsubmit: async (e) => {
      e.preventDefault();
      if (!save) return d.close();
      err.textContent = "";
      const b = form.querySelector(".actions .primary");
      b.disabled = true;
      try {
        await save(new FormData(form));
        if (form.isConnected) d.close(); // another dialog may be open by now
      } catch (x) {
        if (form.isConnected && d.open) err.textContent = x.message;
        else toast(x.message);
      }
      b.disabled = false;
      refresh(true);
    },
    oninput: () => { form.changed = true; },
  }, h("h1", {}, title), fields,
    h("div", { className: "actions" }, err, extra,
      save && h("button", { type: "button", onclick: () => d.close() }, t("cancel")),
      h("button", { className: "primary" }, t(save ? "save" : "close"))));
  form.err = err;
  d.replaceChildren(form);
  if (!d.open) d.showModal();
  d.scrollTop = 0;
  return form;
}
// The second click of a double click is meant for the button that opened the
// dialog. On the backdrop it would select the nearest text.
$("dialog").addEventListener("mousedown", (e) => { if (e.target === e.currentTarget && e.detail > 1) e.preventDefault(); });
// Escape must not throw away what was typed. The second one does.
$("dialog").addEventListener("cancel", (e) => {
  const form = $("dialog").firstElementChild;
  if (!form?.changed) return;
  e.preventDefault();
  form.changed = false;
  form.err.textContent = t("unsaved");
});
$("dialog").addEventListener("close", () => document.body.append(toastBox));

function confirmBox(text, label, run) {
  const f = dialog(label, [h("p", {}, text)], run);
  f.querySelector(".actions .primary").textContent = label;
}

// removeButton asks before it deletes something for good.
const removeButton = (name, path, id) => h("button", { type: "button", className: "danger", onclick: () => {
  confirmBox(t("remove_t", name), t("remove"), () => api(path, { id }));
  $("dialog").querySelector(".primary").classList.add("danger");
} }, t("remove"));

const field = (label, input, hint) => h("label", { className: "field" }, h("span", {}, label), input,
  hint && (typeof hint === "string" ? h("span", { className: "dim small" }, hint) : hint));
const text = (name, value, props) => h("input", { type: "text", name, value: value ?? "", autocomplete: "off", spellcheck: false, ...props });
const port = (name, value) => h("input", { type: "number", name, value: value || "", min: 1, max: 65535, required: true });
const select = (name, value, options, onchange) => h("select", { name, onchange },
  options.map(([v, label]) => h("option", { value: v, selected: v === value }, label)));
const check = (name, checked, label, hint) => h("label", { className: "check" },
  h("input", { type: "checkbox", className: "switch", role: "switch", name, checked }),
  h("span", {}, label, hint && h("div", { className: "dim small" }, hint)));

const LETTERS = Object.fromEntries("а-a б-b в-v г-h ґ-g д-d е-e є-ie ж-zh з-z и-y і-i ї-i й-i к-k л-l м-m н-n о-o п-p р-r с-s т-t у-u ф-f х-kh ц-ts ч-ch ш-sh щ-shch ю-iu я-ia ь- '-".split(" ").map((s) => [s[0], s.slice(2)]));
function slug(s) {
  const base = [...s.toLowerCase()].map((c) => LETTERS[c] ?? c).join("").replace(/[^a-z0-9]+/g, "-").replace(/^-+|-+$/g, "").slice(0, 30).replace(/-+$/, "") || "net";
  let out = base;
  for (let i = 2; state.profiles.some((p) => p.alias === out); i++) out = `${base}-${i}`;
  return out;
}

// The exit node opens sites that are not in the network itself.
function exitField(p) {
  const exits = p.peers.filter((d) => d.exit);
  if (!exits.length && !p.exitNode) return field(t("f_exit"), h("select", { disabled: true }, h("option", {}, t("f_exit_no"))), t("f_exit_h0"));
  const options = [["", t("f_exit_no")], ...exits.map((d) => [d.id, d.name + (d.online ? "" : ` (${t("offline").toLowerCase()})`)])];
  if (p.exitNode && !exits.some((d) => d.id === p.exitNode)) options.push([p.exitNode, t("f_exit_gone")]);
  return field(t("f_exit"), select("exitNode", p.exitNode || "", options), t("f_exit_h"));
}

// networkForm is for Tailscale, and for Headscale with its own server.
function networkForm(p, headscale) {
  const own = headscale || !!p && profileKind(p) === "Headscale";
  const server = field(t("f_control"), text("controlURL", p?.controlURL, { required: own, placeholder: own ? "https://headscale.example.com" : "https://controlplane.tailscale.com" }), t(own ? "f_control_own" : "f_control_h"));
  const aliasHint = h("span", { className: "dim small" });
  const alias = text("alias", p?.alias ?? "", { oninput: () => { alias.touched = true; hint(); } });
  const hint = () => { aliasHint.textContent = t("f_alias_h", alias.value || "…"); };
  const name = text("name", p?.name, { placeholder: t("f_name_ph"), required: true, oninput: () => { if (!p && !alias.touched) { alias.value = slug(name.value); hint(); } } });
  hint();
  dialog(p ? p.name : addTitle(own ? "Headscale" : "Tailscale"), [
    field(t("f_name"), name), own && server,
    field(t("f_key"), h("input", { type: "password", name: "authKey", autocomplete: "off", placeholder: own ? "" : "tskey-auth-…" }), t(p ? "f_key_h2" : "f_key_h")),
    h("details", { open: !!p }, h("summary", {}, t("f_more")), h("div", {},
      p && !own && server,
      field(t("f_hostname"), text("hostname", p?.hostname ?? "network-mesh")),
      field(t("f_alias"), alias, aliasHint),
      p && exitField(p),
      check("acceptRoutes", p?.acceptRoutes ?? true, t("f_routes"), t("f_routes_h")))),
  ], async (f) => {
    const r = await api("profile/save", {
      id: p?.id ?? "", name: f.get("name"), alias: f.get("alias"), hostname: f.get("hostname"),
      controlURL: f.get("controlURL") ?? "", exitNode: f.get("exitNode") ?? p?.exitNode ?? "", acceptRoutes: f.has("acceptRoutes"), authKey: f.get("authKey").trim(), enabled: p?.enabled ?? true,
    });
    if (!p) { await refresh(true); showNetwork(r.id); }
  }, p && [
    !far && h("button", { type: "button", className: "danger", onclick: () => confirmBox(t("remove_net_t", p.name), t("remove"), () => api("profile/remove", { id: p.id })) }, t("remove")),
    !far && h("button", { type: "button", onclick: () => confirmBox(t("logout_t", p.name), t("logout"), () => api("profile/logout", { id: p.id })) }, t("logout")),
  ]);
}

/* Bridges */

const usage = (l) => [
  l.total > 0 && h("span", {}, t("traffic", l.active, l.total, bytes(l.bytes))),
  l.lastErr && h("span", { className: "err" }, t("last_err", l.lastErr)),
  (l.error || l.errCode) && h("span", { className: "err" }, l.errCode ? t("e_" + l.errCode, l.error) : l.error),
];

// leftover is about changes in the system that nothing else on the page asks for.
function leftover() {
  if (!state.net.pending || state.allApps.state === "permit" || state.bridges.some((b) => b.state === "permit") || state.programs.some((p) => p.state === "permit")) return "";
  const names = state.allApps.state === "on";
  return h("div", { className: "note" }, t(names ? "a_names_new" : "leftover_t"), permitRow(names ? "permit" : "leftover"));
}

function bridgesPage() {
  const add = () => primary(t("add_bridge"), () => startBridge());
  const none = () => empty(t("no_bridges"), t("no_bridges_t"), h("div", { className: "row middle" }, add(), h("button", { onclick: () => go("help", () => { helpTopic = "bridges"; }) }, t("h_how"))));
  const invited = state.invites.filter((v) => !over(v)).length;
  const tab = (id) => h("button", { className: "choice", "aria-pressed": String(bridgeView === id), onclick: () => { bridgeView = id; render(); } }, t("bv_" + id), id === "invites" && invited > 0 && ` (${invited})`);
  return h("div", { className: "page", "data-scroll": "bridges" + bridgeView },
    title("bridges", t({ map: "map_t", invites: "n_about" }[bridgeView] || (far ? "m_bridges" : "bridges_t"), farName()), bridgeView === "invites" ? "invites" : "bridges", bridgeView === "invites" ? state.invites.length > 0 && inviteButton() : (state.bridges.length > 0 || bridgeView === "map") && add()),
    leftover(),
    h("div", { className: "choices" }, tab("list"), !far && tab("invites"), tab("map")),
    bridgeView === "map" ? mapView() : bridgeView === "invites" ? invitesView() : state.bridges.length ? h("div", { className: "list" }, state.bridges.map(bridgeItem)) : none());
}

const permitRow = (label) => h("div", { className: "row" }, host.window
  ? h("button", { onclick: permit, disabled: asking }, t(asking ? "permit_wait" : label))
  : h("div", { className: "copy" }, h("code", { className: "mono" }, `${state.exe} permit`), h("button", { onclick: () => copy(`${state.exe} permit`) }, t("copy"))));

function bridgeItem(b) {
  const from = sideOf(b.from), to = sideOf(b.to);
  const left = b.kind === "port" ? `:${b.listenPort}${b.more ? ", " + b.more : ""} ${b.proto.toUpperCase()}` : b.kind === "device" ? b.virtualIP || t("all_ports") : "";
  const right = b.kind === "port" ? `${b.targetHost}:${allPorts(b)}` : b.kind === "device" ? b.targetHost : b.subnets.join(", ");
  const system = isSystem(b.from), virtual = system && b.kind !== "port";
  const self = from.self || from.hostname || from.ips[0] || "127.0.0.1";
  return h("div", { className: "item" + (b.enabled ? "" : " off") },
    h("div", { className: "row wrap" },
      h("div", { className: "path" },
        netName(b.from), left && h("span", { className: "mono" }, left),
        h("span", { className: "arrow" }, "→"),
        netName(b.to), h("span", { className: "mono" }, right)),
      h("div", { className: "acts" }, pill(b.state, "l_"),
      h("button", { className: "quiet", onclick: () => checkOne("bridge", b) }, t("ping")),
      h("button", { className: "quiet", onclick: () => showBridgeLog(b) }, t("logs")),
      h("button", { className: "quiet", onclick: () => bridgeForm(b) }, t("edit")),
      toggle("br-" + b.id, b.enabled, (on) => saveBridge({ ...b, enabled: on }).catch((e) => { toast(e.message); refresh(true); }), b.name || right))),
    h("div", { className: "meta small dim" }, b.name && h("strong", {}, b.name),
      b.expires && h("span", {}, t("b_until", when(b.expires))),
      b.allow?.length > 0 && h("span", {}, t("b_only", b.allow.map((a) => allowName(b.from, a)).join(", "))),
      usage(b),
      b.kind === "port" && b.state === "on" && h("span", {}, h("span", { className: "mono" }, `${self}:${b.listenPort}`), " ",
        h("button", { className: "quiet small", onclick: () => copy(`${self}:${b.listenPort}`) }, t("copy"))),
      virtual && b.state === "on" && h("span", {}, t(b.kind === "device" ? "virtual_device" : "virtual_subnet"), " ",
        b.virtualIP && h("button", { className: "quiet small", onclick: () => copy(b.virtualIP) }, t("copy"))),
      virtual && b.state === "on" && b.from !== ANY && !/^(docker|br-|virbr|vmnet|vboxnet)/.test(b.from.slice(3)) && from.ips[0] &&
        h("span", {}, t("via_t", b.virtualIP || b.subnets.join(", "), from.ips[0]))),
    b.state === "permit" && h("div", { className: "note warn", style: "margin:10px 0 0" }, t(b.kind === "port" ? "permit_port" : "permit_t"), permitRow("permit")),
    b.state === "approval" && h("div", { className: "note warn", style: "margin:10px 0 0" }, t(from.controlURL ? "approve_hs" : "approve_t", from.name, self.split(".")[0]),
      !from.controlURL && h("div", { className: "row" }, h("button", { onclick: () => openURL("https://login.tailscale.com/admin/machines") }, t("console")))),
    b.state === "noroute" && h("div", { className: "note warn", style: "margin:10px 0 0" }, t(isSystem(b.to) ? "noroute_sys" : "noroute_t", to.name)));
}

// targets offers what is known of a network to an input.
function targets(id, net) {
  const n = netFor(net);
  return h("datalist", { id }, net === ANY && h("option", { value: "localhost" }, t("sys_this")),
    n && devicesOf(n).map((d) => h("option", { value: d.host }, d.name)));
}

function bridgeForm(b) {
  const first = state.profiles[0]?.id, from = b?.from ?? first ?? ANY;
  const others = networks().filter((n) => n.side && !isNet(n, from) && (!n.computer || from === ANY));
  const to = (others.find((n) => n.state === "on") || others[0])?.side ?? ANY;
  const v = { kind: "port", from, to, proto: "tcp", enabled: true, ...b };
  const rest = h("div", { style: "display:grid;gap:14px" });
  const draw = () => {
    const f = rest.closest("form"), active = document.activeElement?.name;
    if (f) {
      const d = new FormData(f);
      if (d.get("who") === "some" && f.querySelector("[name=addresses]")) v.allow = [...d.getAll("device"), ...words(d.get("addresses"))];
      for (const [k, x] of d) if (k !== "device") v[k] = x;
    }
    const subnets = Array.isArray(v.subnets) ? v.subnets.join(", ") : v.subnets;
    // Elsewhere only single ports can lead from a network of this computer.
    const fromSystem = v.kind === "port" || state.net.supported;
    if (!fromSystem && isSystem(v.from) && first) v.from = first;
    const sys = isSystem(v.from), virtual = sys && v.kind !== "port";
    const lan = sideOf(v.to)?.subnets || [];
    rest.replaceChildren(...[
      h("p", { className: "dim small" }, t(`k_${v.kind}_h${virtual ? "_sys" : ""}`)),
      h("div", { className: "two" },
        field(t("b_from"), sideSelect("from", v.from, "from", draw)),
        field(t("b_to"), sideSelect("to", v.to, "to", draw))),
      !fromSystem && h("p", { className: "small dim" }, t("b_from_sys")),
      v.kind === "port" && h("div", { className: "two" },
        field(t("b_listen"), port("listenPort", v.listenPort)),
        field(t("b_proto"), select("proto", v.proto, [["tcp", "TCP"], ["udp", "UDP"]]))),
      v.kind !== "subnet" && h("div", { className: v.kind === "port" ? "two port" : "" },
        field(t("b_target"), h("span", {}, text("targetHost", v.targetHost, { required: true, placeholder: "nas" })), null),
        v.kind === "port" && field(t("b_port"), port("targetPort", v.targetPort))),
      v.kind === "port" && field(t("b_more"), text("more", v.more, { placeholder: "5001-5010, 27015" }), t("b_more_h")),
      v.kind === "subnet" && field(t("b_subnets"), text("subnets", subnets, { required: true }),
        lan.length ? h("span", { className: "row small" }, lan.filter((n) => !n.includes(":")).map((n) => h("button", { type: "button", className: "quiet mono",
          onclick: () => { rest.querySelector("[name=subnets]").value = n; } }, n))) : t("b_subnets_h")),
      field(t("b_name"), text("name", v.name)),
      allowField(v, draw),
      h("p", { className: "small dim" }, t(virtual ? "b_warn_virtual" : sys ? "b_warn_sys" : "b_warn")),
      v.to === ANY && h("p", { className: "small dim" }, t("b_warn_any")),
      targets("bridge-targets", v.to),
    ].filter(Boolean));
    rest.querySelector("[name=targetHost]")?.setAttribute("list", "bridge-targets");
    if (active) rest.querySelector(`[name=${active}]`)?.focus();
  };
  draw();
  dialog(t(b?.id ? "b_title" : "b_title_new"), [
    field(t("b_kind"), select("kind", v.kind, ["port", "device", "subnet"].map((k) => [k, t("k_" + k)]), draw)), rest,
    limitField(v.expires),
  ], (f) => saveBridge({
    allow: chosen(f),
    expires: readLimit(f, v.expires),
    id: b?.id ?? "", name: f.get("name"), kind: f.get("kind"), from: f.get("from"), to: f.get("to"),
    proto: f.get("proto") || "tcp", listenPort: +f.get("listenPort"), targetHost: f.get("targetHost") || "", targetPort: +f.get("targetPort"), more: f.get("more") || "",
    subnets: words(f.get("subnets")), enabled: v.enabled || !!f.get("limit"),
  }), b?.id && [removeButton(bridgeTitle(b), "bridge/remove", b.id), h("button", { type: "button", onclick: () => copyBridge(b) }, t("b_copy"))]);
}
// copyBridge starts a new bridge that is like b.
function copyBridge(b) {
  const { id, virtualIP, ...like } = b;
  const listenPort = b.more ? b.listenPort : freePort(b.from, b.proto, b.listenPort);
  bridgeForm({ ...like, listenPort, name: b.name && t("b_copy_name", b.name) });
}

// chosen lists who may use a bridge. An empty list would mean everybody.
function chosen(f) {
  if (f.get("who") !== "some") return [];
  const list = [...f.getAll("device"), ...words(f.get("addresses"))];
  if (!list.length) throw new Error(t("e_allow_nobody"));
  return list;
}

const words = (s) => (s || "").split(/[,\s]+/).filter(Boolean);
const NODE = "node:";
const allowName = (net, a) => !a.startsWith(NODE) ? a.replace(/\/(32|128)$/, "") : netOf(net)?.peers.find((d) => NODE + d.id === a)?.name || t("b_gone");
function when(time) {
  const d = new Date(time), lang = region(), clock = { hour: "2-digit", minute: "2-digit" };
  return d.toDateString() === new Date().toDateString() ? d.toLocaleTimeString(lang, clock) : d.toLocaleString(lang, { day: "2-digit", month: "2-digit", ...(d.getFullYear() !== new Date().getFullYear() && { year: "numeric" }), ...clock });
}

// allowField chooses who may use a bridge. Our own networks know their devices
// for sure; elsewhere a device is just its address.
function allowField(v, draw) {
  const list = v.allow || [], own = netOf(v.from);
  v.who ??= list.length ? "some" : "all";
  const from = netFor(v.from), known = own ? own.peers.map((d) => [NODE + d.id, d.name])
    : (from ? devicesOf(from) : []).filter((d) => v4(d.host) !== null).map((d) => [d.host, d.name === d.host ? d.name : `${d.name} (${d.host})`]);
  const has = (a) => list.some((x) => x.replace(/\/(32|128)$/, "") === a);
  const gone = !own || v.from !== v.allowFrom && v.allowFrom ? [] : list.filter((a) => a.startsWith(NODE) && !known.some(([x]) => x === a));
  v.allowFrom = v.from;
  return h("div", { className: "field" },
    field(t("b_who"), select("who", v.who, [["all", t("b_who_all")], ["some", t("b_who_some")]], draw)),
    v.who === "some" && [
      known.length + gone.length > 0 && h("div", { className: "picks" }, [...known, ...gone.map((a) => [a, t("b_gone")])].map(([a, name]) =>
        h("label", {}, h("input", { type: "checkbox", name: "device", value: a, checked: has(a) }), name))),
      field(t("b_addresses"), text("addresses", list.filter((a) => !a.startsWith(NODE) && !known.some(([x]) => x === allowName(v.from, a))).map((a) => allowName(v.from, a)).join(", "), { placeholder: "192.168.1.20, 10.0.0.0/24" })),
    ]);
}

async function showBridgeLog(b) {
  let list;
  try { list = await api("bridge/log", { id: b.id }); } catch (e) { return toast(e.message); }
  dialog(t("logs") + ": " + bridgeTitle(b), [
    h("p", { className: "dim small" }, t("g_t")),
    list?.length ? h("div", { className: "scroll" }, h("table", {},
      h("thead", {}, h("tr", {}, ["g_time", "g_who", "g_to", "g_result"].map((k) => h("th", {}, t(k))))),
      h("tbody", {}, list.map((c) => h("tr", {},
        h("td", { className: "small" }, when(c.time)),
        h("td", {}, c.device || c.ip, c.device && h("div", { className: "dim small mono" }, c.ip)),
        h("td", { className: "mono" }, c.to),
        h("td", { className: "small" + (c.denied || c.error ? " err" : "") },
          c.denied ? t("g_denied") : c.error ? c.error : t(c.seconds < 0 ? "g_open" : "g_done", bytes(c.bytes), Math.max(1, Math.round(c.seconds)))))))))
      : h("p", {}, t("g_none"))], null);
  $("dialog").classList.add("wide");
}

/* Checks */

const bridgeTitle = (b) => b.name || `${sideOf(b.from).name} → ${sideOf(b.to).name} ${b.targetHost || b.subnets.join(", ")}`;
const TITLES = {
  profile: (p) => p.name, bridge: bridgeTitle, site: (s) => s.name || s.host,
  forward: (f) => f.name || `${f.listenPort} → ${f.targetHost}:${f.targetPort}`,
  apps: () => "",
};
const LISTS = { profile: "profiles", bridge: "bridges", site: "sites", forward: "forwards" };

function stepText(s) {
  let detail = s.detail || "";
  if (s.key === "listen" && STRINGS.en["e_" + detail]) detail = t("e_" + detail, "");
  if (s.key === "device" && detail) detail = t("d_seen", when(detail));
  if (s.key === "net" && !detail) detail = t("sys_any");
  if (s.key === "net" && (isSystem(detail) || detail === ANY)) detail = sideOf(detail).name;
  return t(`d_${s.key}_${s.code}`, detail);
}
const steps = (r) => h("ol", { className: "steps" }, r.steps.map((s) => h("li", { className: s.state },
  h("span", { "aria-hidden": "true" }, { ok: "✓", warn: "!", fail: "✕" }[s.state]), h("span", {}, stepText(s)))));
const verdict = (r) => r.steps.some((s) => s.state === "fail") ? "fail" : r.steps.some((s) => s.state === "warn") ? "warn" : "ok";
const verdictPill = (r) => h("span", { className: "pill " + { ok: "ok", warn: "warn", fail: "bad" }[verdict(r)] }, t("v_" + verdict(r)));

async function checkDialog(title, request) {
  const box = h("div", {}, h("p", { className: "dim" }, t("pinging")));
  dialog(title, [box], null);
  try { box.replaceChildren(steps(await request)); }
  catch (e) { box.replaceChildren(h("p", { className: "err" }, e.message)); }
}
const checkOne = (kind, x) => x.enabled ? checkDialog(TITLES[kind](x), api("check", { kind, id: x.id })) : toast(t("d_disabled"));

const checkOpen = new WeakMap(); // reports that the user folded or unfolded
let reports = null, checking = false, checkedAt;
async function checkAll() {
  checking = true;
  render();
  try { reports = await api("check/all", {}); checkedAt = new Date(); }
  catch (e) { toast(e.message); }
  checking = false;
  render();
}

function checkPage() {
  // What was removed since the check is no longer interesting.
  const found = (reports || []).map((r) => [r, r.kind === "apps" ? state.allApps : r.kind === "profile" ? netFor(r.id) : state[LISTS[r.kind]].find((x) => x.id === r.id)]).filter(([, x]) => x);
  const bad = found.filter(([r]) => verdict(r) === "fail").length;
  const order = { fail: 0, warn: 1, ok: 2 };
  return h("div", { className: "page", "data-scroll": "check" },
    title("check", "", "check"),
    whySection(),
    h("div", { className: "row" }, h("div", { className: "grow" }, h("h2", {}, t("c_all_h")), h("p", { className: "dim small" }, t("c_t"))),
      h("button", { onclick: checkAll, disabled: checking }, t(checking ? "pinging" : "c_all"))),
    reports && h("div", { className: "note " + (bad ? "bad" : "") }, !found.length ? t("c_none") : bad ? t("c_bad", bad, found.length) : t("c_good"), " ", h("span", { className: "dim small" }, when(checkedAt))),
    h("div", { className: "list" }, found.sort(([a], [b]) => order[verdict(a)] - order[verdict(b)]).map(([r, x]) =>
      h("details", { className: "item", open: checkOpen.get(r) ?? verdict(r) !== "ok", ontoggle: (e) => checkOpen.set(r, e.target.open) },
        h("summary", { className: "row" }, h("span", { className: "grow" }, h("span", { className: "dim" }, t("c_" + r.kind) + " "), h("strong", {}, TITLES[r.kind](x))), verdictPill(r)),
        steps(r)))),
    conflictsSection());
}

/* Why an address does not open */

const why = { text: "", net: "", busy: false, answer: null };
async function askWhy(net = "") {
  if (why.busy || !why.text.trim()) return $("why-text")?.focus();
  Object.assign(why, { net, busy: true, answer: null, error: "" });
  render();
  try { why.answer = { ...await api("why", { address: why.text, net }), text: why.text.trim(), at: new Date() }; }
  catch (e) { why.error = e.message; }
  why.busy = false;
  render();
}
const whyFor = (address, net) => { go("check"); why.text = address; askWhy(net); };

// whyCause is the first thing that is wrong, or null.
function whyCause(w) {
  const seen = w.steps.some((s) => s.key === "port" && s.state === "ok");
  return w.steps.find((s) => s.state === "fail") || w.steps.find((s) => s.state === "warn" && !(s.key === "path" && (seen || w.open.length))) || null;
}
function whyText(w, s) {
  if (s.key === "net" && w.net && s.code !== "error") return t("d_net_" + s.code, sideOf(w.net).name);
  if (s.key === "access" && s.code === "off" && !far && host.browser) return t("d_access_browser");
  return stepText(s);
}

// whyHelp are the buttons that remove the cause.
function whyHelp(w, s) {
  const n = w.net && netFor(w.net), list = [], add = (label, onclick) => list.push([label, onclick]);
  const again = async (job) => {
    await job;
    // A network needs a moment to connect.
    for (let i = 0; i < 10; i++) {
      await refresh(true);
      if (w.net && netFor(w.net)?.state !== "starting") break;
      await new Promise((done) => setTimeout(done, 1000));
    }
    askWhy(w.net);
  };
  if (s?.key === "net") {
    if (s.code === "off" && n?.p) add(t("st_turn_on"), () => again(act("profile/enable", { id: n.p.id, enabled: true })));
    else if (s.code === "login" && n?.p?.authURL) add(t("login"), () => openURL(n.p.authURL));
    else add(t("w_to_net"), () => showNetwork(w.net));
  } else if (s?.key === "find") add(t("w_to_devices"), () => showDevices(n?.id || ""));
  else if (s?.key === "access" && !far) {
    if (s.code === "off" && state.allApps.supported) add(t("w_apps"), () => again(setApps(true)));
    else if (s.code === "short") add(t("w_copy_name"), () => copy(s.detail));
    else if (s.code === "names") add(t("access"), () => go("access"));
    else if (s.code === "taken") { const c = state.conflicts.find((x) => x.id === w.conflict); c && add(t("x_solve"), () => solveConflict(c)); }
  } else if (s?.key === "web" && s.code === "nohttps") add(t("w_plain"), () => openURL(w.url.replace(/^https/, "http")));
  if (!s && w.url && !far) add(t("w_open"), () => openURL(w.url));
  const name = w.host.includes(":") ? `[${w.host}]` : w.host;
  if (!far && !w.url && (!s || s.key === "port")) for (const p of w.open) {
    if (p === 22 || p === 3389) host.window && n && list.push([t("connect") + (p === 22 ? " (SSH)" : " (RDP)"), () => connectForm({ name: w.host, host: w.host, os: p === 3389 ? "windows" : "linux", net: n })]);
    else if (![445, 554, 5900].includes(p)) add(t("w_open_port", p), () => openURL(`${p === 443 || p === 8443 ? "https" : "http"}://${name}:${p}`));
  }
  return list.slice(0, 4).map(([label, onclick], i) => h("button", { className: i ? "" : "primary", onclick }, label));
}

function whyAnswer(w) {
  const s = whyCause(w), look = !s ? "good" : s.state === "fail" ? "bad" : "warn";
  const head = s ? whyText(w, s) : t(w.net ? "w_good" : "w_good_net", w.net && sideOf(w.net).name);
  const open = w.open.length ? t("w_ports", w.open.join(", ")) : "";
  const all = [w.text, head, open, "", ...w.steps.map((x) => `${{ ok: "✓", warn: "!", fail: "✕" }[x.state]} ${whyText(w, x)}`)].filter((x, i) => x || i === 3).join("\n");
  return [
    w.nets.length > 1 && h("div", { className: "choices" }, h("span", { className: "dim small" }, t("w_nets")),
      w.nets.map((id) => h("button", { className: "choice", "aria-pressed": String(id === w.net), onclick: () => askWhy(id) }, sideOf(id).name))),
    h("div", { className: "note " + look, role: "status" }, h("p", {}, h("strong", {}, head)), open && h("p", {}, open),
      h("div", { className: "row wrap" }, whyHelp(w, s), h("button", { onclick: () => askWhy(why.net) }, t("w_again")), h("button", { onclick: () => copy(all) }, t("w_copy")))),
    h("div", { className: "item" }, h("ol", { className: "steps" }, w.steps.map((x) => h("li", { className: x.state },
      h("span", { "aria-hidden": "true" }, { ok: "✓", warn: "!", fail: "✕" }[x.state]), h("span", {}, whyText(w, x)))))),
  ];
}

function whySection() {
  return h("section", { className: "why" }, h("h2", {}, t("why_title")),
    h("form", { className: "row", onsubmit: (e) => { e.preventDefault(); askWhy(); } },
      h("input", { type: "text", id: "why-text", className: "grow", autocomplete: "off", spellcheck: false, placeholder: t("w_place"), "aria-label": t("why_title"), value: why.text, oninput: (e) => { why.text = e.target.value; } }),
      h("button", { className: "primary", disabled: why.busy }, t(why.busy ? "w_busy" : "w_ask"))),
    why.error ? h("p", { className: "err" }, why.error) : why.busy ? h("p", { className: "dim" }, t("w_busy_t")) : why.answer ? whyAnswer(why.answer) : h("p", { className: "dim small" }, t("w_t")));
}

/* Modes */

const PARTS = [["profile", "profiles"], ["bridge", "bridges"], ["site", "sites"], ["forward", "forwards"]];
const LABEL = { profile: "networks", bridge: "bridges", site: "sites", forward: "ports" };
// The part of a mode for VPNs of the system. Older modes have none and leave
// them alone.
const modeVPNs = () => (host.vpn?.vpns || []).filter((x) => !x.fixed);
// Modes from before the switch of Tailscale's own program say nothing about it
// and leave it alone. A newer one tells with a minus that it has to be off.
const inMode = (m, x) => m.vpns.includes(x.id) || x.system && !m.vpns.includes("-" + x.id) && x.on;
const modeActive = (m) => PARTS.every(([, list]) => state[list].every((x) => x.enabled === (m[list] || []).includes(x.id)))
  && (!m.vpns || modeVPNs().every((x) => x.on === inMode(m, x)));

async function applyMode(m) {
  await act(host.vpn ? "host/mode" : "mode/apply", { id: m.id }, t("m_on", m.name));
  if (host.window && state.bridges.some((b) => b.state === "permit")) permit();
}

function modesTile() {
  return h("section", { className: "tile" }, h("div", { className: "row" }, h("h2", {}, t("modes")), about("modes"), h("span", { className: "grow" }), h("button", { className: "small", onclick: () => modeForm() }, t("add"))),
    !state.modes.length && h("p", { className: "dim small" }, t("no_modes_t")),
    state.modes.map((m) => h("div", { className: "line" }, dot(modeActive(m) ? "on" : "off"), h("button", { className: "link cut", title: t("edit"), onclick: () => modeForm(m) }, m.name),
      h("span", { className: "grow" }), modeActive(m) ? h("span", { className: "dim small" }, t("m_active")) : h("button", { className: "small", onclick: () => applyMode(m) }, t("m_apply")))));
}

function modeForm(m) {
  const pick = (list, x, label, on) => h("label", {}, h("input", { type: "checkbox", name: list, value: x.id, checked: on }), label);
  const part = (label, picks) => picks.length > 0 && h("div", { className: "field" }, h("span", {}, t(label)), h("div", { className: "picks" }, picks));
  const parts = PARTS.map(([kind, list]) => [LABEL[kind], state[list].map((x) => [x, pick(list, x, TITLES[kind](x), m ? !!m[list]?.includes(x.id) : x.enabled)])]);
  // All networks together, whoever runs them.
  parts[0][1].push(...modeVPNs().map((x) => [x, pick("vpns", x, x.name, m?.vpns ? inMode(m, x) : x.on)]));
  parts[0][1].sort(([a], [b]) => (a.name || "").localeCompare(b.name || ""));
  dialog(t(m ? "m_title" : "m_title_new"), [
    field(t("f_name"), text("name", m?.name, { required: true, placeholder: t("f_name_ph") })),
    h("p", { className: "dim small" }, t("m_h")),
    parts.map(([label, list]) => part(label, list.map(([, e]) => e))),
  ], (d) => {
    // What is not there right now stays in the mode.
    const away = (m?.vpns || []).filter((id) => !modeVPNs().some((x) => x.id === id.replace(/^-/, "")));
    const chosen = d.getAll("vpns"), without = modeVPNs().filter((x) => x.system && !chosen.includes(x.id)).map((x) => "-" + x.id);
    return api("mode/save", { id: m?.id ?? "", name: d.get("name"), ...Object.fromEntries(PARTS.map(([, list]) => [list, d.getAll(list)])), vpns: host.vpn ? [...chosen, ...without, ...away] : m?.vpns ?? null });
  }, m && removeButton(m.name, "mode/remove", m.id));
}

/* Backup */

async function saveBackup() {
  try {
    const name = `network-mesh-${new Date().toLocaleDateString("sv")}.json`;
    const text = JSON.stringify(await api("backup"), null, 2);
    if (host.window) {
      const { path } = await api("host/save", { name, text });
      if (path) toast(t("a_saved", path));
      return;
    }
    const a = h("a", { href: URL.createObjectURL(new Blob([text], { type: "application/json" })), download: name });
    a.click();
    setTimeout(() => URL.revokeObjectURL(a.href), 60000);
  } catch (e) { toast(e.message); }
}

async function loadBackup() {
  const restore = (text) => {
    if (!text) return;
    let copy = {};
    try { copy = JSON.parse(text).config || {}; } catch { /* the program says that this is no copy */ }
    const local = (host) => /^(127\.|::1$)/.test(host);
    const open = [...copy.bridges || [], ...(copy.forwards || []).filter((f) => !local(f.listenHost))].filter((x) => x.enabled).map((x) => `«${x.name || x.listenPort || x.targetHost || x.kind}»`);
    const f = dialog(t("a_load"), [h("p", {}, t("a_load_t")),
      open.length > 0 && check("open", false, t("a_open"), t("a_open_h", open.join(", ")))],
    (d) => api("backup/import", { text, open: d.has("open") }));
    f.querySelector(".actions .primary").textContent = t("a_load");
  };
  try {
    if (host.window) return restore((await api("host/pick", {})).text);
    const input = h("input", { type: "file", accept: ".json", onchange: async () => restore(await input.files[0]?.text()) });
    input.click();
  } catch (e) { toast(e.message); }
}

/* Access: how programs of this computer reach the networks */

const appsLook = () => ({ on: state.allApps.names === "blocked" ? "error" : state.allApps.names === "ok" ? "on" : "wait", off: "off", error: "error" })[state.allApps.state] || "wait";
async function setApps(enabled, remove) {
  try {
    await api("allapps", { enabled, remove: !!remove });
    await refresh(true);
    if (host.window && (enabled ? state.allApps.state === "permit" : remove && state.net.pending)) await permit();
  } catch (e) { toast(e.message); refresh(true); }
}
const appsToggle = (id) => {
  const e = toggle(id, state.settings.allApps, (on) => setApps(on), t("a_all"));
  e.disabled = asking;
  return e;
};
const browserToggle = (id) => {
  const e = toggle(id, host.browser, (on) => setHost("browser", on), t("a_browser"));
  e.disabled = moving !== "";
  return e;
};

function accessPage() {
  const trouble = state.proxyErr || state.forwards.some((f) => f.enabled && f.state === "error");
  return h("div", { className: "page", "data-scroll": "access" },
    title("access", t("a_t"), "access"),
    leftover(),
    h("div", { className: "ways" }, programsSection(!far && togetherRow()), !far && host.lock && lockSection(), state.allApps.supported && appsSection(),
      fold("access", t("a_pro"), state.sites.length + state.forwards.length, trouble, sitesSection(), portsSection())));
}

// expert is the switch in the settings that has everything open at once.
const expert = () => !!(own || state)?.settings.expert;
const folds = {};
const setExpert = (on) => {
  for (const k in folds) delete folds[k];
  act("settings", { ...state.settings, expert: on }, t("s_saved"));
};
// fold holds what only experienced users need. n says how much there is.
const fold = (id, name, n, wanted, ...kids) => h("details", { className: "fold", id: "fold-" + id, open: folds[id] ?? !!(expert() || wanted), ontoggle: (e) => { if (e.target.isConnected) folds[id] = e.target.open; } },
  h("summary", {}, h("strong", {}, t("pro")), ": ", name, n > 0 && ` (${n})`), h("div", {}, kids));

const way = (name, look, sw, text, ...rest) => h("section", { className: "way" },
  h("div", { className: "row" }, dot(look), h("h2", { className: "grow" }, name), sw), h("p", { className: "dim" }, text), rest);

function appsSection() {
  const a = state.allApps;
  const nets = state.profiles.filter((p) => p.state === "on" && !a.other.includes(p.id));
  const p = nets.find((n) => n.peers.some((d) => d.online)) || nets[0], d = p?.peers.find((x) => x.online) || p?.peers[0];
  const row = (value, text) => h("tr", {}, h("td", {}, copyable(h("span", { className: "mono" }, value), value)), h("td", { className: "dim small" }, text));
  const routed = state.profiles.filter((n) => n.state === "on" && n.acceptRoutes).flatMap((n) => n.peers.flatMap((x) => x.routes.filter((r) => !r.includes(":")).map((r) => [n, x, r])));
  const net = routed[0], sample = net && net[2].split("/")[0].replace(/\.0$/, ".10");
  const opened = (r) => state.bridges.some((b) => b.kind === "subnet" && isSystem(b.from) && b.subnets.includes(r));
  return way(t("a_all"), appsLook(), appsToggle("apps"), t("a_all_t"),
    a.state === "off" && !a.ready && h("p", { className: "small" }, t("a_password")),
    a.state === "permit" && h("div", { className: "note warn" }, t("a_permit_t"), permitRow("permit")),
    a.state === "error" && h("div", { className: "note bad" }, t("a_error", a.error), host.window && h("div", { className: "row" }, h("button", { disabled: asking, onclick: () => permit(true) }, t("a_repair")))),
    a.state === "on" && [
      a.names === "wait" && h("div", { className: "note" }, t("a_names_wait")),
      a.names === "ok" && a.byFile && h("div", { className: "note" }, t("a_names_file")),
      a.names === "blocked" && h("div", { className: "note bad" }, t(a.why ? "a_names_" + a.why : "a_names_blocked"),
        a.guards?.length > 0 && [h("p", {}, t("a_names_guard", a.guards.join(", "))), h("div", { className: "copy" }, h("code", { className: "mono" }, state.exe), h("button", { onclick: () => copy(state.exe) }, t("copy")))],
        !a.why && host.window && h("div", { className: "row" }, h("button", { disabled: asking, onclick: () => permit(true) }, t("a_repair")))),
      a.names === "ok" && d && h("details", { open: expert() }, h("summary", {}, t("a_how")), h("div", { className: "how" },
        h("table", { className: "names" }, h("tbody", {},
          d.dns && row(d.dns, t("a_full")),
          a.noShort ? row(d.name + ".tsm", t("a_short_tsm")) : row(d.name, t("a_short")),
          row(`${d.name}.${p.alias}.tsm`, t("a_alias", p.name)),
          net && !a.byFile && row(`${sample}.${net[0].alias}.tsm`, t("a_routed", net[1].name)),
          d.addr && row(d.addr, t("a_addr")))),
        h("p", { className: "small dim" }, t("a_example"), " ", h("code", { className: "mono" }, `ssh user@${d.dns || d.name}`)))),
      a.other.length > 0 && h("div", { className: "note" }, t("a_other", a.other.map((id) => netOf(id)?.name).filter(Boolean).join(", "))),
      net && state.net.supported && h("details", {}, h("summary", {}, t("a_nets", new Set(routed.map(([n, , r]) => n.id + r)).size)), h("div", {}, h("p", { className: "small dim" }, t("a_nets_t")),
        h("div", { className: "nets" }, routed.map(([n, x, r]) => h("div", { className: "line" }, h("span", { className: "mono" }, r), h("span", { className: "dim small grow cut" }, `${x.name}, ${n.name}`),
          opened(r) ? h("span", { className: "small dim" }, t("a_net_open")) : h("button", { className: "small", onclick: () => saveBridge({ id: "", name: "", kind: "subnet", from: ANY, to: n.id, subnets: [r], proto: "tcp", enabled: true }).catch((e) => toast(e.message)) }, t("open"))))))),
    ],
    a.state === "off" && a.ready && h("div", { className: "row wrap" }, h("span", { className: "small dim" }, t("a_ready")), h("button", { className: "small", disabled: asking, onclick: () => setApps(false, true) }, t("a_remove"))));
}

function browserNote() {
  if (host.browser) return h("div", { className: "note" }, t("w_ready"));
  if (host.canProxy) return h("div", { className: "note warn" }, t("w_off"));
  const pac = `http://127.0.0.1:${state.settings.proxyPort}/proxy.pac`;
  return h("div", { className: "note warn" }, t("w_manual"),
    h("div", { className: "copy", style: "margin-top:9px" }, h("code", { className: "mono" }, pac), h("button", { onclick: () => copy(pac) }, t("copy"))));
}

function sitesSection() {
  return way(t("a_browser"), host.canProxy ? (host.browser ? "on" : "off") : state.settings.proxyEnabled ? "on" : "off", host.canProxy ? browserToggle("browser") : "", t("a_browser_t"),
    !host.canProxy && browserNote(),
    host.canProxy && !host.browser && state.sites.length > 0 && state.allApps.state !== "on" && browserNote(),
    h("div", { className: "row" }, h("h3", { className: "grow" }, t("sites")), about("sites"), h("button", { disabled: !firstNet(), onclick: () => siteForm() }, t("add_site"))),
    !state.sites.length ? h("p", { className: "dim small" }, t("no_sites_t")) :
    h("div", { className: "list" }, state.sites.map((s) => {
      const st = !s.enabled ? "off" : [s.profile, s.backup].some((id) => id && sideOf(id).state === "on") ? "on" : "waiting";
      return h("div", { className: "item" + (s.enabled ? "" : " off") },
        h("div", { className: "row wrap" },
          h("div", { className: "path" }, h("span", { className: "mono" }, s.host), h("span", { className: "arrow" }, "→"), netName(s.profile)),
          h("div", { className: "acts" }, st !== "on" && pill(st, "l_"),
          h("button", { className: "quiet", onclick: () => checkOne("site", s) }, t("ping")),
          h("button", { className: "quiet", onclick: () => openURL(s.url) }, t("open")),
          h("button", { className: "quiet", onclick: () => siteForm(s) }, t("edit")),
          toggle("site-" + s.id, s.enabled, (on) => act("site/save", { ...s, enabled: on }), s.name || s.host))),
        h("div", { className: "meta small dim" }, s.name && h("strong", {}, s.name), s.backup && h("span", {}, t("w_spare", sideOf(s.backup).name)), s.allApps && state.settings.allApps && h("span", {}, t("w_all_on"))));
    })));
}

function siteForm(s, preset) {
  const v = { profile: firstNet(), enabled: true, ...preset, ...s };
  const url = text("url", v.url, { required: true, placeholder: "https://site.example.com" });
  const net = sideSelect("profile", v.profile, "one");
  // The name often tells the network already.
  net.addEventListener("change", () => { net.touched = true; });
  url.addEventListener("input", () => {
    const host = url.value.replace(/^\w+:\/\//, "").split(/[/:?]/)[0].toLowerCase();
    const p = state.profiles.find((p) => p.lastSuffix && host.endsWith("." + p.lastSuffix));
    if (p && !s && !preset && !net.touched) net.value = p.id;
  });
  dialog(t(s ? "w_title" : "w_title_new"), [
    field(t("w_url"), url, t("w_url_h")),
    field(t("w_net"), net),
    networks().length > 1 && field(t("w_backup"), sideSelect("backup", v.backup ?? "", "one", undefined, t("w_no_backup")), t("w_backup_h")),
    field(t("b_name"), text("name", v.name)),
    host.canProxy && !host.browser && check("browser", true, t("w_browser"), t("w_browser_h")),
    state.settings.allApps && check("allApps", !!v.allApps, t("w_all"), t("w_all_h")),
  ], async (d) => {
    await api("site/save", { id: s?.id ?? "", name: d.get("name"), url: d.get("url"), profile: d.get("profile"), backup: d.get("backup") && d.get("backup") !== d.get("profile") ? d.get("backup") : "", allApps: state.settings.allApps ? d.has("allApps") : !!v.allApps, enabled: v.enabled });
    page = "access";
    if (d.has("browser")) await api("host/browser", { enabled: true }).catch((e) => toast(e.message));
    if (d.has("allApps") && !v.allApps && host.window) { await refresh(true); if (state.net.pending) permit(); }
  }, s && removeButton(TITLES.site(s), "site/remove", s.id));
}

/* Local ports */

function portsSection() {
  return way(t("ports"), state.forwards.some((f) => f.enabled) ? "on" : "off", [about("ports"), h("button", { disabled: !firstNet(), onclick: () => portForm() }, t("add_port"))], t("ports_t"),
    state.forwards.length > 0 && h("div", { className: "list" }, state.forwards.map((f) => {
      const local = `${f.listenHost.includes(":") ? `[${f.listenHost}]` : f.listenHost}:${f.listenPort}`;
      return h("div", { className: "item" + (f.enabled ? "" : " off") },
        h("div", { className: "row wrap" },
          h("div", { className: "path" },
            h("span", { className: "mono" }, `${local} ${f.proto.toUpperCase()}`),
            h("span", { className: "arrow" }, "→"), netName(f.profile), h("span", { className: "mono" }, `${f.targetHost}:${f.targetPort}`)),
          h("div", { className: "acts" }, pill(f.state, "l_"),
          h("button", { className: "quiet", onclick: () => checkOne("forward", f) }, t("ping")),
          h("button", { className: "quiet", onclick: () => copy(local) }, t("copy")),
          h("button", { className: "quiet", onclick: () => portForm(f) }, t("edit")),
          toggle("fw-" + f.id, f.enabled, (on) => act("forward/save", { ...f, enabled: on }), f.name || local))),
        h("div", { className: "meta small dim" }, f.name && h("strong", {}, f.name), usage(f)));
    })));
}

function portForm(f, preset) {
  const v = { profile: firstNet(), proto: "tcp", listenHost: "127.0.0.1", enabled: true, ...preset, ...f };
  const host = text("targetHost", v.targetHost, { required: true, placeholder: "nas" });
  host.setAttribute("list", "port-targets");
  const lists = h("span", { hidden: true }, targets("port-targets", v.profile));
  const local = port("listenPort", v.listenPort);
  const remote = port("targetPort", v.targetPort);
  // Most people want the same number on both sides.
  remote.addEventListener("input", () => { if (!f && !local.touched) local.value = remote.value; });
  local.addEventListener("input", () => { local.touched = true; });
  dialog(t(f ? "p_title" : "p_title_new"), [
    field(t("p_net"), sideSelect("profile", v.profile, "one", (e) => lists.replaceChildren(targets("port-targets", e.target.value)))),
    h("div", { className: "two port" }, field(t("b_target"), host), field(t("b_port"), remote)), lists,
    h("div", { className: "two" }, field(t("p_listen"), local), field(t("b_proto"), select("proto", v.proto, [["tcp", "TCP"], ["udp", "UDP"]]))),
    field(t("b_name"), text("name", v.name)),
    h("details", { open: v.listenHost !== "127.0.0.1" }, h("summary", {}, t("f_more")), h("div", {}, field(t("p_host"), text("listenHost", v.listenHost), t("p_host_h")))),
  ], async (d) => {
    await api("forward/save", {
      id: f?.id ?? "", name: d.get("name"), profile: d.get("profile"), proto: d.get("proto"), listenHost: d.get("listenHost"),
      listenPort: +d.get("listenPort"), targetHost: d.get("targetHost"), targetPort: +d.get("targetPort"), enabled: v.enabled,
    });
    page = "access";
  }, f && removeButton(TITLES.forward(f), "forward/remove", f.id));
}

/* Updates */

let later = ""; // the version that the user does not want to hear about now
function updateNote(r, canHide) {
  const busy = host.update.busy || updating;
  return h("div", { className: "note update" }, h("strong", { className: "grow" }, t("u_new", r.version)),
    h("div", { className: "row" },
      r.canInstall && h("button", { className: "primary", disabled: busy, onclick: installUpdate }, t(busy ? "u_busy" : "u_install")),
      r.notes && h("button", { onclick: () => showNext(r) }, t("u_notes")),
      !r.canInstall && h("button", { onclick: () => openURL(r.page) }, t("u_page")),
      canHide && !busy && h("button", { className: "quiet", onclick: () => { later = r.version; render(); } }, t("u_later")),
      busy && h("span", { className: "dim small" }, t("u_busy_h"))));
}
let updating = false;
async function installUpdate() {
  updating = true;
  render();
  await act("host/update", { install: true });
  updating = false;
  render();
}
async function checkUpdate() {
  try {
    await api("host/update", {});
    await refresh(true);
    if (!host.update.new) toast(t("u_none"));
  } catch (e) { toast(e.message); }
}

/* Settings */

async function setHost(key, on) {
  moving = key;
  render();
  await act("host/" + key, { enabled: on }, t("s_saved"));
  moving = "";
  refresh(true);
}

const MAIL = "ChessPlayerSedoy@gmail.com", CODE = "https://github.com/BlackKostia/Network_Mesh";

// showReport shows everything that would go to the developer. The user sends it,
// not the program.
async function showReport(error) {
  let text;
  try { ({ text } = await api("report")); } catch (e) { return toast(e.message); }
  if (error instanceof Error) text += `\n\n${error.message}\n${error.stack}`;
  const pre = h("pre", { className: "mono", tabIndex: 0 }, text);
  dialog(t("i_report"), [h("p", {}, t("rp_t")), pre], null, [
    h("button", { type: "button", onclick: () => copy(text) }, t("copy")),
    h("button", { type: "button", onclick: () => openURL(CODE + "/issues/new") }, t("rp_github"))]);
  $("dialog").classList.add("wide");
}

// showNotices names the works of others in the program, with their licenses.
async function showNotices() {
  let l;
  try { l = await api("notices"); } catch (e) { return toast(e.message); }
  dialog(t("i_parts"), [h("p", {}, t("i_parts_t")), h("p", { className: "dim small" }, t("i_marks")),
    h("div", { className: "notices" }, l.parts.map((p) => {
      const body = h("div", {});
      return h("details", { ontoggle: (e) => { if (e.target.open && !body.firstChild) body.append(...p.texts.map((i) => h("pre", { tabIndex: 0 }, l.texts[i]))); } },
        h("summary", {}, h("span", { className: "grow cut", title: p.name + " " + (p.version || "") }, p.name), h("span", { className: "dim small" }, p.license)), body);
    }))]);
  $("dialog").classList.add("wide");
}

// aboutProgram tells the version, who makes the program and where its code is.
// wordmark is the name as it is drawn next to the icon. In texts it is plain letters.
const wordmark = () => h("div", { className: "wordmark", role: "img", ariaLabel: "Netmost" });

function aboutProgram(watch) {
  const link = (text, url) => h("button", { className: "link", title: url, onclick: () => openURL(url) }, text);
  const u = host.update;
  return h("section", { id: "about" }, h("h2", {}, t("i_t")),
    h("div", { className: "row" }, h("img", { src: "icon.png", width: 48, height: 48, alt: "" }),
      h("div", {}, wordmark(), u && h("div", { className: "dim small" }, t("u_title", u.version)))),
    h("dl", { className: "facts" },
      h("dt", {}, t("i_developer")), h("dd", {}, t("i_developer_who")),
      h("dt", {}, t("i_ideas")), h("dd", {}, t("i_ideas_who")),
      h("dt", {}, t("i_mail")), h("dd", {}, copyable(MAIL, MAIL)),
      h("dt", {}, "GitHub"), h("dd", {}, link("BlackKostia", "https://github.com/BlackKostia")),
      h("dt", {}, t("i_code")), h("dd", {}, link("github.com/BlackKostia/Network_Mesh", CODE)),
      h("dt", {}, t("i_license")), h("dd", {}, link("GNU GPL v3", CODE + "/blob/main/LICENSE")),
      h("dt", {}, t("i_parts")), h("dd", {}, h("button", { className: "link", onclick: showNotices }, t("i_parts_show")))),
    u?.new && updateNote(u.new),
    h("div", { className: "row wrap" },
      h("button", { onclick: showChanges }, t("u_notes")),
      u && !u.new && h("button", { onclick: checkUpdate }, t("u_check")),
      h("button", { onclick: showReport }, t("i_report"))),
    watch);
}

function settingsPage() {
  const s = state.settings;
  const set = (change) => act("settings", { ...s, ...change }, t("s_saved"));
  const opt = (key, label, hint) => h("label", { className: "check" }, toggle("set-" + key, s[key], (on) => key in s ? set({ [key]: on }) : setHost(key, on), label),
    h("span", {}, label, hint && h("div", { className: "dim small" }, hint)));
  // Moving to the service takes a while and may ask for a password.
  const hostOpt = (key, label, hint) => {
    const e = opt(key, label, moving === key ? t("s_moving") : hint);
    const box = e.querySelector("input");
    box.checked = !!host[key];
    box.disabled = moving !== "";
    return e;
  };
  const code = (title, value, hint) => h("div", { className: "field" }, h("span", {}, title),
    h("div", { className: "copy" }, h("code", { className: "mono" }, value), h("button", { onclick: () => copy(value) }, t("copy"))),
    hint && h("span", { className: "dim small" }, hint));
  const addr = `127.0.0.1:${s.proxyPort}`;
  return h("div", { className: "page", "data-scroll": "settings" },
    title("settings", "", "auto"),
    h("div", { className: "settings" },
      h("section", {}, h("h2", {}, t("s_look")),
        h("div", { className: "field", role: "group", "aria-label": t("s_theme") }, h("span", {}, t("s_theme")),
          h("div", { className: "row theme" }, ["", "light", "dark"].map((v) =>
            h("button", { id: "set-theme-" + v, className: "choice", "aria-pressed": String((s.theme || "") === v), onclick: () => set({ theme: v }) }, t("s_theme_" + v))))),
        h("label", { className: "field", style: "width:200px" }, h("span", {}, t("s_lang")),
          h("select", { id: "set-lang", onchange: (e) => set({ language: e.target.value }) },
            Object.entries(LANGUAGES).map(([v, l]) => h("option", { value: v, selected: v === s.language }, l))))),
      h("section", {}, h("h2", {}, t("s_start")),
        host.window && [
          host.os !== "darwin" && opt("keepRunning", t("s_keep"), t(host.tray ? "s_keep_h" : "s_keep_no")),
          h("label", { className: "check" }, toggle("set-ask", !s.quietQuit, (on) => set({ quietQuit: !on }), t("s_ask")),
            h("span", {}, t("s_ask"), h("div", { className: "dim small" }, t("s_ask_h")))),
          opt("notify", t("s_notify"), t("s_notify_h")),
          hostOpt("login", t("s_login"), t("s_login_h")),
          host.canServe && hostOpt("service", t("s_service"), t("s_service_h")),
          host.asks != null && hostOpt("asks", t("s_asks"), t("s_asks_h")),
        ],
        h("div", { className: "row" }, h("button", {
          onclick: () => state.settings.quietQuit ? quitNow() : askQuit(),
        }, t("s_quit")), h("span", { className: "dim small" }, t(host.service ? "s_quit_srv" : "s_quit_h")))),
      secretsSettings(),
      desktopSettings(),
      computersSettings(),
      h("section", {}, h("h2", {}, t("a_title")),
        h("div", { className: "row" }, h("button", { onclick: saveBackup }, t("a_save")), h("button", { onclick: loadBackup }, t("a_load"))),
        h("p", { className: "dim small" }, t("a_h")), h("p", { className: "dim small" }, t("s_data", state.dataDir))),
      aboutProgram(host.window && opt("updates", t("u_auto"), t("u_auto_h"))),
      h("section", {}, h("h2", {}, t("pro")),
        h("label", { className: "check" }, toggle("set-expert", !!s.expert, setExpert, t("s_expert")),
          h("span", {}, t("s_expert"), h("div", { className: "dim small" }, t("s_expert_h")))),
        h("h3", {}, t("s_proxy")), h("p", { className: "dim" }, t("s_proxy_t")),
        state.proxyErr && h("div", { className: "note bad", style: "margin:0" }, state.proxyErr),
        opt("proxyEnabled", t("s_proxy_on")),
        opt("allowDirect", t("s_direct"), t("s_direct_h")),
        h("label", { className: "field", style: "width:130px" }, h("span", {}, t("s_port")),
          h("input", { type: "number", id: "set-port", min: 1, max: 65535, value: s.proxyPort, "data-was": s.proxyPort, onchange: (e) => set({ proxyPort: Math.max(0, Math.min(65535, Math.trunc(+e.target.value))) }) })),
        s.proxyEnabled && [
          code(t("s_pac"), `http://${addr}/proxy.pac`, t("s_pac_h")),
          code(t("s_ssh"), `ssh -o ProxyCommand="${/\s/.test(state.exe) ? "network-mesh" : state.exe} nc %h %p" user@nas`),
        ])));
}

// Here, not in their own files: a window can change its size while the scripts still load.
addEventListener("resize", () => { drawMap(); drawChart(); });
document.addEventListener("visibilitychange", () => { if (!document.hidden) refresh(); });
// Ctrl+F goes to the search of the page, or of the devices, and Ctrl with a
// number to a page of the menu.
addEventListener("keydown", (e) => {
  if (!(e.ctrlKey || e.metaKey) || e.altKey || e.shiftKey || !state || document.querySelector("dialog[open]")) return;
  const p = MENU.filter(Boolean)[+e.key - 1];
  if (p && (!far || FAR_PAGES.includes(p))) go(p);
  else if (e.code === "KeyF") {
    if (!document.querySelector("#main .search")) go("devices", () => { deviceView = "list"; });
    document.querySelector("#main .search")?.focus();
  } else return;
  e.preventDefault();
});
render();
refresh();
// The next question waits for the answer, or a slow one would never count.
(async () => { for (;;) { await new Promise((done) => setTimeout(done, far ? 3000 : 1500)); await refresh(); } })();
