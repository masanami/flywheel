import type { FlowListResponse } from "../../api/types.gen.ts";
import { DETAIL_NOT_FOUND_TEXT } from "./words.ts";

// 「詳細」のタブ（フローを選んだとき）。中身（グラフ・ステップ・検査の結果）は詳細の区切りで作る。
// ここは、URL で選んだフローの表示名を出すところまで。
export function FlowDetailTab({
  list,
  flow,
}: {
  list: FlowListResponse;
  flow: string;
}) {
  const found = list.flows.find((f) => f.name === flow);
  return (
    <div data-testid="flow-detail" data-flow={flow}>
      {found ? (
        <h3 data-testid="flow-detail-name">{found.display_name}</h3>
      ) : (
        <p data-testid="flow-detail-missing">{DETAIL_NOT_FOUND_TEXT}</p>
      )}
    </div>
  );
}
