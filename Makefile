.PHONY: demo-team sqlc sqlc-check schema-check e2e-auth e2e-voting screenshots release release-snapshot

demo-team:
	docker compose exec kudoretro /usr/local/bin/kudoretro team seed-demo --name "$(or $(NAME),Demo Team)" --members "$(or $(MEMBERS),10)"

sqlc:
	go tool -modfile=tools/go.mod sqlc generate

schema-check:
	go test ./internal/adapters/sqlite -run '^TestConsolidatedSchemaMatchesMigrationChain$$'

sqlc-check: schema-check
	go tool -modfile=tools/go.mod sqlc diff

e2e-auth:
	npm --prefix e2e ci --no-audit --no-fund
	cd e2e && npx playwright install chromium
	node e2e/auth.mjs

e2e-voting:
	npm --prefix e2e ci --no-audit --no-fund
	cd e2e && npx playwright install chromium
	node e2e/voting.mjs
	E2E_TLS_INSECURE=1 node e2e/tls.mjs

screenshots:
	npm --prefix e2e ci --no-audit --no-fund
	cd e2e && npx playwright install chromium
	node e2e/readme-media.mjs

release:
	./scripts/release.sh publish

release-snapshot:
	./scripts/release.sh snapshot
