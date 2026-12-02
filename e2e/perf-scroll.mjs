// Frame-time measurement of the new list in headless Chromium against
// `klados serve --fake-cluster` (run through `mise run perf:scroll`).
//
// Measures the page's main-thread cost under a CPU throttle; Chromium's
// software compositor says nothing about WebKitGTK's paint cost. Per scenario:
// rAF intervals (fps, share over one and two frame budgets), long tasks,
// CDP main-thread durations, and the composited layer count at the end.
//
//   node e2e/perf-scroll.mjs --bin <headless klados> --width 1920 --height 1080 [--throttle 4] [--out file.json] [--only fling,sort]

import {spawn} from "node:child_process";
import {mkdirSync, mkdtempSync, rmSync, writeFileSync} from "node:fs";
import {createRequire} from "node:module";
import {tmpdir} from "node:os";
import {join} from "node:path";
import {parseArgs} from "node:util";

const require = createRequire(import.meta.url);
const {chromium} = require("playwright-core");

const {values: args} = parseArgs({
  options: {
    bin: {type: "string"},
    width: {type: "string", default: "1920"},
    height: {type: "string", default: "1080"},
    throttle: {type: "string", default: "4"},
    spec: {type: "string", default: "pods=100000,churn=1000"},
    out: {type: "string"},
    only: {type: "string"},
  },
});
if (!args.bin) {
  throw new Error("--bin is required");
}

const CTX = "FAKE-synthetic-cluster";
const W = Number(args.width);
const H = Number(args.height);
// A rAF interval above one (two) frame budgets, with jitter tolerance.
const OVER_16 = 17.5;
const OVER_33 = 34;

const root = mkdtempSync(join(process.env.TMPDIR || tmpdir(), "klados-perf-"));
const sandboxEnv = (home) => ({
  PATH: "/usr/bin:/bin",
  HOME: home,
  TMPDIR: join(home, "tmp"),
  XDG_CONFIG_HOME: join(home, ".config"),
  XDG_STATE_HOME: join(home, ".local/state"),
  XDG_DATA_HOME: join(home, ".local/share"),
  XDG_CACHE_HOME: join(home, ".cache"),
  XDG_RUNTIME_DIR: join(home, "run"),
  DBUS_SESSION_BUS_ADDRESS: `unix:path=${join(home, "no-session-bus")}`,
});
for (const d of ["srv/tmp", "srv/run", "browser/tmp", "browser/run", "state/config/klados"]) {
  mkdirSync(join(root, d), {recursive: true});
}
writeFileSync(join(root, "state/config/klados/config.json"), JSON.stringify({experimental: {newListEngine: true}}));

