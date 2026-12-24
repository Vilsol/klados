// A Vite plugin: which npm packages have something in the build, with their
// licences, for build/notices. Both builds of `pnpm build` add to the file, the
// first one starts it anew.

import {existsSync, readdirSync, readFileSync, realpathSync, writeFileSync} from "node:fs";
import {dirname, join, resolve} from "node:path";

export const FILE = resolve(import.meta.dirname, "../third-party.json");

const LICENCE = /^(licen[cs]e|copying|notice|copyright)([-._].*)?$/i;

// What the bundler itself writes into the output.
const HELPERS = [
  ["\0vite/", "vite"],
  ["\0rolldown/", "rolldown"],
];

function packageOf(file) {
  const at = file.lastIndexOf("/node_modules/");
  if (at < 0) {
    return;
  }
  const [scope, name] = file.slice(at + "/node_modules/".length).split("/");
  return join(file.slice(0, at), "node_modules", scope, scope.startsWith("@") ? name : "");
}

function describe(dir) {
  const {name, version, license} = JSON.parse(readFileSync(join(dir, "package.json"), "utf8"));
  const texts = readdirSync(dir)
    .filter((f) => LICENCE.test(f))
    .sort()
    .map((f) => readFileSync(join(dir, f), "utf8"));
  return {name, version, license, texts};
}

export function thirdParty({add = false} = {}) {
  let root = "";
  return {
    name: "third-party",
    apply: "build",
    configResolved(config) {
      root = config.root;
    },
    async writeBundle(_, bundle) {
      const files = new Set();
      const dirs = new Set();
      const helpers = new Set();
      const styles = async (file) => {
        files.add(file);
        for (const [, from] of readFileSync(file, "utf8").matchAll(/@import\s+["']([^"']+)["']/g)) {
          const to = (await this.resolve(from, file))?.id;
          if (to?.endsWith(".css") && !files.has(to)) {
            await styles(to);
          } else if (to) {
            files.add(to);
          }
        }
      };
      for (const id of this.getModuleIds()) {
        if (id.endsWith(".css") && existsSync(id)) {
          await styles(id);
        }
      }
      for (const out of Object.values(bundle)) {
        for (const f of out.originalFileNames ?? []) {
          files.add(resolve(root, f));
        }
        for (const [id, m] of Object.entries(out.modules ?? {})) {
          const helper = HELPERS.find(([prefix]) => id.startsWith(prefix));
          if (helper) {
            helpers.add(helper[1]);
          } else if (m.renderedLength > 0) {
            files.add(id.replace(/^\0/, "").replace(/\?.*$/, ""));
          }
        }
      }
      for (const f of files) {
        const dir = packageOf(existsSync(f) ? realpathSync(f) : f);
        if (dir) {
          dirs.add(dir);
        }
      }
      const found = new Map(add ? JSON.parse(readFileSync(FILE, "utf8")).map((p) => [`${p.name}@${p.version}`, p]) : []);
      for (const dir of dirs) {
        const p = describe(dir);
        found.set(`${p.name}@${p.version}`, p);
      }
      // Their licence files go on with everything that the tools themselves contain.
      for (const name of helpers) {
        const p = describe(helperDir(name));
        found.set(`${p.name}@${p.version}`, {...p, texts: p.texts.map((t) => t.split(/^# Licenses of bundled/m)[0])});
      }
      const list = [...found.keys()].sort().map((k) => found.get(k));
      writeFileSync(FILE, `${JSON.stringify(list, null, 1)}\n`);
    },
  };
}

function helperDir(name) {
  const vite = realpathSync(resolve(import.meta.dirname, "../node_modules/vite"));
  return name === "vite" ? vite : realpathSync(join(dirname(vite), name));
}
