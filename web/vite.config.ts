import preact from "@preact/preset-vite";
import { defineConfig } from "vitest/config";

// The build goes to web/dist, which is committed and embedded in the Go
// binary (web/embed.go), so `go build` needs no Node. `npm run dev` proxies
// the API to a proxy running on :8080.
export default defineConfig({
  plugins: [preact()],
  build: { outDir: "dist", emptyOutDir: true, assetsDir: "assets" },
  server: {
    proxy: { "/api": "http://127.0.0.1:8080", "/metrics": "http://127.0.0.1:8080" },
  },
  test: {
    environment: "jsdom",
    globals: true,
    css: true,
    // testSetup.ts does the cleanup inside act().
    env: { PTL_SKIP_AUTO_CLEANUP: "true" },
    setupFiles: ["src/testSetup.ts"],
  },
});
