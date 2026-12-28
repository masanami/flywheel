import { conversationOf } from "./conversation.ts";
import { label, slotName, slotUnit, time } from "./format.ts";
import type { Conversation, Decision, Issue, Request, Run, State, Target } from "./model.ts";

// ホームの「いまの動き」を、記録だけから組み立てる。次に何が始まるかは予測せず、いま確かめられた事実を並べる。

type Kind = "decision" | "setup" | "broken" | "paused" | "limit" | "slot" | "retry" | "unsure" | "depends" | "other" | "none";

// 上ほど先に示す。先頭の 3 つは、利用者が動かないと進まない。
const order: Kind[] = ["decision", "setup", "broken", "paused", "limit", "slot", "retry", "unsure", "other", "none", "depends"];
export const needsYou = (k: Kind) => order.indexOf(k) < 3;

export type Reason = { kind: Kind; label: string; text: string; why?: string; decision?: Decision }; // why は、回答が要る理由の要点
export type Proc = { slot: string; text: string }; // slot は使っている枠。返していれば空
export type Link = { title: string; href: string; text: string };
export type Item = {
  key: string;
  title: string;
  href: string;
  procs: Proc[];
  reasons: Reason[]; // 先に示すものから
  chain: Link[]; // 終わっていない先行課題と、その先行課題。必ず、先に終わるべきものを前に置く
  beyond: string[]; // chain のうち、直接の先行課題ではないものの題名
  affects: Link[]; // これを先行課題として待つ仕事
  chat?: { on: Target; id: string }; // 相談か、会話から頼んだ調査なら、その会話
};
export type SlotView = { name: string; limit: number; used: number; free: number; own: number; other: number; unsure: number };
export type Board = {
  items: Item[];
  running: Item[]; // 処理が動いている
  acting: Item[]; // 利用者が動かないと進まない
  held: Item[]; // 待っているだけ
  slots: SlotView[] | null; // 読めなければ null
  counts: string[];
  proposals: number;
  unentrusted: number; // まだ任せていない要求
  idle: number; // 任せたが、始められる課題の無い要求
};

export const primary = (i: Item) => i.reasons[0];

const slotOf = (role: string) => (role === "before" || role === "after" || role === "probe" ? "check" : role === "full" ? "heavy" : "ai");

// 終わった処理は、結果を取り込むまで記録の上では動いている。枠を返していれば、使用中とは示さない。
function released(s: State, run: Run, role: string): boolean {
  const x = s.slots.find((v) => v.name === slotOf(role));
  return !s.unknown?.includes("slots") && !!x && (x.holders || []).every((h) => h.by && h.by !== "unknown" && !(h.by === "self" && h.runId === run.id && h.role === role));
}

function procs(s: State, run: Run | undefined): Proc[] {
  return (run?.active || []).map((role) => {
    const text = role === "develop" && run?.stage === "rework" ? "修正" : role === "advise" ? label(run?.kind || role) : label(role);
    if (run && released(s, run, role)) return { slot: "", text: `${text}の結果を確認中` };
    return { slot: slotOf(role), text: run?.endedAt ? `${text}の停止処理` : text };
  });
}

function waits(s: State, run: Pick<Run, "kind" | "waits">): Reason[] {
  const out: Reason[] = [];
  for (const w of run.waits || []) {
    const who = w.role && run.kind !== "consult" ? `${w.role === "advise" ? label(run.kind) : label(w.role)}: ` : "";
    const add = (kind: Kind, name: string, text: string) => out.push({ kind, label: name, text: who + text });
    if (w.kind === "setup") add("setup", "設定の確認が必要", w.text);
    else if (w.kind === "limit") {
      const l = s.limits.find((x) => x.harness === w.on);
      add("limit", "利用制限", `${w.on} の利用制限の解除待ち。${l ? limitNote(l) : ""}`);
    } else if (w.kind === "slot") {
      const other = slotViews(s)?.find((x) => x.name === w.on)?.other;
      add("slot", `${slotUnit(w.on || "")}待ち`, `${slotName(w.on || "")}が空くのを待っています。${other ? `別のワークスペースが ${other} 枠を使っています。` : ""}`);
    } else if (w.kind === "retry") add("retry", "再試行待ち", `一時的な失敗のため、${w.retryAt ? `${time(w.retryAt)} 以降に` : "時間を置いて"}やり直します。`);
    else if (w.kind === "unsure") add("unsure", "照合中", w.text);
    else if (w.kind === "other") add("other", "待機", w.text);
    // 判断と停止は、待ちの記録ではなく、いまの判断依頼と設定から示す。回答や再開の後に、古い理由を残さない。
  }
  return out;
}

