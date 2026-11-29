import {defineConfig} from "vitest/config";

// Contract tests run the real realtime transport against the Go server that
// vitest.contract.setup.ts starts, so they need Node's own WebSocket and
// events rather than jsdom's.
export default defineConfig({
  test: {
    environment: "node",
    include: ["src/**/*.contract.ts"],
    globalSetup: ["./vitest.contract.setup.ts"],
    hookTimeout: 300_000,
  },
});
