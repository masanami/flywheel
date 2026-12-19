package core

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"reflect"
	"testing"
)

// AI が自分で Issue を選んで取り込む道の試験（実ストア。上流は偽）。

func autoFixture(t *testing.T) (*Store, SourceEntry, *fakeUpstream) {
	t.Helper()
	s := newStoreForTest(t)
	fixedActor(t, "alice")
	src := excludeOthersSource("s", []string{"o/r"}, []string{"masanami"})
	src.AutoIngest = true
	src.ExcludeLabels = []string{"WontFix"}
	issue := func(key, title string, labels ...string) UpstreamIssue {
		return issueFixture(key, "https://github.com/"+key, title, "b", "carol", nil, labels)
	}
	up := &fakeUpstream{issues: map[string][]UpstreamIssue{"o/r": {
		issue("o/r#1", "one", "wontfix"),
		issue("o/r#2", "two"),
		issue("o/r#3", "three"),
		issue("o/r#4", "four"),
		issue("o/r#5", "five"),
	}}}
	return s, src, up
}

func autoIngest(t *testing.T, s *Store, src SourceEntry, up *fakeUpstream) []string {
	t.Helper()
	res := &IngestResult{Sources: []SourceIngestResult{{ID: src.ID, Repos: []RepoIngestResult{{Repo: "o/r"}}}}}
	if err := s.ingestAutoSelected(context.Background(), ChannelCLI, []SourceEntry{src}, up, res); err != nil {
		t.Fatalf("ingestAutoSelected: %v", err)
	}
	keys := []string{}
	for _, it := range res.Sources[0].Repos[0].Items {
		if it.Result != IngestOutcomeCreated {
			t.Errorf("result = %s, want created", it.Result)
		}
		keys = append(keys, it.ExternalKey)
	}
	return keys
}

func TestIngestAutoSelected_DisabledByDefault(t *testing.T) {
	t.Parallel()
	s, src, up := autoFixture(t)
	src.AutoIngest = false
	if got := autoIngest(t, s, src, up); len(got) != 0 || countChallenges(t, s) != 0 {
		t.Fatalf("ingested = %v, want none", got)
	}
}

