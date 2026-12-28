// lines は、前後の内容の行ごとの差分。変わらない行が続くところは、前後の 3 行だけを残す。
export function lines(before: string, after: string): string {
  const cut = (t: string) => (t ? t.replace(/\n$/, "").split("\n") : []);
  const a = cut(before);
  const b = cut(after);
  let head = 0;
  while (head < a.length && head < b.length && a[head] === b[head]) head++;
  let tail = 0;
  while (tail < a.length - head && tail < b.length - head && a[a.length - 1 - tail] === b[b.length - 1 - tail]) tail++;
  const x = a.slice(head, a.length - tail);
  const y = b.slice(head, b.length - tail);
  const out: string[] = a.slice(0, head).map((l) => ` ${l}`);
  if (x.length * y.length > 4_000_000) {
    out.push(...x.map((l) => `-${l}`), ...y.map((l) => `+${l}`)); // 大きすぎるときは、入れ替えとして全部を示す
  } else {
    const best = Array.from({ length: x.length + 1 }, () => new Uint32Array(y.length + 1));
    const at = (i: number, j: number) => best[i]?.[j] || 0;
    for (let i = x.length - 1; i >= 0; i--) for (let j = y.length - 1; j >= 0; j--) (best[i] as Uint32Array)[j] = x[i] === y[j] ? at(i + 1, j + 1) + 1 : Math.max(at(i + 1, j), at(i, j + 1));
    let i = 0;
    let j = 0;
    while (i < x.length || j < y.length) {
      if (i < x.length && j < y.length && x[i] === y[j]) {
        out.push(` ${x[i++]}`);
        j++;
      } else if (i < x.length && (j === y.length || at(i + 1, j) >= at(i, j + 1))) out.push(`-${x[i++]}`);
      else out.push(`+${y[j++]}`);
    }
  }
  out.push(...a.slice(a.length - tail).map((l) => ` ${l}`));
  const near = out.map((_, n) => out.slice(Math.max(0, n - 3), n + 4).some((l) => l[0] !== " "));
  const shown: string[] = [];
  out.forEach((l, n) => {
    if (near[n]) shown.push(l);
    else if (n === 0 || near[n - 1]) shown.push(" …");
  });
  return shown.join("\n");
}
