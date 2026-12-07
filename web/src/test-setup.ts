import "@testing-library/jest-dom/vitest";
import { cleanup, configure } from "@testing-library/react";
import { afterEach } from "vitest";

// 画面に出るまで待つ上限（既定は 1 秒）。負荷が高いと偽の応答の反映が 1 秒を超える。
configure({ asyncUtilTimeout: 5_000 });

afterEach(() => cleanup());
