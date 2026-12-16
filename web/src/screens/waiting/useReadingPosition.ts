import { type RefObject, useEffect, useLayoutEffect, useRef } from "react";

// 開いた項目の見出しを合わせるときの上の余白（px）。
const MARGIN = 8;
const NARROW = "(max-width: 60rem)";

function pageScroller(): HTMLElement {
  return (document.scrollingElement ?? document.documentElement) as HTMLElement;
}

// スクロールする枠。狭い画面ではページ全体、広い画面では本文の枠。
function scrollerOf(list: HTMLElement): HTMLElement {
  const narrow =
    typeof window.matchMedia === "function" &&
    window.matchMedia(NARROW).matches;
  if (narrow) return pageScroller();
  return list.closest<HTMLElement>(".shell-body") ?? pageScroller();
}

function isPage(s: HTMLElement) {
  return s === document.scrollingElement || s === document.documentElement;
}

function range(s: HTMLElement) {
  if (isPage(s)) return { top: 0, bottom: window.innerHeight };
  const r = s.getBoundingClientRect();
  return { top: r.top, bottom: r.bottom };
}

function rowOf(list: HTMLElement, key: string) {
  return Array.from(list.children).find(
    (c): c is HTMLElement =>
      c instanceof HTMLElement && c.dataset.rowKey === key,
  );
}

const headOf = (li: HTMLElement) =>
  li.querySelector<HTMLElement>(":scope > .waiting-head");

const SCROLL_KEYS = new Set([
  "PageUp",
  "PageDown",
  "Home",
  "End",
  "ArrowUp",
  "ArrowDown",
  " ",
]);

// イベントの対象から上へたどって、最初にスクロールできる要素が、いまの枠（または枠の外のページ）か。
function scrollsTheFrame(list: HTMLElement, target: EventTarget | null) {
  const frame = scrollerOf(list);
  let el = target instanceof Element ? target : null;
  while (el && el !== document.documentElement) {
    if (el === frame) return true;
    const style = getComputedStyle(el);
    if (
      /(auto|scroll)/.test(style.overflowY) &&
      el.scrollHeight > el.clientHeight
    )
      return false;
    el = el.parentElement;
  }
  return isPage(frame);
}

function isEditable(t: EventTarget | null) {
  return (
    t instanceof HTMLElement &&
    (t.isContentEditable || /^(INPUT|TEXTAREA|SELECT)$/.test(t.tagName))
  );
}

export interface OpenTarget {
  key: string | null;
  // 開くたびに増える。同じ項目を開き直しても、合わせ直しをやり直すため。
  token: number;
  // 閉じる操作のたびに増える。閉じたときはスクロールを補正しない。
  closes: number;
}

