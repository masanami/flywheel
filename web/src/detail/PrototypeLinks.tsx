import type { RequestDocumentPrototype } from "../api/types.gen.ts";
import { prototypeFileHref } from "../prototypeHref.ts";
import {
  PROTOTYPE_GONE_TEXT,
  PROTOTYPE_OPEN_LABEL,
} from "../screens/challenge/words.ts";

// 要求の文書の試作（docs/features/request-document.md「試作の記録」）。行き先は C-181 の試作の口の URL で、
// 組み立ては prototypeFileHref の 1 か所。記録が無ければ何も出さず、記録があってファイルが無ければ、リンクの代わりに文を出す。
// 新しいタブで開き、noopener noreferrer を付ける（対話の欄のリンクと同じ属性）。
export function PrototypeLinks({
  workspace,
  prototype,
}: {
  workspace: string;
  prototype: RequestDocumentPrototype | null | undefined;
}) {
  if (!prototype) return null;
  const links = prototype.files.flatMap((file) => {
    const href = prototypeFileHref(workspace, prototype.name, file);
    return href ? [{ file, href }] : [];
  });
  const several = links.length > 1;
  return (
    <div data-testid="detail-prototype">
      {links.length === 0 ? (
        <p data-testid="detail-prototype-gone">{PROTOTYPE_GONE_TEXT}</p>
      ) : (
        <ul>
          {links.map(({ file, href }) => (
            <li key={file}>
              <a
                href={href}
                target="_blank"
                rel="noopener noreferrer"
                data-testid="detail-prototype-link"
              >
                {several
                  ? `${PROTOTYPE_OPEN_LABEL}（${file}）`
                  : PROTOTYPE_OPEN_LABEL}
              </a>
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}
