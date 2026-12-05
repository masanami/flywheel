// 構造の試作 v4 の動き。v1 の structure.js の後に読む。
// - 上の帯のボタンで「v3 からの変更」の注記を出す・隠す（localStorage に覚える）。
// - おかえりの要約の × で要約を消す。
// - 「?」の補足は 1 つだけ開く。
(() => {
  const key = "fw-proto-v4-notes";
  const btn = document.querySelector(".v3-note-toggle");
  function apply(show) {
    document.body.classList.toggle("v3-hide-notes", !show);
    if (btn) {
      btn.setAttribute("aria-pressed", String(show));
      btn.textContent = `v3 からの変更の注記: ${show ? "出す" : "隠す"}`;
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