const server = spawn(args.bin, ["serve", "--fake-cluster", args.spec, "--fake-cluster-state", join(root, "state"), "--addr", "127.0.0.1:0"], {
  env: sandboxEnv(join(root, "srv")),
  stdio: ["ignore", "pipe", "pipe"],
});
const killServer = () => {
  try {
    server.kill("SIGKILL");
  } catch {
    // already gone
  }
};
process.on("exit", killServer);
let serverLog = "";
const addr = await new Promise((ok, fail) => {
  const on = (d) => {
    serverLog += d.toString().replace(/\x1b\[[0-9;]*m/g, "");
    const m = /server started addr=(\S+)/.exec(serverLog);
    if (m) {
      ok(m[1]);
    }
  };
  server.stdout.on("data", on);
  server.stderr.on("data", on);
  server.once("exit", () => fail(new Error(`server exited:\n${serverLog}`)));
  setTimeout(() => fail(new Error(`server not ready after 60s:\n${serverLog}`)), 60_000);
});

const browser = await chromium.launch({
  headless: true,
  executablePath: process.env.KLADOS_E2E_CHROMIUM || undefined,
  env: sandboxEnv(join(root, "browser")),
});
const result = {viewport: `${W}x${H}`, throttle: Number(args.throttle), spec: args.spec, scenarios: {}};

try {
  const context = await browser.newContext({viewport: {width: W, height: H}});
  await context.addInitScript(() => {
    const p = {frames: [], long: [], rec: false};
    window.__perf = p;
    let last = 0;
    const loop = (t) => {
      if (p.rec && last) {
        p.frames.push(t - last);
      }
      last = t;
      requestAnimationFrame(loop);
    };
    requestAnimationFrame(loop);
    new PerformanceObserver((l) => {
      if (p.rec) {
        for (const e of l.getEntries()) {
          p.long.push(e.duration);
        }
      }
    }).observe({type: "longtask", buffered: false});
  });
  const page = await context.newPage();
  page.on("pageerror", (e) => console.error(`[pageerror] ${e.message}`));
  const cdp = await context.newCDPSession(page);
  await cdp.send("Performance.enable", {timeDomain: "threadTicks"});

  await page.goto(`http://${addr}/#/`);
  await page.getByText(CTX, {exact: true}).first().click();
  await page.waitForSelector("text=Pods", {timeout: 30_000});
  await page.evaluate((h) => {
    location.hash = h;
  }, `/c/${CTX}/core.v1.pods`);
  const t0 = Date.now();
  await page.waitForFunction(() => document.querySelector("[data-total]")?.textContent?.trim() === "100,000 items", null, {timeout: 120_000});
  await page.waitForFunction(() => document.querySelectorAll("[role=grid] [data-row-index]").length > 0 && !document.querySelector("[role=grid] [data-skeleton]"), null, {timeout: 60_000});
  result.loadMs = Date.now() - t0;
  await page.waitForTimeout(2000);
  await cdp.send("Emulation.setCPUThrottlingRate", {rate: Number(args.throttle)});

  const metrics = async () => Object.fromEntries((await cdp.send("Performance.getMetrics")).metrics.map((m) => [m.name, m.value]));
  const only = args.only?.split(",");
  async function measure(name, fn) {
    if (only && !only.includes(name)) {
      return;
    }
    const m0 = await metrics();
    await page.evaluate(() => {
      Object.assign(window.__perf, {frames: [], long: [], rec: true});
    });
    const start = Date.now();
    const extra = await fn();
    const wall = Date.now() - start;
    const p = await page.evaluate(() => {
      window.__perf.rec = false;
      return {frames: window.__perf.frames, long: window.__perf.long};
    });
    const m1 = await metrics();
    const f = p.frames;
    const ms = (k) => Math.round((m1[k] - m0[k]) * 1000);
    const s = {
      fps: Number((f.length / (wall / 1000)).toFixed(1)),
      over16Pct: f.length ? Number(((100 * f.filter((x) => x > OVER_16).length) / f.length).toFixed(1)) : null,
      over33Pct: f.length ? Number(((100 * f.filter((x) => x > OVER_33).length) / f.length).toFixed(1)) : null,
      maxFrame: f.length ? Math.round(Math.max(...f)) : null,
      longTasks: p.long.length,
      longMax: Math.round(Math.max(0, ...p.long)),
      scriptMs: ms("ScriptDuration"),
      styleMs: ms("RecalcStyleDuration"),
      layoutMs: ms("LayoutDuration"),
      taskMs: ms("TaskDuration"),
      wallMs: wall,
      ...extra,
    };
    result.scenarios[name] = s;
    console.error(`${result.viewport} ${name} ${JSON.stringify(s)}`);
  }

  const grid = page.locator("[role=grid]").first();
  const box = await grid.boundingBox();
  const overGrid = () => page.mouse.move(box.x + box.width / 2, box.y + Math.min(box.height / 2, 400));
  await overGrid();

  // How long the browser takes to acknowledge a wheel event: a blocking
  // listener holds the ack until the main thread has run it.
  const acks = [];
  async function wheel(dy) {
    const t = performance.now();
    await page.mouse.wheel(0, dy);
    acks.push(performance.now() - t);
  }
  const ackStats = () => {
    const sorted = acks.splice(0).sort((x, y) => x - y);
    return {wheelAckMeanMs: Number((sorted.reduce((x, y) => x + y, 0) / sorted.length).toFixed(1)), wheelAckP95Ms: Math.round(sorted[Math.floor(0.95 * (sorted.length - 1))])};
  };

  await measure("fling", async () => {
    for (const dir of [1, -1]) {
      for (let i = 0; i < 25; i++) {
        await wheel(dir * box.height);
        await page.waitForTimeout(16);
      }
    }
    await page.waitForTimeout(500);
    return ackStats();
  });

  await measure("slow-scroll", async () => {
    for (let i = 0; i < 150; i++) {
      await wheel(40);
      await page.waitForTimeout(16);
    }
    await page.waitForTimeout(300);
    return ackStats();
  });

  await measure("idle-churn", () => page.waitForTimeout(3000));

  await measure("sort", async () => {
    const header = page.locator('[data-header-col="Name"]');
    for (let i = 0; i < 2; i++) {
      const before = await header.getAttribute("aria-sort");
      await header.locator("[role=button]").click();
      await page.waitForFunction(
        (b) => {
          const h = document.querySelector('[data-header-col="Name"]');
          return h?.getAttribute("aria-sort") !== b && !document.querySelector("[data-sort-pending]") && !document.querySelector("[role=grid] [data-skeleton]");
        },
        before,
        {timeout: 60_000},
      );
      await page.waitForTimeout(500);
    }
  });

  await measure("drawer", async () => {
    for (let i = 0; i < 3; i++) {
      await page.locator(`[role=grid] [data-row-index] [data-col="Name"]`).nth(2 + i).click();
      await page.waitForSelector('[role=dialog][aria-label^="Resource detail"]', {timeout: 10_000});
      await page.waitForTimeout(800);
      await page.keyboard.press("Escape");
      await page.waitForSelector('[role=dialog][aria-label^="Resource detail"]', {state: "detached", timeout: 10_000});
      await page.waitForTimeout(400);
    }
  });

  await measure("sidebar-resize", async () => {
    const sep = await page.locator("aside [role=separator]").boundingBox();
    const x0 = sep.x + sep.width / 2;
    const y = sep.y + sep.height / 2;
    const width0 = await page.evaluate(() => document.querySelector("aside").getBoundingClientRect().width);
    // How far the drawn width trails the pointer, sampled after every move.
    const lags = [];
    await page.mouse.move(x0, y);
    await page.mouse.down();
    for (const [from, to] of [[0, 150], [150, 0]]) {
      for (let i = 1; i <= 30; i++) {
        const dx = from + ((to - from) * i) / 30;
        await page.mouse.move(x0 + dx, y);
        await page.waitForTimeout(16);
        const w = await page.evaluate(() => document.querySelector("aside").getBoundingClientRect().width);
        lags.push(Math.abs(w - (width0 + dx)));
      }
    }
    await page.mouse.up();
    await page.waitForTimeout(300);
    return {meanLagPx: Number((lags.reduce((a, b) => a + b, 0) / lags.length).toFixed(1))};
  });

  await measure("sidebar-toggle", async () => {
    for (let i = 0; i < 2; i++) {
      await page.getByLabel("Collapse sidebar").click();
      await page.waitForTimeout(400);
      await page.getByLabel("Expand sidebar").click();
      await page.waitForTimeout(400);
    }
  });

  await overGrid();
  // Compositing layers of the list page as Chromium builds them, wide and
  // then narrow enough for the columns to scroll horizontally.
  async function layers() {
    await cdp.send("LayerTree.enable");
    const n = await new Promise((ok) => {
      const t = setTimeout(() => ok(-1), 5000);
      cdp.once("LayerTree.layerTreeDidChange", (e) => {
        clearTimeout(t);
        ok(e.layers?.length ?? -1);
      });
      page.mouse.wheel(0, 40);
    });
    await cdp.send("LayerTree.disable");
    return n;
  }
  result.layers = await layers();
  await page.setViewportSize({width: 700, height: H});
  await page.waitForTimeout(500);
  await page.evaluate(() => {
    const g = document.querySelector("[role=grid]");
    g.scrollLeft = 200;
  });
  await page.waitForTimeout(300);
  result.layersNarrow = await layers();
  result.horizontalOverflow = await page.evaluate(() => {
    const g = document.querySelector("[role=grid]");
    return g.scrollWidth > g.clientWidth;
  });
  result.rowsInDom = await page.evaluate(() => document.querySelectorAll("[role=grid] [role=row]").length);
  result.domNodes = await page.evaluate(() => document.getElementsByTagName("*").length);
} finally {
  await browser.close();
  killServer();
  rmSync(root, {recursive: true, force: true});
}

const out = JSON.stringify(result, null, 1);
if (args.out) {
  writeFileSync(args.out, out);
}
console.log(out);
