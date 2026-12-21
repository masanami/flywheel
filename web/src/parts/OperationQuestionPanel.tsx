import { useLayoutEffect, useRef, useState } from "react";
import { api } from "../api/client.ts";
import { ApiError } from "../api/error.ts";
import type {
  OperationQuestion,
  OperationQuestionOption,
} from "../api/types.gen.ts";
import { RELOAD_TEXT } from "../labels.ts";
import { useOperationNotices } from "../shell/operationNotices.tsx";
import { ClampedText } from "./ClampedText.tsx";
import { ErrorText } from "./ErrorText.tsx";
import {
  SENDING_LABEL,
  failureText,
  isActive,
  useDecisionFlow,
} from "./decision.ts";
import { errorMessage } from "./errorMessage.ts";

// 上げる途中の問い（承認の後に、上げるフローが検査の失敗や衝突を直せずに出す問い）の、回答の部品。
// 選択肢の名前と「選ぶとどうなるか」は、口が返した文（label・effect）をそのまま出す。ここで書き写さない。
// 文の欄は、添えた文が直す AI に届く選択肢だけに出す（「直す」は任意、「回答を付けて上げ直す」は必須）。
// 理由と検査の出力は、HTML として解釈しない文字のまま出す。

export const OPERATION_NOTE_OPTIONAL = new Set(["fix"]);
export const OPERATION_NOTE_REQUIRED = new Set(["retry"]);

export const OPERATION_QUESTION_GONE_TEXT =
  "この問いは先に閉じたか、別の経路で答え済みでした。一覧を読み直しました。";
// core は、答え済みの問いへの回答を 400（validation_failed）で、本文に「the question of OP-n is already answered (選択肢)」と書いて断る
// （internal/server の TestOperationAnswer_EachOfTheFourOptionsIsRecordedOnceAndASecondAnswerIsRefused が、実際の本文にこの目印があることを固定する）。
// 知らない選択肢・必須の文が空の 400 とは、この目印で見分ける。
export const OPERATION_ALREADY_ANSWERED_MARKER = "is already answered";

export const OPERATION_CONFIRM_CANCEL = "やめる";
export const OPERATION_CONFIRM_SEND = "この内容で答える";
export const OPERATION_RELEASE_NOT_STARTED_TEXT =
  "回答は記録しました。上げる依頼への送りは、次の反映の段で行います";

function noteMode(id: string): "required" | "optional" | "none" {
  if (OPERATION_NOTE_REQUIRED.has(id)) return "required";
  return OPERATION_NOTE_OPTIONAL.has(id) ? "optional" : "none";
}

