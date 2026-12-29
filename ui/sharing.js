"use strict";
/* A VPN of this computer for other devices at home */

let sharingBusy = false;
const canShare = () => !far && !!host.home;
// Devices can also go through this computer and on without a VPN.
const DIRECT = "direct";
const isDirect = () => canShare() && host.home.vpn === DIRECT;
// ht takes the text for that way if it has one of its own.
const ht = (direct, key, ...rest) => t(direct && STRINGS.en[key + "_d"] ? key + "_d" : key, ...rest);
const sharedVPN = () => isDirect() ? t("hv_direct") : vpnOf(host.home.vpn)?.name || t("hv_gone");
// Only a VPN that brings the whole internet is of use to a television.
const leadsOut = (x) => x.on && (x.only || (host.lock?.whole || []).includes(x.id));
const lockedOut = (x) => host.lock?.on && !host.lock.vpns.includes(x.id);
const shareVPNs = () => (host.vpn?.vpns || []).filter((x) => x.on || x.id === host.home.vpn);
const sharingState = () => !canShare() || !host.home.on ? "off" : host.home.status === "works" && host.home.moved ? "moved" : host.home.status;

async function setSharing(id) {
  sharingBusy = true;
  render();
  try { await api("host/home", { id }); } finally { sharingBusy = false; await refresh(true); }
}
const stopSharing = () => {
  const r = sendingRouter();
  confirmBox(ht(isDirect(), r ? "hv_off_r" : "hv_off_t", r?.name), t("hv_off"), async () => {
    if (r) await api("router/back", { id: r.id }); // before the devices lose the computer
    await setSharing("");
  });
};
// The router that sends devices through this computer, and the one that could.
const sendingRouter = () => (state.routers || []).find((r) => r.sending);
function homeRouter() {
  const gate = (state.nearby || []).find((d) => d.gateway && !netFor(d.net)?.vpn)?.ip;
  return sendingRouter() || (state.routers || []).find((r) => r.host.split(":")[0] === gate) || (state.routers || []).find((r) => r.traits.send && r.state !== "away");
}
const sentNames = (r, v = r.sending) => v.all ? t("hv_all_home") : v.devices.map((mac) => { const c = r.clients.find((x) => x.mac === mac); return c?.name || c?.ip || mac; }).join(", ");
// isSent tells a device that the router sends from one with typed numbers.
const isSent = (r, ip) => r.sending.set && (r.sending.all || r.clients.some((c) => c.ip === ip && r.sending.devices.includes(c.mac)));
async function freeDevices(on) {
  sharingBusy = true;
  render();
  try { await api("host/homefree", { enabled: on }); } catch (e) { toast(e.message); }
  sharingBusy = false;
  await refresh(true);
}

// chain draws the way from a device to the internet.
const shareChain = (cut, router, direct) => h("div", { className: "toweb" + (cut ? " cut" : ""), role: "img", "aria-label": ht(direct, cut ? "hv_chain_cut" : router === "vpn" ? "hv_chain_rv" : router === "wifi" ? "hv_chain_w" : router ? "hv_chain_r" : "hv_chain") },
  h("span", {}, icon("k_tv"), t("hv_device")), h("i"), router && [h("span", {}, icon(router === "wifi" ? "wifi" : "k_router"), t(router === "wifi" ? "hv_wifi" : "hv_router")), router !== "vpn" && h("i")], router !== "vpn" && h("span", {}, icon("k_computer"), t("hv_computer")), h("i", { className: direct ? "" : "vpn" }), h("span", {}, icon("globe"), t("hv_internet")));

function shareDevice(d) {
  const known = (state.routers || []).flatMap((r) => r.clients).find((c) => c.ip === d.ip && c.name);
  const near = (state.nearby || []).find((x) => x.ip === d.ip) || known?.near;
  return { ...d, name: known?.name || near && (near.name || near.model || nearName(near)) || t("hv_unnamed"), kind: near?.kind || "device" };
}

const sharePill = (d, s) => s === "works" || s === "moved" ? d.works ? h("span", { className: "pill ok" }, ht(isDirect(), "hv_through")) : h("span", { className: "pill warn" }, t("hv_trying"))
  : s === "open" ? h("span", { className: "pill warn" }, t("hv_direct")) : h("span", { className: "pill bad" }, t("hv_closed"));

