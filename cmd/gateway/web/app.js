'use strict';

const $ = (s) => document.querySelector(s);

let ws = null;
let ctx = null;
let node = null;
let talking = false;
let pttCode = localStorage.getItem('ttw_ptt') || 'ControlRight';
let liveReady = false;
let pmTarget = null;

let state = { channels: [], users: [], files: [], current: 0, me: 0, root: 0 };

const KEY_NAMES = {
  ControlRight: 'правый Ctrl', ControlLeft: 'левый Ctrl', Space: 'пробел',
  ShiftRight: 'правый Shift', AltRight: 'правый Alt', Enter: 'Enter',
};

function keyName(code) {
  if (KEY_NAMES[code]) return KEY_NAMES[code];
  if (/^Key[A-Z]$/.test(code)) return 'клавиша ' + code.slice(3);
  if (/^Digit\d$/.test(code)) return 'цифра ' + code.slice(5);
  return code;
}

function showStatus(text) {
  const el = $('#status');
  if (el) el.textContent = text;
}

/** Объявление для скринридера: текст меняем дважды, иначе повтор не озвучится. */
function announce(text) {
  const el = $('#live');
  if (!el || !text) return;
  el.textContent = '';
  setTimeout(() => { el.textContent = text; }, 30);
}

function send(obj) {
  if (ws && ws.readyState === WebSocket.OPEN) ws.send(JSON.stringify(obj));
}

function channelLabel(ch) {
  return ch && ch.name && ch.name.trim() ? ch.name : 'Корневой канал';
}

function who(m) {
  if (m.nick && String(m.nick).trim()) return m.nick;
  const u = m.user_id ? state.users.find((x) => x.id === m.user_id) : null;
  return u && u.nick ? u.nick : 'кто-то';
}

function channelName(id) {
  const ch = state.channels.find((c) => c.id === id);
  return ch ? channelLabel(ch) : 'канал';
}

function userById(id) {
  return state.users.find((u) => u.id === Number(id));
}

/* ---------- дерево каналов и участников ---------- */

function makeNode({ kind, id, label, level, current, hasKids, expanded }) {
  const el = document.createElement('div');
  el.className = 'node' + (kind === 'user' ? ' user' : '') + (current ? ' current' : '');
  el.setAttribute('role', 'treeitem');
  el.tabIndex = current ? 0 : -1;
  el.setAttribute('aria-level', String(level));
  el.setAttribute('aria-selected', String(!!current));
  if (hasKids) el.setAttribute('aria-expanded', String(expanded !== false));
  el.dataset.kind = kind;
  el.dataset.id = String(id);
  el.textContent = label;
  return el;
}

function renderTree() {
  const box = $('#tree');
  const collapsed = new Set(
    [...box.querySelectorAll('[role="treeitem"][aria-expanded="false"]')]
      .map((n) => `${n.dataset.kind}:${n.dataset.id}`),
  );
  box.replaceChildren();

  const children = new Map();
  for (const ch of state.channels) {
    if (!children.has(ch.parent)) children.set(ch.parent, []);
    children.get(ch.parent).push(ch);
  }
  const usersByChan = new Map();
  for (const u of state.users) {
    if (!usersByChan.has(u.channel)) usersByChan.set(u.channel, []);
    usersByChan.get(u.channel).push(u);
  }
  const byName = (a, b) => a.localeCompare(b, 'ru');

  const usersGroup = (chanID, level) => {
    const us = (usersByChan.get(chanID) || []).slice().sort((a, b) => byName(a.nick, b.nick));
    if (!us.length) return null;
    const ul = document.createElement('ul');
    ul.setAttribute('role', 'group');
    for (const u of us) {
      const li = document.createElement('li');
      li.setAttribute('role', 'none');
      li.append(makeNode({
        kind: 'user', id: u.id, level,
        label: u.nick + (u.id === state.me ? ' (вы)' : ''),
        current: false,
      }));
      ul.append(li);
    }
    return ul;
  };

  const build = (parentID, level) => {
    const ul = document.createElement('ul');
    ul.setAttribute('role', 'group');
    const chans = (children.get(parentID) || [])
      .slice().sort((a, b) => byName(channelLabel(a), channelLabel(b)));
    for (const ch of chans) {
      const kids = children.get(ch.id) || [];
      const users = usersByChan.get(ch.id) || [];
      const expanded = !collapsed.has(`channel:${ch.id}`);
      const li = document.createElement('li');
      li.setAttribute('role', 'none');
      li.append(makeNode({
        kind: 'channel', id: ch.id, level, label: channelLabel(ch),
        current: ch.id === state.current, hasKids: kids.length + users.length > 0, expanded,
      }));
      if (expanded) {
        if (kids.length) li.append(build(ch.id, level + 1));
        const ug = usersGroup(ch.id, level + 1);
        if (ug) li.append(ug);
      }
      ul.append(li);
    }
    return ul;
  };

  const rootChan = state.channels.find((c) => c.id === state.root);
  const top = document.createElement('ul');
  top.setAttribute('role', 'group');
  if (rootChan) {
    const expanded = !collapsed.has(`channel:${rootChan.id}`);
    const li = document.createElement('li');
    li.setAttribute('role', 'none');
    li.append(makeNode({
      kind: 'channel', id: rootChan.id, level: 1, label: channelLabel(rootChan),
      current: rootChan.id === state.current, hasKids: true, expanded,
    }));
    if (expanded) {
      li.append(build(rootChan.id, 2));
      const ug = usersGroup(rootChan.id, 2);
      if (ug) li.append(ug);
    }
    top.append(li);
  } else {
    top.append(build(0, 1));
  }
  box.append(top);

  const label = state.channels.find((c) => c.id === state.current);
  $('#channel-label').textContent = label ? `Канал: ${channelLabel(label)}` : 'Канал: не выбран';
}

