package core

// j8HeavyReadHook は試験だけが差し込む。指標の集計（metricsFill）と過去の改修課題の前後の比較（loadJ8Improvements）に入る回数を数える。
var j8HeavyReadHook func(name string)

func j8HeavyRead(name string) {
	if j8HeavyReadHook != nil {
		j8HeavyReadHook(name)
	}
}
