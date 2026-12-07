package core

// NamedOutputSchema は、claude・Codex へ渡す出力の型 1 つ。
type NamedOutputSchema struct {
	// Name は一覧の中で一意の名前（判断点の ID と、型が分かれる場合はその形）。
	Name string
	// Judgment は型を使う判断点。委譲の報告の型では空。
	Judgment JudgmentPoint
	// Schema は core が invoker へ渡す JSON Schema（invoker が写す前のもの）。
	Schema []byte
}

// OutputSchemas は core が claude・Codex へ渡す出力の型のすべてを返す。実物の API が型を受け付けることを
// 確かめる試験（make schema-real）が使う。出力の型を足したら、ここへも足す。
func OutputSchemas() []NamedOutputSchema {
	return []NamedOutputSchema{
		{Name: "J1", Judgment: JudgmentJ1, Schema: j1OutputSchema()},
		{Name: "J2", Judgment: JudgmentJ2, Schema: j2OutputSchema()},
		{Name: "J2-expand", Judgment: JudgmentJ2, Schema: j2ExpandOutputSchema()},
		{Name: "J2-expand-followup", Judgment: JudgmentJ2, Schema: j2ExpandOutputSchemaFor(TaskAdditionOriginFollowup)},
		{Name: "J3", Judgment: JudgmentJ3, Schema: j3OutputSchema()},
		{Name: "J4", Judgment: JudgmentJ4, Schema: j4OutputSchema()},
		{Name: "J5", Judgment: JudgmentJ5, Schema: j5OutputSchema()},
		{Name: "J5-expected", Judgment: JudgmentJ5, Schema: j5OutputSchemaForExpected(1)},
		{Name: "J6", Judgment: JudgmentJ6, Schema: j6OutputSchema()},
		{Name: "J8", Judgment: JudgmentJ8, Schema: j8OutputSchema()},
		{Name: "J10", Judgment: JudgmentJ10, Schema: j10OutputSchema()},
		{Name: "SV", Judgment: JudgmentSV, Schema: svOutputSchema()},
		{Name: "delegation-report", Schema: delegationReportSchema(nil)},
	}
}
