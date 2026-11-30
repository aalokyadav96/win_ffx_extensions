function createWorkerScriptURL() {
  const workerSource = /* javascript */ `
    let busy = false;

    async function inflateRawDeflate(bytes) {
      const ds = new DecompressionStream('deflate-raw');
      const decompressedPromise = new Response(ds.readable).arrayBuffer();
      const writer = ds.writable.getWriter();
      await writer.write(bytes);
      await writer.close();
      const decompressedBuf = await decompressedPromise;
      return new Uint8Array(decompressedBuf);
    }

    self.onmessage = async (event) => {
      const msg = event.data;
      if (!msg || typeof msg !== 'object') return;
      if (msg.type !== 'frame' || !(msg.packet instanceof ArrayBuffer)) return;

      // Drop backlogged frames if decoder is already busy at 24fps
      if (busy) return;
      busy = true;

      try {
        const packet = msg.packet;
        if (packet.byteLength < 9) return;

        const view = new DataView(packet);
        const width = view.getUint16(0, true);
        const height = view.getUint16(2, true);
        const flags = view.getUint8(4);
        const expectedLen = view.getUint32(5, true);
        const rawPayload = new Uint8Array(packet, 9);

        let rgbaBytes = rawPayload;
        if ((flags & 1) !== 0) {
          rgbaBytes = await inflateRawDeflate(rawPayload);
        }

        if (rgbaBytes.byteLength < expectedLen) return;

        const frameBuffer = new ArrayBuffer(expectedLen);
        new Uint8Array(frameBuffer).set(rgbaBytes.subarray(0, expectedLen));
        const imageData = new ImageData(new Uint8ClampedArray(frameBuffer), width, height);

        self.postMessage(
          {
            type: 'frame',
            width,
            height,
            imageData,
          },
          [imageData.data.buffer]
        );
      } finally {
        busy = false;
      }
    };
  `;

  const blob = new Blob([workerSource], { type: 'application/javascript' });
  return URL.createObjectURL(blob);
}

const MODE_LABELS = {
  '24fps': '1/24s (24fps)',
  '250ms': '1/4s (4Hz)',
  '500ms': '1/2s (2Hz)',
  '1s': '1s (1Hz)',
};

