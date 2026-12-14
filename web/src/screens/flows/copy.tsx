import { useRef, useState } from "react";
import { api } from "../../api/client.ts";
import type { FlowCopyResponse, FlowListItem } from "../../api/types.gen.ts";
import { ErrorText } from "../../parts/ErrorText.tsx";
import { flowHref } from "./parts.tsx";
import {
  COPYING_LABEL,
  COPY_BUTTON_LABEL,
  COPY_COMMIT_FAILED_TEXT,
  COPY_COMMIT_IGNORED_TEXT,
  COPY_COMMIT_NOT_GIT_TEXT,
  COPY_FAILED_TEXT,
  NOT_SELECTED_TEXT,
  addOperationCommand,
  askToSelectText,
  copyPlacedText,
} from "./words.ts";

// 複製の操作（一覧の行と詳細の頭が共有する）。押すと複製の API を呼び、結果（知らせ）を持つ。
// 複製に成功したら onCopied を呼ぶ（一覧を読み直す）。失敗したときは何も足さず、理由を知らせに出す。
export type CopyNotice =
  | { kind: "done"; result: FlowCopyResponse; connectors: string[] }
  | { kind: "failed"; error: unknown };

export type CopyControl = {
  // 複製を呼んでいる間の、元の内部の名前。
  busy: string | null;
  // connectors を渡せば、それを知らせのコマンドに使う（詳細は自分の応答の値を渡す）。無ければ一覧の値。
  // then を渡せば、複製に成功したときに結果を渡して呼ぶ（「複製して直す」が複製した先の詳細へ移る）。
  copy: (
    flow: string,
    connectors?: readonly string[],
    then?: (result: FlowCopyResponse) => void,
  ) => void;
};

export function useFlowCopy(
  agentName: string,
  connectors: readonly string[],
  onCopied: () => void,
): { control: CopyControl; notice: CopyNotice | null } {
  const [busy, setBusy] = useState<string | null>(null);
  const [notice, setNotice] = useState<CopyNotice | null>(null);
  // 二重に押されても 1 回しか呼ばない（描画を待たずに守る）。
  const inFlight = useRef(false);
  const copy = (
    flow: string,
    own?: readonly string[],
    then?: (result: FlowCopyResponse) => void,
  ) => {
    if (inFlight.current) return;
    inFlight.current = true;
    setBusy(flow);
    setNotice(null);
    api.flowCopy(agentName, flow).then(
      (result) => {
        inFlight.current = false;
        setBusy(null);
        setNotice({
          kind: "done",
          result,
          connectors: [...(own ?? connectors)],
        });
        onCopied();
        then?.(result);
      },
      (error) => {
        inFlight.current = false;
        setBusy(null);
        setNotice({ kind: "failed", error });
      },
    );
  };
  return { control: { busy, copy }, notice };
}

// 「複製」のボタン。複製できない定義（検査を通らない・中身を読めない）には出さない。
export function CopyButton({
  flow,
  control,
  connectors,
}: {
  flow: FlowListItem;
  control: CopyControl;
  connectors?: readonly string[];
}) {
  if (!flow.copyable) return null;
  const busy = control.busy !== null;
  return (
    <button
      type="button"
      className="flow-copy-button"
      data-testid="flow-copy"
      disabled={busy}
      aria-label={`${flow.display_name} を複製`}
      onClick={() => control.copy(flow.name, connectors)}
    >
      {control.busy === flow.name ? COPYING_LABEL : COPY_BUTTON_LABEL}
    </button>
  );
}

// 宣言に操作を足すコマンドと、対話で頼む道（画面は宣言を書き換えない。コマンドを見せるだけ）。
export function SelectableGuide({
  flow,
  displayName,
  connectors,
}: {
  flow: string;
  displayName: string;
  connectors: readonly string[];
}) {
  return (
    <>
      <code className="flow-command" data-testid="flow-command">
        {addOperationCommand(connectors, flow)}
      </code>
      <p className="hint" data-testid="flow-ask-chat">
        {askToSelectText(displayName)}
      </p>
    </>
  );
}

// 複製の結果の知らせ。成功は「複製しました」・置き場所・プロンプトの本数・選ばれないことの注意・コマンド・対話で頼む道。
// コミットできなかったときは、複製はできたことと、コミットできなかったこと。失敗は理由だけ（カスタムの欄には何も足さない）。
export function CopyNoticeView({
  notice,
  agentName,
}: {
  notice: CopyNotice;
  agentName: string;
}) {
  if (notice.kind === "failed") {
    return (
      <div className="flow-copy-notice" data-testid="flow-copy-notice">
        <ErrorText
          error={notice.error}
          label={COPY_FAILED_TEXT}
          testId="flow-copy-failed"
        />
      </div>
    );
  }
  const r = notice.result;
  const outcome = r.commit.outcome;
  const commitText =
    outcome === "failed"
      ? `${COPY_COMMIT_FAILED_TEXT}${r.commit.detail ? `（${r.commit.detail}）` : ""}`
      : outcome === "ignored"
        ? COPY_COMMIT_IGNORED_TEXT
        : outcome === "not_git"
          ? COPY_COMMIT_NOT_GIT_TEXT
          : null;
  return (
    <div
      className="flow-copy-notice"
      aria-live="polite"
      data-testid="flow-copy-notice"
    >
      <p data-testid="flow-copy-done">
        複製しました: 「
        <a href={flowHref(agentName, r.name)} data-testid="flow-copy-link">
          {r.display_name}
        </a>
        」（プロンプト {r.prompts_copied} 本も一緒に）。
        {copyPlacedText(agentName)}
      </p>
      {commitText === null ? null : (
        <p className="error-text" data-testid="flow-copy-commit-failed">
          {commitText}
        </p>
      )}
      <p data-testid="flow-copy-not-selected">{NOT_SELECTED_TEXT}</p>
      <SelectableGuide
        flow={r.name}
        displayName={r.display_name}
        connectors={notice.connectors}
      />
    </div>
  );
}
