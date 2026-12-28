"use strict";
/* Several VPNs at once that want the same thing */

// clashes groups the conflicts between VPNs that can be left to programs. For
// each pair one window solves all of them.
function clashes() {
  const pairs = new Map();
  for (const c of state.conflicts) {
    const a = vpnOf(c.a.side), b = vpnOf(c.b.side);
    if (!["default", "system"].includes(c.kind) || !a?.canOnly || !b?.canOnly || a.id === b.id) continue;
    const key = [a.id, b.id].sort().join(" ");
    pairs.set(key, [...pairs.get(key) || [], c]);
  }
  return [...pairs.values()];
}
const vpnNames = (list) => new Intl.ListFormat(state.settings.language).format(list.map((x) => t("tg_name", x.name)));
const clashVPNs = (l) => [vpnOf(l[0].a.side), vpnOf(l[0].b.side)];
// solveConflict opens the window that fits.
const solveConflict = (c) => {
  const l = clashes().find((l) => l.includes(c));
  return l ? togetherForm(clashVPNs(l)) : conflictDialog(c);
};

const takesAll = (x) => !!x.only || vpnInfo[x.id]?.default || (vpnInfo[x.id]?.wireguard?.peers || []).some((p) => p.allowedIPs?.includes("0.0.0.0/0")) ||
  state.conflicts.some((c) => c.kind === "default" && [c.a.side, c.b.side].some((s) => vpnOf(s)?.id === x.id)) || !!networks().find((n) => n.id === x.id)?.internet;

// togetherRow opens the same window at any time, for the VPNs in use. The others
// would lose the internet of the computer without anybody noticing.
function togetherRow() {
  const all = (host.vpn?.vpns || []).filter((x) => x.canOnly), used = all.filter((x) => x.on || x.only || state.programs.some((p) => vpnOf(p.net)?.id === x.id));
  if (all.length < 2) return null;
  return h("div", { className: "row" }, h("span", { className: "grow dim small" }, t(used.length > 1 ? "tg_row" : "tg_row_off")), h("button", { disabled: used.length < 2, onclick: async () => {
    for (const x of used) if (x.edit && !x.ask && !vpnInfo[x.id]?.id) await loadVPN(x); // which of them take the whole internet
    togetherForm(used);
  } }, t("tg_title") + "…"));
}

