import { createContext, useContext } from "react";

// 対話の欄と、画面の中（課題の詳細・タスクの詳細）のつなぎ。
// 枠の外で描かれた画面（単体の試験）では、何もしない既定の値になる。
export interface ChatContextValue {
  // 欄を開き、入力の場所へフォーカスを移す（「この課題について相談する」）。
  // draft を渡すと、選んでいる相手の未送信文へ書き出しとして足す（空なら置き、あれば改行して末尾へ。
  // 末尾に同じ文があれば重ねない）。送信はしない。
  openAndFocus: (draft?: string) => void;
  // タスクの詳細が、開いているタスクの題名を欄へ知らせる（課題は一覧の題名を枠が引く）。
  reportTask: (taskId: string | null, title: string | null) => void;
}

export const ChatContext = createContext<ChatContextValue>({
  openAndFocus: () => {},
  reportTask: () => {},
});

export const useChat = (): ChatContextValue => useContext(ChatContext);
