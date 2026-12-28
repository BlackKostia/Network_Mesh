"use strict";
/* At home: the internet of the devices behind the user's router. What was
   spread over the devices page has one place here. */

let houseView = "pause", houseNet = "";
const canHouse = () => !far;
// openHouse goes to one part of the page, and to one network if it is given.
const openHouse = (view, net) => go("house", () => { houseView = view; if (net) houseNet = net; });

// homeNets are the networks that can have a router of the user.
const homeNets = () => networks().filter((n) => n.computer && (routersIn(n).length || n.internet || (state.nearby || []).some((d) => isNet(n, d.net))));
function houseIn() {
  const nets = homeNets(), one = nets.find((n) => n.id === houseNet) || nets.find((n) => routersIn(n).length) || nets.find((n) => n.internet) || nets[0];
  houseNet = one?.id || "";
  return [nets, one];
}

function housePage() {
  if (houseView === "vpn" && !canShare() || houseView === "sites" && !canWatch()) houseView = "pause";
  const tab = (id) => h("button", { className: "choice", "aria-pressed": String(houseView === id), onclick: () => { houseView = id; render(); } }, t("ho_" + id));
  const tabs = (more) => h("div", { className: "choices" }, tab("pause"), canShare() && tab("vpn"), canWatch() && tab("sites"), more);
  if (houseView === "vpn") return h("div", { className: "page", "data-scroll": "sharing" }, title("house", t("hv_t"), "sharing"), tabs(), sharingView());
  if (houseView === "sites") return h("div", { className: "page", "data-scroll": "sites" }, title("house", t("sv_t"), "watching"), tabs(), sitesView());
  const [nets, one] = houseIn(), homes = one ? routersIn(one) : [];
  lookRouters(homes);
  const found = one ? findDevices((d) => d.net.id === one.id) : [];
  return h("div", { className: "page", "data-scroll": "house" },
    title("house", t("ho_t"), "house", one && lookButton(),
      one && h("button", { onclick: () => deviceForm(null, { net: one.side }) }, t("dv_add")),
      homes.length > 0 && h("button", { onclick: () => routerForm(null, "") }, t("rt_add"))),
    tabs(one && h("div", { className: "filters" },
      nets.length > 1 && h("select", { id: "house-net", "aria-label": t("p_net"), onchange: (e) => { houseNet = e.target.value; e.target.blur(); render(); } },
        nets.map((n) => h("option", { value: n.id, selected: n === one }, n.name))),
      searchField())),
    !one && empty(t("ho_none"), t("ho_none_t"), h("div", { className: "row middle" }, h("button", { onclick: () => routerForm(null, "") }, t("rt_add")))),
    homes.map((r) => routerCard(r)), one && !homes.length && (routerOffer(one) || h("div", { className: "router" }, h("span", { className: "what" }, icon("k_router")),
      h("div", { className: "grow" }, h("strong", {}, t("rt_offer")), h("div", { className: "dim small" }, t("rt_offer_t"))), h("button", { onclick: () => routerForm(null, "") }, t("rt_add")))),
    one && (found.length ? homes.length ? internetTable(found) : deviceTable(found) : h("p", { className: "dim", style: "padding:26px 0" }, t(query.trim() ? "nothing" : "ho_empty"))),
    one && !query.trim() && seekLine(),
    one && fold("rules", t("ru_title"), rulesTotal(homes), false, homes.length ? homes.map((r) => rulesView(r, homes.length > 1)) : h("p", { className: "dim small" }, t("ru_router"))));
}

