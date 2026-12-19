// The preview of one built dist, with /api proxied to the mock hub (#23922).
// Env: PREVIEW_DIST, PREVIEW_PORT, PERSONA_HUB_URL.
export default {
  root: process.env.PREVIEW_DIST,
  base: "./",
  build: { outDir: process.env.PREVIEW_DIST },
  preview: {
    port: Number(process.env.PREVIEW_PORT),
    strictPort: true,
    host: "127.0.0.1",
    proxy: { "/api": { target: process.env.PERSONA_HUB_URL, changeOrigin: true, ws: true } },
  },
};
