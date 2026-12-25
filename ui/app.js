"use strict";
let moving = "", state = null, host = {}, lastJSON = "", page = "home", selected = "", query = "", inNetwork = "", bridgeView = "list", lost = false, closed = false;
const pings = {}; // "<network> <ip>" -> text

const $ = (id) => document.getElementById(id);
const t = (key, ...args) => {
  const s = STRINGS[(own || state)?.settings.language || "uk"][key] ?? key;
  return s.replace(/\{(\d)\}/g, (_, i) => args[i]);
};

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

async function api(path, body) {
  const r = await fetch(apiPath(path), body === undefined ? {} : {
    method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body),
  });
  const data = await r.json().catch(() => { throw new Error(t("lost")); });
  if (!r.ok) throw Object.assign(new Error(data.code && t("e_" + data.code, data.detail) !== "e_" + data.code ? t("e_" + data.code, data.detail) : data.error), { code: data.code });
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
  if (closed) return;
  let text, next, around;
  const mine = ++asked;
  try {
    if (far) next = { sites: [], forwards: [], modes: [], reserves: [], conflicts: [], ...await api("state"), invites: [], programs: [], computers: own.computers };
    else {
      const r = await fetch("/api/state");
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
}

const netOf = (id) => state.profiles.find((p) => p.id === id);
const PILL = { on: "ok", login: "warn", approval: "warn", permit: "warn", noroute: "warn", error: "bad" };
const pill = (st, prefix) => h("span", { className: "pill " + (PILL[st] || "") }, t(prefix + st));
// The color of a dot always means the state, here and on the map: green works,
// yellow waits, red is broken, an empty ring is off.
const LOOK = { on: "on", off: "off", stopping: "off", error: "error" };
const look = (st) => LOOK[st] || "wait";
const dot = (st, extra) => h("span", { className: `dot ${look(st)} ${extra || ""}` });
const status = (st, ...text) => h("span", { className: "status small " + look(st) }, ...text);
const netName = (id) => h("span", { className: "netname" }, dot(sideOf(id).state, isSystem(id) && "sys"), h("span", { className: "cut" }, sideOf(id).name));

// A side of a bridge is one of our networks, or a network of this computer:
// "if:eth0", or "if:*" for all of them.
const ANY = "if:*";
const isSystem = (id) => id.startsWith("if:");
const sysKind = (name) => [
  [/^tailscale/i, "Tailscale"], [/^(wg|wireguard)/i, "WireGuard"], [/^zt/i, "ZeroTier"], [/^(tun|tap|ppp|openvpn)/i, "VPN"],
  [/^(docker|br-)/i, "Docker"], [/^(virbr|vmnet|vboxnet|vEthernet)/i, t("sys_vm")], [/^wl/i, "Wi-Fi"], [/^(en|eth)[a-z]*\d/i, "Ethernet"],
].find(([re]) => re.test(name))?.[1];
function sideOf(id) {
  if (!isSystem(id)) return netOf(id) || { id, name: "?", state: "off", ips: [], subnets: [] };
  if (id === ANY) return { id, name: far ? farName() : t("sys_any"), state: "on", ips: [], subnets: state.system.flatMap((n) => n.subnets) };
  const n = state.system.find((x) => x.id === id);
  const name = id.slice(3), kind = n?.kind || sysKind(name);
  return { ips: [], subnets: [], ...n, id, name: kind ? `${kind} (${name})` : name, state: n ? "on" : "off" };
}
const bytes = (n) => {
  const u = ["B", "KB", "MB", "GB", "TB"];
  let i = 0;
  while (n >= 1000 && i < 4) { n /= 1000; i++; }
  return (i ? n.toFixed(1) : n) + " " + u[i];
};

// The menu goes from what there is, over how to use it, to the rest.
const MENU = ["home", null, "networks", "devices", "vpn", null, "access", "bridges", null, "stats", "check", "settings", "help"];
const ICONS = {
  home: "M4 11l8-7 8 7v8a1 1 0 0 1-1 1h-5v-6h-4v6H5a1 1 0 0 1-1-1z",
  networks: "M12 4a2 2 0 1 0 0 4 2 2 0 0 0 0-4zM5 16a2 2 0 1 0 0 4 2 2 0 0 0 0-4zM19 16a2 2 0 1 0 0 4 2 2 0 0 0 0-4zM11 8l-5 8M13 8l5 8M7 18h10",
  devices: "M4 5h16v10H4zM9 19h6M12 15v4",
  vpn: "M12 3l7 3v5c0 5-3 8-7 10-4-2-7-5-7-10V6z",
  access: "M4 12h11M11 8l4 4-4 4M14 4h5v16h-5",
  bridges: "M3 18h18M6 18V7M18 18V7M6 8c3 6 9 6 12 0M2 12l4-4M22 12l-4-4",
  stats: "M4 4v16h16M8 16v-5M12.5 16V7M17 16v-8",
  check: "M3 12h4l3-7 4 14 3-7h4",
  settings: "M4 7h9M19 7h1M4 17h1M11 17h9M16 4.5v5M8 14.5v5",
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
    $("main").replaceChildren(...(far ? [farNote(), h("div", { className: "page" }, farWait())] : [h("div", { className: "page" }, empty(t("starting"), t("starting_t")))]));
    return;
  }
  // Redrawing must not disturb typing or scrolling.
  const active = document.activeElement, focus = active?.id;
  const place = $("main").contains(active) && !focus ? [...$("main").querySelectorAll(active.tagName)].indexOf(active) : -1;
  const caret = focus?.endsWith("search") ? document.activeElement.selectionStart : null;
  const scroll = [...document.querySelectorAll("[data-scroll]")].map((e) => [e.dataset.scroll, e.scrollTop]);

  document.documentElement.lang = state.settings.language;
  const todo = attention().length;
  $("nav").replaceChildren(
    h("div", { className: "brand row" }, h("img", { src: "icon.png", width: 26, height: 26, alt: "" }), "Network_Mesh"),
    computerSelect() || "",
    ...MENU.map((p) => !p ? h("hr") : p === "vpn" && !host.vpn || far && !FAR_PAGES.includes(p) ? "" :
      h("button", { id: "nav-" + p, "aria-current": page === p ? "page" : null, onclick: () => go(p) },
        icon(p), h("span", { className: "grow cut" }, t(p)), p === "home" && todo > 0 && h("span", { className: "count", title: t("h_todo") }, String(todo)))).filter(Boolean));

  const body = { home: homePage, networks: networksPage, devices: devicesPage, vpn: vpnPage, access: accessPage, bridges: bridgesPage, stats: statsPage, check: checkPage, settings: settingsPage, help: helpPage }[page]();
  const next = host.update?.new;
  $("main").replaceChildren(...[farNote(), lost && h("div", { className: "note bad" }, t("lost")), next && page !== "settings" && later !== next.version && updateNote(next, true), trialNote(), body].filter(Boolean));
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
  for (const p of state.profiles) {
    const days = p.keyEnds && (new Date(p.keyEnds) - Date.now()) / 864e5;
    if (p.state === "login") add(false, t("t_login", p.name), t("login"), () => openURL(p.authURL));
    else if (p.state === "approval") add(false, t("t_approval", p.name), t("t_show"), () => go("networks"));
    else if (p.state === "error") add(true, t("t_net", p.name), t("t_show"), () => go("networks"));
    else if (p.state === "on" && days && days < 7) add(false, t("t_key", p.name, new Date(p.keyEnds).toLocaleDateString(state.settings.language)), t("t_show"), () => go("networks"));
  }
  const a = state.allApps;
  if (!far && (a.state === "permit" || a.state === "error" || a.names === "blocked")) add(a.state !== "permit", t(a.state === "permit" ? "t_apps_permit" : a.state === "error" ? "t_apps_error" : "t_apps_names"), t("t_show"), () => go("access"));
  for (const b of state.bridges)
    if (["permit", "approval", "noroute", "error"].includes(b.state)) add(b.state === "error", t("t_bridge", bridgeTitle(b), t("l_" + b.state).toLowerCase()), t("t_show"), () => go("bridges", () => { bridgeView = "list"; }));
  for (const v of state.invites) if (v.state === "error") add(true, t("t_invite", inviteName(v)), t("t_show"), () => go("bridges", () => { bridgeView = "invites"; }));
  for (const c of state.conflicts.filter(conflictBad)) add(false, conflictText(c), t("x_solve"), () => conflictDialog(c));
  // A network that the user turned off is no trouble.
  const wanted = (w) => isSystem(w.net) || netOf(w.net)?.enabled;
  for (const x of state.reserves) if (x.enabled && (x.active > 0 ? wanted(x.ways[0]) : x.active < 0 && x.ways.some(wanted))) add(x.active < 0, x.active < 0 ? t("t_reserve_down", x.name) : t("t_reserve", x.name, sideOf(x.ways[x.active].net).name), t("t_show"), () => go("devices", () => { deviceView = "spare"; }));
  if (state.proxyErr && !far) add(true, t("proxy_err"), t("t_show"), () => go("settings"));
  return list;
}

