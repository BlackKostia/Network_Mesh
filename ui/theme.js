"use strict";
/* Light, dark, or as the system has it. Loaded before the page, so that it
   never shows in the other colors first. */

const systemDark = matchMedia("(prefers-color-scheme: dark)");
let themeChosen = "", themeOfSystem, themeTold; // the second is what the program knows of the system, if it does
try { themeChosen = localStorage.getItem("theme") || ""; } catch { /* only the first moment looks different */ }

// around is what the program says about itself. In a browser, the browser knows
// the system; and while another computer is shown, nothing is said.
function useTheme(chosen, around) {
  if (chosen !== themeChosen) try { localStorage.setItem("theme", chosen); } catch { /* as above */ }
  themeChosen = chosen;
  if (around.window) themeOfSystem = around.dark ?? undefined;
  const dark = drawTheme(), now = chosen + dark;
  if (!around.window || themeTold === now) return;
  themeTold = now;
  api("host/theme", { theme: chosen, dark }).catch(() => { themeTold = undefined; }); // the title bar and what else the system draws
}
function drawTheme() {
  const dark = themeChosen ? themeChosen === "dark" : themeOfSystem ?? systemDark.matches;
  document.documentElement.dataset.theme = dark ? "dark" : "light";
  return dark;
}
systemDark.addEventListener("change", () => { drawTheme(); if (state) render(); });
drawTheme();
