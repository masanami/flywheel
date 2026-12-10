import { act, fireEvent, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { openAgents } from "../../testing/agents.tsx";
import { installNotification } from "../../testing/notification.ts";

// 「あなた待ち」の画面の、ブラウザの通知の許可の案内。#1823

const ALLOW = "通知を許可する";
const guide = () => screen.queryByTestId("notification-guide");
const button = () => screen.queryByRole("button", { name: ALLOW });

async function go(hash: string) {
  await act(async () => {
    window.location.hash = hash;
    window.dispatchEvent(new HashChangeEvent("hashchange"));
  });
}

async function openWaiting() {
  await openAgents([{ name: "alpha" }], "#/a/alpha/waiting");
  await screen.findByRole("heading", { name: /^あなた待ち/ });
}

beforeEach(() => {
  window.location.hash = "";
});
afterEach(() => vi.unstubAllGlobals());

it("AC-17f9ae7a: default のとき、見出しの下に「通知を許可する」ボタンのある案内を出す", async () => {
  installNotification("default");
  await openWaiting();
  expect(guide()).toHaveTextContent("OS の通知で知らせます");
  expect(guide()).toContainElement(button());
  expect(
    screen.getByRole("heading", { name: /^あなた待ち/ }).nextElementSibling,
  ).toBe(guide());
});

it("AC-11ceb80f: 「通知を許可する」を押すと requestPermission() が 1 回呼ばれる", async () => {
  const { Fake } = installNotification("default");
  await openWaiting();
  await act(async () => {
    fireEvent.click(button() as HTMLElement);
  });
  expect(Fake.requestPermission).toHaveBeenCalledTimes(1);
});

it("AC-39985f99: requestPermission() が granted を返すと案内が消える", async () => {
  installNotification("default", "granted");
  await openWaiting();
  await act(async () => {
    fireEvent.click(button() as HTMLElement);
  });
  await waitFor(() => expect(guide()).toBeNull());
});

it("確認で拒否されると、案内は拒否済みの 1 行に変わる", async () => {
  installNotification("default", "denied");
  await openWaiting();
  await act(async () => {
    fireEvent.click(button() as HTMLElement);
  });
  await waitFor(() =>
    expect(guide()).toHaveTextContent("通知が止められています"),
  );
  expect(button()).toBeNull();
});

it("AC-ac71499d: 画面を開いただけでは requestPermission() を呼ばない", async () => {
  const { Fake } = installNotification("default");
  await openWaiting();
  expect(button()).not.toBeNull();
  expect(Fake.requestPermission).not.toHaveBeenCalled();
});

it("AC-56e0544a: denied のとき、1 行の案内を出す", async () => {
  installNotification("denied");
  await openWaiting();
  expect(guide()?.textContent).toBe(
    "通知が止められています。ブラウザのサイトの設定から許可に戻せます。",
  );
});

it("AC-af8cdb1c: denied のとき、「通知を許可する」ボタンを出さない", async () => {
  installNotification("denied");
  await openWaiting();
  expect(guide()).not.toBeNull();
  expect(button()).toBeNull();
});

it("AC-7067bccf: Notification が無いとき、通知を出せない旨の 1 行を出す", async () => {
  vi.stubGlobal("Notification", undefined);
  await openWaiting();
  expect(guide()?.textContent).toBe("このブラウザでは通知を出せません。");
  expect(button()).toBeNull();
});

it("granted のときは案内を出さない", async () => {
  installNotification("granted");
  await openWaiting();
  expect(guide()).toBeNull();
});

it("AC-f2855771: default から denied に変わった後に画面を開き直すと、拒否済みの案内に変わる", async () => {
  const { Fake } = installNotification("default");
  await openWaiting();
  expect(button()).not.toBeNull();
  Fake.permission = "denied";
  await go("#/a/alpha/work");
  await go("#/a/alpha/waiting");
  await waitFor(() =>
    expect(guide()).toHaveTextContent("通知が止められています"),
  );
  expect(button()).toBeNull();
});
