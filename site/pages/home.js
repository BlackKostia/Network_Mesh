"use strict";
/* What a visitor can try on the home page: the networks at the top, a drawing
   for every task and the program's own window. The page says everything without
   this file too; here are only the words that change. */
(() => {
  const TEXTS = {
    uk: {
      install: (os) => `Встановити для ${os}`,
      nets: ["Усі мережі вимкнено. Увімкніть хоча б одну.", "Працює одна мережа. Увімкніть ще одну: ця не вимкнеться.", "Працюють дві мережі одночасно. Увімкніть третю: перші дві не вимкнуться.", "Працюють усі три мережі одночасно. Натисніть будь-який пристрій."],
      opens: (d, n, k) => `<b>${d}: відкрито.</b> З'єднання йде через мережу «${n}» (${k}), решта мереж працює далі.`,
      closed: (d, n) => `<b>${d}: не відкривається.</b> Мережу «${n}» вимкнено. Увімкніть її перемикачем.`,
      pages: { home: "Огляд", networks: "Мережі", devices: "Пристрої", house: "Вдома", bridges: "Доступ іншим", access: "Програми й сайти", check: "Чому не працює?" }, window: "Програма APP_NAME з вигаданими мережами",
back: "Назад", hold: "Пауза", play: "Грати", again: "Спочатку", next: "Далі",
      pc: "Ваш комп'ютер", app: "APP_NAME", internet: "Інтернет", ask: "запит", answer: "відповідь", photo: "Фото", photos: "Фото", films: "Фільми", docs: "Документи",
      files: { phone: "Ваш телефон", inNet: "у вашій мережі Tailscale", guest: "Телефон гостя", noApp: "у вашому Wi-Fi", way: "ваша мережа Tailscale", wifi: "ваш Wi-Fi", got: "фото прийшло", link: "QR-код", toPhone: "На свій телефон", toGuest: "Гостю вдома",
        own: ["Ви вибираєте фото на комп'ютері й телефон, на який його надіслати.", "APP_NAME надсилає фото вашою мережею Tailscale. Інші його не бачать.", "Фото на телефоні. У хмару його не завантажували."],
        other: ["APP_NAME робить QR-код. Гість наводить на нього камеру телефона.", "Телефон гостя просить фото у вашого комп'ютера через ваш Wi-Fi.", "Комп'ютер віддає фото. Встановлювати гостеві нічого не треба."] },
      bridge: { share: "Ви відкрили друзям:", wants: "Друг просить:", friend: "Комп'ютер друга", only: "лише мережа «Друзі»", friends: "Мережа «Друзі»", home: "Мережа «Дім»", bridge: "міст", yes: "відкрито", no: "закрито", got: "отримав", nothing: "нічого не отримав", stopped: "зупинив",
        say: (x, open) => [`Друг просить ${x}. Запит іде мережею «Друзі» і приходить на ваш комп'ютер.`, ...open
          ? ["Ваш комп'ютер є в обох мережах. APP_NAME бачить, що ви це відкрили, і передає запит у мережу «Дім».", "Відповідь повертається тим самим шляхом. Решти вашого дому друг не бачить."]
          : ["APP_NAME бачить, що ви цього не відкривали, і зупиняє запит.", "Друг нічого не отримує. Щоб дозволити, увімкніть перемикач угорі."]] },
      programs: { mail: "Пошта", game: "Гра", web: "Браузер", ways: ["VPN «Робота»", "VPN «Ігри»", "Без VPN"], direct: "напряму", short: ["VPN «Робота»", "VPN «Ігри»", "без VPN"],
        say: (x, way) => way < 2 ? `${x} іде в інтернет через VPN «${way ? "Ігри" : "Робота"}».` : `${x} іде в інтернет напряму, без VPN.`,
        both: "Обидва VPN увімкнено одночасно, і вони не заважають один одному.", one: "Усі програми працюють разом. Змініть шлях будь-якої вгорі." },
      tv: { cases: ["VPN працює", "VPN обірвався"], tv: "Телевізор", console: "Приставка", noApp: "без програми VPN", vpn: "Сервер VPN", tunnel: "тунель VPN", film: "фільм", works: "працює", broken: "обірвався", no: "без інтернету", stopped: "зупинив",
        say: [["Ви один раз вписуєте в телевізорі чотири числа, які показує APP_NAME. Тепер його запити приходять на ваш комп'ютер.", "APP_NAME передає запит у тунель VPN, а сервер VPN далі в інтернет.", "Фільм повертається тим самим шляхом. Програми VPN на телевізорі немає."],
          ["Телевізор просить фільм, але VPN обірвався. APP_NAME зупиняє запит.", "Телевізор лишається без інтернету, а не йде напряму.", "Коли VPN повернеться, усе запрацює саме."]] },
      lock: { web: "Браузер", vpn: "Сервер VPN", direct: "Напряму", without: "без VPN", site: "Сайт", tunnel: "тунель VPN", guard: "Захист «Без VPN немає інтернету»", cut: "Обірвати VPN", back: "Повернути VPN", on: "захист увімкнено", off: "захист вимкнено", works: "працює", broken: "обірвався", closed: "закрито", sees: "бачить адресу VPN", seesYou: "бачить вашу адресу",
        works3: ["Запит іде тунелем VPN на його сервер.", "Сервер VPN передає запит сайту. Сайт бачить адресу VPN, а не вашу.", "Відповідь повертається тим самим тунелем."],
        leak: ["VPN обірвався, тунелю більше немає.", "Комп'ютер мовчки йде іншим шляхом, напряму. Сайт бачить вашу справжню адресу.", "Сторінка відкрилася, тож ви нічого не помітили. Увімкніть захист і порівняйте."],
        held: ["VPN обірвався, тунелю більше немає.", "Комп'ютер пробує піти напряму, але APP_NAME це зупиняє.", "Інтернету немає, доки VPN не повернеться. Сайт вашої адреси не побачив."] },
      pause: { ask: "Котра година:", times: ["Вечір, 20:00", "Ніч, 23:00", "Ранок, 08:00"], phone: "Телефон дитини", console: "Приставка", kids: "група «Діти»", router: "Роутер", stop: "пауза", go: "кінець паузи", yes: "є інтернет", no: "без інтернету",
        say: [["Увечері всі пристрої виходять в інтернет через роутер.", "У APP_NAME ви задали розклад: група «Діти» без інтернету з 22:00 до 07:00."],
          ["О 22:00 APP_NAME із вашого комп'ютера каже роутеру: пауза для групи «Діти».", "Роутер більше не пускає телефон і приставку в інтернет.", "Ваш комп'ютер працює як завжди."],
          ["О 07:00 APP_NAME каже роутеру закінчити паузу.", "Телефон і приставка знову виходять в інтернет."]] },
      why: { ask: "Що сталося:", cases: ["Ноутбук вимкнено", "Мережу вимкнено", "Усе гаразд"], net: "VPN «Дім»", laptop: "Ноутбук удома", check: "перевірка", yes: "працює", no: "вимкнено",
        say: [["APP_NAME перевіряє VPN «Дім»: він працює.", "Далі перевіряє ноутбук: він не відповідає.", "Причину знайдено: ноутбук вимкнений або не має зв'язку. Увімкніть його."],
          ["APP_NAME перевіряє VPN «Дім»: його вимкнено.", "Причину знайдено, далі можна не шукати. Програма запропонує ввімкнути VPN."],
          ["APP_NAME перевіряє VPN «Дім»: він працює.", "Далі перевіряє ноутбук: він відповідає.", "Увесь шлях працює, ноутбук відкривається."]] },
    },
    en: {
      install: (os) => `Install for ${os}`,
      nets: ["All networks are off. Turn on at least one.", "One network works. Turn on another: this one stays on.", "Two networks work at the same time. Turn on the third: the first two stay on.", "All three networks work at the same time. Press any device."],
      opens: (d, n, k) => `<b>${d}: open.</b> The connection goes through the network “${n}” (${k}), and the other networks keep working.`,
      closed: (d, n) => `<b>${d}: does not open.</b> The network “${n}” is off. Turn it on with the switch.`,
      pages: { home: "Overview", networks: "Networks", devices: "Devices", house: "At home", bridges: "Access for others", access: "Apps and sites", check: "Why doesn't it work?" }, window: "The program APP_NAME with invented networks",
      back: "Back", hold: "Pause", play: "Play", again: "Again", next: "Next",
      pc: "Your computer", app: "APP_NAME", internet: "Internet", ask: "request", answer: "answer", photo: "Photo", photos: "Photos", films: "Films", docs: "Documents",
      files: { phone: "Your phone", inNet: "in your Tailscale network", guest: "Guest's phone", noApp: "in your Wi-Fi", way: "your Tailscale network", wifi: "your Wi-Fi", got: "photo arrived", link: "QR code", toPhone: "To my own phone", toGuest: "To a guest at home",
        own: ["You choose a photo on the computer and the phone to send it to.", "APP_NAME sends the photo through your Tailscale network. Nobody else sees it.", "The photo is on the phone. It was never uploaded to a cloud."],
        other: ["APP_NAME makes a QR code. The guest points the phone's camera at it.", "The guest's phone asks your computer for the photo through your Wi-Fi.", "The computer hands over the photo. The guest installs nothing."] },
      bridge: { share: "You opened to friends:", wants: "A friend asks for:", friend: "Friend's computer", only: "only the network “Friends”", friends: "Network “Friends”", home: "Network “Home”", bridge: "bridge", yes: "open", no: "closed", got: "got it", nothing: "got nothing", stopped: "stopped it",
        say: (x, open) => [`A friend asks for ${x}. The request goes through the network “Friends” and comes to your computer.`, ...open
          ? ["Your computer is in both networks. APP_NAME sees that you opened this and passes the request into the network “Home”.", "The answer returns the same way. Your friend does not see the rest of your home."]
          : ["APP_NAME sees that you have not opened this and stops the request.", "Your friend gets nothing. To allow it, turn on the switch above."]] },
      programs: { mail: "Mail", game: "Game", web: "Browser", ways: ["VPN “Work”", "VPN “Games”", "No VPN"], direct: "directly", short: ["VPN “Work”", "VPN “Games”", "no VPN"],
        say: (x, way) => way < 2 ? `${x}: to the internet through the VPN “${way ? "Games" : "Work"}”.` : `${x}: to the internet directly, without a VPN.`,
        both: "Both VPNs are on at the same time and do not disturb each other.", one: "All the programs work together. Change the way of any of them above." },
      tv: { cases: ["The VPN works", "The VPN dropped"], tv: "Television", console: "Console", noApp: "no VPN app", vpn: "VPN server", tunnel: "VPN tunnel", film: "film", works: "works", broken: "dropped", no: "no internet", stopped: "stopped it",
        say: [["You type four numbers that APP_NAME shows into the television, once. Now its requests come to your computer.", "APP_NAME passes the request into the VPN tunnel, and the VPN server passes it on to the internet.", "The film returns the same way. There is no VPN app on the television."],
          ["The television asks for a film, but the VPN has dropped. APP_NAME stops the request.", "The television stays without internet and does not go directly.", "When the VPN is back, everything works again by itself."]] },
      lock: { web: "Browser", vpn: "VPN server", direct: "Directly", without: "without a VPN", site: "Site", tunnel: "VPN tunnel", guard: "Protection “No internet without a VPN”", cut: "Break the VPN", back: "Bring the VPN back", on: "protection on", off: "protection off", works: "works", broken: "dropped", closed: "closed", sees: "sees the VPN's address", seesYou: "sees your address",
        works3: ["The request goes through the VPN tunnel to its server.", "The VPN server passes the request to the site. The site sees the address of the VPN, not yours.", "The answer returns through the same tunnel."],
        leak: ["The VPN has dropped, and the tunnel is gone.", "The computer silently takes another way, directly. The site sees your real address.", "The page has opened, so you noticed nothing. Turn on the protection and compare."],
        held: ["The VPN has dropped, and the tunnel is gone.", "The computer tries to go directly, but APP_NAME stops it.", "There is no internet until the VPN is back. The site has not seen your address."] },
      pause: { ask: "The time is:", times: ["Evening, 20:00", "Night, 23:00", "Morning, 08:00"], phone: "Child's phone", console: "Console", kids: "group “Children”", router: "Router", stop: "pause", go: "end of pause", yes: "has internet", no: "no internet",
        say: [["In the evening all devices reach the internet through the router.", "In APP_NAME you set a timetable: the group “Children” has no internet from 22:00 to 07:00."],
          ["At 22:00 APP_NAME on your computer tells the router: a pause for the group “Children”.", "The router does not let the phone and the console into the internet any more.", "Your computer works as usual."],
          ["At 07:00 APP_NAME tells the router to end the pause.", "The phone and the console are on the internet again."]] },
      why: { ask: "What happened:", cases: ["The laptop is off", "The network is off", "All is well"], net: "VPN “Home”", laptop: "Laptop at home", check: "check", yes: "works", no: "off",
        say: [["APP_NAME checks the VPN “Home”: it works.", "Then it checks the laptop: no answer.", "The cause is found: the laptop is off or has no connection. Turn it on."],
          ["APP_NAME checks the VPN “Home”: it is off.", "The cause is found, there is no need to look further. The program offers to turn on the VPN."],
          ["APP_NAME checks the VPN “Home”: it works.", "Then it checks the laptop: it answers.", "The whole way works, and the laptop opens."]] },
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
      if (box.checked && !calm.matches) $(".wire i", net).animate([{ left: 0, opacity: 1 }, { left: "calc(100% - 14px)", opacity: 1, offset: .45 }, { left: "calc(100% - 14px)", opacity: 1, offset: .55 }, { left: 0, opacity: 1 }], { duration: 1600, easing: "ease-in-out" });
    };
  }
  const agent = navigator.userAgent;
  const mine = /Android/.test(agent) ? "android" : /iPhone|iPad/.test(agent) ? "" : /Windows/.test(agent) ? "windows" : /Mac/.test(agent) ? "macos" : /Linux/.test(agent) ? "linux" : "";
  const NAMES = { linux: "Linux", windows: "Windows", macos: "macOS", android: "Android" };
  if (mine) Object.assign($("#get"), { textContent: t.install(NAMES[mine]), href: "#" + mine });

  /* A drawing: what stands where, the ways between them and what travels along.
     Everything runs from left to right, on a narrow screen from top to bottom.
     A thing is [id, icon, name, note, color]; a frame is a computer with things
     inside. A way is [from, to, color, look, words]: "pipe" is a VPN or another
     private network, "thin" an ordinary connection, "cut" a broken one, "idle"
     one that nothing uses now. */
  function scene(root, columns) {
    const thing = ([id, pic, name, note = "", color = ""]) => `<div class="node ${color}" data-id="${id}">${icon(pic)}<b>${name}</b><small>${note}</small></div>`;
    const part = (x) => x.items ? `<div class="frame ${x.across ? "across" : ""}"><b>${icon("laptop")}${x.name}</b><div>${x.items.map(thing).join("")}</div></div>` : thing(x);
    root.className = "scene";
    root.innerHTML = "<svg aria-hidden='true'></svg>" + columns.map((c) => `<div class="col">${c.map(part).join("")}</div>`).join("");
    const svg = $("svg", root), node = (id) => $(`[data-id="${id}"]`, root);
    let ways = [], paths = new Map(), turn = 0, tall;
    const draw = () => {
      if (!root.clientWidth) return;
      root.classList.toggle("tall", tall = root.clientWidth < 640);
      const o = root.getBoundingClientRect(), box = (id) => { const r = node(id).getBoundingClientRect(); return { x: r.x - o.x - root.clientLeft, y: r.y - o.y - root.clientTop, w: r.width, h: r.height }; };
      paths = new Map();
      svg.innerHTML = ways.map(([a, b, color, look, words]) => {
        const p = box(a), q = box(b);
        const [x, y, X, Y] = tall ? [p.x + p.w / 2, p.y + p.h, q.x + q.w / 2, q.y] : [p.x + p.w, p.y + p.h / 2, q.x, q.y + q.h / 2];
        const mx = (x + X) / 2, my = (y + Y) / 2, d = tall ? `M${x} ${y}C${x} ${my} ${X} ${my} ${X} ${Y}` : `M${x} ${y}C${mx} ${y} ${mx} ${Y} ${X} ${Y}`;
        return `<g class="way ${color} ${look}" data-way="${a} ${b}">` + (look === "pipe" ? `<path class="wall" d="${d}"/><path class="hole" d="${d}"/>` : `<path class="thin" d="${d}"/>`)
          + (look === "cut" ? `<circle cx="${mx}" cy="${my}" r="15"/><path class="cross" d="M${mx - 8} ${my - 8}l16 16M${mx + 8} ${my - 8}l-16 16"/>` : "")
          + (words && !tall ? `<text class="mid" x="${mx}" y="${my - 20 - Math.abs(Y - y) * .55}">${words}</text>` : "") + "</g>";
      }).join("");
      for (const g of $$("g", svg)) paths.set(g.dataset.way, $("path", g));
    };
    new ResizeObserver(draw).observe(root);
    const along = (a, b) => {
      const there = paths.get(a + " " + b), path = there || paths.get(b + " " + a), all = path.getTotalLength();
      // It stops short of the things, not to cover their names; between things that
      // stand close it goes above the way.
      const edge = Math.min(34, all * .3), up = !tall && all < 50 ? 26 : 0;
      return Array.from({ length: 13 }, (_, i) => { const { x, y } = path.getPointAtLength(edge + (all - 2 * edge) * (there ? i : 12 - i) / 12); return { x, y: y - up }; });
    };
    return {
      show(l, marks) {
        ways = l; draw();
        for (const n of $$(".node", root)) { n.classList.remove("yes", "no", "off"); const small = $("small", n); n.dataset.note ??= small.textContent; small.textContent = n.dataset.note; }
        this.mark(marks);
      },
      mark(marks = {}) { for (const [id, [look, note]] of Object.entries(marks)) { const n = node(id); n.classList.remove("yes", "no", "off"); if (look) n.classList.add(look); if (note !== undefined) $("small", n).textContent = note; } },
      clear() { turn++; $$(".packet", root).forEach((p) => p.remove()); },
      // Resolves to false if something else was started meanwhile.
      async send(ids, words, stopped) {
        const mine = turn, p = document.createElement("div");
        p.className = "packet"; p.innerHTML = `<span>${words}</span>`;
        root.append(p);
        for (let i = 1; i < ids.length; i++) {
          await p.animate(along(ids[i - 1], ids[i]).map(({ x, y }) => ({ transform: `translate(${x}px, ${y}px)` })), { duration: calm.matches ? 1 : 1300, easing: "ease-in-out", fill: "forwards" }).finished.catch(() => {});
          if (mine !== turn) return false;
          if (i < ids.length - 1) await new Promise((r) => setTimeout(r, calm.matches ? 0 : 350));
          if (mine !== turn) return false;
        }
        if (stopped) p.classList.add("stop");
        await new Promise((r) => setTimeout(r, stopped ? 1100 : 500));
        p.remove();
        return mine === turn;
      },
    };
  }

  /* A task: controls, a drawing and its steps in words. plan() gives the steps for
     what is chosen: { say, ways, marks, go: [ids], word, stop, then: marks after it }. */
  function task(root, controls, columns, plan) {
    root.innerHTML = `<div class="controls">${controls}</div><div></div><ol class="steps"></ol><div class="keys"><button type="button">${t.back}</button><button type="button"></button><button type="button">${t.next}</button></div>`;
    const s = scene(root.children[1], columns), list = $(".steps", root), [back, pause, next] = $(".keys", root).children;
    let steps = [], at = 0, playing = !calm.matches, timer;
    const label = () => { pause.textContent = playing ? t.hold : at === steps.length - 1 ? t.again : t.play; back.disabled = at === 0; next.disabled = at === steps.length - 1; };
    const go = async (n) => {
      clearTimeout(timer);
      s.clear();
      at = n;
      const x = steps[n];
      [...list.children].forEach((li, i) => { li.className = i < n ? "done" : i === n ? "now" : ""; if (i === n) li.setAttribute("aria-current", "step"); else li.removeAttribute("aria-current"); });
      label();
      s.show(x.ways, x.marks);
      if (x.go && !await s.send(x.go, x.word, x.stop)) return;
      s.mark(x.then);
      if (at !== n) return;
      if (n === steps.length - 1) { playing = false; label(); return; }
      if (playing) timer = setTimeout(() => go(n + 1), x.go ? 1700 : 3200);
    };
    const start = () => {
      steps = plan();
      list.innerHTML = steps.map((x) => `<li><button type="button">${x.say}</button></li>`).join("");
      $$("button", list).forEach((b, i) => { b.onclick = () => { playing = false; go(i); }; });
      playing = !calm.matches;
      go(0);
    };
    back.onclick = () => { playing = false; go(at - 1); };
    next.onclick = () => { playing = false; go(at + 1); };
    pause.onclick = () => {
      if (playing) { playing = false; clearTimeout(timer); label(); return; }
      playing = true;
      go(at === steps.length - 1 ? 0 : at);
    };
    // The first time it waits until somebody can see it.
    const seen = new IntersectionObserver((e) => { if (e.some((x) => x.isIntersecting)) { seen.disconnect(); start(); } }, { threshold: .4 });
    steps = plan(); s.show(steps[0].ways, steps[0].marks);
    return { start, first: () => { seen.disconnect(); seen.observe(root.children[1]); } };
  }
  const only = (list, b) => list.forEach((x) => x.setAttribute("aria-pressed", x === b));
  // Buttons of which one is chosen.
  const choice = (root, name, then) => { const all = $$(`[data-choice=${name}]`, root); all.forEach((b, i) => { b.onclick = () => { only(all, b); then(i); }; }); };
  const buttons = (name, words, chosen) => words.map((w, i) => `<button type="button" data-choice="${name}" aria-pressed="${i === chosen}">${w}</button>`).join("");
  const turned = (id, words, on) => `<label><input class="switch" type="checkbox" role="switch" id="${id}" autocomplete="off"${on ? " checked" : ""}>${words}</label>`;
  const APP = (note, id = "app") => [id, "net", t.app, note, "green"];

  const TASKS = {
    files(root) {
      const w = t.files;
      let guest = 0;
      const T = task(root, buttons("to", [icon("phone") + w.toPhone, icon("person") + w.toGuest], 0),
        [[{ name: t.pc, across: true, items: [["photo", "photo", t.photo], APP()] }], [["phone", "phone", w.phone, w.inNet, "blue"], ["guest", "phone", w.guest, w.noApp]]], () => {
          const ways = [["photo", "app", "green", "thin"], ["app", "phone", "blue", guest ? "idle" : "pipe", guest ? "" : w.way], ["app", "guest", "", guest ? "thin" : "idle", guest ? w.wifi : ""]];
          const marks = guest ? { phone: ["off"] } : { guest: ["off"] };
          return guest ? [{ say: w.other[0], ways, marks, go: ["app", "guest"], word: w.link }, { say: w.other[1], ways, marks, go: ["guest", "app", "photo"], word: t.ask }, { say: w.other[2], ways, marks, go: ["photo", "app", "guest"], word: t.photo, then: { guest: ["yes", w.got] } }]
            : [{ say: w.own[0], ways, marks, go: ["photo", "app"], word: t.photo }, { say: w.own[1], ways, marks, go: ["app", "phone"], word: t.photo, then: { phone: ["yes", w.got] } }, { say: w.own[2], ways, marks: { ...marks, phone: ["yes", w.got] } }];
        });
      choice(root, "to", (i) => { guest = i; T.start(); });
      return T;
    },
    bridge(root) {
      const w = t.bridge, things = [["films", "film"], ["photos", "photo"], ["docs", "doc"]], names = things.map(([id]) => t[id]);
      let wants = 0;
      const open = (i) => $("#share-" + things[i][0]).checked;
      const T = task(root, `<div><span>${w.share}</span>${things.map(([id], i) => turned("share-" + id, names[i], !i)).join("")}</div><div><span>${w.wants}</span>${buttons("wants", names, 0)}</div>`,
        [[["friend", "pc", w.friend, w.only, "lilac"]], [{ name: t.pc, across: true, items: [["f", "globe", w.friends, "", "lilac"], APP(w.bridge), ["h", "globe", w.home, "", "blue"]] }], things.map(([id, pic], i) => [id, pic, names[i], "", "blue"])], () => {
          const id = things[wants][0], ok = open(wants), say = w.say(names[wants].toLowerCase(), ok);
          const ways = [["friend", "f", "lilac", "pipe"], ["f", "app", "green", "thin"], ["app", "h", "green", ok ? "thin" : "idle"], ...things.map(([x], i) => ["h", x, "blue", ok && x === id ? "pipe" : "idle"])];
          const marks = Object.fromEntries(things.map(([x], i) => [x, [open(i) ? "" : "off", open(i) ? w.yes : w.no]]));
          return [{ say: say[0], ways, marks, go: ["friend", "f"], word: t.ask },
            ok ? { say: say[1], ways, marks, go: ["f", "app", "h", id], word: t.ask } : { say: say[1], ways, marks, go: ["f", "app"], word: t.ask, stop: true, then: { app: ["no", w.stopped] } },
            ok ? { say: say[2], ways, marks, go: [id, "h", "app", "f", "friend"], word: names[wants], then: { friend: ["yes", w.got] } } : { say: say[2], ways, marks: { ...marks, app: ["no", w.stopped], friend: ["no", w.nothing] } }];
        });
      const asks = $$("[data-choice=wants]", root);
      choice(root, "wants", (i) => { wants = i; T.start(); });
      things.forEach(([id], i) => { $("#share-" + id).onchange = () => { wants = i; only(asks, asks[i]); T.start(); }; });
      return T;
    },
    programs(root) {
      const w = t.programs, list = [["mail", "mail", 0], ["game", "game", 1], ["web", "globe", 2]], colors = ["amber", "blue", ""];
      const T = task(root, list.map(([id, , way]) => `<label>${w[id]}: <select id="way-${id}" autocomplete="off">${w.short.map((n, i) => `<option value="${i}"${i === way ? " selected" : ""}>${n}</option>`).join("")}</select></label>`).join(""),
        [[{ name: t.pc, items: list.map(([id, pic]) => [id, pic, w[id]]) }], [["w0", "shield", w.ways[0], "", "amber"], ["w1", "shield", w.ways[1], "", "blue"], ["w2", "arrow", w.ways[2], w.direct]], [["net", "globe", t.internet]]], () => {
          const way = list.map(([id]) => +$("#way-" + id).value), used = new Set(way);
          const ways = [...list.map(([id], i) => [id, "w" + way[i], colors[way[i]], way[i] < 2 ? "pipe" : "thin"]), ...[0, 1, 2].map((i) => ["w" + i, "net", colors[i], used.has(i) ? "thin" : "idle"])];
          const marks = Object.fromEntries([0, 1, 2].filter((i) => !used.has(i)).map((i) => ["w" + i, ["off"]]));
          return [...list.map(([id], i) => ({ say: w.say(w[id], way[i]), ways, marks, go: [id, "w" + way[i], "net"], word: w[id] })), { say: used.has(0) && used.has(1) ? w.both : w.one, ways, marks }];
        });
      for (const [id] of list) $("#way-" + id).onchange = T.start;
      return T;
    },
    tv(root) {
      const w = t.tv;
      let broken = 0;
      const T = task(root, buttons("tv", w.cases, 0),
        [[["tv", "tv", w.tv, w.noApp], ["console", "game", w.console, w.noApp]], [{ name: t.pc, items: [APP()] }], [["vpn", "shield", w.vpn, "", "blue"]], [["net", "globe", t.internet]]], () => {
          const say = w.say[broken], off = ["no", w.no];
          const ways = [["tv", "app", "green", "thin"], ["console", "app", "green", "thin"], ["app", "vpn", "blue", broken ? "cut" : "pipe"], ["vpn", "net", "blue", broken ? "idle" : "thin"]];
          const marks = { vpn: broken ? ["no", w.broken] : ["", w.works] };
          if (broken) return [{ say: say[0], ways, marks, go: ["tv", "app"], word: t.ask, stop: true, then: { app: ["no", w.stopped] } }, { say: say[1], ways, marks: { ...marks, tv: off, console: off } },
            { say: say[2], ways: [ways[0], ways[1], ["app", "vpn", "blue", "pipe"], ["vpn", "net", "blue", "thin"]], marks: { vpn: ["yes", w.works] }, go: ["tv", "app", "vpn", "net"], word: t.ask }];
          return [{ say: say[0], ways, marks, go: ["tv", "app"], word: t.ask }, { say: say[1], ways, marks, go: ["app", "vpn", "net"], word: t.ask }, { say: say[2], ways, marks, go: ["net", "vpn", "app", "tv"], word: w.film, then: { tv: ["yes", w.film] } }];
        });
      choice(root, "tv", (i) => { broken = i; T.start(); });
      return T;
    },
    lock(root) {
      const w = t.lock;
      let on = true;
      const T = task(root, `<button type="button" class="main">${w.cut}</button>${turned("guard", w.guard)}`,
        [[{ name: t.pc, across: true, items: [["web", "globe", w.web], APP()] }], [["vpn", "shield", w.vpn, "", "blue"], ["direct", "arrow", w.direct, w.without]], [["site", "doc", w.site]]], () => {
          const held = !on && $("#guard").checked, say = on ? w.works3 : held ? w.held : w.leak, guard = [$("#guard").checked ? "yes" : "", $("#guard").checked ? w.on : w.off];
          const ways = [["web", "app", "green", "thin"], ["app", "vpn", "blue", on ? "pipe" : "cut", on ? w.tunnel : ""], ["vpn", "site", "blue", on ? "thin" : "idle"], ["app", "direct", "", on ? "idle" : held ? "cut" : "thin"], ["direct", "site", "", on || held ? "idle" : "thin"]];
          const marks = { app: guard, vpn: on ? ["", w.works] : ["no", w.broken], direct: held ? ["no", w.closed] : on ? ["off"] : [""] };
          if (on) return [{ say: say[0], ways, marks, go: ["web", "app", "vpn"], word: t.ask }, { say: say[1], ways, marks, go: ["vpn", "site"], word: t.ask, then: { site: ["yes", w.sees] } }, { say: say[2], ways, marks: { ...marks, site: ["yes", w.sees] }, go: ["site", "vpn", "app", "web"], word: t.answer }];
          return [{ say: say[0], ways: ways.map((x) => x[1] === "direct" || x[0] === "direct" ? [x[0], x[1], "", "idle"] : x), marks: { ...marks, direct: ["off"] } },
            held ? { say: say[1], ways, marks, go: ["web", "app"], word: t.ask, stop: true } : { say: say[1], ways, marks, go: ["web", "app", "direct", "site"], word: t.ask, then: { site: ["no", w.seesYou] } },
            held ? { say: say[2], ways, marks: { ...marks, web: ["off"] } } : { say: say[2], ways, marks: { ...marks, site: ["no", w.seesYou] }, go: ["site", "direct", "app", "web"], word: t.answer }];
        });
      const button = $("button.main", root);
      button.onclick = () => { on = !on; button.textContent = on ? w.cut : w.back; T.start(); };
      $("#guard").onchange = T.start;
      return T;
    },
    pause(root) {
      const w = t.pause;
      let time = 1;
      const T = task(root, `<span>${w.ask}</span>${buttons("time", w.times, 1)}`,
        [[["phone", "phone", w.phone, w.kids], ["console", "game", w.console, w.kids], { name: t.pc, items: [APP()] }], [["router", "router", w.router]], [["net", "globe", t.internet]]], () => {
          const say = w.say[time], yes = ["yes", w.yes], no = ["no", w.no];
          const ways = (off) => [["phone", "router", "", off ? "cut" : "thin"], ["console", "router", "", off ? "cut" : "thin"], ["app", "router", "green", "thin"], ["router", "net", "", "thin"]];
          const marks = (x) => ({ phone: x, console: x });
          if (time === 0) return [{ say: say[0], ways: ways(), marks: marks(yes), go: ["phone", "router", "net"], word: t.ask }, { say: say[1], ways: ways(), marks: marks(yes) }];
          if (time === 1) return [{ say: say[0], ways: ways(), marks: marks(yes), go: ["app", "router"], word: w.stop }, { say: say[1], ways: ways(true), marks: marks(no), go: ["phone", "router"], word: t.ask, stop: true }, { say: say[2], ways: ways(true), marks: marks(no), go: ["app", "router", "net"], word: t.ask, then: { app: yes } }];
          return [{ say: say[0], ways: ways(true), marks: marks(no), go: ["app", "router"], word: w.go }, { say: say[1], ways: ways(), marks: marks(yes), go: ["phone", "router", "net"], word: t.ask }];
        });
      choice(root, "time", (i) => { time = i; T.start(); });
      return T;
    },
    why(root) {
      const w = t.why;
      let what = 0;
      const T = task(root, `<span>${w.ask}</span>${buttons("what", w.cases, 0)}`,
        [[{ name: t.pc, items: [APP()] }], [["vpn", "shield", w.net, "", "blue"]], [["laptop", "laptop", w.laptop, "", "blue"]]], () => {
          const say = w.say[what], yes = ["yes", w.yes], no = ["no", w.no], ok = what === 2;
          const ways = (n) => [["app", "vpn", "blue", what === 1 ? n ? "cut" : "idle" : "pipe"], ["vpn", "laptop", "blue", what === 1 ? "idle" : what === 0 && n > 1 ? "cut" : "pipe"]];
          if (what === 1) return [{ say: say[0], ways: ways(0), marks: { laptop: ["off"] }, go: ["app", "vpn"], word: w.check, stop: true, then: { vpn: no } }, { say: say[1], ways: ways(1), marks: { vpn: no, laptop: ["off"] } }];
          return [{ say: say[0], ways: ways(0), go: ["app", "vpn"], word: w.check, then: { vpn: yes } }, { say: say[1], ways: ways(1), marks: { vpn: yes }, go: ["vpn", "laptop"], word: w.check, stop: !ok, then: { laptop: ok ? yes : no } },
            { say: say[2], ways: ways(2), marks: { vpn: yes, laptop: ok ? yes : no } }];
        });
      choice(root, "what", (i) => { what = i; T.start(); });
      return T;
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
    (starts[p.id] ||= TASKS[p.id]($(".try", p))).first();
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
