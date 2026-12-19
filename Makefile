# Makefile — 品質ゲートの入口。macOS の GNU Make 3.81 と Linux の GNU Make の
# 両方で動く書き方にする（bash 拡張構文や GNU Make 4 以降専用の機能は使わない）。

GOLANGCI_LINT_VERSION := v2.10.1
BUILD_DIR := build
BINARY := $(BUILD_DIR)/flywheel
# 検査（vet・test・golangci-lint）の go のコマンドに -trimpath を渡す。作業ツリーの場所が違ってもビルドのキャッシュを共有するため。
# 利用者が GOFLAGS を設定していれば、その値の前に足す（Make 3.81 でも動く書き方）。
# build だけは -trimpath を外す（-trimpath だとビルド情報に -ldflags が残らず、配布版が flywheel update の同一性の検査に通らなくなる）。
export GOFLAGS := -trimpath $(GOFLAGS)
# UI（web/）。ビルド成果物は internal/server/dist/ui（git の追跡外）へ出て、go:embed で
# バイナリへ入る。Node が無くても go build は通る（最小の index.html を返す）。
NPM := npm
WEB_DIR := web

.PHONY: check check-light gate gate-pr gate-pr-rerun e2e e2e-real schema-real agents-real skills-real ui-install ui-check ui-lint ui-test ui-build fmt-check vet lint test build print-golangci-lint-version clean

## check はすべての品質ゲートを順に実行する。1 つでも失敗すれば非 0 で終わる。
## UI の lint・テスト・ビルドを先に実行し、その成果物を埋め込んだ状態で go test・go build を行う。
## コミット済みのファイルは書き換えない（成果物は追跡外の internal/server/dist/ui へ出る）。
check: ui-lint ui-test ui-build fmt-check vet lint test build

## check-light: check から Go の全試験（test）だけを除いたもの。main への push の CI が使う（フルは CI の手動の起動）。
check-light: ui-lint ui-test ui-build fmt-check vet lint build

## ui-check: UI のゲート（lint・テスト・ビルド）だけを実行する。
ui-check: ui-lint ui-test ui-build

## ui-install: npm の依存をロックファイルどおりに入れる（package-lock.json が新しいときだけ）。
ui-install: $(WEB_DIR)/node_modules/.install-stamp

# 印は npm ci が成功した後にだけ作る（npm ci は node_modules を作り直すため、
# ディレクトリの更新時刻を印にすると失敗した install が再実行されない）。
$(WEB_DIR)/node_modules/.install-stamp: $(WEB_DIR)/package-lock.json
	@echo "==> npm ci (web)"
	cd $(WEB_DIR) && $(NPM) ci
	@touch $(WEB_DIR)/node_modules/.install-stamp

## e2e: UI のブラウザの E2E（Playwright。偽の API の mock モードで画面を操作する）。make check には入れない。
## 本物の serve に向けた試験（web/e2e-real/）は流さない（make e2e-real）。
## 初回は cd web && npx playwright install chromium が要る（落とせない環境では PLAYWRIGHT_CHANNEL=chrome で手元の Chrome を使う）。
## ブラウザが無いときは、何をすればよいかを出して落とす（web/scripts/check-browser.mjs）。
e2e: ui-install
	@echo "==> check browser (web)"
	cd $(WEB_DIR) && node scripts/check-browser.mjs
	@echo "==> npm run e2e (web)"
	cd $(WEB_DIR) && $(NPM) run e2e

## gate-pr: タスクの PR の品質ゲート（claude-harness の品質ゲートの宣言 .claude-harness/quality-gate.json が呼ぶ）。
## PR の宛先が統合ブランチなら変えた所だけの軽い検査、それ以外と宛先を判定できないときは make gate（scripts/gate-pr.sh）。
gate-pr:
	@MAKE="$(MAKE)" sh scripts/gate-pr.sh

## gate-pr-rerun: gate-pr の回し直し。軽い検査で、同じ中身に対して前に通った分を飛ばし、落ちた分・済んでいない分だけを回す
## （前の結果が無い・中身が変わっていれば全部。フルの make gate になる宛先では全部）。品質ゲートの宣言の rerun から呼ぶ（flywheel#1901）。
gate-pr-rerun:
	@MAKE="$(MAKE)" GATE_PR_RERUN=1 sh scripts/gate-pr.sh

