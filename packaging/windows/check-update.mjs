// Updates the program from the last version with its earlier name, Network_Mesh,
// see .github/workflows/check.yml: one program is left, with everything in it.
//   node check-update.mjs <old installer> <new installer>
import { chromium } from "playwright-core";
import { execFileSync } from "node:child_process";
import { randomBytes } from "node:crypto";

const [before, after] = process.argv.slice(2);
const exe = "C:\\Program Files\\Network_Mesh\\network-mesh.exe";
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

// open starts the program and connects to its window.
let browser, page;
async function open() {
  ps(`Start-Process '${exe}'`);
  browser = page = null;
  for (let i = 0; !browser; i++, await sleep(1000)) {
    try { browser = await chromium.connectOverCDP("http://127.0.0.1:9333"); } catch (e) { if (i > 40) throw e; }
  }
  for (let i = 0; !(page = browser.contexts()[0].pages()[0]) && i < 40; i++) await sleep(500);
  await page.waitForSelector("nav button");
}
const call = (path, body) => page.evaluate(async ([path, body]) => {
  const r = await fetch("/api/" + path, body === undefined ? {} : { method: "POST", body: JSON.stringify(body) });
  const out = await r.json();
  if (!r.ok) throw new Error(path + ": " + JSON.stringify(out));
  return out;
}, [path, body]);
const networkOn = async () => (await call("host")).vpn.vpns.some(v => v.id === "wg:nm-kept" && v.on && v.devs?.length);

const run = "(Get-ItemProperty 'HKCU:\\Software\\Microsoft\\Windows\\CurrentVersion\\Run').TailscaleMany";
const service = "(Get-CimInstance Win32_Service -Filter \"Name='TailscaleMany'\" | ForEach-Object { $_.State + ' ' + $_.PathName })";
const programs = "(Get-ItemProperty HKLM:\\Software\\Microsoft\\Windows\\CurrentVersion\\Uninstall\\*, HKLM:\\Software\\WOW6432Node\\Microsoft\\Windows\\CurrentVersion\\Uninstall\\* -ErrorAction SilentlyContinue | Where-Object DisplayName -match 'Network_Mesh|Netmost').DisplayName -join ','";
const shortcuts = "(Get-ChildItem \"$env:PUBLIC\\Desktop\", \"$env:USERPROFILE\\Desktop\", \"$env:ProgramData\\Microsoft\\Windows\\Start Menu\\Programs\" -Filter *.lnk | Where-Object Name -match 'Network_Mesh|Netmost' | ForEach-Object { $_.Name + '=' + (New-Object -ComObject WScript.Shell).CreateShortcut($_.FullName).TargetPath }) -join ','";
const rules = "(Get-NetFirewallApplicationFilter -Program '" + exe + "' | Get-NetFirewallRule | ForEach-Object { $_.DisplayName + ' ' + $_.Profile + ' ' + $_.Enabled }) -join ','";
const own = "Start Menu\\Programs\\Network_Mesh\\kept.lnk"; // of a program with a network of its own

ps(`Start-Process -Wait '${before}' /S`);
check("the old name is installed", ps(programs) === "Network_Mesh", ps(programs));
console.log(ps(shortcuts));
await open();
await call("profile/save", { name: "Kept", alias: "kept", hostname: "kept", enabled: false });
await call("host/login", { enabled: true });
await call("host/vpnimport", { name: "nm-kept", text: `[Interface]\nPrivateKey = ${randomBytes(32).toString("base64")}\nAddress = 10.72.0.1/24\n` });
await call("host/vpn", { id: "wg:nm-kept", enabled: true });
await until("WireGuard is on", networkOn);
await call("host/service", { enabled: true });
await until("runs as a service", () => ps(service).startsWith("Running"));
ps("Set-NetFirewallRule -DisplayName Network_Mesh -Profile Private"); // as a user might
ps(`$d = "$env:APPDATA\\Microsoft\\Windows\\Start Menu\\Programs\\Network_Mesh"; New-Item -Force -ItemType Directory $d | Out-Null; $l = (New-Object -ComObject WScript.Shell).CreateShortcut("$d\\kept.lnk"); $l.TargetPath = '${exe}'; $l.Save()`);
const was = { run: ps(run), service: ps(service), rules: ps(rules) };
console.log(was);
check("starts at login", was.run.includes("network-mesh.exe"), was.run);

// The window is open, as it is when somebody clicks "Update".
ps(`Start-Process -Wait '${after}' /S`);
check("one program is installed, with the new name", ps(programs) === "Netmost", ps(programs));
const rescue = `Restore the internet (Netmost).lnk=${exe.replace("network-mesh", "restore-internet")}`;
check("one shortcut on the desktop, one in the menu, and the way out", ps(shortcuts) === `Netmost.lnk=${exe},Netmost.lnk=${exe},${rescue}`, ps(shortcuts));
check("the shortcuts of the user stay", ps(`Test-Path "$env:APPDATA\\Microsoft\\Windows\\${own}"`) === "True");
check("it starts at login as before", ps(run) === was.run, ps(run));
await until("the service runs as before", () => ps(service) === was.service);
check("the rule of the firewall stays as the user left it", ps(rules) === was.rules && was.rules === "Network_Mesh Private True", ps(rules));
await open();
check("the window has the new name", (await page.title()) === "Netmost", await page.title());
await until("the network is on again", networkOn);
await until("the settings are there", async () => JSON.stringify((await call("state")).profiles).includes('"Kept"'));
const host = await call("host");
check("the window knows of the login and the service", host.login && host.service, JSON.stringify([host.login, host.service]));
console.log(`::group::update.jpg\n${(await page.screenshot({ type: "jpeg", quality: 45 })).toString("base64")}\n::endgroup::`);

ps(`Start-Process -Wait 'C:\\Program Files\\Network_Mesh\\uninstall.exe' '/S _?=C:\\Program Files\\Network_Mesh'`);
check("nothing is left in the list, the menu and on the desktop", ps(programs) === "" && ps(shortcuts) === "", ps(programs) + ps(shortcuts));
process.exit(failed ? 1 : 0);
