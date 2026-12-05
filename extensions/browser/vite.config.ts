import { defineConfig, Plugin } from "vite";
import { readFileSync } from "node:fs";
import { join } from "node:path";
import react from "@vitejs/plugin-react";
import tsconfigPaths from "vite-tsconfig-paths";

const ROUTER_PUBLIC = join(import.meta.dirname, "..", "..", "src", "http", "ui", "public");
const ROUTER_ICONS = ["favicon-96x96.png", "web-app-manifest-192x192.png"];

const routerIcons = (): Plugin => ({
  name: "b4-router-icons",
  generateBundle() {
    for (const name of ROUTER_ICONS) {
      this.emitFile({ type: "asset", fileName: `icons/${name}`, source: readFileSync(join(ROUTER_PUBLIC, name)) });
    }
  },
});

export default defineConfig({
  plugins: [tsconfigPaths({ projects: ["./tsconfig.json"] }), react(), routerIcons()],
  build: {
    outDir: "dist",
    emptyOutDir: true,
    rollupOptions: {
      input: {
        popup: "popup.html",
        options: "options.html",
        background: "src/background.ts",
      },
      output: {
        entryFileNames: (chunk) => (chunk.name === "background" ? "background.js" : "assets/[name]-[hash].js"),
      },
    },
    chunkSizeWarningLimit: 800,
  },
});
