// フローのカスタマイズの試作 v5 の動き（素の JS）。見本の値だけ。保存や実行はしない。
(() => {
  const K = { llm: "エージェントに頼む", cmd: "コマンド", sel: "条件分け", gate: "人を待つ", pr: "PR", ws: "作業場所" };
  // サブエージェントの定義（システムが持つもの。複製して差し替えられる）
  const A = {
    "code-reviewer": "コードを読み、誤り・読みにくさ・試験の不足を指摘する",
    "design-reviewer": "設計・依存の向き・責務の分け方を見る",
    "finding-verifier": "集まった指摘を疑い、誤った指摘を落とす",
    "design-deviation-verifier": "実装が重要な設計の決定に従っているかを疑う",
  };
  const S = {
    analyze: { n: "分析", k: "llm", sum: "要件を読み、設計・E2E が要るか、どの領域に触るかを判断する", prompt: "analyze.md", promptHead: "タスクの文面を読み、次を判断して返す。\n- 設計の書き出しが要るか\n- 実物を動かす確かめ（E2E）が要るか\n- 重要な設計の決定", lim: ["2 USD", "20 分", "—"], exit: [["判断の結果が形どおりに返る", "stop"]] },
    design: { n: "設計", k: "llm", opt: "分析が「設計が要る」と判断したとき", q: "設計が要る？", sum: "既存のコードを読み、設計の方針・影響の範囲・実装の計画を書き出す", prompt: "design.md", promptHead: "既存のコードと要件を読み、設計の方針・影響の範囲・実装の計画を書く。\n重要な設計の決定と食い違うときは、止めて報告する。", lim: ["4 USD", "30 分", "—"], exit: [["重要な設計の決定と食い違わない", "stop"], ["設計の文書がある", "log"]] },
    implement: { n: "実装", k: "llm", sum: "プロンプトの進め方で実装する。確かめは関係する領域の試験だけ", prompt: "implement.md", promptAlt: ["implement.md（受入基準の試験を先に＋細かい試験は TDD）", "implement-no-unit-tests.md（細かい試験なし）"], promptHead: "1. 受入基準に対応する結合の試験を先に書く。\n2. テストリストを作り、1 項目ずつ「失敗を見る → 通す → 整える」を繰り返す。\n3. 関係する領域の試験だけを流して確かめる（領域は自分で選ぶ）。\n4. 実装が終わったら @design-deviation-verifier を 1 回呼び、重要な設計の決定との食い違いを疑わせる。食い違いがあれば止めて報告する。\n5. 「受入基準 → 試験の名前」の対応表を返す。試験にできない基準は、理由を付けて「人が確かめる」に回す。", promptAltHead: "1. 受入基準に対応する結合の試験を先に書く。\n2. 細かい試験は書かずに実装する。\n3. 関係する領域の試験だけを流して確かめる（領域は自分で選ぶ）。\n4. 「受入基準 → 試験の名前」の対応表を返す。", lim: ["15 USD", "90 分", "—"], exit: [["重要な設計の決定と食い違わない", "stop"], ["受入基準と試験の対応表がある", "log"], ["先に失敗を見てから実装した", "log"], ["進め方の好み（書く順など）", "none"]] },
    e2e: { n: "E2E", k: "llm", opt: "分析が「実物を動かす確かめが要る」と判断したとき", q: "実物の確かめが要る？", sum: "ブラウザや実際のコマンドを通す確かめを書いて流す。レビューの前に行う", prompt: "e2e.md", promptHead: "実物を動かす場面だけを E2E にする（受入基準の試験は実装のステップで書いてある）。\n書いた E2E を流し、場面と受入基準の対応表を返す。", lim: ["8 USD", "60 分", "失敗して直しへ戻るのは 3 回まで"], exit: [["E2E が通る", "stop"]] },
    review: { n: "レビュー", k: "llm", loop: "指摘があれば「直す」へ。戻るのは 3 回まで。尽きたら残った指摘を PR に載せて進む", sum: "実装の文脈を持たない目で見る。対応表の試験が受入基準を本当に確かめているかも見る", prompt: "review.md", promptHead: "1. @code-reviewer と @design-reviewer を同時に呼び、差分と対応表を渡して指摘を集める。\n2. 集まった指摘を @finding-verifier に渡し、誤った指摘を落とす。\n3. 残った指摘を、重さを付けて返す。自分では直さない。", extra: [["直すべき重さの境目", "中 以上"], ["Codex のレビュー", "並べる"]], lim: ["8 USD", "60 分", "直しへ戻るのは 3 回まで"], exit: [["レビューを最後まで行えた", "stop"], ["直すべき指摘が残っていない", "log"]] },
    fix: { n: "直す", k: "llm", sum: "渡された指摘だけを直し、レビューへ戻る。実装の会話を引き継ぐ", prompt: "fix.md", promptHead: "渡された指摘だけを直す。範囲を広げない。\n関係する領域の試験を流して確かめる。", lim: ["8 USD", "60 分", "—"], exit: [["重要な設計の決定と食い違わない", "stop"]] },
    commit: { n: "コミット", k: "llm", sum: "変更をコミットし、宛先の最新を取り込む", prompt: "commit.md", promptHead: "変更をコミットする。メッセージは Conventional Commits の形。", lim: ["5 USD", "30 分", "取り込みの衝突を直すのは 3 回まで"], exit: [["コミットできた", "stop"]] },
    docs: { n: "文書の検査", k: "cmd", machine: true, sum: "自分で足したステップ。文書のリンク切れと語の決まりを確かめる", cmd: "user", script: ".flywheel/flows/scripts/check-docs.sh", lim: ["—", "5 分", "—"], exit: [["スクリプトが 0 で終わる", "log"]] },
    quality: { n: "品質ゲート", k: "cmd", machine: true, sum: "リポジトリが宣言した検査（full）を、PR に出す先頭で流す", cmd: "repo", script: "リポジトリの宣言（make gate-pr）", lim: ["—", "30 分", "失敗して直しへ戻るのは 3 回まで"], exit: [["検査が通る", "stop"]] },
    publish: { n: "PR", k: "pr", machine: true, locked: true, sum: "PR を作る。本文に、対応表・残った指摘・人が確かめる項目を載せる", lim: ["—", "—", "—"], exit: [["PR ができた", "stop"]] },
    ci: { n: "CI 待ち", k: "cmd", machine: true, sum: "PR の CI を待つ。CI が無いリポジトリでは素通りする", cmd: "sys", script: "CI 待ち（システム）", extra: [["待ち方", "必ず待つ"]], lim: ["—", "40 分", "—"], exit: [["CI が通る", "stop"]] },
    linux: { n: "Linux の CI", k: "cmd", machine: true, opt: "変えたパスと語が規則に当たるとき", q: "規則に当たる？", sum: "CI を手動で起動して待つ（PR で CI が走らないリポジトリ向け）", cmd: "sys", script: "Linux の CI の起動（システム）", lim: ["—", "40 分", "—"], exit: [["CI が通る", "stop"]] },
    wait: { n: "レビュー待ち", k: "gate", human: true, locked: true, sum: "人の確認を待つ。対応が要ればレビュー対応へ、入れてよければマージへ", lim: ["—", "—", "—"], exit: [] },
    respond: { n: "レビュー対応", k: "llm", sum: "人のコメントに対応して直し、品質ゲートへ戻る", prompt: "respond.md", promptHead: "PR のコメントを読み、対応するものと対応しないものに分ける。\n対応するものだけを直し、コメントに返信する。", lim: ["8 USD", "60 分", "—"], exit: [["すべてのコメントに返信した", "log"]] },
    merge: { n: "マージ", k: "pr", machine: true, locked: true, sum: "承認した中身と同じこと、宛先の最新を含むことを確かめて入れる。main 宛ては人の承認の後だけ", extra: [["流儀", "GitHub フローのマージ（squash）"]], lim: ["—", "—", "—"], exit: [["承認した先頭と入れる先頭が同じ", "stop"], ["宛先の最新を含む", "stop"]] },
    human: { n: "設計の確認", k: "gate", human: true, dangling: true, sum: "設計を人が見る", lim: ["—", "—", "—"], exit: [] },
    whole: { n: "丸ごと実装", k: "llm", sum: "理解から実装・自分での見直しまでを 1 ステップで任せる。進め方はプロンプトだけで決まる", prompt: "whole.md", promptHead: "タスクの文面を読み、実装して、自分で見直す。\n見直しでは @code-reviewer を呼んでよい（呼ぶかは自分で決める）。\n受入基準に対応する試験を書き、対応表を返す。", lim: ["25 USD", "120 分", "—"], exit: [["受入基準と試験の対応表がある", "log"]] },
  };
  const TOM = ["analyze", "design", "implement", "e2e", "review", "fix", "commit", "docs", "quality", "publish", "wait", "respond", "merge"];
  const F = {
    "tom-standard": { name: "Tom 用の標準", layer: "custom", active: true, from: "std014", steps: TOM, check: "ok", diff: "CI 待ちと Linux の CI を外し、文書の検査を足した" },
    "tom-notdd": { name: "細かい試験なしの実装（試し）", layer: "custom", from: "tom-standard", steps: TOM, check: "warn", alt: true, prompts: { review: "1. @code-reviewer と @design-reviewer を同時に呼び、差分と対応表を渡して指摘を集める。\n2. 秘密の値の扱いは @security-reviewer に見せる。\n3. 集まった指摘を @finding-verifier に渡し、誤った指摘を落とす。\n4. 残った指摘を、重さを付けて返す。自分では直さない。" }, diff: "実装のプロンプトを「細かい試験なし」に差し替えた" },
    broken: { name: "設計の後に人が見る形（下書き）", layer: "custom", from: "tom-standard", steps: ["analyze", "design", "human", "implement", "review", "fix", "commit", "quality", "publish", "wait", "respond", "merge"], check: "ng", diff: "設計の後に人の確認を足した。E2E を外した" },
    std: { name: "標準", ver: "v0.2.0", layer: "sys", ro: true, origin: "flywheel v0.2.0 のフロー", steps: ["analyze", "design", "implement", "e2e", "review", "fix", "commit", "quality", "publish", "ci", "wait", "respond", "merge"], check: "ok", diff: "設計と E2E を別のステップにした新しいバージョン。v0.1.4 とは別のフローとして並ぶ" },
    std014: { name: "標準", ver: "v0.1.4", layer: "sys", old: true, ro: true, origin: "flywheel v0.1.4 のフロー（過去のバージョン。使い続けられます）", steps: ["analyze", "implement", "review", "fix", "commit", "e2e", "quality", "publish", "ci", "linux", "wait", "respond", "merge"], check: "ok" },
    light: { name: "簡略", ver: "v0.2.0", layer: "sys", ro: true, origin: "flywheel v0.2.0 のフロー", steps: ["analyze", "implement", "review", "fix", "commit", "quality", "publish", "ci", "wait", "respond", "merge"], check: "ok" },
    light014: { name: "簡略", ver: "v0.1.4", layer: "sys", old: true, ro: true, origin: "flywheel v0.1.4 のフロー（過去のバージョン。使い続けられます）", steps: ["analyze", "implement", "review", "fix", "commit", "quality", "publish", "ci", "wait", "respond", "merge"], check: "ok" },
    min: { name: "丸ごと任せる形", ver: "v0.2.0", layer: "sys", ro: true, origin: "flywheel v0.2.0 のフロー", steps: ["whole", "commit", "quality", "publish", "ci", "wait", "respond", "merge"], check: "ok" },
  };
  // 系統樹（元 → 派生）
  const T = [
    { id: "std014", kids: [{ id: "tom-standard", kids: [{ id: "tom-notdd" }, { id: "broken" }] }] },
    { id: "light014" },
    { id: "std" }, { id: "light" }, { id: "min" },
  ];
  // 実績: [大きさ, 件数, 費用, 時間, 人が止められた, 完了の差し戻し, 手戻り, 残った指摘, 委譲のやり直し, 後からの直し]
  const ST = {
    "tom-standard": [["小", 9, "6.8 USD", "34 分", "0.2", "0.0", "0.3", "0.4", "0.1", "0.2"], ["中", 22, "14.2 USD", "71 分", "0.5", "0.1", "0.8", "1.1", "0.2", "0.6"], ["大", 7, "31.5 USD", "148 分", "1.3", "0.3", "1.9", "2.4", "0.4", "1.7"]],
    "tom-notdd": [["小", 4, "4.1 USD", "21 分", "0.3", "0.0", "0.5", "0.5", "0.0", "0.5"], ["中", 2, "9.6 USD", "48 分", "0.5", "0.5", "1.0", "1.5", "0.0", "—<br><small>2 週間たっていない</small>"]],
    std014: [["中", 112, "16.9 USD", "83 分", "0.6", "0.1", "0.9", "1.2", "0.3", "0.7"]],
    light014: [["小", 47, "3.9 USD", "20 分", "0.2", "0.0", "0.3", "0.4", "0.1", "0.4"]],
  };
  // ベンチマーク: [組, 回した日, 成功, 幅, 費用, 幅, 時間, 幅, 手戻り, 条件]
  const BE = {
    "tom-standard": [["デフォルト", "12/08", "8 / 10", "5〜10", "11.4 USD", "8.9〜13.9", "52 分", "41〜63", "0.7", "opus・xhigh／実装は high"], ["フル", "止めてある（33 / 90 回）", "—", "", "—", "", "—", "", "—", "opus・xhigh／実装は high"]],
    "tom-notdd": [["デフォルト", "12/09", "7 / 10", "4〜9", "7.9 USD", "6.0〜9.8", "36 分", "28〜44", "0.9", "opus・xhigh／実装は high"]],
    std014: [["デフォルト", "12/02", "8 / 10", "5〜10", "13.6 USD", "10.8〜16.4", "61 分", "49〜73", "0.8", "opus・xhigh／実装は high"]],
    min: [["デフォルト", "実行中（6 / 10 題材）", "4 / 6", "", "5.2 USD", "", "19 分", "", "—", "opus・xhigh"]],
  };

  const $ = (s) => document.querySelector(s);
  const $$ = (s) => document.querySelectorAll(s);
  const esc = (t) => String(t).replace(/[&<>"]/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;" })[c]);
  const Q = new URLSearchParams(location.search);
  let cur = "tom-standard";
  let curStep = "";

  function tags(f) {
    let h = "";
    if (f.layer === "sys") h += `<span class="fc-badge sys${f.old ? " old" : ""}">${f.old ? "システム・過去のバージョン" : "システム"}</span> `;
    if (f.layer === "custom") h += `<span class="fc-badge custom">カスタム</span> `;
    if (f.ver) h += `<small>${f.ver}</small> `;
    if (f.active) h += `<span class="fc-badge on">使用中</span> `;
    return h;
  }
  const full = (id) => F[id].name + (F[id].ver ? `（${F[id].ver}）` : "");

  // ---- タブ ----
  function tab(name) {
    for (const b of $$("[data-tab]")) b.setAttribute("aria-selected", String(b.dataset.tab === name));
    for (const p of $$("[data-panel]")) p.hidden = p.dataset.panel !== name;
  }
  for (const b of $$("[data-tab]")) b.addEventListener("click", () => tab(b.dataset.tab));
  document.addEventListener("click", (e) => {
    const o = e.target.closest("[data-open]");
    if (o) { open(o.dataset.open, o.dataset.subOpen); return; }
    const g = e.target.closest("[data-tabgo]");
    if (g) { tab(g.dataset.tabgo); return; }
    const c = e.target.closest("[data-copy]");
    if (c) { copied(c.dataset.copy, c.closest("#fc-copy") ? "#fc-copied2" : "#fc-copied"); return; }
    const rm = e.target.closest("[data-remove]");
    if (rm) { removeStep(rm.dataset.remove); return; }
    if (e.target.closest("[data-undo]")) { undoRemove(); return; }
    const ad = e.target.closest("[data-add]");
    if (ad) { addStep(ad.dataset.add); return; }
    const s = e.target.closest("[data-step]");
    if (s) step(s.dataset.step);
  });
  const copies = {};
  function copied(id, sel) {
    const src = F[id];
    const base = src ? src.name : id;
    const n = (copies[base] = (copies[base] || 0) + 1);
    const name = `${base} のコピー${n > 1 ? " " + n : ""}`;
    let link = `「${esc(name)}」`;
    if (src) {
      const nid = `${id}-copy${n}`;
      F[nid] = { ...src, steps: [...src.steps], edges: src.edges ? JSON.parse(JSON.stringify(src.edges)) : undefined, name, layer: "custom", from: id, ro: false, old: false, active: false, ver: "", diff: "" };
      const fromName = src.name + (src.ver ? " " + src.ver : "");
      $("#fc-custom").insertAdjacentHTML("beforeend", `<tr><td><button type="button" class="fc-linkbtn" data-open="${nid}">${esc(name)}</button></td><td><button type="button" class="fc-linkbtn" data-open="${id}">${esc(fromName)}</button></td><td>—</td><td>${src.check === "warn" ? '<span class="fc-ok">通過</span>・知らせ 1 件' : '<span class="fc-ok">通過</span>'}</td><td>まだ回していない</td><td class="num">0</td><td><button type="button" data-copy="${nid}">複製</button></td></tr>`);
      link = `<button type="button" class="fc-linkbtn" data-open="${nid}">「${esc(name)}」</button>`;
      multi();
    }
    for (const s of ["#fc-copied", "#fc-copied2"]) $(s).hidden = true;
    const p = $(sel);
    p.hidden = false;
    p.innerHTML = `<b>複製しました: ${link}</b>（プロンプト 9 本とサブエージェントの定義 4 本も一緒に）。置き場所: カスタム（Tom）`;
  }
  function open(id, sub) {
    flow(id); subtab(sub || "def"); tab("detail");
  }

  // ---- 一覧 / 系統樹 ----
  for (const b of $$("[data-view]")) b.addEventListener("click", () => {
    for (const x of $$("[data-view]")) x.setAttribute("aria-pressed", String(x === b));
    for (const p of $$("[data-viewpanel]")) p.hidden = p.dataset.viewpanel !== b.dataset.view;
  });
  function treeNode(n) {
    const f = F[n.id];
    const b = (BE[n.id] || [])[0];
    const sc = b && score(b);
    const bench = b ? `通過 ${b[2]}${b[6] !== "—" ? "・" + b[6] : ""}${b[4] !== "—" ? "・" + b[4] : ""}${/実行中/.test(b[1]) ? "（実行中）" : ""}${sc ? `<br><span class="fc-tscore">通過 1 題材あたり ${sc[0]}・${sc[1]}</span>` : ""}` : "ベンチマークはまだ回していない";
    const chk = f.check === "ng" ? ` <span class="fc-ng">誤り 2 件</span>` : "";
    return `<li><button type="button" class="fc-tnode ${f.layer}${f.old ? " old" : ""}" data-open="${n.id}"><span class="fc-tname">${esc(f.name)} ${tags(f)}${chk}</span>${f.diff ? `<span class="fc-tdiff">${f.from ? "派生元との差: " : ""}${esc(f.diff)}</span>` : ""}<span class="fc-tbench">${bench}</span></button>${n.kids ? `<ul>${n.kids.map(treeNode).join("")}</ul>` : ""}</li>`;
  }
  $("#fc-tree").innerHTML = `<ul>${T.map(treeNode).join("")}</ul>`;

  // ---- 詳細 ----
  // スコアの案: かかった時間と費用の合計を、通過した題材の数で割る
  function score(r) {
    const m = /^(\d+) \/ (\d+)$/.exec(r[2]);
    if (!m || !r[3] || !+m[1]) return null;
    const n = +m[2], ok = +m[1];
    return [Math.round(parseFloat(r[6]) * n / ok) + " 分", (parseFloat(r[4]) * n / ok).toFixed(1) + " USD"];
  }
  function subtab(name) {
    for (const b of $$("[data-sub]")) b.setAttribute("aria-selected", String(b.dataset.sub === name));
    for (const p of $$("[data-subpanel]")) p.hidden = p.dataset.subpanel !== name;
  }
  for (const b of $$("[data-sub]")) b.addEventListener("click", () => subtab(b.dataset.sub));

  function flow(id) {
    cur = id;
    const f = F[id];
    $("#fc-name").textContent = f.name;
    $("#fc-tags").innerHTML = tags(f);
    $("#fc-origin").innerHTML = f.from ? `派生元: <button type="button" class="fc-linkbtn" data-open="${f.from}">${esc(full(f.from).replace(/[（）]/g, " ").trim())}</button>` : esc(f.origin);
    $("#fc-readonly").hidden = !f.ro;
    $("#fc-copied2").hidden = true;
    $("#fc-copy").dataset.copy = id;
    $("#fc-save").hidden = !!f.ro;
    undo = null; $("#fc-toast").hidden = true;
    curStep = f.steps.includes("implement") ? "implement" : f.steps[0];
    figure();
    step(curStep);
    check();
    fstats(); fbench();
  }

  function figure() {
    $("#fc-graph").innerHTML = graph(F[cur]);
    for (const b of $$("[data-step]")) b.setAttribute("aria-pressed", String(b.dataset.step === curStep));
  }

  // ---- 行き先（ステップの結果ごとの、次のステップ）----
  const SIDE = new Set(["fix", "respond"]);
  function edges(f) {
    if (f.edges) return f.edges;
    f.steps = [...f.steps];
    const has = (k) => f.steps.includes(k);
    const main = f.steps.filter((k) => !SIDE.has(k));
    const E = (f.edges = {});
    main.forEach((k, i) => {
      const nx = main[i + 1];
      E[k] = nx ? [{ l: "終わったら", to: nx }] : [];
      if (k === "review" && has("fix")) E[k] = [{ l: "指摘なし", to: nx }, { l: "指摘あり", to: "fix" }];
      if (k === "wait" && has("respond")) E[k] = [{ l: "入れてよい", to: nx }, { l: "直しが要る", to: "respond" }];
      if (S[k].dangling) E[k] = [{ l: "承認", to: nx }, { l: "直す", to: "" }];
    });
    if (has("fix")) E.fix = [{ l: "終わったら", to: "review", max: 3 }];
    if (has("respond")) E.respond = [{ l: "終わったら", to: "quality" }];
    return E;
  }
  const isBack = (f, from, to) => !!to && f.steps.indexOf(to) < f.steps.indexOf(from);
  function problems(f) {
    const E = edges(f), out = [];
    for (const a of f.steps) for (const ed of E[a]) if (ed.err) out.push(`ステップ「${S[a].n}」: 「${ed.l}」の行き先が決まっていません（外した「${ed.err}」には行き先が 2 つありました）`);
    for (const k of f.steps.slice(1)) if (!f.steps.some((a) => E[a].some((ed) => ed.to === k))) out.push(`ステップ「${S[k].n}」へ来る道がありません`);
    return out;
  }
  function check() {
    const f = F[cur], c = $("#fc-check"), dyn = problems(f);
    if (dyn.length) { c.innerHTML = `<b>定義の検査</b> <span class="fc-ng">誤り ${dyn.length} 件</span>（直すまで使われません）<ul>${dyn.map((t) => `<li class="fc-ng">${esc(t)}</li>`).join("")}</ul>`; return; }
    c.innerHTML = f.check === "ok"
      ? `<b>定義の検査</b> <span class="fc-ok">通過</span><ul><li>ステップの行き先がすべてつながっている</li><li>本番に届く宛先へ入れる道は、人の承認の後だけ</li><li>上限がすべて決まっている</li><li>プロンプトの @ で指定したサブエージェントは、すべて定義がある</li></ul>`
      : f.check === "warn"
      ? `<b>定義の検査</b> <span class="fc-ok">通過</span>・<span class="fc-warn">知らせ 1 件</span>（使えます）<ul><li class="fc-warn">ステップ「レビュー」: プロンプトに <code>@security-reviewer</code> とありますが、その定義がありません。呼ぼうとして失敗します（<code>flows/prompts/review.md</code> の 2 行目）</li></ul>`
      : `<b>定義の検査</b> <span class="fc-ng">誤り 2 件</span>（直すまで使われません）<ul><li class="fc-ng">ステップ「設計の確認」: 人が「直す」を選んだときの行き先が書かれていません（<code>flows/design-check.yaml</code> の 58 行目）</li><li class="fc-ng">ステップ「E2E」を指す行き先が残っていますが、ステップがありません（<code>flows/design-check.yaml</code> の 121 行目）</li></ul>`;
  }
  let undo = null;
  function removeStep(k) {
    const f = F[cur], E = edges(f);
    undo = { key: k, steps: [...f.steps], edges: JSON.parse(JSON.stringify(E)) };
    const outs = E[k], succ = (outs[0] || {}).to || "";
    const multi = new Set(outs.map((o) => o.to)).size > 1;
    delete E[k];
    f.steps.splice(f.steps.indexOf(k), 1);
    for (const a of f.steps) {
      E[a] = E[a].filter((ed) => !(ed.to === k && succ === a));
      for (const ed of E[a]) if (ed.to === k) { ed.to = succ; delete ed.max; if (multi) ed.err = S[k].n; }
    }
    const t = $("#fc-toast");
    t.hidden = false;
    t.innerHTML = `「${esc(S[k].n)}」を外しました。 <button type="button" class="fc-linkbtn" data-undo>元に戻す</button>`;
    curStep = f.steps.includes(succ) ? succ : f.steps[0];
    figure(); step(curStep); check();
  }
  function undoRemove() {
    if (!undo) return;
    const f = F[cur];
    f.steps = undo.steps; f.edges = undo.edges; curStep = undo.key; undo = null;
    $("#fc-toast").hidden = true;
    figure(); step(curStep); check();
  }
  let newN = 0;
  function addStep(kind) {
    const f = F[cur], E = edges(f), a = curStep, key = `new${++newN}`;
    const k = kind.startsWith("cmd") ? "cmd" : kind;
    S[key] = { n: "新しいステップ", k, isNew: true, sum: "中身はまだありません。", lim: ["—", "—", "—"], exit: [],
      ...(k === "llm" ? { prompt: "new-step.md", promptHead: "（ここにプロンプトを書きます）" } : k === "cmd" ? { machine: true, cmd: kind === "cmd-user" ? "user" : "sys", script: "（スクリプトを選ぶ）" } : k === "gate" ? { human: true } : {}) };
    E[key] = [{ l: "終わったら", to: E[a][0].to }];
    E[a][0].to = key; delete E[a][0].err;
    f.steps.splice(f.steps.indexOf(a) + 1, 0, key);
    figure(); step(key); check();
  }

  // グラフ（SVG）。並びは定義の順、矢印は行き先から描く。条件分けはひし形、条件に当たらない道は左の迂回、戻りは右
  function graph(f) {
    const W = 132, H = 38, cx = 150, sx = 352, bx = cx - W / 2 - 34, rx = cx + W / 2;
    const E = edges(f);
    const anchorOf = {}, spine = [];
    for (const k of f.steps) {
      const a = SIDE.has(k) && f.steps.find((p) => p !== k && !SIDE.has(p) && E[p].some((ed) => ed.to === k));
      if (a) anchorOf[k] = a; else spine.push(k);
    }
    const idx = (k) => spine.indexOf(k);
    const pos = {}, dys = {};
    let e = "", y = 8, prev = null;
    const ln = (x1, y1, x2, y2, arrow, c = "") => `<path class="fc-e ${c}" d="M${x1},${y1} L${x2},${y2}"${arrow ? ' marker-end="url(#ah)"' : ""}/>`;
    const tx = (x, yy, t, a = "start", c = "") => `<text class="fc-et ${c}" x="${x}" y="${yy}" text-anchor="${a}">${esc(t)}</text>`;
    const lab = (ed) => (ed.err ? "行き先が未定" : ed.l);
    spine.forEach((k, i) => {
      const s = S[k];
      if (i > 0) {
        const pb = y; // 前のノードの下端
        const p = S[prev];
        const ed = E[prev].find((x) => x.to === k);
        const c = ed && ed.err ? "err" : "";
        if (p.opt) { // 迂回の合流
          const jy = pb + 14;
          e += `<path class="fc-e skip" d="M${cx - 8},${dys[prev]} H${bx} V${jy} H${cx - 3}" marker-end="url(#ah)"/>` + tx(bx - 4, (dys[prev] + jy) / 2, "いいえ", "end");
        }
        if (s.opt) {
          const dy = pb + (p.opt ? 34 : 22);
          dys[k] = dy;
          if (ed || p.opt) e += ln(cx, pb, cx, dy - 8, false, c);
          e += `<path class="fc-dia" d="M${cx},${dy - 8} L${cx + 8},${dy} L${cx},${dy + 8} L${cx - 8},${dy} Z"/>` + tx(cx + 14, dy + 4, s.q) + tx(cx + 6, dy + 22, "はい");
          y = dy + 30;
          e += ln(cx, dy + 8, cx, y - 1, true);
        } else {
          y = pb + (p.opt ? 34 : 24);
          if (ed || p.opt) e += ln(cx, pb, cx, y - 1, true, c);
          if (ed && (E[prev].length > 1 || ed.err)) e += tx(cx + 6, pb + 15, lab(ed), "start", c);
        }
      }
      pos[k] = { x: cx, y: y + H / 2 };
      y += H;
      prev = k;
    });
    const cnt = {};
    for (const [k, a] of Object.entries(anchorOf)) {
      pos[k] = { x: sx, y: pos[a].y + (cnt[a] || 0) * (H + 10) };
      cnt[a] = (cnt[a] || 0) + 1;
      y = Math.max(y, pos[k].y + H / 2);
    }
    let lane = 0;
    for (const a of f.steps) for (const ed of E[a]) {
      const P = pos[a], b = ed.to, B = pos[b];
      const c = ed.err ? "err" : "";
      if (!b || !B) {
        e += `<path class="fc-e err" d="M${P.x + W / 2},${P.y} H${P.x + W / 2 + 40}"/>` + tx(P.x + W / 2 + 44, P.y - 4, `「${ed.l}」の`, "start", "err") + tx(P.x + W / 2 + 44, P.y + 10, "行き先なし", "start", "err");
        continue;
      }
      const aSide = a in anchorOf, bSide = b in anchorOf;
      const loop = `↺ 最大 ${ed.max || 3} 回`;
      if (!aSide && !bSide) {
        if (idx(b) === idx(a) + 1) continue; // 縦の矢印で描いてある
        const back = idx(b) < idx(a), d = back ? -1 : 1, x = rx + 22 + 13 * (lane++ % 4), cls = c || (back ? "back" : "");
        e += `<path class="fc-e ${cls}" d="M${rx},${P.y + 10 * d} H${x} V${B.y - 10 * d} H${rx + 2}" marker-end="url(#ah)"/>` + tx(x + 4, (P.y + B.y) / 2 + 4, ed.err ? "行き先が未定" : back ? loop : ed.l, "start", cls);
      } else if (!aSide && bSide) {
        if (anchorOf[b] === a && B.y === P.y) {
          const yy = P.y - (E[b].some((x) => x.to === a) ? 8 : 0);
          e += ln(rx, yy, sx - W / 2 - 1, yy, true, c) + tx((cx + sx) / 2, yy - 5, lab(ed), "middle", c);
        } else {
          const up = B.y < P.y;
          e += `<path class="fc-e ${c}" d="M${rx},${P.y} H${B.x} V${B.y + (up ? H / 2 + 1 : -H / 2 - 1)}" marker-end="url(#ah)"/>` + tx((cx + sx) / 2, P.y - 5, lab(ed), "middle", c);
        }
      } else if (aSide && !bSide) {
        const back = idx(b) <= idx(anchorOf[a]), cls = c || (back ? "back" : "");
        if (b === anchorOf[a] && B.y === P.y) {
          e += ln(sx - W / 2, P.y + 8, rx + 1, P.y + 8, true, cls) + tx((cx + sx) / 2, P.y + 22, ed.err ? "行き先が未定" : ed.max ? loop : "↺ 戻る", "middle", cls);
        } else {
          const up = B.y < P.y;
          e += `<path class="fc-e ${cls}" d="M${P.x},${P.y + (up ? -H / 2 : H / 2)} V${B.y} H${rx + 2}" marker-end="url(#ah)"/>` + tx(P.x - 6, (P.y + B.y) / 2 + 4, ed.err ? "行き先が未定" : back ? `↺ ${S[b].n}へ戻る${ed.max ? `（最大 ${ed.max} 回）` : ""}` : `${S[b].n}へ`, "end", cls);
        }
      } else {
        e += ln(P.x, P.y + H / 2, B.x, B.y - H / 2 - 1, true, c);
      }
    }
    let n = "";
    for (const [k, p] of Object.entries(pos)) {
      const s = S[k];
      const c = ["fc-node", s.opt ? "opt" : "", s.human ? "human" : "", s.machine ? "machine" : "", s.isNew ? "new" : ""].join(" ");
      n += `<g class="${c}" data-step="${k}" role="button" tabindex="0" aria-pressed="false"><rect x="${p.x - W / 2}" y="${p.y - H / 2}" width="${W}" height="${H}" rx="6"/><text class="fc-nt" x="${p.x}" y="${p.y - 2}" text-anchor="middle">${esc(s.n)}</text><text class="fc-nk" x="${p.x}" y="${p.y + 12}" text-anchor="middle">${esc(K[s.k])}</text></g>`;
    }
    const w = sx + W / 2 + 8, h = y + 8;
    return `<svg viewBox="0 0 ${w} ${h}" width="${w}" height="${h}" role="img" aria-label="フローの図"><defs><marker id="ah" viewBox="0 0 8 8" refX="7" refY="4" markerWidth="7" markerHeight="7" orient="auto-start-reverse"><path d="M0,0 L8,4 L0,8 Z" fill="#7b7f8a"/></marker></defs>${e}${n}</svg>`;
  }

  // プロンプトの編集で @ を打ったときの候補（静的な見本）
  const AT = `<div class="fc-at"><small>編集中の見本: <code>@</code> を打つと候補が出ます</small><div class="fc-at-line">5. 設計との食い違いは @de<i></i></div><ul class="fc-at-pop"><li class="cur"><b>@design-reviewer</b><small>${esc(A["design-reviewer"])}</small></li><li><b>@design-deviation-verifier</b><small>${esc(A["design-deviation-verifier"])}</small></li><li class="new">＋ 新しいサブエージェントを作る…</li></ul></div>`;
  function step(key) {
    curStep = key;
    const f = F[cur];
    const s = S[key];
    const dis = f.ro ? " disabled" : "";
    for (const b of $$("[data-step]")) b.setAttribute("aria-pressed", String(b.dataset.step === key));
    let h = `<h4>${esc(s.n)}</h4><p class="now-hint">${esc(s.sum)}</p><dl>`;
    h += `<dt>種類</dt><dd>${esc(K[s.k])}${s.opt ? `<br><span class="fc-badge opt">条件つき</span> <small>${esc(s.opt)}</small>` : ""}${s.locked ? `<br><small>🔒 中身は差し替えられません。</small>` : ""}</dd>`;
    let roles = [];
    let ptxt = "";
    if (s.prompt) {
      const alts = s.promptAlt || [s.prompt];
      const sel = f.alt && s.promptAlt ? 1 : 0;
      ptxt = (f.prompts && f.prompts[key]) || (sel === 1 ? s.promptAltHead : s.promptHead);
      const where = f.ro ? "システム" : "このフロー";
      roles = [...new Set([...ptxt.matchAll(/@([a-z][\w-]*)/g)].map((m) => m[1]))];
      const body = esc(ptxt).replace(/@([a-z][\w-]*)/g, (_, id) => `<mark class="fc-call${A[id] ? "" : " err"}" title="${A[id] ? "サブエージェントを呼ぶ箇所" : "定義がありません"}">@${id}</mark>`);
      h += `<dt>プロンプト</dt><dd><select${dis}>${alts.map((a, i) => `<option${i === sel ? " selected" : ""}>${esc(a)}</option>`).join("")}<option>新しく書く…</option></select> <small>置き場所: ${where}</small><pre>${body}</pre>${f.ro ? "" : key === "review" ? AT : `<small><code>@</code> を打つと、サブエージェントの候補が出ます。</small>`}</dd>`;
    }
    if (s.cmd) {
      h += `<dt>流すもの</dt><dd><select${dis}><option${s.cmd === "sys" ? " selected" : ""}>システムのスクリプト</option><option${s.cmd === "repo" ? " selected" : ""}>リポジトリの宣言</option><option${s.cmd === "user" ? " selected" : ""}>自分のスクリプト</option></select> <code>${esc(s.script)}</code>${s.cmd === "user" ? `<br><small>終了コード 0 で通過です。</small>` : ``}</dd>`;
    }
    if (s.k === "llm") {
      h += `<dt>サブエージェント</dt><dd>`;
      if (roles.length) h += `<ul class="fc-roles">${roles.map((r) => `<li><span><b>@${r}</b>${A[r] ? "" : ` <span class="fc-badge err">定義がありません</span>`}<br><small>${esc(A[r] || "呼ぼうとして失敗します。")}</small></span>${A[r] ? `<select${dis}><option>システムの定義</option><option>複製して直す…</option></select>` : `<button type="button"${dis}>定義を作る…</button>`}</li>`).join("")}</ul>`;
      else h += `<small>なし</small>`;
      h += `</dd>`;
    }
    for (const [k, v] of s.extra || []) h += `<dt>${esc(k)}</dt><dd><select${dis}><option>${esc(v)}</option></select></dd>`;
    h += `<dt>上限</dt><dd>予算 <input type="text" value="${esc(s.lim[0])}"${dis}> 時間 <input type="text" value="${esc(s.lim[1])}"${dis}>${s.lim[2] !== "—" ? `<br><small>${esc(s.lim[2])}</small>` : ""}</dd>`;
    if (s.exit.length) {
      h += `<dt>通過条件</dt><dd>${s.exit.map(([t, m]) => `<div><select${dis}><option${m === "stop" ? " selected" : ""}>止める</option><option${m === "log" ? " selected" : ""}>記録して進む</option><option${m === "none" ? " selected" : ""}>確かめない</option></select> ${esc(t)}</div>`).join("")}</dd>`;
    }
    const outs = edges(f)[key];
    const lock = f.ro || s.locked;
    h += `<dt>行き先</dt><dd>`;
    if (!outs.length) h += `<small>ここで終わり</small>`;
    outs.forEach((ed) => {
      const bad = !ed.to || ed.err;
      h += `<div class="fc-route${bad ? " err" : ""}">${esc(ed.l)} → ${bad ? "（決まっていません）" : `<b>${esc(S[ed.to].n)}</b>`}${!bad && isBack(f, key, ed.to) ? ` <small>戻り・最大 ${ed.max || 3} 回</small>` : ""}</div>`;
    });
    if (s.opt) h += `<div class="fc-route"><small>条件に当たらない → 次のステップへ飛ばす</small></div>`;
    h += `</dd>`;
    h += `</dl>`;
    h += `<details class="fc-yaml"><summary>YAML を開く</summary><code>${f.ro ? "システムの定義（複製すると編集できます）" : `.flywheel/flows/${esc(cur)}.yaml`}</code></details>`;
    $("#fc-detail").innerHTML = h;
    $("#fc-addstep").innerHTML = "";
  }

  $("#fc-detail").addEventListener("change", (e) => {
    const r = e.target.closest("[data-route]"), m = e.target.closest("[data-max]");
    if (!r && !m) return;
    const f = F[cur], outs = edges(f)[curStep];
    if (r) {
      const ed = outs[+r.dataset.route];
      ed.to = r.value; delete ed.err;
      if (isBack(f, curStep, ed.to)) ed.max = ed.max || 3; else delete ed.max;
    } else outs[+m.dataset.max].max = parseInt(m.value, 10) || 3;
    figure(); step(curStep); check();
  });

  // ---- 実績（フローごと・比較）----
  const HEAD = `<tr><th rowspan="2">大きさ</th><th rowspan="2" class="num">件数</th><th colspan="2">費用と速さ</th><th>自走</th><th colspan="5">品質（少ないほど良い）</th></tr><tr><th class="num">費用</th><th class="num">時間<br><small>人の待ちを除く</small></th><th class="num">人が止め<br>られた回数</th><th class="num">完了の<br>差し戻し</th><th class="num">手戻りの<br>回数</th><th class="num">残った<br>指摘</th><th class="num">委譲の<br>やり直し</th><th class="num">後からの<br>直し</th></tr>`;
  const cells = (r) => `<td>${r[0]}</td>` + r.slice(1).map((v) => `<td class="num">${v}</td>`).join("");
  function fstats() {
    const rws = ST[cur];
    const go = `<button type="button" class="fc-linkbtn" data-tabgo="compare">ほかのフローと比べる →</button>`;
    if (!rws) { $("#fc-fstats").innerHTML = `<p class="st-note">このフローで動いたタスクは、まだありません。 ${go}</p>`; return; }
    const brk = cur === "tom-standard" ? `<section class="st-sec"><div class="fc-h"><h3>ステップごとの内訳</h3><label class="now-hint">大きさ <select><option>中（22 件）</option><option>小（9 件）</option><option>大（7 件）</option></select></label></div>
<p class="fc-keys"><span><i style="background:#9db4dd"></i>分析・設計</span><span><i style="background:#a58fd3"></i>実装</span><span><i style="background:#e8b93f"></i>レビュー ⇄ 直す</span><span><i style="background:#2f9b7e"></i>E2E</span><span><i style="background:#b8b8bf"></i>品質ゲート・ほか</span></p>
<table class="fc-table"><tr><th>ステップ</th><th class="num">通った率</th><th class="num">費用</th><th class="num">時間</th><th class="num">回数</th><th>割合（費用）</th></tr>
<tr><td>分析</td><td class="num">100%</td><td class="num">0.6 USD</td><td class="num">3 分</td><td class="num">1.0</td><td rowspan="9"><div class="fc-breakdown"><i class="b1" style="width:12%"></i><i class="b2" style="width:43%"></i><i class="b3" style="width:31%"></i><i class="b4" style="width:8%"></i><i class="b5" style="width:6%"></i></div><small>設計 8%・実装 43%・レビューと直し 31%</small></td></tr>
<tr><td>設計</td><td class="num">64%</td><td class="num">1.1 USD</td><td class="num">6 分</td><td class="num">1.0</td></tr>
<tr><td>実装</td><td class="num">100%</td><td class="num">6.1 USD</td><td class="num">29 分</td><td class="num">1.0</td></tr>
<tr><td>E2E</td><td class="num">18%</td><td class="num">1.2 USD</td><td class="num">9 分</td><td class="num">1.1</td></tr>
<tr><td>レビュー</td><td class="num">100%</td><td class="num">3.0 USD</td><td class="num">11 分</td><td class="num">1.6</td></tr>
<tr><td>直す</td><td class="num">55%</td><td class="num">1.4 USD</td><td class="num">8 分</td><td class="num">1.2</td></tr>
<tr><td>文書の検査</td><td class="num">100%</td><td class="num">—</td><td class="num">1 分</td><td class="num">1.0</td></tr>
<tr><td>品質ゲート</td><td class="num">100%</td><td class="num">—</td><td class="num">4 分</td><td class="num">1.3</td></tr>
<tr><td>コミット・PR・ほか</td><td class="num">100%</td><td class="num">0.8 USD</td><td class="num">1 分</td><td class="num">1.0</td></tr></table></section>` : "";
    $("#fc-fstats").innerHTML = `<div class="fc-bar"><label>期間 <select><option>直近 30 日</option><option>直近 90 日</option><option>すべて</option></select></label><span class="now-hint">タスク 1 件あたりの中央の値です。</span><span style="margin-left:auto"></span>${go}</div><table class="fc-table">${HEAD}${rws.map((r) => `<tr>${cells(r)}</tr>`).join("")}</table>${brk}`;
  }
  $("#fc-cmp").innerHTML = Object.keys(ST).map((id) => `<tr class="grp"><td colspan="11"><button type="button" class="fc-linkbtn" data-open="${id}" data-sub-open="stats">${esc(F[id].name)}</button> ${tags(F[id])}</td></tr>` + ST[id].map((r) => `<tr><td></td>${cells(r)}</tr>`).join("")).join("");

  function fbench() {
    const rws = BE[cur];
    const go = `<button type="button" class="fc-linkbtn" data-tabgo="bench">ほかのフローと比べる・回す →</button>`;
    if (!rws) { $("#fc-fbench").innerHTML = `<p class="st-note">このフローのベンチマークは、まだ回していません。 ${go}</p>`; return; }
    const rg = (v) => (v ? `<span class="fc-range">幅 ${v}</span>` : "");
    $("#fc-fbench").innerHTML = `<div class="fc-bar"><span style="margin-left:auto"></span>${go}</div><table class="fc-table"><tr><th>組</th><th>回した日</th><th class="num">成功の数<br><small>隠した試験を通った題材</small></th><th class="num">費用<br><small>1 題材あたり</small></th><th class="num">時間<br><small>1 題材あたり</small></th><th class="num">手戻りの<br>回数</th><th class="num fc-idea">通過 1 題材あたり <span class="fc-badge idea">案</span><br><small>時間・費用（少ないほど良い）</small></th><th>条件</th><th></th></tr>${rws.map((r) => `<tr><td>${r[0]}</td><td>${r[1]}</td><td class="num">${r[2]}${rg(r[3])}</td><td class="num">${r[4]}${rg(r[5])}</td><td class="num">${r[6]}${rg(r[7])}</td><td class="num">${r[8]}</td><td class="num fc-idea">${score(r) ? `${score(r)[0]}<span class="fc-range">${score(r)[1]}</span>` : "—"}</td><td><small>${r[9]}</small></td><td><button type="button" class="fc-linkbtn">題材ごと</button></td></tr>`).join("")}</table>`;
  }

  // ---- ベンチマーク: 回すフローの複数選択 ----
  const picked = ["tom-standard", "tom-notdd"];
  function multi() {
    const rest = Object.keys(F).filter((id) => !picked.includes(id) && F[id].check !== "ng");
    $("#fc-multi").innerHTML = picked.map((id) => `<span class="fc-chip">${esc(full(id))}<button type="button" data-unpick="${id}" aria-label="${esc(full(id))} を外す">×</button></span>`).join("") +
      `<details class="fc-add"><summary>＋ フローを足す</summary><div>${rest.map((id) => `<button type="button" data-pick="${id}">${esc(F[id].name)} ${tags(F[id])}</button>`).join("") || "<small>すべて選んであります</small>"}</div></details>`;
    const per = Number(document.querySelector('input[name="set"]:checked').value);
    const unit = per === 90 ? "30 題材 × 3 回" : "10 題材";
    $("#fc-run").textContent = per ? `実行する（${picked.length} フロー × ${unit} = ${picked.length * per} 回）` : "実行する（題材の組がまだありません）";
    $("#fc-run").disabled = !per || !picked.length;
  }
  $("#fc-multi").addEventListener("click", (e) => {
    const p = e.target.closest("[data-pick]"), u = e.target.closest("[data-unpick]");
    if (p) picked.push(p.dataset.pick);
    else if (u) picked.splice(picked.indexOf(u.dataset.unpick), 1);
    else return;
    multi();
  });
  for (const r of $$('input[name="set"]')) r.addEventListener("change", multi);
  multi();

  // ---- 入口 ----
  const fl = Q.get("flow");
  flow(fl && F[fl] ? fl : cur);
  if (Q.get("sub")) subtab(Q.get("sub"));
  if (Q.get("view") === "tree") $('[data-view="tree"]').click();
  const t = Q.get("tab");
  tab(t && $(`[data-panel="${t}"]`) ? t : "list");
})();
