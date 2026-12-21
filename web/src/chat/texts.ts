// 対話の欄の文言（受入基準のとおり逐語）。会話が空のときの案内の文は出さない（オーナーの決定 2026-12-08）。
export const CHAT_REPLYING_TEXT = "返事を待っています…";
export const CHAT_ENGINE_MISSING_TEXT = "実行エンジンが見つかりません。";

// 返事の終わり方（state）ごとに欄へ出す文。done は出さない。
export const CHAT_STATE_TEXTS: Record<string, string> = {
  replying: CHAT_REPLYING_TEXT,
  stopped: "止めました。",
  limit:
    "上限に達したので、ここで止まりました。続きは、もう一度送ってください。",
  rate_limited: "利用上限に達しました。時間を置いて、もう一度送ってください。",
  session_lost:
    "前の会話を続けられませんでした。新しい会話として、もう一度送ってください。",
  failed: "返事を作れませんでした。もう一度送れます。",
};

// 返事が進行中の間に送った発言（追加の指示。#1475）。
// 送ってすぐ（まだ読まれていない）の状態ごとの文。
export const CHAT_ADDITION_STATE_TEXTS: Record<string, string> = {
  queued: "送信待ち（いまの返事が終わったら送ります）",
  sent: "送信済み（AI が作業の区切りで読みます）",
};
// 読まれた後の、自分の発言に添える文。返事を始めた発言（空）には出さない。
export const CHAT_DELIVERY_TEXTS: Record<string, string> = {
  steered: "返事の途中で読まれました",
  next: "前の返事の後に読まれました",
  dropped:
    "前の返事が止まったので送っていません。必要なら、もう一度送ってください。",
  unknown:
    "読まれたか確かめられないまま返事が終わりました（送り直していません）。必要なら、もう一度送ってください。",
};
export const CHAT_ADDITION_HINT =
  "返事の途中でも送れます。AI が作業の区切りで読むか、返事が終わってから送ります。";
export const CHAT_ADDITIONS_LABEL = "まだ読まれていない指示";

// 道具の一覧の行の状態。「実行中」は running の行だけに出る。
export const CHAT_ACTIVITY_STATE_TEXTS: Record<string, string> = {
  running: "実行中",
  ok: "成功",
  error: "失敗",
};

// 答えを待っていない確認の結果（問いに答えたときは、問いと答えを出すので、ここには無い）。
export const CHAT_PROMPT_RESULT_TEXTS: Record<string, string> = {
  allowed: "許可しました",
  denied: "断りました",
  expired: "答えられませんでした",
};
export const CHAT_PROMPT_NOT_PENDING_TEXT =
  "この確認は、もう答えを待っていません。";

// 会話の名前の長さの上限（前後の空白を除いたコードポイントの数。サーバと同じ）。
export const CHAT_NAME_LIMIT = 60;
export const CHAT_NAME_LIMIT_TEXT = "60 文字まで";
export const CHAT_NEW_SESSION_NAME_TEXT = "新しい会話(まだ発言なし)";
export const CHAT_SESSION_CURRENT_TEXT = "いまの会話";
export const CHAT_SESSION_JUST_STARTED_TEXT = "始めたばかり";
export const CHAT_TRANSCRIPT_GONE_TEXT = "全文はもう無い";
export const CHAT_RESUME_UNAVAILABLE_TEXT =
  "この会話は全文のファイルが無いので、続けられません。";
export const CHAT_TRANSCRIPT_UNAVAILABLE_TEXT =
  "全文を読めません。Claude Code が古い会話を消した可能性があります。発言と返事は、欄の記録で読めます。";
export const CHAT_TRANSCRIPT_TRUNCATED_TEXT = "長いので、ここで切りました。";
export const CHAT_TRANSCRIPT_KIND_TEXTS: Record<string, string> = {
  owner: "オーナー",
  assistant: "返事",
  tool_use: "道具の使用",
  tool_result: "道具の結果",
};

// 圧縮（/compact。S5）。結果の行の状態ごとの文。失敗の文の理由は呼び出し側が差し込む。
export const CHAT_COMPACT_REPLYING_TEXT = "会話を要約しています…";
export const CHAT_COMPACT_DONE_TEXT =
  "会話を要約しました。このまま同じ会話を続けられます。コンテキストの割合は、次の返事の後に新しくなります。";
export const CHAT_COMPACT_STOPPED_TEXT =
  "要約を止めました。会話はそのまま続けられます。";
export const CHAT_COMPACT_NO_REASON_TEXT = "理由は分かりませんでした。";
export const chatCompactFailedText = (reason: string): string =>
  `会話を要約できませんでした。理由: ${reason === "" ? CHAT_COMPACT_NO_REASON_TEXT : reason} 会話はそのまま続けられます。`;
export const CHAT_COMPACT_NOTHING_TEXT = "要約する会話がまだありません。";
export const CHAT_COMPACT_UNSUPPORTED_TEXT =
  "Codex の会話では /compact を使えません。";

// 結果の行（kind が compact の返事の側）の状態から、欄に出す文を決める。
export function chatCompactResultText(state: string, body: string): string {
  switch (state) {
    case "replying":
      return CHAT_COMPACT_REPLYING_TEXT;
    case "done":
      return CHAT_COMPACT_DONE_TEXT;
    case "stopped":
      return CHAT_COMPACT_STOPPED_TEXT;
    case "session_lost":
      return CHAT_STATE_TEXTS.session_lost as string;
    default:
      // failed・rate_limited・limit。理由は結果の行の本文。
      return chatCompactFailedText(body.trim());
  }
}
