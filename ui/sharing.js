"use strict";
/* A VPN of this computer for other devices at home */

let sharingBusy = false;
const canShare = () => !far && !!host.home;
const sharedVPN = () => vpnOf(host.home.vpn)?.name || t("hv_gone");
// Only a VPN that brings the whole internet is of use to a television.
const leadsOut = (x) => x.on && (x.only || (host.lock?.whole || []).includes(x.id));
const lockedOut = (x) => host.lock?.on && !host.lock.vpns.includes(x.id);
const shareVPNs = () => (host.vpn?.vpns || []).filter((x) => x.on || x.id === host.home.vpn);
const sharingState = () => !canShare() || !host.home.on ? "off" : host.home.status === "works" && host.home.moved ? "moved" : host.home.status;

async function setSharing(id) {
  sharingBusy = true;
  render();
  try { await api("host/home", { id }); } finally { sharingBusy = false; await refresh(true); }
}
const stopSharing = () => confirmBox(t("hv_off_t"), t("hv_off"), () => setSharing(""));
async function freeDevices(on) {
  sharingBusy = true;
  render();
  try { await api("host/homefree", { enabled: on }); } catch (e) { toast(e.message); }
  sharingBusy = false;
  await refresh(true);
}

// chain draws the way from a device to the internet.
const shareChain = (cut) => h("div", { className: "toweb" + (cut ? " cut" : ""), role: "img", "aria-label": t(cut ? "hv_chain_cut" : "hv_chain") },
  h("span", {}, icon("k_tv"), t("hv_device")), h("i"), h("span", {}, icon("k_computer"), t("hv_computer")), h("i", { className: "vpn" }), h("span", {}, icon("globe"), t("hv_internet")));

function shareDevice(d) {
  const near = (state.nearby || []).find((x) => x.ip === d.ip);
  return { ...d, name: near && (near.name || near.model || nearName(near)) || t("hv_unnamed"), kind: near?.kind || "device" };
}

const sharePill = (d, s) => s === "works" || s === "moved" ? d.works ? h("span", { className: "pill ok" }, t("hv_through")) : h("span", { className: "pill warn" }, t("hv_trying"))
  : s === "open" ? h("span", { className: "pill warn" }, t("hv_direct")) : h("span", { className: "pill bad" }, t("hv_closed"));

function sharingView() {
  const x = host.home, s = sharingState(), name = x.on && sharedVPN();
  if (s === "off") return h("div", { className: "hero" }, h("h2", {}, t("hv_hero")), h("p", { className: "dim" }, t("hv_hero_t")), shareChain(),
    h("div", { className: "row" }, primary(t("hv_start"), () => shareVPNForm(), sharingBusy)));
  const devices = x.devices.map(shareDevice), look = { works: "on", moved: "wait", open: "wait", away: "off" }[s] || "error";
  const again = (label) => h("button", { disabled: sharingBusy, onclick: () => setSharing(x.vpn).catch((e) => toast(e.message)) }, t(label));
  return [
    h("div", { className: "sum " + look }, dot(look),
      h("div", { className: "grow" }, h("strong", {}, t({ works: "hv_works", moved: "hv_works", down: "hv_down", open: "hv_open", away: "hv_away" }[s] || "hv_failed", name)),
        h("div", { className: "dim small" }, t("hv_way"))),
      h("button", { disabled: sharingBusy, onclick: () => shareVPNForm() }, t("edit")),
      h("button", { className: "danger", disabled: sharingBusy, onclick: stopSharing }, t("hv_off"))),
    s === "down" && h("div", { className: "note bad" }, t("hv_down_t"), h("div", { className: "row" },
      vpnOf(x.vpn) && primary(t("k_connect"), () => vpnAct(x.vpn, "host/vpn", { id: x.vpn, enabled: true }), vpnBusy.has(x.vpn)),
      h("button", { disabled: sharingBusy, onclick: () => freeDevices(true) }, t("hv_free")))),
    s === "open" && h("div", { className: "note warn" }, t("hv_open_t", new Date(x.open * 1000).toLocaleTimeString(state.settings.language, { hour: "2-digit", minute: "2-digit" })),
      h("div", { className: "row" }, h("button", { disabled: sharingBusy, onclick: () => freeDevices(false) }, t("k_close")))),
    s === "away" && h("div", { className: "note" }, t("hv_away_t"), h("div", { className: "row" }, again("hv_here"))),
    s === "moved" && h("div", { className: "note warn" }, t("hv_moved", x.was, x.numbers.gateway), h("div", { className: "row" }, again("hv_moved_ok"))),
    s === "greedy" && h("div", { className: "note bad" }, t("hv_greedy", name), h("div", { className: "row" }, again("hv_fix"))),
    (s === "stopped" || s === "failed") && h("div", { className: "note bad" }, t(s === "stopped" ? "hv_stopped" : "hv_failed_t", x.error), h("div", { className: "row" }, again("k_again"))),
    host.lock?.on && !host.lock.vpns.includes(x.vpn) && h("div", { className: "note bad" }, t("hv_locked", name), h("div", { className: "row" }, h("button", { onclick: () => go("access") }, t("t_show")))),
    shareChain(["down", "greedy", "stopped", "failed"].includes(s)),
    x.numbers?.v6 && h("div", { className: "note warn" }, t("hv_v6")),
    h("h2", {}, t("hv_who")),
    devices.length ? h("table", { className: "devices shared" },
      h("thead", {}, h("tr", {}, h("th", {}, t("device")), h("th", {}, t("address")), h("th", {}, t("hv_internet")))),
      h("tbody", {}, devices.map((d) => h("tr", {},
        h("td", {}, h("div", { className: "kinded" }, h("span", { className: "what" }, icon("k_" + d.kind)), h("strong", {}, d.name))),
        h("td", { className: "mono" }, d.ip), h("td", {}, sharePill(d, s))))))
      : h("p", { className: "dim" }, t("hv_nobody")),
    x.numbers && s !== "away" && h("p", {}, h("button", { className: "link", onclick: () => numbersForm() }, t("hv_more"))),
  ];
}

