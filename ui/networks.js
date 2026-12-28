"use strict";
/* All networks in one model. What a network is made with is only a label: pages
   and forms ask here, and never whether something is Tailscale or not. */

// A side is what the settings store: the ID of a profile, of a VPN ("nm:…"), or
// an adapter of this computer ("if:eth0").
const isSystem = (id) => /^(if|nm|wg|ovpn|ovp|nc|ts|nb):/.test(id);
const ANY = "if:*"; // all networks of this computer
const KINDS = ["Tailscale", "Headscale", "WireGuard", "OpenVPN", "ZeroTier", "NetBird", "VPN"]; // in this order
const TOPIC = { Tailscale: "tailscale", Headscale: "headscale", WireGuard: "wireguard", OpenVPN: "openvpn", ZeroTier: "zerotier", NetBird: "netbird" };
const profileKind = (p) => p.kind || (p.controlURL && !/^https:\/\/([\w-]+\.)*tailscale\.com(\/|$)/i.test(p.controlURL) ? "Headscale" : "Tailscale");
// What leads through these is saved with the adapter, because their program has one for all.
const byAdapter = (x) => ["zt:", "ts:", "nb:"].includes(x.id);
const vpnOf = (id) => host.vpn?.vpns?.find((x) => x.id === id || x.devs?.some((d) => "if:" + d === id));

// networks lists them by kind and name, whatever their state is. The
// connections of the computer itself, such as Wi-Fi, are marked with computer.
function networks() {
  const sum = (l, k) => l.reduce((n, x) => n + (x[k] || 0), 0);
  const list = state.profiles.map((p) => ({ id: p.id, side: p.id, name: p.name, kind: profileKind(p), state: p.state, p, devs: [], ips: p.ips, subnets: [], in: p.in, out: p.out }));
  const taken = new Set();
  for (const x of host.vpn?.vpns || []) {
    const devs = (x.devs || []).map((d) => "if:" + d), own = state.system.filter((n) => devs.includes(n.id));
    devs.forEach((d) => taken.add(d));
    const allowed = (vpnInfo[x.id]?.wireguard?.peers || []).flatMap((p) => p.allowedIPs || []).filter((n) => !/\/(0|1|32|128)$/.test(n));
    list.push({
      id: x.id, side: byAdapter(x) ? devs[0] || "" : x.id, name: x.name, kind: x.kind, state: vpnState(x), vpn: x, devs, official: x.on && own.find((n) => n.official)?.official || undefined,
      ips: own.flatMap((n) => n.ips), subnets: [...new Set([...own.flatMap((n) => n.subnets), ...allowed])], in: sum(own, "in"), out: sum(own, "out"), internet: own.some((n) => n.internet),
    });
  }
  for (const n of state.system) {
    if (taken.has(n.id)) continue;
    // Tailscale's own program and NetBird tell about their networks as ours do.
    const o = n.official, kind = o ? profileKind(o) : n.kind || sysKind(n.name), tunnel = KINDS.includes(kind);
    list.push({ id: n.id, side: n.id, official: o, name: o?.tailnet || !tunnel && kind || n.name, kind: tunnel ? kind : kind ? n.name : "", state: "on", computer: !tunnel, devs: [n.id], mac: n.mac, ips: n.ips, subnets: n.subnets, in: n.in, out: n.out, internet: n.internet });
  }
  const rank = (n) => n.computer ? KINDS.length + 1 : KINDS.includes(n.kind) ? KINDS.indexOf(n.kind) : KINDS.length;
  return list.sort((a, b) => rank(a) - rank(b) || a.name.localeCompare(b.name) || a.id.localeCompare(b.id));
}
const isNet = (n, id) => n.id === id || n.side === id || n.devs.includes(id);
const netFor = (id) => networks().find((n) => isNet(n, id));
// byKind splits networks into groups for a list with headings.
function byKind(list) {
  const out = new Map();
  for (const n of list) out.set(n.kind || "VPN", [...out.get(n.kind || "VPN") || [], n]);
  return [...out];
}
const kindTag = (n) => n.kind && n.kind !== n.name && h("span", { className: "kind" }, n.kind);
// ofSystem marks a network that Netmost has not set up and only uses.
const ofSystem = (n) => (n.vpn ? n.vpn.system || n.vpn.fixed : !n.p && !n.computer) && h("span", { className: "kind", title: t("nw_of_system_h") }, t("nw_of_system"));
const showNetwork = (id) => go("networks", () => { selected = netFor(id)?.id || id; });

function sideOf(id) {
  const p = netOf(id);
  if (p) return p;
  if (id === ANY) return { id, name: far ? farName() : t("sys_any"), state: "on", ips: [], subnets: state.system.flatMap((n) => n.subnets) };
  const n = netFor(id), kind = state.system.find((x) => x.id === id)?.kind || sysKind(id.slice(3));
  if (n) return { ...n, id, name: n.vpn || n.official ? n.name : kind ? `${kind} (${id.slice(3)})` : n.name };
  return { id, name: state.vpnNames?.[id] || (!id.startsWith("if:") ? "?" : kind ? `${kind} (${id.slice(3)})` : id.slice(3)), state: "off", ips: [], subnets: [] };
}
// shown is the state for the eye. A connected network without a link to its
// server is not as it should be, although its devices may still answer.
const shown = (n) => n.state === "on" && (n.p?.offline || careOf(n.vpn)?.silent || quietLong(n.vpn)) ? "offline" : n.state === "off" && careOf(n.vpn)?.lost ? "lost" : n.state;
const netName = (id) => h("span", { className: "netname" }, dot(sideOf(id).state), h("span", { className: "cut" }, sideOf(id).name));

