"use strict";
/* Programs with a network of their own */

function programsSection() {
  const full = !host.programs || host.programs.full;
  return way(t("g_title"), state.programs.some((p) => p.running) ? "on" : "off", [about("programs"), h("button", { disabled: !firstNet(), onclick: () => programForm() }, t("g_add"))], t("g_about"),
    !full && h("div", { className: "note" }, t(host.os === "windows" ? "g_windows" : "g_mac")),
    state.programs.length > 0 && h("div", { className: "list" }, state.programs.map((p) => h("div", { className: "item" },
      h("div", { className: "row wrap" },
        h("div", { className: "path" }, h("strong", {}, p.name), h("span", { className: "arrow" }, "→"), netName(p.net)),
        h("div", { className: "acts" }, p.state !== "on" && (p.state === "waiting" ? pill("waiting", "l_") : h("span", { className: "pill warn" }, t("gs_" + p.state))),
          h("button", { className: "quiet", onclick: () => programForm(p) }, t("edit")),
          host.programs ? h("button", { disabled: starting.has(p.id), onclick: () => startProgram(p) }, t(starting.has(p.id) ? "g_starting" : "g_run"))
            : h("button", { onclick: () => copy(`network-mesh run "${p.name}"`) }, t("g_copy")))),
      h("div", { className: "meta small dim" }, p.running > 0 && h("span", {}, status("on", t("g_runs"))),
        p.bytes > 0 && h("span", {}, bytes(p.bytes)),
        !isSystem(p.net) && h("span", {}, t(exitOf(p.net) ? "g_is_exit" : p.direct ? "g_is_direct" : "g_is_closed")),
        host.programs?.shortcuts.includes(p.id) && h("span", {}, t("g_in_menu")),
        p.steered && p.state === "on" && h("span", {}, t("g_always")),
        p.lastErr && h("span", { className: "cut", title: p.lastErr }, t("g_last", p.lastErr))),
      programTrouble(p)))));
}

// programTrouble says why a rule does not work and offers the way out.
function programTrouble(p) {
  const box = (...kids) => h("div", { className: "note warn", style: "margin:10px 0 0" }, kids);
  if (p.state === "permit") return box(t("g_permit_t"), permitRow("permit"));
  if (p.state === "store") return box(t("g_store_t"));
  if (p.state === "unfit") return box(t("g_unfit_t"));
  if (p.state === "waiting" && p.steered) return h("div", { className: "note", style: "margin:10px 0 0" }, t("g_wait_t", netName(p.net)));
  if (p.state !== "greedy") return null;
  const x = vpnOf("if:" + p.detail) || vpnOf("wg:" + p.detail);
  return box(t("g_greedy_t", p.detail), x?.canOnly && h("div", { className: "row" },
    h("button", { disabled: vpnBusy.has(x.id), onclick: () => vpnAct(x.id, "host/vpnonly", { id: x.id, enabled: true }) }, t("v_only_b"))));
}

// programSaved asks the administrator if the rule cannot work without.
async function programSaved(id) {
  await refresh(true);
  if (host.window && state.programs.find((x) => x.id === id)?.state === "permit") permit();
}

const exitOf = (id) => state.profiles.find((x) => x.id === id)?.exitNode;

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

