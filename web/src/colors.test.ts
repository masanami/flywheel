import { readFileSync } from "node:fs";
import { join } from "node:path";
import { expect, it } from "vitest";
import { TASK_PHASES } from "./labels.ts";

// AC-458 #814: 明るい配色と暗い配色のどちらでも、タスクの表示の区分の色を、目で見分けられる。
// 目で見て確かめるのはオーケストレーターとオーナー。ここでは見分けの前提（6 つの区分の背景色が、
// 配色ごとに互いに十分に離れている・どの区分も色の規則を持つ）を、styles.css から機械で確かめる。
const css = readFileSync(join(import.meta.dirname, "styles.css"), "utf8");
const DARK_AT = css.indexOf("@media (prefers-color-scheme: dark)");

function colorOf(scope: string, phase: string): [number, number, number] {
  const m = new RegExp(`--phase-${phase}-bg:\\s*#([0-9a-fA-F]{6})`).exec(scope);
  if (!m?.[1]) throw new Error(`--phase-${phase}-bg が見つからない`);
  const n = Number.parseInt(m[1], 16);
  return [(n >> 16) & 255, (n >> 8) & 255, n & 255];
}
const dist = (a: number[], b: number[]) =>
  Math.hypot(...a.map((v, i) => v - (b[i] ?? 0)));

// RGB の距離の下限。最も近い組は明るい配色の blocked と done（約 17.7。灰色と淡い緑）なので、それより下に置く。
// 近い組は、色だけでなく区分の語（PHASE_LABELS）も箱の中に出る。見分けられるかの判定は目で行う（要人間判定）。
const MIN_DISTANCE = 15;

it("AC-458 #814: 明るい配色でも暗い配色でも、6 つの表示の区分の背景色は互いに MIN_DISTANCE 以上離れている", () => {
  expect(DARK_AT).toBeGreaterThan(0);
  expect(TASK_PHASES).toHaveLength(6);
  const schemes = {
    light: css.slice(0, DARK_AT),
    dark: css.slice(DARK_AT),
  };
  for (const [name, scope] of Object.entries(schemes)) {
    for (const a of TASK_PHASES) {
      for (const b of TASK_PHASES) {
        if (a >= b) continue;
        expect(
          dist(colorOf(scope, a), colorOf(scope, b)),
          `${name}: ${a} と ${b}`,
        ).toBeGreaterThanOrEqual(MIN_DISTANCE);
      }
    }
  }
});

it("AC-458 #814: どの表示の区分も、箱の色の規則を持つ", () => {
  for (const p of TASK_PHASES) {
    expect(css, p).toContain(`.task-box[data-phase="${p}"]`);
  }
});

// #1735: ダークの配色で浮く所を直す。フローの図の変数はライトとダークの両方に値を持ち、
// 外枠（左の列・画面の隅の知らせ）は色を直書きせず変数を通す。
const shellCss = readFileSync(
  join(import.meta.dirname, "screens/shell/shell.css"),
  "utf8",
);
const defined = (scope: string, prefix: string) =>
  [...scope.matchAll(new RegExp(`(--${prefix}-[a-z0-9-]+):`, "g"))]
    .map((m) => m[1])
    .sort();

it("#1735: フローの図の色の変数（--flow-*）は、明るい配色と暗い配色の両方に同じ組で値を持つ", () => {
  const light = defined(css.slice(0, DARK_AT), "flow");
  expect(light.length).toBeGreaterThan(0);
  expect(defined(css.slice(DARK_AT), "flow")).toEqual(light);
});

