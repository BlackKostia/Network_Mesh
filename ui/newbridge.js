"use strict";
/* A new bridge asks three questions, in the order of thinking: which device,
   what on it, for whom. The form with all fields is bridgeForm. */

const PURPOSES = [["web", 80], ["printer", 9100], ["rdp", 3389], ["all", 0], ["other", 0]];

// startBridge begins a new bridge with what is already known about it.
const startBridge = (known) => expert() ? bridgeForm(known) : newBridge(known);

// firstPort takes the first port of a list such as "5000-5010, 27015". The
// others go into the field for more ports.
function firstPort(s) {
  const m = s.trim().match(/^(\d+)\s*(?:[-–—]\s*(\d+))?\s*[,;]?\s*(.*)$/);
  if (!m || +m[1] < 1 || +m[1] > 65535 || m[2] && +m[2] < +m[1]) throw new Error(t("e_bad_ports", s));
  const from = +m[1], to = +(m[2] || 0);
  return [from, [to > from && (to > from + 1 ? `${from + 1}-${to}` : `${to}`), m[3]].filter(Boolean).join(", ")];
}
const allPorts = (b) => b.more ? `${b.targetPort}, ${b.more}` : `${b.targetPort}`;

const inPorts = (list, p) => words(list).some((x) => { const [a, b = a] = x.split("-").map(Number); return p >= a && p <= b; });
// freePort is port, or the next one that no other bridge from there uses.
function freePort(from, proto, port, except) {
  const taken = (p) => state.bridges.some((b) => b.id !== except && b.kind === "port" && b.from === from && b.proto === proto && (b.listenPort === p || inPorts(b.more, p)));
  while (port && port < 65535 && taken(port)) port++;
  return port;
}

// limitField asks how long a bridge works; readLimit gives the answer.
function limitField(expires) {
  const near = new Date(Date.now() + 864e5), local = (d) => new Date(d - d.getTimezoneOffset() * 60000).toISOString().slice(0, 16);
  const day = h("input", { type: "datetime-local", name: "until", "aria-label": t("b_until_own"), value: local(expires ? new Date(expires) : near), min: local(new Date()), hidden: true });
  const list = [["", t("b_forever")], ...[1, 2, 8, 24].map((n) => [String(n), t("b_hours", n)]), ["own", t("b_until_own")]];
  if (expires) list.push(["keep", t("b_until", when(expires))]);
  const box = select("limit", expires ? "keep" : "", list, () => { day.hidden = box.value !== "own"; });
  return h("div", { className: "field" }, field(t("b_limit"), box, t("b_limit_h")), day);
}
function readLimit(f, expires) {
  const v = f.get("limit");
  if (!v) return undefined;
  if (v === "keep") return expires;
  const d = v === "own" ? new Date(f.get("until")) : new Date(Date.now() + v * 3600e3);
  if (!(d > new Date())) throw new Error(t("e_until"));
  return d.toISOString();
}

