"use strict";
/* Other computers: one window controls several */

let far = "";              // the computer on the screen, "" for this one
let own = null;            // the last state of this computer
let farProblem = "";       // why there is no answer
let farMisses = 0;         // questions without an answer in a row
const FAR_PAGES = ["home", "networks", "devices", "bridges", "stats", "check", "help"];
const farName = () => own?.computers.list.find((c) => c.id === far)?.name || "?";
// What stays with this computer, whichever is on the screen.
const isLocal = (path) => /^(host\b|open$|quit$|changes$|computers\/)/.test(path);
const apiPath = (path) => "/api/" + (far && !isLocal(path) ? `on/${far}/` : "") + path;

// showComputer switches the whole window. Nothing of the other computer may
// stay on the screen.
function showComputer(id) {
  if (id === far) return;
  far = id;
  state = id ? null : own;
  host = {};
  stats = reports = null;
  lastJSON = farProblem = statsRow = selected = inNetwork = query = "";
  lost = false;
  farMisses = 0;
  bridgeView = "list";
  for (const k in pings) delete pings[k];
  if (!FAR_PAGES.includes(page) || id) page = "home";
  render();
  refresh(true);
}

function computerSelect() {
  const list = own?.computers.list || [];
  return list.length > 0 && h("select", { id: "computer", className: far ? "far" : "", "aria-label": t("m_which"), onchange: (e) => showComputer(e.target.value) },
    h("option", { value: "", selected: !far }, t("m_this")),
    list.map((c) => h("option", { value: c.id, selected: c.id === far }, c.name + (c.online ? "" : ` (${t("offline")})`))));
}

const farNote = () => far && h("div", { className: "note farnote row" }, h("span", { className: "grow" }, h("strong", {}, t("m_far", farName())), " ",
  state && state.version !== own.version ? t("m_version", state.version, own.version) : ""),
  h("button", { onclick: () => showComputer("") }, t("m_back")));

const farWait = () => farProblem ? empty(t("m_no_answer", farName()), farProblem, h("button", { onclick: () => refresh(true) }, t("m_retry"))) : empty(t("m_connecting", farName()), "");

const computersTile = () => state.computers.list.length > 0 && h("section", { className: "tile" },
  h("div", { className: "row" }, h("h2", { className: "grow" }, t("m_computers")), h("button", { className: "quiet small", onclick: addComputer }, t("add"))),
  state.computers.list.map((c) => h("div", { className: "line" }, dot(c.online ? "on" : "off"),
    h("span", { className: "grow cut", title: c.name }, c.name), h("button", { className: "quiet small", onclick: () => showComputer(c.id) }, t("m_open")))));

/* Settings */

function computersSettings() {
  const c = state.computers, nets = state.profiles;
  const line = (x, ...buttons) => h("div", { className: "item row wrap" }, h("div", { className: "path" }, h("strong", { className: "netname" }, dot(x.online ? "on" : "off"), h("span", { className: "cut", title: x.name }, x.name)), h("span", { className: "dim small" }, sideOf(x.net).name)), h("div", { className: "acts" }, buttons));
  return h("section", {}, h("div", { className: "row" }, h("h2", {}, t("m_computers")), about("computers")), h("p", { className: "dim" }, t("m_t")),
    c.list.length > 0 && h("div", { className: "list" }, c.list.map((x) => line(x,
      h("button", { onclick: () => showComputer(x.id) }, t("m_open")), h("button", { className: "quiet", onclick: () => renameComputer(x) }, t("edit"))))),
    h("div", { className: "row" }, h("button", { onclick: addComputer, disabled: !nets.length }, t("m_add"))),
    h("label", { className: "check" }, toggle("share", !!c.share, (on) => {
      const net = (nets.find((p) => p.state === "on") || nets[0])?.id;
      if (on && !net) { toast(t("m_need_net")); return render(); }
      act("computers/share", { id: on ? net : "" });
    }, t("m_share")), h("span", {}, t("m_share"), h("div", { className: "dim small" }, t("m_share_h")))),
    c.share && [
      field(t("m_via"), h("select", { id: "share-net", onchange: (e) => act("computers/share", { id: e.target.value }) }, nets.map((p) => h("option", { value: p.id, selected: p.id === c.share }, p.name)))),
      c.link.state !== "on" && h("div", { className: "note warn", style: "margin:0" }, c.link.state === "error" ? c.link.error : t("l_waiting")),
      h("div", { className: "row" }, h("button", { onclick: showCode, disabled: c.link.state !== "on" }, t("m_code"))),
    ],
    c.trusted.length > 0 && [h("p", { className: "dim small" }, t("m_trusted")),
      h("div", { className: "list" }, c.trusted.map((x) => line(x, h("button", { className: "quiet", onclick: () => confirmBox(t("m_distrust_t", x.name), t("m_distrust"), () => api("computers/distrust", { id: x.id })) }, t("m_distrust")))))]);
}

