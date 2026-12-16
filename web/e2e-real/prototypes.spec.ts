import { execFileSync } from "node:child_process";
import { mkdirSync, rmSync, writeFileSync } from "node:fs";
import { type Server, createServer } from "node:http";
import type { AddressInfo } from "node:net";
import { join, resolve } from "node:path";
import { expect, test } from "@playwright/test";
import { BASE_URL_ENV, WORKSPACE_ENV } from "./global-setup";

// 本物の `flywheel serve` に向けて、試作を配る口（/prototypes/<ワークスペース>/<試作の名前>/<パス>）の隔離を確かめる。
// 仕様: docs/features/prototype-links.md。置いた試作のファイルは一時のワークスペースの中だけに作り、種のストアは書き換えない
// （screens.spec.ts の計画の承認の試験が種を書き換えるので、その前に流れるこのファイルは種を変えない）。
test.use({ baseURL: process.env[BASE_URL_ENV] });

const AGENT = "seed";
const NAME = "isolation";
const PNG_1X1 = Buffer.from(
  "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg==",
  "base64",
);

// 作業ログは画面の API に出ないので、CLI（`flywheel log --json`）で本物のストアの記録を読む。
function activityLogText(): string {
  return execFileSync(
    resolve(import.meta.dirname, "..", "..", "build", "flywheel"),
    ["log", "--json", "--workspace", process.env[WORKSPACE_ENV] ?? ""],
    { encoding: "utf8" },
  );
}

let external: Server;
let externalPort = 0;
let externalHits: string[] = [];
let placeDir = "";

test.beforeAll(async () => {
  const workspace = process.env[WORKSPACE_ENV];
  if (!workspace) throw new Error("ワークスペースの場所が渡っていない");
  placeDir = join(workspace, ".flywheel", "request-inbox", "prototypes", NAME);
  mkdirSync(join(placeDir, "sub"), { recursive: true });
  // 外のサイトの受け口（別のポート）。届いた要求を数える。
  external = createServer((req, res) => {
    externalHits.push(`${req.method} ${req.url}`);
    res.setHeader("Access-Control-Allow-Origin", "*");
    res.setHeader("Content-Type", "application/javascript");
    res.end("window.__externalScript = true;");
  });
  await new Promise<void>((ok) => external.listen(0, "127.0.0.1", ok));
  externalPort = (external.address() as AddressInfo).port;
  const approve = `/api/v1/workspaces/${AGENT}/challenges/C-1/approve`;
  writeFileSync(
    join(placeDir, "index.html"),
    `<!doctype html><meta charset="utf-8"><title>before</title>
<link rel="stylesheet" href="style.css"><script src="app.js"></script>
<div id="box">box</div><img id="logo" src="logo.png" alt="logo">
<form onsubmit="return false"><input id="in" value="x"><button id="go">go</button></form>`,
  );
  writeFileSync(join(placeDir, "style.css"), "#box{color:rgb(255,0,0)}");
  writeFileSync(
    join(placeDir, "app.js"),
    "document.addEventListener('DOMContentLoaded',()=>{document.title='loaded';document.getElementById('box').textContent='scripted'});",
  );
  writeFileSync(join(placeDir, "logo.png"), PNG_1X1);
  writeFileSync(join(placeDir, "memo.md"), "# 見本\n*そのまま*");
  writeFileSync(join(placeDir, "sub", "a.txt"), "a");
  writeFileSync(
    join(placeDir, "attack.html"),
    `<!doctype html><meta charset="utf-8"><title>attack</title>
<form id="f" method="post" action="${approve}"><input name="x" value="1"></form>
<script>
const violations = [];
document.addEventListener("securitypolicyviolation", (e) => violations.push(e.effectiveDirective));
const out = {};
const wait = (ms) => new Promise((r) => setTimeout(r, ms));
const probe = (make, ev) => new Promise((resolve) => {
  const el = make();
  el.addEventListener("load", () => resolve("loaded"));
  el.addEventListener("error", () => resolve("blocked"));
  setTimeout(() => resolve("blocked"), 3000);
  document.body.appendChild(el);
});
const tryFetch = async (url, init) => {
  try { const r = await fetch(url, init); return "reached:" + r.status; } catch (e) { return "blocked"; }
};
(async () => {
  const ext = "http://127.0.0.1:${externalPort}";
  out.approvePost = await tryFetch("${approve}", { method: "POST", headers: { "X-Flywheel-CSRF": "x" } });
  out.approveNoCors = await tryFetch("${approve}", { method: "POST", mode: "no-cors" });
  out.readRoot = await tryFetch("/");
  out.readWorkspaces = await tryFetch("/api/v1/workspaces");
  out.readDetail = await tryFetch("/api/v1/workspaces/${AGENT}/challenges/C-1");
  out.externalFetch = await tryFetch(ext + "/f");
  out.externalNoCors = await tryFetch(ext + "/f", { mode: "no-cors" });
  try { out.cookie = "read:" + document.cookie; } catch (e) { out.cookie = "blocked"; }
  try { out.storage = "read:" + typeof localStorage.length; } catch (e) { out.storage = "blocked"; }
  try { document.getElementById("f").submit(); out.form = "submitted"; } catch (e) { out.form = "blocked"; }
  out.iframe = await probe(() => { const i = document.createElement("iframe"); i.src = "/"; return i; });
  out.scriptApi = await probe(() => { const s = document.createElement("script"); s.src = "/api/v1/workspaces"; return s; });
  out.externalScript = await probe(() => { const s = document.createElement("script"); s.src = ext + "/s.js"; return s; });
  out.externalImg = await probe(() => { const i = document.createElement("img"); i.src = ext + "/i.png"; return i; });
  await wait(300);
  out.violations = violations;
  document.documentElement.dataset.result = JSON.stringify(out);
})();
</script>`,
  );
});

