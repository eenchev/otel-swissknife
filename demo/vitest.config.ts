import { defineConfig } from "vitest/config";

export default defineConfig({
  test: {
    include: ["test/**/*.test.ts"],
    coverage: {
      include: ["src/**/*.ts"],
      // worker.ts needs the Cloudflare runtime; the local check in
      // docs/demo.md runs it.
      exclude: ["src/worker.ts"],
      thresholds: { lines: 80, branches: 80, functions: 80 },
    },
  },
});
