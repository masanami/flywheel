#!/usr/bin/env bash
# test-report.sh <go test -json の出力のファイル>
#
# `go test -json` の出力から、次の 2 つを作る（flywheel#1534）。jq を使う（GitHub の ubuntu-latest にある）。
#   1. 失敗したパッケージ・テストの出力を、標準出力へ出す（-json の出力は読みにくいので、CI のログで原因を追えるようにする）。
#   2. パッケージごとの時間と、遅いテストの上位 20 件（最上位のテストだけ。サブテストの時間は含まれる）の表。
#      $GITHUB_STEP_SUMMARY があればそこへ追記し、無ければ標準出力へ出す。
# テストの成否は変えない（成否は呼び出し側が go test の終了コードで決める）。
set -u

json="${1:?usage: test-report.sh <go test -json output>}"
top="${TEST_REPORT_TOP:-20}"

if [ ! -s "$json" ]; then
	echo "test-report: $json が無い・空なので要約を作らない" >&2
	exit 0
fi
if ! command -v jq >/dev/null 2>&1; then
	# jq が無くても、失敗の手がかりだけは JSON の行のまま出す（panic・時間切れ・失敗の印）。
	echo "test-report: jq が無いので要約を作らない。失敗の手がかり（JSON の行の末尾 40 件）:" >&2
	grep -E '"Action":"fail"|panic:|timed out|build-fail' "$json" | tail -n 40
	exit 0
fi

# 行ごとの JSON のうち、JSON でない行（go のツールの出力が混じったとき）は読み飛ばす。
events="$(mktemp)"
failures="$(mktemp)"
trap 'rm -f "$events" "$failures"' EXIT
jq -c -R 'fromjson? | select(type == "object")' "$json" >"$events"

# 失敗したパッケージの出力を出す。時間切れの panic の文言・実行中の試験の一覧・goroutine のダンプは、
# 終わりの印（pass・fail・skip）が無い試験の名前で記録されるので、終わりの印が無い試験の出力も出す。
# 出力の行は末尾に改行を持つので、-j（連結）で出す（-r だと 1 行おきに空行が入る）。
jq -j -s '
	(map(select(.Action == "fail" and .Test == null) | .Package) | unique) as $failedPkgs
	| (map(select(.Action == "fail" and .Test != null) | .Package + " " + .Test)) as $failedTests
	| (map(select((.Action == "pass" or .Action == "fail" or .Action == "skip") and .Test != null) | .Package + " " + .Test)) as $doneTests
	| .[]
	| select(
		.Action == "build-output"
		or (.Action == "output" and (
			(.Test == null and ((.Package // "") as $p | $failedPkgs | index($p) != null))
			or (.Test != null and (
				((.Package + " " + .Test) as $k | $failedTests | index($k) != null)
				or (((.Package + " " + .Test) as $k | $doneTests | index($k) == null) and (.Package as $p | $failedPkgs | index($p) != null))
			))
		))
	)
	| .Output // empty
' "$events" >"$failures"

echo "==> go test: 失敗した試験の出力"
max_lines="${TEST_REPORT_MAX_LINES:-2000}"
total="$(wc -l <"$failures" | tr -d ' ')"
head -n "$max_lines" "$failures"
if [ "$total" -gt "$max_lines" ]; then
	echo "（${total} 行のうち ${max_lines} 行まで出した。残りは省略。元の出力は CI の artifact の go-test.json）"
fi

report() {
	echo "## go test の時間（遅い順）"
	echo
	echo "### パッケージごと"
	echo
	echo "| 秒 | 結果 | パッケージ |"
	echo "|---:|---|---|"
	jq -r -s '
		map(select((.Action == "pass" or .Action == "fail") and .Test == null and .Elapsed != null))
		| sort_by(-.Elapsed)
		| .[]
		| "| \(.Elapsed) | \(.Action) | \(.Package) |"
	' "$events"
	unfinished="$(jq -r -s '
		(map(select(.Action == "fail" and .Test == null) | .Package) | unique) as $failedPkgs
		| (map(select((.Action == "pass" or .Action == "fail" or .Action == "skip") and .Test != null) | .Package + " " + .Test)) as $doneTests
		| map(select(.Test != null and (.Test | contains("/") | not)) | .Package + " " + .Test) | unique
		| map(select(. as $k | ($doneTests | index($k)) == null))
		| map(select(split(" ")[0] as $p | $failedPkgs | index($p) != null))
		| .[] | "| 未完了 | " + (split(" ")[0]) + " | " + (split(" ")[1]) + " |"
	' "$events")"
	if [ -n "$unfinished" ]; then
		echo
		echo "### 未完了の試験（時間切れ・異常終了で終わりの印が無い。失敗したパッケージの中のもの）"
		echo
		echo "| 状態 | パッケージ | 試験 |"
		echo "|---|---|---|"
		echo "$unfinished"
	fi
	echo
	echo "### 遅い試験の上位 ${top} 件（最上位の試験。サブテストの時間を含む）"
	echo
	echo "| 順位 | 秒 | 結果 | パッケージ | 試験 |"
	echo "|---:|---:|---|---|---|"
	jq -r -s --argjson top "$top" '
		map(select((.Action == "pass" or .Action == "fail") and .Test != null and (.Test | contains("/") | not) and .Elapsed != null))
		| sort_by(-.Elapsed)
		| .[:$top]
		| to_entries[]
		| "| \(.key + 1) | \(.value.Elapsed) | \(.value.Action) | \(.value.Package) | \(.value.Test) |"
	' "$events"
}

if [ -n "${GITHUB_STEP_SUMMARY:-}" ]; then
	report >>"$GITHUB_STEP_SUMMARY"
else
	echo
	report
fi
