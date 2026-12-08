import { defineConfig } from "vitest/config";
import vue from "@vitejs/plugin-vue";

export default defineConfig({
  base: "./",
  plugins: [vue()],
  build: {
    outDir: "dist",
    emptyOutDir: true,
    assetsInlineLimit: 0,
    rollupOptions: {
      output: {
        entryFileNames: "assets/dropdrop.js",
        chunkFileNames: "assets/[name].js",
        assetFileNames: "assets/dropdrop.[ext]",
      },
    },
  },
  test: {
    environment: "jsdom",
    globals: true,
  },
});