// sideSelect chooses a network. what is "to" for any network or the whole
// computer, "from" for where a bridge starts and "guests" for where the
// guests of an invitation are, which need an adapter, and "one" for a single
// network. A label in none adds an empty choice.
function sideSelect(name, value, what, onchange, none) {
  let found = value === "" && none !== undefined;
  const option = (id, label, disabled) => {
    const selected = !found && id !== "" && id === value;
    found ||= selected;
    return h("option", { value: id, selected, disabled }, label);
  };
  const list = networks(), chosen = value && value !== ANY ? list.find((n) => isNet(n, value)) : null;
  const line = (n) => {
    const off = n.state === "off" ? ` (${t("st_off").toLowerCase()})` : "";
    const label = n.name + (n.computer && n.kind && n.kind !== n.name ? ` · ${n.kind}` : "") + off;
    if (n.vpn && (what === "from" || what === "guests" || byAdapter(n.vpn))) {
      if (!n.devs.length) return option("", label, true);
      return n.devs.map((d) => option(d, n.devs.length > 1 ? `${n.name} · ${d.slice(3)}` : label));
    }
    // An older entry may name the adapter of this VPN.
    if (chosen === n && value !== n.side && !found) { found = true; return h("option", { value: n.side, selected: true }, label); }
    return option(n.side, label);
  };
  // First the groups, so that the value is looked for in the order of the list.
  const vpns = byKind(list.filter((n) => !n.computer)).map(([kind, l]) => h("optgroup", { label: kind }, l.map(line))), own = list.filter((n) => n.computer).map(line);
  if (what === "to" || what === "from") own.unshift(option(ANY, sideOf(ANY).name));
  if (value && !found && !value.startsWith("public:")) (chosen?.computer ? own : vpns).push(h("option", { value, selected: true }, sideOf(value).name));
  return h("select", { name, onchange },
    none !== undefined && h("option", { value: "", selected: !value }, none),
    vpns,
    own.length > 0 && h("optgroup", { label: t("nw_computer") }, own));
}
// firstNet is what a new entry starts with.
const firstNet = () => { const l = networks().filter((n) => n.side); return (l.find((n) => n.state === "on" && !n.computer) || l.find((n) => !n.computer) || l[0])?.side ?? ""; };

/* The page */

function networksPage() {
  loadPeers();
  const list = networks(), v = host.vpn || {};
  const n = list.find((x) => x.id === selected) || list.find((x) => isNet(x, selected)) || list[0];
  const scan = v.hidden && h("button", { disabled: vpnBusy.has("scan"), title: t("nw_scan_h"), onclick: () => vpnAct("scan", "host/vpnscan", {}) }, t("v_scan"));
  if (!list.some((x) => !x.computer) && !n)
    return h("div", { className: "page" }, empty(t("no_networks"), t("no_networks_t"), h("div", { className: "row middle" }, primary(t("add_network"), addNetwork), scan)));
  selected = n.id;
  const line = (x) => {
    const count = devicesOf(x).length, parts = ofSystem(x) ? [t("nw_of_system")] : [];
    if (shown(x) !== "on" && shown(x) !== "off") parts.push(status(shown(x), stateText(x)));
    else if (x.state === "off") parts.push(t("st_off"));
    else {
      if (x.computer && x.ips[0]) parts.push(x.ips[0]);
      if (count) parts.push(t("n_devices", count));
      if (!x.computer) parts.push("↓ " + speed(x.in || 0));
    }
    return h("div", { className: "net " + look(shown(x)), ...choose(x.id) }, dot(shown(x)),
      h("span", { className: "row called" }, h("strong", { className: "cut", title: x.name }, x.name), autoMark(x), x.computer && kindTag(x)), netSwitch(x, "on-") || h("span"),
      h("div", { className: "sub cut small dim" }, parts.flatMap((p, i) => i ? [" · ", p] : [p])));
  };
  const vpns = list.filter((x) => !x.computer), own = list.filter((x) => x.computer);
  return h("div", { className: "split" },
    h("div", { className: "side", "data-scroll": "side" },
      h("div", { className: "row top" }, h("span", { className: "row" }, h("h1", {}, t("networks")), about("networks")), primary(t("add"), addNetwork)),
      vpns.length ? byKind(vpns).map(([kind, l]) => [h("h3", {}, kind), l.map(line)]) : h("p", { className: "dim small under" }, t("no_networks_t")),
      autoLegend(vpns),
      scan && h("div", { className: "under" }, scan),
      own.length > 0 && [h("h3", {}, t("nw_computer")), own.map(line)]),
    networkDetails(n));
}

const stateText = (n) => t(n.p || ["offline", "lost"].includes(shown(n)) ? "st_" + shown(n) : n.vpn?.trial ? "v_trial" : ["login", "starting"].includes(n.state) ? "st_" + n.state : n.state === "wait" ? "v_wait" : n.state === "on" ? "st_on" : "st_off");
// startsAlone says whether a network comes up after a restart of the computer:
// "yes", "login" once the user has signed in, "open" when this program is
// opened, "no", or nothing if that is not known.
function startsAlone(n) {
  if (far || n.computer) return "";
  if (n.p) return !n.p.enabled ? "no" : host.service ? "yes" : host.login ? "login" : host.window ? "open" : "";
  return n.vpn?.auto || "";
}
const comesBack = (n) => ["yes", "login"].includes(startsAlone(n));
const autoMark = (n) => comesBack(n) && h("span", { className: "automark", role: "img", title: t("au_" + startsAlone(n)), "aria-label": t("au_" + startsAlone(n)) }, icon("auto"));
const autoLegend = (list) => list.some(comesBack) && h("p", { className: "autolegend dim small" }, icon("auto"), h("span", {}, t("au_legend")));