// routerVPNView is a VPN that a router itself holds. It needs no computer.
function routerVPNView(r) {
  const v = r.vpn, away = r.state === "away", look = away || !v.known ? "wait" : v.works ? "on" : "error";
  if (!away && r.state !== "error") api("router/vpnlook", { id: r.id }).catch(() => {});
  return [
    h("div", { className: "sum " + look }, dot(look),
      h("div", { className: "grow" }, h("strong", {}, t(away ? "hv_rv_away" : !v.known ? "hv_rv_asking" : v.works ? "hv_works" : "hv_down", v.name)), h("div", { className: "dim small" }, t("hv_rv_way", r.name))),
      h("button", { onclick: () => routerVPNForm(r) }, t("edit")),
      h("button", { className: "danger", onclick: () => confirmBox(t("hv_rv_off_t"), t("hv_off"), () => api("router/vpnend", { id: r.id })) }, t("hv_off"))),
    v.trial && h("div", { className: "note warn" }, t("hv_trial_n", rtTime(v.trial)), h("div", { className: "row" },
      primary(t("hv_keep"), () => keepSending(r)), h("button", { onclick: () => undoSending(r) }, t("hv_undo")))),
    v.known && !v.works && !away && h("div", { className: "note bad" }, t("hv_rv_down_t")),
    shareChain(v.known && !v.works, "vpn"),
    h("p", {}, t("hv_rv_uses", sentNames(r, v))),
  ];
}

