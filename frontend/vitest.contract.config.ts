import {svelte} from "@sveltejs/vite-plugin-svelte";
import {defineConfig} from "vitest/config";

// Contract tests run the real realtime transport against the Go server that
// vitest.contract.setup.ts starts, so they need Node's own WebSocket and
// events rather than jsdom's. The Svelte plugin compiles the runes in
// ViewStore (*.svelte.ts).
export default defineConfig({
  plugins: [svelte()],
  test: {
    environment: "node",
    include: ["src/**/*.contract.ts"],
    globalSetup: ["./vitest.contract.setup.ts"],
    hookTimeout: 300_000,
  },
});
