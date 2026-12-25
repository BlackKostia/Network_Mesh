"use strict";
/* The map: networks above and below, this computer with its bridges between
   them, because every bridge really goes through this computer. */

const MAX_DEVICES = 7;

// place is the ID of a card. A bridge may name an adapter of a VPN instead.
const place = (id) => netFor(id)?.id || id;

function mapView() {
  loadPeers();
  // What has bridges comes first, because the first row is next to the hub.
  const used = [...new Set(state.bridges.flatMap((b) => [b.from, b.to]).map(place))], all = networks();
  const known = [...used.map((id) => all.find((n) => n.id === id) || { ...sideOf(id), devs: [], computer: id.startsWith("if:") }), ...all.filter((n) => !used.includes(n.id))];
  const ours = known.filter((n) => !n.computer), system = known.filter((n) => n.computer);
  if (!ours.length) return h("p", { className: "dim" }, t("no_networks"));
  return h("div", {},
    h("div", { className: "map", id: "map" },
      h("div", { className: "tier" }, ours.map(mapNetwork)),
      h("div", { className: "hub", "data-node": "hub" },
        h("div", { className: "row" }, h("img", { src: "icon.png", width: 22, height: 22, alt: "" }), h("strong", {}, t("sys_any")),
          !state.bridges.length && h("span", { className: "dim small" }, t("no_bridges"))),
        state.bridges.length > 0 && h("div", { className: "chips" }, state.bridges.map((b) => h("button", {
          className: "chip " + bridgeLook(b), "data-bridge": b.id, title: `${bridgeTitle(b)}. ${t("ping")}`, onclick: () => checkOne("bridge", b),
        }, h("strong", { className: "cut" }, b.name || b.targetHost || b.subnets.join(", ")), h("span", { className: "small" }, t("l_" + b.state)))))),
      h("div", { className: "tier" }, system.map(mapSystem))),
    h("div", { className: "legend small dim" }, ["on", "wait", "error", "off"].map((k) => h("span", {}, h("i", { className: k }), t("map_" + k)))));
}

const bridgeLook = (b) => !b.enabled ? "off" : b.state === "on" ? "on" : b.state === "error" ? "error" : "wait";

function mapNetwork(n) {
  const list = devicesOf(n).sort((a, b) => b.online - a.online || a.name.localeCompare(b.name));
  const sites = state.sites.filter((s) => s.enabled && isNet(n, s.profile));
  return h("div", { className: "place " + look(shown(n)), "data-node": n.id, role: "button", tabIndex: 0, onclick: () => showNetwork(n.id), onkeydown: pressed },
    h("div", { className: "row" }, dot(shown(n)), h("strong", { className: "grow cut", title: n.name }, n.name), kindTag(n)),
    n.state !== "on" ? h("div", {}, h("span", { className: "pill" }, stateText(n))) : [
      h("ul", {}, list.slice(0, MAX_DEVICES).map((d) => h("li", { className: "cut" + (d.online ? "" : " dim") }, dot(deviceStatus(d)[0]), d.name))),
      list.length > MAX_DEVICES && h("div", { className: "dim small" }, t("map_more", list.length - MAX_DEVICES)),
      !list.length && h("div", { className: "dim small mono" }, n.subnets[0] || n.ips[0] || ""),
    ],
    sites.length > 0 && h("div", { className: "dim small" }, t("sites") + ": " + sites.map((s) => s.name || s.host).join(", ")));
}

function mapSystem(n) {
  return h("div", { className: "place sys " + look(n.state) + (n.state === "on" ? "" : " gone"), "data-node": n.id },
    h("div", { className: "row" }, dot(n.state), h("strong", { className: "grow cut" }, n.id === ANY ? t("map_any") : n.name), kindTag(n)),
    n.ips.length > 0 && h("div", { className: "mono dim cut" }, n.ips[0]),
    n.state !== "on" && h("div", { className: "dim small" }, t("map_gone")));
}

// drawMap connects what the page shows. It needs the finished layout.
function drawMap() {
  const map = $("map");
  if (!map) return;
  map.querySelector("svg")?.remove();
  const box = map.getBoundingClientRect();
  const svg = (tag, props) => {
    const e = document.createElementNS("http://www.w3.org/2000/svg", tag);
    for (const [k, v] of Object.entries(props)) e.setAttribute(k, v);
    return e;
  };
  const root = svg("svg", { width: box.width, height: box.height, "aria-hidden": "true" });
  const rect = (sel) => {
    const r = map.querySelector(sel)?.getBoundingClientRect();
    return r && { x: r.x - box.x, y: r.y - box.y, w: r.width, h: r.height };
  };
  const node = (id) => rect(`[data-node="${CSS.escape(id)}"]`);
  const ends = {}; // how many lines already end at a card, to spread them
  const total = {};
  for (const b of state.bridges) for (const id of [b.from, b.to].map(place)) total[id] = (total[id] || 0) + 1;
  const spot = (id, r) => {
    ends[id] = (ends[id] || 0) + 1;
    return r.x + r.w * ends[id] / ((total[id] || 1) + 1);
  };
  const line = (x1, y1, x2, y2, look, arrow) => {
    const mid = (y1 + y2) / 2;
    root.append(svg("path", { d: `M${x1} ${y1}C${x1} ${mid} ${x2} ${mid} ${x2} ${y2}`, class: look }));
    if (!arrow) return;
    const s = y2 > y1 ? -1 : 1;
    root.append(svg("path", { d: `M${x2 - 5} ${y2 + 8 * s}L${x2} ${y2}L${x2 + 5} ${y2 + 8 * s}`, class: look + " tip" }));
  };
  for (const b of state.bridges) {
    const chip = rect(`[data-bridge="${CSS.escape(b.id)}"]`);
    if (!chip) continue;
    [[place(b.from), false], [place(b.to), true]].forEach(([id, out]) => {
      const r = node(id);
      if (!r) return;
      const above = r.y < chip.y;
      const x = spot(id, r), y = above ? r.y + r.h : r.y;
      const cx = chip.x + chip.w * (out ? 0.7 : 0.3), cy = above ? chip.y : chip.y + chip.h;
      if (out) line(cx, cy, x, y, bridgeLook(b), true);
      else line(x, y, cx, cy, bridgeLook(b), true);
    });
  }
  const hub = node("hub");
  for (const p of networks().filter((n) => !n.computer)) {
    const r = node(p.id);
    if (r && !total[p.id]) {
      const x = r.x + r.w / 2;
      line(x, r.y + r.h, Math.min(Math.max(x, hub.x + 16), hub.x + hub.w - 16), hub.y, p.state === "on" ? "plain" : "off");
    }
  }
  map.append(root);
}
addEventListener("resize", drawMap);
