import { useCallback, useEffect, useRef, useState } from "react";
import { createRoot } from "react-dom/client";
import { Icon } from "./art.tsx";
import { Chat } from "./chat.tsx";
import { address, type Drafts, type Editing, enter, follow, type Form, type Keys, keyFor, type Picks, pick, sent, start, type Ways } from "./conversation.ts";
import { Inbox, openDecisions } from "./decisions.tsx";
import { Compose } from "./forms.tsx";
import { HomePage } from "./home.tsx";
import { ImprovePage } from "./improve.tsx";
import { type Ctx, Denied, type Result, type Send, type Setup, type State, type Target, call, takeKey } from "./model.ts";
import { claims, notice } from "./notify.ts";
import { Link } from "./run.tsx";
import { SettingsForm } from "./settings.tsx";
import { RequestPage, WorkPage } from "./work.tsx";
import "./style.css";

const tabs = [
  ["home", "ホーム"],
  ["work", "仕事"],
  ["stats", "改善"],
] as const;

function onTop(el: HTMLElement | null) {
  if (!el || el.popover) return;
  el.popover = "manual";
  el.showPopover();
}

// Root は、接続先が変わったら画面の状態をすべて捨てる。会話の ID はワークスペースごとに振るので、
// 書きかけや選んだ会話を残すと、別のワークスペースの同じ ID の会話に混ざる。
function Root() {
  const [link, relink] = useState(() => takeKey());
  return (
    <Link.Provider value={link}>
      <App key={link} link={link} relink={relink} />
    </Link.Provider>
  );
}

// 通知から判断を開く。同じ判断をすでに指していても、そのカードまで進める。
function goto(id: string) {
  const to = `#inbox/${id}`;
  if (location.hash === to) document.getElementById(`decision-${id}`)?.scrollIntoView();
  else location.hash = to;
}

