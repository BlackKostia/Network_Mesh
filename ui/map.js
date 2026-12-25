"use strict";
/* The map: networks above and below, this computer with its bridges between
   them, because every bridge really goes through this computer. */

const MAX_DEVICES = 7;

function mapPage() {
  // What has bridges comes first, because the first row is next to the hub.
  const used = state.bridges.flatMap((b) => [b.from, b.to]);
  const ours = [...new Set([...used.filter((id) => !isSystem(id)), ...state.profiles.map((p) => p.id)])];
  const system = [...new Set([...used.filter(isSystem), ...state.system.map((n) => n.id)])];
  if (!ours.length)
    return h("div", { className: "page" }, empty(t("no_networks"), t("no_networks_t"), primary(t("add_network"), () => networkForm())));
  return h("div", { className: "page", "data-scroll": "map" },
    h("div", { className: "head" }, h("div", { className: "grow" }, h("h1", {}, t("map")), h("p", { className: "dim" }, t("map_t")))),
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

function mapNetwork(id) {
  const p = netOf(id);
  const peers = [...p.peers].sort((a, b) => b.online - a.online || a.name.localeCompare(b.name));
  const sites = state.sites.filter((s) => s.profile === id && s.enabled);
  return h("div", { className: "place " + look(p.state), "data-node": id, role: "button", tabIndex: 0,
    onclick: () => { page = "networks"; selected = id; query = ""; render(); }, onkeydown: pressed },
    h("div", { className: "row" }, dot(p.state), h("strong", { className: "grow cut", title: p.name }, p.name)),
    p.state !== "on" ? h("div", {}, pill(p.state, "st_")) : [
      h("ul", {}, peers.slice(0, MAX_DEVICES).map((d) => h("li", { className: "cut" + (d.online ? "" : " dim") },
        dot(d.online ? "on" : "off"), d.name))),
      peers.length > MAX_DEVICES && h("div", { className: "dim small" }, t("map_more", peers.length - MAX_DEVICES)),
      !peers.length && h("div", { className: "dim small" }, t("no_devices")),
    ],
    sites.length > 0 && h("div", { className: "dim small" }, t("sites") + ": " + sites.map((s) => s.name || s.host).join(", ")));
}

function mapSystem(id) {
  const s = sideOf(id);
  return h("div", { className: "place sys " + look(s.state) + (s.state === "on" ? "" : " gone"), "data-node": id },
    h("div", { className: "row" }, dot(s.state, "sys"), h("strong", { className: "grow cut" }, id === ANY ? t("map_any") : s.name)),
    s.ips.length > 0 && h("div", { className: "mono dim cut" }, s.ips[0]),
    s.state !== "on" && h("div", { className: "dim small" }, t("map_gone")));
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
  for (const b of state.bridges) for (const id of [b.from, b.to]) total[id] = (total[id] || 0) + 1;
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
    [[b.from, false], [b.to, true]].forEach(([id, out]) => {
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
  for (const p of state.profiles) {
    const r = node(p.id);
    if (r && !total[p.id]) {
      const x = r.x + r.w / 2;
      line(x, r.y + r.h, Math.min(Math.max(x, hub.x + 16), hub.x + hub.w - 16), hub.y, p.state === "on" ? "plain" : "off");
    }
  }
  map.append(root);
}
addEventListener("resize", drawMap);
