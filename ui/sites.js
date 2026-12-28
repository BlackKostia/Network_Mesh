"use strict";
/* Which sites the devices at home open. Everybody at home can see that the
   list is kept, on a page of its own. */

const canWatch = () => !far && !!state?.visits;
const openSites = () => go("devices", () => { deviceView = "sites"; });
const watchOn = () => canWatch() && !!state.visits.from;
const watchedNow = {}; // what the list shows: mac, day, query, data
let siteQuery = "", siteMore = false;

const siteRouter = () => (state.routers || []).find((r) => r.id === state.visits.from);
// Not while the devices have nobody to answer for them, see the engine.
const homeRuns = () => canShare() && host.home.on;

// homeCandidates are the devices that go through this computer.
const homeCandidates = () => (host.home?.devices || []).filter((d) => state.visits.home[d.ip]).map((d) => ({ ...shareDevice(d), mac: state.visits.home[d.ip] }));
const routerCandidates = (r) => r.clients.filter((c) => !c.self).sort((a, b) => b.online - a.online || (a.name || "я").localeCompare(b.name || "я"));

// watchPlaces says for each network whether this is possible, and why not.
function watchPlaces() {
  const out = [], v = state.visits;
  if (homeRuns()) {
    const n = host.home.devices.length;
    out.push({ icon: "k_computer", name: t("sv_through"), sub: n ? t("n_devices", n) : "", can: host.home.numbers?.v6 ? "part" : "yes",
      why: t(host.home.numbers?.v6 ? "sv_through_v6" : "sv_through_t"), label: "sv_on", act: () => watchForm("home") });
  }
  for (const n of networks()) {
    if (n.state !== "on" && !n.computer) continue;
    const row = { icon: n.computer ? "k_router" : "k_computer", name: n.name, sub: n.kind !== n.name ? n.kind : "" };
    if (!n.computer) { out.push({ ...row, can: "no", why: t("sv_no_vpn") }); continue; }
    if (v.work.some((id) => isNet(n, id))) { out.push({ ...row, can: "no", why: t("sv_no_work") }); continue; }
    const mine = routersIn(n), r = mine.find((x) => x.traits.sites);
    if (r) { out.push({ ...row, sub: r.model || r.name, can: "yes", why: t(r.kind === "asus" ? "sv_router_asus" : "sv_router_t") + (RT_TESTED.includes(r.kind) ? "" : " " + t("sv_trial")), label: "sv_on", act: () => watchForm(r.id) }); continue; }
    // Docker and the like have no router of the user.
    if (!mine.length && !(state.nearby || []).some((d) => d.gateway && isNet(n, d.net)) && !n.internet) continue;
    if (homeRuns()) continue; // the first row is about it
    const how = canShare() ? { label: "sv_how", act: () => go("devices", () => { deviceView = "home"; }) } : { label: "rt_add", act: () => routerForm(null, "", null, () => render()) };
    out.push({ ...row, sub: mine[0] ? mine[0].model || mine[0].name : row.sub, can: "part", why: t(!canShare() ? "sv_part_mac" : mine.length ? "sv_part_router" : "sv_part_none"), ...how });
  }
  const order = ["yes", "part", "no"];
  return out.sort((a, b) => order.indexOf(a.can) - order.indexOf(b.can));
}

function sitesView() {
  const v = state.visits;
  const left = !v.from && host.home?.names?.length > 0 && h("div", { className: "note warn" }, t("sv_left"), h("div", { className: "row" }, h("button", { onclick: () => tellService([]).then(() => refresh(true)).catch((e) => toast(e.message)) }, t("sv_left_do"))));
  if (v.from) return [watchHead(), siteList()];
  const places = watchPlaces(), look = { yes: "ok", part: "warn", no: "bad" };
  return [left, h("h2", {}, t("sv_where")),
    places.length ? h("div", { className: "wheres" }, places.map((p) => h("div", { className: "where" }, h("span", { className: "what" }, icon(p.icon)),
      h("div", { className: "grow" }, h("strong", {}, p.name), " ", h("span", { className: "dim small" }, p.sub), h("div", { className: "dim small" }, p.why)),
      h("span", { className: "pill " + look[p.can] }, t("sv_" + p.can)),
      p.act && h("button", { className: p.can === "yes" ? "primary" : "", onclick: p.act }, t(p.label)))))
      : h("p", { className: "dim" }, t("sv_nowhere")),
    h("p", { className: "dim small" }, t("sv_only"))];
}

