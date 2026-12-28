"use strict";
/* The animation of a bridge between two VPNs: a document goes from a computer in
   the first one, through a laptop that is in both, to a printer in the second.
   It fills every element with the class two-vpns, in the language of the page.
   A narrow screen gets the same drawing from top to bottom. */
(() => {
  const TEXTS = {
    uk: {
      pc: "Домашній ПК", printer: "Принтер", laptop: "НОУТБУК", both: "увімкнено два VPN одночасно",
      home: "VPN Дім", office: "VPN Офіс", wires: ["VPN Дім", "VPN Офіс"], bridge: "міст", apart: "не з'єднані",
      passes: "APP_NAME передає з одного VPN у другий", only: "має лише VPN Дім", there: "лише в офісі",
      back: "Назад", pause: "Пауза", play: "Грати", next: "Далі", count: (n, all) => `${n} з ${all}`,
      about: "Домашній ПК у VPN Дім, ноутбук з двома VPN і APP_NAME, принтер у VPN Офіс",
      steps: [
        ["На ноутбуці два VPN, але вони не з'єднані", "Через VPN «Дім» ноутбук бачить домашній ПК, через VPN «Офіс» бачить принтер. Документ від ПК доходить до ноутбука й там зупиняється."],
        ["APP_NAME з'єднує два VPN мостом", "У мості ви вказуєте: доступ отримує «Дім», відкривається «Офіс», пристрій 10.80.0.50, обидва порти 9100."],
        ["ПК друкує на адресу ноутбука у VPN «Дім»", "На ПК додано принтер з адресою 10.20.0.2, порт 9100. VPN «Офіс» на ПК не потрібен."],
        ["APP_NAME перекладає документ в інший VPN", "Програма приймає документ з VPN «Дім» і відправляє його у VPN «Офіс»."],
        ["Документ приходить на принтер", "Домашній ПК отримав доступ лише до цього принтера, а не до всього офісу."],
      ],
    },
    en: {
      pc: "Home PC", printer: "Printer", laptop: "LAPTOP", both: "two VPNs on at the same time",
      home: "VPN Home", office: "VPN Office", wires: ["Home", "Office"], bridge: "bridge", apart: "not joined",
      passes: "APP_NAME passes from one VPN to the other", only: "has only VPN Home", there: "only in the office",
      back: "Back", pause: "Pause", play: "Play", next: "Next", count: (n, all) => `${n} of ${all}`,
      about: "A home PC in the VPN Home, a laptop with two VPNs and APP_NAME, a printer in the VPN Office",
      steps: [
        ["The laptop has two VPNs, but they are not joined", "Through the VPN “Home” the laptop sees the home PC, through the VPN “Office” it sees the printer. A document from the PC reaches the laptop and stops there."],
        ["APP_NAME joins the two VPNs with a bridge", "In the bridge you set: “Home” gets access, “Office” is opened, the device is 10.80.0.50, both ports are 9100."],
        ["The PC prints to the laptop's address in the VPN “Home”", "The PC has a printer with the address 10.20.0.2, port 9100. It does not need the VPN “Office”."],
        ["APP_NAME moves the document into the other VPN", "The program takes the document from the VPN “Home” and sends it into the VPN “Office”."],
        ["The document arrives at the printer", "The home PC got access to this printer only, not to the whole office."],
      ],
    },
  };
  // Where the document starts and ends in each step (0 the PC, 1 the VPN Home on
  // the laptop, 2 the VPN Office on it, 3 the printer), and whether the bridge is on.
  const MOVES = [[0, 1, false], [0, 0, true], [0, 1, true], [1, 2, true], [2, 3, true]];
  const WAIT = 500, MOVE = 1900, STEP = 7000; // ms

  const word = (x, y, s, small) => `<text x="${x}" y="${y}" class="${small ? "small" : "big"}">${s}</text>`;
  const box = (color, x, y, w, h, tx, ty, name, note) =>
    `<g class="${color}"><rect x="${x}" y="${y}" width="${w}" height="${h}" rx="10"/>${word(tx, ty, name)}${word(tx, ty + 20, note, true)}</g>`;
  const paper = `<g class="paper"><rect x="-13" y="-17" width="26" height="34" rx="4"/><path d="M-7-7H7M-7 0H7M-7 7H2"/></g>`;

  const wide = (t) => ({
    size: "0 0 680 232", stops: [68, 248, 432, 612].map((x) => [x, 152]),
    svg: box("blue", 6, 70, 124, 110, 68, 96, t.pc, "10.20.0.5") + box("amber", 550, 70, 124, 110, 612, 96, t.printer, "10.80.0.50")
      + `<rect class="frame" x="196" y="10" width="288" height="214" rx="14"/>` + word(340, 36, t.laptop) + word(340, 55, t.both, true)
      + box("blue", 206, 70, 84, 110, 248, 96, t.home, "10.20.0.2") + box("amber", 390, 70, 84, 110, 432, 96, t.office, "10.80.0.7")
      + `<path class="wire" d="M68 152H248M432 152H612"/>`
      + `<g class="on">${box("green", 298, 70, 84, 110, 340, 96, "APP_NAME", t.bridge)}<path class="join" d="M248 152H432"/></g>`
      + `<g class="off"><path class="cross" d="M328 140l24 24M352 140l-24 24"/>${word(340, 100, t.apart, true)}</g>`
      + word(340, 208, t.passes, true) + word(163, 140, t.wires[0], true) + word(517, 140, t.wires[1], true)
      + word(68, 206, t.only, true) + word(612, 206, t.there, true)
      + `<path class="tick" d="M638 46l7 8 14-15"/>`,
  });
  const tall = (t) => ({
    size: "0 0 360 500", stops: [35, 191, 335, 465].map((y) => [58, y]),
    svg: box("blue", 20, 4, 320, 62, 206, 30, t.pc, `10.20.0.5, ${t.only}`) + box("amber", 20, 434, 320, 62, 206, 460, t.printer, `10.80.0.50, ${t.there}`)
      + `<rect class="frame" x="6" y="92" width="348" height="318" rx="14"/>` + word(206, 118, t.laptop) + word(206, 138, t.both, true)
      + box("blue", 20, 160, 320, 62, 206, 186, t.home, "10.20.0.2") + box("amber", 20, 304, 320, 62, 206, 330, t.office, "10.80.0.7")
      + `<path class="wire" d="M58 35V191M58 335V465"/>`
      + `<g class="on">${box("green", 20, 232, 320, 62, 206, 258, "APP_NAME", t.bridge)}<path class="join" d="M58 191V335"/></g>`
      + `<g class="off"><path class="cross" d="M46 251l24 24M70 251l-24 24"/>${word(206, 268, t.apart, true)}</g>`
      + word(206, 391, t.passes, true) + `<path class="tick" d="M306 460l7 8 14-15"/>`,
  });

  for (const root of document.querySelectorAll(".two-vpns")) {
    const t = TEXTS[document.documentElement.lang] || TEXTS.en;
    root.innerHTML = `<svg role="img" aria-label="${t.about}"></svg><div class="words"><b></b><p></p></div>
      <div class="keys"><button type="button">${t.back}</button><button type="button"></button><button type="button">${t.next}</button><span></span></div>`;
    const svg = root.querySelector("svg"), [title, text] = root.querySelector(".words").children;
    const [back, pause, next, count] = root.querySelector(".keys").children;
    const still = matchMedia("(prefers-reduced-motion: reduce)");
    let step = 0, since = performance.now(), running = !still.matches, stops, doc, narrow, width;
    const say = (n) => { [title.textContent, text.textContent] = [`${n + 1}. ${t.steps[n][0]}`, t.steps[n][1]]; };
    const show = (n) => {
      step = (n + t.steps.length) % t.steps.length;
      since = performance.now();
      say(step);
      count.textContent = t.count(step + 1, t.steps.length);
      svg.classList.toggle("joined", MOVES[step][2]);
      svg.classList.toggle("done", step === t.steps.length - 1);
    };
    const draw = () => {
      if (width === (width = root.clientWidth)) return;
      // As much room as the longest step needs, or the page below would jump.
      const words = title.parentElement;
      words.style.minHeight = "";
      words.style.minHeight = Math.max(...t.steps.map((_, i) => { say(i); return words.offsetHeight; })) + "px";
      say(step);
      if (narrow === (narrow = width < 620)) return;
      const d = (narrow ? tall : wide)(t);
      svg.setAttribute("viewBox", d.size);
      svg.innerHTML = d.svg + paper;
      stops = d.stops;
      doc = svg.lastElementChild;
    };
    const tick = () => {
      const now = performance.now(), [from, to] = MOVES[step];
      let p = still.matches ? 1 : Math.min(1, Math.max(0, (now - since - WAIT) / MOVE));
      p = p * p * (3 - 2 * p);
      doc.setAttribute("transform", `translate(${stops[from].map((a, i) => a + (stops[to][i] - a) * p)})`);
      if (running && now - since > STEP) show(step + 1);
      requestAnimationFrame(tick);
    };
    const label = () => { pause.textContent = running ? t.pause : t.play; };
    back.onclick = () => show(step - 1);
    next.onclick = () => show(step + 1);
    pause.onclick = () => { running = !running; since = performance.now() - (running ? 0 : WAIT + MOVE); label(); };
    label();
    draw();
    show(0);
    new ResizeObserver(draw).observe(root);
    tick();
  }
})();
