'use strict';
// The phone's pages. The app behind them answers ask(); see MainActivity.kt.

const $ = (id) => document.getElementById(id);
const waiting = new Map();
let lastAsk = 0;

function ask(method, args) {
  return new Promise((ok, fail) => {
    waiting.set(++lastAsk, { ok, fail });
    Android.ask(lastAsk, method, JSON.stringify(args || {}));
  });
}
function answer(id, text) {
  const w = waiting.get(id), a = JSON.parse(text);
  waiting.delete(id);
  if (!w) return;
  if (a.error) w.fail(a.error); else w.ok(a.ok);
}

// h builds an element. Texts always go in as text, never as HTML.
function h(tag, props, ...inside) {
  const [name, ...classes] = tag.split('.');
  const e = document.createElement(name || 'div');
  if (classes.length) e.className = classes.join(' ');
  for (const [k, v] of Object.entries(props || {})) {
    if (v == null || v === false) continue;
    if (k.startsWith('on')) e.addEventListener(k.slice(2), v);
    else if (k === 'value') e.value = v;
    else e.setAttribute(k, v === true ? '' : v);
  }
  e.append(...inside.flat(3).filter((x) => x != null && x !== false && x !== ''));
  return e;
}
const ICONS = {
  networks: 'M5 17a3 3 0 1 0 6 0 3 3 0 1 0-6 0M13 17a3 3 0 1 0 6 0 3 3 0 1 0-6 0M9 6a3 3 0 1 0 6 0 3 3 0 1 0-6 0M10.7 8.7 9.2 14.2M13.3 8.7l1.5 5.5',
  devices: 'M3 5h13v9H3zM6 18h7M9.5 14v4M18 9h3v10h-5v-5',
  internet: 'M3 12a9 9 0 1 0 18 0 9 9 0 1 0-18 0M3 12h18M12 3c5 5 5 13 0 18M12 3c-5 5-5 13 0 18',
  more: 'M4 7h16M4 12h16M4 17h16', back: 'M15 5l-7 7 7 7', add: 'M12 5v14M5 12h14', right: 'M9 5l7 7-7 7',
  copy: 'M9 9h11v11H9zM5 15H4V4h11v1', scan: 'M4 8V4h4M16 4h4v4M20 16v4h-4M8 20H4v-4M8 8h3v3H8zM13 13h3v3h-3z', file: 'M6 3h8l4 4v14H6zM14 3v4h4', text: 'M5 6h14M5 11h14M5 16h9',
  check: 'M5 12l5 5 9-10',
};
// fill is replaceChildren, which older phones do not have.
function fill(e, ...inside) {
  e.textContent = '';
  e.append(...inside);
}
function icon(name) {
  const s = document.createElementNS('http://www.w3.org/2000/svg', 'svg');
  const p = document.createElementNS('http://www.w3.org/2000/svg', 'path');
  s.setAttribute('viewBox', '0 0 24 24');
  s.setAttribute('aria-hidden', 'true');
  p.setAttribute('d', ICONS[name]);
  s.append(p);
  return s;
}

let state = null;
let tab = LOOK.get('tab') || 'networks';
let pages = []; // what is open above the tab: {title, draw, live}
let expected = null; // the switch that has just been turned, until the state agrees
let justAdded = ''; // the network whose sign-in page should open by itself
const TABS = ['networks', 'devices', 'internet', 'more'];
const KINDS = [['tailscale', 'Tailscale'], ['headscale', 'Headscale'], ['wireguard', 'WireGuard'], ['openvpn', 'OpenVPN'], ['zerotier', 'ZeroTier']];
const kindOf = (n) => n.kind === 'tailscale' && n.server ? 'headscale' : n.kind;
const kindName = (k) => KINDS.find((x) => x[0] === k)[1];
const netOf = (id) => state.nets.find((n) => n.id === id);

function explain(code, detail) {
  return TEXT['e_' + code] ? t('e_' + code, { d: detail }) : t('e_failed', { d: [code, detail].filter(Boolean).join(' ') });
}
let toastTimer;
function toast(text) {
  $('toast').textContent = text;
  $('toast').classList.add('on');
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => $('toast').classList.remove('on'), Math.max(2500, text.length * 70));
}
const oops = (e) => toast(explain(e.code, e.detail));

// act asks for a change and shows what came of it.
async function act(method, args) {
  try {
    const r = await ask(method, args);
    await refresh();
    return { ok: r };
  } catch (e) {
    oops(e);
    await refresh();
    return null;
  }
}

let drawn = '';
async function refresh(force) {
  try {
    // Whole at once, because a press can draw the page in between.
    const [now, links] = await Promise.all([ask('state'), ask('phone.links').catch(() => [])]);
    state = { ...now, links };
  } catch (e) { return oops(e); }
  state.skip = state.skip || [];
  state.apps = state.apps || {};
  if (expected != null && state.on === expected) expected = null;
  const n = justAdded && netOf(justAdded);
  if (n && n.state === 'login' && n.url) {
    justAdded = '';
    openURL(n.url);
  } else if (n && n.state === 'on') justAdded = '';
  const now = JSON.stringify([state, expected]);
  if (!force && now === drawn) return;
  drawn = now;
  const page = pages[pages.length - 1];
  if (!page || page.live) draw();
}
const openURL = (url) => ask('phone.open', { url }).catch(oops);

