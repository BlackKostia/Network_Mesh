"use strict";
/* No internet without a VPN */

let locking = false;
const canLock = (x) => /^(WireGuard|OpenVPN)$/.test(x.kind) && !x.fixed && /^(nm|wg|ovpn|ovp):/.test(x.id);
const lockVPNs = () => (host.vpn?.vpns || []).filter(canLock);
const lockName = (id) => vpnOf(id)?.name || t("k_gone");
// The chosen ones that are on.
const lockOn = () => host.lock.vpns.filter((id) => vpnOf(id)?.on);
const lockState = () => {
  const k = host.lock;
  if (!k?.on) return "off";
  if (k.error) return "error";
  if (k.open * 1000 > Date.now()) return "open";
  if (!lockOn().length) return "down";
  if (!lockOn().some((id) => k.whole.includes(id))) return "part";
  return k.noNames ? "names" : "on";
};

async function setLock(vpns) {
  locking = true;
  render();
  try { await api("host/lock", { vpns }); } finally { locking = false; await refresh(true); }
}
async function freeInternet(on) {
  locking = true;
  render();
  try { await api("host/lockfree", { enabled: on }); } catch (e) { toast(e.message); }
  locking = false;
  await refresh(true);
}

// lockDialog asks which VPNs may lead outside.
function lockDialog() {
  const l = lockVPNs();
  const boxes = l.map((x) => check(x.id, host.lock.whole.includes(x.id), x.name, x.kind + (x.on && !host.lock.whole.includes(x.id) ? ". " + t("k_part_one") : "")));
  const f = dialog(t("k_t"), [h("p", {}, t("k_ask")), boxes, h("div", { className: "note" }, t("k_ask_h")), h("p", { className: "small dim" }, t("k_rescue"))], async (d) => {
    const chosen = l.filter((x) => d.has(x.id)).map((x) => x.id);
    if (!chosen.length) throw new Error(t("k_none"));
    await setLock(chosen);
  });
  f.querySelector(".actions .primary").textContent = t("k_on");
}

function lockSection() {
  const k = host.lock, s = lockState();
  const sw = toggle("lock", k.on, (on) => {
    if (!on) return setLock([]).catch((e) => toast(e.message));
    refresh(true); // the switch goes back until it is done
    if (!lockVPNs().length) return toast(t("k_no_vpn"));
    lockDialog();
  }, t("k_t"));
  sw.disabled = locking;
  const change = (id, on) => {
    const next = on ? [...k.vpns, id] : k.vpns.filter((x) => x !== id);
    if (!next.length) { toast(t("k_last")); return refresh(true); }
    setLock(next).catch((e) => toast(e.message));
  };
  const all = [...lockVPNs(), ...k.vpns.filter((id) => !lockVPNs().some((x) => x.id === id)).map((id) => ({ id, name: t("k_gone"), kind: "" }))];
  const again = () => setLock(k.vpns).catch((e) => toast(e.message));
  const names = (ids) => ids.map(lockName).join(", ");
  const free = h("button", { disabled: locking, onclick: () => freeInternet(true) }, t("k_free"));
  return way(t("k_t"), { on: "on", off: "off", open: "wait" }[s] || "error", [about("lock"), sw], t("k_about"),
    s === "off" && h("p", { className: "small dim" }, t("k_password")),
    s === "error" && h("div", { className: "note bad" }, t(k.error === "stopped" ? "k_stopped" : k.error === "damaged" ? "k_damaged" : "k_error", k.error),
      k.vpns.length > 0 && h("div", { className: "row" }, h("button", { disabled: locking, onclick: again }, t("k_again")))),
    k.changed?.length > 0 && h("div", { className: "note warn" }, t("k_changed", names(k.changed)),
      h("div", { className: "row" }, h("button", { disabled: locking, onclick: again }, t("k_agree")))),
    s === "open" && h("div", { className: "note warn" }, t("k_open", new Date(k.open * 1000).toLocaleTimeString(region(), { hour: "2-digit", minute: "2-digit" })),
      h("div", { className: "row" }, h("button", { disabled: locking, onclick: () => freeInternet(false) }, t("k_close")))),
    s === "down" && h("div", { className: "note bad" }, t("k_down", names(k.vpns)),
      h("div", { className: "row wrap" }, vpnOf(k.vpns[0]) && primary(t("k_connect"), () => vpnAct(k.vpns[0], "host/vpn", { id: k.vpns[0], enabled: true }), vpnBusy.has(k.vpns[0])), free)),
    s === "part" && h("div", { className: "note bad" }, t("k_part", names(lockOn())), h("div", { className: "row" }, free)),
    s === "names" && h("div", { className: "note bad" }, t("k_names", names(lockOn()))),
    k.on && [h("h3", {}, t("k_allowed")),
      all.map((x) => {
        const c = check("lock-" + x.id, k.vpns.includes(x.id), x.name, x.kind), i = c.querySelector("input");
        i.disabled = locking;
        i.onchange = () => change(x.id, i.checked);
        return c;
      }),
      h("p", { className: "small dim" }, t("k_home")), h("p", { className: "small dim" }, t("k_rescue"))]);
}
