// Drives the app on an Android that adb reaches, against the servers of
// internal/pocket/lab_test.go: check.mjs LAB APK [NEWER]. The package is the debug one.
import { execFileSync, spawnSync } from "node:child_process";
import { existsSync, mkdirSync, readFileSync, statSync, writeFileSync } from "node:fs";
import http from "node:http";
import net from "node:net";

const [folder, apk, newer] = process.argv.slice(2);
const app = "io.github.blackkostia.networkmesh.test";
const sleep = ms => new Promise(r => setTimeout(r, ms));
const adb = (...a) => execFileSync("adb", a, { encoding: "utf8", maxBuffer: 1 << 28, timeout: 180000 }).trim();
const sh = line => { const r = spawnSync("adb", ["shell", line], { encoding: "utf8", timeout: 30000, maxBuffer: 1 << 28 }); return ((r.stdout || "") + (r.stderr || "")).trim(); };
let failed = 0;
const check = (what, ok, more = "") => { console.log(ok ? "ok  " : "FAIL", what, ok ? "" : more); if (!ok) failed++; return ok; };
async function until(what, f, seconds = 40) {
  let last;
  const start = Date.now();
  do {
    try { last = await f(); if (last === true) return check(`${what} (${((Date.now() - start) / 1000).toFixed(1)} s)`, true); } catch (e) { last = e.message; }
    await sleep(500);
  } while (Date.now() - start < seconds * 1000);
  return check(what, false, JSON.stringify(last));
}
mkdirSync("shots", { recursive: true });
const shot = name => writeFileSync(`shots/${name}.png`, execFileSync("adb", ["exec-out", "screencap", "-p"], { maxBuffer: 1 << 28 }));

for (let i = 0; !existsSync(folder + "/lab.json"); i++) { if (i > 180) throw new Error("no lab"); await sleep(1000); }
const lab = JSON.parse(readFileSync(folder + "/lab.json"));
const tell = line => new Promise((ok, fail) => {
  const [host, port] = lab.control.split(":");
  const c = net.connect(port, host, () => c.write(line + "\n"));
  c.on("data", () => { c.destroy(); ok(); }).on("error", fail);
});
const [outHost, outPort] = lab.outside.split(":");

// A program of the phone: the shell. It says "hi" and returns what comes back.
const say = (host, port = 80) => sh(`echo hi | timeout 6 nc ${host} ${port}`);
const reach = (what, host, port, want, seconds) => until(`${what}: ${host}`, () => { const got = say(host, port); return got === want + " hi" || got; }, seconds);

