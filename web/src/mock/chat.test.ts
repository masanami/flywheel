import { expect, it } from "vitest";
import { createMockApi } from "./api.ts";
import { MOCK_PERMISSION_WORD, MOCK_QUESTION_WORD } from "./chat.ts";
import { MockStore } from "./store.ts";

const mock = () => createMockApi(new MockStore(), { latencyMs: 0 });
const lastPrompt = async (api: ReturnType<typeof mock>) => {
  const p = (await api.chat("alpha")).messages.at(-1)?.prompts[0];
  if (!p) throw new Error("確認がありません");
  return p;
};
const status = (s: number, code?: string) =>
  expect.objectContaining({ status: s, ...(code ? { code } : {}) });

it("確認への答えは、無い識別 404 → 形の誤り 400 → 通る → 2 回目 409", async () => {
  const api = mock();
  await api.chatSend("alpha", { text: MOCK_PERMISSION_WORD });
  expect((await api.chat("alpha")).state).toBe("replying");
  const p = await lastPrompt(api);
  await expect(
    api.chatAnswer("alpha", 9999, { decision: "allow" }),
  ).rejects.toEqual(status(404));
  await expect(
    api.chatAnswer("alpha", p.id, { answers: { x: "y" } }),
  ).rejects.toEqual(status(400));
  await api.chatAnswer("alpha", p.id, { decision: "allow" });
  expect((await lastPrompt(api)).state).toBe("allowed");
  expect((await api.chat("alpha")).state).toBe("idle");
  await expect(
    api.chatAnswer("alpha", p.id, { decision: "allow" }),
  ).rejects.toEqual(status(409));
});

it("「止める」は、進行中の返事を止め、答えを待つ確認を expired にする", async () => {
  const api = mock();
  await api.chatSend("alpha", { text: MOCK_QUESTION_WORD });
  await api.chatStop("alpha");
  const m = (await api.chat("alpha")).messages.at(-1);
  expect(m?.state).toBe("stopped");
  expect(m?.prompts[0]?.state).toBe("expired");
  expect(m?.activity[0]?.state).toBe("error");
});

it("会話の一覧は、開いている会話が先頭で、ほかは最後の発言の新しい順。続けると開く会話が入れ替わり、断るときは何も変えない", async () => {
  const api = mock();
  await api.chatSend("alpha", { text: "こんにちは" });
  const { sessions } = await api.chatSessions("alpha");
  expect(sessions.map((s) => s.open)).toEqual([true, false, false]);
  expect(sessions.slice(1).map((s) => s.id)).toEqual([
    "mock-alpha-spec",
    "mock-alpha-gone",
  ]);
  expect(sessions[1]?.last_message_at).toBe("2026-11-24T09:00:00.000Z");
  await expect(api.chatResume("alpha", "nothing")).rejects.toEqual(status(404));
  await expect(api.chatResume("alpha", "mock-alpha-gone")).rejects.toEqual(
    status(409, "transcript_unavailable"),
  );
  expect((await api.chat("alpha")).session_id).toBe(sessions[0]?.id);
  await api.chatResume("alpha", "mock-alpha-spec");
  expect((await api.chat("alpha")).session_id).toBe("mock-alpha-spec");
  expect(
    (await api.chatSessions("alpha")).sessions.filter((s) => s.open),
  ).toHaveLength(1);
});

it("会話の名前は、開いている会話にも閉じた会話にも付き、前後の空白を除いて残り、空で無くなる。61 文字・改行・無い識別は断って前のまま", async () => {
  const api = mock();
  const nameOf = async () =>
    (await api.chatSessions("alpha")).sessions.find(
      (s) => s.id === "mock-alpha-spec",
    )?.name;
  expect(await nameOf()).toBe("");
  await api.chatSessionName("alpha", "mock-alpha-spec", "  名前 \u3000");
  expect(await nameOf()).toBe("名前");
  await api.chatSessionName("alpha", "mock-alpha-spec", "😀".repeat(60));
  expect(await nameOf()).toBe("😀".repeat(60));
  for (const bad of ["😀".repeat(61), "上\n下"]) {
    await expect(
      api.chatSessionName("alpha", "mock-alpha-spec", bad),
    ).rejects.toEqual(status(400, "validation_failed"));
    expect(await nameOf()).toBe("😀".repeat(60));
  }
  await expect(api.chatSessionName("alpha", "nothing", "x")).rejects.toEqual(
    status(404, "not_found"),
  );
  await api.chatSessionName("alpha", "mock-alpha-spec", " \u3000");
  expect(await nameOf()).toBe("");
});

