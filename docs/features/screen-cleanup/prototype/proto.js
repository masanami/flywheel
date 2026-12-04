// 試作の切り替え（素の JS）。
// 表示は 3 つ: now＝いま（削る所に印）／after＝削った後／tbd＝迷っている項目。
// 画面の中の切り替え（例の課題・ツリー／経緯／計画の本文など）は data-v（ボタン）と data-vb（中身）で行う。
(() => {
  const KEY = "proto-1518-mode";
  const MODES = ["now", "after", "tbd"];

  // 札を差し込む
  const tagText = (el, cls) => {
    if (cls === "del") return el.dataset.tagDel || "削る";
    if (cls === "move") return "削る（通知へ移す）";
    if (cls === "add") return el.dataset.tagAdd || "足す";
    if (cls === "tbd") return `迷う${el.dataset.tbd ? `: ${el.dataset.tbd}` : ""}`;
    if (cls === "ex") return "例の値";
    return "";
  };
  const host = (el) => {
    if (el.tagName === "TR") return el.querySelector("td,th") || el;
    if (el.tagName === "UL" || el.tagName === "OL")
      return el.querySelector(":scope > li") || null;
    if (el.tagName === "TABLE") return el.querySelector("td,th") || null;
    if (el.tagName === "DIV" && el.querySelector(":scope > dt"))
      return el.querySelector(":scope > dt");
    return el;
  };
  for (const cls of ["del", "move", "add", "tbd", "ex"]) {
    for (const el of document.querySelectorAll(`.${cls}`)) {
      if (el.dataset.notag !== undefined) continue;
      const h = host(el);
      const t = document.createElement("span");
      t.className = `tag tag-${cls === "move" ? "del" : cls}`;
      t.textContent = tagText(el, cls);
      if (h === null) el.before(t);
      else h.prepend(t);
    }
  }

  // 画面の中の切り替え
  const groups = new Map();
  for (const b of document.querySelectorAll("[data-v]")) {
    const [g] = b.dataset.v.split(":");
    if (!groups.has(g)) groups.set(g, []);
    groups.get(g).push(b);
    b.addEventListener("click", (e) => {
      e.preventDefault();
      pick(b.dataset.v);
    });
  }
  function pick(v) {
    const [g] = v.split(":");
    for (const b of groups.get(g) || []) {
      const on = b.dataset.v === v;
      if (b.tagName === "A") {
        if (on) b.setAttribute("aria-current", "page");
        else b.removeAttribute("aria-current");
      } else b.setAttribute("aria-pressed", String(on));
    }
    for (const el of document.querySelectorAll("[data-vb]")) {
      const vs = el.dataset.vb.split(" ");
      if (vs.some((x) => x.startsWith(`${g}:`))) el.hidden = !vs.includes(v);
    }
  }
  const visible = (el) => el.offsetParent !== null || el.getClientRects().length > 0;
  function fixGroups() {
    for (const [, bs] of groups) {
      const cur =
        bs.find(
          (b) =>
            b.getAttribute("aria-pressed") === "true" ||
            b.getAttribute("aria-current") === "page",
        ) || null;
      if (cur && visible(cur)) continue;
      const first = bs.find(visible);
      if (first) pick(first.dataset.v);
    }
  }
  for (const [, bs] of groups) {
    const d = bs.find((b) => b.dataset.default !== undefined) || bs[0];
    pick(d.dataset.v);
  }

  // 表示の切り替え
  function setMode(m) {
    if (!MODES.includes(m)) m = "now";
    document.body.dataset.mode = m;
    for (const b of document.querySelectorAll("[data-mode-btn]"))
      b.setAttribute("aria-pressed", String(b.dataset.modeBtn === m));
    try {
      sessionStorage.setItem(KEY, m);
    } catch {}
    fixGroups();
  }
  for (const b of document.querySelectorAll("[data-mode-btn]"))
    b.addEventListener("click", () => setMode(b.dataset.modeBtn));
  const q = new URLSearchParams(location.search);
  let start = q.get("mode");
  if (!start) {
    try {
      start = sessionStorage.getItem(KEY);
    } catch {}
  }
  setMode(start || "now");
  if (q.get("c")) pick(`c:${q.get("c")}`);
  // 実物と同じく、対話の記録は最新（下）を見せる
  for (const log of document.querySelectorAll(".chat-log")) log.scrollTop = log.scrollHeight;
})();
