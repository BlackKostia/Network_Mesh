"use strict";
/* Devices of all networks. Some networks say who is in them. For the others,
   the user adds devices by address, or the settings and the system know some. */

let inNetwork = "", query = "";
const pings = {}; // by device: { text, look, at }

// nearName calls a device without a name by what it is and its maker.
const nearName = (d) => d.maker && !d.sure ? t("dk_of", d.maker) : [d.sure && t("dk_" + d.kind), d.maker].filter(Boolean).join(" ") || (d.kind ? kindWords(d.kind, d.sure) : d.ip);
// kindOf says what a device is, if anything tells it: [kind, sure].
function kindOf(d) {
  if (d.near?.kind) return [d.near.kind, d.near.sure];
  const os = [[/^(ios|android)$/i, "phone"], [/^tvos$/i, "tv"], [/^(windows|linux|macos|freebsd|openbsd)$/i, "computer"]].find(([re]) => re.test(d.os));
  return os ? [os[1], true] : ["device", false];
}
const kindWords = (kind, sure) => sure ? t("dk_" + kind) : t("dk_maybe", t("dk_" + kind).toLowerCase());
// aboutNear is what a device in the same network told, and what follows from it.
function aboutNear(d) {
  const x = d.near;
  if (!x) return [];
  const by = !x.sure && x.by === "itself" ? "hint" : x.by;
  return [
    x.kind && !(d.from === "near" && !x.name && (x.sure || !x.maker)) && h("span", { title: t(by === "router" ? "dk_by_router" : "dk_" + by) }, kindWords(x.kind, x.sure)),
    d.name !== nearName(x) && x.maker, x.model,
    x.through && t("dk_through"), !x.maker && x.chip && t("dk_chip", x.chip), !x.maker && x.hidden && h("span", { title: t("dk_hidden_h") }, t("dk_hidden")),
  ].filter(Boolean);
}

// macOf is the hardware address of a device and what to know about it. Only
// networks such as Wi-Fi and ZeroTier have these addresses.
function macOf(d) {
  const x = d.near, seen = x?.mac || !x?.through && d.client?.mac;
  if (seen) return [seen, x?.virtual ? "mac_virtual" : x?.hidden ? "dk_hidden_h" : ""];
  const known = state.hardware || {}, dev = d.net.devs.find((id) => known[id + " " + plain(d.host)]);
  if (dev) return [known[dev + " " + plain(d.host)], "mac_virtual"];
  return d.peer && known[d.peer.id] ? [known[d.peer.id], "mac_lan"] : ["", ""];
}

