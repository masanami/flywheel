import { vi } from "vitest";

// ブラウザの Notification の偽物。作った通知（題・本文・tag・onclick・close）と、
// permission・requestPermission の呼び出しを記録する。後始末は vi.unstubAllGlobals()。
export function installNotification(
  permission: NotificationPermission = "granted",
  answer: NotificationPermission = "granted",
) {
  const created: FakeNotification[] = [];
  class FakeNotification {
    static permission: NotificationPermission = permission;
    static requestPermission = vi.fn(async () => {
      FakeNotification.permission = answer;
      return answer;
    });
    onclick: (() => void) | null = null;
    close = vi.fn();
    title: string;
    options: NotificationOptions;
    constructor(title: string, options: NotificationOptions = {}) {
      this.title = title;
      this.options = options;
      created.push(this);
    }
  }
  vi.stubGlobal("Notification", FakeNotification);
  return { Fake: FakeNotification, created };
}
