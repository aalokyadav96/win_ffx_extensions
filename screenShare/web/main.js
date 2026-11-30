function createFMP4StreamPlayer({
  appRoot,
  stage,
  video,
  brandTitle,
  statusDot,
  statusText,
  resText,
  pauseBtn,
  fullscreenBtn,
  fpsButtons,
  scaleButtons,
  zoomInBtn,
  zoomOutBtn,
  zoomResetBtn,
}) {
  let selectedFPS = 24;
  let selectedScale = 0.75;
  let isPaused = false;
  let retryTimer = null;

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
    video.style.transform = `translate(${panX}px, ${panY}px) scale(${scale})`;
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

  function clearRetryTimer() {
    if (retryTimer !== null) {
      clearTimeout(retryTimer);
      retryTimer = null;
    }
  }

  function updateToolbar() {
    brandTitle.textContent = `V4 // ${selectedFPS}fps @ ${selectedScale}x`;
    pauseBtn.textContent = isPaused ? 'Resume' : 'Pause';
    fpsButtons.forEach((btn) => {
      btn.classList.toggle('active', Number(btn.dataset.fps) === selectedFPS);
    });
    scaleButtons.forEach((btn) => {
      btn.classList.toggle('active', Number(btn.dataset.scale) === selectedScale);
    });
  }

  function pauseStream() {
    isPaused = true;
    clearRetryTimer();
    updateToolbar();
    statusDot.classList.remove('connected');
    statusText.textContent = 'Paused';
    video.pause();
    video.removeAttribute('src');
    video.load();
  }

  function startStream() {
    if (isPaused) return;
    clearRetryTimer();
    updateToolbar();
    statusDot.classList.remove('connected');
    statusText.textContent = 'Connecting fMP4...';

    const url = `/stream?fps=${selectedFPS}&scale=${selectedScale}&_=${Date.now()}`;
    video.src = url;
    video.load();
    video.play().catch(() => {});
  }

  function togglePause() {
    if (isPaused) {
      isPaused = false;
      startStream();
    } else {
      pauseStream();
    }
  }

  pauseBtn.addEventListener('click', togglePause);

  fpsButtons.forEach((btn) => {
    btn.addEventListener('click', () => {
      selectedFPS = Number(btn.dataset.fps);
      if (isPaused) {
        isPaused = false;
      }
      startStream();
    });
  });

  scaleButtons.forEach((btn) => {
    btn.addEventListener('click', () => {
      selectedScale = Number(btn.dataset.scale);
      if (isPaused) {
        isPaused = false;
      }
      startStream();
    });
  });

  video.addEventListener('loadedmetadata', () => {
    if (video.videoWidth && video.videoHeight) {
      resText.textContent = `${video.videoWidth}×${video.videoHeight}`;
    }
  });

  video.addEventListener('playing', () => {
    if (isPaused) return;
    statusDot.classList.add('connected');
    statusText.textContent = `Live (${selectedFPS}fps, ${selectedScale}x)`;
  });

  video.addEventListener('waiting', () => {
    if (isPaused) return;
    statusText.textContent = 'Buffering fragment...';
  });

  video.addEventListener('error', () => {
    if (isPaused) return;
    statusDot.classList.remove('connected');
    statusText.textContent = 'Stream error — retrying...';
    clearRetryTimer();
    retryTimer = setTimeout(startStream, 1200);
  });

  // Keep playback near live edge if tab was backgrounded
  setInterval(() => {
    if (isPaused || video.paused || video.buffered.length === 0) return;
    const liveEnd = video.buffered.end(video.buffered.length - 1);
    if (liveEnd - video.currentTime > 1.5) {
      video.currentTime = Math.max(0, liveEnd - 0.15);
    }
  }, 1000);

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

  startStream();
}

createFMP4StreamPlayer({
  appRoot: document.getElementById('appRoot'),
  stage: document.getElementById('stage'),
  video: document.getElementById('screenVideo'),
  brandTitle: document.getElementById('brandTitle'),
  statusDot: document.getElementById('statusDot'),
  statusText: document.getElementById('statusText'),
  resText: document.getElementById('resText'),
  pauseBtn: document.getElementById('pauseBtn'),
  fullscreenBtn: document.getElementById('fullscreenBtn'),
  fpsButtons: Array.from(document.querySelectorAll('[data-fps]')),
  scaleButtons: Array.from(document.querySelectorAll('[data-scale]')),
  zoomInBtn: document.getElementById('zoomInBtn'),
  zoomOutBtn: document.getElementById('zoomOutBtn'),
  zoomResetBtn: document.getElementById('zoomResetBtn'),
});