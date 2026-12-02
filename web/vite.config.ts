import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";

// In development the Vite server proxies API calls to a running Muncher server.
export default defineConfig({
  plugins: [react()],
  resolve: {
    alias: {
      // jassub (styled subtitles) imports a requestVideoFrameCallback polyfill
      // under the GPL. Every browser Muncher supports has the real API, so
      // the polyfill is left out of the bundle.
      "rvfc-polyfill": "/src/no-polyfill.ts", // from the project root
    },
  },
  // jassub's renderer runs in a module worker.
  worker: { format: "es" },
  build: {
    outDir: "dist",
    emptyOutDir: true,
    sourcemap: false,
  },
  server: {
    port: 5173,
    proxy: {
      "/api": "http://localhost:8585",
    },
  },
});
