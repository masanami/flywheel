// flywheel の文（発言の主 flywheel）が出す、画面内の行き先のリンク。
// 許すのは、その会話のエージェントの「任せた判断」（#/a/<名前>/decisions）だけ。safeHref は http:・https: だけを通すので、
// 対話の欄の Markdown へは呼び出し側が渡す。ほかの行き先・他のエージェントの画面は null（書いてある文字のまま出す）。
export function decisionsHref(
  agentName: string,
  url: string | null | undefined,
): string | null {
  return url === `#/a/${encodeURIComponent(agentName)}/decisions` ? url : null;
}
