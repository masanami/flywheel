import { useCallback, useState } from "react";
import { api } from "../api/client.ts";
import type { Ingestable } from "../api/types.gen.ts";
import { type ScreenData, useTargetLoad } from "../shell/useScreenData.ts";

// error は、取り込めるものを読む問い合わせそのものの失敗（応答の ingestable.error とは別）。
export type IngestableResult = ScreenData<Ingestable>;

// 取り込めるもの（上流の読み取りを伴う）を、この画面を開いたときと reload・refresh を呼んだときだけ読む。
// 変化の通し番号や 60 秒ごとの読み直しでは読まない。結果はこの画面の中だけで持ち、全エージェントの状況へ混ぜない。
// サーバは上流の Issue の一覧を短時間保持する。reload は保持を使ってよい読み直し（取り込んだ直後。
// 取り込み済みかの判定はサーバが毎回し直す）、refresh は保持を使わずに上流を読み直させる（「読み直す」）。
// 読み直しのたびに対象の印を変えるので、読んでいる最中は読み込み中として返す。
export function useIngestable(agentName: string): {
  result: IngestableResult;
  reload: () => void;
  refresh: () => void;
} {
  const [req, setReq] = useState({ n: 0, refresh: false });
  const result = useTargetLoad(
    `${agentName}#${req.n}`,
    "",
    (signal) =>
      api
        .statusIngestable(agentName, { refresh: req.refresh }, signal)
        .then((s) => s.ingestable ?? { error: null, items: [] }),
    false,
  );
  const reload = useCallback(
    () => setReq((r) => ({ n: r.n + 1, refresh: false })),
    [],
  );
  const refresh = useCallback(
    () => setReq((r) => ({ n: r.n + 1, refresh: true })),
    [],
  );
  return { result, reload, refresh };
}
