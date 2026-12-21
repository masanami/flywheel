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
  rmSync,
} from "node:fs";
import { tmpdir } from "node:os";
import { delimiter, join, resolve } from "node:path";

// 本物の serve の E2E の準備の段。
//   1. 一時ディレクトリに HOME・XDG_CONFIG_HOME・CLAUDE_CONFIG_DIR・作業ディレクトリ・ワークスペース（seed）を作る
//   2. Go のテスト TestE2ESeed（internal/core/e2e_seed_test.go）で、ワークスペースへ種のストアを毎回作る
//   3. ビルド済みの build/flywheel を `serve --port 0 --workspace <ワークスペース>` で起動し、
//      標準エラーの `listening on <addr>` から番地を読んで、試験へ環境変数で渡す
//      serve の PATH の先頭には、テスト用の実行エンジン（fake-claude.sh）を claude の名前で置く
// 一時の HOME・XDG_CONFIG_HOME は serve にだけ渡す（Go のキャッシュと Playwright のブラウザの置き場は
// 元の場所のまま）。委譲の目印（FLYWHEEL_DELEGATED_RUN）は外さない。目印のある環境では serve が拒否され、
// ここで失敗する（想定どおり）。返す関数が終了時の片づけ（serve を止め、一時ディレクトリを消す）。

const repoRoot = resolve(import.meta.dirname, "..", "..");
const binary = join(repoRoot, "build", "flywheel");
export const BASE_URL_ENV = "FLYWHEEL_E2E_REAL_BASE_URL";
export const FAKE_LOG_ENV = "FAKE_CLAUDE_LOG";
// 種のワークスペースの場所（試験が、ビルド済みの flywheel で種を進めるときと、設定の保存がファイルと Git に何を残すかを確かめるときに使う）。
export const WORKSPACE_ENV = "FLYWHEEL_E2E_REAL_WORKSPACE";
const SEED_ENV = "FLYWHEEL_E2E_SEED_WORKSPACE";

export function waitForListening(serve: ChildProcess): Promise<string> {
  return new Promise((ok, fail) => {
    let err = "";
    const done = (f: () => void) => {
      clearTimeout(timer);
      serve.stderr?.off("data", onData);
      serve.off("exit", onExit);
      serve.off("error", onError);
      f();
    };
    const timer = setTimeout(
      () =>
        done(() =>
          fail(new Error(`serve が 30 秒で待ち受けを始めない:\n${err}`)),
        ),
      30_000,
    );
    // 行の終わりまで読んでから番地を取る（途中で切れた番地を拾わない）
    const onData = (chunk: Buffer) => {
      err += chunk.toString();
      const m = err.match(/listening on (\S+)\r?\n/);
      if (m?.[1]) {
        const addr = m[1];
        done(() => ok(addr));
      }
    };
    const onExit = (code: number | null, signal: string | null) =>
      done(() =>
        fail(
          new Error(
            `serve が終了した（終了コード ${code}・シグナル ${signal}）:\n${err}`,
          ),
        ),
      );
    const onError = (e: Error) =>
      done(() => fail(new Error(`serve を起動できない: ${e.message}\n${err}`)));
    serve.stderr?.on("data", onData);
    serve.on("exit", onExit);
    serve.on("error", onError);
  });
}

// serve を止める。既に終わっていれば何もしない。止まらなければ 10 秒で SIGKILL を送る
export async function stopServe(serve: ChildProcess): Promise<void> {
  // 起動できなかった（pid が無い）・既に終わっているときは、exit を待たない
  if (
    serve.pid === undefined ||
    serve.exitCode !== null ||
    serve.signalCode !== null
  )
    return;
  const exited = new Promise<void>((ok) => serve.once("exit", () => ok()));
  serve.kill("SIGTERM");
  const timer = setTimeout(() => serve.kill("SIGKILL"), 10_000);
  await exited;
  clearTimeout(timer);
}

export default async function globalSetup(): Promise<() => Promise<void>> {
  if (!existsSync(binary)) {
    throw new Error(
      `${binary} が無い。make e2e-real（ui-build と build の後に流す）から起動する`,
    );
  }
  const root = mkdtempSync(join(tmpdir(), "flywheel-e2e-real-"));
  const home = join(root, "home");
  const xdg = join(root, "xdg-config");
  const cwd = join(root, "cwd");
  const workspace = join(root, "seed");
  const bin = join(root, "bin");
  const fakeLog = join(root, "fake-claude");
  // 対話の欄の会話のファイルの置き場。手元の CLAUDE_CONFIG_DIR を引き継がないように、ここで必ず置き換える。
  const claudeConfig = join(root, "claude-config");
  for (const d of [home, xdg, cwd, bin, fakeLog])
    mkdirSync(d, { recursive: true });
  const fake = join(bin, "claude");
  copyFileSync(join(import.meta.dirname, "fake-claude.sh"), fake);
  chmodSync(fake, 0o755);
  // 作ったばかりの実行ファイルの最初の実行は、OS の検査で数秒かかることがある（macOS で、負荷が高いとき）。
  // 最初の試験の「返事を待つ 5 秒」に食い込まないよう、ここで一度だけ空の引数で動かす（引数が無いので失敗で終わる。それでよい）。
  spawnSync(fake, [], { stdio: "ignore", timeout: 60_000 });
  process.env[FAKE_LOG_ENV] = fakeLog;

  let serve: ChildProcess | undefined;
  try {
    execFileSync(
      "go",
      ["test", "-count=1", "-run", "^TestE2ESeed$", "./internal/core/"],
      {
        cwd: repoRoot,
        env: { ...process.env, [SEED_ENV]: workspace },
        stdio: "inherit",
      },
    );
    serve = spawn(binary, ["serve", "--port", "0", "--workspace", workspace], {
      cwd,
      env: {
        ...process.env,
        HOME: home,
        XDG_CONFIG_HOME: xdg,
        CLAUDE_CONFIG_DIR: claudeConfig,
        PATH: `${bin}${delimiter}${process.env.PATH ?? ""}`,
      },
      stdio: ["ignore", "inherit", "pipe"],
    });
    const addr = await waitForListening(serve);
    serve.stderr?.on("data", (chunk: Buffer) => process.stderr.write(chunk));
    process.env[BASE_URL_ENV] = `http://${addr}`;
    process.env[WORKSPACE_ENV] = workspace;
  } catch (e) {
    if (serve) await stopServe(serve);
    rmSync(root, { recursive: true, force: true });
    throw e;
  }
  const started = serve;
  return async () => {
    await stopServe(started);
    rmSync(root, { recursive: true, force: true });
  };
}