// ownOpenVPN tells whether this program itself runs a connection in Windows,
// and not the separate program OpenVPN.
const ownOpenVPN = (x) => x.kind === "OpenVPN" && host.os === "windows" && !x.open;

// autoRow tells the same in words, with the way to change it.
function autoRow(n) {
  const how = startsAlone(n), x = n.vpn;
  if (!how) return null;
  const wg = x?.edit && x.kind === "WireGuard";
  const hint = n.p ? (n.p.enabled ? how === "open" && "au_open_h" : "au_off_h") : x.id === "ts:" ? "au_system_h" : x.id === "nb:" ? how === "yes" && "au_nb_h" : how === "no" && (wg ? x.ask ? "au_wg_on_h" : "au_wg_h" : x.kind === "OpenVPN" && (ownOpenVPN(x) ? "au_ovpn_own_h" : "au_ovpn_h"));
  return h("section", { className: "tile block" }, h("div", { className: "row autorow" + (comesBack(n) ? " yes" : "") }, icon("auto"),
    h("div", { className: "grow" }, h("strong", {}, t("au_" + how)), hint && h("div", { className: "dim small" }, t(hint))),
    n.p?.enabled ? h("button", { onclick: () => go("settings") }, t("settings"))
      : wg && !x.ask && h("button", { disabled: !vpnInfo[x.id]?.id || vpnBusy.has(x.id), onclick: () => editVPN(x) }, t("edit"))));
}

// netSwitch turns any network on and off. What another program holds has none.
function netSwitch(n, prefix) {
  if (n.p) return toggle(prefix + n.id, n.p.enabled, (on) => act("profile/enable", { id: n.id, enabled: on }), n.name);
  return n.vpn && !n.vpn.fixed ? vpnToggle(n.vpn, prefix) : null;
}

const fact = (k, v) => v && h("div", { className: "fact" }, h("span", { className: "dim small" }, t(k)), h("strong", {}, v));

// server is where a VPN leads to, without the port.
const server = (s) => (s.remote || s.wireguard?.peers?.find((p) => p.endpoint)?.endpoint || "").split(",")[0].trim().replace(/(:\d+)?(:(udp|tcp)\d?)?$/i, "");

