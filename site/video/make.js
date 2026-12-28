"use strict";
/* Films the demo of the interface: node make.js <built site> <output folder> [en|uk]
   Needs playwright and ffmpeg. With PREVIEW=1 it takes a few small frames of
   every scene instead. Time stands still between frames, so the result does not
   depend on the speed of the computer. */
const { chromium } = require("playwright");
const { spawn, execFileSync } = require("child_process");
const fs = require("fs"), http = require("http"), path = require("path");

const [site, out, lang = "en"] = process.argv.slice(2);
const FPS = 30, W = 1100, H = 656, SCALE = 1488 / 1100, LEFT = 216, TOP = 152;
const preview = !!process.env.PREVIEW;
const T = (en, uk) => lang === "uk" ? uk : en;
const ease = (x) => x < .5 ? 4 * x ** 3 : 1 - (2 - 2 * x) ** 3 / 2;
const mix = (a, b, x) => a + (b - a) * x;

const scenes = {
  async start(s) {
    await s.card(`<img src="/icon.svg"><h1>Netmost</h1><p>${T("All your networks in one window", "Усі ваші мережі в одному вікні")}</p>`, 2.6);
  },
  async overview(s) {
    await s.caption(T("Tailscale, WireGuard, OpenVPN and ZeroTier side by side", "Tailscale, WireGuard, OpenVPN і ZeroTier поруч"));
    await s.wait(2);
    await s.zoom(".tile:nth-child(1)", 1.233);
    await s.click(`[id="home-nm:client"]`);
    await s.wait(2.2);
  },
  async networks(s) {
    await s.page("networks");
    await s.caption(T("Every network shows its devices and what goes through it", "Для кожної мережі видно пристрої й усе, що йде через неї"));
    await s.wait(.6);
    await s.click(`[id="net-nm:office"]`);
    await s.wait(3);
  },
  async devices(s) {
    await s.page("devices");
    await s.caption(T("The devices of all networks in one list", "Пристрої всіх мереж в одному списку"));
    await s.wait(1.6);
    await s.type("#search", "printer");
    await s.click("table.devices tbody tr:nth-child(1) td:last-child button:first-child");
    await s.wait(2.4);
  },
  async bridge(s) {
    await s.page("bridges");
    await s.caption(T("Want to share something with another network? Build a bridge", "Хочете поділитися чимось з іншою мережею? Побудуйте міст"));
    await s.wait(1);
    await s.click(".head button.primary");
    await s.wait(.3);
    await s.choose("[name=thing]", await s.option("[name=thing]", "films"));
    await s.wait(.5);
    await s.click("#dialog .choices button:nth-child(5)");
    await s.type("[name=ports]", "8096");
    await s.choose("[name=from]", "lab");
    await s.wait(1.2);
    await s.click("#dialog .actions .primary");
    await s.caption(T("Friends can open the films at your home, and nothing else", "Друзі відкриють фільми у вас удома, і більше нічого"));
    await s.wait(2.6);
    await s.click(".choices button:last-child");
    await s.caption(T("The map shows what leads where", "Карта показує, що куди веде"));
    await s.wait(.8);
    await s.scroll("bridgesmap", 1.2);
    await s.wait(2);
  },
  async pause(s) {
    await s.page("house");
    await s.caption(T("Turn off the children's internet at night, through your router", "Вимкніть дітям інтернет на ніч через свій роутер"));
    await s.wait(.6);
    await s.click(".router button:not(.quiet)");
    await s.wait(1.4);
    await s.type("[name=password]", "example");
    await s.click("#dialog .actions .primary");
    await s.wait(1.8);
    await s.click(`.devices.internet tr:has-text("192.168.1.41") button.quiet:nth-last-child(2)`);
    await s.wait(.5);
    await s.click(".times button:nth-child(4)");
    await s.wait(.7);
    await s.click("#dialog .actions .primary");
    await s.caption(T("This phone has no internet until morning, the others do", "Цей телефон без інтернету до ранку, решта пристроїв з ним"));
    await s.wait(2.8);
  },
  async check(s) {
    await s.page("check");
    await s.caption(T("Something does not open? See where the connection breaks", "Щось не відкривається? Видно, де обривається шлях"));
    await s.wait(.8);
    await s.zoom(".why", 1.2, .5);
    await s.type("#why-text", "laptop-mark:3389");
    await s.click(".why form button");
    await s.wait(2.8);
  },
  async program(s) {
    await s.page("access");
    await s.caption(T("Give one program its own network", "Дайте одній програмі власну мережу"));
    await s.wait(.6);
    await s.click(`main button:text-is("${T("Add program", "Додати програму")}")`);
    await s.wait(1.2);
    await s.click('.apptiles button:has-text("Firefox")');
    await s.wait(.6);
    await s.click('.netcard:has([value="nm:office"]) input');
    await s.caption(T("Everything else on the computer goes the usual way", "Усе інше на комп'ютері працює як завжди"));
    await s.wait(1.6);
    await s.click("#dialog .actions .primary");
    await s.wait(1.6);
  },
  async stats(s) {
    await s.page("stats", 1.5);
    await s.caption(T("Speed and traffic of every network, stored only on your computer", "Швидкість і трафік кожної мережі, лише на вашому комп'ютері"));
    await s.wait(1.8);
    await s.click(".choices button:nth-child(4)");
    await s.wait(2.4);
  },
  async end(s) {
    await s.card(`<img src="/icon.svg"><p>${T("Free and open source", "Безкоштовна, з відкритим кодом")}</p><p class="small">${T("For Linux, Windows, macOS and Android", "Для Linux, Windows, macOS й Android")}</p><p>github.com/BlackKostia/Network_Mesh</p>`, 4);
  },
};

