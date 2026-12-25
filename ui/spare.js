"use strict";
/* Spare ways to a device */

let deviceView = "list";
const reserveOf = (p, d) => state.reserves.find((r) => r.ways.some((w) => w.net === p.id && [d.dns, d.name, ...d.ips].includes(w.host)));

function spareView() {
  const add = () => primary(t("r_add"), () => reserveForm());
  const same = sameDevices();
  const offers = same.length > 0 && h("section", { className: "way" }, h("h2", {}, t("r_same")), h("p", { className: "dim" }, t("r_same_t")),
    same.slice(0, 5).map(([name, ways]) => h("div", { className: "row" }, h("strong", { className: "cut" }, name),
      h("span", { className: "dim small grow cut" }, ways.map((w) => netOf(w.net).name).join(", ")),
      h("button", { className: "small", onclick: () => reserveForm(null, name, ways) }, t("r_join")))));
  if (!state.reserves.length) return [empty(t("r_none"), t("r_none_t"), add()), offers];
  return [h("div", { className: "row bar" }, h("p", { className: "dim grow" }, t("r_t")), add()),
    h("div", { className: "list" }, state.reserves.map(reserveItem)), offers];
}

function reserveItem(r) {
  const now = r.ways[r.active], name = r.name + ".tsm";
  return h("div", { className: "item" + (r.enabled ? "" : " off") },
    h("div", { className: "row wrap" },
      h("div", { className: "path" }, copyable(h("strong", {}, r.name), name),
        r.enabled && h("span", { className: "small dim" }, now ? r.active ? t("r_spare", sideOf(now.net).name) : t("r_main", sideOf(now.net).name) : t("r_down"))),
      h("div", { className: "acts" }, r.enabled && pill(r.active < 0 ? "error" : r.active ? "waiting" : "on", "r_"),
        h("button", { className: "quiet", onclick: () => reserveForm(r) }, t("edit")),
        toggle("res-" + r.id, r.enabled, (on) => act("reserve/save", { ...r, enabled: on }), r.name))),
    h("ol", { className: "routes" }, r.ways.map((w, i) => h("li", { className: i === r.active ? "now" : "" },
      h("span", { className: "num", "aria-hidden": "true" }, i + 1),
      netName(w.net), h("span", { className: "mono small cut" }, w.host),
      r.enabled && h("span", { className: "state small " + (w.state === "ok" ? "dim" : "err"), title: w.error || "" }, t(i === r.active ? "r_now" : "rw_" + w.state))))));
}

// sameDevices guesses which devices are one machine in several networks. Only
// the user knows for sure, so it is just an offer.
function sameDevices() {
  const by = new Map();
  for (const p of state.profiles) for (const d of p.peers) {
    const name = slug(d.name);
    if (!name || reserveOf(p, d) || state.reserves.some((r) => r.name === name)) continue;
    const ways = by.get(name) || by.set(name, []).get(name);
    if (!ways.some((w) => w.net === p.id)) ways.push({ net: p.id, host: d.dns || d.ips[0] });
  }
  return [...by].filter(([, ways]) => ways.length > 1);
}

function reserveForm(r, name, ways) {
  const list = h("ol", { className: "waylist" });
  const moveBy = (row, by) => {
    const rows = [...list.children], i = rows.indexOf(row), at = rows[i + by];
    if (!at) return;
    by < 0 ? at.before(row) : at.after(row);
    row.querySelector(by < 0 ? ".up" : ".down").focus();
  };
  let n = 0;
  const add = (w) => {
    const id = "way-" + n++, box = h("span", {}, targets(id, w.net));
    const host = text("host", w.host, { required: true, list: id, placeholder: isSystem(w.net) ? "192.168.1.10" : "nas", "aria-label": t("b_target") });
    host.setAttribute("list", id);
    const net = sideSelect("net", w.net, true, (e) => box.replaceChildren(targets(id, e.target.value)));
    net.setAttribute("aria-label", t("p_net"));
    const row = h("li", {}, net, host, box,
      h("button", { type: "button", className: "quiet up", title: t("r_up"), "aria-label": t("r_up"), onclick: () => moveBy(row, -1) }, "↑"),
      h("button", { type: "button", className: "quiet down", title: t("r_downward"), "aria-label": t("r_downward"), onclick: () => moveBy(row, 1) }, "↓"),
      h("button", { type: "button", className: "quiet", title: t("remove"), "aria-label": t("remove"), onclick: () => { row.remove(); if (list.children.length < 2) add(next()); } }, "×"));
    list.append(row);
  };
  // A new way starts with a network that is not in the list yet.
  const next = () => {
    const used = [...list.querySelectorAll("[name=net]")].map((e) => e.value);
    return { net: state.profiles.find((p) => !used.includes(p.id))?.id ?? ANY, host: "" };
  };
  for (const w of r?.ways || ways || []) add(w);
  while (list.children.length < 2) add(next());
  const alias = h("span", { className: "dim small" });
  const label = text("name", r?.name ?? name ?? "", { required: true, placeholder: "nas", oninput: () => hint() });
  const hint = () => { alias.textContent = t("r_name_h", (slug(label.value) || "nas") + ".tsm"); };
  hint();
  dialog(t(r ? "r_title" : "r_title_new"), [
    h("p", { className: "dim small" }, t("r_form_t")),
    field(t("f_name"), label, alias),
    h("div", { className: "field" }, h("span", {}, t("r_ways")), list,
      h("button", { type: "button", className: "quiet", style: "justify-self:start", onclick: () => { add(next()); list.lastChild.querySelector("[name=host]").focus(); } }, t("r_more")),
      h("span", { className: "dim small" }, t("r_ways_h"))),
  ], async (d) => {
    const hosts = d.getAll("host");
    await api("reserve/save", { id: r?.id ?? "", name: slug(d.get("name")), enabled: r?.enabled ?? true, ways: d.getAll("net").map((net, i) => {
      const host = hosts[i].trim(), old = r?.ways.find((w) => w.net === net && w.host === host);
      return { net, host, known: old?.known };
    }) });
    page = "devices";
    deviceView = "spare";
  }, r && removeButton(r.name, "reserve/remove", r.id));
  $("dialog").classList.add("medium");
}