it("発言の前のいまの会話の名前: 開いている会話が無ければ記録を作り、最初の発言はその会話に入る。空は何も作らず、開いている会話があれば 409、形の誤りは 400", async () => {
  const api = mock();
  await api.chatNew("alpha");
  await api.chatNewSessionName("alpha", " \u3000");
  expect((await api.chat("alpha")).session_id).toBeNull();
  for (const bad of ["😀".repeat(61), "上\n下"]) {
    await expect(api.chatNewSessionName("alpha", bad)).rejects.toEqual(
      status(400, "validation_failed"),
    );
  }
  await api.chatNewSessionName("alpha", "  先に名前 ");
  const chat = await api.chat("alpha");
  expect(chat.session_id).not.toBeNull();
  expect(chat.messages).toEqual([]);
  const listed = (await api.chatSessions("alpha")).sessions[0];
  expect(listed).toMatchObject({
    id: chat.session_id,
    name: "先に名前",
    open: true,
    last_message_at: null,
  });
  await expect(api.chatNewSessionName("alpha", "別の名前")).rejects.toEqual(
    status(409, "conflict"),
  );
  await api.chatSend("alpha", { text: "最初の発言" });
  expect((await api.chat("alpha")).session_id).toBe(chat.session_id);
});

it("返事が進行中の続きは 409。開いている会話の続きは、進行中でも何もせず成功", async () => {
  const api = mock();
  await api.chatSend("alpha", { text: MOCK_PERMISSION_WORD });
  const open = (await api.chat("alpha")).session_id as string;
  await expect(api.chatResume("alpha", "mock-alpha-spec")).rejects.toEqual(
    status(409, "conflict"),
  );
  await expect(api.chatResume("alpha", open)).resolves.toEqual({});
});

it("全文は、無い識別と、ファイルの無い会話を、別のエラーコードで断る", async () => {
  const api = mock();
  await expect(api.chatTranscript("alpha", "nothing")).rejects.toEqual(
    status(404, "not_found"),
  );
  await expect(api.chatTranscript("alpha", "mock-alpha-gone")).rejects.toEqual(
    status(404, "transcript_unavailable"),
  );
  expect(
    (await api.chatTranscript("alpha", "mock-alpha-spec")).entries.length,
  ).toBeGreaterThan(0);
});

it("課題の詳細は、紐づいた会話と仕様づくりの費用を持つ", async () => {
  const { challenge } = await mock().challenge("alpha", "C-3");
  expect(challenge.spec_cost_usd).toBe(0.42);
  expect(challenge.chat_sessions.map((s) => s.id)).toEqual(["mock-alpha-spec"]);
});

it("#1475: 返事の途中の発言は送信待ちになり、取り消せる。返事が終わると残りを次の発言として送り、止めると送らない", async () => {
  const api = mock();
  await api.chatSend("alpha", { text: MOCK_PERMISSION_WORD });
  const a = await api.chatSend("alpha", { text: "取り消す分" });
  await api.chatSend("alpha", { text: "送る分" });
  expect((await api.chat("alpha")).additions.map((x) => x.state)).toEqual([
    "queued",
    "queued",
  ]);
  await api.chatCancelAddition("alpha", a.addition_id ?? 0);
  await expect(
    api.chatCancelAddition("alpha", a.addition_id ?? 0),
  ).rejects.toEqual(status(404));
  await api.chatAnswer("alpha", (await lastPrompt(api)).id, {
    decision: "allow",
  });
  const after = await api.chat("alpha");
  expect(after.additions).toEqual([]);
  expect(
    after.messages
      .filter((m) => m.role === "owner")
      .map((m) => `${m.body}:${m.delivery}`),
  ).toEqual([`${MOCK_PERMISSION_WORD}:`, "送る分:next"]);

  await api.chatSend("alpha", { text: MOCK_QUESTION_WORD });
  await api.chatSend("alpha", { text: "止める前" });
  await api.chatStop("alpha");
  const stopped = await api.chat("alpha");
  expect(stopped.messages.at(-1)?.delivery).toBe("dropped");
});

it("待ちの新しい鍵だけをflywheelの発言として会話に足す", async () => {
  const api = mock();
  const waiting = [
    {
      key: "a",
      kind_label: "計画の承認",
      challenge_id: "C-1",
      challenge_title: "課題",
    },
  ];
  const msg = await api.chatWaiting("alpha", { waiting });
  expect(msg?.role).toBe("flywheel");
  expect(msg?.body).toContain("計画の承認");
  expect(await api.chatWaiting("alpha", { waiting })).toBeNull();
  expect((await api.chat("alpha")).messages.at(-1)).toEqual(msg);
});
