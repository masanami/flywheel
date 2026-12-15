#!/bin/sh
# gate-pr.sh — タスクの PR の品質ゲート（make gate-pr の本体。.claude-harness/quality-gate.json が呼ぶ）。
# POSIX sh で書く（macOS と Linux の両方で動かす）。
#
# --promotion は統合した全タスクを origin/main と比較する。影響範囲を絞れない変更はフルに戻す。
# PR の宛先が統合ブランチ（integration/…）なら軽い検査、それ以外と宛先を判定できないときはフルの make gate を回す。
# 宛先の判定:
#   0. 環境変数 HARNESS_PR_BASE があれば、その宛先（フローの品質ゲートのステップ〔quality-gate.sh --base〕が渡す。フローは PR を
#      作る前に品質ゲートを回すので、1 と 2 では宛先を読めない。ブランチ名の形でない値は無いものとして扱う）
#   1. いまのブランチ名を head にする開いた PR があれば、その宛先（gh pr list --head。複数あれば、すべてが integration/… のときだけ軽い検査）
#   2. 無い・gh が使えなければ、いまのブランチの上流（remote が origin の branch.<名前>.merge。作業ツリーは origin の宛先から切るので、
#      上流が宛先を指す。自分のブランチ名を上流にしていれば、判定できない扱いになる）
#
# 軽い検査: gofmt・vet・golangci-lint・build は全体。go test -race -count=1 は、PR の宛先との merge-base からの差分
# （未コミットと追跡外を含む）のファイルがあるパッケージと、それに依存するパッケージ（テストの import を含む）だけ。
# Go のファイルの差分が無ければ go test を飛ばす。go.mod・go.sum・Makefile・.golangci.yml・このスクリプト・
# .claude-harness/ の宣言の差分があれば全パッケージを試す。
# web/ の差分があるときだけ、UI のゲート（make ui-check）と make e2e を流す。
# 差分の外に残る回帰は、main の軽量 CI とリリース対象のフル CI で検査する。
#
# 手元の切り替え（作業者を何本も並べて負荷が高い間だけ使う）: 環境変数 FLYWHEEL_GATE_PR_LIGHT=1 か、
# ファイル ${XDG_CONFIG_HOME:-$HOME/.config}/flywheel-dev/gate-pr-light があるときは、宛先が統合ブランチでなくても
# 軽い検査にする。拾えないものは main の軽量 CI とリリース前のフル CIで拾う。リポジトリには置かない。
#
# 回し直し（make gate-pr-rerun。環境変数 GATE_PR_RERUN=1。flywheel#1901）: 軽い検査で、同じ中身（HEAD・未コミットの変更・追跡外の
# ファイルが前と同じ）に対して前に通った分（ステップと、go test が ok を出したパッケージ）を飛ばし、落ちた分・済んでいない分だけを回す。
# 前に通った分は、git の置き場（git rev-parse --absolute-git-dir の下の gate-pr-state）に、中身のハッシュと一緒に、通るたびに控える
# （途中で止められても、そこまでに通った分は残る）。中身が前と違う・控えが無いなら、全部を回す。回し直しでない実行は、控えを
# 作り直してから回す。フルの make gate になる宛先では、回し直しでも全部を回す。
set -eu

MAKE=${MAKE:-make}
rerun=false
if [ "${GATE_PR_RERUN:-}" = 1 ]; then rerun=true; fi

full() {
	echo "==> gate-pr: full gate (make gate): $1"
	exec $MAKE gate
}

root=$(git rev-parse --show-toplevel)
cd "$root"

promotion=false
if [ "${1:-}" = "--promotion" ]; then
	promotion=true
	rerun=false
	# 昇格用の作業ツリーは detached HEAD。直前に取り込んだ main との比較に限定する。
	bases=main
	main=$(git rev-parse --verify refs/remotes/origin/main) || full "cannot resolve origin/main"
	git merge-base --is-ancestor "$main" HEAD || full "main is not integrated"