function sharingView() {
  const x = host.home, s = sharingState(), name = x.on && sharedVPN(), held = (state.routers || []).filter((r) => r.vpn).map(routerVPNView);
  if (s === "off" && held.length) return [held, h("p", {}, h("button", { className: "link", disabled: sharingBusy, onclick: () => shareVPNForm() }, t("hv_rv_too")))];
  if (s === "off") return h("div", { className: "hero" }, h("h2", {}, t("hv_hero")), h("p", { className: "dim" }, t("hv_hero_t")), shareChain(),
    h("div", { className: "row" }, primary(t("hv_start"), () => shareVPNForm(), sharingBusy)),
    h("p", { className: "dim small" }, t("hv_start_d"), " ", h("button", { className: "link", disabled: sharingBusy, onclick: () => shareVPNForm(null, DIRECT) }, t("hv_start_d_do"))));
  const r = sendingRouter(), devices = x.devices.map(shareDevice), look = { works: "on", moved: "wait", open: "wait", away: "off" }[s] || "error";
  const again = (label) => h("button", { disabled: sharingBusy, onclick: () => setSharing(x.vpn).catch((e) => toast(e.message)) }, t(label));
  return [
    held,
    h("div", { className: "sum " + look }, dot(look),
      h("div", { className: "grow" }, h("strong", {}, ht(isDirect(), { works: "hv_works", moved: "hv_works", down: "hv_down", open: "hv_open", away: "hv_away", nowifi: "hv_nowifi" }[s] || "hv_failed", name)),
        h("div", { className: "dim small" }, r ? [t("hv_way_r", r.name), " ", t("hv_way_r_t")] : [x.wifi && t("hv_way_w") + " ", t("hv_way")])),
      h("button", { disabled: sharingBusy, onclick: () => shareVPNForm() }, t("edit")),
      h("button", { className: "danger", disabled: sharingBusy, onclick: stopSharing }, t("hv_off"))),
    r?.sending.trial && h("div", { className: "note warn" }, t("hv_trial_n", rtTime(r.sending.trial)), h("div", { className: "row" },
      primary(t("hv_keep"), () => keepSending(r)), h("button", { onclick: () => undoSending(r) }, t("hv_undo")))),
    r && !r.sending.set && h("div", { className: "note warn" }, ht(isDirect(), "hv_not_sent", r.name)),
    s === "down" && h("div", { className: "note bad" }, t("hv_down_t"), h("div", { className: "row" },
      vpnOf(x.vpn) && primary(t("k_connect"), () => vpnAct(x.vpn, "host/vpn", { id: x.vpn, enabled: true }), vpnBusy.has(x.vpn)),
      h("button", { disabled: sharingBusy, onclick: () => freeDevices(true) }, t("hv_free")))),
    s === "open" && h("div", { className: "note warn" }, t("hv_open_t", new Date(x.open * 1000).toLocaleTimeString(state.settings.language, { hour: "2-digit", minute: "2-digit" })),
      h("div", { className: "row" }, h("button", { disabled: sharingBusy, onclick: () => freeDevices(false) }, t("k_close")))),
    s === "away" && h("div", { className: "note" }, t("hv_away_t"), h("div", { className: "row" }, again("hv_here"))),
    s === "nowifi" && h("div", { className: "note bad" }, t("hv_nowifi_t"), h("div", { className: "row" }, h("button", { disabled: sharingBusy, onclick: async () => {
      try { await wifiForm(x.vpn, await api("host/homewifi", {})); } catch (e) { toast(e.message); }
    } }, t("k_again")))),
    s === "moved" && !r && h("div", { className: "note warn" }, t("hv_moved", x.was, x.numbers.gateway), h("div", { className: "row" }, again("hv_moved_ok"))),
    s === "greedy" && h("div", { className: "note bad" }, ht(isDirect(), "hv_greedy", name), !isDirect() && h("div", { className: "row" }, again("hv_fix"))),
    s === "rules" && h("div", { className: "note bad" }, t("hv_rules"), h("div", { className: "row" }, h("button", { onclick: () => go("access") }, t("t_show")))),
    (s === "stopped" || s === "failed") && h("div", { className: "note bad" }, t(s === "stopped" ? "hv_stopped" : "hv_failed_t", x.error), h("div", { className: "row" }, again("k_again"))),
    host.lock?.on && !host.lock.vpns.includes(x.vpn) && h("div", { className: "note bad" }, ht(isDirect(), "hv_locked", name), h("div", { className: "row" }, h("button", { onclick: () => go("access") }, t("t_show")))),
    shareChain(["down", "greedy", "rules", "stopped", "failed", "nowifi"].includes(s), x.wifi ? "wifi" : !!r, isDirect()),
    r && h("p", {}, t("hv_sends", sentNames(r)), " ", h("button", { className: "link", onclick: () => sendForm(r) }, t("hv_choose"))),
    x.numbers?.v6 && !isDirect() && (r && !x.devices.some((d) => !isSent(r, d.ip)) ? h("p", { className: "dim small" }, t("hv_v6_shut")) : h("div", { className: "note warn" }, t("hv_v6"))),
    h("h2", {}, ht(isDirect(), "hv_who")),
    devices.length ? h("table", { className: "devices shared" },
      h("thead", {}, h("tr", {}, h("th", {}, t("device")), h("th", {}, t("address")), h("th", {}, t("hv_internet")))),
      h("tbody", {}, devices.map((d) => h("tr", {},
        h("td", {}, h("div", { className: "kinded" }, h("span", { className: "what" }, icon("k_" + d.kind)), h("strong", {}, d.name))),
        h("td", { className: "mono" }, d.ip), h("td", {}, sharePill(d, s))))))
      : h("p", { className: "dim" }, t("hv_nobody")),
    x.wifi && s !== "nowifi" && h("p", {}, h("button", { className: "link", onclick: () => wifiCard().catch((e) => toast(e.message)) }, t("hv_wifi_show"))),
    x.numbers && s !== "away" && h("p", {}, h("button", { className: "link", onclick: () => numbersForm() }, t("hv_more"))),
  ];
}

