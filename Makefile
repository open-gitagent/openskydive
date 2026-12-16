# Build, lint and test the desktop agent for every system it runs on.

# Each binary is stamped with its version: the tag, the commits since it and
# the commit, -dirty for uncommitted changes; "dev" outside a checkout.
# -trimpath keeps local paths out of the binaries.
VERSION ?= $(or $(shell git describe --tags --always --dirty 2>/dev/null),dev)
BUILDFLAGS := -trimpath -ldflags "-X main.version=$(VERSION)"
STATICCHECK := $(or $(shell command -v staticcheck),$(shell go env GOPATH)/bin/staticcheck)

# The other systems the code is also checked as, from any machine. macOS code
# that uses cgo cannot be checked this way; CI checks it on a Mac.
CROSS := windows/amd64 windows/arm64 linux/amd64

.PHONY: build fmt lint test web check quickstart dmg exe db desktop-linux gitagent release package-test-linux console-image-test

build: ## compile every package; the programs in cmd/ into bin/, stamped
	go build ./...
	go build $(BUILDFLAGS) -o bin/ ./cmd/...

fmt: ## format every Go file
	gofmt -w .

lint: ## gofmt, vet and staticcheck, here and as each system in CROSS
	@test -z "$$(gofmt -l .)" || (gofmt -l .; exit 1)
	go vet ./...
	$(STATICCHECK) ./...
	@for t in $(CROSS); do \
		echo "lint as $$t"; \
		GOOS=$${t%/*} GOARCH=$${t#*/} go vet ./... || exit 1; \
		GOOS=$${t%/*} GOARCH=$${t#*/} $(STATICCHECK) ./... || exit 1; \
	done

test: ## every package, with the race detector
	go test -race -count=1 ./...

web: ## the Console's page: its packages as locked, the type check, and the build into web/dist
	cd web && npm ci --no-audit --no-fund && npm run build

check: build lint test web ## what CI runs

quickstart: build web ## OpenSkydive on this computer alone, for trying it: needs OPENAI_API_KEY
	sh deploy/quickstart/quickstart.sh

# The store's tests run on Postgres too when CONSOLE_TEST_POSTGRES names a
# database. db starts a throwaway one on this machine, with no password,
# reachable only here:
#   CONSOLE_TEST_POSTGRES=postgres://postgres@localhost:55433/postgres?sslmode=disable make test
# The image is pinned by its digest, as the one compose and CI use.
POSTGRES_IMAGE := postgres:17-alpine@sha256:266d3c257594e195b309ae9d1805e54c788f1d7b375f56bf6c367aac6c917e7b

db: ## a throwaway Postgres on localhost:55433 for the store's tests
	docker run -d --rm --name osd-postgres -p 127.0.0.1:55433:5432 -e POSTGRES_HOST_AUTH_METHOD=trust $(POSTGRES_IMAGE)

# The Linux driver's real-desktop test runs in Docker, on the X desktop the
# image in internal/desktop/linux/testdata brings up. Its test binary is
# built for Linux on this machine's architecture, without cgo, and runs in
# /t beside its testdata.
DESKTOP_IMAGE ?= desktop-driver-linux-test

desktop-linux: ## the Linux driver's real-desktop test, on an X desktop in Docker
	mkdir -p bin/desktop-test/testdata
	GOOS=linux GOARCH=$$(go env GOARCH) CGO_ENABLED=0 go test -c -o bin/desktop-test/linux.test ./internal/desktop/linux
	cp internal/desktop/linux/testdata/fixture.py internal/desktop/linux/testdata/page.html internal/desktop/linux/testdata/run.sh bin/desktop-test/testdata/
	docker build -q -t $(DESKTOP_IMAGE) internal/desktop/linux/testdata
	docker run --rm --shm-size=512m -v "$(CURDIR)/bin/desktop-test:/t:ro" $(DESKTOP_IMAGE) sh /t/testdata/run.sh

# gitagent is Rust, so it is built on its own and is not part of check; the
# Go checks need no Rust.
gitagent: ## gitagent from its pinned source, patched for Windows, into bin/
	sh deploy/gitagent/build.sh

# A computer's package for each system and processor, into dist/$(VERSION)/.
# The macOS ones need a Mac, as the driver there uses cgo. gitagent goes in
# for each target that has bin/gitagent-<system>-<processor> (.exe on
# Windows), and for this machine's own, bin/gitagent, as make gitagent
# builds it.
RELEASE_TARGETS ?= windows/amd64 windows/arm64 darwin/arm64 darwin/amd64 linux/amd64 linux/arm64

release: ## the computers' packages for RELEASE_TARGETS, into dist/
	sh deploy/release/release.sh $(VERSION) $(RELEASE_TARGETS)

dmg: web ## OpenSkydive.app and its .dmg for this Mac's processor, into dist/
	sh deploy/release/macos-app.sh $(VERSION)

EXE_ARCH ?= amd64
exe: web ## OpenSkydive as one file for a Windows computer of EXE_ARCH, into dist/
	sh deploy/release/windows-exe.sh $(VERSION) $(EXE_ARCH)

package-test-linux: ## this machine's processor's Linux package installed, started and removed on an X desktop in Docker
	sh deploy/release/release.sh $(VERSION) linux/$$(go env GOARCH)
	docker build -q -t $(DESKTOP_IMAGE) internal/desktop/linux/testdata
	docker run --rm --shm-size=512m -v "$(CURDIR)/dist/$(VERSION):/dist:ro" -v "$(CURDIR)/deploy/release/test-linux.sh:/test.sh:ro" \
		$(DESKTOP_IMAGE) sh /test.sh openskydive-$(VERSION)-linux-$$(go env GOARCH).tar.gz

console-image-test: ## the Console's image built and started with Postgres from compose, checked, and removed
	sh deploy/console/test.sh