// The page of the app, over the debugging port of its WebView.
let socket, last = 0;
const answers = new Map();
const trouble = () => sh("logcat -d -t 6000").split("\n").filter(l => /networkmesh|NetworkMesh|libmesh|GoLog|AndroidRuntime|DEBUG  /.test(l)).slice(-80).join("\n");
const front = () => (sh("dumpsys activity activities").match(/ResumedActivity.*/g) || []).some(l => l.includes(app));
const start = `am start -W -n ${app}/io.github.blackkostia.networkmesh.MainActivity`;
let ready = false;
async function openApp() {
  ready = false;
  let started = sh(start);
  for (let i = 0; ; i++) {
    try {
      const pid = sh(`pidof ${app}`).split(" ")[0];
      if (!pid) throw new Error(`the app does not run: ${started}\n` + trouble());
      adb("forward", "tcp:9333", "localabstract:webview_devtools_remote_" + pid);
      const page = (await (await fetch("http://127.0.0.1:9333/json")).json()).find(p => p.type === "page");
      socket?.close();
      const own = socket = new WebSocket(page.webSocketDebuggerUrl);
      socket.onmessage = e => { const m = JSON.parse(e.data); answers.get(m.id)?.(m); answers.delete(m.id); };
      // Android makes the page anew when something about the phone changes, for example the country of its SIM card.
      socket.onclose = () => { if (own !== socket) return; for (const ok of answers.values()) ok({ gone: true }); answers.clear(); };
      await new Promise((ok, fail) => { socket.onopen = ok; socket.onerror = () => fail(new Error("socket")); });
      if (await js("typeof state === 'object' && !!state") !== true) throw new Error("the page is empty");
      // On a slow emulator the home screen may still come up, over the app.
      await sleep(2000);
      if (!front()) throw new Error("not on the screen");
      ready = true;
      return;
    } catch (e) { if (i > 20) throw e; started = sh(start); }
    await sleep(500);
  }
}
const evaluate = expression => new Promise(ok => {
  if (socket.readyState !== WebSocket.OPEN) return ok({ gone: true });
  const id = ++last, late = setTimeout(() => { answers.delete(id); ok({ late: true }); }, 30000);
  answers.set(id, m => { clearTimeout(late); ok(m); });
  socket.send(JSON.stringify({ id, method: "Runtime.evaluate", params: { expression, awaitPromise: true, returnByValue: true } }));
});
async function js(expression) {
  // A page that is not on the screen sleeps. The home screen of a slow emulator
  // comes up over the app as late as a minute after the start.
  for (let i = 0; ready && i < 5 && !front(); i++) await sleep(1000); // Android's question about the VPN is just closing
  if (ready && !front()) {
    console.log("the app was not on the screen");
    await openApp();
  }
  let m = await evaluate(expression);
  if (m.gone && ready) {
    console.log("the page was made anew");
    await openApp();
    m = await evaluate(expression);
  }
  if (m.gone) throw new Error("the page is gone");
  if (m.late) {
    if (ready) {
      shot("silent");
      console.log("::group::the page is silent\n" + sh(`dumpsys activity activities | grep -E "ResumedActivity|${app}" | head -20; dumpsys activity lastanr | head -60; su 0 kill -3 $(pidof ${app}); sleep 2; su 0 sh -c 'cat $(ls -t /data/anr/* | head -1)' | grep -A40 '"main"' | head -60`) + "\n" + trouble() + "\n::endgroup::");
    }
    throw new Error("no answer from the page");
  }
  const r = m.result;
  if (r?.exceptionDetails) throw new Error(JSON.stringify(r.exceptionDetails.exception?.value ?? r.exceptionDetails.exception?.description));
  return r?.result?.value;
}
const ask = async (method, args = {}) => {
  const [ok, error] = await js(`ask(${JSON.stringify(method)}, ${JSON.stringify(args)}).then(r => [r, null], e => [null, e])`);
  if (error) throw new Error(method + ": " + JSON.stringify(error));
  return ok;
};
const allOn = async ids => {
  const s = await ask("state"), bad = s.nets.filter(n => ids.includes(n.id) && n.state !== "on");
  return bad.length === 0 || bad.map(n => [n.name, n.state, n.code, n.error]);
};
// All there is to know about a phone that does not work. Going on makes no sense.
async function why() {
  shot("why");
  console.log("::group::why");
  console.log(sh("logcat -d -t 20000").split("\n").filter(l => /networkmesh|NetworkMesh|GoLog|[EFWI] Go +:|libc    :|AndroidRuntime|Vpn|tun\d/.test(l) && !/finding property|Interruption|TileServ|NotificationServ|avc:|NetworkRequest/.test(l)).slice(-110).join("\n"));
  console.log(sh(`dumpsys activity services ${app}`).slice(0, 4000));
  console.log(sh(`appops get ${app}`));
  console.log(sh("ip -o addr; dumpsys vpn_management | cut -c1-300 | head -40; dumpsys connectivity | grep 'type: VPN' | cut -c1-600 | head -3"));
  try {
    await openApp();
    const s = await ask("state");
    console.log(JSON.stringify({ on: s.on, vpn: s.vpn, offline: s.offline, nets: s.nets.map(n => [n.name, n.on, n.state, n.code, n.error]) }));
    console.log((await ask("stacks")).split("\n\n").filter(g => /network-mesh/.test(g)).map(g => g.split("\n").filter(l => !/^\t/.test(l)).map(l => l.slice(0, 130)).slice(0, 9).join("\n")).join("\n\n"));
  } catch (e) { console.log(e.message); }
  console.log("::endgroup::");
  process.exit(1);
}
// Presses the button of a question that Android asks.
async function press(what, picture, button = /resource-id="android:id\/button1"/, done = () => false) {
  let pressed = 0;
  return await until(what, async () => {
    if (done()) return true;
    sh("uiautomator dump /sdcard/ui.xml");
    const nodes = sh("cat /sdcard/ui.xml").match(/<node [^>]*>/g) || [];
    const m = nodes.find(n => button.test(n))?.match(/bounds="\[(\d+),(\d+)\]\[(\d+),(\d+)\]"/);
    if (!m && pressed) { if (pressed > 1) console.log("pressed", pressed, "times"); return true; }
    if (!m) return "no question: " + nodes.map(n => n.match(/ text="([^"]+)"/)?.[1]).filter(Boolean).join(" | ").slice(0, 500);
    if (!pressed++) shot(picture);
    sh(`input tap ${(+m[1] + +m[3]) >> 1} ${(+m[2] + +m[4]) >> 1}`);
    await sleep(1000);
    return "still there";
  }, 60);
}
const agree = () => press("Android asks about the VPN", "question");
const memory = () => { const m = sh(`dumpsys meminfo ${app}`).match(/TOTAL(?: PSS)?:?\s+(\d+)/); return m ? Math.round(m[1] / 1024) : "?"; };