// 長い記録は、ホームでは要点だけにする。全文は、それぞれの画面で読める。
const clip = (text: string, n: number) => {
  const all = [...text.replace(/\s+/g, " ").trim()];
  return all.length > n ? `${all.slice(0, n).join("")}…` : all.join("");
};

// 相談は会話ごとに 1 件。発言を渡す前の待ちは実行に、渡した後の待ちと質問は会話に記録される。
function talks(s: State, make: (key: string, title: string, href: string, active: Proc[], run: Run | undefined, reasons: Reason[]) => Item): Item[] {
  const runs = new Map<string, Run>(); // 会話ごとの、応答の終わっていない最初の発言
  for (const run of s.activities) {
    if (run.kind !== "consult" || run.endedAt) continue;
    const m = s.messages.find((x) => x.id === run.messageId);
    const id = m ? conversationOf(m) : run.id;
    if (!runs.has(id)) runs.set(id, run);
  }
  const chats = new Map<string, Conversation | undefined>([...runs.keys()].map((id) => [id, undefined]));
  for (const c of s.conversations) if (runs.has(c.id) || c.ask || c.wait) chats.set(c.id, c);
  const holders = s.slots.find((x) => x.name === "chat")?.holders || [];
  return [...chats].map(([id, c]) => {
    const run = runs.get(id);
    const reasons: Reason[] = c?.ask
      ? [{ kind: "decision", label: "要回答", text: clip(c.ask.questions.map((q) => q.text).join(" "), 120), why: "相談への応答が、この答えを待っています。" }]
      : c?.wait
        ? waits(s, { kind: "consult", waits: [{ kind: c.waitKind || "other", on: c.waitOn || "chat", text: c.wait }] })
        : run
          ? waits(s, run)
          : [];
    const busy = !reasons.length && !!run?.active.length;
    const held = holders.some((h) => h.by === "self" && h.runId === run?.id);
    const active = busy ? [held ? { slot: "chat", text: "応答中" } : { slot: "", text: "応答の準備か、結果の確認中" }] : [];
    const item = make(`chat:${id}`, `相談: ${clip(c?.title || "", 40) || "会話"}`, "", active, run, reasons);
    return c ? { ...item, chat: { on: { kind: c.kind, id: c.targetId }, id } } : item;
  });
}

// 解除の時刻は、ハーネスから届いたものだけを示す。
export const limitNote = (l: State["limits"][number]) =>
  l.until_estimated ? `解除の時刻は分かりません。${time(Date.parse(l.until))} 以降に試し直します。` : `解除の予定は ${time(Date.parse(l.until))} です。`;

export function slotViews(s: State): SlotView[] | null {
  if (s.unknown?.includes("slots")) return null;
  const active = [...s.runs, ...s.activities.filter((r) => r.kind !== "consult")].flatMap((r) => r.active || []);
  return ["ai", "chat", "check", "heavy"].flatMap((name) => {
    const x = s.slots.find((v) => v.name === name);
    if (!x) return [];
    const holders = x.holders || [];
    const used = holders.length;
    const other = holders.filter((h) => h.by === "other").length;
    // 相談は、応答を始める前と質問の間は枠を使わないので、枠の記録で数える。ほかは、動いている処理がそのまま枠を使う。
    const self = holders.filter((h) => h.by === "self").length;
    const own = Math.min(used - other, name === "chat" ? self : Math.max(self, active.filter((r) => slotOf(r) === name).length));
    return [{ name, limit: x.limit, used, free: Math.max(0, x.limit - used), own, other, unsure: used - other - own }];
  });
}

// 課題は終わったが、答えの無い提案があるために、達成の確認を始められない要求の、その提案。
export function blocking(s: State, r: Request): Decision[] {
  const own = s.issues.filter((i) => i.requestId === r.id);
  if (r.status !== "adopted" || !r.assess || !own.some((i) => i.status === "done") || own.some((i) => i.status === "todo" || i.status === "running")) return [];
  return s.decisions.filter((d) => d.status === "open" && d.kind === "proposal" && d.requestId === r.id);
}

