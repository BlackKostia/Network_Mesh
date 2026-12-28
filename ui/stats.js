"use strict";
/* Statistics: the traffic of networks and bridges over time. */

const PERIODS = ["live", "hour", "day", "month"];
let stats = null, statsPeriod = "live", statsRow = "", statsTable = false;
let hover = null; // the time under the pointer, kept while the page is redrawn
const delays = {}; // "<network> <ip>" -> { text, at }

// adapterNames tells the program which VPN an adapter belongs to.
const adapterNames = () => Object.fromEntries((host.vpn?.vpns || []).flatMap((v) => (v.devs || []).map((d) => [d, v.name])));
const loadStats = async () => {
  const from = far, got = await api("stats", { period: statsPeriod, id: statsRow, names: adapterNames() });
  if (from === far) stats = got; // the window may show another computer by now
};

const speed = (n) => t("x_speed", bytes(Math.round(n)));
const isTunnel = (r) => r.kind === "vpn" || /^if:(tailscale|zt|wg|tun|tap|ppp)/i.test("if:" + r.id.slice(2));

// statsGroups puts the rows in the order of the program's other pages. A row
// without data says why it has none.
function statsGroups() {
  const rows = new Map(stats.rows.map((r) => [r.id, r]));
  const none = (id) => ({ id, up: false, in: 0, out: 0, sumIn: 0, sumOut: 0, points: [] });
  const take = (id, more) => {
    const r = rows.get(id) || none(id);
    rows.delete(id);
    return { ...r, ...more };
  };
  const nets = [], own = [];
  for (const n of networks()) {
    const more = { title: n.name, state: n.state, kind: n.kind !== n.name && n.kind };
    if (n.p) nets.push(take("n:" + n.id, more));
    else if (n.devs.length) for (const d of n.devs) (n.computer ? own : nets).push(take("i:" + d.slice(3), more));
    else if (n.state === "on") nets.push({ ...none("v:" + n.id), ...more, unknown: true });
  }
  const links = [
    ...state.bridges.map((b) => take("b:" + b.id, { title: bridgeTitle(b), state: b.state, bridge: b })),
    ...state.forwards.map((f) => take("f:" + f.id, { title: TITLES.forward(f), state: f.state, kind: t("ports") })),
  ].filter((r) => r.state !== "off" || r.sumIn + r.sumOut > 0);
  // Adapters that are gone, but had traffic in this time.
  for (const r of rows.values()) {
    if (!r.id.startsWith("i:") || !(r.up || r.sumIn + r.sumOut > 0)) continue;
    const dev = r.id.slice(2), named = r.name && r.name !== dev;
    (isTunnel(r) ? nets : own).push({ ...r, title: named ? r.name : sideOf("if:" + dev).name, kind: named ? sysKind(dev) || dev : "", state: r.up ? "on" : "off" });
  }
  nets.sort((a, b) => a.title.localeCompare(b.title));
  return [["networks", nets], ["x_links", links], ["nw_computer", own]].filter(([, l]) => l.length);
}

const inOut = (a, b) => [h("span", { title: t("x_in") }, "↓ " + a), h("span", { title: t("x_out") }, "↑ " + b)];

function statsPage() {
  if (!stats) return h("div", { className: "page" }, empty(t("stats"), t("x_wait")));
  const groups = statsGroups(), all = groups.flatMap(([, l]) => l);
  if (!all.length)
    return h("div", { className: "page" }, empty(t("x_empty"), t("x_empty_t"), primary(t("add_network"), addNetwork)));
  let r = all.find((x) => x.id === statsRow);
  if (!r) {
    r = all[0];
    statsRow = r.id;
    refresh(true); // brings its points
  }
  const pick = (change) => { change(); hover = null; render(); refresh(true); };
  return h("div", { className: "split stats" },
    h("div", { className: "side", "data-scroll": "side" },
      h("div", { className: "row top" }, h("h1", {}, t("stats")), about("stats")),
      h("div", { className: "choices", role: "group", "aria-label": t("x_period") }, PERIODS.map((p) =>
        h("button", { className: "choice", "aria-pressed": String(p === statsPeriod), onclick: () => pick(() => { statsPeriod = p; }) }, t("x_" + p)))),
      groups.map(([name, list]) => [h("h3", {}, t(name)), list.map((x) =>
        h("div", { className: "net " + look(x.state), tabIndex: 0, role: "button", id: "row-" + x.id, "aria-pressed": String(x === r), onkeydown: pressed, onclick: () => pick(() => { statsRow = x.id; }) },
          dot(x.state), h("span", { className: "row called" }, h("strong", { className: "cut", title: x.title }, x.title), x.kind && h("span", { className: "kind" }, x.kind)), h("span"),
          h("div", { className: "sub small dim flows" }, x.unknown ? t("x_none") : inOut(bytes(x.sumIn), bytes(x.sumOut)))))])),
    statsDetails(r));
}

