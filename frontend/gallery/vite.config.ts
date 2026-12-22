import path from "node:path";
import {svelte} from "@sveltejs/vite-plugin-svelte";
import tailwindcss from "@tailwindcss/vite";
import {defineConfig} from "vite";

const src = path.resolve(import.meta.dirname, "../src");

export default defineConfig({
  root: import.meta.dirname,
  plugins: [svelte(), tailwindcss()],
  resolve: {
    alias: {
      $lib: path.join(src, "lib"),
      $api: path.join(src, "api"),
      "@wailsio/runtime": path.join(src, "lib/transport/wails-runtime.ts"),
    },
  },
  build: {outDir: "dist", emptyOutDir: true, minify: false},
});