console.log("Android", sh("getprop ro.build.version.release"), "SDK", sh("getprop ro.build.version.sdk"));
const sdk = +sh("getprop ro.build.version.sdk");
try { adb("uninstall", app); } catch { /* it was not there */ }
adb("install", apk);
sh("locale 2>/dev/null; settings put system system_locales uk-UA");
if (sdk >= 33) sh(`pm grant ${app} android.permission.POST_NOTIFICATIONS`);
if (sdk === 34) sh(`cmd locale set-app-locales ${app} --locales uk-UA`); // the pictures in Ukrainian
sh(`run-as ${app} mkdir -p files/core/zerotier`);
adb("push", folder + "/planet", "/data/local/tmp/planet");
sh("chmod 644 /data/local/tmp/planet");
sh(`run-as ${app} cp /data/local/tmp/planet files/core/zerotier/planet`);
// A slow emulator says so about its other programs, on top of ours.
sh("settings put global hide_error_dialogs 1; am broadcast -a android.intent.action.CLOSE_SYSTEM_DIALOGS");
sh("svc power stayon true; wm dismiss-keyguard");
// Android 15 sometimes comes up without a mobile connection here, already before
// the app runs. Off and on helps mostly.
let mobile = false;
sh("svc wifi disable");
for (let i = 0; i < 40 && !mobile; i++) {
  if (i % 10 === 9 && sdk >= 30) {
    sh("cmd connectivity airplane-mode enable");
    await sleep(3000);
    sh("cmd connectivity airplane-mode disable; svc data enable; svc wifi disable");
  }
  await sleep(1000);
  mobile = say(outHost, outPort) === "outside hi";
}
sh("svc wifi enable");
await sleep(5000);
if (!mobile) console.log("SKIPPED: this emulator has no mobile connection, so moving to it is not tried");
await reach("without the VPN", outHost, outPort, "outside");

// The first start offers an icon for the home screen. Some versions of Android use
// the words of the button as the title too.
sh(start);
await press("Android offers the icon", "icon", /text="(Add automatically|Add to home screen|Додати автоматично|Додати на головний екран)".*clickable="true"/i);
await sleep(3000);
sh("input keyevent KEYCODE_HOME");
await sleep(2000);
// The launcher may put it on the next page.
await until("the icon is on the home screen", () => {
  sh("uiautomator dump /sdcard/ui.xml");
  if (/(text|content-desc)="Netmost"/.test(sh("cat /sdcard/ui.xml"))) return true;
  const [w, h] = sh("wm size").match(/(\d+)x(\d+)/).slice(1).map(Number);
  sh(`input swipe ${w * 0.9 | 0} ${h >> 1} ${w * 0.1 | 0} ${h >> 1} 200`);
  return "not there: " + sh("dumpsys shortcut").split("\n").filter(l => /Launcher:|inned|networkmesh|flags=/.test(l)).join("\n").slice(0, 900);
}, 30) || console.log(sh("logcat -d -t 8000").split("\n").filter(l => /hortcut|PinItem|AddItem/.test(l)).slice(-60).map(l => l.slice(0, 250)).join("\n"));
shot("home");
sh("input keyevent KEYCODE_HOME");

