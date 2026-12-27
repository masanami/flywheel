export default {
  build: { outDir: "../internal/server/dist", emptyOutDir: false, chunkSizeWarningLimit: 800 },
  // 純粋な関数の試験を置く。画面を組み立てる main.test.ts だけが jsdom を使う。
  test: { include: ["src/**/*.test.ts"] },
};