function createRealtimeViewer({
  appRoot,
  stage,
  canvas,
  brandTitle,
  statusDot,
  statusText,
  resText,
  fullscreenBtn,
  modeButtons,
  scaleButtons,
  zoomInBtn,
  zoomOutBtn,
  zoomResetBtn,
}) {
  const displayCtx = canvas.getContext('2d', { alpha: false });
  let bufferCanvas = null;
  let bufferCtx = null;

  let screenWidth = 0;
  let screenHeight = 0;
  let latestFrame = null;
  let selectedMode = '1s';
  let selectedScale = 1;
  let isConnected = false;
  let socket = null;

  // Zoom & pan state
  let scale = 1;
  let panX = 0;
  let panY = 0;
  let isDragging = false;
  let dragStartX = 0;
  let dragStartY = 0;
  let dragOriginX = 0;
  let dragOriginY = 0;

  const MIN_SCALE = 1;
  const MAX_SCALE = 8;

  function applyTransform() {
    if (scale <= 1) {
      scale = 1;
      panX = 0;
      panY = 0;
    }
    canvas.style.transform = `translate(${panX}px, ${panY}px) scale(${scale})`;
    zoomResetBtn.textContent = `${Math.round(scale * 100)}%`;
  }

  function setZoom(nextScale, anchorClientX, anchorClientY) {
    const clamped = Math.min(MAX_SCALE, Math.max(MIN_SCALE, nextScale));
    if (clamped === scale) return;

    if (clamped === 1) {
      scale = 1;
      panX = 0;
      panY = 0;
      applyTransform();
      return;
    }

    const rect = stage.getBoundingClientRect();
    const cx = anchorClientX ?? rect.left + rect.width / 2;
    const cy = anchorClientY ?? rect.top + rect.height / 2;
    const centerX = rect.left + rect.width / 2;
    const centerY = rect.top + rect.height / 2;

    const dx = cx - centerX - panX;
    const dy = cy - centerY - panY;
    const ratio = clamped / scale;

    panX = cx - centerX - dx * ratio;
    panY = cy - centerY - dy * ratio;
    scale = clamped;
    applyTransform();
  }

  stage.addEventListener(
    'wheel',
    (event) => {
      event.preventDefault();
      const factor = event.deltaY < 0 ? 1.2 : 1 / 1.2;
      setZoom(scale * factor, event.clientX, event.clientY);
    },
    { passive: false }
  );

  stage.addEventListener('pointerdown', (event) => {
    if (event.button !== 0 && event.button !== 1) return;
    if (scale <= 1 && event.button === 0) return;
    isDragging = true;
    dragStartX = event.clientX;
    dragStartY = event.clientY;
    dragOriginX = panX;
    dragOriginY = panY;
    stage.classList.add('panning');
    stage.setPointerCapture(event.pointerId);
  });

  stage.addEventListener('pointermove', (event) => {
    if (!isDragging) return;
    panX = dragOriginX + (event.clientX - dragStartX);
    panY = dragOriginY + (event.clientY - dragStartY);
    applyTransform();
  });

  function endDrag(event) {
    if (!isDragging) return;
    isDragging = false;
    stage.classList.remove('panning');
    if (event && stage.hasPointerCapture(event.pointerId)) {
      stage.releasePointerCapture(event.pointerId);
    }
  }

  stage.addEventListener('pointerup', endDrag);
  stage.addEventListener('pointercancel', endDrag);
  stage.addEventListener('dblclick', () => setZoom(1));

  zoomInBtn.addEventListener('click', () => setZoom(scale * 1.25));
  zoomOutBtn.addEventListener('click', () => setZoom(scale / 1.25));
  zoomResetBtn.addEventListener('click', () => setZoom(1));

  const workerURL = createWorkerScriptURL();
  const decodeWorker = new Worker(workerURL);
  URL.revokeObjectURL(workerURL);

  decodeWorker.onerror = (err) => {
    console.error('Decode worker error:', err);
  };

  function updateConfigUI(mode, capScale) {
    if (mode && Object.prototype.hasOwnProperty.call(MODE_LABELS, mode)) {
      selectedMode = mode;
    }
    if (typeof capScale === 'number' && !Number.isNaN(capScale)) {
      selectedScale = capScale;
    }

    brandTitle.textContent = `V3 // ${selectedMode} @ ${selectedScale}x`;

    modeButtons.forEach((btn) => {
      btn.classList.toggle('active', btn.dataset.mode === selectedMode);
    });

    scaleButtons.forEach((btn) => {
      btn.classList.toggle('active', Number(btn.dataset.scale) === selectedScale);
    });

    if (isConnected) {
      statusText.textContent = `Live (${MODE_LABELS[selectedMode]}, ${selectedScale}x)`;
    }
  }

  function sendConfigCommand() {
    updateConfigUI(selectedMode, selectedScale);
    if (socket && socket.readyState === WebSocket.OPEN) {
      socket.send(
        JSON.stringify({
          type: 'config',
          mode: selectedMode,
          scale: selectedScale,
        })
      );
    }
  }

  modeButtons.forEach((btn) => {
    btn.addEventListener('click', () => {
      selectedMode = btn.dataset.mode;
      sendConfigCommand();
    });
  });

  scaleButtons.forEach((btn) => {
    btn.addEventListener('click', () => {
      selectedScale = Number(btn.dataset.scale);
      sendConfigCommand();
    });
  });

  function ensureSurface(width, height) {
    if (!width || !height) return;
    if (screenWidth === width && screenHeight === height && bufferCanvas) return;

    screenWidth = width;
    screenHeight = height;

    canvas.width = width;
    canvas.height = height;

    bufferCanvas = new OffscreenCanvas(width, height);
    bufferCtx = bufferCanvas.getContext('2d', { alpha: false });
    bufferCtx.fillStyle = '#050608';
    bufferCtx.fillRect(0, 0, width, height);

    displayCtx.drawImage(bufferCanvas, 0, 0);
    resText.textContent = `${width}×${height}`;
  }

  decodeWorker.onmessage = (event) => {
    const data = event.data;
    if (!data || data.type !== 'frame') return;

    ensureSurface(data.width, data.height);
    latestFrame = data.imageData;
  };

  function renderLoop() {
    if (latestFrame && bufferCanvas) {
      const frame = latestFrame;
      latestFrame = null;

      bufferCtx.putImageData(frame, 0, 0);
      displayCtx.drawImage(bufferCanvas, 0, 0);
    }

    requestAnimationFrame(renderLoop);
  }

  async function toggleFullscreen() {
    try {
      if (!document.fullscreenElement) {
        await appRoot.requestFullscreen();
      } else {
        await document.exitFullscreen();
      }
    } catch {
      // Ignore fullscreen permission errors
    }
  }

  function syncFullscreenLabel() {
    fullscreenBtn.textContent = document.fullscreenElement ? 'Exit Fullscreen' : 'Fullscreen';
  }

  fullscreenBtn.addEventListener('click', toggleFullscreen);
  document.addEventListener('fullscreenchange', syncFullscreenLabel);

  function connect() {
    const proto = location.protocol === 'https:' ? 'wss:' : 'ws:';
    const ws = new WebSocket(`${proto}//${location.host}/ws`);
    ws.binaryType = 'arraybuffer';
    socket = ws;

    ws.onopen = () => {
      isConnected = true;
      statusDot.classList.add('connected');
      sendConfigCommand();
    };

    ws.onmessage = (event) => {
      if (typeof event.data === 'string') {
        try {
          const msg = JSON.parse(event.data);
          if (msg.type === 'meta' || msg.type === 'config_ack') {
            ensureSurface(msg.width, msg.height);
            updateConfigUI(msg.mode, msg.scale);
          }
        } catch {
          // Ignore malformed control frames
        }
      } else if (event.data instanceof ArrayBuffer) {
        decodeWorker.postMessage({ type: 'frame', packet: event.data }, [event.data]);
      }
    };

    ws.onclose = () => {
      isConnected = false;
      socket = null;
      statusDot.classList.remove('connected');
      statusText.textContent = 'Reconnecting...';
      setTimeout(connect, 1000);
    };

    ws.onerror = () => {
      ws.close();
    };
  }

  requestAnimationFrame(renderLoop);
  connect();
}

createRealtimeViewer({
  appRoot: document.getElementById('appRoot'),
  stage: document.getElementById('stage'),
  canvas: document.getElementById('screenCanvas'),
  brandTitle: document.getElementById('brandTitle'),
  statusDot: document.getElementById('statusDot'),
  statusText: document.getElementById('statusText'),
  resText: document.getElementById('resText'),
  fullscreenBtn: document.getElementById('fullscreenBtn'),
  modeButtons: Array.from(document.querySelectorAll('[data-mode]')),
  scaleButtons: Array.from(document.querySelectorAll('[data-scale]')),
  zoomInBtn: document.getElementById('zoomInBtn'),
  zoomOutBtn: document.getElementById('zoomOutBtn'),
  zoomResetBtn: document.getElementById('zoomResetBtn'),
});