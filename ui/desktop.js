"use strict";
// Whether other devices can open the Windows desktop of this computer, and the
// button that sets it up.

let desk = null, deskAsked = 0; // the answer of the system or an error, and when it was asked

async function lookDesktop() {
  deskAsked = Date.now();
  const was = JSON.stringify(desk);
  try { desk = await api("host/desktop", {}); } catch (e) { desk = { error: e.message }; }
  if (JSON.stringify(desk) !== was && page === "settings") render();
}

const deskReady = () => desk.can && desk.on && desk.service && desk.firewall && desk.member;

// Networks that the program itself connects are not adapters of Windows, so the
// desktop needs a bridge from each of them.
const deskBridge = (net) => state.bridges.find((b) => b.kind === "port" && b.from === net && b.to === ANY && b.targetPort === desk.port && ["127.0.0.1", "localhost"].includes(b.targetHost));
function shareDesktop(net, on) {
  const b = deskBridge(net) || { id: "", name: t("rd_t"), kind: "port", from: net, to: ANY, proto: "tcp", listenPort: desk.port, targetHost: "127.0.0.1", targetPort: desk.port };
  return saveBridge({ ...b, expires: undefined, enabled: on });
}

function desktopSettings() {
  if (host.os !== "windows" || !host.window) return null;
  if (Date.now() - deskAsked > 30e3) lookDesktop(); // it can be changed in Windows too
  const line = (ok, text) => h("li", { className: ok ? "ok" : "fail" }, h("span", {}, ok ? "✓" : "!"), h("div", {}, text));
  const again = h("button", { id: "desk-look", onclick: lookDesktop }, t("rd_again"));
  const body = () => {
    if (!desk) return h("p", { className: "dim small" }, t("v_wait"));
    if (desk.error) return [h("div", { className: "note bad", style: "margin:0" }, desk.error), h("div", { className: "row" }, again)];
    if (!desk.can) return h("div", { className: "note warn", style: "margin:0" }, t("rd_home"));
    if (desk.managed && !desk.on) return h("div", { className: "note warn", style: "margin:0" }, t("rd_managed"));
    const ready = deskReady();
    return [
      h("ol", { className: "steps" },
        line(desk.on, t(desk.on ? "rd_on" : "rd_off")),
        desk.on && line(desk.service, t(desk.service ? "rd_srv" : "rd_srv_no")),
        line(desk.firewall, t(desk.firewall ? "rd_fw" : "rd_fw_no")),
        line(desk.member, t(desk.member ? "rd_user" : "rd_user_no", desk.user))),
      ready && [
        h("div", { className: "field" }, h("span", {}, t("rd_name")),
          h("div", { className: "copy" }, h("code", { className: "mono" }, desk.user), h("button", { onclick: () => copy(desk.user) }, t("copy"))),
          h("span", { className: "dim small" }, t("rd_name_h"))),
        state.profiles.length > 0 && h("div", { className: "field" }, h("span", {}, t("rd_nets")),
          state.profiles.map((p) => h("label", { className: "check" }, toggle("desk-" + p.id, !!deskBridge(p.id)?.enabled, async (on) => {
            try { await shareDesktop(p.id, on); } catch (e) { toast(e.message); }
            refresh(true);
          }, p.name), h("span", {}, p.name))),
          h("span", { className: "dim small" }, t("rd_nets_h"))),
      ],
      h("div", { className: "row" },
        !ready && h("button", { id: "desk-on", className: "primary", onclick: () => setDesktop(true) }, t("rd_set")),
        desk.on && !desk.managed && h("button", { id: "desk-off", onclick: () => setDesktop(false) }, t("rd_stop")),
        again),
      !ready && h("p", { className: "dim small" }, t("rd_self")),
    ];
  };
  return h("section", { id: "desktop" }, h("div", { className: "row" }, h("h2", {}, t("rd_t")), about("desktop")),
    h("p", { className: "dim" }, t("rd_h")), body());
}

// setDesktop tells what will change before anything does.
function setDesktop(on) {
  const does = on ? [!desk.on && "rd_do_on", "rd_do_nla", !desk.firewall && "rd_do_fw", !desk.member && "rd_do_user"].filter(Boolean) : ["rd_un_on", "rd_un_fw"];
  const nets = on ? [] : state.profiles.filter((p) => deskBridge(p.id)?.enabled);
  const f = dialog(t(on ? "rd_set_t" : "rd_stop_t"), [
    h("p", {}, t("rd_do")),
    h("ul", { className: "plain" }, does.map((k) => h("li", {}, t(k, desk.user))), nets.length > 0 && h("li", {}, t("rd_un_nets", nets.map((p) => p.name).join(", ")))),
    h("p", { className: "dim small" }, t(on ? "rd_do_h" : "rd_un_h")),
  ], async () => {
    try {
      await api("host/desktopset", { enabled: on });
      for (const p of nets) await shareDesktop(p.id, false);
    } finally { await lookDesktop(); }
    toast(t(on ? "rd_done" : "rd_stopped"));
  });
  f.querySelector(".actions .primary").textContent = t(on ? "rd_set" : "rd_stop");
}
