import { type Token, type Tokens, lexer } from "marked";
import { Fragment, type ReactNode } from "react";
import { safeHref } from "../safeHref.ts";

// 本文を Markdown として整える部品。marked は字句解析（lexer）だけを使い、その並びから
// React の要素を組み立てる。HTML の文字列は作らない（要素に文字列を差し込む口は使わない）。
// - 生の HTML と、部品が組み立て方を持たない書き方（打ち消し線・脚注など）は、書いてある文字のまま出す。
// - リンクは行き先が http:・https: のものだけ。画像は読み込まず、代わりの文字を出す。

// 本文の見出し（# = 1）を、画面の見出しより下の段にそろえる。# は h3、###### 以降は h6。
const HEADING_OFFSET = 2;

// 子要素の key は、並びの位置で足りる（本文は不変の入力から毎回組み立て直す）
function k(i: number, prefix: string): string {
  return `${prefix}${i}`;
}

// safeHref が通さない行き先を、呼び出し側が別の行き先に直す口（直せなければ null）。
// 試作のリンクを出す画面だけが渡す。渡さなければ、いままでどおり safeHref だけで決まる。
export type HrefMapper = (url: string) => string | null;

function inline(
  tokens: Token[] | undefined,
  inLink: boolean,
  mapHref?: HrefMapper,
  prefix = "i",
): ReactNode[] {
  return (tokens ?? []).map((t, i) => (
    <Fragment key={k(i, prefix)}>{inlineOne(t, inLink, mapHref)}</Fragment>
  ));
}

function inlineOne(t: Token, inLink: boolean, mapHref?: HrefMapper): ReactNode {
  switch (t.type) {
    case "text": {
      const x = t as Tokens.Text;
      return x.tokens ? inline(x.tokens, inLink, mapHref) : x.text;
    }
    case "escape":
      return (t as Tokens.Escape).text;
    case "strong":
      return (
        <strong>{inline((t as Tokens.Strong).tokens, inLink, mapHref)}</strong>
      );
    case "em":
      return <em>{inline((t as Tokens.Em).tokens, inLink, mapHref)}</em>;
    case "codespan":
      return <code>{(t as Tokens.Codespan).text}</code>;
    case "br":
      return <br />;
    case "link": {
      const l = t as Tokens.Link;
      const href = safeHref(l.href) ?? mapHref?.(l.href) ?? null;
      // 行き先が許されないリンク・リンクの中のリンクは、書いてある文字のまま出す
      if (href === null || inLink) return l.raw;
      // 画面内の行き先（#/…）は同じタブで移る。それ以外は新しいタブで開く
      if (href.startsWith("#/")) {
        return <a href={href}>{inline(l.tokens, true, mapHref)}</a>;
      }
      return (
        <a href={href} target="_blank" rel="noopener noreferrer">
          {inline(l.tokens, true, mapHref)}
        </a>
      );
    }
    case "image": {
      const im = t as Tokens.Image;
      const alt = im.text || im.raw;
      const href = safeHref(im.href);
      if (href === null || inLink) return alt;
      return (
        <a href={href} target="_blank" rel="noopener noreferrer">
          {alt}
        </a>
      );
    }
    default:
      // html・del など、組み立て方を持たないものは書いてある文字のまま
      return t.raw;
  }
}

// チェックつきの箇条書きの印（[ ]・[x]・[X]）は、書いてある文字のまま出す（marked は印を本文から外すので、
// 項目の元の文字から取り出す）
const TASK_MARK = /^\s*(?:[-*+]|\d+[.)])\s+(\[[ xX]\])/;

// 箇条書きの項目の後ろへ足す部品（項目の元の文字から作る。画面が行ごとの操作を足すのに使う）
export type ItemAction = (itemText: string) => ReactNode;

// 組み立ての間じゅう持ち回る、呼び出し側の指定
type Ctx = { action?: ItemAction; mapHref?: HrefMapper };