async function film(browser, port, name) {
  const page = await browser.newPage({ viewport: { width: 1920, height: 1080 } });
  await page.clock.install({ time: new Date("2026-06-17T14:20:00") });
  await page.goto(`http://127.0.0.1:${port}/stage.html`);
  await page.evaluate((src) => new Promise((done) => { ui.onload = done; ui.src = src; }), `/try/?lang=${lang}`);
  const ui = page.frames().find((f) => f.url().includes("/try/"));
  await ui.addStyleTag({ content: "* { transition: none !important; caret-color: transparent; }" });
  await page.clock.runFor(200);
  await ui.waitForSelector("#nav-home");

  const file = path.join(out, `${name}.${lang}.mp4`);
  const video = preview ? null : spawn("ffmpeg", ["-loglevel", "error", "-y", "-f", "image2pipe", "-c:v", "mjpeg", "-framerate", FPS, "-i", "-",
    "-vf", "scale=out_color_matrix=bt709:out_range=tv,format=yuv420p", "-c:v", "libx264", "-preset", "medium", "-crf", "20", "-colorspace", "bt709", "-color_primaries", "bt709", "-color_trc", "bt709", file], { stdio: ["pipe", "inherit", "inherit"] });
  let n = 0;
  const v = { x: 1500, y: 900, cam: { k: 1, x: 0, y: 0 }, ring: 0, caption: "", capAt: 0, card: 0 };
  async function frame() {
    n++;
    await page.clock.runFor(n % 3 ? 33 : 34);
    await page.evaluate(([v, SCALE, LEFT, TOP]) => {
      const el = (id) => document.getElementById(id);
      el("ui").style.transform = `translate(${-v.cam.x}px, ${-v.cam.y}px) scale(${SCALE * v.cam.k})`;
      el("cursor").style.transform = `translate(${v.x - 5}px, ${v.y - 3}px)`;
      el("ring").style.transform = `translate(${v.x}px, ${v.y}px) scale(${1.3 - v.ring * .8})`;
      el("ring").style.opacity = v.ring;
      if (el("caption").textContent !== v.caption) el("caption").textContent = v.caption;
      el("caption").style.opacity = v.capAt;
      el("card").style.opacity = v.card;
    }, [v, SCALE, LEFT, TOP]);
    if (preview && n % 24 !== 1) return;
    const shot = await page.screenshot({ type: "jpeg", quality: 94 });
    if (preview) fs.writeFileSync(path.join(out, `${name}-${String(n).padStart(4, "0")}.jpg`), shot);
    else if (!video.stdin.write(shot)) await new Promise((r) => video.stdin.once("drain", r));
  }
  const over = async (sec, step) => { const all = Math.round(sec * FPS); for (let i = 1; i <= all; i++) { await step?.(i / all); await frame(); } };
  // where finds the middle of something in the program, as it is on the stage.
  async function where(sel) {
    const b = await ui.locator(sel).first().evaluate((e) => { const r = e.getBoundingClientRect(); return { x: r.x + r.width / 2, y: r.y + r.height / 2, w: r.width, h: r.height }; });
    const k = SCALE * v.cam.k;
    return { ...b, sx: LEFT + b.x * k - v.cam.x, sy: TOP + b.y * k - v.cam.y };
  }
  const s = {
    wait: (sec) => over(sec),
    async caption(text) {
      if (v.caption) await over(.15, (x) => { v.capAt = 1 - x; });
      v.caption = text;
      await over(.25, (x) => { v.capAt = x; });
    },
    async card(html, sec) {
      await page.evaluate((h) => { card.innerHTML = h; }, html);
      v.card = 1;
      if (name === "end") await over(.4, (x) => { v.card = x; });
      await over(sec);
      if (name === "start") await over(.5, (x) => { v.card = 1 - x; });
    },
    async page(id, sec = 0) { await ui.evaluate((id) => document.getElementById("nav-" + id).click(), id); await page.clock.runFor(200 + sec * 1000); },
    async zoom(sel, k, sec = .8) {
      const from = { ...v.cam };
      let to = { k, x: 0, y: 0 };
      if (sel) {
        const b = await where(sel), clamp = (at, size) => Math.max(0, Math.min(at * SCALE * k - size * SCALE / 2, size * SCALE * (k - 1)));
        to = { k, x: clamp(b.x, W), y: clamp(b.y, H) };
      }
      await over(sec, (x) => { for (const i of ["k", "x", "y"]) v.cam[i] = mix(from[i], to[i], ease(x)); });
    },
    async scroll(name, sec) {
      const box = ui.locator(`[data-scroll="${name}"]`), end = await box.evaluate((e) => e.scrollHeight - e.clientHeight);
      await over(sec, (x) => box.evaluate((e, y) => { e.scrollTop = y; }, end * ease(x)));
    },
    async move(sel) {
      const b = await where(sel), { x, y } = v;
      await over(Math.min(.75, .3 + Math.hypot(b.sx - x, b.sy - y) / 2200), (t) => { v.x = mix(x, b.sx, ease(t)); v.y = mix(y, b.sy, ease(t)); });
    },
    async press(run) { v.ring = 1; await run(); await over(.3, (x) => { v.ring = 1 - x; }); },
    async click(sel) { await s.move(sel); await s.press(() => ui.locator(sel).first().evaluate((e) => e.click())); },
    async choose(sel, value) {
      await s.move(sel);
      await s.press(() => ui.locator(sel).first().evaluate((e, value) => { e.focus(); e.value = value; e.dispatchEvent(new Event("change", { bubbles: true })); }, value));
    },
    option: (sel, text) => ui.locator(`${sel} option`, { hasText: text }).first().getAttribute("value"),
    async type(sel, text) {
      await s.move(sel);
      await s.press(() => ui.locator(sel).first().evaluate((e) => e.focus()));
      for (const c of text) {
        await ui.locator(sel).first().evaluate((e, c) => { e.value += c; e.dispatchEvent(new Event("input", { bubbles: true })); }, c);
        await over(.07);
      }
    },
  };
  await scenes[name](s);
  if (video) { video.stdin.end(); await new Promise((r) => video.on("close", r)); }
  await page.close();
  console.log(name, (n / FPS).toFixed(1) + " s");
}

