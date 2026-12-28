"use strict";
/* The program is made for a window of a computer. This makes "Try it" usable on
   a phone too: tabs at the bottom instead of the menu, a list and its details
   one after the other instead of side by side, and the phone's Back button. It
   only runs on the site, after the program's own scripts. */
(() => {
  const TABS = ["home", "networks", "devices", "bridges"]; // the rest is behind "More"
  const small = matchMedia("(max-width: 700px), (max-height: 500px) and (pointer: coarse)");
  const moreText = { uk: "Ще" }[new URLSearchParams(location.search).get("lang")] || "More";
  const body = document.body, nav = $("nav"), main = $("main");
  const tabs = h("div", { id: "tabs", role: "navigation" }), back = h("button", { id: "back", onclick: () => history.back() });
  const shade = h("div", { id: "shade", onclick: () => more(false) });
  body.append(back, shade, tabs);

  let inside = false; // whether the details are open, not the list
  const more = (on) => { body.classList.toggle("more", on); draw(); };

  function draw() {
    const two = !!main.querySelector(".split");
    body.classList.toggle("inside", inside && two);
    back.replaceChildren("‹ " + t(page));
    tabs.replaceChildren(...TABS.filter((p) => $("nav-" + p)).map((p) => h("button", { "aria-current": page === p ? "page" : null, onclick: () => { more(false); go(p); main.querySelector(".page, .side")?.scrollTo(0, 0); } },
      icon(p), h("span", { className: "cut" }, t(p)), $("nav-" + p).querySelector(".count")?.cloneNode(true) || "")),
    h("button", { "aria-current": TABS.includes(page) ? null : "page", "aria-expanded": String(body.classList.contains("more")), onclick: () => more(!body.classList.contains("more")) },
      h("span", { className: "dots", "aria-hidden": "true" }, "⋯"), h("span", { className: "cut" }, moreText)));
  }

  // Each screen is an entry of the browser's history.
  const screen = () => ({ page, inside, topic: helpTopic, net: inside ? selected : "", row: inside ? statsRow : "" });
  const same = (a, b) => JSON.stringify(a) === JSON.stringify(b);
  function remember() {
    if (small.matches && state && !same(history.state, screen())) history[history.state ? "pushState" : "replaceState"](screen(), "");
  }
  addEventListener("popstate", (e) => {
    if (!e.state) return;
    if ($("dialog").open || body.classList.contains("more")) { // Back only closes what lies on top
      $("dialog").close();
      more(false);
      history.pushState(screen(), "");
      return;
    }
    const s = e.state;
    plainGo(s.page, () => { helpTopic = s.topic; if (s.net) selected = s.net; if (s.row) statsRow = s.row; });
    inside = s.inside;
    draw();
  });

  // A link to one network, or to the statistics of one, opens its details.
  const plainGo = go;
  go = (p, then) => {
    inside = !!then && (p === "networks" || p === "stats");
    plainGo(p, then);
    more(false);
    remember();
  };
  const open = (e) => {
    if (e.target.closest?.(".side .net") && !e.target.closest(".switch")) inside = true;
    setTimeout(() => { draw(); remember(); });
  };
  document.addEventListener("click", open, true);
  document.addEventListener("keydown", (e) => { if (e.key === "Enter" || e.key === " ") open(e); }, true);

  const fit = () => body.classList.toggle("phone", small.matches);
  small.addEventListener("change", fit);
  fit();
  new MutationObserver(() => { draw(); if (!history.state) remember(); }).observe(main, { childList: true });
  draw();

  // The home page of the site shows this window and names the page to open.
  const show = (p) => { if ($("nav-" + p)) go(p); };
  addEventListener("message", (e) => { if (e.source === parent) show(e.data?.page); });
  const first = new URLSearchParams(location.search).get("page"), wait = first && setInterval(() => { if ($("nav-home")) { clearInterval(wait); show(first); } }, 50);
})();
