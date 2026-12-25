"use strict";
/* Programs with a network of their own */

function programsSection() {
  const full = !host.programs || host.programs.full;
  return way(t("g_title"), state.programs.some((p) => p.running) ? "on" : "off", [about("programs"), h("button", { disabled: !state.profiles.length && !state.system.length, onclick: programForm.bind(null, null) }, t("g_add"))], t("g_about"),
    !full && h("div", { className: "note" }, t("g_windows")),
    state.programs.length > 0 && h("div", { className: "list" }, state.programs.map((p) => h("div", { className: "item" },
      h("div", { className: "row wrap" },
        h("div", { className: "path" }, h("strong", {}, p.name), h("span", { className: "arrow" }, "→"), netName(p.net)),
        h("div", { className: "acts" }, p.state !== "on" && pill("waiting", "l_"),
          h("button", { className: "quiet", onclick: () => programForm(p) }, t("edit")),
          host.programs ? h("button", { disabled: starting.has(p.id), onclick: () => startProgram(p) }, t(starting.has(p.id) ? "g_starting" : "g_run"))
            : h("button", { onclick: () => copy(`network-mesh run "${p.name}"`) }, t("g_copy")))),
      h("div", { className: "meta small dim" }, p.running > 0 && h("span", {}, status("on", t("g_runs"))),
        p.bytes > 0 && h("span", {}, bytes(p.bytes)),
        !isSystem(p.net) && h("span", {}, t(p.direct ? "g_is_direct" : "g_is_closed")),
        host.programs?.shortcuts.includes(p.id) && h("span", {}, t("g_in_menu")),
        p.lastErr && h("span", { className: "cut", title: p.lastErr }, t("g_last", p.lastErr)))))));
}

const starting = new Set();
async function startProgram(p, force) {
  starting.add(p.id);
  render();
  try { await api("host/program", { id: p.id, force: !!force }); }
  catch (e) {
    if (e.code === "program_runs") confirmBox(e.message, t("g_anyway"), () => { startProgram(p, true); });
    else toast(e.message);
  }
  starting.delete(p.id);
  await refresh(true);
}

let installed = null;
async function programForm(p) {
  if (host.programs && !installed) {
    try { installed = await api("host/apps", { name: state.settings.language }); }
    catch (e) { return toast(e.message); }
  }
  const apps = installed || [], other = "other";
  const at = apps.findIndex((a) => a.command === p?.command);
  const name = text("name", p?.name, { required: true, oninput: () => { name.touched = true; } });
  const command = text("command", p?.command, { required: true, className: "mono", placeholder: "/usr/bin/psql -h db" });
  const line = field(t("g_command"), command, t("g_command_h"));
  const app = select("app", at >= 0 ? String(at) : p || !apps.length ? other : "", [...(p ? [] : [["", t("g_choose")]]), ...apps.map((a, i) => [String(i), a.name]), [other, t("g_other")]], () => {
    const a = apps[app.value];
    line.hidden = app.value !== other;
    if (a) {
      command.value = a.command;
      if (!name.touched && !p) name.value = a.name;
    }
  });
  app.required = true;
  line.hidden = app.value !== other;
  const first = state.profiles[0]?.id ?? state.system[0]?.id, now = p?.net ?? first;
  const system = state.system.map((n) => n.id);
  if (isSystem(now) && !system.includes(now)) system.push(now);
  const option = (id) => h("option", { value: id, selected: id === now }, isSystem(id) ? vpnOf(id)?.name || sideOf(id).name : sideOf(id).name);
  const rest = h("div", {});
  const net = h("select", { name: "net", onchange: () => draw() },
    state.profiles.length > 0 && h("optgroup", { label: t("b_ours") }, state.profiles.map((n) => option(n.id))),
    system.length > 0 && h("optgroup", { label: t("b_system") }, system.map(option)));
  const draw = () => rest.replaceChildren(isSystem(net.value) ? h("p", { className: "dim small" }, t("g_all_h"))
    : field(t("g_rest"), select("direct", String(p?.direct ?? true), [["true", t("g_direct")], ["false", t("g_closed")]]), t("g_rest_h")));
  draw();
  const inMenu = host.programs?.shortcuts.includes(p?.id);
  dialog(t(p ? "g_edit" : "g_add"), [
    apps.length > 0 && field(t("g_program"), app), line,
    field(t("f_name"), name), field(t("g_net"), net), rest,
    host.programs?.menu && check("menu", !!inMenu, t("g_menu"), t("g_menu_h")),
  ], async (d) => {
    const saved = { name: d.get("name"), command: d.get("command"), net: d.get("net"), direct: d.get("direct") === "true" };
    const { id } = await api("program/save", { id: p?.id ?? "", ...saved });
    if (host.programs?.menu && (d.has("menu") || inMenu)) await api("host/shortcut", { id, name: saved.name, enabled: d.has("menu") });
    page = "access";
  }, p && h("button", { type: "button", className: "danger", onclick: () => confirmBox(t("g_remove", p.name), t("remove"), async () => {
    await api("program/remove", { id: p.id });
    if (host.programs) await api("host/forget", { id: p.id });
  }) }, t("remove")));
}