function newBridge(known) {
  const p = known || {};
  const things = allDevices().filter((d) => d.net.side && d.net.state === "on").map((d) => ({ group: d.net.name, name: d.name, host: d.host, side: d.net.side, kind: kindOf(d)[0] }));
  things.push({ group: t("sys_any"), name: t("sys_any"), host: "localhost", side: ANY });
  for (const n of networks()) if (n.side && n.state === "on")
    for (const r of new Set(n.p ? n.p.peers.flatMap((x) => x.routes) : n.subnets)) if (!r.includes(":")) things.push({ group: t("nb_whole"), name: `${r} · ${n.name}`, subnet: r, side: n.side });
  things.push({ group: t("nb_else"), name: t("nb_typed"), typed: true });
  const guess = (x) => x?.kind === "printer" || /принтер|print/i.test(x?.name || "") ? "printer" : "web";
  let at = p.subnets?.length ? things.findIndex((x) => x.subnet === p.subnets[0] && x.side === p.to) : p.targetHost ? things.findIndex((x) => x.host === p.targetHost && x.side === p.to) : -1;
  if (at < 0 && p.targetHost) at = things.length - 1;
  let what = at < 0 ? "" : guess(things[at]), typedNet = p.to || firstNet(), open = false, form;
  const v = { from: p.from && p.from !== ANY || p.subnets ? p.from : "", proto: "tcp", name: p.name || "", allow: [], targetHost: p.targetHost || "", ports: "", listenPort: "" };
  const limit = limitField(), body = h("div", { className: "asks" });
  const ask = (n, words, ...kids) => h("section", { className: "ask" }, h("div", { className: "row" }, h("span", { className: "num", "aria-hidden": "true" }, n), h("strong", {}, words)), h("div", { className: "answer" }, kids));
  const read = () => {
    if (!form) return;
    const d = new FormData(form);
    for (const k of ["proto", "name", "ports", "targetHost", "who"]) if (d.has(k)) v[k] = d.get(k);
    if (form.querySelector("[name=listenPort]")?.typed) v.listenPort = d.get("listenPort");
    if (d.get("who") === "some" && form.querySelector("[name=addresses]")) v.allow = [...d.getAll("device"), ...words(d.get("addresses"))];
  };
  // result is what would be saved, the same fields as in the full form.
  const result = (strict) => {
    const x = things[at] || {}, kind = x.subnet ? "subnet" : what === "all" ? "device" : "port";
    let port = PURPOSES.find(([k]) => k === what)?.[1] || 0, more = "";
    if (what === "other" && kind === "port") try { [port, more] = firstPort(v.ports); } catch (e) { if (strict) throw e; }
    if (kind !== "port") port = 0;
    // The numbers below 1024 often need the administrator.
    const listen = +v.listenPort || (more ? port : freePort(v.from, v.proto, port && port < 1024 ? port + 8000 : port));
    return { kind, from: v.from, to: x.typed ? typedNet : x.side, proto: kind === "port" ? v.proto : "tcp", listenPort: listen, targetHost: x.subnet ? "" : x.typed ? v.targetHost.trim() : x.host || "", targetPort: port, more,
      subnets: x.subnet ? [x.subnet] : [], name: v.name || (x.typed ? "" : x.name) || "" };
  };
  const draw = () => {
    read();
    const active = document.activeElement?.name, x = things[at], to = x?.typed ? typedNet : x?.side;
    let from = sideSelect("from", v.from, "from", (e) => { v.from = e.target.value; v.allow = []; draw(); }, t("nb_choose"));
    if (v.from && v.from !== ANY && to && netFor(v.from) && isNet(netFor(v.from), to)) { v.from = ""; from = sideSelect("from", "", "from", (e) => { v.from = e.target.value; draw(); }, t("nb_choose")); }
    const groups = new Map();
    things.forEach((d, i) => groups.set(d.group, [...groups.get(d.group) || [], [d, i]]));
    const r = result(), ready = x && v.from && (what || x.subnet);
    body.replaceChildren(...[
      ask(1, t("nb_what"), h("select", { name: "thing", "aria-label": t("nb_what"), onchange: (e) => { read(); at = +e.target.value; what = guess(things[at]); v.listenPort = ""; draw(); } },
        h("option", { value: -1, selected: at < 0, disabled: true }, t("nb_choose")), [...groups].map(([name, l]) => h("optgroup", { label: name }, l.map(([d, i]) => h("option", { value: i, selected: i === at }, d.name))))),
        x?.typed && h("div", { className: "two" }, field(t("b_target"), text("targetHost", v.targetHost, { required: true, placeholder: "192.168.1.20", onchange: draw })),
          field(t("nb_where"), sideSelect("where", typedNet, "to", (e) => { typedNet = e.target.value; draw(); })))),
      !x?.subnet && ask(2, t("nb_which"), h("div", { className: "choices", role: "group", "aria-label": t("nb_which") }, PURPOSES.map(([k]) => h("button", { type: "button", className: "choice", "aria-pressed": String(k === what), onclick: () => { read(); what = k; v.listenPort = ""; draw(); } }, t("nb_" + k)))),
        what === "other" && field(t("nb_ports"), text("ports", v.ports, { required: true, placeholder: "8080", inputMode: "numeric", onchange: draw }), t("nb_ports_h"))),
      ask(x?.subnet ? 2 : 3, t("nb_who"), from),
      ready && h("div", { className: "note good" }, h("strong", {}, t(v.from === ANY ? "nb_sum_any" : "nb_sum", netFor(v.from)?.name || "", x.subnet || (x.typed ? v.targetHost || "…" : x.name))),
        h("p", { className: "small" }, !x.subnet && what !== "all" && t("nb_rest") + " ", t("nb_works"))),
      ready && (v.from === ANY || x.side === ANY && what === "all") && h("div", { className: "note warn" },
        v.from === ANY && h("p", { className: "small" }, t("nb_warn_from")), x.side === ANY && what === "all" && h("p", { className: "small" }, t("nb_warn_all"))),
      h("details", { open, ontoggle: (e) => { open = e.target.open; } }, h("summary", {}, t("nb_more")), h("div", {},
        limit, v.from && allowField(v, draw),
        r.kind === "port" && h("div", { className: "two" },
          field(t("b_listen"), h("input", { type: "number", name: "listenPort", value: r.listenPort || "", min: 1, max: 65535, oninput: (e) => { e.target.typed = true; } })),
          field(t("b_proto"), select("proto", v.proto, [["tcp", "TCP"], ["udp", "UDP"]]))),
        field(t("b_name"), text("name", v.name, { placeholder: r.name })),
        h("button", { type: "button", className: "all-fields", onclick: full }, t("nb_full")))),
    ].filter(Boolean));
    const typed = body.querySelector("[name=listenPort]");
    if (typed && v.listenPort) typed.typed = true;
    if (active) body.querySelector(`[name=${active}]`)?.focus();
  };
  // full takes along whatever was chosen, above all what makes the bridge narrower.
  function full() {
    read();
    try { bridgeForm({ ...result(), allow: v.allow, who: v.who, expires: readLimit(new FormData(form)) }); } catch (e) { toast(e.message); }
  }
  draw();
  form = dialog(t("b_title_new"), [body], async (f) => {
    read();
    if (!things[at] || !what && !things[at].subnet || !v.from) throw new Error(t("nb_answer"));
    await saveBridge({ id: "", ...result(true), allow: chosen(f), expires: readLimit(f), enabled: true });
    go("bridges", () => { bridgeView = "list"; });
  });
  form.querySelector(".actions .primary").textContent = t("add_bridge");
}
