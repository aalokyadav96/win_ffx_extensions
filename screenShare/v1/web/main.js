function createScanlineViewer({ canvas, statusDot, statusText, resText, beamToggle }) {
  const displayCtx = canvas.getContext('2d', { alpha: false });
  let bufferCanvas = null;
  let bufferCtx = null;

  let screenWidth = 0;
  let screenHeight = 0;

  const stripQueue = [];
  let activeBeamY = null;
  let beamAlpha = 0;

  function ensureSurface(width, height) {
    if (screenWidth === width && screenHeight === height && bufferCanvas) {
      return;
    }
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

  function ingestPacket(packet) {
    if (packet.byteLength < 8) return;

    const view = new DataView(packet);
    const y = view.getUint16(2, true);
    const width = view.getUint16(4, true);
    const height = view.getUint16(6, true);

    const expectedBytes = width * height * 4;
    if (packet.byteLength < 8 + expectedBytes) return;

    const rgba = new Uint8ClampedArray(packet, 8, expectedBytes);
    const imageData = new ImageData(rgba, width, height);

    stripQueue.push({ y, width, height, imageData });
  }

  function renderLoop() {
    let dirty = false;

    while (stripQueue.length > 0) {
      const strip = stripQueue.shift();
      // Infer full screen height if not yet known, or expand if screen grew
      const requiredHeight = Math.max(screenHeight, strip.y + strip.height);
      ensureSurface(strip.width, requiredHeight);

      bufferCtx.putImageData(strip.imageData, 0, strip.y);
      activeBeamY = strip.y + strip.height;
      beamAlpha = 0.5;
      dirty = true;
    }

    if (bufferCanvas && (dirty || beamAlpha > 0.01)) {
      displayCtx.drawImage(bufferCanvas, 0, 0);

      if (beamToggle.checked && activeBeamY !== null && beamAlpha > 0.01) {
        const grad = displayCtx.createLinearGradient(0, activeBeamY - 8, 0, activeBeamY + 2);
        grad.addColorStop(0, 'rgba(56, 189, 248, 0)');
        grad.addColorStop(0.85, `rgba(56, 189, 248, ${beamAlpha})`);
        grad.addColorStop(1, 'rgba(56, 189, 248, 0)');

        displayCtx.fillStyle = grad;
        displayCtx.fillRect(0, activeBeamY - 8, screenWidth, 10);
        beamAlpha *= 0.88;
      } else {
        beamAlpha = 0;
      }
    }

    requestAnimationFrame(renderLoop);
  }

  function connect() {
    const proto = location.protocol === 'https:' ? 'wss:' : 'ws:';
    const ws = new WebSocket(`${proto}//${location.host}/ws`);
    ws.binaryType = 'arraybuffer';

    ws.onopen = () => {
      statusDot.classList.add('connected');
      statusText.textContent = 'Live (1s sweep)';
    };

    ws.onmessage = (event) => {
      if (event.data instanceof ArrayBuffer) {
        ingestPacket(event.data);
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

createScanlineViewer({
  canvas: document.getElementById('screenCanvas'),
  statusDot: document.getElementById('statusDot'),
  statusText: document.getElementById('statusText'),
  resText: document.getElementById('resText'),
  beamToggle: document.getElementById('beamToggle'),
});