const plain = (host) => host.replace(/\/(32|128)$/, "");
function devicesOf(n) {
  const out = [], seen = new Set(), near = (state.nearby || []).filter((d) => isNet(n, d.net));
  const homes = far ? [] : routersIn(n);
  const add = (d) => {
    const key = plain(d.host).toLowerCase();
    if (seen.has(key) || d.ips?.some((ip) => seen.has(ip))) return;
    [key, ...(d.ips || [])].forEach((k) => seen.add(k));
    const at = (test) => homes.flatMap((r) => r.clients.filter((c) => !c.self && test(c)).map((c) => [r, c]))[0];
    const [router, client] = at((c) => c.ip && c.ip === key) || at((c) => c.also?.includes(key)) || [];
    out.push({ net: n, router, client, os: "", ips: [], routes: [], address: d.host, online: n.state === "on", near: near.find((x) => x.ip === key), ...d, key: (n.side || n.id) + " " + d.host });
  };
  for (const d of state.devices || []) if (isNet(n, d.net)) add({ name: d.name, host: d.host, from: "manual", own: d });
  if (n.p) for (const d of n.p.state === "on" ? n.p.peers : []) add({ name: d.name, host: d.dns || d.ips[0], address: d.addr || d.ips[0] || "", dns: d.dns, ips: d.ips, os: d.os, user: d.user, routes: d.routes, online: d.online, from: "network", peer: d });
  const o = n.official;
  for (const d of o?.peers || []) add({ name: d.name, host: o.names && d.dns || d.ips[0], address: d.ips[0], dns: o.names ? d.dns : "", ips: d.ips, os: d.os, user: d.user, routes: d.routes, online: d.online, from: "network", peer: d });
  const w = n.vpn && vpnInfo[n.id]?.wireguard;
  if (w) for (const p of w.peers || []) for (const a of p.allowedIPs || [])
    if (/^\d+(\.\d+){3}(\/32)?$/.test(a) && out.length < 200) add({ name: plain(a), host: plain(a), from: "settings" });
  // The router knows more devices than the computer, and the user's names.
  for (const r of homes) for (const c of r.clients) if (!c.self) {
    add({ ...clientLooks(r, c), host: c.ip || c.mac, from: "router", online: c.online, router: r, client: c });
  }
  for (const d of near) add({ name: d.name || nearName(d), host: d.ip, from: "near", ...d.last && { online: false } });
  return out;
}
function allDevices() {
  const list = networks(), out = list.flatMap(devicesOf);
  // A device stays although its network is not there now.
  for (const d of state.devices || []) if (!list.some((n) => isNet(n, d.net)))
    out.push({ net: { id: d.net, side: d.net, devs: [], kind: "", name: sideOf(d.net).name, state: "off" }, name: d.name, host: d.host, address: d.host, os: "", ips: [], routes: [], online: false, from: "manual", own: d, key: d.net + " " + d.host });
  return out;
}

const delay = (ms) => ms < 10 ? ms.toFixed(1) : Math.round(ms);
async function pingDevice(d, quietly) {
  pings[d.key] = { text: t("pinging"), look: "wait", at: Date.now() };
  if (!quietly) render();
  try {
    const r = await api("profile/ping", { id: d.net.side, ip: d.peer ? d.peer.ips[0] : d.host });
    pings[d.key] = { look: "on", at: Date.now(), text: !d.net.p ? t("dv_answers", delay(r.latencyMs)) : r.direct ? t("ping_direct", delay(r.latencyMs)) : t("ping_relay", delay(r.latencyMs), r.via) };
  } catch (e) { pings[d.key] = { look: "off", at: Date.now(), text: d.net.p ? e.message : t("dv_no_ping") }; }
  if (!busy()) render();
}
// seek asks the devices whose networks do not tell whether they are there.
function seek(list) {
  for (const d of list)
    if ((d.from === "manual" || d.from === "settings") && d.net.state === "on" && d.net.side && !(Date.now() - pings[d.key]?.at < 60000)) setTimeout(() => pingDevice(d, true));
}

// deviceStatus is the state for the dot and what to say about it.
function deviceStatus(d) {
  const p = pings[d.key];
  if (d.net.state !== "on") return ["off", t("dv_net_off")];
  if (p) return [p.look, p.text];
  if (d.peer?.idle) return ["off", t("dv_idle")];
  if (d.peer) return [d.online ? "on" : "off", t(!d.online ? "offline" : d.peer.direct ? "direct" : "online")];
  if (d.client && !d.client.online) return ["off", t("rt_gone")];
  if (d.from === "near" && d.near.last) return ["off", t("dv_was", when(d.near.last))];
  return d.from === "near" || d.client ? ["on", t("dv_near")] : ["off", t("dv_unknown")];
}

