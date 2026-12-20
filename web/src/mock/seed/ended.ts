// 偽のデータ（workspace alpha）のうち、終わった課題（完了・取り下げ）の課題。
//
// 課題の種類（状態）ごとにファイルを分け、課題どうしの並びは seed()（../store.ts）の ALPHA_ORDER が決める。
// 新しい課題はこのファイルに足し、ALPHA_ORDER へ id を足す。

import type { Approval } from "../../api/types.gen.ts";
import { iso, mk } from "./helpers.ts";
import type { MockChallenge } from "./helpers.ts";

// 人が完了を承認した記録（アンケートの偽の課題が使う）。
const approvalOf = (id: string, kind: string): Approval => ({
  actor: "masami",
  channel: "ui",
  decided_at: iso(60),
  decision: "approved",
  id,
  kind,
  merge_in_verified_head: null,
  operation_id: null,
  reason: null,
  rejected_fields: null,
  relay_quote: null,
  relay_session: null,
  superseded_at: null,
  superseded_by: null,
  superseded_reason: null,
  target_version: 4,
  verification: "none",
});

export function alphaEnded(): MockChallenge[] {
  return [
    mk("C-12", "古い設定の削除", "done", {
      priority: "P2",
      version: 6,
      headline: "使われていない設定キーを消す",
    }),
    // 完了の承認のアンケート: 答えのある完了の課題（人が承認した。理由つき）・答えの無い完了の課題・flywheel が自動で完了させた課題
    // （承認の記録が無い）。固定の ID は既存の課題（C-1〜C-40）と重ならない。
    mk("C-91", "検索の並び順を直す", "done", {
      priority: "P2",
      version: 5,
      headline: "検索結果を更新日の新しい順にそろえる",
      approvals: [approvalOf("AP-91", "completion")],
      survey: {
        answer: "fair",
        answered_at: iso(40),
        reason: "not_enough",
        updated_at: iso(40),
      },
    }),
    mk("C-92", "通知メールの文言を直す", "done", {
      priority: "P3",
      version: 5,
      headline: "通知メールの宛名の書き方をそろえる",
      approvals: [approvalOf("AP-92", "completion")],
    }),
    mk("C-93", "古い一時ファイルの掃除", "done", {
      priority: "P3",
      version: 4,
      headline: "使い終えた一時ファイルを消す（flywheel が自動で完了させた）",
    }),
    // 取り下げた課題。動いている課題（C-18）の前提
    mk("C-21", "旧テーブルの参照元の洗い出し", "withdrawn", {
      priority: "P2",
      headline: "別の調査で済んだので取り下げた",
    }),
    // 何ともつながらない完了の課題。課題の画面では、「完了した課題を開く」を押すまで出ない
    mk("C-22", "ログ出力の整理", "done", {
      priority: "P3",
      version: 4,
      headline: "不要なログ出力を削った",
    }),
  ];
}

// 要求の記録を指す、完了した区切りの課題（同じ要求の課題が残っているので、要求は解決の前）。
export function requirementChallenge(): MockChallenge {
  return mk("C-8", "書き出しの期間を指定する", "done", {
    requirement: {
      challenges: [
        { id: "C-4", status: "awaiting_human", title: "予約の取り消しを足す" },
        { id: "C-8", status: "done", title: "書き出しの期間を指定する" },
      ],
      chat_session: null,
      created_at: iso(500),
      evidence_path: ".flywheel/requirements/split-C-10.md",
      external_key: "example/app#41",
      has_request_document: false,
      id: "RQ-1",
      origin: "issue",
      origin_challenge_id: "C-10",
      resolved_at: null,
      title: "書き出しを使いやすくする",
      url: "https://github.com/example/app/issues/41",
    },
  });
}