function treeItems() {
  return [...document.querySelectorAll('#tree [role="treeitem"]')];
}

function joinChannel(id) {
  if (!id) return;
  send({ cmd: 'join', id });
}

function toggleNode(el) {
  if (!el.hasAttribute('aria-expanded')) return false;
  const key = `${el.dataset.kind}:${el.dataset.id}`;
  el.setAttribute('aria-expanded', String(el.getAttribute('aria-expanded') !== 'true'));
  renderTree();
  const again = treeItems().find((n) => `${n.dataset.kind}:${n.dataset.id}` === key);
  if (again) again.focus();
  return true;
}

function treeKeydown(ev) {
  const el = ev.target.closest && ev.target.closest('[role="treeitem"]');
  if (!el) return;
  const list = treeItems();
  const idx = list.indexOf(el);
  switch (ev.key) {
    case 'Enter':
      ev.preventDefault();
      if (el.dataset.kind === 'user') openPM(Number(el.dataset.id));
      else joinChannel(Number(el.dataset.id));
      break;
    case ' ':
      ev.preventDefault();
      if (el.dataset.kind === 'channel') toggleNode(el);
      else openPM(Number(el.dataset.id));
      break;
    case 'ArrowDown':
      ev.preventDefault();
      list[Math.min(idx + 1, list.length - 1)].focus();
      break;
    case 'ArrowUp':
      ev.preventDefault();
      list[Math.max(idx - 1, 0)].focus();
      break;
    case 'ArrowRight':
      ev.preventDefault();
      if (el.getAttribute('aria-expanded') === 'false') toggleNode(el);
      else if (list[idx + 1]) list[idx + 1].focus();
      break;
    case 'ArrowLeft': {
      ev.preventDefault();
      if (el.getAttribute('aria-expanded') === 'true') { toggleNode(el); break; }
      const li = el.closest('li');
      const parentItem = li && li.parentElement && li.parentElement.closest('li');
      const parent = parentItem && parentItem.querySelector('[role="treeitem"]');
      if (parent) parent.focus();
      break;
    }
    case 'Home':
      ev.preventDefault();
      list[0] && list[0].focus();
      break;
    case 'End':
      ev.preventDefault();
      list.length && list[list.length - 1].focus();
      break;
    case 'ContextMenu':
      ev.preventDefault();
      openMenu(el);
      break;
    default:
      if (ev.key === 'F10' && ev.shiftKey) {
        ev.preventDefault();
        openMenu(el);
      }
  }
}

/* ---------- контекстное меню ---------- */

function closeMenu() {
  const m = $('#ctxmenu');
  m.hidden = true;
  m.replaceChildren();
}

