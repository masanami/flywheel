// 「対話の欄で伝える」が入力欄へ入れる下書きの文面を作る（文面はここだけで作る）。
// 下書きは送らない。承認するか・答え・額は画面が決めて書かず、人が書き足す。コマンドは入れない。
// 文面の表は docs/features/no-command-guidance.md の「対話の欄に入れる下書き」。

// 題名や要約の中の改行は空白にする（下書きの 1 行が崩れないように）。
export const oneLine = (text: string): string =>
  text.replace(/\s*[\r\n]+\s*/g, " ").trim();

// 題名（要約）を読めないときは、代わりに ID を入れる。
export const nameOrId = (name: string | null | undefined, id: string): string =>
  oneLine(name ?? "") || id;

// 複製したフロー・計画で選べないカスタムのフローを、計画で選べるようにして、と頼む。
export const flowSelectableDraft = (
  displayName: string | null | undefined,
  flowName: string,
): string => `「${nameOrId(displayName, flowName)}」を計画で選べるようにして`;
