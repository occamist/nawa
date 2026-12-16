// @ts-check
import { defineConfig } from "astro/config";

export default defineConfig({
  outDir: "../webdist/dist",
  server: {
    port: 4321,
  },
  vite: {
    server: {
      proxy: {
        "/api": "http://127.0.0.1:5555",
        "/healthz": "http://127.0.0.1:5555",
      },
    },
  },
});
