function createWorkerScriptURL() {
  const workerSource = /* javascript */ `
    let prevRgba = null;
    let prevWidth = 0;
    let prevHeight = 0;

    async function inflateRawDeflate(bytes) {
      const ds = new DecompressionStream('deflate-raw');
      const decompressedPromise = new Response(ds.readable).arrayBuffer();
      const writer = ds.writable.getWriter();
      await writer.write(bytes);
      await writer.close();
      const decompressedBuf = await decompressedPromise;
      return new Uint8Array(decompressedBuf);
    }

    function computeDirtyRect(prev, curr, width, height) {
      if (!prev || prev.length !== curr.length) {
        return { x: 0, y: 0, w: width, h: height };
      }

      let minX = width;
      let minY = height;
      let maxX = -1;
      let maxY = -1;

      for (let y = 0; y < height; y++) {
        const rowStart = y * width * 4;
        const rowEnd = rowStart + width * 4;

        for (let offset = rowStart; offset < rowEnd; offset += 4) {
          if (
            prev[offset] !== curr[offset] ||
            prev[offset + 1] !== curr[offset + 1] ||
            prev[offset + 2] !== curr[offset + 2]
          ) {
            const x = (offset - rowStart) >> 2;
            if (x < minX) minX = x;
            if (x > maxX) maxX = x;
            if (y < minY) minY = y;
            if (y > maxY) maxY = y;
          }
        }
      }

      if (maxX < minX || maxY < minY) {
        return null;
      }

      return {
        x: minX,
        y: minY,
        w: maxX - minX + 1,
        h: maxY - minY + 1,
      };
    }

    function extractDirtyImageData(curr, width, rect) {
      const dirtyBytes = new Uint8ClampedArray(rect.w * rect.h * 4);
      const srcStride = width * 4;
      const dstStride = rect.w * 4;

      for (let row = 0; row < rect.h; row++) {
        const srcStart = (rect.y + row) * srcStride + rect.x * 4;
        const dstStart = row * dstStride;
        dirtyBytes.set(curr.subarray(srcStart, srcStart + dstStride), dstStart);
      }

      return new ImageData(dirtyBytes, rect.w, rect.h);
    }

    self.onmessage = async (event) => {
      const msg = event.data;
      if (!msg || typeof msg !== 'object') return;

      if (msg.type === 'reset') {
        prevRgba = null;
        prevWidth = 0;
        prevHeight = 0;
        return;
      }

      if (msg.type !== 'frame' || !(msg.packet instanceof ArrayBuffer)) return;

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
      const curr = rgbaBytes.subarray(0, expectedLen);

      if (width !== prevWidth || height !== prevHeight) {
        prevRgba = null;
        prevWidth = width;
        prevHeight = height;
      }

      const rect = computeDirtyRect(prevRgba, curr, width, height);
      if (!rect) return;

      const dirtyImageData = extractDirtyImageData(curr, width, rect);
      prevRgba = new Uint8Array(curr);

      self.postMessage(
        {
          type: 'dirty',
          width,
          height,
          rect,
          imageData: dirtyImageData,
        },
        [dirtyImageData.data.buffer]
      );
    };
  `;

  const blob = new Blob([workerSource], { type: 'application/javascript' });
  return URL.createObjectURL(blob);
}

function createFullFrameViewer({
  appRoot,
  canvas,
  brandTitle,
  statusDot,
  statusText,
  resText,
  fullscreenBtn,
  intervalButtons,
}) {
  const displayCtx = canvas.getContext('2d', { alpha: false });
  let bufferCanvas = null;
  let bufferCtx = null;

  let screenWidth = 0;
  let screenHeight = 0;
  let latestDirty = null;
  let selectedInterval = 1;
  let isConnected = false;
  let socket = null;

  const workerURL = createWorkerScriptURL();
  const diffWorker = new Worker(workerURL);
  URL.revokeObjectURL(workerURL);

  diffWorker.onerror = (err) => {
    console.error('Diff worker error:', err);
  };

  function updateIntervalUI(sec) {
    selectedInterval = [1, 2, 5].includes(sec) ? sec : 1;
    brandTitle.textContent = `FRAME // ${selectedInterval}s`;
    intervalButtons.forEach((btn) => {
      const btnSec = Number(btn.dataset.interval);
      btn.classList.toggle('active', btnSec === selectedInterval);
    });
    if (isConnected) {
      statusText.textContent = `Live (${selectedInterval}s worker diff)`;
    }
  }

  function sendIntervalCommand(sec) {
    updateIntervalUI(sec);
    if (socket && socket.readyState === WebSocket.OPEN) {
      socket.send(JSON.stringify({ type: 'interval', seconds: selectedInterval }));
    }
  }

  intervalButtons.forEach((btn) => {
    btn.addEventListener('click', () => {
      sendIntervalCommand(Number(btn.dataset.interval));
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
    diffWorker.postMessage({ type: 'reset' });
  }

  diffWorker.onmessage = (event) => {
    const data = event.data;
    if (!data || data.type !== 'dirty') return;

    ensureSurface(data.width, data.height);
    latestDirty = {
      rect: data.rect,
      imageData: data.imageData,
    };
  };

  function renderLoop() {
    if (latestDirty && bufferCanvas) {
      const { rect, imageData } = latestDirty;
      latestDirty = null;

      bufferCtx.putImageData(imageData, rect.x, rect.y);
      displayCtx.drawImage(
        bufferCanvas,
        rect.x,
        rect.y,
        rect.w,
        rect.h,
        rect.x,
        rect.y,
        rect.w,
        rect.h
      );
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
      sendIntervalCommand(selectedInterval);
    };

    ws.onmessage = (event) => {
      if (typeof event.data === 'string') {
        try {
          const msg = JSON.parse(event.data);
          if (msg.type === 'meta') {
            ensureSurface(msg.width, msg.height);
          } else if (msg.type === 'interval_ack') {
            updateIntervalUI(msg.interval);
          }
        } catch {
          // Ignore malformed control frames
        }
      } else if (event.data instanceof ArrayBuffer) {
        diffWorker.postMessage({ type: 'frame', packet: event.data }, [event.data]);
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

createFullFrameViewer({
  appRoot: document.getElementById('appRoot'),
  canvas: document.getElementById('screenCanvas'),
  brandTitle: document.getElementById('brandTitle'),
  statusDot: document.getElementById('statusDot'),
  statusText: document.getElementById('statusText'),
  resText: document.getElementById('resText'),
  fullscreenBtn: document.getElementById('fullscreenBtn'),
  intervalButtons: Array.from(document.querySelectorAll('[data-interval]')),
});