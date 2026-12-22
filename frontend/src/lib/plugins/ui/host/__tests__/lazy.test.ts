import {expect, it} from "vitest";

// The editor and the terminal are most of the app's weight. A panel loads
// them with the first block that needs them: nothing the renderer imports at
// once leads to them.
const SOURCES = import.meta.glob<string>("/src/lib/**/*.{ts,svelte}", {query: "?raw", import: "default", eager: true});
const files = new Map(Object.entries(SOURCES).map(([file, src]) => [file.replace("/src/", ""), src]));
const HEAVY = /^(@klados\/ui$|@xterm\/|@codemirror\/view)/;

function resolve(from: string, spec: string): string | undefined {
  const path = spec.startsWith("$lib/") ? `lib/${spec.slice(5)}` : spec.startsWith(".") ? new URL(spec, `file:///${from}`).pathname.slice(1) : undefined;
  return path && [path, `${path}.ts`, `${path.replace(/\.js$/, "")}.ts`, `${path}/index.ts`].find((p) => files.has(p));
}

function heavyPaths(entry: string): string[] {
  const seen = new Set<string>();
  const found: string[] = [];
  const walk = (file: string, via: string[]) => {
    if (seen.has(file)) {
      return;
    }
    seen.add(file);
    for (const [, type, spec = ""] of (files.get(file) ?? "").matchAll(/^\s*(?:import|export)(\s+type)?\s(?:[^"';]*?from\s*)?"([^"]+)"/gm)) {
      const next = type ? undefined : resolve(file, spec);
      if (!type && HEAVY.test(spec)) {
        found.push([...via, file, spec].join(" > "));
      } else if (next) {
        walk(next, [...via, file]);
      }
    }
  };
  walk(entry, []);
  return found;
}

it("drawing a panel loads neither the editor nor the terminal", () => {
  expect(heavyPaths("lib/components/panels/TerminalPanel.svelte").length).toBeGreaterThan(0);
  expect(heavyPaths("lib/plugins/ui/index.ts")).toEqual([]);
});