function draw() {
  const page = pages[pages.length - 1];
  const main = $('main'), top = main.scrollTop;
  const focus = document.activeElement && document.activeElement.dataset.key;
  $('head').className = page ? 'inner' : '';
  fill($('head'), ...[
    page && h('button.icon', { 'aria-label': t('back'), onclick: goBack }, icon('back')),
    h('h1', {}, page ? page.title() : t(tab)),
    !page && tab === 'networks' && state.nets.length > 0 && h('button.icon', { 'aria-label': t('add_title'), onclick: () => push(addPage()) }, icon('add')),
    !page && tab === 'devices' && state.nets.length > 0 && h('button.icon', { 'aria-label': t('add_device'), onclick: () => push(devicePage()) }, icon('add')),
  ].filter(Boolean));
  fill(main, ...[(page ? page.draw : { networks, devices, internet, more }[tab])()].flat(3).filter(Boolean));
  $('tabs').hidden = !!page;
  fill($('tabs'), ...TABS.map((x) => h('button', { 'aria-current': x === tab && 'page', onclick: () => { tab = x; draw(); main.scrollTop = 0; } }, icon(x), t(x))));
  main.scrollTop = top;
  if (focus) document.querySelector(`[data-key="${CSS.escape(focus)}"]`)?.focus({ preventScroll: true });
}
function push(page) {
  if (pages.length) pages[pages.length - 1].top = $('main').scrollTop;
  else push.top = $('main').scrollTop;
  pages.push(page);
  draw();
  $('main').scrollTop = 0;
}
// goBack answers whether there was anything to go back from.
function goBack() {
  if ($('sheet').open) {
    $('sheet').close();
    return true;
  }
  if (pages.length) {
    pages.pop();
    draw();
    $('main').scrollTop = (pages.length ? pages[pages.length - 1].top : push.top) || 0;
    return true;
  }
  if (tab !== 'networks') {
    tab = 'networks';
    draw();
    return true;
  }
  return false;
}
function home(to) {
  pages = [];
  tab = to || tab;
  draw();
  $('main').scrollTop = 0;
}

// ---- small parts

const button = (text, onclick, kind) => h('button.button' + (kind ? '.' + kind : ''), { type: 'button', onclick }, text);
function toggle(on, label, change) {
  return h('button.switch', { role: 'switch', 'aria-checked': String(on), 'aria-label': label, 'data-key': 's:' + label, onclick: () => change(!on) }, h('i'));
}
const note = (kind, title, text, ...buttons) => h('.note' + (kind ? '.' + kind : ''), {}, title && h('b', {}, title), text, buttons.length > 0 && h('.buttons', {}, buttons));
const link = (title, sub, onclick, pic) => h('button.row', { onclick }, pic && icon(pic), h('.grow', {}, h('.name', {}, title), sub && h('.small', {}, sub)), icon('right'));

function sheet(...inside) {
  const d = $('sheet');
  fill(d, ...inside.flat(3).filter(Boolean));
  if (!d.open) d.showModal();
  d.scrollTop = 0;
}
$('sheet').addEventListener('click', (e) => { if (e.target === $('sheet')) $('sheet').close(); });

function confirmIt(title, text, yes, doIt) {
  sheet(h('h3', {}, title), h('p', {}, text), h('.buttons', {},
    button(yes, () => { $('sheet').close(); doIt(); }, 'bad'), button(t('cancel'), () => $('sheet').close())));
}
function copyRow(label, value) {
  return value && h('.row', {}, h('.grow', {}, h('.small', {}, label), h('.mono', {}, value)),
    h('button.icon', { 'aria-label': t('copy') + ': ' + label, onclick: () => ask('phone.copy', { text: value }).then(() => toast(t('copied')), oops) }, icon('copy')));
}
function size(n) {
  const units = t('units').split(' ');
  let i = 0;
  while (n >= 1000 && i < 4) { n /= 1000; i++; }
  return (i && n < 10 ? n.toFixed(1) : Math.round(n)).toLocaleString(LANGS[LANG]) + '\u00a0' + units[i];
}

// ---- Networks

function dotOf(n) {
  if (!n.on || !state.on) return '';
  return { on: 'ok', starting: 'busy', login: 'warn', approval: 'warn', noanswer: 'bad', error: 'bad' }[n.state] || '';
}
function stateText(n) {
  if (!n.on) return t('st_off');
  if (!state.on) return t('st_paused');
  return t('st_' + n.state);
}
function stateClass(n) {
  const d = dotOf(n);
  return d === 'warn' || d === 'bad' ? '.' + d : '';
}

async function turn(on) {
  expected = on;
  draw();
  try {
    if (await ask('phone.turn', { on }) === false) {
      expected = null;
      toast(t('refused'));
    }
  } catch (e) {
    expected = null;
    oops(e);
  }
  // If Android takes the VPN away in the same moment, the state is right.
  setTimeout(() => { expected = null; refresh(true); }, 5000);
  refresh(true);
}

function mainSwitch() {
  const on = expected != null ? expected : state.on;
  const nets = state.nets.filter((n) => n.on), up = nets.filter((n) => n.state === 'on');
  let title = 'vpn_off', sub = t('sum_off'), dot = '';
  if (on && expected != null) { title = 'vpn_starting'; sub = ''; dot = 'busy'; }
  else if (on && state.offline) { title = 'vpn_offline'; sub = t('sum_offline'); dot = 'bad'; }
  else if (on && !nets.length) { title = 'vpn_on'; sub = t('sum_none'); dot = 'warn'; }
  else if (on) {
    const busy = nets.some((n) => n.state === 'starting');
    title = up.length === nets.length ? 'vpn_on' : busy ? 'vpn_starting' : 'vpn_part';
    dot = up.length === nets.length ? 'ok' : busy ? 'busy' : 'warn';
    sub = t('sum_on', { a: up.length, b: nets.length });
  }
  return h('.card', {}, h('.main', {}, h('span.dot' + (dot && '.' + dot)), h('.grow', {}, h('.big', {}, t(title)), sub && h('.small', {}, sub)), toggle(on, t('vpn'), turn)));
}