await openApp();
await sleep(1500);
shot("empty");
const id = {};
for (const n of lab.nets.slice(0, 5)) id[n.name] = await ask("saveNet", n);
await ask("saveDevice", { name: "NAS", net: id["Офіс"], host: "10.50.0.5" });
await ask("saveDevice", { name: "NAS", net: id["Завод"], host: "10.50.0.5" });
await ask("saveDevice", { name: "Сервер", net: id["Друзі"], host: lab.zerotier });

// The first time Android asks the user, here with a press on the real switch.
await js("void turn(true)");
const agreed = await agree();
if (!agreed) { shot("no-question"); throw new Error("no VPN without the user's yes\n" + trouble()); }
if (!await until("all five networks are on", () => allOn(Object.values(id)), 90)) { shot("not-on"); throw new Error("nothing to check\n" + trouble()); }
const ownLinks = async () => Object.fromEntries((await ask("phone.links")).map(l => [l.kind, l]));
await until("the phone's own connections are in the list", async () => {
  const l = await ownLinks();
  return !!l.wifi && ["main", "on"].includes(l.wifi.state) && l.wifi.ips.length > 0 && /^\d+\./.test(l.wifi.router) && !!l.mobile && !l.vpn || l;
});
console.log("own connections", JSON.stringify(await ask("phone.links")));
await until("the phone has the VPN", async () => (await ask("state")).vpn === true);
await js("refresh(true)");
shot("on");
await js("document.querySelector('[data-key^=\"l:\"]').scrollIntoView()");
await sleep(300);
shot("own");
await js("document.querySelector('[data-key^=\"l:wifi\"]').click()");
await sleep(500);
shot("own-wifi");
await js("goBack()");

const names = [["Tailscale by its name", "server.work-net.example.net", "ts work"], ["Tailscale, the other account", "server.dim.tsm", "ts home"],
  ["WireGuard", "nas.ofis.tsm", "wireguard"], ["OpenVPN with the same address", "nas.zavod.tsm", "openvpn"], ["ZeroTier", "server.druzi.tsm", "zerotier"],
  ["a domain of WireGuard", "files.office.example", "wireguard"], ["by the address", "10.60.0.5", "openvpn 60"]];
const everything = async when => {
  const before = failed;
  for (const [what, host, want] of names) if (!await reach(when + what, host, 80, want, 60)) break;
  if (failed > before) {
    console.log("past the VPN the outside server says:", say(outHost, outPort));
    await why();
  }
};
await everything("");
check("the rest goes as usual", say(outHost, outPort) === "outside hi");
check("ping", / 0% packet loss/.test(sh("ping -c 2 -W 3 server.dim.tsm")), sh("ping -c 2 -W 3 server.dim.tsm"));
await until("the app's own check", async () => (await ask("ping", { net: id["Офіс"], host: "10.50.0.5" })) >= 0);

// The phone goes from the Wi-Fi to the mobile network and back.
if (mobile) {
  sh("svc wifi disable");
  await until("the list says that the phone uses the mobile connection", async () => { const l = await ownLinks(); return l.wifi?.state === "off" && ["main", "none"].includes(l.mobile?.state) || l; }, 20);
  await sleep(3000);
  await everything("on the mobile network: ");
}
sh("svc wifi enable");
await sleep(5000);
await everything("back in the Wi-Fi: ");

// No connection at all.
sh(sdk >= 30 ? "cmd connectivity airplane-mode enable" : "svc wifi disable; svc data disable");
await until("the app sees that there is no connection", async () => (await ask("state")).offline === true);
await js("refresh(true)");
shot("offline");
sh(sdk >= 30 ? "cmd connectivity airplane-mode disable" : "svc wifi enable; svc data enable");
await everything("after no connection: ");

// Everything through one network, and nothing past it.
id.exit = await ask("saveNet", lab.nets[5]);
await until("the exit is on", () => allOn([id.exit]));
await ask("internet", { id: id.exit });
await reach("the internet through WireGuard", "93.184.216.34", 80, "exit site", 30);
check("nothing goes past it", say(outHost, outPort) === "", say(outHost, outPort));
await everything("with the internet through WireGuard: ");
await tell("exit off");
check("not a single packet past it", say(outHost, outPort) === "");
await until("the exit does not answer", async () => { const s = (await ask("state")).nets.find(n => n.id === id.exit).state; return s === "noanswer" || s; }, 60);
// It has to stop from the first moment, not only once the app knows.
let leaks = 0;
for (let i = 0; i < 5; i++) if (say(outHost, outPort) !== "") leaks++;
check("the internet stops instead of going past the VPN", leaks === 0, leaks);
await reach("the other networks still work", "nas.ofis.tsm", 80, "wireguard");
await js("refresh(true)");
shot("exit-gone");
await tell("exit on");
await reach("the internet returns by itself", "93.184.216.34", 80, "exit site", 60);
await ask("internet", { id: "" });
await reach("the internet as usual again", outHost, outPort, "outside");