function listItem(item: Tokens.ListItem, i: number, ctx: Ctx): ReactNode {
  const mark = item.task
    ? `${TASK_MARK.exec(item.raw)?.[1] ?? (item.checked ? "[x]" : "[ ]")} `
    : "";
  return (
    <li key={k(i, "li")}>
      {mark}
      {blocks(item.tokens, "b", ctx)}
      {ctx.action ? ctx.action(item.text) : null}
    </li>
  );
}

function blocks(
  tokens: Token[] | undefined,
  prefix = "b",
  ctx: Ctx = {},
): ReactNode[] {
  return (tokens ?? []).map((t, i) => (
    <Fragment key={k(i, prefix)}>{blockOne(t, ctx)}</Fragment>
  ));
}

function blockOne(t: Token, ctx: Ctx): ReactNode {
  switch (t.type) {
    case "space":
    case "def":
      return null;
    case "heading": {
      const h = t as Tokens.Heading;
      const level = Math.min(h.depth + HEADING_OFFSET, 6);
      const Tag = `h${level}` as "h3";
      return <Tag>{inline(h.tokens, false, ctx.mapHref)}</Tag>;
    }
    case "paragraph":
      return (
        <p>{inline((t as Tokens.Paragraph).tokens, false, ctx.mapHref)}</p>
      );
    case "text": {
      // 箇条書きの項目の中の文（段落にしない）
      const x = t as Tokens.Text;
      return x.tokens ? inline(x.tokens, false, ctx.mapHref) : x.text;
    }
    case "code":
      return (
        <pre>
          <code>{(t as Tokens.Code).text}</code>
        </pre>
      );
    case "blockquote":
      return (
        <blockquote>
          {blocks((t as Tokens.Blockquote).tokens, "q", ctx)}
        </blockquote>
      );
    case "hr":
      return <hr />;
    case "list": {
      const l = t as Tokens.List;
      const items = l.items.map((item, i) => listItem(item, i, ctx));
      return l.ordered ? (
        <ol start={typeof l.start === "number" ? l.start : undefined}>
          {items}
        </ol>
      ) : (
        <ul>{items}</ul>
      );
    }
    case "table": {
      const tb = t as Tokens.Table;
      const align = (a: "left" | "right" | "center" | null) =>
        a ? { textAlign: a } : undefined;
      return (
        <table>
          <thead>
            <tr>
              {tb.header.map((c, i) => (
                <th key={k(i, "th")} style={align(c.align)}>
                  {inline(c.tokens, false, ctx.mapHref)}
                </th>
              ))}
            </tr>
          </thead>
          <tbody>
            {tb.rows.map((row, r) => (
              <tr key={k(r, "tr")}>
                {row.map((c, i) => (
                  <td key={k(i, "td")} style={align(c.align)}>
                    {inline(c.tokens, false, ctx.mapHref)}
                  </td>
                ))}
              </tr>
            ))}
          </tbody>
        </table>
      );
    }
    default:
      // 生の HTML など、組み立て方を持たないブロックは書いてある文字のまま
      return <p className="md-raw">{t.raw.replace(/\n+$/, "")}</p>;
  }
}

// 段落の中の 1 つの改行も、改行として出す（breaks）。本文は、Issue の説明や判断点が書いた文で、
// 改行がそのまま見える前提で書かれている（見直し前の画面も、改行をそのまま出していた）。
// marked は、渡した設定を既定の値と混ぜないので、gfm（表・自動のリンク）も一緒に渡す。
const LEXER_OPTIONS = { gfm: true, breaks: true };

export function Markdown({
  text,
  itemAction,
  mapHref,
}: {
  text: string;
  itemAction?: ItemAction;
  mapHref?: HrefMapper;
}) {
  return (
    <div className="md">
      {blocks(lexer(text, LEXER_OPTIONS), "b", { action: itemAction, mapHref })}
    </div>
  );
}