const names = (c) => ({ r: c.range, a: netOf(c.first)?.name, b: netOf(c.second)?.name });
const conflictNote = (c) => note('warn', '', t(c.second ? 'conflict_text' : 'conflict_lan', names(c)),
  ...(c.second ? [button(t('prefer', { a: names(c).b }), () => first(c.second))] : []));
// Several can come at once, so the list of networks shows only that they are there.
function conflicts() {
  return state.on && state.conflicts.length > 0 && h('.card.alert', {}, link(t('conflict'), t('conflict_sub', { a: state.conflicts.length }), () => push({
    live: true,
    title: () => t('conflict'),
    draw: () => state.conflicts.length ? [h('p.hint', {}, t('conflict_why')), state.conflicts.map(conflictNote)] : h('.empty', {}, t('conflict_none')),
  })));
}
function first(id) {
  const ids = state.nets.map((n) => n.id).filter((x) => x !== id);
  return act('order', { ids: [id, ...ids] });
}

// The saved keys are encrypted, and Android holds the key to them.
function secretsNote() {
  const s = state.secrets;
  if (!s || !s.kind || !s.used && !s.unsaved) return null;
  return note(s.kind === 'lost' ? 'bad' : 'warn', t('vk_title'), t(!s.used ? 'vk_unsaved' : s.kind === 'lost' ? 'vk_lost' : 'vk_locked'),
    s.kind === 'lost' && button(t('vk_renew'), () => confirmIt(t('vk_renew') + '?', t('vk_renew_text'), t('vk_renew'), () => ask('phone.newKey', {}).catch(oops)), 'first'));
}

function networks() {
  if (!state.nets.length) {
    return [h('.empty', {}, h('h3', {}, t('no_nets')), h('p', {}, t('no_nets_text')), h('.buttons', {}, button(t('add_title'), () => push(addPage()), 'first'))), ownLinks()];
  }
  return [
    newVersion() || news(),
    mainSwitch(),
    state.on && state.privateDNS && note('warn', t('private_dns'), t('private_dns_text', { a: state.privateDNS }), button(t('to_settings'), () => ask('phone.settings', {}).catch(oops))),
    secretsNote(),
    conflicts(),
    KINDS.map(([k, title]) => {
      const list = state.nets.filter((n) => kindOf(n) === k);
      return list.length > 0 && [h('h2', {}, title), h('.card', {}, list.map((n) => h('.row.split', {},
        h('button.grow', { 'data-key': 'n:' + n.id, onclick: () => push(netPage(n.id)) }, h('span.dot' + (dotOf(n) && '.' + dotOf(n))),
          h('div', {}, h('.name', {}, n.name), h('.small' + stateClass(n), {}, stateText(n)))),
        toggle(n.on, n.name, (on) => act('setNet', { id: n.id, on })))))];
    }),
    ownLinks(),
  ];
}

// The phone's own connections: Wi-Fi, the mobile one and others. Android does
// not let an app turn them on or off, only its settings do.
const LINKS = ['wifi', 'mobile', 'ethernet', 'bluetooth', 'hotspot', 'vpn', 'other'];
const linkId = (l) => l.kind + (l.dev || '');
const linkDot = (l) => ({ main: '.ok', on: '.ok', shares: '.ok', login: '.warn', none: '.warn' }[l.state] || '');
const linkClass = (l) => linkDot(l) === '.warn' ? '.warn' : '';
const linkName = (l) => t('li_' + l.kind) + (l.name ? ' · ' + l.name : '');
function ownLinks() {
  const list = [...state.links].sort((a, b) => LINKS.indexOf(a.kind) - LINKS.indexOf(b.kind));
  return list.length > 0 && [h('h2', {}, t('own_links')), h('.card', {}, list.map((l) => h('button.row', { 'data-key': 'l:' + linkId(l), onclick: () => push(linkPage(l)) },
    h('span.dot' + linkDot(l)), h('.grow', {}, h('.name', {}, linkName(l)), h('.small' + linkClass(l), {}, t('ls_' + l.state))), icon('right'))))];
}
function linkPage(from) {
  return {
    live: true,
    title: () => t('li_' + from.kind),
    draw() {
      // Its adapter may change on the way, for example after the Wi-Fi was off.
      const l = state.links.find((x) => linkId(x) === linkId(from)) || state.links.find((x) => x.kind === from.kind);
      if (!l) return h('.empty', {}, t('ls_gone'));
      const page = { wifi: 'wifi', mobile: 'mobile', vpn: 'vpn' }[l.kind] || '';
      const facts = [
        copyRow(t('li_addr'), (l.ips || []).join(', ')), copyRow(t('li_router'), l.router), copyRow('DNS', (l.dns || []).join(', ')),
        l.metered && h('.row', {}, h('.grow', {}, h('.small', {}, t('li_metered')), t('li_metered_yes'))),
        l.in != null && h('.row', {}, h('.grow', {}, h('.small', {}, t('li_traffic')), '↓ ' + size(l.in) + ' · ↑ ' + size(l.out))),
      ].filter(Boolean);
      return [
        h('.card', {}, h('.main', {}, h('span.dot' + linkDot(l)), h('.grow', {}, h('.big', {}, t('ls_' + l.state)), h('.small', {}, linkName(l))))),
        l.kind === 'vpn' && note('', '', t('li_vpn_text')),
        facts.length > 0 && h('.card', {}, facts),
        h('p.hint', {}, t('li_android')),
        h('.buttons', {}, button(t('to_settings'), () => ask('phone.settings', { page }).catch(oops), 'first')),
      ];
    },
  };
}

