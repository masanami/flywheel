import { useState } from "react";
import { notificationPermission } from "../../shell/useWaitingNotification.ts";
import {
  NOTIFICATION_ALLOW,
  NOTIFICATION_DENIED,
  NOTIFICATION_GUIDE,
  NOTIFICATION_UNSUPPORTED,
} from "./words.ts";

// ブラウザの通知の許可の案内。許可の状態は画面を開くたびに読み直す。
// 許可はボタンを押したときだけ求める（ブラウザは、利用者の操作の中でしか確認を出さないことがある）。
export function NotificationGuide() {
  const [permission, setPermission] = useState(notificationPermission);
  if (permission === "granted") return null;
  return (
    <p className="hint" data-testid="notification-guide">
      {permission === "default" ? (
        <>
          {NOTIFICATION_GUIDE}{" "}
          <button
            type="button"
            onClick={async () =>
              setPermission(await window.Notification.requestPermission())
            }
          >
            {NOTIFICATION_ALLOW}
          </button>
        </>
      ) : permission === "denied" ? (
        NOTIFICATION_DENIED
      ) : (
        NOTIFICATION_UNSUPPORTED
      )}
    </p>
  );
}
