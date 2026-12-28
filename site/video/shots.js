"use strict";
/* Pictures of the interface for the site and the README:
   node shots.js <built site> <output folder>
   It opens every page and fails if one has an error, so it is also the test of
   the demo: a change of the interface can need a change of try/demo.js. */
const { chromium } = require("playwright");
const http = require("http"), fs = require("fs"), path = require("path");
const [site, out] = process.argv.slice(2);
const TYPES = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" };
(async () => {
  const server = http.createServer((q, r) => {
    const name = path.normalize(decodeURIComponent(q.url.split("?")[0]).replace(/\/$/, "/index.html"));
    fs.readFile(path.join(site, name), (e, data) => { r.writeHead(e ? 404 : 200, { "Content-Type": TYPES[path.extname(name)] || "application/octet-stream" }); r.end(data); });
  }).listen(0, "127.0.0.1");
  await new Promise((r) => server.once("listening", r));
  const browser = await chromium.launch();
  for (const lang of ["en", "uk"]) {
    const page = await browser.newPage({ viewport: { width: 1100, height: 690 }, deviceScaleFactor: 2 });
    page.on("pageerror", (e) => { console.error(lang, e.message); process.exitCode = 1; });
    await page.clock.install({ time: new Date("2026-06-17T14:20:00") });
    await page.goto(`http://127.0.0.1:${server.address().port}/try/?lang=${lang}`);
    await page.addStyleTag({ content: "* { transition: none !important; }" });
    await page.waitForSelector("#nav-home");
    const shot = async (name) => {
      await page.clock.runFor(1700);
      await page.screenshot({ path: path.join(out, `${name}.${lang}.png`) });
    };
    await shot("overview");
    for (const button of await page.locator("#nav button").all()) {
      await button.click();
      await page.clock.runFor(1700);
      if (!await page.locator("main > .page, main > .split").count()) throw new Error("An empty page: " + await button.textContent());
    }
    await page.click("#nav-networks");
    await page.click(`[id="net-nm:office"]`);
    await shot("networks");
    await page.click(`[id="net-ts:"]`);
    await shot("official");
    await page.click("#nav-devices");
    await shot("devices");
    await page.evaluate(() => { deviceView = "files"; render(); });
    if (await page.locator(".list .item progress").count() !== 1) throw new Error("No files");
    await shot("files");
    await page.evaluate(() => { deviceView = "list"; render(); });
    // Pauses of the internet through the router.
    await page.evaluate(() => routerForm(null, "192.168.1.1"));
    await page.clock.runFor(1200);
    await page.fill("[name=password]", "example");
    await page.click("#dialog .actions .primary");
    await page.clock.runFor(1500);
    const pause = async (ip, choice) => {
      await page.click(`.devices.internet tr:has-text("${ip}") button.quiet:nth-last-child(2)`);
      if (choice === "shot") {
        await page.click(".times button:nth-child(4)");
        await shot("pause");
      } else await page.click(`.times button:nth-child(${choice})`);
      await page.click("#dialog .actions .primary");
      await page.clock.runFor(1500);
    };
    await pause("192.168.1.50", 2);
    await page.clock.runFor(4000); // the message goes away
    await pause("192.168.1.41", "shot");
    await page.clock.runFor(4000);
    if (await page.locator(".internet .pill.warn").count() !== 2) throw new Error("No pauses");
    await shot("router");
    await page.click(".router button:not(.quiet)");
    await shot("timetable");
    await page.keyboard.press("Escape");
    await page.click("#nav-bridges");
    await page.click(".choices button:nth-child(2)"); // the invitations
    if (!await page.locator(".list .item").count()) throw new Error("No invitations");
    await page.click(".choices button:last-child");
    await page.setViewportSize({ width: 1300, height: 830 }); // room for the whole map
    await shot("map");
    await page.setViewportSize({ width: 1100, height: 690 });
    await page.click("#nav-stats");
    await page.clock.runFor(500);
    await page.click(".choices button:nth-child(4)");
    await shot("statistics");
    await page.click(".foot button:first-of-type"); // what is saved
    await page.click("#dialog .saved summary");
    await page.waitForSelector("#dialog .saved tbody tr:nth-child(30)");
    await shot("saved");
    await page.keyboard.press("Escape");
    await page.click("#nav-check");
    await page.fill("#why-text", "photos:5000");
    await page.click(".why form button");
    await page.clock.runFor(1000);
    if (!await page.locator(".why .steps li").count()) throw new Error("No answer to why something does not work");
    await page.fill("#why-text", "laptop-mark:3389"); // it is off
    await page.click(".why form button");
    await page.clock.runFor(1000);
    await shot("why");
    // A program with a network of its own.
    await page.click("#nav-access");
    await page.evaluate(() => programForm());
    await page.clock.runFor(500);
    if (await page.locator(".apptiles img").count() < 5) throw new Error("No programs to choose from");
    await shot("programs");
    await page.click('.apptiles button:has-text("Firefox")');
    await page.click('.netcard:has([value="nm:office"])');
    await shot("program");
    await page.click("#dialog .actions .primary");
    await page.clock.runFor(4000);
    // No internet without a VPN.
    await page.locator("#lock").click();
    await page.click("#dialog .actions .primary");
    await page.clock.runFor(4000);
    if (await page.evaluate(() => lockState()) !== "down") throw new Error("The internet is not closed");
    await page.evaluate(() => { document.querySelector("main .page").scrollTop = 0; });
    await shot("lock");
    // Another computer in the same window.
    await page.click("#nav-settings");
    await page.evaluate(() => addComputer());
    await page.clock.runFor(1000);
    await page.fill("[name=code]", "12345678");
    await page.click("#dialog .actions .primary");
    await page.clock.runFor(1000);
    for (const button of await page.locator("#nav button").all()) {
      await button.click();
      await page.clock.runFor(3500);
      if (await page.evaluate(() => !far || !!farProblem)) throw new Error("No other computer: " + await button.textContent());
    }
    await page.close();
  }
  // "Try it" on a phone: every page fits, and Back leads from a network to the list.
  const phone = await browser.newPage({ viewport: { width: 360, height: 640 }, hasTouch: true, isMobile: true });
  phone.on("pageerror", (e) => { console.error("phone", e.message); process.exitCode = 1; });
  await phone.goto(`http://127.0.0.1:${server.address().port}/try/?lang=uk`);
  const fits = async (what) => {
    await phone.waitForTimeout(300);
    const wide = await phone.evaluate(() => [...document.querySelectorAll(".page, .side")].some((e) => e.scrollWidth > e.clientWidth + 1));
    if (wide) throw new Error("Too wide for a phone: " + what);
  };
  await phone.waitForSelector("#tabs button");
  for (const id of await phone.evaluate(() => MENU.filter(Boolean))) {
    await phone.tap("#tabs button:last-child");
    if (await phone.locator("#nav-" + id).isVisible()) await phone.tap("#nav-" + id);
    else await phone.evaluate((p) => go(p), id);
    await fits(id);
  }
  await phone.tap("#tabs button:nth-child(2)");
  await phone.tap("#net-home");
  await fits("a network");
  if (!await phone.locator("#back").isVisible()) throw new Error("The phone shows no details of a network");
  await phone.goBack();
  await phone.waitForSelector("#net-home", { state: "visible" });
  await browser.close();
  server.close();
})().catch((e) => { console.error(e); process.exit(1); });
