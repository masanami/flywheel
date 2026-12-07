import { chatApi, setApi } from "../api/client.ts";
import { createMockApi } from "./api.ts";
import { createMockEventSource } from "./events.ts";
import { withMovedItems } from "./moved.ts";
import { pushMockNotice } from "./notices.ts";
import { waitingSeed } from "./seed/waiting.ts";
import { touchMockSettings } from "./settings.ts";
import {
  MockStore,
  seed,
  seedLarge,
  seedParentDirect,
  seedWorkSlots,
} from "./store.ts";

// 開発時の mock モード（`npm run dev:mock`）だけが呼ぶ。偽の API・偽の EventSource を入れる。
// URL に `?mock=large` を付けると、大きなまとまりの偽のデータ（課題 100 件。flywheel#470）に差し替える。
// `?mock=parent-direct` は、課題 C-8 が「親が直接行う」保留の例（flywheel#502）。
// `?mock=work-slots` は、課題に結び付く／結び付かない片付け待ちの例（#1553）。
// `?mock=chat-http` は、対話の欄の口だけを本物の HTTP の呼び出しにする（画面の通しの試験が要求を受けて確かめる）。
// `?mock=moved` は、待ちの例に、古い画面から移した項目の値を足したもの（#1582）。
// `latency=<ミリ秒>` で偽の API の待ち時間を変える（描画の速さを測るときに 0 にする）。
export function installMock(search: string = window.location.search): void {
  const q = new URLSearchParams(search);
  const mode = q.get("mock");
  const store = new MockStore(
    mode === "large"
      ? seedLarge()
      : mode === "parent-direct"
        ? seedParentDirect()
        : mode === "waiting" || mode === "moved"
          ? waitingSeed(seed())
          : mode === "work-slots"
            ? seedWorkSlots()
            : seed(),
  );
  const latency = Number(q.get("latency"));
  const api = createMockApi(
    store,
    q.has("latency") && Number.isFinite(latency) ? { latencyMs: latency } : {},
  );
  setApi(
    mode === "chat-http"
      ? { ...api, ...chatApi }
      : mode === "moved"
        ? withMovedItems(api)
        : api,
  );
  window.EventSource = createMockEventSource(store);
  (window as unknown as Record<string, unknown>).__mockPushNotice = (
    name: string,
    partial: Parameters<typeof pushMockNotice>[2],
  ) => pushMockNotice({ store }, name, partial);
  (window as unknown as Record<string, unknown>).__mockTouchSettings = (
    name: string,
  ) => touchMockSettings({ store }, name);
}
