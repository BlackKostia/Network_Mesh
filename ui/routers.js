"use strict";
/* The user's own routers: which devices they have, and pauses of the internet
   for single ones. The router does the blocking. */

const RT_KINDS = [["tplink", "TP-Link, Mercusys"],
  ["tpcgi", "TP-Link (TL-WR840N, 841N, 845N, Archer C20, C50)"], ["tprpm", "TP-Link (TL-WR740N, 741ND, 841ND, 940N)"],
  ["linksys", "Linksys (Velop, EA, WRT AC)"], ["unifi", "UniFi (Dream Machine, Dream Router, Cloud Gateway)"],
  ["xiaomi", "Xiaomi, Redmi"], ["mikrotik", "MikroTik (RouterOS 7)"], ["asus", "ASUS"], ["keenetic", "Keenetic"],
  ["openwrt", "OpenWrt (22.03+)"], ["netgear", "Netgear"], ["fritzbox", "FRITZ!Box"]];
const RT_TESTED = ["openwrt"]; // the older TP-Links only on their real software in a virtual router, the others on imitations
const rtKind = (id) => RT_KINDS.find(([k]) => k === id)?.[1] ?? id;

const routersIn = (n) => (state.routers || []).filter((r) => isNet(n, r.net));
const rtLang = () => region();
// rtTime says when: the time, with the date if it is not within a day.
function rtTime(when) {
  const d = new Date(when), hm = { hour: "2-digit", minute: "2-digit" };
  return d - Date.now() < 864e5 ? d.toLocaleTimeString(rtLang(), hm) : d.toLocaleString(rtLang(), { day: "2-digit", month: "2-digit", ...hm });
}
function rtPaused(c) {
  if (!c.until) return t("rt_no_net");
  const min = Math.ceil((new Date(c.until) - Date.now()) / 60000);
  if (min > 180) return t("rt_no_net_until", rtTime(c.until));
  const h = Math.floor(min / 60), left = [h && t("rt_h", h), min % 60 && t("rt_min", min % 60)].filter(Boolean).join(" ");
  return t("rt_no_net_left", left || t("rt_min", 1));
}
// clientLooks is what a device of a router is, and its name.
function clientLooks(r, c) {
  const near = (state.nearby || []).find((d) => c.ip && d.ip === c.ip && d.net === r.net && (d.kind || d.through)) || c.near;
  return { near, name: c.given || near?.name || c.name || near && nearName(near) || c.ip || c.mac };
}
// noInternet says that the router itself has none. If the program closes the way
// out without a VPN, the check proves nothing.
const noInternet = (r) => r.internet === "no" && !host.lock?.on;
// unlistedOf is about a device that the router has not named.
function unlistedOf(d) {
  const homes = routersIn(d.net), dim = (text, more) => h("span", { className: "dim small", title: more || "" }, text);
  const own = homes.find((r) => r.host === d.host), way = homes.find((r) => r.internet);
  if (d.near?.gateway || own && homes.length === 1) {
    if (own?.internet === "yes") return status("on", t("rt_has_net"));
    return own && noInternet(own) ? h("span", { title: t("rt_out_h") }, status("off", t("rt_out"))) : dim(t("rt_unsure"), t("rt_unsure_h"));
  }
  if (!homes.some((r) => r.seen)) return dim(t("rt_wait"));
  if (!d.near) return dim(t("rt_unlisted"), t("rt_unlisted_t"));
  if (d.near.last) return status("off", t("rt_gone"));
  if (way && noInternet(way)) return status("off", t("rt_router_out"));
  return h("span", { title: t("rt_free_h") }, status("on", t("rt_free")));
}
// internetOf is what the list says about the internet of a device.
function internetOf(d) {
  const c = d.client, r = d.router;
  if (!c) return unlistedOf(d);
  const pill = (look, text, more) => h("span", { className: "pill " + look, title: more || "" }, text);
  if (c.paused && c.blocked) return pill("warn", rtPaused(c));
  if (c.paused) return pill("", t(r.state === "on" ? "rt_waits" : "rt_waits_router"), rtPaused(c));
  if (c.blocked) return pill("bad", t("rt_foreign"), t("rt_foreign_h"));
  const now = !c.online ? status("off", t("rt_gone")) : noInternet(r) ? status("off", t("rt_router_out")) : status("on", t("rt_has_net"));
  return c.new ? h("span", { className: "row" }, now, pill("", t("rt_new"), t("rt_new_h"))) : now;
}

