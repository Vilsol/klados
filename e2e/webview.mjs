// The desktop app in its own web view, WebKitGTK, with a synthetic cluster: what
// browser.mjs cannot see, as its pages are Chromium's. Run it through `mise run
// e2e:webview`, which builds the app and brings the tools.
//
// Usage: node e2e/webview.mjs --bin <klados with the desktop> [--rounds <n>] [--keep]
// --rounds goes n times through all pages instead of the checks, and says what the
// processes hold after each (MB).
//
// The window is on a display of its own, its bus knows no service, and all of its
// folders are in a sandbox; the run ends if a process of it is not. Keys and clicks
// are the X server's. The page is read over WebKit's remote inspector.

import {execFileSync, spawn} from "node:child_process";
import {existsSync, mkdirSync, mkdtempSync, readdirSync, readFileSync, rmSync, writeFileSync} from "node:fs";
import net from "node:net";
import {gzipSync} from "node:zlib";
import {tmpdir} from "node:os";
import {join} from "node:path";
import {parseArgs} from "node:util";

const {values: args} = parseArgs({options: {bin: {type: "string"}, rounds: {type: "string"}, keep: {type: "boolean"}}});
if (!args.bin) {
  throw new Error("--bin is required");
}

const PODS = "core.v1.pods";
const MAP = "core.v1.configmaps/ns-000/config-0000000";
const root = mkdtempSync(join(tmpdir(), "klados-webview-"));
const bus = `unix:abstract=klados-webview-${process.pid}`;
const started = [];
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

process.on("exit", () => {
  for (const p of started.reverse()) {
    p.kill("SIGKILL");
  }
  if (!args.keep) {
    rmSync(root, {recursive: true, force: true});
  }
});
for (const sig of ["SIGINT", "SIGTERM"]) {
  process.on(sig, () => process.exit(130));
}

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
    await sleep(100);
  }
}

// ---------------------------------------------------------------------------
// The display, the bus and the app

function start(cmd, argv, env, stdio) {
  const p = spawn(cmd, argv, {env, stdio, cwd: root});
  started.push(p);
  return p;
}

async function startDisplay() {
  for (let n = 100 + (process.pid % 300); ; n++) {
    if (existsSync(`/tmp/.X11-unix/X${n}`) || existsSync(`/tmp/.X${n}-lock`)) {
      continue;
    }
    const argv = [`:${n}`, "-displayfd", "3", "-screen", "0", "1600x1000x24", "-dpi", "96", "-nolisten", "tcp", "-noreset"];
    const p = start("Xvfb", argv, {PATH: process.env.PATH}, ["ignore", "ignore", "ignore", "pipe"]);
    // It ends if another one took the number meanwhile.
    if (await new Promise((ok, fail) => p.once("error", fail).once("exit", () => ok(false)).stdio[3].once("data", () => ok(true)))) {
      return `:${n}`;
    }
  }
}

function startBus() {
  const conf = join(root, "bus.conf");
  writeFileSync(conf, `<!DOCTYPE busconfig PUBLIC "-//freedesktop//DTD D-Bus Bus Configuration 1.0//EN" "http://www.freedesktop.org/standards/dbus/1.0/busconfig.dtd">
<busconfig><type>session</type><listen>${bus}</listen><auth>EXTERNAL</auth>
<policy context="default"><allow send_destination="*" eavesdrop="true"/><allow eavesdrop="true"/><allow own="*"/></policy></busconfig>`);
  const p = start("dbus-daemon", [`--config-file=${conf}`, "--nofork", "--print-address=1"], {PATH: process.env.PATH}, ["ignore", "pipe", "ignore"]);
  return new Promise((ok) => p.stdout.once("data", ok));
}

const freePort = () =>
  new Promise((ok) => {
    const s = net.createServer();
    s.listen(0, "127.0.0.1", () => {
      const {port} = s.address();
      s.close(() => ok(port));
    });
  });

let serial = 0;

