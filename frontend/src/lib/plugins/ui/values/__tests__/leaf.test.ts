import {describe, expect, it} from "vitest";

// The leaf rule (PLUGIN_UI.md 3.10, task T21): value components import
// nothing from the rest of lib/plugins, lib/realtime, stores, bindings or RPC
// code, so that whatever imports them (ViewCell, plugin UI, a conformance
// harness) does not pull those in. Checked over the whole import graph, not
// only the direct imports.

const SOURCES = import.meta.glob<string>("/src/lib/**/*.{ts,svelte}", {query: "?raw", import: "default", eager: true});
const LIB = "/src/lib";
const VALUES = `${LIB}/plugins/ui/values`;
const MODEL = `${LIB}/plugins/ui/model.d.ts`;
/** Modules outside values/ a value may reach. */
const ALLOWED_FILES = new Set([MODEL, `${LIB}/utils/age.ts`]);
const ALLOWED_PACKAGES = new Set(["svelte", "svelte/reactivity"]);

const IMPORT = /(?:^|[\s;])(import|export)\s+(type\s+)?(?:[\w*{}\s,$]+?\s+from\s+)?["']([^"']+)["']|import\(\s*["']([^"']+)["']\s*\)/g;

function join(dir: string, rel: string): string {
  const parts = dir.split("/");
  for (const seg of rel.split("/")) {
    if (seg === "..") {
      parts.pop();
    } else if (seg !== ".") {
      parts.push(seg);
    }
  }
  return parts.join("/");
}
const dirname = (f: string) => f.slice(0, f.lastIndexOf("/"));
const relative = (f: string) => f.slice(LIB.length + 1);

type Read = (file: string) => string | undefined;

function resolveSpec(from: string, spec: string, read: Read): string | undefined {
  const base = spec.startsWith("$lib/") ? join(LIB, spec.slice(5)) : spec.startsWith(".") ? join(dirname(from), spec) : undefined;
  if (!base) {
    return undefined;
  }
  return [base, `${base}.ts`, `${base}.d.ts`, `${base}/index.ts`].find((f) => read(f) !== undefined) ?? base;
}

/** Every import the leaf rule forbids, reached from files. */
function violations(files: string[], read: Read): string[] {
  const out: string[] = [];
  const seen = new Set<string>();
  const queue = [...files];
  while (queue.length) {
    const file = queue.shift() as string;
    if (seen.has(file)) {
      continue;
    }
    seen.add(file);
    const src = read(file);
    if (src === undefined) {
      out.push(`${relative(file)}: cannot read`);
      continue;
    }
    const code = file.endsWith(".svelte") ? [...src.matchAll(/<script[^>]*>([\s\S]*?)<\/script>/g)].map((m) => m[1]).join("\n") : src;
    for (const m of code.matchAll(IMPORT)) {
      const typeOnly = Boolean(m[2]);
      const spec = (m[3] ?? m[4]) as string;
      const where = `${relative(file)} imports ${spec}`;
      const target = resolveSpec(file, spec, read);
      if (!target) {
        if (!ALLOWED_PACKAGES.has(spec)) {
          out.push(`${where}: package not allowed`);
        }
        continue;
      }
      if (target === MODEL) {
        if (!typeOnly) {
          out.push(`${where}: only type imports from the model`);
        }
        continue;
      }
      if (!target.startsWith(`${VALUES}/`) && !ALLOWED_FILES.has(target)) {
        out.push(`${where}: outside the values`);
        continue;
      }
      queue.push(target);
    }
  }
  return out;
}

function valueSources(): string[] {
  return Object.keys(SOURCES).filter((f) => dirname(f) === VALUES);
}

const disk: Read = (f) => SOURCES[f];

describe("value components are leaves", () => {
  it("reach nothing outside the values, the model types, the age helper and svelte", () => {
    const files = valueSources();
    expect(files.length).toBeGreaterThan(20);
    expect(violations(files, disk)).toEqual([]);
  });

  it("the check catches forbidden imports, direct and transitive", () => {
    const fake = `${VALUES}/Fake.svelte`;
    const helper = `${VALUES}/fake-helper.ts`;
    const files: Record<string, string> = {
      [fake]: `<script lang="ts">\n  import {x} from "./fake-helper";\n  import {CellState} from "../../../../gen/klados/v1/realtime_pb";\n  import {Value} from "../model";\n</script>`,
      [helper]: `import {clusterStore} from "$lib/stores/cluster.svelte";\nimport {createClient} from "@connectrpc/connect";\nexport const x = 1;`,
    };
    expect(violations([fake], (f: string) => files[f] ?? disk(f))).toEqual([
      "plugins/ui/values/Fake.svelte imports ../../../../gen/klados/v1/realtime_pb: outside the values",
      "plugins/ui/values/Fake.svelte imports ../model: only type imports from the model",
      "plugins/ui/values/fake-helper.ts imports $lib/stores/cluster.svelte: outside the values",
      "plugins/ui/values/fake-helper.ts imports @connectrpc/connect: package not allowed",
    ]);
  });
});