const showDevices = (id) => go("devices", () => { inNetwork = id; query = ""; deviceView = "list"; });
// findDevices are those of the list that the search finds, in its order.
function findDevices(test) {
  loadPeers();
  const q = query.trim().toLowerCase();
  const found = allDevices().filter(test)
    .filter((d) => !q || [d.name, d.host, d.address, d.os, d.user || "", d.net.name, d.net.kind, kindOf(d)[0] === "device" ? "" : t("dk_" + kindOf(d)[0]), d.near?.maker || "", d.near?.model || "", ...d.ips, ...d.routes].some((s) => s.toLowerCase().includes(q)) || macOf(d)[0].includes(q.replaceAll("-", ":")))
    .sort((a, b) => b.online - a.online || !!a.net.computer - !!b.net.computer || a.name.localeCompare(b.name, undefined, { numeric: true }));
  seek(found.slice(0, 24));
  return found;
}
const searchField = () => h("input", { type: "text", id: "search", className: "search", placeholder: t("search"), "aria-label": t("search"), value: query, oninput: (e) => { query = e.target.value; render(); } });
const lookButton = () => h("button", { disabled: looking, title: t("dv_look_h"), onclick: lookNearby }, t(looking ? "dv_looking" : "dv_look"));
const seekLine = () => h("p", { className: "dim small", style: "padding:14px 0" }, t("sk_ask"), " ", h("button", { className: "link", onclick: seekForm }, t("sk_open")));
const internetTable = (found) => h("table", { className: "devices internet" },
  h("thead", {}, h("tr", {}, h("th", {}, t("device")), h("th", {}, t("address")), h("th", {}, t("rt_internet")), h("th", {}))),
  h("tbody", {}, found.map(internetRow)));
const deviceTable = (found) => h("table", { className: "devices" },
  h("thead", {}, h("tr", {}, h("th", {}, t("device")), h("th", {}, t("address")), h("th", {}, t("p_net")), h("th", {}, t("connection")), h("th", {}))),
  h("tbody", {}, found.map(deviceRow)));
// macLine shows the hardware address in the list to experienced users.
const macLine = (d) => expert() && macOf(d)[0] && h("div", { className: "dim small mono" }, macOf(d)[0]);

function devicesPage() {
  const tab = (id) => h("button", { className: "choice", "aria-pressed": String(deviceView === id), onclick: () => { deviceView = id; render(); } }, t("dt_" + id));
  const tabs = (...more) => h("div", { className: "choices" }, tab("list"), !far && tab("files"), tab("spare"), more.length > 0 && h("div", { className: "filters" }, more));
  if (deviceView === "files" && !far) return h("div", { className: "page", "data-scroll": "files" },
    title("devices", t("fl_t"), "files", h("button", { onclick: () => linkFile() }, t("fl_link")), primary(t("fl_choose"), sendFile)), tabs(), filesView());
  if (deviceView === "spare") return h("div", { className: "page", "data-scroll": "spare" }, title("devices", "", "spare"), tabs(), spareView());
  const nets = networks();
  if (!nets.some((n) => n.id === inNetwork)) inNetwork = "";
  const q = query.trim(), found = findDevices((d) => !inNetwork || d.net.id === inNetwork);
  const one = inNetwork ? netFor(inNetwork) : nets.length === 1 && nets[0], homes = far ? [] : one ? routersIn(one) : state.routers || [];
  lookRouters(homes);
  const internet = one && homes.length > 0; // the list is about the internet then
  const near = !far && nets.some((n) => n.computer && (!inNetwork || n.id === inNetwork));
  return h("div", { className: "page", "data-scroll": "devices" },
    title("devices", t(state.allApps.state === "on" ? "dv_t_apps" : "dv_t"), "devices", near && lookButton(), nets.length > 0 && primary(t("dv_add"), () => deviceForm(null, { net: inNetwork && netFor(inNetwork).side || undefined }))),
    tabs(
      nets.length > 1 && h("select", { id: "in-network", "aria-label": t("p_net"), onchange: (e) => { inNetwork = e.target.value; e.target.blur(); render(); } },
        [["", t("dv_all")], ...nets.map((n) => [n.id, n.name])].map(([id, name]) => h("option", { value: id, selected: id === inNetwork }, name))),
      searchField()),
    homes.map((r) => routerCard(r, true)), !homes.length && (!one || one.computer) && routerOffer(one),
    found.length ? internet ? internetTable(found) : deviceTable(found)
      : q || !inNetwork && allDevices().length ? h("p", { className: "dim", style: "padding:26px 0" }, t("nothing"))
        : empty(t("dv_none"), t("dv_none_t"), nets.every((n) => n.computer) && primary(t("add_network"), addNetwork)),
    near && !q && seekLine());
}