function homePage() {
  const vpns = host.vpn?.vpns || [];
  if (!state.profiles.length && !vpns.length)
    return h("div", { className: "page", "data-scroll": "home" }, h("div", { className: "hero" },
      h("img", { src: "icon.png", width: 72, height: 72, alt: "" }), h("h1", {}, t("h_hello")), h("p", { className: "dim" }, t("h_hello_t")),
      h("div", { className: "row" }, primary(t("add_network"), () => networkForm()), h("button", { onclick: () => go("vpn") }, t("vpn")), h("button", { onclick: () => go("help") }, t("h_how")))), firstSteps());
  const on = state.profiles.filter((p) => p.state === "on"), todo = attention();
  const devices = on.reduce((n, p) => n + p.peers.filter((d) => d.online).length, 0);
  const starting = state.profiles.some((p) => p.state === "starting"), working = on.length + vpns.filter((x) => x.on).length;
  return h("div", { className: "page", "data-scroll": "home" },
    title("home", "", "start"),
    h("div", { className: "sum " + (todo.some((x) => x.bad) ? "error" : todo.length || starting ? "wait" : working ? "on" : "off") }, dot(todo.some((x) => x.bad) ? "error" : todo.length || starting ? "wait" : working ? "on" : "off"),
      h("div", { className: "grow" }, h("strong", {}, t(todo.length ? "h_attention" : starting ? "h_starting" : working ? "h_good" : "h_off")),
        h("div", { className: "dim small" }, t("h_count", working, state.profiles.length + vpns.length), state.profiles.length > 0 && t("h_online", devices))),
      on.length > 0 && h("button", { className: "quiet flows", title: t("stats"), onclick: () => go("stats") }, inOut(speed(on.reduce((n, p) => n + (p.in || 0), 0)), speed(on.reduce((n, p) => n + (p.out || 0), 0))))),
    todo.length > 0 && h("div", { className: "list todo" }, todo.map((x) => h("div", { className: "note row " + (x.bad ? "bad" : "warn") }, h("span", { className: "grow" }, x.text), h("button", { onclick: x.onclick }, x.label)))),
    state.profiles.length > 0 && !far && firstSteps(),
    h("div", { className: "tiles" },
      h("section", { className: "tile" }, h("div", { className: "row" }, h("h2", { className: "grow" }, t("networks")), h("button", { className: "quiet small", onclick: () => networkForm() }, t("add"))),
        state.profiles.map((p) => h("div", { className: "line" }, dot(p.state),
          h("button", { className: "link cut", title: p.name, onclick: () => p.state === "on" ? showDevices(p.id) : go("networks") }, p.name),
          h("span", { className: "dim small" }, p.state === "on" ? t("devices_n", p.peers.filter((d) => d.online).length, p.peers.length) : t("st_" + p.state)),
          toggle("home-" + p.id, p.enabled, (x) => act("profile/enable", { id: p.id, enabled: x }), p.name))),
        !state.profiles.length && h("p", { className: "dim small" }, t("h_no_networks"))),
      vpns.length > 0 && h("section", { className: "tile" }, h("div", { className: "row" }, h("h2", { className: "grow" }, t("vpn")), h("button", { className: "quiet small", onclick: () => go("vpn") }, t("t_show"))),
        vpns.map((x) => h("div", { className: "line" }, dot(vpnState(x), "sys"),
          h("button", { className: "link cut", title: x.name, onclick: () => go("vpn", () => { selected = x.id; }) }, x.name),
          h("span", { className: "dim small" }, x.name !== x.kind && x.kind), x.fixed ? h("span", { className: "dim small" }, t("v_fixed")) : vpnToggle(x, "home-vpn-")))),
      !far && h("section", { className: "tile" }, h("div", { className: "row" }, h("h2", { className: "grow" }, t("access")), h("button", { className: "quiet small", onclick: () => go("access") }, t("t_show"))),
        state.allApps.supported && h("div", { className: "line" }, dot(appsLook()), h("span", { className: "grow" }, t("a_all")), appsToggle("home-apps")),
        host.canProxy && h("div", { className: "line" }, dot(host.browser ? "on" : "off"), h("span", { className: "grow" }, t("a_browser")), browserToggle("home-browser")),
        h("div", { className: "line" }, dot(state.forwards.some((f) => f.enabled) ? "on" : "off"), h("span", { className: "grow" }, t("ports")), h("span", { className: "dim small" }, t("h_of", state.forwards.filter((f) => f.enabled).length, state.forwards.length)))),
      h("section", { className: "tile" }, h("div", { className: "row" }, h("h2", { className: "grow" }, t("bridges")), h("button", { className: "quiet small", onclick: () => go("bridges") }, t("t_show"))),
        state.bridges.slice(0, 6).map((b) => h("div", { className: "line" }, dot(bridgeLook(b)), h("span", { className: "grow cut", title: bridgeTitle(b) }, bridgeTitle(b)), h("span", { className: "dim small" }, t("l_" + b.state)))),
        !state.bridges.length && h("p", { className: "dim small" }, t("h_no_bridges"))),
      modesTile(), !far && computersTile()));
}