function trouble(n) {
  if (!n.on || !state.on || n.state === 'on' || n.state === 'off') return null;
  const identity = n.code === 'secret_gone' && ['tailscale', 'zerotier'].includes(n.kind);
  const why = identity ? t('vk_again') : n.code ? explain(n.code, n.error) : n.error;
  const open = n.url && button(n.state === 'login' ? t('sign_in') : t('open'), () => openURL(n.url), 'first');
  const buttons = open ? [open] : [];
  if (['ovpn_login', 'ovpn_password', 'secret_gone'].includes(n.code) && !identity) buttons.push(button(t('edit'), () => editNet(n.id), 'first'));
  if (n.state === 'login') return note('warn', t('st_login'), why || t('login_text'), ...buttons);
  if (n.state === 'approval') return note('warn', t('st_approval'), why, ...buttons);
  if (n.state === 'starting') return note('', t('st_starting'), why, ...buttons);
  return note('bad', t('st_' + n.state), [why && h('p', {}, why), h('p', {}, t('retry_text'))], ...buttons);
}

function netPage(id) {
  return {
    live: true,
    title: () => netOf(id)?.name || '',
    draw() {
      const n = netOf(id);
      if (!n) return h('.empty', {}, t('e_unknown_network'));
      const peers = devicesOf(n), used = Object.keys(state.apps).filter((x) => state.apps[x] === id);
      return [
        h('.card', {}, h('.main', {}, h('span.dot' + (dotOf(n) && '.' + dotOf(n))), h('.grow', {}, h('.big', {}, stateText(n)), h('.small', {}, kindName(kindOf(n)))),
          toggle(n.on, n.name, (on) => act('setNet', { id, on })))),
        trouble(n),
        state.on && state.conflicts.filter((c) => c.first === id || c.second === id).map(conflictNote),
        h('.card', {},
          copyRow(t('phone_addr'), n.ips.join(', ')),
          n.self && copyRow(t('node_id'), n.self),
          h('.row', {}, h('.grow', {}, h('.small', {}, t('ending')), h('.mono', {}, '….' + n.alias + '.tsm'))),
          n.server && h('.row', {}, h('.grow', {}, h('.small', {}, t('server')), h('.mono', {}, n.server))),
          n.networks.length > 0 && h('.row', {}, h('.grow', {}, h('.small', {}, t('ranges')), h('.mono', {}, n.networks.join(', ')))),
          h('.row', {}, h('.grow', {}, h('.small', {}, t('traffic')), '↓ ' + size(n.in) + ' · ↑ ' + size(n.out)))),
        h('.card', {},
          peers.length > 0 && link(t('n_devices', { a: peers.length }), '', () => { filter = n.name; home('devices'); }),
          used.length > 0 && link(t('n_apps', { a: used.length }), '', openApps),
          link(t('edit'), '', () => editNet(id)),
          link(t('log'), '', () => openLog(n))),
        h('.buttons', {},
          n.kind === 'tailscale' && button(t('logout'), () => confirmIt(t('logout_ask', { a: n.name }), t('logout_text'), t('logout'), () => act('logout', { id }))),
          button(t('remove'), () => confirmIt(t('remove_ask', { a: n.name }), t('remove_text') + (used.length ? ' ' + t('remove_apps', { a: used.length }) : ''), t('remove'), async () => { if (await act('removeNet', { id })) home('networks'); }), 'bad')),
      ];
    },
  };
}

async function openLog(n) {
  let lines;
  try { lines = await ask('log', { id: n.id }); } catch (e) { return oops(e); }
  const text = lines.join('\n');
  push({
    title: () => t('log'),
    draw: () => [
      lines.length ? h('.card', {}, h('.log', {}, text)) : h('.empty', {}, t('log_empty')),
      lines.length > 0 && [h('.hint', {}, t('log_private')), h('.buttons', {}, button(t('copy'), () => ask('phone.copy', { text }).then(() => toast(t('copied')), oops)), button(t('share'), () => ask('phone.share', { text }).catch(oops)))],
    ],
  });
  $('main').scrollTop = $('main').scrollHeight;
}

// ---- adding and changing a network

function addPage() {
  const read = (from) => async () => {
    try {
      const f = await ask('phone.' + from);
      if (f) recognize(f.name, f.text);
    } catch (e) { oops(e); }
  };
  const kinds = [['tailscale', 'ts_sub'], ['headscale', 'hs_sub'], ...(state.zerotier ? [['zerotier', 'zt_sub']] : [])];
  return {
    title: () => t('add_title'),
    draw: () => [
      h('h2', {}, t('by_hand')), h('.card', {}, kinds.map(([k, sub]) => link(kindName(k), t(sub), () => push(netForm(k, {}))))),
      h('h2', {}, t('from_ready') + ' · WireGuard, OpenVPN'), h('.card', {},
        link(t('scan'), t('scan_sub'), read('scan'), 'scan'),
        link(t('file'), t('file_sub'), read('file'), 'file'),
        link(t('paste'), t('paste_sub'), () => push(pastePage()), 'text')),
    ],
  };
}
function pastePage() {
  const area = h('textarea', { spellcheck: 'false', autocapitalize: 'off', autocomplete: 'off' });
  return {
    title: () => t('paste'),
    draw: () => [h('label.field', {}, h('span', {}, t('text_field')), area), h('.buttons', {}, button(t('next'), () => recognize('', area.value), 'first.wide'))],
  };
}
async function recognize(name, text) {
  try {
    const g = await ask('guess', { name, text });
    push(netForm(g.kind, g.kind === 'zerotier' ? { name: g.name, networkID: g.networkID } : { name: g.name, conf: text }, g));
  } catch (e) { oops(e); }
}
async function editNet(id) {
  try {
    const n = await ask('getNet', { id });
    push(netForm(kindOf(n), n));
  } catch (e) { oops(e); }
}