function openMenu(el) {
  const menu = $('#ctxmenu');
  menu.replaceChildren();
  const items = [];

  if (el.dataset.kind === 'user') {
    const u = userById(el.dataset.id);
    if (!u) return;
    items.push(['Личное сообщение', () => openPM(u.id)]);
    items.push(['Перейти в его канал', () => joinChannel(u.channel)]);
    items.push(['Скопировать ник', () => {
      if (navigator.clipboard) navigator.clipboard.writeText(u.nick);
      announce(`Ник ${u.nick} скопирован`);
    }]);
  } else {
    const id = Number(el.dataset.id);
    items.push(['Войти в канал', () => joinChannel(id)]);
    items.push(['Свернуть или развернуть', () => toggleNode(el)]);
  }

  for (const [label, action] of items) {
    const b = document.createElement('button');
    b.type = 'button';
    b.setAttribute('role', 'menuitem');
    b.textContent = label;
    b.addEventListener('click', () => { closeMenu(); action(); });
    menu.append(b);
  }

  menu.hidden = false;
  const rect = el.getBoundingClientRect();
  menu.style.left = `${Math.max(8, Math.min(rect.left, window.innerWidth - 230))}px`;
  menu.style.top = `${rect.bottom + window.scrollY}px`;
  const first = menu.querySelector('button');
  if (first) first.focus();

  menu.addEventListener('keydown', (ev) => {
    if (ev.key === 'Escape') { ev.preventDefault(); closeMenu(); el.focus(); }
  }, { once: true });
}

/* ---------- личные сообщения ---------- */

function pmLog(line) {
  const el = $('#pm-log');
  const p = document.createElement('p');
  p.textContent = line;
  el.append(p);
  while (el.children.length > 30) el.firstElementChild.remove();
}

function openPM(userID) {
  const u = userById(userID);
  if (!u) return;
  pmTarget = u;
  $('#pm-title').textContent = `Личное сообщение — ${u.nick}`;
  $('#pm-log').replaceChildren();
  $('#pm').hidden = false;
  $('#pm-input').value = '';
  $('#pm-input').focus();
  announce(`Личное сообщение для ${u.nick}`);
}

function closePM() {
  const back = pmTarget ? pmTarget.nick : '';
  $('#pm').hidden = true;
  pmTarget = null;
  const el = treeItems().find((n) => n.dataset.kind === 'user');
  if (el) el.focus();
  if (back) announce('Окно закрыто');
}

/* ---------- чат ---------- */

function addChat(nick, text, direct) {
  const ol = $('#chat');
  const li = document.createElement('li');
  const meta = document.createElement('span');
  meta.className = 'meta';
  const time = new Date().toLocaleTimeString('ru-RU', { hour: '2-digit', minute: '2-digit' });
  meta.textContent = `${time} ${nick || 'кто-то'}${direct ? ' (лично)' : ''}:`;
  const body = document.createElement('span');
  body.className = 'body';
  body.textContent = ' ' + text;
  li.append(meta, body);
  ol.append(li);
  while (ol.children.length > 200) ol.firstElementChild.remove();
  ol.scrollTop = ol.scrollHeight;
}

/* ---------- файлы ---------- */

function humanSize(n) {
  if (n < 1024) return n + ' Б';
  if (n < 1024 * 1024) return (n / 1024).toFixed(1) + ' КБ';
  return (n / 1024 / 1024).toFixed(1) + ' МБ';
}

function renderFiles() {
  const ul = $('#files');
  ul.replaceChildren();
  for (const f of state.files) {
    const li = document.createElement('li');
    const name = document.createElement('span');
    name.textContent = `${f.name} — ${humanSize(f.size)} · ${channelName(f.channel)}${f.from ? ` · ${f.from}` : ''}`;
    const btn = document.createElement('button');
    btn.type = 'button';
    btn.className = 'secondary small';
    btn.textContent = 'Скачать';
    btn.addEventListener('click', () => send({ cmd: 'download', id: f.id }));
    li.append(name, btn);
    ul.append(li);
  }
  if (!state.files.length) {
    const li = document.createElement('li');
    li.className = 'muted';
    li.textContent = 'файлов нет';
    ul.append(li);
  }
}

function renderState() {
  if (!state.current) state.current = state.root;
  renderTree();
  renderFiles();
}

/* ---------- вкладки ---------- */

function selectTab(id) {
  for (const tab of document.querySelectorAll('[role="tab"]')) {
    const on = tab.id === id;
    tab.setAttribute('aria-selected', String(on));
    tab.tabIndex = on ? 0 : -1;
    const panel = document.getElementById(tab.getAttribute('aria-controls'));
    if (panel) panel.hidden = !on;
  }
}