const renameComputer = (x) => dialog(x.name, [field(t("f_name"), text("name", x.name, { required: true }))], (f) => api("computers/rename", { id: x.id, name: f.get("name") }),
  h("button", { type: "button", className: "danger", onclick: () => confirmBox(t("m_remove_t", x.name), t("remove"), () => api("computers/remove", { id: x.id })) }, t("remove")));

async function showCode() {
  let r;
  try { r = await api("computers/code", {}); } catch (e) { return toast(e.message); }
  const before = state.computers.trusted.map((x) => x.id);
  const box = h("div", { className: "share" }, h("div", { className: "code mono" }, r.code.slice(0, 4) + " " + r.code.slice(4)), h("p", { className: "dim small" }, t("m_code_t", when(r.until))));
  dialog(t("m_code_title"), [box], null);
  // The code works once, so the window can close when it has been used.
  const timer = setInterval(() => {
    if (!box.isConnected || !$("dialog").open) return clearInterval(timer);
    const added = state?.computers.trusted.find((x) => !before.includes(x.id));
    if (added) box.replaceChildren(h("p", {}, t("m_added", added.name)));
  }, 700);
}

function addComputer() {
  let list = null;
  const box = h("div", { style: "display:grid;gap:14px" });
  const find = async () => {
    list = null;
    draw();
    try { list = (await api("computers/find", {})).sort((a, b) => a.known - b.known); } catch (e) { toast(e.message); list = []; }
    draw();
  };
  const draw = () => {
    box.replaceChildren(...[
      !list ? h("p", { className: "dim" }, t("m_finding"))
        : list.length ? h("div", { className: "field" }, h("span", {}, t("m_choose")), h("div", { className: "picks" }, list.map((c, i) => h("label", {}, h("input", { type: "radio", name: "computer", value: String(i), required: true, checked: list.length === 1 }), h("span", {}, c.name, h("span", { className: "dim small" }, ` ${sideOf(c.net).name} · ${c.device}${c.known ? " · " + t("m_known") : ""}`))))))
          : h("div", { className: "note", style: "margin:0" }, t("m_none")),
      list && h("div", { className: "row" }, h("button", { type: "button", className: "quiet", onclick: find }, t("m_again"))),
      list?.length > 0 && field(t("m_enter"), text("code", "", { required: true, className: "mono", inputMode: "numeric", placeholder: "1234 5678", maxLength: 12 }), t("m_enter_h")),
    ].filter(Boolean));
    const b = box.closest("form")?.querySelector(".actions .primary");
    if (b) b.disabled = !list?.length;
    if (list?.length) box.querySelector(list.length > 1 ? "[name=computer]" : "[name=code]").focus();
  };
  const form = dialog(t("m_add"), [h("p", { className: "dim small" }, t("m_add_t")), box], async (f) => {
    const c = list[+f.get("computer")];
    const { id } = await api("computers/pair", { net: c.net, node: c.node, code: f.get("code") });
    await refresh(true);
    toast(t("m_added_here", c.name));
    if (far === id) return;
    showComputer(id);
  });
  form.querySelector(".actions .primary").textContent = t("m_connect");
  find();
}
