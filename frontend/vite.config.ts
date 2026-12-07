import { defineConfig } from "vitest/config";
import react from "@vitejs/plugin-react";

// Dev: /api/* is proxied to the Go server, so no CORS is needed in the browser.
export default defineConfig({
  plugins: [react()],
  server: { proxy: { "/api": "http://localhost:8080" } },
  test: { environment: "node" },
});
