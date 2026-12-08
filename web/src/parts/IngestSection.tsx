import { type ReactNode, useState } from "react";
import { api } from "../api/client.ts";
import { ApiError } from "../api/error.ts";
import type { IngestableItem, ReleaseOnlyStart } from "../api/types.gen.ts";
import { RELOAD_TEXT } from "../labels.ts";
import { safeHref } from "../safeHref.ts";
import { ReleaseOnlyLine } from "../shell/ReleaseOnlyLine.tsx";
import { hrefOf } from "../shell/route.ts";
import { ErrorText } from "./ErrorText.tsx";
import { Loading } from "./Loading.tsx";
import { errorMessage } from "./errorMessage.ts";
import type { IngestableResult } from "./useIngestable.ts";

export const INGEST_LOADING_TEXT = "読んでいます";
export const INGEST_BUTTON_TEXT = (n: number) =>
  `選んだ ${n} 件を取り込んで、計画まで進める`;
export const INGEST_PLAN_GUIDE_TEXT = "計画が出来たら、承認を求めます。";
export const INGEST_BUSY_TEXT = "取り込んでいます";
export const INGEST_DONE_TEXT = "取り込みました。作った課題:";
export const INGEST_CYCLE_STARTED_TEXT = "計画まで進めるサイクルを始めました。";
export const INGEST_CYCLE_RUNNING_TEXT = "サイクルはすでに走っています。";
// 子を探せなかった場所（Issue の一覧を読めなかったリポジトリ・self_assignees を解決できなかった取り込み元）。#799
export const INGEST_CHILDREN_UNCHECKED_TEXT = (places: readonly string[]) =>
  `次の場所を読めなかったので、そこにある子は記録していません: ${places.join(", ")}`;
export const ingestCountText = (challenges: number, children: number) =>
  `課題 ${challenges} 件・取り込み元の子として記録 ${children} 件`;

// 題名が引けず titleOf が ID をそのまま返したときは、ID を単独で出さず「課題（ID）」にする。
export function withIdIfUntitled(label: string, id: string): string {
  return label === id ? `課題（${id}）` : label;
}

// 手動の取り込みの節（「その他」の画面が使う）。
// 取り込めるものの読み取り（useIngestable）は呼び出し側が持ち、結果と読み直しを受け取る。
// reload は取り込んだ直後の読み直し（サーバの保持を使ってよい）、refresh は「読み直す」（上流を読み直させる）。
export function IngestSection({
  agentName,
  ing,
  reload,
  refresh,
  titleOf,
}: {
  agentName: string;
  ing: IngestableResult;
  reload: () => void;
  refresh: () => void;
  titleOf: (id: string) => string;
}) {
  const ingestItems = ing.state === "ready" ? ing.data.items : [];
  const ingestError = ing.state === "ready" ? ing.data.error : null;
  const ingestCount = ing.state === "ready" ? ingestItems.length : null;
  return (
    <section aria-labelledby="now-ingest-title" className="now-block">
      <div className="now-block-head">
        <h3 id="now-ingest-title">
          取り込めるもの{ingestCount === null ? "" : `（${ingestCount} 件）`}
        </h3>
        <button
          type="button"
          className="now-reload"
          disabled={ing.state === "loading"}
          onClick={refresh}
        >
          読み直す
        </button>
      </div>
      {ing.state === "loading" ? <Loading text={INGEST_LOADING_TEXT} /> : null}
      {ing.state === "error" ? (
        <ErrorText error={ing.error} testId="ingestable-error" />
      ) : null}
      {ingestError ? (
        <ErrorText error={ingestError} testId="ingestable-error" />
      ) : null}
      <IngestList
        agentName={agentName}
        items={ingestItems}
        titleOf={titleOf}
        onIngested={reload}
      />
    </section>
  );
}

// 取り込み元の行き先。http(s) だけをリンクにし、それ以外は文字として出す（判定は safeHref の 1 つ）。
function SourceLink({ url, children }: { url: string; children: ReactNode }) {
  const href = safeHref(url);
  return href ? (
    <a href={href} target="_blank" rel="noopener noreferrer">
      {children}
    </a>
  ) : (
    <span>{children}</span>
  );
}

