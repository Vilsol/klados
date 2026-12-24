// Draws the conformance models in headless Chromium, checks what jsdom cannot
// (contrast, overflow, target size, focus, the keyboard) and takes
// screenshots. Run through `mise run ui:gallery`.
//
// Usage: node shoot.mjs <dist> <out dir>
import {mkdirSync, readFileSync} from "node:fs";
import {createServer} from "node:http";
import {createRequire} from "node:module";
import {extname, join, normalize} from "node:path";

const {chromium} = createRequire(import.meta.url)("playwright-core");
const [dist, out] = process.argv.slice(2);
mkdirSync(out, {recursive: true});

const TYPES = {".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".woff2": "font/woff2"};
const server = createServer((req, res) => {
  const file = normalize(new URL(req.url, "http://x").pathname).replace(/^(\.\.[/\\])+/, "");
  try {
    const body = readFileSync(join(dist, file === "/" ? "index.html" : file));
    res.writeHead(200, {"content-type": TYPES[extname(file)] ?? "text/html"}).end(body);
  } catch {
    res.writeHead(404).end();
  }
});
await new Promise((ok) => server.listen(0, "127.0.0.1", ok));
const base = `http://127.0.0.1:${server.address().port}/`;

/** In the page: texts below 4.5:1, content wider than the panel, targets under 24 px. */
function inspect() {
  const canvas = document.createElement("canvas").getContext("2d", {willReadFrequently: true});
  const rgba = (css) => {
    canvas.clearRect(0, 0, 1, 1);
    canvas.fillStyle = css;
    canvas.fillRect(0, 0, 1, 1);
    const [r, g, b, a] = canvas.getImageData(0, 0, 1, 1).data;
    return [r, g, b, a / 255];
  };
  const over = (f, b) => [0, 1, 2].map((i) => f[i] * f[3] + b[i] * (1 - f[3])).concat(1);
  const lum = (c) => {
    const [r, g, b] = c.slice(0, 3).map((v) => (v / 255 <= 0.03928 ? v / 255 / 12.92 : ((v / 255 + 0.055) / 1.055) ** 2.4));
    return 0.2126 * r + 0.7152 * g + 0.0722 * b;
  };
  const found = [];
  for (const panel of document.querySelectorAll("[data-plugin-ui], [role=alertdialog], [role=menu]")) {
    const name = panel.closest("[data-case]")?.dataset.case ?? panel.role;
    const box = panel.getBoundingClientRect();
    const walker = document.createTreeWalker(panel, NodeFilter.SHOW_TEXT);
    for (let n = walker.nextNode(); n; n = walker.nextNode()) {
      const el = n.parentElement;
      if (!n.textContent.trim() || !el.checkVisibility({opacityProperty: true, visibilityProperty: true}) || el.closest(".sr-only")) {
        continue;
      }
      const layers = [];
      for (let e = el; e; e = e.parentElement) {
        layers.push(rgba(getComputedStyle(e).backgroundColor));
      }
      const bg = layers.reduceRight((b, f) => over(f, b), [255, 255, 255, 1]);
      const [hi, lo] = [lum(over(rgba(getComputedStyle(el).color), bg)), lum(bg)].sort((a, b) => b - a);
      const ratio = (hi + 0.05) / (lo + 0.05);
      if (ratio < 4.5) {
        found.push(`${name}: contrast ${ratio.toFixed(2)} of "${n.textContent.trim().slice(0, 40)}"`);
      }
    }
    for (const img of panel.querySelectorAll('img[src^="data:"]')) {
      if (img.naturalWidth === 0) {
        found.push(`${name}: the picture "${img.alt}" is not drawn`);
      }
    }
    for (const el of panel.querySelectorAll("*")) {
      const r = el.getBoundingClientRect();
      let scrolls = false;
      for (let e = el.parentElement; e && e !== panel; e = e.parentElement) {
        scrolls ||= getComputedStyle(e).overflowX !== "visible";
      }
      if (!scrolls && r.width > 0 && !el.closest(".sr-only") && (r.right > box.right + 1 || r.left < box.left - 1)) {
        found.push(`${name}: <${el.tagName.toLowerCase()}> "${el.textContent.trim().slice(0, 30)}" leaves the panel by ${Math.round(Math.max(r.right - box.right, box.left - r.left))} px`);
      }
      // A region of a picture is as large as the picture draws it.
      if (el.tagName === "BUTTON" && !["link"].includes(el.getAttribute("role")) && !("region" in el.dataset) && (r.width < 24 || r.height < 24)) {
        found.push(`${name}: button "${el.textContent.trim() || el.ariaLabel}" is ${Math.round(r.width)} by ${Math.round(r.height)} px`);
      }
    }
  }
  return found;
}

const problems = [];
const browser = await chromium.launch({headless: true, executablePath: process.env.KLADOS_E2E_CHROMIUM || undefined});
try {
  const page = await browser.newPage();
  page.on("pageerror", (e) => problems.push(`page error: ${e.stack}`));
  // The gallery has no server: the app's logger cannot reach one.
  page.on("console", (m) => m.type() === "error" && !m.text().startsWith("Failed to load resource") && problems.push(`console: ${m.text()}`));

  const open = async (query, width) => {
    await page.setViewportSize({width, height: 900});
    await page.goto(`${base}?${new URLSearchParams(query)}`, {waitUntil: "networkidle"});
    await page.waitForSelector("[data-gallery]");
    await page.waitForFunction(() => !document.querySelector("[data-skeleton]"));
  };

  for (const theme of ["dark", "light"]) {
    for (const [width, dir] of [
      [1280, "ltr"],
      [280, "ltr"],
      [1600, "rtl"],
    ]) {
      const at = `${theme}-${width}-${dir}`;
      await open({theme, dir}, width);
      problems.push(...(await page.evaluate(inspect)).map((p) => `${at}: ${p}`));
      if (process.env.ALL_SHOTS || width === 1280) {
        const names = (await page.getAttribute("[data-gallery]", "data-gallery")).split(" ");
        for (const name of names.filter((n) => n.startsWith("render/") || n.includes("-ui/") || /^models\/spec\/4\.(4\.9|7\.5)/.test(n))) {
          await page.locator(`[data-case="${name}"]`).screenshot({path: join(out, `${name.replaceAll("/", ".")}-${at}.png`)});
        }
      }
    }
  }

  // Left-to-right text on a right-to-left page stands on the right.
  await open({theme: "dark", dir: "rtl", case: "render/sections"}, 1280);
  const align = await page.evaluate(() => getComputedStyle(document.querySelector('[data-plugin-ui] > p[dir="auto"]')).textAlign);
  if (align !== "right") {
    problems.push(`rtl: a text is aligned ${align}`);
  }

  // Menus and questions stand outside their panel.
  for (const theme of ["dark", "light"]) {
    for (const width of [1280, 280]) {
      const at = `${theme}-${width}-ltr`;
      await open({theme, case: "render/actions"}, width);
      await page.getByRole("button", {name: "More actions"}).first().click();
      await page.waitForSelector("[role=menu]");
      problems.push(...(await page.evaluate(inspect)).map((p) => `${at}: ${p}`));
      await page.screenshot({path: join(out, `menu-${at}.png`)});
      await page.keyboard.press("Escape");
      await page.getByRole("button", {name: "Delete release"}).click();
      await page.waitForSelector("[role=alertdialog]");
      problems.push(...(await page.evaluate(inspect)).map((p) => `${at}: ${p}`));
      await page.screenshot({path: join(out, `question-${at}.png`)});
      await page.keyboard.press("Escape");
      await page.waitForSelector("[role=alertdialog]", {state: "detached"});
      const focused = await page.evaluate(() => document.activeElement?.textContent?.trim());
      if (focused !== "Delete release") {
        problems.push(`${at}: after a question the focus is on "${focused}"`);
      }
    }
  }

  // Every stop of the collections and the actions has a ring.
  for (const name of ["render/table", "render/view-table", "render/actions", "render/list", "render/timeline", "render/conditions"]) {
    await open({theme: "dark", case: name}, 1280);
    for (let i = 0; i < 60; i++) {
      await page.keyboard.press("Tab");
      const at = await page.evaluate(() => {
        const el = document.activeElement;
        const css = getComputedStyle(el);
        return el === document.body ? undefined : {what: el.ariaLabel ?? el.textContent.trim().slice(0, 40), ring: css.outlineStyle !== "none" || css.boxShadow !== "none"};
      });
      if (!at) {
        break;
      }
      if (!at.ring) {
        problems.push(`keyboard: "${at.what}" of ${name} has no focus ring`);
      }
    }
  }

  // The keyboard: every stop has a ring, and a value with more to say says it.
  await open({theme: "dark", case: "render/fields"}, 1280);
  const tips = [];
  for (let i = 0; i < 60; i++) {
    await page.keyboard.press("Tab");
    const at = await page.evaluate(() => {
      const el = document.activeElement;
      return el === document.body
        ? undefined
        : {what: el.ariaLabel ?? el.textContent.trim(), ring: getComputedStyle(el).outlineStyle !== "none", tip: document.querySelector("[data-focus-tooltip]")?.textContent};
    });
    if (!at) {
      break;
    }
    tips.push(at.tip);
    if (at.tip === "IPv4") {
      await page.screenshot({path: join(out, "focus-tooltip.png")});
    }
    if (!at.ring) {
      problems.push(`keyboard: "${at.what}" has no focus ring`);
    }
  }
  for (const tip of ["IPv4", "Where the pod runs", "ui/tab.yaml:12:9: no such key", "plugin scorer is disabled"]) {
    if (!tips.includes(tip)) {
      problems.push(`keyboard: no stop shows "${tip}"`);
    }
  }
  // Drawing a panel loads no editor and no terminal.
  const heavy = [];
  page.on("response", async (r) => r.url().endsWith(".js") && (await r.text().catch(() => "")).includes("xterm-helper-textarea") && heavy.push(r.url()));
  await open({theme: "dark", case: "render/fields"}, 1280);
  if (heavy.length > 0) {
    problems.push(`the page loads the terminal at once: ${heavy}`);
  }

  // The keyboard gets into a shell and an editor, and out again.
  const inside = (selector) => page.evaluate((s) => !!document.activeElement?.closest(s), selector);
  await open({theme: "dark", case: "render/host-terminal"}, 1280);
  await page.getByRole("button", {name: "Connect"}).first().focus();
  await page.keyboard.press("Enter");
  await page.waitForSelector(".xterm-screen", {state: "attached"});
  await page.screenshot({path: join(out, "terminal-connected.png")});
  await page.locator(".xterm-helper-textarea").focus();
  await page.keyboard.press("Tab");
  if (!(await inside(".xterm"))) {
    problems.push("terminal: Tab does not go to the shell");
  }
  for (const key of ["Tab", "Shift+Tab"]) {
    await page.locator(".xterm-helper-textarea").focus();
    await page.keyboard.press("Control+Shift+M");
    await page.keyboard.press(key);
    if (await inside(".xterm")) {
      problems.push(`terminal: Ctrl+Shift+M and ${key} do not leave the shell`);
    }
  }
  await open({theme: "light", case: "render/host-yaml"}, 1280);
  await page.getByRole("button", {name: "Edit", exact: true}).click();
  await page.locator(".cm-content").first().focus();
  await page.keyboard.press("Tab");
  if (!(await inside(".cm-editor"))) {
    problems.push("yaml: Tab does not indent");
  }
  await page.keyboard.press("Escape");
  await page.keyboard.press("Tab");
  if (await inside(".cm-editor")) {
    problems.push("yaml: Escape and Tab do not leave the editor");
  }
} finally {
  await browser.close();
  server.close();
}
for (const p of [...new Set(problems)]) {
  console.log(p);
}
process.exitCode = problems.length > 0 ? 1 : 0;
