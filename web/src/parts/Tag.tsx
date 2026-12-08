import type { HTMLAttributes, ReactNode } from "react";

// 札（小さな印）の色の種類。無色・人の番・AI・動いている（実際に動いているときだけ）・誤り・
// 停止（人の番でも AI の番でもなく止まっている）・不明（状態を読めない）・完了確認（あなたが確かめる番）。
export const TAG_TONES = [
  "plain",
  "human",
  "ai",
  "live",
  "error",
  "stopped",
  "unknown",
  "confirm",
] as const;
export type TagTone = (typeof TAG_TONES)[number];

// 札の部品。形は .tag、色は tone（data-tone）で決める。className には画面ごとの名前
// （試験が使う .status-pill・.waiting-kind など）と、置き場所に固有の調整を載せる。
export function Tag({
  tone = "plain",
  className,
  children,
  ...rest
}: {
  tone?: TagTone;
  className?: string;
  children: ReactNode;
} & Omit<HTMLAttributes<HTMLSpanElement>, "className" | "children">) {
  return (
    <span
      {...rest}
      className={className ? `tag ${className}` : "tag"}
      data-tone={tone}
    >
      {children}
    </span>
  );
}
