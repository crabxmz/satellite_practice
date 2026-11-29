/// <reference types="vitest/config" />
import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";

export default defineConfig({
  plugins: [react()],
  server: {
    port: 5173,
    // In development, the Go API runs separately on :8080.
    proxy: { "/api": "http://localhost:8080" },
  },
  build: {
    // deck.gl + luma.gl make up most of the bundle; this is expected for a WebGL app.
    chunkSizeWarningLimit: 1500,
  },
  test: {
    environment: "jsdom",
    setupFiles: ["./src/test/setup.ts"],
    css: false,
  },
});
