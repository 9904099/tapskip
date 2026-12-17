.PHONY: all deps web offline windows test check live android check-live measure-live check-legacy-directory check-padrelay-client

all: offline windows

deps:
	npm --prefix frontend ci --no-fund --no-audit
	go mod download

web:
	npm --prefix frontend run build

offline: web
	mkdir -p build out
	GOOS=js GOARCH=wasm go build -trimpath -buildvcs=false -ldflags='-s -w' -o build/lab.wasm ./cmd/preview
	node scripts/offline.mjs

windows: web
	mkdir -p out
	CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -buildvcs=false -tags desktop,production -ldflags='-s -w -H windowsgui' -o out/TapSkip-Windows-x64.exe .

test:
	go test -race -cover ./internal/lab
	go vet ./internal/lab

check: all test
	npm --prefix frontend test
	CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go vet -tags desktop,production .
	go mod verify
	sha256sum out/TapSkip-Lab.html out/TapSkip-Windows-x64.exe

# The live workspace has a separate build graph. Preserve the offline lab.
live:
	npm --prefix frontend run build:live
	bash scripts/desktop2.sh

android:
	bash android/build.sh

check-live: live
	go test -race -count=1 -cover ./internal/... ./cmd/desk2
	go vet ./internal/... ./cmd/desk2
	go mod verify
	node frontend/tests/legacy.mjs
	node frontend/tests/video.mjs
	npm --prefix frontend run test:live
	go build -o build/bridge2 ./cmd/bridge2
	xvfb-run -a -s "-screen 0 640x360x24" node frontend/tests/system-bridge.mjs
	xvfb-run -a -s "-screen 0 640x360x24" node frontend/tests/system.mjs
	xvfb-run -a -s "-screen 0 640x360x24" node frontend/tests/bridge-system.mjs

check-legacy-directory:
	node scripts/compat-legacy-directory.mjs

check-padrelay-client:
	node scripts/compat-padrelay-pc-client.mjs

measure-live: live
	node frontend/tests/measure.mjs 30
	node frontend/tests/continuity.mjs

soak-board:
	node frontend/tests/soak.mjs --seconds 60
