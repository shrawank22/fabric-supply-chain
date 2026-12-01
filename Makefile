# Convenience targets for the supply chain example; README.md documents each step.
# `make help` lists them. fabricctl is $FABRICCTL, else bin/fabricctl, else fabricctl on PATH
# (the same lookup as scripts/lib.sh).
FC := $(shell . scripts/lib.sh 2>/dev/null && echo "$$FC")

.PHONY: help fabricctl test ui up apis ui-start simulate stop down e2e

help:                      ## list the targets
	@grep -E '^[a-z0-9-]+:.*## ' $(MAKEFILE_LIST) | sed 's/:.*## /\t/' | expand -t 12

fabricctl:                 ## download the pinned fabricctl release to bin/fabricctl
	scripts/get-fabricctl.sh

test:                      ## chaincode unit tests, client vet
	cd chaincode && go test -count=1 ./...
	cd client && go vet ./...

ui:                        ## typecheck and build the web UI
	cd ui && npm ci --no-audit --no-fund && npm run build

up: need-fabricctl         ## start the network (~4 min)
	$(FC) up

apis:                      ## connection profiles + one REST API per identity
	scripts/start-apis.sh

ui-start:                  ## serve the web UI on http://127.0.0.1:5173
	scripts/start-ui.sh

simulate:                  ## the full supply chain flow against the APIs, with assertions
	scripts/simulate.sh

stop:                      ## stop the REST APIs and the UI
	scripts/stop-apis.sh

down: need-fabricctl       ## stop the APIs/UI, remove the network and all its data, wallets and logs
	scripts/stop-apis.sh
	$(FC) clean -y
	rm -rf .profiles .run

e2e:                       ## full end-to-end run on a throw-away network (15-25 min)
	tests/e2e.sh

need-fabricctl:
	@test -n "$(FC)" || { echo "fabricctl not found: run 'make fabricctl' (or set FABRICCTL)" >&2; exit 1; }
.PHONY: need-fabricctl
