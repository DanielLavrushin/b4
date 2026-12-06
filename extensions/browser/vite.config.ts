import { defineConfig, Plugin } from "vite";
import { readFileSync } from "node:fs";
import { join } from "node:path";
import react from "@vitejs/plugin-react";
import tsconfigPaths from "vite-tsconfig-paths";

const read = (name: string) => JSON.parse(readFileSync(join(import.meta.dirname, name), "utf8"));

const manifest = (target: string): Plugin => ({
  name: "b4-manifest",
  generateBundle() {
    const source = {
      ...read("manifest.json"),
      version: read("package.json").version,
      ...(target === "firefox" ? read("manifest.firefox.json") : {}),
    };
    this.emitFile({ type: "asset", fileName: "manifest.json", source: JSON.stringify(source, null, 2) });
  },
});

export default defineConfig(({ mode }) => ({
  plugins: [tsconfigPaths({ projects: ["./tsconfig.json"] }), react(), manifest(mode)],
  build: {
    outDir: mode === "firefox" ? "dist-firefox" : "dist",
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
}));
