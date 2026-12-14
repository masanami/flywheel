import { useEffect } from "react";
import type { Draft } from "./editModel.ts";
import { DISCARD_CONFIRM_TEXT } from "./words.ts";

// 保存していない直しの置き場（フローごと）。別のフローへ移って画面が作り直されても、移るのを取りやめたとき（ブラウザの戻る・進む）に
// 直しを戻せるよう、画面の外に持つ。捨てると決めたとき・保存できたときに消す。
const kept = new Map<string, { draft: Draft; editing: boolean }>();
export const rememberDraft = (
  key: string,
  value: { draft: Draft; editing: boolean } | null,
): void => {
  if (value === null) kept.delete(key);
  else kept.set(key, value);
};
export const recallDraft = (key: string) => kept.get(key) ?? null;
export const clearDrafts = (): void => kept.clear();

let restoring = false;
// ブラウザの戻る・進む・手で打った URL の変更。ハッシュの移動は止められないので、直しがあれば確かめ、
// 捨てないなら元の URL へ戻す（直しは置き場に残してあるので、戻った画面が取り戻す）。
if (typeof window !== "undefined") {
  window.addEventListener("hashchange", (ev) => {
    if (restoring) {
      restoring = false;
      return;
    }
    if (kept.size === 0) return;
    if (window.confirm(DISCARD_CONFIRM_TEXT)) {
      kept.clear();
      return;
    }
    restoring = true;
    window.location.replace(ev.oldURL);
  });
}

// 保存していない直しがあるとき、ページ内のリンク・画面のタブを押す前に、捨ててよいかを確かめる。
// 「捨てない」を選べば、移らない（リンクの移動を止める）。ブラウザを閉じる・更新するときは、ブラウザの確かめに任せる。
export function useLeaveGuard(dirty: boolean): void {
  useEffect(() => {
    if (!dirty) return;
    const onClick = (ev: MouseEvent) => {
      const el = ev.target instanceof Element ? ev.target : null;
      if (!el) return;
      const link = el.closest("a[href^='#/']");
      const tab = el.closest("[role='tab'][id^='flow-tab-']");
      if (!link && !tab) return;
      if (tab?.getAttribute("aria-selected") === "true") return;
      if (link && link.getAttribute("href") === window.location.hash) return;
      if (window.confirm(DISCARD_CONFIRM_TEXT)) {
        kept.clear();
        return;
      }
      ev.preventDefault();
      ev.stopPropagation();
    };
    const onUnload = (ev: BeforeUnloadEvent) => {
      ev.preventDefault();
    };
    document.addEventListener("click", onClick, true);
    window.addEventListener("beforeunload", onUnload);
    return () => {
      document.removeEventListener("click", onClick, true);
      window.removeEventListener("beforeunload", onUnload);
    };
  }, [dirty]);
}
