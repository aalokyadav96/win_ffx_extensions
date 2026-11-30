const OP_MOVE = 0x10;
const OP_CLICK = 0x11;
const OP_SCROLL = 0x12;
const OP_KEY = 0x13;
const OP_TEXT = 0x14;

const statusEl = document.getElementById('status');
const padEl = document.getElementById('pad');
const sensitivityEl = document.getElementById('sensitivity');
const kbdToggleEl = document.getElementById('kbd-toggle');
const kbdBarEl = document.getElementById('kbd-bar');
const textInputEl = document.getElementById('text-input');
const rotToggleEl = document.getElementById('rot-toggle');

let ws = null;
let sensitivity = parseFloat(sensitivityEl.value);
let rotate90 = false;

sensitivityEl.addEventListener('input', () => {
  sensitivity = parseFloat(sensitivityEl.value);
});

function connect() {
  const proto = location.protocol === 'https:' ? 'wss:' : 'ws:';
  const params = new URLSearchParams(location.search);
  const token = params.get('token') || '';
  ws = new WebSocket(`${proto}//${location.host}/ws?token=${encodeURIComponent(token)}`);
  ws.binaryType = 'arraybuffer';

  ws.onopen = () => {
    statusEl.textContent = 'Connected';
    statusEl.className = 'status connected';
  };

  ws.onclose = () => {
    statusEl.textContent = 'Reconnecting...';
    statusEl.className = 'status disconnected';
    setTimeout(connect, 1000);
  };
}

function sendPacket(buf) {
  if (ws && ws.readyState === WebSocket.OPEN) {
    ws.send(buf);
  }
}

function mapDelta(dx, dy) {
  if (!rotate90) return { dx, dy };
  return { dx: -dy, dy: dx };
}

function sendMove(dx, dy) {
  if (dx === 0 && dy === 0) return;
  const buf = new ArrayBuffer(5);
  const view = new DataView(buf);
  view.setUint8(0, OP_MOVE);
  view.setInt16(1, dx, false);
  view.setInt16(3, dy, false);
  sendPacket(buf);
}

function sendClick(btn, action) {
  const buf = new Uint8Array([OP_CLICK, btn, action]);
  sendPacket(buf.buffer);
}

function sendScroll(dx, dy) {
  if (dx === 0 && dy === 0) return;
  const buf = new ArrayBuffer(5);
  const view = new DataView(buf);
  view.setUint8(0, OP_SCROLL);
  view.setInt16(1, dx, false);
  view.setInt16(3, dy, false);
  sendPacket(buf);
}

function sendKey(vk) {
  const buf = new ArrayBuffer(3);
  const view = new DataView(buf);
  view.setUint8(0, OP_KEY);
  view.setUint16(1, vk, false);
  sendPacket(buf);
}

// Multi-touch trackpad gesture state
const pointers = new Map();
let gestureStartTime = 0;
let maxPointers = 0;
let moved = false;
let lastTapTime = 0;
let isDragging = false;
let remX = 0;
let remY = 0;
let scrollRemX = 0;
let scrollRemY = 0;

padEl.addEventListener('pointerdown', (e) => {
  padEl.setPointerCapture(e.pointerId);
  pointers.set(e.pointerId, {
    x: e.clientX,
    y: e.clientY,
    startX: e.clientX,
    startY: e.clientY,
  });

  if (pointers.size === 1) {
    gestureStartTime = performance.now();
    maxPointers = 1;
    moved = false;
    remX = 0;
    remY = 0;

    // Double-tap & hold initiates left mouse drag
    if (performance.now() - lastTapTime < 260) {
      isDragging = true;
      sendClick(1, 1);
    }
  } else {
    maxPointers = Math.max(maxPointers, pointers.size);
  }
});

