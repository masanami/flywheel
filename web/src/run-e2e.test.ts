// @vitest-environment node
import { spawn } from "node:child_process";
import {
  chmodSync,
  existsSync,
  mkdtempSync,
  readFileSync,
  rmSync,
  writeFileSync,
} from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { fileURLToPath } from "node:url";
import { afterEach, expect, it } from "vitest";

// 画面の通しの入口（web/scripts/run-e2e.mjs）が、止められたとき・終わったときに、子のプロセスを残さないことの確かめ。
// 本物の Playwright・Chromium は使わず、偽の npx（シェルの台本）に置き換える。偽の npx は自分の pid と、同じグループに残る
// 孫（sleep。非対話のシェルの背景の仕事は SIGINT を無視するので、SIGINT だけでは死なない）の pid を書き出して待つ。
// プロセスのグループ・合図は macOS と Linux で同じ作り（POSIX）なので、CI（ubuntu）でもこの試験が通ることが Linux の確かめになる。
const SCRIPT = fileURLToPath(
  new URL("../scripts/run-e2e.mjs", import.meta.url),
);

// 子のプロセスの起動と終わりを待つ試験だけ、既定（vite.config.ts の testTimeout）より長い天井を持つ。
const CHILD_TEST_TIMEOUT_MS = 240_000;

const dirs: string[] = [];
const pids: number[] = [];
afterEach(() => {
  for (const pid of pids.splice(0)) {
    try {
      process.kill(pid, "SIGKILL");
    } catch {
      // すでにいない
    }
  }
  for (const d of dirs.splice(0)) rmSync(d, { recursive: true, force: true });
});

function alive(pid: number): boolean {
  try {
    process.kill(pid, 0);
    return true;
  } catch {
    return false;
  }
}

// 待ちの上限は天井（作業を並べて負荷が高い機械では、npx の起動だけで 10 秒を超えることがあった）。
async function until(cond: () => boolean, what: string, ms = 60_000) {
  const end = Date.now() + ms;
  while (Date.now() < end) {
    if (cond()) return;
    await new Promise((r) => setTimeout(r, 25));
  }
  throw new Error(`時間内に成り立たなかった: ${what}`);
}

// 偽の npx を置いた作業場所を作り、run-e2e.mjs を起動する。
function start(body: string) {
  const dir = mkdtempSync(join(tmpdir(), "run-e2e-"));
  dirs.push(dir);
  const npx = join(dir, "npx");
  writeFileSync(
    npx,
    `#!/bin/sh\necho $$ > "${dir}/npx.pid"\nsleep 300 &\necho $! > "${dir}/grand.pid"\n${body}\n`,
  );
  chmodSync(npx, 0o755);
  const runner = spawn(process.execPath, [SCRIPT], {
    env: {
      ...process.env,
      PATH: `${dir}:${process.env.PATH ?? ""}`,
      // 固定のポート（選び直しも、やり直しもしない経路）。偽の npx はポートを使わない。
      FLYWHEEL_E2E_PORT: "1",
    },
    stdio: "ignore",
  });
  const exited = new Promise<{ code: number | null; signal: string | null }>(
    (resolve) => runner.on("exit", (code, signal) => resolve({ code, signal })),
  );
  const pidOf = async (name: string) => {
    const f = join(dir, name);
    await until(
      () => existsSync(f) && readFileSync(f, "utf8").trim() !== "",
      name,
    );
    const pid = Number(readFileSync(f, "utf8").trim());
    pids.push(pid);
    return pid;
  };
  return { runner, exited, pidOf };
}

it(
  "止められたら（SIGTERM）、子と同じグループに残った孫も含めて残さない",
  async () => {
    const { runner, exited, pidOf } = start("wait");
    const npx = await pidOf("npx.pid");
    const grand = await pidOf("grand.pid");
    expect(alive(npx)).toBe(true);
    expect(alive(grand)).toBe(true);
    runner.kill("SIGTERM");
    await exited;
    await until(() => !alive(npx) && !alive(grand), "子と孫が止まる");
  },
  CHILD_TEST_TIMEOUT_MS,
);

it(
  "子が終わったら、残った孫を止め、子の終了コードをそのまま返す",
  async () => {
    const { exited, pidOf } = start("exit 3");
    const grand = await pidOf("grand.pid");
    const { code } = await exited;
    expect(code).toBe(3);
    await until(() => !alive(grand), "孫が止まる");
  },
  CHILD_TEST_TIMEOUT_MS,
);
