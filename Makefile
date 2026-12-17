.PHONY: test

test: ## Run all the tests
	rm -f coverage.tmp && rm -f coverage.txt
	echo 'mode: atomic' > coverage.txt && go list ./... | xargs -n1 -I{} sh -c 'go test -race -covermode=atomic -coverprofile=coverage.tmp {} && tail -n +2 coverage.tmp >> coverage.txt' && rm coverage.tmp

e2e: ## Run the end-to-end check with three real daemons, one of them a coordinator (needs openssl, curl, jq)
	./scripts/e2e-remote.sh

run-daemon: ## Run the local test daemon: web UI on the tailnet with OIDC (settings in .mise.local.toml, data in .data/)
	mise exec -- ./scripts/tailnet-daemon.sh

cover: test ## Run all the tests and opens the coverage report
	go tool cover -html=coverage.txt

fmt: ## gofmt and goimports all go files
	find . -name '*.go' -not -wholename './vendor/*' | while read -r file; do gofmt -w -s "$$file"; goimports -w "$$file"; done

fmt-run: ## run gofmt all go files without changing
	find . -name '*.go' -not -wholename './vendor/*' | while read -r file; do gofmt -l -s "$$file"; done

snapshot: ## Create snapshot build
	goreleaser --skip=publish --clean --snapshot

release: ## Create release build
	goreleaser --clean

build: ## build with mb-cli, the same as a local mb-cli run; the markers write monobuild and mb-cli to .build
	go run ./cmd/mb-cli

install: build ## install the binaries to $GOPATH/bin
	cp .build/monobuild ${GOPATH}/bin/monobuild
	cp .build/mb-cli ${GOPATH}/bin/mb-cli

# Self-Documented Makefile see https://marmelab.com/blog/2016/02/29/auto-documented-makefile.html
help:
	@awk 'BEGIN {FS = ":.*?## "} /^[a-zA-Z_-]+:.*?## / {printf "\033[36m%-30s\033[0m %s\n", $$1, $$2}' $(MAKEFILE_LIST)

.DEFAULT_GOAL := help
