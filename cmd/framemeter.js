// Diagnostic frame meter (KLADOS_FRAME_METER=1, or paste into a devtools console).
// Shows fps, p95 and worst frame time over the last second, plus a scripted
// scroll test of the resource list whose result is comparable across runs.
(() => {
  if (window.__kladosFrameMeter) {
    return;
  }
  window.__kladosFrameMeter = true;
  const box = document.createElement("div");
  box.style.cssText = "position:fixed;right:8px;bottom:8px;z-index:2147483647;font:12px/1.4 monospace;" +
    "background:rgba(0,0,0,.8);color:#fff;padding:6px 8px;border-radius:4px;white-space:pre;pointer-events:auto";
  const text = document.createElement("div");
  const btn = document.createElement("button");
  btn.textContent = "scroll test";
  btn.style.cssText = "margin-top:4px;font:inherit;color:#000;background:#ddd;border:0;border-radius:3px;padding:1px 6px;cursor:pointer";
  box.append(text, btn);
  const mount = () => document.body ? document.body.append(box) : requestAnimationFrame(mount);
  mount();

  const stats = (f) => {
    if (f.length === 0) {
      return {fps: 0, p95: 0, max: 0, slow: 0};
    }
    const s = [...f].sort((a, b) => a - b);
    const sum = f.reduce((a, b) => a + b, 0);
    return {fps: f.length / (sum / 1000), p95: s[Math.floor(0.95 * (s.length - 1))], max: s[s.length - 1], slow: f.filter((x) => x > 25).length};
  };
  let last = 0;
  let window1s = [];
  let lastTest = "";
  let recording = null;
  const loop = (t) => {
    if (last) {
      const d = t - last;
      window1s.push(d);
      if (recording) {
        recording.push(d);
      }
    }
    last = t;
    let sum = window1s.reduce((a, b) => a + b, 0);
    while (sum > 1000 && window1s.length > 1) {
      sum -= window1s.shift();
    }
    const s = stats(window1s);
    text.textContent = `fps ${s.fps.toFixed(0)}  p95 ${s.p95.toFixed(1)}ms  max ${s.max.toFixed(0)}ms  >25ms ${s.slow}` + (lastTest ? `\n${lastTest}` : "");
    requestAnimationFrame(loop);
  };
  requestAnimationFrame(loop);

  // Scrolls the list down 120 px per frame for 2 s and back up, then reports the frame times.
  btn.onclick = () => {
    const el = document.querySelector("[role=grid]") ||
      [...document.querySelectorAll("div")].find((d) => d.scrollHeight > d.clientHeight + 500 && getComputedStyle(d).overflowY === "auto");
    if (!el) {
      lastTest = "scroll test: no scrollable list on this page";
      return;
    }
    recording = [];
    const start = performance.now();
    const step = (t) => {
      const e = t - start;
      if (e < 4000) {
        el.scrollTop += e < 2000 ? 120 : -120;
        requestAnimationFrame(step);
        return;
      }
      const s = stats(recording);
      recording = null;
      lastTest = `scroll test: fps ${s.fps.toFixed(0)}  p95 ${s.p95.toFixed(1)}ms  max ${s.max.toFixed(0)}ms  >25ms ${s.slow}  (${innerWidth}x${innerHeight}@${devicePixelRatio})`;
      console.log("[klados frame meter]", lastTest);
    };
    requestAnimationFrame(step);
  };
})();
