import { ApiError } from "../api/error.ts";
import { errorMessage } from "../parts/errorMessage.ts";
import {
  CHAT_COMPACT_NOTHING_TEXT,
  CHAT_COMPACT_UNSUPPORTED_TEXT,
  CHAT_ENGINE_MISSING_TEXT,
} from "./texts.ts";

// 対話の欄の誤りの文。動かす道具が無い（503）ときだけ案内の文にし、ほかは共通の errorMessage に任せる。
export function errorText(e: unknown): string {
  if (e instanceof ApiError && e.status === 503) {
    return CHAT_ENGINE_MISSING_TEXT;
  }
  return errorMessage(e);
}

// 圧縮（/compact）を断られたときの文。会話が無い・Codex の会話は専用の文、ほかはいまの発言と同じ出し方。
export function compactErrorText(e: unknown): string {
  if (e instanceof ApiError && e.code === "chat_nothing_to_compact")
    return CHAT_COMPACT_NOTHING_TEXT;
  if (e instanceof ApiError && e.code === "chat_compact_unsupported")
    return CHAT_COMPACT_UNSUPPORTED_TEXT;
  return errorText(e);
}
