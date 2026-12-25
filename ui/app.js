"use strict";
let moving = "", state = null, host = {}, lastJSON = "", page = "networks", selected = "", query = "", lost = false, closed = false;
const pings = {}; // "<network> <ip>" -> text

const $ = (id) => document.getElementById(id);
const t = (key, ...args) => {
  const s = STRINGS[state?.settings.language || "uk"][key] ?? key;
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
  const r = await fetch("/api/" + path, body === undefined ? {} : {
    method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body),
  });
  const data = await r.json();
  if (!r.ok) throw new Error(data.code && t("e_" + data.code, data.detail) !== "e_" + data.code ? t("e_" + data.code, data.detail) : data.error);
  return data;
}

async function act(path, body, done) {
  try {
    await api(path, body);
    if (done) toast(done);
  } catch (e) { toast(e.message); }
  await refresh(true);
}

// permit has the administrator set up the network for bridges that need it. The
// system shows its own password prompt.
let asking = false;
async function permit() {
  if (asking) return;
  asking = true;
  render();
  try { await api("host/permit", {}); }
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

let toastTimer;
function toast(text) {
  $("toast").textContent = text;
  $("toast").classList.add("show");
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => $("toast").classList.remove("show"), 3000);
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
  toast(t("copied", text));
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
const busy = () => pointerDown || $("main").contains(document.activeElement) && document.activeElement.matches("select, input[type=number]");

async function refresh(force) {
  if (closed) return;
  let text, next;
  try {
    const r = await fetch("/api/state");
    if (!r.ok) throw new Error(r.status);
    text = await r.text();
    next = JSON.parse(text);
    host = await api("host");
    text += JSON.stringify(host);
  } catch {
    if (!lost && !moving) { lost = true; render(); }
    return;
  }
  if (!force && (busy() || text === lastJSON && !lost)) return;
  lost = false;
  lastJSON = text;
  state = next;
  render();
}

const netOf = (id) => state.profiles.find((p) => p.id === id);
const colorOf = (id) => `var(--n${Math.max(0, state.profiles.findIndex((p) => p.id === id)) % 6})`;
const PILL = { on: "ok", login: "warn", approval: "warn", permit: "warn", noroute: "warn", error: "bad" };
const pill = (st, prefix) => h("span", { className: "pill " + (PILL[st] || "") }, t(prefix + st));
const dot = (p) => h("span", { className: "dot" + (p.state === "on" ? "" : " off"), color: colorOf(p.id) });
const netName = (id) => h("span", { className: "netname" }, isSystem(id) ? h("span", { className: "dot sys" + (sideOf(id).state === "on" ? "" : " off") }) : dot(netOf(id)), h("span", { className: "cut" }, sideOf(id).name));

// A side of a bridge is one of our networks, or a network of this computer:
// "if:eth0", or "if:*" for all of them.
const ANY = "if:*";
const isSystem = (id) => id.startsWith("if:");
const sysKind = (name) => [
  [/^tailscale/i, "Tailscale"], [/^(wg|wireguard)/i, "WireGuard"], [/^zt/i, "ZeroTier"], [/^(tun|tap|ppp|openvpn)/i, "VPN"],
  [/^(docker|br-)/i, "Docker"], [/^(virbr|vmnet|vboxnet|vEthernet)/i, t("sys_vm")], [/^wl/i, "Wi-Fi"], [/^(en|eth)[a-z]*\d/i, "Ethernet"],
].find(([re]) => re.test(name))?.[1];
function sideOf(id) {
  if (!isSystem(id)) return netOf(id);
  if (id === ANY) return { id, name: t("sys_any"), state: "on", ips: [], subnets: state.system.flatMap((n) => n.subnets) };
  const n = state.system.find((x) => x.id === id);
  const name = id.slice(3), kind = sysKind(name);
  return { ips: [], subnets: [], ...n, id, name: kind ? `${kind} (${name})` : name, state: n ? "on" : "off" };
}
const bytes = (n) => {
  const u = ["B", "KB", "MB", "GB", "TB"];
  let i = 0;
  while (n >= 1000 && i < 4) { n /= 1000; i++; }
  return (i ? n.toFixed(1) : n) + " " + u[i];
};

function render() {
  if (!state) return;
  // Redrawing must not disturb typing or scrolling.
  const focus = document.activeElement?.id;
  const caret = focus === "search" ? document.activeElement.selectionStart : null;
  const scroll = [...document.querySelectorAll("[data-scroll]")].map((e) => [e.dataset.scroll, e.scrollTop]);

  document.documentElement.lang = state.settings.language;
  $("nav").replaceChildren(
    h("div", { className: "brand row" }, h("img", { src: "icon.png", width: 26, height: 26, alt: "" }), "Tailscale Many"),
    ...[["networks", state.profiles], ["bridges", state.bridges], ["sites", state.sites], ["ports", state.forwards], ["settings"]].map(([p, list]) =>
      h("button", { id: "nav-" + p, "aria-current": page === p ? "page" : null, onclick: () => { page = p; render(); } },
        t(p), list?.length ? h("span", { className: "dim" }, String(list.length)) : "")),
    h("div", { className: "foot small " + (state.proxyErr ? "err" : "dim") },
      state.proxyErr ? t("proxy_err") : state.settings.proxyEnabled ? t("proxy_on", state.settings.proxyPort) : t("proxy_off")));

  const body = { networks: networksPage, bridges: bridgesPage, sites: sitesPage, ports: portsPage, settings: settingsPage }[page]();
  if (lost) body.prepend(h("div", { className: "note bad", style: "grid-column:1/-1" }, t("lost")));
  $("main").replaceChildren(body);
  for (const [k, top] of scroll) {
    const e = document.querySelector(`[data-scroll="${k}"]`);
    if (e) e.scrollTop = top;
  }
  if (focus && $(focus)) {
    $(focus).focus();
    if (caret != null) $(focus).setSelectionRange(caret, caret);
  }
}

const empty = (title, text, button) => h("div", { className: "empty" }, h("h2", {}, title), h("p", { className: "dim" }, text), button);
const primary = (label, onclick, disabled) => h("button", { className: "primary", onclick, disabled }, label);
const toggle = (id, checked, onchange, label) =>
  h("input", { type: "checkbox", className: "switch", role: "switch", id, checked, "aria-label": label, onchange: (e) => onchange(e.target.checked), onclick: (e) => e.stopPropagation() });

/* Networks */

function networksPage() {
  if (!state.profiles.length)
    return h("div", { className: "page" }, empty(t("no_networks"), t("no_networks_t"), primary(t("add_network"), () => networkForm())));
  if (!netOf(selected)) selected = state.profiles[0].id;
  return h("div", { className: "split" },
    h("div", { className: "side", "data-scroll": "side" },
      h("div", { className: "row top" }, h("h1", {}, t("networks")), h("button", { onclick: () => networkForm() }, t("add"))),
      state.profiles.map((p) => h("div", {
        className: "net" + (p.id === selected ? " sel" : ""), tabIndex: 0, id: "net-" + p.id, role: "button",
        onclick: () => { selected = p.id; query = ""; render(); },
        onkeydown: (e) => { if (e.key === "Enter" && e.target === e.currentTarget) e.currentTarget.click(); },
      },
        dot(p), h("strong", { className: "cut" }, p.name),
        toggle("on-" + p.id, p.enabled, (on) => act("profile/enable", { id: p.id, enabled: on }), p.name),
        h("span", { className: "sub dim small cut" }, p.state === "on"
          ? t("devices_n", p.peers.filter((d) => d.online).length, p.peers.length) : t("st_" + p.state))))),
    networkDetails(netOf(selected)));
}

function networkDetails(p) {
  const fact = (k, v) => v && [h("dt", {}, t(k)), h("dd", {}, v)];
  const q = query.toLowerCase();
  const found = p.peers.filter((d) => !q || [d.name, d.dns, d.os, ...d.ips].some((s) => s.toLowerCase().includes(q)));
  return h("div", { className: "page", "data-scroll": "net" + p.id },
    h("div", { className: "head" },
      h("div", { className: "grow row" }, h("h1", { className: "cut" }, p.name), pill(p.state, "st_")),
      h("button", { onclick: () => showLogs(p) }, t("logs")),
      h("button", { onclick: () => networkForm(p) }, t("edit"))),
    p.state === "login" && h("div", { className: "note warn" }, t("login_t"),
      h("div", { className: "row" }, primary(t("login"), () => openURL(p.authURL)), h("button", { onclick: () => copy(p.authURL) }, t("copy_link")))),
    p.state === "approval" && h("div", { className: "note warn" }, t("approval_t")),
    p.state === "error" && h("div", { className: "note bad" }, p.error),
    p.state === "off" && h("div", { className: "note" }, t("off_t")),
    p.state === "starting" && p.health.length > 0 && h("div", { className: "note warn" }, p.health.map((s) => h("p", {}, s))),
    p.state === "on" && [
      h("dl", { className: "facts" },
        fact("tailnet", p.tailnet), fact("account", p.user), fact("this_device", p.self),
        fact("address", h("span", { className: "mono" }, p.ips.join("  "))),
        fact("key_ends", p.keyEnds && new Date(p.keyEnds).toLocaleDateString(state.settings.language))),
      h("div", { className: "row" }, h("h2", { className: "grow" }, t("devices")),
        h("input", { type: "text", id: "search", className: "search", placeholder: t("search"), "aria-label": t("search"), value: query, oninput: (e) => { query = e.target.value; render(); } })),
      found.length ? h("table", {},
        h("thead", {}, h("tr", {}, h("th", {}, t("device")), h("th", {}, t("address")), h("th", {}, t("connection")), h("th", {}))),
        h("tbody", {}, found.map((d) => deviceRow(p, d))))
        : h("p", { className: "dim", style: "padding:26px 0" }, t(p.peers.length ? "nothing" : "no_devices")),
    ]);
}

function deviceRow(p, d) {
  const key = p.id + " " + d.ips[0];
  const ping = async () => {
    pings[key] = t("pinging"); render();
    try {
      const r = await api("profile/ping", { id: p.id, ip: d.ips[0] });
      const ms = r.latencyMs < 10 ? r.latencyMs.toFixed(1) : Math.round(r.latencyMs);
      pings[key] = r.direct ? t("ping_direct", ms) : t("ping_relay", ms, r.via);
    } catch (e) { pings[key] = e.message; }
    render();
  };
  return h("tr", { className: d.online ? "" : "offline" },
    h("td", {}, h("strong", {}, d.name),
      h("div", { className: "dim small" }, [d.os, d.routes.length && t("routes", d.routes.join(", "))].filter(Boolean).join(" · "))),
    h("td", {}, h("span", { className: "mono" }, d.ips[0])),
    h("td", { className: "small" }, pings[key] || (!d.online ? t("offline") : d.direct ? t("direct") : t("online"))),
    h("td", {},
      h("button", { className: "quiet", onclick: ping }, t("ping")),
      h("button", { className: "quiet", onclick: () => copy(d.dns || d.ips[0]) }, t("copy")),
      h("button", { className: "quiet", onclick: () => portForm(null, { profile: p.id, targetHost: d.dns || d.ips[0] }) }, t("open_port"))));
}

async function showLogs(p) {
  const { lines } = await api("profile/logs", { id: p.id });
  dialog(t("logs") + ": " + p.name, [h("pre", { className: "mono" }, lines?.length ? lines.join("\n") : t("no_logs"))], null);
}

/* Dialogs */

function dialog(title, fields, save, extra) {
  const err = h("p", { className: "err" });
  const d = $("dialog");
  const form = h("form", {
    onsubmit: async (e) => {
      e.preventDefault();
      if (!save) return d.close();
      err.textContent = "";
      const b = form.querySelector(".actions .primary");
      b.disabled = true;
      try { await save(new FormData(form)); d.close(); }
      catch (x) { err.textContent = x.message; }
      b.disabled = false;
      refresh(true);
    },
  }, h("h1", {}, title), fields, err,
    h("div", { className: "actions" }, extra,
      save && h("button", { type: "button", onclick: () => d.close() }, t("cancel")),
      h("button", { className: "primary" }, t(save ? "save" : "close"))));
  d.replaceChildren(form);
  if (!d.open) d.showModal();
  return form;
}

function confirmBox(text, label, run) {
  const f = dialog(label, [h("p", {}, text)], run);
  f.querySelector(".actions .primary").textContent = label;
}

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
      field(t("f_hostname"), text("hostname", p?.hostname ?? "tailscale-many")),
      field(t("f_alias"), alias, aliasHint),
      p && exitField(p),
      check("acceptRoutes", p?.acceptRoutes ?? true, t("f_routes"), t("f_routes_h")))),
  ], async (f) => {
    const r = await api("profile/save", {
      id: p?.id ?? "", name: f.get("name"), alias: f.get("alias"), hostname: f.get("hostname"),
      controlURL: f.get("controlURL"), exitNode: f.get("exitNode") ?? p?.exitNode ?? "", acceptRoutes: f.has("acceptRoutes"), authKey: f.get("authKey").trim(), enabled: true,
    });
    if (!p) { selected = r.id; page = "networks"; }
  }, p && [
    h("button", { type: "button", className: "danger", onclick: () => confirmBox(t("remove_net_t", p.name), t("remove"), () => api("profile/remove", { id: p.id })) }, t("remove")),
    h("button", { type: "button", onclick: () => confirmBox(t("logout_t", p.name), t("logout"), () => api("profile/logout", { id: p.id })) }, t("logout")),
  ]);
}