(async () => {
  fs.mkdirSync(out, { recursive: true });
  const TYPES = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" };
  const server = http.createServer((q, r) => {
    let name = decodeURIComponent(q.url.split("?")[0]);
    if (name.endsWith("/")) name += "index.html";
    fs.readFile(name === "/stage.html" ? path.join(__dirname, "stage.html") : path.join(site, path.normalize(name)), (e, data) => {
      r.writeHead(e ? 404 : 200, { "Content-Type": TYPES[path.extname(name)] || "application/octet-stream" });
      r.end(data);
    });
  }).listen(0, "127.0.0.1");
  await new Promise((r) => server.once("listening", r));
  const browser = await chromium.launch(), only = process.env.ONLY?.split(",");
  const queue = Object.keys(scenes).filter((n) => !only || only.includes(n)).sort((a) => a === "bridge" ? -1 : 0);
  await Promise.all([1, 2, 3, 4].map(async () => { while (queue.length) await film(browser, server.address().port, queue.shift()); }));
  await browser.close();
  server.close();
  if (preview) return;
  const list = path.join(out, `list.${lang}`);
  fs.writeFileSync(list, Object.keys(scenes).map((n) => `file '${path.resolve(out, `${n}.${lang}.mp4`)}'\n`).join(""));
  execFileSync("ffmpeg", ["-loglevel", "error", "-y", "-f", "concat", "-safe", "0", "-i", list, "-c", "copy", "-movflags", "+faststart", path.join(out, `demo.${lang}.mp4`)]);
})().catch((e) => { console.error(e); process.exit(1); });
