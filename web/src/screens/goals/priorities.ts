import { type Tokens, lexer } from "marked";
import { priorityIdOf } from "./words.ts";

// 優先度の節の本文（ポジションのファイルに書かれた Markdown）を、画面の 1 行 1 箱の行と、リストの外の文に分ける（#1768）。
// リストの各行は、頭の優先度の番号（P0 など。無ければ null）・1 行目の本文・2 行目からの続き（小さな補足）に分ける。
// 頭の「**P0**:」の書き方は札に出すので、本文からは外す。リストの外の文は書かれたままの Markdown で返す。
export type PriorityRow = { id: string | null; text: string; note: string };
export type PriorityBlock =
  | { kind: "rows"; rows: PriorityRow[] }
  | { kind: "text"; text: string };

// 塗りの色を持つ優先度の番号（styles.css の --prio-p0-fill〜--prio-p4-fill）。ほかの番号は無色寄りの塗り。
export const PRIORITY_FILL_IDS = ["P0", "P1", "P2", "P3", "P4"] as const;

const ID_PREFIX = /^[\s*_`]*P\d+[*_`]*\s*[:：]?\s*/;

function row(itemText: string): PriorityRow {
  const id = priorityIdOf(itemText);
  const body = id === null ? itemText : itemText.replace(ID_PREFIX, "");
  const at = body.indexOf("\n");
  return at < 0
    ? { id, text: body.trim(), note: "" }
    : { id, text: body.slice(0, at).trim(), note: body.slice(at + 1).trim() };
}

export function priorityBlocks(body: string): PriorityBlock[] {
  const out: PriorityBlock[] = [];
  let text = "";
  const flush = () => {
    if (text.trim() !== "") out.push({ kind: "text", text: text.trim() });
    text = "";
  };
  for (const t of lexer(body, { gfm: true, breaks: true })) {
    if (t.type === "list") {
      flush();
      out.push({
        kind: "rows",
        rows: (t as Tokens.List).items.map((i) => row(i.text)),
      });
    } else {
      text += t.raw;
    }
  }
  flush();
  return out;
}
