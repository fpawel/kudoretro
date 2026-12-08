.PHONY: demo-team

demo-team:
	docker compose exec kudoretro /usr/local/bin/kudoretro team seed-demo --name "$(or $(NAME),Demo Team)" --members "$(or $(MEMBERS),10)"