// autoWay says whether the router can lead this one device through the computer.
function autoWay(d) {
  const r = d.router || routersIn(d.net)[0], mac = d.client?.mac, has = (v) => v && (v.all || v.devices.includes(mac));
  const held = d.client?.paused || d.client?.blocked;
  const state = !canShare() ? "os" : !r ? "add" : has(r.vpn) ? "held" : has(r.sending) && !held ? "sent" : !r.traits.send ? "no" : r.vpn ? "both"
    : r.state === "away" || r.state === "error" ? "away" : !d.client ? "unlisted" : held ? "paused" : "can";
  return { state, r };
}
const throughUs = (d) => (host.home?.devices || []).some((x) => x.ip === (d.client?.ip || d.host));
// wayItem is in the menu of every device at home.
function wayItem(d) {
  const gate = (state.nearby || []).find((x) => x.gateway && isNet(d.net, x.net))?.ip;
  if (far || !d.net.computer || d.client?.self || d.host === gate || (state.routers || []).some((r) => r.host === d.host)) return null;
  return [t("hv_d_m"), t({ can: "hv_d_m_can", sent: "hv_d_m_on", held: "hv_d_m_on", add: "hv_d_m_add", os: "hv_d_m_os", no: "hv_d_m_no" }[autoWay(d).state] || "hv_d_m_wait"), () => deviceWays(d).catch((e) => toast(e.message))];
}
// deviceWays tells for one device which ways there are here, and why not.
async function deviceWays(d) {
  const { state: s, r } = autoWay(d), wifi = canShare() && host.os === "linux" ? await api("host/homewifi", {}).catch(() => null) : null;
  const typed = !["sent", "held"].includes(s) && throughUs(d);
  const named = r && (r.model && r.model !== r.name ? `${r.name}, ${r.model}` : r.name);
  const words = s !== "no" ? t("hv_d_" + s, r?.name) : ["tpcgi", "tprpm"].includes(r.kind) ? t("hv_d_no", named) + " " + t("hv_d_one") : t(r.kind === "mikrotik" ? "hv_d_later" : "hv_d_unknown", named);
  const close = (then) => () => { $("dialog").close(); then(); };
  const part = (good, name, words, off, ...buttons) => h("div", { className: "note " + (good ? "good" : "warn") }, h("strong", {}, name), h("div", {}, words), good && h("div", { className: "dim small" }, off), buttons.some(Boolean) && h("div", { className: "row" }, buttons));
  const button = (label, then) => h("button", { type: "button", onclick: then }, t(label));
  const wifiWhy = !wifi ? t("hv_d_wifi_os") : sendingRouter() ? t("hv_d_wifi_sent") : wifi.state !== "ready" && !host.home.wifi && t("hv_wifi_" + wifi.state, wifi.card);
  dialog(t("hv_d_t", d.name), [
    canShare() && h("p", { className: "dim" }, t("hv_d_about")),
    typed && h("div", { className: "note good" }, t("hv_d_typed")),
    part(["can", "sent", "held"].includes(s), t("hv_d_auto"), words, t(s === "held" ? "hv_d_off_held" : "hv_d_off_router"),
      s === "can" && button("hv_on", () => beginWay("router", d)), ["sent", "held", "both"].includes(s) && button("hv_d_show", close(() => go("devices", () => { deviceView = "home"; }))),
      s === "add" && button("rt_add", () => routerForm(null, (state.nearby || []).find((x) => x.gateway && isNet(d.net, x.net))?.ip))),
    canShare() && [h("h2", {}, t("hv_d_other")),
      part(!wifiWhy, t("hv_w_wifi"), wifiWhy || t("hv_d_wifi"), t("hv_d_off_wifi"), !wifiWhy && (host.home.wifi && host.home.on ? button("hv_wifi_show", () => wifiCard().catch((e) => toast(e.message))) : button("hv_d_wifi_do", () => beginWay("wifi", d)))),
      part(true, t("hv_w_type"), t("hv_d_type"), t("hv_d_off_type"), button("hv_d_type_do", () => beginWay("type", d))),
      h("p", { className: "dim small" }, t("hv_d_pause"))],
    h("p", { className: "small" }, routersThatWork()),
  ], null);
  $("dialog").classList.add("medium");
}
// beginWay takes the VPN that is shared already, or asks for one.
function beginWay(way, d) {
  const x = host.home, go = async (id) => {
    if (way === "router") return sendForm(d.router, id, d.client.mac);
    if (way === "wifi") return wifiForm(id, await api("host/homewifi", {}));
    await shareIt(id);
    if (host.home.on) await numbersForm();
  };
  if (x.on && !x.wifi && x.status === "works") go(x.vpn).catch((e) => toast(e.message));
  else shareVPNForm(go);
}

