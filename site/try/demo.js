"use strict";
/* The program's own interface with an invented computer behind it. This file
   answers instead of the program, so the page needs no server and touches no
   real network. The site, its pictures and its video all use it.

   All names are invented. Addresses are private, or from the ranges for
   documentation. */
(() => {
  const asked = new URLSearchParams(location.search).get("lang"), lang = LANGUAGES[asked] ? asked : "en";
  const L = (en, uk) => lang === "uk" ? uk : en; // the names of the invented computer: English is for all others
  const now = () => Date.now();
  const inDays = (n) => new Date(now() + n * 864e5).toISOString();

  let addr = 10;
  const device = (net, name, os, ip, more) => ({
    id: net + "-" + name, name, os, ips: [ip], dns: `${name}.${net}-example.ts.net`, online: true, direct: true,
    routes: [], exit: false, addr: "198.18.0." + addr++, user: net + "@example.com", ...more,
  });
  const profile = (id, name, ip, peers, more) => ({
    id, name, alias: id, hostname: "network-mesh", acceptRoutes: true, enabled: true, lastSuffix: id + "-example.ts.net", state: "on",
    tailnet: id + "-example.ts.net", user: id + "@example.com", self: `network-mesh.${id}-example.ts.net`, ips: [ip], health: [], keyEnds: inDays(140), peers, ...more,
  });
  const link = (state, total, bytes) => ({ state, total, bytes, active: state === "on" ? 1 : 0 });
  // Which adapter a VPN has while it is on.
  const adapters = { "nm:office": "wg0", "nm:client": "tun0", "zt:": "ztexample1", "ts:": "tailscale0", "nb:": "wt0" };
  const systemNets = [
    { id: "if:docker0", name: "docker0", ips: ["172.17.0.1"], subnets: ["172.17.0.0/16"] },
    { id: "if:wt0", name: "wt0", ips: ["100.92.0.1"], subnets: ["100.92.0.0/16"], official: { kind: "NetBird", controlURL: "https://api.netbird.io:443", tailnet: "NetBird", user: "", self: "my-laptop.netbird.cloud", keyEnds: null, names: false, peers: [
      { name: "studio-pc", dns: "studio-pc.netbird.cloud", ips: ["100.92.0.12"], os: "", online: true, direct: true, routes: ["192.168.60.0/24"], id: "b1", user: "" },
      { name: "media-box", dns: "media-box.netbird.cloud", ips: ["100.92.0.15"], os: "", online: false, idle: true, direct: false, routes: [], id: "b2", user: "" }] } },
    { id: "if:tailscale0", name: "tailscale0", ips: ["100.64.9.1"], subnets: [], official: { controlURL: "https://controlplane.tailscale.com", tailnet: "family.example.com", user: "family@example.com", self: "my-laptop.family-example.ts.net", keyEnds: inDays(96), names: true, peers: [
      device("family", "grandma-pc", "windows", "100.64.9.10"), device("family", "parents-pc", "windows", "100.64.9.11", { direct: false })] } },
    { id: "if:tun0", name: "tun0", ips: ["10.80.0.6"], subnets: ["10.80.0.0/16"] },
    { id: "if:wg0", name: "wg0", ips: ["10.20.0.2"], subnets: ["10.20.0.0/24"] },
    { id: "if:wlan0", name: "wlan0", mac: "00:00:5e:00:53:14", ips: ["192.168.1.20"], subnets: ["192.168.1.0/24"], internet: true },
    { id: "if:ztexample1", name: "ztexample1", ips: ["10.147.20.5"], subnets: ["10.147.20.0/24"] },
  ];

  let state = {
    profiles: [
      profile("home", L("Home", "Дім"), "100.64.1.1", [
        device("home", "photos", "linux", "100.64.1.10", { routes: ["192.168.50.0/24"] }),
        device("home", "home-pc", "windows", "100.64.1.11", { files: true }),
        device("home", "films", "linux", "100.64.1.12"),
        device("home", "printer", "linux", "100.64.1.16"),
        device("home", "my-phone", "android", "100.64.1.13", { direct: false, files: true }),
        device("home", "tv", "android", "100.64.1.14", { online: false, direct: false }),
      ]),
      profile("work", L("Work", "Робота"), "100.64.2.1", [
        device("work", "build-server", "linux", "100.64.2.10"),
        device("work", "database", "linux", "100.64.2.11"),
        device("work", "wiki", "linux", "100.64.2.12"),
        device("work", "printer", "linux", "100.64.2.13", { direct: false }),
        device("work", "laptop-olena", "macOS", "100.64.2.14"),
        device("work", "laptop-mark", "windows", "100.64.2.15", { online: false, direct: false }),
      ]),
      profile("lab", L("Friends", "Друзі"), "100.64.3.1", [
        device("lab", "game-server", "linux", "100.64.3.10"),
        device("lab", "max-pc", "windows", "100.64.3.11"),
      ], { controlURL: "https://headscale.example.com" }),
    ],
    system: systemNets,
    bridges: [
      { id: "b1", name: L("Office printer for home", "Офісний принтер для дому"), kind: "port", from: "home", to: "nm:office", proto: "tcp", listenPort: 9100, targetHost: "10.20.0.40", targetPort: 9100, enabled: true, ...link("on", 12, 48e6) },
      { id: "b2", name: L("Photos for friends", "Фото для друзів"), kind: "port", from: "lab", to: "home", proto: "tcp", listenPort: 8000, targetHost: "photos", targetPort: 5000, enabled: true, ...link("on", 341, 96e6) },
    ],
    forwards: [{ id: "f1", name: L("Work database", "Робоча база даних"), profile: "work", proto: "tcp", listenHost: "127.0.0.1", listenPort: 5432, targetHost: "database", targetPort: 5432, enabled: true, ...link("on", 57, 212e6) }],
    sites: [{ id: "s1", name: L("Team wiki", "Вікі команди"), url: "https://wiki.work-example.ts.net", host: "wiki.work-example.ts.net", profile: "work", enabled: true },
      { id: "s2", name: L("Office intranet", "Портал офісу"), url: "http://10.20.0.15", host: "10.20.0.15", profile: "nm:office", enabled: true }],
    devices: [
      { id: "d1", name: L("Office printer", "Офісний принтер"), net: "nm:office", host: "10.20.0.40" },
      { id: "d2", name: L("File server", "Файловий сервер"), net: "nm:office", host: "10.20.0.11" },
      { id: "d3", name: L("Client database", "База клієнта"), net: "nm:client", host: "10.80.3.7" },
      { id: "d4", name: L("Game server", "Ігровий сервер"), net: "if:ztexample1", host: "10.147.20.31" },
    ],
    watches: [
      { id: "w1", name: L("File server", "Файловий сервер"), net: "nm:office", host: "10.20.0.11", port: 445 },
      { id: "w2", name: L("Office printer", "Офісний принтер"), net: "nm:office", host: "10.20.0.40" },
    ],
    nearby: [
      { net: "if:wlan0", ip: "192.168.1.1", name: "", gateway: true, kind: "router", sure: true, by: "itself", maker: "TP-Link", mac: "00:00:5e:00:53:01" },
      { net: "if:wlan0", ip: "192.168.1.34", name: "tv-box.lan", kind: "tv", by: "name", mac: "00:00:5e:00:53:34" },
    ],
    hardware: { "home-home-pc": "00:00:5e:00:53:57", "if:ztexample1 10.147.20.31": "02:00:5e:10:00:31" },
    routers: [],
    visits: { from: "", devices: [], days: 0, state: "off", home: { "192.168.1.230": "02:00:5e:00:53:34" }, work: [] },
    files: [
      { id: "s2", net: "home", device: "my-phone", name: L("birthday-video.mp4", "день-народження.mp4"), size: 412e6, done: 263e6, state: "going", time: inDays(0) },
      { id: "s1", net: "home", device: "home-pc", name: L("holiday-photos.zip", "фото-з-відпустки.zip"), size: 86e6, done: 86e6, state: "done", time: inDays(-.02) },
      { id: "s0", net: "home", device: "my-phone", name: L("recipe.pdf", "рецепт.pdf"), size: 1.2e6, done: 1.2e6, state: "done", in: true, time: inDays(-.1) },
    ],
    filesDir: L("Downloads", "Завантаження"),
    vpnNames: {},
    reserves: [{ id: "r1", name: "database", enabled: true, active: 0, ways: [{ net: "work", host: "database.work-example.ts.net", state: "ok" }, { net: "nm:office", host: "10.20.0.11", state: "ok" }] }],
    conflicts: [],
    programs: [
      { id: "p1", name: L("Firefox for work", "Firefox для роботи"), command: "firefox", net: "work", direct: false, state: "on", running: 1, active: 4, bytes: 184e6 },
      { id: "p2", name: L("Office mail", "Пошта офісу"), command: "thunderbird", net: "nm:office", direct: true, state: "on", running: 0, active: 0, bytes: 0 },
    ],
    invites: [{ id: "v1", name: L("Family photos", "Сімейні фото"), kind: "web", net: "home", via: "home", host: "photos", port: 5000, path: "/", listenPort: 41231, once: false,
      expires: inDays(2), url: "http://network-mesh.home-example.ts.net:41231/example", ...link("on", 6, 38e6) }],
    computers: { share: "", link: { state: "off" }, trusted: [], list: [] },
    version: "VERSION",
    modes: [
      { id: "m1", name: L("Office day", "Робочий день"), profiles: ["home", "work", "lab"], bridges: ["b1", "b2"], forwards: ["f1"], sites: ["s1", "s2"], vpns: ["nm:office", "zt:"] },
      { id: "m2", name: L("Only home", "Лише дім"), profiles: ["home"], bridges: [], forwards: [], sites: [], vpns: ["zt:"] },
    ],
    users: {}, pac: "", dataDir: "~/.config/network-mesh", exe: "/usr/bin/network-mesh",
    allApps: { supported: true, ready: true, state: "on", names: "ok", other: [], active: 3, bytes: 31e6 },
    settings: { proxyEnabled: true, proxyPort: 11055, allowDirect: false, keepRunning: true, language: lang, notify: true, updates: true, allApps: true },
    net: { supported: true, pending: false, plan: {} },
  };
  // The router, which the visitor can add with any password.
  const homeRouter = {
    id: "rt1", name: L("Home router", "Домашній роутер"), net: "if:wlan0", host: "192.168.1.1", kind: "tplink", user: "admin", model: "Archer AX53",
    traits: { timer: false, whole: true, user: false, send: false, vpn: false }, state: "on", seen: inDays(0), inWindow: false, internet: "yes",
    group: { on: true, from: "22:00", to: "07:00", days: [0, 1, 2, 3, 4], devices: [], new: false },
    clients: [["phone", 41, L("Emma's phone", "Телефон Марійки"), 1], ["tablet", 42, L("Emma's tablet", "Планшет Марійки"), 1], ["console", 50, "PlayStation", 1], ["phone", 20, L("My phone", "Мій телефон")], ["tv", 34, L("Living room TV", "Телевізор у вітальні")], ["", 77, "", 0, 1]]
      .map(([kind, ip, name, group, isNew]) => ({ mac: "02:00:5e:00:53:" + ip, ip: "192.168.1." + ip, name, given: name, near: { ip: "192.168.1." + ip, kind, by: "name", hidden: !kind }, online: true, group: !!group, new: !!isNew })),
  };
  const kids = (r) => { r.group.devices = r.clients.filter((c) => c.group).map((c) => c.mac); };
  // Another computer, which the visitor can add with any code.
  const garage = { id: "c1", name: "garage-pc", net: "home", online: true };
  const farState = {
    version: "VERSION", profiles: [state.profiles[0]].map((p) => ({ ...p, self: "garage-pc.home-example.ts.net", ips: ["100.64.1.15"] })),
    system: [{ id: "if:eth0", name: "eth0", ips: ["192.168.8.2"], subnets: ["192.168.8.0/24"] }],
    bridges: [{ id: "g1", name: L("Garage camera", "Камера в гаражі"), kind: "port", from: "home", to: "if:eth0", proto: "tcp", listenPort: 8080, targetHost: "192.168.8.30", targetPort: 80, enabled: true, ...link("on", 23, 71e6) }],
    forwards: [], sites: [], reserves: [], watches: [], conflicts: [], programs: [], modes: [], users: {}, devices: [], vpnNames: {},
    nearby: [{ net: "if:eth0", ip: "192.168.8.30", name: "camera.lan", kind: "camera", by: "name" }],
    allApps: { supported: false, state: "off", other: [] }, settings: state.settings, net: { supported: true, pending: false, plan: {} },
  };
  const vpns = [
    { id: "nm:office", auto: "yes", kind: "WireGuard", name: L("Office", "Офіс"), on: true, edit: true, canOnly: true, devs: ["wg0"] },
    { id: "nm:client", auto: "no", kind: "OpenVPN", name: L("Client site", "Мережа клієнта"), on: false, edit: true, canOnly: true, devs: [] },
    { id: "nm:trip", auto: "no", kind: "WireGuard", name: L("VPN for trips", "VPN для подорожей"), on: false, edit: true, canOnly: true, devs: [] },
    { id: "zt:", auto: "yes", kind: "ZeroTier", name: "ZeroTier", on: true, edit: true, devs: ["ztexample1"] },
    { id: "ts:", auto: "yes", kind: "Tailscale", name: "family.example.com", on: true, system: true, devs: ["tailscale0"] }, // Tailscale's own program
    { id: "nb:", auto: "yes", kind: "NetBird", name: "NetBird", on: true, system: true, devs: ["wt0"] },
  ];
  const host = {
    window: true, tray: true, canServe: true, login: true, service: false, canProxy: true, browser: true,
    vpn: { vpns, hidden: false, canImport: true }, programs: { full: true, menu: true, shortcuts: ["p1"] }, update: { version: "VERSION", new: null, busy: false },
    watch: {}, returns: { "nm:office": true, "nm:client": true, "nm:trip": true },
    lock: { on: false, vpns: [], whole: ["nm:trip"], open: 0, error: "", changed: [], noNames: false },
    home: { supported: true, on: false, devices: [] },
  };
  const visited = [["youtube.com", 12, 41], ["roblox.com", 95, 25], ["tiktok.com", 118, 18], ["classroom.google.com", 210, 9], ["uk.wikipedia.org", 230, 5], ["googlevideo.com", 12, 38, true], ["gstatic.com", 14, 22, true], ["fbcdn.net", 160, 6, true]]
    .map(([site, ago, times, service]) => ({ site, last: new Date(now() - ago * 6e4).toISOString(), times, service }));
  let ownWiFi; // a Wi-Fi network of the computer
  window.demoStart?.({ state, host, vpns, systemNets, device, homeRouter }); // pictures of the manual have other networks, see video/manual.js
  const settingsOf = {
    "nm:office": { id: "nm:office", kind: "WireGuard", name: L("Office", "Офіс"), auto: true, dns: ["10.20.0.1"], routes: [], search: [], metric: -1,
      wireguard: { interface: "wg0", addresses: ["10.20.0.2/24"], peerRoutes: true,
        peers: [{ was: "x", publicKey: "ExampleExampleExampleExampleExampleExampleE=", endpoint: "vpn.example.com:51820", allowedIPs: ["10.20.0.0/24", "10.20.0.60/32", "10.30.0.0/16"], keepAlive: 25 }] } },
    "nm:trip": { id: "nm:trip", kind: "WireGuard", name: L("VPN for trips", "VPN для подорожей"), auto: false, dns: ["10.60.0.1"], routes: [], search: [], metric: -1,
      wireguard: { interface: "wg1", addresses: ["10.60.0.2/32"], peerRoutes: true,
        peers: [{ was: "x", publicKey: "ExampleExampleExampleExampleExampleExampleI=", endpoint: "vpn.example.net:51820", allowedIPs: ["0.0.0.0/0", "::/0"], keepAlive: 25 }] } },
    "nm:client": { id: "nm:client", kind: "OpenVPN", name: L("Client site", "Мережа клієнта"), remote: "vpn.client.example.net:1194", user: "contractor", dns: [], routes: ["10.80.0.0/16"], search: [], metric: -1, default: false, options: {} },
  };
  const vpnOf = (id) => vpns.find((v) => v.id === id || v.devs.some((d) => "if:" + d === id));
  let ztNets = [{ id: "8056c2e21c000001", name: L("Game night", "Ігрові вечори"), status: "OK", assignedAddresses: ["10.147.20.5/24"], allowManaged: true, allowGlobal: false, allowDefault: false, allowDNS: false }];

  /* Programs to choose from. The icons are drawn here, they are not the programs' own. */
  const globe = "M12 4a8 8 0 1 0 0 16 8 8 0 0 0 0-16M4 12h16M12 4c5 5 5 11 0 16M12 4c-5 5-5 11 0 16";
  const apps = [
    ["Firefox", "firefox", true, "#c2541b", globe],
    ["Chrome", "google-chrome", true, "#2f6fb3", globe],
    ["Thunderbird", "thunderbird", false, "#2c5aa0", "M4 7h16v11H4zM4 7l8 6 8-6"],
    ["Telegram", "telegram-desktop", false, "#2481a8", "M5 6h14v9h-8l-4 4v-4H5z"],
    ["Steam", "steam", false, "#3b4a63", "M8 8h8a4 4 0 0 1 4 4v2a3 3 0 0 1-5 1H9a3 3 0 0 1-5-1v-2a4 4 0 0 1 4-4M8 10v3M6.5 11.5h3M16 11.5h.1"],
    ["VLC", "vlc", false, "#b5651d", "M8 5l10 7-10 7z"],
    ["DBeaver", "dbeaver", false, "#6b5344", "M5 7c0-3 14-3 14 0v10c0 3-14 3-14 0zM5 7c0 3 14 3 14 0M5 12c0 3 14 3 14 0"],
  ];
  const icon = (color, d) => `data:image/svg+xml,${encodeURIComponent(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><rect width="24" height="24" rx="6" fill="${color}"/><g transform="translate(3 3) scale(.75)" fill="none" stroke="#fff" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="${d}"/></g></svg>`)}`;

  /* Traffic: smooth, invented, and the same for the same moment. */
  const seed = (s) => [...s].reduce((n, c) => (n * 31 + c.charCodeAt(0)) % 9973, 7);
  const wave = (id, ms) => {
    const k = seed(id), x = ms / 1000;
    return Math.max(0.05, 0.55 + 0.3 * Math.sin(x / (17 + k % 9) + k) + 0.2 * Math.sin(x / 5.3 + k * 2) + 0.12 * Math.sin(x / 2.1 + k * 3));
  };
  const SIZE = { "n:home": [2.4e6, 6.1e5], "n:work": [8.2e5, 3.4e5], "n:lab": [4.6e4, 9e3], "i:wg0": [3.1e5, 1.2e5], "i:tun0": [1.4e5, 3e4], "i:ztexample1": [2.2e4, 1.6e4], "i:tailscale0": [1.2e5, 3.6e4], "i:wt0": [6.1e4, 1.4e4], "i:wlan0": [3.9e6, 1.1e6], "i:docker0": [8.4e4, 5e4], "b:b1": [2e3, 6.4e4], "b:b2": [9e3, 3.8e4], "f:f1": [1.6e5, 2.4e4] };
  const speedOf = (id, ms) => (SIZE[id] || [3e4, 1.4e4]).map((n, i) => Math.round(n * wave(id + i, ms)));
  const isOn = (id) => {
    const key = id.slice(2);
    if (id[0] === "n") return state.profiles.find((p) => p.id === key)?.state === "on";
    const l = [...state.bridges, ...state.forwards].find((x) => x.id === key);
    return !l || l.state === "on";
  };
  function statistics({ period, id }) {
    const to = now(), step = { live: 2000, hour: 6e4, day: 36e5, month: 864e5 }[period], n = { live: 150, hour: 60, day: 24, month: 30 }[period];
    const busy = (ms) => period === "month" ? ([0, 6].includes(new Date(ms).getDay()) ? 0.45 : 1) : period === "day" ? 0.25 + 0.75 * Math.max(0, Math.sin((new Date(ms).getHours() - 6) / 18 * Math.PI)) : 1;
    const points = (key) => [...Array(n)].map((_, i) => {
      const at = Math.floor(to / step) * step - (n - 1 - i) * step, [a, b] = speedOf(key, period === "live" ? at : at / 40);
      const amount = period === "live" ? 1 : step / 1000 * busy(at) * (period === "hour" ? 1 : 0.12);
      return [at, Math.round(a * amount), Math.round(b * amount), step / 1000];
    });
    const ids = [...state.profiles.map((p) => "n:" + p.id), ...state.system.map((s) => "i:" + s.name), ...state.bridges.map((b) => "b:" + b.id), ...state.forwards.map((f) => "f:" + f.id)];
    const rows = ids.map((key) => {
      const l = points(key), each = period === "live" ? 2 : 1, up = isOn(key), [a, b] = up ? speedOf(key, to) : [0, 0];
      const name = vpnOf("if:" + key.slice(2))?.name || (key[0] === "i" ? key.slice(2) : "");
      return { id: key, name, kind: name && name !== key.slice(2) ? "vpn" : "", up, in: a, out: b, sumIn: l.reduce((s, p) => s + p[1] * each, 0), sumOut: l.reduce((s, p) => s + p[2] * each, 0), points: key === id ? l : [] };
    });
    const row = rows.find((r) => r.id === id), peers = state.profiles.find((p) => "n:" + p.id === id)?.peers.filter((d) => d.online) || [];
    const share = peers.map((_, i) => 0.55 ** i), all = share.reduce((a, b) => a + b, 0);
    return { period, from: to - n * step, to, since: to - 41 * 864e5, rows, devices: peers.map((d, i) => ({
      id: d.id, name: d.name, ip: d.ips[0], online: true, path: d.direct ? "direct" : "relay", via: d.direct ? "" : "fra",
      in: 0, out: 0, sumIn: Math.round(row.sumIn * share[i] / all), sumOut: Math.round(row.sumOut * share[i] / all) })) };
  }

  /* Answers */
  const find = (list, id) => list.find((x) => x.id === id);
  const later = (ms) => new Promise((done) => setTimeout(done, ms));
  const ping = (id) => { const d = state.profiles.flatMap((p) => p.peers).find((x) => x.ips[0] === id || x.name === id || x.dns === id); return { latencyMs: 3 + seed(id) % 19 + 0.4 + (d?.direct === false ? 31 : 0), direct: d?.direct !== false, via: "fra" }; };
  function settle() { // what follows from what is on
    if (state !== farState) {
      for (const v of vpns) v.devs = v.on && adapters[v.id] ? [adapters[v.id]] : [];
      const down = Object.entries(adapters).filter(([id]) => !find(vpns, id)?.on).map(([, dev]) => dev);
      state.system = systemNets.filter((s) => !down.includes(s.name));
      state.vpnNames = Object.fromEntries(vpns.map((v) => [v.id, v.name]));
    }
    for (const s of state.system) [s.in, s.out] = speedOf("i:" + s.name, now());
    for (const p of state.profiles) p.state = p.enabled ? "on" : "off";
    const up = (id) => id === "if:*" || (find(vpns, id) ? find(vpns, id).on : id.startsWith("if:") ? state.system.some((s) => s.id === id) : find(state.profiles, id)?.state === "on");
    for (const b of state.bridges) b.state = !b.enabled ? "off" : up(b.from) && up(b.to) ? "on" : "waiting";
    for (const f of state.forwards) f.state = !f.enabled ? "off" : up(f.profile) ? "on" : "waiting";
    for (const p of state.programs) p.state = up(p.net) ? "on" : "waiting";
    for (const w of state.watches) if (!w.step) w.state = !up(w.net) ? "off" : w.checked < Date.now() - 2000 ? "ok" : w.checked ? "wait" : (w.checked = Date.now(), "wait");
    for (const r of state.reserves) {
      for (const w of r.ways) w.state = up(w.net) ? "ok" : "off";
      r.active = r.ways.findIndex((w) => w.state === "ok");
    }
  }
  function save(list, x) {
    const old = find(list, x.id);
    if (old) return Object.assign(old, x).id;
    x.id = "x" + now();
    list.push({ total: 0, bytes: 0, active: 0, ...x });
    return x.id;
  }
  const step = (key, code, detail, s = "ok") => ({ key, code, detail, state: s });
  function report(kind, id) {
    const x = { profile: state.profiles, bridge: state.bridges, forward: state.forwards, site: state.sites }[kind]?.find((y) => y.id === id);
    const name = (p) => vpnOf(p)?.name || find(state.profiles, p)?.name || p;
    const steps = [];
    if (kind === "apps") steps.push(step("adapter", "on", "198.18.0.0/16"), step("names", "ok"));
    if (kind === "profile") steps.push(step("net", "on", x?.name || name(id)));
    if (kind === "bridge") steps.push(step("net", "on", name(x.from)), step("net", "on", name(x.to)), step("listen", "on"));
    if (kind === "forward" || kind === "site") steps.push(step("net", "on", name(x.profile)));
    const target = x?.targetHost || x?.host;
    if (target) steps.push(.../^\d/.test(target) ? [step("route", "found")] : [step("find", "found", target), step("path", "direct", String(Math.round(ping(target).latencyMs)))]);
    if (x?.targetPort) steps.push(step("port", "open", String(x.targetPort)));
    if (kind === "site") steps.push(step("port", "open", "443"), step("web", "answers", "200 OK"));
    return { kind, id, steps };
  }
  const sorry = () => { throw new Error(L("This is a demo: there is no real network here. Install the program to do that.", "Це демонстрація, справжньої мережі тут немає. Для цього встановіть програму.")); };

  const answers = {
    state: () => state,
    host: () => host,
    stats: statistics,
    "stats/saved": () => {
      const ids = statistics({ period: "hour" }).rows.map((r) => r.id), series = { "": { past: [[], [], []] } };
      const past = (id) => ["hour", "day", "month"].map((period) => statistics({ period, id }).rows.find((r) => r.id === id).points.map((p) => [p[0] / 1000, p[1], p[2]]));
      for (const id of ids) series[id] = { name: id.slice(2), vpn: id[0] === "i" ? vpnOf("if:" + id.slice(2))?.name : "", past: past(id) };
      ["hour", "day", "month"].forEach((_, i) => { series[""].past[i] = series[ids[0]].past[i].map((p) => [p[0], [6e4, 36e5, 324e5][i], 0]); });
      return { path: "/home/olena/.config/tailscale-many/stats.json", size: JSON.stringify(series).length, series };
    },
    "stats/clear": sorry,
    settings: (s) => Object.assign(state.settings, s, { allApps: state.settings.allApps }) && {},
    allapps: ({ enabled }) => { state.settings.allApps = enabled; Object.assign(state.allApps, { state: enabled ? "on" : "off" }); },
    "profile/enable": ({ id, enabled }) => { find(state.profiles, id).enabled = enabled; },
    "profile/save": (p) => { const old = find(state.profiles, p.id); if (!old) sorry(); delete p.authKey; Object.assign(old, p); return { id: p.id }; },
    "profile/ping": async ({ ip }) => { await later(400); return ping(ip); },
    "profile/logs": () => ({ lines: ["12:00:01 connected", "12:00:01 direct connection to photos"] }),
    "profile/remove": ({ id }) => { state.profiles = state.profiles.filter((p) => p.id !== id); state.bridges = state.bridges.filter((b) => b.from !== id && b.to !== id); state.forwards = state.forwards.filter((f) => f.profile !== id); state.sites = state.sites.filter((s) => s.profile !== id); },
    "bridge/save": (b) => ({ id: save(state.bridges, b.kind !== "port" && b.from.startsWith("if:") ? { virtualIP: b.kind === "device" ? "10.213.77.3" : undefined, ...b } : b) }),
    "bridge/remove": ({ id }) => { state.bridges = state.bridges.filter((b) => b.id !== id); },
    "bridge/log": ({ id }) => [1, 4, 9, 22].map((m, i) => ({ time: new Date(now() - m * 6e4).toISOString(), device: ["laptop-olena", "build-server"][i % 2], ip: ["100.64.2.14", "100.64.2.10"][i % 2], to: find(state.bridges, id).targetHost, bytes: 1.7e6 / m, seconds: i ? m * 3 : -1 })),
    "forward/save": (f) => { save(state.forwards, f); },
    "forward/remove": ({ id }) => { state.forwards = state.forwards.filter((f) => f.id !== id); },
    "site/save": (s) => { save(state.sites, { ...s, host: s.url.replace(/^\w+:\/\//, "").split(/[/:?]/)[0] }); },
    "site/remove": ({ id }) => { state.sites = state.sites.filter((s) => s.id !== id); },
    "reserve/save": (r) => { save(state.reserves, r); },
    "reserve/remove": ({ id }) => { state.reserves = state.reserves.filter((r) => r.id !== id); },
    "profile/order": (ids) => { state.profiles.sort((a, b) => ids.indexOf(a.id) - ids.indexOf(b.id)); },
    "device/save": (d) => { save(state.devices, { ...d, name: d.name || d.host }); },
    "watch/save": (w) => { // as config.Watch does it
      const [, scheme, host, port] = w.host.trim().match(/^(?:(\w+):\/\/)?([^/:]+)(?::(\d+))?/) || [];
      if (!host || /\s/.test(host)) throw new Error(t("e_bad_target"));
      save(state.watches, { ...w, host, port: +port || { http: 80, https: 443 }[scheme] || 0, name: w.name.trim() || host, checked: 0 });
    },
    "watch/remove": ({ id }) => { state.watches = state.watches.filter((w) => w.id !== id); },
    "device/remove": ({ id }) => { state.devices = state.devices.filter((d) => d.id !== id); },
    "device/seek": async ({ ip }) => { await later(1500); return ip.startsWith("192.168.1.") ? { state: "silent" } : { state: "other", nets: ["192.168.1.0/24"] }; },
    "device/look": async () => {
      await later(1800);
      const seen = [
        { ip: "192.168.1.34", name: L("Living room TV", "Телевізор у вітальні"), kind: "tv", sure: true, by: "itself", maker: "LG", model: "OLED55C1" },
        { ip: "192.168.1.41", name: "HP LaserJet M28w", kind: "printer", sure: true, by: "itself", maker: "HP" },
        { ip: "192.168.1.52", name: L("Front door", "Вхідні двері"), kind: "camera", sure: true, by: "itself", maker: "Hikvision", model: "DS-2CD2043" },
        { ip: "192.168.1.63", name: "Galaxy-S21.lan", kind: "phone", by: "name", hidden: true },
        { ip: "192.168.1.77", name: "", kind: "phone", by: "hiding", hidden: true },
      ];
      state.nearby = [...state.nearby.filter((d) => !seen.some((x) => x.ip === d.ip)), ...seen.map((d) => ({ net: "if:wlan0", mac: (d.hidden ? "02" : "00") + ":00:5e:00:53:" + d.ip.slice(-2), ...d }))];
    },
    "router/find": async () => { await later(900); return { host: homeRouter.host, kind: homeRouter.kind, traits: homeRouter.traits }; },
    "router/save": async (r) => { await later(700); homeRouter.name = r.name; kids(homeRouter); state.routers = [homeRouter]; return { id: homeRouter.id }; },
    "router/remove": () => { state.routers = []; },
    "router/look": async () => { await later(400); },
    "router/pause": async ({ macs, until }) => { await later(500); for (const c of homeRouter.clients) if (macs.includes(c.mac)) Object.assign(c, { paused: true, blocked: true, until, new: false }); },
    "router/resume": async ({ macs }) => { await later(500); for (const c of homeRouter.clients) if (macs.includes(c.mac)) Object.assign(c, { paused: false, blocked: false, until: undefined }); },
    "router/rules": ({ rules }) => {
      const of = (x) => homeRouter.clients.find((c) => c.mac === x.device || c.ip === x.device);
      for (const x of homeRouter.rules || []) if (of(x)?.rule) Object.assign(of(x), { paused: false, blocked: false, rule: false });
      homeRouter.rules = rules.map((x) => ({ ...x, state: !x.on ? "off" : of(x) ? "on" : "wait" }));
      for (const x of rules) if (x.on && of(x)) Object.assign(of(x), { paused: true, blocked: true, rule: true, until: undefined });
    },
    "router/group": ({ group }) => { homeRouter.group = group; for (const c of homeRouter.clients) c.group = group.devices.includes(c.mac); },
    "router/device": ({ mac, name, group }) => { Object.assign(homeRouter.clients.find((c) => c.mac === mac), { name, given: name, group, new: false }); kids(homeRouter); },
    "router/send": async ({ all, devices }) => {
      await later(700);
      homeRouter.sending = { all, devices, set: true, ...homeRouter.sending && !homeRouter.sending.trial ? {} : { trial: new Date(now() + 18e4).toISOString() } };
      const ips = homeRouter.clients.filter((c) => c.ip && !c.self && (all || devices.includes(c.mac))).map((c) => c.ip);
      setTimeout(() => { if (host.home.on) host.home.devices = ips.map((ip) => ({ ip, works: true })); }, 5000);
    },
    "router/keep": async () => { await later(400); delete homeRouter.sending?.trial; },
    "router/back": async () => { await later(400); delete homeRouter.sending; if (host.home) host.home.devices = []; },
    "router/vpn": async ({ name, file, all, devices }) => {
      await later(1200);
      const old = homeRouter.vpn;
      homeRouter.vpn = { name: file ? name : old.name, all, devices, known: true, works: !file, ...file ? { trial: new Date(now() + 18e4).toISOString() } : {} };
      if (file) setTimeout(() => { if (homeRouter.vpn) homeRouter.vpn.works = true; }, 4000);
    },
    "router/vpnlook": () => {},
    "router/vpnkeep": async () => { await later(400); delete homeRouter.vpn?.trial; },
    "router/vpnend": async () => { await later(600); delete homeRouter.vpn; },
    "program/save": (p) => ({ id: save(state.programs, { running: 0, ...p }) }),
    "program/remove": ({ id }) => { state.programs = state.programs.filter((p) => p.id !== id); },
    "host/program": async ({ id }) => { await later(500); find(state.programs, id).running = 1; },
    "host/apps": () => apps.map(([name, command, browser]) => ({ name, command, browser: browser === true })),
    "host/appicons": () => Object.fromEntries(apps.map(([, command, , color, d]) => [command, icon(color, d)])),
    "host/send": ({ net, host: to }) => {
      if (!to) sorry(); // a link needs a real file
      state.files.unshift({ id: "s" + now(), net, device: to.split(".")[0], name: L("photo.jpg", "фото.jpg"), size: 3.4e6, done: 3.4e6, state: "done", time: inDays(0) });
      return { count: 1 };
    },
    "file/forget": ({ id }) => { state.files = state.files.filter((f) => f.id !== id); },
    "host/shortcut": ({ id, enabled }) => { host.programs.shortcuts = host.programs.shortcuts.filter((x) => x !== id).concat(enabled ? id : []); },
    "host/forget": () => {},
    "host/lock": async ({ vpns: chosen }) => { await later(500); Object.assign(host.lock, { on: chosen.length > 0, vpns: chosen, open: 0 }); },
    "host/homelook": async () => { await later(700); return { mask: "255.255.255.0", gateway: "192.168.1.20", dns: "192.168.1.20", ip: "192.168.1.230" }; },
    "host/home": async ({ id }) => {
      await later(700);
      host.home = { supported: true, on: !!id, vpn: id, status: "works", numbers: { mask: "255.255.255.0", gateway: "192.168.1.20", dns: "192.168.1.20" }, devices: [] };
      if (id) setTimeout(() => { if (host.home.on && !homeRouter.sending) host.home.devices = [{ ip: "192.168.1.230", works: true }]; }, 6000);
    },
    "host/homewifi": () => ({ state: "ready", card: "Wi-Fi", name: "Netmost VPN", password: "k7mxp4hrtw2n", ...ownWiFi, qr: ownWiFi && window.demoQR }),
    "host/homewifiset": async ({ id, name, password }) => {
      await later(1500);
      ownWiFi = { name, password, made: true };
      host.home = { supported: true, on: true, wifi: true, vpn: id, status: "works", devices: [] };
      setTimeout(() => { if (host.home.wifi) host.home.devices = [{ ip: "192.168.177.20", works: true }]; }, 5000);
    },
    "host/homenames": ({ macs }) => { host.home.names = macs; },
    "visits/set": async ({ from, devices, days, agreed }) => {
      await later(700);
      if (!agreed) throw new Error("agreed");
      Object.assign(state.visits, { from, days, state: "on", since: inDays(0), read: new Date(now()).toISOString(), url: "http://192.168.1.20:24680/", devices: devices.map((d) => ({ ...d, since: inDays(0) })) });
    },
    "visits/off": () => { Object.assign(state.visits, { from: "", devices: [], state: "off", url: "" }); },
    "visits/clear": () => { visited.length = 0; },
    "visits/list": ({ day }) => ({ days: [day], rows: visited }),
    "visits/qr": sorry,
    "host/homefree": async ({ enabled }) => { await later(300); Object.assign(host.home, enabled ? { status: "open", open: Math.floor(Date.now() / 1000) + 3600 } : { status: "down", open: 0 }); },
    "host/lockfree": async ({ enabled }) => { await later(300); host.lock.open = enabled ? Math.floor(Date.now() / 1000) + 600 : 0; },
    "invite/save": (v) => {
      const old = find(state.invites, v.id);
      if (old) { old.expires = v.expires; return { id: v.id }; }
      return { id: save(state.invites, { ...v, listenPort: 41232, state: "on", url: v.via.startsWith("public:") ? "https://network-mesh.home-example.ts.net/example" : "http://network-mesh.home-example.ts.net:41232/example" }) };
    },
    "invite/remove": ({ id }) => { state.invites = state.invites.filter((v) => v.id !== id); },
    changes: async () => ({ uk: await file("CHANGELOG.md"), en: await file("CHANGELOG.en.md") }),
    notices: sorry, // the real list belongs to the installed program
    "invite/qr": sorry, // the window then shows the link alone
    "computers/find": async () => { await later(600); return [{ net: garage.net, node: "n1", name: garage.name, device: L("any code works in this demo", "у цій демонстрації підійде будь-який код"), version: "VERSION", known: state.computers.list.length > 0 }]; },
    "computers/pair": () => { state.computers.list = [garage]; return { id: garage.id }; },
    "computers/rename": ({ name }) => { garage.name = name; },
    "computers/remove": () => { state.computers.list = []; },
    "computers/share": ({ id }) => { state.computers.share = id; state.computers.link.state = id ? "on" : "off"; },
    "computers/code": () => ({ code: "12345678", until: new Date(now() + 6e5).toISOString() }),
    "computers/distrust": () => {},
    "mode/save": (m) => { save(state.modes, m); },
    "mode/remove": ({ id }) => { state.modes = state.modes.filter((m) => m.id !== id); },
    "mode/apply": ({ id }) => { const m = find(state.modes, id); for (const list of ["profiles", "bridges", "forwards", "sites"]) for (const x of state[list]) x.enabled = m[list].includes(x.id); if (m.vpns) for (const v of vpns) v.on = m.vpns.includes(v.id); },
    "host/mode": (m) => answers["mode/apply"](m),
    check: async ({ kind, id }) => { await later(300); return report(kind, id); },
    "check/all": async () => {
      await later(700);
      return [["apps", ""], ...[["profile", "profiles"], ["bridge", "bridges"], ["forward", "forwards"], ["site", "sites"]].flatMap(([k, l]) => state[l].filter((x) => x.enabled).map((x) => [k, x.id])), ...vpns.filter((v) => v.on).map((v) => ["profile", "if:" + v.devs[0]])].map(([k, id]) => report(k, id));
    },
    why: async ({ address, net }) => {
      const m = address.trim().match(/^(?:(https?):\/\/)?([^/:]+)(?::(\d+))?/i), name = m?.[2].toLowerCase(), port = +(m?.[3] || { http: 80, https: 443 }[m?.[1]] || 0);
      if (!m) sorry();
      const has = (p) => p.peers.some((d) => [d.name, d.dns, d.ips[0], d.addr].includes(name));
      const nets = [...state.profiles.filter(has).map((p) => p.id), ...state.devices.filter((d) => [d.host, d.name.toLowerCase()].includes(name)).map((d) => d.net)];
      const at = nets.includes(net) ? net : nets[0], out = { host: name, port, url: m[1] ? address.trim() : "", net: at || "", nets, open: [], steps: [] };
      if (!at) return { ...out, steps: [step("find", "missing", name, "fail")] };
      const p = find(state.profiles, at);
      if (p && p.state !== "on") return { ...out, steps: [step("net", "off", p.name, "fail")] };
      const d = p?.peers.find((x) => [x.name, x.dns, x.ips[0], x.addr].includes(name));
      return { ...out, ...await answers["check/device"]({ profile: at, host: d?.name || name, port }) };
    },
    "check/device": async ({ profile: p, host: name, port }) => {
      await later(400);
      const net = find(state.profiles, p);
      if (!net) return name ? { steps: [step("net", "on", vpnOf(p)?.name || p), step("path", "direct", "14"), ...(port ? [step("port", "open", String(port))] : [])] } : { steps: [step("net", "on", vpnOf(p)?.name || p), step("server", "answers")] };
      if (!name) return { steps: [step("net", "on", net.name)] };
      const d = net.peers.find((x) => [x.name, x.dns, x.ips[0]].includes(name));
      if (!d) return { steps: [step("net", "on", net.name), step("find", "missing", name, "fail")] };
      if (!d.online) return { steps: [step("net", "on", net.name), step("find", "found", d.dns), step("device", "offline", new Date(now() - 95 * 6e4).toISOString(), "fail")] };
      return { steps: [step("net", "on", net.name), step("find", "found", d.dns), step("path", d.direct ? "direct" : "relay", String(Math.round(ping(name).latencyMs)), d.direct ? "ok" : "warn"), ...(port ? [step("port", "open", String(port))] : [])] };
    },
    "host/vpn": async ({ id, enabled }) => { await later(500); find(vpns, id).on = enabled; delete host.watch[id]; },
    "host/vpnreturn": ({ id, enabled }) => { host.returns[id] = enabled; },
    "host/vpnleave": ({ id }) => { delete host.watch[id]; },
    "host/vpnimport": ({ name, text }) => { // only the form, because the demo opens no files
      if (!text) sorry();
      const id = "nm:" + now(), get = (k) => text.match(new RegExp("^" + k + " *= *(.+)$", "m"))?.[1] || "";
      vpns.push({ id, kind: "WireGuard", name, on: false, edit: true, devs: [] });
      settingsOf[id] = { id, kind: "WireGuard", name, auto: false, dns: [], routes: [], search: [], metric: -1, wireguard: { interface: name, addresses: [get("Address")], peerRoutes: true, peers: [{ publicKey: get("PublicKey"), endpoint: get("Endpoint"), allowedIPs: get("AllowedIPs").split(", "), keepAlive: 25 }] } };
      return { id };
    },
    "host/vpnnewkey": ({ fresh }) => ({ public: fresh ? "Vh4zN2sYqk0bTj8uWm3cRx7eLp1aGd5oKf9iQn6tXwE=" : "k3Jd8sLq2vYx5bNc7mTf0pRz4gHw6uEa9iOe1rXyWkM=" }),
    "host/vpnremove": ({ id }) => {
      vpns.splice(vpns.findIndex((v) => v.id === id), 1);
      state.bridges = state.bridges.filter((b) => b.from !== id && b.to !== id);
      state.devices = state.devices.filter((d) => d.net !== id);
      state.sites = state.sites.filter((s) => s.profile !== id);
    },
    "host/vpnlog": () => ({ lines: ["12:00:01 activation started", "12:00:02 connection activated"] }),
    "host/vpnget": ({ id }) => settingsOf[id],
    "host/vpnzt": ({ args: [what, id, on] = [] }) => { const n = find(ztNets, id); if (what === "join") sorry(); if (what === "leave") ztNets = ztNets.filter((x) => x !== n); else if (what) n[what] = on === "1"; return ztNets; },
    "host/login": ({ enabled }) => { host.login = enabled; },
    "host/service": ({ enabled }) => { host.service = enabled; },
    "host/browser": ({ enabled }) => { host.browser = enabled; },
    "host/update": () => {},
    "host/permit": () => {},
    open: ({ url }) => { if (/^https:\/\/github\.com\//.test(url)) window.open(url, "_blank", "noopener"); else sorry(); },
  };
  function follow() {
    settle();
    for (const p of state.profiles) [p.in, p.out] = p.state === "on" ? speedOf("n:" + p.id, now()) : [0, 0];
  }
  // The other computer can only do what needs no waiting, so nothing else sees its state.
  function onGarage(path, input) {
    if (!["state", "stats", "profile/enable", "bridge/save", "bridge/remove", "bridge/log"].includes(path)) sorry();
    const here = state;
    state = farState;
    try {
      const out = answers[path](input);
      follow();
      return structuredClone(out);
    } finally { state = here; }
  }
  const real = window.fetch.bind(window), file = async (name) => (await real(name)).text();
  window.fetch = async (url, options) => {
    const reply = (body, status = 200) => new Response(JSON.stringify(body ?? {}), { status, headers: { "Content-Type": "application/json" } });
    try {
      const path = String(url).replace(/^\/api\//, ""), input = options?.body ? JSON.parse(options.body) : {};
      if (path.startsWith("on/")) return reply(onGarage(path.split("/").slice(2).join("/"), input));
      const out = await (answers[path] || sorry)(input);
      follow();
      return reply(out);
    } catch (e) { return reply({ error: e.message }, 400); }
  };
})();
