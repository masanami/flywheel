# 刷新版のビルドと検査。リポジトリ直下の従来版には触れない。
SHELL := /bin/sh
BIN := ui/node_modules/.bin
UI_SRC := $(shell find ui/src ui/public ui/index.html ui/vite.config.js ui/tsconfig.json -type f)

.PHONY: build check check-ci test unit e2e e2e-issue arch model

build: internal/server/dist/index.html
	CGO_ENABLED=0 go build -trimpath -o build/flywheel ./cmd/flywheel

# 画面の依存は ../web の lockfile を共有し、版を二重に管理しない。
ui/node_modules:
	@test -d ../web/node_modules || (cd ../web && npm ci)
	ln -s ../../web/node_modules ui/node_modules

internal/server/dist/index.html: $(UI_SRC) | ui/node_modules
	cd ui && node_modules/.bin/tsc --noEmit
	find internal/server/dist -type f ! -name .gitkeep -delete
	cd ui && node_modules/.bin/vite build --logLevel warn

# 依存の方向だけを確かめる（数秒）。
arch:
	go test ./internal/arch

unit: internal/server/dist/index.html
	go test $$(go list ./... | grep -v /internal/e2e)
	cd ui && node_modules/.bin/vitest run --reporter=dot

e2e: internal/server/dist/index.html
	go test -count=1 ./internal/e2e/... # 製品を別にビルドして動かすので、キャッシュした合格を使わない

# 同じ試験を、課題ごとに反映する前からの進め方の保存先で動かす。
e2e-issue: internal/server/dist/index.html
	FLYWHEEL_E2E_FLOW=issue go test -count=1 -timeout 30m ./internal/e2e/...

# 状態遷移のモデルを広い範囲でたどり、実装に誤りを入れて気づくかも確かめる（5〜11 分）。通常の検査には含まない。
model:
	MODEL_FULL=1 go test -count=1 -timeout 20m ./internal/modelcheck ./internal/resource ./internal/engine -run 'Model|Explore|Cover|Replay|Stranded|Landing' -v
	MODEL_MUTANTS=1 go test -count=1 -timeout 20m ./internal/resource ./internal/engine -run 'CatchesWrongImplementation|CatchWrongImplementation' -v

test: unit e2e

# CI では OS の隔離機能に依存しない範囲を検査する。依存方向の試験は unit に含む。
check-ci: build
	@test -z "$$(gofmt -l cmd internal)" || (gofmt -l cmd internal; echo "gofmt が必要です"; exit 1)
	go vet ./...
	$(MAKE) unit

check: check-ci
	$(MAKE) e2e
