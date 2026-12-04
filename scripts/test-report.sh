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

if ! command -v jq >/dev/null 2>&1; then
	echo "test-report: jq が無いので要約を作らない" >&2
	exit 0
fi
if [ ! -s "$json" ]; then
	echo "test-report: $json が無い・空なので要約を作らない" >&2
	exit 0
fi

# 行ごとの JSON のうち、JSON でない行（go のツールの出力が混じったとき）は読み飛ばす。
events="$(mktemp)"
trap 'rm -f "$events"' EXIT
jq -c -R 'fromjson? | select(type == "object")' "$json" >"$events"

echo "==> go test: 失敗した試験の出力"
jq -r -s '
	(map(select(.Action == "fail" and .Test == null) | .Package) | unique) as $failedPkgs
	| (map(select(.Action == "fail" and .Test != null) | .Package + " " + .Test)) as $failedTests
	| .[]
	| select(
		.Action == "build-output"
		or (.Action == "output" and (
			(.Test == null and ((.Package // "") as $p | $failedPkgs | index($p) != null))
			or (.Test != null and ((.Package + " " + .Test) as $k | $failedTests | index($k) != null))
		))
	)
	| .Output // empty
' "$events" | head -n 2000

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
