# --- Global config ---
APP_NAME  = Zygos
VERSION  := $(shell cat VERSION | tr -d '\r\n')
VERSION_ARG = $(VERSION)
BUILD_DIR = build
APP       = $(BUILD_DIR)/bin/$(APP_NAME).app
GOBIN    := $(shell go env GOPATH)/bin
WAILS    := $(or $(shell command -v wails 2>/dev/null),$(GOBIN)/wails)

# macOS: one single sandboxed build for every distribution channel.
# A literal ad-hoc identity ("-") does NOT enable the App Sandbox at runtime;
# a real (even self-signed) identity is needed. Override with e.g.
#   make build-mac-arm64 MAC_SIGN_IDENTITY="Apple Distribution: Name (TEAMID)"
LOCAL_SIGN_CERT_NAME = Zygos Local Signing
MAC_SIGN_IDENTITY ?= $(LOCAL_SIGN_CERT_NAME)
MAC_ARCH ?= arm64

.PHONY: help test test-js vet check build-mac-arm64 build-mac-intel dist-mac cask prepare-release release _build_mac _ensure_wails _ensure_local_signing_cert

help:
	@echo "  make test              - go test ./..."
	@echo "  make test-js           - frontend unit tests (needs Node.js)"
	@echo "  make check             - vet + tests + JS tests + cross-compile check (linux, windows)"
	@echo "  make build-mac-arm64   - sandboxed, signed build/bin/Zygos.app (Apple Silicon)"
	@echo "  make build-mac-intel   - sandboxed, signed build/bin/Zygos.app (Intel)"
	@echo "  make dist-mac          - both archives + checksums + Homebrew cask in build/dist"
	@echo "  make prepare-release VERSION=X.Y.Z - bump VERSION, roll the CHANGELOG, sync wails.json"
	@echo "  scripts/release.sh [--publish] - tag, GitHub release and tap (dry run by default)"
	@echo "  make release VERSION=X.Y.Z [PUBLISH=1] - check, prepare-release, commit, release.sh (dry run unless PUBLISH=1)"

test:
	go test ./...

# Frontend unit tests; they need Node.js (a development tool only, the app itself does not).
test-js:
	@if command -v node >/dev/null 2>&1; then node --test tests/js/; else echo "node not found: JS tests skipped"; fi

vet:
	go vet ./...

check: vet test test-js
	GOOS=linux go vet ./internal/...
	GOOS=windows go vet ./internal/...

_ensure_wails:
	@if [ ! -x "$(WAILS)" ]; then go install github.com/wailsapp/wails/v2/cmd/wails@v2.17.1; fi

# Self-signed local certificate, same recipe and quirks as OmniDB's Makefile
# (OpenSSL 3 needs -legacy for Keychain import and a non-empty p12 password).
_ensure_local_signing_cert:
	@if [ "$(MAC_SIGN_IDENTITY)" = "$(LOCAL_SIGN_CERT_NAME)" ] && \
	   ! security find-identity -p codesigning 2>/dev/null | grep -q "$(LOCAL_SIGN_CERT_NAME)"; then \
		echo "Generating a local self-signed code-signing certificate (login keychain)..."; \
		T=$$(mktemp -d); P=$$(openssl rand -base64 24); \
		openssl req -x509 -newkey rsa:2048 -keyout "$$T/key.pem" -out "$$T/cert.pem" -days 3650 -nodes \
			-subj "/CN=$(LOCAL_SIGN_CERT_NAME)" -addext "keyUsage=critical,digitalSignature" \
			-addext "extendedKeyUsage=critical,codeSigning" 2>/dev/null; \
		openssl pkcs12 -export -legacy -out "$$T/c.p12" -inkey "$$T/key.pem" -in "$$T/cert.pem" -passout pass:"$$P"; \
		security import "$$T/c.p12" -k ~/Library/Keychains/login.keychain-db -P "$$P" -T /usr/bin/codesign; \
	fi

build-mac-arm64: MAC_ARCH = arm64
build-mac-arm64: _build_mac
build-mac-intel: MAC_ARCH = amd64
build-mac-intel: _build_mac

# `wails build -clean` recreates build/bin, so the signed app is produced in place.
_build_mac: _ensure_wails _ensure_local_signing_cert
	@echo "Building $(APP_NAME) $(VERSION) (darwin/$(MAC_ARCH))..."
	MACOSX_DEPLOYMENT_TARGET=13.0 CGO_CFLAGS="-mmacosx-version-min=13.0" CGO_LDFLAGS="-mmacosx-version-min=13.0" \
		$(WAILS) build -clean -platform darwin/$(MAC_ARCH) -ldflags "-X main.version=$(VERSION)"
	plutil -replace CFBundleShortVersionString -string "$(VERSION)" "$(APP)/Contents/Info.plist"
	plutil -replace CFBundleVersion -string "$(VERSION)" "$(APP)/Contents/Info.plist"
	plutil -replace LSApplicationCategoryType -string "public.app-category.healthcare-fitness" "$(APP)/Contents/Info.plist"
	plutil -replace ITSAppUsesNonExemptEncryption -bool NO "$(APP)/Contents/Info.plist"
	xattr -cr "$(APP)"
	codesign --force --options runtime --entitlements $(BUILD_DIR)/darwin/entitlements.plist \
		--sign "$(MAC_SIGN_IDENTITY)" "$(APP)"
	codesign --verify --deep --strict "$(APP)"
	@echo "Done: $(APP)"

# --- distribution -------------------------------------------------------------------
DIST = $(BUILD_DIR)/dist

# Archives made with ditto keep the code signature and extended attributes intact.
dist-mac:
	@mkdir -p $(DIST)
	$(MAKE) build-mac-arm64
	ditto -c -k --sequesterRsrc --keepParent "$(APP)" "$(DIST)/Zygos-macOS-arm64.zip"
	$(MAKE) build-mac-intel
	ditto -c -k --sequesterRsrc --keepParent "$(APP)" "$(DIST)/Zygos-macOS-x64.zip"
	cd $(DIST) && shasum -a 256 Zygos-macOS-arm64.zip Zygos-macOS-x64.zip > checksums.txt
	scripts/gen_cask.sh

cask:
	scripts/gen_cask.sh

prepare-release:
	@VERSION=$(VERSION_ARG) scripts/prepare_release.sh

# The whole release in one go: checks, prepares the version, commits it, then runs scripts/release.sh
# (a dry run, unless PUBLISH=1, which really tags, pushes and publishes: that cannot be undone).
release:
	@test "$(origin VERSION)" = "command line" || { echo "usage: make release VERSION=X.Y.Z [PUBLISH=1]"; exit 1; }
	@test "$$(git branch --show-current)" = "main" || { echo "Error: not on the main branch"; exit 1; }
	@test -z "$$(git status --porcelain --untracked-files=no)" || { echo "Error: the working tree has uncommitted changes; commit or stash them first"; exit 1; }
	$(MAKE) check
	$(MAKE) prepare-release VERSION=$(VERSION)
	git add VERSION CHANGELOG.md wails.json
	git commit -m "chore(release): prepare $(VERSION)"
	scripts/release.sh $(if $(PUBLISH),--publish,)
