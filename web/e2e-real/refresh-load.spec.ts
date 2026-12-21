import {
  type ChildProcess,
  execFileSync,
  spawn,
  spawnSync,
} from "node:child_process";
import {
  chmodSync,
  copyFileSync,
  existsSync,
  mkdirSync,
  mkdtempSync,
  readFileSync,
  rmSync,
  writeFileSync,
} from "node:fs";
import { tmpdir } from "node:os";
import { delimiter, join, resolve } from "node:path";
import { type Page, expect, test } from "@playwright/test";
import type { ListCardResponse } from "../src/api/types.gen.ts";
import { stopServe, waitForListening } from "./global-setup";

// 6 万件を超える実行の記録を持つストアと、続く合図（別のプロセスがストアを書き換え続ける）の下で、画面が
// リロードせずに更新され続けることを、本物の `flywheel serve` に向けて確かめる（AC-d94eb126。docs/features/screen-refresh.md の「6. 自動の試験」）。
// 準備の段（global-setup.ts）の種とは別に、この試験が専用の serve・種・書き換えのプロセス・一時ディレクトリを持つ
// （ほかの試験の種と時間を変えない）。種と書き換えは Go のテスト（internal/core/e2e_load_test.go）。
// 周ごとに、状態の変化・新しいあなた待ち・対話の返信を 1 つずつ起こして、画面に出ることを 3 周続けて見る。
// 待つ時間の上限は、止まったことを見つけるためだけに使い、速さの合否には使わない。

const repoRoot = resolve(import.meta.dirname, "..", "..");
const binary = join(repoRoot, "build", "flywheel");
const AGENT = "seed"; // ワークスペースのディレクトリの名前が、画面でのエージェントの名前になる
const ROUNDS = 3;
const STALL_MS = 90_000; // 止まったことを見つけるための上限

interface Ids {
  status: string[];
  human: string[];
  noise: number;
}

let root = "";
let control = "";
let serve: ChildProcess | undefined;
let churn: ChildProcess | undefined;
let base = "";
let ids: Ids;

async function stopChurn(): Promise<void> {
  if (!churn || churn.pid === undefined) return;
  const proc = churn;
  churn = undefined;
  // 終わりの依頼のファイルで自分から終わらせ、止まらなければ強制で止める
  if (control) writeFileSync(join(control, "stop"), "");
  if (proc.exitCode !== null || proc.signalCode !== null) return;
  const exited = new Promise<void>((ok) => proc.once("exit", () => ok()));
  const timer = setTimeout(() => proc.kill("SIGKILL"), 10_000);
  await exited;
  clearTimeout(timer);
}

// 失敗したときも含めて、プロセスを止めて一時ディレクトリを消す
async function teardown(): Promise<void> {
  try {
    await stopChurn();
  } finally {
    try {
      if (serve) await stopServe(serve);
    } finally {
      serve = undefined;
      if (root) rmSync(root, { recursive: true, force: true });
      root = "";
    }
  }
}

function writes(): number {
  const file = join(control, "writes");
  return existsSync(file) ? Number(readFileSync(file, "utf8")) || 0 : 0;
}

// 書き換えのプロセスが、前に読んだ回数より多く書いていること（書き換えが続いていること）を確かめる
async function expectChurnAdvances(since: number) {
  await expect
    .poll(() => writes(), {
      message: "書き換えのプロセスが書き続けていない",
      timeout: STALL_MS,
    })
    .toBeGreaterThan(since);
}

async function request(name: string) {
  writeFileSync(join(control, name), "");
  await expect
    .poll(() => existsSync(join(control, `${name}.done`)), {
      message: `書き換えのプロセスが依頼 ${name} を反映しない`,
      timeout: STALL_MS,
    })
    .toBe(true);
}

// 課題の区分（画面の区分の節の名前）を、いまの API で読む
async function categoryOf(page: Page, id: string): Promise<string> {
  const res = await page.request.get(
    `${base}/api/v1/workspaces/${AGENT}/challenges`,
  );
  expect(res.status()).toBe(200);
  const card = ((await res.json()) as ListCardResponse).challenges.find(
    (c) => c.id === id,
  );
  expect(card, `${id} が一覧にある`).toBeDefined();
  return card?.card.progress?.category ?? "none";
}