let looking = false;
async function lookNearby() {
  looking = true;
  render();
  let failed = false;
  try { await api("device/look", {}); } catch (e) { failed = true; toast(e.message); }
  looking = false;
  await refresh(true);
  const seen = (state.nearby || []).filter((d) => !d.last), n = seen.length, phones = seen.filter((d) => d.kind === "phone").length;
  if (!failed) toast(n ? t("dv_found", n) + (phones ? t("dv_found_phones", phones) : "") : t("dv_found_none"));
}

// seekForm looks for one device by its address, and says why it can't be seen.
function seekForm() {
  const answer = h("div", { role: "status" });
  const form = dialog(t("sk_t"), [h("p", {}, t("sk_how")), field(t("sk_ip"), text("ip", "", { placeholder: "192.168.1.57", required: true, inputMode: "decimal" })), answer], async (f) => {
    const ip = f.get("ip").trim();
    answer.replaceChildren(h("p", { className: "dim" }, t("sk_wait")));
    let r;
    try { r = await api("device/seek", { ip }); } catch (e) { answer.replaceChildren(); throw e; }
    if (r.state === "found") {
      inNetwork = query = "";
      await refresh(true);
      return toast(t("sk_found", ip));
    }
    const list = { self: [], silent: ["sk_awake", "sk_guest", "sk_second"], other: ["sk_same", "sk_ap", "sk_vpn"] }[r.state];
    answer.replaceChildren(h("div", { className: "note warn" }, h("strong", {}, t("sk_" + r.state, ip, (r.nets || []).join(", "))),
      list.length > 0 && h("ul", { className: "plain" }, list.map((k) => h("li", {}, t(k))))));
    throw new Error(""); // the dialog stays open
  });
  form.querySelector(".actions .primary").textContent = t("sk_do");
}

function deviceRow(d) {
  const [st, words] = deviceStatus(d), ip = d.ips[0] || "", [kind, sure] = kindOf(d);
  const about = [d.os, ...aboutNear(d), ["manual", "settings"].includes(d.from) && t("dv_from_" + d.from), d.routes.length && t("routes", d.routes.join(", ")), reserveOf(d) && t("r_has")].filter(Boolean);
  return h("tr", { className: d.online || d.peer?.idle ? "" : "offline" },
    h("td", {}, h("div", { className: "kinded" }, h("span", { className: "what" + (sure ? "" : " maybe"), title: kind === "device" ? t("dk_device") : kindWords(kind, sure) }, icon("k_" + kind)),
      h("div", {}, copyable(h("strong", {}, d.name), d.dns || d.host), h("div", { className: "dim small" }, about.flatMap((x, i) => i ? [" · ", x] : [x]))))),
    h("td", {}, copyable(h("span", { className: "mono" }, d.address), d.address), ip && ip !== d.address && h("div", { className: "dim small mono" }, ip), macLine(d)),
    h("td", {}, h("span", { className: "row called" }, h("button", { className: "link cut", title: d.net.name, onclick: () => showNetwork(d.net.id) }, d.net.name), kindTag(d.net))),
    h("td", {}, d.client?.paused || d.client?.blocked ? internetOf(d) : status(st, words)),
    h("td", {},
      h("button", { className: "quiet", disabled: d.net.state !== "on", onclick: () => pingDevice(d) }, t("ping")),
      host.window && h("button", { className: "quiet", disabled: d.net.state !== "on", onclick: () => connectForm(d) }, t("connect")),
      h("button", { className: "quiet", onclick: () => deviceMenu(d), title: t("m_more"), "aria-label": t("m_more") + ": " + d.name }, "⋯")));
}