function field(label, value, o = {}) {
  const input = h(o.area ? 'textarea' : 'input', { value: value || '', type: o.area ? null : o.type || 'text', autocapitalize: 'off', autocomplete: 'off', autocorrect: 'off', spellcheck: 'false', placeholder: o.placeholder, inputmode: o.mode });
  return { input, get value() { return input.value.trim(); }, get raw() { return input.value; }, view: h('label.field', {}, h('span', {}, t(label)), input, o.hint && h('.hint', {}, o.hint)) };
}
function choice(label, value, hint) {
  let on = value;
  const row = h('button.row', { role: 'checkbox', type: 'button', 'aria-checked': String(on), onclick: () => { on = !on; row.setAttribute('aria-checked', on); } },
    h('.box', {}, icon('check')), h('.grow', {}, h('.name', {}, t(label)), h('.small', {}, t(hint))));
  return { get value() { return on; }, view: h('.card.field', {}, row) };
}

// netForm asks for what a kind of network needs. n is empty for a new one.
function netForm(kind, n, guess) {
  const fresh = !n.id;
  const ts = kind === 'tailscale' || kind === 'headscale';
  const f = { name: field('f_name', n.name || (kind === 'tailscale' && fresh && !state.nets.some((x) => x.name === 'Tailscale') ? 'Tailscale' : '')) };
  if (kind === 'headscale') f.server = field('f_server', n.server, { type: 'url', mode: 'url', placeholder: 'https://headscale.example.com' });
  if (kind === 'zerotier') f.networkID = field('f_nid', n.networkID, { hint: t('nid_hint') });
  if (kind === 'openvpn' && (!fresh || guess?.login || n.user)) {
    f.user = field('f_user', n.user);
    f.password = field('f_password', n.password, { type: 'password' });
  }
  const extra = {};
  if (ts) {
    if (fresh) extra.key = field('f_key', '', { type: 'password', hint: t('key_hint') });
    extra.hostname = field('f_hostname', n.hostname);
    extra.subnets = choice('f_subnets', fresh ? true : !!n.subnets, 'subnets_hint');
  }
  if (!fresh) extra.alias = field('f_alias', n.alias, { hint: t('alias_hint', { a: n.alias }) });
  extra.domains = field('f_domains', (n.domains || []).join(', '), { hint: t('domains_hint') });
  if (n.conf) extra.conf = field('f_conf', n.conf, { area: true });

  let open = !fresh;
  const problem = h('div', { role: 'alert' });
  const save = button(t(fresh ? 'connect' : 'save'), submit, 'first.wide');
  async function submit() {
    const out = { ...n, kind: ts ? 'tailscale' : kind };
    for (const [k, x] of Object.entries({ ...f, ...extra })) out[k] = k === 'conf' || k === 'password' ? x.raw : x.value;
    if (kind === 'headscale' && !/^https?:\/\//.test(out.server)) return fail({ code: 'bad_server' });
    out.domains = out.domains.split(/[\s,;]+/).filter(Boolean);
    save.disabled = true;
    try {
      const id = await ask('saveNet', out);
      await refresh();
      if (fresh) {
        if (ts) justAdded = id;
        pages = [];
        tab = 'networks';
        push(netPage(id));
        if (!state.on) turn(true);
      } else {
        goBack();
        toast(t('saved'));
      }
    } catch (e) { fail(e); }
    save.disabled = false;
  }
  function fail(e) {
    fill(problem, note('bad', '', explain(e.code, e.detail)));
    problem.scrollIntoView({ block: 'nearest' });
  }
  return {
    title: () => fresh ? kindName(kind) : t('edit') + ' · ' + n.name,
    draw: () => [
      Object.values(f).map((x) => x.view),
      open ? Object.values(extra).map((x) => x.view) : h('.buttons', {}, button(t('more_fields'), () => { open = true; draw(); })),
      problem, h('.buttons', {}, save),
    ],
  };
}

// ---- Devices

let filter = '';
// devicesOf joins what the network says and what the user has added.
function devicesOf(n) {
  return [
    ...n.peers.map((p) => ({ net: n, node: p.id, name: p.name.split('.')[0] || p.ips[0], dns: p.dns, addr: p.addr, real: p.ips.join(', '), os: p.os, online: p.online })),
    ...state.devices.filter((d) => d.net === n.id).map((d) => ({ net: n, host: d.host, mine: d, name: d.name, dns: d.dns, addr: d.addr, real: d.host })),
  ];
}

function devices() {
  if (!state.nets.length) return h('.empty', {}, h('h3', {}, t('no_devices')), h('p', {}, t('no_devices_text')));
  const all = state.nets.flatMap(devicesOf);
  if (!all.length) return h('.empty', {}, h('h3', {}, t('no_devices')), h('p', {}, t('no_devices_text')), h('.buttons', {}, button(t('add_device'), () => push(devicePage()), 'first')));
  const list = h('div');
  const show = () => {
    const words = filter.toLowerCase().split(/\s+/).filter(Boolean);
    const found = all.filter((d) => words.every((w) => [d.name, d.dns, d.addr, d.real, d.os, d.net.name].join(' ').toLowerCase().includes(w)));
    fill(list, ...(found.length ? state.nets.flatMap((n) => {
      const mine = found.filter((d) => d.net === n).sort((a, b) => (b.online === true) - (a.online === true) || a.name.localeCompare(b.name));
      return mine.length ? [h('h2', {}, n.name), h('.card', {}, mine.map(deviceRow))] : [];
    }) : [h('.empty', {}, t('nothing'))]));
  };
  show();
  return [h('input.search', { type: 'search', 'data-key': 'search', 'aria-label': t('search'), placeholder: t('search'), value: filter, autocapitalize: 'off', oninput: (e) => { filter = e.target.value; show(); } }), list];
}
function deviceRow(d) {
  const dot = dotOf(d.net) === 'ok' && d.online ? '.ok' : '';
  return h('button.row', { 'data-key': 'd:' + d.addr, onclick: () => showDevice(d) }, h('span.dot' + (d.online == null ? '' : dot), { title: d.online == null ? null : t(d.online ? 'online' : 'offline') }),
    h('.grow', {}, h('.name', {}, d.name), h('.small', {}, d.dns)), icon('right'));
}
function showDevice(d) {
  const result = h('p.small', { role: 'status' });
  const check = button(t('check'), async () => {
    check.disabled = true;
    result.className = 'small';
    result.textContent = t('checking');
    try {
      const ms = await ask('ping', { net: d.net.id, node: d.node || '', host: d.host || '' });
      result.className = 'small ok';
      result.textContent = t('ms', { a: ms });
    } catch (e) {
      result.className = 'small bad';
      result.textContent = explain(e.code, e.detail);
    }
    check.disabled = false;
  });
  sheet(h('h3', {}, d.name), h('p.small', {}, [d.net.name, d.os, d.online != null && t(d.online ? 'online' : 'offline')].filter(Boolean).join(' · ')),
    h('.buttons', {}, check, button(t('browser'), () => openURL('http://' + d.dns + '/')),
      d.mine && button(t('edit'), () => { $('sheet').close(); push(devicePage(d.mine)); }),
      d.mine && button(t('remove'), () => confirmIt(t('remove_device', { a: d.name }), '', t('remove'), () => act('removeDevice', { id: d.mine.id })), 'bad')),
    result,
    copyRow(t('d_name'), d.dns), copyRow(t('d_addr'), d.addr), copyRow(t('d_real'), d.real),
    h('p.hint', {}, t('d_hint')));
}
function devicePage(d) {
  const name = field('f_name', d?.name), host = field('f_host', d?.host, { hint: t('host_hint') });
  const net = h('select', {}, state.nets.map((n) => h('option', { value: n.id, selected: d?.net === n.id }, n.name)));
  const problem = h('div', { role: 'alert' });
  return {
    title: () => t(d ? 'edit_device' : 'add_device'),
    draw: () => [name.view, h('label.field', {}, h('span', {}, t('f_net')), net), host.view, problem, h('.buttons', {}, button(t('save'), async () => {
      try {
        await ask('saveDevice', { id: d?.id || '', name: name.value, net: net.value, host: host.value });
        await refresh();
        goBack();
        toast(t('saved'));
      } catch (e) { fill(problem, note('bad', '', explain(e.code, e.detail))); }
    }, 'first.wide'))],
  };
}

// ---- Internet

const radio = (on, title, sub, pick) => h('button.row', { role: 'radio', 'aria-checked': String(on), 'data-key': 'i:' + title + sub, onclick: pick }, h('.radio'), h('.grow', {}, h('.name', {}, title), sub && h('.small', {}, sub)));

// waysOut lists what can carry the internet; mine is the network that is chosen.
function waysOut(mine) {
  const out = [];
  for (const n of state.nets) {
    if (n.kind === 'tailscale') {
      for (const p of n.peers.filter((p) => p.exit)) {
        out.push({ net: n.id, node: p.id, on: mine === n.id && n.exit === p.id, title: t('through', { a: n.name }),
          sub: t('through_dev', { a: p.name.split('.')[0] }) + (p.online ? '' : ' · ' + t('offline')) });
      }
    } else if (n.canExit) out.push({ net: n.id, on: mine === n.id, title: t('through', { a: n.name }), sub: kindName(n.kind) });
  }
  if (netOf(mine) && !out.some((x) => x.on)) out.push({ net: mine, on: true, gone: true, title: t('through', { a: netOf(mine).name }), sub: t('gone') });
  return out;
}

function internet() {
  const ways = waysOut(state.internet), own = Object.keys(state.apps).length, cut = Object.keys(state.apps).filter(isCut).length;
  const sub = [own && t('apps_own', { a: own }), state.skip.length && t('apps_out', { a: state.skip.length })].filter(Boolean).join(' · ');
  return [
    h('h2', {}, t('way')), h('.card', { role: 'radiogroup', 'aria-label': t('way') },
      radio(!state.internet, t('direct'), t('direct_sub'), () => act('internet', { id: '' })),
      ways.map((w) => radio(w.on, w.title, w.sub, () => w.gone || act('internet', { id: w.net, node: w.node || '' })))),
    h('.hint', {}, state.internet ? t('kill') : !ways.length && t('way_hint')),
    h('h2', {}, t('apps')), h('.card', {}, link(t('apps_link'), sub || t('apps_sub_none'), openApps),
      own > 0 && link(t('always'), '', () => ask('phone.settings', { page: 'vpn' }).catch(oops))),
    cut > 0 && note('warn', '', t('apps_cut', { a: cut })),
    own > 0 && h('.hint', {}, t('apps_guard')),
  ];
}

// isCut says that a program has no internet, because its network is away.
function isCut(id) {
  const n = netOf(state.apps[id]);
  return !!n && state.on && n.state !== 'on';
}
function wayOf(id) {
  if (state.skip.includes(id)) return t('app_out');
  const n = netOf(state.apps[id]);
  return n ? t('through', { a: n.name }) + (isCut(id) ? ' · ' + t('app_cut') : '') : '';
}

async function openApps() {
  let list;
  try { list = await ask('phone.apps'); } catch (e) { return oops(e); }
  const chosen = (id) => !!state.apps[id] || state.skip.includes(id);
  // Also those that are not on the phone any more, so that they can be put back.
  for (const id of [...Object.keys(state.apps), ...state.skip]) if (!list.some((a) => a.id === id)) list.push({ id, name: id });
  // The chosen ones first, but without jumping while one is choosing.
  const at = new Set(list.map((a) => a.id).filter(chosen));
  let words = '';
  const box = h('div');
  const row = (a) => h('button.row', { 'data-key': 'a:' + a.id, onclick: () => chooseWay(a) }, h('img', { src: 'icon/' + a.id, alt: '', loading: 'lazy' }),
    h('.grow', {}, h('.name', {}, a.name), wayOf(a.id) && h('.small' + (isCut(a.id) ? '.warn' : ''), {}, wayOf(a.id))), icon('right'));
  const show = () => {
    const found = list.filter((a) => (a.name + ' ' + a.id).toLowerCase().includes(words));
    const first = found.filter((a) => at.has(a.id)), rest = found.filter((a) => !at.has(a.id));
    fill(box, ...[
      first.length > 0 && h('h2', {}, t('apps_first')), first.length > 0 && h('.card', {}, first.map(row)),
      first.length > 0 && rest.length > 0 && h('h2', {}, t('apps_rest')), rest.length > 0 && h('.card', {}, rest.map(row)),
      !found.length && h('.empty', {}, t('nothing')),
    ].filter(Boolean));
  };
  const search = h('input.search.field', { type: 'search', 'data-key': 'app-search', 'aria-label': t('search'), placeholder: t('search'), autocapitalize: 'off', oninput: (e) => { words = e.target.value.trim().toLowerCase(); show(); } });
  push({
    live: true,
    title: () => t('apps'),
    draw: () => {
      show();
      return [h('p.hint', {}, t('apps_text')), search, box];
    },
  });
}

function chooseWay(a) {
  const mine = state.apps[a.id] || '', out = state.skip.includes(a.id);
  const pick = (net, node) => async () => {
    $('sheet').close();
    await act('app', { id: a.id, net, node: node || '' });
  };
  // One account leads out through one device, for everybody who uses it.
  const used = (w) => netOf(w.net).exit && (state.internet === w.net || Object.entries(state.apps).some(([id, n]) => n === w.net && id !== a.id));
  const ways = waysOut(mine).filter((w) => w.on || !w.node || !used(w) || netOf(w.net).exit === w.node);
  sheet(h('.row', {}, h('img', { src: 'icon/' + a.id, alt: '' }), h('h3.grow', {}, a.name)),
    h('div', { role: 'radiogroup', 'aria-label': a.name },
      radio(!mine && !out, t('app_same'), state.internet ? t('through', { a: netOf(state.internet).name }) : t('direct'), pick('')),
      ways.map((w) => radio(w.on, w.title, w.sub, w.gone ? () => $('sheet').close() : pick(w.net, w.node))),
      radio(out, t('app_out'), t('app_out_sub'), pick('outside'))),
    h('p.hint', {}, t(ways.length ? 'app_kill' : 'way_hint')));
}

// ---- More

function more() {
  return [
    h('.card', {},
      link(t('help'), '', () => push({ title: () => t('help'), draw: () => HELP.map((x) => h('.card', {}, h('.pad.text', {}, h('h3', {}, x[LANG]), x[LANGS.length + LANG].map((p) => h('p', {}, p))))) })),
      link(t('always'), t('always_sub'), () => ask('phone.settings', { page: 'vpn' }).catch(oops)),
      link(t('icon_add'), t('icon_sub'), async () => { if (await ask('phone.icon').catch(oops) === false) toast(t('icon_no')); }),
      // Only Android 13 and later let the user choose a language for one app.
      +(navigator.userAgent.match(/Android (\d+)/) || [])[1] >= 13 && link(t('lang'), t('language'), () => ask('phone.settings', { page: 'language' }).catch(oops)),
      link(t('look'), t('look_' + look), chooseLook),
      link(t('updates'), up && (up.found ? t('up_new', { a: up.found.version }) : t('up_yours') + ': ' + up.version), openUpdates),
      link(t('up_what'), t('up_what_sub'), openChanges),
      link(t('about'), '', openAbout)),
  ];
}

let look = LOOK.get('theme') || '';
function chooseLook() {
  sheet(h('h3', {}, t('look')), h('div', { role: 'radiogroup', 'aria-label': t('look') },
    ['', 'light', 'dark'].map((v) => radio(v === look, t('look_' + v), '', () => {
      $('sheet').close();
      look = v;
      draw();
      ask('phone.theme', { theme: v }).catch(oops);
    }))));
}

let up = null; // what is known about new versions
async function readUpdate(args) {
  const before = JSON.stringify(up);
  up = await ask('phone.update', args);
  if (up.show && !pages.some((p) => p.updates)) openUpdates();
  else if (JSON.stringify(up) !== before && (!pages.length || pages[pages.length - 1].updates)) draw();
}
const newVersion = () => up && up.found && h('.card.alert', {}, link(t('up_new', { a: up.found.version }), t('up_open'), openUpdates));
function openUpdates() {
  let said = null;
  const doIt = async (args) => {
    said = null;
    try {
      await readUpdate(args);
      if (args.act === 'look' && !up.found) said = note('', '', t('up_last'));
    } catch (e) { said = note('bad', '', explain(e.code, e.detail)); }
    draw();
  };
  const page = {
    updates: true,
    title: () => t('updates'),
    draw() {
      if (!up) return [];
      const f = up.found;
      return [
        h('.card', {}, h('.row', {}, h('.grow', {}, h('.small', {}, t('up_yours')), up.version))),
        f && h('.card', {}, h('.pad', {}, h('h3', {}, t('up_new', { a: f.version })), h('p.small', {}, t(up.test ? 'up_test' : 'up_keep')),
          h('.buttons', {}, button(t('up_now', { a: size(f.size) }), () => openURL(f.url), 'first')))),
        said,
        !f && h('.buttons', {}, button(t('up_look'), () => doIt({ act: 'look' }), 'first')),
        h('.card', {}, h('.row', {}, h('.grow', {}, h('.name', {}, t('up_auto')), h('.small', {}, t('up_auto_sub'))), toggle(up.auto, t('up_auto'), (on) => doIt({ act: 'auto', on })))),
        f && f.notes && [h('h2', {}, t('up_what')), h('.card', {}, h('.pad.text', {}, changeList(readNotes(f.notes))))],
      ];
    },
  };
  push(page);
  const watch = () => {
    if (!pages.includes(page)) return;
    readUpdate({}).catch(() => {}).finally(() => setTimeout(watch, 2000));
  };
  watch();
}

// ---- What is new

// readChanges returns the versions of CHANGELOG.md, the newest first, with the
// changes that name Android. The others are about computers.
function readChanges(text) {
  const out = [];
  for (const line of text.split('\n')) {
    if (line.startsWith('## ')) out.push({ version: line.slice(3).trim(), changes: [] });
    else if (line.startsWith('- ') && line.includes('Android') && out.length) out[out.length - 1].changes.push(line.slice(2).trim());
  }
  return out;
}
// readNotes reads the notes of one release: they begin in Ukrainian, and each
// other language has its name above.
function readNotes(notes) {
  const [uk, ...more] = notes.split(/^## (.+?)\s*$/m);
  const part = (name) => more[more.indexOf(name) + 1];
  const text = LANGS[LANG] === 'uk' ? uk : more.includes(t('language')) ? part(t('language')) : part('English') || uk;
  const [v] = readChanges('## \n' + text);
  return v.changes.length ? v.changes : text.split('\n').filter((l) => l.startsWith('- ')).map((l) => l.slice(2).trim());
}
const changeList = (l) => h('ul', {}, l.map((c) => h('li', {}, c.replace(/^Android: /, '').replace(/[`*]/g, '').replace(/^./, (x) => x.toUpperCase()))));

const news = () => up && up.from && h('.card.alert', {}, link(t('up_done', { a: up.version }), t('up_what'), openChanges));
function openChanges() {
  const list = readChanges(CHANGES[LANG]).filter((v) => v.changes.length);
  push({
    title: () => t('up_what'),
    draw: () => list.map((v) => [
      h('h2', {}, (/^\d/.test(v.version) ? t('version') + ' ' : '') + v.version + (up && v.version === up.version ? ' (' + t('up_yours_tag') + ')' : '')),
      h('.card', {}, h('.pad.text', {}, changeList(v.changes)))]),
  });
  if (up && up.from) readUpdate({ act: 'seen' }).catch(() => {});
}

async function openAbout() {
  let a;
  try { a = await ask('phone.about'); } catch (e) { return oops(e); }
  const page = 'https://github.com/BlackKostia/Network_Mesh';
  const row = (k, v) => h('.row', {}, h('.grow', {}, h('.small', {}, k), v));
  push({
    title: () => t('about'),
    draw: () => [h('.card', {}, row(t('version'), 'Netmost ' + a.version), row('Android', a.android + ', ' + a.model), row(t('dev'), t('dev_name')), row(t('ideas'), t('ideas_name')), row(t('mail'), 'ChessPlayerSedoy@gmail.com'), row(t('licence'), 'GPL v3'), link(t('code'), page.slice(8), () => openURL(page))),
      h('h2', {}, t('parts')), h('.card', {}, link(t('parts_all'), '', openParts)), h('p.small', {}, t('marks'))],
  });
}

// The works of others in the app, see internal/notices.
function openParts() {
  const read = (p) => push({ title: () => p.name, draw: () => p.texts.map((i) => h('.card', {}, h('.pad.notes', {}, NOTICES.texts[i]))) });
  push({
    title: () => t('parts'),
    draw: () => [h('p.small', {}, t('parts_text')), h('.card', {}, NOTICES.parts.map((p) => link(p.name, p.license, () => read(p))))],
  });
}

// ---- start

let timer, ticks = 0;
function tick() {
  clearTimeout(timer);
  if (document.hidden) return;
  refresh().finally(() => { timer = setTimeout(tick, 1500); });
  if (++ticks % 8 === 1) readUpdate({}).catch(() => {});
}
document.addEventListener('visibilitychange', tick);
tick();
