import {describe, expect, it} from "vitest";

// What the page does not call, though browser checks and tests of the server do.
const callers = [
  "DeleteClusterPrefs",
  "GetClusterHealth",
  "GetNamespaceMetrics",
  "GetStatus",
  "GetTheme",
  "IsActive",
  "ListManaged",
  "ListRecentActions",
  "RedetectSources",
  "SavePortForward",
  "SetClusterPrefs",
  "SetPrometheusEndpoint",
  "StartDrain",
  "UpdateResource",
];

const facades = Object.entries(import.meta.glob<string>("../../api/**/*.js", {query: "?raw", import: "default", eager: true}));
const page = Object.values(
  import.meta.glob<string>(["../../**/*.{ts,svelte}", "!../../{api,gen}/**", "!../../**/__tests__/**", "!../../**/*.test.ts"], {
    query: "?raw",
    import: "default",
    eager: true,
  }),
);
const protos = Object.values(import.meta.glob<string>("../../../../proto/klados/v1/*.proto", {query: "?raw", import: "default", eager: true}));

describe("the RPCs of klados", () => {
  // One that nobody calls is code to keep and a door to guard for nothing.
  it("have a caller each", () => {
    const unused: string[] = [];
    for (const proto of protos) {
      for (const [, rpc] of proto.matchAll(/^ {2}rpc (\w+)\(/gm)) {
        const call = new RegExp(`\\.${rpc[0].toLowerCase()}${rpc.slice(1)}\\(`);
        const through = facades.flatMap(([file, t]) =>
          t
            .split(/^export /m)
            .filter((part) => call.test(part))
            .map((part) => ({module: file.slice("../../api/".length), name: /^(?:async )?function (\w+)/.exec(part)?.[1]})),
        );
        const used = (t: string) => call.test(t) || through.some((f) => t.includes(f.module) && new RegExp(`\\b${f.name}\\b`).test(t));
        if (!page.some(used)) {
          unused.push(rpc);
        }
      }
    }
    expect(unused.sort()).toEqual(callers);
  });
});
