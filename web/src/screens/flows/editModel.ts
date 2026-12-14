import type { FlowSaveRequest } from "../../api/client.ts";
import type {
  FlowDetailResponse,
  FlowDetailStep,
} from "../../api/types.gen.ts";

// 詳細の編集の材料（手元の直し・どのステップが何を直せるか・同じ値を使うステップ・保存の本文と確かめの一覧）。
// 画面が直せるのはプロンプトと上限（予算・時間・回数）だけ。種類・通過条件・行き先・モデルなどの欄は作らない。

// 編集できるか: フォルダーの形のカスタムのフローだけ（API が definition_version を返すのはその形だけ）。
// システムのフロー・1 ファイルの定義（組み込みと同じ名前のものを含む）は、読むだけにして「複製して直す」へ誘導する。
export function isEditable(d: FlowDetailResponse): boolean {
  return d.flow.custom && d.definition_version !== null && d.readable;
}

// 1 ファイルの定義か（カスタムで、フォルダーの形でないもの）。共有のプロンプトを使うので直せない旨を添える。
export function isSingleFile(d: FlowDetailResponse): boolean {
  return d.flow.custom && d.definition_version === null;
}

// 手元の直し。ステップごとの項目は、いまの値と違うときだけ持つ（保存前の値は定義から引く）。
export interface StepDraft {
  prompt?: string;
  // プロンプトを直したときに、そのステップが指していたファイル（正規化したパス）。読み直しで指す先が変わったら、その直しは外す。
  promptPath?: string;
  // 欄に打った文字のまま持つ（数・時間として読めないうちも消さない）。
  budget_usd?: string;
  timeout?: string;
}
export interface Draft {
  steps: Record<string, StepDraft>;
  limits: Record<string, string>;
}
export const emptyDraft = (): Draft => ({ steps: {}, limits: {} });

// そのステップの種類が持つ上限の欄。llm は予算と時間、command は時間だけ、ほかは無し。
// 定義に書いていない上限（budget_usd・timeout を省略したステップ）も欄は出すが、保存の口は足せないので、欄は書き込めない。
export function hasBudget(step: FlowDetailStep): boolean {
  return step.kind === "llm";
}
export function hasTimeout(step: FlowDetailStep): boolean {
  return step.kind === "llm" || step.kind === "command";
}
export const budgetWritable = (step: FlowDetailStep): boolean =>
  step.budget_usd !== null;
export const timeoutWritable = (step: FlowDetailStep): boolean =>
  step.timeout !== null;

// プロンプトのパスの正規化（prompts/a.md と ./prompts/a.md は同じファイル。サーバーの filepath.Clean と同じ）。
export function normPath(p: string): string {
  const out: string[] = [];
  for (const seg of p.split("/")) {
    if (seg === "" || seg === ".") continue;
    if (seg === ".." && out.length > 0 && out[out.length - 1] !== "..")
      out.pop();
    else out.push(seg);
  }
  return out.join("/");
}
// プロンプトを直せるか（読めたプロンプトを持つステップ）。
export function hasPromptText(step: FlowDetailStep): boolean {
  return step.prompt !== null && step.prompt.text !== null;
}

// このステップの遷移が数える回数の上限の名前（limit: を持つ遷移だけ）。
export function loopNamesOf(step: FlowDetailStep): string[] {
  const names: string[] = [];
  for (const t of step.transitions) {
    if (t.limit && !names.includes(t.limit.name)) names.push(t.limit.name);
  }
  return names;
}

// 同じプロンプトのファイルを指すステップの名前（このステップを含む。1 つだけなら共有ではない）。
export function promptUsers(
  d: FlowDetailResponse,
  step: FlowDetailStep,
): string[] {
  if (step.prompt === null) return [];
  const path = normPath(step.prompt.path);
  return d.steps
    .filter((s) => s.prompt !== null && normPath(s.prompt.path) === path)
    .map((s) => s.id);
}

// 同じ limits の値を数えるステップの名前。
export function limitUsers(d: FlowDetailResponse, name: string): string[] {
  return d.steps.filter((s) => loopNamesOf(s).includes(name)).map((s) => s.id);
}

// 同じプロンプトのファイルを指すステップは、同じ文を見せる（直すと全部に効くので、欄も 1 つの値を共有する）。
export function promptKey(step: FlowDetailStep): string | null {
  return step.prompt ? normPath(step.prompt.path) : null;
}

// ---- 手元の値の読み書き ----

export function promptValue(
  d: FlowDetailResponse,
  draft: Draft,
  step: FlowDetailStep,
): string {
  const key = promptKey(step);
  if (key !== null) {
    for (const id of promptUsers(d, step)) {
      const v = draft.steps[id]?.prompt;
      if (v !== undefined) return v;
    }
  }
  return step.prompt?.text ?? "";
}

