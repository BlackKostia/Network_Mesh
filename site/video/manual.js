"use strict";
/* Pictures of the manual: node manual.js <built site> <output folder> [language]
   The computer's come from the demo, with networks of an ordinary home, and the
   phone's from the pages of the Android app, which this file answers. It fails
   when a step of the manual can no longer be done. The site keeps the pictures
   as WebP in pages/img/manual, 82 % quality. Names of the invented things are
   here in English and Ukrainian, controls are found by the texts of the program. */
const { chromium } = require("playwright");
const http = require("http"), fs = require("fs"), path = require("path");
const [site, out, lang = "en"] = process.argv.slice(2);
const N = (en, uk) => lang === "uk" ? uk : en;
const android = path.join(__dirname, "../../android/app/src/main/assets/ui");
const ICONS = {
  bank: ["#3d6b4f", "M4 10l8-5 8 5zM6 10v7M10 10v7M14 10v7M18 10v7M4 19h16"],
  firefox: ["#c2541b", "M12 4a8 8 0 1 0 0 16 8 8 0 0 0 0-16M4 12h16M12 4c5 5 5 11 0 16M12 4c-5 5-5 11 0 16"],
  mail: ["#2c5aa0", "M4 7h16v11H4zM4 7l8 6 8-6"],
  photos: ["#7a5195", "M4 6h16v12H4zM5 17l5-6 4 4 2-2 4 4"],
  telegram: ["#2481a8", "M5 6h14v9h-8l-4 4v-4H5z"],
  tv: ["#3b4a63", "M4 6h16v10H4zM9 20h6"],
};
const TYPES = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" };

function home({ state, vpns, systemNets, device, homeRouter }) { // runs in the page
  window.manualRouter = homeRouter;
  const [mine, other] = state.profiles;
  mine.peers = [device("home", "home-pc", "windows", "100.64.1.10", { files: true }), device("home", "olha-pc", "windows", "100.64.1.11"), device("home", "photos", "linux", "100.64.1.12"),
    device("home", "my-phone", "android", "100.64.1.13", { files: true }), device("home", "tv", "android", "100.64.1.14", { online: false, direct: false })];
  Object.assign(other, { name: N("Parents", "Батьки"), alias: "parents", peers: [device("parents", "parents-pc", "windows", "100.64.2.10")] });
  state.profiles = [mine, other];
  state.bridges = state.bridges.slice(0, 1);
  Object.assign(state.bridges[0], { name: N("Printer for Olha", "Принтер для Ольги"), from: "home", to: "if:wlan0", targetHost: "192.168.1.41", total: 12, bytes: 48e6 });
  state.forwards = [];
  state.sites = [];
  state.programs = [];
  state.reserves = [];
  state.devices = [{ id: "d1", name: N("Office printer", "Офісний принтер"), net: "nm:office", host: "10.20.0.40" }, { id: "d4", name: N("Game server", "Ігровий сервер"), net: "if:ztexample1", host: "10.147.20.31" }];
  state.pins = ["home-pc", "photos"].map((name) => ({ net: "home", host: `${name}.home-example.ts.net`, name }));
  state.modes = [{ id: "m1", name: N("Work", "Робота"), profiles: [], bridges: [], forwards: [], sites: [], vpns: ["nm:office"] },
    { id: "m2", name: N("Home", "Дім"), profiles: ["home", other.id], bridges: ["b1"], forwards: [], sites: [], vpns: ["zt:"] }];
  vpns.splice(0, vpns.length, ...vpns.filter((v) => ["nm:office", "nm:trip", "zt:"].includes(v.id)));
  systemNets.splice(0, systemNets.length, ...systemNets.filter((s) => ["wg0", "wlan0", "ztexample1"].includes(s.name)));
}