// trouble explains why a network does not get to its server, in words that say
// what to do. The library only gives the error of the system.
function trouble(p) {
  const raw = p.health.join(" "), to = (p.controlURL || "").replace(/^https?:\/\//, "").replace(/\/$/, "") || "Tailscale";
  const found = [
    [/no such host|name resolution|server misbehaving|getaddrinfo/i, "n_no_name"], [/connection refused|actively refused/i, "n_refused"],
    [/x509|certificate|tls:/i, "n_cert"], [/timeout|timed out|deadline|unreachable|no route/i, "n_silent"], [/control key: (4\d\d|5\d\d)|invalid character|unexpected/i, "n_other_server"],
  ].find(([re]) => re.test(raw));
  return found && t(found[1], to);
}
const lostLogin = (p) => /state file|unmarshal|migrate|secret_gone/i.test(p.error || "");
const details = (text) => h("details", {}, h("summary", { className: "small" }, t("n_details")), h("pre", { className: "mono small" }, text));
// signInAgain drops a saved sign-in that cannot be read any more.
async function signInAgain(p) {
  await api("profile/logout", { id: p.id });
  await api("profile/enable", { id: p.id, enabled: true });
}

function networkDetails(n) {
  const p = n.p, x = n.vpn, o = n.official, who = p || o, zt = x?.id === "zt:", form = x?.edit && !zt, on = n.state === "on";
  // The settings may have changed when a trial ends.
  // Where the administrator has to show them, that waits for the user.
  if (form && x.ask) { if (vpnInfo[x.id]?.trial && !x.trial) delete vpnInfo[x.id]; }
  else if (form && (!vpnInfo[x.id] || vpnInfo[x.id].trial && !x.trial)) loadVPN(x);
  const s = x && vpnInfo[x.id] || {};
  if (x) s.trial = x.trial > 0;
  const gate = state.nearby?.find((d) => d.net === n.id && d.gateway);
  const everything = s.default ?? s.wireguard?.peers?.some((q) => q.allowedIPs?.includes("0.0.0.0/0"));
  const wide = n.internet || !!everything;
  const note = (cls, ...kids) => h("div", { className: "note " + cls }, kids);
  return h("div", { className: "page", "data-scroll": "net" + n.id },
    h("div", { className: "head" },
      h("div", { className: "grow row wrap" }, h("h1", { className: "cut", title: n.name }, n.name), kindTag(n), ofSystem(n), about(TOPIC[n.kind] || (n.computer ? "local" : "networks")),
        h("span", { className: "pill " + { on: "ok", wait: "warn", error: "bad" }[look(shown(n))] }, stateText(n))),
      h("div", { className: "acts" },
        h("button", { onclick: () => on ? checkDialog(n.name, api("check/device", { profile: n.side || n.id, host: "", port: 0 })) : toast(t("d_disabled")) }, t("ping")),
        (p || x && !x.fixed && host.os !== "darwin" && (!x.system || host.os === "linux")) && h("button", { onclick: () => showLogs(n) }, t("logs")),
        p ? h("button", { onclick: () => networkForm(p) }, t("edit"))
          : form ? h("button", { disabled: !x.ask && !s.id || vpnBusy.has(x.id), onclick: () => editVPN(x) }, t("edit"))
            : x?.open && h("button", { onclick: () => act("host/vpnopen", { id: x.id }) }, t("v_settings")),
        x?.remove && removeVPN(x))),
    p?.state === "login" && note("warn", t("login_t"),
      h("div", { className: "row" }, primary(t("login"), () => openURL(p.authURL)), h("button", { onclick: () => copy(p.authURL) }, t("copy_link")))),
    p?.state === "approval" && note("warn", t("approval_t")),
    p?.state === "error" && /secret_locked/.test(p.error) ? note("warn", h("p", {}, t("e_secret_locked")), h("button", { onclick: showSecrets }, t("t_show"))) : p?.state === "error" && note("bad", h("p", {}, t(lostLogin(p) ? "n_lost_login" : "n_retry")), details(p.error),
      h("div", { className: "row" }, lostLogin(p) && h("button", { onclick: () => confirmBox(t("n_relogin_t", p.name), t("n_relogin"), () => signInAgain(p)) }, t("n_relogin")), h("button", { onclick: showReport }, t("rp_make")))),
    p?.state === "starting" && p.health.length > 0 && note("warn", h("p", {}, trouble(p) || t("n_wait_server")), details(p.health.join("\n"))),
    p?.offline && note("warn", t("n_offline_t")),
    p?.state === "off" && note("", t("off_t")),
    x?.trial > 0 && trialBox(x),
    x && vpnError[x.id] && note("bad", vpnError[x.id]),
    x?.asks && note("warn", t(x.asks.kind === "page" ? "vq_page" : "vq_wants"), h("div", { className: "row" }, primary(t(x.asks.kind === "page" ? "vq_page_open" : "vq_enter"), () => answerVPN(x)))),
    x?.wait && !x.asks && note("", t("vq_wait")),
    x?.twin && note("warn", h("p", {}, t("v_twin")), h("div", { className: "row" }, h("button", { disabled: vpnBusy.has(x.id), onclick: () => vpnAct(x.id, "host/vpnalone", { id: x.id }) }, t("v_twin_b")))),
    careNote(x),
    on && !x?.twin && !careOf(x)?.silent && quietLong(x) && note("warn", h("p", {}, t("v_quiet")), clockNote(x)),
    x?.canOnly && onlyRow(x),
    x?.saved && !x.asks && h("section", { className: "tile block" }, h("div", { className: "row" }, h("div", { className: "grow" }, h("strong", {}, t("vq_saved")), h("div", { className: "dim small" }, t("vq_saved_t"))),
      h("button", { onclick: () => vpnAct(x.id, "host/vpnforget", { id: x.id }) }, t("vq_forget")))),
    s.error && note("bad", s.error),
    (x?.fixed || !p && !x && !n.computer && !far) && note("", t(o && !o.kind ? "nw_official_t" : "v_fixed_t")),
    x?.login && note("warn", t("nb_login_t"), h("div", { className: "row" }, primary(t("login"), () => vpnAct(x.id, "host/vpn", { id: x.id, enabled: true }), vpnBusy.has(x.id)), h("button", { onclick: () => joinNetBird() }, t("nb_key_have")))),
    x?.system && note("", x.id === "nb:" ? t("nw_system_nb") : t(host.os === "linux" ? "nw_system_linux" : "nw_system_t")),
    x && !x.fixed && !x.system && !x.edit && !x.open && (host.os !== "windows" || x.kind !== "WireGuard" || x.remove) && note("", t(x.kind === "ZeroTier" ? "v_own_t" : host.os === "darwin" ? "v_file_mac" : host.os === "windows" ? "v_service_t" : "v_file_t")),
    h("div", { className: "factbar" },
      fact("nw_mine", n.ips[0] ? copyable(h("span", {}, n.ips[0]), n.ips[0]) : s.wireguard?.addresses?.[0]?.split("/")[0] || "–"),
      who ? fact(who.user ? "account" : "nw_server", who.user || (who.controlURL || "").replace(/^https?:\/\//, "") || "tailscale.com")
        : n.computer ? fact("nw_router", gate ? gate.ip : "–") : fact("nw_server", server(s) || "–"),
      fact("x_traffic", on ? h("button", { className: "link flows", title: t("stats"), onclick: () => go("stats", () => { statsRow = p ? "n:" + p.id : "i:" + (n.devs[0] || "").slice(3); }) }, inOut(speed(n.in || 0), speed(n.out || 0))) : "–"),
      who ? fact("nw_until", who.keyEnds ? new Date(who.keyEnds).toLocaleDateString(region()) : t("nw_forever")) : fact("nw_internet", t(on || everything !== undefined ? wide ? "yes" : "no" : "nw_unknown"))),
    autoRow(n),
    x && returnRow(x),
    contents(n),
    watchTile(n),
    zt && h("section", { className: "tile block" }, zeroTier(x)),
    traffic(n),
    who && on && h("details", { className: "tile block more", open: detailsOpen, ontoggle: (e) => { detailsOpen = e.target.open; } }, h("summary", {}, t("nw_all")),
      h("dl", { className: "facts" }, [["tailnet", who.tailnet], ["this_device", who.self], ["address", n.ips.join(", ")], ["f_alias", p?.alias], ["nw_adapter", o && n.devs[0].slice(3)]].filter(([, v]) => v).map(([k, v]) => [h("dt", {}, t(k)), h("dd", {}, copyable(h("span", { className: "mono" }, v), v))]))),
    n.computer && n.mac && h("details", { className: "tile block more", open: detailsOpen, ontoggle: (e) => { detailsOpen = e.target.open; } }, h("summary", {}, t("nw_all")),
      h("dl", { className: "facts" }, [["nw_adapter", n.id.slice(3)], ["address", n.ips.join(", ")], ["mac", n.mac]].map(([k, v]) => [h("dt", {}, t(k)), h("dd", {}, copyable(h("span", { className: "mono" }, v), v))]))),
    s.id && h("details", { className: "tile block more", open: detailsOpen, ontoggle: (e) => { detailsOpen = e.target.open; } }, h("summary", {}, t("nw_all")), vpnFacts(s)));
}
let detailsOpen = false;

// quietLong waits a while before it says that nothing comes back, because a
// connection that has just started is quiet too.
const quietSince = {};
function quietLong(x) {
  if (!x?.quiet) { if (x) delete quietSince[x.id]; return false; }
  return Date.now() - (quietSince[x.id] ||= Date.now()) > 20000;
}

// onlyRow leaves a VPN to chosen programs, so that a second one can work too.
function onlyRow(x) {
  const sw = toggle("only:" + x.id, !!x.only, (on) => vpnAct(x.id, "host/vpnonly", { id: x.id, enabled: on }), t("v_only"));
  sw.disabled = vpnBusy.has(x.id);
  const mine = state.programs.filter((p) => vpnOf(p.net)?.id === x.id);
  return h("section", { className: "tile block" }, h("div", { className: "row" },
    h("div", { className: "grow" }, h("strong", {}, t("v_only")), h("div", { className: "dim small" }, t(x.only ? "v_only_on" : "v_only_t"))), sw),
  x.only && mine.some((p) => /[\\/](cmd|powershell|pwsh|windowsterminal|wt)\.exe(["\s]|$)/i.test(p.command)) && h("p", { className: "small dim" }, t("v_only_shell")),
  x.only && h("p", { className: "small" }, mine.length ? t("v_only_list", mine.map((p) => p.name).join(", ")) : t("v_only_none"), " ",
    h("button", { className: "link", onclick: () => go("access") }, t("v_only_choose"))));
}

async function editVPN(x) {
  vpnBusy.add(x.id); render(); // the administrator may take a while to answer
  await loadVPN(x);
  vpnBusy.delete(x.id); render();
  if (vpnInfo[x.id].id) vpnForm(vpnInfo[x.id], x);
}

const SHOWN = 6;
// contents shows the devices and subnets, or says why there are none.
function contents(n) {
  const list = devicesOf(n), nets = n.p || n.official ? (n.p || n.official).peers.flatMap((d) => d.routes.map((r) => [d.name, r, d.online])) : n.subnets.map((r) => ["", r, n.state === "on"]);
  seek(list.slice(0, SHOWN));
  const row = (st, name, address, menu) => h("div", { className: "line bordered" }, dot(st), h("strong", { className: "cut", title: name }, name), h("span", { className: "mono dim cut grow" }, address), h("button", { className: "quiet small", onclick: menu }, t("nw_access")));
  return h("section", { className: "tile block" },
    h("div", { className: "row wrap" }, h("h2", { className: "grow" }, t("nw_inside")),
      n.side && h("button", { className: "quiet small", onclick: () => deviceForm(null, { net: n.side }) }, t("dv_add")),
      list.length > 0 && h("button", { className: "small", onclick: () => showDevices(n.id) }, t("nw_all_devices", list.length))),
    list.slice(0, SHOWN).map((d) => row(deviceStatus(d)[0], d.name, d.name === d.address ? "" : d.address, () => deviceMenu(d))),
    nets.slice(0, SHOWN).map(([name, r, up]) => row(up ? "on" : "off", name ? t("nw_behind", name) : t("nw_subnet"), r, () => subnetMenu(n, r))),
    nets.length > SHOWN && h("p", { className: "dim small" }, t("map_more", nets.length - SHOWN)),
    !list.length && h("p", { className: "dim small" }, t(n.p || n.official ? n.state === "on" ? "no_devices" : n.state === "off" ? "nw_off_devices" : "nw_later" : n.computer ? "nw_near" : n.kind === "WireGuard" ? "nw_wg" : "nw_silent")));
}

// traffic lists everything that goes through a network, whatever page it is on.
function traffic(n) {
  const is = (id) => !!id && isNet(n, id), rows = [];
  const add = (kind, text, off, onclick) => rows.push(h("div", { className: "line bordered" + (off ? " dim" : "") }, h("span", { className: "dim small use" }, t(kind)), h("button", { className: "link cut grow", title: text, onclick }, text), off && h("span", { className: "small" }, t("st_off").toLowerCase())));
  for (const b of state.bridges) if (is(b.from) || is(b.to)) add("c_bridge", bridgeTitle(b), !b.enabled, () => go("bridges", () => { bridgeView = "list"; }));
  if (!far) {
    for (const g of state.programs) if (is(g.net)) add("g_program", g.name, false, () => go("access"));
    for (const s of state.sites) if (is(s.profile) || is(s.backup)) add("c_site", (s.name || s.host) + (is(s.backup) ? `. ${t("w_spare", n.name)}` : ""), !s.enabled, () => go("access"));
    for (const f of state.forwards) if (is(f.profile)) add("c_forward", TITLES.forward(f), !f.enabled, () => go("access"));
    for (const v of state.invites) if (!over(v) && (is(v.net) || is(v.via))) add("nw_invite", inviteName(v), false, () => go("bridges", () => { bridgeView = "invites"; }));
  }
  for (const r of state.reserves) if (r.ways.some((w) => is(w.net))) add("nw_spare", `${r.name}: ${r.ways.map((w) => sideOf(w.net).name).join(", ")}`, !r.enabled, () => go("devices", () => { deviceView = "spare"; }));
  return h("section", { className: "tile block" }, h("h2", {}, t("nw_through")), rows.length ? rows : h("p", { className: "dim small" }, t("nw_nothing")));
}

/* VPNs that the system or another program runs */

const vpnBusy = new Set();
const vpnError = {}; // why the last action failed, until the next one
async function vpnAct(id, path, body) {
  vpnBusy.add(id);
  delete vpnError[id];
  render();
  try { await api(path, body); }
  catch (e) {
    const other = e.code === "vpn_both" && vpnOf(e.detail), x = other && vpnOf(id);
    if (x) { vpnBusy.delete(id); await refresh(true); await loadVPN(x); return togetherForm([other, x], x); }
    vpnError[id] = e.message;
    if (!host.vpn?.vpns?.some((x) => x.id === id)) toast(e.message);
    else { page = "networks"; selected = id; } // the details show it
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
  if (!x || page === "networks" && selected === x.id) return "";
  const box = trialBox(x);
  box.prepend(h("strong", {}, x.name + ". "));
  return box;
}
const vpnToggle = (x, prefix) => {
  const sw = toggle(prefix + x.id, x.on || !!x.wait, (on) => turnVPN(x, on), x.name);
  sw.disabled = vpnBusy.has(x.id);
  return sw;
};
const vpnState = (x) => x.asks ? "login" : vpnBusy.has(x.id) || x.trial ? "wait" : x.on ? "on" : x.wait ? "starting" : "off";

// turnVPN turns a VPN on or off. What its server asks for comes right after.
async function turnVPN(x, on) {
  await vpnAct(x.id, "host/vpn", { id: x.id, enabled: on });
  const now = host.vpn?.vpns?.find((v) => v.id === x.id);
  if (on && now?.asks && !$("dialog").open) answerVPN(now);
}

// answerVPN asks the user for the login, the password of the key or the code.
function answerVPN(x) {
  const q = x.asks, secret = (name, label, hint, seen) => field(label, h("input", { type: seen ? "text" : "password", name, required: true, autocomplete: "off" }), hint);
  if (q.kind === "page") {
    dialog(x.name, [h("p", {}, t("vq_page")), h("div", { className: "row" }, primary(t("vq_page_open"), () => openURL(q.text)), h("button", { type: "button", onclick: () => copy(q.text) }, t("copy_link")))], null);
    return;
  }
  const code = q.kind === "code" || q.code;
  const form = dialog(x.name, [
    h("p", { className: "dim" }, t(q.kind === "key" ? "vq_key" : q.kind === "proxy" ? "vq_proxy" : q.kind === "code" || q.saved ? "vq_code" : "vq_login")),
    ["login", "proxy"].includes(q.kind) && !q.saved && field(t("v_user"), text("user", q.user, { required: true })),
    q.kind !== "code" && !q.saved && secret("password", t(q.kind === "key" ? "vq_key_password" : "v_password")),
    code && secret("code", q.text || t("vq_code_name"), "", true),
    ["login", "key"].includes(q.kind) && !q.saved && check("remember", true, t("vq_remember"), t("vq_remember_h")),
  ], async (d) => {
    const v = (k) => d.get(k) || "";
    try { await api("host/vpnanswer", { id: x.id, user: v("user").trim(), password: v("password"), code: v("code").trim(), remember: !!d.get("remember") }); }
    finally { await refresh(true); }
    const now = host.vpn?.vpns?.find((o) => o.id === x.id);
    if (now?.asks && now.asks.kind !== q.kind) setTimeout(() => answerVPN(now)); // the code after the password
  });
  form.querySelector(".actions .primary").textContent = t("vq_enter");
  if (q.wrong) form.err.textContent = t("e_vpn_login");
  [...form.querySelectorAll("input")].find((i) => !i.value)?.focus();
}

/* Adding a network: the question is what the user has, not what it is called */

const addTitle = (kind) => `${t("add_network")}: ${kind}`;
function addNetwork() {
  const v = host.vpn, vpn = (id) => host.vpn.vpns.find((x) => x.id === id);
  const lacks = (kind) => v?.needs?.[kind];
  const item = (key, onclick, cls = "", kind = "") => h("button", { type: "button", className: "topic " + cls, onclick }, h("strong", {}, t("ad_" + key)), h("span", { className: "dim small" }, t("ad_" + key + "_t")),
    lacks(kind) && !(key === "file" && host.os === "windows") && h("span", { className: "small needs" }, t(lacks(kind).stopped ? "np_hint_stopped" : key === "file" ? "np_hint_file" : "np_hint", PROGRAMS[kind][0])));
  const zeroTier = withProgram("zerotier", () => joinZeroTier(vpn("zt:")));
  const netBird = withProgram("netbird", () => {
    const nb = vpn("nb:");
    if (!nb || nb.login) return joinNetBird();
    $("dialog").close();
    showNetwork(nb.id);
    toast(t("nb_have"));
  });
  dialog(t("add_network"), [h("p", { className: "dim" }, t("ad_ask")), h("div", { className: "topics add-net" },
    v?.canImport && item("file", () => importFile(), "", "openvpn"),
    item("ts", () => networkForm()), item("hs", () => networkForm(null, true)),
    v && [item("zt", zeroTier, "", "zerotier"), item("nb", netBird, "", "netbird"), v.canImport && [item("wg", withProgram("wireguard", wireguardForm), "", "wireguard")]]),
    !v ? h("p", { className: "dim small" }, t(far ? "ad_far" : "ad_window"))
      : !v.canImport && h("p", { className: "dim small" }, t(host.os === "darwin" ? "ad_mac" : "ad_no_nm")),
    host.os === "darwin" && ["wireguard", "openvpn"].some(lacks) && h("div", { className: "row wrap" }, ["wireguard", "openvpn"].filter(lacks).map((k) => h("button", { type: "button", onclick: () => openURL(PROGRAMS[k][1]()) }, t("np_get_one", PROGRAMS[k][0]))))], null);
  $("dialog").classList.add("medium");
}

// The programs that hold networks of other kinds, with the page of each.
const PROGRAMS = {
  openvpn: ["OpenVPN", () => host.os === "darwin" ? "https://openvpn.net/client/" : "https://openvpn.net/community/"],
  wireguard: ["WireGuard", () => "https://www.wireguard.com/install/"],
  zerotier: ["ZeroTier", () => "https://www.zerotier.com/download/"],
  netbird: ["NetBird", () => "https://docs.netbird.io/get-started/install"],
};

// withProgram goes on with then if the program for a kind of network is on this
// computer. Otherwise it says what is missing and offers to install it first.
const withProgram = (kind, then) => () => host.vpn.needs?.[kind] ? needProgram(kind, then) : then();
function needProgram(kind, then) {
  const [name, page] = PROGRAMS[kind], need = host.vpn.needs?.[kind] || {}, can = need.stopped || need.from;
  const working = h("div", { className: "note", role: "status", hidden: true }, t(need.stopped ? "starting" : "np_busy", name));
  const go = h("button", { type: "button", className: "primary", onclick: async () => {
    go.disabled = true;
    working.hidden = false;
    form.err.textContent = "";
    const here = () => form.isConnected && $("dialog").open;
    try {
      await api("host/vpnprovide", { kind });
      await refresh(true);
      toast(t(need.stopped ? "np_started" : "np_done", name));
      if (here()) await then();
    } catch (e) {
      if (here()) form.err.textContent = e.message; else toast(e.message);
    }
    go.disabled = false;
    working.hidden = true;
  } }, t(need.stopped ? "np_start" : "np_install"));
  // Without a way to install it, the user does it, and comes back to go on.
  const again = h("button", { type: "button", onclick: async () => {
    await refresh(true);
    if (host.vpn.needs?.[kind]) form.err.textContent = t("np_still", name); else await then();
  } }, t("np_again"));
  const form = dialog(t(need.stopped ? "np_stopped" : "np_title", name), [
    h("p", {}, t(need.stopped ? "np_stopped_t" : "np_t", name)),
    !need.stopped && h("p", { className: "dim small" }, t("np_" + (need.from || (host.os === "linux" && kind === "openvpn" ? "package" : "self")), name)),
    h("div", { className: "row wrap" }, can ? go : again,
      !need.stopped && !(host.os === "linux" && kind === "openvpn") && h("button", { type: "button", className: can ? "quiet" : "", onclick: () => openURL(page()) }, t(can ? "np_page" : "np_get"))),
    working], null);
}

// joinNetBird connects for the first time. Without a key the browser opens.
function joinNetBird() {
  const plain = h("div", { className: "note warn", hidden: true }, t("nb_plain"));
  dialog(addTitle("NetBird"), [h("p", { className: "dim" }, t("nb_join")),
    field(t("nb_server"), text("server", "", { className: "mono", placeholder: "https://netbird.example.com", oninput: (e) => plain.hidden = !/^\s*http:/i.test(e.target.value) }), t("nb_server_h")), plain,
    field(t("nb_key"), h("input", { type: "password", name: "key", autocomplete: "off" }), t("nb_key_h"))], async (d) => {
    await api("host/vpnnetbird", { server: d.get("server"), key: d.get("key") });
    await refresh(true);
    showNetwork("nb:");
  });
}

function joinZeroTier(x) {
  dialog(addTitle("ZeroTier"), [field(t("zt_id"), text("id", "", { className: "mono", required: true, placeholder: "8056c2e21c000001" }), t("zt_id_h"))], async (d) => {
    const id = d.get("id").trim().toLowerCase();
    if (!/^[0-9a-f]{16}$/.test(id)) throw new Error(t("e_vpn_zt", id));
    if (!x.on) await api("host/vpn", { id: x.id, enabled: true });
    vpnInfo[x.id] = { networks: await api("host/vpnzt", { args: ["join", id] }) };
    showNetwork(x.id);
  });
}

// importFile lets the user choose a file. Only the file tells which program it
// needs, so again goes on with the same one after that program is installed.
async function importFile(again) {
  $("dialog").close();
  try { await imported(await api(again ? "host/vpnagain" : "host/vpnimport", {})); }
  catch (e) {
    const kind = e.code === "vpn_plugin" ? "openvpn" : e.code === "vpn_no_app" && e.detail?.toLowerCase();
    await refresh(true);
    if (PROGRAMS[kind] && host.vpn.needs?.[kind]) needProgram(kind, () => importFile(true)); else toast(e.message);
  }
}
// imported shows a new connection. One that needs a name and a password asks
// for them right away.
async function imported({ id }) {
  if (!id) return;
  await refresh(true);
  showNetwork(id);
  const x = host.vpn?.vpns.find((v) => v.id === id);
  if (!x?.edit) return;
  if (x.ask) return toast(t("ad_ready", x.name));
  await loadVPN(x);
  const s = vpnInfo[id];
  if (/password/.test(s?.options?.["connection-type"] || "") && !s.user) vpnForm(s, x);
  else toast(t("ad_ready", x.name));
}

async function wireguardForm() {
  let key = ""; // the public part; the private one stays in the program
  try { key = (await api("host/vpnnewkey", {})).public; } catch (e) { toast(e.message); }
  const mono = { className: "mono" }, area = h("textarea", { name: "whole", className: "mono", rows: 7, spellcheck: false, placeholder: "[Interface]\nPrivateKey = …" });
  const shown = h("code", { className: "mono" }, key);
  const priv = h("input", { type: "password", name: "private", className: "mono", autocomplete: "off", required: true, disabled: !!key });
  const mine = h("div", { className: "mykey" }, h("div", { className: "row" }, shown, h("button", { type: "button", onclick: () => copy(key) }, t("copy"))),
    h("p", { className: "dim small" }, t("ad_key_h")),
    h("button", { type: "button", className: "quiet", onclick: () => { fresh.hidden = false; } }, t("ad_key_fresh")));
  // A second click, because the other side may have the old key already.
  const fresh = h("div", { className: "note", hidden: true }, t("ad_key_fresh_q"), h("div", { className: "row" },
    h("button", { type: "button", onclick: async () => {
      try { key = (await api("host/vpnnewkey", { fresh: true })).public; } catch (e) { return toast(e.message); }
      shown.textContent = key;
      fresh.hidden = true;
    } }, t("ad_key_fresh_yes")), h("button", { type: "button", onclick: () => { fresh.hidden = true; } }, t("cancel"))));
  const own = h("details", { open: !key, ontoggle: () => {
    priv.disabled = !own.open || paste.open;
    mine.hidden = own.open || !key;
    fresh.hidden = true;
  } }, h("summary", {}, t("ad_key_own")), h("div", {}, field(t("v_private"), priv)));
  mine.hidden = !key;
  const parts = h("div", { style: "display:grid;gap:14px" },
    h("div", { className: "field" }, h("span", {}, t("ad_key")), mine, fresh, own),
    h("p", { className: "dim small" }, t("ad_from_server")),
    field(t("v_addresses"), text("address", "", { ...mono, required: true, placeholder: "10.9.0.2/24" })),
    field(t("v_public") + " " + t("ad_of_server"), text("public", "", { ...mono, required: true })),
    field(t("v_endpoint"), text("endpoint", "", { ...mono, required: true, placeholder: "vpn.example.com:51820" })),
    field(t("v_allowed"), text("allowed", "", { ...mono, required: true, placeholder: "10.9.0.0/24" }), t("ad_allowed_h")),
    h("details", {}, h("summary", {}, t("f_more")), h("div", {}, field(t("v_dns"), text("dns", "", { ...mono, placeholder: "10.9.0.1" })),
      field(t("v_shared"), h("input", { type: "password", name: "shared", className: "mono", autocomplete: "off" }), t("v_shared_h")),
      field(t("v_alive"), h("input", { type: "number", name: "alive", value: 25, min: 0, max: 65535 }), t("v_alive_h")),
      h("div", { className: "two" }, field("MTU", h("input", { type: "number", name: "mtu", min: 576, max: 65535, placeholder: t("v_any") }), t("ad_mtu_h")),
        field(t("v_port"), h("input", { type: "number", name: "port", min: 1, max: 65535, placeholder: t("v_any") }), t("ad_port_h"))))));
  const paste = h("details", { ontoggle: () => {
    parts.hidden = paste.open;
    for (const e of parts.querySelectorAll("input")) e.disabled = paste.open || e === priv && !own.open;
  } }, h("summary", {}, t("ad_paste")), h("div", {}, area));
  dialog(addTitle("WireGuard"), [field(t("f_name"), text("name", "", { required: true, placeholder: "office", maxLength: 15 }), t("ad_name_h")), parts, paste], async (d) => {
    const v = (k) => (d.get(k) || "").trim(), line = (k, x) => x ? `${k} = ${x}\n` : "";
    if (!/^[A-Za-z0-9_-]{1,15}$/.test(v("name"))) throw new Error(t("e_bad_vpn_name", v("name")));
    let conf = paste.open ? v("whole") + "\n" : "";
    if (paste.open && !/\[Interface\]/i.test(conf)) throw new Error(t("ad_no_conf"));
    if (!paste.open) {
      const valid = (k) => { if (v(k) && !/^[A-Za-z0-9+/]{43}=$/.test(v(k))) throw new Error(t("e_vpn_key")); return v(k); };
      for (const a of [...words(v("address")), ...words(v("allowed")), ...words(v("dns"))]) if (!isAddress(a)) throw new Error(t("e_vpn_address", a));
      if (!/^\S+:\d+$/.test(v("endpoint"))) throw new Error(t("e_vpn_endpoint", v("endpoint")));
      conf = "[Interface]\n" + line("Address", words(v("address")).join(", ")) + line("PrivateKey", valid("private")) + line("DNS", words(v("dns")).join(", ")) + line("MTU", v("mtu")) + line("ListenPort", v("port"))
        + "\n[Peer]\n" + line("PublicKey", valid("public")) + line("PresharedKey", valid("shared")) + line("Endpoint", v("endpoint")) + line("AllowedIPs", words(v("allowed")).join(", ")) + line("PersistentKeepalive", v("alive"));
    }
    await imported(await api("host/vpnimport", { name: v("name"), text: conf, key: paste.open || own.open ? "" : key }));
  });
  $("dialog").classList.add("medium");
}