// appPicker is a list of the installed programs with a search. The command
// line is there for programs that are not in the list.
function appPicker(apps, p, line, pick) {
  const box = h("div", { className: "field" });
  const words = (s) => s.toLowerCase().split(/\s+/).filter(Boolean);
  const sorted = [...apps].sort((a, b) => !!b.browser - !!a.browser || a.name.localeCompare(b.name, state.settings.language));
  const show = (a) => {
    line.hidden = !!a;
    box.replaceChildren(h("span", {}, t("g_program")), h("div", { className: "picked" },
      h("div", { className: "grow" }, h("strong", {}, a ? a.name : t("g_other")), a && h("div", { className: "dim small mono cut", title: a.command }, a.command)),
      h("button", { type: "button", onclick: () => { find(); box.querySelector("input").focus(); } }, t("g_change"))));
  };
  const choose = (a) => {
    if (a) pick(a);
    show(a);
    box.closest("form").changed = true;
    (a ? box.querySelector("button") : line.querySelector("input")).focus();
  };
  const find = () => {
    const list = h("div", { className: "pick", role: "group", "aria-label": t("g_program") });
    const search = h("input", { type: "search", required: true, placeholder: t("g_find"), "aria-label": t("g_find"), autocomplete: "off", spellcheck: false, oninput: () => fill() });
    const row = (label, about, a) => h("button", { type: "button", title: about, onclick: () => choose(a) }, label);
    const fill = () => {
      const q = words(search.value);
      const hits = sorted.filter((a) => { const all = `${a.name} ${a.find || ""} ${a.command}`.toLowerCase(); return q.every((w) => all.includes(w)); });
      const browsers = hits.filter((a) => a.browser), others = hits.filter((a) => !a.browser);
      const part = (title, l) => l.length ? [h("div", { className: "dim small head" }, title), ...l.map((a) => row(a.name, a.command, a))] : [];
      list.replaceChildren(...part(t("g_browsers"), browsers), ...part(t(browsers.length ? "g_others" : "g_program"), others),
        ...hits.length ? [] : [h("p", { className: "dim small head" }, t("g_not_found"))], row(t("g_other"), "", null));
      list.scrollTop = 0;
    };
    box.onkeydown = (e) => {
      const all = [...list.querySelectorAll("button")], i = all.indexOf(document.activeElement);
      if (e.key === "Enter" && e.target === search) {
        e.preventDefault(); // it would save the form
        if (search.value.trim()) all[0].click();
      } else if (e.key === "ArrowDown") {
        e.preventDefault();
        all[Math.min(i + 1, all.length - 1)].focus();
      } else if (e.key === "ArrowUp") {
        e.preventDefault();
        (i > 0 ? all[i - 1] : search).focus();
      }
    };
    line.hidden = true;
    fill();
    box.replaceChildren(h("span", {}, t("g_program")), search, list);
  };
  if (p) show(apps.find((a) => a.command === p.command));
  else find();
  return box;
}

async function programForm(p) {
  if (host.programs && !installed) {
    try { installed = await api("host/apps", { name: state.settings.language }); }
    catch (e) { return toast(e.message); }
  }
  const name = text("name", p?.name, { required: true, oninput: () => { name.touched = true; } });
  const command = text("command", p?.command, { className: "mono", placeholder: "/usr/bin/psql -h db" });
  const line = field(t("g_command"), command, t("g_command_h"));
  const rest = h("div", {});
  const net = sideSelect("net", p?.net ?? firstNet(), "one", () => draw());
  const direct = select("direct", String(p?.direct ?? true), [["true", t("g_direct")], ["false", t("g_closed")]], () => draw());
  const draw = () => {
    if (isSystem(net.value)) return rest.replaceChildren(h("p", { className: "note" }, t("g_all_h")));
    const n = state.profiles.find((x) => x.id === net.value), open = direct.value === "true";
    const exit = exitOf(net.value) && (n.peers.find((d) => d.id === n.exitNode)?.name || t("g_exit"));
    rest.replaceChildren(field(t("g_rest"), direct), h("div", { className: "note" }, exit ? t(open ? "g_exit_direct" : "g_exit_closed", exit) : t(open ? "g_direct_h" : "g_closed_h"),
      !exit && h("div", { className: "dim small" }, t("g_all_how"))));
  };
  draw();
  const inMenu = host.programs?.shortcuts.includes(p?.id);
  dialog(t(p ? "g_edit" : "g_add"), [
    installed?.length > 0 && appPicker(installed, p, line, (a) => {
      command.value = a.command;
      if (!name.touched && !p) name.value = a.name;
    }), line,
    field(t("f_name"), name), field(t("g_net"), net), rest,
    host.programs?.menu && check("menu", !!inMenu, t("g_menu"), t("g_menu_h")),
  ], async (d) => {
    if (!d.get("command").trim()) throw new Error(t(line.hidden ? "g_choose" : "e_bad_command"));
    const saved = { name: d.get("name"), command: d.get("command"), net: d.get("net"), direct: d.get("direct") === "true" };
    const { id } = await api("program/save", { id: p?.id ?? "", ...saved });
    if (host.programs?.menu && (d.has("menu") || inMenu)) await api("host/shortcut", { id, name: saved.name, enabled: d.has("menu") });
    page = "access";
    await programSaved(id);
  }, p && h("button", { type: "button", className: "danger", onclick: () => confirmBox(t("g_remove", p.name), t("remove"), async () => {
    await api("program/remove", { id: p.id });
    if (host.programs) await api("host/forget", { id: p.id });
  }) }, t("remove")));
}
