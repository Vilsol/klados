import {expect, it} from "vitest";

// A block draws its model and nothing else: no data of its own, no evaluation.
const SOURCES = import.meta.glob<string>("../*.{ts,svelte}", {query: "?raw", import: "default", eager: true});
const FORBIDDEN = /from "[^"]*(?:\$api|\/gen\/|\/api\/|stores|realtime|registry\/|@connectrpc|@wailsio|cel)[^"]*"|\bfetch\(|\{@html/;

it("blocks reach no store, no transport and no HTML", () => {
  expect(Object.keys(SOURCES).length).toBeGreaterThan(25);
  expect(Object.entries(SOURCES).filter(([, src]) => FORBIDDEN.test(src)).map(([file]) => file)).toEqual([]);
  expect(FORBIDDEN.test('import {clusterStore} from "$lib/stores/cluster.svelte";')).toBe(true);
});
