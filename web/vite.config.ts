/// <reference types="vitest/config" />
import { fileURLToPath } from "node:url";
import react from "@vitejs/plugin-react";
import { defineConfig } from "vite";

export default defineConfig({
  root: fileURLToPath(new URL(".", import.meta.url)),
  plugins: [react()],
  server: {
    // 手元の待ち受けだけ（127.0.0.1 固定）。外から上書きする口は作らない。
    host: "127.0.0.1",
    proxy: {
      "/api": { target: "http://127.0.0.1:4318", changeOrigin: true },
      // 試作を配る口。中継を通すと Host が書き換わるので、別のファイルを読み込む試作は開発用のサーバーでは崩れる（確かめは flywheel serve で行う）。
      "/prototypes": { target: "http://127.0.0.1:4318", changeOrigin: true },
    },
  },
  build: {
    // go:embed が読む場所。internal/server/dist/ は git の追跡外（.gitkeep だけ追跡）。
    // 掃除するのは ui/ の中だけで、追跡している .gitkeep には触れない。
    outDir: fileURLToPath(
      new URL("../internal/server/dist/ui", import.meta.url),
    ),
    emptyOutDir: true,
  },
  test: {
    environment: "jsdom",
    include: ["src/**/*.test.ts", "src/**/*.test.tsx"],
    setupFiles: ["src/test-setup.ts"],
    // 作業を並べて負荷が高いと、画面全体を描く試験（readonly.test.tsx の AC-124 など）が既定の 5 秒に収まらないことがあった（#976）。時間切れの指定はここに置く（子のプロセスを待つ run-e2e.test.ts の 2 件だけ、試験の側で長い天井を持つ）。
    testTimeout: 30_000,
  },
});