/** What a user does in a window of klados. */
const inWindow = (x, window, page) => ({
  window,
  page,
  key: (...keys) => x("key", "--delay", 40, ...keys),
  type: (text) => x("type", "--delay", 20, text),
  /** Without a window manager this is what brings a window to the front. */
  front: () => x("windowraise", window, "windowfocus", window),
  /** Clicks the first visible match of a selector, with this text if one is given, once it stays where it is. */
  async click(selector, text) {
    const place = () =>
      page.eval(
        (selector, text) => {
          const e = [...document.querySelectorAll(selector)].find((e) => e.offsetWidth && (text === null || e.textContent.trim() === text));
          e?.scrollIntoView({block: "nearest"});
          const r = e?.getBoundingClientRect();
          return r && [r.x + r.width / 2, r.y + r.height / 2].map(Math.round);
        },
        selector,
        text ?? null,
      );
    await until(`${selector} ${text ?? ""}`, async () => {
      const at = await place();
      if (at) {
        // A tooltip is a window of its own, which would take the click: moving ends it.
        x("mousemove", "--window", window, ...at);
        await sleep(200);
      }
      return at && String(await place()) === String(at);
    });
    x("click", 1);
  },
});

/** Starts klados in a sandbox of its own, or in that of one that ended, and opens the cluster of --fake-cluster in it. */
async function startApp(display, {spec, kubeconfig, home = join(root, `home-${++serial}`)}) {
  const folder = (d) => {
    mkdirSync(join(home, d), {recursive: true, mode: 0o700});
    return join(home, d);
  };
  const inspector = await freePort();
  const env = {
    PATH: "/usr/bin:/bin",
    HOME: folder("."),
    TMPDIR: folder("tmp"),
    XDG_RUNTIME_DIR: folder("run"),
    XDG_CONFIG_HOME: folder("config"),
    XDG_STATE_HOME: folder("state"),
    XDG_DATA_HOME: folder("data"),
    XDG_CACHE_HOME: folder("cache"),
    XDG_DATA_DIRS: process.env.XDG_DATA_DIRS ?? "",
    LANG: "en_US.UTF-8",
    DISPLAY: display,
    GDK_BACKEND: "x11",
    GSETTINGS_BACKEND: "memory",
    NO_AT_BRIDGE: "1",
    DBUS_SESSION_BUS_ADDRESS: bus,
    DBUS_SYSTEM_BUS_ADDRESS: bus,
    WEBKIT_INSPECTOR_HTTP_SERVER: `127.0.0.1:${inspector}`,
  };
  const state = folder("fake");
  mkdirSync(join(state, "config/klados"), {recursive: true});
  const config = join(state, "config/klados/config.json");
  if (!existsSync(config)) {
    writeFileSync(config, JSON.stringify({theme: "light", kubeconfigPaths: kubeconfig ? [kubeconfig] : []}));
  }
  const proc = start(args.bin, ["--fake-cluster", spec, "--fake-cluster-state", state], env, ["ignore", "pipe", "pipe"]);
  let log = "";
  for (const s of [proc.stdout, proc.stderr]) {
    s.on("data", (d) => {
      log += d.toString().replace(/\x1b\[[0-9;]*m/g, "");
    });
  }
  const ended = new Promise((ok) => proc.once("exit", (code) => ok({code})));
  const api = await until("the server of klados", () => /server started addr=/.test(log) && /FAKE CLUSTER.* api=(\S+)/.exec(log)?.[1], 60_000);
  const x = (...argv) => execFileSync("xdotool", argv.map(String), {env: {PATH: process.env.PATH, DISPLAY: display}, encoding: "utf8"});
  const app = {proc, ended, api, x, home, display, session: join(state, "state/klados/session.json"), log: () => log, processes: () => processesOf(proc.pid)};
  const alone = () => {
    for (const {pid, name} of app.processes()) {
      const has = Object.fromEntries(readFileSync(`/proc/${pid}/environ`, "utf8").split("\0").map((e) => [e.split("=")[0], e.slice(e.indexOf("=") + 1)]));
      const ok = !has.WAYLAND_DISPLAY && has.DISPLAY === display && has.DBUS_SESSION_BUS_ADDRESS === bus && ["HOME", "XDG_CONFIG_HOME", "XDG_STATE_HOME", "XDG_DATA_HOME", "XDG_RUNTIME_DIR"].every((k) => has[k]?.startsWith(home));
      if (!ok) {
        console.error(`${name} (${pid}) is not in its sandbox`);
        process.exit(1);
      }
    }
  };
  alone();
  const address = /server started addr=(\S+)/.exec(log)[1];
  const page = await openPage(inspector, address);
  alone();
  const windowNamed = (name) => until(`the window ${name}`, () => x("search", "--all", "--onlyvisible", "--pid", proc.pid, "--name", `^${name}`).trim().split("\n")[0]);
  const window = await windowNamed("Klados");
  x("windowfocus", window);
  const ctx = await until("the cluster in the list", () => page.eval(() => [...document.querySelectorAll("[data-context-id]")].find((e) => e.textContent.includes("FAKE-"))?.dataset.contextId));
  return Object.assign(app, inWindow(x, window, page), {
    ctx,
    /** The window that a tab of the bottom panel moved to, by the start of its title. */
    panel: async (title) => inWindow(x, await windowNamed(title), await openPage(inspector, address, page.path)),
    async open(id) {
      await until(`the overview of ${id}`, async () => {
        // The list may still be moving, and take no click.
        await this.click(`[data-context-id="${id}"]`);
        await sleep(500);
        return page.eval((h) => location.hash === h, `#/c/${id}`);
      });
    },
    async go(path) {
      await page.eval((h) => void (location.hash = h), path);
      await sleep(600);
    },
  });
}

function processesOf(pid) {
  const all = readdirSync("/proc").flatMap((p) => {
    try {
      const s = readFileSync(`/proc/${p}/stat`, "utf8");
      const [status, parent] = s.slice(s.lastIndexOf(")") + 2).split(" ");
      return status === "Z" ? [] : [{pid: Number(p), parent: Number(parent), name: s.slice(s.indexOf("(") + 1, s.lastIndexOf(")"))}];
    } catch {
      return [];
    }
  });
  const of = (p) => all.filter((x) => x.parent === p).flatMap((x) => [x, ...of(x.pid)]);
  return [...all.filter((x) => x.pid === pid), ...of(pid)];
}

/** Runs a program of Xlib's calls (x) on the display (d) and the window (w) of app: there is no window manager here. */
function onDisplay(app, code) {
  const lib = /libX11\S* => (\S+)/.exec(execFileSync("ldd", [args.bin], {encoding: "utf8"}))[1];
  const all = `
import ctypes as c, sys
x = c.CDLL(sys.argv[1]); x.XOpenDisplay.restype = c.c_void_p; x.XInternAtom.restype = c.c_ulong
d = c.c_void_p(x.XOpenDisplay(None)); w = c.c_ulong(int(sys.argv[2]))
${code}
x.XCloseDisplay(d)`;
  return execFileSync("python3", ["-c", all, lib, app.window], {env: {PATH: process.env.PATH, DISPLAY: app.display}, encoding: "utf8"}).trim();
}

/** How large a window manager lets a window be. */
const limitOf = (app) =>
  onDisplay(
    app,
    `
hints = (c.c_int * 64)()
x.XGetWMNormalHints(d, w, hints, c.byref(c.c_long()))
print(*hints[8:10])`,
  );

/** Asks a window to close as a window manager does, which xdotool cannot. */
function closeWindow(app) {
  onDisplay(
    app,
    `
class Message(c.Structure): _fields_ = [("type", c.c_int), ("serial", c.c_ulong), ("sent", c.c_int), ("display", c.c_void_p), ("window", c.c_ulong), ("kind", c.c_ulong), ("format", c.c_int), ("data", c.c_long * 5), ("pad", c.c_long * 12)]
e = Message(type=33, window=w, kind=x.XInternAtom(d, b"WM_PROTOCOLS", 0), format=32)
e.data[0] = x.XInternAtom(d, b"WM_DELETE_WINDOW", 0)
x.XSendEvent(d, w, 0, c.c_long(0), c.byref(e))`,
  );
}

/** Where a window is, and how large. */
const placeOf = (app) => ["X", "Y", "WIDTH", "HEIGHT"].map((k) => Number(new RegExp(`^${k}=(-?\\d+)$`, "m").exec(app.x("getwindowgeometry", "--shell", app.window))[1])).join(" ");

/** Has a window look maximised, as a window manager does it. */
function maximise(app) {
  app.x("windowmove", app.window, 0, 0, "windowsize", app.window, 1600, 1000);
  onDisplay(
    app,
    `
a = (c.c_ulong * 2)(*[x.XInternAtom(d, b"_NET_WM_STATE_MAXIMIZED_" + s, 0) for s in (b"HORZ", b"VERT")])
x.XChangeProperty(d, w, c.c_ulong(x.XInternAtom(d, b"_NET_WM_STATE", 0)), c.c_ulong(4), 32, 0, a, 2)`,
  );
}

// ---------------------------------------------------------------------------
// The page, over the protocol of WebKit's inspector

async function openPage(port, address, not) {
  const path = await until(
    "the page in the inspector",
    async () => {
      const targets = await (await fetch(`http://127.0.0.1:${port}/`)).text();
      // Before it is at its address, its target may be replaced.
      return targets.includes(address) && targets.match(/\/socket\/\d+\/\d+\/WebPage/g)?.find((p) => p !== not);
    },
    60_000,
  );
  const ws = new WebSocket(`ws://127.0.0.1:${port}${path}`);
  const calls = new Map();
  const said = [];
  let target;
  let next = 0;
  let onMemory;
  ws.onmessage = ({data}) => {
    const m = JSON.parse(data);
    if (m.method === "Target.targetCreated" && m.params.targetInfo.type === "page") {
      target = m.params.targetInfo.targetId;
    } else if (m.method === "Target.dispatchMessageFromTarget") {
      const {id, error, result, method, params} = JSON.parse(m.params.message);
      if (id) {
        const {ok, fail} = calls.get(id);
        calls.delete(id);
        error ? fail(new Error(error.message)) : ok(result);
      } else if (method === "Console.messageAdded" && params.message.level === "error") {
        said.push(`${params.message.text} ${params.message.url ?? ""}`.trim());
      } else if (method === "Memory.trackingUpdate") {
        onMemory?.(params.event.categories);
      }
    }
  };
  await until("the target of the page", () => target);
  const send = (method, params = {}) =>
    new Promise((ok, fail) => {
      const id = ++next;
      calls.set(id, {ok, fail});
      setTimeout(fail, 30_000, new Error(`the page does not answer ${method}`)).unref();
      ws.send(JSON.stringify({id: -id, method: "Target.sendMessageToTarget", params: {targetId: target, message: JSON.stringify({id, method, params})}}));
    });
  await send("Runtime.enable");
  await send("Console.enable");
  await send("Memory.enable");
  return {
    path,
    /** What the page said in its console as an error. */
    said,
    /** Reads the page of the process that took the place of a dead one: the inspector does not go on by itself. */
    async again() {
      ws.close();
      await sleep(500);
      Object.assign(this, await openPage(port, address));
    },
    /** What fn returns in the page, a promise too. */
    async eval(fn, ...argv) {
      const {result} = await send("Runtime.evaluate", {expression: `(async () => JSON.stringify(await (${fn})(...${JSON.stringify(argv)})) ?? "null")()`, objectGroup: "e2e"});
      const got = await send("Runtime.awaitPromise", {promiseObjectId: result.objectId, returnByValue: true});
      await send("Runtime.releaseObjectGroup", {objectGroup: "e2e"});
      assert(!got.wasThrown, got.result.description);
      return JSON.parse(got.result.value);
    },
    /** The heap of the page after a collection, in MB. */
    async heap() {
      await send("Heap.gc");
      await sleep(500);
      await send("Heap.gc");
      const categories = new Promise((ok) => {
        onMemory = ok;
      });
      await send("Memory.startTracking");
      const size = (await categories).find((c) => c.type === "javascript").size;
      await send("Memory.stopTracking");
      return size / 2 ** 20;
    },
  };
}

const lines = (app) => app.page.eval(() => [...document.querySelectorAll(".cm-line")].map((l) => l.textContent));
const focused = (app) => app.page.eval(() => document.activeElement.value ?? document.activeElement.textContent.trim());
const openYaml = async (app) => {
  await app.go(`/c/${app.ctx}/${MAP}`);
  await app.click("main button", "YAML");
  await until("the YAML", async () => (await lines(app))[0] === "apiVersion: v1");
};
const startEdit = async (w) => {
  await w.click("button", "Edit");
  await until("the editor", () => w.page.eval(() => document.querySelector(".cm-content")?.isContentEditable));
  await w.click(".cm-line");
  w.key("ctrl+Home");
};
const edit = async (app) => {
  await openYaml(app);
  await startEdit(app);
};
const mine = async (w) => (await lines(w))[0].startsWith("# mine");
/** Has klados end by a click, and nothing of it stay. */
const ends = async (app, how) => {
  const {pid} = app.proc;
  const all = app.processes().map((p) => p.pid);
  how();
  const end = await Promise.race([app.ended, sleep(20_000)]);
  assert(end?.code === 0, `klados (${pid}) ended with ${JSON.stringify(end)}`);
  // A page that is in a loop then ends after 10 s of the processor, by a limit of WebKit's own: minutes on a busy machine.
  await until("the end of its processes", () => all.every((p) => processesOf(p).length === 0), 300_000);
};

// ---------------------------------------------------------------------------
// The checks

async function checks(display) {
  let failed = 0;
  const app = await startApp(display, {spec: "pods=500,churn=0"});
  const {page, ctx} = app;
  const check = async (name, fn) => {
    try {
      await fn();
      console.log(`PASS ${name}`);
    } catch (e) {
      failed++;
      console.log(`FAIL ${name}\n     ${String(e.message).slice(0, 500)}`);
    }
  };
  await app.open(ctx);

  await check("every page opens without an error", async () => {
    for (const path of ["/clusters", "/plugins", "/settings", ...["", `/${PODS}`, `/${PODS}/ns-000/pod-0000000`, `/${MAP}`, "/core.v1.nodes", "/events", "/port-forwards"].map((p) => `/c/${ctx}${p}`)]) {
      await app.go(path);
      await until(`something on ${path}`, () => page.eval(() => document.querySelector("main").innerText.trim().length > 20));
    }
    // WebKit says the first of what the other engines keep to themselves. The others may
    // overtake the Connect: the page tries again, or an event has the answer (overtakenConnectCheck).
    const errors = page.said.filter((t) => !t.startsWith("ResizeObserver loop") && !/(ClusterService\/Activate|ResourceService\/ListAPIResources)$/.test(t));
    assert(errors.length === 0, errors.join("\n"));
  });

  await check("the address of the window, which WebKit shows above a question, has no token", async () => {
    const address = await page.eval(() => location.search);
    assert(address === "", "there is something in the address");
  });

  await check("Ctrl+Shift+Z brings back in a text field what Ctrl+Z took", async () => {
    await app.go(`/c/${ctx}/${PODS}`);
    app.key("slash");
    app.type("pod-00");
    await until("the text", async () => (await focused(app)) === "pod-00");
    app.key("ctrl+z");
    await until("it is gone", async () => (await focused(app)) !== "pod-00");
    app.key("ctrl+shift+z");
    await until("it is back", async () => (await focused(app)) === "pod-00");
  });

  await check("a YAML that is only shown takes no key", async () => {
    await openYaml(app);
    await app.click(".cm-line");
    app.key("ctrl+Home", "Return");
    await sleep(300);
    assert((await lines(app))[0] === "apiVersion: v1", (await lines(app)).slice(0, 2).join("\n"));
  });

  await check("Shift+Tab takes the indentation back in the editor", async () => {
    await edit(app);
    app.key("Tab");
    await until("the indentation", async () => (await lines(app))[0] === "  apiVersion: v1");
    app.key("shift+Tab");
    await until("none", async () => (await lines(app))[0] === "apiVersion: v1");
    await app.click("main button", "Cancel");
  });

  await check("Paste from Clipboard has what another program copied", async () => {
    // What the page itself copied it may read without being allowed to.
    const other = await startApp(display, {spec: "pods=500,churn=0"});
    await other.open(other.ctx);
    await openYaml(other);
    await other.click("main button", "Copy");
    await until("that it was copied", () => other.page.eval(() => document.body.innerText.includes("opied")));
    app.front();
    await app.go(`/c/${ctx}/${PODS}`);
    await app.click("main button", "Create");
    await app.click("[role=dialog] button", "Paste from Clipboard");
    await until("the copied text", async () => (await lines(app))[1] === "data:");
    app.key("Escape", "Return"); // discards it
    await until("no dialog", () => page.eval(() => !document.querySelector("[role=dialog]")));
    other.proc.kill();
    await other.ended;
  });

  await check("a page whose process died is loaded again, where it was", async () => {
    await app.go(`/c/${ctx}/${PODS}`);
    const web = () => app.processes().find((p) => p.name.startsWith("WebKitWebProc"))?.pid;
    const before = web();
    process.kill(before, "SIGKILL");
    await until("another process", () => web() && web() !== before);
    await page.again();
    await until("the list", () => page.eval((h) => location.hash === h && !!document.querySelector("[role=grid] [data-row-index]"), `#/c/${ctx}/${PODS}`), 30_000);
  });

  await check("closing asks when something is unsaved, and leaves nothing behind", async () => {
    app.x("windowmove", app.window, 321, 77, "windowsize", app.window, 900, 650);
    await edit(app);
    app.type("# mine ");
    await until("the text", () => mine(app));
    // Not at once either, when the page is at work.
    await page.eval(() => void setTimeout(() => {
      for (const end = performance.now() + 1500; performance.now() < end; );
    }, 300));
    await sleep(500);
    closeWindow(app);
    await sleep(2000);
    app.key("Escape");
    await until("the text is still there", () => mine(app));
    // Nor while a question of the page waits for its answer.
    await page.eval(() => void setTimeout(() => {
      location.hash = "/settings";
    }, 100));
    await sleep(500);
    closeWindow(app);
    await sleep(500);
    app.key("Escape");
    await sleep(500);
    app.key("Escape");
    await until("the text is still there after two questions", () => mine(app));
    closeWindow(app);
    await sleep(1500);
    assert(app.processes().length > 0, "it closed without a question");
    await ends(app, () => app.key("Return"));
  });

  const {home} = app;
  const again = await startApp(display, {spec: "pods=500,churn=0", home});
  await check("the window opens where it was", () => until("321 77 900 650", () => placeOf(again) === "321 77 900 650" || Promise.reject(new Error(placeOf(again))), 3000));

  await check("the window can fill a screen that is larger than the first", () => until("no limit", () => limitOf(again) === "16384 16384" || Promise.reject(new Error(limitOf(again))), 3000));

  await check("closing the main window ends klados with its other windows, and asks for what is unsaved in them", async () => {
    await again.open(ctx);
    await openYaml(again);
    await again.click("[aria-label='Open in bottom panel']");
    await again.click("[aria-label='Pop out to window']");
    const panel = await again.panel("YAML: ");
    panel.front();
    await startEdit(panel);
    panel.type("# mine ");
    await until("the text", () => mine(panel));
    again.front();
    closeWindow(again);
    await sleep(1000);
    again.key("Escape");
    await sleep(500);
    assert(await mine(panel), "the text is gone");
    assert(placeOf(again) === "321 77 900 650", "the main window is gone");
    closeWindow(again);
    await sleep(1000);
    assert(again.processes().length > 0, "it closed without a question");
    await ends(again, () => again.key("Return"));
  });

  const session = (change) => {
    const s = JSON.parse(readFileSync(app.session, "utf8"));
    if (change) {
      Object.assign(s.window, change);
      writeFileSync(app.session, JSON.stringify(s));
    }
    return s.window;
  };
  session({x: 4000, y: 3000, width: 900, height: 650});
  const third = await startApp(display, {spec: "pods=500,churn=0", home});
  await check("a place that is on no screen is left alone, and that of a maximised window is not kept", async () => {
    assert(placeOf(third) === "350 175 900 650", placeOf(third));
    maximise(third);
    await sleep(300);
    await ends(third, () => closeWindow(third));
    const {x, y, width, height, maximised} = session();
    assert(JSON.stringify([x, y, width, height, maximised]) === "[350,175,900,650,true]", JSON.stringify(session()));
  });

  const fourth = await startApp(display, {spec: "pods=500,churn=0", home});
  await check("a page that asks without end does not keep its window open", async () => {
    await fourth.page.eval(() => void setTimeout(() => {
      for (;;) {
        alert("again");
      }
    }, 100));
    await sleep(500);
    const answers = setInterval(() => {
      try {
        fourth.key("Return");
      } catch {
        // The window is gone.
      }
    }, 500);
    await ends(fourth, () => closeWindow(fourth)).finally(() => clearInterval(answers));
  });

  await quitChecks(display, check);

  console.log(failed ? `${failed} failed` : "all passed");
  process.exitCode = failed ? 1 : 0;
}

/** Quitting while Helm is at work: a rollback waits for a hook that the fake cluster never runs. */
async function quitChecks(display, check) {
  const HOOK = "apiVersion: v1\nkind: Pod\nmetadata:\n  name: shop-check\n  annotations:\n    helm.sh/hook: pre-rollback\nspec:\n  containers:\n    - {name: check, image: busybox}\n";
  const atWork = async () => {
    const app = await startApp(display, {spec: "pods=2,nodes=1,configmaps=1,secrets=1,namespaces=1,churn=0,bare_kinds=1"});
    const at = `${app.api}/api/v1/namespaces/ns-000`;
    for (const [version, status] of [[1, "superseded"], [2, "deployed"]]) {
      const release = {
        name: "shop", namespace: "ns-000", version, config: {}, info: {status, first_deployed: "2026-01-02T03:04:05Z", last_deployed: "2026-01-02T03:04:05Z", description: "Install complete"},
        manifest: `---\n# Source: shop/templates/shop.yaml\napiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: shop\ndata:\n  tier: "${version}"\n`,
        chart: {metadata: {name: "shop", version: "1.0.0", apiVersion: "v2"}, values: {}},
        hooks: [{name: "shop-check", kind: "Pod", path: "shop/templates/check.yaml", events: ["pre-rollback"], last_run: {phase: ""}, manifest: HOOK}],
      };
      const res = await fetch(`${at}/secrets`, {
        method: "POST",
        headers: {"Content-Type": "application/json"},
        body: JSON.stringify({
          apiVersion: "v1", kind: "Secret", type: "helm.sh/release.v1", data: {release: Buffer.from(gzipSync(JSON.stringify(release)).toString("base64")).toString("base64")},
          metadata: {name: `sh.helm.release.v1.shop.v${version}`, namespace: "ns-000", labels: {owner: "helm", name: "shop", status, version: String(version)}},
        }),
      });
      assert(res.ok, `the release: ${res.status}`);
    }
    await app.open(app.ctx);
    await app.go(`/c/${app.ctx}/helm.v1.releases/ns-000/shop`);
    await app.click("main button", "History");
    await app.click("main button", "Roll back to 1…");
    await app.click("[role=dialog] button:not([disabled])", "Roll back to revision 1");
    await until("the hook", async () => (await fetch(`${at}/pods/shop-check`)).ok);
    return app;
  };
  /** The question, which is a window of the system. */
  const question = (app) => {
    try {
      return app.x("search", "--all", "--onlyvisible", "--pid", app.proc.pid, "--name", "^Quit now").trim();
    } catch {
      return ""; // there is none
    }
  };
  const asked = async (app, timeout) => {
    const window = await until("the question", () => question(app), timeout);
    app.x("windowfocus", window);
    await sleep(300);
  };
  const stays = async (app) => {
    app.key("Escape");
    await until("no question", () => !question(app));
    app.x("windowfocus", app.window);
    assert(app.processes().length > 0 && placeOf(app), "the window is gone");
  };
  const waits = (app) => app.log().includes("waiting for Helm to finish");

  const app = await atWork();
  await check("closing asks once while Helm is at work, also with something unsaved, and gives Helm its time then", async () => {
    closeWindow(app);
    await asked(app);
    await stays(app);
    await edit(app);
    app.type("# mine ");
    await until("the text", () => mine(app));
    closeWindow(app);
    await asked(app);
    closeWindow(app);
    await sleep(500);
    assert(question(app).split("\n").length === 1, "it asks twice");
    await stays(app);
    assert(await mine(app), "the text is gone");
    closeWindow(app);
    await asked(app);
    await ends(app, () => app.key("alt+q"));
    assert(waits(app), app.log().slice(-500));
  });

  const popped = await atWork();
  await check("a window of a tab closes without that question, and a signal ends klados while it is asked", async () => {
    await openYaml(popped);
    await popped.click("[aria-label='Open in bottom panel']");
    await popped.click("[aria-label='Pop out to window']");
    const panel = await popped.panel("YAML: ");
    closeWindow({...popped, window: panel.window});
    await until("the end of the window", () => {
      try {
        return !popped.x("search", "--all", "--onlyvisible", "--pid", popped.proc.pid, "--name", "^YAML: ").trim();
      } catch {
        return true;
      }
    });
    assert(!question(popped), "it asks about Helm");
    closeWindow(popped);
    await asked(popped);
    await ends(popped, () => popped.proc.kill("SIGTERM"));
    assert(waits(popped), popped.log().slice(-500));
  });

  const hung = await atWork();
  await check("closing asks while Helm is at work when the page hangs, too", async () => {
    await hung.page.eval(() => void setTimeout(() => {
      for (;;) {}
    }, 100));
    await sleep(500);
    closeWindow(hung);
    await asked(hung, 15_000);
    await stays(hung);
    closeWindow(hung);
    await asked(hung, 15_000);
    await ends(hung, () => hung.key("alt+q"));
  });
}

// ---------------------------------------------------------------------------
// The long run

async function longRun(display, rounds) {
  // A second cluster, over a proxy that can be cut.
  let api;
  let down = false;
  const open = new Set();
  const proxy = net.createServer((client) => {
    const server = net.connect(Number(api.port), "127.0.0.1");
    const end = () => {
      client.destroy();
      server.destroy();
      open.delete(end);
    };
    open.add(end);
    for (const s of [client, server]) {
      s.on("error", end).on("close", end);
    }
    client.pipe(server).pipe(client);
    if (down) {
      end();
    }
  });
  await new Promise((r) => proxy.listen(0, "127.0.0.1", r));
  const kubeconfig = join(root, "flaky.yaml");
  writeFileSync(kubeconfig, `apiVersion: v1\nkind: Config\nusers: [{name: u, user: {}}]\nclusters: [{name: flaky, cluster: {server: "http://127.0.0.1:${proxy.address().port}"}}]\ncontexts: [{name: flaky, context: {cluster: flaky, user: u}}]\n`);
  const app = await startApp(display, {spec: "pods=5000,churn=50,events=2000", kubeconfig});
  api = new URL(app.api);
  const {page, ctx} = app;
  const flaky = await page.eval(() => [...document.querySelectorAll("[data-context-id]")].find((e) => e.textContent.includes("flaky")).dataset.contextId);
  const list = async (path) => {
    await app.go(path);
    await until(`the rows of ${path}`, () => page.eval(() => !!document.querySelector("[role=grid] [data-row-index]") && !document.querySelector("[role=grid] [data-skeleton]")), 60_000);
    for (const f of [0.5, 1, 0]) {
      await page.eval((f) => void (document.querySelector("[role=grid]").scrollTop = f * document.querySelector("[role=grid]").scrollHeight), f);
      await sleep(250);
    }
  };
  const tab = async (name) => {
    await page.eval((name) => [...document.querySelectorAll("main button")].find((b) => b.textContent.trim() === name)?.click(), name);
    await sleep(500);
  };
  const problem = () => page.eval(() => !!document.querySelector("[data-connection-problem]"));
  for (const id of [ctx, flaky]) {
    await app.go("/clusters");
    await app.open(id);
  }
  const mb = (pid) => {
    const text = readFileSync(`/proc/${pid}/smaps_rollup`, "utf8");
    return ["Anonymous", "Swap"].reduce((sum, k) => sum + Number(new RegExp(`^${k}:\\s+(\\d+)`, "m").exec(text)[1]) / 1024, 0);
  };
  console.log("round  heap of the page  its process  klados");
  for (let i = 0; i <= rounds; i++) {
    if (i > 0) {
      for (const kind of [PODS, "apps.v1.deployments", "core.v1.nodes", "events"]) {
        await list(`/c/${ctx}/${kind}`);
      }
      for (const path of [`${PODS}/ns-000/pod-0000000`, "apps.v1.deployments/ns-000/app-0000000", "core.v1.nodes/_/node-0000000", MAP]) {
        await app.go(`/c/${ctx}/${path}`);
        for (const name of ["Events", "Metrics", "YAML", "Logs", "Terminal", "Connect", "Overview"]) {
          await tab(name);
        }
      }
      for (const path of [`/c/${ctx}`, "/settings", "/plugins", `/c/${flaky}`]) {
        await app.go(path);
      }
      await list(`/c/${flaky}/${PODS}`);
      down = true;
      for (const end of open) {
        end();
      }
      await until("the problem of the cluster", problem, 60_000);
      down = false;
      await until("the cluster is back", async () => !(await problem()), 90_000);
    }
    await app.go("/clusters");
    const heap = await page.heap();
    const web = app.processes().find((p) => p.name.startsWith("WebKitWebProc")).pid;
    console.log([String(i).padStart(5), heap.toFixed(0).padStart(16), mb(web).toFixed(0).padStart(12), mb(app.proc.pid).toFixed(0).padStart(7)].join(" "));
  }
}

const display = await startDisplay();
await startBus();
await (args.rounds ? longRun(display, Number(args.rounds)) : checks(display));
process.exit();
