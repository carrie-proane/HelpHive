.PHONY: setup start stop restart logs test check benchmark integration
.DEFAULT_GOAL := start

setup:
	@if [ ! -f .env ]; then \
		(umask 077; cp .env.example .env); \
	fi
	@if ! grep -q '^JWT_SECRET=.' .env; then \
		secret=$$(openssl rand -hex 32) && \
		if grep -q '^JWT_SECRET=' .env; then \
			sed -i "s/^JWT_SECRET=.*/JWT_SECRET=$$secret/" .env; \
		else \
			printf '\nJWT_SECRET=%s\n' "$$secret" >> .env; \
		fi; \
	fi

start: setup
	@if [ -f helphive-image.tar.gz ]; then \
		image=$$(cat helphive-image.txt) && \
		(docker image inspect "$$image" >/dev/null 2>&1 || docker image load -i helphive-image.tar.gz) && \
		docker compose up -d; \
	else \
		docker compose up -d --build; \
	fi
	@echo 'HelpHive is available at http://localhost:3000'

stop:
	docker compose down

restart:
	docker compose restart

logs:
	docker compose logs -f

test:
	cd backend && go test ./...

check:
	cd backend && go vet ./...
	cd backend && go test -race -cover ./...

benchmark:
	cd backend && go test -run '^$$' -bench . -benchmem ./internal/task ./internal/httpapi

integration:
	bash scripts/test-integration.sh