// The app outside the VPN.
const shell = "com.android.shell", exitSite = "93.184.216.34";
await ask("app", { id: shell, net: "outside" });
await until("a program outside the VPN does not see the networks", () => { const s = say("10.60.0.5"); return s === "" || s.includes("Permission denied") || s; });
await ask("app", { id: shell, net: "" });
await reach("and sees them again", "10.60.0.5", 80, "openvpn 60");

// A way of its own for one program. The other one is a program of the root user,
// which has no rule.
const other = (host, port) => sh(`su 0 sh -c 'echo hi | timeout 6 nc ${host} ${port}'`);
check("another program without a VPN of its own", other(outHost, outPort) === "outside hi", other(outHost, outPort));
await ask("app", { id: shell, net: id.exit });
await reach("the program goes through its own network", exitSite, 80, "exit site", 30);
for (let i = 0; i < 20; i++) if (say(outHost, outPort).includes("outside")) leaks++;
check("and never past it", leaks === 0, leaks);
check("the other program goes as usual", other(outHost, outPort) === "outside hi", other(outHost, outPort));
const parallel = () => sh(`for i in $(seq 40); do (echo hi | timeout 9 nc ${exitSite} 80) & done; wait`).split("\n").filter(l => l === "exit site hi").length;
const many = parallel();
check("40 connections at once", many === 40, many);
await everything("with a rule for a program: ");
const named = sh("ping -c 1 -W 2 www.example.com | head -1");
check("names too are asked in its own network", named.includes("(10.70.0.1)"), named);
const own = sh(`(echo hi; sleep 6) | timeout 8 nc ${outHost} ${outPort} & sleep 1`);
check("nothing in the meantime", !own.includes("outside"), own);
await tell("exit off");
for (let i = 0; i < 5; i++) if (say(outHost, outPort).includes("outside")) leaks++;
check("no internet for it when its network is gone", leaks === 0 && !say(exitSite).includes("exit site"), leaks);
check("the other program does not notice", other(outHost, outPort) === "outside hi", other(outHost, outPort));
await tell("exit on");
await reach("it returns by itself", exitSite, 80, "exit site", 60);
await ask("setNet", { id: id.exit, on: false });
await until("its network is off", async () => (await ask("state")).nets.find(n => n.id === id.exit).state === "off");
for (let i = 0; i < 5; i++) if (say(outHost, outPort).includes("outside")) leaks++;
check("nothing goes past a network that is off", leaks === 0, leaks);
const off = say(outHost, outPort);
check("and it is told at once", off.includes("refused"), off);
await js("tab = 'internet'; pages = []; draw()");
await sleep(500);
shot("apps-cut");
await ask("setNet", { id: id.exit, on: true });
await reach("on again", exitSite, 80, "exit site", 60);
// The pages, by real presses.
await js("tab = 'internet'; pages = []; refresh(true).then(openApps)");
await until("the list of programs", () => js("document.querySelectorAll('main button.row img').length > 3"));
await sleep(1000);
shot("apps");
const chosen = await js(`(() => { const b = [...document.querySelectorAll('main button.row')].find(b => b.dataset.key && !b.dataset.key.includes('${shell}')); b.click(); return b.dataset.key.slice(2); })()`);
await sleep(500);
shot("app");
await js("void [...document.querySelectorAll('#sheet [role=radio]')].find(b => b.textContent.includes('Вихід')).click()");
await until("a press makes the rule", async () => (await ask("state")).apps[chosen] === id.exit);
await sleep(500);
shot("apps-chosen");
await ask("app", { id: chosen, net: "" });
await ask("app", { id: shell, net: "" });
await reach("without the rule as before", outHost, outPort, "outside");
await js("pages = []; draw()");

