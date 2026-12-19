BINARY := acme-dns

# ---------------------------------------------------------------------------
# Toolchain: use go from PATH; if it is missing, fall back to the local
# installation under $(PREFIX)/go that 'make setup' provides.
# ---------------------------------------------------------------------------
GO_VERSION ?= 1.27.5
PREFIX     ?= $(HOME)/.local
LOCAL_GO   := $(PREFIX)/go
UNAME_M    := $(shell uname -m)
ifeq ($(UNAME_M),x86_64)
ARCH       := amd64
else ifeq ($(UNAME_M),aarch64)
ARCH       := arm64
else
ARCH       := amd64
endif
GO_TARBALL := go$(GO_VERSION).linux-$(ARCH).tar.gz
GO         := $(shell command -v go 2>/dev/null || echo $(LOCAL_GO)/bin/go)

.PHONY: all build setup test vet fmt clean docker-build docker-push docker

all: build

# Find a Go toolchain (1.27+) on PATH or in $(LOCAL_GO); install it if missing
setup:
	@if command -v go >/dev/null 2>&1; then \
		echo "Go found on PATH: $$(go version)"; \
	elif [ -x "$(LOCAL_GO)/bin/go" ]; then \
		echo "Go found in local prefix: $(LOCAL_GO)/bin/go ($$($(LOCAL_GO)/bin/go version))"; \
		echo "Add it to PATH:  export PATH=\"$(LOCAL_GO)/bin:\$$PATH\""; \
	else \
		echo "Installing Go $(GO_VERSION) ($(ARCH)) to $(LOCAL_GO) ..."; \
		mkdir -p "$(PREFIX)"; \
		curl -fsSL "https://go.dev/dl/$(GO_TARBALL)" | tar -xz -C "$(PREFIX)"; \
		echo "Installed: $$($(LOCAL_GO)/bin/go version)"; \
		echo "Add it to PATH:  export PATH=\"$(LOCAL_GO)/bin:\$$PATH\""; \
	fi

build:
	@test -x "$(GO)" || { echo "Go toolchain not found - run 'make setup' first (or install Go 1.27+)."; exit 1; }
	CGO_ENABLED=0 $(GO) build -trimpath -ldflags="-s -w" -o $(BINARY) .

# ---------------------------------------------------------------------------
# Docker image: build and push
#
#   make docker            # build + push
#   make docker-build      # build only
#   make docker-push       # push only (run docker-build first if needed)
#   make docker TAG=v1.0   # override the tag (default: latest)
#
# The image is tagged $(TAG) and, when built from a git checkout, also with
# the short commit hash (traceability: which source is in which image).
# ---------------------------------------------------------------------------
# override IMAGE for other registries, e.g. ghcr.io/ollitex/acme-dns-smbind
IMAGE    ?= ollitex/acme-dns-smbind
TAG      ?= latest
# git-hash tag is only applied on a clean tree, so the tag always matches
# the exact source that went into the image
GIT_HASH  := $(shell git rev-parse --short HEAD 2>/dev/null || echo)
GIT_DIRTY := $(shell git status --porcelain 2>/dev/null | head -n1)

docker-build:
	docker build -t $(IMAGE):$(TAG) .
	@if [ -n "$(GIT_HASH)" ] && [ -z "$(GIT_DIRTY)" ]; then \
		docker tag $(IMAGE):$(TAG) $(IMAGE):$(GIT_HASH); \
		echo "tagged $(IMAGE):$(GIT_HASH)"; \
	else \
		echo "note: no git-hash tag (not a clean git checkout)"; \
	fi

docker-push:
	docker push $(IMAGE):$(TAG)
	@if [ -n "$(GIT_HASH)" ] && [ -z "$(GIT_DIRTY)" ]; then \
		docker push $(IMAGE):$(GIT_HASH); \
	fi

docker: docker-build docker-push

test:
	$(GO) test ./...

vet:
	$(GO) vet ./...

fmt:
	$(GO) fmt -w .

clean:
	rm -f $(BINARY)