else
	branch=$(git symbolic-ref -q --short HEAD) || full "cannot tell the destination of the pull request (detached HEAD)"
	bases=""
	case "${HARNESS_PR_BASE:-}" in
	"" | -* | *[!A-Za-z0-9._/-]*) ;;
	*) bases=$HARNESS_PR_BASE ;;
	esac
	if [ -z "$bases" ] && command -v gh >/dev/null 2>&1; then
		bases=$(gh pr list --head "$branch" --state open --json baseRefName --jq '.[].baseRefName' 2>/dev/null) || bases=""
	fi
	if [ -z "$bases" ]; then
		remote=$(git config --get "branch.$branch.remote") || remote=""
		merge=$(git config --get "branch.$branch.merge") || merge=""
		# 自分と同じ名前の上流は宛先を示さない（PR の head と宛先は同じにならない）。
		if [ "$remote" = "origin" ] && [ "$merge" != "refs/heads/$branch" ]; then
			bases=${merge#refs/heads/}
		fi
	fi
	[ -n "$bases" ] || full "cannot tell the destination of the pull request"
	light_switch=false
	if [ "${FLYWHEEL_GATE_PR_LIGHT:-}" = 1 ] || [ -e "${XDG_CONFIG_HOME:-$HOME/.config}/flywheel-dev/gate-pr-light" ]; then
		light_switch=true
	fi
	for base in $bases; do
		case "$base" in
		integration/?*) ;;
		*)
			if [ "$light_switch" = true ]; then
				echo "==> gate-pr: the local light switch is on; using the light gate for $base"
			else
				full "the destination is not an integration branch ($base)"
			fi
			;;
		esac
	done
fi

