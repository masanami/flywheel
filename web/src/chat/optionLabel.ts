// 選択肢の見出しの末尾に付いた推奨の印（「(Recommended)」「（推奨）」）を、見出しの文と札に分ける。
// 表示だけの処理で、実行エンジンへ返す答えは元の見出しのまま。末尾でない同じ文字は見出しの一部として残す。
const RECOMMENDED_MARK = /\s*(?:\(Recommended\)|（推奨）)\s*$/;

export interface OptionLabelParts {
  text: string;
  recommended: boolean;
}

export function splitRecommended(label: string): OptionLabelParts {
  const text = label.replace(RECOMMENDED_MARK, "");
  // 印だけの見出しは、空にせずそのまま出す
  if (text === label || text === "") return { text: label, recommended: false };
  return { text, recommended: true };
}