const lookedAt = {}; // by router
function lookRouters(list) {
  for (const r of list) {
    if (r.state === "error" || Date.now() - lookedAt[r.id] < (r.internet === "no" ? 30000 : 300000)) continue;
    lookedAt[r.id] = Date.now();
    api("router/look", { id: r.id, auto: true }).catch(() => {}).then(() => refresh());
  }
}

// routerCard has a button to the list with the pauses if that is not on the page.
function routerCard(r, elsewhere) {
  const net = elsewhere && netFor(r.net);
  const n = r.clients.filter((c) => c.online && !c.self).length;
  const [look, words] = r.state === "on" ? ["on", t("rt_on")] : r.state === "error" ? ["off", t("rt_error")] : r.state === "away" ? ["off", t("rt_away")] : ["wait", t("rt_wait")];
  const why = r.err && r.err !== "rt_away" ? t("e_" + r.err, r.detail) : r.state === "away" ? t("rt_away_t") : "";
  return h("div", { className: "router" + (why ? " more" : "") },
    h("span", { className: "what" }, icon("k_router")),
    h("div", { className: "grow" }, h("strong", {}, r.name), h("div", { className: "dim small" }, [r.model !== r.name && r.model, r.host, n > 0 && t("rt_devices", n)].filter(Boolean).join(" · "))),
    status(look, words),
    net && h("button", { onclick: () => openHouse("pause", net.id) }, t("rt_pauses")),
    h("button", { onclick: () => groupForm(r) }, t("rt_schedule")),
    h("button", { className: "quiet", onclick: () => routerMenu(r), title: t("m_more"), "aria-label": t("m_more") + ": " + r.name }, "⋯"),
    why && h("p", { className: "small why-not" }, why));
}
// routerOffer stands where the router would be, until the user says no.
function routerOffer(n) {
  const gate = !far && (state.nearby || []).find((d) => d.gateway && (!n || isNet(n, d.net)));
  if (!gate || (state.routers || []).some((r) => r.host === gate.ip) || !n && localStorage.getItem("no-router")) return null;
  return h("div", { className: "router" },
    h("span", { className: "what" }, icon("k_router")),
    h("div", { className: "grow" }, h("strong", {}, t("rt_offer")), h("div", { className: "dim small" }, t("rt_offer_t"))),
    h("button", { onclick: () => routerForm(null, gate.ip) }, t("rt_add")),
    !n && h("button", { className: "quiet", onclick: () => { localStorage.setItem("no-router", "1"); render(); toast(t("rt_offer_off")); } }, t("rt_no")));
}

const routerMenu = (r) => menu(r.name, [r.model, r.host].filter(Boolean).join(" · "), [
  [t("rt_look"), t("rt_look_t"), async () => {
    $("dialog").close();
    toast(t("rt_looking"));
    lookedAt[r.id] = Date.now();
    await act("router/look", { id: r.id }, t("rt_looked"));
  }],
  [t("rt_page"), t("rt_page_t"), () => openURL("http://" + r.host)],
  [t("rt_edit"), t("rt_edit_t"), () => routerForm(r)],
  [t("rt_remove"), t("rt_remove_t"), () => removeRouter(r)],
]);
function removeRouter(r, force) {
  confirmBox(force ? t("rt_force_t") : t("rt_remove_q", r.name), t(force ? "rt_force" : "rt_remove"), async () => {
    try { await api("router/remove", { id: r.id, force: !!force }); } catch (e) {
      if (e.code !== "rt_left") throw e;
      removeRouter(r, true);
    }
  });
  $("dialog").querySelector(".primary").classList.add("danger");
}

const routersThatWork = () => h("button", { type: "button", className: "link", onclick: () => { $("dialog").close(); go("help", () => { helpTopic = "routers"; helpQuery = ""; }); } }, t("rt_list"));

