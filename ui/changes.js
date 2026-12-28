"use strict";
/* What's new: CHANGELOG.md and CHANGELOG.en.md, which are in the program */

const CHANGE_OF = { windows: "Windows", linux: "Linux", darwin: "macOS", android: "Android" };

// readChanges returns the versions, the newest first. A change that begins with
// the names of systems, "Windows and Linux: …", is only about these.
function readChanges(text) {
  const out = [];
  for (const line of text.split("\n")) {
    if (line.startsWith("## ")) out.push({ version: line.slice(3).trim(), changes: [] });
    else if (line.startsWith("- ")) {
      if (!out.length) out.push({ version: "", changes: [] }); // the notes of one release
      const of = /^- ((?:Windows|Linux|macOS|Android|, | і | and )+): /.exec(line);
      out.at(-1).changes.push({ text: line.slice(2).trim(), about: of ? of[1].split(/, | і | and /) : null });
    }
  }
  return out;
}

// inMyLanguage takes one part of the notes of a release: they begin in
// Ukrainian, and each other language has its name above.
const inMyLanguage = (notes) => {
  const [uk, ...more] = notes.split(/^## (.+?)\s*$/m), parts = { [LANGUAGES.uk]: uk };
  for (let i = 0; i < more.length; i += 2) parts[more[i]] = more[i + 1];
  return parts[LANGUAGES[state.settings.language]] || parts[LANGUAGES.en] || uk;
};

const changeText = (s) => s.split(/(`[^`]+`)/).map((x) => x.startsWith("`") ? h("code", {}, x.slice(1, -1)) : rich(x));
function changeList(changes) {
  const here = CHANGE_OF[host.os], lines = (l) => h("ul", {}, l.map((c) => h("li", {}, changeText(c.text))));
  const mine = changes.filter((c) => !here || !c.about || c.about.includes(here)), others = changes.filter((c) => !mine.includes(c));
  return [mine.length > 0 && lines(mine),
    others.length > 0 && h("details", { className: "others", open: !mine.length }, h("summary", {}, t("n_others", others.length)), lines(others))];
}

// showChanges opens the versions that came after the one before, or the last.
async function showChanges(keep) {
  const from = !far && state.updatedFrom;
  let list;
  try {
    const all = await api("changes");
    list = readChanges(all[state.settings.language] || all.en).filter((v) => v.changes.length);
  } catch (e) { return toast(e.message); }
  const since = list.findIndex((v) => v.version === from), fresh = since > 0 ? since : 1;
  dialog(t("u_notes"), h("div", { className: "changes" }, list.map((v, i) => h("details", { open: i < fresh },
    h("summary", {}, h("h2", {}, /^\d/.test(v.version) ? t("u_title", v.version) : v.version),
      v.version === state.version ? h("span", { className: "tag" }, t("n_yours")) : from && i < fresh && h("span", { className: "tag" }, t("n_new"))),
    h("div", {}, changeList(v.changes))))));
  $("dialog").classList.add("wide");
  $("dialog").querySelector(".actions .primary").focus(); // not the first line of the list
  if (from && keep !== true) act("news/seen", {});
}

// showNext tells about a version that is not installed yet.
function showNext(r) {
  const changes = readChanges(inMyLanguage(r.notes)).flatMap((v) => v.changes);
  if (!changes.length) return openURL(r.page);
  dialog(t("n_next", r.version), h("div", { className: "changes one" }, changeList(changes)), null,
    h("button", { type: "button", onclick: () => openURL(r.page) }, t("n_page")));
  $("dialog").classList.add("wide");
}

// The version that brought the page "At home" and the other new places. "?" is
// a very old one.
const NEW_PLACES = "0.31.0";
const older = (a, b) => { const x = a.split(".").map(Number), y = b.split(".").map(Number), i = x.findIndex((n, i) => n !== y[i]); return a === "?" || i >= 0 && x[i] < y[i]; };
const MOVED = ["pauses", "sites", "bridges", "check", "programs", "ports", "settings"];
const showMoved = () => { dialog(t("mv_title"), [h("p", {}, t("mv_all")), h("table", { className: "names moved" }, h("tbody", {}, MOVED.map((k) => h("tr", {}, h("td", {}, t("mv_" + k)), h("td", {}, h("strong", {}, t("mv_" + k + "_to")))))))], null); $("dialog").classList.add("medium"); };

// newsNote is there once after an update. Whoever knows the old places is told
// that nothing is gone, and where everything can be opened at once.
const newsNote = () => older(state.updatedFrom, NEW_PLACES) ? h("div", { className: "note update places" },
  h("strong", {}, t("mv_note", state.version)), h("p", {}, t("mv_note_t")),
  h("label", { className: "check" }, toggle("news-expert", expert(), setExpert, t("s_expert")), h("span", {}, t("s_expert"), h("div", { className: "dim small" }, t("mv_expert")))),
  h("div", { className: "row" }, h("button", { onclick: showMoved }, t("mv_where")), h("button", { onclick: () => showChanges(true) }, t("u_notes")),
    primary(t("t_seen"), () => act("news/seen", {})))) : h("div", { className: "note update" }, h("strong", { className: "grow" }, t("n_done", state.version)),
  h("div", { className: "row" }, h("button", { className: "primary", onclick: showChanges }, t("u_notes")),
    h("button", { className: "quiet", onclick: () => act("news/seen", {}) }, t("t_seen"))));