export function budgetValue(draft: Draft, step: FlowDetailStep): string {
  return draft.steps[step.id]?.budget_usd ?? String(step.budget_usd ?? "");
}
export function timeoutValue(draft: Draft, step: FlowDetailStep): string {
  return draft.steps[step.id]?.timeout ?? step.timeout ?? "";
}
export function limitValue(
  d: FlowDetailResponse,
  draft: Draft,
  name: string,
): string {
  return (
    draft.limits[name] ??
    String(d.limits.find((l) => l.name === name)?.value ?? "")
  );
}

// 直し 1 つを入れる。いまの値と同じになったら、その項目を消す（直していない扱いに戻す）。
export function setPrompt(
  d: FlowDetailResponse,
  draft: Draft,
  step: FlowDetailStep,
  text: string,
): Draft {
  const steps = { ...draft.steps };
  // 同じファイルを指すステップは、全部へ同じ直しを入れる（どれから直しても全部に効く）。
  for (const id of promptUsers(d, step)) {
    const cur = d.steps.find((s) => s.id === id);
    const next = { ...steps[id] };
    if (text === cur?.prompt?.text) {
      next.prompt = undefined;
      next.promptPath = undefined;
    } else {
      next.prompt = text;
      next.promptPath = promptKey(cur ?? step) ?? undefined;
    }
    steps[id] = next;
  }
  return tidy({ ...draft, steps });
}
export function setBudget(
  draft: Draft,
  step: FlowDetailStep,
  text: string,
): Draft {
  const next = { ...draft.steps[step.id] };
  next.budget_usd = text === String(step.budget_usd) ? undefined : text;
  return tidy({ ...draft, steps: { ...draft.steps, [step.id]: next } });
}
export function setStepTimeout(
  draft: Draft,
  step: FlowDetailStep,
  text: string,
): Draft {
  const next = { ...draft.steps[step.id] };
  next.timeout = text === step.timeout ? undefined : text;
  return tidy({ ...draft, steps: { ...draft.steps, [step.id]: next } });
}
export function setLimit(
  d: FlowDetailResponse,
  draft: Draft,
  name: string,
  text: string,
): Draft {
  const cur = d.limits.find((l) => l.name === name)?.value;
  const limits = { ...draft.limits };
  if (text === String(cur)) delete limits[name];
  else limits[name] = text;
  return { ...draft, limits };
}

// 空の項目を落とす。
function tidy(draft: Draft): Draft {
  const steps: Record<string, StepDraft> = {};
  for (const [id, s] of Object.entries(draft.steps)) {
    const kept: StepDraft = {};
    if (s.prompt !== undefined) kept.prompt = s.prompt;
    if (s.promptPath !== undefined) kept.promptPath = s.promptPath;
    if (s.budget_usd !== undefined) kept.budget_usd = s.budget_usd;
    if (s.timeout !== undefined) kept.timeout = s.timeout;
    if (Object.keys(kept).length > 0) steps[id] = kept;
  }
  return { ...draft, steps };
}

export const isDirty = (draft: Draft): boolean =>
  Object.keys(draft.steps).length > 0 || Object.keys(draft.limits).length > 0;

// 保存していない直しがあるステップ（プロンプトを共有するステップ・上限を共有するステップも含める。直すと全部に効くため）。
export function dirtySteps(d: FlowDetailResponse, draft: Draft): Set<string> {
  const out = new Set<string>();
  for (const id of Object.keys(draft.steps)) out.add(id);
  for (const name of Object.keys(draft.limits))
    for (const id of limitUsers(d, name)) out.add(id);
  return out;
}

// ---- 保存の本文と確かめの一覧 ----

export type BodyResult =
  | { ok: true; body: FlowSaveRequest }
  | { ok: false; problem: string };