// Android 14 was told to show this app in Ukrainian, the phone itself is in English.
if (sdk === 34) check("the app has a language of its own", await js("document.documentElement.lang") === "uk");
for (const x of ["devices", "internet", "more", "networks"]) {
  await js(`tab = ${JSON.stringify(x)}; draw()`);
  await sleep(300);
  shot("page-" + x);
}
// Android opens the page anew in the other colors, back on the same tab.
for (const [theme, dark] of [["dark", true], ["light", false], ["", false]]) {
  await js(`tab = "more"; draw(); chooseLook(); document.querySelectorAll('#sheet [role=radio]')[${["", "light", "dark"].indexOf(theme)}].click()`);
  await sleep(3000);
  await openApp();
  const got = await js("JSON.stringify([look, document.documentElement.dataset.theme, tab])");
  check("the look: " + (theme || "as the phone"), got === JSON.stringify([theme, dark ? "dark" : "light", "more"]) || (theme === "" && JSON.parse(got)[0] === ""), got);
  shot("look-" + (theme || "phone"));
}

console.log("memory", memory(), "MB");

// The user closes the app: the VPN stays.
sh("input keyevent KEYCODE_HOME");
sh("am kill " + app);
await reach("with the window closed", "nas.zavod.tsm", 80, "openvpn");
// Android ends the program: the service comes back by itself.
// More than once, because how Android does it depends on what it notices first.
for (let i = 1; i <= 3; i++) {
  const old = sh(`pidof ${app}`), before = failed;
  sh("logcat -c");
  sh(`su 0 kill -9 ${old}`);
  await until("the program starts again after it was killed", () => { const p = sh(`pidof ${app}`); return p !== "" && p !== old || p; }, 60);
  if (i < 3) await reach("after that", "nas.zavod.tsm", 80, "openvpn");
  else await everything("after that: ");
  if (failed > before) await why();
}
await openApp();
sh("cmd statusbar expand-notifications");
await sleep(1500);
shot("notification");
sh("cmd statusbar collapse");

// After a restart of the phone: by itself on some, as the always-on VPN with
// everything else blocked on others.
const always = sdk === 35;
for (let times = always ? 1 : 3; times > 0; times--) {
  if (always) sh(`settings put secure always_on_vpn_app ${app}; settings put secure always_on_vpn_lockdown 1`);
  console.log(sh(`appops get ${app} ACTIVATE_VPN`));
  // In order, as a user does it, and once suddenly, as after an empty battery.
  if (times === 2) adb("reboot"); else sh("svc power reboot");
  await sleep(5000);
  adb("wait-for-device");
  await until("the phone starts", () => sh("getprop sys.boot_completed") === "1", 240);
  sh("settings put global hide_error_dialogs 1; wm dismiss-keyguard; input keyevent 82");
  await until("the VPN starts with the phone", () => sh(`pidof ${app}`) !== "", 90);
  // After a sudden end Android may have forgotten that the user agreed. The app
  // must say so.
  if (!sh(`appops get ${app} ACTIVATE_VPN`).includes("allow")) {
    console.log("Android has forgotten the user's yes:", sh(`appops get ${app} ACTIVATE_VPN`));
    await until("the app says that it needs the user", () => sh("dumpsys notification --noredact").includes("VPN вимкнено") || sh("dumpsys notification --noredact").includes("The VPN is off"), 40);
    sh("cmd statusbar expand-notifications");
    await sleep(1500);
    shot("ask");
    sh("cmd statusbar collapse");
    await openApp();
    await js("void turn(true)");
    await agree();
  }
  await everything("after a restart: ");
  await reach("the internet after a restart", outHost, outPort, "outside");
  await openApp();
  if (always) {
    await js("turn(false)");
    await sleep(3000);
    check("blocked without the VPN", !say(outHost, outPort).includes("outside hi"));
    await js("turn(true)");
    await everything("after off and on: ");
    await reach("the internet too", outHost, outPort, "outside");
  }
}

for (let i = 0; i < 8; i++) { // off and on, also quickly
  const before = failed;
  for (let k = 0; k < 1 + i % 3; k++) {
    await js("turn(false)");
    await sleep(Math.random() * [100, 1000, 4000][i % 3]);
    await js("turn(true)");
    await sleep(Math.random() * 300);
  }
  if (i < 7) await reach("after quick presses", "nas.zavod.tsm", 80, "openvpn", 30);
  else await everything("after quick presses: ");
  if (failed > before) await why();
}