function deviceForm(d, preset) {
  const v = { net: firstNet(), ...Object.fromEntries(Object.entries(preset || {}).filter(([, x]) => x !== undefined)), ...d };
  dialog(t(d ? "dv_edit" : "dv_add"), [
    h("p", { className: "dim small" }, t("dv_add_t")),
    field(t("p_net"), sideSelect("net", v.net, "one")),
    field(t("dv_address"), text("host", v.host, { required: true, className: "mono", placeholder: "10.9.0.20" }), t("dv_address_h")),
    field(t("f_name"), text("name", v.name && v.name !== v.host ? v.name : "", { placeholder: t("dv_name_ph") })),
  ], (f) => api("device/save", { id: d?.id ?? "", net: f.get("net"), host: f.get("host"), name: f.get("name") }), d && removeButton(d.name, "device/remove", d.id));
}

// deviceMenu holds all ways to use a device, in groups. They are the same in
// every network.
function deviceMenu(d) {
  const r = reserveOf(d), side = d.net.side, on = d.net.state === "on", pinned = pinOf(d);
  const [mac, about] = macOf(d), rules = d.net.computer && !far && routersIn(d.net)[0];
  const groups = [
    ["dm_use",
      host.window && on && [t("connect"), t("dm_connect"), () => connectForm(d)],
      !far && on && [t("fl_send"), t(direct(d) ? "fl_send_t" : "fl_send_link_t"), () => sendTo(d)],
      !far && [t(pinned ? "pn_off" : "pn_on"), t("dm_pin"), () => act("pin", { net: side, host: d.host, name: d.name, on: !pinned })]],
    ["dm_give",
      [t("dm_bridge"), t("dm_bridge_t"), () => startBridge({ from: otherNet(d.net), to: side, targetHost: d.host })],
      !far && [t("dm_guest"), t("dm_guest_t"), () => inviteForm({ net: side, via: otherNet(d.net), address: "http://" + d.host })]],
    [d.net.computer && !far ? "dm_net" : "dm_name",
      ...routerItems(d), wayItem(d),
      d.from === "manual" ? [t("dv_edit"), t("dv_edit_t"), () => deviceForm(d.own)] : d.from !== "network" && !d.client && [t("dv_name"), t("dv_name_t"), () => deviceForm(null, { net: side, host: d.host, name: d.name })]],
    ["dm_help",
      on && [t("ping"), t("ping_menu"), () => { $("dialog").close(); pingDevice(d); }],
      [t("why_title"), t("dm_why"), () => whyFor(d.host, side)],
      state.watches && [t("wt_menu"), t("dm_watch"), () => watchForm(null, { net: side, host: d.host, name: d.name })]],
  ].map(([key, ...items]) => [key, items.filter(Boolean)]);
  const pro = [
    !far && [t("nw_open_site"), t("nw_open_site_t"), () => siteForm(null, { profile: side, url: "http://" + d.host })],
    !far && [t("m_port"), t("m_port_t"), () => portForm(null, { profile: side, targetHost: d.host })],
    [t(r ? "r_title" : "r_title_new"), t("r_menu"), () => r ? reserveForm(r) : reserveForm(null, slug(d.name), sameDevices().find(([n]) => n === slug(d.name))?.[1] || [{ net: side, host: d.host }])],
    rules && !d.client?.self && (mac || v4(d.host) !== null) && [t("ru_add"), t("dm_rule"), () => ruleForm(rules, mac || d.host)],
  ].filter(Boolean);
  const item = ([label, more, onclick]) => h("button", { type: "button", className: "act", onclick }, h("strong", {}, label), h("span", { className: "dim small" }, more));
  const part = ([key, items]) => items.length > 0 && h("section", { className: "acts-part" }, h("h3", {}, t(key)), items.map(item));
  dialog(d.name, [h("p", { className: "dim small" }, `${d.net.name} · ${d.address}`),
    h("div", { className: "menu parts" }, h("div", {}, groups.slice(0, 2).map(part)), h("div", {}, groups.slice(2).map(part))),
    h("details", { open: expert() }, h("summary", {}, t("pro")), h("div", {},
      mac && h("div", { className: "hardware" }, h("div", { className: "row" }, h("span", { className: "dim small" }, t("mac")), copyable(h("span", { className: "mono" }, mac), mac)), about && h("div", { className: "dim small" }, t(about))),
      h("div", { className: "parts" }, pro.map(item))))], null);
  $("dialog").classList.add("medium");
}
const menu = (name, about, items, more) => dialog(name, [h("p", { className: "dim small" }, about), more, h("div", { className: "menu" },
  items.filter(Boolean).map(([label, more, onclick]) => h("button", { type: "button", className: "topic", onclick }, h("strong", {}, label), h("span", { className: "dim small" }, more))))], null);