/* Bridges */

const stats = (l) => [
  l.total > 0 && h("span", {}, t("traffic", l.active, l.total, bytes(l.bytes))),
  l.lastErr && h("span", { className: "err" }, t("last_err", l.lastErr)),
  (l.error || l.errCode) && h("span", { className: "err" }, l.errCode ? t("e_" + l.errCode, l.error) : l.error),
];

function bridgesPage() {
  const add = () => primary(t("add_bridge"), () => bridgeForm());
  // Bridges that wait for the administrator say so themselves.
  const leftover = state.net.pending && !state.bridges.some((b) => b.state === "permit") && h("div", { className: "note" }, t("leftover_t"), permitRow("leftover"));
  if (!state.bridges.length)
    return h("div", { className: "page" }, leftover, empty(t("no_bridges"), t("no_bridges_t"), add()));
  return h("div", { className: "page", "data-scroll": "bridges" },
    h("div", { className: "head" }, h("div", { className: "grow" }, h("h1", {}, t("bridges")), h("p", { className: "dim" }, t("bridges_t"))), add()),
    leftover,
    h("div", { className: "list" }, state.bridges.map(bridgeItem)));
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
    h("div", { className: "row" },
      h("div", { className: "path" },
        netName(b.from), left && h("span", { className: "mono" }, left),
        h("span", { className: "arrow" }, "→"),
        netName(b.to), h("span", { className: "mono" }, right)),
      pill(b.state, "l_"),
      h("button", { className: "quiet", onclick: () => bridgeForm(b) }, t("edit")),
      toggle("br-" + b.id, b.enabled, (on) => saveBridge({ ...b, enabled: on }).catch((e) => { toast(e.message); refresh(true); }), b.name || right)),
    h("div", { className: "meta small dim" }, b.name && h("strong", {}, b.name), stats(b),
      b.kind === "port" && b.state === "on" && h("span", {}, h("span", { className: "mono" }, `${self}:${b.listenPort}`), " ",
        h("button", { className: "quiet small", onclick: () => copy(`${self}:${b.listenPort}`) }, t("copy"))),
      virtual && b.state === "on" && h("span", {}, t(b.kind === "device" ? "virtual_device" : "virtual_subnet"), " ",
        b.virtualIP && h("button", { className: "quiet small", onclick: () => copy(b.virtualIP) }, t("copy"))),
      virtual && b.state === "on" && b.from !== ANY && !/^(docker|br-|virbr|vmnet|vboxnet)/.test(b.from.slice(3)) && from.ips[0] &&
        h("span", {}, t("via_t", b.virtualIP || b.subnets.join(", "), from.ips[0]))),
    b.state === "permit" && h("div", { className: "note warn", style: "margin:10px 0 0" }, t(b.kind === "port" ? "permit_port" : "permit_t"), permitRow("permit")),
    b.state === "approval" && h("div", { className: "note warn", style: "margin:10px 0 0" }, t("approve_t", from.name, self.split(".")[0]),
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
    const f = rest.closest("form");
    if (f) for (const [k, x] of new FormData(f)) v[k] = x;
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
      h("p", { className: "small dim" }, t(virtual ? "b_warn_virtual" : sys ? "b_warn_sys" : "b_warn")),
      v.to === ANY && h("p", { className: "small dim" }, t("b_warn_any")),
      targets("bridge-targets", v.to),
    ].filter(Boolean));
    rest.querySelector("[name=targetHost]")?.setAttribute("list", "bridge-targets");
  };
  draw();
  dialog(t(b ? "b_title" : "b_title_new"), [
    field(t("b_kind"), select("kind", v.kind, ["port", "device", "subnet"].map((k) => [k, t("k_" + k)]), draw)), rest,
  ], (f) => saveBridge({
    id: b?.id ?? "", name: f.get("name"), kind: f.get("kind"), from: f.get("from"), to: f.get("to"),
    proto: f.get("proto") || "tcp", listenPort: +f.get("listenPort"), targetHost: f.get("targetHost") || "", targetPort: +f.get("targetPort"),
    subnets: (f.get("subnets") || "").split(/[,\s]+/).filter(Boolean), enabled: v.enabled,
  }), b && h("button", { type: "button", className: "danger", onclick: async () => { await act("bridge/remove", { id: b.id }); $("dialog").close(); } }, t("remove")));
}

