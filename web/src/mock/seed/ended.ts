// 偽のデータ（workspace alpha）のうち、終わった課題（完了・取り下げ）の課題。
//
// 課題の種類（状態）ごとにファイルを分け、課題どうしの並びは seed()（../store.ts）の ALPHA_ORDER が決める。
// 新しい課題はこのファイルに足し、ALPHA_ORDER へ id を足す。

import { iso, mk } from "./helpers.ts";
import type { MockChallenge } from "./helpers.ts";

export function alphaEnded(): MockChallenge[] {
  return [
    mk("C-12", "古い設定の削除", "done", {
      priority: "P2",
      version: 6,
      headline: "使われていない設定キーを消す",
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
