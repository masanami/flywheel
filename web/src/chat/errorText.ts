import { ApiError } from "../api/error.ts";
import { errorMessage } from "../parts/errorMessage.ts";
import { CHAT_ENGINE_MISSING_TEXT } from "./texts.ts";

// 対話の欄の誤りの文。動かす道具が無い（503）ときだけ案内の文にし、ほかは共通の errorMessage に任せる。
export function errorText(e: unknown): string {
  if (e instanceof ApiError && e.status === 503) {
    return CHAT_ENGINE_MISSING_TEXT;
  }
  return errorMessage(e);
}
