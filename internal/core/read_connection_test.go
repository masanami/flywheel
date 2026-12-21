package core

import (
	"context"
	"database/sql"
	"testing"
	"time"
)

// 一覧・状況の読み取りが読み取りのトランザクションを開いたまま止まっていても、対話の読み取りと、返事の記録の書き込みは
// その終わりを待たずに終わる（読み取りは書き込みと別の接続で行う）。一覧と状況は、どちらもストアの読み取りの
// トランザクションの中で読むので、同じ形で止めて確かめる。順番はチャネルで作る。
func TestReadsHeldOpenDoNotBlockChatReadOrReplyWrite(t *testing.T) {
	for _, name := range []string{"list", "status"} {
		t.Run(name, func(t *testing.T) {
			s := newStoreForTest(t)
			ctx := context.Background()
			turn, err := s.PostChatMessageWithEngine(ctx, "こんにちは", nil, nil, "claude") // 返事の行（replying）を作っておく
			if err != nil {
				t.Fatal(err)
			}
			started := make(chan struct{})
			release := make(chan struct{})
			held := make(chan error, 1)
			go func() {
				held <- s.db.Read(ctx, func(tx *sql.Tx) error {
					var n int
					if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM challenge").Scan(&n); err != nil {
						return err
					}
					close(started)
					<-release // 読み取りのトランザクションを開いたまま止める
					return nil
				})
			}()
			<-started

			work := make(chan error, 1)
			go func() {
				if _, err := s.ReadChat(ctx); err != nil { // 会話の API が読むもの
					work <- err
					return
				}
				work <- s.FinishChatReplyWithUsage(ctx, turn.ReplyMessageID, ChatStateDone, nil, nil) // 返事の記録の書き込み
			}()
			select {
			case err := <-work:
				if err != nil {
					t.Fatalf("chat read / write while a read is open: %v", err)
				}
			case <-time.After(30 * time.Second): // 失敗のときに止まり続けないための上限。成功の判定には使わない
				t.Fatal("chat read / write waited for the open read transaction")
			}
			close(release)
			if err := <-held; err != nil {
				t.Fatal(err)
			}
		})
	}
}

// 書き込みの確定の後に始めた読み取りに、新しい値が見える（CLI・周も同じ開き方を通る）。
func TestReadAfterCommittedWriteSeesNewValue(t *testing.T) {
	s := newStoreForTest(t)
	ctx := context.Background()
	if _, err := s.RecordChatRateLimits(ctx, "claude", []ChatRateLimit{{Kind: chatRateLimitSession, UsedPercent: 42, MeasuredAt: time.Now()}}); err != nil {
		t.Fatal(err)
	}
	got, err := s.ChatRateLimits(ctx, "claude")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].UsedPercent != 42 {
		t.Fatalf("ChatRateLimits = %+v, want the value just written (42)", got)
	}
}
