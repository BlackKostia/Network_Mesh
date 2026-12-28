"use strict";
/* Files: straight to a device, or as a link for the others */

const direct = (d) => !!(d.net.p && d.peer?.files);

// pickHere is for a page in a browser, where the program has no dialog.
const pickHere = (many) => new Promise((done) => {
  const i = h("input", { type: "file", multiple: many, onchange: () => done([...i.files]) });
  i.addEventListener("cancel", () => done([]));
  i.click();
});
async function upload(path, query, file) {
  const r = await ask(`/api/${path}?${new URLSearchParams({ ...query, name: file.name })}`, { method: "POST", body: file });
  const data = await r.json().catch(() => { throw new Error(t("lost")); });
  if (!r.ok) throw new Error(data.code ? t("e_" + data.code, data.detail) : data.error);
  return data;
}

// fileFailed is called by the window.
const fileFailed = (name, e) => { toast(`${name}: ${STRINGS.en["e_" + e.code] ? t("e_" + e.code, e.detail) : e.error}`); refresh(true); };

async function sendTo(d) {
  if (!direct(d)) return linkFile(d.net);
  const to = { net: d.net.side, host: d.host };
  try {
    if (host.window) {
      if (!(await api("host/send", to)).count) return;
    } else {
      const files = await pickHere(true);
      if (!files.length) return;
      (async () => { for (const f of files) await upload("file/send", to, f).catch((e) => toast(`${f.name}: ${e.message}`)); refresh(true); })();
    }
    const show = () => go("devices", () => { deviceView = "files"; });
    if (mini()) full(show); else show();
    setTimeout(() => refresh(true), 300);
  } catch (e) { toast(e.message); }
}

// sendFile asks for the device first. Only those that take files are offered.
function sendFile() {
  const list = allDevices().filter((d) => direct(d) && d.online).sort((a, b) => a.name.localeCompare(b.name));
  if (!list.length) return dialog(t("fl_choose"), [h("p", {}, t("fl_nobody")), h("div", { className: "row" }, h("button", { type: "button", onclick: () => linkFile() }, t("fl_link")))], null);
  menu(t("fl_choose"), t("fl_whom"), list.map((d) => [d.name, d.net.name, () => { $("dialog").close(); sendTo(d); }]));
}

function linkFile(n) {
  const via = n?.side || state.profiles.find((p) => p.state === "on")?.id || networks().flatMap((x) => x.devs)[0];
  dialog(t("fl_link"), [
    h("p", { className: "dim small" }, t("fl_link_t")),
    field(t("n_via"), sideSelect("via", via, "guests")),
    field(t("n_long"), select("hours", "24", LIMITS.map((x) => [String(x), limitName(x)]))),
    check("once", true, t("n_once"), t("fl_once_h")),
  ], async (f) => {
    const v = { via: f.get("via"), once: f.has("once"), expires: ends(f.get("hours")) };
    let id;
    if (host.window) ({ id } = await api("host/send", v));
    else {
      const [file] = await pickHere(false);
      if (file) ({ id } = await upload("file/link", v, file));
    }
    if (!id) return;
    await refresh(true);
    setTimeout(() => shareInvite(id));
  }).querySelector(".actions .primary").textContent = t("fl_pick");
}

function filesView() {
  const s = state.settings, list = state.files || [], links = state.invites.filter((v) => v.kind === "file" && !over(v));
  const set = (change) => act("settings", { ...s, ...change }, t("s_saved"));
  const pick = async () => { try { const { path } = await api("host/folder", {}); if (path) await set({ filesDir: path }); } catch (e) { toast(e.message); } };
  return [
    h("div", { className: "item" }, h("label", { className: "check" }, toggle("take-files", !s.noFiles, (on) => set({ noFiles: !on }), t("fl_take")),
      h("span", {}, t("fl_take"), h("div", { className: "dim small" }, t("fl_take_h")))),
      h("div", { className: "row wrap" }, h("span", { className: "grow small cut", title: state.filesDir }, t("fl_dir", state.filesDir)),
        host.window && [h("button", { onclick: () => act("host/folder", { open: state.filesDir }) }, t("fl_open")), h("button", { onclick: pick }, t("fl_change"))])),
    links.length > 0 && [h("h2", {}, t("fl_links")), h("div", { className: "list" }, links.map(inviteItem))],
    h("h2", {}, t("fl_last")),
    list.length ? h("div", { className: "list" }, list.map(fileItem)) : h("p", { className: "dim" }, t("fl_none")),
  ];
}

function fileItem(f) {
  const part = f.size > 0 ? Math.min(100, Math.round(f.done / f.size * 100)) : 0, going = f.state === "going";
  return h("div", { className: "item" },
    h("div", { className: "row wrap" },
      h("div", { className: "path" }, h("strong", {}, f.name), h("span", { className: "dim small" }, t(f.in ? "fl_from" : "fl_to", f.device, sideOf(f.net).name))),
      h("div", { className: "acts" }, h("span", { className: "pill " + { done: "ok", error: "bad", going: "" }[f.state] }, t("fl_" + f.state)),
        h("button", { className: "quiet", onclick: () => act("file/forget", { id: f.id }) }, t(going ? "cancel" : "fl_forget")))),
    going && f.size > 0 && h("progress", { max: 100, value: part, "aria-label": f.name }),
    h("div", { className: "meta small dim" }, h("span", {}, going && f.size > 0 ? `${bytes(f.done)} / ${bytes(f.size)}` : bytes(f.done)), h("span", {}, when(f.time)),
      f.error && h("span", { className: "err" }, STRINGS.en["e_" + f.error] ? t("e_" + f.error, f.device) : f.error)));
}