// shareVPNForm is the first step: which VPN.
function shareVPNForm(then, first) {
  const l = shareVPNs(), locked = host.lock?.on;
  const why = (x) => !x.on ? t("hv_is_off") : lockedOut(x) ? t("hv_is_locked") : !leadsOut(x) ? t("k_part_one") : "";
  const some = l.some((x) => !why(x));
  let chosen = (first || isDirect()) && !locked ? DIRECT : (l.find((x) => x.id === host.home.vpn && !why(x)) || l.find((x) => !why(x)))?.id;
  const list = h("div", { className: "vpnlist", role: "radiogroup", "aria-label": t("hv_which") }, l.map((x) => {
    const no = why(x);
    return h("label", { className: "vpnpick" + (no ? " no" : "") },
      h("input", { type: "radio", name: "vpn", value: x.id, checked: x.id === chosen, disabled: !!no, onchange: () => { chosen = x.id; } }),
      h("span", {}, h("strong", {}, x.name), h("span", { className: "dim small" }, x.kind + ". " + (no || t("hv_leads")))));
  }), h("label", { className: "vpnpick" + (locked ? " no" : "") },
    h("input", { type: "radio", name: "vpn", value: DIRECT, checked: chosen === DIRECT, disabled: locked, onchange: () => { chosen = DIRECT; } }),
    h("span", {}, h("strong", {}, t("hv_direct")), h("span", { className: "dim small" }, t(locked ? "hv_is_locked" : "hv_direct_t")))));
  const f = dialog(t("hv_which"), [list, !some && [h("div", { className: chosen === DIRECT ? "note" : "note warn" }, t("hv_none")), h("p", { className: "dim small" }, t("hv_rv_file_too")),
    h("div", { className: "row" }, h("button", { type: "button", onclick: () => pickRouterVPN() }, t("hv_w_vpn")), h("button", { type: "button", onclick: () => { $("dialog").close(); go("networks"); } }, t("hv_networks")))],
    h("p", { className: "dim small" }, t("hv_password")),
    host.os === "windows" && l.some((x) => x.kind === "WireGuard") && h("p", { className: "dim small" }, t("hv_wg"))], async () => {
    if (!chosen) throw new Error(t("hv_pick"));
    if (then) return then(chosen);
    if (!sendingRouter()) return wayForm(chosen);
    await shareIt(chosen);
  });
  f.querySelector(".actions .primary").textContent = t("hv_next");
}

// wifiForm makes a Wi-Fi network of this computer.
function wifiForm(id, wifi) {
  const f = dialog(t("hv_wifi_new"), [h("p", {}, t("hv_wifi_new_t")),
    field(t("hv_wifi_name"), text("name", wifi.name, { required: true, maxLength: 32 })), field(t("hv_wifi_password"), text("password", wifi.password, { required: true, minLength: 8, maxLength: 63, className: "mono" })),
    h("div", { className: "note" }, t("hv_wifi_apart"))], async (d) => {
    toast(t("hv_wifi_making"));
    await api("host/homewifiset", { id, name: d.get("name").trim(), password: d.get("password") });
    await refresh(true);
    await wifiCard();
  });
  f.querySelector(".actions .primary").textContent = t("hv_wifi_make");
}

// wifiCard says how to join that network.
async function wifiCard() {
  const w = await api("host/homewifi", {});
  const row = (label, value) => [h("span", { className: "dim" }, label), h("code", {}, value), h("button", { type: "button", onclick: () => copy(value) }, t("copy"))];
  const live = h("div", { role: "status" });
  const f = dialog(t("hv_wifi_join"), [h("div", { className: "wifi" }, w.qr && h("img", { src: w.qr, width: 200, height: 200, alt: t("hv_wifi_qr") }),
    h("div", {}, h("p", {}, t("hv_wifi_join_t")), h("div", { className: "typein" }, row(t("hv_wifi_name"), w.name), row(t("hv_wifi_password"), w.password)))), live]);
  $("dialog").classList.add("medium");
  f.querySelector(".actions .primary").textContent = t("hv_done");
  shareLive = () => {
    if (!f.isConnected || !$("dialog").open) { shareLive = null; return; }
    const good = (host.home?.devices || []).map(shareDevice).filter((d) => d.works);
    live.replaceChildren(good.length ? h("div", { className: "note good" }, h("strong", {}, t("hv_joined", good.map((d) => `${d.name} (${d.ip})`).join(", "))), " ", ht(isDirect(), "hv_joined_t", sharedVPN())) : h("div", { className: "note" }, status("wait", t("hv_waiting"))));
  };
  shareLive();
}