export function board(s: State): Board {
  const requests = new Map(s.requests.map((r) => [r.id, r]));
  const issues = new Map(s.issues.map((i) => [i.id, i]));
  const open = s.decisions.filter((d) => d.status === "open" && d.kind !== "proposal");
  const entrusted = (r?: Request) => r?.status === "adopted" && !!r.delegation;

  const asked = (own: Decision[]): Reason[] => own.map((d) => ({ kind: "decision", label: "要回答", text: d.question, why: clip(d.why, 120), decision: d }));
  const stopped = (r: Request | undefined, busy: boolean): Reason[] => {
    if (!s.settings.paused && !r?.paused) return [];
    const what = s.settings.paused ? "全体を停止しています。" : "この仕事を停止しています。";
    return [{ kind: "paused", label: "停止中", text: what + (busy ? "動いている処理が止まるのを待っています。" : "再開するまで進みません。") }];
  };
  const pending = (i: Issue) => (i.dependsOn || []).filter((id) => issues.get(id)?.status !== "done");

  const build = (key: string, title: string, href: string, active: Proc[], run: Run | undefined, reasons: Reason[]): Item => {
    if (!active.length && !reasons.length) {
      // 理由の記録が無いことを、仕事が無いことや、すぐ始まることと取り違えさせない。
      const prepare = run?.stage === "prepare" && run.status === "running";
      const last = run && !run.waits?.length ? run.wait : "";
      reasons.push({ kind: "none", label: prepare ? "準備中" : "確認中", text: prepare ? "開始版と参照を準備しています。" : last ? `最後に記録された待機理由: ${last}` : "次の処理を確認しています。待機理由の記録はありません。" });
    }
    reasons.sort((a, b) => order.indexOf(a.kind) - order.indexOf(b.kind));
    return { key, title, href, procs: active, reasons, chain: [], beyond: [], affects: [] };
  };

  const make = (key: string, title: string, href: string, run: Run | undefined, reasons: Reason[]) => build(key, title, href, procs(s, run), run, reasons);

  const items: Item[] = [];
  const byIssue = new Map<string, Item>();
  for (const i of s.issues) {
    const r = requests.get(i.requestId);
    const run = s.runs.find((x) => x.id === i.runId);
    const own = asked(open.filter((d) => d.issueId === i.id));
    let item: Item | undefined;
    if (i.status === "running" || (run?.active || []).length) {
      const live = i.status === "running";
      item = make(i.id, i.title, `#work/${i.requestId}`, run, live && run ? [...own, ...stopped(r, run.active.length > 0), ...waits(s, run)] : own);
    } else if (i.status === "todo" && entrusted(r)) {
      const reasons = [...own, ...stopped(r, false)];
      if (i.waitKind === "setup") reasons.push({ kind: "setup", label: "設定の確認が必要", text: i.wait });
      const left = pending(i);
      const lost = left.filter((id) => (issues.get(id)?.status || "withdrawn") === "withdrawn");
      const names = (ids: string[]) => ids.map((id) => `「${issues.get(id)?.title || id}」`).join("");
      if (lost.length) reasons.push({ kind: "broken", label: "先行課題の見直しが必要", text: `先行課題${names(lost)}が取り下げられたため、このままでは始まりません。` });
      if (left.length > lost.length) reasons.push({ kind: "depends", label: "先行待ち", text: `${names(left.filter((id) => !lost.includes(id)))}の完了待ち` });
      item = make(i.id, i.title, `#work/${i.requestId}`, undefined, reasons);
    }
    if (item) {
      items.push(item);
      byIssue.set(i.id, item);
    }
  }
  for (const run of s.activities) {
    if (run.kind === "consult" || (run.endedAt && !run.active.length)) continue;
    const r = requests.get(run.requestId);
    const from = run.messageId ? s.messages.find((m) => m.id === run.messageId) : undefined; // 会話から頼んだ調査か記録
    const title = run.kind === "release" ? "出荷候補" : from?.order?.title || r?.title || label(run.kind);
    const item = make(run.id, `${title}（${label(run.kind)}）`, r ? `#work/${r.id}` : "#work", run, run.endedAt ? [] : [...asked(open.filter((d) => d.runId === run.id)), ...stopped(r, run.active.length > 0), ...waits(s, run)]);
    items.push(from ? { ...item, chat: { on: { kind: from.kind, id: from.targetId }, id: conversationOf(from) } } : item);
  }

  // 整理や照合の実行がまだ無い要求。動いている実行は、上で示している。
  const blocked = new Set<Decision>();
  for (const r of s.requests) {
    const kind = r.plan && !r.planned ? "plan" : "assess";
    if (!entrusted(r) || (kind === "assess" && !r.assess) || s.activities.some((x) => x.requestId === r.id && x.kind === kind && !x.endedAt)) continue;
    if (kind === "assess" && s.issues.some((i) => i.requestId === r.id && (i.status === "todo" || i.status === "running"))) continue;
    const wait = blocking(s, r);
    const reasons = stopped(r, false);
    if (wait.length) {
      const names = wait.slice(0, 2).map((d) => `「${clip(d.proposal?.title || d.question, 40)}」`).join("") + (wait.length > 2 ? `ほか ${wait.length - 2} 件` : "");
      reasons.push({ kind: "decision", label: "要回答", text: `要求の達成の確認が、提案${names}への回答を待っています。`, why: "この要求の課題は終わりましたが、答えていない提案がある間は、達成の確認を始めません。採用すると、その課題が終わった後に確認します。", decision: wait[0] });
      for (const d of wait) blocked.add(d);
    }
    items.push(build(`${kind}:${r.id}`, `${r.title}（${label(kind)}）`, `#work/${r.id}`, [], undefined, reasons));
  }

  // ベンチマークは、実際の仕事とは分けて 1 件ずつ示す。
  for (const b of s.benches || []) {
    if (b.status !== "running") continue;
    const t = b.runs.find((x) => x.outcome === "live");
    const active = (t?.active || []).map((role) => ({ slot: slotOf(role), text: label(role) }));
    const wait = t?.wait || b.wait;
    const reasons: Reason[] = s.settings.paused ? stopped(undefined, active.length > 0) : wait ? [{ kind: "other", label: "待機", text: wait }] : [];
    items.push(build(b.id, `ベンチマーク: ${b.title}`, "#stats", active, undefined, reasons));
  }

  items.push(...talks(s, build));

  // 先行課題のつながり。どこで止まっているかを、離れた先行課題までたどる。
  const near = (i: Issue): string => {
    const item = byIssue.get(i.id);
    if (!item) return i.status === "withdrawn" ? "取り下げ" : "まだ任されていません";
    const why = primary(item);
    const doing = item.procs.length ? `進行中（${item.procs.map((p) => p.text).join("・")}）` : "";
    if (doing && !(why && needsYou(why.kind))) return doing;
    return why ? why.label + (why.kind === "depends" ? `（${why.text}）` : "") : "";
  };
  const link = (i: Issue, text: string): Link => ({ title: i.title, href: `#work/${i.requestId}`, text });
  for (const [id, item] of byIssue) {
    const self = issues.get(id);
    if (self?.status !== "todo") continue;
    const direct = pending(self);
    const seen = new Set([id]);
    const trace = (x: string) => {
      const d = issues.get(x);
      if (!d || seen.has(x)) return;
      seen.add(x);
      pending(d).forEach(trace); // 自分の先行課題を並べ終えてから、自分を並べる
      item.chain.push(link(d, near(d)));
      if (!direct.includes(x)) item.beyond.push(d.title);
      byIssue.get(x)?.affects.push(link(self, item.reasons.find((r) => r.kind === "depends")?.text || ""));
    };
    direct.forEach(trace);
  }

  const first = (i: Item) => primary(i)?.kind || "none";
  const acting = items.filter((i) => needsYou(first(i))).sort((a, b) => order.indexOf(first(a)) - order.indexOf(first(b)));
  const running = items.filter((i) => i.procs.length > 0);
  const held = items.filter((i) => !i.procs.length && !acting.includes(i)).sort((a, b) => order.indexOf(first(a)) - order.indexOf(first(b)));
  const tally = new Map<string, number>();
  for (const i of [...acting, ...held]) {
    const name = primary(i)?.label || "";
    tally.set(name, (tally.get(name) || 0) + 1);
  }
  const busy = new Set([...s.issues.filter((i) => byIssue.has(i.id)).map((i) => i.requestId), ...s.activities.filter((r) => !r.endedAt && r.kind !== "consult").map((r) => r.requestId), ...open.map((d) => d.requestId), ...[...blocked].map((d) => d.requestId)]);
  return {
    items,
    running,
    acting,
    held,
    slots: slotViews(s),
    counts: [...(running.length ? [`進行中 ${running.length} 件`] : []), ...[...tally].map(([k, n]) => `${k} ${n} 件`)],
    proposals: s.decisions.filter((d) => d.status === "open" && d.kind === "proposal" && !blocked.has(d)).length,
    unentrusted: s.requests.filter((r) => r.status === "considering").length,
    idle: s.requests.filter((r) => entrusted(r) && !busy.has(r.id)).length,
  };
}
