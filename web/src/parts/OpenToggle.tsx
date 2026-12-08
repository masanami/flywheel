import type { ButtonHTMLAttributes } from "react";
import { CLOSE_LABEL, OPEN_LABEL } from "../labels.ts";

// 行の中の開く／閉じるのボタン（あなた待ちの行・課題の詳細の計画・仕様の文書）。
// 見た目は .open-toggle の 1 か所（試作 v8 の開閉の ▸／▾ と、札と同じ高さの控えめなボタン）。
// 開閉の印は語の外（CSS の ::before）に置くので、ボタンの語は「開く」「閉じる」などのまま。
export function OpenToggle({
  open,
  onToggle,
  openLabel = OPEN_LABEL,
  closeLabel = CLOSE_LABEL,
  className,
  ...rest
}: {
  open: boolean;
  onToggle: () => void;
  openLabel?: string;
  closeLabel?: string;
  className?: string;
} & Omit<
  ButtonHTMLAttributes<HTMLButtonElement>,
  "type" | "onClick" | "className" | "children" | "aria-expanded"
>) {
  return (
    <button
      {...rest}
      type="button"
      className={className ? `open-toggle ${className}` : "open-toggle"}
      aria-expanded={open}
      onClick={onToggle}
    >
      {open ? closeLabel : openLabel}
    </button>
  );
}
