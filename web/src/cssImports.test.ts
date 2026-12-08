import { readFileSync, readdirSync } from "node:fs";
import { join, relative } from "node:path";
import { expect, it } from "vitest";

// CSS の読み込みは入口（main.tsx）に集める（#1736）。部品や画面のファイルが自分の CSS を読み込むと、
// その画面を開くまで規則が効かず、読み込む順が画面の開き方で変わる。

const src = import.meta.dirname;

function sources(dir: string): string[] {
  return readdirSync(dir, { withFileTypes: true }).flatMap((e) => {
    const p = join(dir, e.name);
    if (e.isDirectory()) return e.name === "mock" ? [] : sources(p);
    return /\.tsx?$/.test(e.name) && !/\.test\.tsx?$/.test(e.name) ? [p] : [];
  });
}

const cssImport = /^import\s+"([^"]+\.css)";/m;

it("画面の CSS はすべて main.tsx で読み込み、ほかのファイルは CSS を読み込まない", () => {
  const main = join(src, "main.tsx");
  const others = sources(src)
    .filter((p) => p !== main)
    .filter((p) => cssImport.test(readFileSync(p, "utf8")))
    .map((p) => relative(src, p));
  expect(others).toEqual([]);
  const imported = [
    ...readFileSync(main, "utf8").matchAll(new RegExp(cssImport.source, "gm")),
  ].map((m) => join(src, m[1] ?? ""));
  const screensCss = readdirSync(join(src, "screens"), { withFileTypes: true })
    .filter((e) => e.isDirectory())
    .flatMap((e) =>
      readdirSync(join(src, "screens", e.name))
        .filter((f) => f.endsWith(".css"))
        .map((f) => join(src, "screens", e.name, f)),
    );
  for (const css of screensCss) {
    expect(imported, relative(src, css)).toContain(css);
  }
});