// countedAt names the computer that the numbers of an adapter or a network of
// the program belong to. People take them for the traffic of the whole network.
const countedAt = () => far ? t("x_that_pc", farName()) : t("x_this_pc");

function statsDetails(r) {
  const b = r.bridge, rates = statsPeriod === "live" || statsPeriod === "hour";
  // What goes into a bridge's first network is what comes in from the second.
  const names = b ? [t("x_to", sideOf(b.from).name), t("x_to", sideOf(b.to).name)] : [t("x_in"), t("x_out")];
  const figure = (cls, name, sum, now, arrow) => h("div", { className: "figure" },
    h("div", { className: "row" }, h("i", { className: "key " + cls }), h("span", { className: "dim cut", title: name }, arrow + " " + name)),
    h("strong", {}, bytes(sum)), h("div", { className: "dim small" }, t("x_now", speed(now))));
  const devices = r.id.startsWith("n:") ? stats.devices : [];
  if (r.id === stats.rows.find((x) => x.points.length)?.id) measureActive(r.id.slice(2), devices);
  return h("div", { className: "page", "data-scroll": "stats" + r.id },
    h("div", { className: "head" }, h("div", { className: "grow" },
      h("div", { className: "row" }, dot(r.state), h("h1", { className: "cut", title: r.title }, r.title), r.kind && h("span", { className: "kind" }, r.kind)),
      /^[ni]:/.test(r.id) && h("div", { className: "dim" }, countedAt()))),
    r.unknown ? h("div", { className: "note" }, t("x_none_t")) : [
      h("section", { className: "tile" },
        h("div", { className: "figures" }, figure("in", names[0], r.sumIn, r.in, "↓"), figure("out", names[1], r.sumOut, r.out, "↑")),
        h("p", { className: "small dim counted" }, t({ n: "x_only_net", i: "x_only_pc", b: "x_only_bridge", f: "x_only_port" }[r.id[0]])),
        h("div", { className: "small dim" }, t(rates ? "x_rate" : "x_amount")),
        h("div", { id: "chart", className: "chart" }),
        h("div", { id: "chart-gap", className: "small dim row", hidden: true }, h("i", { className: "key gap" }), t("x_gap")),
        h("details", { open: statsTable, ontoggle: (e) => { statsTable = e.target.open; } }, h("summary", { className: "small" }, t("x_table")), pointTable(r, names, rates))),
      r.id.startsWith("n:") && deviceTraffic(r, devices),
      r.id.startsWith("i:") && h("p", { className: "dim small under-tile" }, t(isTunnel(r) ? "x_vpn_t" : "x_sys_t")),
    ],
    h("div", { className: "row wrap foot" }, h("span", { className: "dim small grow" }, stats.since ? t("x_since", new Date(stats.since).toLocaleString(region(), { day: "numeric", month: "long", hour: "2-digit", minute: "2-digit" })) : ""),
      !far && h("button", { className: "small", onclick: showSaved }, t("x_view")),
      !far && h("button", { className: "small", onclick: () => confirmBox(t("x_clear_t"), t("x_clear"), async () => { await api("stats/clear", {}); }) }, t("x_clear"))));
}

/* What is saved on the disk */