function App({ link, relink }: { link: string; relink: (key: string) => void }) {
  const [s, setState] = useState<State>();
  const [setup, setSetup] = useState<Setup | null>(null);
  const [offline, setOffline] = useState(false);
  const [denied, setDenied] = useState(false);
  const [fail, setFail] = useState("");
  const [busy, setBusy] = useState(false);
  const [hash, route] = useState(location.hash);
  const [modal, show] = useState("");
  const [editing, setEditing] = useState<Editing>();
  const [target, setTarget] = useState<Target | null>(null);
  const [opened, reopen] = useState(0);
  const [drafts, edit] = useState<Drafts>(new Map());
  const [picks, choose] = useState<Picks>(new Map());
  const [ways, turn] = useState<Ways>(new Map());
  const kept = useRef({ keys: new Map() as Keys, forms: new Map<string, Form>(), flight: { at: "" } });
  const tag = useRef("");
  const lock = useRef(false);
  const latest = useRef<State>(undefined);

  const refresh = useCallback(async () => {
    try {
      const r = await call<State>(link, "/api/state", undefined, tag.current);
      tag.current = r.tag;
      if (r.value) setState((latest.current = r.value));
      setOffline(false);
      setDenied(false);
    } catch (e) {
      if (e instanceof Denied) setDenied(true);
      else setOffline(true);
    }
  }, [link]);
  const loadSetup = useCallback(async () => {
    try {
      setSetup((await call<Setup>(link, "/api/setup")).value);
    } catch {
      // 状態の読み込みと同じ理由で失敗する。表示は refresh に任せる
    }
  }, [link]);
  useEffect(() => {
    let timer = 0;
    let on = true;
    let read = 0;
    const announce = claims();
    const poll = async () => {
      // 見えていないタブは、判断待ちを通知するときだけ、間を空けて読む。
      if (!document.hidden || (notice() === "on" && Date.now() - read >= 10_000)) {
        read = Date.now();
        await refresh();
      }
      if (on && latest.current) await announce(latest.current, async (body) => (await call<Result>(link, "/api/action", body)).value, goto);
      if (on) timer = window.setTimeout(poll, 1500);
    };
    poll();
    loadSetup();
    const onHash = () => {
      const key = takeKey(link);
      if (key !== link) return relink(key);
      route(location.hash);
      setFail("");
      if (location.hash.startsWith("#stats")) loadSetup(); // ベンチマークで選ぶ版を、いまの設定に合わせる
      window.scrollTo(0, 0);
    };
    const onShow = () => !document.hidden && refresh();
    addEventListener("hashchange", onHash);
    document.addEventListener("visibilitychange", onShow);
    return () => {
      on = false;
      clearTimeout(timer);
      removeEventListener("hashchange", onHash);
      document.removeEventListener("visibilitychange", onShow);
    };
  }, [refresh, loadSetup, link, relink]);

  const send: Send = async (body) => {
    if (lock.current) return;
    lock.current = true;
    setBusy(true);
    setFail("");
    try {
      // 応答が届かずに送り直しても、同じ操作は 1 度だけ効く。
      const r = await call<Result>(link, "/api/action", { key: crypto.randomUUID(), ...body });
      await refresh();
      if (body.action === "method" || body.action === "change-adopt") await loadSetup();
      return r.value || undefined;
    } catch (e) {
      setFail((e as Error).message || "Flywheel に接続できません");
      await refresh();
    } finally {
      lock.current = false;
      setBusy(false);
    }
  };

  if (denied)
    return (
      <div className="empty">
        <h3>接続の鍵がありません</h3>
        <p>起動したときに表示された URL（# より後ろを含む）を開いてください。</p>
      </div>
    );
  if (!s) return <p className="empty">{offline ? "Flywheel に接続できません。再試行しています。" : "読み込んでいます…"}</p>;

  const [page = "home", id] = hash.slice(1).split("/");
  const consult = (t: Target, conversation?: string) => {
    const id = start(drafts, t, kept.current.flight.at);
    choose((p) => (conversation ? pick(p, t, conversation, t) : enter(p, s, t, id)));
    if (conversation) reopen((n) => n + 1); // 会話の一覧を開いていても、その会話を見せる
    setTarget(t);
  };
  const ctx: Ctx = { s, send, busy, consult };
  const request = page === "work" ? s.requests.find((r) => r.id === id) : undefined;
  const open = openDecisions(s);
  const methods = setup?.methods || [];
  const paused = s.settings.paused;
  const asked = s.conversations.filter((c) => c.ask).length;
  const compose = (e?: Editing) => {
    setEditing(e);
    show("compose");
  };
  // 「仕事を依頼」の画面から送る。応答が届かずに送り直しても、画面を開き直しても、同じ内容なら 1 度だけ登録される。
  // 会話から開いたときは、その会話に依頼を残して、会話を続ける。
  const register = async (body: Record<string, unknown>, e?: Editing) => {
    const { keys, flight } = kept.current;
    const slot = `compose:${e?.from || e?.at || ""}`;
    const what = e && body.action === "order" ? { ...body, ...(e.from ? { draft: e.from } : address(e.at, e.on)) } : body;
    const chat = what !== body && e ? e : undefined;
    if (chat && flight.at) return;
    if (chat) flight.at = chat.at;
    const r = await send({ key: keyFor(keys, slot, JSON.stringify(what)), ...what });
    if (chat) flight.at = "";
    if (!r) return;
    keys.delete(slot);
    const to = r.conversationId;
    if (chat && to) {
      choose((p) => follow(p, chat.at, to));
      const text = chat.text;
      if (text !== undefined) {
        edit((d) => sent(d, chat.at, text, to));
        turn((w) => new Map([...w].filter(([k]) => k !== chat.at)));
      }
    }
    return r;
  };
  return (
    <>
      <div className={target ? "layout consulting" : "layout"}>
        <header>
          <div className="shell row">
            <a className="brand" href="#home">
              <img src="/mark.svg" width={32} height={32} alt="" />
              Flywheel
            </a>
            <nav aria-label="画面">
              {tabs.map(([k, n]) => (
                <a href={`#${k}`} key={k} aria-current={(tabs.some(([t]) => t === page) ? page : page === "inbox" ? "" : "home") === k ? "page" : undefined}>
                  <Icon name={k} />
                  {n}
                </a>
              ))}
            </nav>
            <div className="actions">
              <button type="button" className="chip" disabled={busy} title={paused ? "自律実行を再開する" : "新しい処理を止め、動いている処理を中断する"} onClick={() => send({ action: paused ? "resume" : "pause" })}>
                <Icon name={paused ? "play" : "pause"} size={13} />
                {paused ? "再開" : "全体を停止"}
              </button>
              <a className="icon bell" href="#inbox" aria-label={`判断待ち ${open.length} 件`}>
                <Icon name="bell" size={20} />
                {!!open.length && <span>{open.length}</span>}
              </a>
              <button type="button" className="icon" aria-label="設定" onClick={() => { loadSetup(); show("settings"); }}>
                <Icon name="gear" size={20} />
              </button>
              <button type="button" className="icon bell" aria-label={asked ? `相談（あなたへの質問 ${asked} 件）` : "相談"} onClick={() => (target ? setTarget(null) : consult(request ? { kind: "request", id: request.id } : { kind: "", id: "" }))}>
                <Icon name="chat" size={20} />
                {!!asked && <span>{asked}</span>}
              </button>
            </div>
          </div>
        </header>
        <main className="shell stack">
          {offline && (
            <p role="alert" className="note">
              接続が切れました。表示は最後に読めた内容です。再試行しています。
            </p>
          )}
          {paused && <p className="note">自律実行を停止しています。新しい処理は始まりません。再開すると、続きから進みます。</p>}
          {request ? (
            <RequestPage key={request.id} r={request} methods={methods} {...ctx} />
          ) : (
            <>
              <div className="spread">
                <div>
                  <div className="kicker">
                    {s.workspace.name}
                    {s.workspace.demo && <span className="status running">試験モード（AI は代役）</span>}
                  </div>
                  <h1>{page === "inbox" ? "あなたの判断" : tabs.find(([k]) => k === page)?.[1] || "ホーム"}</h1>
                </div>
                <button type="button" className="primary" onClick={() => compose()}>
                  <Icon name="plus" />
                  仕事を依頼
                </button>
              </div>
              {page === "work" ? <WorkPage {...ctx} /> : page === "inbox" ? <Inbox {...ctx} at={id} /> : page === "stats" ? <ImprovePage {...ctx} setup={setup} /> : <HomePage {...ctx} compose={() => compose()} />}
            </>
          )}
        </main>
      </div>
      {target && <Chat key={`${target.kind}${target.id}/${opened}`} s={s} send={send} busy={busy} target={target} close={() => setTarget(null)} compose={compose} memo={{ drafts, edit, picks, choose, ways, turn, ...kept.current }} />}
      {modal === "compose" && <Compose s={s} register={register} busy={busy} close={() => show("")} editing={editing} methods={methods} />}
      {modal === "settings" && <SettingsForm s={s} send={send} busy={busy} close={() => show("")} setup={setup} />}
      {fail && (
        // 開いているダイアログより手前に出すため、popover として最前面に置く。
        <button type="button" role="alert" ref={onTop} className="fail" onClick={() => setFail("")}>
          {fail}
          <Icon name="close" />
        </button>
      )}
    </>
  );
}

const root = document.getElementById("root");
if (root) createRoot(root).render(<Root />);
