import path from "node:path";
import {svelte} from "@sveltejs/vite-plugin-svelte";
import tailwindcss from "@tailwindcss/vite";
import {defineConfig} from "vite";
import {thirdParty} from "./scripts/third-party.mjs";

const src = path.resolve(import.meta.dirname, "src");

// The page of `klados plugin preview --serve`: apart from the app, whose start
// chunk begins to talk to a klados server when it is loaded.
export default defineConfig({
  root: path.join(src, "preview"),
  base: "./",
  publicDir: false,
  plugins: [svelte(), tailwindcss(), thirdParty({add: true})],
  resolve: {
    alias: {
      $lib: path.join(src, "lib"),
      $api: path.join(src, "api"),
      "@wailsio/runtime": path.join(src, "lib/transport/wails-runtime.ts"),
    },
  },
  build: {outDir: path.resolve(import.meta.dirname, "dist/preview"), emptyOutDir: true},
});
