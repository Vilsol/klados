import {defineConfig} from "vitest/config";
import {svelte} from "@sveltejs/vite-plugin-svelte";
import {svelteTesting} from "@testing-library/svelte/vite";
import path from "node:path";
import {onlyNamedIcons} from "../packages/ui/vitest.icons";

export default defineConfig({
  plugins: [svelte(), svelteTesting(), onlyNamedIcons()],
  test: {
    environment: "jsdom",
    include: ["src/**/*.test.ts"],
    setupFiles: ["src/lib/__tests__/setup.ts"],
    // Only for what hangs: a table of 100 rows takes seconds on a busy machine.
    testTimeout: 30_000,
    // The theme's tokens, read as text by the tone contrast test.
    css: {include: [/theme\.css/]},
  },
  resolve: {
    alias: {
      $lib: path.resolve("./src/lib"),
      $api: path.resolve("./src/api"),
      // Same alias as vite.config.ts: the Wails bridge is replaced by the
      // Connect-backed shim (tests still vi.mock this module id).
      "@wailsio/runtime": path.resolve("./src/lib/transport/wails-runtime.ts"),
    },
  },
});