// routerForm adds a router, or changes how to get in. A device that waits for
// its pause comes next, or whatever else the router was needed for.
async function routerForm(r, host, waits, then) {
  let found = r ? { host: r.host, kind: r.kind } : null, manual = !!r;
  const form = dialog(t(r ? "rt_edit" : "rt_add"), [h("div", { className: "body" }, h("p", { className: "dim" }, t("rt_finding")))], async (f) => {
    if (!found) return;
    const { id } = await api("router/save", { id: r?.id ?? "", host: f.get("host"), kind: f.get("kind"), user: f.get("user") ?? "", password: f.get("password"), name: f.get("name") });
    if (r) return;
    toast(t("rt_ready"));
    await refresh(true);
    houseNet = netFor(state.routers.find((x) => x.id === id)?.net)?.id ?? houseNet;
    if (page === "devices" || page === "house" && houseView === "pause") openHouse("pause"); // where the pauses are
    if (waits) pauseFound(waits);
    then?.(state.routers.find((x) => x.id === id));
  });
  const go = form.querySelector(".actions .primary"), box = form.querySelector(".body");
  go.textContent = t(r ? "save" : "rt_connect");
  const draw = () => {
    const old = Object.fromEntries(new FormData(form)), kind = old.kind || found.kind || "";
    const card = !manual && found.kind;
    const usual = { openwrt: "root", fritzbox: "", unifi: "" }[kind] ?? "admin";
    box.replaceChildren(...[
      waits && h("p", { className: "dim" }, t("rt_first", waits.name)),
      card && h("div", { className: "router" }, h("span", { className: "what" }, icon("k_router")),
        h("div", { className: "grow" }, h("strong", {}, rtKind(kind)), h("div", { className: "dim small" }, t("rt_found", found.host), " ", h("button", { type: "button", className: "link", onclick: () => { manual = true; draw(); } }, t("rt_other")))),
        !RT_TESTED.includes(kind) && h("span", { className: "pill warn" }, t("rt_trial")),
        h("input", { type: "hidden", name: "host", value: found.host }), h("input", { type: "hidden", name: "kind", value: kind })),
      !card && !manual && h("p", { className: "note warn" }, t("rt_unknown"), " ", routersThatWork()),
      !card && h("div", { className: "two" },
        field(t("rt_kind"), select("kind", kind, [...kind ? [] : [["", t("rt_choose")]], ...RT_KINDS], draw)),
        field(t("rt_host"), text("host", old.host ?? found.host, { required: true, className: "mono", placeholder: "192.168.1.1" }))),
      !["tplink", "xiaomi"].includes(kind) && field(t("rt_user"), text("user", old.user ?? r?.user ?? usual, { placeholder: usual, autocapitalize: "off" }), ["fritzbox", "unifi", "linksys"].includes(kind) && t("rt_user_" + kind)),
      field(t("rt_password"), h("input", { type: "password", name: "password", value: old.password ?? "", required: !r, autocomplete: "off" }), t(r ? "rt_password_keep" : "rt_password_h")),
      field(t("f_name"), text("name", old.name ?? r?.name ?? t("rt_home"))),
      ["mikrotik", "openwrt", "netgear"].includes(kind) && h("p", { className: "dim small" }, t("rt_need_" + kind)),
      ["mikrotik", "asus", "netgear", "linksys"].includes(kind) && h("p", { className: "dim small" }, t("rt_plain")),
      ["tpcgi", "tprpm"].includes(kind) && h("p", { className: "dim small" }, t("rt_plain_old")),
      !RT_TESTED.includes(kind) && h("p", { className: "dim small" }, t("rt_trial_t")),
      (card || manual) && h("p", { className: "small" }, routersThatWork()),
    ].filter(Boolean));
  };
  if (!found) {
    go.disabled = true;
    try { found = await api("router/find", { host: host || "" }); } catch (e) { found = { host: host || "", kind: "" }; form.err.textContent = e.message; }
    if (!form.isConnected) return;
    go.disabled = false;
  }
  draw();
  box.querySelector("[name=password]").focus();
}

const roundUp = (hours) => new Date(Date.now() + hours * 36e5);
// nextAt is the next moment with this time of day.
function nextAt(hm) {
  const [hour, min] = hm.split(":").map(Number), d = new Date();
  d.setHours(hour, min, 0, 0);
  if (d <= new Date()) d.setDate(d.getDate() + 1);
  return d;
}
// hhmm reads a time of day as people type it: 7:00, 07.00 or 22.
function hhmm(s) {
  const m = /^\s*(\d{1,2})(?:[:. ]?([0-5]\d))?\s*$/.exec(s);
  return m && +m[1] < 24 ? m[1].padStart(2, "0") + ":" + (m[2] || "00") : "";
}
const timeInput = (name, value) => text(name, value, { required: true, inputMode: "numeric", maxLength: 5, placeholder: "22:00" });

// openNote says what a pause does to connections that are open already.
const openNote = (r) => r.traits.holds ? t("rt_holds") : r.traits.unproven && t("rt_unproven");

