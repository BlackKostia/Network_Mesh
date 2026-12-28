"use strict";
/* What a visitor can try on the home page: the networks at the top, a drawing
   for every task and the program's own window. The page says everything without
   this file too; here are only the words that change. */
(() => {
  const TEXTS = {
    uk: {
      install: (os) => `Встановити для ${os}`, start: "Запустити",
      nets: ["Усі мережі вимкнено. Увімкніть хоча б одну.", "Працює одна мережа. Увімкніть ще одну: ця не вимкнеться.", "Працюють дві мережі одночасно. Увімкніть третю: перші дві не вимкнуться.", "Працюють усі три мережі одночасно. Натисніть будь-який пристрій."],
      opens: (d, n, k) => `<b>${d}: відкрито.</b> З'єднання йде через мережу «${n}» (${k}), решта мереж працює далі.`,
      closed: (d, n) => `<b>${d}: не відкривається.</b> Мережу «${n}» вимкнено. Увімкніть її перемикачем.`,
      pages: { home: "Огляд", networks: "Мережі", devices: "Пристрої", bridges: "Мости", access: "Програми й сайти", check: "Чому не працює?" }, window: "Програма Netmost з вигаданими мережами",
      pc: "Ваш комп'ютер", internet: "Інтернет", photo: "Фото", films: "Фільми", docs: "Документи",
      files: { phone: "Ваш телефон", inNet: "у вашій мережі", guest: "Інша людина", byLink: "за посиланням", toPhone: "На свій телефон", toGuest: "Іншій людині", got: "Фото прийшло",
        said: ["Кому надіслати фото?", "<b>Фото на вашому телефоні.</b> У хмару його не завантажували.", "<b>Людина відкрила посилання й завантажила фото з вашого комп'ютера.</b> Програму їй встановлювати не треба."] },
      bridge: { share: "Відкрити друзям:", friend: "Друг", net: "мережа «Друзі»", yes: "відкрито", no: "закрито",
        said: (l) => l.length ? `<b>Друг відкриває: ${l.join(", ").toLowerCase()}.</b> ${l.length < 3 ? "Решту зупиняє ваш комп'ютер." : "Ви відкрили все, що є на схемі."}` : "<b>Друг не відкриє нічого.</b> Без мосту його запити зупиняються на вашому комп'ютері." },
      programs: { mail: "Пошта", game: "Гра", web: "Браузер", ways: ["VPN «Робота»", "VPN «Ігри»", "Звичайний інтернет"], short: ["«Робота»", "«Ігри»", "без VPN"],
        said: (vpn, n) => n > 1 ? `<b>Працюють два VPN одночасно.</b> Кожна програма йде своїм шляхом.` : n ? `<b>Через VPN ідуть: ${vpn.join(", ").toLowerCase()}.</b> Решта програм працює без нього.` : "<b>Усі програми йдуть звичайним інтернетом.</b> Виберіть для якоїсь VPN." },
      lock: { vpn: "VPN", guard: "Без VPN немає інтернету", cut: "Обірвати VPN", back: "Повернути VPN", works: "працює", broken: "обірвався", open: "є", none: "немає",
        said: { on: "<b>Усе йде через VPN.</b> Обірвіть його й подивіться, що станеться.", leak: "<b>VPN обірвався, і комп'ютер вийшов в інтернет без нього.</b> Зазвичай ви цього не помітите. Увімкніть захист.", held: "<b>VPN обірвався, інтернет закрито.</b> Без VPN нічого не вийде, доки він не повернеться." } },
      pause: { phone: "Телефон дитини", console: "Приставка", laptop: "Ваш ноутбук", router: "Роутер", time: "Котра година", yes: "є інтернет", no: "пауза до 07:00",
        said: ["<b>Інтернет є в усіх.</b> Пауза для групи «Діти» починається о 22:00.", "<b>Група «Діти» без інтернету до 07:00.</b> Ваш ноутбук працює як завжди."] },
      why: { ask: "Що сталося:", cases: ["Ноутбук вимкнено", "Мережу вимкнено", "Усе гаразд"], net: "Мережа «Дім»", laptop: "Ноутбук",
        steps: [["Мережа «Дім» підключена.", "Мережу «Дім» вимкнено."], ["Пристрій знайдено.", ""], ["Пристрій відповідає.", "Пристрій вимкнений або не має зв'язку."]],
        said: ["<b>Причина в ноутбуці.</b> Увімкніть його й перевірте знову.", "<b>Причина в мережі.</b> Програма запропонує її ввімкнути.", "<b>Ноутбук відкривається.</b> Весь шлях працює."] },
    },
  };
  const t = TEXTS[document.documentElement.lang];
  if (!t) return;
  const $ = (s, from = document) => from.querySelector(s), $$ = (s, from = document) => [...from.querySelectorAll(s)];
  const calm = matchMedia("(prefers-reduced-motion: reduce)");
  const icon = (n) => `<svg class="ic" viewBox="0 0 24 24" aria-hidden="true"><use href="#i-${n}"/></svg>`;
  document.body.classList.add("live");

  // The networks at the top.
  const nets = $$(".net"), told = $(".nets .say");
  for (const net of nets) {
    const box = $("input", net), name = $("b", net).textContent, kind = $("small", net).textContent;
    box.onchange = () => { told.innerHTML = t.nets[nets.filter((n) => $("input", n).checked).length]; };
    for (const b of $$("li button", net)) b.onclick = () => {
      told.innerHTML = (box.checked ? t.opens : t.closed)(b.textContent, name, kind);
      if (box.checked && !calm.matches) $(".wire i", net).animate([{ left: 0, opacity: 1 }, { left: "calc(100% - 13px)", opacity: 1 }], { duration: 550, easing: "ease-in-out" });
    };
  }
  const agent = navigator.userAgent;
  const mine = /Android/.test(agent) ? "android" : /iPhone|iPad/.test(agent) ? "" : /Windows/.test(agent) ? "windows" : /Mac/.test(agent) ? "macos" : /Linux/.test(agent) ? "linux" : "";
  const NAMES = { linux: "Linux", windows: "Windows", macos: "macOS", android: "Android" };
  if (mine) Object.assign($("#get"), { textContent: t.install(NAMES[mine]), href: "#" + mine });

  // A drawing: columns of things, lines between them and what travels along.
  function scene(root, columns) {
    root.className = "scene";
    root.innerHTML = "<svg aria-hidden='true'></svg>" + columns.map((c) => `<div class="col">${c.map(([id, pic, name, note = "", cls = ""]) =>
      `<div class="node ${cls}" data-id="${id}"><div class="face">${icon(pic)}</div><span>${name}</span><small>${note}</small></div>`).join("")}</div>`).join("");
    const svg = $("svg", root), node = (id) => $(`[data-id="${id}"]`, root);
    let lines = [], turn = 0;
    const at = (id) => { const a = $(".face", node(id)).getBoundingClientRect(), b = root.getBoundingClientRect(); return [a.x - b.x + a.width / 2 - root.clientLeft, a.y - b.y + a.height / 2 - root.clientTop]; };
    const draw = () => {
      if (!root.clientWidth) return;
      svg.innerHTML = lines.map(([a, b, look, color, bend]) => {
        const [x, y] = at(a), [X, Y] = at(b), mx = (x + X) / 2, my = (y + Y) / 2 + (bend ? root.clientHeight * bend : 0);
        const d = bend ? `M${x} ${y}Q${mx} ${my} ${X} ${Y}` : `M${x} ${y}C${mx} ${y} ${mx} ${Y} ${X} ${Y}`;
        const [cx, cy] = [mx, bend ? (y + Y) / 4 + my / 2 : (y + Y) / 2];
        return `<path class="line ${look}" style="${color ? `--k:${color}` : ""}" d="${d}"/>` + (look === "on" ? `<path class="flow" d="${d}"/>` : "")
          + (look === "stop" ? `<circle class="crossback" cx="${cx}" cy="${cy}" r="15"/><path class="cross" d="M${cx - 8} ${cy - 8}l16 16M${cx + 8} ${cy - 8}l-16 16"/>` : "");
      }).join("");
    };
    new ResizeObserver(draw).observe(root);
    return {
      lines(l) { lines = l; draw(); },
      mark(id, look, note) { const n = node(id); n.classList.remove("on", "no"); if (look) n.classList.add(look); if (note !== undefined) $("small", n).textContent = note; },
      clear() { turn++; $$(".packet", root).forEach((p) => p.remove()); },
      // Resolves to false if something else was started meanwhile.
      async send(pic, way, stopped) {
        const mine = turn, p = document.createElement("div");
        p.className = "packet"; p.innerHTML = icon(pic); root.append(p);
        for (let i = 1; i < way.length; i++) {
          const spot = ([x, y]) => ({ transform: `translate(${x}px, ${y}px)` });
          await p.animate([spot(at(way[i - 1])), spot(at(way[i]))], { duration: calm.matches ? 1 : 800, easing: "ease-in-out", fill: "forwards" }).finished.catch(() => {});
          if (mine !== turn) return false;
        }
        if (stopped) p.classList.add("stop");
        await p.animate([{ opacity: 1 }, { opacity: 1, offset: .5 }, { opacity: 0 }], { duration: stopped ? 900 : 400, fill: "forwards" }).finished.catch(() => {});
        p.remove();
        return mine === turn;
      },
    };
  }
  const parts = (root, controls, after = "") => { root.innerHTML = `<div class="controls">${controls}</div><div></div><p class="say" aria-live="polite"></p>${after}`; return [root.children[1], $(".say", root)]; };
  const only = (list, b) => list.forEach((x) => x.setAttribute("aria-pressed", x === b));

  const TASKS = {
    files(root) {
      const w = t.files, [box, say] = parts(root, `<button type="button" class="main">${icon("phone")}${w.toPhone}</button><button type="button">${icon("person")}${w.toGuest}</button>`);
      const s = scene(box, [[["pc", "laptop", t.pc, "", "pc"]], [], [["phone", "phone", w.phone, w.inNet], ["guest", "person", w.guest, w.byLink]]]);
      const run = async (to) => {
        s.clear();
        s.mark("phone", "", w.inNet); s.mark("guest", "", w.byLink);
        s.lines([["pc", "phone", to === "phone" ? "on" : ""], ["pc", "guest", to === "guest" ? "on" : ""]]);
        if (!to || !await s.send("photo", ["pc", to])) return;
        s.mark(to, "on", w.got);
        say.innerHTML = w.said[to === "phone" ? 1 : 2];
      };
      say.innerHTML = w.said[0];
      $$("button", root).forEach((b, i) => { b.onclick = () => run(i ? "guest" : "phone"); });
      return () => run("");
    },
    bridge(root) {
      const w = t.bridge, things = [["films", "film"], ["photo", "photo"], ["docs", "doc"]];
      const [box, say] = parts(root, `<span>${w.share}</span>` + things.map(([id], i) => `<label><input class="switch" type="checkbox" role="switch" id="share-${id}" autocomplete="off"${i ? "" : " checked"}>${t[id]}</label>`).join(""));
      const s = scene(box, [[["friend", "person", w.friend, w.net]], [["pc", "laptop", t.pc, "", "pc"]], things.map(([id, pic]) => [id, pic, t[id]])]);
      const open = (id) => $("#share-" + id).checked;
      const show = () => {
        s.lines([["friend", "pc", things.some(([id]) => open(id)) ? "on" : ""], ...things.map(([id]) => ["pc", id, open(id) ? "on" : "stop"])]);
        for (const [id] of things) s.mark(id, open(id) ? "on" : "", open(id) ? w.yes : w.no);
        say.innerHTML = w.said(things.filter(([id]) => open(id)).map(([id]) => t[id]));
      };
      const ask = (id, pic) => { s.clear(); show(); s.send(pic, open(id) ? ["friend", "pc", id] : ["friend", "pc"], !open(id)); };
      for (const [id, pic] of things) $("#share-" + id).onchange = () => ask(id, pic);
      return () => ask("films", "film");
    },
    programs(root) {
      const w = t.programs, list = [["mail", "mail", 0], ["game", "game", 1], ["web", "globe", 2]], colors = ["var(--blue)", "var(--amber)", "var(--dim)"];
      const [box, say] = parts(root, list.map(([id, , way]) => `<label>${w[id]}: <select id="way-${id}" autocomplete="off">${w.short.map((n, i) => `<option value="${i}"${i === way ? " selected" : ""}>${n}</option>`).join("")}</select></label>`).join(""));
      const s = scene(box, [list.map(([id, pic]) => [id, pic, w[id]]), [], w.ways.map((n, i) => ["w" + i, i < 2 ? "shield" : "globe", n])]);
      const show = () => {
        const way = list.map(([id]) => +$("#way-" + id).value);
        s.lines(list.map(([id], i) => [id, "w" + way[i], "on", colors[way[i]]]));
        say.innerHTML = w.said(list.filter((_, i) => way[i] < 2).map(([id]) => w[id]), new Set(way.filter((x) => x < 2)).size);
      };
      for (const [id, pic] of list) $("#way-" + id).onchange = (e) => { s.clear(); show(); s.send(pic, [id, "w" + e.target.value]); };
      return show;
    },
    lock(root) {
      const w = t.lock;
      const [box, say] = parts(root, `<button type="button" class="main"></button><label><input class="switch" type="checkbox" role="switch" id="guard" autocomplete="off">${w.guard}</label>`);
      const s = scene(box, [[["pc", "laptop", t.pc, "", "pc"]], [["vpn", "shield", w.vpn]], [["net", "globe", t.internet]]]);
      const button = $("button", root), guard = $("#guard");
      let on = true;
      const show = () => {
        const held = !on && guard.checked;
        button.textContent = on ? w.cut : w.back;
        s.lines([["pc", "vpn", on ? "on" : "stop"], ["vpn", "net", on ? "on" : ""], ...on ? [] : [["pc", "net", held ? "stop" : "on", held ? "" : "var(--amber)", .72]]]);
        s.mark("vpn", on ? "on" : "no", on ? w.works : w.broken);
        s.mark("net", held ? "no" : on ? "on" : "", held ? w.none : w.open);
        say.innerHTML = w.said[on ? "on" : held ? "held" : "leak"];
      };
      button.onclick = () => { on = !on; show(); };
      guard.onchange = show;
      return show;
    },
    pause(root) {
      const w = t.pause;
      const [box, say] = parts(root, `<label class="time"><output></output><input type="range" id="hour" min="18" max="33" step="0.25" value="20" autocomplete="off" aria-label="${w.time}"></label>`);
      const s = scene(box, [[["phone", "phone", w.phone], ["console", "game", w.console], ["laptop", "laptop", w.laptop]], [["router", "router", w.router]], [["net", "globe", t.internet]]]);
      const range = $("input", root), out = $("output", root);
      const show = () => {
        const v = +range.value, time = `${String(Math.floor(v) % 24).padStart(2, "0")}:${String(v % 1 * 60).padStart(2, "0")}`, off = v >= 22 && v < 31;
        out.textContent = time;
        range.setAttribute("aria-valuetext", time);
        s.lines([...["phone", "console", "laptop"].map((id) => [id, "router", off && id !== "laptop" ? "stop" : "on"]), ["router", "net", "on"]]);
        for (const id of ["phone", "console", "laptop"]) s.mark(id, off && id !== "laptop" ? "no" : "on", off && id !== "laptop" ? w.no : w.yes);
        const words = w.said[+off];
        if (say.innerHTML !== words) say.innerHTML = words;
      };
      range.oninput = show;
      return show;
    },
    why(root) {
      const w = t.why, [box, say] = parts(root, `<span>${w.ask}</span>` + w.cases.map((c) => `<button type="button">${c}</button>`).join(""), `<ul class="steps"></ul>`);
      const s = scene(box, [[["pc", "laptop", t.pc, "", "pc"]], [["net", "net", w.net]], [["laptop", "pc", w.laptop]]]);
      const steps = $(".steps", root), buttons = $$("button", root);
      const run = async (n) => {
        const bad = [2, 0, 9][n], add = (i) => steps.insertAdjacentHTML("beforeend", `<li class="${i === bad ? "no" : ""}"><b>${i === bad ? "✗" : "✓"}</b>${w.steps[i][+(i === bad)]}</li>`);
        only(buttons, buttons[n]);
        s.clear(); steps.replaceChildren(); say.innerHTML = "";
        s.mark("net", ""); s.mark("laptop", "");
        s.lines([["pc", "net", ""], ["net", "laptop", ""]]);
        if (!await s.send("search", ["pc", "net"], bad === 0)) return;
        add(0);
        s.mark("net", bad === 0 ? "no" : "on");
        s.lines([["pc", "net", bad === 0 ? "stop" : "on"], ["net", "laptop", ""]]);
        if (bad !== 0) {
          if (!await s.send("search", ["net", "laptop"], bad === 2)) return;
          add(1); add(2);
          s.mark("laptop", bad === 2 ? "no" : "on");
          s.lines([["pc", "net", "on"], ["net", "laptop", bad === 2 ? "stop" : "on"]]);
        }
        say.innerHTML = w.said[n];
      };
      buttons.forEach((b, i) => { b.onclick = () => run(i); });
      return () => run(0);
    },
  };

  // Tabs: the arrows move between them, the address remembers the choice.
  function tabs(list, make, chosen) {
    const bar = document.createElement("div");
    bar.setAttribute("role", "tablist");
    const pick = (i, by) => {
      list.forEach((p, n) => { p.hidden = n !== i; bar.children[n].setAttribute("aria-selected", n === i); bar.children[n].tabIndex = n === i ? 0 : -1; });
      if (by) bar.children[i].focus({ preventScroll: true });
      chosen?.(list[i], by);
    };
    list.forEach((p, i) => {
      const b = document.createElement("button");
      b.type = "button"; b.innerHTML = make(p); b.setAttribute("role", "tab"); b.setAttribute("aria-controls", p.id); b.id = "tab-" + p.id;
      p.setAttribute("role", "tabpanel"); p.setAttribute("aria-labelledby", b.id);
      b.onclick = () => pick(i, true);
      b.onkeydown = (e) => { const d = { ArrowRight: 1, ArrowDown: 1, ArrowLeft: -1, ArrowUp: -1 }[e.key]; if (d) { e.preventDefault(); pick((i + d + list.length) % list.length, true); } };
      bar.append(b);
    });
    const byHash = () => { const i = list.findIndex((p) => "#" + p.id === location.hash); if (i >= 0) { pick(i); list[i].scrollIntoView(); } return i >= 0; };
    addEventListener("hashchange", byHash);
    // A second click on the same link does not change the address.
    addEventListener("click", (e) => { const a = e.target.closest?.("a[href^='#']"); if (a && a.hash === location.hash) byHash(); });
    return { bar, pick, byHash };
  }
  const tasks = $$(".task"), starts = {};
  const taskTabs = tabs(tasks, (p) => icon(p.dataset.icon) + `<span>${p.dataset.short}</span>`, (p, by) => {
    (starts[p.id] ||= TASKS[p.id]($(".try", p)))();
    if (by) try { history.replaceState(history.state, "", "#" + p.id); } catch { /* only the address stays */ }
  });
  taskTabs.bar.className = "choose";
  $(".tasks").prepend(taskTabs.bar);
  const systems = $$(".install > div");
  systems.forEach((p) => { p.id ||= "servers"; });
  const osTabs = tabs(systems, (p) => $("h3", p).textContent);
  osTabs.bar.className = "os";
  $(".install").before(osTabs.bar);
  if (!osTabs.byHash()) osTabs.pick(Math.max(0, systems.findIndex((p) => p.id === mine)));
  if (!taskTabs.byHash()) taskTabs.pick(1);

  // The program's own window. On a phone it opens on a page of its own.
  const screen = $(".screen"), link = $("a", screen), pages = document.createElement("div");
  const small = matchMedia("(max-width: 700px)");
  let frame, ready = false, page = "networks";
  const open = (p) => {
    page = p;
    if (small.matches) { location.href = link.href + "&page=" + p; return; }
    only([...pages.children], pages.children[Object.keys(t.pages).indexOf(p)]);
    if (ready) frame.contentWindow.postMessage({ page: p }, "*");
    if (frame) return;
    frame = document.createElement("iframe");
    frame.title = t.window;
    frame.onload = () => { ready = true; frame.contentWindow.postMessage({ page }, "*"); };
    frame.src = link.href + "&page=" + p;
    screen.replaceChildren(frame);
  };
  pages.className = "pages";
  pages.innerHTML = Object.entries(t.pages).map(([p, name]) => `<button type="button" data-page="${p}">${name}</button>`).join("");
  $(".window").prepend(pages);
  for (const b of $$("[data-page]")) b.onclick = () => { open(b.dataset.page); if (b.className === "goto" && !small.matches) $("#try").scrollIntoView(); };
  link.onclick = (e) => { if (!small.matches) { e.preventDefault(); open(page); } };
})();
