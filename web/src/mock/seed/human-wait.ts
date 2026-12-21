// 偽のデータ（workspace alpha）のうち、対応待ちの課題。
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

export function alphaHumanWait(): MockChallenge[] {
  return [
    mk("C-8", "移行スクリプトの失敗調査", "awaiting_human", {
      priority: "P1",
      headline: "旧テーブルの移行が 3 割で止まる原因を突き止める",
      version: 2,
      holds: [
        {
          hold_id: "H-1",
          scope: "challenge",
          answer: null,
          answer_option: null,
          answered_at: null,
          answered_by: null,
          answered_channel: null,
          answered_verification: null,
          closed_at: null,
          relay_quote: null,
          relay_session: null,
          replan: false,
          note_undelivered: false,
          from_status: "in_progress",
          from_status_label: "進行中",
          kind: "human",
          // 画面のボタンで答えられる選択肢（ボタンの回答の画面の通しの試験が使う）。
          check: "seed-h1",
          options: [
            {
              id: "include",
              label: "含める",
              description: "3 万件増えます",
              button: true,
            },
            {
              id: "exclude",
              label: "含めない",
              description: "",
              button: true,
            },
            {
              id: "talk",
              label: "別の方法で決める",
              description: "",
              button: false,
            },
          ],
          question:
            "旧テーブルの deleted_at が NULL の行を移行対象に含めてよいですか？ 含めると 3 万件増えます。",
          raised_at: iso(90),
          run_id: null,
          stop_kind: null,
          supervisor_findings: null,
          supervisor_recommendation: null,
          supervisor_state: null,
          task_id: null,
        },
      ],
    }),
  ];
}

// 下書きづくりの問いの保留を持つ課題（下書きづくりの保留の画面の通しの試験が使う）。
export function specQuestionChallenge(): MockChallenge {
  const holdId = "H-1";
  const option = (id: string, label: string) => ({
    id,
    label,
    description: "",
    button: true,
  });
  return mk("C-4", "予約の取り消しを足す", "awaiting_human", {
    priority: "P1",
    headline: "利用者が自分で予約を取り消せるようにする",
    specBody: "# 予約の取り消しの仕様\n\n利用者が自分で予約を取り消せる。",
    specDraft: {
      answers: [
        {
          kind: "answer",
          attempt: 1,
          question: "取り消した記録は、どの表に残しますか",
          title: null,
          choice_name: null,
          choice_effect: null,
          answer: "いまの作業ログに残す",
          by: "supervisor",
          basis: [{ path: "docs/architecture.md", locator: "作業ログの節" }],
        },
      ],
      attempts: 1,
      base_path: null,
      hold_id: holdId,
      hold_reason: "spec_question",
      max_attempts: 3,
      path: ".flywheel/specs/c-4.md",
      questions: [
        {
          question: "取り消しは、実行中の処理にも効かせますか",
          options: [
            { label: "実行中にも効かせる" },
            { label: "待ちの処理だけ" },
          ],
          recommended: 1,
          reason: "課題の説明が、すぐ止めたいと書いているため",
          title: null,
          owner_text: null,
          owner_text_unused_reason: null,
        },
        {
          question: "取り消した予約の枠は、すぐ空きに戻しますか",
          options: [
            { label: "すぐ空きに戻す" },
            { label: "確認の後に空きに戻す" },
            { label: "空きには戻さない" },
          ],
          recommended: 2,
          reason: "取り消しの取り違えを後から直せるようにするため",
          title: null,
          owner_text: null,
          owner_text_unused_reason: null,
        },
        {
          question: "取り消しの知らせは、誰に送りますか",
          options: [
            { label: "予約した本人だけ" },
            { label: "店舗の担当者にも" },
          ],
          recommended: 2,
          reason: "店舗の側が空きの変わりに気付けるようにするため",
          title: null,
          owner_text: null,
          owner_text_unused_reason: null,
        },
        {
          question: "取り消せる期限は、いつまでにしますか",
          options: [
            { label: "予約の前日まで" },
            { label: "予約の 2 時間前まで" },
            { label: "期限は設けない" },
          ],
          recommended: 1,
          reason: "課題の説明に期限の指定が無く、いちばん広く取り消せるため",
          title: null,
          owner_text: null,
          owner_text_unused_reason: null,
        },
      ],
      reason: "新しい機能で、複数のタスクに分かれる",
      repo: "app",
      state: "awaiting_owner",
    },
    holds: [
      {
        hold_id: holdId,
        scope: "challenge",
        answer: null,
        answer_option: null,
        answered_at: null,
        answered_by: null,
        answered_channel: null,
        answered_verification: null,
        closed_at: null,
        relay_quote: null,
        relay_session: null,
        replan: false,
        note_undelivered: false,
        from_status: "classified",
        from_status_label: "分類済",
        kind: "human",
        check: "seed-spec-h1",
        options: [
          option("answer", "推奨のまま進める"),
          option("proceed", "いまの下書きで計画へ進む"),
          option("skip", "仕様の文書なしで計画する"),
        ],
        question: "仕様の下書きに、決めないと進まない問いが 4 件残りました。",
        raised_at: iso(20),
        run_id: null,
        stop_kind: null,
        supervisor_findings: null,
        supervisor_recommendation: null,
        supervisor_state: null,
        task_id: null,
      },
    ],
  });
}

