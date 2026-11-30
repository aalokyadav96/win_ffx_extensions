const byId = (id) => document.getElementById(id);

function createFMP4StreamPlayer() {
  const appRoot = byId("appRoot");
  const stage = byId("stage");
  const video = byId("screenVideo");
  const brandTitle = byId("brandTitle");
  const statusDot = byId("statusDot");
  const statusText = byId("statusText");
  const resText = byId("resText");
  const playbackText = byId("playbackText");
  const stageHint = byId("stageHint");
  const pauseBtn = byId("pauseBtn");
  const fullscreenBtn = byId("fullscreenBtn");
  const zoomInBtn = byId("zoomInBtn");
  const zoomOutBtn = byId("zoomOutBtn");
  const zoomResetBtn = byId("zoomResetBtn");
  const fpsButtons = [...document.querySelectorAll("[data-fps]")];
  const scaleButtons = [...document.querySelectorAll("[data-scale]")];
  const viewerText = byId("viewerText");
  const encoderText = byId("encoderText");

  let selectedFPS = 24;
  let selectedScale = 0.75;
  let paused = false;
  let destroyed = false;
  let retryTimer = null;
  let retryDelay = 1000;
  let streamGeneration = 0;
  let statsTimer = null;
  let statusTimer = null;

  const MIN_ZOOM = 1;
  const MAX_ZOOM = 8;
  let zoom = 1;
  let panX = 0;
  let panY = 0;
  let drag = null;

  function setStatus(message, connected = false) {
    statusText.textContent = message;
    statusDot.classList.toggle("connected", connected);
    stageHint.classList.toggle("hidden", connected);
    if (!connected && !paused) stageHint.textContent = message;
  }

  function updateToolbar() {
    brandTitle.textContent = `SCREEN STREAM · ${selectedFPS} FPS · ${Math.round(selectedScale * 100)}%`;
    pauseBtn.textContent = paused ? "Resume" : "Pause";
    fpsButtons.forEach((button) => {
      button.classList.toggle("active", Number(button.dataset.fps) === selectedFPS);
      button.setAttribute("aria-pressed", String(Number(button.dataset.fps) === selectedFPS));
    });
    scaleButtons.forEach((button) => {
      button.classList.toggle("active", Number(button.dataset.scale) === selectedScale);
      button.setAttribute("aria-pressed", String(Number(button.dataset.scale) === selectedScale));
    });
  }

  function clearRetry() {
    if (retryTimer !== null) {
      clearTimeout(retryTimer);
      retryTimer = null;
    }
  }

  function resetBackoff() {
    retryDelay = 1000;
  }

  function applyTransform() {
    if (zoom <= 1) {
      zoom = 1;
      panX = 0;
      panY = 0;
    }

    const rect = stage.getBoundingClientRect();
    const maxX = Math.max(0, (rect.width * (zoom - 1)) / 2);
    const maxY = Math.max(0, (rect.height * (zoom - 1)) / 2);
    panX = Math.max(-maxX, Math.min(maxX, panX));
    panY = Math.max(-maxY, Math.min(maxY, panY));

    video.style.transform = `translate(${panX}px, ${panY}px) scale(${zoom})`;
    const label = `${Math.round(zoom * 100)}%`;
    zoomResetBtn.textContent = label;
    byId("zoomText").textContent = label;
    stage.classList.toggle("zoomed", zoom > 1);
  }

  function setZoom(nextZoom, clientX, clientY) {
    const clamped = Math.max(MIN_ZOOM, Math.min(MAX_ZOOM, nextZoom));
    if (clamped === zoom) return;

    if (clamped === 1) {
      zoom = 1;
      panX = 0;
      panY = 0;
      applyTransform();
      return;
    }

    const rect = stage.getBoundingClientRect();
    const centerX = rect.left + rect.width / 2;
    const centerY = rect.top + rect.height / 2;
    const anchorX = clientX ?? centerX;
    const anchorY = clientY ?? centerY;
    const ratio = clamped / zoom;

    panX = anchorX - centerX - (anchorX - centerX - panX) * ratio;
    panY = anchorY - centerY - (anchorY - centerY - panY) * ratio;
    zoom = clamped;
    applyTransform();
  }

  function stopPlayback() {
    streamGeneration++;
    clearRetry();
    video.pause();
    video.removeAttribute("src");
    video.load();
  }

  function scheduleReconnect(generation) {
    if (paused || destroyed || retryTimer !== null || generation !== streamGeneration) return;

    setStatus(`Connection lost · retrying in ${Math.ceil(retryDelay / 1000)}s`);
    retryTimer = setTimeout(() => {
      retryTimer = null;
      startStream();
    }, retryDelay);

    retryDelay = Math.min(retryDelay * 2, 15000);
  }

  function startStream() {
    if (paused || destroyed) return;

    clearRetry();
    const generation = ++streamGeneration;
    updateToolbar();
    setStatus("Connecting to FFmpeg…");

    const url = `/stream?fps=${selectedFPS}&scale=${selectedScale}&_=${Date.now()}`;
    video.src = url;
    video.load();

    video.play().catch(() => {
      if (generation !== streamGeneration || paused || destroyed) return;
      // Autoplay can be blocked by browser policy. The video is muted, but
      // keep a visible status and retry if the media pipeline itself failed.
      setStatus("Waiting for stream data…");
    });
  }

  function pauseStream() {
    paused = true;
    stopPlayback();
    pauseBtn.textContent = "Resume";
    setStatus("Paused");
    stageHint.textContent = "Stream paused";
    stageHint.classList.remove("hidden");
  }

  function resumeStream() {
    paused = false;
    resetBackoff();
    startStream();
  }

  pauseBtn.addEventListener("click", () => paused ? resumeStream() : pauseStream());

  fpsButtons.forEach((button) => {
    button.addEventListener("click", () => {
      const value = Number(button.dataset.fps);
      if (value === selectedFPS) return;
      selectedFPS = value;
      paused = false;
      resetBackoff();
      startStream();
    });
  });

  scaleButtons.forEach((button) => {
    button.addEventListener("click", () => {
      const value = Number(button.dataset.scale);
      if (value === selectedScale) return;
      selectedScale = value;
      paused = false;
      resetBackoff();
      startStream();
    });
  });

  video.addEventListener("loadedmetadata", () => {
    if (video.videoWidth && video.videoHeight) {
      resText.textContent = `${video.videoWidth} × ${video.videoHeight}`;
    }
  });

  video.addEventListener("playing", () => {
    if (paused || destroyed) return;
    resetBackoff();
    setStatus("Live", true);
  });

  video.addEventListener("waiting", () => {
    if (!paused && !destroyed) setStatus("Buffering…");
  });

  video.addEventListener("stalled", () => {
    if (!paused && !destroyed) setStatus("Stream stalled…");
  });

  video.addEventListener("error", () => {
    if (paused || destroyed) return;
    const generation = streamGeneration;
    scheduleReconnect(generation);
  });

  function onVisibilityChange() {
    if (!document.hidden && !paused && !destroyed) {
      // A backgrounded tab may have accumulated old buffered media.
      const end = video.buffered.length
        ? video.buffered.end(video.buffered.length - 1)
        : 0;
      if (end > 0 && end - video.currentTime > 2) {
        try { video.currentTime = Math.max(0, end - 0.2); } catch {}
      }
      if (video.error) scheduleReconnect(streamGeneration);
    }
  }
  document.addEventListener("visibilitychange", onVisibilityChange);

  function toggleFullscreen() {
    if (!document.fullscreenElement) {
      appRoot.requestFullscreen?.().catch(() => {});
    } else {
      document.exitFullscreen?.().catch(() => {});
    }
  }

  function syncFullscreenLabel() {
    fullscreenBtn.textContent = document.fullscreenElement ? "Exit fullscreen" : "Fullscreen";
  }
  fullscreenBtn.addEventListener("click", toggleFullscreen);
  document.addEventListener("fullscreenchange", syncFullscreenLabel);

  zoomInBtn.addEventListener("click", () => setZoom(zoom * 1.25));
  zoomOutBtn.addEventListener("click", () => setZoom(zoom / 1.25));
  zoomResetBtn.addEventListener("click", () => setZoom(1));

  stage.addEventListener("wheel", (event) => {
    event.preventDefault();
    setZoom(zoom * (event.deltaY < 0 ? 1.15 : 1 / 1.15), event.clientX, event.clientY);
  }, { passive: false });

  stage.addEventListener("pointerdown", (event) => {
    if (zoom <= 1 || (event.button !== 0 && event.button !== 1)) return;
    drag = { id: event.pointerId, x: event.clientX, y: event.clientY, panX, panY };
    stage.classList.add("panning");
    stage.setPointerCapture(event.pointerId);
  });

  stage.addEventListener("pointermove", (event) => {
    if (!drag || drag.id !== event.pointerId) return;
    panX = drag.panX + event.clientX - drag.x;
    panY = drag.panY + event.clientY - drag.y;
    applyTransform();
  });

  function endDrag(event) {
    if (!drag || (event && drag.id !== event.pointerId)) return;
    const pointerId = drag.id;
    drag = null;
    stage.classList.remove("panning");
    if (stage.hasPointerCapture(pointerId)) stage.releasePointerCapture(pointerId);
  }
  stage.addEventListener("pointerup", endDrag);
  stage.addEventListener("pointercancel", endDrag);
  stage.addEventListener("lostpointercapture", endDrag);
  stage.addEventListener("dblclick", () => setZoom(1));

  function onKeyDown(event) {
    const target = event.target;
    if (target && ["INPUT", "TEXTAREA", "SELECT"].includes(target.tagName)) return;

    if (event.code === "Space") {
      event.preventDefault();
      paused ? resumeStream() : pauseStream();
    } else if (event.key.toLowerCase() === "f") {
      toggleFullscreen();
    } else if (event.key === "+" || event.key === "=") {
      setZoom(zoom * 1.25);
    } else if (event.key === "-") {
      setZoom(zoom / 1.25);
    } else if (event.key === "0") {
      setZoom(1);
    }
  }
  document.addEventListener("keydown", onKeyDown);

  statsTimer = setInterval(() => {
    if (video.paused || !video.buffered.length) {
      playbackText.textContent = paused ? "Paused" : "—";
      return;
    }
    const end = video.buffered.end(video.buffered.length - 1);
    const behind = Math.max(0, end - video.currentTime);
    playbackText.textContent = `${behind.toFixed(1)}s buffered`;
    // Keep the player close to live without constantly seeking.
    if (!document.hidden && behind > 3) {
      try { video.currentTime = Math.max(0, end - 0.25); } catch {}
    }
  }, 1000);

  statusTimer = setInterval(async () => {
    try {
      const response = await fetch("/api/status", { cache: "no-store" });
      if (!response.ok) return;
      const status = await response.json();
      viewerText.textContent = String(status.viewers ?? 0);
      encoderText.textContent = status.encoder_ready ? "Ready" : "Starting";
    } catch {
      viewerText.textContent = "—";
      encoderText.textContent = "—";
    }
  }, 3000);

  window.addEventListener("beforeunload", destroy, { once: true });

  function destroy() {
    if (destroyed) return;
    destroyed = true;
    clearRetry();
    if (statsTimer !== null) clearInterval(statsTimer);
    if (statusTimer !== null) clearInterval(statusTimer);
    stopPlayback();
    document.removeEventListener("visibilitychange", onVisibilityChange);
    document.removeEventListener("fullscreenchange", syncFullscreenLabel);
    document.removeEventListener("keydown", onKeyDown);
  }

  updateToolbar();
  applyTransform();
  startStream();

  return { destroy };
}

createFMP4StreamPlayer();