// otherNet is where people who get access probably are. Bridges need an
// adapter there.
const otherNet = (n) => { const o = networks().find((x) => x.id !== n.id && !x.computer && x.state === "on"); return o ? o.p ? o.id : o.devs[0] : ANY; };

function subnetMenu(n, r) {
  const ours = n.p ? ANY : state.profiles.find((p) => p.state === "on")?.id ?? state.profiles[0]?.id;
  menu(r, n.name, [
    !r.includes(":") && ours && [t("nw_open_bridge"), t("nw_open_net_t"), () => startBridge({ kind: "subnet", from: ours, to: n.side, subnets: [r] })],
    n.p && !r.includes(":") && state.net.supported && [t("nw_open_here"), t("nw_open_here_t"), async () => {
      $("dialog").close();
      try { await saveBridge({ id: "", name: "", kind: "subnet", from: ANY, to: n.id, subnets: [r], proto: "tcp", enabled: true }); } catch (e) { toast(e.message); }
    }],
    [t("dv_add"), t("nw_add_behind"), () => deviceForm(null, { net: n.side, host: r.split("/")[0].replace(/\.0$/, ".") })],
  ]);
}

/* Remote access */

function connectForm(d) {
  const windows = /windows/i.test(d.os);
  const f = dialog(t("x_title", d.name), [
    field(t("x_kind"), select("kind", windows ? "rdp" : "ssh", [["ssh", t("x_ssh")], ["rdp", t("x_rdp")]])),
    h("div", { className: "two port" }, field(t("x_user"), text("user", state.users?.[d.net.side + "/" + d.host], { placeholder: windows ? "" : "root" })),
      field(t("b_port"), h("input", { type: "number", name: "port", min: 1, max: 65535 }))),
    h("p", { className: "dim small" }, t("x_h")),
  ], async (v) => {
    get.hidden = advice.hidden = true;
    try {
      await api("host/connect", { kind: v.get("kind"), profile: d.net.side, host: d.host, user: v.get("user").trim(), port: +v.get("port"), force });
    } catch (x) {
      get.hidden = x.code !== "no_mstsc";
      if (x.code === "no_desktop") {
        advice.hidden = false;
        force = true;
        go.textContent = t("x_anyway");
      }
      throw x;
    }
  });
  // Windows' own program for remote desktops, which can be uninstalled.
  const get = h("button", { type: "button", hidden: true, onclick: () => openURL("https://go.microsoft.com/fwlink/?linkid=2247659") }, t("x_get_rdp"));
  f.querySelector(".actions .primary").before(get);
  // The device was asked first, and does not accept a remote desktop.
  let force = false;
  const advice = h("div", { className: "note warn", hidden: true }, h("strong", {}, t("x_there")),
    h("ul", { className: "plain" }, ["x_there_awake", "x_there_set", "x_there_home", "x_there_way"].map((k) => h("li", {}, t(k)))));
  f.querySelector(".actions").before(advice);
  const go = f.querySelector(".actions .primary");
  const kind = f.querySelector("[name=kind]"), num = f.querySelector("[name=port]");
  f.addEventListener("input", () => {
    force = false;
    advice.hidden = true;
    go.textContent = t("connect");
  });
  const hint = () => { num.placeholder = kind.value === "ssh" ? "22" : "3389"; };
  kind.addEventListener("change", hint);
  hint();
  go.textContent = t("connect");
}
