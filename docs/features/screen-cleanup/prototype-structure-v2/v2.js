// 構造の試作 v2 の動き。v1 の structure.js の後に読む。
// - 上の帯のボタンで「v1 からの変更」の注記を出す・隠す（localStorage に覚える）。
// - おかえりの要約の × で要約を消す。
(() => {
  const key = "fw-proto-v2-notes";
  const btn = document.querySelector(".v2-note-toggle");
  function apply(show) {
    document.body.classList.toggle("v2-hide-notes", !show);
    if (btn) {
      btn.setAttribute("aria-pressed", String(show));
      btn.textContent = `v1 からの変更の注記: ${show ? "出す" : "隠す"}`;
    }
  }
  let show = localStorage.getItem(key) !== "hide";
  apply(show);
  btn?.addEventListener("click", () => {
    show = !show;
    localStorage.setItem(key, show ? "show" : "hide");
    apply(show);
  });
  for (const b of document.querySelectorAll(".v2-close"))
    b.addEventListener("click", () => b.closest(".v2-welcome").remove());
})();