// Nothing secret may lie in the files as it is, also after an older version that
// wrote it so.
const core = "files/core", put = (name, text) => {
  writeFileSync(folder + "/put", text);
  adb("push", folder + "/put", "/data/local/tmp/put");
  sh("chmod 644 /data/local/tmp/put");
  sh(`run-as ${app} cp /data/local/tmp/put ${core}/${name}`);
};
const keys = lab.nets.flatMap(n => [n.conf?.match(/PrivateKey\s*=\s*(\S+)/)?.[1], n.conf?.match(/BEGIN (?:EC )?PRIVATE KEY-+\s+(\S+)/)?.[1], n.password]).filter(Boolean);
check("there are secrets to look for", keys.length >= 3, keys.length);
const plain = () => [...keys, "_machinekey"].map(k => sh(`run-as ${app} grep -rlF -e '${k}' files`)).join(" ").trim();
check("no secret is in a file", plain() === "", plain());
check("the identity of ZeroTier is sealed", /v1:/.test(sh(`run-as ${app} cat ${core}/zerotier/identity.secret.sealed`)) && /No such file/.test(sh(`run-as ${app} ls ${core}/zerotier/identity.secret`)));
{
  const nets = await Promise.all(Object.values(id).map(x => ask("getNet", { id: x })));
  const old = JSON.parse(sh(`run-as ${app} cat ${core}/config.json`));
  for (const n of old.nets) { delete n.secret; Object.assign(n, nets.find(x => x.id === n.id)); }
  sh("am force-stop " + app);
  put("config.json", JSON.stringify(old));
  check("as an older version left it", plain() !== "");
  await openApp();
  await until("the VPN is on again", async () => (await ask("state")).vpn === true || (await js("void turn(true)"), false), 60);
  await everything("with secrets of an older version: ");
  check("they are sealed now", plain() === "", plain());
  check("the app has nothing to complain about", (await ask("state")).secrets.kind === "" && (await ask("state")).secrets.unsaved === 0);
}

// A new version, with the VPN on.
if (newer) {
  const name = "network-mesh-999.0.0-android-amd64.apk";
  let real = true;
  http.createServer((q, a) => {
    const at = "http://" + q.headers.host + "/";
    if (q.url === "/sig") a.end(Buffer.from(readFileSync(folder + "/sig", "utf8").trim(), "hex"));
    else if (q.url === "/apk") a.end(readFileSync(folder + "/" + name));
    else if (real) a.writeHead(302, { location: "https://api.github.com/repos/BlackKostia/Network_Mesh/releases/latest" }).end();
    else a.end(JSON.stringify({ tag_name: "v999.0.0", body: "- Перша зміна\n- Друга зміна", assets: [
      { name: "network-mesh-999.0.0.sig", browser_download_url: at + "sig" }, { name, browser_download_url: at + "apk", size: statSync(folder + "/" + name).size }] }));
  }).listen(18080, "172.29.0.1");
  await openApp();
  // GitHub answers only so many questions from one address, and others ask from here too.
  await until("asks the real GitHub", async () => {
    const answer = await js("ask('phone.update', {act: 'look'}).then(r => 'ok ' + JSON.stringify(r.found), e => JSON.stringify(e))");
    console.log("GitHub:", answer.slice(0, 200));
    if (/^ok|server says (403|429)/.test(answer)) return true;
    console.log("its address here:", spawnSync("getent", ["hosts", "api.github.com"], { encoding: "utf8" }).stdout.trim(), "| for another program of the phone:", sh("ping -c 1 -W 2 api.github.com | head -1"));
    await sleep(5000);
    return answer;
  }, 60);
  real = false;
  check("finds the new version", (await ask("phone.update", { act: "look" })).found?.version === "999.0.0");
  await js("tab = 'networks'; readUpdate({}).then(() => draw())");
  await sleep(500);
  shot("update-card");
  await js("openUpdates()");
  await sleep(1000);
  shot("update");
  check("does not ask to install packages", !/INSTALL_PACKAGES|UPDATE_PACKAGES/.test(sh(`dumpsys package ${app}`)));
  await js("void document.querySelector('#main .first').click()");
  await until("the browser gets the address of the file", () => /android\.intent\.action\.VIEW dat=http:\/\/172\.29\.0\.1:18080/.test(sh("dumpsys activity activities")));
  shot("browser");
  // As the user does it with the downloaded file.
  const installed = () => sh(`dumpsys package ${app}`).includes("versionName=999.0.0");
  adb("install", "-r", folder + "/" + name);
  await until("the new version is installed", installed, 120);
  await everything("after the update: ");
  await until("the app says so", () => /Оновлено до версії 999|Updated to version 999/.test(sh("dumpsys notification --noredact")), 20);
  await openApp();
  check("the networks are still there", (await ask("state")).nets.length === 6);
  check("tells what is new", await js("readUpdate({}).then(() => !!up.from && !!news())") === true);
  await js("openChanges()");
  await sleep(1000);
  shot("changes");
  check("shows the changes", await js("document.querySelectorAll('#main li').length > 5 && !document.querySelector('#main').textContent.includes('Windows')") === true);
  await until("tells it once", () => js("readUpdate({}).then(() => !up.from)"), 5);
  check("no more updates", (await ask("phone.update", { act: "look" })).found === null);
}