// 手元の直しを保存の本文へ。数・時間として読めない欄は、送らずに欄のところで知らせる。
export function toRequest(d: FlowDetailResponse, draft: Draft): BodyResult {
  if (d.definition_version === null)
    return { ok: false, problem: "このフローは画面から直せません" };
  const steps: FlowSaveRequest["steps"] = {};
  const sentPrompt = new Set<string>();
  for (const [id, s] of Object.entries(draft.steps)) {
    const out: FlowSaveRequest["steps"][string] = {};
    // 同じファイルを指すステップへは、同じ文を 1 回だけ送る。
    const found = d.steps.find((x) => x.id === id);
    const path = found ? (promptKey(found) ?? undefined) : undefined;
    if (
      s.prompt !== undefined &&
      (path === undefined || !sentPrompt.has(path))
    ) {
      out.prompt = s.prompt;
      if (path !== undefined) sentPrompt.add(path);
    }
    if (s.budget_usd !== undefined) {
      const n = Number(s.budget_usd);
      if (s.budget_usd.trim() === "" || !Number.isFinite(n) || n <= 0)
        return {
          ok: false,
          problem: `${id} の予算は 0 より大きい数にしてください`,
        };
      out.budget_usd = n;
    }
    if (s.timeout !== undefined) {
      if (!/^[0-9a-z.]+$/.test(s.timeout))
        return {
          ok: false,
          problem: `${id} の時間は 90s・30m のような形にしてください`,
        };
      out.timeout = s.timeout;
    }
    if (Object.keys(out).length > 0) steps[id] = out;
  }
  const limits: FlowSaveRequest["limits"] = {};
  for (const [name, text] of Object.entries(draft.limits)) {
    const n = Number(text);
    if (text.trim() === "" || !Number.isFinite(n) || n < 0)
      return {
        ok: false,
        problem: `${name} の回数は 0 以上の数にしてください`,
      };
    limits[name] = n;
  }
  return { ok: true, body: { version: d.definition_version, steps, limits } };
}

export interface ChangeRow {
  // <ステップ>.prompt・<ステップ>.budget_usd・<ステップ>.timeout・limits.<名前>（保存の結果の item と同じ形）
  item: string;
  before: string | null;
  after: string | null;
}

// 保存の確かめに出す、変えた項目の一覧。プロンプトの全文は出さず、直したことだけを示す。
export function changeRows(d: FlowDetailResponse, draft: Draft): ChangeRow[] {
  const rows: ChangeRow[] = [];
  const seenPrompt = new Set<string>();
  for (const s of d.steps) {
    const e = draft.steps[s.id];
    if (!e) continue;
    if (
      e.prompt !== undefined &&
      s.prompt &&
      !seenPrompt.has(normPath(s.prompt.path))
    ) {
      seenPrompt.add(normPath(s.prompt.path));
      rows.push({ item: `${s.id}.prompt`, before: null, after: null });
    }
    if (e.budget_usd !== undefined)
      rows.push({
        item: `${s.id}.budget_usd`,
        before: String(s.budget_usd),
        after: e.budget_usd,
      });
    if (e.timeout !== undefined)
      rows.push({
        item: `${s.id}.timeout`,
        before: s.timeout,
        after: e.timeout,
      });
  }
  for (const l of d.limits) {
    const v = draft.limits[l.name];
    if (v !== undefined)
      rows.push({
        item: `limits.${l.name}`,
        before: String(l.value),
        after: v,
      });
  }
  return rows;
}

// 読み直した定義に合わせて手元の直しを整える。ステップが無くなった・プロンプトの指す先が変わったものは外し、外したステップの名前を返す
// （古い本文を、新しく指されたファイルへ黙って書かない）。
export function reconcileDraft(
  d: FlowDetailResponse,
  draft: Draft,
): { draft: Draft; dropped: string[] } {
  const dropped: string[] = [];
  const steps: Record<string, StepDraft> = {};
  for (const [id, e] of Object.entries(draft.steps)) {
    const st = d.steps.find((x) => x.id === id);
    if (!st) {
      dropped.push(id);
      continue;
    }
    const next = { ...e };
    if (next.prompt !== undefined && next.promptPath !== promptKey(st)) {
      next.prompt = undefined;
      next.promptPath = undefined;
      dropped.push(id);
    }
    steps[id] = next;
  }
  const limits: Record<string, string> = {};
  for (const [n, v] of Object.entries(draft.limits))
    if (d.limits.some((l) => l.name === n)) limits[n] = v;
  return { draft: tidy({ steps, limits }), dropped };
}

// 送った内容（sent）と同じ値の直しだけを、いまの手元の直し（cur）から外す。送った後に打ち足した直しは残す。
export function subtractSent(cur: Draft, sent: Draft): Draft {
  const steps: Record<string, StepDraft> = {};
  for (const [id, e] of Object.entries(cur.steps)) {
    const o = sent.steps[id];
    const next = { ...e };
    if (o) {
      if (next.prompt !== undefined && next.prompt === o.prompt) {
        next.prompt = undefined;
        next.promptPath = undefined;
      }
      if (next.budget_usd !== undefined && next.budget_usd === o.budget_usd)
        next.budget_usd = undefined;
      if (next.timeout !== undefined && next.timeout === o.timeout)
        next.timeout = undefined;
    }
    steps[id] = next;
  }
  const limits = { ...cur.limits };
  for (const [n, v] of Object.entries(sent.limits))
    if (limits[n] === v) delete limits[n];
  return tidy({ steps, limits });
}