async function shareIt(id) {
  if (host.home.wifi || !host.home.on || host.home.vpn !== id || host.home.status !== "works") await setSharing(id);
}

// wayForm is the second step: how the devices get to this computer.
async function wayForm(id) {
  const wifi = host.os === "linux" ? await api("host/homewifi", {}).catch(() => null) : null;
  const r = homeRouter(), can = r?.traits.send, direct = id === DIRECT, how = direct ? t("hv_how_d") : t("hv_how", vpnOf(id)?.name);
  let way = "type";
  const card = (value, name, text, more, chain, no) => h("label", { className: "vpnpick way" + (no ? " no" : "") },
    h("input", { type: "radio", name: "way", value, checked: value === way, disabled: !!no, onchange: () => { way = value; } }),
    h("span", {}, h("strong", {}, name, " ", value === "type" && h("span", { className: "pill ok" }, t("hv_advised"))), chain, h("span", {}, no || text), !no && h("span", { className: "dim small" }, more)));
  const f = dialog(how, [h("div", { className: "vpnlist", role: "radiogroup", "aria-label": how },
    card("type", t("hv_w_type"), t("hv_w_type_t"), t("hv_way"), shareChain(false, false, direct)),
    card("router", t("hv_w_router"), ht(direct, "hv_w_router_t"), t("hv_w_router_pc"), shareChain(false, true, direct), r && !can && t("hv_w_router_no", r.model || r.name)),
    !direct && card("vpn", t("hv_w_vpn"), t("hv_w_vpn_t"), t("hv_w_vpn_pc"), shareChain(false, "vpn"), r && !r.traits.vpn && t("hv_w_vpn_no", r.model || r.name)),
    wifi && card("wifi", t("hv_w_wifi"), ht(direct, "hv_w_wifi_t"), t("hv_way"), shareChain(false, "wifi", direct), wifi.state !== "ready" && t("hv_wifi_" + wifi.state, wifi.card)))], async () => {
    if (way === "wifi") return wifiForm(id, wifi);
    if (way === "vpn") return pickRouterVPN();
    if (way === "router") {
      if (r) return sendForm(r, id);
      toast(t("hv_add_router"));
      return routerForm(null, "", null, (x) => x.traits.send ? sendForm(x, id) : toast(t("hv_w_router_no", x.model || x.name)));
    }
    await shareIt(id);
    if (host.home.on) await numbersForm();
  });
  $("dialog").classList.add("medium");
  f.querySelector(".actions .primary").textContent = t("hv_next");
}

// whoForm asks which devices at home use the VPN.
function whoForm(r, now, direct) {
  let all = !!now?.all;
  const list = r.clients.filter((c) => !c.self).sort((a, b) => b.online - a.online || (a.name || "я").localeCompare(b.name || "я"));
  const on = new Set(now?.devices || []), who = h("div", {}), seg = h("div", { className: "choices", role: "group", "aria-label": t("hv_whom") });
  const draw = () => {
    seg.replaceChildren(...[false, true].map((v) => h("button", { type: "button", className: "choice", "aria-pressed": String(v === all), onclick: () => { all = v; draw(); } }, t(v ? "hv_all" : "hv_some"))));
    who.replaceChildren(all ? direct ? "" : h("div", { className: "note" }, t("hv_all_t")) : list.length ? h("div", { className: "who" }, list.map((c) => h("label", {},
      h("input", { type: "checkbox", checked: on.has(c.mac), onchange: (e) => { e.target.checked ? on.add(c.mac) : on.delete(c.mac); } }), h("span", { className: "cut" }, c.name || c.mac), h("span", { className: "dim small mono" }, c.ip))))
      : h("p", { className: "dim" }, t("rt_who_none")));
  };
  draw();
  // No device means all of them.
  return { body: [seg, who], chosen: () => {
    if (!all && !on.size) throw new Error(t("e_rt_nobody"));
    return all ? [] : [...on];
  } };
}