// firstSteps leads a new user until the networks can really be used.
function firstSteps() {
  const usable = state.allApps.state === "on" || host.browser || state.forwards.length > 0;
  const steps = [
    [state.profiles.length > 0, "1", () => networkForm()],
    [state.profiles.some((p) => p.state === "on"), "2", () => go("networks")],
    [usable, "3", () => go("access")],
  ];
  if (steps.every(([done]) => done)) return "";
  const now = steps.findIndex(([done]) => !done);
  return h("ol", { className: "first" }, steps.map(([done, n, onclick], i) => h("li", { className: done ? "done" : i === now ? "now" : "" },
    h("span", { className: "num", "aria-hidden": "true" }, done ? "✓" : n),
    h("div", { className: "grow" }, h("strong", {}, t("h_step" + n)), h("div", { className: "dim small" }, t("h_step" + n + "_t"))),
    i === now && state.profiles.length > 0 && h("button", { onclick }, t("t_show")))));
}

/* Networks */

// choose makes a line of the list open its details.
const choose = (id) => ({
  tabIndex: 0, id: "net-" + id, role: "button", "aria-pressed": String(id === selected),
  onclick: () => {
    selected = id;
    render();
    if (vpnInfo[id]?.id) loadVPN({ id }); // it may have changed elsewhere
  },
  onkeydown: pressed,
});
// pressed lets the keyboard press what only looks like a button.
const pressed = (e) => {
  if (e.key !== "Enter" && e.key !== " " || e.target !== e.currentTarget) return;
  e.preventDefault();
  e.currentTarget.click();
};

function networksPage() {
  const add = () => primary(t("add_network"), () => networkForm());
  if (!state.profiles.length)
    return h("div", { className: "page" }, empty(t("no_networks"), t("no_networks_t"), add()));
  return h("div", { className: "page", "data-scroll": "networks" },
    title("networks", t("n_t"), "networks", add()),
    h("div", { className: "list" }, state.profiles.map(networkCard)));
}

function networkCard(p) {
  const fact = (k, v) => v && h("div", {}, h("dt", {}, t(k)), h("dd", {}, v));
  const more = (cls, ...kids) => h("div", { className: "note " + cls }, kids);
  return h("div", { className: "item card " + look(p.state), id: "card-" + p.id },
    h("div", { className: "row wrap" },
      h("div", { className: "row grow" }, dot(p.state), h("h2", { className: "cut", title: p.name }, p.name), status(p.state, t("st_" + p.state))),
      h("div", { className: "acts" },
        p.state === "on" && h("button", { onclick: () => showDevices(p.id) }, t("n_devices", p.peers.length)),
        h("button", { className: "quiet", onclick: () => showLogs(p) }, t("logs")),
        h("button", { className: "quiet", onclick: () => networkForm(p) }, t("edit")),
        toggle("on-" + p.id, p.enabled, (on) => act("profile/enable", { id: p.id, enabled: on }), p.name))),
    p.state === "login" && more("warn", t("login_t"),
      h("div", { className: "row" }, primary(t("login"), () => openURL(p.authURL)), h("button", { onclick: () => copy(p.authURL) }, t("copy_link")))),
    p.state === "approval" && more("warn", t("approval_t")),
    p.state === "error" && more("bad", p.error),
    p.state === "starting" && p.health.length > 0 && more("warn", p.health.map((s) => h("p", {}, s))),
    p.state === "off" && h("p", { className: "dim small" }, t("off_t")),
    p.state === "on" && h("dl", { className: "brief" },
      fact("account", p.user), fact("tailnet", p.tailnet !== p.user && p.tailnet),
      fact("this_device", p.self && copyable(h("span", {}, p.self.split(".")[0]), p.self)),
      fact("address", p.ips[0] && copyable(h("span", { className: "mono" }, p.ips[0]), p.ips[0])),
      fact("x_traffic", h("button", { className: "link flows", title: t("stats"), onclick: () => go("stats", () => { statsRow = "n:" + p.id; }) }, inOut(speed(p.in || 0), speed(p.out || 0)))),
      fact("key_ends", p.keyEnds && new Date(p.keyEnds).toLocaleDateString(state.settings.language))));
}

/* Devices */

const showDevices = (id) => go("devices", () => { inNetwork = id; query = ""; deviceView = "list"; });
function devicesPage() {
  const nets = state.profiles.filter((p) => p.state === "on");
  const tab = (id) => h("button", { className: "choice", "aria-pressed": String(deviceView === id), onclick: () => { deviceView = id; render(); } }, t("dt_" + id));
  const tabs = (...more) => h("div", { className: "choices" }, tab("list"), tab("spare"), more.length > 0 && h("div", { className: "filters" }, more));
  if (deviceView === "spare") return h("div", { className: "page", "data-scroll": "spare" }, title("devices", "", "spare"), tabs(), spareView());
  if (!nets.length)
    return h("div", { className: "page" }, state.reserves.length > 0 && [title("devices", "", "devices"), tabs()], empty(t("dv_none"), t("dv_none_t"), primary(t("networks"), () => go("networks"))));
  if (!nets.some((p) => p.id === inNetwork)) inNetwork = "";
  const q = query.trim().toLowerCase();
  const found = nets.filter((p) => !inNetwork || p.id === inNetwork).flatMap((p) => p.peers.map((d) => [p, d]))
    .filter(([p, d]) => !q || [d.name, d.dns, d.os, d.user, d.addr || "", p.name, ...d.ips, ...d.routes].some((s) => s.toLowerCase().includes(q)))
    .sort(([, a], [, b]) => b.online - a.online || a.name.localeCompare(b.name));
  return h("div", { className: "page", "data-scroll": "devices" },
    title("devices", t(state.allApps.state === "on" ? "dv_t_apps" : "dv_t"), "devices"),
    tabs(
      nets.length > 1 && h("select", { id: "in-network", "aria-label": t("p_net"), onchange: (e) => { inNetwork = e.target.value; e.target.blur(); render(); } },
        [["", t("dv_all")], ...nets.map((p) => [p.id, p.name])].map(([id, name]) => h("option", { value: id, selected: id === inNetwork }, name))),
      h("input", { type: "text", id: "search", className: "search", placeholder: t("search"), "aria-label": t("search"), value: query, oninput: (e) => { query = e.target.value; render(); } })),
    found.length ? h("table", { className: "devices" },
      h("thead", {}, h("tr", {}, h("th", {}, t("device")), h("th", {}, t("address")), h("th", {}, t("connection")), h("th", {}))),
      h("tbody", {}, found.map(([p, d]) => deviceRow(p, d, !inNetwork && nets.length > 1))))
      : h("p", { className: "dim", style: "padding:26px 0" }, t(q || nets.some((p) => p.peers.length) && !inNetwork ? "nothing" : "no_devices")));
}