// 「あなた待ち」の読んでいる位置を保つ。
// ・開いた項目の見出しを、スクロールする枠の上部へ合わせる（中身が後から伸びたら合わせ直す。
//   利用者がスクロールしたら以後は合わせ直さない）。
// ・開いている間に一覧の項目が増減したら、基準の項目の見出しの画面上の位置が同じになるよう直す。
// 自分のスクロールは、利用者の入力のイベント（wheel・touchmove・キー・スクロールバーの押下）と
// 区別するので、取り違えない。
export function useReadingPosition(
  listRef: RefObject<HTMLElement | null>,
  open: ReadonlySet<string>,
  target: OpenTarget,
) {
  const st = useRef({
    userScrolled: false,
    token: target.token,
    closes: target.closes,
    skipNext: false,
    // 直近に測った基準の項目の見出しの位置（スクロール・描画・大きさの変化のたびに測り直す）。
    anchor: null as { key: string; top: number } | null,
  });

  const pickAnchor = (): { key: string; top: number } | null => {
    const list = listRef.current;
    if (!list || open.size === 0) return null;
    const view = range(scrollerOf(list));
    let found: { key: string; top: number } | null = null;
    for (const li of Array.from(list.children)) {
      if (!(li instanceof HTMLElement)) continue;
      const key = li.dataset.rowKey;
      if (!key || !open.has(key)) continue;
      const r = li.getBoundingClientRect();
      if (r.bottom > view.top && r.top < view.bottom) {
        const head = headOf(li);
        if (head) {
          found = { key, top: head.getBoundingClientRect().top };
          break;
        }
      }
    }
    if (found) return found;
    const keep = target.key && open.has(target.key) ? target.key : null;
    const li = keep ? rowOf(list, keep) : undefined;
    const head = li ? headOf(li) : null;
    return keep && head
      ? { key: keep, top: head.getBoundingClientRect().top }
      : null;
  };

  const align = (key: string) => {
    const list = listRef.current;
    const li = list ? rowOf(list, key) : undefined;
    const head = li ? headOf(li) : null;
    if (!list || !head) return;
    const s = scrollerOf(list);
    const delta = head.getBoundingClientRect().top - range(s).top - MARGIN;
    if (Math.abs(delta) >= 1) s.scrollTop += delta;
  };

  // 基準の項目の見出しが前回の位置からずれていたら、スクロール位置で打ち消す。
  const compensate = () => {
    const list = listRef.current;
    const a = st.current.anchor;
    if (!list || !a || !open.has(a.key)) return;
    const li = rowOf(list, a.key);
    const head = li ? headOf(li) : null;
    if (!head) return;
    const delta = head.getBoundingClientRect().top - a.top;
    if (Math.abs(delta) >= 1) scrollerOf(list).scrollTop += delta;
  };

  const latest = useRef({ pickAnchor, align, compensate });
  latest.current = { pickAnchor, align, compensate };

  useLayoutEffect(() => {
    const s = st.current;
    const list = listRef.current;
    if (!list) return;
    if (s.token !== target.token) {
      s.token = target.token;
      s.userScrolled = false;
      if (target.key) align(target.key);
    } else if (s.closes !== target.closes) {
      // 閉じたときはスクロールしない。以後の大きさの変化の 1 回も補正しない。
      s.skipNext = true;
    } else {
      compensate();
    }
    s.closes = target.closes;
    s.anchor = pickAnchor();
  });

  // 利用者の入力と、スクロールのたびの基準の記録。
  useEffect(() => {
    const s = st.current;
    const user = (e?: Event) => {
      const list = listRef.current;
      if (list && e && !scrollsTheFrame(list, e.target)) return;
      s.userScrolled = true;
    };
    const key = (e: KeyboardEvent) => {
      if (!SCROLL_KEYS.has(e.key) || isEditable(e.target)) return;
      // フォーカスがどこにも無い（対象が body・html）ときは、ブラウザが最後に押した場所の枠を送る。
      // 対象から枠をたどれないので、枠への操作とみなす。
      if (e.target === document.body || e.target === document.documentElement)
        s.userScrolled = true;
      else user(e);
    };
    const press = (e: Event) => {
      const list = listRef.current;
      if (
        list &&
        (e.target === scrollerOf(list) || e.target === document.documentElement)
      )
        s.userScrolled = true;
    };
    const scrolled = () => {
      s.anchor = latest.current.pickAnchor();
    };
    document.addEventListener("scroll", scrolled, true);
    document.addEventListener("wheel", user, { passive: true, capture: true });
    document.addEventListener("touchmove", user, {
      passive: true,
      capture: true,
    });
    document.addEventListener("keydown", key, true);
    document.addEventListener("mousedown", press, true);
    return () => {
      document.removeEventListener("scroll", scrolled, true);
      document.removeEventListener("wheel", user, true);
      document.removeEventListener("touchmove", user, true);
      document.removeEventListener("keydown", key, true);
      document.removeEventListener("mousedown", press, true);
    };
  }, [listRef]);

  // 画面の大きさが変わったとき（開いた項目の中身が後から伸びた・上の項目や知らせが増減した）。
  // 利用者がまだスクロールしていなければ、最後に開いた項目の見出しを上部へ合わせ直す。
  // スクロールした後は、基準の項目の位置を保つだけ。
  // biome-ignore lint/correctness/useExhaustiveDependencies: token は開き直しで観測をつなぎ直すための印
  useEffect(() => {
    const root = listRef.current?.closest(".waiting-screen");
    const key = target.key;
    if (!root || typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(() => {
      const s = st.current;
      if (s.skipNext) s.skipNext = false;
      else if (key && !s.userScrolled) latest.current.align(key);
      else latest.current.compensate();
      s.anchor = latest.current.pickAnchor();
    });
    observer.observe(root);
    return () => observer.disconnect();
  }, [listRef, target.key, target.token]);
}
