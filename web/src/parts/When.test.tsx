import { render } from "@testing-library/react";
import { expect, it } from "vitest";
import { shortTime } from "../when.ts";
import { When } from "./When.tsx";

// #1732: 時刻は <When at/> の 1 つで出す。正確な値は time の dateTime に持ち、文字は shortTime の書き方。
it("#1732: 文字の時刻は time 要素になり、dateTime にその値、中身に shortTime の書き方が入る", () => {
  const at = "2026-12-08T03:04:00Z";
  const { container } = render(<When at={at} data-testid="w" className="c" />);
  const t = container.querySelector("time");
  expect(t?.getAttribute("datetime")).toBe(at);
  expect(t?.textContent).toBe(shortTime(at));
  expect(t?.getAttribute("data-testid")).toBe("w");
  expect(t?.className).toBe("c");
});

it("#1732: Date を渡すと dateTime は ISO の形、clock を付けると時:分だけ", () => {
  const d = new Date("2026-12-08T03:04:00Z");
  const { container } = render(<When at={d} clock />);
  const t = container.querySelector("time");
  expect(t?.getAttribute("datetime")).toBe(d.toISOString());
  expect(t?.textContent).toBe(shortTime(d, { clock: true }));
});

it("#1732: 読めない値は、文字ならそのまま出し、dateTime は付けない", () => {
  const { container } = render(<When at="きのう" />);
  const t = container.querySelector("time");
  expect(t?.textContent).toBe("きのう");
  expect(t?.hasAttribute("datetime")).toBe(false);
});
