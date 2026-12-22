#!/usr/bin/env bash
# go-test-shard.sh core <i> <n> | cli <i> <n> | flow <i> <n> | rest
#
# CI のフルの Go の全試験を台に分けて回す（ci.yml のジョブ go-test-part）。手元の make test は変えない。
# 時間の長いパッケージ（split_names の internal/<名前>。そのパッケージ 1 つだけで、配下は含まない）は試験の名前で分ける。
#   <名前> <i> <n>: internal/<名前> の最上位の試験（Test・Example・Fuzz）の名前を並べ替え、順番に n 個へ振り分けた
#                   i 番目（1 始まり）だけを -run の完全一致で回す。1 本の -run は TEST_RUN_MAX_BYTES（既定 100000）
#                   以下に区切り、超える分は同じ台の中で続けて回す。
#   rest:           go list ./... から分けるパッケージだけを完全一致で除いた全部を回す。
# 環境変数: GO（go の実行ファイル。既定 go）・TEST_JSON（あれば go test -json の出力をそこへ追記し、最後に
#   scripts/test-report.sh を 1 回だけ呼ぶ）・TEST_RUN_MAX_BYTES。-race と -timeout 40m は make test と同じ。
# 途中の 1 回が落ちても残りを回し、1 回でも落ちたら最後に非 0 で終わる。一覧の取得の失敗・空の一覧・
# 自分の分が空・番号の範囲外は、成功にせず非 0 で終わる。bash 3.2（macOS の標準）で動く書き方にする。
set -u

GO="${GO:-go}"
# 試験の名前で分けるパッケージ（internal/ の直下の名前）。増やすときはここと ci.yml の matrix を揃える。
split_names="core cli flow"
pkg_prefix="github.com/masanami/flywheel/internal/"
max_bytes="${TEST_RUN_MAX_BYTES:-100000}"
here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
status=0

die() {
	echo "go-test-shard: $*" >&2
	exit 2
}

run_go_test() { # <go test の引数...>
	if [ -n "${TEST_JSON:-}" ]; then
		"$GO" test -race -timeout 40m -json "$@" >>"$TEST_JSON"
	else
		"$GO" test -race -timeout 40m "$@"
	fi
}

report() {
	if [ -n "${TEST_JSON:-}" ]; then
		bash "$here/test-report.sh" "$TEST_JSON"
	fi
}

usage="usage: go-test-shard.sh <$(printf '%s' "$split_names" | tr ' ' '|')> <i> <n> | rest"

run_shard() { # <名前> <i> <n>
	local name_of_pkg="$1" idx="$2" total="$3" pkg list names mine chunk name next
	pkg="$pkg_prefix$name_of_pkg"
	case "$idx" in '' | *[!0-9]*) die "$name_of_pkg の番号が数でない: '$idx'" ;; esac
	case "$total" in '' | *[!0-9]*) die "$name_of_pkg の台の数が数でない: '$total'" ;; esac
	if [ "$total" -lt 1 ] || [ "$idx" -lt 1 ] || [ "$idx" -gt "$total" ]; then
		die "番号が範囲の外: $idx / $total"
	fi
	list="$("$GO" test -race -list '.*' "$pkg")" || die "試験の名前の一覧を取れなかった"
	names="$(printf '%s\n' "$list" | grep -E '^(Test|Example|Fuzz)[^[:space:]]*$' | LC_ALL=C sort -u)"
	[ -n "$names" ] || die "試験の名前の一覧が空"
	mine="$(printf '%s\n' "$names" | awk -v i="$idx" -v n="$total" '(NR - 1) % n == i - 1')"
	[ -n "$mine" ] || die "$name_of_pkg の台 $idx / $total の割り当てが空"

	[ -z "${TEST_JSON:-}" ] || : >"$TEST_JSON"
	chunk=""
	flush() {
		[ -n "$chunk" ] || return 0
		run_go_test -run "^($chunk)\$" "$pkg" || status=1
		chunk=""
	}
	while IFS= read -r name; do
		[ -n "$name" ] || continue
		if [ -z "$chunk" ]; then
			next="$name"
		else
			next="$chunk|$name"
		fi
		# "^(" と ")$" の 4 バイトを含めて上限以下に収める。
		# バイト数で数える（UTF-8 のロケールだと ${#next} は文字数になる）。
		if [ -n "$chunk" ] && [ $(($(LC_ALL=C; printf '%s' "$next" | wc -c) + 4)) -gt "$max_bytes" ]; then
			flush
			next="$name"
		fi
		chunk="$next"
	done <<EOF2
$mine
EOF2
	flush
}

mode="${1:-}"
case "$mode" in
rest)
	pkgs="$("$GO" list ./...)" || die "パッケージの一覧を取れなかった"
	excluded=""
	for split in $split_names; do
		excluded="$excluded${excluded:+
}$pkg_prefix$split"
	done
	# 改行で区切った各行が 1 つの固定文字列になり、行の全体が一致するものだけを除く（配下は残る）。
	rest="$(printf '%s\n' "$pkgs" | grep -v -x -F "$excluded")"
	[ -n "$rest" ] || die "分けるパッケージ以外のパッケージが無い"
	[ -z "${TEST_JSON:-}" ] || : >"$TEST_JSON"
	# shellcheck disable=SC2086
	run_go_test $rest || status=1
	;;
*)
	found=""
	for split in $split_names; do
		[ "$split" != "$mode" ] || found=1
	done
	[ -n "$found" ] || die "$usage"
	run_shard "$mode" "${2:-}" "${3:-}"
	;;
esac

report
exit "$status"