// savedGroups names the series of the file. A series has its parts by minute,
// hour and day: [start in seconds, bytes in, bytes out].
function savedGroups(series) {
  const groups = { networks: [], devices: [], x_links: [], x_adapters: [] };
  const net = (id) => state.profiles.find((p) => p.id === id)?.name || id;
  for (const [key, s] of Object.entries(series)) {
    const id = key.slice(2), names = [t("x_in"), t("x_out")];
    const add = (group, title, kind, heads = names) => groups[group].push({ key, title, kind: kind !== title && kind, heads, past: s.past });
    if (key.startsWith("n:")) add("networks", net(id));
    else if (key.startsWith("d:")) add("devices", s.name || id, net(id.split("/")[0]));
    else if (key.startsWith("b:")) {
      const b = state.bridges.find((b) => b.id === id);
      add("x_links", b ? bridgeTitle(b) : id, "", b && [t("x_to", sideOf(b.from).name), t("x_to", sideOf(b.to).name)]);
    } else if (key.startsWith("f:")) {
      const f = state.forwards.find((f) => f.id === id);
      add("x_links", f ? TITLES.forward(f) : id, t("ports"));
    } else if (key.startsWith("i:")) add("x_adapters", s.vpn || sideOf("if:" + id).name, id);
  }
  return Object.entries(groups).filter(([, l]) => l.length);
}

async function showSaved() {
  let saved;
  try { saved = await api("stats/saved", {}); } catch (e) { return toast(e.message); }
  const groups = savedGroups(saved.series), ran = saved.series[""], open = new Set();
  const box = h("div", { className: "saved" });
  let period = "month";
  const show = () => {
    const parts = (past) => past[["hour", "day", "month"].indexOf(period)] || [];
    // The rows are made when they are wanted: there can be hundreds of devices.
    const entry = (key, title, kind, sums, heads, cells, list) => {
      const body = h("div", {});
      const fill = () => body.replaceChildren(list.length ? h("table", { className: "numbers" },
        h("thead", {}, h("tr", {}, h("th", {}, t("x_time")), heads.map((n) => h("th", {}, n)))),
        h("tbody", {}, [...list].reverse().map((p) => h("tr", {}, h("td", {}, pointName(p[0] * 1000, period)), cells(p).map((v) => h("td", {}, v))))))
        : h("p", { className: "dim small" }, t("x_no_devices")));
      if (open.has(key)) fill();
      return h("details", { open: open.has(key), ontoggle: (e) => {
        if (e.target.open) { open.add(key); fill(); } else open.delete(key);
      } }, h("summary", {}, h("span", { className: "grow" }, title, kind && h("span", { className: "dim small" }, " " + kind)), h("span", { className: "small dim flows" }, sums)), body);
    };
    const total = (list, i) => list.reduce((sum, p) => sum + p[i], 0);
    box.replaceChildren(
      h("div", { className: "choices", role: "group", "aria-label": t("x_period") }, PERIODS.slice(1).map((p) =>
        h("button", { type: "button", className: "choice", "aria-pressed": String(p === period), onclick: () => {
          period = p;
          show();
          box.querySelector("[aria-pressed=true]").focus();
        } }, t("x_" + p)))),
      ...groups.flatMap(([name, rows]) => {
        const all = rows.map((r) => ({ ...r, list: parts(r.past) })).map((r) => ({ ...r, in: total(r.list, 1), out: total(r.list, 2) }));
        all.sort((a, b) => b.in + b.out - a.in - a.out || a.title.localeCompare(b.title));
        return [h("h3", {}, t(name)), h("div", { className: "notices" }, all.map((r) =>
          entry(r.key, r.title, r.kind, inOut(bytes(r.in), bytes(r.out)), r.heads, (p) => [bytes(p[1]), bytes(p[2])], r.list)))];
      }),
      ...(ran ? [h("div", { className: "notices" }, entry("", t("x_ran"), "", lasted(total(parts(ran.past), 1)), [t("x_ran")], (p) => [lasted(p[1])], parts(ran.past)))] : []));
  };
  show();
  dialog(t("x_saved"), [h("p", {}, t("x_saved_t")), box,
    h("div", { className: "small dim" }, t("x_file") + " (" + bytes(saved.size) + "): ", h("span", { className: "mono" }, copyable(saved.path, saved.path)))], null,
    host.window && h("button", { type: "button", className: "left", onclick: () => act("host/folder", { open: saved.path.replace(/[\\/][^\\/]*$/, "") }) }, t("fl_open")));
  $("dialog").classList.add("wide");
}
// lasted tells milliseconds in hours and minutes.
const lasted = (ms) => {
  const min = Math.round(ms / 6e4), hours = Math.floor(min / 60);
  return [hours && t("rt_h", hours), (min % 60 || !hours) && t("rt_min", min % 60)].filter(Boolean).join(" ");
};