// deviceMenu holds what is needed less often, with an explanation each.
function deviceMenu(p, d) {
  const r = reserveOf(p, d);
  const item = (name, about, onclick) => h("button", { type: "button", className: "topic", onclick }, h("strong", {}, name), h("span", { className: "dim small" }, about));
  dialog(d.name, [h("p", { className: "dim small" }, `${p.name} · ${d.ips[0] || ""}`), h("div", { className: "menu" },
    item(t(r ? "r_title" : "r_title_new"), t("r_menu"), () => r ? reserveForm(r) : reserveForm(null, slug(d.name), sameDevices().find(([n]) => n === slug(d.name))?.[1] || [{ net: p.id, host: d.dns || d.ips[0] }])),
    !far && item(t("n_add"), t("n_menu_t"), () => inviteForm({ net: p.id, via: state.profiles.find((x) => x.id !== p.id && x.state === "on")?.id ?? p.id, address: "http://" + (d.dns || d.ips[0]) })),
    !far && item(t("m_port"), t("m_port_t"), () => portForm(null, { profile: p.id, targetHost: d.dns || d.ips[0] })))]);
}

/* Conflicts of addresses */

// With "for all programs" every device has an address of its own, so then only
// the networks of the computer itself can get in each other's way.
const conflictBad = (c) => !c.ignored && (c.kind === "system" || c.kind === "default" || state.allApps.state !== "on");
const claimName = (c) => vpnOf(c.side)?.name || sideOf(c.side)?.name || c.side;
const conflictText = (c) => t("x_" + c.kind, c.net, claimName(c.a), claimName(c.b));
const vpnOf = (id) => isSystem(id) && host.vpn?.vpns?.find((x) => x.devs?.includes(id.slice(3)));

function conflictsSection() {
  if (!state.conflicts.length) return "";
  const list = [...state.conflicts].sort((a, b) => conflictBad(b) - conflictBad(a));
  return h("section", { className: "conflicts" }, h("div", { className: "row" }, h("h2", {}, t("x_same")), about("conflicts")),
    h("div", { className: "list" }, list.map((c) => h("div", { className: "item" }, h("div", { className: "row wrap" },
      h("div", { className: "path" }, dot(conflictBad(c) ? "wait" : "off"), h("span", { className: "grow" }, conflictText(c))),
      h("div", { className: "acts" }, c.ignored && h("span", { className: "pill" }, t("x_hidden")), h("button", { onclick: () => conflictDialog(c) }, t(conflictBad(c) ? "x_solve" : "x_more"))))))));
}

