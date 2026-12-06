// 偽のデータ（workspace alpha）のうち、分類待ち・分類済み（まだ計画の承認に進んでいない）の課題。
//
// 課題の種類（状態）ごとにファイルを分け、課題どうしの並びは seed()（../store.ts）の ALPHA_ORDER が決める。
// 新しい課題はこのファイルに足し、ALPHA_ORDER へ id を足す。
import type {
  Approval,
  Card,
  DirectCompletion,
  Hold,
  Requirement,
  SliceSplit,
  SpecDraft,
} from "../../api/types.gen.ts";
import {
  LONG,
  NO_STAGES,
  iso,
  mk,
  op,
  plan,
  run,
  taskHold,
} from "./helpers.ts";
import type { MockChallenge } from "./helpers.ts";

export function alphaUnstarted(): MockChallenge[] {
  return [
    mk("C-1", "ログイン画面の文言を直す", "unclassified", {
      description: "ボタンの文言が「送信」のままになっている。",
      urgency: "低",
    }),
    mk("C-2", "検索 API にページングを足す", "classified", {
      priority: "P1",
      urgency: "中",
      description: "一覧が 1000 件を超えると遅い。",
      done_criteria: "page と per_page を受け取り、合計件数を返す。",
      headline: "検索 API をページングで返せるようにする",
      context:
        "全体計画の「一覧の高速化」の最初の段。後の無限スクロールがこの API に乗る。",
    }),
    mk("C-15", "ビルドと配布の改善", "classified", {
      priority: "P2",
      headline: "ビルドを速くし、配布を手順書なしで回せるようにする",
      context:
        "開発の待ち時間を減らす計画の土台。検索 API のページング（C-2）の配布もここで整えた手順に乗る。",
    }),
    mk("C-16", "依存のキャッシュ", "classified", {
      priority: "P4",
      headline: "依存の取得を毎回やり直さない",
      context: "ビルドの高速化のうち、取得の待ちを削る部分。",
    }),
    // 先行が終わるのを待つ後続（依存の後続は、先行が完了するまで分類済か計画の承認待ちに留まる）
    mk("C-18", "旧テーブルの削除", "classified", {
      priority: "P2",
      headline: "移行が済んだ旧テーブルを消す",
    }),
    mk("C-19", "配布手順の更新", "classified", {
      priority: "P2",
      headline: "新しいビルドの成果物を出す手順に書き換える",
    }),
    // 分類待ち・計画待ちの課題。C-23 → C-24 は依存でつながる 2 件。優先度が P0 の C-25 は、ほかとつながらない 1 件
    mk("C-23", "エラーページの文言の見直し", "unclassified", {
      priority: "P3",
      urgency: "低",
      description: "404 と 500 のページの文言がそっけない。",
    }),
    mk("C-24", "CSV 出力の文字コードの指定", "classified", {
      priority: "P2",
      headline: "出力時に文字コードを選べるようにする",
    }),
    // C-1 の子（C-2 から見て孫）。C-2 は実施中の C-5 から依存で 2 段先（C-5 → C-19 → C-2）。
    // 注目は推移的なので、注目に当たらない子 C-1・孫 C-27 も前に出る
    mk("C-27", "ログイン画面の文言の翻訳", "unclassified", {
      headline: "英語の文言も同じ言い回しにそろえる",
    }),
    mk("C-25", "決済 API の障害の一次対応", "unclassified", {
      priority: "P0",
      urgency: "高",
      description: "決済 API が断続的に 500 を返している。",
    }),
    mk("C-32", "旧形式の読み込みを外す", "classified", {
      priority: "P1",
      headline: "v4 の読み込みの経路を消し、v5 だけを読む",
    }),
  ];
}
