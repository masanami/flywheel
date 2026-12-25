export default {
  build: { outDir: "../internal/server/dist", emptyOutDir: false, chunkSizeWarningLimit: 800 },
  // jsdom の要らない、純粋な関数の試験だけを置く。
  test: { include: ["src/**/*.test.ts"] },
};
