package core

// スキルの中身の変更が、実績とベンチマークで別のバージョンとして見分けられること（docs/features/flow-skills.md の
// 「実績とベンチマーク」）。取り込んだスキルの変更は internal/flow が 2 つのハッシュ（content_sha256・sha256）を変える
// ので、ここでは「同じフローで、そのハッシュだけが違う」実行を実ストアに用意して、集計と短い成績の振る舞いを確かめる。

import "testing"

// AC-f667d3b1: content_sha256 だけが違う（スキルの中身を変えた）同じ名前のフローの 2 つの実行は、metrics で別の版の行になる。
func TestFlowMetrics_ASkillChangeIsAnotherVersionRow(t *testing.T) {
	t.Parallel()
	f := newFlowMetricsFixture(t)
	f.run(t, fmRun{task: f.task(t, "o/r"), content: fmHashA, yaml: fmYAML}) // スキルを変える前
	f.run(t, fmRun{task: f.task(t, "o/r"), content: fmHashB, yaml: fmYAML}) // スキルの 1 ファイルを変えた後（YAML は同じ）
	res := f.metrics(t, FlowMetricsOptions{})
	if len(res.Versions) != 2 {
		t.Fatalf("versions = %d, want 2 (a skill change is another version)", len(res.Versions))
	}
	if a, b := res.Versions[0], res.Versions[1]; a.Flow != b.Flow || a.ContentSHA256 == nil || b.ContentSHA256 == nil || *a.ContentSHA256 == *b.ContentSHA256 {
		t.Errorf("versions = %+v / %+v, want the same flow with different content_sha256", a, b)
	}
}

// AC-f667d3b1: スキルの中身を変えて sha256 が変わった定義は、前の定義で回した試行の成績が「定義を変える前」になる。
func TestFlowBenchmarkSummaries_ASkillChangeIsBeforeTheDefinitionChange(t *testing.T) {
	t.Parallel()
	f := newBenchmarkFixture(t)
	f.insertResultRun(t, resultRun{trials: passedTrials(1, 0)}) // 定義のハッシュは hashOf("ticket")
	same := attachSummaries(t, f, shortRow("ticket", "implement", hashOf([]byte("ticket"))))["ticket"]
	if same == nil || same.BeforeDefinitionChange {
		t.Fatalf("unchanged definition: summary = %+v, want no change mark", same)
	}
	changed := attachSummaries(t, f, shortRow("ticket", "implement", hashOf([]byte("ticket"), []byte("skills/api-review/SKILL.md changed"))))["ticket"]
	if changed == nil || !changed.BeforeDefinitionChange {
		t.Errorf("after a skill change: summary = %+v, want before the definition change", changed)
	}
}
