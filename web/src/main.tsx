import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { App } from "./App.tsx";
import "./styles.css";
import "./screens/shell/shell.css";
import "./screens/waiting/waiting.css";
import "./screens/decisions/decisions.css";
import "./screens/goals/goals.css";
import "./screens/flows/flows.css";
import "./screens/settings/settings.css";
import "./screens/more/more.css";
import "./screens/challenge/challenge.css";
import "./screens/work/work.css";

async function start() {
  // 偽の API は開発時の mock モードだけ。リテラルの比較なので、本番のビルドでは分岐ごと消え、
  // 動的 import 先（mock/）はバンドルに入らない（build.test.ts が本番ビルドを検査して守る）。
  if (import.meta.env.MODE === "mock") {
    const { installMock } = await import("./mock/install.ts");
    installMock();
  }
  const root = document.getElementById("root");
  if (root) {
    createRoot(root).render(
      <StrictMode>
        <App />
      </StrictMode>,
    );
  }
}

void start();
