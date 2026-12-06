// 優先度の節（GET …/priorities）の偽の応答。値は架空のもの。alpha は P0〜P4 がそろった節、beta は節が無い、
// それ以外は読めない（ポジションのファイルが無い）として返す。

import type { ApiClient } from "../api/client.ts";
import type { PrioritiesResponse } from "../api/types.gen.ts";
import type { MockContext } from "./context.ts";

const ALPHA: PrioritiesResponse = {
  body: [
    "- **P0**: いま壊れている、または放置すると悪化するもの。ほかの課題より先に、すぐ着手する。",
    "- **P1**: このポジションの重点。P0 が無いときに進める。",
    "- **P2**: 放置すると半年以内に困るもの。P1 が止まっているときに進める。",
    "- **P3**: 放置しても壊れないが、良くなるもの。手が空いたときに進める。",
    "- **P4**: アイデア・検討。AI からは進めない。",
  ].join("\n"),
  heading: "5. 優先度の判定規則",
  state: "ok",
};

export function prioritiesMock(
  ctx: MockContext,
): Pick<ApiClient, "priorities"> {
  return {
    async priorities(name) {
      await ctx.wait();
      ctx.wsOf(name);
      if (name === "alpha") return structuredClone(ALPHA);
      if (name === "beta")
        return { body: "", heading: "", state: "no_section" };
      return { body: "", heading: "", state: "unreadable" };
    },
  };
}
