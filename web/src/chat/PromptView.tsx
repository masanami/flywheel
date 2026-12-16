import { useRef, useState } from "react";
import { api } from "../api/client.ts";
import { ApiError } from "../api/error.ts";
import type {
  ChatPrompt,
  ChatPromptAnswerRequest,
  ChatQuestion,
} from "../api/types.gen.ts";
import { ErrorText } from "../parts/ErrorText.tsx";
import { errorText } from "./errorText.ts";
import { splitRecommended } from "./optionLabel.ts";
import {
  CHAT_PROMPT_NOT_PENDING_TEXT,
  CHAT_PROMPT_RESULT_TEXTS,
} from "./texts.ts";
import { visibleText } from "./visibleText.tsx";

type Send = (req: ChatPromptAnswerRequest) => void;

// 返事の中の確認 1 つ（許可の確認か問い）。答えを待つ間だけボタンを出し、ほかは答えの結果だけを出す。
// 送っている間の状態は確認ごとに持ち、欄の「止める」を塞がない。
export function PromptView({
  agentName,
  prompt,
  onAnswered,
}: {
  agentName: string;
  prompt: ChatPrompt;
  // 答えが通っても断られても呼ぶ（欄を読み直す）。
  onAnswered: () => void;
}) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const inflight = useRef(false);

  const send: Send = (req) => {
    // 素早い 2 回目の押下は、描き直しを待たずに止める
    if (inflight.current) return;
    inflight.current = true;
    setBusy(true);
    setError(null);
    api
      .chatAnswer(agentName, prompt.id, req)
      .then(
        // 通ったら、読み直した結果に変わるまでボタンは押せないままにする
        () => {},
        (e) => {
          setError(
            e instanceof ApiError && e.status === 409
              ? CHAT_PROMPT_NOT_PENDING_TEXT
              : errorText(e),
          );
          inflight.current = false;
          setBusy(false);
        },
      )
      .finally(onAnswered);
  };

  return (
    <div
      className="chat-prompt"
      data-testid="chat-prompt"
      data-prompt-id={prompt.id}
      data-kind={prompt.kind}
      data-state={prompt.state}
    >
      {prompt.state !== "pending" ? (
        <PromptResult prompt={prompt} />
      ) : prompt.kind === "question" ? (
        <QuestionForm
          promptId={prompt.id}
          questions={prompt.questions}
          busy={busy}
          send={send}
        />
      ) : (
        <PermissionForm prompt={prompt} busy={busy} send={send} />
      )}
      {error !== null ? <ErrorText error={error} /> : null}
    </div>
  );
}

function PromptResult({ prompt }: { prompt: ChatPrompt }) {
  const answers = prompt.answer?.answers;
  if (prompt.state === "answered" && answers) {
    // 問いの並びの順に出す（答えの対応の並びは決まらない）
    return (
      <dl>
        {prompt.questions.map((q) => (
          <div key={q.question}>
            <dt>{q.question}</dt>
            <dd>回答: {answers[q.question]}</dd>
          </div>
        ))}
      </dl>
    );
  }
  const message = prompt.answer?.message;
  return (
    <p>
      {visibleText(prompt.tool)}:{" "}
      {CHAT_PROMPT_RESULT_TEXTS[prompt.state] ?? prompt.state}
      {message ? `（伝えた文: ${message}）` : null}
    </p>
  );
}

// 許可の確認。何を許すかを見て決められるように、対象は全文を切らずに出す。
// 答えはその 1 回だけの許可か、断るかの 2 つだけ。
function PermissionForm({
  prompt,
  busy,
  send,
}: {
  prompt: ChatPrompt;
  busy: boolean;
  send: Send;
}) {
  const [reason, setReason] = useState("");
  return (
    <>
      <p>
        許可の確認: <b>{visibleText(prompt.tool)}</b>
      </p>
      <pre className="chat-prompt-target" data-testid="chat-prompt-target">
        {visibleText(prompt.target ?? "")}
      </pre>
      <div className="chat-prompt-actions">
        <button
          type="button"
          disabled={busy}
          onClick={() => send({ decision: "allow" })}
        >
          許可する
        </button>
        <button
          type="button"
          disabled={busy}
          onClick={() => {
            const message = reason.trim();
            send(
              message === ""
                ? { decision: "deny" }
                : { decision: "deny", message },
            );
          }}
        >
          断る
        </button>
      </div>
      <label className="chat-prompt-text">
        断る理由（任意）
        <input
          type="text"
          value={reason}
          onChange={(e) => setReason(e.target.value)}
        />
      </label>
    </>
  );
}

