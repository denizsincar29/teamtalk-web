'use strict';

const $ = (s) => document.querySelector(s);
const statusEl = () => $('#status');

let ws = null;
let ctx = null;
let node = null;
let stream = null;
let talking = false;
let pttCode = localStorage.getItem('ttw_ptt') || 'ControlRight';

const KEY_NAMES = {
  ControlRight: 'правый Ctrl',
  ControlLeft: 'левый Ctrl',
  Space: 'пробел',
  ShiftRight: 'правый Shift',
  AltRight: 'правый Alt',
};

function keyName(code) {
  if (KEY_NAMES[code]) return KEY_NAMES[code];
  if (/^Key[A-Z]$/.test(code)) return 'клавиша ' + code.slice(3);
  if (/^Digit\d$/.test(code)) return 'цифра ' + code.slice(5);
  return code;
}

function showStatus(text) {
  const el = statusEl();
  if (el) el.textContent = text;
}

function renderUsers(users) {
  const ul = $('#users');
  ul.replaceChildren();
  for (const u of users) {
    const li = document.createElement('li');
    li.textContent = u;
    ul.append(li);
  }
}

const users = new Set();

async function startAudio() {
  if (ctx) return;
  ctx = new AudioContext({ sampleRate: 48000 });
  await ctx.audioWorklet.addModule('/worklet.js');
  node = new AudioWorkletNode(ctx, 'pcm', {
    numberOfInputs: 1,
    numberOfOutputs: 1,
    outputChannelCount: [1],
    channelCount: 1,
  });
  const gain = new GainNode(ctx, { gain: 1 });
  node.connect(gain).connect(ctx.destination);
  node.port.onmessage = (e) => {
    if (e.data.type === 'pcm' && ws && ws.readyState === WebSocket.OPEN) {
      ws.send(e.data.data);
    }
  };
  stream = await navigator.mediaDevices.getUserMedia({
    audio: { echoCancellation: true, noiseSuppression: true, autoGainControl: true, channelCount: 1 },
  });
  const src = ctx.createMediaStreamSource(stream);
  src.connect(node);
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
      if (m.kind === 'status') showStatus(m.text);
      if (m.kind === 'user') {
        if (m.joined) users.add(m.nick); else users.delete(m.nick);
        renderUsers([...users].sort());
      }
      if (m.kind === 'fmt') {
        console.info('формат звука с сервера', m.rate, m.channels);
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
    showStatus('Соединение закрыто. Перезагрузите страницу, чтобы вернуться.');
    setTalking(false);
  };
  ws.onerror = () => showStatus('Ошибка соединения');
}

function bindPTT() {
  const down = (e) => {
    if (e.code === pttCode && !e.repeat) {
      e.preventDefault();
      setTalking(true);
    }
  };
  const up = (e) => {
    if (e.code === pttCode) {
      e.preventDefault();
      setTalking(false);
    }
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

async function init() {
  const r = await fetch('/api/session');
  if (!r.ok) { location.href = '/login'; return; }
  const s = await r.json();
  $('#channel-label').textContent = `Вы: ${s.nick} · канал: ${decodeURIComponent(location.pathname.replace(/^\/+/, '')) || 'корень'}`;
  bindPTT();
  bindSettings();
  connect();
}

init();
