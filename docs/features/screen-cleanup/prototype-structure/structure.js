// 構造の試作の動き（素の JS）。
// - .ex に「例の値」の札を差し込む。
// - data-v（ボタン）と data-vb（中身）で画面の中の表示を切り替える。?state=<値> で初めの表示を選べる。
// - 通知の × で通知を消す。
(() => {
  for (const el of document.querySelectorAll(".ex")) {
    if (el.dataset.notag !== undefined) continue;
    const t = document.createElement("span");
    t.className = "tag tag-ex";
    t.textContent = "例の値";
    const h = el.tagName === "UL" || el.tagName === "OL" ? el.querySelector(":scope > li") : el;
    (h || el).prepend(t);
  }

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
    for (const b of groups.get(g) || []) b.setAttribute("aria-pressed", String(b.dataset.v === v));
    for (const el of document.querySelectorAll("[data-vb]")) {
      const vs = el.dataset.vb.split(" ");
      if (vs.some((x) => x.startsWith(`${g}:`))) el.hidden = !vs.includes(v);
    }
  }
  for (const [, bs] of groups) pick((bs.find((b) => b.dataset.default !== undefined) || bs[0]).dataset.v);
  const q = new URLSearchParams(location.search);
  if (q.get("state")) pick(`state:${q.get("state")}`);

  for (const b of document.querySelectorAll(".st-toast button"))
    b.addEventListener("click", () => b.closest(".st-toast").remove());
  for (const log of document.querySelectorAll(".chat-log")) log.scrollTop = log.scrollHeight;
})();