/* The way to the devices */

async function measureDelay(net, ip) {
  const key = net + " " + ip;
  if (delays[key]?.busy) return;
  delays[key] = { ...delays[key], busy: true };
  try {
    const r = await api("profile/ping", { id: net, ip });
    delays[key] = { text: t("x_ms", r.latencyMs < 10 ? r.latencyMs.toFixed(1) : Math.round(r.latencyMs)), way: r.direct ? t("direct") : t("x_relay", r.via), at: Date.now() };
  } catch { delays[key] = { text: t("x_no_answer"), at: Date.now() }; }
}
// A device that already has a connection can be measured without waking it up.
function measureActive(net, devices) {
  for (const d of devices.filter((d) => d.path && d.ip).slice(0, 12))
    if (!(Date.now() - delays[net + " " + d.ip]?.at < 30000)) measureDelay(net, d.ip);
}
async function measureAll(net, devices) {
  const queue = devices.filter((d) => d.online && d.ip);
  await Promise.all([1, 2, 3, 4].map(async () => { while (queue.length) { await measureDelay(net, queue.shift().ip); render(); } }));
}

function deviceTraffic(r, devices) {
  const net = r.id.slice(2);
  const way = (d) => {
    if (!d.ip) return t("x_gone");
    if (!d.online) return t("offline");
    const m = delays[net + " " + d.ip];
    const path = m?.way || (d.path === "direct" ? t("direct") : d.path ? t("x_relay", d.via) : t("x_idle"));
    return m?.text ? path + " · " + m.text : path;
  };
  return h("section", { className: "tile" },
    h("div", { className: "row wrap" }, h("h2", { className: "grow" }, t("devices")),
      r.state === "on" && devices.some((d) => d.online) && h("button", { className: "small", onclick: () => measureAll(net, devices) }, t("x_measure"))),
    devices.length ? h("table", { className: "numbers" },
      h("thead", {}, h("tr", {}, h("th", {}, t("device")), h("th", {}, t("x_in")), h("th", {}, t("x_out")))),
      h("tbody", {}, devices.map((d) => h("tr", {}, h("td", {}, h("strong", {}, d.name), h("div", { className: "dim small" }, way(d))), h("td", {}, bytes(d.sumIn)), h("td", {}, bytes(d.sumOut))))))
      : h("p", { className: "dim small" }, t("x_no_devices")));
}

/* The chart */

const clock = (ms, seconds) => new Date(ms).toLocaleTimeString(region(), { hour: "2-digit", minute: "2-digit", second: seconds ? "2-digit" : undefined });
const dayName = (ms) => new Date(ms).toLocaleDateString(region(), { day: "numeric", month: "short" });
const pointName = (ms, period = statsPeriod) => period === "month" ? dayName(ms) : period === "day" ? `${clock(ms)}–${clock(ms + 36e5)}` : clock(ms, period === "live");

// A point of the hour is an amount, which its measured seconds make a speed.
const values = (p) => statsPeriod === "hour" ? [p[3] ? p[1] / p[3] : 0, p[3] ? p[2] / p[3] : 0] : [p[1], p[2]];