/* Other VPNs */

const vpnBusy = new Set();
const vpnError = {}; // why the last action failed, until the next one
async function vpnAct(id, path, body) {
  vpnBusy.add(id);
  delete vpnError[id];
  render();
  try { await api(path, body); }
  catch (e) {
    vpnError[id] = e.message;
    if (!host.vpn?.vpns?.some((x) => x.id === id)) toast(e.message);
    else { page = "vpn"; selected = id; } // the details show it
  }
  vpnBusy.delete(id);
  await refresh(true);
}

const trialBox = (x) => {
  const busy = vpnBusy.has(x.id);
  const confirm = (keep) => vpnAct(x.id, "host/vpnconfirm", { id: x.id, enabled: keep });
  return h("div", { className: "note warn" }, t("v_trial_t", x.trial),
    h("div", { className: "row" }, primary(t("v_keep"), () => confirm(true), busy), h("button", { disabled: busy, onclick: () => confirm(false) }, t("v_undo"))));
};
// trialNote reminds on the other pages, or the change would be undone unnoticed.
function trialNote() {
  const x = host.vpn?.vpns?.find((v) => v.trial > 0);
  if (!x || page === "vpn" && selected === x.id) return "";
  const box = trialBox(x);
  box.prepend(h("strong", {}, x.name + ". "));
  return box;
}
const vpnToggle = (x, prefix) => {
  const sw = toggle(prefix + x.id, x.on, (on) => vpnAct(x.id, "host/vpn", { id: x.id, enabled: on }), x.name);
  sw.disabled = vpnBusy.has(x.id);
  return sw;
};
const vpnState = (x) => vpnBusy.has(x.id) || x.trial ? "wait" : x.on ? "on" : "off";
function vpnPage() {
  const v = host.vpn || {}, list = v.vpns || [];
  const buttons = [
    v.hidden && h("button", { disabled: vpnBusy.has("scan"), onclick: () => vpnAct("scan", "host/vpnscan", {}) }, t("v_scan")),
    v.canImport && h("button", { disabled: vpnBusy.has("import"), title: t("v_import_h"), onclick: () => vpnAct("import", "host/vpnimport", {}) }, t("v_import"))];
  if (!list.length)
    return h("div", { className: "page" }, empty(t("v_empty"), t("v_empty_t"), h("div", { className: "row middle" }, buttons)));
  const x = list.find((y) => y.id === selected) || list[0];
  selected = x.id;
  return h("div", { className: "split" },
    h("div", { className: "side", "data-scroll": "side" },
      h("div", { className: "row top" }, h("h1", {}, t("vpn")), about("vpn")),
      list.map((x) => {
        const st = vpnState(x);
        return h("div", { className: "net " + st, ...choose(x.id) }, dot(st, "sys"), h("strong", { className: "cut" }, x.name), x.fixed ? h("span") : vpnToggle(x, "vpn-"),
          h("div", { className: "sub cut" }, status(st, t(x.trial ? "v_trial" : st === "wait" ? "v_wait" : x.fixed ? "v_fixed" : x.on ? "v_on" : "v_off")),
            x.name !== x.kind && h("span", { className: "dim small" }, " · " + x.kind)));
      }),
      h("div", { className: "under" }, buttons)),
    vpnDetails(x));
}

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

