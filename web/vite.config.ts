/// <reference types="vitest/config" />
import { fileURLToPath } from "node:url";
import react from "@vitejs/plugin-react";
import { defineConfig } from "vite";

// The Go web service embeds this directory (services/web/internal/static).
const outDir = fileURLToPath(
  new URL("../services/web/internal/static/dist", import.meta.url),
);

// Where `make web-dev` sends RPCs: the dev cluster's ingress by default.
const apiTarget = process.env.MOMENTUM_API ?? "http://momentum.localhost";

export default defineConfig({
  plugins: [react()],
  build: {
    outDir,
    emptyOutDir: true,
    sourcemap: false,
  },
  server: {
    port: 5173,
    proxy: {
      // Every Connect RPC path starts with the package: /momentum.<service>.v1.<Service>/<Method>.
      "^/momentum\\.": {
        target: apiTarget,
        changeOrigin: true,
        // Session cookies set for the cluster host must stick to localhost:5173.
        cookieDomainRewrite: "",
      },
    },
  },
  test: {
    environment: "jsdom",
    setupFiles: ["./src/test/setup.ts"],
    css: false,
    restoreMocks: true,
  },
});
