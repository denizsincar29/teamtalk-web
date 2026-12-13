'use strict';

const $ = (s) => document.querySelector(s);

let ws = null;
let ctx = null;
let node = null;
let talking = false;
let pttCode = localStorage.getItem('ttw_ptt') || 'ControlRight';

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

function send(obj) {
  if (ws && ws.readyState === WebSocket.OPEN) ws.send(JSON.stringify(obj));
}

/* ---------- дерево каналов ---------- */

function channelLabel(ch) {
  return ch.name && ch.name.trim() ? ch.name : 'Корневой канал';
}

function makeNode(ch, level, hasKids) {
  const node = document.createElement('div');
  node.className = 'node' + (ch.id === state.current ? ' current' : '');
  node.setAttribute('role', 'treeitem');
  node.setAttribute('tabindex', ch.id === state.current ? '0' : '-1');
  node.setAttribute('aria-level', String(level));
  node.setAttribute('aria-selected', String(ch.id === state.current));
  if (hasKids) node.setAttribute('aria-expanded', 'true');
  node.dataset.id = String(ch.id);
  node.textContent = channelLabel(ch);
  return node;
}

function renderTree() {
  const root = $('#tree');
  root.replaceChildren();

  const children = new Map();
  for (const ch of state.channels) {
    if (!children.has(ch.parent)) children.set(ch.parent, []);
    children.get(ch.parent).push(ch);
  }
  const sortByName = (a, b) => channelLabel(a).localeCompare(channelLabel(b), 'ru');

  const build = (parentID, level) => {
    const ul = document.createElement('ul');
    ul.setAttribute('role', 'group');
    for (const ch of (children.get(parentID) || []).sort(sortByName)) {
      const kids = children.get(ch.id) || [];
      const li = document.createElement('li');
      li.setAttribute('role', 'none');
      li.append(makeNode(ch, level, kids.length > 0));
      if (kids.length) li.append(build(ch.id, level + 1));
      ul.append(li);
    }
    return ul;
  };

  // корнем показываем сам root-канал сервера, дети — остальное дерево
  const rootChan = state.channels.find((c) => c.id === state.root);
  const top = document.createElement('ul');
  top.setAttribute('role', 'group');
  if (rootChan) {
    const li = document.createElement('li');
    li.setAttribute('role', 'none');
    li.append(makeNode(rootChan, 1, true));
    li.append(build(rootChan.id, 2));
    top.append(li);
  } else {
    top.append(build(0, 1));
  }
  root.append(top);

  const label = state.channels.find((c) => c.id === state.current);
  $('#channel-label').textContent = label ? `Канал: ${channelLabel(label)}` : 'Канал: не выбран';
}

function joinChannel(id) {
  if (!id) return;
  send({ cmd: 'join', id });
}

function treeKeydown(ev) {
  const node = ev.target.closest && ev.target.closest('.node');
  if (!node) return;
  const nodes = [...document.querySelectorAll('#tree .node')];
  const idx = nodes.indexOf(node);
  switch (ev.key) {
    case 'Enter':
    case ' ':
      ev.preventDefault();
      joinChannel(Number(node.dataset.id));
      break;
    case 'ArrowDown':
      ev.preventDefault();
      nodes[Math.min(idx + 1, nodes.length - 1)].focus();
      break;
    case 'ArrowUp':
      ev.preventDefault();
      nodes[Math.max(idx - 1, 0)].focus();
      break;
    case 'Home':
      ev.preventDefault();
      nodes[0].focus();
      break;
    case 'End':
      ev.preventDefault();
      nodes[nodes.length - 1].focus();
      break;
  }
}

/* ---------- участники и файлы ---------- */

function renderUsers() {
  const ul = $('#users');
  ul.replaceChildren();
  for (const u of state.users) {
    const li = document.createElement('li');
    const ch = state.channels.find((c) => c.id === u.channel);
    li.textContent = u.nick + (ch ? ` — ${channelLabel(ch)}` : '') + (u.id === state.me ? ' (вы)' : '');
    ul.append(li);
  }
  if (!state.users.length) {
    const li = document.createElement('li');
    li.className = 'muted';
    li.textContent = 'никого нет';
    ul.append(li);
  }
}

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
    const ch = state.channels.find((c) => c.id === f.channel);
    const name = document.createElement('span');
    name.textContent = `${f.name} — ${humanSize(f.size)}${ch ? ` · ${channelLabel(ch)}` : ''}${f.from ? ` · ${f.from}` : ''}`;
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
  // пока клиент не вошёл в канал, подсвечиваем корневой
  if (!state.current) state.current = state.root;
  renderTree();
  renderUsers();
  renderFiles();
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
      const m = JSON.parse(ev.data);
      switch (m.kind) {
        case 'status':
          showStatus(m.text);
          break;
        case 'state':
          state = m;
          renderState();
          break;
        case 'text':
          addChat(m.nick, m.text, m.direct);
          break;
        case 'file_ready': {
          const a = document.createElement('a');
          a.href = m.url;
          a.download = m.name;
          document.body.append(a);
          a.click();
          a.remove();
          showStatus('Файл готов: ' + m.name);
          break;
        }
      }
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
    setTalking(false);
  };
  ws.onerror = () => showStatus('Ошибка соединения');
}

/* ---------- кнопки и клавиши ---------- */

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

async function init() {
  const r = await fetch('/api/session');
  if (!r.ok) { location.href = '/login'; return; }
  const s = await r.json();
  $('#channel-label').textContent = `Вы: ${s.nick}`;

  bindTabs();
  bindPTT();
  bindSettings();
  bindChat();

  $('#tree').addEventListener('click', (ev) => {
    const node = ev.target.closest && ev.target.closest('.node');
    if (node) joinChannel(Number(node.dataset.id));
  });
  $('#tree').addEventListener('keydown', treeKeydown);

  connect();
}

init();