// sendForm is the third step for the way through the router: which devices.
function sendForm(r, id, more) {
  const now = r.sending, direct = id ? id === DIRECT : isDirect(), who = whoForm(r, more ? { ...now, devices: [...now?.devices || [], more] } : now, direct);
  const f = dialog(ht(direct, "hv_whom"), [who.body, h("p", { className: "dim small" }, ht(direct, "hv_off_pc")), h("p", { className: "dim small" }, t("hv_again"))], async () => {
    const devices = who.chosen();
    toast(t("rt_working"));
    if (id) await shareIt(id);
    await api("router/send", { id: r.id, all: !devices.length, devices });
    await refresh(true);
    const x = sendingRouter();
    if (x?.sending.trial) trialForm(x); else toast(t("rt_saved"));
  });
  f.querySelector(".actions .primary").textContent = t(now ? "save" : "hv_on");
}

function pickRouterVPN() {
  const r = homeRouter();
  if (r) return r.traits.vpn ? routerVPNForm(r) : toast(t("hv_w_vpn_no", r.model || r.name));
  toast(t("hv_add_router"));
  routerForm(null, "", null, (x) => x.traits.vpn ? routerVPNForm(x) : toast(t("hv_w_vpn_no", x.model || x.name)));
}

// routerVPNForm gives the router a file of WireGuard, or changes who uses it.
function routerVPNForm(r) {
  const now = r.vpn, who = whoForm(r, now);
  let file = "", name = "";
  const said = h("span", { className: "dim small", role: "status" }, now ? t("hv_rv_now", now.name) : t("hv_rv_nofile"));
  const input = h("input", { type: "file", accept: ".conf,text/plain", hidden: true, onchange: async () => {
    const x = input.files[0];
    if (!x) return;
    if (x.size > 65536) return toast(t("e_rt_vpn_file"));
    file = await x.text();
    name = x.name.replace(/\.[^.]*$/, "");
    said.textContent = x.name;
  } });
  const f = dialog(t("hv_w_vpn"), [h("p", {}, t("hv_rv_file")), h("div", { className: "row" }, h("button", { type: "button", onclick: () => input.click() }, t("hv_rv_pick")), said, input),
    h("div", { className: "note" }, t("hv_rv_key")), h("h2", {}, t("hv_whom")), who.body, h("p", { className: "dim small" }, t("hv_rv_cut"))], async () => {
    if (!file && !now) throw new Error(t("hv_rv_nofile"));
    const devices = who.chosen();
    toast(t(file ? "hv_rv_working" : "rt_working"));
    await api("router/vpn", { id: r.id, name, file, all: !devices.length, devices });
    await refresh(true);
    const x = state.routers.find((x) => x.id === r.id);
    if (x?.vpn?.trial) trialForm(x); else toast(t("rt_saved"));
  });
  $("dialog").classList.add("medium");
  f.querySelector(".actions .primary").textContent = t(now ? "save" : "hv_on");
}

async function keepSending(r) {
  if ($("dialog").open) $("dialog").close();
  await act(r.vpn ? "router/vpnkeep" : "router/keep", { id: r.id }, t("hv_kept"));
}
async function undoSending(r) {
  if ($("dialog").open) $("dialog").close();
  toast(t("rt_working"));
  await act(r.vpn ? "router/vpnend" : "router/back", { id: r.id }, t("hv_undone"));
}

