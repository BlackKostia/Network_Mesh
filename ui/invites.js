"use strict";
/* Invitations: a link that opens one service for a while */

const PUBLIC = "public:";
const viaName = (via) => via.startsWith(PUBLIC) ? t("n_public") : isSystem(via) ? vpnOf(via)?.name || sideOf(via).name : sideOf(via).name;
const inviteTarget = (v) => (v.kind === "web" ? (v.tls ? "https://" : "http://") : "") + (v.host.includes(":") ? `[${v.host}]` : v.host)
  + (v.kind === "web" && v.port === (v.tls ? 443 : 80) ? "" : ":" + v.port) + (v.path && v.path !== "/" ? v.path : "");
const inviteName = (v) => v.name || inviteTarget(v);
const over = (v) => v.state === "expired";

function invitesView() {
  if (!state.invites.length)
    return empty(t("n_none"), t("n_none_t"), h("div", { className: "row middle" }, inviteButton(), h("button", { onclick: () => go("help", () => { helpTopic = "invites"; }) }, t("h_how"))));
  return h("div", { className: "list" }, [...state.invites].sort((a, b) => over(a) - over(b) || a.expires.localeCompare(b.expires)).map(inviteItem));
}

const inviteButton = () => primary(t("n_add"), () => inviteForm());

function inviteItem(v) {
  return h("div", { className: "item" + (over(v) ? " off" : "") },
    h("div", { className: "row wrap" },
      h("div", { className: "path" }, h("strong", {}, inviteName(v)), h("span", { className: "arrow" }, "→"), netName(v.net), v.name && h("span", { className: "mono" }, inviteTarget(v))),
      h("div", { className: "acts" }, over(v) ? h("span", { className: "pill" }, t("n_over")) : pill(v.state, "l_"),
        over(v) ? h("button", { onclick: () => inviteForm(v) }, t("n_again")) : h("button", { onclick: () => shareInvite(v.id) }, t("n_share")),
        h("button", { className: "quiet", onclick: () => endInvite(v) }, t(over(v) ? "remove" : "n_end")))),
    h("div", { className: "meta small dim" },
      h("span", {}, t(over(v) ? "n_ended" : "b_until", when(v.expires))),
      h("span", {}, t("n_for", viaName(v.via))),
      v.once && h("span", {}, t(v.guests?.length ? "n_used" : "n_once_short")),
      !v.once && v.kind === "tcp" && v.guests?.length > 0 && h("span", {}, t("n_guests", v.guests.length)),
      usage(v),
      v.total > 0 && h("button", { className: "quiet small", onclick: () => showBridgeLog({ ...v, name: inviteName(v) }) }, t("logs"))));
}

const endInvite = (v) => over(v) ? act("invite/remove", { id: v.id })
  : confirmBox(t("n_end_t", inviteName(v)), t("n_end"), () => api("invite/remove", { id: v.id }));

