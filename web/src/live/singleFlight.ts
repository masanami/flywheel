// 読み取りの単位（画面の読み直しの決まり。docs/features/screen-refresh.md「1. 読み直しの決まり」）。
// 走っていなければすぐ始め、走っている間のきっかけは予約 1 つにまとめる。終わったら（失敗でも）、
// 予約があれば続けて 1 回だけ読む。run は例外を投げない前提（投げても予約は読む）。
export class SingleFlight<A> {
  private running = false;
  private pending: { arg: A; waiters: Array<() => void> } | null = null;

  private readonly run: (arg: A) => Promise<void>;
  private readonly merge: (a: A, b: A) => A;

  constructor(run: (arg: A) => Promise<void>, merge: (a: A, b: A) => A) {
    this.run = run;
    this.merge = merge;
  }

  // 走っている間に予約が入っているか（run の中から見る）。
  get hasPending(): boolean {
    return this.pending !== null;
  }

  // きっかけを渡す。返す Promise は、このきっかけの後に始めた読み取りが終わったときに解ける。
  request(arg: A): Promise<void> {
    if (!this.running) return this.start(arg, []);
    if (this.pending) {
      this.pending.arg = this.merge(this.pending.arg, arg);
    } else {
      this.pending = { arg, waiters: [] };
    }
    const pending = this.pending;
    return new Promise<void>((resolve) => pending.waiters.push(resolve));
  }

  private async start(arg: A, waiters: Array<() => void>): Promise<void> {
    this.running = true;
    try {
      await this.run(arg);
    } catch {
      // 失敗の見せ方は run の中で決める。ここでは予約の分を読むことだけを保つ。
    } finally {
      this.running = false;
      for (const w of waiters) w();
      const next = this.pending;
      this.pending = null;
      if (next) void this.start(next.arg, next.waiters);
    }
  }
}