// shareVPNForm is the first step: which VPN.
function shareVPNForm() {
  const l = shareVPNs();
  const why = (x) => !x.on ? t("hv_is_off") : lockedOut(x) ? t("hv_is_locked") : !leadsOut(x) ? t("k_part_one") : "";
  let chosen = (l.find((x) => x.id === host.home.vpn && !why(x)) || l.find((x) => !why(x)))?.id;
  const list = h("div", { className: "vpnlist", role: "radiogroup", "aria-label": t("hv_which") }, l.map((x) => {
    const no = why(x);
    return h("label", { className: "vpnpick" + (no ? " no" : "") },
      h("input", { type: "radio", name: "vpn", value: x.id, checked: x.id === chosen, disabled: !!no, onchange: () => { chosen = x.id; } }),
      h("span", {}, h("strong", {}, x.name), h("span", { className: "dim small" }, x.kind + ". " + (no || t("hv_leads")))));
  }));
  if (!chosen) {
    dialog(t("hv_which"), [l.length > 0 && list, h("div", { className: "note warn" }, t("hv_none")),
      h("div", { className: "row" }, h("button", { type: "button", onclick: () => { $("dialog").close(); go("networks"); } }, t("hv_networks")))]);
    return;
  }
  const f = dialog(t("hv_which"), [list, h("p", { className: "dim small" }, t("hv_password")),
    host.os === "windows" && l.some((x) => x.kind === "WireGuard") && h("p", { className: "dim small" }, t("hv_wg"))], async () => {
    if (!host.home.on || host.home.vpn !== chosen || host.home.status !== "works") await setSharing(chosen);
    if (host.home.on) await numbersForm();
  });
  f.querySelector(".actions .primary").textContent = t("hv_next");
}

const SHARE_KINDS = ["tv", "ps", "xbox", "phone", "other"];
let shareKind = "tv", shareLive = null; // what the open dialog shows while it waits

// numbersForm says what to type into a device.
async function numbersForm() {
  const known = host.home.devices.map((d) => d.ip);
  const n = await api("host/homelook", {});
  const bits = n.mask.split(".").reduce((s, x) => s + (+x).toString(2).replaceAll("0", "").length, 0);
  const how = h("p", {}), kinds = h("div", { className: "choices", role: "group", "aria-label": t("hv_kind") });
  const draw = () => {
    how.textContent = t("hv_how_" + shareKind);
    kinds.replaceChildren(...SHARE_KINDS.map((k) => h("button", { type: "button", className: "choice", "aria-pressed": String(k === shareKind), onclick: () => { shareKind = k; draw(); } }, t("hv_k_" + k))));
  };
  draw();
  const row = (label, value) => [h("span", { className: "dim" }, label), h("code", {}, value), h("button", { type: "button", onclick: () => copy(value) }, t("copy"))];
  const live = h("div", { role: "status" });
  const f = dialog(t("hv_type"), [kinds, how, h("h2", {}, t("hv_numbers")),
    h("div", { className: "typein" }, n.ip && row(t("hv_ip"), n.ip), row(t("hv_mask"), n.mask), row(t("hv_gateway"), n.gateway), row("DNS", n.dns)),
    h("p", { className: "dim small" }, t("hv_numbers_t", bits)),
    n.v6 && h("div", { className: "note warn" }, t("hv_v6")),
    h("p", { className: "dim small" }, t("hv_awake")), live]);
  $("dialog").classList.add("medium");
  f.querySelector(".actions .primary").textContent = t("hv_done");
  shareLive = () => {
    if (!f.isConnected || !$("dialog").open) { shareLive = null; return; }
    const seen = (host.home?.devices || []).filter((d) => !known.includes(d.ip)).map(shareDevice), good = seen.filter((d) => d.works);
    live.replaceChildren(good.length ? h("div", { className: "note good" }, h("strong", {}, t("hv_joined", good.map((d) => `${d.name} (${d.ip})`).join(", "))), " ", t("hv_joined_t", sharedVPN()))
      : seen.length ? h("div", { className: "note warn" }, t("hv_half", seen[0].ip)) : h("div", { className: "note" }, status("wait", t("hv_waiting"))));
  };
  shareLive();
}
