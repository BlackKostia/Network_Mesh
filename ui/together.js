"use strict";
/* Several VPNs at once that want the same thing */

// togetherForm asks in one window what only the user can know: what goes
// through which VPN. The rest is solved without a question.
function togetherForm(ids, solved = []) {
  const vpns = ids.map(vpnOf).filter(Boolean), name = (x) => x.name;
  const mine = (c) => vpns.some((x) => vpnOf(c.a.side)?.id === x.id) && vpns.some((x) => vpnOf(c.b.side)?.id === x.id);
  const ranges = state.conflicts.filter((c) => c.kind === "system" && mine(c));
  const now = vpns.find((x) => !x.only && (vpnInfo[x.id]?.default || networks().find((n) => n.id === x.id)?.internet));
  const card = (value, title, sub) => h("label", { className: "netcard" }, h("input", { type: "radio", name: "rest", value, checked: value === (now?.id ?? "") }),
    h("span", { className: "grow" }, h("strong", { className: "cut" }, title), h("span", { className: "dim small" }, sub)));
  const part = (n, title, sub, ...kids) => h("section", { className: "option part" }, h("h3", {}, h("span", { className: "num" }, n), title), h("p", { className: "small dim" }, sub), kids);

  const rows = h("div", { className: "list lines" });
  const chosen = state.programs.filter((p) => vpns.some((x) => x.id === vpnOf(p.net)?.id)).map((p) => ({ ...p, net: vpnOf(p.net).id }));
  const line = (p) => h("div", { className: "row" }, appIcon(installed?.find((a) => a.command === p.command) || { name: p.name, command: p.command }), h("strong", { className: "grow cut" }, p.name),
    select("net-" + p.id, p.net, vpns.map((x) => [x.id, name(x)]), (e) => { p.net = e.target.value; }),
    h("button", { type: "button", className: "quiet", title: t("remove"), "aria-label": t("remove"), onclick: () => { p.gone = true; draw(); } }, "×"));
  const draw = () => rows.replaceChildren(...chosen.filter((p) => !p.gone).map(line), h("button", { type: "button", className: "small", onclick: () => {} }, t("g_add")));
  draw();

  let n = 1;
  const f = dialog(t("tg_title"), [
    h("p", {}, t("tg_t", new Intl.ListFormat(state.settings.language).format(vpns.map((x) => t("tg_name", x.name))))),
    solved.length > 0 && h("div", { className: "note tip" }, solved.map((s) => h("p", { className: "small" }, s))),
    part(n++, t("tg_programs"), t("tg_programs_t"), rows),
    part(n++, t("tg_rest"), t("tg_rest_t"), h("div", { className: "netcards", role: "radiogroup" },
      card("", t("tg_usual"), t("tg_usual_t")), vpns.map((x) => card(x.id, name(x), t("tg_all_t"))))),
    ranges.map((c) => part(n++, t("tg_same", c.net), t("tg_same_t", claimName(c.a)),
      field(t("tg_other", claimName(c.b)), text("ips", "", { className: "mono", placeholder: c.net.split("/")[0].replace(/\.0$/, ".10") + ", " + c.net.split("/")[0].replace(/\.0$/, ".25") }), t("tg_other_h")))),
  ], async () => {});
  $("dialog").classList.add("medium", "together");
  loadIcons(() => draw());
  return f;
}
