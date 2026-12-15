# Development. The stack's ports are bound to its host's 127.0.0.1 only:
#   backpack 8780, FalkorDB 16379, Typesense 18108.
# The stack runs on the local Docker unless BACKPACK_DOCKER_CONTEXT names
# another Docker host (a `docker context`); every command below then drives
# that host, and `make forward` brings its ports here for a browser. Remember
# it for this checkout with `BACKPACK_DOCKER_CONTEXT ?= <context>` in local.mk
# (gitignored); an environment variable overrides it. The tests are the
# exception: they never use the stack, only databases of their own, started
# on this machine's Docker and removed afterwards.
COMPOSE := docker compose -f deploy/docker-compose.yml
PORTS   := 8780 16379 18108
-include local.mk
ifdef BACKPACK_DOCKER_CONTEXT
export DOCKER_CONTEXT := $(BACKPACK_DOCKER_CONTEXT)
endif
export TYPESENSE_API_KEY ?= local-dev-only
# Optional deployment inputs (never echoed): BACKPACK_GITHUB_SECRET turns on
# GitHub's webhook; TELEGRAM_BOT_TOKEN and TELEGRAM_USER_ID (and
# BACKPACK_PUBLIC_URL) turn on questions in Telegram. `make up` and `make
# tunnel` read them from a gitignored .env.deploy file (mode 0600) at the
# repository root; a variable already set in the caller's environment wins,
# even when empty. See up.sh.

# The lowest total test coverage, in percent, the gates accept.
COVERAGE_MIN := 70

.PHONY: up tunnel down logs forward test gates lint-api coverage token reindex join-preview join join-abort

up:            ## start the whole stack, rebuilding the service
	@deploy/up.sh

tunnel:        ## start the stack and the Cloudflare tunnel (needs CLOUDFLARE_TOKEN)
	@test -n "$$CLOUDFLARE_TOKEN" || (echo "tunnel: set CLOUDFLARE_TOKEN" && exit 1)
	@deploy/tunnel-guard.sh
	@deploy/up.sh --tunnel

down:          ## stop the stack (data volumes are kept)
	$(COMPOSE) --profile tunnel stop

logs:
	@deploy/running.sh
	$(COMPOSE) logs -f backpack

forward:       ## bring a remote stack's ports to this machine over SSH
	@deploy/forward.sh $(PORTS)

test:          ## all tests, against a FalkorDB and Typesense of their own
	deploy/with-test-dbs.sh go test -race ./...

gates:         ## every gate in docs/ENGINEERING-STANDARD.md §7.3
	@test -z "$$(gofmt -l .)" || (gofmt -l . && echo "gofmt: files need formatting" && exit 1)
	go vet ./...
	@$(MAKE) --no-print-directory lint-errors
	deploy/with-test-dbs.sh go test -race -coverprofile=coverage.out ./...
	@$(MAKE) --no-print-directory coverage
	go build ./...
	@$(MAKE) --no-print-directory lint-api

lint-errors:   ## fail on an ignored error in production code (errcheck, pinned; names left out are in errcheck-excludes.txt)
	@go run github.com/kisielk/errcheck@v1.30.0 -ignoretests -exclude errcheck-excludes.txt ./...

lint-api:      ## lint api/openapi.yaml with Redocly (needs Node and npx)
	npx --yes @redocly/cli@1.34.3 lint api/openapi.yaml

coverage:      ## fail if total coverage in coverage.out is below COVERAGE_MIN
	@go tool cover -func=coverage.out | awk -v min=$(COVERAGE_MIN) \
		'/^total:/ { sub("%", "", $$3); print "coverage: " $$3 "% (minimum " min "%)"; if ($$3 + 0 < min) exit 1 }'

token:         ## make token ACTOR=<name>
	@deploy/running.sh
	@$(COMPOSE) exec backpack /backpack token create --actor $(ACTOR)

reindex:       ## rebuild every workspace's search index from the board
	@deploy/running.sh
	@$(COMPOSE) exec backpack /backpack reindex

join-preview:  ## make join-preview INTO=<slug> NAME=<name> ACTOR=<who> FROM="a b": what joining workspaces would do; writes nothing
	@test -n "$(INTO)" -a -n "$(NAME)" -a -n "$(ACTOR)" -a -n "$(FROM)" || (echo "join-preview: set INTO, NAME, ACTOR and FROM" && exit 1)
	@deploy/running.sh
	@$(COMPOSE) exec backpack /backpack join --into "$(INTO)" --name "$(NAME)" --actor "$(ACTOR)" $(FROM)

join:          ## make join INTO=<slug> NAME=<name> ACTOR=<who> FROM="a b": join workspaces into a new one (preview first: make join-preview)
	@test -n "$(INTO)" -a -n "$(NAME)" -a -n "$(ACTOR)" -a -n "$(FROM)" || (echo "join: set INTO, NAME, ACTOR and FROM" && exit 1)
	@deploy/running.sh
	@$(COMPOSE) exec backpack /backpack join --apply --into "$(INTO)" --name "$(NAME)" --actor "$(ACTOR)" $(FROM)

join-abort:    ## make join-abort INTO=<slug>: undo an interrupted join
	@test -n "$(INTO)" || (echo "join-abort: set INTO" && exit 1)
	@deploy/running.sh
	@$(COMPOSE) exec backpack /backpack join --abort --into "$(INTO)"
