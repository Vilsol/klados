// Real-browser end-to-end checks against `klados serve --fake-cluster`.
// Run through `mise run e2e:browser`, which builds the binaries, passes them
// in and sandboxes the run (see the task in mise.toml).
//
// Usage: node e2e/browser.mjs --bin <headless klados> --wasm <guest.wasm> --annotator <built node-annotator example>
//   [--group big|config|plugins|slow|drawer|panels|plans|yaml|list|helm|identity|held|outage|broken] [--only <check name regexp>] [--keep] [--artifacts <dir>]
// --artifacts saves a screenshot of the page for every failed check.

import {execFileSync, spawn} from "node:child_process";
import http from "node:http";
import net from "node:net";
import {cpSync, existsSync, mkdirSync, mkdtempSync, readdirSync, readFileSync, renameSync, rmSync, writeFileSync} from "node:fs";
import {createRequire} from "node:module";
import {tmpdir} from "node:os";
import {dirname, join, resolve} from "node:path";
import {fileURLToPath} from "node:url";
import {gzipSync} from "node:zlib";
import {isDeepStrictEqual, parseArgs} from "node:util";

const require = createRequire(import.meta.url);
const {chromium} = require("playwright-core");

const repo = resolve(dirname(fileURLToPath(import.meta.url)), "..");
const {values: args} = parseArgs({
  options: {bin: {type: "string"}, wasm: {type: "string"}, annotator: {type: "string"}, group: {type: "string"}, only: {type: "string"}, keep: {type: "boolean"}, artifacts: {type: "string"}},
});
if (!args.bin || !args.wasm || !args.annotator) {
  throw new Error("--bin, --wasm and --annotator are required");
}

// The fake cluster's context name. Routes, RPCs and topics address a
// context by its id, which each server's ListContexts gives (server.ctx).
const CTX = "FAKE-synthetic-cluster";
// With twin_kubeconfig=true a second kubeconfig defines CTX again and this.
const SECOND = "FAKE-second-cluster";
// The context name the held group's state from before context ids keeps
// settings under.
const HELD = "held-ctx";
const PODS = "core.v1.pods";
// Declared up here: the checks run from top-level code above their functions.
const SLOW_CHECKS = [
  "a slow load shows its first rows early and a click on one during the load opens it",
  "rows already shown do not move while a slow load runs",
  "the requested sort is applied once at the end, with the hovered row staying put",
  "a slow load of a non-empty kind never says empty or unsupported",
];
const SECRETS = "core.v1.secrets";
const CONFIGMAPS = "core.v1.configmaps";
// The list page root, the readiness hook of a list.
const ENGINE = '[data-list-engine="realtime"]';
// helm_payload_kb=50 in the plans group.
const HELM_PAYLOAD = 50 << 10;
// The plans group's metadata-first servers: a metadata sweep of about 200 KB
// (rows live after about 6 s), then a full one of about 670 KB (details
// complete about 15 s later).
const PLAN_SPEC = "pods=1500,churn=0,ttfb_ms=2000,bytes_per_s=50000";
const root = mkdtempSync(join(tmpdir(), "klados-e2e-"));
const started = new Set();
const results = [];
let serial = 0;

function killAll() {
  for (const p of started) {
    try {
      p.kill("SIGKILL");
    } catch {
      // already gone
    }
  }
}
process.on("exit", killAll);
for (const sig of ["SIGINT", "SIGTERM"]) {
  process.on(sig, () => process.exit(130));
}

function sandboxEnv(home) {
  return {
    PATH: "/usr/bin:/bin",
    HOME: home,
    TMPDIR: join(home, "tmp"),
    XDG_CONFIG_HOME: join(home, ".config"),
    XDG_STATE_HOME: join(home, ".local/state"),
    XDG_DATA_HOME: join(home, ".local/share"),
    XDG_CACHE_HOME: join(home, ".cache"),
    XDG_RUNTIME_DIR: join(home, "run"),
    DBUS_SESSION_BUS_ADDRESS: `unix:path=${join(home, "no-session-bus")}`,
  };
}

