// 構造の試作 v5 の動き。v1 の structure.js の後に読む。
// - 上の帯のボタンで「v4 からの変更」の注記を出す・隠す（localStorage に覚える）。
// - おかえりの要約の × で要約を消す。
// - 「?」の補足は 1 つだけ開く。
(() => {
  const key = "fw-proto-v5-notes";
  const btn = document.querySelector(".v3-note-toggle");
  function apply(show) {
    document.body.classList.toggle("v3-hide-notes", !show);
    if (btn) {
      btn.setAttribute("aria-pressed", String(show));
      btn.textContent = `v4 からの変更の注記: ${show ? "出す" : "隠す"}`;
    }
  }
  let show = localStorage.getItem(key) !== "hide";
  apply(show);
  btn?.addEventListener("click", () => {
    show = !show;
    localStorage.setItem(key, show ? "show" : "hide");
    apply(show);
  });
  for (const b of document.querySelectorAll(".v3-close"))
    b.addEventListener("click", () => b.closest(".v3-welcome").remove());
  const helps = document.querySelectorAll(".v4-help");
  for (const h of helps)
    h.addEventListener("toggle", () => {
      if (h.open) for (const o of helps) if (o !== h) o.open = false;
    });
})();

// v5: タスクのフローの図（分岐とやり直しのループ）を手で描く。
// data-done＝通ったステップ、data-now＝今いるステップ、data-edges＝通った道（"from-to" を空白区切り）。
(() => {
  const W = 84, H = 30;
  const nodes = {
    impl: [10, 20, "実装"], qa: [115, 20, "品質検査"], pr: [220, 20, "PR作成"],
    ci: [325, 20, "CI"], review: [430, 20, "レビュー"], done: [535, 20, "完了確認"],
    fix: [220, 100, "修正"], fix2: [430, 100, "指摘対応"],
  };
  // [id, path, ラベル, ラベルの位置]
  const edges = [
    ["impl-qa", "M94 35 H113"], ["qa-pr", "M199 35 H218"], ["pr-ci", "M304 35 H323"],
    ["ci-review", "M409 35 H428"], ["review-done", "M514 35 H533"],
    ["qa-fix", "M170 50 L238 98", "失敗", [214, 70]],
    ["ci-fix", "M350 50 L290 98", "赤", [330, 70]],
    ["fix-qa", "M220 115 H140 V52", "直して再検査", [180, 110]],
    ["review-fix2", "M472 50 V98", "指摘あり", [478, 78]],
    ["fix2-qa", "M472 130 V150 H128 V52", "直して再検査", [300, 162]],
  ];
  const esc = (t) => t.replace(/&/g, "&amp;").replace(/</g, "&lt;");
  document.querySelectorAll(".v5-flow").forEach((el, i) => {
    const done = new Set((el.dataset.done || "").split(/\s+/).filter(Boolean));
    const now = el.dataset.now || "";
    const passed = new Set((el.dataset.edges || "").split(/\s+/).filter(Boolean));
    const mk = `v5a${i}`, mkOn = `v5b${i}`;
    let svg = `<svg viewBox="0 0 630 172" role="img" aria-label="タスクのフロー。今いるステップ: ${esc(nodes[now]?.[2] || "なし")}">`;
    svg += `<defs><marker id="${mk}" viewBox="0 0 8 8" refX="7" refY="4" markerWidth="7" markerHeight="7" orient="auto"><path d="M0 0 L8 4 L0 8z" fill="#c4c4cc"/></marker>`;
    svg += `<marker id="${mkOn}" viewBox="0 0 8 8" refX="7" refY="4" markerWidth="7" markerHeight="7" orient="auto"><path d="M0 0 L8 4 L0 8z" fill="#3f3f4a"/></marker></defs>`;
    for (const [id, d, label, pos] of edges) {
      const on = passed.has(id);
      svg += `<path d="${d}" class="e${on ? " on" : ""}" marker-end="url(#${on ? mkOn : mk})"/>`;
      if (label) svg += `<text x="${pos[0]}" y="${pos[1]}" class="el${on ? " on" : ""}">${label}</text>`;
    }
    for (const [id, [x, y, label]] of Object.entries(nodes)) {
      const cls = id === now ? "now" : done.has(id) ? "done" : "";
      svg += `<g class="n ${cls}"><rect x="${x}" y="${y}" width="${W}" height="${H}" rx="7"/><text x="${x + W / 2}" y="${y + 19}">${label}</text></g>`;
    }
    el.innerHTML = svg + "</svg>";
  });
  // マウスでは重ねると開く（押しても開く）
  if (matchMedia("(hover: hover)").matches)
    document.querySelectorAll(".v5-task > details").forEach((d) => {
      d.addEventListener("mouseenter", () => { d.open = true; });
    });
})();