# 差分は PR の宛先（統合ブランチ）との merge-base から取る。先に統合ブランチへ入ったタスクの変更は、
# そのタスクの PR で試し済みなので数えない。宛先が 2 つ以上なら origin/main と比べる（多く試す側に倒す）。
set -- $bases
if [ $# -eq 1 ]; then cmp="origin/$1"; else cmp=origin/main; fi
if [ "$promotion" = true ]; then cmp=$main; fi
mb=$(git merge-base "$cmp" HEAD) || full "cannot find the merge base with $cmp"

tmp=$(mktemp -d "${TMPDIR:-/tmp}/gate-pr.XXXXXX")
trap 'rm -rf "$tmp"' EXIT
# 名前の変更は削除と追加の 2 件にする（移動元のパッケージも試す）。
git -c core.quotepath=false diff --name-only --no-renames "$mb" -- >"$tmp/changed"
git -c core.quotepath=false ls-files --others --exclude-standard >>"$tmp/changed"

if [ "$promotion" = true ]; then
	# パッケージを消すと go list では元の依存関係が分からない。
	git diff --no-renames --quiet --diff-filter=D "$mb" -- '*.go' || full "Go files removed"
	while IFS= read -r path; do
		case "$path" in
		internal/core/internal/store/migrations/*|*/migrate.go|web/package*.json|web/*config.*|web/biome.json|web/scripts/*)
			full "migration, dependency or build change: $path" ;;
		*.go|web/*|docs/*|README.md|CLAUDE.md) ;;
		*) full "cannot narrow the impact of $path" ;;
		esac
	done <"$tmp/changed"
fi

web=false
if grep -q '^web/' "$tmp/changed"; then web=true; fi
scope=none
if grep -q -E '^(go\.mod|go\.sum|Makefile|\.golangci\.yml|scripts/gate-pr\.sh|\.claude-harness/.*\.json)$' "$tmp/changed"; then
	scope=all
elif grep -q '\.go$' "$tmp/changed"; then
	scope=changed
fi

echo "==> gate-pr: light gate (destination: $(echo $bases), merge base: $mb, web: $web, go test: $scope)"

# 通った分の控え。中身のハッシュ（HEAD・未コミットの変更・追跡外のファイル）が前と同じで、回し直しのときだけ使う。
state=$(git rev-parse --absolute-git-dir)/gate-pr-state
key=$({
	git rev-parse HEAD
	git diff HEAD
	git ls-files --others --exclude-standard | while IFS= read -r f; do
		printf '%s ' "$f"
		git hash-object -- "$f" 2>/dev/null || echo unreadable
	done
} | git hash-object --stdin)
if [ "$rerun" = true ] && [ -f "$state/key" ] && [ "$(cat "$state/key")" = "$key" ]; then
	echo "==> gate-pr: rerun: skipping what already passed on this tree"
else
	if [ "$rerun" = true ]; then echo "==> gate-pr: rerun: nothing recorded for this tree; running everything"; fi
	rm -rf "$state"
	mkdir -p "$state"
	printf '%s\n' "$key" >"$state/key"
fi
: >>"$state/passed"
passed() { grep -q -x -F -- "$1" "$state/passed"; }
# stage <名前> <make のターゲット…>: 前に通っていれば飛ばす。通ったら控える。
stage() {
	name=$1
	shift
	if passed "stage:$name"; then
		echo "==> gate-pr: rerun: skip $name (passed before)"
		return 0
	fi
	$MAKE "$@"
	echo "stage:$name" >>"$state/passed"
}

# UI の成果物は go:embed でバイナリへ入るので、make check と同じく Go の検査より先に作る。
if [ "$web" = true ]; then stage ui-check ui-check; fi
stage static fmt-check vet lint

pkgs=""
case "$scope" in
all) pkgs="./..." ;;
changed)
	module=$(go list -m -f '{{.Dir}}')
	go list -f '{{.ImportPath}}|{{.Dir}}|{{join .Deps " "}}|{{join .TestImports " "}} {{join .XTestImports " "}}' ./... >"$tmp/packages"
	# 差分のファイルは、いちばん近い上のディレクトリのパッケージに数える（埋め込みの資材・testdata を含む）。
	pkgs=$(MODULE_DIR="$module" awk -F'|' '
		FILENAME == ARGV[1] {
			dir = $2
			if (index(dir, ENVIRON["MODULE_DIR"] "/") == 1) dir = substr(dir, length(ENVIRON["MODULE_DIR"]) + 2)
			else dir = "."
			bydir[dir] = $1; deps[$1] = $3; tests[$1] = $4; order[++n] = $1
			next
		}
		{
			d = $0
			while (d != ".") {
				if (sub(/\/[^\/]*$/, "", d) == 0) d = "."
				if (d in bydir) { changed[bydir[d]] = 1; break }
			}
		}
		function touches(p,    list, i, m) {
			if (p in changed) return 1
			m = split(deps[p], list, " ")
			for (i = 1; i <= m; i++) if (list[i] in changed) return 1
			return 0
		}
		END {
			for (k = 1; k <= n; k++) {
				p = order[k]
				hit = touches(p)
				m = split(tests[p], imports, " ")
				for (j = 1; !hit && j <= m; j++) hit = touches(imports[j])
				if (hit) print p
			}
		}
	' "$tmp/packages" "$tmp/changed")
	;;
esac

if [ -n "$pkgs" ] && grep -q '^pkg:' "$state/passed"; then
	# 回し直し: 前に ok を出したパッケージを外す（./... はパッケージの名前へ開いてから外す）。
	if [ "$pkgs" = "./..." ]; then pkgs=$(go list ./...); fi
	rest=""
	for p in $pkgs; do
		if passed "pkg:$p"; then continue; fi
		rest="$rest $p"
	done
	pkgs=${rest# }
	if [ -z "$pkgs" ]; then echo "==> gate-pr: rerun: every Go package passed before"; fi
fi
if [ -n "$pkgs" ]; then
	echo "==> go test -race -count=1" $pkgs
	# ok を出したパッケージを、出たそばから控える（途中で止められても残る）。終了コードは go test のものを返す。
	set +e
	{
		go test -race -count=1 -timeout 40m $pkgs 2>&1
		echo "$?" >"$tmp/gotest.rc"
	} | awk -v f="$state/passed" '{ print } $1 == "ok" && $2 != "" { print "pkg:" $2 >>f; close(f) }'
	set -e
	rc=$(cat "$tmp/gotest.rc" 2>/dev/null || echo 1)
	if [ "$rc" != 0 ]; then exit "$rc"; fi
else
	echo "==> gate-pr: no Go package to test"
fi

stage build build
if [ "$web" = true ]; then stage e2e e2e; fi
echo "==> gate-pr: light gate passed"