export function OperationQuestionPanel({
  agentName,
  question,
  title,
  onFeedbackActive,
  onAccepted,
  reload,
}: {
  agentName: string;
  question: OperationQuestion;
  // 課題の題名（右下の失敗の知らせに使う）。
  title: string;
  onFeedbackActive?: (active: boolean) => void;
  onAccepted?: () => void;
  // 失敗したときと、問いが閉じていたときに、一覧を読み直す。
  reload: () => void;
}) {
  const { fail } = useOperationNotices();
  const flow = useDecisionFlow(`${agentName}\n${question.operation_id}`);
  const [chosen, setChosen] = useState<OperationQuestionOption | null>(null);
  const [text, setText] = useState("");
  const [notice, setNotice] = useState<string | null>(null);
  const [warning, setWarning] = useState<string | null>(null);
  const activeNow = isActive(flow.phase);
  const activeRef = useRef(onFeedbackActive);
  activeRef.current = onFeedbackActive;
  useLayoutEffect(() => {
    activeRef.current?.(activeNow);
  }, [activeNow]);
  useLayoutEffect(() => () => activeRef.current?.(false), []);

  const sending = flow.phase.kind === "sending";
  const send = async (o: OperationQuestionOption) => {
    if (!flow.begin("operation_answer")) return;
    setNotice(null);
    try {
      const res = await api.answerOperation(agentName, question.operation_id, {
        option: o.id,
        question_id: question.id,
        ...(noteMode(o.id) === "none" || text.trim() === "" ? {} : { text }),
      });
      if (res.release.error)
        setWarning(
          `${OPERATION_RELEASE_NOT_STARTED_TEXT}（${res.release.error}）`,
        );
      flow.accept("operation_answer", o.label);
      setChosen(null);
      onAccepted?.();
    } catch (e) {
      flow.fail();
      let reason: string;
      if (
        e instanceof ApiError &&
        (e.status === 409 ||
          e.status === 404 ||
          e.code === "not_found" ||
          (e.status === 400 &&
            e.message.includes(OPERATION_ALREADY_ANSWERED_MARKER)))
      ) {
        reason = OPERATION_QUESTION_GONE_TEXT;
      } else if (
        e instanceof ApiError &&
        (e.status === 403 || e.code === "forbidden_origin")
      ) {
        reason = RELOAD_TEXT;
      } else {
        reason = errorMessage(e);
      }
      // 再読み込みで問いが消えても結果が残るよう、右下の知らせにも必ず出す。
      if (flow.alive.current) {
        setNotice(reason);
        setChosen(null);
      }
      fail(agentName, failureText("operation_answer", title, reason));
      reload();
    }
  };

  if (flow.phase.kind === "accepted") {
    return (
      <div
        data-testid="operation-question"
        data-operation={question.operation_id}
      >
        <p className="decision-accepted" data-testid="decision-accepted">
          {flow.phase.text}
        </p>
        {warning !== null ? (
          <output data-testid="operation-release-warning">{warning}</output>
        ) : null}
      </div>
    );
  }
  const mode = chosen === null ? "none" : noteMode(chosen.id);
  const blank = text.trim() === "";
  return (
    <div
      className="operation-question"
      data-testid="operation-question"
      data-operation={question.operation_id}
    >
      <section aria-label="理由">
        <h4>理由</h4>
        <div
          className="operation-question-reason"
          data-testid="operation-reason"
        >
          <ClampedText text={question.reason} lines={8} />
        </div>
      </section>
      <ul className="hold-options">
        {question.options.map((o) => (
          <li key={o.id} className="card" data-option={o.id}>
            <button
              type="button"
              data-testid="operation-option-button"
              disabled={sending}
              onClick={() => {
                setChosen(o);
                setText("");
                setNotice(null);
              }}
            >
              {o.label}
            </button>
            {o.effect !== "" ? (
              <p
                className="hold-option-note"
                data-testid="operation-option-effect"
              >
                {o.effect}
              </p>
            ) : null}
          </li>
        ))}
      </ul>
      {chosen !== null ? (
        <div
          role="alertdialog"
          aria-label="回答の確かめ"
          data-testid="operation-confirm"
        >
          <p>「{chosen.label}」で答えます。よろしいですか？</p>
          {mode !== "none" ? (
            <label>
              {mode === "required"
                ? "回答の文（必須）"
                : "添える文（省略できます。届く先は選択肢の説明のとおり）"}
              <textarea
                rows={3}
                value={text}
                data-testid="operation-text"
                onChange={(e) => setText(e.target.value)}
              />
            </label>
          ) : null}
          <button
            type="button"
            data-testid="operation-confirm-send"
            disabled={sending || (mode === "required" && blank)}
            onClick={() => void send(chosen)}
          >
            {sending ? SENDING_LABEL : OPERATION_CONFIRM_SEND}
          </button>{" "}
          <button
            type="button"
            data-testid="operation-confirm-cancel"
            disabled={sending}
            onClick={() => setChosen(null)}
          >
            {OPERATION_CONFIRM_CANCEL}
          </button>
        </div>
      ) : null}
      {notice !== null ? (
        <ErrorText error={notice} testId="operation-answer-error" />
      ) : null}
    </div>
  );
}
