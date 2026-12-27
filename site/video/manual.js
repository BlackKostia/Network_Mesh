"use strict";
/* Pictures of the manual (pages/uk/manual): node manual.js <built site> <output folder>
   The computer's come from the demo, with networks of an ordinary home, and the
   phone's from the pages of the Android app, which this file answers. It fails
   when a step of the manual can no longer be done. The site keeps the pictures
   as WebP in pages/img/manual, 82 % quality. */
const { chromium } = require("playwright");
const http = require("http"), fs = require("fs"), path = require("path");
const [site, out] = process.argv.slice(2);
const android = path.join(__dirname, "../../android/app/src/main/assets/ui");
const TYPES = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".png": "image/png" };

function home({ state, vpns, systemNets, device }) { // runs in the page
  const [mine, other] = state.profiles;
  mine.peers = [device("home", "home-pc", "windows", "100.64.1.10", { files: true }), device("home", "olha-pc", "windows", "100.64.1.11"), device("home", "photos", "linux", "100.64.1.12"),
    device("home", "my-phone", "android", "100.64.1.13", { files: true }), device("home", "tv", "android", "100.64.1.14", { online: false, direct: false })];
  Object.assign(other, { name: "Батьки", alias: "parents", peers: [device("parents", "parents-pc", "windows", "100.64.2.10")] });
  state.profiles = [mine, other];
  state.bridges = state.bridges.slice(0, 1);
  Object.assign(state.bridges[0], { name: "Принтер для Ольги", from: "home", to: "if:wlan0", targetHost: "192.168.1.41", total: 12, bytes: 48e6 });
  state.forwards = [];
  state.sites = [];
  state.programs = [];
  state.reserves = [];
  state.devices = [{ id: "d1", name: "Офісний принтер", net: "nm:office", host: "10.20.0.40" }, { id: "d4", name: "Ігровий сервер", net: "if:ztexample1", host: "10.147.20.31" }];
  state.pins = ["home-pc", "photos"].map((name) => ({ net: "home", host: `${name}.home-example.ts.net`, name }));
  state.modes = [{ id: "m1", name: "Робота", profiles: [], bridges: [], forwards: [], sites: [], vpns: ["nm:office"] },
    { id: "m2", name: "Дім", profiles: ["home", other.id], bridges: ["b1"], forwards: [], sites: [], vpns: ["zt:"] }];
  vpns.splice(0, vpns.length, ...vpns.filter((v) => ["nm:office", "zt:"].includes(v.id)));
  systemNets.splice(0, systemNets.length, ...systemNets.filter((s) => ["wg0", "wlan0", "ztexample1"].includes(s.name)));
}

function phone() { // runs in the page
  const net = (id, name, kind, ip, peers, more) => ({ id, name, kind, alias: id, on: true, state: "on", ips: [ip], networks: [], in: 48e6, out: 9e6, peers: peers.map(([p, os, online = true], i) => ({ id: id + i, name: p, dns: `${p}.${id}.tsm`, addr: "198.18.0." + (ip.length + i), ips: ["100.64.1." + (10 + i)], os, online })), ...more });
  const state = {
    on: true, offline: false, zerotier: true, internet: "", conflicts: [], skip: [],
    nets: [net("home", "Дім", "tailscale", "100.64.1.21", [["home-pc", "windows"], ["olha-pc", "windows"], ["photos", "linux"], ["tv", "android", false]]),
      net("parents", "Батьки", "tailscale", "100.64.2.21", [["parents-pc", "windows"]]),
      net("office", "Офіс", "wireguard", "10.20.0.21", [], { canExit: true }), net("game", "Друзі", "zerotier", "10.147.20.21", [])],
    devices: [{ id: "d1", net: "game", name: "Ігровий сервер", host: "10.147.20.31", dns: "game.game.tsm", addr: "198.18.0.40" }],
  };
  const answers = { state, "phone.update": { version: "", auto: true }, ping: 24 };
  window.Android = { ask: (id, method) => setTimeout(() => answer(id, JSON.stringify({ ok: answers[method] ?? null })), 5) };
}