## gate: フルのゲート。make check に続けて make e2e を流す（CI のフルは同じ中身を別の手順・ジョブで流す）。
## システム reflect の昇格前検査で回す（.claude-harness/promotion-gate.json が呼ぶ）。
gate:
	$(MAKE) check
	$(MAKE) e2e

## e2e-real: 課題のツリー・フォローアップの一覧・「いま進められること」・計画の承認のブラウザの E2E を、本物の flywheel serve に向けて流す（Playwright。web/e2e-real/）。
## make check と make e2e には入れない。ui-build と build の後に、準備の段（web/e2e-real/global-setup.ts）が
## 一時ディレクトリへ種のストア（Go の TestE2ESeed）を作り、build/flywheel を serve --port 0 で起動する。
## 委譲の子の環境（FLYWHEEL_DELEGATED_RUN がある）では serve が拒否されて失敗する（CI のジョブ e2e-real で流す）。
e2e-real: ui-build build
	@echo "==> npm run e2e:real (web)"
	cd $(WEB_DIR) && $(NPM) run e2e:real

## schema-real: claude・Codex へ渡す出力の型のすべてを実物の API に 1 回ずつ通し、型が断られないことを確かめる。
## 認証と費用が要るので make check と make gate には入れない。claude と codex を引ける PATH で回す。
## claude のモデルの既定は haiku（FLYWHEEL_SCHEMA_REAL_CLAUDE_MODEL で変える）。回す条件は CLAUDE.md の品質方針。
schema-real:
	FLYWHEEL_SCHEMA_REAL_TEST=1 FLYWHEEL_SCHEMA_REAL_PATH="$$PATH" go test -count=1 -v -timeout 40m -parallel 4 -run '^TestRealOutputSchemas$$' ./internal/invoker ./internal/flow/engine

## agents-real: サブエージェントの定義を claude --agents で渡す前提を、実物の claude で確かめる（渡したサブエージェントを名前で呼べる・
## --resume の続きでも呼べる・指示文の @名前 が文字のまま届く・tools・model・effort の欄で起動が拒まれない）。
## 認証と費用が要るので make check と make gate には入れない。claude を引ける PATH で回す。
## 主役のモデルの既定は sonnet（FLYWHEEL_AGENTS_REAL_CLAUDE_MODEL で変える）。
agents-real:
	FLYWHEEL_AGENTS_REAL_TEST=1 FLYWHEEL_AGENTS_REAL_PATH="$$PATH" go test -count=1 -v -timeout 20m -run '^TestRealAgentsArg$$' ./internal/flow/engine

## skills-real: ステップの skills を claude へ渡す前提を、実物の claude で確かめる（写しの SKILL.md と参照ファイルを読んで従う・指示文に「スキルを呼ばない」とあっても従う・
## --disallowedTools の Skill が受け付けられ環境の同じ名前のスキルが動かない・写しのスクリプトを default・acceptEdits・auto で動かせるか〔合否にしない〕）。
## 認証と費用が要るので make check と make gate には入れない。claude を引ける PATH で回す。モードごとの結果は RESULT mode=… の行に出る。
## 主役のモデルの既定は sonnet（FLYWHEEL_SKILLS_REAL_CLAUDE_MODEL で変える）。
skills-real:
	FLYWHEEL_SKILLS_REAL_TEST=1 FLYWHEEL_SKILLS_REAL_PATH="$$PATH" go test -count=1 -v -timeout 30m -run '^TestRealSkillsArg$$' ./internal/flow/engine

## ui-lint: UI の lint（Biome）。
ui-lint: ui-install
	@echo "==> npm run lint (web)"
	cd $(WEB_DIR) && $(NPM) run lint

## ui-test: UI のテスト（Vitest）。
ui-test: ui-install
	@echo "==> npm run test (web)"
	cd $(WEB_DIR) && $(NPM) run test

## ui-build: UI のビルド（Vite）。成果物は internal/server/dist/ui へ出る。
ui-build: ui-install
	@echo "==> npm run build (web)"
	cd $(WEB_DIR) && $(NPM) run build

## fmt-check: gofmt -l . の出力が空であることを確認する。
fmt-check:
	@echo "==> gofmt -l ."
	@files="$$(gofmt -l .)"; \
	if [ -n "$$files" ]; then \
		echo "gofmt found unformatted files:"; \
		echo "$$files"; \
		exit 1; \
	fi

