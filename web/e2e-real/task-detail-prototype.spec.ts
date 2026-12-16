import { execFileSync } from "node:child_process";
import { mkdirSync, rmSync, writeFileSync } from "node:fs";
import { join, resolve } from "node:path";
import { expect, test } from "@playwright/test";
import { BASE_URL_ENV, WORKSPACE_ENV } from "./global-setup";

// 本物の `flywheel serve` に向けて、課題の詳細の「試作を開く」から試作が新しいタブで開くことを確かめる
// （docs/features/request-document.md「試作の記録」。flywheel#2125）。課題はビルド済みの flywheel の
// `create --request-file` で、一時のワークスペースの置き場の直下の要求の文書から作る。
// 1 つの種を名前順に共有していて、課題を足すと件数と ID を見る試験が崩れるので、screens.spec.ts より後に流れる名前にしている。
test.use({ baseURL: process.env[BASE_URL_ENV] });

const AGENT = "seed";
const NAME = "detaillink";

function workspace(): string {
  const ws = process.env[WORKSPACE_ENV];
  if (!ws) throw new Error("ワークスペースの場所が渡っていない");
  return ws;
}

function createChallenge(title: string, requestFile: string): string {
  const out = execFileSync(
    resolve(import.meta.dirname, "..", "..", "build", "flywheel"),
    [
      "create",
      "--title",
      title,
      "--request-file",
      requestFile,
      "--json",
      "--workspace",
      workspace(),
    ],
    { encoding: "utf8" },
  );
  return JSON.parse(out).challenge.id as string;
}

test("課題の詳細の「試作を開く」を押すと、新しいタブに試作が出る。試作のファイルを消すと、リンクの代わりに文が出る", async ({
  page,
}) => {
  const inbox = join(workspace(), ".flywheel", "request-inbox");
  const dir = join(inbox, "prototypes", NAME);
  mkdirSync(dir, { recursive: true });
  writeFileSync(
    join(dir, "index.html"),
    '<!doctype html><meta charset="utf-8"><title>detaillink</title><p id="m">詳細から開いた試作</p>',
  );
  const doc = join(inbox, `${NAME}.md`);
  writeFileSync(doc, "# 詳細から試作を開く\n\n要求の本文\n");
  const id = createChallenge("試作つきの課題", doc);

  await page.goto(`/#/a/${AGENT}/challenges/${id}`);
  const link = page.getByTestId("detail-prototype-link");
  await expect(link).toHaveText("試作を開く");
  await expect(link).toHaveAttribute(
    "href",
    `/prototypes/${AGENT}/${NAME}/index.html`,
  );
  await expect(link).toHaveAttribute("target", "_blank");
  await expect(link).toHaveAttribute("rel", "noopener noreferrer");
  const [opened] = await Promise.all([
    page.context().waitForEvent("page"),
    link.click(),
  ]);
  await opened.waitForLoadState();
  expect(new URL(opened.url()).pathname).toBe(
    `/prototypes/${AGENT}/${NAME}/index.html`,
  );
  await expect(opened.locator("#m")).toHaveText("詳細から開いた試作");
  await opened.close();

  // 試作を消した後に詳細を開き直すと、リンクの代わりに文が出る（詳細のほかの区画は読める）。
  rmSync(dir, { recursive: true });
  await page.reload();
  await expect(page.getByTestId("detail-prototype-gone")).toHaveText(
    "試作のファイルはもうありません",
  );
  await expect(page.getByTestId("detail-prototype-link")).toHaveCount(0);
  await expect(page.getByTestId("detail-judgment")).toBeVisible();
});