// 取り込めるものの一覧。行のチェック・取り込みのボタン・脇の件数・成立したときの課題へのリンク・誤りの理由。
// 件数は選んだ行の数と、API が返した子の数の合計（親子の判定はしない）。費用の見込みとタスクの案の数は出さない。
function IngestList({
  agentName,
  items,
  titleOf,
  onIngested,
}: {
  agentName: string;
  items: readonly IngestableItem[];
  titleOf: (id: string) => string;
  onIngested: () => void;
}) {
  const [selected, setSelected] = useState<ReadonlySet<string>>(new Set());
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [done, setDone] = useState<{
    created: { id: string; title: string }[];
    cycle: string;
    releaseOnly?: ReleaseOnlyStart | null;
    unchecked: string[];
  } | null>(null);

  // 一覧が読み直されて無くなった行の選択は外す。
  const chosen = items.filter((it) => selected.has(it.external_key));
  const childCount = chosen.reduce((a, it) => a + it.children.length, 0);

  const toggle = (key: string) =>
    setSelected((cur) => {
      const next = new Set(cur);
      if (next.has(key)) next.delete(key);
      else next.add(key);
      return next;
    });

  const submit = async () => {
    const sent = chosen;
    if (sent.length === 0) return;
    setBusy(true);
    setError(null);
    setDone(null);
    try {
      const res = await api.ingest(agentName, {
        items: sent.map((it) => it.external_key),
      });
      const titleByKey = new Map(sent.map((it) => [it.external_key, it.title]));
      setDone({
        created: res.ingested.map((g) => ({
          id: g.challenge_id,
          title: titleByKey.get(g.external_key) ?? "",
        })),
        cycle: res.cycle.started ? "started" : res.cycle.reason,
        releaseOnly: res.cycle.release_only,
        unchecked: [...res.list_failed_repos, ...res.unresolved_sources],
      });
      setSelected(new Set());
      onIngested();
    } catch (e) {
      // 失敗したときはチェックを残す（そのままもう一度押せる）。
      if (
        e instanceof ApiError &&
        (e.status === 403 || e.code === "forbidden_origin")
      ) {
        setError(RELOAD_TEXT);
      } else {
        setError(errorMessage(e));
      }
    } finally {
      setBusy(false);
    }
  };

  return (
    <>
      {items.length > 0 ? (
        <ul className="now-list" data-testid="ingestable-list">
          {items.map((it) => (
            <li key={it.external_key} className="now-row">
              <input
                type="checkbox"
                aria-label={`取り込む: ${it.title}`}
                checked={selected.has(it.external_key)}
                disabled={busy}
                onChange={() => toggle(it.external_key)}
              />{" "}
              <span className="now-hint">#{it.number}</span>{" "}
              <SourceLink url={it.url}>
                <b>{it.title}</b>
              </SourceLink>
              {it.children.length > 0 ? (
                <span className="now-hint">子 {it.children.length} 件</span>
              ) : null}
              {it.parent_challenge_id ? (
                <div className="now-hint">
                  課題:{" "}
                  <a
                    href={hrefOf({
                      kind: "challenge",
                      name: agentName,
                      id: it.parent_challenge_id,
                      view: "tree",
                    })}
                  >
                    {withIdIfUntitled(
                      titleOf(it.parent_challenge_id),
                      it.parent_challenge_id,
                    )}
                  </a>
                </div>
              ) : null}
              {it.children.length > 0 ? (
                <ul className="now-children">
                  {it.children.map((ch) => (
                    <li key={ch.external_key}>
                      <SourceLink url={ch.url}>{ch.title}</SourceLink>
                    </li>
                  ))}
                </ul>
              ) : null}
            </li>
          ))}
        </ul>
      ) : null}
      {items.length > 0 ? (
        <div className="now-ingest-actions">
          <button
            type="button"
            data-testid="ingest-button"
            disabled={busy || chosen.length === 0}
            onClick={() => void submit()}
          >
            {INGEST_BUTTON_TEXT(chosen.length)}
          </button>
          {chosen.length > 0 ? (
            <span className="now-hint" data-testid="ingest-counts">
              {ingestCountText(chosen.length, childCount)}
            </span>
          ) : null}
          {busy ? <output>{INGEST_BUSY_TEXT}</output> : null}
          <span className="now-hint" data-testid="ingest-plan-guide">
            {INGEST_PLAN_GUIDE_TEXT}
          </span>
        </div>
      ) : null}
      {error !== null ? (
        <ErrorText error={error} testId="ingest-error" />
      ) : null}
      {done !== null ? (
        <div data-testid="ingest-done">
          <p>{INGEST_DONE_TEXT}</p>
          <ul>
            {done.created.map((c) => (
              <li key={c.id}>
                <a
                  href={hrefOf({
                    kind: "challenge",
                    name: agentName,
                    id: c.id,
                    view: "tree",
                  })}
                >
                  {c.title !== ""
                    ? c.title
                    : withIdIfUntitled(titleOf(c.id), c.id)}
                </a>
              </li>
            ))}
          </ul>
          {done.cycle === "started" ? (
            <p className="now-hint">{INGEST_CYCLE_STARTED_TEXT}</p>
          ) : done.cycle === "already_running" ? (
            <p className="now-hint">{INGEST_CYCLE_RUNNING_TEXT}</p>
          ) : null}
          <ReleaseOnlyLine release={done.releaseOnly} />
          {done.unchecked.length > 0 ? (
            <p className="now-hint" data-testid="ingest-children-unchecked">
              {INGEST_CHILDREN_UNCHECKED_TEXT(done.unchecked)}
            </p>
          ) : null}
        </div>
      ) : null}
    </>
  );
}
