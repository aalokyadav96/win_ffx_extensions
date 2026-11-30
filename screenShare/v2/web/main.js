async function inflateRawDeflate(bytes) {
  const ds = new DecompressionStream('deflate-raw');
  const writer = ds.writable.getWriter();
  writer.write(bytes);
  writer.close();

  const decompressedBuf = await new Response(ds.readable).arrayBuffer();
  return new Uint8Array(decompressedBuf);
}

function createFullFrameViewer({
  appRoot,
  canvas,
  statusDot,
  statusText,
  resText,
  fullscreenBtn,
}) {
  const displayCtx = canvas.getContext('2d', { alpha: false });
  let bufferCanvas = null;
  let bufferCtx = null;

  let screenWidth = 0;
  let screenHeight = 0;
  let latestFrame = null;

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

    resText.textContent = `${width}×${height}`;
  }

  async function ingestBinaryFrame(packet) {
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
    const clamped = new Uint8ClampedArray(rgbaBytes.buffer, rgbaBytes.byteOffset, expectedLen);
    const imageData = new ImageData(clamped, width, height);

    // Keep only the newest snapshot so slow clients never backlog old frames
    latestFrame = { width, height, imageData };
  }

  function renderLoop() {
    if (latestFrame) {
      const { width, height, imageData } = latestFrame;
      latestFrame = null;

      ensureSurface(width, height);
      bufferCtx.putImageData(imageData, 0, 0);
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

    ws.onopen = () => {
      statusDot.classList.add('connected');
      statusText.textContent = 'Live (1s full frame)';
    };

    ws.onmessage = (event) => {
      if (typeof event.data === 'string') {
        try {
          const msg = JSON.parse(event.data);
          if (msg.type === 'meta') {
            ensureSurface(msg.width, msg.height);
          }
        } catch {
          // Ignore malformed control frames
        }
      } else if (event.data instanceof ArrayBuffer) {
        ingestBinaryFrame(event.data);
      }
    };

    ws.onclose = () => {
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
  statusDot: document.getElementById('statusDot'),
  statusText: document.getElementById('statusText'),
  resText: document.getElementById('resText'),
  fullscreenBtn: document.getElementById('fullscreenBtn'),
});