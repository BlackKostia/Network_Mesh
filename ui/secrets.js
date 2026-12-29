// Saved passwords and keys. They are encrypted, and the system holds the key.

// secretsState says what is wrong, or is empty.
function secretsState() {
  const s = state.secrets;
  if (far || !s) return "";
  if (s.kind && s.used) return s.kind === "lost" ? "lost" : "locked";
  return s.open > 0 ? "open" : s.unsaved > 0 ? "unsaved" : "";
}

const damageSeen = new Set();

function showSecrets() {
  go("settings");
  document.getElementById("keys")?.scrollIntoView({ block: "center" });
}

let askingVault = false; // the system shows a question of its own
async function askVault(action, done) {
  if (askingVault) return;
  askingVault = true;
  render();
  try {
    await api("host/vault", { action });
    toast(t(done));
  } catch (e) { toast(e.message); } finally { askingVault = false; }
  await refresh(true);
}

function secretsSettings() {
  const s = state.secrets, bad = secretsState();
  if (!s) return null;
  const button = (action, done, first) => h("button", { id: "key-" + action, className: first ? "primary" : "", disabled: askingVault, onclick: () => action === "renew"
    ? confirmBox(t("vk_renew_t"), t("vk_renew"), () => askVault("renew", done)) : askVault(action, done) }, t("vk_" + action));
  const locked = s.kind === "locked", where = s.kind ? "" : s.by;
  // The service lacks the key before sign-in, or nothing else can hold it.
  const protect = s.canBoot && (s.service || s.kind === "none");
  return h("section", { id: "keys" }, h("div", { className: "row" }, h("h2", {}, t("vk_title")), about("safe")),
    h("p", { className: "dim" }, where ? t("vk_by_" + where) : t(s.kind === "none" ? "vk_none" : "vk_t")),
    bad && h("div", { className: "note " + (bad === "lost" ? "bad" : "warn"), style: "margin:0" }, t("vk_" + bad + "_t", s.open || s.unsaved)),
    !bad && s.service && s.canBoot && h("div", { className: "note warn", style: "margin:0" }, t("vk_early")),
    s.boot && host.os !== "android" && h("p", { className: "dim small" }, t("vk_disk")),
    host.window ? h("div", { className: "row" },
      locked && button("unlock", "vk_unlocked", true),
      protect && button("protect", "vk_protected", !locked),
      s.kind && s.used ? button("renew", "vk_renewed") : "")
      : (protect || locked) && h("p", { className: "dim small" }, t("vk_terminal"), " ", h("code", { className: "mono" }, "network-mesh protect")),
    s.kind === "none" && !s.canBoot && h("p", { className: "dim small" }, t("vk_install")));
}
