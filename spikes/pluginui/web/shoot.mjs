// Screenshots every entry of the built harness (dist/) in headless Chromium.
// Usage: node shoot.mjs <dist> <out dir>; KLADOS_CHROMIUM names the browser.
import {readFileSync} from "node:fs";
import {createServer} from "node:http";
import {createRequire} from "node:module";
import {extname, join, normalize} from "node:path";

const require = createRequire(import.meta.url);
const {chromium} = require("playwright-core");

const [dist, out] = process.argv.slice(2);
const models = JSON.parse(readFileSync(new URL("./src/models.json", import.meta.url), "utf8"));
const TYPES = {".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".woff2": "font/woff2"};

const server = createServer((req, res) => {
  const path = normalize(new URL(req.url, "http://x").pathname).replace(/^(\.\.[/\\])+/, "");
  try {
    const body = readFileSync(join(dist, path === "/" ? "index.html" : path));
    res.writeHead(200, {"content-type": TYPES[extname(path) || ".html"] ?? "application/octet-stream"}).end(body);
  } catch {
    res.writeHead(404).end();
  }
});
await new Promise((ok) => server.listen(0, "127.0.0.1", ok));
const base = `http://127.0.0.1:${server.address().port}/`;

const browser = await chromium.launch({headless: true, executablePath: process.env.KLADOS_CHROMIUM || undefined});
const errors = [];
try {
  const page = await browser.newPage({viewport: {width: 1280, height: 800}, colorScheme: "dark"});
  page.on("pageerror", (e) => errors.push(e.message));
  page.on("console", (m) => m.type() === "error" && !m.text().startsWith("Failed to load resource") && errors.push(m.text()));
  page.on("response", (r) => r.status() >= 400 && !r.url().endsWith("/favicon.ico") && errors.push(`${r.status()} ${r.url()}`));

  const shot = async (url, file) => {
    await page.goto(base + url, {waitUntil: "networkidle"});
    await page.waitForSelector("[data-entry]");
    await page.screenshot({path: join(out, file), fullPage: true});
    console.log(file);
  };

  for (const e of models) {
    await shot(`?entry=${encodeURIComponent(e.name)}`, `web-${e.name}.png`);
  }

  const cert = models.find((e) => e.name === "cert-manager-ui.certificate-status");
  await page.goto(`${base}?entry=${encodeURIComponent(cert.name)}`, {waitUntil: "networkidle"});
  await page.click('[data-action="renew"] button');
  await page.waitForSelector('[role="dialog"]');
  await page.screenshot({path: join(out, `web-${cert.name}-confirm.png`), fullPage: true});
  console.log(`web-${cert.name}-confirm.png`);

  await shot("", "web-gallery.png");
} finally {
  await browser.close();
  server.close();
}
if (errors.length) {
  console.error(`page errors:\n${errors.join("\n")}`);
  process.exit(1);
}
