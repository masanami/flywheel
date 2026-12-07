export function NotFound({ homeHref }: { homeHref: string }) {
  return (
    <section>
      <p role="alert">見つかりません。</p>
      <a href={homeHref}>「あなた待ち」へ</a>
    </section>
  );
}