it("#1735: 外枠の見た目（shell.css）は色を直書きせず、システムの色（Canvas）にも頼らない", () => {
  const body = shellCss.replace(/\/\*[\s\S]*?\*\//g, "");
  expect(body).not.toMatch(/#[0-9a-fA-F]{3,6}\b/);
  expect(body).not.toMatch(/\bCanvas(Text)?\b/);
  for (const v of body.matchAll(/var\((--[a-z0-9-]+)\)/g)) {
    expect(css, v[1]).toContain(`${v[1]}:`);
  }
});

// #1752: 仕事の状態の 5 つの区分（進行中・停止・あなた待ち・順番待ち・不明）と、あなた待ちの完了確認の色。
// 停止は人の番の橙と分け、不明は誤りの赤から灰へ移した。完了確認は問い（人の番）とも、リンクの青とも、
// 動いている緑とも分ける。文字・枠の色（-bg の無い方）が、配色ごとに互いに離れていることを確かめる。
function hexOf(scope: string, name: string): [number, number, number] {
  const m = new RegExp(`${name}:\\s*#([0-9a-fA-F]{6})`).exec(scope);
  if (!m?.[1]) throw new Error(`${name} が見つからない`);
  const n = Number.parseInt(m[1], 16);
  return [(n >> 16) & 255, (n >> 8) & 255, n & 255];
}
// RGB の距離の下限。もとからある組で最も近いのは、明るい配色の進行中（紫）と順番待ち（灰の文字）で約 55。
// 足した色は、それぞれの相手から約 60 以上離した。見分けられるかの判定は目で行う（要人間判定）。
const STATE_COLOR_MIN = 50;

it("#1752: 停止・不明・完了確認の色の変数は、明るい配色と暗い配色の両方に値を持つ", () => {
  for (const v of ["stopped", "unknown", "confirm"]) {
    for (const scope of [css.slice(0, DARK_AT), css.slice(DARK_AT)]) {
      expect(scope).toMatch(new RegExp(`--st-${v}:\\s*#`));
      expect(scope).toMatch(new RegExp(`--st-${v}-bg:\\s*#`));
    }
  }
});

it("#1752: 仕事の状態の 5 つの区分の色と、完了確認の色は、配色ごとに互いに離れている", () => {
  // 順番待ちは無色（枠は --board-border、見出しは --board-muted-fg）。
  const work = [
    "--st-ai",
    "--st-stopped",
    "--st-human",
    "--board-muted-fg",
    "--st-unknown",
  ];
  const confirm = [
    "--st-human",
    "--st-ai",
    "--board-link",
    "--activity-live-dot",
    "--board-error-fg",
  ];
  for (const [name, scope] of Object.entries({
    light: css.slice(0, DARK_AT),
    dark: css.slice(DARK_AT),
  })) {
    for (const a of work)
      for (const b of work) {
        if (a >= b) continue;
        // 順番待ち（無色）と不明（灰）は、色の近さを塗り（-bg）と破線の枠で分ける
        if (
          [a, b].includes("--board-muted-fg") &&
          [a, b].includes("--st-unknown")
        )
          continue;
        expect(
          dist(hexOf(scope, a), hexOf(scope, b)),
          `${name}: ${a} と ${b}`,
        ).toBeGreaterThanOrEqual(STATE_COLOR_MIN);
      }
    // 停止は誤りの赤とも分ける
    expect(
      dist(hexOf(scope, "--st-stopped"), hexOf(scope, "--board-error-fg")),
      `${name}: 停止と誤り`,
    ).toBeGreaterThanOrEqual(STATE_COLOR_MIN);
    for (const b of confirm)
      expect(
        dist(hexOf(scope, "--st-confirm"), hexOf(scope, b)),
        `${name}: 完了確認と ${b}`,
      ).toBeGreaterThanOrEqual(STATE_COLOR_MIN);
  }
});

it("#1752: 不明の札は塗りと破線の枠で、無色（順番待ち）と見分ける", () => {
  const at = css.indexOf('.tag[data-tone="unknown"] {');
  expect(at).toBeGreaterThanOrEqual(0);
  const rule = css.slice(at, css.indexOf("}", at));
  expect(rule).toContain("var(--st-unknown-bg)");
  expect(rule).toMatch(/border-style:\s*dashed/);
});

// #1760: フローの図の今いるステップは人の番の橙（試作 v8.css の .v5-flow .n.now）。明るい配色と暗い配色の両方で状態色を指す。
it("#1760: フローの図の今いるステップの枠・地・文字は、人の番の状態色（--st-human・--st-human-bg）を指す", () => {
  for (const scope of [css.slice(0, DARK_AT), css.slice(DARK_AT)]) {
    expect(scope).toMatch(/--flow-current-stroke:\s*var\(--st-human\);/);
    expect(scope).toMatch(/--flow-current-fill:\s*var\(--st-human-bg\);/);
    expect(scope).toMatch(/--flow-current-text:\s*var\(--st-human\);/);
  }
});
