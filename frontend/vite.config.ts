import { defineConfig, loadEnv } from "vite";
import vue from "@vitejs/plugin-vue";
import { wiki } from "./plugins/wiki";

export default defineConfig(({ mode }) => {
  const env = loadEnv(mode, process.cwd(), "");
  return {
    plugins: [vue(), wiki()],
    build: {
      rollupOptions: {
        output: {
          manualChunks(id) {
            if (id.includes("node_modules/@codemirror/legacy-modes")) {
              return undefined;
            }
            if (id.includes("node_modules/@codemirror") || id.includes("node_modules/codemirror")) {
              return "codemirror";
            }
            if (id.includes("node_modules/@xterm")) {
              return "xterm";
            }
          },
        },
      },
    },
    server: {
      port: 5173,
      host: true,
      proxy: (() => {
        // Backend is reachable only on the Docker network and serves HTTPS with a
        // self-signed cert, so target the service name and skip TLS verification.
        // Override via FRONTEND_API_PROXY_TARGET (e.g. https://epsgen:8080).
        const target = env.FRONTEND_API_PROXY_TARGET || "https://localhost:8080";
        const common = { target, changeOrigin: true, secure: false };
        return {
          "/api": { ...common, ws: true },
          "/healthz": common,
          "/swagger": common,
        };
      })(),
    },
  };
});