function bindTabs() {
  const tabs = [...document.querySelectorAll('[role="tab"]')];
  for (const tab of tabs) {
    tab.addEventListener('click', () => selectTab(tab.id));
    tab.addEventListener('keydown', (ev) => {
      const i = tabs.indexOf(tab);
      let next = null;
      if (ev.key === 'ArrowRight') next = tabs[(i + 1) % tabs.length];
      if (ev.key === 'ArrowLeft') next = tabs[(i - 1 + tabs.length) % tabs.length];
      if (ev.key === 'Home') next = tabs[0];
      if (ev.key === 'End') next = tabs[tabs.length - 1];
      if (next) {
        ev.preventDefault();
        selectTab(next.id);
        next.focus();
      }
    });
  }
}

/* ---------- звук ---------- */

async function startAudio() {
  if (ctx) return;
  ctx = new AudioContext({ sampleRate: 48000 });
  await ctx.audioWorklet.addModule('/worklet.js');
  node = new AudioWorkletNode(ctx, 'pcm', {
    numberOfInputs: 1, numberOfOutputs: 1, outputChannelCount: [1], channelCount: 1,
  });
  node.connect(new GainNode(ctx, { gain: 1 })).connect(ctx.destination);
  node.port.onmessage = (e) => {
    if (e.data.type === 'pcm' && ws && ws.readyState === WebSocket.OPEN) ws.send(e.data.data);
  };
  const stream = await navigator.mediaDevices.getUserMedia({
    audio: { echoCancellation: true, noiseSuppression: true, autoGainControl: true, channelCount: 1 },
  });
  ctx.createMediaStreamSource(stream).connect(node);
  await ctx.resume();
}

function setTalking(on) {
  if (talking === on) return;
  talking = on;
  const btn = $('#ptt');
  btn.setAttribute('aria-pressed', String(on));
  btn.textContent = on ? 'Говорю…' : 'Говорить';
  if (node) node.port.postMessage({ type: 'capture', on });
  showStatus(on ? 'Микрофон включён' : 'Микрофон выключен');
}

/* ---------- события сервера ---------- */

function handleEvent(m) {
  switch (m.kind) {
    case 'status':
      showStatus(m.text);
      break;
    case 'state': {
      const prev = state.current;
      state = m;
      renderState();
      if (liveReady && prev && state.current && prev !== state.current) {
        announce(`Вы в канале ${channelName(state.current)}`);
      }
      liveReady = true;
      break;
    }
    case 'join':
      if (liveReady && m.user_id !== state.me) {
        announce(`${who(m)} подключился к каналу ${channelName(m.channel_id)}`);
      }
      break;
    case 'left':
      if (liveReady && m.user_id !== state.me) {
        announce(`${who(m)} покинул канал ${channelName(m.channel_id)}`);
      }
      break;
    case 'loggedin':
      if (liveReady) announce(`${who(m)} зашёл на сервер`);
      break;
    case 'loggedout':
      if (liveReady) announce(`${who(m)} вышел с сервера`);
      break;
    case 'moved':
      if (liveReady) announce(`${who(m)} перешёл в канал ${channelName(m.channel_id)}`);
      break;
    case 'text':
      addChat(m.nick, m.text, m.direct);
      announce(m.direct ? `Личное сообщение от ${who(m)}: ${m.text}` : `${who(m)}: ${m.text}`);
      if (m.direct && pmTarget && m.from_id === pmTarget.id) pmLog(`${m.nick}: ${m.text}`);
      break;
    case 'pm_sent':
      addChat(`вы → ${m.nick}`, m.text, true);
      announce(`Отправлено ${m.nick}: ${m.text}`);
      if (pmTarget && pmTarget.id === m.user_id) pmLog(`вы: ${m.text}`);
      break;
    case 'file_ready': {
      const a = document.createElement('a');
      a.href = m.url;
      a.download = m.name;
      document.body.append(a);
      a.click();
      a.remove();
      announce(`Файл ${m.name} скачан`);
      break;
    }
  }
}

/* ---------- соединение ---------- */

