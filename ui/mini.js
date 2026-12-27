"use strict";
/* The small window by the clock: networks, modes and pinned devices */

// The program says at once when the window changes; the rest comes with the
// next look at the host.
let miniNow = null, miniHeld = false; // whether it has had the focus since it opened
const mini = () => miniNow ?? !!host.mini;
function setMini(on) {
  miniNow = on;
  miniHeld = false;
  setTimeout(() => { miniHeld ||= document.hasFocus(); }, 400);
  if ($("dialog").open) $("dialog").close();
  if (state) render();
  refresh(true);
}
const full = async (then) => { await api("host/mini", { full: true }); setMini(false); then?.(); };

const pinOf = (d) => (state.pins || []).find((p) => p.net === d.net.side && p.host === d.host);

function miniPage() {
  const nets = networks().filter((n) => !n.computer), todo = attention(), on = nets.filter((n) => n.state === "on");
  const look = todo.some((x) => x.bad) ? "error" : todo.length ? "wait" : on.length ? "on" : "off";
  const all = allDevices(), pins = (state.pins || []).map((p) => [p, all.find((d) => d.net.side === p.net && d.host === p.host)]);
  seek(pins.map(([, d]) => d).filter(Boolean));
  const modes = state.modes.slice(0, 6);
  return h("div", { className: "quick" },
    h("div", { className: "scroll", "data-scroll": "mini" },
      h("button", { className: "quiet row all", onclick: () => full(() => go("home")) }, dot(look), h("strong", { className: "grow cut" }, t(todo.length ? "h_attention" : on.length ? "h_good" : "h_off")), todo.length > 0 && h("span", { className: "count" }, String(todo.length))),
      nets.map((n) => h("div", { className: "line" }, dot(shown(n)),
        h("div", { className: "grow", style: "min-width:0" }, h("div", { className: "row called" }, h("button", { className: "link cut", title: n.name, onclick: () => full(() => showNetwork(n.id)) }, n.name), autoMark(n)),
          h("div", { className: "dim small cut" }, [n.kind !== n.name && n.kind, ofSystem(n) && t("nw_of_system").toLowerCase(), shown(n) === "on" ? (n.in || n.out) && `↓ ${speed(n.in || 0)} ↑ ${speed(n.out || 0)}` : stateText(n)].filter(Boolean).join(" · "))),
        netSwitch(n, "mini-"))),
      autoLegend(nets),
      !nets.length && primary(t("add_network"), () => full(addNetwork)),
      modes.length > 0 && [h("h2", {}, t("mi_modes")), h("div", { className: "modes" }, modes.map((m) => h("button", { className: "choice", "aria-pressed": String(modeActive(m)), onclick: () => applyMode(m) }, m.name)))],
      h("h2", {}, t("pn_title")),
      pins.length ? pins.map(([p, d]) => h("div", { className: "line" }, dot(d ? deviceStatus(d)[0] : "off"),
        h("button", { className: "link cut", title: p.host, disabled: !d, onclick: () => deviceMenu(d) }, d?.name || p.name),
        h("button", { className: "quiet small", title: t("copy_it", d?.dns || p.host), "aria-label": t("copy_it", d?.dns || p.host), onclick: () => copy(d?.dns || p.host) }, "⧉"),
        d && d.net.state === "on" && h("button", { className: "small", onclick: () => connectForm(d) }, t("connect"))))
        : h("p", { className: "dim small" }, t("pn_none"))),
    h("div", { className: "foot" }, primary(t("mi_full"), () => full()), h("button", { onclick: () => full(() => { go("check"); $("why-text")?.focus(); }) }, t("why_title"))));
}

// The small window goes away as soon as the user does something else.
addEventListener("focus", () => { miniHeld = true; });
addEventListener("blur", () => {
  if (mini()) setTimeout(() => { if (mini() && miniHeld && !document.hasFocus()) api("host/mini", {}).catch(() => {}); }, 150);
});
addEventListener("keydown", (e) => { if (e.key === "Escape" && mini() && !$("dialog").open) api("host/mini", {}).catch(() => {}); });
