import { useState } from "react";

// 理由を書いて押す、却下・差し戻し・見送りの口。理由が空白だけの間は押せない（reasonOptional なら理由なしで押せる）。
// 理由は押した後も残す（版の食い違いで読み直したときに、書き直さずに押し直せる）。
export function RejectControl({
  label,
  reasonLabel,
  busy,
  reasonOptional = false,
  testId = "reject-control",
  onReject,
}: {
  label: string;
  reasonLabel: string;
  busy: boolean;
  reasonOptional?: boolean;
  testId?: string;
  onReject: (reason: string) => void;
}) {
  const [reason, setReason] = useState("");
  return (
    <div className="reject-control" data-testid={testId}>
      <label>
        {reasonLabel}
        <textarea
          rows={2}
          value={reason}
          onChange={(e) => setReason(e.target.value)}
        />
      </label>
      <button
        type="button"
        disabled={busy || (!reasonOptional && reason.trim() === "")}
        onClick={() => onReject(reason)}
      >
        {label}
      </button>
    </div>
  );
}