test.beforeAll(async () => {
  test.setTimeout(240_000);
  if (!existsSync(binary)) {
    throw new Error(
      `${binary} が無い。make e2e-real（ui-build と build の後に流す）から起動する`,
    );
  }
  root = mkdtempSync(join(tmpdir(), "flywheel-e2e-load-"));
  try {
    const home = join(root, "home");
    const xdg = join(root, "xdg-config");
    const cwd = join(root, "cwd");
    const bin = join(root, "bin");
    const fakeLog = join(root, "fake-claude");
    const claudeConfig = join(root, "claude-config");
    const workspace = join(root, AGENT);
    control = join(root, "control");
    for (const d of [home, xdg, cwd, bin, fakeLog, control])
      mkdirSync(d, { recursive: true });
    const fake = join(bin, "claude");
    copyFileSync(join(import.meta.dirname, "fake-claude.sh"), fake);
    chmodSync(fake, 0o755);
    // 作ったばかりの実行ファイルの最初の実行は遅いことがある（global-setup.ts と同じ）。ここで一度だけ動かす
    spawnSync(fake, [], { stdio: "ignore", timeout: 60_000 });

    const loadEnv = {
      ...process.env,
      FLYWHEEL_E2E_LOAD_WORKSPACE: workspace,
      FLYWHEEL_E2E_LOAD_CONTROL: control,
    };
    execFileSync(
      "go",
      ["test", "-count=1", "-run", "^TestE2ELoadSeed$", "./internal/core/"],
      { cwd: repoRoot, env: loadEnv, stdio: "inherit" },
    );
    ids = JSON.parse(readFileSync(join(control, "ids.json"), "utf8")) as Ids;

    // 書き換えのプロセス: テストのバイナリを作って直接起動する（go test の子にすると、止めたときに孫が残る）
    const churnBin = join(root, "churn.test");
    execFileSync("go", ["test", "-c", "-o", churnBin, "./internal/core/"], {
      cwd: repoRoot,
      stdio: "inherit",
    });
    churn = spawn(churnBin, ["-test.run", "^TestE2ELoadChurn$"], {
      cwd: join(repoRoot, "internal", "core"),
      env: loadEnv,
      stdio: ["ignore", "inherit", "inherit"],
    });

    serve = spawn(binary, ["serve", "--port", "0", "--workspace", workspace], {
      cwd,
      env: {
        ...process.env,
        HOME: home,
        XDG_CONFIG_HOME: xdg,
        CLAUDE_CONFIG_DIR: claudeConfig,
        FAKE_CLAUDE_LOG: fakeLog,
        PATH: `${bin}${delimiter}${process.env.PATH ?? ""}`,
      },
      stdio: ["ignore", "inherit", "pipe"],
    });
    const addr = await waitForListening(serve);
    serve.stderr?.on("data", (chunk: Buffer) => process.stderr.write(chunk));
    base = `http://${addr}`;
  } catch (e) {
    await teardown();
    throw e;
  }
});

test.afterAll(async () => {
  await teardown();
});

test("AC-d94eb126: 6 万件を超える記録と続く合図の下で、課題の状態の変化・新しいあなた待ち・対話の返信が、リロードせずに 3 周続けて出る", async ({
  browser,
}) => {
  test.setTimeout(600_000);
  // 同じ接続の取り合いを避けるため、画面ごとに別の文脈（別のプロファイル）で開く
  const workCtx = await browser.newContext();
  const waitCtx = await browser.newContext();
  try {
    const work = await workCtx.newPage();
    const waiting = await waitCtx.newPage();
    await work.goto(`${base}/#/a/${AGENT}/work`);
    await waiting.goto(`${base}/#/a/${AGENT}/waiting`);
    // リロードしていないことの印。リロードされれば消える
    for (const p of [work, waiting]) {
      await p.evaluate(() => {
        (window as unknown as { __loadMarker: number }).__loadMarker = 1;
      });
    }

    const inCategory = (cat: string, id: string) =>
      work.locator(`[data-work-category="${cat}"] [data-work-id="${id}"]`);
    const waitingRow = (id: string) =>
      waiting
        .getByTestId("waiting-rows")
        .locator(`[data-challenge-id="${id}"]`);

    // 初期: 状態を変える課題は「進行中」、あなた待ちになる課題はまだ無い
    for (const id of ids.status)
      await expect(inCategory("in_progress", id)).toBeVisible({
        timeout: STALL_MS,
      });
    for (const id of ids.human) await expect(waitingRow(id)).toHaveCount(0);

    const panel = waiting.getByTestId("chat-panel");
    await expect(panel).toBeVisible();
    const menu = panel.getByRole("toolbar", { name: "対話のメニュー" });
    if (!(await menu.isVisible()))
      await panel.getByRole("button", { name: "メニュー" }).click();
    const fresh = panel.getByRole("button", { name: "新しい会話" });
    await expect(fresh).toBeEnabled();
    await fresh.click();
    const replies = panel.getByTestId("chat-message-orchestrator");
    await expect(replies).toHaveCount(0);

    for (let round = 1; round <= ROUNDS; round++) {
      const statusId = ids.status[round - 1] ?? "";
      const humanId = ids.human[round - 1] ?? "";

      // 1. 課題の状態の変化: 「進行中」の節から出て、「あなた待ち」の節へ移る
      await request(`status-${round}`);
      const moved = await categoryOf(work, statusId);
      expect(moved, "状態を変えると区分が変わる").toBe("awaiting_human");
      await expect(inCategory(moved, statusId)).toBeVisible({
        timeout: STALL_MS,
      });
      await expect(inCategory("in_progress", statusId)).toHaveCount(0);

      // 2. 新しいあなた待ち
      await request(`human-${round}`);
      await expect(waitingRow(humanId)).toBeVisible({ timeout: STALL_MS });

      // 3. 対話の返信
      await panel
        .getByRole("textbox", { name: "オーケストレーターへの文" })
        .fill(`負荷の下の発言 ${round}`);
      await panel.getByRole("button", { name: "送る" }).click();
      await expect(replies).toHaveCount(round, { timeout: STALL_MS });
      await expect(replies.nth(round - 1)).toContainText(`受信${round}`);

      // 書き換えは、この周の返信が出た後も続いている（依頼の処理ではなく、続く書き込みで回数が増える）
      await expectChurnAdvances(writes());
    }

    // どちらの画面も、リロードされていない
    for (const p of [work, waiting]) {
      expect(
        await p.evaluate(
          () => (window as unknown as { __loadMarker?: number }).__loadMarker,
        ),
      ).toBe(1);
    }
  } finally {
    await workCtx.close();
    await waitCtx.close();
  }
});
