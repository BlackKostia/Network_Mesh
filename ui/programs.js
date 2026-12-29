"use strict";
/* Programs with a network of their own */

function programsSection(more) {
  const full = !host.programs || host.programs.full;
  return way(t("g_title"), state.programs.some((p) => p.running || p.steered && p.state === "on") ? "on" : "off", [about("programs"), h("button", { disabled: !firstNet(), onclick: () => programForm() }, t("g_add"))], t("g_about"),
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
        p.names === "on" && h("span", {}, t("g_names_on")),
        p.lastErr && h("span", { className: "cut", title: p.lastErr }, t("g_last", p.lastErr))),
      programTrouble(p), namesTrouble(p)))),
    state.programs.some((p) => p.names) && h("details", { open: seesOpen, ontoggle: (e) => { if (e.target.isConnected) seesOpen = e.target.open; } }, h("summary", {}, t("g_sees")),
      h("ul", { className: "small dim" }, ["vpn", "windows", "closed", "others"].map((x) => h("li", {}, t("g_sees_" + x))))), more);
}

let seesOpen = false;

// namesTrouble says why the provider may see the names of sites after all.
function namesTrouble(p) {
  if (p.state !== "on" || !p.names || p.names === "on") return null;
  const known = ["encrypted", "policy", "others"].includes(p.names);
  return h("div", { className: "note" + (p.names === "encrypted" ? "" : " warn"), style: "margin:10px 0 0", title: known ? "" : p.names }, t("g_names_" + (known ? p.names : "error")));
}

// programTrouble says why a rule does not work and offers the way out.
function programTrouble(p) {
  const box = (...kids) => h("div", { className: "note warn", style: "margin:10px 0 0" }, kids);
  if (p.state === "permit") return box(t("g_permit_t"), permitRow("permit"));
  if (p.state === "store") return box(t("g_store_t"));
  if (p.state === "unfit") return box(t("g_unfit_t"));
  if (p.state === "waiting" && p.steered) return h("div", { className: "note", style: "margin:10px 0 0" }, t("g_wait_t", sideOf(p.net).name));
  if (p.state !== "greedy") return null;
  const x = vpnOf("if:" + p.detail) || vpnOf("wg:" + p.detail);
  return box(t("g_greedy_t", p.detail), x?.canOnly && h("div", { className: "row" },
    h("button", { disabled: vpnBusy.has(x.id), onclick: () => vpnAct(x.id, "host/vpnonly", { id: x.id, enabled: true }) }, t("v_only_b"))));
}