function vpnDetails(x) {
  const zt = x.id === "zt:", form = x.edit && !zt, st = vpnState(x);
  // The settings may have changed when a trial ends.
  if (form && (!vpnInfo[x.id] || vpnInfo[x.id].trial && !x.trial)) loadVPN(x);
  const s = vpnInfo[x.id] || {};
  s.trial = x.trial > 0;
  return h("div", { className: "page", "data-scroll": "vpn" + x.id },
    h("div", { className: "head" },
      h("div", { className: "grow row" }, h("h1", { className: "cut" }, x.name), about({ WireGuard: "wireguard", OpenVPN: "openvpn", ZeroTier: "zerotier" }[x.kind] || "vpn"),
        h("span", { className: "pill " + { on: "ok", wait: "warn" }[st] }, t(x.trial ? "v_trial" : "v_" + st))),
      x.open && !form && h("button", { onclick: () => act("host/vpnopen", { id: x.id }) }, t("v_settings")),
      form && h("button", { disabled: !s.id || vpnBusy.has(x.id), onclick: async () => { await loadVPN(x); if (vpnInfo[x.id].id) vpnForm(vpnInfo[x.id], x); } }, t("edit"))),
    x.trial > 0 && trialBox(x),
    vpnError[x.id] && h("div", { className: "note bad" }, vpnError[x.id]),
    s.error && h("div", { className: "note bad" }, s.error),
    x.fixed && h("div", { className: "note" }, t("v_fixed_t")),
    !x.fixed && !x.edit && !x.open && h("div", { className: "note" }, t(x.kind === "ZeroTier" ? "v_own_t" : "v_file_t")),
    zt && zeroTier(x),
    s.id && vpnFacts(s));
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
  const search = listEditor(t("v_search"), (s.search || []).filter((d) => d !== "~"), { valid: (v) => /^~?[a-z0-9_.-]+$/i.test(v), placeholder: "corp.example.com", hint: t("v_search_h") });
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
      field(t("f_name"), text("name", s.name, { required: true })),
      ov && [
        field(t("v_remote"), text("remote", s.remote, { className: "mono", required: true }), t("v_remote_h")),
        h("div", { className: "two" }, field(t("v_user"), text("user", s.user)), field(t("v_password"), secret("password")))],
      w && [addresses.el, check("auto", s.auto, t("v_auto"))]), // NetworkManager ignores it for the others
    w && section(t("v_peers"), peers, h("button", { type: "button", style: "justify-self:start", onclick: () => addPeer({}, true) }, t("v_peer_add"))),
    !w && section(t("v_traffic"),
      check("default", s.default, t("v_default"), t("v_default_h")),
      extra.el,
      check("takeRoutes", !s.ignoreRoutes, t("v_take_routes"))),
    section("DNS", dns.el, !w && check("takeDNS", !s.ignoreDNS, t("v_take_dns")),
      check("allDNS", s.search?.includes("~"), t("v_all_dns"), t("v_all_dns_h")), search.el),
    h("details", {}, h("summary", {}, t("f_more")), h("div", {},
      w && [
        field(t("v_private"), secret("private")), mine,
        h("button", { type: "button", style: "justify-self:start", onclick: showKeys }, t("v_show_keys")),
        h("div", { className: "two" },
          field(t("v_port"), number("port", w.port, 65535, t("v_any"))),
          field("MTU", number("mtu", w.mtu, 65535, t("v_any")))),
        h("div", { className: "two" },
          field(t("v_interface"), text("interface", w.interface, { className: "mono", maxLength: 15 })),
          field("Fwmark", number("fwmark", w.fwmark, 4294967295, t("v_none")))),
        check("peerRoutes", w.peerRoutes, t("v_peer_routes"), t("v_peer_routes_h")),
        extra.el],
      metric,
      ov && [
        field(t("v_cert_password"), secret("certPassword")),
        field(t("v_options"), h("textarea", { name: "options", className: "mono", rows: 8, spellcheck: false },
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
    const b = f.querySelector(".actions .primary");
    b.textContent = t("v_wait");
    try { await api("host/vpnsave", out); }
    finally { b.textContent = t("save"); loadVPN(s); }
  });
  f.classList.add("long");
  $("dialog").classList.add("wide");
}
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

const copyable = (label, value) => h("button", { className: "copyable", title: t("copy_it", value), onclick: () => copy(value) }, label, h("span", { className: "dim", "aria-hidden": "true" }, "⧉"));

function deviceRow(p, d, showNetwork) {
  const ip = d.ips[0] || "", key = p.id + " " + ip;
  const ping = async () => {
    pings[key] = t("pinging"); render();
    try {
      const r = await api("profile/ping", { id: p.id, ip });
      const ms = r.latencyMs < 10 ? r.latencyMs.toFixed(1) : Math.round(r.latencyMs);
      pings[key] = r.direct ? t("ping_direct", ms) : t("ping_relay", ms, r.via);
    } catch (e) { pings[key] = e.message; }
    render();
  };
  return h("tr", { className: d.online ? "" : "offline" },
    h("td", {}, copyable(h("strong", {}, d.name), d.dns || d.name),
      h("div", { className: "dim small" }, [showNetwork && p.name, d.os, d.routes.length && t("routes", d.routes.join(", ")), reserveOf(p, d) && t("r_has")].filter(Boolean).join(" · "))),
    h("td", {}, copyable(h("span", { className: "mono" }, d.addr || ip), d.addr || ip), d.addr && h("div", { className: "dim small mono" }, ip)),
    h("td", {}, status(d.online ? "on" : "off", pings[key] || (!d.online ? t("offline") : d.direct ? t("direct") : t("online")))),
    h("td", {},
      h("button", { className: "quiet", onclick: ping }, t("ping")),
      host.window && h("button", { className: "quiet", onclick: () => connectForm(p, d) }, t("connect")),
      h("button", { className: "quiet", onclick: () => deviceMenu(p, d), title: t("m_more"), "aria-label": t("m_more") + ": " + d.name }, "⋯")));
}

async function showLogs(p) {
  const pre = h("pre", { className: "mono" });
  const load = async () => {
    const { lines } = await api("profile/logs", { id: p.id });
    pre.textContent = lines?.length ? lines.join("\n") : t("no_logs");
    pre.scrollTop = pre.scrollHeight; // the newest line
  };
  try { await load(); } catch (e) { return toast(e.message); }
  dialog(t("logs") + ": " + p.name, [pre], null, [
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
const nets = () => state.profiles.map((p) => [p.id, p.name]);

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

function networkForm(p) {
  const aliasHint = h("span", { className: "dim small" });
  const alias = text("alias", p?.alias ?? "", { oninput: () => { alias.touched = true; hint(); } });
  const hint = () => { aliasHint.textContent = t("f_alias_h", alias.value || "…"); };
  const name = text("name", p?.name, { placeholder: t("f_name_ph"), required: true, oninput: () => { if (!p && !alias.touched) { alias.value = slug(name.value); hint(); } } });
  hint();
  dialog(p ? p.name : t("add_network"), [
    field(t("f_name"), name),
    field(t("f_key"), h("input", { type: "password", name: "authKey", autocomplete: "off", placeholder: "tskey-auth-…" }), t(p ? "f_key_h2" : "f_key_h")),
    h("details", { open: !!p }, h("summary", {}, t("f_more")), h("div", {},
      field(t("f_control"), text("controlURL", p?.controlURL, { placeholder: "https://controlplane.tailscale.com" }), t("f_control_h")),
      field(t("f_hostname"), text("hostname", p?.hostname ?? "network-mesh")),
      field(t("f_alias"), alias, aliasHint),
      p && exitField(p),
      check("acceptRoutes", p?.acceptRoutes ?? true, t("f_routes"), t("f_routes_h")))),
  ], async (f) => {
    const r = await api("profile/save", {
      id: p?.id ?? "", name: f.get("name"), alias: f.get("alias"), hostname: f.get("hostname"),
      controlURL: f.get("controlURL"), exitNode: f.get("exitNode") ?? p?.exitNode ?? "", acceptRoutes: f.has("acceptRoutes"), authKey: f.get("authKey").trim(), enabled: p?.enabled ?? true,
    });
    if (!p) { await refresh(true); go("networks"); setTimeout(() => $("card-" + r.id)?.scrollIntoView({ block: "nearest" })); }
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
  if (!state.net.pending || state.allApps.state === "permit" || state.bridges.some((b) => b.state === "permit")) return "";
  const names = state.allApps.state === "on";
  return h("div", { className: "note" }, t(names ? "a_names_new" : "leftover_t"), permitRow(names ? "permit" : "leftover"));
}

function bridgesPage() {
  const add = () => primary(t("add_bridge"), () => bridgeForm());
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
  const left = b.kind === "port" ? `:${b.listenPort} ${b.proto.toUpperCase()}` : b.kind === "device" ? b.virtualIP || t("all_ports") : "";
  const right = b.kind === "port" ? `${b.targetHost}:${b.targetPort}` : b.kind === "device" ? b.targetHost : b.subnets.join(", ");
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

function targets(id, net) {
  if (isSystem(net)) return h("datalist", { id }, net === ANY && h("option", { value: "localhost" }, t("sys_this")));
  return h("datalist", { id }, (netOf(net)?.peers || []).map((d) => h("option", { value: d.dns || d.ips[0] }, d.name)));
}

function sideSelect(name, value, withSystem, onchange) {
  const option = (id) => h("option", { value: id, selected: id === value }, sideOf(id).name + (sideOf(id).ips[0] && isSystem(id) ? " · " + sideOf(id).ips[0] : ""));
  const system = [ANY, ...state.system.map((n) => n.id)];
  if (isSystem(value) && !system.includes(value)) system.push(value); // currently down
  return h("select", { name, onchange },
    h("optgroup", { label: t("b_ours") }, state.profiles.map((p) => option(p.id))),
    withSystem && h("optgroup", { label: t("b_system") }, system.map(option)));
}

function bridgeForm(b) {
  const first = state.profiles[0]?.id;
  const v = { kind: "port", from: first ?? ANY, to: state.profiles[1]?.id ?? (first ? ANY : state.system[0]?.id), proto: "tcp", enabled: true, ...b };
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
        field(t("b_from"), sideSelect("from", v.from, fromSystem, draw)),
        field(t("b_to"), sideSelect("to", v.to, true, draw))),
      state.system.length > 0 && h("p", { className: "small dim" }, t("b_found", state.system.map((n) => sideOf(n.id).name).join(", "))),
      !fromSystem && h("p", { className: "small dim" }, t("b_from_sys")),
      v.kind === "port" && h("div", { className: "two" },
        field(t("b_listen"), port("listenPort", v.listenPort)),
        field(t("b_proto"), select("proto", v.proto, [["tcp", "TCP"], ["udp", "UDP"]]))),
      v.kind !== "subnet" && h("div", { className: v.kind === "port" ? "two port" : "" },
        field(t("b_target"), h("span", {}, text("targetHost", v.targetHost, { required: true, placeholder: "nas" })), null),
        v.kind === "port" && field(t("b_port"), port("targetPort", v.targetPort))),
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
  const limits = [["", t("b_forever")], ...[1, 2, 8, 24].map((n) => [String(n), t("b_hours", n)])];
  if (v.expires) limits.push(["keep", t("b_until", when(v.expires))]);
  dialog(t(b ? "b_title" : "b_title_new"), [
    field(t("b_kind"), select("kind", v.kind, ["port", "device", "subnet"].map((k) => [k, t("k_" + k)]), draw)), rest,
    field(t("b_limit"), select("limit", v.expires ? "keep" : "", limits), t("b_limit_h")),
  ], (f) => saveBridge({
    allow: chosen(f),
    expires: f.get("limit") === "keep" ? v.expires : f.get("limit") ? new Date(Date.now() + f.get("limit") * 3600e3).toISOString() : undefined,
    id: b?.id ?? "", name: f.get("name"), kind: f.get("kind"), from: f.get("from"), to: f.get("to"),
    proto: f.get("proto") || "tcp", listenPort: +f.get("listenPort"), targetHost: f.get("targetHost") || "", targetPort: +f.get("targetPort"),
    subnets: words(f.get("subnets")), enabled: v.enabled || !!f.get("limit"),
  }), b && removeButton(bridgeTitle(b), "bridge/remove", b.id));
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
  const d = new Date(time), lang = state.settings.language, clock = { hour: "2-digit", minute: "2-digit" };
  return d.toDateString() === new Date().toDateString() ? d.toLocaleTimeString(lang, clock) : d.toLocaleString(lang, { day: "2-digit", month: "2-digit", ...clock });
}

// allowField chooses who may use a bridge. Devices are known only in our own
// networks; elsewhere there are just addresses.
function allowField(v, draw) {
  const list = v.allow || [];
  v.who ??= list.length ? "some" : "all";
  const peers = isSystem(v.from) ? [] : netOf(v.from)?.peers || [];
  const gone = isSystem(v.from) || v.from !== v.allowFrom && v.allowFrom ? [] : list.filter((a) => a.startsWith(NODE) && !peers.some((d) => NODE + d.id === a));
  v.allowFrom = v.from;
  return h("div", { className: "field" },
    field(t("b_who"), select("who", v.who, [["all", t("b_who_all")], ["some", t("b_who_some")]], draw)),
    v.who === "some" && [
      peers.length + gone.length > 0 && h("div", { className: "picks" }, [...peers.map((d) => [NODE + d.id, d.name]), ...gone.map((a) => [a, t("b_gone")])].map(([a, name]) =>
        h("label", {}, h("input", { type: "checkbox", name: "device", value: a, checked: list.includes(a) }), name))),
      field(t("b_addresses"), text("addresses", v.addresses ?? list.filter((a) => !a.startsWith(NODE)).map((a) => allowName(v.from, a)).join(", "), { placeholder: "192.168.1.20, 10.0.0.0/24" })),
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
  if (s.key === "net" && isSystem(detail)) detail = sideOf(detail).name;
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
  const found = (reports || []).map((r) => [r, r.kind === "apps" ? state.allApps : state[LISTS[r.kind]].find((x) => x.id === r.id)]).filter(([, x]) => x);
  const bad = found.filter(([r]) => verdict(r) === "fail").length;
  const order = { fail: 0, warn: 1, ok: 2 };
  return h("div", { className: "page", "data-scroll": "check" },
    title("check", t("c_t"), "check",
      h("button", { onclick: addressForm, disabled: !state.profiles.length }, t("c_address")),
      primary(t(checking ? "pinging" : "c_all"), checkAll, checking)),
    reports && h("div", { className: "note " + (bad ? "bad" : "") }, !found.length ? t("c_none") : bad ? t("c_bad", bad, found.length) : t("c_good"), " ", h("span", { className: "dim small" }, when(checkedAt))),
    h("div", { className: "list" }, found.sort(([a], [b]) => order[verdict(a)] - order[verdict(b)]).map(([r, x]) =>
      h("details", { className: "item", open: checkOpen.get(r) ?? verdict(r) !== "ok", ontoggle: (e) => checkOpen.set(r, e.target.open) },
        h("summary", { className: "row" }, h("span", { className: "grow" }, h("span", { className: "dim" }, t("c_" + r.kind) + " "), h("strong", {}, TITLES[r.kind](x))), verdictPill(r)),
        steps(r)))),
    conflictsSection());
}

function addressForm() {
  const lists = h("span", { hidden: true }, targets("check-targets", state.profiles[0].id));
  const box = h("div", {});
  const f = dialog(t("c_address"), [
    field(t("p_net"), select("profile", "", nets(), (e) => lists.replaceChildren(targets("check-targets", e.target.value)))),
    h("div", { className: "two port" }, field(t("b_target"), text("host", "", { required: true, placeholder: "nas" })),
      field(t("b_port"), h("input", { type: "number", name: "port", min: 1, max: 65535 }))), lists, box,
  ], () => {});
  f.querySelector("[name=host]").setAttribute("list", "check-targets");
  const go = f.querySelector(".actions .primary");
  go.textContent = t("ping");
  // The answer appears in the dialog itself.
  f.addEventListener("submit", async (e) => {
    e.preventDefault();
    e.stopImmediatePropagation();
    const d = new FormData(f);
    go.disabled = true;
    box.replaceChildren(h("p", { className: "dim" }, t("pinging")));
    try { box.replaceChildren(steps(await api("check/device", { profile: d.get("profile"), host: d.get("host").trim(), port: +d.get("port") }))); }
    catch (x) { box.replaceChildren(h("p", { className: "err" }, x.message)); }
    go.disabled = false;
  }, true);
}

/* Remote access */

function connectForm(p, d) {
  const target = d.dns || d.ips[0];
  const windows = /windows/i.test(d.os);
  const f = dialog(t("x_title", d.name), [
    field(t("x_kind"), select("kind", windows ? "rdp" : "ssh", [["ssh", t("x_ssh")], ["rdp", t("x_rdp")]])),
    h("div", { className: "two port" }, field(t("x_user"), text("user", state.users?.[p.id + "/" + target], { placeholder: windows ? "" : "root" })),
      field(t("b_port"), h("input", { type: "number", name: "port", min: 1, max: 65535 }))),
    h("p", { className: "dim small" }, t("x_h")),
  ], async (v) => {
    await api("host/connect", { kind: v.get("kind"), profile: p.id, host: target, user: v.get("user").trim(), port: +v.get("port") });
  });
  const kind = f.querySelector("[name=kind]"), num = f.querySelector("[name=port]");
  const hint = () => { num.placeholder = kind.value === "ssh" ? "22" : "3389"; };
  kind.addEventListener("change", hint);
  hint();
  f.querySelector(".actions .primary").textContent = t("connect");
}

/* Modes */

const PARTS = [["profile", "profiles"], ["bridge", "bridges"], ["site", "sites"], ["forward", "forwards"]];
const LABEL = { profile: "networks", bridge: "bridges", site: "sites", forward: "ports" };
const modeActive = (m) => PARTS.every(([, list]) => state[list].every((x) => x.enabled === (m[list] || []).includes(x.id)));

async function applyMode(m) {
  await act("mode/apply", { id: m.id }, t("m_on", m.name));
  if (host.window && state.bridges.some((b) => b.state === "permit")) permit();
}

function modesTile() {
  return h("section", { className: "tile" }, h("div", { className: "row" }, h("h2", {}, t("modes")), about("modes"), h("span", { className: "grow" }), h("button", { className: "quiet small", onclick: () => modeForm() }, t("add"))),
    !state.modes.length && h("p", { className: "dim small" }, t("no_modes_t")),
    state.modes.map((m) => h("div", { className: "line" }, dot(modeActive(m) ? "on" : "off"), h("button", { className: "link cut", title: t("edit"), onclick: () => modeForm(m) }, m.name),
      h("span", { className: "grow" }), modeActive(m) ? h("span", { className: "dim small" }, t("m_active")) : h("button", { className: "small", onclick: () => applyMode(m) }, t("m_apply")))));
}

function modeForm(m) {
  dialog(t(m ? "m_title" : "m_title_new"), [
    field(t("f_name"), text("name", m?.name, { required: true, placeholder: t("f_name_ph") })),
    h("p", { className: "dim small" }, t("m_h")),
    PARTS.map(([kind, list]) => state[list].length > 0 && h("div", { className: "field" }, h("span", {}, t(LABEL[kind])),
      h("div", { className: "picks" }, state[list].map((x) => h("label", {},
        h("input", { type: "checkbox", name: list, value: x.id, checked: m ? !!m[list]?.includes(x.id) : x.enabled }), TITLES[kind](x)))))),
  ], (d) => api("mode/save", { id: m?.id ?? "", name: d.get("name"), ...Object.fromEntries(PARTS.map(([, list]) => [list, d.getAll(list)])) }),
  m && removeButton(m.name, "mode/remove", m.id));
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
  const restore = (text) => text && confirmBox(t("a_load_t"), t("a_load"), () => api("backup/import", { text }));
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
  return h("div", { className: "page", "data-scroll": "access" },
    title("access", t("a_t"), "access"),
    leftover(),
    h("div", { className: "ways" }, state.allApps.supported && appsSection(), programsSection(), sitesSection(), portsSection()));
}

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
      a.names === "blocked" && h("div", { className: "note bad" }, t("a_names_blocked"), host.window && h("div", { className: "row" }, h("button", { disabled: asking, onclick: () => permit(true) }, t("a_repair")))),
      a.names === "ok" && d && h("div", { className: "how" }, h("h3", {}, t("a_how")),
        h("table", { className: "names" }, h("tbody", {},
          d.dns && row(d.dns, t("a_full")),
          row(d.name, t("a_short")),
          row(`${d.name}.${p.alias}.tsm`, t("a_alias", p.name)),
          net && row(`${sample}.${net[0].alias}.tsm`, t("a_routed", net[1].name)),
          d.addr && row(d.addr, t("a_addr")))),
        h("p", { className: "small dim" }, t("a_example"), " ", h("code", { className: "mono" }, `ssh user@${d.dns || d.name}`))),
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
  const ready = state.profiles.length > 0;
  return way(t("a_browser"), host.canProxy ? (host.browser ? "on" : "off") : state.settings.proxyEnabled ? "on" : "off", host.canProxy ? browserToggle("browser") : "", t("a_browser_t"),
    !host.canProxy && browserNote(),
    host.canProxy && !host.browser && state.sites.length > 0 && state.allApps.state !== "on" && browserNote(),
    h("div", { className: "row" }, h("h3", { className: "grow" }, t("sites")), about("sites"), h("button", { disabled: !ready, onclick: () => siteForm() }, t("add_site"))),
    !state.sites.length ? h("p", { className: "dim small" }, t("no_sites_t")) :
    h("div", { className: "list" }, state.sites.map((s) => {
      const st = !s.enabled ? "off" : [s.profile, s.backup].some((id) => id && netOf(id)?.state === "on") ? "on" : "waiting";
      return h("div", { className: "item" + (s.enabled ? "" : " off") },
        h("div", { className: "row wrap" },
          h("div", { className: "path" }, h("span", { className: "mono" }, s.host), h("span", { className: "arrow" }, "→"), netName(s.profile)),
          h("div", { className: "acts" }, st !== "on" && pill(st, "l_"),
          h("button", { className: "quiet", onclick: () => checkOne("site", s) }, t("ping")),
          h("button", { className: "quiet", onclick: () => openURL(s.url) }, t("open")),
          h("button", { className: "quiet", onclick: () => siteForm(s) }, t("edit")),
          toggle("site-" + s.id, s.enabled, (on) => act("site/save", { ...s, enabled: on }), s.name || s.host))),
        h("div", { className: "meta small dim" }, s.name && h("strong", {}, s.name), s.backup && h("span", {}, t("w_spare", netOf(s.backup)?.name)), s.allApps && state.settings.allApps && h("span", {}, t("w_all_on"))));
    })));
}

function siteForm(s) {
  const v = { profile: state.profiles[0].id, enabled: true, ...s };
  const url = text("url", v.url, { required: true, placeholder: "https://site.example.com" });
  const net = select("profile", v.profile, nets());
  // The name often tells the network already.
  net.addEventListener("change", () => { net.touched = true; });
  url.addEventListener("input", () => {
    const host = url.value.replace(/^\w+:\/\//, "").split(/[/:?]/)[0].toLowerCase();
    const p = state.profiles.find((p) => p.lastSuffix && host.endsWith("." + p.lastSuffix));
    if (p && !s && !net.touched) net.value = p.id;
  });
  dialog(t(s ? "w_title" : "w_title_new"), [
    field(t("w_url"), url, t("w_url_h")),
    field(t("w_net"), net),
    state.profiles.length > 1 && field(t("w_backup"), select("backup", v.backup ?? "", [["", t("w_no_backup")], ...nets()]), t("w_backup_h")),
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
  const ready = state.profiles.length > 0;
  return way(t("ports"), state.forwards.some((f) => f.enabled) ? "on" : "off", [about("ports"), h("button", { disabled: !ready, onclick: () => portForm() }, t("add_port"))], t("ports_t"),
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
  const v = { profile: state.profiles[0].id, proto: "tcp", listenHost: "127.0.0.1", enabled: true, ...preset, ...f };
  const host = text("targetHost", v.targetHost, { required: true, placeholder: "nas" });
  host.setAttribute("list", "port-targets");
  const lists = h("span", { hidden: true }, targets("port-targets", v.profile));
  const local = port("listenPort", v.listenPort);
  const remote = port("targetPort", v.targetPort);
  // Most people want the same number on both sides.
  remote.addEventListener("input", () => { if (!f && !local.touched) local.value = remote.value; });
  local.addEventListener("input", () => { local.touched = true; });
  dialog(t(f ? "p_title" : "p_title_new"), [
    field(t("p_net"), select("profile", v.profile, nets(), (e) => lists.replaceChildren(targets("port-targets", e.target.value)))),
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
      h("button", { onclick: () => openURL(r.page) }, t(r.canInstall ? "u_notes" : "u_page")),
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

const DEVELOPER = "Недбайло Костянтин Геннадійович", MAIL = "ChessPlayerSedoy@gmail.com", CODE = "https://github.com/BlackKostia/Network_Mesh";

// aboutProgram tells the version, who makes the program and where its code is.
function aboutProgram(watch) {
  const link = (text, url) => h("button", { className: "link", title: url, onclick: () => openURL(url) }, text);
  const u = host.update;
  return h("section", { id: "about" }, h("h2", {}, t("i_t")),
    h("div", { className: "row" }, h("img", { src: "icon.png", width: 48, height: 48, alt: "" }),
      h("div", {}, h("strong", {}, "Network_Mesh"), u && h("div", { className: "dim small" }, t("u_title", u.version)))),
    h("dl", { className: "facts" },
      h("dt", {}, t("i_developer")), h("dd", {}, DEVELOPER),
      h("dt", {}, t("i_mail")), h("dd", {}, copyable(MAIL, MAIL)),
      h("dt", {}, "GitHub"), h("dd", {}, link("BlackKostia", "https://github.com/BlackKostia")),
      h("dt", {}, t("i_code")), h("dd", {}, link("github.com/BlackKostia/Network_Mesh", CODE)),
      h("dt", {}, t("i_license")), h("dd", {}, link("GNU GPL v3", CODE + "/blob/main/LICENSE"))),
    u?.new && updateNote(u.new),
    h("div", { className: "row wrap" },
      u && !u.new && h("button", { onclick: checkUpdate }, t("u_check")),
      h("button", { onclick: () => openURL(CODE + "/issues") }, t("i_report"))),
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
      h("section", {}, h("h2", {}, t("s_app")),
        host.window && [
          host.os !== "darwin" && opt("keepRunning", t("s_keep"), t(host.tray ? "s_keep_h" : "s_keep_no")),
          opt("notify", t("s_notify"), t("s_notify_h")),
          hostOpt("login", t("s_login"), t("s_login_h")),
          host.canServe && hostOpt("service", t("s_service"), t("s_service_h")),
        ],
        h("label", { className: "field", style: "width:200px" }, h("span", {}, t("s_lang")),
          h("select", { id: "set-lang", onchange: (e) => set({ language: e.target.value }) },
            [["uk", "Українська"], ["en", "English"]].map(([v, l]) => h("option", { value: v, selected: v === s.language }, l)))),
        h("div", { className: "field" }, h("span", {}, t("a_title")),
          h("div", { className: "row" }, h("button", { onclick: saveBackup }, t("a_save")), h("button", { onclick: loadBackup }, t("a_load"))),
          h("span", { className: "dim small" }, t("a_h"))),
        h("div", { className: "row" }, h("button", {
          onclick: async () => {
            try { await api("quit", {}); } catch { /* it may close before it answers */ }
            closed = true;
            document.body.replaceChildren(h("p", { className: "empty", style: "grid-column:1/-1" }, t("s_closed")));
          },
        }, t("s_quit")), h("span", { className: "dim small" }, t(host.service ? "s_quit_srv" : "s_quit_h"))),
        h("p", { className: "dim small" }, t("s_data", state.dataDir))),
      computersSettings(),
      h("section", {}, h("h2", {}, t("s_proxy")), h("p", { className: "dim" }, t("s_proxy_t")),
        state.proxyErr && h("div", { className: "note bad", style: "margin:0" }, state.proxyErr),
        opt("proxyEnabled", t("s_proxy_on")),
        opt("allowDirect", t("s_direct"), t("s_direct_h")),
        h("label", { className: "field", style: "width:130px" }, h("span", {}, t("s_port")),
          h("input", { type: "number", id: "set-port", min: 1, max: 65535, value: s.proxyPort, "data-was": s.proxyPort, onchange: (e) => set({ proxyPort: Math.max(0, Math.min(65535, Math.trunc(+e.target.value))) }) })),
        s.proxyEnabled && [
          code(t("s_pac"), `http://${addr}/proxy.pac`, t("s_pac_h")),
          code(t("s_ssh"), `ssh -o ProxyCommand="${/\s/.test(state.exe) ? "network-mesh" : state.exe} nc %h %p" user@nas`),
        ]),
      aboutProgram(host.window && opt("updates", t("u_auto"), t("u_auto_h")))));
}

render();
refresh();
// The next question waits for the answer, or a slow one would never count.
(async () => { for (;;) { await new Promise((done) => setTimeout(done, far ? 3000 : 1500)); await refresh(); } })();
