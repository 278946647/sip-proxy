import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";
import { luciRootProxy } from "./vite-luci-root-proxy";
import pkg from "./package.json";

const apiTarget = process.env.VITE_API_PROXY_TARGET || "http://localhost:8181";

export default defineConfig({
  define: {
    __APP_VERSION__: JSON.stringify(pkg.version),
  },
  plugins: [react(), luciRootProxy(apiTarget)],
  server: {
    host: "0.0.0.0",
    port: 5173,
    strictPort: true,
    proxy: {
      "/api": {
        target: apiTarget,
        changeOrigin: true,
        ws: true,
        rewrite: (p) => p.replace(/^\/api/, ""),
      },
      "/remote": {
        target: apiTarget,
        changeOrigin: true,
      },
    },
  },
});