// 問い 1 つに書きかけの答え。選んだ見出しと、「ほかの答えを書く」を選んでいるか、その文。
interface Draft {
  picked: number[]; // 選択肢の位置（同じ見出しが並んでも別々に選べる）
  otherOn: boolean;
  other: string;
}
const EMPTY: Draft = { picked: [], otherOn: false, other: "" };

// 送る答えの文。複数を選んだ答えは、選択肢の順の見出し（と、書いた文）を「, 」でつなぐ。
// 「ほかの答えを書く」を選んでいないときは、前に書いた文を入れない。
function answerOf(q: ChatQuestion, d: Draft): string {
  const labels = q.options
    .filter((_, i) => d.picked.includes(i))
    .map((o) => o.label);
  const other = d.otherOn ? d.other.trim() : "";
  // 「ほかの答えを書く」を選んで文が空の問いは、ほかを選んでいても答えていない
  if (d.otherOn && other === "") return "";
  return [...labels, ...(other !== "" ? [other] : [])].join(", ");
}

// 問い。答えは全部の問いの分をまとめて、「送る」で 1 回だけ送る（選んだだけでは送らない）。
// 選びかけ・書きかけはこの部品（確認ごと）が持つので、欄の読み直しでは失わない。
function QuestionForm({
  promptId,
  questions,
  busy,
  send,
}: {
  promptId: number;
  questions: readonly ChatQuestion[];
  busy: boolean;
  send: Send;
}) {
  const [drafts, setDrafts] = useState<Record<number, Draft>>({});
  const draftOf = (i: number) => drafts[i] ?? EMPTY;
  const put = (i: number, d: Draft) => setDrafts((cur) => ({ ...cur, [i]: d }));
  const answered = questions.filter(
    (q, i) => answerOf(q, draftOf(i)) !== "",
  ).length;
  const complete = answered === questions.length;

  return (
    <>
      <span className="chat-prompt-badge" data-testid="chat-prompt-waiting">
        回答待ち
      </span>
      {questions.map((q, i) => {
        const d = draftOf(i);
        const type = q.multi_select ? "checkbox" : "radio";
        const name = `chat-prompt-${promptId}-${i}`;
        return (
          <fieldset key={q.question} disabled={busy} className="chat-q">
            <legend>{q.question}</legend>
            {q.options.map((o, oi) => {
              const parts = splitRecommended(o.label);
              const on = d.picked.includes(oi);
              return (
                // 同じ見出しが並びうるので、位置が選択肢の識別になる（並びは変わらない）
                // biome-ignore lint/suspicious/noArrayIndexKey: 見出しは重複しうる
                <label key={oi} className="chat-card" data-selected={on}>
                  <input
                    type={type}
                    name={name}
                    checked={on}
                    onChange={(e) =>
                      put(
                        i,
                        q.multi_select
                          ? {
                              ...d,
                              picked: e.target.checked
                                ? [...d.picked, oi]
                                : d.picked.filter((n) => n !== oi),
                            }
                          : { ...d, picked: [oi], otherOn: false },
                      )
                    }
                  />
                  <span className="chat-card-body">
                    <span className="chat-card-title">
                      <b>{parts.text}</b>
                      {parts.recommended ? (
                        <span className="chat-prompt-badge chat-recommended">
                          推奨
                        </span>
                      ) : null}
                    </span>
                    {o.description !== "" ? (
                      <span className="chat-prompt-description">
                        {o.description}
                      </span>
                    ) : null}
                  </span>
                </label>
              );
            })}
            <label className="chat-card" data-selected={d.otherOn}>
              <input
                type={type}
                name={name}
                checked={d.otherOn}
                onChange={(e) =>
                  put(
                    i,
                    q.multi_select
                      ? { ...d, otherOn: e.target.checked }
                      : { ...d, picked: [], otherOn: true },
                  )
                }
              />
              <span className="chat-card-body">
                <span className="chat-card-title">
                  <b>ほかの答えを書く</b>
                </span>
              </span>
            </label>
            {d.otherOn ? (
              <input
                type="text"
                className="chat-card-other"
                aria-label={`ほかの答え: ${q.question}`}
                value={d.other}
                onChange={(e) => put(i, { ...d, other: e.target.value })}
              />
            ) : null}
          </fieldset>
        );
      })}
      {questions.length >= 2 ? (
        <p className="chat-prompt-progress" data-testid="chat-prompt-progress">
          {questions.length} 問のうち {answered} 問に答えました
        </p>
      ) : null}
      <button
        type="button"
        disabled={busy || !complete}
        onClick={() => {
          send({
            answers: Object.fromEntries(
              questions.map((q, i) => [q.question, answerOf(q, draftOf(i))]),
            ),
          });
        }}
      >
        送る
      </button>
    </>
  );
}