## vet: go vet ./... が終了コード 0 で終わることを確認する。
vet:
	@echo "==> go vet ./..."
	go vet ./...

## lint: golangci-lint run。事前にインストール済みの版が GOLANGCI_LINT_VERSION と
## 一致することを検査してから実行する。
lint:
	@echo "==> golangci-lint run (want $(GOLANGCI_LINT_VERSION))"
	@installed="$$(golangci-lint version 2>/dev/null | sed -n 's/.*version v\{0,1\}\([0-9][0-9.]*\).*/\1/p')"; \
	wanted="$$(echo $(GOLANGCI_LINT_VERSION) | sed 's/^v//')"; \
	if [ "$$installed" != "$$wanted" ]; then \
		echo "golangci-lint version mismatch: installed=v$$installed want=$(GOLANGCI_LINT_VERSION)"; \
		echo "(see 'make print-golangci-lint-version' for the pinned version)"; \
		exit 1; \
	fi
	golangci-lint run --allow-parallel-runners

## test: go test -race ./... が終了コード 0 で終わることを確認する。-timeout 40m はパッケージごとにかかる。main の CI（Linux・a1f98906・run 47376130139）の実測では、最も遅いパッケージは internal/core 1199 秒（約 20 分）、internal/server 1139 秒、internal/cli 632 秒、internal/core/internal/store 528 秒で、20m の制限にほぼ達していた（flywheel#1530）。パッケージは並列に走り互いの CPU を奪うので、1 パッケージの時間は走るパッケージの組み合わせで大きく振れる。そのため実測の 2 倍の 40m を置く。
## TEST_JSON にファイルを渡すと（CI が渡す）、go test -json の出力をそのファイルへ書き、scripts/test-report.sh で失敗の出力と遅い試験の上位 20 件を作る（flywheel#1534）。
## 渡さなければ（手元の既定）、従来どおり go test の出力をそのまま出す。成否はどちらも go test の終了コード。
test:
	@echo "==> go test -race ./..."
ifeq ($(strip $(TEST_JSON)),)
	go test -race -timeout 40m ./...
else
	@go test -race -timeout 40m -json ./... > "$(TEST_JSON)"; status=$$?; bash scripts/test-report.sh "$(TEST_JSON)"; exit $$status
endif

## build: CGO_ENABLED=0 go build ./cmd/flywheel。成果物は build/ 配下（.gitignore 済み）へ出す。
## flywheel の作業ツリーは .git がファイルで、Go の VCS の刻印は外側のリポジトリのコミットを拾う。
## そのため、この作業ディレクトリの git からコミット・時刻・未コミットの変更の有無を取り、-ldflags -X で刻む
## （internal/core/version.go の stampRevision 等。刻印があればそちらが優先される）。git が使えなければ刻まない。
## Go の VCS の刻印は -buildvcs=false で外す（刻印できない場所で、外側のリポジトリのコミットが入らないように。commit は unknown になる）。
CORE_PKG := github.com/masanami/flywheel/internal/core
# git のリポジトリの root がこの作業ディレクトリのときだけ刻む（配布物の展開先が別のリポジトリの下でも、外側のコミットを刻まない）。
STAMP_REV = $(if $(filter $(shell git rev-parse --show-toplevel 2>/dev/null),$(shell pwd -P)),$(shell git rev-parse HEAD 2>/dev/null))
STAMP_TIME = $(shell TZ=UTC0 git log -1 --format=%cd --date=format-local:%Y-%m-%dT%H:%M:%SZ HEAD 2>/dev/null)
STAMP_MOD = $(if $(shell git status --porcelain 2>/dev/null),true,false)
build: export GOFLAGS := $(GOFLAGS) -trimpath=false
build:
	@echo "==> CGO_ENABLED=0 go build ./cmd/flywheel"
	@mkdir -p $(BUILD_DIR)
	CGO_ENABLED=0 go build -buildvcs=false -ldflags "$(if $(STAMP_REV),-X $(CORE_PKG).stampRevision=$(STAMP_REV) -X $(CORE_PKG).stampTime=$(STAMP_TIME) -X $(CORE_PKG).stampModified=$(STAMP_MOD))" -o $(BINARY) ./cmd/flywheel

## print-golangci-lint-version: CI がインストールする版を読み取るための出力。
print-golangci-lint-version:
	@echo $(GOLANGCI_LINT_VERSION)

clean:
	rm -rf $(BUILD_DIR)
