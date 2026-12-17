import { useRef } from "react";

// 読み直した内容から消えても、送っている間と ✓ の間（active の鍵）は、最後に見た写しを同じ位置に残す。
// 位置は、最後に出した並びの中で直前にあったものの後ろ（無ければ先頭）。写しは画面のメモリだけに持つ。
export function useKeptList<T>(
  items: readonly T[],
  keyOf: (item: T) => string,
  active: readonly string[],
): T[] {
  const copies = useRef(new Map<string, T>());
  const order = useRef<string[]>([]);
  // 送っている間と ✓ の間の写しは、同じ ID の更新で上書きしない（確かめの箱などを保つ）。
  for (const item of items) {
    const k = keyOf(item);
    if (!(active.includes(k) && copies.current.has(k)))
      copies.current.set(k, item);
  }
  const keys = items.map(keyOf);
  const out = [...keys];
  for (const k of active) {
    if (out.includes(k) || !copies.current.has(k)) continue;
    const at = order.current.indexOf(k);
    let insertAfter = -1;
    for (let i = at - 1; i >= 0; i--) {
      const j = out.indexOf(order.current[i] as string);
      if (j >= 0) {
        insertAfter = j;
        break;
      }
    }
    out.splice(insertAfter + 1, 0, k);
  }
  order.current = out;
  for (const k of [...copies.current.keys()]) {
    if (!out.includes(k)) copies.current.delete(k);
  }
  return out.map((k) => copies.current.get(k) as T);
}