(async () => {
  const server = http.createServer((q, r) => {
    const name = path.normalize(decodeURIComponent(q.url.split("?")[0]).replace(/\/$/, "/index.html"));
    const file = name.startsWith("/phone/") ? path.join(android, name.slice(6)) : path.join(site, name);
    fs.readFile(file, (e, data) => { r.writeHead(e ? 404 : 200, { "Content-Type": TYPES[path.extname(name)] || "application/octet-stream" }); r.end(data); });
  }).listen(0, "127.0.0.1");
  await new Promise((r) => server.once("listening", r));
  const at = `http://127.0.0.1:${server.address().port}`, browser = await chromium.launch();
  const open = async (url, options, start) => {
    const page = await browser.newPage({ deviceScaleFactor: 2, bypassCSP: true, locale: "uk-UA", timezoneId: "Europe/Kyiv", ...options });
    page.setDefaultTimeout(8000);
    page.on("pageerror", (e) => { console.error(e.message); process.exitCode = 1; });
    await page.clock.install({ time: new Date("2026-06-17T17:20:00Z") });
    await page.addInitScript(start);
    await page.goto(at + url);
    await page.addStyleTag({ content: "* { transition: none !important; animation: none !important; caret-color: transparent !important; }" });
    await page.clock.runFor(1700);
    return page;
  };
  const file = (name) => ({ path: path.join(out, name + ".png") });

  await (async () => {
    const page = await open("/try/?lang=uk", { viewport: { width: 1000, height: 560 } }, `window.demoStart = ${home}`);
    const wait = (ms) => page.clock.runFor(ms);
    const dialog = async (name) => { await page.evaluate(() => document.activeElement?.blur()); await wait(300); await page.locator("#dialog").screenshot(file(name)); };
    const close = async () => { await page.evaluate(() => $("dialog").close()); await wait(300); };
    const save = async () => { await page.click("#dialog .actions .primary"); await wait(2500); };
    const menu = async (name) => { await page.locator("table.devices tbody tr", { hasText: name }).locator("button", { hasText: "⋯" }).click(); await wait(300); };

    await page.screenshot(file("overview"));
    await page.setViewportSize({ width: 1000, height: 900 });
    await page.click("#nav-networks");
    await page.locator("button", { hasText: /^Додати$/ }).first().click();
    await dialog("add");
    await page.locator("#dialog button", { hasText: "Обліковий запис Tailscale" }).click();
    await page.fill("#dialog [name=name]", "Дім");
    await close();

    await page.setViewportSize({ width: 1100, height: 640 });
    await page.click("#nav-devices");
    await wait(1700);
    await page.locator(".devices").first().waitFor();
    await page.locator("main select").first().selectOption({ label: "Дім" });
    await wait(1700);
    await page.screenshot(file("devices"));
    await page.setViewportSize({ width: 1000, height: 900 });
    await page.setViewportSize({ width: 1000, height: 560 });
    await menu("my-phone");
    await dialog("menu");
    await close();
    await page.setViewportSize({ width: 1000, height: 900 });
    await page.evaluate(() => linkFile());
    await dialog("file-link");
    await close();

    await page.click("#nav-bridges");
    await page.locator("button", { hasText: "Створити міст" }).first().click();
    await page.selectOption("[name=from]", "home");
    await page.selectOption("[name=to]", "if:wlan0");
    await page.fill("[name=listenPort]", "9100");
    await page.fill("[name=targetHost]", "192.168.1.41");
    await page.fill("[name=targetPort]", "9100");
    await page.fill("[name=name]", "Принтер для Ольги");
    await page.selectOption("[name=who]", "some");
    await page.locator("#dialog label", { hasText: "olha-pc" }).click();
    await page.setViewportSize({ width: 1000, height: 1100 });
    await dialog("bridge-form");
    await page.setViewportSize({ width: 1000, height: 640 });
    await close();
    await page.locator(".list .item").first().screenshot(file("bridge"));

    await page.click(".choices button:nth-child(2)");
    await page.locator("button", { hasText: "Запросити" }).first().click();
    await page.selectOption("[name=net]", "home");
    await page.fill("[name=address]", "http://photos:5000");
    await page.setViewportSize({ width: 1000, height: 1000 });
    await dialog("invite");
    await page.setViewportSize({ width: 1000, height: 640 });
    await close();

    // The internet of the children's devices.
    await page.click("#nav-devices");
    await page.locator("main select").first().selectOption({ label: "Усі мережі" });
    await page.locator("button", { hasText: "Додати роутер" }).first().click();
    await wait(1200);
    await page.fill("[name=password]", "example");
    await dialog("router-add");
    await save();
    await page.click('.devices.internet tr:has-text("192.168.1.41") button.quiet');
    await page.click(".times button:nth-child(4)");
    await dialog("pause");
    await save();
    await wait(4000);
    await page.setViewportSize({ width: 1100, height: 760 });
    await wait(500);
    await page.evaluate(() => { document.querySelector("main .page").scrollTop = 0; });
    await page.screenshot(file("router"));
    await page.click(".router button:not(.quiet)");
    await dialog("timetable");
    await close();

    await page.click("#nav-access");
    await page.setViewportSize({ width: 1000, height: 900 });
    await page.evaluate(() => programForm());
    await wait(1500);
    await page.locator(".apptiles button", { hasText: "Firefox" }).first().click();
    await page.locator(".netcard", { hasText: "Офіс" }).click();
    await dialog("program");
    await close();
    await page.setViewportSize({ width: 1000, height: 560 });

    await page.click("#nav-check");
    await page.fill("#why-text", "tv");
    await page.click(".why form button");
    await wait(1500);
    await page.addStyleTag({ content: ".why { padding: 20px !important; }" });
    await page.locator(".why").screenshot(file("why"));

    await page.setViewportSize({ width: 380, height: 560 });
    await page.evaluate(() => { document.body.classList.remove("phone"); $("tabs").remove(); setMini(true); });
    await wait(1700);
    await page.screenshot(file("quick"));
    await page.close();
  })();

  const page = await open("/phone/", { viewport: { width: 360, height: 640 }, isMobile: true, hasTouch: true }, phone);
  await page.screenshot(file("phone-networks"));
  await page.tap("#head button.icon");
  await page.screenshot(file("phone-add"));
  await page.tap("#head button.icon");
  await page.tap("#tabs button:nth-child(3)");
  await page.screenshot(file("phone-internet"));
  await browser.close();
  server.close();
})().catch((e) => { console.error(e); process.exit(1); });