// parseService reads what people have at hand: an address from the browser, or
// just a device and a port.
function parseService(s, kind) {
  s = s.trim();
  const web = /^https?:\/\//i.test(s);
  let u;
  try { u = new URL(web ? s : "http://" + s); } catch { throw new Error(t("n_bad_address")); }
  const tls = /^https:/i.test(s), host = u.hostname.replace(/^\[|\]$/g, "");
  // URL leaves out the usual port, so look at the text again.
  const typed = +(s.replace(/^https?:\/\//i, "").split(/[/?#]/)[0].match(/:(\d+)$/)?.[1] || 0);
  if (!host || kind === "tcp" && (web || !typed)) throw new Error(t("n_bad_address_tcp"));
  return { host, tls, port: typed || (tls ? 443 : 80), path: kind === "web" ? u.pathname + u.search + u.hash : "" };
}

function inviteForm(b) {
  const online = state.profiles.find((p) => p.state === "on")?.id ?? state.profiles[0]?.id;
  const v = { kind: "web", net: online ?? ANY, via: online ?? state.system[0]?.id, once: false, ...b };
  if (b?.host) v.address = inviteTarget(v);
  const rest = h("div", { style: "display:grid;gap:14px" });
  const draw = () => {
    const f = rest.closest("form"), active = document.activeElement?.name;
    if (f) for (const [k, x] of new FormData(f)) if (k !== "once") v[k] = x;
    const web = v.kind === "web";
    if (!web && v.via.startsWith(PUBLIC)) v.via = v.via.slice(PUBLIC.length);
    const option = (id, label) => h("option", { value: id, selected: id === v.via }, label);
    const funnel = web ? state.profiles.filter((p) => !p.controlURL) : [];
    rest.replaceChildren(
      field(t("n_net"), sideSelect("net", v.net, true, draw)),
      field(t(web ? "n_address" : "n_address_tcp"), text("address", v.address, { required: true, className: "mono", placeholder: v.net === ANY ? (web ? "http://localhost:3000" : "localhost:22") : web ? "http://nas:5000" : "nas:22" }), t(web ? "n_address_h" : "n_address_tcp_h")),
      field(t("n_via"), h("select", { name: "via", onchange: draw },
        state.profiles.length > 0 && h("optgroup", { label: t("n_via_ours") }, state.profiles.map((p) => option(p.id, p.name))),
        state.system.length > 0 && h("optgroup", { label: t("n_via_system") }, state.system.map((n) => option(n.id, sideOf(n.id).name + (n.ips[0] ? " · " + n.ips[0] : "")))),
        funnel.length > 0 && h("optgroup", { label: t("n_via_public") }, funnel.map((p) => option(PUBLIC + p.id, t("n_through", p.name))))),
      h("span", { className: "small " + (v.via.startsWith(PUBLIC) ? "warntext" : "dim") }, t(v.via.startsWith(PUBLIC) ? "n_public_h" : isSystem(v.via) ? "n_system_h" : "n_ours_h"))),
      targets("invite-targets", v.net));
    rest.querySelector("[name=address]").setAttribute("list", "invite-targets");
    if (active) rest.querySelector(`[name=${active}]`)?.focus();
  };
  draw();
  dialog(t("n_add"), [
    h("p", { className: "dim small" }, t("n_form_t")),
    field(t("n_kind"), select("kind", v.kind, [["web", t("n_web")], ["tcp", t("n_tcp")]], draw)), rest,
    field(t("n_long"), select("hours", "24", LIMITS.map((n) => [String(n), limitName(n)])), t("n_long_h")),
    check("once", v.once, t("n_once"), t("n_once_h")),
    field(t("n_name"), text("name", b?.name, { placeholder: t("n_name_p") })),
  ], async (f) => {
    const { id } = await api("invite/save", {
      name: f.get("name"), kind: f.get("kind"), net: f.get("net"), via: f.get("via"), once: f.has("once"),
      ...parseService(f.get("address"), f.get("kind")), expires: ends(f.get("hours")),
    });
    if (b?.id) await api("invite/remove", { id: b.id }).catch(() => {});
    go("bridges", () => { bridgeView = "invites"; });
    await refresh(true);
    shareInvite(id);
  }).querySelector(".actions .primary").textContent = t("n_create");
}

const LIMITS = [1, 8, 24, 72, 168, 720];
const limitName = (n) => n < 24 ? t("b_hours", n) : t("n_days", n / 24);
const ends = (hours) => new Date(Date.now() + hours * 3600e3).toISOString();

// shareInvite shows the link and its picture. The way for guests may need a few
// seconds to open.
function shareInvite(id) {
  const box = h("div", { className: "share" });
  let shown = "";
  const draw = async () => {
    const v = state.invites.find((x) => x.id === id);
    if (!v || over(v)) return $("dialog").close();
    const now = v.state === "on" && v.url ? v.url + v.expires : v.state + v.errCode;
    if (now === shown) return;
    shown = now;
    if (v.state !== "on" || !v.url)
      return box.replaceChildren(h("p", { className: v.state === "error" ? "err" : "dim" }, v.state === "error" ? (v.errCode ? t("e_" + v.errCode, v.error) : v.error) : t("n_wait", viaName(v.via))));
    const img = h("img", { width: 240, height: 240, alt: t("n_qr") });
    api("invite/qr", { id }).then((r) => { img.src = r.image; }, () => img.remove());
    const words = t("n_message", inviteName(v), v.url, new Date(v.expires).toLocaleString(state.settings.language, { dateStyle: "medium", timeStyle: "short" }));
    box.replaceChildren(img, h("div", { className: "copy" }, h("code", { className: "mono" }, v.url), h("button", { type: "button", onclick: () => copy(v.url) }, t("copy"))),
      h("div", { className: "row middle" }, h("button", { type: "button", onclick: () => copy(words) }, t("n_copy_message")),
        h("select", { "aria-label": t("n_long"), onchange: async (e) => { await act("invite/save", { ...v, expires: ends(e.target.value) }, t("s_saved")); draw(); } },
          h("option", { value: "", selected: true, disabled: true }, t("n_more_time", when(v.expires))), LIMITS.map((n) => h("option", { value: n }, t("n_from_now", limitName(n)))))),
      h("p", { className: "dim small" }, t(v.via.startsWith(PUBLIC) ? "n_who_public" : isSystem(v.via) ? "n_who_system" : "n_who_ours", viaName(v.via)), " ", t(v.kind === "tcp" ? "n_press" : v.once ? "n_first" : "n_anybody")));
  };
  dialog(t("n_ready"), [box], null);
  draw();
  const timer = setInterval(() => box.isConnected && $("dialog").open ? draw() : clearInterval(timer), 700);
}