function pauseForm(d) {
  const { router: r, client: c } = d, group = r.clients.filter((x) => x.group);
  const morning = r.group.to || "07:00";
  let pick = "1", own = "21:00";
  const picks = { 1: () => roundUp(1), 2: () => roundUp(2), 3: () => roundUp(3), morning: () => nextAt(morning), own: () => nextAt(own), ever: () => null };
  const name = (k) => k === "morning" ? t("rt_morning", morning) : t("rt_for_" + k);
  const form = dialog(t("rt_pause_t"), [h("p", {}, d.name), h("div", { className: "times" }), h("div", { className: "own" }),
    c.group && group.length > 1 && check("group", false, t("rt_whole_group"), group.map((x) => clientLooks(r, x).name).join(", ")),
    c.also?.length || d.near?.through ? h("div", { className: "note warn" }, t("rt_shared")) : kindOf(d)[0] === "router" && h("div", { className: "note warn" }, t("rt_point")),
    !far && throughUs(d) && !r.sending && h("div", { className: "note warn" }, t("hv_d_paused_t")),
    r.ipv6 && h("div", { className: "note warn" }, t("rt_ipv6")),
    openNote(r) && h("p", { className: "dim small" }, openNote(r)),
    h("p", { className: "dim small ends" })], async (f) => {
    if (pick === "own" && !own) throw new Error(t("e_rt_time"));
    const until = picks[pick]();
    await api("router/pause", { id: r.id, macs: f.get("group") ? group.map((x) => x.mac) : [c.mac], ...until && { until: until.toISOString() } });
    toast(t(r.traits.holds ? "rt_done_holds" : "rt_done"));
  });
  const words = () => {
    const until = pick === "own" && !own ? null : picks[pick]();
    form.querySelector(".actions .primary").textContent = until ? pick === "own" || pick === "morning" ? t("rt_off_until", rtTime(until)) : t("rt_off_for", name(pick)) : t("rt_off");
    form.querySelector(".ends").textContent = [until && t("rt_back_at", rtTime(until)), until && !r.traits.timer && t("rt_pc_on"), t(r.traits.whole ? "rt_whole" : "rt_only_net"), t("rt_mobile")].filter(Boolean).join(" ");
  };
  const draw = () => {
    form.querySelector(".times").replaceChildren(...Object.keys(picks).map((k) => h("button", { type: "button", "aria-pressed": String(k === pick), onclick: () => { pick = k; draw(); form.querySelector(`.times [aria-pressed=true]`).focus(); if (k === "own") form.querySelector("[name=own]").focus(); } }, name(k))));
    form.querySelector(".own").replaceChildren(...pick === "own" ? [field(t("rt_until"), timeInput("own", own || "21:00"))] : []);
    form.querySelector("[name=own]")?.addEventListener("input", (e) => { own = hhmm(e.target.value); words(); });
    words();
  };
  draw();
}
const resume = async (d) => {
  if ($("dialog").open) $("dialog").close();
  toast(t("rt_working"));
  await act("router/resume", { id: d.router.id, macs: [d.client.mac] }, t("rt_resumed"));
};

function groupForm(r) {
  const g = r.group, days = new Set(g.days);
  const list = r.clients.filter((c) => !c.self).map((c) => ({ ...c, ...clientLooks(r, c) })).sort((a, b) => !!b.group - !!a.group || b.online - a.online || a.name.localeCompare(b.name));
  const names = t("rt_days").split(" ");
  const form = dialog(t("rt_group_t"), [
    check("on", g.on, t("rt_nightly")),
    h("div", { className: "two" }, field(t("rt_from"), timeInput("from", g.from)), field(t("rt_to"), timeInput("to", g.to))),
    h("div", { className: "field" }, h("span", {}, t("rt_days_t")), h("div", { className: "days" }, [1, 2, 3, 4, 5, 6, 0].map((day) => h("button", {
      type: "button", "aria-pressed": String(days.has(day)),
      onclick: (e) => { days.has(day) ? days.delete(day) : days.add(day); e.currentTarget.setAttribute("aria-pressed", String(days.has(day))); form.changed = true; },
    }, names[day])))),
    h("div", { className: "field" }, h("span", {}, t("rt_who")), list.length ? h("div", { className: "who" }, list.map((c) => h("label", {},
      h("input", { type: "checkbox", name: "device", value: c.mac, checked: !!c.group }), h("span", { className: "cut", title: c.mac }, c.name), h("span", { className: "dim small mono" }, c.ip || c.mac)))) : h("p", { className: "dim small" }, t("rt_who_none"))),
    check("new", g.new, t("rt_new_too"), t("rt_new_too_h")),
    h("p", { className: "dim small" }, t(r.traits.timer ? "rt_pc_from" : "rt_pc_both"), " ", t(r.traits.whole ? "rt_whole" : "rt_only_net"), openNote(r) && " " + openNote(r)),
    r.ipv6 && h("div", { className: "note warn" }, t("rt_ipv6")),
  ], async (f) => {
    const devices = f.getAll("device");
    if (f.get("on") && !devices.length && !f.get("new")) throw new Error(t("rt_who_need"));
    const from = hhmm(f.get("from")), to = hhmm(f.get("to"));
    if (!from || !to) throw new Error(t("e_rt_time"));
    try { await api("router/group", { id: r.id, group: { on: !!f.get("on"), from, to, days: [...days], devices, new: !!f.get("new") } }); } catch (e) {
      if (["rt_time", "rt_days", "not_found"].includes(e.code)) throw e;
      toast(t("rt_saved_later", e.message)); // the timetable is kept, the router was not reached
      return;
    }
    toast(t("rt_saved"));
  });
}

