"use strict";
/* VPNs that break off, and things that have to open */

const careOf = (x) => x && !far && host.watch?.[x.id];

async function reconnect(x) {
  await vpnAct(x.id, "host/vpn", { id: x.id, enabled: false });
  if (!vpnError[x.id]) await turnVPN(x, true);
}

// clockNote tells of a clock that was ahead. WireGuard servers then stay silent
// until the time that they have seen comes again.
const clockNote = (x) => x.kind === "WireGuard" && !far && host.ahead && h("p", {}, t("v_clock", when(host.ahead)));

// careNote tells that a VPN is away or silent, and what happens next.
function careNote(x) {
  const c = careOf(x), busy = vpnBusy.has(x?.id);
  if (!c || busy || x.asks || x.trial) return null;
  if (c.silent) return h("div", { className: "note warn" }, h("p", {}, t("vb_silent_t", when(c.silent))), clockNote(x),
    h("div", { className: "row" }, h("button", { onclick: () => reconnect(x) }, t("vb_again"))));
  const next = c.next && new Date(c.next) - Date.now() > 20000;
  return h("div", { className: "note " + (c.stuck ? "bad" : "warn") },
    h("p", {}, t(c.stuck ? "vb_stuck_t" : "vb_lost_t", when(c.lost)), next && " " + t("vb_next", when(c.next))),
    h("div", { className: "row" }, primary(t("vb_now"), () => turnVPN(x, true)),
      h("button", { onclick: () => vpnAct(x.id, "host/vpnleave", { id: x.id }) }, t("vb_leave"))));
}

// returnRow chooses whether a VPN is turned on again after it has broken off.
function returnRow(x) {
  const on = host.returns?.[x.id];
  if (on === undefined) return null;
  const sw = toggle("return:" + x.id, on, (v) => vpnAct(x.id, "host/vpnreturn", { id: x.id, enabled: v }), t("vb_t"));
  return h("section", { className: "tile block" }, h("div", { className: "row" },
    h("div", { className: "grow" }, h("strong", {}, t("vb_t")), h("div", { className: "dim small" }, t("vb_h"))), sw));
}

const watchesOf = (n) => (state.watches || []).filter((w) => isNet(n, w.net));
// watchAddress writes it as people type it.
const watchAddress = (w) => !w.port ? w.host : w.host.includes(":") ? `[${w.host}]:${w.port}` : `${w.host}:${w.port}`;
const watchText = (w) => w.state === "bad" ? t("wt_bad", when(w.since)) : t("wt_" + w.state);

// watchTile lists what has to open in a network.
function watchTile(n) {
  const side = n.side || n.id;
  if (!state.watches || !n.side && !watchesOf(n).length) return null;
  return h("section", { className: "tile block" },
    h("div", { className: "row wrap" }, h("h2", { className: "grow" }, t("wt_t")), about("watch"), h("button", { className: "quiet small", onclick: () => watchForm(null, { net: side }) }, t("add"))),
    watchesOf(n).map((w) => [h("div", { className: "line bordered" }, dot({ ok: "on", bad: "error", off: "off" }[w.state] || "wait"), h("strong", { className: "cut", title: w.name }, w.name),
      h("span", { className: "dim cut grow" }, w.name === w.host && !w.port ? "" : watchAddress(w)), h("span", { className: "small" + (w.state === "bad" ? "" : " dim") }, watchText(w)),
      h("button", { className: "quiet small", onclick: () => watchForm(w) }, t("edit"))),
    w.step && h("p", { className: "small dim" }, stepText(w.step))]),
    !watchesOf(n).length && h("p", { className: "dim small" }, t("wt_none")));
}

function watchForm(w, preset) {
  const v = { net: firstNet(), ...preset, ...w };
  dialog(t(w ? "wt_edit" : "wt_add"), [
    h("p", { className: "dim small" }, t("wt_add_t")),
    field(t("p_net"), sideSelect("net", v.net, "one")),
    field(t("wt_what"), text("host", v.host ? watchAddress(v) : "", { required: true, className: "mono", placeholder: "192.168.1.20" }), t("wt_what_h")),
    field(t("f_name"), text("name", v.name && v.name !== v.host ? v.name : "", { placeholder: t("wt_name_ph") })),
  ], (f) => api("watch/save", { id: w?.id ?? "", net: f.get("net"), host: f.get("host"), name: f.get("name") }), w && removeButton(w.name, "watch/remove", w.id));
}
