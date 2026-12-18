.PHONY: all build test tmpl-check sync-client build-handlers test-handlers install clean screenshots gifs shots plugin

BIN := handcar
# The client is vendored from the @livetemplate/client version pinned in
# handlers/package.json, the same pin the handlers compile against. To vendor
# an unreleased local build instead: make sync-client CLIENT_DIR=../client
HANDLERS := handlers
CLIENT_DIR ?= $(HANDLERS)/node_modules/@livetemplate/client
CLIENT_JS_SRC := $(CLIENT_DIR)/dist/livetemplate-client.browser.js
CLIENT_JS_DST := internal/assets/client/livetemplate-client.browser.js
CLIENT_CSS_SRC := $(CLIENT_DIR)/livetemplate.css
CLIENT_CSS_DST := internal/assets/client/livetemplate.css

all: build

$(HANDLERS)/node_modules: $(HANDLERS)/package-lock.json
	cd $(HANDLERS) && npm ci

# handcar's attribute handlers (handlers/src), built into
# internal/assets/handlers/handcar-handlers.js and committed like the client.
build-handlers: $(HANDLERS)/node_modules
	cd $(HANDLERS) && npm run build

test-handlers: $(HANDLERS)/node_modules
	cd $(HANDLERS) && npm test

sync-client: $(HANDLERS)/node_modules
	@test -f $(CLIENT_JS_SRC) || (echo "missing $(CLIENT_JS_SRC)" && exit 1)
	@test -f $(CLIENT_CSS_SRC) || (echo "missing $(CLIENT_CSS_SRC)" && exit 1)
	cp $(CLIENT_JS_SRC) $(CLIENT_JS_DST)
	cp $(CLIENT_CSS_SRC) $(CLIENT_CSS_DST)
	@echo "synced $(CLIENT_JS_DST) ($$(wc -c < $(CLIENT_JS_DST)) bytes)"
	@echo "synced $(CLIENT_CSS_DST) ($$(wc -c < $(CLIENT_CSS_DST)) bytes)"

build: sync-client build-handlers
	go build -o $(BIN) .

test: test-handlers
	go test ./...

# the templates/ set is whitespace-significant — no reflow formatter can touch it
# safely (see CLAUDE.md). This guards a hand-edit: green = rendered output is
# unchanged (safe reformat); red = the edit changed what the browser renders.
# After an intentional content change, regenerate the golden:
#   go test -run TestTemplateOutputSignature -update-sig .
tmpl-check:
	go test -run TestTemplateOutputSignature -count=1 .

install: sync-client build-handlers
	go install .

clean:
	rm -f $(BIN) $(CLIENT_JS_DST) $(CLIENT_CSS_DST)

# The Claude Code plugin (plugin/) holds copies of the skill and of install.sh,
# because a plugin is installed as that folder alone. Run this after a change
# to any of them; TestPluginSkillMatches fails until you do.
plugin:
	cp skill/SKILL.md skill/reference.md plugin/skills/handcar/
	cp install.sh plugin/bin/install.sh

# Regenerate the captioned README screenshots in docs/ (needs chromium).
screenshots:
	bash cmd/screenshot/capture-readme.sh

# Regenerate the animated README GIFs in docs/ (needs chromium; pure-Go encode).
gifs:
	bash cmd/screenshot/capture-gifs.sh

# Regenerate the run's stop screenshots, the pull request review shot and the
# run timeline GIF in docs/, from the browser tests that drive those pages
# (needs chromium).
shots:
	HANDCAR_CAPTURE_DIR=$(CURDIR)/docs GOWORK=off go test -tags=browser -count=1 \
		-run 'TestE2E_ExecPlanGoalReview|TestE2E_ExecCodeReview|TestE2E_PullRequestReview' ./e2e/
	GOWORK=off go run ./cmd/screenshot -timeline -out $(CURDIR)/docs
	rm -f $(CURDIR)/docs/timeline-*.png $(CURDIR)/docs/stop-code-review.png $(CURDIR)/docs/stop-last-review.png
