import { expect, test } from "@playwright/test";

// 「任せた判断」の画面を、偽のデータ（mock モード）で確かめる。値は架空のもの（src/mock/decisions.ts。PD-901〜）。

test("上の帯から「任せた判断」を開き、課題ごとの見てほしいものをまとめて認める", async ({
  page,
}) => {
  await page.goto("/");
  const nav = page.getByRole("navigation", { name: "画面" });
  const link = nav.getByRole("link", { name: "任せた判断" });
  // 未確認の見てほしいものは 6 件（PD-901・902・904・905・907・908）。記録だけのもの（PD-903・906・909）は数えない。
  await expect(link.getByTestId("top-decisions-count")).toHaveText("6");
  await link.click();
  await expect(page).toHaveURL(/#\/a\/alpha\/decisions$/);
  await expect(
    page.getByRole("heading", { name: "任せた判断", level: 2 }),
  ).toBeVisible();

  const groups = page.getByTestId("decision-group");
  // 最も古い未確認が古い順: C-8（12/10）・C-4（12/11）・C-3（12/12）・C-7（12/13）。
  await expect(groups).toHaveCount(4);
  await expect(groups.nth(0)).toHaveAttribute("data-challenge-id", "C-8");
  await expect(groups.nth(1)).toHaveAttribute("data-challenge-id", "C-4");
  await expect(groups.nth(2)).toHaveAttribute("data-challenge-id", "C-3");
  await expect(
    groups.nth(0).getByTestId("decision-challenge-status"),
  ).toHaveText("完了");

  // 記録だけのものは件数だけ。開くと中身が見える。
  const rec = groups.nth(0).getByTestId("decision-record-only");
  await expect(rec).toContainText("記録だけのもの: 1 件");
  await expect(rec.getByTestId("decision-row")).toHaveCount(0);
  await rec.getByRole("button", { name: "開く" }).click();
  await expect(rec.getByTestId("decision-row")).toContainText(
    "落ちた検査を直して回し直した",
  );
  // 見てほしいものが無い課題（C-6）は下にまとめる。
  await expect(page.getByTestId("decision-record-only-only")).toContainText(
    "記録だけのもの: 1 件",
  );

  // 理由・ほかの案の記録が無い行（PD-902）は、開くとその旨が出る。
  const row = groups.nth(0).locator('[data-decision-id="PD-902"]');
  await row.getByRole("button", { name: "PD-902 の中身" }).click();
  await expect(row).toContainText("理由の記録はありません");
  await expect(row).toContainText("ほかの案の記録はありません");

  // C-8 の 2 件をまとめて認める。
  await groups
    .nth(0)
    .getByRole("button", { name: "残りの 2 件をまとめて認める" })
    .click();
  await expect(groups).toHaveCount(3);
  await expect(groups.nth(0)).toHaveAttribute("data-challenge-id", "C-4");
  // 記録だけの C-8 は、見てほしいものが無い課題として下にまとまる。
  await expect(page.getByTestId("decision-record-only-only")).toContainText(
    "記録だけのもの: 2 件",
  );
});

test("直せない状態の課題の直しは、理由が行に出て、書いた文が残る。直せる課題は結果が行に出る", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/decisions");
  // C-4 は対応待ちなので断られる。
  const refused = page.locator('[data-decision-id="PD-904"]');
  await refused.getByRole("button", { name: "直す" }).click();
  await refused.getByLabel("直しの文").fill("期限を当日の朝までにしたい");
  await refused.getByRole("button", { name: "この直しを送る" }).click();
  await expect(refused.getByTestId("decision-error")).toContainText("対応待ち");
  await expect(refused.getByLabel("直しの文")).toHaveValue(
    "期限を当日の朝までにしたい",
  );
  // C-3 は計画の承認待ちなので、計画を作り直す。
  const ok = page.locator('[data-decision-id="PD-905"]');
  await ok.getByRole("button", { name: "直す" }).click();
  await ok.getByLabel("直しの文").fill("既定は日付の降順にしたい");
  await ok.getByRole("button", { name: "この直しを送る" }).click();
  await expect(ok.getByTestId("decision-outcome")).toContainText(
    "計画を作り直します",
  );
  await expect(ok.getByRole("button", { name: "直す" })).toHaveCount(0);
});