// 区切りを分ける保留を持つ課題（問いの保留の課題の保留を元に、問いと選択肢を変える）。
export function sliceSplitChallenge(): MockChallenge {
  const option = (id: string, label: string) => ({
    id,
    label,
    description: "",
    button: true,
  });
  const slice = (title: string, depends_on: number[]) => ({
    context: "通知の機能の一部",
    depends_on,
    headline: title,
    repo: "app",
    scope: `${title}だけをやる`,
    summary: `${title}ための区切り`,
    title,
  });
  return mk("C-7", "通知をまとめて受け取れるようにする", "awaiting_human", {
    priority: "P1",
    sliceSplit: {
      evidence_path: ".flywheel/requirements/split-C-7.md",
      hold_id: "H-1",
      reason: "設定と送信は、それぞれ単独で出荷できる",
      slices: [
        slice("通知の設定を保存する", []),
        slice("通知をまとめて送る", [1]),
      ],
      state: "awaiting_owner",
    },
    holds: specQuestionChallenge().holds.map((h) => ({
      ...h,
      check: "seed-split-h1",
      question: "この課題は、区切り 1 つに収まらないと見ました。",
      options: [
        option("split", "この案で分ける"),
        option("single", "分けずに 1 つの課題で進める"),
      ],
    })),
  });
}

// 下書きづくりの失敗の保留を持つ課題（問いの保留の課題を元に、理由・回数・選択肢を変える）。
export function specFailedChallenge(): MockChallenge {
  const base = specQuestionChallenge();
  return {
    ...base,
    c: { ...base.c, id: "C-5", title: "予約の変更を足す" },
    specBody: undefined,
    specDraft: base.specDraft && {
      ...base.specDraft,
      answers: [],
      hold_reason: "spec_failed",
      path: ".flywheel/specs/c-5.md",
      questions: [],
    },
    holds: base.holds.map((h) => ({
      ...h,
      check: "seed-spec-failed",
      question: "仕様の下書きづくりが失敗しました。",
      options: [
        { id: "retry", label: "やり直す", description: "", button: true },
        ...h.options.filter((o) => o.id !== "answer"),
      ],
    })),
  };
}

// 回数の上限の保留と、下書きづくりでない保留を 1 つずつ持つ課題。
export function specAttemptLimitChallenge(): MockChallenge {
  const base = specQuestionChallenge();
  const [spec] = base.holds as [Hold];
  return {
    ...base,
    c: { ...base.c, id: "C-6", title: "予約の通知を足す" },
    specDraft: base.specDraft && {
      ...base.specDraft,
      attempts: 3,
      hold_id: "H-2",
      hold_reason: "spec_attempt_limit",
      path: ".flywheel/specs/c-6.md",
    },
    holds: [
      {
        ...spec,
        check: undefined,
        options: [],
        question: "通知の送り先はどこにしますか。",
      },
      {
        ...spec,
        hold_id: "H-2",
        check: "seed-spec-limit",
        question: "仕様の下書きづくりが、回数の上限に達しました。",
        options: spec.options.filter((o) => o.id !== "answer"),
      },
    ],
  };
}