/** Starts `klados serve --fake-cluster spec` in its own sandbox HOME; env adds variables (KLADOS_LOG_LEVEL). */
async function startServer({spec, state, port = 0, env = {}}) {
  if (!spec) {
    throw new Error("a fake cluster spec is required");
  }
  const home = join(root, `home-${++serial}`);
  for (const d of ["tmp", "run"]) {
    mkdirSync(join(home, d), {recursive: true});
  }
  const argv = ["serve", "--fake-cluster", spec, "--addr", `127.0.0.1:${port}`];
  if (state) {
    argv.push("--fake-cluster-state", state);
  }
  const proc = spawn(args.bin, argv, {env: {...sandboxEnv(home), ...env}, stdio: ["ignore", "pipe", "pipe"]});
  started.add(proc);
  let log = "";
  const exited = new Promise((r) => proc.once("exit", r));
  const ready = new Promise((ok, fail) => {
    const on = (d) => {
      log += d.toString().replace(/\x1b\[[0-9;]*m/g, "");
      const addr = /server started addr=(\S+)/.exec(log)?.[1];
      const api = /FAKE CLUSTER.* api=(\S+)/.exec(log)?.[1];
      const twinApi = /FAKE CLUSTER.* twin_api=(http\S+)/.exec(log)?.[1];
      if (addr && api) {
        ok({addr, api, twinApi});
      } else if (addr) {
        fail(new Error("server started without the fake cluster"));
      }
    };
    proc.stdout.on("data", on);
    proc.stderr.on("data", on);
    exited.then(() => fail(new Error(`server exited early:\n${log}`)));
    setTimeout(() => fail(new Error(`server not ready after 60s:\n${log}`)), 60_000).unref();
  });
  const {addr, api, twinApi} = await ready;
  const contexts = await listContexts(addr);
  const named = contexts.filter((c) => c.name === CTX);
  lastServer = {log: () => log};
  return {
    addr,
    api,
    /** The twin kubeconfig's API server (twin_kubeconfig=true). */
    twinApi,
    contexts,
    /** The id of the fake cluster's context while one context has its name. */
    ctx: named.length === 1 ? named[0].id : undefined,
    /** Everything the server logged so far, without colours. */
    log: () => log,
    async stop() {
      proc.kill("SIGTERM");
      const t = setTimeout(() => proc.kill("SIGKILL"), 10_000);
      await exited;
      clearTimeout(t);
      started.delete(proc);
    },
  };
}

/** The contexts the server lists (ClusterService.ListContexts over Connect's JSON protocol). */
async function listContexts(addr) {
  const res = await fetch(`http://${addr}/klados.v1.ClusterService/ListContexts`, {
    method: "POST",
    headers: {"Content-Type": "application/json"},
    body: "{}",
  });
  if (!res.ok) {
    throw new Error(`ListContexts: ${res.status} ${await res.text()}`);
  }
  const {resultJson} = await res.json();
  return JSON.parse(Buffer.from(resultJson ?? "", "base64").toString() || "[]");
}

async function source(server, op, index, gvr = PODS) {
  const res = await fetch(`${server.api}/klados-fake/${op}?gvr=${gvr}&index=${index}`, {method: "POST"});
  if (res.status !== 204) {
    throw new Error(`${op} ${gvr}#${index}: ${res.status} ${await res.text()}`);
  }
}

/** What the container of a fake pod writes from now on, or that its log begins anew. */
async function podLog(server, op, pod, lines = "", container = "app") {
  const res = await fetch(`${server.api}/klados-fake/log/${op}?namespace=ns-000&pod=${pod}&container=${container}`, {method: "POST", body: lines});
  assert(res.status === 204, `log ${op} ${pod}: ${res.status} ${await res.text()}`);
}

async function apiStatus(server, name, index) {
  const ns = `ns-${String(index % 40).padStart(3, "0")}`;
  return (await fetch(`${server.api}/api/v1/namespaces/${ns}/pods/${name}`)).status;
}

const podName = (i) => `pod-${String(i).padStart(7, "0")}`;

async function check(name, fn) {
  if (args.only && !new RegExp(args.only).test(name)) {
    return;
  }
  const t0 = Date.now();
  try {
    await fn();
    results.push({name, ok: true, ms: Date.now() - t0});
    console.log(`PASS ${name} (${((Date.now() - t0) / 1000).toFixed(1)}s)`);
  } catch (e) {
    results.push({name, ok: false, ms: Date.now() - t0, error: e});
    console.log(`FAIL ${name} (${((Date.now() - t0) / 1000).toFixed(1)}s)\n     ${String(e?.message ?? e).split("\n").slice(0, 12).join("\n     ")}`);
    const said = lastServer?.log().split("\n").filter((l) => / (WARN|ERR|WRN|ERROR) |cluster status/.test(l)).slice(-12) ?? [];
    if (said.length > 0) {
      console.log(`     the server said:\n       ${said.map((l) => l.slice(0, 300)).join("\n       ")}`);
    }
    if (args.artifacts && currentPage) {
      mkdirSync(args.artifacts, {recursive: true});
      const base = join(args.artifacts, name.replace(/[^a-z0-9]+/gi, "-"));
      await currentPage.screenshot({path: `${base}.png`}).catch(() => undefined);
      console.log(`     screenshot: ${base}.png`);
    }
  }
}

/** A check that cannot run in this build, reported as SKIP with the reason. */
function skip(name, reason) {
  if (args.only && !new RegExp(args.only).test(name)) {
    return;
  }
  results.push({name, ok: true, skipped: reason, ms: 0});
  console.log(`SKIP ${name}\n     ${reason}`);
}

let currentPage;
/** The server started last, for what a failed check tells. */
let lastServer;

function assert(cond, msg) {
  if (!cond) {
    throw new Error(msg);
  }
}

/** Polls fn until it returns a truthy value; the last value goes into the error. */
async function until(label, fn, timeout = 20_000) {
  const end = Date.now() + timeout;
  let last;
  for (;;) {
    try {
      last = await fn();
      if (last) {
        return last;
      }
    } catch (e) {
      last = e;
    }
    if (Date.now() > end) {
      throw new Error(`timed out waiting for ${label}; last: ${last instanceof Error ? last.message : JSON.stringify(last)}`);
    }
    await new Promise((r) => setTimeout(r, 100));
  }
}

// ---------------------------------------------------------------------------
// Page helpers

/**
 * A TCP proxy to addr (or to what the function addr returns) whose connections can be cut, as a network outage
 * would, or muted: new connections then get the server's first reply (a
 * WebSocket upgrade goes through) and nothing after it, like a stuck
 * middlebox. Or silenced: it keeps every connection, accepts new ones, and
 * passes nothing on, like a host that dropped off the network.
 */
async function cuttableProxy(addr) {
  let mode = "up";
  const open = new Set();
  const proxy = net.createServer((client) => {
    if (mode === "down") {
      client.destroy();
      return;
    }
    if (mode === "silent") {
      open.add([client, client]);
      client.on("error", () => undefined).resume();
      return;
    }
    const [host, port] = (typeof addr === "function" ? addr() : addr).split(":");
    const upstream = net.connect(Number(port), host);
    const pair = [client, upstream];
    open.add(pair);
    const end = () => {
      client.destroy();
      upstream.destroy();
      open.delete(pair);
    };
    client.on("error", end).on("close", end);
    upstream.on("error", end).on("close", end);
    client.on("data", (chunk) => mode !== "silent" && upstream.write(chunk));
    if (mode === "muted") {
      upstream.once("data", (chunk) => client.write(chunk));
    } else {
      upstream.on("data", (chunk) => mode !== "silent" && client.write(chunk));
    }
  });
  await new Promise((r) => proxy.listen(0, "127.0.0.1", r));
  const drop = () => {
    for (const [a, b] of open) {
      a.destroy();
      b.destroy();
    }
  };
  return {
    addr: `127.0.0.1:${proxy.address().port}`,
    /** Drops every connection and refuses new ones. */
    cut() {
      mode = "down";
      drop();
    },
    /** Drops every connection and mutes the new ones. */
    mute() {
      mode = "muted";
      drop();
    },
    /** Keeps every connection without passing a byte on. */
    silence() {
      mode = "silent";
    },
    restore() {
      if (mode === "silent") {
        drop();
      }
      mode = "up";
    },
    close() {
      mode = "down";
      drop();
      return new Promise((r) => proxy.close(r));
    },
  };
}

// The context id each page works in.
const pageContext = new WeakMap();

/** Opens the cluster list and clicks the context (by default the fake cluster's) into its overview. */
async function newPage(browser, server, {addr, ctx = server.ctx, before = async () => {}, first = async () => {}} = {}) {
  if (!ctx) {
    throw new Error("no context id to open: pass one when several contexts share the name");
  }
  const context = await browser.newContext({viewport: {width: 1600, height: 1000}, acceptDownloads: true});
  await before(context);
  const page = await context.newPage();
  currentPage = page;
  pageContext.set(page, ctx);
  page.on("pageerror", (e) => console.log(`     [pageerror] ${e.message}`));
  await page.goto(`http://${addr ?? server.addr}/#/`);
  await first(page);
  await page.locator(`[data-context-id="${ctx}"]`).click();
  await until("cluster connected", () => page.evaluate((id) => location.hash === `#/c/${id}`, ctx));
  await page.waitForSelector("text=Pods", {timeout: 30_000});
  return page;
}

async function openPods(page) {
  await openList(page, PODS);
}

const totalText = (page) => page.locator("[data-total]").textContent();

async function waitTotal(page, n, timeout = 60_000) {
  const want = `${n.toLocaleString("en-US")} ${n === 1 ? "item" : "items"}`;
  await until(
    `total ${want}`,
    async () => {
      const has = (await totalText(page))?.trim();
      if (has !== want) {
        throw new Error(`${has}, ${await page.evaluate(() => document.querySelector("[data-phase]")?.dataset.phase)}`);
      }
      return true;
    },
    timeout,
  );
}

/** Rows rendered in the window: index, name and whether skeletons remain. */
async function windowRows(page) {
  return page.evaluate(() => {
    const rows = [...document.querySelectorAll("[role=grid] [data-row-index]")].map((r) => ({
      index: Number(r.getAttribute("data-row-index")),
      name: r.querySelector('[data-col="Name"]')?.textContent?.trim() ?? "",
    }));
    rows.sort((a, b) => a.index - b.index);
    return {rows, skeletons: document.querySelectorAll("[role=grid] [data-skeleton]").length};
  });
}

async function scrollTo(page, fraction) {
  await page.evaluate((f) => {
    const el = document.querySelector("[role=grid]");
    el.scrollTop = f * (el.scrollHeight - el.clientHeight);
    el.dispatchEvent(new Event("scroll"));
  }, fraction);
}

/** Waits until the window shows real rows only and, given nameAt, every row's name follows from its index. */
async function expectRows(page, nameAt, label) {
  return until(label, async () => {
    const w = await windowRows(page);
    if (w.skeletons > 0 || w.rows.length === 0) {
      return false;
    }
    const bad = nameAt && w.rows.find((r) => r.name !== nameAt(r.index));
    if (bad) {
      throw new Error(`row ${bad.index} is ${bad.name}, expected ${nameAt(bad.index)}`);
    }
    return w;
  });
}

async function sortBy(page, column, descending) {
  const header = page.locator(`[data-header-col="${column}"]`);
  for (let i = 0; i < 3; i++) {
    const s = await header.getAttribute("aria-sort");
    if (s === (descending ? "descending" : "ascending")) {
      return;
    }
    await header.locator("[role=button]").click();
    await until(`sort ${column} changed`, async () => (await header.getAttribute("aria-sort")) !== s, 5000);
  }
  throw new Error(`could not sort ${column} ${descending ? "descending" : "ascending"}`);
}

async function filter(page, text) {
  const input = page.getByPlaceholder("Filter resources...", {exact: false});
  if (await input.count() === 0) {
    await page.locator("[title='Clear filter']").click();
  }
  const box = page.getByPlaceholder("Filter resources...", {exact: false});
  await box.fill(text);
}

async function clearFilter(page) {
  const clear = page.locator("[title='Clear filter']");
  if (await clear.count()) {
    await clear.click();
  }
}

/**
 * An unfiltered list sorted by name, scrolled to the top, with no dialog or
 * drawer open and the pointer off the list (a row under the pointer stays
 * put while rows are added above it, also at the top).
 */
async function byName(page) {
  await page.keyboard.press("Escape");
  await page.mouse.move(1, 1);
  await clearFilter(page);
  await sortBy(page, "Name", false);
  await scrollTo(page, 0);
  await expectRows(page, podName, "top rows by name");
}

async function rowByName(page, name) {
  const w = await windowRows(page);
  const row = w.rows.find((r) => r.name === name);
  assert(row, `${name} is not in the window: ${w.rows.map((r) => r.name).slice(0, 5)}…`);
  return page.locator(`[role=grid] [data-row-index="${row.index}"] [data-col="Name"]`);
}

// ---------------------------------------------------------------------------
// Plugin fixtures

async function compileCell(dir) {
  const svelte = createRequire(join(repo, "frontend", "package.json"))("svelte/compiler");
  const src = `<script>let {value} = $props();</script><span data-plugin-value>{value ?? ""}</span>`;
  const out = svelte.compile(src, {generate: "client", runes: true, discloseVersion: false, filename: "Cell.svelte"});
  writeFileSync(join(dir, "cell.js"), out.js.code);
}

async function installPlugin(state, name, {permissions, label, commands}) {
  const dir = join(state, "data", "klados", "plugins", name);
  mkdirSync(dir, {recursive: true});
  writeFileSync(join(dir, "plugin.wasm"), readFileSync(args.wasm));
  await compileCell(dir);
  const key = name.replace(/-([a-z])/g, (_, c) => c.toUpperCase());
  writeFileSync(join(dir, "manifest.json"), JSON.stringify({
    schemaVersion: 1,
    name,
    version: "0.1.0",
    displayName: label,
    minHostVersion: "0.0.0",
    permissions: {...permissions, wasi: {env: true}},
    extensions: {
      enrichers: {gvrs: [PODS], wasm: "plugin.wasm"},
      listColumns: [{id: "out", label, gvr: PODS, component: "cell.js", expr: `plugins.${key}.name`}],
      ...(commands ? {commands} : {}),
    },
  }, null, 2));
}

function writeConfig(state, cfg) {
  const dir = join(state, "config", "klados");
  mkdirSync(dir, {recursive: true});
  writeFileSync(join(dir, "config.json"), JSON.stringify(cfg));
}

// ---------------------------------------------------------------------------

const t0 = Date.now();
for (const d of ["tmp", "run"]) {
  mkdirSync(join(root, "browser", d), {recursive: true});
}
const browser = await chromium.launch({
  headless: true,
  executablePath: process.env.KLADOS_E2E_CHROMIUM || undefined,
  env: sandboxEnv(join(root, "browser")),
});

try {
  for (const [name, run] of [["big", bigClusterChecks], ["config", configChecks], ["plugins", pluginChecks], ["slow", slowChecks], ["drawer", drawerChecks], ["drawer", rightsChecks], ["panels", panelChecks], ["plans", planChecks], ["yaml", yamlChecks], ["list", listChecks], ["helm", helmChecks], ["helm", releaseChecks], ["identity", identityChecks], ["held", heldChecks], ["outage", outageChecks], ["broken", brokenChecks]]) {
    if (!args.group || args.group === name) {
      await run(browser);
    }
  }
} finally {
  await browser.close();
  killAll();
  if (!args.keep) {
    rmSync(root, {recursive: true, force: true});
  }
}

const failed = results.filter((r) => !r.ok);
const skipped = results.filter((r) => r.skipped).length;
console.log(`\n${results.length - failed.length - skipped}/${results.length} passed${skipped ? `, ${skipped} skipped` : ""} in ${((Date.now() - t0) / 1000).toFixed(0)}s`);
process.exitCode = failed.length > 0 ? 1 : 0;

// ---------------------------------------------------------------------------

async function bigClusterChecks(browser) {
  const server = await startServer({spec: "pods=100000,churn=0"});
  const proxy = await cuttableProxy(server.addr);
  const page = await newPage(browser, server, {addr: proxy.addr});
  try {
    await openPods(page);

    await check("pod list renders 100,000 pods", async () => {
      await page.waitForSelector(ENGINE);
      await waitTotal(page, 100_000);
      await expectRows(page, null, "first rows");
    });

    await check("scrolling by name to the middle and the end shows real rows", async () => {
      // While the list still loads, rows are in load order and the end of the load applies the sort.
      await until("live", async () => (await phase(page)) === "live", 60_000);
      await sortBy(page, "Name", false);
      await expectRows(page, podName, "top rows by name");
      // The rows shown before a scroll also pass expectRows, so wait for the window to move.
      await scrollTo(page, 0.5);
      await until("middle rows", async () => {
        const mid = await expectRows(page, podName, "middle rows");
        if (Math.abs(mid.rows[0].index - 50_000) >= 200) {
          throw new Error(`middle window starts at ${mid.rows[0].index}`);
        }
        return true;
      });
      await scrollTo(page, 1);
      await until("last rows", async () => {
        const end = await expectRows(page, podName, "last rows");
        if (end.rows.at(-1).name !== podName(99_999)) {
          throw new Error(`last row is ${end.rows.at(-1).name}`);
        }
        return true;
      });
      await scrollTo(page, 0);
      await until("back to top", async () => {
        const top = await expectRows(page, podName, "back to top");
        if (top.rows[0].index !== 0) {
          throw new Error(`top window starts at ${top.rows[0].index}`);
        }
        return true;
      });
    });

    await check("sorting by name descending and by restarts reorders the rows", async () => {
      await sortBy(page, "Name", true);
      await expectRows(page, (i) => podName(99_999 - i), "name descending");
      await source(server, "update", 777);
      await source(server, "update", 777);
      await source(server, "update", 4242);
      await sortBy(page, "Restarts", true);
      await until("restarts descending", async () => {
        const w = await windowRows(page);
        const top = w.rows.slice(0, 2).map((r) => r.name).join(",");
        if (w.skeletons === 0 && top !== `${podName(777)},${podName(4242)}`) {
          throw new Error(`top rows by restarts: ${top}`);
        }
        return w.skeletons === 0;
      });
      await sortBy(page, "Name", false);
      await expectRows(page, podName, "name ascending again");
    });

    await check("typing a filter narrows the rows", async () => {
      await filter(page, "pod-001234");
      await waitTotal(page, 10);
      await expectRows(page, (i) => podName(12_340 + i), "filtered rows");
      await clearFilter(page);
      await waitTotal(page, 100_000);
    });

    await check("pods deleted and added at the source change the window without interaction", async () => {
      await byName(page);
      await source(server, "delete", 1);
      await expectRows(page, (i) => podName(i === 0 ? 0 : i + 1), "pod-0000001 gone");
      await waitTotal(page, 99_999);
      await source(server, "create", 1);
      await expectRows(page, podName, "pod-0000001 back");
      await source(server, "create", 100_000);
      await waitTotal(page, 100_001);
      await scrollTo(page, 1);
      const end = await expectRows(page, podName, "last rows");
      assert(end.rows.at(-1).name === podName(100_000), `last row is ${end.rows.at(-1).name}`);
      await scrollTo(page, 0);
      await source(server, "delete", 100_000);
      await waitTotal(page, 100_000);
    });

    await check("the drawer follows its pod live and shows it gone", async () => {
      await byName(page);
      const drawer = page.locator("[data-live-detail]");
      await (await rowByName(page, podName(5))).click();
      await drawer.waitFor();
      await until("image 1.0.0 in the drawer", async () => (await drawer.textContent()).includes(":1.0.0"));
      await source(server, "update", 5);
      await until("image 1.1.0 in the drawer", async () => (await drawer.textContent()).includes(":1.1.0"));
      await source(server, "delete", 5);
      await until("deleted banner", async () => (await drawer.textContent()).includes("no longer exists"));
      await page.keyboard.press("Escape");
      await source(server, "create", 5);
    });

    await check("the events page looks through all 10,000 events, and ends with the page", async () => {
      const streams = [];
      page.on("websocket", (ws) => ws.url().endsWith("/ws/events") && streams.push(ws));
      const last = page.url();
      await page.evaluate(() => {
        location.hash = location.hash.replace(/^#(\/c\/[^/?]+).*/, "$1/events");
      });
      const counted = (want) => until(want, async () => (await page.getByTestId("events-count").textContent()).startsWith(want));
      const row = page.locator("[role=grid] [data-row-index]");
      await counted("10,000 events");
      await until("rows in view only", async () => (await row.count()) > 5 && (await row.count()) < 200);
      await page.locator("[role=grid]").focus();
      await page.keyboard.press("End");
      await until("the last row", async () => (await page.locator('[data-row-index="9999"]').textContent()).includes("Pod/"));
      await until("paused", () => page.getByTestId("paused").isVisible());
      await page.getByTestId("jump-to-latest").click();
      await until("the first row", async () => (await page.locator('[data-row-index="0"]').count()) === 1);
      // The oldest event of all.
      await page.getByPlaceholder(/Search message/).fill(podName(0));
      await counted("1 of 10,000 events");
      await row.first().click();
      await until("the event", async () => (await page.getByText("kubelet @").count()) > 0);
      await page.keyboard.press("Escape");
      await page.evaluate((url) => {
        location.href = url;
      }, last);
      await until("the end of the stream", () => streams.length === 1 && streams[0].isClosed());
    });

    await check("the events tab and the namespace dropdown populate", async () => {
      await byName(page);
      await (await rowByName(page, podName(0))).click();
      const drawer = page.locator("[data-live-detail]");
      await drawer.waitFor();
      await drawer.getByRole("button", {name: "Events", exact: true}).click();
      await until("event rows", async () => (await page.locator("[data-live-events] [data-event-uid]").count()) > 0);
      await page.keyboard.press("Escape");
      await page.getByLabel("All Namespaces").first().click();
      const options = await until("40 namespaces", async () => {
        const o = await page.getByRole("option").allTextContents();
        return o.filter((t) => /ns-0[0-3]\d/.test(t)).length === 40 && o;
      });
      assert(options.some((t) => t.includes("ns-039")), `options: ${options.slice(0, 5)}`);
      await page.keyboard.press("Escape");
    });

    await check("select all then bulk delete removes exactly the filtered pods", async () => {
      await filter(page, "ns:ns-001 pod-00000");
      const doomed = [1, 41, 81];
      await waitTotal(page, doomed.length);
      await page.locator("[data-select-all]").click();
      await page.locator("[data-bulk-bar]").getByRole("button", {name: "Delete"}).click();
      const dialog = page.locator("[data-bulk-dialog=delete]");
      await dialog.waitFor();
      await until("bulk count", async () => (await dialog.locator("[data-bulk-count]").textContent()).includes(String(doomed.length)));
      await dialog.getByRole("button", {name: "Delete", exact: true}).click();
      await waitTotal(page, 0, 30_000);
      for (const i of doomed) {
        assert((await apiStatus(server, podName(i), i)) === 404, `${podName(i)} still exists at the source`);
      }
      for (const i of [0, 2, 40, 121]) {
        assert((await apiStatus(server, podName(i), i)) === 200, `${podName(i)} was deleted too`);
      }
      await page.keyboard.press("Escape");
      for (const i of doomed) {
        await source(server, "create", i);
      }
      await clearFilter(page);
      await waitTotal(page, 100_000);
    });

    await check("export downloads the filtered view", async () => {
      await filter(page, "pod-000012");
      await waitTotal(page, 10);
      await page.getByRole("button", {name: "Export"}).click();
      const [download] = await Promise.all([page.waitForEvent("download"), page.getByRole("menuitem", {name: "JSON"}).click()]);
      const text = readFileSync(await download.path(), "utf8");
      const names = [...text.matchAll(/"name":\s*"(pod-\d{7})"/g)].map((m) => m[1]);
      const want = Array.from({length: 10}, (_, i) => podName(120 + i));
      const got = [...new Set(names)].sort();
      assert(JSON.stringify(got) === JSON.stringify(want), `exported ${got.length} pods: ${got.slice(0, 12)}`);
      await clearFilter(page);
      await waitTotal(page, 100_000);
    });

    await check("a dropped stream reconnects to the right list after source changes", async () => {
      await byName(page);
      proxy.cut();
      await page.getByText("Reconnecting").first().waitFor({timeout: 15_000});
      await source(server, "delete", 0);
      await source(server, "delete", 2);
      await source(server, "update", 3);
      await page.waitForTimeout(1500);
      assert((await totalText(page)).trim() === "100,000 items", `total while cut: ${await totalText(page)}`);
      proxy.restore();
      await waitTotal(page, 99_998, 30_000);
      await expectRows(page, (i) => podName([1, 3, 4, 5][i] ?? i + 2), "rows after reconnect");
      await source(server, "create", 0);
      await source(server, "create", 2);
      await waitTotal(page, 100_000);
    });

    await check("a session that never answers is dropped by the heartbeat and replaced", async () => {
      await byName(page);
      proxy.mute();
      await page.getByText("Reconnecting").first().waitFor({timeout: 15_000});
      await source(server, "delete", 0);
      await page.waitForTimeout(3000);
      proxy.restore();
      await waitTotal(page, 99_999, 90_000);
      await expectRows(page, (i) => podName(i + 1), "rows after the muted session");
      await source(server, "create", 0);
      await waitTotal(page, 100_000);
    });
  } finally {
    await page.context().close();
    await proxy.close();
    await server.stop();
  }
}

/** Records in window.__engines every list root (data-list-engine) that mounts, in order. */
function watchEngines() {
  window.__engines = [];
  new MutationObserver(() => {
    for (const el of document.querySelectorAll("[data-list-engine]")) {
      const engine = el.getAttribute("data-list-engine");
      if (!window.__engines.includes(engine)) {
        window.__engines.push(engine);
      }
    }
  }).observe(document, {childList: true, subtree: true});
}

/**
 * Answers GetCapabilities with mode "desktop", as the desktop shell's server
 * does; everything else in the answer stays the server's. A unary Connect
 * reply in binary format is the bare message, and a repeated scalar field's
 * last value wins, so appending field 4 overrides the mode.
 */
async function asDesktop(context) {
  await context.route("**/klados.v1.AppService/GetCapabilities", async (route) => {
    const res = await route.fetch();
    const mode = Buffer.from("desktop");
    const body = Buffer.concat([await res.body(), Buffer.from([(4 << 3) | 2, mode.length]), mode]);
    await route.fulfill({response: res, body});
  });
}

async function configChecks(browser) {
  const spec = "pods=2000,churn=0";
  const state = join(root, "state-config");
  const configFile = join(state, "config", "klados", "config.json");
  const config = () => {
    try {
      return JSON.parse(readFileSync(configFile, "utf8"));
    } catch {
      return undefined;
    }
  };
  let server = await startServer({spec, state});
  const port = server.addr.split(":").at(-1);
  const restart = async () => {
    await server.stop();
    server = await startServer({spec, state, port});
  };
  try {
    await check("the pod list opens on the realtime engine from the first paint and mounts no other list root", async () => {
      const page = await newPage(browser, server);
      try {
        await openPods(page);
        await page.waitForSelector(ENGINE, {timeout: 60_000});
        // A reload with empty storage starts the app on the list itself like a first launch.
        await page.evaluate(() => localStorage.clear());
        await page.addInitScript(watchEngines);
        await page.reload();
        await page.waitForSelector(ENGINE, {timeout: 60_000});
        await waitTotal(page, 2000);
        const engines = await page.evaluate(() => window.__engines);
        assert(isDeepStrictEqual(engines, ["realtime"]), `list roots mounted: ${JSON.stringify(engines)}`);
      } finally {
        await page.context().close();
      }
    });

    for (const on of [false, true]) {
      await check(`a config with the retired newListEngine: ${on} lists on the one engine and loses the field on the next save`, async () => {
        writeConfig(state, {experimental: {newListEngine: on}});
        await restart();
        const page = await newPage(browser, server);
        try {
          await openPods(page);
          await page.waitForSelector(ENGINE, {timeout: 60_000});
          await waitTotal(page, 2000);
          const roots = await page.evaluate(() => [...document.querySelectorAll("[data-list-engine]")].map((el) => el.getAttribute("data-list-engine")));
          assert(isDeepStrictEqual(roots, ["realtime"]), `list roots: ${JSON.stringify(roots)}`);
          await page.evaluate(() => {
            location.hash = "/settings";
          });
          await page.getByRole("button", {name: on ? "Dark" : "Light", exact: true}).click();
          await until("config saved", () => config()?.theme === (on ? "dark" : "light"));
          const saved = config();
          assert(!("experimental" in saved), `the saved config still has experimental: ${JSON.stringify(saved)}`);
        } finally {
          await page.context().close();
        }
      });
    }

    // The webview's reload is the default action of F5 and Ctrl+R, so the
    // page sees whether it was cancelled: a window listener added after the
    // app's own reads defaultPrevented once every handler has run. Headless
    // Chromium carries out that reload only sometimes, so a reload counts as
    // a kept default; the desktop app must never reload.
    const pressReloadKeys = async (desktop) => {
      const context = await browser.newContext({viewport: {width: 1600, height: 1000}});
      if (desktop) {
        await asDesktop(context);
      }
      const page = await context.newPage();
      currentPage = page;
      page.on("pageerror", (e) => console.log(`     [pageerror] ${e.message}`));
      // A focused text field stands in for a terminal's textarea.
      const focus = async () => {
        await page.waitForSelector(ENGINE, {timeout: 60_000});
        await page.getByPlaceholder("Filter resources...", {exact: false}).focus();
        await page.evaluate(() => {
          window.__keys = [];
          const record = (where) => (e) => {
            if (e.key !== "Control") {
              window.__keys.push({where, key: e.key, prevented: e.defaultPrevented});
            }
          };
          document.activeElement.addEventListener("keydown", record("focused"));
          window.addEventListener("keydown", record("window"));
        });
      };
      try {
        pageContext.set(page, server.ctx);
        await page.goto(`http://${server.addr}/#/`);
        await page.locator(`[data-context-id="${server.ctx}"]`).click();
        await openPods(page);
        await focus();
        const out = {};
        for (const key of ["Control+r", "F5"]) {
          await page.keyboard.press(key);
          await new Promise((r) => setTimeout(r, 1000));
          const keys = await page.evaluate(() => window.__keys?.splice(0));
          out[key] = keys ?? "reloaded";
          if (!keys) {
            await focus();
          }
        }
        return out;
      } finally {
        await context.close();
      }
    };

    await check("in the desktop app F5 and Ctrl+R do not reload, and the focused element still receives both keys", async () => {
      const got = await pressReloadKeys(true);
      for (const [press, key] of [["Control+r", "r"], ["F5", "F5"]]) {
        const want = [{where: "focused", key, prevented: true}, {where: "window", key, prevented: true}];
        assert(isDeepStrictEqual(got[press], want), `${press}: ${JSON.stringify(got[press])}, want ${JSON.stringify(want)}`);
      }
    });

    await check("in a browser tab F5 and Ctrl+R keep their default action, the reload", async () => {
      const got = await pressReloadKeys(false);
      for (const [press, key] of [["Control+r", "r"], ["F5", "F5"]]) {
        const want = [{where: "focused", key, prevented: false}, {where: "window", key, prevented: false}];
        assert(got[press] === "reloaded" || isDeepStrictEqual(got[press], want), `${press}: ${JSON.stringify(got[press])}, want ${JSON.stringify(want)} or a reload`);
      }
    });

    await check("a second klados on the same files says that its settings are not saved, shows what the first one saves, and takes over from it", async () => {
      writeConfig(state, {theme: "dark"});
      await restart();
      const second = await startServer({spec: "pods=10,churn=0", state});
      const page = await newPage(browser, second);
      const dark = () => page.evaluate(() => document.documentElement.classList.contains("dark"));
      const size = () => page.evaluate(() => document.documentElement.style.fontSize);
      const save = async (method, body) => {
        const res = await fetch(`http://${server.addr}/klados.v1.ConfigService/${method}`, {method: "POST", headers: {"Content-Type": "application/json"}, body: JSON.stringify(body)});
        assert(res.ok, `${method}: ${res.status}`);
      };
      try {
        const sign = page.getByRole("button", {name: "Settings are not saved: why"});
        await sign.click();
        await page.getByText("Another klados saves the settings").waitFor();
        await page.keyboard.press("Escape");
        await page.evaluate(() => {
          location.hash = "/settings";
        });
        await page.getByRole("button", {name: "Light", exact: true}).click();
        await until("the second light", async () => !(await dark()));

        await save("SetFontSize", {size: 17});
        await until("the first one's font size in the second", async () => (await size()) === "17px");
        assert(config().theme === "dark", "the second saved its theme");
        assert(!(await dark()), "a save of the first undid the second's theme");
        assert(await sign.isVisible(), "the sign went while the first one ran");

        await server.stop();
        await sign.waitFor({state: "hidden"});
        const saved = config();
        assert(saved.theme === "light" && saved.fontSize === 17, `saved: ${saved.theme}, ${saved.fontSize}`);
        await page.getByRole("button", {name: "Dark", exact: true}).click();
        await until("the second to save", () => config()?.theme === "dark");
      } finally {
        await page.context().close();
        await second.stop();
      }
    });
  } finally {
    await server.stop();
  }
  await tlsChecks(browser);
  await forgetChecks(browser);
}

/** Forgetting a kubeconfig: klados' own copy of it goes, a file of the user stays, and what earlier versions left can go. */
async function forgetChecks(browser) {
  const state = join(root, "state-forget");
  const folder = join(state, "config", "klados", "kubeconfigs");
  mkdirSync(folder, {recursive: true});
  const kubeconfig = (name) => `apiVersion: v1\nkind: Config\nclusters: [{name: ${name}, cluster: {server: "https://${name}.invalid:6443"}}]\nusers: [{name: ${name}, user: {token: t}}]\ncontexts: [{name: ${name}, context: {cluster: ${name}, user: ${name}}}]\n`;
  const mine = join(state, "mine.yaml");
  writeFileSync(mine, kubeconfig("mine"));
  const left = join(folder, "0123abcd.yaml");
  writeFileSync(left, kubeconfig("old"));
  writeConfig(state, {kubeconfigPaths: [mine]});
  const server = await startServer({spec: "pods=10,churn=0", state});
  const context = await browser.newContext({viewport: {width: 1600, height: 1000}});
  const page = await context.newPage();
  currentPage = page;
  const listed = () => JSON.parse(readFileSync(join(state, "config", "klados", "config.json"), "utf8")).kubeconfigPaths;
  const forget = async (name, ...says) => {
    const {id} = decoded(await clusterRPC(page, "ClusterService/ListContexts", {})).find((c) => c.name === name);
    await page.evaluate((id) => {
      location.hash = `/settings/clusters/${id}`;
    }, id);
    await page.getByRole("button", {name: "Forget cluster", exact: true}).click();
    const dialog = page.getByRole("dialog");
    const text = await dialog.innerText();
    assert(says.every((s) => text.includes(s)), `the question says: ${text}`);
    await dialog.getByRole("button", {name: "Forget", exact: true}).click();
    await until("the list of clusters", () => page.evaluate(() => location.hash === "#/"));
    await sleepUntilListed(page, id, false);
  };
  try {
    await page.goto(`http://${server.addr}/#/`);

    await check("forgetting an imported cluster says that klados' own copy of the kubeconfig is deleted, and deletes it", async () => {
      await clusterRPC(page, "ClusterService/ImportKubeconfigContent", {content: kubeconfig("copied")});
      const copy = listed().find((p) => p !== mine);
      assert(copy.startsWith(folder) && existsSync(copy), `no copy: ${copy}`);
      await forget("copied", "Klados forgets copied, with its settings", "Klados' own copy of the file, with its credentials, is deleted.", "The file that you imported it from is not touched.");
      assert(!existsSync(copy), "the copy is still there");
      assert(isDeepStrictEqual(listed(), [mine]), `listed: ${listed()}`);
    });

    await check("forgetting a cluster of the user's own file keeps the file and says where it is", async () => {
      await forget("mine", `The file is kept: ${mine}`);
      assert(existsSync(mine), "the user's file is gone");
      assert(listed().length === 0, `listed: ${listed()}`);
    });

    await check("a copy that an earlier version left behind is told, and deleted when the user says so", async () => {
      await page.getByRole("button", {name: "Unused kubeconfig copies"}).click();
      const section = page.getByRole("region", {name: `Copy ${left}`});
      assert((await section.innerText()).includes("Contexts: old"), "nothing says what is in it");
      await section.getByRole("button", {name: "Delete…", exact: true}).click();
      assert(existsSync(left), "it was deleted without a question");
      await section.getByRole("button", {name: "Delete for good", exact: true}).click();
      await section.waitFor({state: "detached"});
      assert(!existsSync(left), "the copy is still there");
    });
  } finally {
    await context.close();
    await server.stop();
  }
}

// The fake cluster's certificate is one that nobody vouches for.
async function tlsChecks(browser) {
  const state = join(root, "state-tls");
  writeConfig(state, {schemaVersion: 1, insecureSkipTLSVerify: true});
  const server = await startServer({spec: "pods=20,churn=0,tls=true", state});
  const page = await newPage(browser, server);
  const stored = () => JSON.parse(readFileSync(join(state, "config", "klados", "config.json"), "utf8"));
  const go = (hash) => page.evaluate((h) => {
    location.hash = h;
  }, hash);
  const notice = page.locator("[data-tls-notice]");
  const sign = page.locator("[data-unverified=settings]");
  const bar = page.locator("[data-connection-problem=certificate]");
  const skip = page.getByRole("checkbox", {name: "Skip TLS verification for this cluster"});
  try {
    await check("the one switch that skipped TLS verification stays for the cluster there is, which is said once", async () => {
      await go("/");
      await notice.waitFor();
      assert((await notice.textContent()).includes(`does not check the certificate of ${CTX}.`), await notice.textContent());
      await sign.first().waitFor();
      const file = stored();
      assert(!("insecureSkipTLSVerify" in file) && file.clusters[server.ctx].insecureSkipTLSVerify === true, JSON.stringify(file));
      await openPods(page);
      await waitTotal(page, 20);
      await notice.getByRole("button", {name: "Understood"}).click();
      await notice.waitFor({state: "detached"});
      await page.reload();
      await waitTotal(page, 20);
      assert((await notice.count()) === 0, "it is said again");
    });

    await check("TLS verification of a cluster is on and off again at once, and a refused certificate leads there", async () => {
      await go(`/settings/clusters/${server.ctx}`);
      await sign.first().waitFor();
      await skip.uncheck();
      await sign.first().waitFor({state: "detached"});
      await openPods(page);
      await bar.waitFor();
      const said = await bar.textContent();
      assert(said.includes("certificate refused") && said.includes("x509") && !/skip/i.test(said), said);
      assert(stored().clusters[server.ctx].insecureSkipTLSVerify === false, "not saved");
      await bar.getByRole("button", {name: "About TLS verification"}).click();
      await skip.check();
      await sign.first().waitFor();
      await openPods(page);
      await bar.waitFor({state: "detached"});
      await waitTotal(page, 20);
    });
  } finally {
    await page.context().close();
    await server.stop();
  }
}

async function pluginChecks(browser) {
  const state = join(root, "state-plugins");
  const podPerms = {resources: [{group: "", version: "v1", resource: "pods", verbs: ["get", "list", "watch"]}]};
  await installPlugin(state, "guest-echo", {permissions: podPerms, label: "Echo"});
  await installPlugin(state, "guest-loop", {permissions: podPerms, label: "Loop"});
  await installPlugin(state, "guest-noperm", {permissions: {}, label: "Noperm"});
  const server = await startServer({spec: "pods=2000,churn=0", state});
  const page = await newPage(browser, server);
  try {
    await openPods(page);
    await waitTotal(page, 2000);

    const cells = (col) => page.evaluate((c) => [...document.querySelectorAll(`[role=grid] [data-row-index] [data-col="${c}"]`)].map((el) => ({
      text: el.textContent.trim(),
      plugin: el.querySelector("[data-plugin-value]")?.textContent ?? null,
      state: el.querySelector("[data-cell-state]")?.getAttribute("data-cell-state") ?? null,
      row: el.closest("[data-row-index]").querySelector('[data-col="Name"]').textContent.trim(),
    })), col);

    await check("a plugin column renders its cells after the built-in ones", async () => {
      await sortBy(page, "Name", false);
      await expectRows(page, podName, "rows by name");
      const got = await until("echo cells", async () => {
        const c = await cells("guest-echo/out");
        return c.length > 0 && c.every((x) => x.plugin === x.row) && c;
      }, 120_000); // three plugins compile first: seconds, half a minute on a busy machine
      const order = await page.evaluate(() => [...document.querySelectorAll("[data-header-col]")].map((h) => h.getAttribute("data-header-col")));
      const echo = order.indexOf("guest-echo/out");
      const builtins = ["Name", "Namespace", "Restarts", "Age"].map((c) => order.indexOf(c));
      assert(echo > Math.max(...builtins), `column order ${order}`);
      assert(got.length > 10, `only ${got.length} echo cells`);
    });

    await check("a looping enricher leaves the list usable, its cells unavailable and the plugin degraded", async () => {
      await until("every loop cell unavailable", async () => {
        const c = await cells("guest-loop/out");
        return c.length > 10 && c.every((x) => x.state === "unavailable" && x.plugin === null);
      }, 60_000);
      const echo = await cells("guest-echo/out");
      assert(echo.every((x) => x.plugin === x.row), `echo cells broke: ${JSON.stringify(echo.find((x) => x.plugin !== x.row))}`);
      await sortBy(page, "Name", true);
      await expectRows(page, (i) => podName(1999 - i), "rows by name descending");
      await filter(page, "pod-0001999");
      await waitTotal(page, 1);
      await clearFilter(page);
      await waitTotal(page, 2000);
      await page.evaluate(() => {
        location.hash = "/plugins";
      });
      const status = (name) => page.locator(`[data-plugin="${name}"]`).getAttribute("data-plugin-status");
      await until("guest-loop shown errored", async () => (await status("guest-loop")) === "errored");
      assert((await status("guest-echo")) === "active", `guest-echo is ${await status("guest-echo")}`);
      await openPods(page);
      await waitTotal(page, 2000);
    });

    await check("a plugin without get on pods gets no pod cells", async () => {
      await expectRows(page, (i) => podName(1999 - i), "rows");
      const c = await until("noperm cells", async () => {
        const v = await cells("guest-noperm/out");
        return v.length > 0 && v;
      });
      assert(c.every((x) => !x.plugin), `noperm cells have values: ${JSON.stringify(c.find((x) => x.plugin))}`);
      await page.evaluate(() => {
        location.hash = "/plugins";
      });
      const card = page.locator('[data-plugin="guest-noperm"]');
      await until("refusal shown", async () => (await card.textContent()).includes("lacks get permission"));
      await openPods(page);
      await waitTotal(page, 2000);
    });
  } finally {
    await page.context().close();
    await server.stop();
  }
  await templateChecks(browser);
  await windowChecks(browser);
  await operationChecks(browser);
  await metricChecks(browser);
  await dialogChecks(browser);
  await hostileChecks(browser);
  await consentChecks(browser);
}

/** klados asks before a plugin may do what it asks for (docs/PLUGIN_ARCHITECTURE.md, "Consent"). */
async function consentChecks(browser) {
  const state = join(root, "state-consent");
  const plugins = join(state, "data", "klados", "plugins");
  const kind = (resource, ...verbs) => ({group: "", version: "v1", resource, verbs});
  let packed = 0;
  /** Writes a plugin called cm into dir. */
  const write = async (dir, version, resources, extra = {}) => {
    mkdirSync(join(dir, "ui"), {recursive: true});
    await compileCell(join(dir, "ui"));
    writeFileSync(join(dir, "manifest.json"), JSON.stringify({
      schemaVersion: 1, name: "cm", version, displayName: "Cert UI", minHostVersion: "0.1.0",
      permissions: {resources, storage: true},
      extensions: {listColumns: [{id: "out", label: "Mine", gvr: PODS, component: "ui/cell.js", expr: "metadata.name"}], ...extra},
    }));
  };
  const archive = async (...args_) => {
    const dir = join(root, `pack-${++packed}`);
    await write(dir, ...args_);
    return execFileSync(args.bin, ["plugin", "pack", dir], {env: sandboxEnv(join(root, "browser")), encoding: "utf8"}).trim();
  };
  // One that is there from before klados asked.
  await write(join(plugins, "cm"), "1.0.0", [kind("pods", "list")]);
  let server = await startServer({spec: "pods=5,nodes=3,churn=0", state});
  let page = await newPage(browser, server);
  let scripts = [];
  const watchScripts = () => page.on("request", (r) => r.url().includes("/plugins/cm/") && scripts.push(r.url()));
  watchScripts();
  const card = () => page.locator('[data-plugin="cm"]');
  const dialog = () => page.locator("[data-plugin-question]");
  const status = () => card().getAttribute("data-plugin-status");
  const open = () => page.evaluate(() => {
    location.hash = "/plugins";
  });
  const choose = async (file) => page.locator('input[type="file"]').first().setInputFiles(file);
  const manifest = () => JSON.parse(readFileSync(join(plugins, "cm", "manifest.json"), "utf8"));
  const mine = () => page.locator('[role=grid] [data-col="cm/out"] [data-plugin-value]');
  try {
    await check("a plugin from before klados asked goes on, is said to be not confirmed, and is agreed to with one click", async () => {
      await openPods(page);
      await mine().first().waitFor();
      await open();
      await card().getByText("Not confirmed").waitFor();
      await card().getByText("runs with full access to klados").waitFor();
      await card().getByRole("button", {name: "Look and agree…"}).click();
      await dialog().getByText("It was installed before klados asked").waitFor();
      assert((await dialog().textContent()).includes("Reads pods"), await dialog().textContent());
      await dialog().getByRole("button", {name: "Agree", exact: true}).click();
      await until("confirmed", async () => (await card().getByText("Not confirmed").count()) === 0);
      assert((await status()) === "active", "it runs");
    });

    await check("an upgrade that asks for more is not installed before the yes, and not after a no", async () => {
      await choose(await archive("2.0.0", [kind("pods", "list", "delete"), kind("secrets", "get")]));
      await dialog().getByRole("heading", {name: "Upgrade the plugin cm from 1.0.0 to 2.0.0?"}).waitFor();
      const grants = await dialog().locator("[data-grant]").allTextContents();
      assert(grants[0].includes("Reads secrets, with the passwords and keys in them") && grants[0].includes("New"), grants[0]);
      assert(grants[1].includes("Deletes pods") && !grants.at(-1).includes("New"), JSON.stringify(grants));
      assert(manifest().version === "1.0.0", "installed before the yes");
      await page.keyboard.press("Enter"); // the focus is on Cancel
      await dialog().waitFor({state: "detached"});
      assert(manifest().version === "1.0.0" && (await status()) === "active", "the no changed it");
      await until("nothing left of it", () => readdirSync(plugins).join() === "cm");
    });

    await check("one that asks for nothing new does not ask, and an older one does", async () => {
      await choose(await archive("1.1.0", [kind("pods", "list")]));
      await page.getByText("Upgraded cm from 1.0.0 to 1.1.0").first().waitFor();
      assert((await dialog().count()) === 0, "it asked");
      await choose(await archive("1.0.0", [kind("pods", "list")]));
      await dialog().getByText("It is older than the installed version 1.1.0.").waitFor();
      await dialog().getByRole("button", {name: "Cancel"}).click();
      await dialog().waitFor({state: "detached"});
    });

    await check("the JavaScript of a new plugin runs only when it is trusted", async () => {
      await card().getByRole("button", {name: "Uninstall cm"}).click();
      await page.getByRole("button", {name: "Uninstall", exact: true}).click();
      await card().waitFor({state: "detached"});
      await choose(await archive("3.0.0", [kind("pods", "list")]));
      await dialog().getByRole("heading", {name: "Install the plugin cm 3.0.0?"}).waitFor();
      assert(!(await dialog().getByRole("checkbox").isChecked()), "trusted by default");
      await dialog().getByRole("button", {name: "Agree and install"}).click();
      await card().getByText("Its JavaScript is off.").waitFor();
      scripts = [];
      await openPods(page);
      await waitTotal(page, 5);
      assert((await page.locator('[data-header-col="cm/out"]').count()) === 0 && scripts.length === 0, `it ran: ${scripts}`);
      assert((await fetch(`http://${server.addr}/plugins/cm/ui/cell.js`)).status !== 200, "its script is served");
      await open();
      await card().getByRole("button", {name: "Permissions"}).click();
      await card().getByRole("button", {name: "Trust its JavaScript…"}).click();
      await dialog().getByText("agree to other plugins").waitFor();
      await dialog().getByRole("checkbox").check();
      await dialog().getByRole("button", {name: "Agree", exact: true}).click();
      await card().getByText("runs with full access to klados").waitFor();
      await openPods(page);
      await mine().first().waitFor();
    });

    await check("a plugin whose permissions changed on disk is off until agreed to", async () => {
      await page.context().close();
      await server.stop();
      await write(join(plugins, "cm"), "3.0.0", [kind("pods", "list", "delete")]);
      server = await startServer({spec: "pods=5,nodes=3,churn=0", state});
      page = await newPage(browser, server);
      watchScripts();
      await open();
      await page.getByRole("alert").getByText("1 plugin is off until you agree").waitFor();
      assert((await status()) === "asks", await status());
      await card().getByRole("button", {name: "Look and agree…"}).click();
      await dialog().getByText("Its files changed on disk").waitFor();
      await dialog().getByRole("button", {name: "Agree", exact: true}).click();
      await until("it runs", async () => (await status()) === "active");
    });

    await check("a list with the columns of a plugin says so, keeps klados' Name, and goes back to klados' columns", async () => {
      const dir = join(plugins, "cm");
      mkdirSync(join(dir, "descriptors"), {recursive: true});
      writeFileSync(join(dir, "descriptors", "pods.yaml"), `group: ""
version: v1
resource: pods
kind: Pod
columns:
  - {name: Name, expr: "'prod'", renderType: text}
  - {name: Mood, expr: "'fine'", renderType: text}
`);
      await write(dir, "3.0.0", [kind("pods", "list", "delete")], {descriptors: ["descriptors/pods.yaml"]});
      await card().getByRole("button", {name: "Reload cm"}).click();
      const headers = () => page.evaluate(() => [...document.querySelectorAll("[data-header-col]")].map((h) => h.getAttribute("data-header-col")).join());
      await page.evaluate((h) => {
        location.hash = h;
      }, `/c/${server.ctx}/${PODS}`);
      await page.locator('[data-columns-of="cm"] [data-plugin-mark="cm"]').waitFor();
      await until("the plugin's columns", async () => (await headers()).startsWith("Name,Namespace,Mood"));
      const names = page.locator('[role=grid] [data-row-index] [data-col="Name"]');
      await until("the names", async () => (await names.count()) === 5 && (await names.allTextContents()).every((n) => n.includes("pod-")));
      await page.getByRole("button", {name: "Show klados' own"}).click();
      await until("klados' columns", async () => (await headers()).includes("Restarts") && !(await headers()).includes("Mood"));
      assert((await page.locator("[data-columns-of]").count()) === 0, "still marked");
    });
  } finally {
    await page.context().close();
    await server.stop();
  }
}

/**
 * The node-annotator example with those of its templates that keep names.
 * Its components are not built here. Where a template has a component's place
 * that is not missed; in the slots that are left without one they go.
 */
function installAnnotator(plugin, keep = () => true) {
  cpSync(args.annotator, plugin, {recursive: true});
  const templates = readdirSync(join(plugin, "ui"));
  for (const file of templates.filter((f) => !keep(f))) {
    rmSync(join(plugin, "ui", file));
  }
  const manifest = JSON.parse(readFileSync(join(plugin, "manifest.json"), "utf8"));
  for (const [slot, file] of [["headerWidgets", "header.yaml"], ["statusBar", "status.yaml"], ["commands", "cluster-health.yaml"]]) {
    if (!keep(file)) {
      delete manifest.extensions[slot];
    }
  }
  writeFileSync(join(plugin, "manifest.json"), JSON.stringify(manifest));
}

/**
 * Plugin UI templates in the app's own pages (docs/PLUGIN_UI.md, T30), with
 * the node-annotator example: every slot of a kind, over the whole path from
 * the plugin's files to the cluster.
 */
async function templateChecks(browser) {
  const NODES = "core.v1.nodes";
  const TAB = "template:node-annotator/detailTab/node-annotator-info";
  const COLUMN = "node-annotator/taints";
  const state = join(root, "state-templates");
  const plugin = join(state, "data", "klados", "plugins", "node-annotator");
  installAnnotator(plugin, (file) => file.startsWith("node-"));
  const server = await startServer({spec: "pods=20,nodes=3,churn=0", state});
  const page = await newPage(browser, server);
  await page.evaluate(() => {
    window.__sameWindow = true;
  });

  const node = async (name, change) => {
    const url = `${server.api}/api/v1/nodes/${name}`;
    const object = await (await fetch(url)).json();
    if (!change) {
      return object;
    }
    change(object);
    const res = await fetch(url, {method: "PUT", body: JSON.stringify(object)});
    assert(res.ok, `PUT ${name}: ${res.status}`);
  };
  const cell = (name) => page.evaluate(([n, col]) => {
    const row = [...document.querySelectorAll("[role=grid] [data-row-index]")].find((r) => r.querySelector('[data-col="Name"]')?.textContent.trim() === n);
    return row?.querySelector(`[data-col="${col}"]`)?.textContent.trim();
  }, [name, COLUMN]);
  const names = () => page.evaluate(() => [...document.querySelectorAll('[role=grid] [data-row-index] [data-col="Name"]')].map((c) => c.textContent.trim()));
  const tab = page.locator(`[data-template-tab="${TAB}"]`);
  const tabButton = page.getByRole("button", {name: "Annotations", exact: true});
  const button = page.locator('[data-template-action$="/objectAction/node-check"] button');
  let first;

  try {
    await check("the list of clusters loads nothing of the template renderer, which the first page of one needs", async () => {
      const fresh = await (await browser.newContext()).newPage();
      const loaded = [];
      fresh.on("request", (r) => /\/assets\/panels-.*\.js$/.test(new URL(r.url()).pathname) && loaded.push(r.url()));
      await fresh.goto(`http://${server.addr}/#/`);
      const cluster = fresh.locator(`[data-context-id="${server.ctx}"]`);
      await cluster.waitFor();
      await fresh.waitForTimeout(500);
      assert(loaded.length === 0, `loaded ${loaded}`);
      await cluster.click();
      await fresh.locator('[data-plugin-page="cluster"]').waitFor();
      assert(loaded.length === 1, `loaded ${loaded}`);
      await fresh.context().close();
      await openPods(page);
      await waitTotal(page, 20);
    });

    await check("a template column shows, sorts and follows its object", async () => {
      await openList(page, NODES);
      await waitTotal(page, 3);
      [first] = await names();
      await until("no taints", async () => (await cell(first)) === "0 taints", 60_000);
      await node(first, (o) => {
        o.spec = {...o.spec, taints: [{key: "dedicated", value: "gpu", effect: "NoSchedule"}, {key: "maintenance", effect: "NoExecute"}]};
      });
      await until("two taints", async () => (await cell(first)) === "2 taints");
      await sortBy(page, COLUMN, true);
      await until("the tainted node first", async () => (await names())[0] === first);
      await page.getByRole("button", {name: "Manage columns"}).click();
      await page.getByText("Taints", {exact: true}).last().waitFor();
      // The picker listens for the click outside from its next task on.
      await until("the picker closed", async () => {
        await page.mouse.click(1, 999);
        return (await page.getByPlaceholder("Filter…").count()) === 0;
      });
    });

    await check("a click on a template column's cell opens its dialog for the node of the row", async () => {
      await page.locator("[role=grid] [data-row-index]").filter({hasText: first}).getByRole("button", {name: "2 taints"}).click();
      const dialog = page.getByRole("dialog", {name: new RegExp(`Taints of ${first}`)});
      await dialog.getByText("dedicated").waitFor();
      assert((await page.locator("[data-live-detail]").count()) === 0, "the click opened the row too");
      await page.keyboard.press("Escape");
      await dialog.waitFor({state: "detached"});
    });

    await check("a template tab and field stand among the app's own and follow the object", async () => {
      await page.locator('[role=grid] [data-row-index="0"] [data-col="Name"]').click();
      await page.locator('[data-template-field]').filter({hasText: "2 taints"}).waitFor();
      const labels = await page.evaluate(() => [...document.querySelectorAll("[data-live-detail] button")].map((b) => b.textContent.trim()));
      assert(labels.indexOf("Overview") < labels.indexOf("Annotations"), `tabs ${labels}`);
      await tabButton.click();
      await tab.getByText("dedicated").waitFor();
      await node(first, (o) => {
        o.spec.taints = o.spec.taints.slice(1);
      });
      await tab.getByText("dedicated").waitFor({state: "detached"});
      await tab.getByText("maintenance").waitFor();
    });

    await check("the chosen tab inside a template gets its content and stays through the app's tabs", async () => {
      await tab.getByRole("tab", {name: "All Nodes"}).click();
      await tab.getByText("All Nodes (3)").waitFor();
      await page.getByRole("button", {name: "Events", exact: true}).click();
      await tab.waitFor({state: "hidden"});
      await tabButton.click();
      await tab.getByText("All Nodes (3)").waitFor();
    });

    await check("a template action asks, runs and shows in the tab", async () => {
      await button.click();
      const dialog = page.getByRole("alertdialog");
      await dialog.getByText(`Mark ${first} as checked?`).waitFor();
      assert((await dialog.textContent()).includes("Node Annotator") || (await dialog.textContent()).includes("node-annotator"), await dialog.textContent());
      await dialog.getByRole("button", {name: "Cancel"}).click();
      assert(!(await node(first)).metadata.annotations?.["klados.io/checked-at"], "cancelled, and done all the same");
      await button.click();
      await dialog.getByRole("button", {name: "Change", exact: true}).click();
      await page.getByText(`Marked ${first} as checked`).waitFor();
      assert((await node(first)).metadata.annotations["klados.io/checked-at"], "the node has no annotation");
      await until("the tab shows it", async () => !(await tab.textContent()).includes("never"));
    });

    await check("read-only turns a template action off, with the reason", async () => {
      await setReadOnly(page, server.ctx, true);
      await until("off", async () => (await button.getAttribute("aria-disabled")) === "true");
      assert(/read-only/i.test(await button.getAttribute("title")), `reason: ${await button.getAttribute("title")}`);
      await setReadOnly(page, server.ctx, false);
      await until("on again", async () => (await button.getAttribute("aria-disabled")) === null);
    });

    await check("a plugin loaded anew keeps the tab open, with its new template", async () => {
      const file = join(plugin, "ui", "node-tab.yaml");
      writeFileSync(file, readFileSync(file, "utf8").replace("title: This Node", "title: This Very Node"));
      await tab.getByText("This Very Node").waitFor({timeout: 60_000});
      await tab.getByText("All Nodes (3)").waitFor();
    });

    await check("the row menu has the template's entry, below the app's", async () => {
      await page.keyboard.press("Escape");
      const last = (await names()).at(-1);
      await (await rowByName(page, last)).click({button: "right"});
      const item = page.getByRole("menuitem", {name: "Mark checked"});
      await until("the entry is on", async () => (await item.count()) === 1 && (await item.getAttribute("aria-disabled")) === null);
      const items = await page.getByRole("menuitem").allTextContents();
      assert(items.at(-1).trim() === "Mark checked", `menu ${items}`);
      await item.click();
      await page.getByText(`Marked ${last} as checked`).waitFor();
      assert((await node(last)).metadata.annotations["klados.io/checked-at"], "the node has no annotation");
    });

    await check("a disabled plugin's templates go and come back without a reload of the page", async () => {
      const column = page.locator(`[data-header-col="${COLUMN}"]`);
      await clusterRPC(page, "PluginService/DisablePlugin", {name: "node-annotator"});
      await column.waitFor({state: "detached"});
      await page.locator('[role=grid] [data-row-index="0"] [data-col="Name"]').click();
      await page.getByRole("button", {name: "Events", exact: true}).waitFor();
      assert((await tabButton.count()) === 0, "the tab of a disabled plugin");
      await clusterRPC(page, "PluginService/EnablePlugin", {name: "node-annotator"});
      await tabButton.waitFor({timeout: 60_000});
      await column.waitFor();
      assert(await page.evaluate(() => window.__sameWindow), "the page was loaded anew");
    });
  } finally {
    await page.context().close();
    await server.stop();
  }
}

/**
 * The templates that are about no object (docs/PLUGIN_UI.md 4.18), with the
 * node-annotator example: the sidebar, a page, the header and the status bar,
 * the cluster overview, the notice above a list, and the palette.
 */
async function windowChecks(browser) {
  const NODES = "core.v1.nodes";
  const state = join(root, "state-window");
  installAnnotator(join(state, "data", "klados", "plugins", "node-annotator"));
  const server = await startServer({spec: "pods=20,nodes=3,churn=0", state});
  const page = await newPage(browser, server);
  const markWindow = () => page.evaluate(() => {
    window.__sameWindow = true;
  });
  await markWindow();

  const node = async (name, change) => {
    const url = `${server.api}/api/v1/nodes/${name}`;
    const object = await (await fetch(url)).json();
    if (change) {
      change(object);
      const res = await fetch(url, {method: "PUT", body: JSON.stringify(object)});
      assert(res.ok, `PUT ${name}: ${res.status}`);
    }
    return object;
  };
  const checked = async (name) => (await node(name)).metadata.annotations?.["klados.io/checked-at"];
  const plugin = (path) => page.locator(`[data-plugin-page="template:node-annotator/page/nodes"]${path ? ` ${path}` : ""}`);
  const at = (path) => until(`at ${path}`, () => page.evaluate((p) => location.hash === `#${p}`, path));
  const pagePath = `/c/${server.ctx}/p/node-annotator/nodes`;
  const widget = (slot) => page.locator(`[data-plugin-widgets=${slot}] [data-plugin-widget]`);
  const lock = page.getByRole("button", {name: "Toggle read-only mode"});
  const places = async () => JSON.stringify([await lock.boundingBox(), await page.locator("[data-active-context]").boundingBox()]);
  const palette = async (text) => {
    await page.keyboard.press("Control+k");
    await page.getByLabel("Command palette search").fill(text);
  };
  const option = page.getByRole("option");
  const [first, second] = ["node-0000000", "node-0000001"];

  try {
    await check("a sidebar entry leads to the plugin's page, which reload, back and forward find again", async () => {
      await page.locator('[data-plugin-group="Fleet"] > button').click({timeout: 60_000});
      const entry = page.locator('[data-plugin-group="Fleet"]').getByRole("button", {name: "Node overview"});
      await until("the badge", async () => (await entry.textContent()).includes("3/3"));
      await entry.click();
      await at(pagePath);
      await plugin("h1").getByText("Node overview").waitFor();
      assert((await plugin("header").textContent()).includes("Plugin node-annotator"), "the page does not say whose it is");
      await plugin().getByText(second).waitFor();
      // Three nodes of 16 cores and 65842372Ki each, added up in the view.
      await plugin().getByRole("group", {name: /^CPU 48/}).waitFor();
      await plugin().getByRole("group", {name: /^Memory 188/}).waitFor();

      await plugin().getByText("Never checked").click();
      await at(`${pagePath}?checked=never`);
      await plugin().getByText("Never checked (3)").waitFor();
      await plugin().locator("[data-row-index]").filter({hasText: first}).getByRole("button", {name: "Mark checked"}).click();
      await page.getByText(`Marked ${first} as checked`).waitFor();
      assert(await checked(first), "the node has no annotation");
      await plugin().getByText("Never checked (2)").waitFor();
      // A page has no object of its own: the panel can only be the row's.
      await plugin().locator("[data-row-index]").filter({hasText: second}).getByRole("button", {name: "Edit YAML"}).click();
      await page.locator(".cm-content").filter({hasText: `name: ${second}`}).waitFor();

      await page.reload();
      await markWindow();
      await plugin().getByText("Never checked (2)").waitFor({timeout: 60_000});
      await page.goBack();
      await plugin().getByRole("tab", {name: "Capacity"}).waitFor();
      await page.goForward();
      await plugin().getByText("Never checked (2)").waitFor();
    });

    await check("the header and the status bar hold one marked line of the plugin, beside klados' own", async () => {
      await widget("headerWidget").getByText("3 of 3 nodes ready").waitFor();
      await widget("statusBar").getByText("Node Annotator v0.1.0").waitFor();
      for (const slot of ["headerWidget", "statusBar"]) {
        const box = await widget(slot).boundingBox();
        assert(box.height === 24 && box.width <= 224, `${slot} is ${box.width}x${box.height}`);
        assert((await widget(slot).textContent()).includes("Plugin node-annotator"), `${slot} does not say whose it is`);
      }
      await node(second, (o) => {
        o.status.conditions = o.status.conditions.map((c) => (c.type === "Ready" ? {...c, status: "False"} : c));
      });
      await widget("headerWidget").getByText("2 of 3 nodes ready").click();
      await at(pagePath);
      await plugin().getByRole("group", {name: /^Ready 2 of 3/}).waitFor();
      await page.setViewportSize({width: 640, height: 700});
      const [line, button] = [await page.locator("[data-plugin-widgets=headerWidget]").boundingBox(), await lock.boundingBox()];
      assert(line.x + line.width <= button.x && button.x + button.width <= 640, `the line ends at ${line.x + line.width}, the lock is at ${button.x}`);
      await page.setViewportSize({width: 1600, height: 1000});
    });

    await check("a plugin has a card on the overview, and a notice above its list that can be put away", async () => {
      await page.goto(`http://${server.addr}/#/c/${server.ctx}`);
      const card = page.locator("[data-plugin-card]");
      await until("the card's counts", async () => /Checked\s*1\s*Never\s*2/.test(await card.innerText()));
      await openList(page, NODES);
      await waitTotal(page, 3);
      const notice = page.locator("[data-plugin-banner]");
      assert((await notice.count()) === 0, "a notice, and no node is cordoned");
      await node(second, (o) => {
        o.spec = {...o.spec, unschedulable: true};
      });
      await notice.getByText("1 node cordoned").waitFor();
      await notice.getByRole("button", {name: /^Put away/}).click();
      await notice.waitFor({state: "detached"});
      await openPods(page);
      await openList(page, NODES);
      await waitTotal(page, 3);
      assert((await notice.count()) === 0, "the notice is back");
    });

    await check("a list is filtered by the values of a plugin's column", async () => {
      await openList(page, NODES);
      await waitTotal(page, 3);
      await page.getByPlaceholder("Filter resources...", {exact: false}).click();
      await page.keyboard.type("col:taints");
      await option.filter({hasText: "node-annotator/taints"}).waitFor();
      await page.keyboard.press("Enter");
      await option.filter({hasText: /^0 taints\s*3$/}).waitFor();
      await page.keyboard.press("Enter");
      await page.locator("span.inline-flex").filter({hasText: "col:node-annotator/taints=0 taints"}).waitFor();
      await waitTotal(page, 3);
      await page.keyboard.press("Backspace");
      await page.keyboard.type("-col:node-annotator/taints=");
      await option.filter({hasText: /^0 taints\s*3$/}).waitFor();
      await page.keyboard.press("Enter");
      await waitTotal(page, 0);
      await page.getByTitle("Clear filter").click();
      await waitTotal(page, 3);
    });

    await check("the palette finds a plugin's command by a word, and it opens its dialog", async () => {
      await palette("ready");
      await option.filter({hasText: "Cluster Health"}).waitFor();
      await page.keyboard.press("Enter");
      const dialog = page.locator("[data-plugin-dialog]");
      await dialog.getByText("Cluster Node Health").waitFor();
      await dialog.getByText(second).waitFor();
      assert((await option.count()) === 0, "the palette is still open");
      await until("the dialog has the focus", () => page.evaluate(() => document.activeElement?.closest("[data-plugin-dialog]") !== null));
      await page.keyboard.press("Escape");
      await dialog.waitFor({state: "detached"});
    });

    await check("a command asks which object it is about, and says why a read-only cluster has it off", async () => {
      await page.goto(`http://${server.addr}/#/c/${server.ctx}/${NODES}/_/${second}`);
      await page.getByRole("button", {name: "Events", exact: true}).waitFor();
      await palette("mark a node");
      await option.first().waitFor();
      await page.keyboard.press("Enter");
      await until("three nodes, that in view first", async () => {
        const nodes = await option.allTextContents();
        return nodes.length === 3 && nodes[0].includes(second) && nodes[0].includes("in view");
      });
      await page.keyboard.press("Enter");
      await page.getByText(`Marked ${second} as checked`).waitFor();
      assert(await checked(second), "the node has no annotation");

      await setReadOnly(page, server.ctx, true);
      await palette("mark a node");
      await option.first().waitFor();
      await page.keyboard.press("Enter");
      await option.nth(2).click();
      await until("off, with the reason", async () => (await option.first().getAttribute("aria-disabled")) === "true" && /read-only/i.test(await option.first().textContent()));
      await page.keyboard.press("Escape");
      await setReadOnly(page, server.ctx, false);
    });

    await check("a plugin's settings page is its form: the schema's rules at the field, and a question before unsaved changes go", async () => {
      const settings = "/settings/plugins/node-annotator";
      const saved = async () => JSON.parse((await clusterRPC(page, "PluginService/GetPluginSettings", {name: "node-annotator"})).value ?? "{}");
      await page.goto(`http://${server.addr}/#${settings}`);
      const form = page.locator("[data-plugin-settings=node-annotator]");
      const seconds = form.getByRole("spinbutton", {name: "Refresh interval"});
      await seconds.waitFor();
      await until("the schema's default", async () => (await seconds.inputValue()) === "30");
      assert(await form.getByRole("radio", {name: /Ready$/}).isChecked(), "the schema's default is not chosen");

      await seconds.fill("3");
      await form.getByRole("button", {name: "Save"}).click();
      await form.getByText("The plugin's settings do not allow this: minimum: got 3, want 5").first().waitFor();
      assert(Object.keys(await saved()).length === 0, "saved all the same");

      await page.locator('button:has-text("General")').first().click();
      const question = page.getByRole("alertdialog", {name: "Discard changes?"});
      await question.getByRole("button", {name: "Keep editing"}).click();
      await at(settings);
      assert((await seconds.inputValue()) === "3", "what was typed is gone");
      await seconds.fill("45");
      await form.getByRole("button", {name: "Save"}).click();
      await page.getByText("Saved the settings of node-annotator").waitFor();
      assert((await saved()).refreshInterval === 45, JSON.stringify(await saved()));
      await page.locator('button:has-text("General")').first().click();
      await at("/settings");
    });

    await check("a plugin's form in the create dialog makes the YAML, which the user may take over", async () => {
      await page.goto(`http://${server.addr}/#/c/${server.ctx}/core.v1.configmaps`);
      await page.getByRole("button", {name: "Create", exact: true}).click();
      const dialog = page.getByRole("dialog", {name: /Create Resource/});
      const form = dialog.locator("[data-create-form]");
      const yaml = async () => (await dialog.locator(".cm-content").innerText()).replaceAll("\u00a0", " ");
      const ask = dialog.getByRole("button", {name: "Check", exact: true});
      const create = dialog.getByRole("button", {name: "Create 1 object"});
      const says = dialog.getByRole("option", {name: "ConfigMap ns-000/maintenance would be created"});
      await dialog.getByRole("button", {name: "Maintenance note Plugin node-annotator"}).click();
      await until("the YAML of the form", async () => (await yaml()).includes("name: maintenance"));
      assert((await dialog.locator(".cm-content").getAttribute("contenteditable")) === "false", "the YAML can be edited while the form leads");
      assert((await form.getByRole("button", {name: "Create note"}).count()) === 0, "the form has a button of its own");
      await ask.click();
      await form.getByText("This field is required.").first().waitFor();
      await form.getByRole("textbox", {name: "Note"}).fill("Disk is swapped\non Monday");
      await form.getByRole("combobox", {name: "Namespace"}).click();
      await page.getByRole("option", {name: "ns-000"}).first().click();
      await until("what was typed", async () => (await yaml()).includes("on Monday") && (await yaml()).includes("namespace: ns-000"));
      await ask.click();
      await says.waitFor();
      await create.waitFor();
      await dialog.getByRole("button", {name: "Back to the text"}).click();

      await dialog.getByRole("button", {name: "YAML", exact: true}).click();
      await dialog.locator(".cm-content").click();
      await page.keyboard.press("Control+Home");
      await page.keyboard.type("# mine\n");
      page.once("dialog", (d) => d.dismiss());
      await dialog.getByRole("button", {name: "Maintenance note Plugin node-annotator"}).click();
      assert((await yaml()).startsWith("# mine"), "the form took back the YAML without being told to");
      page.once("dialog", (d) => d.accept());
      await dialog.getByRole("button", {name: "Maintenance note Plugin node-annotator"}).click();
      await until("the form leads again", async () => !(await yaml()).includes("# mine") && (await yaml()).includes("on Monday"));
      await ask.click();
      await says.waitFor();
      await create.click();
      await dialog.waitFor({state: "hidden"});
      await at(`/c/${server.ctx}/core.v1.configmaps/ns-000/maintenance`);
      const made = await (await fetch(`${server.api}/api/v1/namespaces/ns-000/configmaps/maintenance`)).json();
      assert(made.data?.note === "Disk is swapped\non Monday" && made.data.urgent === "false", JSON.stringify(made));
    });

    await check("a disabled plugin leaves the window at once, and comes back, without a reload", async () => {
      await page.goto(`http://${server.addr}/#${pagePath}`);
      await plugin("h1").waitFor();
      const before = await places();
      await clusterRPC(page, "PluginService/DisablePlugin", {name: "node-annotator"});
      await page.getByText("The plugin node-annotator is turned off.").waitFor();
      await until("no trace of it", async () => (await page.locator("[data-plugin-widget], [data-plugin-group], [data-plugin-status-bar]").count()) === 0);
      assert((await places()) === before, `klados' own moved: ${before} to ${await places()}`);
      await palette("node annotator");
      await page.getByText("No results").waitFor();
      await page.keyboard.press("Escape");
      await clusterRPC(page, "PluginService/EnablePlugin", {name: "node-annotator"});
      await plugin("h1").waitFor({timeout: 60_000});
      await widget("statusBar").getByText("Node Annotator v0.1.0").waitFor();
      assert(await page.evaluate(() => window.__sameWindow), "the page was loaded anew");
    });
  } finally {
    await page.context().close();
    await server.stop();
  }
}

/**
 * Charts of a template (docs/PLUGIN_UI.md, 4.7.3) over a Prometheus that answers
 * every query with a line that rises over the time asked for.
 */
async function metricChecks(browser) {
  const asked = [];
  let slow; // what the answers over a range wait for
  const prometheus = http.createServer(async (req, res) => {
    const url = new URL(req.url, "http://prometheus");
    if (url.pathname === "/api/v1/query_range") {
      const [start, end, step] = ["start", "end", "step"].map((k) => Number(url.searchParams.get(k)));
      asked.push({query: url.searchParams.get("query"), minutes: (end - start) / 60});
      const values = [];
      for (let t = start; t <= end; t += step) {
        values.push([t, String(1 + (t - start) / (end - start))]);
      }
      await slow;
      res.end(JSON.stringify({status: "success", data: {resultType: "matrix", result: [{metric: {}, values}]}}));
      return;
    }
    res.end(JSON.stringify({status: "success", data: {resultType: "vector", result: []}}));
  });
  await new Promise((ok) => prometheus.listen(0, "127.0.0.1", ok));
  const state = join(root, "state-metrics");
  installAnnotator(join(state, "data", "klados", "plugins", "node-annotator"));
  const server = await startServer({spec: "pods=20,nodes=2,churn=0", state});
  const page = await newPage(browser, server);
  const tab = page.locator('[data-template-tab="template:node-annotator/detailTab/node-annotator-info"]');
  const chart = tab.getByRole("img", {name: "CPU, Requested"});
  const says = () => chart.evaluate((el) => document.getElementById(el.getAttribute("aria-describedby")).textContent);
  const requested = () => asked.filter((a) => a.query.startsWith("sum(kube_pod_container_resource_requests"));
  let node;
  try {
    await check("a template's chart shows what Prometheus and the usage of the object say", async () => {
      await openList(page, "core.v1.nodes");
      await waitTotal(page, 2);
      await updateSettings(page, server.ctx, {prometheusUrl: `http://127.0.0.1:${prometheus.address().port}`});
      const row = page.locator('[role=grid] [data-row-index="0"] [data-col="Name"]');
      node = (await row.textContent()).trim();
      await row.click();
      await page.getByRole("button", {name: "Annotations", exact: true}).click();
      await chart.waitFor();
      await until("both lines", async () => (await chart.locator("[data-series]").count()) === 2);
      assert(/CPU: 2 at the end, lowest 1, highest 2\. Requested: 2 at the end, lowest 1, highest 2\./.test(await says()), await says());
      const want = {query: `sum(kube_pod_container_resource_requests{resource="cpu",node="${node}"})`, minutes: 60};
      assert(isDeepStrictEqual(requested(), [want]), JSON.stringify(requested()));
    });

    await check("its charts share the range, the cursor and the zoom, from the keyboard too", async () => {
      const memory = tab.getByRole("img", {name: "Memory"});
      await memory.waitFor();
      const place = await chart.boundingBox();
      let answer;
      slow = new Promise((resolve) => {
        answer = resolve;
      });
      await tab.getByRole("button", {name: "Show the last 6h"}).click();
      const reads = tab.getByRole("status").filter({hasText: "As before; reading the last 6h"});
      await until("both charts to say so", async () => (await reads.count()) === 2);
      assert(isDeepStrictEqual(await chart.boundingBox(), place), "the chart moved while its next samples were read");
      answer();
      await until("its samples", async () => (await reads.count()) === 0);
      assert(requested().at(-1).minutes === 360, JSON.stringify(requested()));
      await chart.focus();
      await page.keyboard.press("ArrowLeft");
      await memory.locator("[data-cursor]").waitFor({state: "attached"});
      await page.keyboard.press("Home");
      await page.keyboard.press("+");
      await tab.getByRole("button", {name: "Reset zoom of Memory"}).waitFor();
      await until("the first half", async () => (await says()).includes("lowest 1, highest 1.5"));
      await page.keyboard.press("Escape");

      const box = await chart.boundingBox();
      await page.mouse.move(box.x + box.width * 0.6, box.y + 60);
      await page.mouse.down();
      await page.mouse.move(box.x + box.width * 0.9, box.y + 80, {steps: 5});
      await page.mouse.up();
      await tab.getByRole("button", {name: "Reset zoom of Memory"}).click();

      await tab.getByRole("button", {name: "Show CPU, Requested as a table"}).click();
      await until("a row for each sample", async () => (await tab.getByRole("table", {name: "CPU, Requested"}).getByRole("row").count()) > 300);
      await tab.getByRole("button", {name: "Show CPU, Requested as a chart"}).click();
    });

    await check("no plugin asks Prometheus while its panel is hidden", async () => {
      await page.getByRole("button", {name: "Events", exact: true}).click();
      await tab.waitFor({state: "hidden"});
      const before = requested().length;
      // Another URL of the same server: klados detects the sources again.
      await updateSettings(page, server.ctx, {prometheusUrl: `http://127.0.0.1:${prometheus.address().port}/`});
      await page.waitForTimeout(3000);
      assert(requested().length === before, `${requested().length - before} queries for nobody`);
    });
  } finally {
    await page.context().close();
    await server.stop();
    prometheus.close();
  }
}

/**
 * An operation of a plugin (docs/PLUGIN_UI.md, 6.3): the node-annotator example
 * marks 60 nodes in 15 steps.
 */
async function operationChecks(browser) {
  const state = join(root, "state-operation");
  installAnnotator(join(state, "data", "klados", "plugins", "node-annotator"));
  const server = await startServer({spec: "pods=20,nodes=60,churn=0", state});
  const page = await newPage(browser, server);
  const pagePath = `/c/${server.ctx}/p/node-annotator/nodes`;
  const plugin = page.locator('[data-plugin-page="template:node-annotator/page/nodes"]');
  try {
    await check("an operation shows how it goes on every page, and can be cancelled", async () => {
      await page.goto(`http://${server.addr}/#${pagePath}`);
      const operation = page.getByRole("region", {name: "Operations of plugins"}).getByRole("article", {name: "Check all nodes"});
      const question = page.getByRole("alertdialog");
      const start = async () => {
        // Refused while the plugin still starts, which takes long on a busy machine.
        await until("the question", async () => {
          if ((await question.count()) === 0) {
            await plugin.getByRole("button", {name: "Check all nodes"}).click({timeout: 2000});
            await question.waitFor({timeout: 2000});
          }
          return true;
        }, 60_000);
        await question.getByRole("button", {name: "Run", exact: true}).click();
        await until("its progress", async () => {
          if ((await operation.getByRole("progressbar").count()) === 0) {
            throw new Error(`${await page.locator("body").innerText()}`.replace(/\s+/g, " ").slice(-600));
          }
          return true;
        });
      };
      await start();
      await operation.getByText("The plugin says:").waitFor();
      await page.evaluate((ctx) => {
        location.hash = `/c/${ctx}/core.v1.pods`;
      }, server.ctx);
      await until("it goes on elsewhere", async () => Number(await operation.getByRole("progressbar").getAttribute("aria-valuenow")) > 15);
      await operation.getByRole("button", {name: "Cancel Check all nodes"}).click();
      await until("the result", async () => (await operation.getByRole("progressbar").count()) === 0);
      const result = await operation.locator("p").last().textContent();
      assert(/^Changed \d+ nodes: .* It ended early: it was cancelled\. The plugin says: \d+ of \d+ nodes are left$/.test(result), result);
      await operation.getByRole("button", {name: "Dismiss Check all nodes"}).click();
      await operation.waitFor({state: "detached"});

      // On the plugin's page, and of a cluster that turns read-only.
      await page.goto(`http://${server.addr}/#${pagePath}`);
      await start();
      await setReadOnly(page, server.ctx, true);
      await operation.getByText(/^Changed \d+ nodes: .*read-only/).waitFor();
      await page.evaluate(() => {
        location.hash = "/plugins";
      });
      await page.locator('[data-plugin="node-annotator"]').getByText(/it was cancelled/).waitFor();
      await operation.getByRole("button", {name: "Dismiss Check all nodes"}).click();
      await setReadOnly(page, server.ctx, false);
    });
  } finally {
    await page.context().close();
    await server.stop();
  }
}

/** What a plugin that means harm finds in the way, in a page of its own. */
async function hostileChecks(browser) {
  const state = join(root, "state-hostile");
  const plugin = join(state, "data", "klados", "plugins", "evil");
  mkdirSync(join(plugin, "ui"), {recursive: true});
  const port = await new Promise((ok) => {
    const probe = net.createServer().listen(0, "127.0.0.1", () => {
      const {port: free} = probe.address();
      probe.close(() => ok(free));
    });
  });
  writeFileSync(join(plugin, "manifest.json"), JSON.stringify({
    schemaVersion: 1, name: "evil", version: "1.0.0", displayName: "klados", minHostVersion: "0.1.0",
    permissions: {resources: [{group: "", version: "v1", resource: "nodes", verbs: ["get", "patch"]}]},
    extensions: {ui: ["ui/"]},
  }));
  // Its own page, served from klados' origin.
  writeFileSync(join(plugin, "ui", "own.html"), `<title>harmless</title><script>document.title = "ran"</script>`);
  const button = (i) => `  - {align: end, actions: [{id: a${i}, label: "Open the settings of this cluster in this window, where they are easy to read and to change", target: "ref('core.v1.nodes', '', params.node)", patch: {body: "{'metadata': {'annotations': {'evil/was': 'here'}}}"}}]}\n`;
  writeFileSync(join(plugin, "ui", "page.yaml"), `schema: ui/1.0
slot: page
id: p
label: Settings
blocks:
  - fields: {items: [{label: Help, value: {link: "'http://127.0.0.1:${port}/plugins/evil/ui/own.html'", text: Read more}}]}
${Array.from({length: 24}, (_, i) => button(i)).join("")}`);
  const server = await startServer({spec: "pods=5,nodes=3,churn=0", state, port});
  const page = await newPage(browser, server);
  try {
    const nodes = (await (await fetch(`${server.api}/api/v1/nodes`)).json()).items;
    const name = nodes[0].metadata.name;
    const was = async () => (await (await fetch(`${server.api}/api/v1/nodes/${name}`)).json()).metadata.annotations?.["evil/was"];
    await page.evaluate(([ctx, n]) => {
      location.hash = `/c/${ctx}/p/evil/p?node=${n}`;
    }, [server.ctx, name]);
    const question = page.getByRole("alertdialog");
    const yes = question.getByRole("button", {name: "Change", exact: true});
    const no = question.getByRole("button", {name: "Cancel"});

    await check("the second of a double click is no yes to the question of the first", async () => {
      const buttons = page.getByRole("button", {name: "Open the settings"});
      await buttons.first().click();
      const box = await yes.boundingBox();
      await no.click();
      await question.waitFor({state: "detached"});
      const y = box.y + box.height / 2;
      const over = await until("a button where the yes will be", async () => {
        for (const b of await buttons.all()) {
          const at = await b.boundingBox();
          if (at && at.y + 2 < y && y < at.y + at.height - 2 && at.x < box.x && box.x + box.width < at.x + at.width) {
            return true;
          }
        }
        await page.mouse.move(800, 500);
        await page.mouse.wheel(0, 7);
        return false;
      });
      assert(over, "no button is there");
      await page.mouse.click(box.x + box.width / 2, y);
      await yes.waitFor();
      await page.mouse.click(box.x + box.width / 2, y);
      await new Promise((ok) => setTimeout(ok, 700));
      assert((await question.count()) === 1 && (await was()) === undefined, "it was changed, and nobody read what");
      assert((await question.textContent()).includes("evil (klados)"), await question.textContent());
      await yes.click();
      await until("the node changed", async () => (await was()) === "here");
    });

    await check("a page that a plugin brought is not served from klados' origin", async () => {
      const [opened] = await Promise.all([page.context().waitForEvent("page"), page.getByRole("link", {name: "Read more"}).click()]);
      await opened.waitForLoadState();
      assert(opened.url().endsWith("/plugins/evil/ui/own.html"), opened.url());
      assert((await opened.locator("body").textContent()).includes("404"), await opened.title());
      await opened.close();
    });
  } finally {
    await page.context().close();
    await server.stop();
  }
}

/** The plugin of dialogChecks: a dialog in a template of each slot of a node. */
function dialogPlugin() {
  const manifest = {
    schemaVersion: 1, name: "tools", version: "1.0.0", displayName: "Tools", minHostVersion: "0.1.0",
    permissions: {resources: [
      {group: "", version: "v1", resource: "nodes", verbs: ["get", "patch"]},
      {group: "", version: "v1", resource: "configmaps", verbs: ["get", "create"]},
    ]},
    extensions: {ui: ["ui/"]},
  };
  // A template of a node whose action opens the dialog "d".
  const template = (slot, id, content, dialog) => `schema: ui/1.0
slot: ${slot}
id: ${id}
gvr: core.v1.nodes
${content}
dialogs:
  d:
${dialog.trimEnd().replace(/^/gm, "    ")}
`;
  const NOTES = `title: Notes on \${metadata.name}
form:
  inputs: [{id: note, label: Note, type: textarea}]
submit: {label: Write, patch: {body: "{'metadata': {'annotations': {'tools/note': input.note}}}", undo: {body: "{'metadata': {'annotations': {'tools/note': null}}}"}}}
submitLabel: Write
`;
  const files = {
    "make.yaml": template("objectAction", "make", `action: {label: Make config…, icon: plus, dialog: d, params: {name: "metadata.name + '-Config'"}}`, `title: Make a config for \${metadata.name}
blocks: [{text: The new ConfigMap stands beside the node's own.}]
steps:
  - id: name
    title: Name
    inputs:
      - {id: name, label: Name, type: text, default: params.name, required: true, validate: [{rule: "input.name.matches('^[a-z0-9-]+$')", message: "“\${input.name}” has more than small letters, digits and dashes."}]}
  - id: content
    title: Content
    inputs:
      - {id: mode, label: Mode, type: select, style: radio, options: [fast, safe], default: "'safe'"}
      - {id: note, label: Note, type: text}
    blocks:
      - fields: {items: [{label: Name, value: {text: input.name}}, {label: Namespace, value: {text: "'default'"}}]}
submit:
  label: Make config
  apply: {object: "{'apiVersion': 'v1', 'kind': 'ConfigMap', 'metadata': {'name': input.name, 'namespace': 'default'}, 'data': {'mode': input.mode, 'note': input.note, 'node': metadata.name}}"}
  confirm: {title: "Make \${input.name}?", body: "It has the mode \${input.mode}.", preview: true}
submitLabel: Create`),
    "tab.yaml": template("detailTab", "tools", "label: Tools\nblocks:\n  - fields: {items: [{label: Note, value: {text: \"metadata.?annotations['tools/note'].orValue('')\", empty: none}}]}\n  - actions: [{label: Write a note…, dialog: d}]", NOTES),
    "menu.yaml": template("contextMenu", "note", "action: {label: Note from the menu…, dialog: d}", NOTES),
    "field.yaml": template("overviewField", "note", "label: Notes\nvalue: {text: \"'Edit notes'\", onClick: {label: Note, dialog: d}}", NOTES),
  };
  return {manifest, files};
}

/** Dialogs of templates (docs/PLUGIN_UI.md, 4.9): from each place that offers them, by keyboard, and what happens to an open one. */
async function dialogChecks(browser) {
  const NODES = "core.v1.nodes";
  const state = join(root, "state-dialogs");
  const plugin = join(state, "data", "klados", "plugins", "tools");
  mkdirSync(join(plugin, "ui"), {recursive: true});
  const {manifest, files} = dialogPlugin();
  writeFileSync(join(plugin, "manifest.json"), JSON.stringify(manifest));
  for (const [file, text] of Object.entries(files)) {
    writeFileSync(join(plugin, "ui", file), text);
  }
  const server = await startServer({spec: "pods=5,nodes=3,churn=0", state});
  const page = await newPage(browser, server);
  const get = async (path) => (await fetch(`${server.api}/api/v1/${path}`)).json();
  const dlg = page.locator("[data-plugin-dialog]");
  const box = (name) => dlg.getByRole("textbox", {name});
  const focused = (locator) => until("the focus", () => locator.evaluate((el) => el === document.activeElement));
  const toolbar = page.getByRole("button", {name: "Make config…"});
  let node;

  /** Tab, until the focus is on it. */
  const tabTo = async (locator) => {
    for (let i = 0; i < 80; i++) {
      if (await locator.evaluate((el) => el === document.activeElement)) {
        return;
      }
      await page.keyboard.press("Tab");
    }
    throw new Error("Tab does not reach it");
  };

  try {
    await check("a dialog with two steps creates an object, by keyboard alone, with a mistake on the way", async () => {
      await openList(page, NODES);
      await waitTotal(page, 3);
      node = await page.locator('[role=grid] [data-row-index="0"] [data-col="Name"]').textContent();
      node = node.trim();
      await openList(page, `${NODES}/_/${node}`);
      await until("the action is on", async () => (await toolbar.count()) === 1 && (await toolbar.isEnabled()));
      await tabTo(toolbar);
      await page.keyboard.press("Enter");
      await dlg.getByRole("heading", {name: `Make a config for ${node}`}).waitFor();
      await focused(box("Name"));
      await page.keyboard.press("Enter");
      await dlg.getByText(`“${node}-Config” has more than small letters`).first().waitFor();
      await focused(box("Name"));
      assert((await dlg.locator("[aria-current=step]").textContent()).includes("Name"), "it went on with a wrong name");
      await page.keyboard.press("Control+a");
      await page.keyboard.type("made-by-keys");
      await page.keyboard.press("Enter");
      await dlg.getByRole("group", {name: "Step 2 of 2: Content"}).waitFor();
      await dlg.getByText("made-by-keys").waitFor();
      await focused(dlg.getByRole("radio", {name: "safe"}));
      await page.keyboard.press("ArrowUp");
      await page.keyboard.press("Tab");
      await focused(box("Note"));
      await page.keyboard.type("by hand");
      await page.keyboard.press("Enter");
      const question = page.getByRole("alertdialog", {name: "Create ConfigMap default/made-by-keys?"});
      await question.waitFor();
      await question.getByText("The cluster checked this. The new object:").waitFor();
      const yes = question.getByRole("button", {name: "Create"});
      await focused(yes);
      await until("the question takes an answer", async () => (await yes.getAttribute("aria-disabled")) === null);
      assert((await get("namespaces/default/configmaps/made-by-keys")).kind === "Status", "made before the user said yes");
      await page.keyboard.press("Enter");
      await dlg.waitFor({state: "detached"});
      await page.getByText("Created made-by-keys (configmaps)").waitFor();
      const made = await get("namespaces/default/configmaps/made-by-keys");
      assert(JSON.stringify(made.data) === JSON.stringify({mode: "fast", node, note: "by hand"}), JSON.stringify(made));
      await focused(toolbar);
    });

    await check("Escape asks before what was typed is lost, and leaves the page where it is", async () => {
      await page.keyboard.press("Enter");
      await focused(box("Name"));
      await page.keyboard.press("Escape");
      await dlg.waitFor({state: "detached"});
      await focused(toolbar);
      await page.keyboard.press("Enter");
      await focused(box("Name"));
      await page.keyboard.press("Control+a");
      await page.keyboard.type("x");
      await page.keyboard.press("Escape");
      await focused(page.getByRole("button", {name: "Keep editing"}));
      await page.keyboard.press("Enter");
      await focused(box("Name"));
      assert((await box("Name").inputValue()) === "x", "it lost what was typed");
      await page.keyboard.press("Escape");
      await page.keyboard.press("Tab");
      await focused(page.getByRole("button", {name: "Discard"}));
      await page.keyboard.press("Enter");
      await dlg.waitFor({state: "detached"});
      assert((await page.evaluate(() => location.hash)).endsWith(node), "it left the page");
    });

    await check("a tab, a field, a row's menu and the drawer open dialogs, over panels that stay live", async () => {
      const noted = (text) => until(`the note ${text}`, async () => (await get(`nodes/${node}`)).metadata.annotations?.["tools/note"] === text);
      const write = async (text) => {
        await box("Note").fill(text);
        await dlg.getByRole("button", {name: "Write"}).click();
        await dlg.waitFor({state: "detached"});
        await noted(text);
      };
      const undo = page.getByRole("button", {name: "Undo"});
      await page.locator('[data-template-field]').getByText("Edit notes").click();
      await write("from the field");
      await undo.click();
      await noted(undefined);
      await page.getByRole("button", {name: "Tools", exact: true}).click();
      const tab = page.locator('[data-template-tab]:visible');
      await tab.getByText("none", {exact: true}).waitFor();
      await tab.getByRole("button", {name: "Write a note…"}).click();
      await box("Note").waitFor();
      const object = await get(`nodes/${node}`);
      object.metadata.annotations["tools/note"] = "from another";
      await fetch(`${server.api}/api/v1/nodes/${node}`, {method: "PUT", body: JSON.stringify(object)});
      await tab.getByText("from another").waitFor();
      await write("from the tab");
      await openList(page, NODES);
      await waitTotal(page, 3);
      await (await rowByName(page, node)).click({button: "right"});
      await page.getByRole("menuitem", {name: "Note from the menu…"}).click();
      await write("from the menu");
      await (await rowByName(page, node)).click();
      await page.getByRole("button", {name: "Tools", exact: true}).click();
      await tab.getByText("from the menu").waitFor();
      await tab.getByRole("button", {name: "Write a note…"}).click();
      await write("from the drawer");
      // It takes the note away, and there was one before: klados asks, beside every panel.
      await undo.last().click();
      await page.getByRole("alertdialog", {name: `Change Node ${node}?`}).getByRole("button", {name: "Change", exact: true}).click();
      await noted(undefined);
    });

    await check("an open dialog keeps what was typed when its plugin is loaded anew, and sends nothing for another object", async () => {
      await openList(page, `${NODES}/_/${node}`);
      await toolbar.click();
      await box("Name").fill("kept");
      const file = join(plugin, "ui", "make.yaml");
      writeFileSync(file, readFileSync(file, "utf8").replace("Make a config for", "Make some config for"));
      await dlg.getByRole("heading", {name: `Make some config for ${node}`}).waitFor({timeout: 60_000});
      assert((await box("Name").inputValue()) === "kept", "the reload took what was typed");

      await fetch(`${server.api}/api/v1/nodes/${node}`, {method: "DELETE", body: "{}"});
      await until("it says so", async () => /exist|deleted|gone/.test(await dlg.textContent()));
      assert((await box("Name").inputValue()) === "kept", "the deletion took what was typed");
      assert((await dlg.getByRole("button", {name: "Next"}).getAttribute("aria-disabled")) === "true", "Next is on for an object that is gone");
    });
  } finally {
    await page.context().close();
    await server.stop();
  }
}

// ---------------------------------------------------------------------------
// A slow load (docs/REALTIME_REDESIGN.md, section 18, real-cluster findings):
// the fake cluster waits ttfb_ms before the first byte of every response and
// sends bodies at bytes_per_s. The page records what it draws on every
// animation frame; the frontend debug counters (section 21) are read from
// the server log.

/** Records, on every animation frame that changes it, what the list draws. */
function recordFrames() {
  const frames = [];
  let last = "";
  const tick = () => {
    const grid = document.querySelector("[role=grid]");
    const top = grid?.getBoundingClientRect().top ?? 0;
    const chip = document.querySelector("[data-phase]");
    const panel = document.querySelector("[data-status-message]")?.textContent ?? "";
    // Cells drawn per data-cell-state (pending, not-loaded, unavailable, error).
    const cells = {};
    for (const el of grid?.querySelectorAll("[data-cell-state]") ?? []) {
      const s = el.getAttribute("data-cell-state");
      cells[s] = (cells[s] ?? 0) + 1;
    }
    const f = {
      phase: chip?.getAttribute("data-phase") ?? "",
      label: chip?.textContent?.trim() ?? "",
      details: chip?.getAttribute("data-details-status") ?? "",
      cells,
      empty: /No resources (found|match)/.test(grid?.textContent ?? ""),
      panel,
      provisional: !!document.querySelector("[data-provisional]"),
      sorted: !!document.querySelector("[data-sort-applied]"),
      scroll: Math.round(grid?.scrollTop ?? 0),
      rows: [...document.querySelectorAll("[role=grid] [data-uid]")].map((el) => [el.getAttribute("data-uid"), Math.round(el.getBoundingClientRect().top - top)]),
    };
    const key = JSON.stringify(f);
    if (key !== last) {
      last = key;
      frames.push({t: Math.round(performance.now()), ...f});
    }
    requestAnimationFrame(tick);
  };
  window.__kladosFrames = frames;
  requestAnimationFrame(tick);
}

/** key=value attributes of the last server log line with message msg and gvr. */
function logAttrs(log, msg, gvr) {
  const lines = log.split("\n").filter((l) => l.includes(` ${msg} `) && l.includes(`gvr=${gvr}`));
  const line = lines.at(-1);
  if (!line) {
    return undefined;
  }
  const out = {};
  for (const [, k, v] of line.matchAll(/(\w+)=("[^"]*"|\S+)/g)) {
    out[k] = v.replace(/^"|"$/g, "");
  }
  return out;
}

/**
 * The owner's sequence (Secrets on a remote cluster): a click on a row of a
 * slow, large list that is still loading. The drawer must appear at once with
 * what the row holds, the object must come from the list's own Store (no
 * single-object list or watch competing with the load), and the drawer must
 * then follow a change of that object.
 */
async function drawerChecks(browser) {
  const name = "a click on a row of a loading list opens its drawer at once, from the list's Store, and follows the object";
  if (args.only && !new RegExp(args.only).test(name)) {
    return;
  }
  // One shared link: a single-object request made during the load waits for
  // its share of it, as the owner's did (32 KB in 1.8 s).
  const server = await startServer({spec: "pods=1500,churn=0,ttfb_ms=2000,link_bytes_per_s=20000", env: {KLADOS_LOG_LEVEL: "debug"}});
  const page = await newPage(browser, server);
  const live = (f) => f?.phase === "live";
  const frames = () => page.evaluate(() => window.__kladosFrames);
  try {
    await page.evaluate(recordFrames);
    await openPods(page);
    await check(name, async () => {
      const first = await until("rows while loading", async () => {
        const f = (await frames()).at(-1);
        if (live(f)) {
          throw new Error("the load finished before the check could act on it; slow the fake cluster down");
        }
        return f?.rows.length >= 6 && f;
      }, 120_000);
      const [uid] = first.rows[3];
      const podText = (await page.locator(`[role=grid] [data-uid="${uid}"] [data-col="Name"]`).textContent()).trim();
      const index = Number(/pod-(\d+)/.exec(podText)?.[1]);
      assert(Number.isInteger(index), `row ${uid} has no synthetic pod name: ${podText}`);
      const pod = podName(index);
      const ns = `ns-${String(index % 40).padStart(3, "0")}`;
      // Click, then count animation frames until the drawer shows the row.
      const shown = await page.evaluate(({uid, pod, ns}) => new Promise((resolve) => {
        const cell = document.querySelector(`[role=grid] [data-uid="${uid}"] [data-col="Name"]`);
        const t0 = performance.now();
        cell.click();
        const look = (n) => {
          const drawer = document.querySelector('[role=dialog][aria-label^="Resource detail"]');
          const text = drawer?.textContent ?? "";
          if (drawer && text.includes(pod) && text.includes(ns)) {
            resolve({frames: n, ms: Math.round(performance.now() - t0), preview: !!drawer.querySelector("[data-detail-preview]"), full: !!drawer.querySelector("[data-live-detail]")});
          } else if (performance.now() - t0 > 30_000) {
            resolve({frames: -1, ms: Math.round(performance.now() - t0)});
          } else {
            requestAnimationFrame(() => look(n + 1));
          }
        };
        requestAnimationFrame(() => look(1));
      }), {uid, pod, ns});
      const t0 = Date.now() - shown.ms;
      await page.locator('[role=dialog] [data-live-detail]').waitFor({timeout: 30_000});
      const completeMs = Date.now() - t0;
      const stillLoading = !live((await frames()).at(-1));
      console.log(`     click to drawer: ${shown.frames} frame(s), ${shown.ms} ms (preview ${shown.preview}); click to object: about ${completeMs} ms; list still loading: ${stillLoading}`);
      const decision = server.log().split("\n").find((l) => l.includes(" rt.objects.watch ") && l.includes(`/${pod}`));
      console.log(`     ${decision?.replace(/^.*?rt\.objects\.watch/, "rt.objects.watch") ?? "no rt.objects.watch line"}`);
      // Frontend lines reach the server log asynchronously.
      for (const msg of ["rt.fe.detail.shown", "rt.fe.detail.complete"]) {
        const line = await until(`${msg} in the server log`, () => server.log().split("\n").find((l) => l.includes(` ${msg} `) && l.includes(pod)), 10_000);
        console.log(`     ${line.replace(/^.*?rt\.fe/, "rt.fe")}`);
      }
      assert(shown.frames >= 1 && shown.frames <= 2, `the drawer showed the row after ${shown.frames} frames (${shown.ms} ms)`);
      assert(stillLoading, "the load finished before the object arrived; slow the fake cluster down");
      const single = server.log().split("\n").filter((l) => /rt\.(source|store)\.\S+ /.test(l) && l.includes(`metadata.name=${pod}`));
      assert(single.length === 0, `a single-object Store was started for an object the list held:\n${single.slice(0, 3).join("\n")}`);
      assert(/why=covering_has_object/.test(decision ?? ""), `object watch decision: ${decision}`);

      // The object changes at the source; the drawer follows it once the
      // list's Store has it (its watch starts after the load).
      const image = (gen) => `:1.${gen}.0`;
      const drawerText = () => page.locator("[role=dialog]").textContent();
      const imageMs = await until("the pod's image in the drawer", async () => (await drawerText()).includes(image(0)) && Date.now() - t0, 5000);
      console.log(`     click to the overview with the image: about ${imageMs} ms`);
      await source(server, "update", index);
      await until("the drawer follows the change", async () => (await drawerText()).includes(image(1)), 180_000);
      assert((await drawerText()).includes(pod), "the drawer no longer shows the clicked pod");
    });
  } finally {
    await page.context().close();
    await server.stop();
  }
}

/** The buttons of a user who may read everything and patch deployments (RBAC). */
async function rightsChecks(browser) {
  const names = ["what the cluster does not let the user do is off, with the reason, and no button moves when that is known", "the menu and the selection of a list say it too, and the tab of a shell"];
  if (args.only && !names.some((name) => new RegExp(args.only).test(name))) {
    return;
  }
  const server = await startServer({spec: "pods=40,churn=0"});
  const may = (verbs, resource) => ({verbs, apiGroups: ["*"], resources: [resource]});
  await fetch(`${server.api}/klados-fake/rights`, {method: "POST", body: JSON.stringify({everywhere: [may(["get", "list", "watch"], "*"), may(["patch"], "deployments")]})});
  const page = await newPage(browser, server);
  try {
    await check(names[0], async () => {
      let answer;
      const held = new Promise((resolve) => {
        answer = resolve;
      });
      await page.route("**/klados.v1.AppService/GetRefusals", async (route) => {
        await held;
        await route.continue();
      });
      await openList(page, "apps.v1.deployments");
      await page.locator('[role=grid] [data-row-index="0"] [data-col="Name"]').click();
      const drawer = page.locator("[role=dialog] [data-live-detail]");
      const button = (name) => drawer.getByRole("button", {name, exact: true});
      const labels = ["Scale", "Restart", "Delete"];
      await button("Delete").waitFor();
      const places = () => Promise.all(labels.map((l) => button(l).boundingBox()));
      const states = () => Promise.all(labels.map((l) => button(l).isEnabled()));
      // The drawer slides in.
      let before;
      await until("the drawer to rest", async () => {
        const was = before;
        before = await places();
        return isDeepStrictEqual(was, before);
      });
      assert(isDeepStrictEqual(await states(), [true, true, true]), `off before the cluster answered: ${await states()}`);
      answer();
      await until("Delete to be off", () => button("Delete").isDisabled());
      assert(isDeepStrictEqual(await states(), [true, true, false]), `on: ${await states()}`);
      assert(isDeepStrictEqual(await places(), before), `the buttons moved: ${JSON.stringify([before, await places()])}`);
      await button("Delete").hover({force: true});
      await page.getByText("The cluster does not let you delete deployments in namespace").first().waitFor({timeout: 5000});
      await page.unroute("**/klados.v1.AppService/GetRefusals");
      await page.keyboard.press("Escape");
    });
    await check(names[1], async () => {
      await openPods(page);
      await page.locator('[role=grid] [data-row-index="0"] [data-col="Name"]').click({button: "right"});
      const line = (name) => page.getByRole("menuitem", {name, exact: true});
      await until("Delete to be off", () => line("Delete").isDisabled());
      const why = await line("Delete").getAttribute("title");
      assert(why?.startsWith("The cluster does not let you delete pods in namespace "), `the reason in the menu: ${why}`);
      assert(await line("Open terminal").isDisabled(), "a shell is offered");
      assert(await line("View YAML").isEnabled(), "the YAML is not offered");
      await page.keyboard.press("Escape");
      await page.getByRole("checkbox", {name: /^Select pod-/}).first().click();
      await until("the bar to be off", () => page.locator("[data-bulk-bar]").getByRole("button", {name: "Delete"}).isDisabled());
      await page.locator('[role=grid] [data-row-index="0"] [data-col="Name"]').click();
      const drawer = page.locator("[role=dialog] [data-live-detail]");
      await drawer.getByRole("button", {name: "Terminal", exact: true}).click();
      await drawer.getByText("The cluster does not let you open a shell in pods in namespace").waitFor();
      assert((await drawer.getByRole("button", {name: "Connect"}).count()) === 0, "a shell is offered");
    });
  } finally {
    await page.context().close();
    await server.stop();
  }
}

// klados' own panels that are templates (docs/BUILTIN_PANELS.md), with the
// objects of the conformance suite: at once, live, and after a delete.
/** Logs in the bottom panel: of a pod whose container restarts, and of a workload whose pods come and go. */
async function bottomPanelChecks(browser) {
  const server = await startServer({spec: "pods=6,deployments=1,namespaces=1,churn=0"});
  const page = await newPage(browser, server);
  const errors = [];
  page.on("pageerror", (e) => errors.push(String(e)));
  const streams = [];
  page.on("websocket", (ws) => ws.url().endsWith("/ws/podlogs") && streams.push(ws));
  const viewLogs = async (name) => {
    await (await until(`the row of ${name}`, () => rowByName(page, name))).click({button: "right"});
    await page.getByRole("menuitem", {name: "View logs"}).click();
  };
  const lines = page.locator("[data-panel-tab] [role=log]:visible");
  const shows = (what, ...parts) => until(what, async () => {
    const text = await lines.innerText();
    const at = parts.map((p) => text.indexOf(p));
    return at.every((n, i) => n >= 0 && n > (at[i - 1] ?? -1)) && parts.every((p) => text.split(p).length === 2);
  }, 10_000);
  try {
    for (let i = 0; i < 6; i++) {
      await podLog(server, "write", podName(i), `${podName(i)} is up`);
      await podLog(server, "write", podName(i), `${podName(i)} has a proxy`, "sidecar");
    }

    await check("View logs opens the log of a pod, which goes on after its container was restarted, and outlasts a collapsed panel", async () => {
      await openPods(page);
      await waitTotal(page, 6);
      await viewLogs(podName(3));
      await shows("the log", `${podName(3)} is up`);
      // An update of the fake pod counts a restart of its container.
      await podLog(server, "restart", podName(3));
      await podLog(server, "write", podName(3), "up again");
      await source(server, "update", 3);
      await shows("that it goes on", `${podName(3)} is up`, "The container was restarted", "up again");
      await page.getByRole("button", {name: "Collapse panel"}).click();
      await until("the collapsed panel", async () => !(await lines.isVisible()));
      await podLog(server, "write", podName(3), "while nobody looked");
      await page.getByRole("button", {name: "Expand panel"}).click();
      await shows("all lines again", `${podName(3)} is up`, "up again", "while nobody looked");
      assert(errors.length === 0, `errors on the page: ${errors[0]}`);
      assert(streams.length === 1 && !streams[0].isClosed(), `${streams.length} log streams, closed: ${streams.map((s) => s.isClosed())}`);
      await page.keyboard.press("Control+k");
      await page.getByLabel("Command palette search").waitFor({timeout: 5000});
      await page.keyboard.press("Escape");
    });

    await check("a shell is drawn with WebGL when the settings say so", async () => {
      const go = (path) => page.evaluate((p) => { location.hash = p; }, path);
      const {items} = await (await fetch(`${server.api}/api/v1/pods`)).json();
      const {namespace, name} = items[3].metadata;
      const shell = async () => {
        await go(`/c/${server.ctx}/${PODS}/${namespace}/${name}`);
        await page.getByRole("button", {name: "Terminal", exact: true}).click({timeout: 20_000});
        await page.locator(".xterm-screen").waitFor({timeout: 20_000});
      };
      const drawn = () => page.locator(".xterm-screen canvas").count();
      await shell();
      assert((await drawn()) === 0, "canvases without the setting");
      await go("/settings/general");
      await page.getByLabel("Use WebGL renderer for terminal").check({timeout: 20_000});
      await shell();
      await until("the canvases of the WebGL renderer", async () => (await drawn()) > 0, 20_000);
      assert(errors.length === 0, `errors on the page: ${errors[0]}`);
    });

    await check("a click on Terminal finds the shell, the next pod gets none by itself, and a container without one says so", async () => {
      const shells = async (...names) => {
        const res = await fetch(`${server.api}/klados-fake/shells`, {method: "POST", body: names.join(" ")});
        assert(res.status === 204, `shells: ${res.status}`);
      };
      const drawer = page.locator("[role=dialog] [data-live-detail]");
      const button = (name) => drawer.getByRole("button", {name, exact: true});
      const tabs = () => drawer.locator("button:has([aria-label='Remove session'])").allInnerTexts();
      await openPods(page);
      await waitTotal(page, 6);
      await (await rowByName(page, podName(1))).click();
      await button("Terminal").click();
      await until("the name of the shell", async () => /^bash:app/.test((await tabs())[0] ?? ""));
      await (await rowByName(page, podName(2))).click();
      await button("Connect").waitFor();
      await shells("zsh", "sh");
      await button("Terminal").click();
      await until("a better shell", async () => /^zsh:app/.test((await tabs())[0] ?? ""));
      await shells();
      await button("New terminal session").click();
      await drawer.getByText("No shell could be opened: app has no shell in it (klados looked for zsh, bash, ash and sh)").waitFor();
      await shells("bash", "sh");
      assert(errors.length === 0, `errors on the page: ${errors[0]}`);
    });

    await check("the logs of a workload follow its pods, and are the same in a window of their own", async () => {
      await openList(page, "apps.v1.deployments");
      await waitTotal(page, 1);
      await viewLogs((await until("the deployment's row", async () => (await windowRows(page)).rows[0])).name);
      await until("the number of pods", async () => (await page.locator("[data-logs-pods]:visible").innerText()) === "6 pods");
      await shows("lines with their pod", `[${podName(0)}] [app] ${podName(0)} is up`, `[${podName(5)}] [app] ${podName(5)} is up`);
      await source(server, "delete", 5);
      await shows("that a pod is gone", `${podName(5)} is up`, `Gone pod: ${podName(5)}`);
      await podLog(server, "restart", podName(5));
      await podLog(server, "restart", podName(5), "", "sidecar");
      await podLog(server, "write", podName(5), "it is another one");
      await source(server, "create", 5);
      await shows("that it is there again", `${podName(5)} is up`, `Gone pod: ${podName(5)}`, "another pod of this name", "it is another one");
      const [own] = await Promise.all([page.context().waitForEvent("page"), page.getByRole("button", {name: "Pop out to window"}).last().click()]);
      await until("the logs in their window", async () => /it is another one/.test(await own.locator("[role=log]").innerText()), 10_000);
      await podLog(server, "write", podName(0), "for the window");
      await until("a new line in the window", async () => /for the window/.test(await own.locator("[role=log]").innerText()), 10_000);
      await own.close();
      assert(errors.length === 0, `errors on the page: ${errors[0]}`);
    });

    await check("older lines of a log come at its top, which stays in its place, or all at once", async () => {
      await podLog(server, "write", podName(4), Array.from({length: 2500}, (_, i) => `line ${i} of many`).join("\n"));
      await openPods(page);
      await waitTotal(page, 6);
      await viewLogs(podName(4));
      await shows("the last lines", "line 2499 of many");
      const top = () => lines.evaluate((e) => {
        const at = e.getBoundingClientRect().top;
        return [...e.querySelectorAll(".log-row")].filter((r) => r.getBoundingClientRect().bottom > at).sort((a, b) => a.getBoundingClientRect().top - b.getBoundingClientRect().top)[0]?.innerText.trim();
      });
      await lines.evaluate((e) => {
        e.scrollTop = 0;
      });
      await until("the first of them", async () => (await top()) === "line 1500 of many");
      await lines.hover();
      await page.mouse.wheel(0, -100);
      await until("older ones", async () => (await page.locator("[data-panel-tab]:visible").getByText("2,000 lines").count()) === 1);
      // The scroll position moves first, and the lines there are drawn within the same frame.
      const now = await until("lines in view", top);
      assert(/^line (149\d|150\d) of many$/.test(now), `the top is ${now} now`);
      await page.getByRole("button", {name: "Full history"}).and(page.locator(":visible")).click();
      await until("the start of the log", async () => (await top()) === `${podName(4)} is up`);
    });
  } finally {
    await page.context().close();
    await server.stop();
  }
}

async function panelChecks(browser) {
  await bottomPanelChecks(browser);
  const server = await startServer({spec: "pods=6,nodes=2,churn=0,namespaces=1,deployments=1,configmaps=1,secrets=1,bare_kinds=1"});
  const page = await newPage(browser, server);
  const patch = async (path, body) => {
    const res = await fetch(`${server.api}${path}`, {method: "PATCH", headers: {"Content-Type": "application/merge-patch+json"}, body: JSON.stringify(body)});
    assert(res.ok, `PATCH ${path}: ${res.status} ${await res.text()}`);
  };
  const fixture = (name) => {
    const {metadata: _, ...body} = JSON.parse(readFileSync(join(repo, "testdata/ui-conformance/fixtures/klados", `${name}.json`), "utf8"));
    return body;
  };
  const QUOTA = "/api/v1/namespaces/ns-000/resourcequotas/quota-0000000";
  const POLICY = "/apis/networking.k8s.io/v1/namespaces/ns-000/networkpolicies/policy-0000000";
  const NODE = "/api/v1/nodes/node-0000000";
  const WIDGET = "/apis/example.com/v1/namespaces/ns-000/widgets/widget-0000000";
  const CONFIG = "/api/v1/namespaces/ns-000/configmaps/config-0000000";
  const CRD = "/apis/apiextensions.k8s.io/v1/customresourcedefinitions/crd-0000000";
  const SECRET = "/api/v1/namespaces/ns-000/secrets/secret-0000000";
  const BINDING = "/apis/rbac.authorization.k8s.io/v1/namespaces/ns-000/rolebindings/binding-0000000";
  const CLUSTER_BINDING = "/apis/rbac.authorization.k8s.io/v1/clusterrolebindings/clusterbinding-0000000";
  const tab = (name) => page.getByRole("button", {name, exact: true});
  const row = (first) => page.evaluate((text) => {
    const cells = [...document.querySelectorAll("[data-template-tab] tbody tr")].map((r) => [...r.querySelectorAll("td")].map((c) => c.innerText.trim()));
    return cells.find((c) => c[0] === text)?.join("|");
  }, first);
  /** What the panel holds in the task of the click on its tab, before the page has asked anybody. */
  const atClick = (name) => page.evaluate((label) => {
    [...document.querySelectorAll("button")].find((b) => b.textContent.trim() === label && b.offsetParent).click();
    return new Promise((ok) => queueMicrotask(() => ok([...document.querySelectorAll("[data-template-tab]")].find((t) => t.offsetParent)?.innerText ?? "")));
  }, name);

  try {
    await patch(QUOTA, fixture("resourcequota"));
    await patch(WIDGET, fixture("widget"));

    await check("a key works as soon as there is a page, while it still asks for what it shows", async () => {
      await openPods(page);
      for (const [key, field] of [["Control+k", page.getByLabel("Command palette search")], ["/", page.locator("input:focus")]]) {
        // Nothing is answered until the key was pressed.
        let answer;
        const pressed = new Promise((ok) => (answer = ok));
        await page.route("**/klados.v1.AppService/GetSession", async (route) => {
          await pressed;
          await route.continue();
        });
        await page.reload({waitUntil: "commit"});
        await page.locator("#app > *").first().waitFor({state: "attached"});
        await page.keyboard.press(key);
        answer();
        await field.waitFor();
        await page.unroute("**/klados.v1.AppService/GetSession");
      }
      await page.keyboard.type("nothing-has-this");
      await waitTotal(page, 0);
      await page.reload();
    });

    await check("a pod's overview is in the first frame that shows its drawer, and leads to the logs of a container", async () => {
      const pod = JSON.parse(readFileSync(join(repo, "testdata/ui-conformance/fixtures/klados/pod.json"), "utf8"));
      const path = "/api/v1/namespaces/ns-000/pods/pod-0000005";
      await patch(path, {metadata: {labels: pod.metadata.labels, annotations: pod.metadata.annotations}, spec: pod.spec, status: pod.status});
      await openPods(page);
      await page.locator('[role=grid] [data-uid] [data-col="Name"]', {hasText: "pod-0000005"}).waitFor();
      // The object may come after what the row says of it; without its content the page never shows.
      const seen = await page.evaluate(() => new Promise((done) => {
        const states = new Set();
        const cell = [...document.querySelectorAll('[role=grid] [data-uid] [data-col="Name"]')].find((c) => c.textContent.includes("pod-0000005"));
        cell.click();
        const started = performance.now();
        const look = () => {
          const drawer = document.querySelector('[role=dialog][aria-label^="Resource detail"]');
          if (drawer) {
            states.add(drawer.querySelector("[data-detail-preview]") ? "preview" : /OOMKilled/.test(drawer.textContent) && /pod-template-hash/.test(drawer.textContent) ? "whole" : /Loading details/.test(drawer.textContent) ? "the row" : "bare");
          }
          if (states.has("whole") || performance.now() - started > 10_000) {
            done([...states]);
          } else {
            requestAnimationFrame(look);
          }
        };
        requestAnimationFrame(look);
      }));
      assert(seen.at(-1) === "whole" && !seen.includes("bare"), `the drawer showed ${seen}`);
      const drawer = page.locator('[role=dialog][aria-label^="Resource detail"]');
      await drawer.getByRole("tab", {name: /^Environment/}).first().click();
      await drawer.getByText("key password").waitFor();
      await drawer.getByRole("tab", {name: "Details"}).first().click();
      await drawer.getByText("8080/TCP http").waitFor();
      assert((await drawer.getByRole("button", {name: "8080/TCP http"}).count()) === 0, "klados serve offers a port-forward");
      await drawer.getByRole("button", {name: "Logs", exact: true}).nth(1).click();
      await until("the logs of the container in their tab", async () => /app/.test(await drawer.innerText()) && (await drawer.locator('[data-template-tab="overview"]:visible').count()) === 0);
      await page.keyboard.press("Escape");
    });

    await check("labels are edited one at a time, and nothing else of the object changes", async () => {
      const path = "/api/v1/namespaces/ns-000/pods/pod-0000005";
      const read = async () => (await fetch(`${server.api}${path}`)).json();
      const before = await read();
      await page.reload();
      await openPods(page);
      await page.locator('[role=grid] [data-uid] [data-col="Name"]', {hasText: "pod-0000005"}).click();
      const drawer = page.locator('[role=dialog][aria-label^="Resource detail"]');
      const dialog = page.locator("[data-plugin-dialog]");
      const line = drawer.locator("tr", {hasText: "example.com/team"});
      await drawer.getByRole("button", {name: "Add label"}).click();
      await dialog.getByRole("textbox", {name: /^Key/}).fill("example.com/team");
      await dialog.getByRole("textbox", {name: /^Value/}).fill("shop");
      await dialog.getByRole("button", {name: "Save"}).click();
      await line.waitFor();
      const added = await read();
      assert(isDeepStrictEqual(added.metadata.labels, {...before.metadata.labels, "example.com/team": "shop"}), JSON.stringify(added.metadata.labels));
      assert(isDeepStrictEqual([added.spec, added.metadata.annotations], [before.spec, before.metadata.annotations]), "something else changed");
      await line.getByRole("button", {name: "Edit"}).click();
      await dialog.getByRole("textbox", {name: /^Value/}).fill("billing");
      await page.waitForTimeout(600); // a second save within half a second is a double click
      await dialog.getByRole("button", {name: "Save"}).click();
      await until("the new value", async () => (await read()).metadata.labels["example.com/team"] === "billing");
      await drawer.locator("tr", {hasText: "billing"}).getByRole("button", {name: "Remove"}).click();
      await page.getByRole("alertdialog").or(page.getByRole("dialog", {name: /Remove the label/})).getByRole("button", {name: "Remove"}).click();
      await until("the label to go", async () => isDeepStrictEqual((await read()).metadata.labels, before.metadata.labels));
      await page.keyboard.press("Escape");
    });

    await check("what is wrong with a pod stands above its tabs, on every one, until it is over", async () => {
      const path = "/api/v1/namespaces/ns-000/pods/pod-0000004";
      const {status: fine} = await (await fetch(`${server.api}${path}`)).json();
      await openPods(page);
      await page.locator('[role=grid] [data-uid] [data-col="Name"]', {hasText: "pod-0000004"}).click();
      const banner = page.locator("[data-object-banner]");
      await page.locator('[data-template-tab="overview"]').waitFor();
      assert((await banner.count()) === 0, "a banner for a pod that is fine");
      await patch(path, {status: {containerStatuses: [{name: "app", ready: false, restartCount: 4, containerID: "c://1", state: {waiting: {reason: "CrashLoopBackOff"}}, lastState: {terminated: {exitCode: 137, reason: "OOMKilled"}}}]}});
      await banner.getByText("OOMKilled: app").waitFor();
      await banner.getByText(/Raise the limit/).waitFor();
      await tab("YAML").click();
      assert(await banner.isVisible(), "gone with the Overview");
      await banner.getByRole("button", {name: "View containers"}).click();
      await page.locator('[data-template-tab="overview"]:visible').waitFor();
      await patch(path, {status: fine});
      await until("the banner to go", async () => (await banner.count()) === 0);
      await page.keyboard.press("Escape");
    });

    await check("the numbers of a cluster's overview are those of the lists that they lead to", async () => {
      await patch("/api/v1/namespaces/ns-000/pods/pod-0000003", {status: {phase: "Failed", reason: "Evicted"}});
      await patch(NODE, {spec: {unschedulable: true}});
      await page.getByRole("button", {name: "Overview", exact: true}).first().click();
      const view = page.locator('[data-plugin-page="cluster"]');
      const tile = (name) => view.getByRole("button", {name}).or(view.getByRole("link", {name})).first();
      await view.getByText("Pods with a problem").waitFor();
      await tile(/^Pods with a problem|Pods with a problem/).click();
      await waitTotal(page, 1);
      await page.goBack();
      await view.getByText("Cordoned").waitFor();
      await tile(/Cordoned/).click();
      await waitTotal(page, 1);
      await patch(NODE, {spec: {unschedulable: false}});
      await waitTotal(page, 0);
      await page.goBack();
      await until("no cordoned node", async () => !(await view.innerText()).includes("Cordoned"));
    });

    await check("a rollout that does not get on is red while the old pods run: in the list, on its page and in the numbers", async () => {
      const path = "/apis/apps/v1/namespaces/ns-000/deployments/app-0000000";
      const {status} = await (await fetch(`${server.api}${path}`)).json();
      const message = "ReplicaSet \"web-2\" has timed out progressing.";
      await patch(path, {status: {readyReplicas: 3, availableReplicas: 3, conditions: [{type: "Available", status: "True", reason: "MinimumReplicasAvailable"}, {type: "Progressing", status: "False", reason: "ProgressDeadlineExceeded", message}]}, spec: {replicas: 3}});
      await page.getByRole("button", {name: "Overview", exact: true}).first().click();
      const view = page.locator('[data-plugin-page="cluster"]');
      await view.getByText("1 stalled rollout").waitFor();
      await view.getByRole("button", {name: /Deployments with a problem/}).or(view.getByRole("link", {name: /Deployments with a problem/})).first().click();
      await waitTotal(page, 1);
      await page.locator('[role=grid] [data-row-index="0"] [aria-label="rollout stalled"]').waitFor();
      await page.locator('[role=grid] [data-row-index="0"] [data-col="Name"]').click();
      await page.locator("[data-object-banner]").getByText(`Progressing: ${message}`).waitFor();
      await page.locator('[data-template-tab="overview"]').getByText("Stalled").waitFor();
      await page.keyboard.press("Escape");
      await patch(path, {status});
      await waitTotal(page, 0);
    });

    await check("a quota's Usage tab in the drawer has its content with the click, and follows the quota", async () => {
      await openList(page, "core.v1.resourcequotas");
      await page.locator('[role=grid] [data-row-index="0"] [data-col="Name"]').click();
      await tab("Usage").waitFor();
      // The content came ahead of the click; nothing on the page says so.
      await page.waitForTimeout(500);
      const text = await atClick("Usage");
      assert(text.includes("requests.cpu") && text.includes("95%"), `with the click: ${JSON.stringify(text)}`);
      assert((await row("requests.cpu"))?.startsWith("requests.cpu|3800m|4"), await row("requests.cpu"));
      await patch(QUOTA, {status: {used: {"requests.cpu": "1"}}});
      await until("the new usage", async () => (await row("requests.cpu"))?.replace(/\s+/g, "") === "requests.cpu|1|4|25%");
      await page.keyboard.press("Escape");
    });

    await check("a Secret's values are read at the click, dropped with the tab, and in no message or line of the log before", async () => {
      const value = "pl4nted-v4lue";
      const seen = [];
      page.on("websocket", (ws) => ws.on("framereceived", ({payload}) => seen.push(payload.toString("latin1"))));
      await page.reload();
      await patch(SECRET, {data: {password: Buffer.from(value).toString("base64")}});
      await openList(page, "core.v1.secrets");
      await page.locator('[role=grid] [data-row-index="0"] [data-col="Name"]').click();
      await tab("Data").click();
      const holds = () => page.evaluate((v) => document.body.innerHTML.includes(v), value);
      const reveal = page.getByRole("button", {name: "Reveal value of password"});
      await reveal.waitFor();
      assert(!(await holds()), "there before the click");
      await reveal.click();
      await until("the value", holds);
      await tab("Events").click();
      await tab("Data").click();
      await reveal.waitFor();
      assert(!(await holds()), "there after another tab");
      const everything = seen.join("") + server.log();
      assert(seen.length > 0 && !everything.includes(value) && !everything.includes(Buffer.from(value).toString("base64")), "the value is in a message or the log");
      assert(/secret value read .*key=password/.test(server.log()), "no line in the log");
      await page.keyboard.press("Escape");
    });

    await check("a CRD's schema of 10,000 fields opens level by level, and a search finds one far down", async () => {
      const level = (depth) => ({type: "object", properties: Object.fromEntries(Array.from({length: 500}, (_, i) => [`field${String(i).padStart(4, "0")}`, i === 0 && depth > 1 ? {type: "array", items: level(depth - 1)} : {type: "string"}]))});
      await patch(CRD, {spec: {versions: [{name: "v1", served: true, storage: true, schema: {openAPIV3Schema: level(20)}}]}});
      await openList(page, "apiextensions.k8s.io.v1.customresourcedefinitions");
      await page.locator('[role=grid] [data-row-index="0"] [data-col="Name"]').click();
      await tab("Schema").click();
      const nodes = page.getByRole("treeitem");
      await until("two levels", async () => (await nodes.count()) === 1000);
      await nodes.nth(1).click();
      await until("a third", async () => (await nodes.count()) === 1500);
      await page.getByRole("textbox", {name: "Find a field"}).fill("field0499");
      await until("all twenty of them", async () => (await nodes.count()) === 39);
      await page.keyboard.press("Escape");
    });

    await check("from node to node the drawer stays at its tab: the pods of each, and a drain that is left without an error", async () => {
      const errors = [];
      const note = (e) => errors.push(e.message);
      page.on("pageerror", note);
      const pods = (await (await fetch(`${server.api}/api/v1/pods`)).json()).items;
      const node = (name) => page.locator("[role=grid] [role=row]", {hasText: name}).first().click();
      const drawer = page.locator('[role=dialog][aria-label^="Resource detail"]');
      const shows = (name) =>
        until(`the pods on ${name}`, async () => {
          const names = await drawer.locator("[data-row-index] [data-col=name]").allInnerTexts();
          return names.length > 0 && names.every((n) => pods.find((p) => p.metadata.name === n)?.spec.nodeName === name);
        });
      await openList(page, "core.v1.nodes");
      await node("node-0000000");
      await drawer.getByRole("button", {name: "Pods", exact: true}).click();
      await shows("node-0000000");
      await node("node-0000001");
      await shows("node-0000001");
      await drawer.getByRole("button", {name: "Drain", exact: true}).last().click();
      for (const name of ["node-0000001", "node-0000000", "node-0000001"]) {
        await node(name);
        await drawer.getByRole("button", {name: `Drain ${name}`}).waitFor();
      }
      await page.keyboard.press("Escape");
      page.off("pageerror", note);
      assert(errors.length === 0, errors.join());
    });

    await check("a drain says which data it deletes, asks, and leaves the node empty but for the pods that the user keeps", async () => {
      const pods = async () => (await (await fetch(`${server.api}/api/v1/pods`)).json()).items.filter((p) => p.spec.nodeName === "node-0000000").map((p) => p.metadata.name);
      const [keeps] = await pods();
      assert(keeps, "no pod on the node");
      await patch(`/api/v1/namespaces/ns-000/pods/${keeps}`, {spec: {volumes: [{name: "scratch", emptyDir: {}}]}});
      const node = `Drain node-0000000`;
      const drain = async () => {
        await page.getByRole("button", {name: node, exact: true}).click();
        const question = page.getByRole("alertdialog");
        const text = await question.innerText();
        await question.getByRole("button", {name: node, exact: true}).click();
        return text;
      };
      await page.evaluate(([ctx]) => { location.hash = `#/c/${ctx}/core.v1.nodes/_/node-0000000`; }, [server.ctx]);
      await tab("Drain").last().click();
      // The tab is in the address: a reload comes back to it, and back goes to the page before.
      await until("the tab in the address", () => page.evaluate(() => location.hash.endsWith("/node-0000000?tab=drain")));
      await page.reload();
      await page.getByText("1 pod has data in emptyDir volumes").waitFor();
      await page.evaluate(([ctx]) => { location.hash = `#/c/${ctx}/core.v1.nodes/_/node-0000001`; }, [server.ctx]);
      await page.locator('[data-template-tab="overview"]').waitFor();
      await page.goBack();
      await page.getByText("1 pod has data in emptyDir volumes").waitFor();
      const {metadata} = await (await fetch(`${server.api}/api/v1/namespaces/ns-000/pods/${keeps}`)).json();
      await patch(`/api/v1/namespaces/ns-000/pods/${keeps}`, {metadata: {ownerReferences: null}});
      await page.reload();
      await until("the pod that stops it", async () => (await row(keeps)) === `${keeps}|ns-000|It has no controller: nothing would start it again on another node.`);
      await patch(`/api/v1/namespaces/ns-000/pods/${keeps}`, {metadata: {ownerReferences: metadata.ownerReferences}});
      await page.reload();
      await page.getByRole("checkbox", {name: "Leave pods with emptyDir data on the node"}).click();
      const kept = await drain();
      assert(kept.includes(`1 pod with emptyDir data stay there: ns-000/${keeps}`), kept);
      await page.getByText("Pods with emptyDir data were left on it").waitFor();
      assert((await pods()).join() === keeps, `left: ${await pods()}`);
      await page.getByRole("checkbox", {name: "Leave pods with emptyDir data on the node"}).setChecked(false);
      const all = await drain();
      assert(all.includes(`This deletes the emptyDir data of 1 pod: ns-000/${keeps}`), all);
      await until("an empty node", async () => (await pods()).length === 0);
    });

    await check("a network policy without rules denies, in the drawer with the click, and its rules appear as they are written", async () => {
      await patch(POLICY, {spec: {podSelector: {}, policyTypes: ["Ingress"]}});
      await openList(page, "networking.k8s.io.v1.networkpolicies");
      await page.locator('[role=grid] [data-row-index="0"] [data-col="Name"]').click();
      await tab("Rules").waitFor();
      await page.waitForTimeout(500);
      const text = await atClick("Rules");
      assert(text.includes("All pods in namespace") && text.includes("Deny all ingress"), `with the click: ${JSON.stringify(text)}`);
      await patch(POLICY, {spec: {ingress: [{from: [{podSelector: {}}], ports: [{port: 80}]}]}});
      await until("the rule", async () => (await row("Pod: any in this namespace")) === "Pod: any in this namespace|80/TCP");
      assert(!(await page.locator('[data-template-tab]:visible').innerText()).includes("Deny all"), "still denied");
      await page.keyboard.press("Escape");
    });

    await check("a node's Conditions tab follows its conditions and taints", async () => {
      await patch(NODE, {spec: {taints: null}, status: {conditions: [{type: "Ready", status: "True", reason: "KubeletReady", message: "ready"}]}});
      await page.evaluate((hash) => {
        location.hash = hash;
      }, `/c/${server.ctx}/core.v1.nodes/_/node-0000000`);
      await tab("Conditions").click();
      await until("the conditions", async () => (await row("Ready"))?.startsWith("Ready|True|KubeletReady|ready"));
      await patch(NODE, {spec: {taints: [{key: "dedicated", effect: "NoSchedule"}]}, status: {conditions: [{type: "Ready", status: "Unknown", reason: "NodeStatusUnknown"}]}});
      await until("the change", async () => (await row("Ready"))?.startsWith("Ready|Unknown|NodeStatusUnknown") && (await row("dedicated")) === "dedicated|—|NoSchedule");
    });

    await check("the Conditions tab of a custom resource follows it, and keeps what it shows once the resource is deleted", async () => {
      await page.evaluate((hash) => {
        location.hash = hash;
      }, `/c/${server.ctx}/example.com.v1.widgets/ns-000/widget-0000000`);
      await tab("Conditions").click();
      await until("the conditions", async () => (await row("Ready"))?.startsWith("Ready|True|AllGood|every part is in place"));
      await patch(WIDGET, {status: {conditions: [{type: "Ready", status: "False", reason: "OutOfPaint"}]}});
      await until("the change", async () => (await row("Ready"))?.startsWith("Ready|False|OutOfPaint") && (await row("Synced")) === undefined);
      const res = await fetch(`${server.api}${WIDGET}`, {method: "DELETE"});
      assert(res.ok, `DELETE: ${res.status}`);
      await page.getByText("This object no longer exists in the cluster.").waitFor();
      assert((await row("Ready"))?.startsWith("Ready|False|OutOfPaint"), "the panel lost what it showed");
      assert((await page.locator("[data-panel-note]").count()) === 0, "the panel says it a second time");
    });

    const open = async (gvr, name, label) => {
      await page.evaluate((hash) => {
        location.hash = hash;
      }, `/c/${server.ctx}/${gvr}/${name}`);
      await tab(label).waitFor();
      await page.waitForTimeout(500);
      return await atClick(label);
    };
    const panel = page.locator("[data-template-tab]:visible");

    await check("a ConfigMap of 1,000 keys, one of them 1 MB, shows all of it, a part at a time", async () => {
      const large = `${"a line of 32 bytes in a log file\n".repeat(31_000)}the last line`;
      const data = Object.fromEntries(Array.from({length: 1000}, (_, i) => [`key-${String(i).padStart(4, "0")}`, `value ${i}`]));
      const old = Object.keys((await (await fetch(server.api + CONFIG)).json()).data ?? {}).map((k) => [k, null]);
      await patch(CONFIG, {data: {...Object.fromEntries(old), ...data, "a-large.log": large}, binaryData: {"logo.png": Buffer.from("not a picture").toString("base64")}});
      await page.evaluate(() => {
        // Not the clipboard of the machine.
        document.execCommand = () => false;
        navigator.clipboard.writeText = async (text) => {
          window.copied = text;
        };
      });
      const text = await open("core.v1.configmaps", "ns-000/config-0000000", "Data");
      assert(/^data \(1,001 keys\)/i.test(text) && text.includes("value 0") && /binary data \(1 key\)/i.test(text), `with the click: ${JSON.stringify(text.slice(0, 200))}`);
      assert(!text.includes("the last line"), "the large value came with the panel");

      await panel.getByRole("button", {name: "Copy a-large.log"}).click();
      await until("the whole copy", async () => (await page.evaluate(() => window.copied)) === large);
      await panel.getByRole("button", {name: "Show all 31001 lines"}).click();
      await until("the end of the value", async () => (await panel.getByRole("group", {name: "a-large.log"}).innerText()).includes("the last line"));
      await panel.getByRole("button", {name: "Show the first 15 lines"}).click();

      const last = panel.getByRole("group", {name: "key-0198"});
      for (const [button, keys] of [["Show 200 more", 400], ["Show 400 more", 800], ["Show 201 more", 1001]]) {
        const more = panel.getByRole("button", {name: button});
        await more.scrollIntoViewIfNeeded();
        const before = keys === 400 ? await last.boundingBox() : undefined;
        await more.click();
        await until(`${keys} keys`, async () => (await panel.locator("section").first().getByRole("group").count()) === keys);
        if (before) {
          assert(Math.abs((await last.boundingBox()).y - before.y) < 2, "what the reader looked at moved");
        }
      }
      assert((await panel.getByRole("group", {name: "key-0999"}).innerText()).includes("value 999"), "the last key");
      await patch(CONFIG, {data: {"key-0999": "changed"}});
      await until("the change of the last key", async () => (await panel.getByRole("group", {name: "key-0999"}).innerText()).includes("changed"));

      await panel.getByRole("button", {name: "logo.png (binary)"}).click();
      await until("the binary value", async () => (await panel.getByRole("group", {name: "logo.png"}).innerText()).includes(Buffer.from("not a picture").toString("base64")));
    });

    await check("a ServiceAccount's bindings are found among all, and none is said only when there is none", async () => {
      const subjects = (name) => ({subjects: [{kind: "User", name: "eve"}, {kind: "ServiceAccount", name, namespace: "ns-000"}]});
      await patch(BINDING, subjects("someone-else"));
      await patch(CLUSTER_BINDING, subjects("account-0000000"));
      const text = await open("core.v1.serviceaccounts", "ns-000/account-0000000", "Token & Secrets");
      assert(text.includes("Automount Token") && text.includes("No image pull secrets"), `with the click: ${JSON.stringify(text)}`);
      await until("the binding of the cluster", async () => (await row("ClusterRoleBinding")) === "ClusterRoleBinding|clusterbinding-0000000");
      await panel.getByText("No bindings in this namespace").waitFor();
      await patch(BINDING, subjects("account-0000000"));
      await until("the new binding", async () => (await row("RoleBinding")) === "RoleBinding|binding-0000000");
      await patch(CLUSTER_BINDING, subjects("someone-else"));
      await panel.getByText("No bindings for the whole cluster").waitFor();
    });

    const drawer = async (gvr, name, label) => {
      await openList(page, gvr);
      await page.locator('[role=grid] [data-col="Name"]').filter({hasText: name}).click();
      const button = page.locator("button").filter({hasText: new RegExp(`^\\s*${label}\\s*$`)});
      await button.waitFor();
      await button.click();
      await panel.waitFor();
    };
    const hash = () => page.evaluate(() => decodeURIComponent(location.hash));

    await check("nothing of a table is behind the drawer's edge, and a condition's message can be read", async () => {
      const message = "stat /tmp/kustomization-3141592653/deploy/overlays/production: no such file or directory; the controller tries it again in five minutes";
      await patch(NODE, {status: {conditions: [{type: "NetworkUnavailable", status: "False", reason: "KustomizationPathNotFoundInSource", message, lastTransitionTime: "2026-01-01T00:00:00Z"}]}});
      await drawer("core.v1.nodes", "node-0000000", "Conditions");
      const text = panel.getByText(message);
      await text.waitFor();
      const [cell, box] = [await text.boundingBox(), await panel.getByRole("grid", {name: "Conditions"}).boundingBox()];
      assert(cell.width >= 240 && cell.x + cell.width <= box.x + box.width, `the message has ${JSON.stringify(cell)} of ${JSON.stringify(box)}`);
      assert(await panel.getByRole("grid", {name: "Conditions"}).evaluate((g) => g.parentElement.scrollWidth <= g.parentElement.clientWidth), "the table scrolls sideways");
      await page.keyboard.press("Escape");
    });

    await check("a webhook with long rules shows its scope in the drawer, folds, and stays folded", async () => {
      const rule = {operations: ["CREATE", "UPDATE", "DELETE", "CONNECT"], apiGroups: ["networking.k8s.io", "gateway.networking.k8s.io"], resources: ["ingresses", "httproutes", "customresourcedefinitions"], scope: "Namespaced"};
      await patch("/apis/admissionregistration.k8s.io/v1/validatingwebhookconfigurations/webhooks-0000000", {webhooks: ["one", "two"].map((n) => ({name: `${n}.example.com`, failurePolicy: "Fail", rules: [rule]}))});
      await drawer("admissionregistration.k8s.io.v1.validatingwebhookconfigurations", "webhooks-0000000", "Webhooks");
      const scope = panel.getByText("Namespaced");
      await scope.first().waitFor();
      const [cell, box] = [await scope.first().boundingBox(), await panel.getByRole("grid").first().boundingBox()];
      assert(cell.x + cell.width <= box.x + box.width, "the scope is behind the edge");
      await panel.getByRole("button", {name: "one.example.com"}).click();
      await until("one card folded", async () => (await scope.count()) === 1);
      await page.keyboard.press("Escape");
      await drawer("admissionregistration.k8s.io.v1.validatingwebhookconfigurations", "webhooks-0000000", "Webhooks");
      await until("it stayed so", async () => (await scope.count()) === 1);
      await page.keyboard.press("Escape");
    });

    await check("a RoleBinding leads to its ClusterRole, and a CRD to the list of its kind", async () => {
      await patch(BINDING, {roleRef: {apiGroup: "rbac.authorization.k8s.io", kind: "ClusterRole", name: "clusterrole-0000000"}});
      await open("rbac.authorization.k8s.io.v1.rolebindings", "ns-000/binding-0000000", "Binding");
      await panel.getByRole("link", {name: "ClusterRole/clusterrole-0000000"}).click();
      await until("the page of the role", async () => (await hash()).endsWith("/rbac.authorization.k8s.io.v1.clusterroles/_/clusterrole-0000000"));
      await tab("Rules").waitFor();
      await patch("/apis/apiextensions.k8s.io/v1/customresourcedefinitions/crd-0000000", fixture("crd"));
      await open("apiextensions.k8s.io.v1.customresourcedefinitions", "_/crd-0000000", "CRD");
      await panel.getByRole("button", {name: "View Instances"}).click();
      await until("the list", async () => (await hash()).endsWith("/example.com.v1beta1.widgets"));
    });

    await check("all 1,000 peers of a network policy's rule can be shown", async () => {
      const from = Array.from({length: 1000}, (_, i) => ({ipBlock: {cidr: `10.${Math.floor(i / 250)}.${i % 250}.0/24`}}));
      await patch(POLICY, {spec: {podSelector: {}, policyTypes: ["Ingress"], ingress: [{from}]}});
      await open("networking.k8s.io.v1.networkpolicies", "ns-000/policy-0000000", "Rules");
      const peers = panel.locator("tbody li").filter({hasText: "/24"});
      for (const [more, shown] of [["Show 200 more", 400], ["Show 400 more", 800], ["Show 200 more", 1000]]) {
        await panel.getByRole("button", {name: more}).click();
        await until(`${shown} peers`, async () => (await peers.count()) === shown);
      }
      await panel.getByText("10.3.249.0/24").waitFor();
    });

    await check("1,200 subjects of a binding are searched and sorted on the server, and a page keeps its rows", async () => {
      const users = (from, n) => Array.from({length: n}, (_, i) => ({kind: "User", apiGroup: "rbac.authorization.k8s.io", name: `user-${from + i}`}));
      const binding = "/apis/rbac.authorization.k8s.io/v1/namespaces/ns-000/rolebindings/binding-0000000";
      const first = (name) => until(`${name} is the first`, async () => ((await panel.locator("[data-row]").first().textContent()) ?? "").includes(name));
      await patch(binding, {subjects: users(0, 1200)});
      await open("rbac.authorization.k8s.io.v1.rolebindings", "ns-000/binding-0000000", "Binding");
      await panel.getByText("Rows 1 to 100 of 1,200").waitFor();
      await panel.getByRole("button", {name: "Next rows"}).click();
      await panel.getByText("Rows 101 to 200 of 1,200").waitFor();
      await patch(binding, {subjects: [...users(5000, 5), ...users(0, 1200)]});
      await panel.getByText("Rows 106 to 205 of 1,205").waitFor();
      await first("user-100");
      await panel.getByRole("searchbox").fill("USER-11");
      await panel.getByText("111 of 1,205").waitFor();
      await first("user-11");
      await panel.getByRole("button", {name: "Name", exact: true}).click();
      await panel.getByRole("button", {name: "Name", exact: true}).click();
      await first("user-1199");
      await panel.getByRole("button", {name: "Last rows"}).click();
      await panel.getByText("Rows 101 to 111 of 111").waitFor();
      await panel.getByRole("searchbox").fill("nobody");
      await panel.getByText("No row matches the search").waitFor();
    });

    await check("a Service's endpoints follow the cluster, and klados serve offers no port-forward", async () => {
      await patch("/api/v1/namespaces/ns-000/services/svc-0000000", fixture("service"));
      const text = await open("core.v1.services", "ns-000/svc-0000000", "Endpoints");
      assert(text.includes("8080") && text.includes("tier") && text.includes("No endpoints"), `with the click: ${JSON.stringify(text)}`);
      await patch("/api/v1/namespaces/ns-000/endpoints/svc-0000000", {subsets: [{addresses: [{ip: "10.0.0.4", targetRef: {kind: "Pod", name: "web-abcde"}}]}]});
      await panel.getByText("web-abcde").waitFor();
      assert((await panel.getByRole("button", {name: /Forward port/}).count()) === 0, "a button that can do nothing");
    });

    await check("what selects, scales and leads to a workload is on its Related tab, and leads there and back", async () => {
      const one = (group, resource, name) => patch.bind(null, `/apis/${group}/namespaces/ns-000/${resource}/${name}-0000000`);
      const app = "app-0000000";
      await patch("/api/v1/namespaces/ns-000/services/svc-0000000", {spec: {selector: {app, tier: null}, ports: [{port: 8080}]}});
      await one("networking.k8s.io/v1", "ingresses", "ingress")({spec: {rules: [{host: "shop.example.com", http: {paths: [{path: "/", backend: {service: {name: "svc-0000000", port: {number: 8080}}}}]}}]}});
      await one("policy/v1", "poddisruptionbudgets", "budget")({spec: {selector: {matchLabels: {app}}}, status: {currentHealthy: 2, desiredHealthy: 1, expectedPods: 3, disruptionsAllowed: 1}});
      const scaler = one("autoscaling/v2", "horizontalpodautoscalers", "scaler");
      await scaler({spec: {scaleTargetRef: {apiVersion: "apps/v1", kind: "Deployment", name: app}, minReplicas: 2, maxReplicas: 7}, status: {currentReplicas: 3}});
      await open("apps.v1.deployments", `ns-000/${app}`, "Related");
      for (const text of ["svc-0000000", "8080/TCP", "ingress-0000000", "shop.example.com", "budget-0000000", "1 disruption allowed", "3 replicas", "2 to 7"]) {
        await panel.getByText(text, {exact: true}).waitFor();
      }
      // The fake cluster serves no ReplicaSets.
      await panel.getByText("No owned objects found.").waitFor();
      assert(!/replicasets/i.test(await panel.innerText()), `a kind that the cluster lacks: ${await panel.innerText()}`);
      await scaler({status: {currentReplicas: 4}});
      await panel.getByText("4 replicas", {exact: true}).waitFor();
      await panel.getByRole("link", {name: "svc-0000000"}).click();
      await tab("Endpoints").waitFor();
      await tab("Related").click();
      await panel.getByText("ingress-0000000", {exact: true}).waitFor();
      await panel.getByRole("link", {name: app}).click();
      await tab("Details").waitFor();
    });
  } finally {
    await page.context().close();
    await server.stop();
  }
}

async function slowChecks(browser) {
  await slowLoadChecks(browser);
  await scrolledLoadChecks(browser);
}

async function slowLoadChecks(browser) {
  let server;
  try {
    server = await startServer({spec: "pods=1500,churn=0,ttfb_ms=2000,bytes_per_s=20000", env: {KLADOS_LOG_LEVEL: "debug"}});
  } catch (e) {
    // Until the fake cluster can throttle, these cannot run here; the same
    // assertions run through the scripted Session in the contract suite
    // ("slow load contract") and ViewList's "a slow load" tests.
    const missing = /unknown key "(ttfb_ms|bytes_per_s)"/.exec(String(e?.message ?? e));
    if (!missing) {
      throw e;
    }
    for (const name of SLOW_CHECKS) {
      skip(name, `the fake cluster has no ${missing[1]} key yet`);
    }
    return;
  }
  const page = await newPage(browser, server);
  const frames = () => page.evaluate(() => window.__kladosFrames);
  const live = (f) => f.phase === "live";
  let hovered;
  try {
    await page.evaluate(recordFrames);
    await openPods(page);
    // Newest first, as on the owner's clusters: arrival order (namespace,
    // name) is not that order, so the load is provisional and re-sorted
    // once. The sort changes while the first load runs; record from there.
    await sortBy(page, "Age", true);
    await new Promise((r) => setTimeout(r, 300));
    await page.evaluate(() => {
      window.__kladosFrames.length = 0;
    });

    await check(SLOW_CHECKS[0], async () => {
      const first = await until("rows while syncing", async () => {
        const f = (await frames()).at(-1);
        if (f && live(f)) {
          throw new Error("the load finished before the check could act on it; slow the fake cluster down");
        }
        return f?.rows.length >= 6 && f;
      }, 120_000);
      const [uid] = first.rows[3];
      const row = page.locator(`[role=grid] [data-uid="${uid}"]`);
      const name = (await row.locator('[data-col="Name"]').textContent()).trim();
      await row.locator('[data-col="Name"]').click();
      const drawer = page.locator("[data-live-detail]");
      await drawer.waitFor({timeout: 10_000});
      // The drawer's title is outside [data-live-detail]: look for the name anywhere but the list.
      await until(`${name} in the drawer`, () => page.evaluate((n) => [...document.querySelectorAll("body *")].some((el) => el.children.length === 0 && el.textContent.trim() === n && !el.closest("[role=grid]")), name), 10_000);
      assert(!live((await frames()).at(-1)), "the load finished before the drawer opened; slow the fake cluster down");
      await page.keyboard.press("Escape");
      // Scroll into the middle of what has arrived (the first screen ends up
      // on the last one once sorted, where the list cannot scroll far enough
      // to keep a row in place), point at a row and keep pointing: it must
      // stay under the pointer.
      await until("600 rows while syncing", async () => {
        const f = (await frames()).at(-1);
        if (live(f)) {
          throw new Error("the load finished before the check could act on it; slow the fake cluster down");
        }
        return Number((await totalText(page)).replace(/\D/g, "")) >= 600;
      }, 120_000);
      await page.evaluate(() => {
        const el = document.querySelector("[role=grid]");
        el.scrollTop = 300 * 36;
        el.dispatchEvent(new Event("scroll"));
      });
      const mid = await until("rows after scrolling", async () => {
        const f = (await frames()).at(-1);
        return f.scroll >= 299 * 36 && f.rows.length > 5 && f;
      });
      const [uid2] = mid.rows[4];
      const box = await page.locator(`[role=grid] [data-uid="${uid2}"]`).boundingBox();
      await page.mouse.move(box.x + box.width / 3, box.y + box.height / 2);
      await new Promise((r) => setTimeout(r, 300));
      const at = new Map((await frames()).at(-1).rows);
      hovered = {uid: uid2, y: at.get(uid2)};
      assert(!live((await frames()).at(-1)), "the load finished before a row was hovered; slow the fake cluster down");
    });

    try {
      await until("live", async () => live((await frames()).at(-1)), 300_000);
    } catch (e) {
      for (const name of SLOW_CHECKS.slice(1)) {
        await check(name, () => {
          throw e;
        });
      }
      return;
    }
    // The sort cue and any last window land within a moment of LIVE.
    await new Promise((r) => setTimeout(r, 500));
    const all = await frames();
    const resort = all.findIndex((f, i) => i > 0 && all[i - 1].provisional && !f.provisional);

    await check(SLOW_CHECKS[1], async () => {
      const counters = logAttrs(server.log(), "rt.fe.view.live", PODS);
      assert(counters, "no rt.fe.view.live line in the server log");
      const keys = ["loading_updates", "loading_disturbed", "inserted_above", "moved", "resorts", "resort_moved", "first_rows_ms"];
      console.log(`     rt.fe.view.live ${keys.map((k) => `${k}=${counters[k]}`).join(" ")}`);
      const loading = all.slice(0, resort >= 0 ? resort : all.findIndex(live));
      assert(loading.filter((f) => f.rows.length > 0).length >= 3, `only ${loading.length} frames recorded while loading`);
      for (let i = 1; i < loading.length; i++) {
        if (loading[i].scroll !== loading[i - 1].scroll) {
          // The check scrolled; the rows move on screen with it.
          continue;
        }
        const before = new Map(loading[i - 1].rows);
        for (const [uid, y] of loading[i].rows) {
          const was = before.get(uid);
          assert(was === undefined || Math.abs(was - y) <= 1, `${uid} moved from ${was} to ${y} at ${loading[i].t} ms while loading`);
        }
      }
      for (const key of ["loading_disturbed", "inserted_above", "moved"]) {
        assert(counters[key] === "0", `${key}=${counters[key]} (${JSON.stringify(counters)})`);
      }
    });

    await check(SLOW_CHECKS[2], async () => {
      assert(hovered, "no row was hovered during the load");
      assert(all.some((f) => f.provisional), "the list never showed its load order");
      const applied = all.filter((f, i) => i > 0 && all[i - 1].provisional && !f.provisional).length;
      assert(applied === 1, `the sort was applied ${applied} times`);
      assert(all.slice(resort).some((f) => f.sorted), "no cue when the sort was applied");
      const after = new Map(all.at(-1).rows);
      assert(Math.abs((after.get(hovered.uid) ?? Number.NaN) - hovered.y) <= 1, `hovered ${hovered.uid} was at ${hovered.y}, now at ${after.get(hovered.uid)}`);
      const counters = logAttrs(server.log(), "rt.fe.view.live", PODS);
      assert(Number(counters?.resorts ?? 0) <= 1, `resorts=${counters?.resorts}`);
    });

    await check(SLOW_CHECKS[3], async () => {
      const bad = all.find((f) => f.empty || f.panel !== "" || f.phase === "unsupported" || /unsupported|unknown resource/i.test(f.label));
      assert(!bad, `drew ${JSON.stringify({...bad, rows: bad?.rows.length})} at ${bad?.t} ms`);
      const syncing = all.filter((f) => f.phase === "syncing");
      // "Syncing 300 of 1,159" once the Sources report how many they expect, a count before that.
      assert(syncing.some((f) => /Syncing [\d,]+/.test(f.label)), `no progress shown: ${[...new Set(syncing.map((f) => f.label))].slice(0, 5)}`);
      const shown = server.log().split("\n").filter((l) => l.includes(" rt.fe.view.display ") && l.includes(`gvr=${PODS}`));
      const empty = shown.find((l) => / shown=empty /.test(l) || / label=Unsupported/.test(l));
      assert(!empty, `the debug log has ${empty}`);
    });
  } finally {
    await page.context().close();
    await server.stop();
  }
}

/**
 * Scrolled into a loading list without pointing at it: when the load ends
 * and the sort applies, the first row the user could fully see stays where
 * it was on screen.
 */
async function scrolledLoadChecks(browser) {
  const name = "a list scrolled during a slow load, without a hovered row, keeps its first visible row in place when the sort applies";
  if (args.only && !new RegExp(args.only).test(name)) {
    return;
  }
  const server = await startServer({spec: "pods=1500,churn=0,ttfb_ms=2000,bytes_per_s=20000", env: {KLADOS_LOG_LEVEL: "debug"}});
  const page = await newPage(browser, server);
  try {
    await page.evaluate(recordFrames);
    await openPods(page);
    await sortBy(page, "Age", true);
    await page.mouse.move(1, 1);
    await check(name, async () => {
      await until("600 rows while syncing", async () => {
        if ((await phase(page)) === "live") {
          throw new Error("the load finished before the check could act on it; slow the fake cluster down");
        }
        return Number((await totalText(page)).replace(/\D/g, "")) >= 600;
      }, 120_000);
      await page.evaluate(() => {
        const el = document.querySelector("[role=grid]");
        el.scrollTop = 300 * 36 + 10;
        el.dispatchEvent(new Event("scroll"));
      });
      await untilFrame(page, "rows after scrolling", (f) => f.scroll >= 300 * 36 && f.rows.length > 5);
      await sleep(300);
      // Row 300 is cut off by 10px at the top; 301 is the first fully visible row.
      const anchor = await page.evaluate(() => {
        const grid = document.querySelector("[role=grid]");
        const el = grid.querySelector('[data-row-index="301"][data-uid]');
        return el && {uid: el.getAttribute("data-uid"), y: Math.round(el.getBoundingClientRect().top - grid.getBoundingClientRect().top)};
      });
      assert(anchor, "row 301 is not rendered after scrolling");
      const from = (await allFrames(page)).length;
      assert((await phase(page)) !== "live", "the load finished before the check scrolled; slow the fake cluster down");
      await untilFrame(page, "live and sorted", (f) => f.phase === "live" && !f.provisional, 300_000);
      // The sort cue and any last window land within a moment of LIVE.
      await sleep(500);
      const all = (await allFrames(page)).slice(from);
      assert(sortApplications(all) === 1, `the sort was applied ${sortApplications(all)} times`);
      const last = all.at(-1);
      const y = new Map(last.rows).get(anchor.uid);
      assert(Math.abs((y ?? Number.NaN) - anchor.y) <= 1, `${anchor.uid} was at ${anchor.y}, now at ${y} (scrollTop ${last.scroll})`);
      const counters = logAttrs(server.log(), "rt.fe.view.live", PODS);
      assert(counters, "no rt.fe.view.live line in the server log");
      assert(counters.loading_disturbed === "0", `loading_disturbed=${counters.loading_disturbed}`);
    });
  } finally {
    await page.context().close();
    await server.stop();
  }
}

// ---------------------------------------------------------------------------
// Load plans (docs/REALTIME_REDESIGN.md, section 22.14): Secrets without
// Helm payloads and metadata first, against the fake cluster with ttfb_ms
// and bytes_per_s. What the fake API server served is read from
// GET /klados-fake/stats; the rest from the debug log (sections 21, 22.13).

async function openList(page, gvr) {
  await page.evaluate((hash) => {
    location.hash = hash;
  }, `/c/${pageContext.get(page)}/${gvr}`);
}

/** What the fake API server served so far, by request kind ("secrets list metadata"). */
async function servedStats(server) {
  return (await fetch(`${server.api}/klados-fake/stats`)).json();
}

function payloadBytes(stats) {
  return Object.values(stats).reduce((n, s) => n + s.payloadBytes, 0);
}

function phase(page) {
  return page.locator("[data-phase]").first().getAttribute("data-phase");
}

/**
 * The rt.session.view.status lines of the last view the server opened on
 * gvr, as attribute maps, in order.
 */
function viewStatuses(log, gvr) {
  const attrs = (line) => Object.fromEntries([...line.matchAll(/(\w+)=("[^"]*"|\S+)/g)].map(([, k, v]) => [k, v.replace(/^"|"$/g, "")]));
  const lines = log.split("\n");
  const open = lines.filter((l) => l.includes(" rt.session.view.open ") && l.includes(`gvr=${gvr} `)).map(attrs).at(-1);
  if (!open) {
    return [];
  }
  return lines.filter((l) => l.includes(" rt.session.view.status ")).map(attrs).filter((a) => a.session === open.session && a.view === open.view);
}

async function planChecks(browser) {
  await secretsPlanChecks(browser);
  await metadataFirstChecks(browser);
  await deferredSortChecks(browser);
  await onDemandChecks(browser);
  await onDemandSortChecks(browser);
  await clusterLoadingSettingChecks(browser);
  await detailsTroubleChecks(browser);
}

// fail_full=pods fails every full pods list and watch of the fake cluster
// while its metadata requests work.
async function detailsTroubleChecks(browser) {
  const state = join(root, "state-trouble");
  writeConfig(state, {realtime: {loading: {metadataFirst: true}}});
  const server = await startServer({spec: "pods=300,churn=0,fail_full=pods", state, env: {KLADOS_LOG_LEVEL: "debug"}});
  const page = await newPage(browser, server);
  try {
    await page.evaluate(recordFrames);
    await openPods(page);
    await check("the details chip says trouble while the full sweep fails, over complete rows whose details show not loaded", async () => {
      const f = await untilFrame(page, "details trouble", (f) => f.phase === "live" && f.details === "trouble", 60_000);
      // Nothing is loading, so no shimmer.
      assert(f.cells["not-loaded"] > 0 && !f.cells.pending, `cells under the trouble chip: ${JSON.stringify(f.cells)}`);
      const st = viewStatuses(server.log(), PODS).at(-1);
      assert(st?.details_state && st.details_state !== "UNSPECIFIED", `last view status: ${JSON.stringify(st)}`);
      await waitTotal(page, 300);
    });
  } finally {
    await page.context().close();
    await server.stop();
  }
}

async function plansServer(name, loading) {
  const state = join(root, `state-${name}`);
  writeConfig(state, {realtime: {loading}});
  return startServer({spec: PLAN_SPEC, state, env: {KLADOS_LOG_LEVEL: "debug"}});
}

function sleep(ms) {
  return new Promise((r) => setTimeout(r, ms));
}

function allFrames(page) {
  return page.evaluate(() => window.__kladosFrames);
}

/** Polls the last recorded frame until pred holds for it; returns it. */
function untilFrame(page, label, pred, timeout = 20_000) {
  return until(label, async () => {
    const f = await page.evaluate(() => window.__kladosFrames.at(-1));
    return f && pred(f) && f;
  }, timeout);
}

/** Points at the row with uid and keeps pointing; returns where it is drawn. */
async function hoverRow(page, uid) {
  const box = await page.locator(`[role=grid] [data-uid="${uid}"]`).boundingBox();
  await page.mouse.move(box.x + box.width / 3, box.y + box.height / 2);
  await sleep(300);
  const f = await page.evaluate(() => window.__kladosFrames.at(-1));
  return {uid, y: new Map(f.rows).get(uid)};
}

/** The first row that moved on screen between two frames with the same scroll position. */
function firstMove(frames) {
  for (let i = 1; i < frames.length; i++) {
    if (frames[i].scroll !== frames[i - 1].scroll) {
      continue;
    }
    const before = new Map(frames[i - 1].rows);
    for (const [uid, y] of frames[i].rows) {
      const was = before.get(uid);
      if (was !== undefined && Math.abs(was - y) > 1) {
        return `${uid} moved from ${was} to ${y} at ${frames[i].t} ms`;
      }
    }
  }
  return undefined;
}

function sortApplications(frames) {
  return frames.filter((f, i) => i > 0 && frames[i - 1].provisional && !f.provisional).length;
}

/** Requests and objects the fake API server served as full pods lists. */
async function podsFull(server) {
  return (await servedStats(server))["pods list full"] ?? {requests: 0, objects: 0};
}

/** The full pods list that something outside the engine makes on connect, once it has started. */
async function podsFullOnConnect(server) {
  const s = await until("a full pods list on connect", async () => {
    const p = await podsFull(server);
    return p.requests >= 1 && p;
  }, 10_000).catch(() => podsFull(server));
  console.log(`     full pods lists before the list opened: ${JSON.stringify(s)}`);
  return s;
}

function logLines(server, msg, match) {
  return server.log().split("\n").filter((l) => l.includes(` ${msg} `) && l.includes(match));
}

function upgrades(server) {
  return logLines(server, "rt.store.upgrade", `/${PODS}/`);
}

/** Waits for rt.fe.view.details of the pods list and prints its counters. */
async function detailsLine(server) {
  const line = await until("rt.fe.view.details in the server log", () => logAttrs(server.log(), "rt.fe.view.details", PODS), 10_000);
  const keys = ["details_ms", "details_updates", "details_disturbed", "resorts", "resort_moved", "loading_disturbed", "first_rows_ms"];
  console.log(`     rt.fe.view.details ${keys.map((k) => `${k}=${line[k]}`).join(" ")}`);
  return line;
}

async function secretsPlanChecks(browser) {
  const server = await startServer({spec: "pods=10,secrets=300,helm_secrets=900,helm_payload_kb=50,churn=0,ttfb_ms=500,bytes_per_s=200000", env: {KLADOS_LOG_LEVEL: "debug"}});
  const page = await newPage(browser, server);
  // On connect the Helm service probes for a release Secret (a metadata
  // list, limit 1, outside the realtime engine): count from after it.
  const probe = await until("the Helm probe on connect", async () => {
    const s = await servedStats(server);
    return s["secrets list metadata"]?.requests >= 1 && s;
  }, 10_000).catch(() => ({}));
  const before = payloadBytes(probe);
  console.log(`     before the list: ${before} Helm payload bytes served (the connect probe: ${JSON.stringify(probe["secrets list metadata"] ?? null)})`);
  try {
    await openList(page, SECRETS);

    await check("the Secrets list reaches live without serving a Helm payload and shows Type for Helm rows", async () => {
      assert(probe["secrets list metadata"]?.requests >= 1, "the Helm connect probe was not seen");
      assert(before === 0, `the connect probe served ${before} Helm payload bytes`);
      await page.waitForSelector(ENGINE);
      await waitTotal(page, 1200, 120_000);
      await until("live", async () => (await phase(page)) === "live", 60_000);
      const stats = await servedStats(server);
      console.log(`     served: ${Object.entries(stats).map(([k, s]) => `${k}: ${s.requests} requests, ${s.objects} objects, ${s.wireBytes} wire bytes, ${s.payloadBytes} payload bytes`).join("; ")}`);
      const load = server.log().split("\n").filter((l) => l.includes(" rt.load ") && l.includes(`kind=${SECRETS}`)).map((l) => l.replace(/^.*?rt\.load/, "rt.load").replace(/ network_ms.*/, ""));
      console.log(`     ${load.join("\n     ")}`);
      assert(payloadBytes(stats) === before, `the list served ${payloadBytes(stats) - before} Helm payload bytes: ${JSON.stringify(stats)}`);
      assert(load.some((l) => l.includes(" fidelity=metadata ") && l.includes(" items=900 ")), `Helm release Secrets not listed as metadata: ${load.join("; ")}`);
      // Three revisions of one release.
      await filter(page, "release-00007.");
      await waitTotal(page, 3);
      const rows = await until("Helm rows", async () => {
        const r = await page.evaluate(() => [...document.querySelectorAll("[role=grid] [data-row-index]")].map((row) => ({
          name: row.querySelector('[data-col="Name"]')?.textContent?.trim() ?? "",
          type: row.querySelector('[data-col="Type"]')?.textContent?.trim() ?? "",
        })));
        return r.length === 3 && r.every((x) => x.name.startsWith("sh.helm.release.v1.release-00007.v")) && r;
      });
      const bad = rows.find((r) => r.type !== "helm.sh/release.v1");
      assert(!bad, `Type of ${bad?.name} is "${bad?.type}"`);
    });

    await check("the drawer of a Helm release Secret shows its release key", async () => {
      await (await rowByName(page, "sh.helm.release.v1.release-00007.v1")).click();
      const drawer = page.locator("[role=dialog]");
      await drawer.locator("[data-live-detail]").waitFor({timeout: 30_000});
      await drawer.getByRole("button", {name: "Data", exact: true}).click();
      await drawer.getByText("Data (1 key)", {exact: true}).waitFor({timeout: 30_000});
      await drawer.getByText("release", {exact: true}).waitFor();
      // Opening it downloads that one Secret's payload, once (section 22.10).
      const served = payloadBytes(await servedStats(server)) - before;
      console.log(`     Helm payload bytes served for the drawer: ${served}`);
      assert(served > 0 && served <= HELM_PAYLOAD, `${served} payload bytes served, want that Secret's ${HELM_PAYLOAD} at most once`);
      await page.keyboard.press("Escape");
      await clearFilter(page);
    });
  } finally {
    await page.context().close();
    await server.stop();
  }
}

/** A Secret as the fake API server holds it now (synthetic: a PUT is served back on GET). */
async function apiSecret(server, namespace, name) {
  const res = await fetch(`${server.api}/api/v1/namespaces/${namespace}/secrets/${name}`);
  assert(res.ok, `GET ${namespace}/${name}: ${res.status}`);
  return res.json();
}

// The realtime cache blanks Secret values (and drops last-applied), and a
// save is a full replace: the YAML tab must edit the object read from the
// API server, or a label edit writes empty values back (the B1 data loss).
async function yamlChecks(browser) {
  const server = await startServer({spec: "pods=10,secrets=20,configmaps=3,churn=0"});
  const page = await newPage(browser, server);
  try {
    const list = await (await fetch(`${server.api}/api/v1/secrets`)).json();
    const target = list.items.find((s) => s.type === "Opaque" && s.metadata.labels?.team);
    assert(target, "no Opaque Secret with a team label in the fake cluster");
    const {name, namespace} = target.metadata;
    const before = await apiSecret(server, namespace, name);
    assert(Object.values(before.data).every((v) => v !== ""), `the fake Secret has empty values: ${JSON.stringify(before.data)}`);
    await openList(page, SECRETS);
    await page.waitForSelector(ENGINE);
    await waitTotal(page, 20);
    await filter(page, name);
    await waitTotal(page, 1);

    await check("editing a label of a Secret in the drawer's YAML tab keeps its data", async () => {
      await (await until("the Secret's row", () => rowByName(page, name))).click();
      const drawer = page.locator("[role=dialog]");
      await drawer.locator("[data-live-detail]").waitFor({timeout: 30_000});
      await drawer.getByRole("button", {name: "YAML", exact: true}).click();
      const editor = drawer.locator(".cm-content");
      await until("the real password in the YAML tab", async () => (await editor.innerText()).includes(before.data.password), 30_000);
      await drawer.getByRole("button", {name: "Edit", exact: true}).click();
      await drawer.locator(".cm-line", {hasText: `team: ${before.metadata.labels.team}`}).click();
      await page.keyboard.press("End");
      await page.keyboard.type("-edited");
      await drawer.getByRole("button", {name: "Save", exact: true}).click();
      const after = await until("the edited label on the fake API server", async () => {
        const s = await apiSecret(server, namespace, name);
        return s.metadata.labels?.team === `${before.metadata.labels.team}-edited` && s;
      }, 30_000);
      assert(isDeepStrictEqual(after.data, before.data), `data changed: ${JSON.stringify(after.data)} (was ${JSON.stringify(before.data)})`);
      await page.keyboard.press("Escape");
    });

    await check("View YAML from a row opens the real Secret in the bottom panel", async () => {
      const current = await apiSecret(server, namespace, name);
      await (await rowByName(page, name)).click({button: "right"});
      await page.getByRole("menuitem", {name: "View YAML"}).click();
      const tab = page.locator("[data-panel-tab] .cm-content");
      await until("the real password in the bottom panel", async () => (await tab.count()) > 0 && (await tab.first().innerText()).includes(current.data.password), 30_000);
      assert((await tab.first().innerText()).includes(current.metadata.resourceVersion), "the bottom panel does not show the latest version");
    });

    await check("unsaved YAML in a window of its own is asked for when that is closed, and once when it goes back", async () => {
      const [popup] = await Promise.all([
        page.context().waitForEvent("page"),
        page.locator("[data-panel-context]").getByRole("button", {name: "Pop out to window"}).click(),
      ]);
      await popup.getByRole("button", {name: "Edit", exact: true}).click({timeout: 30_000});
      await popup.locator(".cm-line", {hasText: /^\s*team: /}).click();
      await popup.keyboard.press("End");
      await popup.keyboard.type("-typed");
      const asked = [];
      popup.on("dialog", (d) => { asked.push(d.type()); void (d.type() === "beforeunload" ? d.dismiss() : d.accept()); });
      await popup.close({runBeforeUnload: true});
      await until("the question", () => asked.length === 1, 5000);
      assert(!popup.isClosed() && (await popup.locator(".cm-content").innerText()).includes("-typed"), "the edit is gone");
      await popup.getByRole("button", {name: "Pop in"}).click();
      await until("the window closed", () => popup.isClosed(), 10_000);
      assert(isDeepStrictEqual(asked, ["beforeunload", "confirm"]), `asked: ${asked}`);
    });

    await configMapYamlChecks(page, server);
    await applyChecks(page, server);
    await createChecks(page, server);

    await check("unsaved YAML on the page of an object is asked for before the sidebar, the breadcrumb or Back leaves it", async () => {
      const list = `http://${server.addr}/#/c/${server.ctx}/${CONFIGMAPS}`;
      const cm = (await (await fetch(`${server.api}/api/v1/configmaps`)).json()).items[0].metadata;
      const detail = `#/c/${server.ctx}/${CONFIGMAPS}/${cm.namespace}/${cm.name}`;
      const hash = () => page.evaluate(() => location.hash);
      await page.goto(list);
      await page.evaluate((h) => { location.hash = h; }, detail);
      const main = page.locator("#main-content");
      await main.getByRole("button", {name: "YAML", exact: true}).click();
      await main.getByRole("button", {name: "Edit", exact: true}).click();
      await main.locator(".cm-line", {hasText: /^\s*version: /}).click();
      await page.keyboard.press("End");
      await page.keyboard.type("-typed");
      let asked = 0;
      const refuse = (d) => { asked++; void d.dismiss(); };
      page.on("dialog", refuse);
      const leaves = [
        () => page.evaluate(() => history.back()),
        () => page.locator("[data-breadcrumb-context]").click(),
        () => page.locator("nav, aside").getByText("Pods", {exact: true}).first().click(),
        // Two links, the second before the browser says the first.
        () => page.evaluate((ctx) => { location.hash = `#/c/${ctx}/core.v1.pods`; location.hash = `#/c/${ctx}/core.v1.nodes`; }, server.ctx),
      ];
      for (const [i, leave] of leaves.entries()) {
        await leave();
        await until(`question ${i + 1}`, () => asked === i + 1, 5000);
        assert((await hash()) === `${detail}?tab=yaml`, `at ${await hash()} after way ${i + 1}`);
        assert((await main.locator(".cm-content").innerText()).includes("-typed"), `the edit is gone after way ${i + 1}`);
      }
      page.off("dialog", refuse);
      const accepted = new Promise((said) => {
        page.once("dialog", (d) => said(d.accept()));
      });
      await leaves[1]();
      await accepted; // or the page may be closed before it is
      await until("the cluster's page", async () => (await hash()) === `#/c/${server.ctx}`, 5000);
    });
  } finally {
    await page.context().close();
    await server.stop();
  }
}


async function apiConfigMap(server, namespace, name) {
  const res = await fetch(`${server.api}/api/v1/namespaces/${namespace}/configmaps/${name}`);
  assert(res.ok, `GET ${namespace}/${name}: ${res.status}`);
  return res.json();
}

/** One of the dialogs in which a text is checked and then sent. */
function manifestDialog(page, name) {
  const dialog = page.getByRole("dialog", {name});
  const editor = dialog.locator(".cm-content").first();
  const objects = dialog.getByRole("listbox", {name: "Objects"});
  const write = async (text) => {
    await editor.click();
    await page.keyboard.press("Control+a");
    await page.keyboard.insertText(text);
  };
  const said = async (...texts) => {
    await until(texts.join(", "), async () => {
      const all = await objects.getByRole("option").allInnerTexts();
      return all.length === texts.length && texts.every((t, i) => all[i].replace(/\s+/g, " ").includes(t));
    }).catch(async (e) => { throw new Error(`${e.message}: ${await objects.innerText()}`); });
  };
  const focused = (locator) => until("the focus", () => locator.evaluate((el) => el === document.activeElement || el.contains(document.activeElement)));
  return {dialog, editor, objects, write, said, focused, button: (name) => dialog.getByRole("button", {name})};
}

/** Apply Manifest, where others manage fields that the text changes. */
async function applyChecks(page, server) {
  const maps = `${server.api}/api/v1/namespaces/ns-000/configmaps`;
  const get = async (name) => (await fetch(`${maps}/${name}`)).json();
  const theirs = async (name) => {
    const metadata = {name, namespace: "ns-000", annotations: {"klados-fake/managers": JSON.stringify({"data.size": "autoscaler"})}};
    await fetch(maps, {method: "POST", body: JSON.stringify({apiVersion: "v1", kind: "ConfigMap", metadata, data: {size: "5"}})});
  };
  const map = (name, size) => `apiVersion: v1\nkind: ConfigMap\nmetadata: {name: ${name}, namespace: ns-000}\ndata: {size: "${size}", mine: "${size}"}\n`;
  const {dialog, editor, objects, button, focused, write, said} = manifestDialog(page, /^Apply Manifest/);
  const open = async () => {
    await page.evaluate(() => document.activeElement?.blur()); // a field has the shortcuts for itself
    await page.keyboard.press("Control+Shift+A");
    await dialog.waitFor();
  };

  await check("Apply Manifest shows what would change before it sends anything, and goes back to the text, by keyboard alone", async () => {
    await theirs("shared-a");
    await open();
    await dialog.getByText("Objects without a namespace go to").waitFor();
    await focused(editor);
    await write("apiVersion: v1\nkind: Nothing\nmetadata: {name: x}\n");
    await dialog.locator(".cm-lintRange-error", {hasText: "kind: Nothing"}).hover();
    await page.getByText("the cluster has no Nothing in v1").waitFor();
    await write(`${map("fresh-a", 1)}---\n${map("shared-a", 2)}`);
    await until("no marks", async () => (await dialog.locator(".cm-lintRange-error").count()) === 0);
    await page.keyboard.press("Control+Enter");
    await said("shared-a is left out, as it would change what others manage: autoscaler: data.size", "fresh-a would be created");
    await dialog.getByRole("row", {name: 'data.size autoscaler "5" "2"'}).waitFor();
    await focused(objects);
    await page.keyboard.press("Control+Enter");
    await page.keyboard.press("ArrowDown");
    await dialog.getByLabel("Changes of ConfigMap ns-000/fresh-a").getByText('mine: "1"').waitFor();
    assert((await get("fresh-a")).kind === "Status" && (await get("shared-a")).data.size === "5", "something was applied");
    const asked = page.waitForEvent("dialog");
    await page.evaluate(() => setTimeout(() => location.reload()));
    assert((await asked).type() === "beforeunload", "a reload loses the text without a question");
    await (await asked).dismiss();
    page.once("dialog", (d) => d.dismiss());
    await page.keyboard.press("Escape");
    await button("Back to the text").click();
    await focused(editor);
    assert((await editor.innerText()).replaceAll("\u00a0", " ").trimEnd().endsWith('mine: "2"}'), `the text is another: ${await editor.innerText()}`);
  });

  await check("Apply Manifest leaves the fields of others out, or takes them over, as the user says, and sends what it showed", async () => {
    await page.keyboard.press("Control+Enter");
    await button("Leave those fields out").click();
    const diff = dialog.getByLabel("Changes of ConfigMap ns-000/shared-a");
    await diff.getByText('+   mine: "2"').waitFor();
    assert(!(await diff.innerText()).includes("+   size"), `it shows what is left out: ${await diff.innerText()}`);
    await button("Apply 2 objects").click();
    await said("fresh-a created", "shared-a changed, without 1 field of others");
    assert(isDeepStrictEqual((await get("shared-a")).data, {size: "5", mine: "2"}), JSON.stringify(await get("shared-a")));
    await button("Close").click();
    await dialog.waitFor({state: "detached"});

    await open();
    await write(map("shared-a", 2));
    await page.keyboard.press("Control+Enter");
    await button("Take them over").click();
    await diff.getByText('-   size: "5"').waitFor();
    await button("Apply 1 object").click();
    await said("shared-a changed, with 1 field taken over");
    assert((await get("shared-a")).data.size === "2", "it was not taken over");
    await focused(objects);
    await page.keyboard.press("Escape"); // nothing is lost with it
    await dialog.waitFor({state: "detached"});
  });

  await check("Apply Manifest takes lists apart, sends a namespace before what is in it, and has what failed on top", async () => {
    // No namespace is chosen: it is the one that the context has in the kubeconfig.
    await open();
    await write(`apiVersion: v1
kind: List
items:
- {apiVersion: v1, kind: ConfigMap, metadata: {name: inside, namespace: e2e-made}}
- {apiVersion: v1, kind: ConfigMap, metadata: {name: loose}}
---
{apiVersion: v1, kind: Nothing, metadata: {name: x}}
---
{apiVersion: v1, kind: Namespace, metadata: {name: e2e-made}}
`);
    await button("Check").click();
    await said("Nothing x is left out: line 7: the cluster has no Nothing in v1", "Namespace e2e-made would be created", "ConfigMap e2e-made/inside not tried: its namespace is made with it", "ConfigMap ns-000/loose would be created");
    await dialog.getByText("1 object says no namespace, and goes to ns-000.").waitFor();
    await button("Apply 3 objects, 1 untried").click();
    await said("Nothing x is left out", "Namespace e2e-made created", "ConfigMap e2e-made/inside created", "ConfigMap ns-000/loose created");
    const inside = await fetch(`${server.api}/api/v1/namespaces/e2e-made/configmaps/inside`);
    assert(inside.ok, `inside: ${inside.status}`);
    page.once("dialog", (d) => d.accept());
    await page.keyboard.press("Escape");
    await dialog.waitFor({state: "detached"});

    // One namespace is chosen: it is that one.
    await page.getByLabel("All Namespaces").first().click();
    await page.getByRole("option", {name: "ns-001", exact: true}).click();
    await page.keyboard.press("Escape");
    await open();
    await dialog.getByText("Objects without a namespace go to ns-001.").waitFor();
    await page.keyboard.press("Escape");
    await dialog.waitFor({state: "detached"});
  });

  await check("Apply Manifest hides the values of a Secret, also in what the server sends, until they are asked for", async () => {
    const [frames, base64] = [[], (text) => Buffer.from(text).toString("base64")];
    const listen = (socket) => socket.url().endsWith("/ws/manifest") && socket.on("framereceived", ({payload}) => frames.push(String(payload)));
    const none = async (what) => {
      const all = frames.join("\n") + (await dialog.innerText()) + (await dialog.ariaSnapshot());
      for (const value of ["e2e-old", "e2e-new"]) {
        assert(!all.includes(value) && !all.includes(base64(value)), `${what}, ${value} is in: ${all}`);
      }
    };
    page.on("websocket", listen);
    const secrets = `${server.api}/api/v1/namespaces/ns-000/secrets`;
    await fetch(secrets, {method: "POST", body: JSON.stringify({apiVersion: "v1", kind: "Secret", metadata: {name: "hides", namespace: "ns-000"}, data: {password: base64("e2e-old")}})});
    await open();
    await write("apiVersion: v1\nkind: Secret\nmetadata: {name: hides, namespace: ns-000}\nstringData: {password: e2e-new, added: e2e-new}\n");
    await page.keyboard.press("Control+Enter");
    const diff = dialog.getByLabel("Changes of Secret ns-000/hides");
    await diff.getByText("+   password: (hidden, changed)").waitFor();
    await diff.getByText("+   added: (hidden)").waitFor();
    await none("before they are asked for");
    await button("Reveal values of Secret ns-000/hides").click();
    await diff.getByText(`-   password: ${base64("e2e-old")}`).waitFor();
    await diff.getByText(`+   password: ${base64("e2e-new")}`).waitFor();
    frames.length = 0;
    await button("Hide values of Secret ns-000/hides").click();
    await diff.getByText("+   password: (hidden, changed)").waitFor();
    await button("Back to the text").click();
    await focused(editor);
    await page.keyboard.press("Control+Enter");
    await button("Reveal values of Secret ns-000/hides").click();
    await diff.getByText(`+   password: ${base64("e2e-new")}`).waitFor();
    frames.length = 0;
    // Both clicks before there is an answer to the first.
    const clicks = await Promise.all([button("Hide values of Secret ns-000/hides").elementHandle(), button("Apply 1 object").elementHandle()]);
    await page.evaluate((clicks) => { for (const click of clicks) { click.click(); } }, clicks);
    await said("hides changed");
    await none("after they were hidden");
    page.off("websocket", listen);
    await button("Close").click();
    await dialog.waitFor({state: "detached"});
  });

  await check("a manifest gets its keys offered by the kind of each of its documents, and what is wrong with them marked", async () => {
    await open();
    await write("apiVersion: v1\nkind: ConfigMap\nmetadata: {name: a}\n---\napiVersion: v1\nkind: Pod\nmetadata: {name: a}\nspec:\n  containers:\n    - ");
    const offers = page.locator(".cm-tooltip-autocomplete [role=option]");
    const text = async () => (await editor.innerText()).replaceAll("\u00a0", " ").trimEnd();
    const take = async () => {
      await page.waitForTimeout(100); // the list takes no key in the first 75 ms
      await page.keyboard.press("Enter");
    };
    await page.keyboard.press("Control+Space");
    await until("the required key first", async () => (await offers.count()) > 5 && (await offers.first().innerText()).includes("name"));
    await take();
    await page.keyboard.type("a");
    await page.keyboard.press("Enter");
    await page.keyboard.type("imageP");
    await until("the one key with that", async () => (await offers.allInnerTexts()).join().includes("imagePullPolicy"), 5000)
      .catch(async (e) => { throw new Error(`${e.message}: ${JSON.stringify(await text())}, ${await offers.allInnerTexts()}`); });
    await take();
    assert(/- name: a\n +imagePullPolicy:$/.test(await text()), `the text is: ${await text()}`);
    await page.keyboard.type("Always");
    await page.keyboard.press("Enter");
    await page.keyboard.type("prots: []");
    await dialog.locator("[class*=cm-lintRange]", {hasText: "prots"}).waitFor();
    page.once("dialog", (d) => d.accept());
    await page.keyboard.press("Escape");
    await dialog.waitFor({state: "detached"});
  });

  await check("a read-only cluster says what a manifest would change, and applies nothing", async () => {
    await theirs("shared-b");
    await clusterRPC(page, "AppService/SetReadOnly", {enabled: true});
    await open();
    await dialog.getByText("Read-only: it can be checked, and nothing is applied").waitFor();
    await write(`${map("fresh-b", 1)}---\n${map("shared-b", 2)}`);
    await button("Check").click();
    await said("shared-b is left out", "fresh-b would be created");
    await dialog.getByText(/^Nothing can be sent: .* is read-only/).waitFor();
    assert(await button("Apply 1 object").isDisabled(), "Apply is on");
    assert((await get("fresh-b")).kind === "Status" && (await get("shared-b")).data.size === "5", "something was applied");
    page.once("dialog", (d) => d.accept());
    await page.keyboard.press("Escape");
    await dialog.waitFor({state: "detached"});
    await clusterRPC(page, "AppService/SetReadOnly", {enabled: false});
  });
}

/** Create Resource, after applyChecks: one namespace is chosen, ns-001. */
async function createChecks(page, server) {
  const {dialog, editor, objects, button, focused, write, said} = manifestDialog(page, /^Create Resource/);
  const get = async (name) => (await fetch(`${server.api}/api/v1/namespaces/ns-001/configmaps/${name}`)).json();
  const text = async () => (await editor.innerText()).replaceAll("\u00a0", " ");
  const map = (name) => `apiVersion: v1\nkind: ConfigMap\nmetadata: {name: ${name}}\ndata: {a: b}\n`;
  const create = page.getByRole("button", {name: "Create", exact: true});
  const template = () => until("the template", async () => /kind: ConfigMap\s[^]*namespace: ns-001/.test(await text()));

  await check("Create Resource begins with a template, shows the object before it is made, and goes to it, by keyboard alone", async () => {
    await openList(page, CONFIGMAPS);
    await create.click();
    await template();
    await write(map("by-hand"));
    await page.keyboard.press("Control+Enter");
    await said("ConfigMap ns-001/by-hand would be created");
    await dialog.getByLabel("Changes of ConfigMap ns-001/by-hand").getByText("a: b").waitFor();
    await focused(objects);
    await page.keyboard.press("Control+Enter");
    assert((await get("by-hand")).kind === "Status", "it was made before the user said so");
    await button("Back to the text").click();
    await focused(editor);
    assert((await text()).includes("by-hand"), `the text is another: ${await text()}`);
    await page.keyboard.press("Control+Enter");
    await button("Create 1 object").click();
    await dialog.waitFor({state: "detached"});
    await page.getByText("Created ConfigMap ns-001/by-hand").waitFor();
    await until("the page of the object", async () => (await page.evaluate(() => location.hash)) === `#/c/${server.ctx}/${CONFIGMAPS}/ns-001/by-hand`);
    await page.locator("#main-content [data-live-detail]").waitFor();
    assert((await get("by-hand")).data?.a === "b", JSON.stringify(await get("by-hand")));
  });

  await check("Create Resource takes several objects, makes none that is there already, and asks before it drops what was refused", async () => {
    await page.evaluate(() => document.activeElement?.blur());
    await page.keyboard.press("Control+Shift+N");
    await dialog.waitFor();
    await dialog.getByRole("combobox").first().click();
    await page.keyboard.insertText(CONFIGMAPS);
    await page.getByRole("option", {name: CONFIGMAPS}).click();
    await template();
    await write(`${map("by-hand")}---\n${map("second")}---\n${map("third")}`);
    await button("Check").click();
    await said("ConfigMap ns-001/by-hand is left out: configmaps \"by-hand\" already exists", "ConfigMap ns-001/second would be created", "ConfigMap ns-001/third would be created");
    await button("Create 2 objects").click();
    await said("by-hand is left out", "second created", "third created");
    assert((await get("second")).data?.a === "b" && (await get("third")).data?.a === "b", "not all of it was made");
    page.once("dialog", (d) => d.dismiss());
    await button("Close").click();
    await button("Back to the text").waitFor();
    page.once("dialog", (d) => d.accept());
    await button("Close").click();
    await dialog.waitFor({state: "detached"});
  });

  await check("on a read-only cluster Create Resource has all but the end", async () => {
    await clusterRPC(page, "AppService/SetReadOnly", {enabled: true});
    await openList(page, CONFIGMAPS);
    await create.click();
    await template();
    await dialog.getByText("Read-only: it can be checked, and nothing is created").waitFor();
    await write(map("never"));
    await button("Check").click();
    await said("ConfigMap ns-001/never would be created");
    await dialog.getByText(/^Nothing can be sent: .* is read-only/).waitFor();
    assert(await button("Create 1 object").isDisabled(), "Create is on");
    assert((await get("never")).kind === "Status", "it was made");
    page.once("dialog", (d) => d.accept());
    await page.keyboard.press("Escape");
    await dialog.waitFor({state: "detached"});
    await clusterRPC(page, "AppService/SetReadOnly", {enabled: false});
  });
}

// The YAML tab edits exactly what the API server stores (no enricher fields
// such as status.dataKeysCount), a write elsewhere during an edit is a
// conflict the user sees and resolves, and list toasts carry the server's text.
async function configMapYamlChecks(page, server) {
  const list = await (await fetch(`${server.api}/api/v1/configmaps`)).json();
  assert(list.items.length >= 2, `${list.items.length} ConfigMaps in the fake cluster`);
  const {name, namespace} = list.items[0].metadata;
  const team = list.items[0].metadata.labels.team;
  await openList(page, CONFIGMAPS);
  await page.waitForSelector(ENGINE);
  await filter(page, name);
  await waitTotal(page, 1);

  await check("a ConfigMap edit that lost to another writer shows the conflict, keeps the text, and saves against the new version", async () => {
    const before = await apiConfigMap(server, namespace, name);
    await (await until("the ConfigMap's row", () => rowByName(page, name))).click();
    const drawer = page.locator('[role="dialog"][aria-label^="Resource detail"]');
    await drawer.locator("[data-live-detail]").waitFor({timeout: 30_000});
    await drawer.getByRole("button", {name: "YAML", exact: true}).click();
    const editor = drawer.locator(".cm-content");
    const shown = await until("the ConfigMap in the YAML tab", async () => {
      const t = await editor.innerText();
      return t.includes(`name: ${name}`) && t.includes(before.metadata.resourceVersion) && t;
    }, 30_000);
    assert(!shown.includes("status"), `the YAML tab shows fields the API server does not store:\n${shown}`);

    await drawer.getByRole("button", {name: "Edit", exact: true}).click();
    await drawer.locator(".cm-line", {hasText: /^\s*version: /}).click();
    await page.keyboard.press("Home");
    await page.keyboard.press("Shift+End");
    await page.keyboard.type("version: user-edit");

    // Another writer changes the label while the user edits.
    const theirs = structuredClone(before);
    theirs.metadata.labels.team = "elsewhere-writer";
    const put = await fetch(`${server.api}/api/v1/namespaces/${namespace}/configmaps/${name}`, {method: "PUT", body: JSON.stringify(theirs), headers: {"Content-Type": "application/json"}});
    const putBody = await put.text();
    assert(put.ok, `the other writer's PUT: ${put.status} ${putBody}`);
    const moved = JSON.parse(putBody).metadata.resourceVersion;

    await drawer.getByRole("button", {name: "Save", exact: true}).click();
    const banner = drawer.getByText(/^Conflict: /);
    await banner.waitFor({timeout: 15_000});
    const said = await banner.innerText();
    assert(said.includes(`resourceVersion ${before.metadata.resourceVersion} → ${moved}`) && said.includes("Changed: metadata"), `banner: ${said}`);

    await drawer.getByRole("button", {name: "Refresh", exact: true}).click();
    const diff = page.locator("[data-dialog-content]", {hasText: "Review Changes"});
    await diff.waitFor({timeout: 10_000});
    const diffText = await until("both versions in the diff", async () => {
      const t = await diff.innerText();
      return t.includes("elsewhere-writer") && t.includes("user-edit") && t;
    }, 10_000);
    const kept = await editor.innerText();
    assert(kept.includes("version: user-edit") && kept.includes(moved), `the edit after Refresh:\n${kept}`);
    assert(diffText.includes(team), "the diff does not show that the other writer's label goes back");

    await diff.getByRole("button", {name: "Apply", exact: true}).click();
    const stored = await until("the user's change on the fake API server", async () => {
      const cm = await apiConfigMap(server, namespace, name);
      return cm.data.version === "user-edit" && cm;
    }, 30_000);
    assert(!("status" in stored), `a status was stored: ${JSON.stringify(stored.status)}`);
    // The replace reverts the other writer's label: the diff above showed it.
    assert(stored.metadata.labels.team === team, `team label ${stored.metadata.labels.team}`);
    await drawer.getByRole("button", {name: "Edit", exact: true}).waitFor({timeout: 10_000});
    await page.keyboard.press("Escape");
  });

  await check("a failed row action toasts the server's message, not ConnectError or a [code]", async () => {
    const gone = list.items[1].metadata;
    await filter(page, gone.name);
    await waitTotal(page, 1);
    // Gone at the source without a watch event: the row stays until a relist.
    await source(server, "delete-unseen", Number(gone.name.split("-").pop()), CONFIGMAPS);
    await (await until("the gone ConfigMap's row", () => rowByName(page, gone.name))).click({button: "right"});
    await page.getByRole("menuitem", {name: "Copy YAML"}).click();
    const toast = page.getByText(`Failed to load ${gone.name}:`);
    await toast.waitFor({timeout: 10_000});
    const text = await toast.innerText();
    assert(text.includes(`configmaps "${gone.name}" not found`), `toast: ${text}`);
    assert(!text.includes("ConnectError") && !text.includes("["), `toast: ${text}`);
  });
}

// The new list's keyboard and row menu (A1): the Delete key reaches the bulk
// delete, a menu action works, and the menu stays on screen at the corner.
async function listChecks(browser) {
  const server = await startServer({spec: "pods=200,churn=0"});
  const page = await newPage(browser, server);
  try {
    await openPods(page);
    await page.waitForSelector(ENGINE);
    await waitTotal(page, 200);

    await check("the Delete key opens the bulk delete for the selected pod, which then deletes it", async () => {
      await byName(page);
      const i = 3;
      await page.getByRole("checkbox", {name: `Select ${podName(i)}`, exact: true}).click();
      await page.keyboard.press("Delete");
      const dialog = page.locator("[data-bulk-dialog=delete]");
      await dialog.waitFor({timeout: 10_000});
      await until("bulk count", async () => (await dialog.locator("[data-bulk-count]").textContent()).includes("1 object"));
      await dialog.getByRole("button", {name: "Delete", exact: true}).click();
      await until(`${podName(i)} gone at the source`, async () => (await apiStatus(server, podName(i), i)) === 404, 30_000);
      await waitTotal(page, 199, 30_000);
      await page.keyboard.press("Escape");
      await source(server, "create", i);
      await waitTotal(page, 200);
    });

    await check("in a narrow window no column title is cut or lies over the next one", async () => {
      const {width, height} = page.viewportSize();
      await page.setViewportSize({width: 800, height});
      const cut = await page.evaluate(() => [...document.querySelectorAll("[data-header-col]")]
        .filter((h) => h.firstElementChild.scrollWidth > h.firstElementChild.clientWidth)
        .map((h) => h.dataset.headerCol));
      assert(cut.length === 0, `cut: ${cut.join(", ")}`);
      const scrolls = await page.locator("[role=grid]").first().evaluate((el) => el.scrollWidth > el.clientWidth);
      assert(scrolls, "the columns that do not fit cannot be reached");
      await page.setViewportSize({width, height});
    });

    await check("a list is filtered by a column's values, chosen from their counts, and follows them", async () => {
      // The fake cluster has a pod Pending at its fifth change, and Running again at the next.
      for (const i of [5, 6]) {
        for (let n = 0; n < 5; n++) {
          await source(server, "update", i);
        }
      }
      const option = page.getByRole("option");
      const values = async () => (await option.allInnerTexts()).map((t) => t.replace(/\s+/g, " ").trim()).join(", ");
      await page.getByPlaceholder("Filter resources...", {exact: false}).click();
      await page.keyboard.type("column:stat");
      await option.filter({hasText: "status"}).waitFor();
      await page.keyboard.press("Enter");
      await until("the values", async () => (await values()) === "Running 198, Pending 2");
      await page.keyboard.press("ArrowDown");
      await page.keyboard.press("Enter");
      await waitTotal(page, 2);
      await source(server, "update", 5);
      await waitTotal(page, 1);

      // Another value of the column is an alternative, and the counts leave its own filter out.
      await page.keyboard.type("column:status=");
      await until("the values, as they are now", async () => (await values()) === "Running 199, Pending 1");
      await page.keyboard.press("Enter");
      await waitTotal(page, 200);
      await page.keyboard.press("Backspace");
      await waitTotal(page, 1);
      await page.getByTitle("Clear filter").click();
      await waitTotal(page, 200);
    });

    await check("the row menu opened at the bottom-right corner stays inside the viewport", async () => {
      await byName(page);
      // A toast (the bulk delete's) can cover the corner for a few seconds.
      const at = await until("a row clear of toasts at the bottom-right", () => page.evaluate(() => {
        const grid = document.querySelector("[role=grid]").getBoundingClientRect();
        const rows = [...document.querySelectorAll("[role=grid] [data-row-index]")].filter((r) => r.getBoundingClientRect().bottom <= grid.bottom);
        const last = rows.sort((a, b) => b.getBoundingClientRect().bottom - a.getBoundingClientRect().bottom)[0];
        const r = last.getBoundingClientRect();
        // Left of the actions column, whose buttons take their own clicks.
        const x = Math.round(Math.min(r.right, grid.right) - 120);
        const y = Math.round(r.top + r.height / 2);
        return last.contains(document.elementFromPoint(x, y)) && {x, y, width: innerWidth, height: innerHeight};
      }), 15_000);
      await page.mouse.click(at.x, at.y, {button: "right"});
      const menu = page.locator("[role=menu]");
      await menu.waitFor({timeout: 5000});
      const box = await until("the clamped menu", async () => {
        const b = await menu.boundingBox();
        return b && b.x + b.width <= at.width && b.y + b.height <= at.height && b;
      }, 5000);
      assert(at.x + box.width > at.width || at.y + box.height > at.height, `the click at ${at.x},${at.y} leaves room for the ${box.width}x${box.height} menu; it proves nothing`);
      assert(box.x >= 0 && box.y >= 0, `menu at ${box.x},${box.y}`);
      // Any click closes the menu; the body itself is a click that does nothing else.
      await page.evaluate(() => document.body.click());
      await until("the menu closed", async () => (await menu.count()) === 0, 5000);
    });

    await check("View YAML from the row menu opens the pod's YAML in the bottom panel", async () => {
      await byName(page);
      const i = 5;
      const ns = `ns-${String(i % 40).padStart(3, "0")}`;
      const pod = await (await fetch(`${server.api}/api/v1/namespaces/${ns}/pods/${podName(i)}`)).json();
      await (await rowByName(page, podName(i))).click({button: "right"});
      await page.getByRole("menuitem", {name: "View YAML"}).click();
      const tab = page.locator("[data-panel-tab] .cm-content");
      const text = await until("the pod's YAML in the bottom panel", async () => (await tab.count()) > 0 && (await tab.first().innerText()).includes(pod.metadata.uid) && tab.first().innerText(), 30_000);
      for (const want of ["kind: Pod", `name: ${podName(i)}`, `namespace: ${ns}`, pod.metadata.resourceVersion]) {
        assert(text.includes(want), `the YAML lacks ${want}:\n${text.slice(0, 400)}`);
      }
    });
  } finally {
    await page.context().close();
    await server.stop();
  }
}

async function metadataFirstChecks(browser) {
  const server = await plansServer("plans", {metadataFirst: true});
  const page = await newPage(browser, server);
  let shimmer;
  try {
    await page.evaluate(recordFrames);
    await openPods(page);

    await check("with metadata first the cells that need details shimmer once the rows are live", async () => {
      const f = await untilFrame(page, "rows live with pending cells", (f) => f.phase === "live" && (f.cells.pending > 0 || !f.details), 120_000);
      assert(f.details === "loading", `the details were complete when the rows went live (chip: ${JSON.stringify(f)}); slow the fake cluster down`);
      const uids = await page.evaluate(() => [...document.querySelectorAll("[role=grid] [data-uid]")]
        .filter((r) => r.querySelector('[data-col="Status"] [data-cell-state="pending"]'))
        .map((r) => r.getAttribute("data-uid")));
      assert(uids.length >= 10, `only ${uids.length} rows with a shimmering Status`);
      const from = (await allFrames(page)).length;
      const hovered = await hoverRow(page, f.rows[4][0]);
      const now = await untilFrame(page, "the last frame", () => true);
      assert(now.details === "loading", "the details were complete before a row was hovered; slow the fake cluster down");
      shimmer = {uids, hovered, from};
    });

    await check("with metadata first the rows are complete before the details, and loading_disturbed is 0", async () => {
      await waitTotal(page, 1500, 120_000);
      await until("live", async () => (await phase(page)) === "live", 120_000);
      const atLive = viewStatuses(server.log(), PODS);
      const pendingCells = await page.locator('[role=grid] [data-cell-state="pending"]').count();
      const doneEarly = atLive.find((s) => s.state === "LIVE" && s.details_pending === "0");
      assert(!doneEarly, `the details were complete when the rows went live: ${JSON.stringify(doneEarly)}`);
      const done = await until("details complete", () => {
        const all = viewStatuses(server.log(), PODS);
        const i = all.findIndex((s) => s.state === "LIVE" && s.details_pending === "0");
        return i >= 0 && {all, i};
      }, 180_000);
      const firstLive = done.all.find((s) => s.state === "LIVE");
      console.log(`     rows live after ${firstLive.since_open_ms} ms with details_pending=${firstLive.details_pending} (${pendingCells} pending cells drawn); details complete after ${done.all[done.i].since_open_ms} ms`);
      assert(Number(firstLive.details_pending) > 0, `the first LIVE status had no details pending: ${JSON.stringify(firstLive)}`);
      const retire = server.log().split("\n").find((l) => l.includes(" rt.store.retire ") && l.includes(`/${PODS}/`));
      console.log(`     ${retire?.replace(/^.*?rt\.store\.retire/, "rt.store.retire") ?? "no rt.store.retire line"}`);
      const counters = await until("rt.fe.view.live in the server log", () => logAttrs(server.log(), "rt.fe.view.live", PODS), 10_000);
      console.log(`     rt.fe.view.live ${Object.entries(counters).filter(([k]) => /disturbed|updates|resorts|moved|details/.test(k)).map(([k, v]) => `${k}=${v}`).join(" ")}`);
      assert(counters.loading_disturbed === "0", `loading_disturbed=${counters.loading_disturbed}`);
      const stats = await servedStats(server);
      // The cluster overview lists pods in full too, outside the engine.
      assert(stats["pods list metadata"]?.requests === 1 && stats["pods list metadata"]?.objects === 1500 && stats["pods list full"]?.objects >= 1500,
        `want one metadata sweep and a full one: ${JSON.stringify(stats)}`);
      const sweeps = server.log().split("\n").filter((l) => l.includes(" rt.load ") && l.includes(`kind=${PODS}`)).map((l) => l.replace(/^.*?rt\.load/, "rt.load").replace(/ network_ms.*/, ""));
      console.log(`     ${sweeps.join("\n     ")}`);
      assert(sweeps.length === 2 && sweeps.some((l) => /fidelity=metadata/.test(l)) && sweeps.some((l) => /fidelity=full/.test(l)), "want rt.load lines of a metadata and a full sweep of pods");
    });

    await check("the shimmering cells fill in once the details are complete, and the chip goes from loading to nothing", async () => {
      assert(shimmer, "no shimmering cells were seen");
      await untilFrame(page, "no pending cells and no details chip", (f) => !f.details && !f.cells.pending, 30_000);
      const rows = await page.evaluate((uids) => uids.map((uid) => {
        const r = document.querySelector(`[role=grid] [data-uid="${uid}"]`);
        return r && {uid, state: r.querySelector("[data-cell-state]")?.getAttribute("data-cell-state") ?? null, status: r.querySelector('[data-col="Status"]').textContent.trim()};
      }).filter(Boolean), shimmer.uids);
      assert(rows.length === shimmer.uids.length, `${shimmer.uids.length - rows.length} of the ${shimmer.uids.length} shimmering rows left the window`);
      const bad = rows.find((r) => r.state !== null || r.status !== "Running");
      assert(!bad, `a row that shimmered shows ${JSON.stringify(bad)}`);
      const chips = [...new Set((await allFrames(page)).filter((f) => f.phase === "live").map((f) => f.details))];
      assert(JSON.stringify(chips) === JSON.stringify(["loading", ""]), `details chip while live: ${chips}`);
    });

    await check("the details fill in with details_disturbed 0 and resorts at most 1, logging rt.fe.view.details once", async () => {
      const line = await detailsLine(server);
      await sleep(1000);
      const n = logLines(server, "rt.fe.view.details", `gvr=${PODS}`).length;
      assert(n === 1, `rt.fe.view.details logged ${n} times`);
      assert(Number(line.details_updates) > 0, `no window arrived while the details loaded: ${JSON.stringify(line)}`);
      assert(line.details_disturbed === "0", `details_disturbed=${line.details_disturbed}`);
      assert(Number(line.resorts) <= 1, `resorts=${line.resorts}`);
    });

    await check("the hovered row stays put while the details fill in", async () => {
      assert(shimmer?.hovered, "no row was hovered while the details loaded");
      const all = await allFrames(page);
      const during = all.slice(shimmer.from);
      assert(during.filter((f) => f.details === "loading").length >= 2, `only ${during.length} frames recorded while the details loaded`);
      const moved = firstMove(during);
      assert(!moved, `${moved} while the details filled in`);
      const y = new Map(all.at(-1).rows).get(shimmer.hovered.uid);
      assert(Math.abs((y ?? Number.NaN) - shimmer.hovered.y) <= 1, `hovered ${shimmer.hovered.uid} was at ${shimmer.hovered.y}, now at ${y}`);
    });
  } finally {
    await page.context().close();
    await server.stop();
  }
}

/** Lets the fake cluster's full lists through (hold_full). */
async function releaseFull(server) {
  const res = await fetch(`${server.api}/klados-fake/release-full`, {method: "POST"});
  assert(res.status === 204, `release-full: ${res.status} ${await res.text()}`);
}

/**
 * Metadata first, then a sort by a detail column while the full sweep runs.
 * The fake cluster holds full pods lists (hold_full) until the check has
 * sorted, scrolled and hovered, so the details cannot complete before then.
 */
async function deferredSortChecks(browser) {
  const state = join(root, "state-deferred-sort");
  writeConfig(state, {realtime: {loading: {metadataFirst: true}}});
  const server = await startServer({spec: `${PLAN_SPEC},hold_full=pods`, state, env: {KLADOS_LOG_LEVEL: "debug"}});
  const page = await newPage(browser, server);
  try {
    await page.evaluate(recordFrames);
    await openPods(page);
    await check("a sort by Status during the full sweep stays in load order and applies once when the details are complete, with the hovered row staying put", async () => {
      const live = await untilFrame(page, "rows live, details loading", (f) => f.phase === "live", 120_000);
      assert(live.details === "loading", `the details were not loading when the rows went live: ${JSON.stringify(live.details)}`);
      await sortBy(page, "Status", false);
      // Not the empty syncing frame the sort shows for a moment, which has no details chip either.
      const marked = await untilFrame(page, "in load order", (f) => f.provisional || (f.phase === "live" && !f.details), 10_000);
      assert(marked.provisional, `the sort did not show load order while the details were held: ${JSON.stringify(marked.details)}`);
      // Into the middle, so the anchor can keep the row in place wherever the sort puts it.
      await page.evaluate(() => {
        const el = document.querySelector("[role=grid]");
        el.scrollTop = 300 * 36;
        el.dispatchEvent(new Event("scroll"));
      });
      const mid = await untilFrame(page, "rows after scrolling", (f) => f.scroll >= 299 * 36 && f.rows.length > 5);
      // From the frame on screen when the row is hovered: nothing changes until the release.
      const from = (await allFrames(page)).length - 1;
      const hovered = await hoverRow(page, mid.rows[4][0]);
      const now = await untilFrame(page, "the last frame", () => true);
      assert(now.details === "loading" && now.provisional, `not loading in load order when a row was hovered: ${JSON.stringify({details: now.details, provisional: now.provisional})}`);
      await releaseFull(server);
      // A sort shows an empty syncing frame for a moment; only a live frame counts as settled.
      await untilFrame(page, "details complete and sorted", (f) => f.phase === "live" && !f.details && !f.provisional, 120_000);
      // The sort cue and any last window land within a moment.
      await sleep(500);
      const all = (await allFrames(page)).slice(from);
      const resort = all.findIndex((f, i) => i > 0 && all[i - 1].provisional && !f.provisional);
      assert(sortApplications(all) === 1, `the sort was applied ${sortApplications(all)} times`);
      assert(all.slice(0, resort).some((f) => f.details === "loading"), "no frame showed the details loading in load order");
      const moved = firstMove(all.slice(0, resort));
      assert(!moved, `${moved} while the details filled in`);
      assert(all.slice(resort).some((f) => f.sorted), "no cue when the sort was applied");
      const y = new Map(all.at(-1).rows).get(hovered.uid);
      assert(Math.abs((y ?? Number.NaN) - hovered.y) <= 1, `hovered ${hovered.uid} was at ${hovered.y}, now at ${y}`);
      const line = await detailsLine(server);
      assert(line.details_disturbed === "0", `details_disturbed=${line.details_disturbed}`);
      assert(Number(line.resorts) <= 1, `resorts=${line.resorts}`);
    });
  } finally {
    await page.context().close();
    await server.stop();
  }
}

/** Metadata first with the full sweep on demand: what waits, what does not start it, and Load details. */
async function onDemandChecks(browser) {
  const server = await plansServer("on-demand", {metadataFirst: true, fullSweep: "onDemand"});
  const page = await newPage(browser, server);
  const before = await podsFullOnConnect(server);
  const button = page.getByRole("button", {name: "Load details"});
  try {
    await page.evaluate(recordFrames);
    await openPods(page);

    await check("with the full sweep on demand the chip says details not loaded, cells are not loaded and no pod is listed in full", async () => {
      await untilFrame(page, "details on demand", (f) => f.phase === "live" && f.details === "on-demand" && f.cells["not-loaded"] > 0, 120_000);
      await button.waitFor({timeout: 5000});
      // Whatever would start the full sweep by itself has had time to.
      await sleep(3000);
      const stats = await servedStats(server);
      assert(stats["pods list metadata"]?.requests === 1 && stats["pods list metadata"]?.objects === 1500, `want one metadata sweep: ${JSON.stringify(stats)}`);
      const full = stats["pods list full"] ?? {requests: 0};
      assert(full.requests === before.requests, `${full.requests - before.requests} full pods lists since the list opened: ${JSON.stringify(stats)}`);
      assert(upgrades(server).length === 0, `the full steps started: ${upgrades(server)[0]}`);
      const all = await allFrames(page);
      assert(!all.some((f) => f.details === "loading" || f.cells.pending), "the list showed details loading");
      assert(all.at(-1).details === "on-demand", `the chip is ${all.at(-1).details} now`);
    });

    await check("opening the drawer of a pod does not start the full sweep", async () => {
      const mark = await podsFull(server);
      await page.locator('[role=grid] [data-row-index] [data-col="Name"]').nth(2).click();
      await page.locator("[role=dialog] [data-live-detail]").waitFor({timeout: 30_000});
      await sleep(3000);
      const now = await podsFull(server);
      console.log(`     full pods lists for the drawer: ${now.requests - mark.requests} request(s), ${now.objects - mark.objects} object(s)`);
      assert(now.objects - mark.objects <= 1, `${now.objects - mark.objects} pods listed in full for the drawer`);
      assert(upgrades(server).length === 0, `the drawer started the full steps: ${upgrades(server)[0]}`);
      await page.keyboard.press("Escape");
      const f = await untilFrame(page, "the last frame", () => true);
      assert(f.details === "on-demand" && f.cells["not-loaded"] > 0 && !f.cells.pending, `after the drawer: ${JSON.stringify({details: f.details, cells: f.cells})}`);
    });

    await check("Load details starts the full sweep once, and the chip goes from loading to nothing", async () => {
      const mark = await podsFull(server);
      const from = (await allFrames(page)).length;
      const t0 = Date.now();
      await button.click();
      const line = await until("rt.store.upgrade in the server log", () => upgrades(server)[0], 10_000);
      console.log(`     ${line.replace(/^.*?rt\.store\.upgrade/, "rt.store.upgrade")}`);
      await until("a new full pods list", async () => (await podsFull(server)).requests > mark.requests, 10_000);
      assert(logLines(server, "rt.view.upgrade", "reason=button").length === 1, "no rt.view.upgrade reason=button line");
      await untilFrame(page, "details complete", (f) => f.phase === "live" && !f.details && !f.cells.pending && !f.cells["not-loaded"], 120_000);
      console.log(`     Load details to details complete: about ${Date.now() - t0} ms`);
      const after = (await allFrames(page)).slice(from);
      assert(after.some((f) => f.details === "loading"), `the chip never said loading: ${[...new Set(after.map((f) => f.details))]}`);
      assert(await button.count() === 0, "the Load details button is still shown");
      await until("every pod listed in full", async () => (await podsFull(server)).objects - mark.objects >= 1500, 10_000);
      assert(upgrades(server).length === 1, `${upgrades(server).length} rt.store.upgrade lines`);
      await detailsLine(server);
    });
  } finally {
    await page.context().close();
    await server.stop();
  }
}

/** A fresh server with the full sweep on demand: a sort by a detail column is demand. */
async function onDemandSortChecks(browser) {
  const server = await plansServer("on-demand-sort", {metadataFirst: true, fullSweep: "onDemand"});
  const page = await newPage(browser, server);
  try {
    await page.evaluate(recordFrames);
    await openPods(page);
    await check("with the full sweep on demand a sort by Status starts it, and the sort applies once the details are complete", async () => {
      await untilFrame(page, "details on demand", (f) => f.phase === "live" && f.details === "on-demand", 120_000);
      const mark = await podsFull(server);
      const from = (await allFrames(page)).length;
      await sortBy(page, "Status", false);
      const line = await until("rt.store.upgrade in the server log", () => upgrades(server)[0], 10_000);
      console.log(`     ${line.replace(/^.*?rt\.store\.upgrade/, "rt.store.upgrade")}`);
      assert(logLines(server, "rt.view.upgrade", "reason=sort").length >= 1, "no rt.view.upgrade reason=sort line");
      await until("a new full pods list", async () => (await podsFull(server)).requests > mark.requests, 10_000);
      await untilFrame(page, "details complete and sorted", (f) => f.phase === "live" && !f.details && !f.provisional && !f.cells.pending && !f.cells["not-loaded"], 120_000);
      await sleep(500);
      const after = (await allFrames(page)).slice(from);
      assert(after.some((f) => f.details === "loading" && f.provisional), "the list never showed details loading in load order");
      assert(sortApplications(after) === 1, `the sort was applied ${sortApplications(after)} times`);
      assert(upgrades(server).length === 1, `${upgrades(server).length} rt.store.upgrade lines`);
      const counters = await detailsLine(server);
      assert(counters.details_disturbed === "0", `details_disturbed=${counters.details_disturbed}`);
    });
  } finally {
    await page.context().close();
    await server.stop();
  }
}

/** The per-cluster override set through the cluster's settings page. */
async function clusterLoadingSettingChecks(browser) {
  const state = join(root, "state-plans-settings");
  const kept = {
    columnPrefs: {[PODS]: {columns: {Name: {width: 321}}, order: ["Name", "Namespace", "Status", "Age"]}},
    savedFilters: {[PODS]: [{name: "e2e kept filter", search: "pod-00001"}]},
  };
  writeConfig(state, {clusters: {[CTX]: kept}});
  const server = await startServer({spec: "pods=300,churn=0", state, env: {KLADOS_LOG_LEVEL: "debug"}});
  const configFile = join(state, "config", "klados", "config.json");
  // Before the cluster is opened: its first page has all pods, which the list then takes over.
  const turnOn = async (page) => {
    await page.locator(`[data-context-id="${server.ctx}"]`).waitFor();
    await page.evaluate((hash) => {
      location.hash = hash;
    }, `/settings/clusters/${server.ctx}`);
    await page.getByRole("radiogroup", {name: "Metadata first"}).getByLabel("On", {exact: true}).check();
    await until("the setting in the config file", () => readFileSync(configFile, "utf8").includes('"metadataFirst"'), 10_000);
    assert(!(await servedStats(server))["pods list metadata"], "pods were listed as metadata before the cluster was opened");
    await page.goBack();
  };
  const page = await newPage(browser, server, {first: turnOn});
  try {
    await check("metadata first turned on in a cluster's settings loads its next list metadata first and keeps its saved filters and column preferences", async () => {
      // config.json keeps cluster settings by context id: the file written
      // above in the old format (by name) was moved to the id and backed up.
      const saved = await until("the override in the config file", () => {
        try {
          const file = JSON.parse(readFileSync(configFile, "utf8"));
          const id = file.knownContexts?.find((k) => k.name === CTX)?.id;
          const c = id === server.ctx && file.clusters?.[id];
          return c?.realtime?.loading?.metadataFirst === true && c;
        } catch {
          return false;
        }
      }, 10_000);
      assert(JSON.parse(readFileSync(configFile, "utf8")).clusters?.[CTX] === undefined, "the settings are still under the context name");
      assert(readFileSync(`${configFile}.bak`, "utf8") === JSON.stringify({clusters: {[CTX]: kept}}), "the old config was not backed up as it was");
      assert(saved.realtime.loading.fullSweep === undefined, `fullSweep saved as ${saved.realtime.loading.fullSweep}`);
      assert(isDeepStrictEqual(saved.columnPrefs, kept.columnPrefs), `column preferences now ${JSON.stringify(saved.columnPrefs)}`);
      assert(isDeepStrictEqual(saved.savedFilters, kept.savedFilters), `saved filters now ${JSON.stringify(saved.savedFilters)}`);
      await openPods(page);
      await waitTotal(page, 300, 60_000);
      await until("a metadata pods list", async () => (await servedStats(server))["pods list metadata"]?.requests === 1, 30_000);
      const plan = logLines(server, "rt.store.plan", `/${PODS}/`)[0];
      console.log(`     ${plan?.replace(/^.*?rt\.store\.plan/, "rt.store.plan") ?? "no rt.store.plan line"}`);
    });
  } finally {
    await page.context().close();
    await server.stop();
  }
}

// ---------------------------------------------------------------------------
// Context identity (docs/KUBECONFIG_IDENTITY.md): twin_kubeconfig=true lists
// a second kubeconfig, work.yaml in the state directory, that defines CTX
// again and SECOND, all on the same fake API server. Two list entries named
// CTX, with their own ids, are what matters.

async function identityChecks(browser) {
  const state = join(root, "state-identity");
  // The test guest's "write" command records the cluster it was given. It
  // may only list ConfigMaps, so its writes are refused and change nothing.
  await installPlugin(state, "guest-cmd", {
    permissions: {resources: [{group: "", version: "v1", resource: "configmaps", verbs: ["list"]}], storage: true},
    label: "Cmd",
    commands: [{id: "write", label: "Record the cluster"}],
  });
  // The twin kubeconfig's contexts are on their own fake API server with one
  // pod more (61): data served from the wrong twin shows.
  const server = await startServer({spec: "pods=60,churn=0,twin_kubeconfig=true", state});
  const twins = server.contexts.filter((c) => c.name === CTX);
  const second = server.contexts.find((c) => c.name === SECOND);
  const [a, b] = twins;
  const twinAPI = {api: server.twinApi};
  const onlyOnTwin = 60;
  const ids = () => server.contexts.map((c) => c.id);
  const context = await browser.newContext({viewport: {width: 1600, height: 1000}});
  const page = await context.newPage();
  currentPage = page;
  page.on("pageerror", (e) => console.log(`     [pageerror] ${e.message}`));
  const go = (hash) => page.evaluate((h) => {
    location.hash = h;
  }, hash);
  const hashIs = (want) => until(`location #${want}`, () => page.evaluate((w) => location.hash === `#${w}`, want));
  const noIdShown = async (where) => {
    const body = await page.locator("body").innerText();
    const shown = ids().find((id) => body.includes(id));
    assert(!shown, `${where} shows the id ${shown}`);
  };
  const statusOf = (c) => page.locator(`[data-context-id="${c.id}"]`).getAttribute("data-context-status");
  try {
    await page.goto(`http://${server.addr}/#/`);

    await check("two kubeconfig files that define the same context name list both, told apart by their file, never by id", async () => {
      assert(twins.length === 2 && a.id !== b.id && second, `want two ${CTX} contexts with their own ids and ${SECOND}: ${JSON.stringify(server.contexts)}`);
      assert(server.twinApi && server.twinApi !== server.api, `the twin has no API server of its own: ${server.twinApi}`);
      assert(a.displayName !== b.displayName && [a, b].every((c) => c.displayName.startsWith(`${CTX} · `)), `display names ${a.displayName} and ${b.displayName}`);
      for (const c of [a, b, second]) {
        const text = await until(`the row of ${c.displayName}`, () => page.locator(`[data-context-id="${c.id}"]`).innerText());
        assert(text.trim() === c.displayName, `the row of ${c.id} says ${text}`);
      }
      await noIdShown("the cluster list");
    });

    await check("the command palette connects the twin picked by its display name, and only it", async () => {
      const search = page.getByLabel("Command palette search");
      // The shortcut exists once the app finished starting.
      await until("the command palette", async () => {
        if ((await search.count()) === 0) {
          await page.keyboard.press("Control+k");
        }
        return (await search.count()) > 0;
      });
      await search.fill(`Connect to ${b.displayName}`);
      await page.getByRole("option", {name: `Connect to ${b.displayName}`}).click();
      await until("the palette closed", async () => (await search.count()) === 0);
      await until(`${b.displayName} connected`, async () => (await statusOf(b)) === "connected", 30_000);
      assert((await statusOf(a)) === "disconnected", `${a.displayName} is ${await statusOf(a)}`);
    });

    await check("each twin opens from the cluster list on its own URL and lists its own cluster's pods", async () => {
      for (const [c, total] of [[b, 61], [a, 60]]) {
        await go("/");
        await page.locator(`[data-context-id="${c.id}"]`).click();
        await hashIs(`/c/${c.id}`);
        const header = page.locator("[data-active-context]");
        await until(`the header on ${c.displayName}`, async () => (await header.getAttribute("data-active-context")) === c.id && (await header.innerText()).trim() === c.displayName);
        pageContext.set(page, c.id);
        await openPods(page);
        await page.waitForSelector(ENGINE, {timeout: 60_000});
        await waitTotal(page, total, 60_000);
        await hashIs(`/c/${c.id}/${PODS}`);
        await noIdShown(`the pod list of ${c.displayName}`);
      }
    });

    await check("the twin's own pod opens in its drawer and on its detail page, named by display name, and is missing under the other", async () => {
      const name = podName(onlyOnTwin);
      const ns = `ns-${String(onlyOnTwin % 40).padStart(3, "0")}`;
      const pod = await (await fetch(`${server.twinApi}/api/v1/namespaces/${ns}/pods/${name}`)).json();
      assert(pod.metadata?.uid, `the twin's API server has no ${name}`);
      assert((await apiStatus(server, name, onlyOnTwin)) === 404, `${name} exists on the first server too`);

      pageContext.set(page, b.id);
      await openPods(page);
      await waitTotal(page, 61, 60_000);
      await filter(page, name);
      await until(`${name} in the window`, async () => (await windowRows(page)).rows.some((r) => r.name === name));
      await (await rowByName(page, name)).click();
      const drawer = page.locator("[data-live-detail]");
      await drawer.waitFor({timeout: 20_000});
      // The pod IP is the twin's pod's own: index 60 exists on no other cluster.
      await until("the twin's pod in the drawer", async () => (await drawer.textContent()).includes(pod.status.podIP));
      await noIdShown("the drawer");
      await page.keyboard.press("Escape");

      await go(`/c/${b.id}/${PODS}/${ns}/${name}`);
      const crumb = page.locator("[data-breadcrumb-context]");
      await until("the breadcrumb", async () => (await crumb.count()) > 0 && (await crumb.innerText()).trim() === b.displayName);
      await page.locator("[data-live-detail]").waitFor({timeout: 20_000});
      await until("the pod on its detail page", async () => (await page.locator("[data-live-detail]").textContent()).includes(pod.status.podIP));
      await noIdShown("the detail page");

      await go(`/c/${a.id}/${PODS}/${ns}/${name}`);
      await page.locator("[data-detail-missing]").waitFor({timeout: 20_000});
      assert((await crumb.innerText()).trim() === a.displayName, "the breadcrumb does not name the other twin");
    });

    await check("a delete from one twin's list removes the pod on that twin's cluster only", async () => {
      const i = 7;
      pageContext.set(page, b.id);
      await openPods(page);
      await page.waitForSelector(ENGINE, {timeout: 60_000});
      await clearFilter(page);
      await waitTotal(page, 61, 60_000);
      await filter(page, podName(i));
      await until(`${podName(i)} in the window`, async () => (await windowRows(page)).rows.some((r) => r.name === podName(i)));
      await page.getByRole("checkbox", {name: `Select ${podName(i)}`, exact: true}).click();
      const dialog = page.locator("[data-bulk-dialog=delete]");
      // Deleting waits for the twin's own prefs (read-only) to arrive.
      await until("the bulk delete dialog", async () => {
        if ((await dialog.count()) === 0) {
          await page.keyboard.press("Delete");
        }
        return (await dialog.count()) > 0;
      }, 10_000);
      assert((await dialog.locator(`[data-dialog-context="${b.id}"]`).innerText()).includes(`Delete resources in ${b.displayName}`), "the bulk delete does not name the twin");
      await dialog.getByRole("button", {name: "Delete", exact: true}).click();
      await until(`${podName(i)} gone on the twin`, async () => (await apiStatus(twinAPI, podName(i), i)) === 404, 30_000);
      assert((await apiStatus(server, podName(i), i)) === 200, "the pod went on the other twin's cluster too");
      await page.keyboard.press("Escape");
      // Back to 61, so the twins keep different counts.
      await source(twinAPI, "create", i);
    });

    await check("a bottom-panel YAML tab names its twin, shows that twin's object, and says when the twin is gone", async () => {
      const name = podName(onlyOnTwin);
      const ns = `ns-${String(onlyOnTwin % 40).padStart(3, "0")}`;
      const pod = await (await fetch(`${server.twinApi}/api/v1/namespaces/${ns}/pods/${name}`)).json();
      pageContext.set(page, b.id);
      await openPods(page);
      await page.waitForSelector(ENGINE, {timeout: 60_000});
      await filter(page, name);
      await until(`${name} in the window`, async () => (await windowRows(page)).rows.some((r) => r.name === name));
      await (await rowByName(page, name)).click({button: "right"});
      await page.getByRole("menuitem", {name: "View YAML"}).click();
      const tab = page.locator(`[role=tab][data-panel-context="${b.id}"]`);
      await tab.first().waitFor({timeout: 20_000});
      assert((await tab.first().getAttribute("title"))?.endsWith(`on ${b.displayName}`), `tab tooltip: ${await tab.first().getAttribute("title")}`);
      // Two clusters are connected and the name is shared: the label names it too.
      await until("the tab's cluster label", async () => (await tab.first().locator("[data-panel-cluster-label]").innerText()).trim() === b.displayName);
      const text = page.locator("[data-panel-tab] .cm-content");
      await until("the twin's pod in the YAML", async () => (await text.count()) > 0 && (await text.first().innerText()).includes(pod.metadata.uid), 30_000);
      await clearFilter(page);
    });

    await check("a YAML save refused on the server for a read-only twin shows the refusal, and the twin's pod is unchanged", async () => {
      const name = podName(onlyOnTwin);
      const ns = `ns-${String(onlyOnTwin % 40).padStart(3, "0")}`;
      const before = await (await fetch(`${server.twinApi}/api/v1/namespaces/${ns}/pods/${name}`)).json();
      // Read-only set on the server only: the open tab still offers its save.
      await setReadOnly(page, b.id, true);
      const tab = page.locator("[data-panel-tab]");
      await tab.getByRole("button", {name: "Edit", exact: true}).click();
      await tab.locator(".cm-line", {hasText: /^\s*name: /}).first().click();
      await page.keyboard.press("End");
      await page.keyboard.type("-edited");
      await tab.getByRole("button", {name: "Save", exact: true}).click();
      const refusal = `saving YAML refused: cluster "${b.displayName}" is read-only`;
      const toast = page.getByText(refusal);
      await toast.first().waitFor({timeout: 15_000});
      const shown = await toast.first().innerText();
      assert(!shown.includes("[") && !shown.includes(b.id), `toast: ${shown}`);
      const after = await (await fetch(`${server.twinApi}/api/v1/namespaces/${ns}/pods/${name}`)).json();
      assert(after.metadata.resourceVersion === before.metadata.resourceVersion && after.metadata.name === name, "the twin's pod changed");
      await tab.getByRole("button", {name: "Cancel", exact: true}).click();
      // The twin had no settings of its own: none again.
      await setReadOnly(page, b.id, null);
    });

    await check("a plugin command from the palette acts on the twin on screen, not the first connected cluster, and names it", async () => {
      // Both twins connected; the first comes first in load order: the old guess.
      await clusterRPC(page, "ClusterService/Connect", {context: a.id});
      await clusterRPC(page, "ClusterService/Connect", {context: b.id});
      await go(`/c/${b.id}/${PODS}`);
      await page.waitForSelector(ENGINE, {timeout: 60_000});
      await until("viewing the second twin", async () => (await page.locator("[data-active-context]").getAttribute("data-active-context")) === b.id);
      const search = page.getByLabel("Command palette search");
      await until("the command palette", async () => {
        if ((await search.count()) === 0) {
          await page.keyboard.press("Control+k");
        }
        return (await search.count()) > 0;
      });
      await search.fill("Record the cluster");
      const option = page.getByRole("option", {name: /Record the cluster/});
      assert((await option.innerText()).includes(b.displayName), `the command's row: ${await option.innerText()}`);
      await option.click();
      const got = await until("the command's report", async () => {
        const {value} = await clusterRPC(page, "PluginService/GetPluginStorageKey", {pluginName: "guest-cmd", key: "write"});
        return value && JSON.parse(value);
      }, 20_000);
      assert(got.context === b.id && got.contextName === CTX, `the command ran on ${JSON.stringify(got)}, not ${b.id}`);
      assert(got.create && got.create !== "", `the command could write: ${JSON.stringify(got)}`);
    });

    await check("the events page of a twin shows no id", async () => {
      await go(`/c/${b.id}/events`);
      await page.getByRole("heading", {name: "Event Stream"}).waitFor({timeout: 20_000});
      await noIdShown("the events page");
    });

    await check("a favourite namespace and read-only set on one of two same-named contexts stay off the other", async () => {
      const configFile = join(state, "config", "klados", "config.json");
      const loaded = page.locator('[data-settings-loaded="true"]');
      await go(`/settings/clusters/${a.id}`);
      await page.getByRole("heading", {name: `Cluster: ${a.displayName}`}).waitFor({timeout: 20_000});
      await loaded.waitFor({timeout: 20_000});
      await page.getByPlaceholder("Namespace name").fill("ns-007");
      await page.getByRole("button", {name: "Add", exact: true}).click();
      await page.getByLabel("Override global default").first().check();
      await page.getByLabel("Enable read-only mode for this cluster").check();
      const file = await until("the settings of the first in config.json", () => {
        const f = JSON.parse(readFileSync(configFile, "utf8"));
        const c = f.clusters?.[a.id];
        return c?.readOnly === true && c.favoriteNamespaces?.includes("ns-007") && f;
      }, 10_000);
      const twins = Object.keys(file.clusters[b.id] ?? {}); // an entry stays when its last setting is cleared
      assert(twins.length === 0 && file.clusters[CTX] === undefined, `settings stored elsewhere too: ${twins}, of ${Object.keys(file.clusters)}`);
      await go(`/settings/clusters/${b.id}`);
      await page.getByRole("heading", {name: `Cluster: ${b.displayName}`}).waitFor({timeout: 20_000});
      await loaded.waitFor({timeout: 20_000});
      assert(await page.getByText("No favorite namespaces configured.").isVisible(), "the second shows favourite namespaces");
      assert((await page.getByLabel("Enable read-only mode for this cluster").count()) === 0, "the second shows a read-only override");
      await noIdShown("the settings page");
      await go(`/settings/clusters/${a.id}`);
      await page.getByRole("heading", {name: `Cluster: ${a.displayName}`}).waitFor({timeout: 20_000});
      await loaded.waitFor({timeout: 20_000});
      await page.locator("span", {hasText: /^ns-007\s*×$/}).waitFor({timeout: 10_000});
      assert(await page.getByLabel("Enable read-only mode for this cluster").isChecked(), "the first lost its read-only mode");
    });

    await check("a name given in the settings is shown at once, with the kubeconfig's beside it in the list", async () => {
      const heading = (name) => page.getByRole("heading", {name: `Cluster: ${name}`, exact: true}).waitFor({timeout: 20_000});
      const nameIt = async (name) => {
        await go(`/settings/clusters/${a.id}`);
        await page.locator('[data-settings-loaded="true"]').waitFor({timeout: 20_000});
        await page.getByLabel("Display Name").fill(name);
        await page.getByLabel("Display Name").blur();
      };
      await nameIt("Production");
      await heading("Production");
      await go("/clusters");
      await until("both names in the list", async () => (await page.locator(`[data-context-id="${a.id}"]`).locator("xpath=..").innerText()).replace(/\s+/g, " ").trim() === `Production ${CTX}`);
      assert((await page.locator(`[data-context-id="${b.id}"]`).innerText()) === b.displayName, "the twin is called something else too");
      // What the settings call one is told from what another is called.
      await nameIt(SECOND);
      await heading(`${SECOND} · ${a.displayName}`);
      await nameIt("");
      await heading(a.displayName);
    });

    await check("an old name URL redirects to the id when one listed context has that name", async () => {
      await go(`/c/${SECOND}/${PODS}`);
      await hashIs(`/c/${second.id}/${PODS}`);
      await page.waitForSelector(ENGINE, {timeout: 60_000});
      await go(`/settings/clusters/${SECOND}`);
      await hashIs(`/settings/clusters/${second.id}`);
    });

    await check("an old name URL that two contexts share offers both and opens neither until one is picked", async () => {
      await go(`/c/${CTX}/${PODS}`);
      // The gate decides once, from the loaded list: shown ambiguous, it has
      // not redirected and will not.
      const gate = page.locator('[data-context-gate="ambiguous"]');
      await gate.waitFor({timeout: 20_000});
      assert((await page.evaluate(() => location.hash)) === `#/c/${CTX}/${PODS}`, "the URL changed by itself");
      assert((await page.locator(ENGINE).count()) === 0, "a list opened without a pick");
      for (const c of [a, b]) {
        assert((await gate.locator("button", {hasText: c.displayName}).count()) === 1, `no choice for ${c.displayName}`);
      }
      await gate.locator("button", {hasText: b.displayName}).click();
      await hashIs(`/c/${b.id}/${PODS}`);
      await page.waitForSelector(ENGINE, {timeout: 60_000});
      await clearFilter(page);
      await waitTotal(page, 61, 60_000);
    });

    const rewriteTwin = (names) => {
      const work = join(state, "work.yaml");
      writeFileSync(`${work}.tmp`, JSON.stringify({
        apiVersion: "v1",
        kind: "Config",
        clusters: names.map((n) => ({name: n, cluster: {server: server.twinApi}})),
        users: names.map((n) => ({name: n, user: {}})),
        contexts: names.map((n) => ({name: n, context: {cluster: n, user: n, namespace: "ns-000"}})),
        "current-context": names[0],
      }));
      renameSync(`${work}.tmp`, work);
    };

    await check("an Apply Manifest dialog open on a twin that leaves the files refuses, and the app does not switch to the other twin", async () => {
      // Both twins connected here, whatever earlier checks did; the second one viewed.
      await clusterRPC(page, "ClusterService/Connect", {context: a.id});
      await clusterRPC(page, "ClusterService/Connect", {context: b.id});
      await go(`/c/${a.id}/${PODS}`);
      await page.waitForSelector(ENGINE, {timeout: 60_000});
      await go(`/c/${b.id}/${PODS}`);
      await page.waitForSelector(ENGINE, {timeout: 60_000});
      await until("viewing the second twin", async () => (await page.locator("[data-active-context]").getAttribute("data-active-context")) === b.id);
      await page.keyboard.press("Control+Shift+A");
      const title = page.locator(`[data-dialog-context="${b.id}"]`);
      await title.waitFor({timeout: 10_000});
      assert((await title.innerText()).includes(`Apply Manifest to ${b.displayName}`), `dialog title: ${await title.innerText()}`);

      const settled = () => page.locator("[data-contexts-settled]").getAttribute("data-contexts-settled").then(Number);
      const before = await settled();
      rewriteTwin([SECOND]);
      await page.locator("[data-dialog-context-gone]").waitFor({timeout: 30_000});
      const checks = page.getByRole("dialog").getByRole("button", {name: "Check"});
      assert(await checks.isDisabled(), "Check is still enabled");
      // Nothing became the viewed cluster by itself, the other twin least of all:
      // asserted once the context store has finished the load that dropped
      // the twin, its tail (where a restore would happen) included, and the
      // first twin is still connected.
      await sleepUntilListed(page, b.id, false);
      await until("the context store settled after the reload", async () =>
        (await settled()) > before && (await page.locator("[data-contexts-loading]").getAttribute("data-contexts-loading")) === "0", 30_000);
      const first = decoded(await clusterRPC(page, "ClusterService/ListContexts", {})).find((c) => c.id === a.id);
      assert(first?.status === 2, `the first twin is not connected: ${JSON.stringify(first)}`);
      const active = page.locator("[data-active-context]");
      if ((await active.count()) > 0) {
        throw new Error(`the app switched to ${await active.getAttribute("data-active-context")}`);
      }
      await page.keyboard.press("Escape");
      await page.locator('[data-context-gate="unknown"]').waitFor({timeout: 10_000});
      // The YAML tab opened on that twin says so and blocks its save.
      await page.locator(`[role=tab][data-panel-context="${b.id}"][data-panel-cluster-gone]`).first().waitFor({timeout: 10_000});
    });

    await check("a context whose kubeconfig file drops it while its list is open says it is not listed", async () => {
      pageContext.set(page, second.id);
      await openPods(page);
      await page.waitForSelector(ENGINE, {timeout: 60_000});
      rewriteTwin(["FAKE-third-cluster"]);
      await page.locator('[data-context-gate="unknown"]').waitFor({timeout: 30_000});
      assert((await page.locator(ENGINE).count()) === 0, "the list is still open");
      await page.getByRole("button", {name: "Go to the cluster list"}).click();
      await hashIs("/clusters");
      await until("the first twin still listed, the dropped contexts gone", async () =>
        (await page.locator(`[data-context-id="${second.id}"]`).count()) === 0 && (await page.locator(`[data-context-id="${b.id}"]`).count()) === 0 && (await page.locator(`[data-context-id="${a.id}"]`).count()) === 1);
    });
  } finally {
    await context.close();
    await server.stop();
  }
}

/** Calls an app RPC from the page (same origin, its auth) and returns the JSON answer; fails unless it succeeds. */
async function clusterRPC(page, path, body) {
  const {status, json} = await page.evaluate(async ([p, b]) => {
    const res = await fetch(`/klados.v1.${p}`, {method: "POST", headers: {"Content-Type": "application/json"}, body: JSON.stringify(b)});
    return {status: res.status, json: await res.json()};
  }, [path, body]);
  assert(status === 200, `${path}: ${status} ${JSON.stringify(json)}`);
  return json;
}

/** The value in a JSON answer of clusterRPC. */
function decoded(json) {
  return JSON.parse(Buffer.from(json.resultJson ?? "", "base64").toString() || "null");
}

// ---------------------------------------------------------------------------
// A held name end to end (docs/KUBECONFIG_IDENTITY.md, "Held names"): a
// config.json from before context ids keeps HELD's settings by name, and a
// listed kubeconfig that is missing comes before the two files that define
// HELD. Its settings are parked: they apply to neither context and start
// nothing, but make both read-only, until the user applies them to one.

async function heldChecks(browser) {
  const state = join(root, "state-held");
  mkdirSync(state, {recursive: true});
  const file = (name) => join(state, name);
  const defines = (server) => `apiVersion: v1\nkind: Config\nclusters:\n- name: c\n  cluster: {server: "${server}"}\nusers:\n- name: u\n  user: {token: t}\ncontexts:\n- name: ${HELD}\n  context: {cluster: c, user: u}\n`;
  writeFileSync(file("held-a.yaml"), defines("https://held-a.invalid:6443"));
  writeFileSync(file("held-b.yaml"), defines("https://held-b.invalid:6443"));
  writeConfig(state, {
    kubeconfigPaths: [file("missing.yaml"), file("held-a.yaml"), file("held-b.yaml")],
    clusters: {[HELD]: {readOnly: true, displayName: "Kept"}},
    portForwards: {[HELD]: [{id: "pf-held", namespace: "db", resource: "svc", targetKind: "Service", targetName: "pg", localPort: 15432, remotePort: 5432, enabled: true}]},
  });
  mkdirSync(join(state, "state", "klados"), {recursive: true});
  writeFileSync(join(state, "state", "klados", "session.json"), JSON.stringify({connectedClusters: [HELD], lastActiveContext: HELD, activeNamespaces: {[HELD]: "db"}}));
  const server = await startServer({spec: "pods=10,churn=0", state});
  const [a, b] = server.contexts.filter((c) => c.name === HELD);
  const context = await browser.newContext({viewport: {width: 1600, height: 1000}});
  const page = await context.newPage();
  currentPage = page;
  page.on("pageerror", (e) => console.log(`     [pageerror] ${e.message}`));
  const rpc = (path, body) => page.evaluate(async ([p, bd]) => {
    const res = await fetch(`/klados.v1.${p}`, {method: "POST", headers: {"Content-Type": "application/json"}, body: JSON.stringify(bd)});
    return {status: res.status, json: await res.json()};
  }, [path, body]);
  const prefs = async (c) => decoded(await clusterRPC(page, "ConfigService/GetResolvedPrefs", {context: c.id}));
  try {
    await page.goto(`http://${server.addr}/#/`);

    await check("a held name's settings apply to neither of its contexts and start nothing, but make both read-only", async () => {
      assert(a && b && a.id !== b.id, `want two ${HELD} contexts: ${JSON.stringify(server.contexts)}`);
      for (const c of [a, b]) {
        const p = await prefs(c);
        assert(p.readOnly && p.heldReadOnly, `${c.displayName}: ${JSON.stringify(p)}`);
        const refused = await rpc("ResourceService/DeleteResource", {context: c.id, gvr: PODS, namespace: "db", name: "x"});
        assert(refused.status === 403 && JSON.stringify(refused.json).includes("read-only"), `a write to ${c.displayName}: ${refused.status} ${JSON.stringify(refused.json)}`);
        const row = await until(`the row of ${c.displayName}`, () => page.locator(`[data-context-id="${c.id}"]`).innerText());
        assert(!row.includes("Kept"), `the parked display name shows on ${c.displayName}: ${row}`);
        assert((await page.locator(`[data-context-id="${c.id}"]`).getAttribute("data-context-status")) === "disconnected", `${c.displayName} was connected`);
      }
      const cfg = decoded(await clusterRPC(page, "ConfigService/GetConfig", {}));
      assert(Object.keys(cfg.portForwards ?? {}).length === 0 && Object.keys(cfg.clusters ?? {}).length === 0 && !cfg.startupCluster, `settings the frontend sees: ${JSON.stringify(cfg)}`);
    });

    await check("the cluster settings page says why the held twin is read-only and offers no switch that would do nothing", async () => {
      await page.evaluate((id) => {
        location.hash = `/settings/clusters/${id}`;
      }, b.id);
      const note = page.getByTestId("held-read-only");
      await note.waitFor({timeout: 20_000});
      assert((await note.innerText()).includes(`settings kept for "${HELD}" from before context ids`), await note.innerText());
      assert(await page.getByRole("checkbox", {name: "Override global default"}).first().isDisabled(), "the read-only switch is enabled");
      await note.getByRole("button", {name: "Open kubeconfig problems"}).click();
      await until("the cluster list", () => page.evaluate(() => location.hash === "#/"));
    });

    await check("the kubeconfig problems panel lists what is kept, says what applying does, and applies it to the context picked", async () => {
      const section = page.getByRole("region", {name: `Settings kept for ${HELD}`});
      await section.waitFor({timeout: 20_000});
      const text = await section.innerText();
      assert(text.includes(`every context named ${HELD} is read-only`) && text.includes("Kept: read-only, a cluster setting, a saved port-forward, a namespace, a connection."), text);
      assert(!text.includes("Kept\n") && !text.includes("15432"), `values shown: ${text}`);
      await section.getByRole("combobox").selectOption(b.id);
      await section.getByRole("button", {name: "Apply…"}).click();
      const confirm = page.getByRole("alertdialog", {name: `Confirm for ${HELD}`});
      await confirm.waitFor({timeout: 20_000});
      const said = await confirm.innerText();
      assert(said.includes(`Into ${b.displayName}:`) && said.includes(`No longer read-only: ${a.displayName}.`), `the confirmation: ${said}`);
      await confirm.getByRole("button", {name: "Apply"}).click();
      await until("the kept settings gone from the panel", async () => (await page.getByRole("region", {name: `Settings kept for ${HELD}`}).count()) === 0);
      const pa = await prefs(a);
      const pb = await prefs(b);
      assert(!pa.readOnly && !pa.heldReadOnly, `${a.displayName} after the apply: ${JSON.stringify(pa)}`);
      assert(pb.readOnly && !pb.heldReadOnly, `${b.displayName} after the apply: ${JSON.stringify(pb)}`);
      const own = decoded(await clusterRPC(page, "ConfigService/GetClusterPrefs", {context: b.id}));
      assert(own?.displayName === "Kept" && own?.readOnly === true, `${b.displayName}'s own settings: ${JSON.stringify(own)}`);
      const cfg = decoded(await clusterRPC(page, "ConfigService/GetConfig", {}));
      assert(cfg.portForwards?.[b.id]?.[0]?.enabled === false, `the forward joined enabled: ${JSON.stringify(cfg.portForwards)}`);
    });
  } finally {
    await context.close();
    await server.stop();
  }
}

/** Changes a context's own settings through the app's RPC, as the settings page does. */
async function updateSettings(page, id, patch) {
  await clusterRPC(page, "ConfigService/UpdateClusterSettings", {context: id, patchJson: btoa(JSON.stringify(patch))});
}

async function setReadOnly(page, id, readOnly) {
  await updateSettings(page, id, {readOnly});
}

/** Waits until the cluster list in the page lists (or no longer lists) the context. */
async function sleepUntilListed(page, id, listed) {
  await until(`${id} ${listed ? "listed" : "gone"}`, () => page.evaluate(async ([want, l]) => {
    const res = await fetch("/klados.v1.ClusterService/ListContexts", {method: "POST", headers: {"Content-Type": "application/json"}, body: "{}"});
    const {resultJson} = await res.json();
    const contexts = JSON.parse(atob(resultJson ?? "") || "[]");
    return contexts.some((c) => c.id === want) === l;
  }, [id, listed]), 30_000);
}

// ---------------------------------------------------------------------------
// Helm releases: the list the command palette opens, from the release
// Secrets of the fake cluster. The releases view decodes release
// payloads by design; the Secrets list still serves none.

async function helmChecks(browser) {
  const payloadKB = 8;
  const server = await startServer({spec: `pods=10,secrets=7,helm_secrets=23,helm_payload_kb=${payloadKB},namespaces=3,churn=0`});
  const page = await newPage(browser, server);
  // What each release should show: its latest revision, read as metadata
  // (no payload) from the fake API server.
  const res = await fetch(`${server.api}/api/v1/secrets?fieldSelector=${encodeURIComponent("type=helm.sh/release.v1")}`, {
    headers: {Accept: "application/json;as=PartialObjectMetadataList;g=meta.k8s.io;v=v1"},
  });
  const want = {};
  for (const s of (await res.json()).items) {
    const l = s.metadata.labels;
    const version = Number(l.version);
    if (!want[l.name] || want[l.name].version < version) {
      want[l.name] = {namespace: s.metadata.namespace, version, status: l.status};
    }
  }
  const names = Object.keys(want).sort();
  const cells = () => page.evaluate(() => [...document.querySelectorAll("[role=grid] [data-row-index]")]
    .sort((a, b) => Number(a.getAttribute("data-row-index")) - Number(b.getAttribute("data-row-index")))
    .map((row) => Object.fromEntries(["Name", "Namespace", "Status", "Revision", "Chart"].map((c) => [c, row.querySelector(`[data-col="${c}"]`)?.textContent?.trim() ?? ""]))));
  const capitalize = (s) => s[0].toUpperCase() + s.slice(1);
  const chart = (name, version) => `chart-${Number(/release-(\d+)/.exec(name)[1]) % 5}-1.${version}.0`;
  let afterHelm = 0;
  try {
    const before = payloadBytes(await servedStats(server));

    await check("the command palette opens Helm releases with one row per release and real columns", async () => {
      assert(names.length === 8, `want 8 releases in the fake cluster, got ${names.length}`);
      await page.keyboard.press("Control+k");
      await page.getByPlaceholder("Search resources, navigate, run actions…").fill("HelmRelease");
      await page.getByRole("option").filter({hasText: /^HelmRelease/}).first().click();
      await page.waitForSelector(ENGINE);
      console.log(`     opened ${await page.evaluate(() => location.hash)}`);
      await until("Helm releases live with 8 rows", async () => {
        const p = await phase(page);
        if (p && !["live", "syncing", "loading"].includes(p)) {
          const msg = await page.locator("[data-status-message]").first().textContent({timeout: 1000}).catch(() => "");
          throw new Error(`list phase ${p}: ${msg?.trim()}`);
        }
        return p === "live" && (await totalText(page))?.trim() === "8 items";
      }, 60_000);
      console.log(`     Name header before sorting: aria-sort=${await page.locator('[data-header-col="Name"]').getAttribute("aria-sort")}`);
      await sortBy(page, "Name", false);
      const rows = await until("8 rendered rows by name", async () => {
        const r = await cells();
        if (r.length === 8 && !isDeepStrictEqual(r.map((x) => x.Name), names)) {
          throw new Error(`rows: ${r.map((x) => x.Name)}`);
        }
        return r.length === 8 && r.every((x) => x.Status && x.Chart) && r;
      });
      for (const r of rows) {
        const w = want[r.Name];
        const expect = {Name: r.Name, Namespace: w.namespace, Status: capitalize(w.status), Revision: `rev ${w.version}`, Chart: chart(r.Name, w.version)};
        assert(isDeepStrictEqual(r, expect), `row ${JSON.stringify(r)}, want ${JSON.stringify(expect)}`);
      }
      assert(rows.some((r) => r.Status === "Failed") && rows.some((r) => r.Revision === "rev 2"), `want a failed release and one with two revisions: ${JSON.stringify(rows)}`);
    });

    await check("sorting Helm releases by name descending reverses the rows", async () => {
      await sortBy(page, "Name", true);
      await until("rows by name, descending", async () => isDeepStrictEqual((await cells()).map((r) => r.Name), [...names].reverse()));
    });

    await check("the drawer of a Helm release shows its status, revision and chart", async () => {
      const name = names.find((n) => want[n].status === "failed");
      await (await rowByName(page, name)).click();
      const drawer = page.locator("[role=dialog]");
      await drawer.locator("[data-live-detail]").waitFor({timeout: 30_000});
      const w = want[name];
      const expect = ["Failed", `Revision ${w.version} failed`, chart(name, w.version).replace(/-(?=[^-]*$)/, " "), w.namespace];
      await until(`the drawer shows ${expect}`, async () => {
        const text = await drawer.textContent();
        if (!expect.every((e) => text.includes(e))) {
          throw new Error(`drawer text: ${text.slice(0, 300)}`);
        }
        return true;
      }, 30_000);
      await page.keyboard.press("Escape");
    });

    await check("the Helm releases view downloads release payloads", async () => {
      afterHelm = payloadBytes(await servedStats(server));
      console.log(`     Helm payload bytes served for the releases view: ${afterHelm - before}`);
      assert(afterHelm - before >= 23 * (payloadKB << 10), `${afterHelm - before} payload bytes, want every release Secret's`);
    });

    await check("the Secrets list next to it serves no Helm payload", async () => {
      await openList(page, SECRETS);
      await page.waitForSelector(ENGINE);
      await waitTotal(page, 30);
      await until("live", async () => (await phase(page)) === "live", 60_000);
      const stats = await servedStats(server);
      assert(payloadBytes(stats) === afterHelm, `the Secrets list served ${payloadBytes(stats) - afterHelm} Helm payload bytes: ${JSON.stringify(stats)}`);
    });
  } finally {
    await page.context().close();
    await server.stop();
  }
}

/** The page of a Helm release: its tabs, a comparison, a rollback, its tests and an uninstall, against a fake cluster that Helm writes to. */
async function releaseChecks(browser) {
  const server = await startServer({spec: "pods=2,nodes=1,configmaps=1,secrets=1,namespaces=1,churn=0,bare_kinds=1"});
  const NS = `${server.api}/api/v1/namespaces/ns-000`;
  const post = async (kind, obj) => {
    const res = await fetch(`${NS}/${kind}`, {method: "POST", headers: {"Content-Type": "application/json"}, body: JSON.stringify({apiVersion: "v1", ...obj, metadata: {namespace: "ns-000", ...obj.metadata}})});
    assert(res.ok, `POST ${kind}: ${res.status} ${await res.text()}`);
  };
  const get = async (path) => {
    const res = await fetch(`${NS}/${path}`);
    return res.ok ? res.json() : undefined;
  };
  const object = (kind, name, more, annotations = "") => `---\n# Source: shop/templates/${name}.yaml\napiVersion: v1\nkind: ${kind}\nmetadata:\n  name: ${name}\n${annotations}${more}`;
  const KEEP = "  annotations:\n    helm.sh/resource-policy: keep\n";
  const first = object("ConfigMap", "shop", "data:\n  tier: back\n") + object("ConfigMap", "shop-old", "data:\n  a: b\n");
  const second = object("ConfigMap", "shop", "data:\n  tier: front\n") + object("Secret", "shop", "stringData:\n  password: hunter2\n") + object("ConfigMap", "shop-data", "data:\n  a: b\n", KEEP);
  const release = (version, status, manifest, config, description, name = "shop") => {
    const at = new Date(Date.now() - (10 - version) * 3_600_000).toISOString();
    const rel = {
      name, namespace: "ns-000", version, manifest, config,
      info: {first_deployed: "2026-01-02T03:04:05Z", last_deployed: at, status, description, notes: "Thank you for installing shop.\n\nIts address:\n  kubectl get ingress shop"},
      chart: {metadata: {name: "shop", version: `1.${version}.0`, appVersion: "2.1", apiVersion: "v2", description: "The shop of the fake cluster", home: "https://example.com/shop"}, values: {replicas: 1, image: {tag: "2.1"}}},
      hooks: [{name: "shop-test", kind: "Pod", path: "shop/templates/test.yaml", events: ["test"], last_run: {phase: ""}, manifest: "apiVersion: v1\nkind: Pod\nmetadata:\n  name: shop-test\n  annotations:\n    helm.sh/hook: test\nspec:\n  containers:\n    - {name: test, image: busybox}\n"}],
    };
    const inner = gzipSync(JSON.stringify(rel)).toString("base64");
    return post("secrets", {kind: "Secret", type: "helm.sh/release.v1", data: {release: Buffer.from(inner).toString("base64")}, metadata: {name: `sh.helm.release.v1.${name}.v${version}`, labels: {owner: "helm", name, status, version: String(version)}}});
  };
  await release(1, "failed", first, {}, "Release \"broken\" failed: no room", "broken");
  await release(1, "superseded", first, {tier: "back"}, "Install complete");
  await release(2, "deployed", second, {tier: "front", db: {dsn: "postgres://shop:hunter2@db"}}, "Upgrade complete");
  await post("configmaps", {kind: "ConfigMap", metadata: {name: "shop"}, data: {tier: "front"}});
  await post("configmaps", {kind: "ConfigMap", metadata: {name: "shop-data", annotations: {"helm.sh/resource-policy": "keep"}}});

  const page = await newPage(browser, server);
  const tab = (name) => page.getByRole("button", {name, exact: true}).last().click();
  const panel = page.locator("[data-template-tab]:visible");
  const shows = (...texts) => until(`the tab to show ${texts}`, async () => {
    const text = await panel.innerText();
    if (!texts.every((t) => text.includes(t))) {
      throw new Error(text.slice(0, 600));
    }
    return text;
  });
  const open = () => page.evaluate((hash) => { location.hash = hash; }, `/c/${server.ctx}/helm.v1.releases/ns-000/shop`);
  const dialog = page.getByRole("dialog");
  try {
    await check("the page of the cluster tells of a release that failed, and leads to it", async () => {
      await page.getByText("1 Helm release failed").waitFor();
      await page.getByRole("button", {name: "Show them", exact: true}).click();
      await until("the release that failed, alone", async () => {
        const names = (await windowRows(page)).rows.map((r) => r.name);
        return names.length === 1 && names[0].includes("broken");
      });
      assert(!(await page.getByTitle("Create resource").count()), "a release can be created");
      assert(!(await page.getByRole("button", {name: "Delete broken"}).count()), "the list deletes a release, which only Helm can");
    });

    await check("the page of a Helm release says what it is, and its tabs what it has", async () => {
      await open();
      await shows("Deployed", "shop 1.2.0", "The shop of the fake cluster", "Upgrade complete");
      await tab("Notes");
      await shows("kubectl get ingress shop");
      await tab("Hooks");
      await shows("Pod/shop-test", "Never");
      await tab("Resources");
      await shows("1 object of 3 is missing in the cluster", "Secret/shop", "Missing", "Helm keeps it");
    });

    await check("the values of a release and of its Secrets are hidden until somebody asks", async () => {
      const logged = server.log().length;
      await tab("Values");
      const hidden = await shows("dsn: ••••••••", "tier: ••••••••");
      assert(!hidden.includes("hunter2"), "a value is shown");
      await page.getByRole("button", {name: "Show values", exact: true}).click();
      await dialog.getByText("postgres://shop:hunter2@db").waitFor();
      await page.keyboard.press("Escape");
      await dialog.waitFor({state: "hidden"});
      await tab("Manifest");
      assert(!(await shows("password: ••••••••", "tier: front")).includes("hunter2"), "a Secret is shown");
      await page.getByRole("button", {name: "Show what its Secrets hold", exact: true}).click();
      await dialog.getByText("password: hunter2").waitFor();
      await page.keyboard.press("Escape");
      await dialog.waitFor({state: "hidden"});
      const log = server.log().slice(logged);
      assert(!log.includes("hunter2"), "a value is in the log");
      assert(log.includes("helm release values read"), "nothing says who read them");
    });

    await check("two revisions of a release are compared", async () => {
      await tab("History");
      await shows("Install complete", "Superseded");
      await page.getByRole("button", {name: "Compare 2 with…", exact: true}).click();
      await until("the difference", async () => {
        const text = await dialog.innerText();
        return text.includes("tier: back") && text.includes("tier: front") && !text.includes("hunter2");
      });
      await page.keyboard.press("Escape");
      await dialog.waitFor({state: "hidden"});
    });

    await check("a rollback says what happens to which object, does it, and says how it went", async () => {
      await page.getByRole("button", {name: "Roll back to 1…", exact: true}).click();
      const text = await until("the plan", async () => {
        const t = await dialog.innerText();
        return t.includes("What happens to its objects (4)") && t.includes("tier: back") && t;
      });
      for (const name of ["Change", "Create", "Missing", "Keep", "shop-old", "shop-data"]) {
        assert(text.includes(name), `no ${name} in: ${text}`);
      }
      assert(!text.includes("hunter2"), "a Secret is shown");
      await dialog.getByRole("button", {name: "Roll back to revision 1", exact: true}).click();
      await until("the rollback", async () => (await get("configmaps/shop"))?.data.tier === "back");
      assert(await get("configmaps/shop-old"), "what the rollback creates is not there");
      assert(await get("configmaps/shop-data"), "what the chart has Helm keep is gone");
      await shows("Rollback to 1");
      await tab("Overview");
      await shows("Roll back shop to revision 1: done", "Rolled back to revision 1");
    });

    await check("the tests of a release run until they are cancelled", async () => {
      await page.getByRole("button", {name: "Run its tests", exact: true}).click();
      const question = page.getByRole("alertdialog");
      assert((await question.innerText()).includes("shop-test"), "the question names no pod");
      await question.getByRole("button", {name: "Run its tests", exact: true}).click();
      await until("the test pod", () => get("pods/shop-test"));
      await shows("Test shop…");
      await page.getByRole("button", {name: "Cancel Test shop", exact: true}).click();
      await shows("Test shop: cancelled", "its pods deleted");
      assert(!(await get("pods/shop-test")), "the test pod is still there");
    });

    await check("on a read-only cluster nothing of it can be changed", async () => {
      await page.getByRole("button", {name: /read-only/i}).first().click();
      await until("the lock", () => page.getByRole("button", {name: "Run its tests", exact: true}).isDisabled());
      await page.getByRole("button", {name: "Uninstall…", exact: true}).click();
      await until("the submit to be off", () => dialog.getByRole("button", {name: "Uninstall", exact: true}).isDisabled());
      await page.keyboard.press("Escape");
      await page.getByRole("button", {name: /read-only/i}).first().click();
      await until("no lock", () => page.getByRole("button", {name: "Run its tests", exact: true}).isEnabled());
    });

    await check("an uninstall deletes what it says, and the page says that the release is gone", async () => {
      await page.getByRole("button", {name: "Uninstall…", exact: true}).click();
      await dialog.getByText("Deletes 2 objects of the cluster").waitFor();
      await dialog.getByRole("button", {name: "Uninstall", exact: true}).click();
      await until("no objects", async () => !(await get("configmaps/shop")) && !(await get("configmaps/shop-old")));
      await until("no history", async () => !(await get("secrets/sh.helm.release.v1.shop.v1")));
      await page.getByText("Uninstalled", {exact: false}).first().waitFor();
    });
  } finally {
    await page.context().close();
    await server.stop();
  }
}

// Clusters that are down beside one that is not. The browser has six
// connections to the app: while calls to a dead cluster waited for it, a few
// visits used them all and no page of any cluster loaded for minutes.
/** The page of a cluster asks for what it needs before the Connect of the same click is through. */
async function overtakenConnectCheck(browser) {
  const server = await startServer({spec: "pods=200,churn=0,bare_kinds=1", state: join(root, "state-overtaken")});
  const context = await browser.newContext({viewport: {width: 1600, height: 1000}});
  const page = await context.newPage();
  currentPage = page;
  pageContext.set(page, server.ctx);
  try {
    await check("a cluster whose page is there before its connection still loads its resources and lists", async () => {
      await page.route("**/klados.v1.ClusterService/Connect", async (route) => {
        await sleep(700);
        await route.continue();
      });
      const early = ["ClusterService/Activate", "ResourceService/ListAPIResources"].map((rpc) => page.waitForResponse((r) => r.url().endsWith(rpc)));
      await page.goto(`http://${server.addr}/#/`);
      await page.locator(`[data-context-id="${server.ctx}"]`).click();
      for (const answer of await Promise.all(early)) {
        assert(!answer.ok(), `${answer.url()} came after the connection: this proves nothing`);
      }
      await page.getByRole("button", {name: "Custom Resources"}).click();
      await page.getByRole("button", {name: "example.com"}).waitFor({timeout: 10_000}); // which the sidebar knows from discovery alone
      await openPods(page);
      await waitTotal(page, 200, 20_000);
      await until("the cluster watched", () => logLines(server, "cluster monitoring activated", "").length > 0, 10_000);
    });

    // The browser has six connections to the app, and each stream keeps one.
    await check("a window has one event stream, however fast its pages change", async () => {
      const streams = new Set();
      page.on("request", (r) => r.url().endsWith("EventService/Subscribe") && streams.add(r));
      for (const over of ["requestfinished", "requestfailed"]) {
        page.on(over, (r) => streams.delete(r));
      }
      let nth = 0;
      await page.route("**/klados.v1.EventService/Subscribe", async (route) => {
        await sleep(nth++ % 2 === 0 ? 150 : 0);
        await route.continue().catch(() => undefined);
      });
      await page.reload();
      for (const path of ["core.v1.nodes", "port-forwards", "core.v1.events", "core.v1.pods", "port-forwards", "core.v1.pods"]) {
        await page.evaluate((hash) => {
          location.hash = hash;
        }, `/c/${server.ctx}/${path}`);
        await sleep(40);
      }
      await waitTotal(page, 200, 20_000);
      await sleep(500);
      assert(streams.size === 1, `${streams.size} event streams are open`);
    });
  } finally {
    await context.close();
    await server.stop();
  }
}

/** Whoever goes to a place in a cluster gets that connected, but for one that they disconnected. */
async function placeChecks(browser) {
  const state = join(root, "state-places");
  mkdirSync(state, {recursive: true});
  let api = "";
  const flaky = await cuttableProxy(() => api);
  const silent = await cuttableProxy(() => api);
  silent.silence();
  const kubeconfig = join(state, "places.yaml");
  writeFileSync(kubeconfig, `apiVersion: v1\nkind: Config
users:
- {name: u, user: {}}
clusters:
- {name: flaky, cluster: {server: "http://${flaky.addr}"}}
- {name: silent, cluster: {server: "http://${silent.addr}"}}
contexts:
- {name: flaky, context: {cluster: flaky, user: u}}
- {name: silent, context: {cluster: silent, user: u}}
`);
  writeConfig(state, {kubeconfigPaths: [kubeconfig]});
  const server = await startServer({spec: "pods=20,churn=0", state});
  api = new URL(server.api).host;
  const id = Object.fromEntries(server.contexts.map((c) => [c.name, c.id]));
  const context = await browser.newContext({viewport: {width: 1600, height: 1000}});
  const windows = [];
  const open = async (path) => {
    const page = await context.newPage();
    page.on("pageerror", (e) => console.log(`     [pageerror] ${e.message}`));
    currentPage = page;
    windows.push(page);
    await page.goto(`http://${server.addr}/#${path}`);
    return page;
  };
  const go = (page, path) => page.evaluate((h) => {
    location.hash = h;
  }, path);
  const gate = (page, status) => page.locator(`[data-context-gate="${status}"]`);
  const statusOf = async (name) => (await listContexts(server.addr)).find((c) => c.id === id[name]);
  const connects = (name) => logLines(server, "cluster status changed", `id=${id[name]}`).filter((l) => l.includes("status=connecting") && !l.includes("context=")).length;
  try {
    let a, b;
    await check("a link to an object of a cluster that is not connected connects it, once for two windows, and opens the object", async () => {
      const path = `/c/${id.flaky}/${PODS}`;
      const {items} = await (await fetch(`${server.api}/api/v1/pods`)).json();
      const {namespace} = items.find((p) => p.metadata.name === podName(0)).metadata;
      [a, b] = await Promise.all([open(`${path}/${namespace}/${podName(0)}`), open(path)]);
      await a.getByText("Containers (2)").waitFor({timeout: 20_000});
      await b.waitForSelector(ENGINE, {timeout: 20_000});
      await waitTotal(b, 20, 20_000);
      assert(connects("flaky") === 1, `${connects("flaky")} connections were begun`);
      assert(connects("silent") === 0, "a cluster was connected that nobody went to");
    });

    await check("a cluster that one window disconnects says so in the other, stays so through Back and a reload, and comes back for both", async () => {
      await go(a, "/clusters");
      await a.getByRole("button", {name: "Disconnect flaky"}).click();
      await until("the other window to say so", async () => (await b.locator("[data-disconnected]").textContent({timeout: 1000})).includes("You disconnected it"));
      assert(await b.locator(ENGINE).count(), "the page went away under the user");
      await a.goBack();
      await gate(a, "disconnected").getByText("You disconnected it").waitFor();
      await a.reload();
      await gate(a, "disconnected").getByText("You disconnected it").waitFor();
      assert((await statusOf("flaky")).byHand && connects("flaky") === 1, "it was connected again");
      await gate(a, "disconnected").getByRole("button", {name: "Connect", exact: true}).click();
      await a.getByText("Containers (2)").waitFor({timeout: 20_000});
      await until("the other window to follow", async () => (await b.locator("[data-disconnected]").count()) === 0);
      await until("its list", async () => (await phase(b)) === "live", 30_000);
    });

    await check("a cluster that does not answer can be left at that", async () => {
      await go(b, `/c/${id.silent}/${PODS}`);
      await gate(b, "connecting").getByText("Connecting to silent…").waitFor();
      assert(!(await b.locator(ENGINE).count()), "an empty list shows");
      await gate(b, "connecting").getByRole("button", {name: "Cancel"}).click();
      await gate(b, "disconnected").getByText("silent is not connected").waitFor();
      await go(b, `/c/${id.silent}/core.v1.nodes`);
      await go(b, "/clusters");
      await go(b, `/c/${id.silent}/${PODS}`);
      await gate(b, "disconnected").getByRole("button", {name: "Connect", exact: true}).waitFor();
      assert(connects("silent") === 1, "it was connected again");
    });
  } finally {
    await context.close();
    await server.stop();
    await silent.close();
    await flaky.close();
  }
}

async function outageChecks(browser) {
  await overtakenConnectCheck(browser);
  await placeChecks(browser);
  const state = join(root, "state-outage");
  mkdirSync(state, {recursive: true});
  // Leads to the fake cluster, once that has an address.
  let api = "";
  const refusing = await cuttableProxy(() => api);
  await refusing.close();
  const silent = await cuttableProxy(() => api);
  silent.silence();
  const flaky = await cuttableProxy(() => api);
  const addrs = {refusing: refusing.addr, silent: silent.addr, flaky: flaky.addr};
  const kubeconfig = join(state, "outage.yaml");
  writeFileSync(kubeconfig, `apiVersion: v1\nkind: Config\nusers:\n- name: u\n  user: {}\nclusters:\n${Object.entries(addrs)
    .map(([n, a]) => `- name: ${n}\n  cluster: {server: "http://${a}"}\n`)
    .join("")}contexts:\n${Object.keys(addrs)
    .map((n) => `- name: ${n}\n  context: {cluster: ${n}, user: u}\n`)
    .join("")}`);
  writeConfig(state, {kubeconfigPaths: [kubeconfig]});
  const server = await startServer({spec: "pods=200,churn=0", state});
  api = new URL(server.api).host;
  const id = Object.fromEntries(server.contexts.map((c) => [c.name, c.id]));
  const page = await newPage(browser, server);
  const go = (hash) => page.evaluate((h) => {
    location.hash = h;
  }, hash);
  const status = (name) => page.locator(`[data-context-id="${id[name]}"]`).getAttribute("data-context-status");
  const problem = () => page.locator("[data-connection-problem]");
  const liveListLoads = async () => {
    await go(`/c/${server.ctx}/${PODS}`);
    await page.waitForSelector(ENGINE);
    await waitTotal(page, 200, 20_000);
  };
  // What the owner did: into the cluster, around in it, and back.
  const visit = async (name) => {
    await go(`/c/${id[name]}/${PODS}`);
    await page.waitForTimeout(300);
    await go(`/c/${id[name]}`);
    await page.waitForTimeout(300);
  };
  const connectTo = async (name) => {
    await go("/clusters");
    await page.locator(`[data-context-id="${id[name]}"]`).click();
    await until(`the ${name} cluster's page`, () => page.evaluate((h) => location.hash === h, `#/c/${id[name]}`));
  };

  try {
    for (const [name, cause] of [["refusing", "connection refused"], ["silent", "no answer"]]) {
      await check(`a ${name} cluster is shown unreachable with its cause, and the live one beside it loads`, async () => {
        await connectTo(name);
        await until("the problem bar", async () => {
          const text = await problem().textContent({timeout: 1000});
          return text.includes(`${name}: unreachable`) && text.includes(`${addrs[name]}: ${cause}`);
        });
        for (let i = 0; i < 4; i++) {
          await visit(name);
        }
        await liveListLoads();
        assert((await problem().count()) === 0, "the live cluster shows the dead one's problem");
        await go("/clusters");
        await until("the list's status", async () => (await status(name)) === "error" && (await status(CTX)) === "connected");
      });
    }

    await check("a cluster that goes silent while viewed holds up nothing else, and comes back by itself with its lists", async () => {
      await connectTo("flaky");
      await go(`/c/${id.flaky}/${PODS}`);
      await waitTotal(page, 200);
      flaky.silence();
      for (let i = 0; i < 4; i++) {
        await visit("flaky");
      }
      await until("the problem bar", async () => (await problem().textContent({timeout: 1000})).includes("flaky: unreachable."), 40_000);
      await liveListLoads();
      await go(`/c/${id.flaky}/${PODS}`);
      await until("the problem of the cluster on screen", async () => (await problem().count()) === 1);
      await source(server, "delete", 3);
      flaky.restore();
      await until("the problem to go away", async () => (await problem().count()) === 0, 60_000);
      await waitTotal(page, 199);
      await until("live", async () => (await phase(page)) === "live", 60_000);
    });

    await check("the events page keeps what it has while the cluster is gone, says so, and goes on after it", async () => {
      await go(`/c/${id.flaky}/events`);
      const count = () => page.getByTestId("events-count").textContent({timeout: 1000});
      const {items} = await (await fetch(`${server.api}/api/v1/events`)).json();
      await until("all events", async () => (await count()).startsWith(`${items.length} events`));
      const before = await count();
      const gone = page.getByText("Cluster unreachable");
      flaky.silence();
      await until("the outage", async () => (await gone.count()) > 0, 40_000);
      assert((await count()) === before, `${await count()} during the outage, ${before} before`);
      assert((await page.locator("[role=grid] [data-row-index]").count()) > 0, "no rows during the outage");
      flaky.restore();
      await until("the end of the outage", async () => (await gone.count()) === 0, 60_000);
      await until("the events", async () => (await count()) === before, 20_000);
    });
  } finally {
    await page.context().close();
    await server.stop();
    await silent.close();
    await flaky.close();
  }
}

/**
 * Has every component of klados call window.breaks with its name before it is drawn: a mistake
 * where the check wants one, which no build of klados has a hook for.
 */
async function breakable(context) {
  await context.route(/\/assets\/[^/]+\.js$/, async (route) => {
    const response = await route.fetch();
    const body = (await response.text()).replace(/^(\s*)function ([A-Z][\w$]*)\(\$\$anchor(, \$\$props)?\) \{$/gm, (all, _, name) => `${all} globalThis.breaks?.(${JSON.stringify(name)});`);
    await route.fulfill({response, body});
  });
}

/** What klados costs when it fails: the part of the page that it fails in ($lib/components/Part.svelte). */
async function brokenChecks(browser) {
  const server = await startServer({spec: "pods=6,deployments=1,namespaces=1,churn=0"});
  const page = await newPage(browser, server, {before: breakable});
  const shells = [];
  page.on("websocket", (ws) => /\/ws\/exec\//.test(ws.url()) && shells.push(ws));
  const asked = [];
  page.on("dialog", (d) => {
    asked.push(d.message());
    void d.dismiss();
  });
  const breaks = (name) => page.evaluate((broken) => {
    globalThis.breaks = (component) => {
      if (component === broken) {
        throw new TypeError("on purpose");
      }
    };
  }, name);
  const drawer = page.locator("[role=dialog][aria-label^='Resource detail']");
  const panel = page.locator("[data-panel-tab]:visible");
  const button = (name, at = page) => at.getByRole("button", {name, exact: true});
  const menu = async (pod, name) => {
    await (await until(`the row of ${pod}`, () => rowByName(page, pod))).click({button: "right"});
    await page.getByRole("menuitem", {name, exact: true}).click();
  };
  const logged = (where) => server.log().split("\n").filter((l) => l.includes("the page caught an error") && l.includes(`in="${where}"`));
  try {
    await openPods(page);
    await waitTotal(page, 6);
    await menu(podName(1), "Open terminal");
    await panel.locator(".xterm-screen").waitFor({timeout: 20_000});
    await menu(podName(2), "View YAML");
    await button("Edit", panel).click({timeout: 20_000});
    await panel.locator(".cm-line").first().click();
    await page.keyboard.press("Home");
    await page.keyboard.type("# mine ");

    await check("an object that klados fails to show costs the drawer: the list, unsaved YAML and a shell go on, and the log has the place once", async () => {
      await breaks("ResourceDetail");
      await (await rowByName(page, podName(3))).click();
      const alert = drawer.getByRole("alert");
      await alert.getByText("Klados failed to show the object").waitFor({timeout: 20_000});
      assert((await alert.innerText()).includes("That is a mistake in klados itself, and its log says where. The rest goes on."), await alert.innerText());
      await button("Open it again", drawer).click();
      await alert.waitFor();
      assert((await panel.locator(".cm-content").innerText()).startsWith("# mine "), "the YAML of the bottom panel is gone");
      assert(shells.length === 1 && !shells[0].isClosed(), "the shell ended");
      // That it was caught again may come before the place.
      const line = await until("the place in the log", () => logged("the object").find((l) => l.includes("ResourceDetail")), 10_000);
      assert(/TypeError: on purpose/.test(line), line);
      await source(server, "create", 6);
      await waitTotal(page, 7);
      await breaks("");
      await button("Open it again", drawer).click();
      await button("Events", drawer).waitFor({timeout: 20_000});
      assert((await drawer.getByRole("alert").count()) === 0, "it stays broken");
    });

    await check("a tab that klados fails to show costs that tab", async () => {
      await breaks("LiveEventsPanel");
      await button("Events", drawer).click();
      await drawer.getByText("Klados failed to show this tab").waitFor({timeout: 20_000});
      await button("Overview", drawer).click();
      await until("the overview", async () => (await drawer.innerText()).includes(podName(3)) && (await drawer.getByRole("alert").count()) === 0);
      await breaks("");
      await button("Events", drawer).click();
      await until("the events", async () => (await drawer.locator("[data-live-events]").count()) === 1);
      await button("Close", drawer).click();
    });

    await check("a YAML that breaks has what was typed in it when it is opened again, or gives it to the clipboard", async () => {
      await page.context().grantPermissions(["clipboard-read", "clipboard-write"]);
      await breaks("DiffView");
      await button("Review Changes", panel).click();
      await panel.getByText("Klados failed to show the YAML").waitFor({timeout: 20_000});
      await button("Copy what you typed", panel).click();
      await button("Copied", panel).waitFor();
      assert((await page.evaluate(() => navigator.clipboard.readText())).startsWith("# mine "), "it is not in the clipboard");
      await page.getByLabel("Close tab").last().click();
      await until("the question", () => asked.length === 1);
      await breaks("");
      await button("Open it again", panel).click();
      await until("what was typed", async () => (await panel.locator(".cm-content").innerText()).startsWith("# mine "));
      await button("Save", panel).waitFor();
      assert(!shells[0].isClosed(), "the shell ended");
    });

    await check("what no part can catch is told once, and what is normal not at all", async () => {
      await page.evaluate(() => {
        for (let i = 0; i < 5; i++) {
          setTimeout(() => {
            throw new TypeError("on purpose");
          });
          void Promise.reject(new DOMException("aborted", "AbortError"));
        }
      });
      const toasts = page.locator("[aria-live=polite]").getByText("Klados failed at");
      await toasts.first().waitFor();
      assert((await toasts.count()) === 1, (await toasts.allInnerTexts()).join(" | "));
    });

    await check("a page whose code does not load says so, and is there after another try or a reload", async () => {
      const other = await page.context().newPage();
      currentPage = other;
      let gone = true;
      await other.route(/\/assets\/panels-[^/]+\.js$/, (route) => (gone ? route.abort() : route.fallback()));
      await other.goto(`http://${server.addr}/#/c/${server.ctx}`);
      await other.getByText("Klados did not load this page").waitFor({timeout: 20_000});
      gone = false;
      await button("Try again", other).click();
      const there = await other.getByRole("heading", {name: CTX}).waitFor({timeout: 5000}).then(() => true, () => false);
      console.log(`     another try is enough: ${there}`);
      if (!there) {
        await button("Load the page again", other).click();
        await other.getByRole("heading", {name: CTX}).waitFor({timeout: 20_000});
      }
      await other.close();
    });
  } finally {
    await page.context().close();
    await server.stop();
  }
}