function houseTile() {
  const list = (state.routers || []).flatMap((r) => r.clients), paused = list.filter((c) => c.paused).length, s = sharingState();
  const line = (on, name, words, view) => h("div", { className: "line" }, dot(on), h("button", { className: "link cut", title: name, onclick: () => openHouse(view) }, name), h("span", { className: "grow" }), h("span", { className: "dim small" }, words));
  return h("section", { className: "tile" }, h("div", { className: "row" }, h("h2", { className: "grow" }, t("house")), h("button", { className: "small", onclick: () => go("house") }, t("t_show"))),
    line(state.routers?.length ? "on" : "off", t("ho_pauses"), !state.routers?.length ? t("ho_no_router") : paused ? t("ho_now", paused) : t("ho_no_pause"), "pause"),
    canShare() && line(s === "off" ? "off" : ["works", "moved"].includes(s) ? "on" : ["starting", "wait"].includes(s) ? "wait" : "error", t("ho_tile_vpn"), t(s === "off" ? "ho_off" : ["works", "moved"].includes(s) ? "ho_works" : "ho_look"), "vpn"),
    canWatch() && line(watchOn() ? "on" : "off", t("ho_sites"), t(watchOn() ? "ho_on" : "ho_off"), "sites"));
}

/* Rules: devices that the user types, by hardware address or IP */

const rulesTotal = (homes) => homes.reduce((n, r) => n + (r.rules || []).length, 0);
const isMAC = (s) => /^([0-9a-f]{2}[:-]){5}[0-9a-f]{2}$/i.test(s);
async function saveRules(r, rules) {
  toast(t("rt_working"));
  await api("router/rules", { id: r.id, rules });
  await refresh(true);
}
function rulesView(r, named) {
  const rules = r.rules || [];
  const change = (list) => saveRules(r, list).then(() => toast(t("s_saved"))).catch((e) => { toast(e.message); refresh(true); });
  const who = (x) => r.clients.find((c) => (c.mac === x.device || c.ip === x.device) && c.name)?.name;
  return h("div", { className: "rules" },
    h("div", { className: "row" }, h("p", { className: "grow dim small" }, named && [h("strong", {}, r.name), " "], t("ru_t")), h("button", { onclick: () => ruleForm(r) }, t("ru_add"))),
    rules.length > 0 && h("div", { className: "list" }, rules.map((x, i) => h("div", { className: "item" + (x.on ? "" : " off") }, h("div", { className: "row wrap" },
      h("div", { className: "path" }, h("span", { className: "mono" }, x.device), h("span", { className: "dim small" }, x.name || who(x) || "")),
      h("div", { className: "acts" }, x.on && h("span", { className: "pill " + (x.state === "on" ? "warn" : ""), title: x.state === "wait" ? t("ru_wait_h") : "" }, t(x.state === "on" ? "ru_on" : "ru_wait")),
        h("button", { className: "quiet", title: t("remove"), "aria-label": `${t("remove")}: ${x.device}`, onclick: () => change(rules.filter((o) => o !== x)) }, "×"),
        toggle(`rule-${r.id}-${i}`, x.on, (on) => change(rules.map((o) => o === x ? { ...x, on } : o)), x.name || x.device)))))));
}
function ruleForm(r, first) {
  const f = dialog(t("ru_add"), [
    field(t("ru_device"), text("device", first || "", { required: true, className: "mono", placeholder: "3c:22:fb:10:20:30, 192.168.1.50" }), t("ru_device_h")),
    field(t("b_name"), text("name", "", { maxLength: 60 })),
    h("div", { className: "note" }, h("p", { className: "small" }, t("ru_mac")), h("p", { className: "small" }, t("ru_ip")), !RT_TESTED.includes(r.kind) && h("p", { className: "small" }, t("ru_trial"))),
  ], async (d) => {
    const list = words(d.get("device")), wrong = list.find((x) => !isMAC(x) && v4(x) === null);
    if (!list.length || wrong) throw new Error(t("e_rt_rule", wrong || ""));
    const now = list.map((x) => x.toLowerCase().replaceAll("-", ":"));
    await saveRules(r, [...(r.rules || []).filter((x) => !now.includes(x.device)), ...now.map((device) => ({ device, name: d.get("name"), on: true }))]);
    openHouse("pause", netFor(r.net)?.id);
  });
  f.querySelector(".actions .primary").textContent = t("ru_do");
}