await js("turn(false)");
await sleep(100);
await js("turn(true)");
await sleep(100);
await js("turn(false)");
await until("off", async () => { const s = await ask("state"); return s.on === false && s.vpn === false; });
await until("no networks after that", () => { const s = say("10.60.0.5"); return s === "" || s.includes("Permission denied") || s; });
if (sdk !== 35) await reach("the phone works as before", outHost, outPort, "outside");

// The files of another phone: the Keystore here does not have their key.
sh("am force-stop " + app);
const right = sh(`run-as ${app} cat ${core}/vault.key`);
put("vault.key", JSON.stringify({ id: "0000000000000000", iv: "AAAAAAAAAAAAAAAA", key: "AAAA" }));
await openApp();
check("says that the key is lost", await js("JSON.stringify([state.secrets.kind, state.secrets.used])") === '["lost",true]', await js("JSON.stringify(state.secrets)"));
await js("tab = 'networks'; draw()");
await sleep(500);
shot("key-lost");
sh("am force-stop " + app);
put("vault.key", right);
await openApp();
check("nothing was damaged meanwhile", (await ask("state")).secrets.kind === "" && (await ask("getNet", { id: id["Офіс"] })).conf.includes("PrivateKey"));
sh("am force-stop " + app);
put("vault.key", JSON.stringify({ id: "0000000000000000", iv: "AAAAAAAAAAAAAAAA", key: "AAAA" }));
await openApp();
await Promise.all([ask("phone.newKey"), ask("phone.newKey")]); // also tapped twice
const made = sh(`run-as ${app} cat ${core}/vault.key`);
await ask("phone.newKey");
check("another tap leaves the key alone", sh(`run-as ${app} cat ${core}/vault.key`) === made);
check("begins with a new key", (await ask("state")).secrets.kind === "", JSON.stringify((await ask("state")).secrets));
await ask("saveNet", { ...lab.nets.find(n => n.name === "Офіс"), id: id["Офіс"], alias: "ofis" });
check("and takes the settings again", (await ask("getNet", { id: id["Офіс"] })).conf.includes("PrivateKey") && plain() === "", plain());
sh("am force-stop " + app);
await openApp();
check("they open after the next start", (await ask("getNet", { id: id["Офіс"] })).conf.includes("PrivateKey") && (await ask("state")).secrets.kind === "");
if (newer) {
  const id = app.replace(".test", "");
  adb("install", newer + "/release.apk");
  sh("logcat -c");
  sh(`am start -W -n ${id}/.MainActivity`);
  await sleep(5000);
  shot("release");
  check("the released app starts", sh(`pidof ${id}`) !== "" && !sh("logcat -d").includes("FATAL EXCEPTION"), sh("logcat -d -t 400 | grep AndroidRuntime"));
}
console.log("::group::logcat\n" + trouble() + "\n::endgroup::");
console.log(failed ? `${failed} checks failed` : "all checks passed");
process.exit(failed ? 1 : 0);