padEl.addEventListener('pointermove', (e) => {
  const prev = pointers.get(e.pointerId);
  if (!prev) return;

  const rawDx = e.clientX - prev.x;
  const rawDy = e.clientY - prev.y;
  prev.x = e.clientX;
  prev.y = e.clientY;

  if (Math.hypot(e.clientX - prev.startX, e.clientY - prev.startY) > 6) {
    moved = true;
  }

  if (pointers.size === 1) {
    // Sub-pixel accumulation + subtle velocity curve
    const mapped = mapDelta(rawDx, rawDy);
    const speed = Math.hypot(mapped.dx, mapped.dy);
    const accel = Math.min(2.2, 1 + speed * 0.03);
    remX += mapped.dx * sensitivity * accel;
    remY += mapped.dy * sensitivity * accel;

    const ix = Math.trunc(remX);
    const iy = Math.trunc(remY);
    remX -= ix;
    remY -= iy;
    sendMove(ix, iy);
  } else if (pointers.size === 2) {
    // Two-finger scroll
    const mappedScroll = mapDelta(rawDx, rawDy);
    scrollRemX += mappedScroll.dx * 2.5;
    scrollRemY += mappedScroll.dy * 2.5;

    const sx = Math.trunc(scrollRemX);
    const sy = Math.trunc(scrollRemY);
    scrollRemX -= sx;
    scrollRemY -= sy;
    sendScroll(sx, sy);
  }
});

function handlePointerEnd(e) {
  if (!pointers.has(e.pointerId)) return;
  pointers.delete(e.pointerId);

  if (pointers.size === 0) {
    if (isDragging) {
      isDragging = false;
      sendClick(1, 2);
      return;
    }

    const duration = performance.now() - gestureStartTime;
    if (!moved && duration < 240) {
      if (maxPointers === 1) {
        sendClick(1, 0);
        lastTapTime = performance.now();
      } else if (maxPointers === 2) {
        sendClick(2, 0);
      }
    }
  }
}

padEl.addEventListener('pointerup', handlePointerEnd);
padEl.addEventListener('pointercancel', handlePointerEnd);

// Physical-style bottom buttons (support hold-to-drag)
function bindMouseButton(id, btnCode) {
  const el = document.getElementById(id);
  el.addEventListener('pointerdown', (e) => {
    el.setPointerCapture(e.pointerId);
    el.classList.add('active');
    sendClick(btnCode, 1);
  });
  const release = () => {
    if (!el.classList.contains('active')) return;
    el.classList.remove('active');
    sendClick(btnCode, 2);
  };
  el.addEventListener('pointerup', release);
  el.addEventListener('pointercancel', release);
}

bindMouseButton('btn-left', 1);
bindMouseButton('btn-mid', 3);
bindMouseButton('btn-right', 2);

// Keyboard controls
kbdToggleEl.addEventListener('click', () => {
  kbdBarEl.classList.toggle('hidden');
  if (!kbdBarEl.classList.contains('hidden')) {
    textInputEl.focus();
  }
});

textInputEl.addEventListener('input', () => {
  const val = textInputEl.value;
  if (!val) return;
  const encoded = new TextEncoder().encode(val);
  const packet = new Uint8Array(1 + encoded.length);
  packet[0] = OP_TEXT;
  packet.set(encoded, 1);
  sendPacket(packet.buffer);
  textInputEl.value = '';
});

textInputEl.addEventListener('keydown', (e) => {
  if (e.key === 'Backspace' && textInputEl.value === '') {
    sendKey(0x08);
  } else if (e.key === 'Enter') {
    sendKey(0x0d);
  }
});

document.querySelectorAll('[data-vk]').forEach((btn) => {
  btn.addEventListener('click', () => {
    const vk = Number(btn.dataset.vk);
    sendKey(vk);
  });
});

const fsToggleEl = document.getElementById('fs-toggle');

function isFullscreenActive() {
  return Boolean(document.fullscreenElement) || document.body.classList.contains('app-fullscreen');
}

function syncFullscreenState() {
  const active = isFullscreenActive();
  document.body.classList.toggle('app-fullscreen', active);
  fsToggleEl.classList.toggle('active', active);
}

fsToggleEl.addEventListener('click', async () => {
  try {
    if (!document.fullscreenElement && !document.body.classList.contains('app-fullscreen')) {
      document.body.classList.add('app-fullscreen');
      if (document.documentElement.requestFullscreen) {
        await document.documentElement.requestFullscreen();
      }
    } else {
      document.body.classList.remove('app-fullscreen');
      if (document.fullscreenElement && document.exitFullscreen) {
        await document.exitFullscreen();
      }
    }
  } catch {
    // Fallback remains active via .app-fullscreen class on browsers that block requestFullscreen
  } finally {
    syncFullscreenState();
  }
});

document.addEventListener('fullscreenchange', syncFullscreenState);

rotToggleEl.addEventListener('click', () => {
  rotate90 = !rotate90;
  remX = 0;
  remY = 0;
  scrollRemX = 0;
  scrollRemY = 0;
  rotToggleEl.classList.toggle('active', rotate90);
});

connect();