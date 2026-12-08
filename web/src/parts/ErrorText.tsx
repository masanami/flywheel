import { errorMessage } from "./errorMessage.ts";

// 誤りの表示（role="alert"・誤りの色）。文は errorMessage で作り、label があれば「label: 本文」にする。
// 誤りでない知らせ（「更新されました」など）には使わない。
export function ErrorText({
  error,
  label,
  testId,
}: {
  error: unknown;
  label?: string;
  testId?: string;
}) {
  const text = errorMessage(error);
  return (
    <p role="alert" className="error-text" data-testid={testId}>
      {label ? `${label}: ${text}` : text}
    </p>
  );
}
