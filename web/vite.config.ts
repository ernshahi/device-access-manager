import react from "@vitejs/plugin-react";
import { defineConfig } from "vitest/config";

export default defineConfig({
  plugins: [react()],
  // The Go program embeds this folder.
  build: { outDir: "../internal/dashboard/dist", emptyOutDir: true },
  server: { host: "127.0.0.1", proxy: { "/api": { target: "http://127.0.0.1:8222", ws: true } } },
  test: { environment: "happy-dom" },
});