function phone() { // runs in the page
  const net = (id, name, kind, ip, peers, more) => ({ id, name, kind, alias: id, on: true, state: "on", ips: [ip], networks: [], in: 48e6, out: 9e6, peers: peers.map(([p, os, online = true], i) => ({ id: id + i, name: p, dns: `${p}.${id}.tsm`, addr: "198.18.0." + (ip.length + i), ips: ["100.64.1." + (10 + i)], os, online })), ...more });
  const state = {
    on: true, offline: false, zerotier: true, internet: "", conflicts: [], skip: ["bank"], apps: { telegram: "trip", firefox: "office" },
    nets: [net("home", N("Home", "Дім"), "tailscale", "100.64.1.21", [["home-pc", "windows"], ["olha-pc", "windows"], ["photos", "linux"], ["tv", "android", false]]),
      net("parents", N("Parents", "Батьки"), "tailscale", "100.64.2.21", [["parents-pc", "windows"]]),
      net("office", N("Office", "Офіс"), "wireguard", "10.20.0.21", [], { canExit: true }), net("trip", N("VPN for trips", "VPN для подорожей"), "wireguard", "10.60.0.21", [], { canExit: true }), net("game", N("Friends", "Друзі"), "zerotier", "10.147.20.21", [])],
    devices: [{ id: "d1", net: "game", name: N("Game server", "Ігровий сервер"), host: "10.147.20.31", dns: "game.game.tsm", addr: "198.18.0.40" }],
  };
  const links = [{ kind: "wifi", dev: "wlan0", state: "main", ips: ["192.168.1.23/24"], router: "192.168.1.1", dns: ["192.168.1.1"], metered: false },
    { kind: "mobile", state: "idle" }];
  const answers = { state, "phone.links": links, "phone.update": { version: "", auto: true }, ping: 24,
    "phone.apps": [["bank", N("Bank", "Банк")], ["firefox", "Firefox"], ["photos", N("Gallery", "Галерея")], ["mail", N("Mail", "Пошта")], ["telegram", "Telegram"], ["tv", N("Television", "Телебачення")]].map(([id, name]) => ({ id, name })) };
  window.Android = { ask: (id, method) => setTimeout(() => answer(id, JSON.stringify({ ok: answers[method] ?? null })), 5) };
}