/* Sites */

function browserNote() {
  if (host.browser) return h("div", { className: "note" }, t("w_ready"));
  if (host.canProxy) return h("div", { className: "note warn" }, t("w_off"),
    h("div", { className: "row" }, h("button", { onclick: () => act("host/browser", { enabled: true }, t("s_saved")) }, t("w_turn_on"))));
  const pac = `http://127.0.0.1:${state.settings.proxyPort}/proxy.pac`;
  return h("div", { className: "note warn" }, t("w_manual"),
    h("div", { className: "copy", style: "margin-top:9px" }, h("code", { className: "mono" }, pac), h("button", { onclick: () => copy(pac) }, t("copy"))));
}

const checks = {}; // site id -> text
async function checkSite(s) {
  checks[s.id] = { text: t("pinging") };
  render();
  try {
    const r = await api("site/check", { id: s.id });
    checks[s.id] = { text: t("w_ok", Math.max(1, Math.round(r.latencyMs))) };
  } catch (e) { checks[s.id] = { text: e.message, bad: true }; }
  render();
}

function sitesPage() {
  const ready = state.profiles.length > 0;
  const add = () => primary(t("add_site"), () => siteForm(), !ready);
  if (!state.sites.length)
    return h("div", { className: "page" }, empty(t("no_sites"), t("no_sites_t") + (ready ? "" : " " + t("need_one")), add()));
  return h("div", { className: "page", "data-scroll": "sites" },
    h("div", { className: "head" }, h("div", { className: "grow" }, h("h1", {}, t("sites")), h("p", { className: "dim" }, t("sites_t"))), add()),
    browserNote(),
    h("div", { className: "list" }, state.sites.map((s) => {
      const st = !s.enabled ? "off" : netOf(s.profile).state === "on" ? "on" : "waiting";
      return h("div", { className: "item" + (s.enabled ? "" : " off") },
        h("div", { className: "row" },
          h("div", { className: "path" }, h("span", { className: "mono" }, s.host), h("span", { className: "arrow" }, "→"), netName(s.profile)),
          st !== "on" && pill(st, "l_"),
          h("button", { className: "quiet", onclick: () => checkSite(s) }, t("ping")),
          h("button", { className: "quiet", onclick: () => openURL(s.url) }, t("open")),
          h("button", { className: "quiet", onclick: () => siteForm(s) }, t("edit")),
          toggle("site-" + s.id, s.enabled, (on) => act("site/save", { ...s, enabled: on }), s.name || s.host)),
        h("div", { className: "meta small dim" }, s.name && h("strong", {}, s.name),
          checks[s.id] && h("span", { className: checks[s.id].bad ? "err" : "" }, checks[s.id].text)));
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
    field(t("b_name"), text("name", v.name)),
    host.canProxy && !host.browser && check("browser", true, t("w_browser"), t("w_browser_h")),
  ], async (d) => {
    await api("site/save", { id: s?.id ?? "", name: d.get("name"), url: d.get("url"), profile: d.get("profile"), enabled: v.enabled });
    page = "sites";
    if (d.has("browser")) await api("host/browser", { enabled: true }).catch((e) => toast(e.message));
  }, s && h("button", { type: "button", className: "danger", onclick: async () => { await act("site/remove", { id: s.id }); $("dialog").close(); } }, t("remove")));
}

/* Local ports */

function portsPage() {
  const ready = state.profiles.length > 0;
  const add = () => primary(t("add_port"), () => portForm(), !ready);
  if (!state.forwards.length)
    return h("div", { className: "page" }, empty(t("no_ports"), t("no_ports_t") + (ready ? "" : " " + t("need_one")), add()));
  return h("div", { className: "page", "data-scroll": "ports" },
    h("div", { className: "head" }, h("div", { className: "grow" }, h("h1", {}, t("ports")), h("p", { className: "dim" }, t("ports_t"))), add()),
    h("div", { className: "list" }, state.forwards.map((f) => {
      const local = `${f.listenHost.includes(":") ? `[${f.listenHost}]` : f.listenHost}:${f.listenPort}`;
      return h("div", { className: "item" + (f.enabled ? "" : " off") },
        h("div", { className: "row" },
          h("div", { className: "path" },
            h("span", { className: "mono" }, `${local} ${f.proto.toUpperCase()}`),
            h("span", { className: "arrow" }, "→"), netName(f.profile), h("span", { className: "mono" }, `${f.targetHost}:${f.targetPort}`)),
          pill(f.state, "l_"),
          h("button", { className: "quiet", onclick: () => copy(local) }, t("copy")),
          h("button", { className: "quiet", onclick: () => portForm(f) }, t("edit")),
          toggle("fw-" + f.id, f.enabled, (on) => act("forward/save", { ...f, enabled: on }), f.name || local)),
        h("div", { className: "meta small dim" }, f.name && h("strong", {}, f.name), stats(f)));
    })));
}

function portForm(f, preset) {
  const v = { profile: state.profiles[0].id, proto: "tcp", listenHost: "127.0.0.1", enabled: true, ...preset, ...f };
  const host = text("targetHost", v.targetHost, { required: true, placeholder: "nas" });
  host.setAttribute("list", "port-targets");
  const lists = h("span", {}, targets("port-targets", v.profile));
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
    page = "ports";
  }, f && h("button", { type: "button", className: "danger", onclick: async () => { await act("forward/remove", { id: f.id }); $("dialog").close(); } }, t("remove")));
}

