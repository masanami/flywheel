import { LOADING_TEXT } from "../labels.ts";

// 読み込み中の表示。文の既定は枠と各画面で共通の LOADING_TEXT。
export function Loading({ text = LOADING_TEXT }: { text?: string }) {
  return <p className="loading-text">{text}</p>;
}
