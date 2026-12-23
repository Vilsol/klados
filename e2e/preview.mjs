// `klados plugin preview --serve` in headless Chromium: every template of the node
// annotator over the fake cluster, in every state, with nothing in the console;
// live reload; and a click that says what it would do. Run through
// `mise run e2e:preview`.
//
// Usage: node preview.mjs <klados binary> <plugin folder> [screenshot folder]
import assert from "node:assert/strict";
import {spawn} from "node:child_process";
import {once} from "node:events";
import {mkdirSync, readFileSync, writeFileSync} from "node:fs";
import {createRequire} from "node:module";
import {join} from "node:path";
import {createInterface} from "node:readline";

const {chromium} = createRequire(import.meta.url)("playwright-core");
const [bin, dir, shots] = process.argv.slice(2);
if (shots) {
  mkdirSync(shots, {recursive: true});
}

const server = spawn(bin, ["plugin", "preview", dir, "--serve=127.0.0.1:0", "--fake-cluster", "pods=2,nodes=3,events=2"], {
  stdio: ["ignore", "pipe", "inherit"],
});
const browser = await chromium.launch({headless: true, executablePath: process.env.KLADOS_E2E_CHROMIUM || undefined});
try {
  const [line] = await once(createInterface(server.stdout), "line");
  const url = line.split(" ")[0];
  const page = await browser.newPage({viewport: {width: 1400, height: 1000}});
  page.setDefaultTimeout(20_000);
  const wrong = [];
  page.on("console", (m) => m.type() === "error" && wrong.push(m.text()));
  page.on("pageerror", (e) => wrong.push(String(e)));
  page.on("request", (r) => !r.url().startsWith(url) && !/^(data|blob):/.test(r.url()) && wrong.push(`asked ${r.url()}`));
  await page.goto(url);

  const nav = page.getByRole("navigation", {name: "Templates"});
  await nav.getByRole("button").first().waitFor();
  const templates = await nav.getByRole("button").count();
  assert.ok(templates >= 13, `${templates} templates`);
  const stage = page.locator("[data-stage]");
  const drawn = stage.locator("> *").first();
  for (let i = 0; i < templates; i++) {
    const button = nav.getByRole("button").nth(i);
    const name = (await button.innerText()).replace(/\s+/g, " ");
    await button.click();
    for (const state of ["As it is", "Loading", "Failed", "Out of date", "Empty", "Read-only"]) {
      await page.getByRole("group", {name: "State"}).getByRole("button", {name: state}).click();
      await drawn.waitFor();
      assert.equal(await stage.getByRole("alert").filter({hasText: "renderer failed"}).count(), 0, `${name}, ${state}`);
      if (shots) {
        await page.waitForTimeout(100);
        await page.screenshot({path: join(shots, `${name} ${state}.png`.replace(/[^\w.]+/g, "-"))});
      }
    }
    await page.getByRole("group", {name: "State"}).getByRole("button", {name: "As it is"}).click();
  }

  // The rows of a view table come from the engine, with the module's output.
  await nav.getByRole("button", {name: "Node overview page"}).click();
  await stage.getByRole("gridcell", {name: "node-0000001"}).waitFor();
  await stage.getByRole("tab", {name: "Capacity"}).click();
  await stage.getByRole("gridcell", {name: /cores/}).first().waitFor();

  // An action asks its question, and then says what it would do.
  await stage.getByRole("button", {name: "Check all nodes"}).click();
  await page.getByRole("alertdialog").getByRole("button", {name: "Run"}).click();
  await page.getByRole("region", {name: "Actions"}).getByText('"command": "check-nodes"').waitFor();

  // Nor does one of the browser's own do anything.
  await nav.getByRole("button", {name: "Copy Node Name contextMenu"}).click();
  await stage.getByRole("button", {name: "Copy Node Name"}).click();
  await page.getByRole("region", {name: "Actions"}).getByText('"text": "node-0000000"').waitFor();

  // A dialog opens, and closes.
  await nav.getByRole("button", {name: /Taints listColumn/}).click();
  await stage.getByRole("button").first().click();
  const dialog = page.getByRole("dialog", {name: /Taints of node-/});
  await dialog.waitFor();
  await dialog.getByRole("button", {name: "Close"}).or(dialog.getByRole("button", {name: "Cancel"})).click();
  await dialog.waitFor({state: "detached"});

  await page.getByRole("group", {name: "Width"}).getByRole("button", {name: "narrow"}).click();
  assert.ok((await stage.boundingBox()).width <= 281);

  assert.deepEqual(wrong, []);

  // A change of a file is there without a click, also one that breaks the template.
  const file = join(dir, "ui/node-tab.yaml");
  const src = readFileSync(file, "utf8");
  await nav.getByRole("button", {name: "Annotations"}).click();
  writeFileSync(file, src.replace("label: Annotations", "label: Another name"));
  await nav.getByRole("button", {name: "Another name"}).waitFor();
  writeFileSync(file, src.replace("label: Annotations", "lable: Annotations"));
  await page.getByRole("region", {name: "Problems"}).getByText("ui/node-tab.yaml:").first().waitFor();
  assert.equal(await nav.getByRole("button", {name: "Annotations"}).count(), 0);
  writeFileSync(file, src);
  await nav.getByRole("button", {name: "Annotations"}).waitFor();

  // While the file was broken, the page may have asked for the template once more.
  assert.deepEqual(wrong.filter((w) => !w.includes("422")), []);
  console.log(`preview: ${templates} templates in 6 states, ok`);
} finally {
  await browser.close();
  server.kill("SIGINT");
}
const [code] = await once(server, "exit");
assert.equal(code, 0, "the exit status of the preview");