/* Settings */


async function setHost(key, on) {
  moving = key;
  render();
  await act("host/" + key, { enabled: on }, t("s_saved"));
  moving = "";
  refresh(true);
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
    h("div", { className: "head" }, h("h1", {}, t("settings"))),
    h("div", { className: "settings" },
      h("section", {}, h("h2", {}, t("s_proxy")), h("p", { className: "dim" }, t("s_proxy_t")),
        state.proxyErr && h("div", { className: "note bad", style: "margin:0" }, state.proxyErr),
        opt("proxyEnabled", t("s_proxy_on")),
        opt("allowDirect", t("s_direct"), t("s_direct_h")),
        h("label", { className: "field", style: "width:130px" }, h("span", {}, t("s_port")),
          h("input", { type: "number", id: "set-port", min: 1, max: 65535, value: s.proxyPort, onchange: (e) => set({ proxyPort: Math.max(0, Math.min(65535, Math.trunc(+e.target.value))) }) })),
        host.canProxy && hostOpt("browser", t("w_browser"), t("w_browser_h")),
        s.proxyEnabled && [
          code(t("s_pac"), `http://${addr}/proxy.pac`, t("s_pac_h")),
          code(t("s_ssh"), `ssh -o ProxyCommand="${/\s/.test(state.exe) ? "tailscale-many" : state.exe} nc %h %p" user@nas`),
        ]),
      h("section", {}, h("h2", {}, t("s_app")),
        host.window && [
          opt("keepRunning", t("s_keep"), t(host.tray ? "s_keep_h" : "s_keep_no")),
          hostOpt("login", t("s_login"), t("s_login_h")),
          host.canServe && hostOpt("service", t("s_service"), t("s_service_h")),
        ],
        h("label", { className: "field", style: "width:200px" }, h("span", {}, t("s_lang")),
          h("select", { id: "set-lang", onchange: (e) => set({ language: e.target.value }) },
            [["uk", "Українська"], ["en", "English"]].map(([v, l]) => h("option", { value: v, selected: v === s.language }, l)))),
        h("div", { className: "row" }, h("button", {
          onclick: async () => {
            try { await api("quit", {}); } catch { /* it may close before it answers */ }
            closed = true;
            document.body.replaceChildren(h("p", { className: "empty", style: "grid-column:1/-1" }, t("s_closed")));
          },
        }, t("s_quit")), h("span", { className: "dim small" }, t(host.service ? "s_quit_srv" : "s_quit_h"))),
        h("p", { className: "dim small" }, t("s_data", state.dataDir)))));
}

refresh();
setInterval(() => refresh(), 1500);