func TestIngestAutoSelected_SkipsExcludedLabelsAndStopsAtTheWeeklyLimit(t *testing.T) {
	t.Parallel()
	s, src, up := autoFixture(t)
	if got, want := autoIngest(t, s, src, up), []string{"o/r#2", "o/r#3", "o/r#4"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("ingested = %v, want %v（除くラベルを飛ばし、既定の週 3 件まで）", got, want)
	}
	if got := autoIngest(t, s, src, up); len(got) != 0 {
		t.Fatalf("second run ingested = %v, want none（週の件数を使い切った）", got)
	}
	// 週の件数は直近 7 日の作業ログで数える。
	if err := s.db.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE activity SET at = '2000-01-01T00:00:00.000Z' WHERE action = ?`, activityActionIngestAuto)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if got, want := autoIngest(t, s, src, up), []string{"o/r#5"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("after a week ingested = %v, want %v", got, want)
	}
}

func TestIngestAutoSelected_ManualIngestIgnoresExcludedLabels(t *testing.T) {
	t.Parallel()
	s, src, up := autoFixture(t)
	if _, err := s.IngestSelected(context.Background(), ChannelCLI, IngestSelectedInput{Sources: []SourceEntry{src}, Specs: []string{"o/r#1"}, Upstream: up}); err != nil {
		t.Fatalf("IngestSelected: %v", err)
	}
	// 手動の取り込みは週の件数に数えない。
	if got := autoIngest(t, s, src, up); len(got) != 3 {
		t.Fatalf("ingested = %v, want 3", got)
	}
}

func TestSelectJ2AutoTargets_AISelectedIssueNeedsAnActiveGoal(t *testing.T) {
	t.Parallel()
	s, src, up := autoFixture(t)
	f := &j2Fixture{s: s, agent: defaultAgentDeclaration()}
	autoIngest(t, s, src, up) // C-1..C-3 は AI が選んだ
	if _, err := s.IngestSelected(context.Background(), ChannelCLI, IngestSelectedInput{Sources: []SourceEntry{src}, Specs: []string{"o/r#5"}, Upstream: up}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"C-1", "C-2", "C-3", "C-4"} {
		if _, err := s.ClassifyChallenge(context.Background(), ChannelCLI, id, ClassifyInput{Priority: "P2"}); err != nil {
			t.Fatal(err)
		}
	}
	if got := f.autoTargets(t); len(got) != 4 {
		t.Fatalf("targets without goals = %v, want 4（目標が無ければ絞らない）", got)
	}
	g := goalAdd(t, s, "目標", "")
	attach(t, s, "C-2", g.ID)
	if got, want := f.autoTargets(t), []string{"C-2", "C-4"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("targets = %v, want %v（AI が選んだものは目標に向いたものだけ。手動の C-4 は進む）", got, want)
	}
}

func TestSelectJ2AutoTargets_ImprovementProposalNeedsAnActiveGoal(t *testing.T) {
	t.Parallel()
	f := newJ2Fixture(t)
	var cid int64
	fixed := ImprovementKey{Layer: "agent", Target: "x"}
	if err := f.s.mutate(context.Background(), ChannelCLI, func(tx *sql.Tx, rec *activityRecorder) (err error) {
		cid, _, err = insertChallengeRow(context.Background(), tx, rec.at, "改修", "d", "c", nil, rec.actor, ChallengeOriginImprovement, nil, &fixed)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	id := formatChallengeID(cid)
	if _, err := f.s.ClassifyChallenge(context.Background(), ChannelCLI, id, ClassifyInput{Priority: "P2"}); err != nil {
		t.Fatal(err)
	}
	if got := f.autoTargets(t); len(got) != 1 {
		t.Fatalf("targets = %v, want the improvement", got)
	}
	goalAdd(t, f.s, "目標", "")
	if got := f.autoTargets(t); len(got) != 0 {
		t.Fatalf("targets = %v, want none（目標に向いていない改修の提案は待つ）", got)
	}
}

func TestLoadSourcesDeclaration_AutoIngestKeys(t *testing.T) {
	t.Parallel()
	parse := func(extra string) (*SourcesDeclaration, error) {
		d, err := parseSourcesDeclaration([]byte(`{"version":1,"sources":[{"id":"s","type":"github-issue","repos":["o/r"]` + extra + `}]}`))
		if err != nil {
			return nil, errors.Join(ErrConfigInvalid, err)
		}
		return d, d.validate()
	}
	d, err := parse("")
	if err != nil || d.Sources[0].AutoIngest || d.Sources[0].weeklyLimit() != 3 {
		t.Fatalf("default = %+v, %v", d, err)
	}
	d, err = parse(`,"auto_ingest":true,"exclude_labels":["x"],"weekly_limit":7`)
	if err != nil || !d.Sources[0].AutoIngest || d.Sources[0].weeklyLimit() != 7 || len(d.Sources[0].ExcludeLabels) != 1 {
		t.Fatalf("declared = %+v, %v", d, err)
	}
	for _, bad := range []string{`,"weekly_limit":0`, `,"weekly_limit":-1`, `,"weekly_limit":1.5`, `,"auto_ingest":"yes"`, `,"exclude_labels":[""]`} {
		if _, err := parse(bad); !errors.Is(err, ErrConfigInvalid) {
			t.Errorf("%s error = %v, want ErrConfigInvalid", bad, err)
		}
	}
}

func TestIngestAutoSelected_ChildOfAnExcludedParentIsNotPromoted(t *testing.T) {
	t.Parallel()
	s, src, up := autoFixture(t)
	issues := up.issues["o/r"][:2] // o/r#1 は除くラベルを持つ
	issues[1].ParentExternalKey = "o/r#1"
	up.issues["o/r"] = issues
	if got := autoIngest(t, s, src, up); len(got) != 0 {
		t.Fatalf("ingested = %v, want none", got)
	}
}

func TestIngestAutoSelected_ChildOfATakenParentIsNotPromoted(t *testing.T) {
	t.Parallel()
	s, src, up := autoFixture(t)
	all := up.issues["o/r"]
	up.issues["o/r"] = all[1:2] // o/r#2 を先に課題にする
	if got, want := autoIngest(t, s, src, up), []string{"o/r#2"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("ingested = %v, want %v", got, want)
	}
	child := all[2]
	child.ParentExternalKey = "o/r#2"
	up.issues["o/r"] = []UpstreamIssue{all[1], child}
	if got := autoIngest(t, s, src, up); len(got) != 0 {
		t.Fatalf("ingested = %v, want none（親が課題の Issue は選ばない）", got)
	}
}

func TestCountCycleWork_AutoIngestCheckStartsACycleWithoutCountingAsStageWork(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	fixedActor(t, "alice")
	writeSourcesJSONAt(t, s.Workspace(), `{"version":1,"sources":[{"id":"s","type":"github-issue","repos":["o/r"],"auto_ingest":true}]}`)
	count := func() *CycleWork {
		w, err := s.CountCycleWork(context.Background(), defaultAgentDeclaration(), nil)
		if err != nil {
			t.Fatal(err)
		}
		return w
	}
	if w := count(); w.Idle() || w.Total != 0 {
		t.Fatalf("work = %+v, want only the ingest check", w)
	}
	// 個別の操作の周は取り込みの段を持たないので、確認を済ませたことにしない。
	begin := func(trigger string) {
		if _, err := s.beginCyclePinned(context.Background(), BeginCycleInput{Trigger: trigger, BudgetUSD: 1, Exclusive: false}); err != nil {
			t.Fatal(err)
		}
	}
	begin(ReleaseExecTriggerOpExec)
	if w := count(); w.Idle() {
		t.Fatalf("after op exec: work = %+v, want the ingest check", w)
	}
	begin(CycleTriggerManual)
	if w := count(); !w.Idle() {
		t.Fatalf("after a cycle: work = %+v, want idle for an hour", w)
	}
}

func TestRunCycle_IngestPhaseRunsAutoIngest(t *testing.T) {
	t.Parallel()
	s, src, up := autoFixture(t)
	res, err := s.RunCycle(context.Background(), CycleRunInput{
		Trigger: CycleTriggerManual, WorkspaceGit: &fakeWorkspaceGit{},
		AgentDecl: newAgentDeclForJ1Test(t, s, "担当"),
		Invoker:   succeededInvoker([]byte(`{}`)),
		Ingest:    &CycleIngestInput{Sources: []SourceEntry{src}, Upstream: up, Channel: ChannelCLI},
	})
	if err != nil {
		t.Fatalf("RunCycle: %v", err)
	}
	if n := countChallenges(t, s); n != 3 {
		t.Fatalf("challenges = %d, want 3（%+v）", n, res)
	}
}

func writeSourcesJSONAt(t *testing.T, base, content string) {
	t.Helper()
	if err := os.WriteFile(sourcesFilePath(base), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}