function routerDeviceForm(d) {
  const c = d.client;
  dialog(t("rt_device"), [
    h("p", { className: "dim small" }, [c.ip, c.mac].filter(Boolean).join(" · ")),
    field(t("f_name"), text("name", c.given || "", { placeholder: d.name, maxlength: 60 })),
    check("group", c.group, t("rt_in_group"), t("rt_in_group_h")),
    c.new && h("p", { className: "dim small" }, t("rt_new_known")),
  ], (f) => api("router/device", { id: d.router.id, mac: c.mac, name: f.get("name").trim(), group: !!f.get("group") }));
}

function routerItems(d) {
  if (d.client) return [
    d.client.paused || d.client.blocked ? [t("rt_enable_m"), t("rt_enable_t"), () => resume(d)] : null,
    [t("rt_off_m"), t("rt_pause_m"), () => pauseForm(d)],
    [t("rt_device"), t("rt_device_t"), () => routerDeviceForm(d)],
  ];
  if (far || !d.net.computer) return []; // in a VPN no router of the user stands between
  const gate = (state.nearby || []).find((x) => x.gateway && isNet(d.net, x.net)), r = routersIn(d.net)[0];
  if (d.host === gate?.ip || r?.host === d.host) return r ? [] : [[t("rt_offer"), t("rt_offer_t"), () => routerForm(null, d.host)]];
  if (r) return [[t("rt_off_m"), t("rt_off_unlisted"), () => pauseUnlisted(d, r)]];
  return gate || d.net.internet ? [[t("rt_off_m"), t("rt_off_first"), () => routerForm(null, gate?.ip, d)]] : [];
}
// pauseFound goes on with the pause of a device once its router knows it.
function pauseFound(d) {
  const now = allDevices().find((x) => x.client && x.host === d.host && isNet(x.net, d.net.side));
  if (now) pauseForm(now); else toast(t("rt_unlisted_t"));
  return !!now;
}
async function pauseUnlisted(d, r) {
  $("dialog").close();
  toast(t("rt_looking"));
  lookedAt[r.id] = Date.now();
  try { await api("router/look", { id: r.id }); } catch (e) { return toast(e.message); }
  await refresh(true);
  pauseFound(d);
}

// internetRow is a row of the list of one network whose router is known.
function internetRow(d) {
  const c = d.client, [kind, sure] = kindOf(d);
  const about = [c?.group && t("rt_group"), d.os, ...aboutNear(d)].filter(Boolean);
  return h("tr", { className: d.online ? "" : "offline" },
    h("td", {}, h("div", { className: "kinded" }, h("span", { className: "what" + (sure ? "" : " maybe"), title: kind === "device" ? t("dk_device") : kindWords(kind, sure) }, icon("k_" + kind)),
      h("div", {}, copyable(h("strong", {}, d.name), d.dns || d.host), h("div", { className: "dim small" }, about.flatMap((x, i) => i ? [" · ", x] : [x]))))),
    h("td", {}, copyable(h("span", { className: "mono" }, d.address), d.address), macLine(d)),
    h("td", {}, internetOf(d), pings[d.key] && h("div", { className: "dim small" }, pings[d.key].text)),
    h("td", {},
      h("button", { className: "quiet", disabled: d.net.state !== "on", onclick: () => pingDevice(d) }, t("ping")),
      c && (c.paused || c.blocked ? h("button", { className: "quiet", onclick: () => resume(d) }, t("rt_enable")) : h("button", { className: "quiet", onclick: () => pauseForm(d) }, t("rt_pause"))),
      h("button", { className: "quiet", onclick: () => deviceMenu(d), title: t("m_more"), "aria-label": t("m_more") + ": " + d.name }, "⋯")));
}
