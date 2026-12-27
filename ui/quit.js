"use strict";
/* The question before the end: what stops and what goes on. It has a dialog of
   its own, so that a form that is open below keeps what was typed. */

async function quitNow() {
  try { await api("quit", {}); } catch { /* it may close before it answers */ }
  closed = true;
  document.body.replaceChildren(h("p", { className: "empty", style: "grid-column:1/-1" }, t("s_closed")));
}

// quitEffects gets the state of this computer, whichever is on the screen.
function quitEffects(s, x) {
  const on = (list) => list.filter((v) => !["off", "expired"].includes(v.state));
  const names = (list) => list.map((v) => v.name).join(", ");
  const some = (key, list, show = names) => list.length > 0 && t(key, show(list));
  const count = (list) => list.length;
  const paused = s.routers.flatMap((r) => r.clients.filter((c) => c.paused && !(r.traits.timer && c.until)));
  return {
    stops: [
      some("q_nets", on(s.profiles)), some("q_bridges", on(s.bridges), count), some("q_ports", on(s.forwards), count),
      s.sites.some((v) => v.enabled) && s.settings.proxyEnabled && t("q_sites"),
      some("q_invites", on(s.invites), count), some("q_files", s.files.filter((f) => f.state === "going"), count),
      s.computers.share && s.computers.trusted.length > 0 && t("q_control"),
      some("q_schedule", s.routers.filter((r) => r.group.on)),
    ].filter(Boolean),
    harms: [some("q_programs", s.programs.filter((p) => p.steered)), some("q_paused", paused, count)].filter(Boolean),
    stays: [some("q_vpns", (x.vpn?.vpns || []).filter((v) => v.on)), x.lock?.on && t("q_lock")].filter(Boolean),
  };
}

// askQuit is also called by the window. Without an answer from the engine
// there is nothing to tell.
async function askQuit() {
  const d = $("quit");
  if (d.open || closed) return;
  let s, x;
  try {
    [s, x] = await Promise.all([ask("/api/state").then((r) => { if (!r.ok) throw new Error(r.status); return r.json(); }), api("host")]);
  } catch { return quitNow(); }
  if (d.open) return;
  const { stops, harms, stays } = quitEffects(s, x);
  const list = (key, items) => items.length > 0 && h("div", {}, h("h2", {}, t(key)), h("ul", {}, items.map((i) => h("li", {}, i))));
  const never = check("never", false, t("q_never"), t("q_never_h"));
  let hide = false, leaving = false;
  const form = h("form", {
    onsubmit: async (e) => {
      e.preventDefault();
      form.querySelector(".primary").disabled = leaving = true;
      if (never.querySelector("input").checked) {
        try {
          const r = await ask("/api/settings", { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ ...s.settings, quietQuit: true }) });
          if (!r.ok) throw new Error(r.status);
        } catch { /* it will ask again */ }
      }
      quitNow();
    },
  }, h("h1", {}, t("q_t")),
    x.service ? h("p", {}, t("q_service")) : [
      !stops.length && !harms.length && h("p", {}, t("q_none")),
      list("q_stops", stops),
      harms.map((i) => h("div", { className: "note warn" }, i)),
      list("q_stays", stays),
      stops.length > 0 && h("p", { className: "dim small" }, t("q_back")),
    ],
    never,
    h("div", { className: "actions" },
      x.window && x.tray && h("button", { type: "button", className: "left", onclick: () => { hide = true; d.close(); } }, t(x.os === "darwin" ? "q_hide_mac" : "q_hide")),
      h("button", { type: "button", id: "quit-no", onclick: () => d.close() }, t("cancel")),
      h("button", { className: "primary danger" }, t("q_quit"))));
  d.onclose = () => { if (x.window && !leaving) api("host/stay", { hide }).catch(() => {}); };
  d.replaceChildren(form);
  d.showModal();
  $("quit-no").focus();
}