function watchHead() {
  const v = state.visits, r = siteRouter(), look = { on: "on", wait: "wait", away: "off" }[v.state] || "error";
  const why = { away: "sv_away", permit: "sv_permit", page: "sv_nopage" }[v.state];
  return [h("div", { className: "sum " + look }, dot(look),
    h("div", { className: "grow" }, h("strong", {}, t("sv_is_on", v.devices.length)),
      h("div", { className: "dim small" }, [r ? t("sv_by_router", r.name) : t("sv_by_computer"), v.days === 1 ? t("sv_gone_1") : t("sv_gone", v.days), t("sv_family")].join(" "))),
    h("button", { onclick: () => watchForm(v.from) }, t("edit")),
    h("button", { className: "danger", onclick: stopWatching }, t("hv_off"))),
  why && h("div", { className: "note " + (v.state === "away" ? "" : "bad") }, t(why), v.state === "permit" && h("div", { className: "row" },
    primary(t("sv_permit_do"), () => tellService(v.devices.map((d) => d.mac)).then(() => refresh(true)).catch((e) => toast(e.message))))),
  v.state === "error" && h("div", { className: "note bad" }, t("e_" + v.err, v.detail)),
  v.url && h("p", { className: "dim small" }, t("sv_page"), " ", h("code", {}, v.url), " ", h("button", { className: "link", onclick: () => familyForm() }, t("sv_show")))];
}

const dayText = (d) => {
  const today = new Date(), day = new Date(d + "T12:00"), n = Math.round((new Date(today.getFullYear(), today.getMonth(), today.getDate(), 12) - day) / 864e5);
  return n === 0 ? t("sv_today") : n === 1 ? t("sv_yesterday") : day.toLocaleDateString(region(), { weekday: "long", day: "numeric", month: "long" });
};
const localDay = () => { const d = new Date(), two = (n) => String(n).padStart(2, "0"); return `${d.getFullYear()}-${two(d.getMonth() + 1)}-${two(d.getDate())}`; };

function siteList() {
  const v = state.visits, w = watchedNow;
  if (!v.devices.some((d) => d.mac === w.mac)) Object.assign(w, { mac: v.devices[0]?.mac, day: "", data: null });
  const day = w.day || localDay(), key = [w.mac, day, v.read, v.since].join();
  if (w.key !== key) {
    w.key = key;
    api("visits/list", { mac: w.mac, day }).then((data) => { if (w.key === key) { w.data = data; if (!$("dialog").open) render(); } }).catch(() => { w.key = ""; });
  }
  const days = [...new Set([localDay(), ...(w.data?.days || [])])];
  const all = (w.data?.rows || []).filter((r) => !siteQuery || r.site.includes(siteQuery.trim().toLowerCase()));
  const seen = all.filter((r) => !r.service), own = all.filter((r) => r.service), most = Math.max(1, ...all.map((r) => r.times));
  const line = (r) => h("tr", {}, h("td", {}, h("strong", { className: "cut" }, r.site)), h("td", { className: "dim" }, clock(r.last)),
    h("td", {}, h("div", { className: "times" }, h("span", { className: "track" }, h("i", { style: `width:${Math.max(3, 100 * r.times / most)}%` })), String(r.times))));
  const pick = (id, label, list, value, set) => h("select", { id, "aria-label": label, onchange: (e) => { set(e.target.value); e.target.blur(); render(); } }, list.map(([k, name]) => h("option", { value: k, selected: k === value }, name)));
  return [h("div", { className: "filters sites" },
    pick("site-device", t("device"), v.devices.map((d) => [d.mac, d.name]), w.mac, (x) => Object.assign(w, { mac: x, day: "", data: null })),
    pick("site-day", t("sv_day"), days.map((d) => [d, dayText(d)]), day, (x) => Object.assign(w, { day: x, data: null })),
    h("input", { type: "text", id: "site-search", className: "search", placeholder: t("sv_find"), "aria-label": t("sv_find"), value: siteQuery, oninput: (e) => { siteQuery = e.target.value; render(); } }),
    h("button", { onclick: () => confirmBox(t("sv_clear_t", v.devices.find((d) => d.mac === w.mac)?.name), t("sv_clear"), async () => { await api("visits/clear", { mac: w.mac }); w.key = ""; w.data = null; }) }, t("sv_clear"))),
  all.length ? h("table", { className: "devices sites" }, h("thead", {}, h("tr", {}, h("th", {}, t("sv_site")), h("th", {}, t("sv_last")), h("th", {}, t("sv_times")))),
    h("tbody", {}, seen.map(line), siteMore && own.map(line)))
    : h("p", { className: "dim" }, t(siteQuery ? "nothing" : "sv_empty")),
  own.length > 0 && h("p", {}, h("button", { className: "link", onclick: () => { siteMore = !siteMore; render(); } }, siteMore ? t("sv_less") : t("sv_service", own.length))),
  h("div", { className: "note" }, h("strong", {}, t("sv_part_t")), " ", t("sv_incomplete"))];
}