(async () => {
  const server = http.createServer((q, r) => {
    const name = path.normalize(decodeURIComponent(q.url.split("?")[0]).replace(/\/$/, "/index.html"));
    const app = name.match(/^\/phone\/icon\/(\w+)$/);
    if (app) { // drawn here, they are not the programs' own
      const [color, d] = ICONS[app[1]];
      r.writeHead(200, { "Content-Type": "image/svg+xml" });
      return r.end(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><rect width="24" height="24" rx="6" fill="${color}"/><path transform="translate(3 3) scale(.75)" fill="none" stroke="#fff" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" d="${d}"/></svg>`);
    }
    const file = name.startsWith("/phone/") ? path.join(android, name.slice(6)) : path.join(site, name);
    fs.readFile(file, (e, data) => { r.writeHead(e ? 404 : 200, { "Content-Type": TYPES[path.extname(name)] || "application/octet-stream" }); r.end(data); });
  }).listen(0, "127.0.0.1");
  await new Promise((r) => server.once("listening", r));
  const at = `http://127.0.0.1:${server.address().port}`, browser = await chromium.launch();
  const open = async (url, options, start) => {
    const page = await browser.newPage({ deviceScaleFactor: 2, bypassCSP: true, locale: { en: "en-GB", uk: "uk-UA" }[lang] || lang, timezoneId: "Europe/Kyiv", ...options });
    page.setDefaultTimeout(8000);
    page.on("pageerror", (e) => { console.error(e.message); process.exitCode = 1; });
    await page.clock.install({ time: new Date("2026-06-17T17:20:00Z") });
    await page.addInitScript(`window.N = (en, uk) => ${lang === "uk"} ? uk : en;\n`); // for the functions above
    await page.addInitScript(start);
    await page.goto(at + url);
    await page.addStyleTag({ content: "* { transition: none !important; animation: none !important; caret-color: transparent !important; }" });
    await page.clock.runFor(1700);
    return page;
  };
  const file = (name) => ({ path: path.join(out, `${name}.${lang}.png`) });
  // The program draws its pages anew every second and a half. When that happens in
  // the middle of a picture, its element is gone, and the new one is taken.
  const picture = async (element, name, tries = 5) => {
    try { await element.screenshot(file(name)); } catch (e) {
      if (tries < 2 || !/not attached/.test(e.message)) throw e;
      await picture(element, name, tries - 1);
    }
  };

  await (async () => {
    const page = await open(`/try/?lang=${lang}`, { viewport: { width: 1000, height: 760 } }, `window.demoStart = ${home}`);
    const wait = (ms) => page.clock.runFor(ms);
    const says = (key) => page.evaluate((k) => t(k), key), exactly = async (key) => new RegExp(`^${await says(key)}$`);
    const dialog = async (name) => { await page.evaluate(() => document.activeElement?.blur()); await wait(300); await picture(page.locator("#dialog"), name); };
    const close = async () => { await page.evaluate(() => $("dialog").close()); await wait(300); };
    const save = async () => { await page.click("#dialog .actions .primary"); await wait(2500); };
    const menu = async (name) => { await page.locator("table.devices tbody tr", { hasText: name }).locator("button", { hasText: "⋯" }).click(); await wait(300); };

    await page.screenshot(file("overview"));
    await page.setViewportSize({ width: 1000, height: 900 });
    await page.click("#nav-networks");
    await page.locator("button", { hasText: await exactly("add") }).first().click();
    await dialog("add");
    await page.locator("#dialog button", { hasText: await says("ad_ts") }).click();
    await page.fill("#dialog [name=name]", N("Home", "Дім"));
    await close();

    await page.setViewportSize({ width: 1100, height: 640 });
    await page.click("#nav-devices");
    await wait(1700);
    await page.locator(".devices").first().waitFor();
    await page.locator("main select").first().selectOption({ label: N("Home", "Дім") });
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
    await page.locator("button", { hasText: await says("add_bridge") }).first().click();
    await page.selectOption("[name=thing]", { label: await says("nb_typed") });
    await page.fill("[name=targetHost]", "192.168.1.41");
    await page.selectOption("[name=where]", "if:wlan0");
    await page.locator("#dialog .choices button", { hasText: await exactly("nb_printer") }).click();
    await page.selectOption("[name=from]", "home");
    await page.locator("#dialog summary").click();
    await wait(300);
    await page.selectOption("[name=who]", "some");
    await wait(300);
    await page.locator("#dialog .picks label", { hasText: "olha-pc" }).click();
    await page.fill("[name=name]", N("Printer for Olha", "Принтер для Ольги"));
    await page.fill("[name=listenPort]", "9100"); // the finished one has it already
    await page.setViewportSize({ width: 1000, height: 1500 });
    await page.evaluate(() => { $("dialog").scrollTop = 0; });
    await dialog("bridge-form");
    await page.setViewportSize({ width: 1000, height: 640 });
    await close();
    await picture(page.locator(".list .item").first(), "bridge");

    await page.click(".choices button:nth-child(2)");
    await page.locator("button", { hasText: await says("n_add") }).first().click();
    await page.selectOption("[name=net]", "home");
    await page.fill("[name=address]", "http://photos:5000");
    await page.setViewportSize({ width: 1000, height: 1000 });
    await dialog("invite");
    await page.setViewportSize({ width: 1000, height: 640 });
    await close();

    // The internet of the children's devices.
    await page.click("#nav-house");
    await page.locator("button", { hasText: await says("rt_add") }).first().click();
    await wait(1200);
    await page.fill("[name=password]", "example");
    await dialog("router-add");
    await save();
    await page.click('.devices.internet tr:has-text("192.168.1.41") button.quiet:nth-last-child(2)');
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

    // A VPN for the television, later with another router.
    // What the menu of a device says about the ways, with two routers.
    const ways = async (picture) => {
      await page.evaluate(async (tv) => { host.os = "linux"; await deviceWays(allDevices().find((d) => d.name === tv)); }, N("Living room TV", "Телевізор у вітальні"));
      await dialog(picture);
      await close();
    };
    await page.setViewportSize({ width: 1000, height: 1000 });
    await page.evaluate(async () => { Object.assign(manualRouter, { kind: "tpcgi", model: "TL-WR845N" }); await refresh(true); });
    await wait(2500);
    await ways("home-device");
    await page.evaluate(() => { Object.assign(manualRouter, { kind: "openwrt", model: "OpenWrt" }); manualRouter.traits.send = manualRouter.traits.vpn = true; });
    await wait(2500);
    await ways("home-device-auto");
    await page.setViewportSize({ width: 1100, height: 640 });
    await page.evaluate(() => api("host/vpn", { id: "nm:trip", enabled: true }));
    await wait(4000);
    await page.evaluate(() => refresh(true));
    await page.locator("main .choices button", { hasText: await says("ho_vpn") }).click();
    await page.locator("button", { hasText: await says("hv_start") }).click();
    await page.locator("#dialog label", { hasText: N("VPN for trips", "VPN для подорожей") }).click();
    await page.click("#dialog .actions .primary");
    await wait(300);
    await page.setViewportSize({ width: 1000, height: 1000 });
    await dialog("home-ways");
    await page.click("#dialog .actions .primary");
    for (let i = 0; i < 20 && !await page.locator("#dialog .typein").count(); i++) await wait(500);
    await page.setViewportSize({ width: 1000, height: 1000 });
    await dialog("home-numbers");
    await wait(9000);
    await close();
    await page.setViewportSize({ width: 1100, height: 640 });
    await wait(1700);
    await page.evaluate(() => { document.querySelector("main .page").scrollTop = 0; });
    await page.screenshot(file("home"));
    // The sites that this device opens.
    await page.locator("main .choices button", { hasText: await says("ho_sites") }).click();
    await page.evaluate((name) => { const was = shareDevice; shareDevice = (d) => ({ ...was(d), name }); sitesForm("home"); }, N("Sophie's tablet", "Планшет Марійки"));
    await page.setViewportSize({ width: 1000, height: 1000 });
    await page.locator("#dialog .who label").first().click();
    await dialog("sites-on");
    await page.locator("#dialog [name=agreed]").check();
    await page.click("#dialog .actions .primary");
    await page.locator("#dialog .wifi").waitFor(); // the page for the family
    await close();
    await page.setViewportSize({ width: 1100, height: 640 });
    await wait(6000);
    await page.screenshot(file("sites"));
    await page.evaluate(async () => { await api("visits/off", {}); await refresh(true); openHouse("vpn"); });
    await wait(1700);
    await page.evaluate(() => setSharing(""));
    await wait(2000);
    await page.locator("button", { hasText: await says("hv_start") }).click();
    await save();
    await page.locator("#dialog label", { hasText: await says("hv_w_router") }).click();
    await page.click("#dialog .actions .primary");
    await wait(300);
    await page.locator("#dialog .who label", { hasText: N("Living room TV", "Телевізор у вітальні") }).click();
    await dialog("home-who");
    await page.click("#dialog .actions .primary");
    for (let i = 0; i < 20 && !await page.locator("#dialog .note").count(); i++) await wait(500);
    await wait(9000);
    await dialog("home-trial");
    await save();
    await wait(1700);
    await page.evaluate(() => { document.querySelector("main .page").scrollTop = 0; });
    await page.screenshot(file("home-router"));
    await page.evaluate(async () => { await api("router/back", {}); await setSharing(""); await refresh(true); });
    await wait(1500);
    await page.evaluate(() => routerVPNForm(state.routers[0]));
    await page.locator("#dialog .who label", { hasText: N("Living room TV", "Телевізор у вітальні") }).click();
    await page.setInputFiles("#dialog input[type=file]", { name: N("Trips.conf", "Подорожі.conf"), mimeType: "text/plain", buffer: Buffer.from("[Interface]") });
    await page.setViewportSize({ width: 1000, height: 1100 });
    await dialog("home-file");
    await page.click("#dialog .actions .primary");
    for (let i = 0; i < 20 && !await page.locator("#dialog .note.good").count(); i++) await wait(500);
    await save();
    await page.setViewportSize({ width: 1100, height: 640 });
    await wait(1700);
    await page.evaluate(() => { document.querySelector("main .page").scrollTop = 0; });
    await page.screenshot(file("home-held"));
    await page.evaluate(async () => { await api("router/vpnend", {}); await api("host/vpn", { id: "nm:trip", enabled: false }); });
    await wait(4000);

    await page.evaluate(async () => { host.os = "linux"; wifiForm("nm:trip", await api("host/homewifi", {})); });
    await page.setViewportSize({ width: 1000, height: 1000 });
    await dialog("home-wifi");
    await close();

    await page.click("#nav-access");
    await page.setViewportSize({ width: 1000, height: 900 });
    await page.evaluate(() => programForm());
    await wait(1500);
    await page.locator(".apptiles button", { hasText: "Firefox" }).first().click();
    await page.locator(".netcard", { hasText: N("Office", "Офіс") }).click();
    await dialog("program");
    await close();

    // Two VPNs side by side: what goes through which.
    await page.evaluate(() => togetherForm(host.vpn.vpns.filter((x) => ["nm:office", "nm:trip"].includes(x.id))));
    await wait(1000);
    await page.locator("#dialog button", { hasText: await says("g_add") }).click();
    await page.locator("#dialog .apptiles button", { hasText: "Firefox" }).first().click();
    await wait(300);
    await dialog("together");
    await close();

    // No internet without a VPN: first the choice, then how it looks while the VPN is off.
    await page.locator("#lock").click();
    await dialog("lock-choose");
    await save();
    await wait(4000);
    await picture(page.locator(".way", { has: page.locator("#lock") }), "lock");
    await page.evaluate(() => setLock([]));
    await page.setViewportSize({ width: 1000, height: 560 });

    await page.click("#nav-check");
    await page.fill("#why-text", "tv");
    await page.click(".why form button");
    await wait(1500);
    await page.addStyleTag({ content: ".why { padding: 20px !important; }" });
    await picture(page.locator(".why"), "why");

    await page.click("#nav-settings");
    await page.locator("#set-expert").click();
    await wait(8000); // the message goes away
    await page.addStyleTag({ content: "section:has(#set-expert) { padding: 20px !important; }" });
    await picture(page.locator("section, .card, .box", { has: page.locator("#set-expert") }).last(), "advanced");
    await page.evaluate(() => setExpert(false));
    await wait(1700);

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
  await page.locator("button", { hasText: await page.evaluate(() => t("apps_link")) }).tap();
  await page.locator("button.row", { hasText: "Telegram" }).waitFor();
  await page.screenshot(file("phone-apps"));
  await browser.close();
  server.close();
})().catch((e) => { console.error(e); process.exit(1); });