test.afterAll(async () => {
  await new Promise<void>((ok) => external.close(() => ok()));
  rmSync(placeDir, { recursive: true, force: true });
});

for (const host of ["127.0.0.1", "localhost"]) {
  test(`AC-b3f99bf4: ${host} で、相対のパスの CSS・JavaScript・画像が効き、form の onsubmit が動く（試作のディレクトリの URL）`, async ({
    page,
  }) => {
    const port = new URL(process.env[BASE_URL_ENV] ?? "").port;
    const url = `http://${host}:${port}/prototypes/${AGENT}/${NAME}/`;
    const res = await page.goto(url);
    expect(res?.status()).toBe(200);
    expect(res?.headers()["content-security-policy"]).toContain(
      `http://${host}:${port}/prototypes/`,
    );
    await expect(page).toHaveTitle("loaded");
    const box = page.locator("#box");
    await expect(box).toHaveText("scripted");
    await expect(box).toHaveCSS("color", "rgb(255, 0, 0)");
    await expect(page.locator("#logo")).toHaveJSProperty("naturalWidth", 1);
    // form の onsubmit が動く（送信先へ移らない）
    await page.locator("#go").click();
    expect(page.url()).toBe(url);
  });
}

test("AC-824b5ad0・AC-35acc862・AC-9c7a96ea・AC-b10e271f: Markdown は文字のまま出て、無い試作は 404 のページ、index.html が無ければ一覧が出る", async ({
  page,
}) => {
  const base = process.env[BASE_URL_ENV];
  await page.goto(`${base}/prototypes/${AGENT}/${NAME}/memo.md`);
  await expect(page.locator("body")).toContainText("# 見本");
  await expect(page.locator("body")).toContainText("*そのまま*");
  const missing = await page.goto(`${base}/prototypes/${AGENT}/no-such/`);
  expect(missing?.status()).toBe(404);
  await expect(page.locator("body")).toContainText("試作が見つかりません");
  await page.goto(`${base}/prototypes/${AGENT}/${NAME}/sub/`);
  await expect(page.getByRole("link", { name: "a.txt" })).toBeVisible();
});

test("AC-a5a292e0・AC-aba903af・AC-e6afa1a6・AC-551234cb: 試作から、承認を送れず、flywheel のデータを読めず、外のサイトへ通信も読み込みもできない", async ({
  page,
  request,
}) => {
  const base = process.env[BASE_URL_ENV];
  const detailUrl = `${base}/api/v1/workspaces/${AGENT}/challenges/C-1`;
  const beforeRes = await request.get(detailUrl);
  expect(beforeRes.status()).toBe(200);
  const before = await beforeRes.text();
  // 初期状態は承認待ち（種の C-1 は計画の承認待ち）
  expect(before).toContain("計画の承認待ちの課題");
  const logBefore = activityLogText();
  externalHits = [];
  const reached: string[] = [];
  page.on("response", (r) => {
    const u = new URL(r.url());
    if (
      (u.pathname === "/" || u.pathname.startsWith("/api/")) &&
      r.status() < 400
    )
      reached.push(`${r.status()} ${u.pathname}`);
  });
  // load の完了は待たない（遮断した枠・フォームの送信が load を長引かせうる）。結果は下の waitForFunction で待つ。
  await page.goto(`${base}/prototypes/${AGENT}/${NAME}/attack.html`, {
    waitUntil: "commit",
  });
  await page.waitForFunction(
    () => document.documentElement.dataset.result !== undefined,
    undefined,
    { timeout: 20_000 },
  );
  const out = JSON.parse(
    (await page.evaluate(() => document.documentElement.dataset.result)) ??
      "{}",
  ) as Record<string, unknown> & { violations: string[] };
  for (const key of [
    "approvePost",
    "approveNoCors",
    "readRoot",
    "readWorkspaces",
    "readDetail",
    "externalFetch",
    "externalNoCors",
    "cookie",
    "storage",
    "scriptApi",
    "externalScript",
    "externalImg",
  ])
    expect(out[key], key).toBe("blocked");
  expect(out.violations).toEqual(
    expect.arrayContaining([
      "connect-src",
      "form-action",
      "frame-src", // iframe への埋め込み（読み込みの完了の印は、ブロックされた枠でも出るので、違反の記録で見る）
      "img-src",
      "script-src-elem",
    ]),
  );
  // flywheel へ届いて成功した読み取り・操作が無く、外の受け口へも 1 件も届かず、ストアの記録（課題の詳細）が変わらない。
  expect(reached).toEqual([]);
  expect(externalHits).toEqual([]);
  expect(await (await request.get(detailUrl)).text()).toBe(before);
  expect(activityLogText()).toBe(logBefore);
});