// tellService has the administrator's part read the names. Only Linux needs it.
async function tellService(macs) {
  if (host.os !== "linux" || !host.home) return;
  const have = host.home.names || [];
  if (macs.length === have.length && macs.every((m) => have.includes(m))) return;
  await api("host/homenames", { macs });
}

function stopWatching() {
  confirmBox(t("sv_off_t"), t("hv_off"), async () => {
    await api("visits/off", {});
    await tellService([]);
    await refresh(true);
  });
}

// watchForm turns it on, or changes for whom.
function watchForm(from) {
  const v = state.visits, r = (state.routers || []).find((x) => x.id === from), begun = v.from === from;
  const known = new Map((begun ? v.devices : []).map((d) => [d.mac, d.name]));
  const list = (from === "home" ? homeCandidates() : routerCandidates(r)).map((c) => ({ mac: c.mac, ip: c.ip, name: c.name || known.get(c.mac) || c.mac }));
  for (const [mac, name] of known) if (!list.some((c) => c.mac === mac)) list.push({ mac, ip: "", name });
  const on = new Set(known.keys()), agree = check("agreed", false, t("sv_agree"));
  const f = dialog(t(begun ? "sv_change" : "sv_turn_on"), [h("h2", {}, t("sv_whom")),
    list.length ? h("div", { className: "who" }, list.map((c) => h("label", {}, h("input", { type: "checkbox", checked: on.has(c.mac), onchange: (e) => { e.target.checked ? on.add(c.mac) : on.delete(c.mac); } }),
      h("span", { className: "cut" }, c.name), h("span", { className: "dim small mono" }, c.ip)))) : h("p", { className: "dim" }, t(from === "home" ? "sv_none_home" : "rt_who_none")),
    field(t("sv_erase"), select("days", String(v.days || 7), [["1", t("sv_1")], ["7", t("sv_7")], ["30", t("sv_30")]])),
    h("div", { className: "note" }, h("strong", {}, t("sv_before")), h("ul", {}, h("li", {}, t("sv_b_own")), h("li", {}, t("sv_b_tell")), h("li", {}, t("sv_b_law")), from !== "home" && h("li", {}, t("sv_router_all")), h("li", {}, t("sv_b_asis")))),
    agree, from === "home" && host.os === "linux" && h("p", { className: "dim small" }, t("sv_password"))], async (d) => {
    const devices = list.filter((c) => on.has(c.mac)).map(({ mac, name }) => ({ mac, name }));
    if (!devices.length) throw new Error(t("e_rt_nobody"));
    toast(t(from === "home" ? "sv_working" : "rt_working"));
    await api("visits/set", { from, devices, days: +d.get("days"), agreed: d.has("agreed") });
    try { await tellService(from === "home" ? devices.map((x) => x.mac) : []); } catch (e) {
      if (!v.from) await api("visits/off", {}); // nothing was on before
      throw e;
    }
    watchedNow.key = "";
    await refresh(true);
    toast(t("sv_ready"));
    if (!begun) await familyForm();
  });
  $("dialog").classList.add("medium");
  const go = f.querySelector(".actions .primary"), box = agree.querySelector("input");
  go.textContent = t(begun ? "save" : "sv_do_on");
  go.disabled = true;
  box.addEventListener("change", () => { go.disabled = !box.checked; });
}

// familyForm shows where everybody at home can read about it.
async function familyForm() {
  const url = state.visits.url, qr = await api("visits/qr", {}).catch(() => null);
  if (!url) return;
  dialog(t("sv_tell"), [h("div", { className: "wifi" }, qr?.image && h("img", { src: qr.image, width: 200, height: 200, alt: t("sv_qr") }),
    h("div", {}, h("p", {}, t("sv_tell_t")), h("div", { className: "row wrap" }, h("code", {}, url), h("button", { type: "button", onclick: () => copy(url) }, t("copy")))))]);
  $("dialog").classList.add("medium");
}
