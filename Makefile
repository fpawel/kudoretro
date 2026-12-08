.PHONY: demo-team sqlc sqlc-check

demo-team:
	docker compose exec kudoretro /usr/local/bin/kudoretro team seed-demo --name "$(or $(NAME),Demo Team)" --members "$(or $(MEMBERS),10)"

sqlc:
	/usr/local/go/bin/go tool -modfile=tools/go.mod sqlc generate

sqlc-check:
	/usr/local/go/bin/go tool -modfile=tools/go.mod sqlc diff
