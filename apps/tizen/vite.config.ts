import { defineConfig, type Plugin } from "vite";

declare const process: { env: Record<string, string | undefined> };
import react from "@vitejs/plugin-react";

// Samsung TVs from 2019 (Tizen 5.0) run Chromium 63, so the bundle is written for it: one
// classic script (module scripts can be refused for an app's local files), relative paths
// (the app is opened from its package, not from a server), and syntax lowered to Chrome 63.
const classicScript: Plugin = {
  name: "classic-script",
  enforce: "post",
  transformIndexHtml(html) {
    return html.replace(/<script type="module" crossorigin/g, "<script defer").replace(/ crossorigin/g, "");
  },
};

export default defineConfig(({ command }) => ({
  plugins: [react(), classicScript],
  resolve: {
    // On the TV the app plays through Samsung's AVPlay; hls.js is for development in a desktop
    // browser only, so the TV build gets a stand-in and stays small.
    alias: (command === "build" ? { "hls.js": "/src/player/no-hls.ts" } : {}) as Record<string, string>,
  },
  base: "./",
  build: {
    outDir: "dist",
    // Not emptied: the Tizen extension keeps its own files in dist (.vscode, .tizen-rds) when
    // dist is opened as its project. The build's own file names never change, so nothing stale
    // is left behind.
    emptyOutDir: false,
    target: "chrome63",
    sourcemap: false,
    modulePreload: false,
    rolldownOptions: {
      output: { format: "iife", entryFileNames: "app.js", assetFileNames: "[name][extname]" },
    },
  },
  // In development the app runs in a browser and the Vite server passes API calls to a
  // Muncher server (MUNCHER_URL, http://localhost:8585 by default).
  server: {
    port: 5174,
    // The privacy policy is read from the website's folder (src/screens/Privacy.tsx).
    fs: { allow: [".", "../../site"] },
    // Run from WSL on files that live on Windows, file changes are only seen by polling.
    watch: process.env.MUNCHER_POLL ? { usePolling: true, interval: 300 } : undefined,
    proxy: { "/api": process.env.MUNCHER_URL ?? "http://localhost:8585" },
  },
}));