// trialForm is the last step. Without an answer the router goes back.
function trialForm(r) {
  const left = h("strong", { className: "mono" }), live = h("div", { role: "status" });
  const f = dialog(t("hv_trial"), [h("p", {}, t("hv_trial_t")), h("p", {}, t("hv_trial_left"), " ", left), live], async () => keepSending(r),
    h("button", { type: "button", onclick: () => undoSending(r) }, t("hv_undo")));
  f.querySelector(".actions .primary").textContent = t("hv_keep");
  [...f.querySelectorAll(".actions button")].find((b) => b.textContent === t("cancel"))?.remove();
  const until = new Date((r.vpn || r.sending).trial);
  const tick = () => {
    if (!f.isConnected || !$("dialog").open) return clearInterval(timer);
    const s = Math.max(0, Math.round((until - Date.now()) / 1000));
    left.textContent = `${Math.floor(s / 60)}:${String(s % 60).padStart(2, "0")}`;
    if (!s) { clearInterval(timer); $("dialog").close(); toast(t("hv_undone")); }
  };
  const timer = setInterval(tick, 1000);
  tick();
  shareLive = () => {
    if (!f.isConnected || !$("dialog").open) { shareLive = null; return; }
    if (r.vpn) {
      const v = state.routers.find((x) => x.id === r.id)?.vpn;
      if (v) api("router/vpnlook", { id: r.id }).catch(() => {});
      return live.replaceChildren(v?.works ? h("div", { className: "note good" }, t("hv_rv_joined", v.name)) : h("div", { className: "note" }, status("wait", t("hv_rv_asking", r.vpn.name))));
    }
    const good = (host.home?.devices || []).map(shareDevice).filter((d) => d.works);
    live.replaceChildren(good.length ? h("div", { className: "note good" }, h("strong", {}, t("hv_joined", good.map((d) => `${d.name} (${d.ip})`).join(", "))), " ", ht(isDirect(), "hv_joined_t", sharedVPN())) : h("div", { className: "note" }, status("wait", t("hv_waiting"))));
  };
  shareLive();
}

const SHARE_KINDS = ["tv", "ps", "xbox", "phone", "other"];
let shareKind = "tv", shareLive = null; // what the open dialog shows while it waits

// numbersForm says what to type into a device.
async function numbersForm() {
  const known = host.home.devices.map((d) => d.ip);
  const n = await api("host/homelook", {});
  const bits = n.mask.split(".").reduce((s, x) => s + (+x).toString(2).replaceAll("0", "").length, 0);
  const how = h("p", {}), kinds = h("div", { className: "choices", role: "group", "aria-label": t("hv_kind") });
  const draw = () => {
    how.textContent = t("hv_how_" + shareKind);
    kinds.replaceChildren(...SHARE_KINDS.map((k) => h("button", { type: "button", className: "choice", "aria-pressed": String(k === shareKind), onclick: () => { shareKind = k; draw(); } }, t("hv_k_" + k))));
  };
  draw();
  const row = (label, value) => [h("span", { className: "dim" }, label), h("code", {}, value), h("button", { type: "button", onclick: () => copy(value) }, t("copy"))];
  const live = h("div", { role: "status" });
  const f = dialog(t("hv_type"), [kinds, how, h("h2", {}, t("hv_numbers")),
    h("div", { className: "typein" }, n.ip && row(t("hv_ip"), n.ip), row(t("hv_mask"), n.mask), row(t("hv_gateway"), n.gateway), row("DNS", n.dns)),
    h("p", { className: "dim small" }, t("hv_numbers_t", bits)),
    n.v6 && !isDirect() && h("div", { className: "note warn" }, t("hv_v6")),
    h("p", { className: "dim small" }, t("hv_awake")), live]);
  $("dialog").classList.add("medium");
  f.querySelector(".actions .primary").textContent = t("hv_done");
  shareLive = () => {
    if (!f.isConnected || !$("dialog").open) { shareLive = null; return; }
    const seen = (host.home?.devices || []).filter((d) => !known.includes(d.ip)).map(shareDevice), good = seen.filter((d) => d.works);
    live.replaceChildren(good.length ? h("div", { className: "note good" }, h("strong", {}, t("hv_joined", good.map((d) => `${d.name} (${d.ip})`).join(", "))), " ", ht(isDirect(), "hv_joined_t", sharedVPN()))
      : seen.length ? h("div", { className: "note warn" }, ht(isDirect(), "hv_half", seen[0].ip)) : h("div", { className: "note" }, status("wait", t("hv_waiting"))));
  };
  shareLive();
}