// programSaved asks the administrator if the rule cannot work without.
async function programSaved(id) {
  await refresh(true);
  if (host.window && state.programs.find((x) => x.id === id)?.state === "permit") await permit();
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

let installed = null, icons = {};

const appIcon = (a) => {
  const src = a && icons[a.command];
  return h("span", { className: "appicon", "aria-hidden": "true" }, src ? h("img", { src, alt: "" }) : a ? [...a.name.trim()][0]?.toUpperCase() : "›_");
};

// loadIcons comes after the list, because it takes longer. show is called when
// the pictures are there.
async function loadIcons(show) {
  if (!host.programs || !installed?.length || Object.keys(icons).length) return;
  try { icons = await api("host/appicons", { name: state.settings.language }) || {}; } catch { return; } // the letters stay
  show();
}

// appPicker shows the installed programs with a search. pick gets the chosen
// one, or nothing for a command of one's own, unless listed is set.
function appPicker(apps, pick, listed) {
  const words = (s) => s.toLowerCase().split(/\s+/).filter(Boolean);
  const sorted = [...apps].sort((a, b) => a.name.localeCompare(b.name, state.settings.language));
  const list = h("div", { className: "apps", role: "group", "aria-label": t("g_program") });
  const search = h("input", { type: "search", placeholder: t("g_find"), "aria-label": t("g_find"), autocomplete: "off", spellcheck: false, oninput: () => { fill(); list.scrollTop = 0; } });
  const tile = (a, big) => h("button", { type: "button", className: big ? "big" : "", title: a ? a.command : t("g_command_h"), onclick: () => pick(a) }, appIcon(a), h("span", {}, a ? a.name : t("g_other")));
  const part = (title, l, big, ...more) => l.length + more.length > 0 && [h("h3", {}, title), h("div", { className: "apptiles" + (big ? " browsers" : "") }, l.map((a) => tile(a, big)), more)];
  const fill = () => {
    const q = words(search.value);
    const hits = sorted.filter((a) => { const all = `${a.name} ${a.find || ""} ${a.command}`.toLowerCase(); return q.every((w) => all.includes(w)); });
    const browsers = hits.filter((a) => a.browser), others = hits.filter((a) => !a.browser);
    list.replaceChildren(...[!hits.length && h("p", { className: "dim" }, t("g_not_found")),
      part(t("g_browsers"), browsers, true), part(others.length ? t(browsers.length ? "g_others" : "g_program") : "", others, false, ...listed ? [] : [tile(null)])].flat().filter(Boolean));
  };
  const box = h("div", { className: "chooser", onkeydown: (e) => {
    const all = [...list.querySelectorAll("button")], i = all.indexOf(document.activeElement);
    if (e.key === "Enter" && e.target === search) {
      e.preventDefault(); // it would save the form
      if (search.value.trim()) all[0].click();
      return;
    }
    if (e.target === search ? e.key !== "ArrowDown" : !/^Arrow/.test(e.key) || i < 0) return;
    e.preventDefault();
    if (i < 0) return all[0].focus();
    const at = (b) => b.getBoundingClientRect(), now = at(all[i]);
    let next;
    if (e.key === "ArrowRight") next = all[i + 1];
    else if (e.key === "ArrowLeft") next = all[i - 1];
    else {
      // The nearest one in the next line of tiles.
      const down = e.key === "ArrowDown", beyond = all.filter((b) => down ? at(b).top > now.top + 5 : at(b).top < now.top - 5);
      const line = beyond.length && at(beyond.at(down ? 0 : -1)).top;
      next = beyond.filter((b) => Math.abs(at(b).top - line) < 5).sort((a, b) => Math.abs(at(a).left - now.left) - Math.abs(at(b).left - now.left))[0];
      if (!next && !down) next = search;
    }
    next?.focus();
  } }, search, list);
  fill();
  return { box, search, refill: fill };
}

// leads says in short what goes through a network.
function leads(n) {
  if (n.p) {
    const exit = n.p.exitNode && (n.p.peers.find((d) => d.id === n.p.exitNode)?.name || t("g_exit"));
    return exit ? t("g_leads_exit", exit) : t("g_leads_own");
  }
  return t(!n.computer ? "g_leads_all" : n.internet ? "g_leads_direct" : "g_leads_own");
}

// netCards chooses a network and shows what each of them is good for.
function netCards(value, onchange) {
  // Those that are on come first.
  const list = networks().filter((n) => n.side).sort((a, b) => (a.state === "off") - (b.state === "off")), now = list.find((n) => isNet(n, value));
  const card = (n) => {
    const chosen = n === now;
    return h("label", { className: "netcard" }, h("input", { type: "radio", name: "net", value: chosen ? value : n.side, checked: chosen, onchange }),
      h("span", { className: "grow" }, h("span", { className: "row" }, dot(shown(n)), h("strong", { className: "cut", title: n.name }, n.name), kindTag(n)),
        h("span", { className: "dim small" }, leads(n), n.state === "off" && ` · ${t("st_off").toLowerCase()}`)));
  };
  const vpns = list.filter((n) => !n.computer).map(card), own = list.filter((n) => n.computer).map(card);
  if (value && !now) vpns.push(card({ ...sideOf(value), side: value, gone: true }));
  return h("div", { className: "field", role: "radiogroup", "aria-label": t("g_net") }, h("span", {}, t("g_net")), h("div", { className: "netcards" }, vpns),
    own.length > 0 && h("details", { open: !vpns.length || !!now?.computer }, h("summary", {}, t("nw_computer")), h("div", { className: "netcards" }, own)));
}

async function programForm(p) {
  if (host.programs && !installed) {
    try { installed = await api("host/apps", { name: state.settings.language }); }
    catch (e) { return toast(e.message); }
  }
  let app = installed?.find((a) => a.command === p?.command), form, run = false;
  const name = text("name", p?.name, { required: true, oninput: () => { name.touched = true; } });
  const command = text("command", p?.command, { className: "mono", placeholder: "/usr/bin/psql -h db" });
  const line = field(t("g_command"), command, t("g_command_h"));
  const head = h("div", { className: "picked" }), rest = h("div", {});
  const net = netCards(p?.net ?? firstNet(), () => draw());
  const direct = select("direct", String(p?.direct ?? true), [["true", t("g_direct")], ["false", t("g_closed")]], () => draw());
  const draw = () => {
    const id = net.querySelector("input:checked")?.value ?? "";
    if (isSystem(id)) return rest.replaceChildren(h("p", { className: "note" }, t("g_all_h")));
    const n = state.profiles.find((x) => x.id === id), open = direct.value === "true";
    const exit = exitOf(id) && (n.peers.find((d) => d.id === n.exitNode)?.name || t("g_exit"));
    rest.replaceChildren(field(t("g_rest"), direct), h("div", { className: "note" }, exit ? t(open ? "g_exit_direct" : "g_exit_closed", exit) : t(open ? "g_direct_h" : "g_closed_h"),
      !exit && h("div", { className: "dim small" }, t("g_all_how"))));
  };
  draw();
  const inMenu = host.programs?.shortcuts.includes(p?.id);
  const drawHead = () => head.replaceChildren(appIcon(app), h("div", { className: "grow" }, h("strong", {}, app ? app.name : t("g_other")), app && h("div", { className: "dim small mono cut", title: app.command }, app.command)),
    h("button", { type: "button", onclick: () => step(false) }, t("g_change")));
  const picker = installed?.length > 0 && appPicker(installed, (a) => {
    app = a;
    if (a) {
      command.value = a.command;
      if (!name.touched && !p) name.value = a.name;
    }
    form.changed = true;
    step(true);
  });
  const second = h("div", { className: "body" }, picker && head, line, net, rest, field(t("f_name"), name, t("g_name_h")), host.programs?.menu && check("menu", !!inMenu, t("g_menu"), t("g_menu_h")));
  // First the program, then its network. Both are parts of one form.
  const step = (chosen) => {
    if (picker) picker.box.hidden = chosen;
    second.hidden = !chosen;
    line.hidden = !!app;
    form.classList.toggle("choosing", !chosen);
    drawHead();
    $("dialog").scrollTop = 0;
    if (!chosen) picker.search.focus();
    else if (!app) command.focus();
    else net.querySelector("input:checked")?.focus({ preventScroll: true });
  };
  const start = !p && host.programs && h("button", { type: "button", onclick: () => { run = true; form.requestSubmit(); } }, t("g_save_run"));
  form = dialog(t(p ? "g_edit" : "g_add"), [picker && picker.box, second], async (d) => {
    const go = run;
    run = false;
    if (!d.get("command").trim()) throw new Error(t("e_bad_command"));
    const saved = { name: d.get("name"), command: d.get("command"), net: d.get("net"), direct: d.get("direct") === "true" };
    const { id } = await api("program/save", { id: p?.id ?? "", ...saved });
    if (host.programs?.menu && (d.has("menu") || inMenu)) await api("host/shortcut", { id, name: saved.name, enabled: d.has("menu") });
    page = "access";
    programSaved(id).then(() => go && startProgram({ id }));
  }, p && h("button", { type: "button", className: "danger", onclick: () => confirmBox(t("g_remove", p.name), t("remove"), async () => {
    await api("program/remove", { id: p.id });
    if (host.programs) await api("host/forget", { id: p.id });
  }) }, t("remove")));
  if (start) form.querySelector(".actions .primary").before(start);
  $("dialog").classList.add("medium");
  step(!!p || !picker);
  loadIcons(() => { if (form.isConnected) { picker?.refill(); drawHead(); } });
}
