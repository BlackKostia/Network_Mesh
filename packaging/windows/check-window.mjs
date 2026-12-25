// Drives the window of the installed program on Windows, see
// .github/workflows/check.yml. The program was started with a debugging port.
import { chromium } from "playwright-core";
import { execFileSync } from "node:child_process";
import { mkdirSync } from "node:fs";

mkdirSync("shots", { recursive: true });
const ps = line => execFileSync("powershell", ["-NoProfile", "-Command", line], { encoding: "utf8" }).trim();
const sleep = ms => new Promise(r => setTimeout(r, ms));
let failed = false;
const check = (what, ok, more = "") => { console.log(ok ? "ok  " : "FAIL", what, ok ? "" : more); failed ||= !ok; };
async function until(what, f) {
  let last;
  for (let i = 0; i < 60; i++, await sleep(500)) {
    try { if (last = await f()) return check(what, true); } catch (e) { last = e.message; }
  }
  check(what, false, JSON.stringify(last));
}

let browser;
for (let i = 0; !browser; i++, await sleep(1000)) {
  try { browser = await chromium.connectOverCDP("http://127.0.0.1:9333"); } catch (e) { if (i > 40) throw e; }
}
let page;
for (let i = 0; !(page = browser.contexts()[0].pages()[0]) && i < 40; i++) await sleep(500);
const errors = [];
page.on("pageerror", e => errors.push(e.message));
const call = (path, body) => page.evaluate(async ([path, body]) => {
  const r = await fetch("/api/" + path, body === undefined ? {} : { method: "POST", body: JSON.stringify(body) });
  const out = await r.json();
  if (!r.ok) throw new Error(path + ": " + JSON.stringify(out));
  return out;
}, [path, body]);

await page.waitForSelector("nav button");
await until("the engine answers", async () => (await call("state")).dataDir);
await call("host/vpnscan", {});
await until("WireGuard is found", async () => (await call("host")).vpn.vpns.some(v => v.id === "wg:nm-window"));
await call("host/vpn", { id: "wg:nm-window", enabled: true });
await until("WireGuard is on", async () => (await call("host")).vpn.vpns.some(v => v.id === "wg:nm-window" && v.on && v.devs?.length));
await sleep(6000); // two measurements
for (const id of await page.$$eval("nav button", l => l.map(b => b.id))) {
  await page.click("#" + id);
  await sleep(500);
  const text = await page.innerText("#main");
  check("page " + id, text.length > 20 && !/undefined|NaN|\[object/.test(text), text);
  await page.screenshot({ path: `shots/${id}.png` });
}

// The log is easier to reach than the artifact.
for (const id of ["nav-home", "nav-networks"]) {
  await page.click("#" + id);
  await sleep(500);
  console.log(`::group::${id}.jpg\n${(await page.screenshot({ type: "jpeg", quality: 45 })).toString("base64")}\n::endgroup::`);
}

const run = "(Get-ItemProperty HKCU:\\Software\\Microsoft\\Windows\\CurrentVersion\\Run).TailscaleMany";
await call("host/login", { enabled: true });
check("starts at login", ps(run).includes("network-mesh.exe") && (await call("host")).login, ps(run));
await call("host/login", { enabled: false });
check("does not start at login", !ps(run) && !(await call("host")).login, ps(run));

const pac = "(Get-ItemProperty 'HKCU:\\Software\\Microsoft\\Windows\\CurrentVersion\\Internet Settings').AutoConfigURL";
await call("host/browser", { enabled: true });
await until("browsers use the proxy", () => ps(pac).startsWith("http://127.0.0.1:"));
await call("host/browser", { enabled: false });
await until("browsers do not use the proxy", () => !ps(pac));

await call("host/service", { enabled: true });
await until("runs as a service", async () => (await call("host")).service && (await call("state")).dataDir && ps("(Get-Service TailscaleMany).Status") === "Running");
await call("host/service", { enabled: false });
await until("runs without the service", async () => !(await call("host")).service && (await call("state")).dataDir);

await call("host/vpn", { id: "wg:nm-window", enabled: false });
await until("WireGuard is off", async () => (await call("host")).vpn.vpns.some(v => v.id === "wg:nm-window" && !v.on));
check("no errors in the window", !errors.length, errors.join("\n"));
process.exit(failed ? 1 : 0);