function pointTable(r, names, rates) {
  const list = r.points.filter((p) => p[3] > 0).reverse(), show = rates ? speed : bytes;
  return h("div", { className: "scroll", "data-scroll": "points", tabIndex: 0 }, h("table", { className: "numbers" },
    h("thead", {}, h("tr", {}, h("th", {}, t("x_time")), names.map((n) => h("th", {}, n)))),
    h("tbody", {}, list.map((p) => h("tr", {}, h("td", {}, pointName(p[0])), values(p).map((v) => h("td", {}, show(v))))))));
}

// scale finds round numbers for the axis: 1, 2 or 5 of some power of ten.
function scale(max) {
  const step = [1, 2, 5, 10].map((n) => n * 10 ** Math.floor(Math.log10(max / 3))).find((s) => max / s <= 4);
  return { step, top: Math.ceil(max / step) * step };
}

function drawChart() {
  const box = $("chart"), r = stats?.rows.find((x) => x.id === statsRow);
  if (!box) return;
  if (!r?.points.length) { // for example, a network that has not connected yet
    box.replaceChildren(h("p", { className: "dim small" }, t("x_no_devices")));
    return;
  }
  const make = (tag, props, ...kids) => {
    const e = document.createElementNS("http://www.w3.org/2000/svg", tag);
    for (const [k, v] of Object.entries(props)) e.setAttribute(k, v);
    e.append(...kids);
    return e;
  };
  const W = box.clientWidth, H = 210, bars = statsPeriod === "day" || statsPeriod === "month";
  const show = bars ? bytes : speed, points = r.points;
  const { step, top } = scale(Math.max(1000, ...points.flatMap(values)));
  const ticks = [...Array(Math.round(top / step) + 1).keys()].map((i) => i * step);
  const short = (v) => show(v).replace(/\.0(?=\s)/, "");
  const svg = make("svg", { width: W, height: H, role: "img", tabindex: 0, "aria-label": t("x_chart", t("x_" + statsPeriod), bytes(r.sumIn), bytes(r.sumOut)) });
  box.replaceChildren(svg);
  const texts = ticks.map((v) => make("text", { "text-anchor": "end" }, short(v)));
  svg.append(...texts);
  const left = Math.ceil(Math.max(...texts.map((e) => e.getComputedTextLength()))) + 10, right = W - 6, bottom = H - 24, head = 8;
  const y = (v) => bottom - (v / top) * (bottom - head);
  ticks.forEach((v, i) => {
    texts[i].setAttribute("x", left - 8);
    texts[i].setAttribute("y", y(v) + 4);
    svg.append(make("path", { class: v ? "grid" : "base", d: `M${left} ${Math.round(y(v)) + .5}H${right}` }));
  });

  // Bars stand in equal places, because days differ in length. Lines follow time.
  const slot = (right - left) / Math.max(1, points.length), middle = statsPeriod === "hour" ? 30000 : 0;
  const x = bars ? (p, i) => left + slot * (i + .5) : (p) => left + (Math.min(p[0] + middle, stats.to) - stats.from) / (stats.to - stats.from) * (right - left);
  const labels = [];
  if (bars) points.forEach((p, i) => { if ((points.length - 1 - i) % (statsPeriod === "day" ? 4 : 5) === 0) labels.push([x(p, i), statsPeriod === "day" ? clock(p[0]) : dayName(p[0])]); });
  else {
    const every = statsPeriod === "live" ? 60000 : 600000;
    for (let at = Math.ceil(stats.from / every) * every; at <= stats.to; at += every) labels.push([left + (at - stats.from) / (stats.to - stats.from) * (right - left), clock(at)]);
  }
  let free = right + 20; // from the right, so that the newest time keeps its label
  for (const [at, text] of labels.reverse()) {
    const e = make("text", { "text-anchor": "middle", y: H - 6 }, text);
    svg.append(e);
    const half = e.getComputedTextLength() / 2, place = Math.max(half, Math.min(at, W - half));
    if (place + half > free - 14) { e.remove(); continue; }
    e.setAttribute("x", place);
    free = place - half;
  }

  // Parts that nobody has measured must not look like silence.
  let gaps = 0;
  if (statsPeriod !== "live") points.forEach((p, i) => {
    if (p[3]) return;
    gaps++;
    const a = bars ? left + slot * i : x(p) - (right - left) / 120, w = bars ? slot : (right - left) / 60;
    svg.append(make("rect", { class: "gap", x: Math.max(left, a), y: head, width: Math.min(w, right - Math.max(left, a)) + .5, height: bottom - head }));
  });
  $("chart-gap").hidden = !gaps;

  for (const side of [0, 1]) {
    const cls = side ? "out" : "in";
    if (bars) {
      const w = Math.min(12, Math.max(2, (slot - 5) / 2));
      points.forEach((p, i) => {
        const v = values(p)[side];
        if (!v) return;
        const a = x(p, i) + (side ? 1 : -1 - w), up = Math.min(y(v), bottom - 1), q = Math.min(4, w / 2, bottom - up);
        svg.append(make("path", { class: "bar " + cls, d: `M${a} ${bottom}V${up + q}Q${a} ${up} ${a + q} ${up}H${a + w - q}Q${a + w} ${up} ${a + w} ${up + q}V${bottom}Z` }));
      });
      continue;
    }
    const runs = [];
    let last = null;
    for (const p of points) {
      if (!p[3]) { last = null; continue; }
      if (!last || statsPeriod === "live" && p[0] - last[0] > 9000) runs.push([]);
      runs.at(-1).push([x(p), y(values(p)[side])]);
      last = p;
    }
    for (const run of runs) {
      const d = "M" + run.map(([a, b]) => a.toFixed(1) + " " + b.toFixed(1)).join("L");
      svg.append(make("path", { class: "area " + cls, d: `${d}V${bottom}H${run[0][0].toFixed(1)}Z` }), make("path", { class: "curve " + cls, d }));
    }
  }

  // Reading a moment: with the pointer, or with the arrow keys.
  const mark = make("g", {}), tip = h("div", { className: "tip-box", hidden: true });
  svg.append(mark);
  box.append(tip);
  const point = (i) => {
    mark.replaceChildren();
    tip.hidden = i < 0;
    if (i < 0) { hover = null; return; }
    const p = points[i], at = x(p, i), both = values(p);
    hover = p[0];
    if (bars) mark.append(make("rect", { class: "here", x: left + slot * i, y: head, width: slot, height: bottom - head }));
    else {
      mark.append(make("path", { class: "cross", d: `M${at} ${head}V${bottom}` }));
      if (p[3]) both.forEach((v, side) => mark.append(make("circle", { class: side ? "out" : "in", cx: at, cy: y(v), r: 4 })));
    }
    tip.replaceChildren(h("div", { className: "dim small" }, pointName(p[0])), ...(p[3] ? both.map((v, side) => h("div", { className: "row" }, h("i", { className: "key " + (side ? "out" : "in") }), h("strong", {}, show(v)), h("span", { className: "dim small" }, side ? "↑" : "↓"))) : [h("div", {}, t("x_gap"))]));
    const wide = tip.offsetWidth;
    tip.style.left = (at + 12 + wide > W ? Math.max(0, at - 12 - wide) : at + 12) + "px";
  };
  const nearest = (px) => points.reduce((best, p, i) => best < 0 || Math.abs(x(p, i) - px) < Math.abs(x(points[best], best) - px) ? i : best, -1);
  svg.addEventListener("pointermove", (e) => point(nearest(e.clientX - box.getBoundingClientRect().left)));
  svg.addEventListener("pointerleave", () => point(-1));
  svg.addEventListener("blur", () => point(-1));
  svg.addEventListener("keydown", (e) => {
    const move = { ArrowLeft: -1, ArrowRight: 1 }[e.key];
    if (!move || !points.length) return;
    e.preventDefault();
    const i = points.findIndex((p) => p[0] === hover);
    point(i < 0 ? points.length - 1 : Math.max(0, Math.min(points.length - 1, i + move)));
  });
  if (hover != null) point(points.findIndex((p) => p[0] === hover));
}