// togetherForm asks in one window what only the user can know: what goes
// through which VPN. next is a VPN to turn on afterwards.
async function togetherForm(vpns, next) {
  if (host.programs && !installed) {
    try { installed = await api("host/apps", { name: state.settings.language }); } catch (e) { return toast(e.message); }
  }
  const ids = vpns.map((x) => x.id);
  const mine = (c) => ids.includes(vpnOf(c.a.side)?.id) && ids.includes(vpnOf(c.b.side)?.id);
  const ranges = state.conflicts.filter((c) => c.kind === "system" && mine(c)), whole = vpns.filter(takesAll);
  const now = whole.find((x) => x.on && !x.only && networks().find((n) => n.id === x.id)?.internet) || whole.find((x) => x.on && !x.only);
  const card = (value, title, sub) => h("label", { className: "netcard" }, h("input", { type: "radio", name: "rest", value, checked: value === (now?.id ?? "") }),
    h("span", { className: "grow" }, h("strong", { className: "cut" }, title), h("span", { className: "dim small" }, sub)));
  let count = 0, form;
  const part = (title, sub, ...kids) => h("section", { className: "option part" }, h("h3", {}, h("span", { className: "num" }, ++count), title), h("p", { className: "small dim" }, sub), kids);

  const programs = state.programs.filter((p) => ids.includes(vpnOf(p.net)?.id)).map((p) => ({ ...p, net: vpnOf(p.net).id, was: vpnOf(p.net).id }));
  const rows = h("div", { className: "list lines" });
  const line = (p) => h("div", { className: "row" }, appIcon(installed?.find((a) => a.command === p.command) || p), h("strong", { className: "grow cut", title: p.command }, p.name),
    h("select", { "aria-label": p.name, onchange: (e) => { p.net = e.target.value; } }, vpns.map((x) => h("option", { value: x.id, selected: x.id === p.net }, x.name))),
    h("button", { type: "button", className: "quiet", title: t("remove"), "aria-label": `${t("remove")}: ${p.name}`, onclick: () => { p.gone = true; form.changed = true; draw(); } }, "×"));
  const draw = () => rows.replaceChildren(...programs.filter((p) => !p.gone).map(line),
    ...installed?.length ? [h("button", { type: "button", className: "small", onclick: () => step(true) }, t("g_add"))] : []);
  const picker = installed?.length > 0 && appPicker(installed, (a) => {
    const old = programs.find((p) => p.command === a.command);
    if (old) old.gone = false;
    else programs.push({ id: state.programs.find((p) => p.command === a.command)?.id ?? "", name: a.name, command: a.command, net: (vpns.find((x) => x.id !== now?.id) || vpns[0]).id });
    form.changed = true;
    step(false);
  }, true);
  const others = ranges.map((c) => {
    const lost = vpnOf(c.b.side), sample = c.net.split("/")[0].replace(/\.0$/, ".");
    // In Windows a VPN for programs alone has no way to an address.
    const input = lost.edit && !(host.os === "windows" && takesAll(lost)) && text("ips", "", { className: "mono", placeholder: `${sample}10, ${sample}25`, "aria-label": t("tg_other", lost.name) });
    return { c, lost, input };
  });
  const moved = vpns.filter((x) => x.moved);
  const body = h("div", { className: "body" }, h("p", {}, t(next ? "tg_t_next" : clashes().length ? "tg_t" : "tg_t_any", vpnNames(vpns), next?.name)),
    moved.length > 0 && h("div", { className: "note tip" }, moved.map((x) => h("p", { className: "small" }, t("tg_port", x.moved, x.name)))),
    part(t("tg_programs"), [t("tg_programs_t"), host.os !== "windows" && " " + t("tg_programs_run")], rows),
    whole.length > 0 && part(t("tg_rest"), t("tg_rest_t"), h("div", { className: "netcards", role: "radiogroup", "aria-label": t("tg_rest") },
      card("", t("tg_usual"), t("tg_usual_t")), whole.map((x) => card(x.id, x.name, t("tg_all_t"))))),
    others.map(({ c, lost, input }) => part(t("tg_same", c.net), t("tg_same_t", claimName(c.a)), input && field(t("tg_other", lost.name), input, t("tg_other_h")))),
    h("div", { className: "note" }, h("p", { className: "small" }, t("tg_note")), whole.length > 1 && h("p", { className: "small" }, t("tg_note_move")),
      host.os === "windows" && whole.length > 1 && h("p", { className: "small" }, t("tg_note_win"))));
  // step shows the list of programs instead of the form, and back.
  const step = (choosing) => {
    body.hidden = choosing;
    if (picker) picker.box.hidden = !choosing;
    form.classList.toggle("choosing", choosing);
    $("dialog").scrollTop = 0;
    if (choosing) picker.search.focus(); else draw();
  };
  form = dialog(t("tg_title"), [picker && picker.box, body], async (d) => {
    const wanted = others.map(({ c, lost, input }) => ({ c, lost, ips: words(input ? input.value : "") }));
    for (const { c, ips } of wanted) {
      const wrong = ips.find((ip) => !inNet(ip, c.net));
      if (wrong) throw new Error(t("x_ip_bad", wrong, c.net));
    }
    const rest = d.get("rest");
    // First those that give the internet up, or two would hold it for a moment.
    const change = whole.filter((x) => !!x.only !== (x.id !== rest)).sort((a, b) => (a.id === rest) - (b.id === rest));
    for (const x of change) {
      await api("host/vpnonly", { id: x.id, enabled: x.id !== rest });
    }
    let added = "";
    for (const p of programs) {
      if (p.gone) { if (p.id && p.was) await api("program/remove", { id: p.id }); continue; }
      if (p.net === p.was) continue;
      const { id } = await api("program/save", { id: p.id, name: p.name, command: p.command, net: p.net, direct: false });
      if (!p.was) added = id;
    }
    // The answer is given, so nobody has to be asked again.
    for (const { c } of wanted) if (!c.ignored) await api("conflict/ignore", { id: c.id, enabled: true });
    for (const { lost, ips } of wanted) if (ips.length) await addAddresses(lost, ips);
    if (next) await api("host/vpn", { id: next.id, enabled: true });
    if (added) { page = "access"; programSaved(added); }
  });
  $("dialog").classList.add("medium", "together");
  step(false);
  loadIcons(() => { if (form.isConnected) { picker?.refill(); if (!body.hidden) draw(); } });
}

// addAddresses has single addresses open through a VPN. These routes also hold
// for a VPN that is only for programs, whose AllowedIPs lead nowhere.
const addAddresses = (x, ips) => saveVPN(x, (s) => {
  const single = ips.map((ip) => ip + "/32"), more = (l) => [...new Set([...l || [], ...single])];
  if (!s.wireguard || host.os === "linux") s.routes = more(s.routes);
  const peers = s.wireguard?.peers;
  if (peers && !peers.some((p) => p.allowedIPs?.includes("0.0.0.0/0"))) {
    const p = peers.find((p) => p.allowedIPs?.some((n) => inNet(ips[0], n))) || peers[0];
    if (!p) throw new Error(t("x_by_hand"));
    p.allowedIPs = more(p.allowedIPs);
  }
});