function connect() {
  const proto = location.protocol === 'https:' ? 'wss' : 'ws';
  ws = new WebSocket(`${proto}://${location.host}/ws`);
  ws.binaryType = 'arraybuffer';

  ws.onopen = async () => {
    showStatus('Соединяюсь со звуком…');
    try {
      await startAudio();
    } catch (e) {
      showStatus('Микрофон недоступен: ' + e.message);
    }
  };

  ws.onmessage = (ev) => {
    if (typeof ev.data === 'string') {
      handleEvent(JSON.parse(ev.data));
      return;
    }
    if (!node) return;
    const pcm = new Int16Array(ev.data);
    const f = new Float32Array(pcm.length);
    for (let i = 0; i < pcm.length; i++) f[i] = pcm[i] / 0x8000;
    node.port.postMessage({ type: 'play', data: f }, [f.buffer]);
  };

  ws.onclose = () => {
    showStatus('Соединение закрыто. Перезагрузите страницу.');
    announce('Соединение закрыто');
    setTalking(false);
  };
  ws.onerror = () => showStatus('Ошибка соединения');
}

/* ---------- клавиши и кнопки ---------- */

function bindPTT() {
  const down = (e) => {
    if (e.code === pttCode && !e.repeat && !/^(INPUT|TEXTAREA)$/.test(e.target.tagName)) {
      e.preventDefault();
      setTalking(true);
    }
  };
  const up = (e) => {
    if (e.code === pttCode) setTalking(false);
  };
  window.addEventListener('keydown', down, true);
  window.addEventListener('keyup', up, true);
  window.addEventListener('blur', () => setTalking(false));

  const btn = $('#ptt');
  btn.addEventListener('pointerdown', (e) => { e.preventDefault(); setTalking(true); });
  btn.addEventListener('pointerup', () => setTalking(false));
  btn.addEventListener('pointerleave', () => setTalking(false));
}

function bindSettings() {
  const label = () => { $('#ptt-key').textContent = keyName(pttCode); };
  label();
  const input = $('#keybind');
  input.addEventListener('keydown', (e) => {
    e.preventDefault();
    if (e.code === 'Escape' || e.code === 'Tab') return;
    pttCode = e.code;
    localStorage.setItem('ttw_ptt', pttCode);
    input.value = '';
    label();
  });
  $('#keyreset').addEventListener('click', () => {
    pttCode = 'ControlRight';
    localStorage.setItem('ttw_ptt', pttCode);
    label();
  });
  $('#logout').addEventListener('click', async () => {
    await fetch('/api/logout', { method: 'POST' });
    location.href = '/login';
  });
}

function bindChat() {
  $('#chat-form').addEventListener('submit', (ev) => {
    ev.preventDefault();
    const input = $('#chat-input');
    const text = input.value.trim();
    if (!text) return;
    send({ cmd: 'text', text });
    input.value = '';
  });
}

function bindPM() {
  $('#pm-form').addEventListener('submit', (ev) => {
    ev.preventDefault();
    const input = $('#pm-input');
    const text = input.value.trim();
    if (!text || !pmTarget) return;
    send({ cmd: 'pm', id: pmTarget.id, text });
    input.value = '';
  });
  $('#pm-close').addEventListener('click', closePM);
  $('#pm').addEventListener('keydown', (ev) => {
    if (ev.key === 'Escape') { ev.preventDefault(); closePM(); }
  });
}

async function init() {
  const r = await fetch('/api/session');
  if (!r.ok) { location.href = '/login'; return; }
  const s = await r.json();
  $('#channel-label').textContent = `Вы: ${s.nick}`;

  bindTabs();
  bindPTT();
  bindSettings();
  bindChat();
  bindPM();

  $('#tree').addEventListener('keydown', treeKeydown);
  $('#tree').addEventListener('click', (ev) => {
    const el = ev.target.closest && ev.target.closest('[role="treeitem"]');
    if (!el) return;
    if (el.dataset.kind === 'user') openPM(Number(el.dataset.id));
    else joinChannel(Number(el.dataset.id));
  });
  $('#tree').addEventListener('contextmenu', (ev) => {
    const el = ev.target.closest && ev.target.closest('[role="treeitem"]');
    if (!el) return;
    ev.preventDefault();
    openMenu(el);
  });
  $('#tree').addEventListener('dblclick', (ev) => {
    const el = ev.target.closest && ev.target.closest('[role="treeitem"]');
    if (el && el.dataset.kind === 'channel') toggleNode(el);
  });
  document.addEventListener('click', (ev) => {
    const menu = $('#ctxmenu');
    if (!menu.hidden && !ev.target.closest('#ctxmenu')) closeMenu();
  });

  connect();
}

init();