function conflictDialog(c) {
  const a = claimName(c.a), b = claimName(c.b);
  const option = (name, text, ...rest) => h("section", { className: "option" }, h("h3", {}, name), h("p", { className: "small dim" }, text), rest);
  const button = (label, run) => h("button", { type: "button", onclick: async (e) => {
    e.target.disabled = true;
    try { await run(); $("dialog").close(); } catch (x) { toast(x.message); e.target.disabled = false; }
    refresh(true);
  } }, label);
  const options = [];
  const ways = [[c.a, true], [c.b, false]].map(([side, wins]) => ({ side, wins, vpn: vpnOf(side.side) })).filter((w) => w.vpn);
  if (c.kind === "system") for (const w of ways) options.push(w.vpn.edit && !w.vpn.id.startsWith("zt:") ? narrow(w) : openVPN(w));
  if (c.kind === "default") for (const w of ways) options.push(w.vpn.edit && !w.vpn.id.startsWith("zt:")
    ? option(t("x_part", w.vpn.name), t("x_part_t"), button(t("x_part_b"), () => partOnly(w.vpn))) : openVPN(w));
  if (c.kind === "mixed" || c.kind === "own") {
    const sample = c.net.split("/")[0].replace(/\.0$/, ".10"), p = netOf(c.b.side);
    const names = [c.a, c.b].map((s) => netOf(s.side)).filter(Boolean).map((n) => `${sample}.${n.alias}.tsm`);
    if (state.allApps.state === "on") options.push(option(t("x_names"), t("x_names_t"), names.map((n) => h("div", {}, copyable(h("span", { className: "mono" }, n), n)))));
    else if (state.allApps.supported) options.push(option(t("x_apps"), t("x_apps_t", names[0]), button(t("x_apps_b"), () => setApps(true))));
    if (c.kind === "own" && c.a.net === c.b.net) options.push(option(t("x_first", b), t("x_first_t"), button(t("x_first_b", b), () => {
      const ids = state.profiles.map((x) => x.id).filter((id) => id !== c.b.side);
      ids.splice(ids.indexOf(c.a.side), 0, c.b.side);
      return api("profile/order", ids);
    })));
    if (c.kind === "mixed" && p) options.push(option(t("x_without", p.name), t("x_without_t"), button(t("x_without_b"), () =>
      api("profile/save", { id: p.id, name: p.name, alias: p.alias, hostname: p.hostname, controlURL: p.controlURL, exitNode: p.exitNode, acceptRoutes: false, authKey: "", enabled: p.enabled }))));
  }
  function openVPN(w) {
    return option(w.vpn.name, t("x_manual_t"), button(t("t_show"), async () => go("vpn", () => { selected = w.vpn.id; })));
  }
  function narrow(w) {
    const input = text("ips", "", { className: "mono", placeholder: c.net.split("/")[0].replace(/\.0$/, ".10"), "aria-label": t("x_ips") });
    const run = async () => {
      const ips = words(input.value);
      const wrong = ips.find((ip) => !inNet(ip, c.net));
      if (!ips.length || wrong) { input.focus(); throw new Error(wrong ? t("x_ip_bad", wrong, c.net) : t("x_ip_none")); }
      await onlyAddresses(w, ips);
    };
    input.addEventListener("keydown", (e) => { if (e.key === "Enter") { e.preventDefault(); e.target.closest("section").querySelector("button").click(); } });
    return option(t("x_only", w.vpn.name), t(w.wins ? "x_only_t" : "x_add_t", w.wins ? b : a),
      h("div", { className: "row" }, input, button(t("x_apply"), run)));
  }
  const f = dialog(t(c.kind === "default" ? "x_title_all" : "x_same"), [
    h("p", {}, conflictText(c)), h("p", { className: "dim small" }, t(`x_${c.kind}_t`, a, b)),
    options.length ? options : h("p", { className: "small" }, t("x_router")),
  ], null, (c.ignored || conflictBad(c)) && [h("button", { type: "button", onclick: async () => { $("dialog").close(); await act("conflict/ignore", { id: c.id, enabled: !c.ignored }); } }, t(c.ignored ? "x_watch" : "x_ignore"))]);
  $("dialog").classList.add("medium");
  return f;
}

// saveVPN goes through the same trial as the form: without a confirmation the
// old settings return.
async function saveVPN(x, change) {
  const s = await api("host/vpnget", { id: x.id });
  change(s);
  await api("host/vpnsave", s);
  loadVPN(x);
  go("vpn", () => { selected = x.id; });
}

// onlyAddresses leaves a VPN just some addresses of the disputed network. A
// narrower route always wins, so a VPN that loses only needs them added.
const onlyAddresses = (w, ips) => saveVPN(w.vpn, (s) => {
  const single = ips.map((ip) => ip + "/32"), more = (l) => [...new Set([...l, ...single])];
  if (s.wireguard) {
    const peers = s.wireguard.peers || [], has = (net) => peers.find((p) => p.allowedIPs?.includes(net));
    const p = has(w.side.net) || peers.find((p) => p.allowedIPs?.some((n) => inNet(ips[0], n))) || peers[0];
    if (!p || w.wins && !has(w.side.net)) throw new Error(t("x_by_hand"));
    p.allowedIPs = more(p.allowedIPs.filter((n) => !w.wins || n !== w.side.net));
  } else if (w.wins) {
    // The server sends its routes as a whole. Take none and keep the others.
    s.ignoreRoutes = true;
    s.routes = more([...(s.routes || []), ...(w.side.routes || [])].filter((n) => n.split(" ")[0] !== w.side.net && !/\/1$/.test(n)));
  } else s.routes = more(s.routes || []);
});

const partOnly = (x) => saveVPN(x, (s) => {
  if (!s.wireguard) { s.default = false; return; }
  for (const p of s.wireguard.peers || []) p.allowedIPs = (p.allowedIPs || []).filter((n) => !/\/[01]$/.test(n));
  if (!s.wireguard.peers?.some((p) => p.allowedIPs.length)) throw new Error(t("x_by_hand"));
});
