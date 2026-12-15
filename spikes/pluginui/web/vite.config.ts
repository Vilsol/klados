import path from "node:path";
import {svelte} from "@sveltejs/vite-plugin-svelte";
import tailwindcss from "@tailwindcss/vite";
import {defineConfig, type Plugin, transformWithOxc} from "vite";

const repo = path.resolve(import.meta.dirname, "../../..");
const ui = path.join(repo, "packages/ui/src/lib");
const uiTsRe = new RegExp(`^${ui.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")}/.*\\.ts$`);
const uiTs = (id: string) => uiTsRe.test(id);

// packages/ui/tsconfig.json extends @tsconfig/svelte, which packages/ui's
// node_modules lacks here, and both Vite's native transform and Rolldown's
// tsconfig discovery abort on it (the frontend's own `vite build` fails the
// same way in this checkout). Strip those files' types without a tsconfig.
const uiTsWithoutTsconfig = (): Plugin => ({
  name: "ui-ts-without-tsconfig",
  enforce: "pre",
  transform(code, id) {
    return uiTs(id) ? transformWithOxc(code, id, {lang: "ts", tsconfig: false} as never) : undefined;
  },
});

export default defineConfig({
  root: import.meta.dirname,
  plugins: [uiTsWithoutTsconfig(), svelte(), tailwindcss()],
  oxc: {exclude: [/\.js$/, uiTsRe]},
  resolve: {
    alias: {
      $lib: path.join(repo, "frontend/src/lib"),
      $api: path.join(repo, "frontend/src/api"),
      $ui: ui,
      "@wailsio/runtime": path.join(repo, "frontend/src/lib/transport/wails-runtime.ts"),
    },
  },
  build: {
    outDir: "dist",
    emptyOutDir: true,
    rolldownOptions: {tsconfig: false},
  },
  preview: {
    host: "127.0.0.1",
    strictPort: true,
  },
});
