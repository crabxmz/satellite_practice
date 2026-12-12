.PHONY: dev-api dev-api-demo demo dev-web test test-api test-web e2e build docker

dev-api:          ## run the Go API on :8080 (live StriX TLEs from CelesTrak; demo data if unreachable)
	cd backend && go run ./cmd/server

dev-api-demo:     ## run the Go API with the synthetic demo constellation (offline, reproducible)
	cd backend && TLE_SOURCE=demo go run ./cmd/server

demo:             ## API with a 30x simulation clock and occasional failures, to watch plans execute
	cd backend && SIM_SPEED=30 SIM_UPLINK_FAIL_RATE=0.1 SIM_PAYLOAD_FAIL_RATE=0.1 go run ./cmd/server

dev-web:          ## run the Vite dev server on :5173 (proxies /api to :8080)
	cd frontend && npm run dev

test: test-api test-web

test-api:
	cd backend && go vet ./... && go test -race ./...

test-web:
	cd frontend && npm run typecheck && npm test

e2e:              ## browser test of the main workflow (builds the UI, starts the API on :8090)
	cd frontend && npm run build && npx playwright test

build:
	cd frontend && npm run build
	cd backend && go build -o bin/server ./cmd/server

docker:
	docker build -t stallite-practice .
