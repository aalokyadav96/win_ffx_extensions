(() => {
  const DEFAULT_LENS_SIZE = 240;
  const MIN_LENS_SIZE = 120;
  const MAX_LENS_SIZE = 500;
  const SIZE_STEP = 30;

  const DEFAULT_ZOOM = 2.0;
  const MIN_ZOOM = 1.25;
  const MAX_ZOOM = 5.0;
  const ZOOM_STEP = 0.25;

  let lensSize = DEFAULT_LENS_SIZE;
  let zoom = DEFAULT_ZOOM;

  let isEnabled = false;
  let lens = null;
  let mirrorContainer = null;
  let hudBadge = null;
  let hudTimeout = null;
  let clonedRoot = null;
  let observer = null;
  let rafId = null;

  let lastClientX = window.innerWidth / 2;
  let lastClientY = window.innerHeight / 2;

  function clamp(val, min, max) {
    return Math.min(max, Math.max(min, val));
  }

  function applyLensGeometry() {
    if (!lens) return;
    lens.style.width = `${lensSize}px`;
    lens.style.height = `${lensSize}px`;
    updatePanAndScale();
  }

  function updatePanAndScale() {
    if (!mirrorContainer) return;
    mirrorContainer.style.width = `${document.documentElement.scrollWidth}px`;
    mirrorContainer.style.height = `${document.documentElement.scrollHeight}px`;

    const pageX = lastClientX + window.scrollX;
    const pageY = lastClientY + window.scrollY;

    const offsetX = -(pageX * zoom - lensSize / 2);
    const offsetY = -(pageY * zoom - lensSize / 2);

    mirrorContainer.style.transform = `translate(${offsetX}px, ${offsetY}px) scale(${zoom})`;
  }

  function showHud() {
    if (!hudBadge) return;
    hudBadge.textContent = `${zoom.toFixed(2).replace(/\.?0+$/, "")}x · ${lensSize}px`;
    hudBadge.style.opacity = "1";
    clearTimeout(hudTimeout);
    hudTimeout = setTimeout(() => {
      if (hudBadge) hudBadge.style.opacity = "0";
    }, 900);
  }

  function buildLens() {
    lens = document.createElement("div");
    lens.id = "__realtime-magnifier-lens__";
    Object.assign(lens.style, {
      position: "fixed",
      width: `${lensSize}px`,
      height: `${lensSize}px`,
      left: `${lastClientX}px`,
      top: `${lastClientY}px`,
      borderRadius: "50%",
      border: "3px solid #3b82f6",
      boxShadow: "0 10px 28px rgba(0,0,0,0.4)",
      overflow: "hidden",
      pointerEvents: "none",
      zIndex: "2147483647",
      backgroundColor: getComputedStyle(document.body).backgroundColor || "#fff",
      transform: "translate(-50%, -50%)",
      display: "none"
    });

    mirrorContainer = document.createElement("div");
    Object.assign(mirrorContainer.style, {
      position: "absolute",
      top: "0",
      left: "0",
      width: `${document.documentElement.scrollWidth}px`,
      height: `${document.documentElement.scrollHeight}px`,
      transformOrigin: "0 0",
      transform: `scale(${zoom})`,
      pointerEvents: "none"
    });

    hudBadge = document.createElement("div");
    Object.assign(hudBadge.style, {
      position: "absolute",
      bottom: "10px",
      left: "50%",
      transform: "translateX(-50%)",
      padding: "2px 8px",
      borderRadius: "999px",
      background: "rgba(15, 23, 42, 0.82)",
      color: "#f8fafc",
      fontSize: "11px",
      fontFamily: "system-ui, -apple-system, sans-serif",
      letterSpacing: "0.02em",
      opacity: "0",
      transition: "opacity 150ms ease",
      pointerEvents: "none",
      zIndex: "2"
    });

    lens.appendChild(mirrorContainer);
    lens.appendChild(hudBadge);
    document.documentElement.appendChild(lens);
  }

  function syncClone() {
    if (!isEnabled || !mirrorContainer) return;

    const clone = document.documentElement.cloneNode(true);
    const nestedLens = clone.querySelector("#__realtime-magnifier-lens__");
    if (nestedLens) nestedLens.remove();

    clone.querySelectorAll("script").forEach((s) => s.remove());

    mirrorContainer.innerHTML = "";
    mirrorContainer.appendChild(clone);
    clonedRoot = clone;
    updatePanAndScale();
  }

  function syncLiveMedia() {
    if (!isEnabled || !clonedRoot) return;

    const origVideos = document.querySelectorAll("video");
    const cloneVideos = clonedRoot.querySelectorAll("video");

    origVideos.forEach((vid, i) => {
      const target = cloneVideos[i];
      if (!target || vid.readyState < 2) return;

      let canvas = target._mirrorCanvas;
      if (!canvas) {
        canvas = document.createElement("canvas");
        canvas.style.cssText = target.style.cssText;
        canvas.className = target.className;
        target.replaceWith(canvas);
        target._mirrorCanvas = canvas;
      }
      canvas.width = vid.videoWidth || vid.clientWidth;
      canvas.height = vid.videoHeight || vid.clientHeight;
      const ctx = canvas.getContext("2d");
      ctx.drawImage(vid, 0, 0, canvas.width, canvas.height);
    });

    rafId = requestAnimationFrame(syncLiveMedia);
  }

  function enableMagnifier() {
    if (!lens) buildLens();
    applyLensGeometry();
    syncClone();

    observer = new MutationObserver((mutations) => {
      const isInternal = mutations.every((m) => lens.contains(m.target));
      if (!isInternal) syncClone();
    });

    observer.observe(document.documentElement, {
      childList: true,
      subtree: true,
      attributes: true,
      characterData: true
    });

    rafId = requestAnimationFrame(syncLiveMedia);
  }

  function disableMagnifier() {
    if (lens) lens.style.display = "none";
    if (observer) {
      observer.disconnect();
      observer = null;
    }
    if (rafId) {
      cancelAnimationFrame(rafId);
      rafId = null;
    }
  }

  document.addEventListener("mousemove", (e) => {
    lastClientX = e.clientX;
    lastClientY = e.clientY;
    if (!isEnabled || !lens) return;

    lens.style.display = "block";
    lens.style.left = `${lastClientX}px`;
    lens.style.top = `${lastClientY}px`;
    updatePanAndScale();
  });

  // Scroll wheel adjustment: Alt/Ctrl = zoom level, Shift = lens diameter
  window.addEventListener(
    "wheel",
    (e) => {
      if (!isEnabled || !lens) return;

      const direction = e.deltaY < 0 ? 1 : -1;

      if (e.altKey || e.ctrlKey) {
        e.preventDefault();
        zoom = clamp(Number((zoom + direction * ZOOM_STEP).toFixed(2)), MIN_ZOOM, MAX_ZOOM);
        updatePanAndScale();
        showHud();
      } else if (e.shiftKey) {
        e.preventDefault();
        lensSize = clamp(lensSize + direction * SIZE_STEP, MIN_LENS_SIZE, MAX_LENS_SIZE);
        applyLensGeometry();
        showHud();
      }
    },
    { passive: false }
  );

  window.addEventListener("scroll", updatePanAndScale, { passive: true });
  window.addEventListener("resize", updatePanAndScale, { passive: true });

  browser.runtime.onMessage.addListener((msg) => {
    if (msg.type === "TOGGLE") {
      isEnabled = msg.active;
      if (isEnabled) {
        enableMagnifier();
      } else {
        disableMagnifier();
      }
    }
  });
})();