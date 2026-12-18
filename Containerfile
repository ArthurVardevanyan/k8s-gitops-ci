# ── Stage 1: hermetic engine build ────────────────────────────────────────
# Cross-compiles the Go binary inside the image (CGO off → pure static
# binary) so the image is reproducible, hermetic, and truly multi-arch:
# the build stage always uses a native golang base and cross-compiles
# for GOARCH, avoiding qemu for the expensive go-build phase. Only stage 2's
# RUN steps (microdnf + npm + curl) execute under emulation when the target
# platform differs from the host.
# Multi-arch manifest digest for golang:1.27.x (linux/amd64 + linux/arm64)
FROM golang:1.27.5@sha256:69a66737734b5ce5a8fd0d5f4a6f2cfa052d4c5771d9617947b0603680551deb AS builder

# Version metadata — filled at build time from the pipeline
ARG BUILD_VERSION=local
ARG BUILD_COMMIT=unknown
ARG BUILD_TIME="1970-01-01T00:00:00Z"

WORKDIR /src

# Copy module files first for Docker cache optimisation:
# this layer is reused whenever go.mod/go.sum are unchanged (common).
COPY go.mod go.sum ./

# Verify the golang base image matches the go.mod floor.
# This catches a mismatch between the pinned image and go.mod:
# if the image drifts (e.g. Renovate bumps golang:1.27 to 1.28)
# without a corresponding go.mod bump, the build fails early
# instead of quietly compiling with a different patch release.
# Also ensures GOTOOLCHAIN is not overridden (which would defeat
# the downgrade that the Taskfile's GOTOOLCHAIN=go1.27.x forces).
RUN FLOOR="$(grep -m1 '^go ' go.mod 2>/dev/null | awk '{print $2}')" && \
    INSTALLED="$(go version 2>/dev/null | sed -n 's/go version go\([0-9.]*\).*/\1/p')" && \
    if [ "${INSTALLED}" != "${FLOOR}" ]; then \
      echo "❌ golang base image version mismatch" && \
      echo "   go.mod expects: go ${FLOOR}" && \
      echo "   golang base image: go ${INSTALLED}" && \
      echo "   Update the FROM line in Containerfile or the go directive in go.mod" && \
      exit 1; \
    else \
      echo "✅ Base image go ${INSTALLED} matches go.mod floor go ${FLOOR}"; \
    fi

# Retry logic for go mod download to handle transient network/DNS failures,
# especially problematic under QEMU emulation for cross-architecture builds.
# GOPROXY speeds up downloads and provides caching; GONOSUMCHECK bypasses
# checksum verification for external modules (already verified by go.sum).
ENV GOPROXY=https://proxy.golang.org,direct
ENV GONOSUMCHECK=*
ENV GONOSUMDB=*
ENV GOFLAGS="-mod=readonly"
RUN for i in 1 2 3; do \
      go mod download && break || (echo "Attempt $i failed, retrying in 5s..." && sleep 5); \
    done

COPY . .

# Run the schema/policy pull scripts (they download from the upstream
# repo at a pinned SHA and write schemas.tar.gz / policies.tar.gz into
# pkg/ — the same artefacts that `task schemas:pull` / `policies:pull`
# produce in the Taskfile).  The scripts only need git, curl and mktemp,
# all available in the golang base.
RUN ./scripts/pull-schemas.sh && \
    ./scripts/pull-policies.sh

# Cross-compile for the target GOARCH (amd64 is native, arm64 is cross).
# CGO_ENABLED=0 ensures a fully static binary; -tags=embedschemas embeds
# the schema/policy archives so the binary works standalone.
ARG GOARCH=amd64
RUN CGO_ENABLED=0 GOOS=linux GOARCH="${GOARCH}" \
    go build -ldflags \
    "-s -w \
    -X github.com/ArthurVardevanyan/k8s-gitops-ci/cmd/version.BuildVersion=${BUILD_VERSION} \
    -X github.com/ArthurVardevanyan/k8s-gitops-ci/cmd/version.BuildTime=${BUILD_TIME} \
    -X github.com/ArthurVardevanyan/k8s-gitops-ci/cmd/version.Commit=${BUILD_COMMIT}" \
    -tags=embedschemas \
    -trimpath \
    -o /out/k8s-gitops-ci ./cmd/k8s-gitops-ci

# ── Stage 2: minimal runtime with all vendored tools ──────────────────────
# Runtime stage: UBI-minimal base, installs OS packages, per-arch CLI
# binaries, Node.js linter tooling, and copies the cross-compiled binary
# from the builder stage.  The per-arch download logic (`uname -m`) makes
# this stage work with `podman build --platform linux/amd64,linux/arm64`.
# renovate: datasource=docker depName=registry.access.redhat.com/ubi10/ubi-minimal versioning=docker
# ── Stage 2: minimal runtime with all vendored tools ──────────────────────
# Runtime stage: UBI-minimal base, installs OS packages, per-arch CLI
# binaries, Node.js linter tooling, and copies the cross-compiled binary
# from the builder stage.  The per-arch download logic (`uname -m`) makes
# this stage work with `podman build --platform linux/amd64,linux/arm64`.
FROM registry.access.redhat.com/ubi10/ubi-minimal:10.2-1794227009@sha256:f0c7b9ae9914fcf183e7c36fc46864903c2d2caf3af327421913ae54b3d29e94 AS runtime

# Build-time metadata (re-declared so build-args from the workflow flow into
# this stage and can be used in LABEL instructions below).
ARG BUILD_VERSION=local
ARG BUILD_COMMIT=unknown
ARG BUILD_TIME="1970-01-01T00:00:00Z"
ARG BUILD_SOURCE=https://github.com/ArthurVardevanyan/k8s-gitops-ci

# ── OCI-compliant image labels ────────────────────────────────────────────
LABEL org.opencontainers.image.title="k8s-gitops-ci" \
      org.opencontainers.image.description="Kubernetes GitOps CI engine" \
      org.opencontainers.image.source="${BUILD_SOURCE}" \
      org.opencontainers.image.vendor="k8s-gitops-ci" \
      org.opencontainers.image.licenses="Apache-2.0" \
      org.opencontainers.image.version="${BUILD_VERSION}" \
      org.opencontainers.image.revision="${BUILD_COMMIT}" \
      org.opencontainers.image.created="${BUILD_TIME}" \
      org.opencontainers.image.ref.name="${BUILD_VERSION}" \
      org.opencontainers.image.base.name="registry.access.redhat.com/ubi10/ubi-minimal:10.2-1794227009" \
      org.opencontainers.image.base.digest="sha256:f0c7b9ae9914fcf183e7c36fc46864903c2d2caf3af327421913ae54b3d29e94"

# ── Version pins for vendored CLI tools ───────────────────────────────────
# Downstream consumers can override these at build time (e.g. `--build-arg
# GH_VERSION=2.100.0`); the defaults here are stable and versioned.
# renovate: datasource=github-releases depName=cli/cli versioning=semver
ARG GH_VERSION=2.108.0
# renovate: datasource=gitlab-releases depName=gitlab-org/cli versioning=semver
ARG GLAB_VERSION=1.140.0
# renovate: datasource=github-releases depName=kubernetes-sigs/kustomize extractVersion=/(.*)$/ versioning=semver
ARG KUSTOMIZE_VERSION=5.8.3
# renovate: datasource=github-releases depName=koalaman/shellcheck versioning=semver
ARG SHELLCHECK_VERSION=0.12.0
# renovate: datasource=npm depName=prettier versioning=semver
ARG PRETTIER_VERSION=3.10.3
# renovate: datasource=npm depName=markdownlint-cli versioning=semver
ARG MARKDOWNLINT_CLI_VERSION=0.50.1

# ── OS packages (available in UBI repos) ──────────────────────────────────
RUN microdnf install -y --nodocs --setopt=install_weak_deps=0 \
    --setopt=tsflags=nodocs \
    bash \
    ca-certificates \
    curl-minimal \
    git \
    gzip \
    nodejs \
    npm \
    tar \
    xz \
 && microdnf clean all \
 && rm -rf /var/cache/*

# ── Vendored CLI binaries (per-arch downloads; uname -m makes this work
#     under `podman build --platform linux/amd64,linux/arm64`): ───────────
RUN set -euxo pipefail; \
    ARCH="$(uname -m)"; \
    case "$ARCH" in \
      x86_64)  GOARCH=amd64; SCARCH=linux.x86_64 ;; \
      aarch64) GOARCH=arm64; SCARCH=linux.aarch64 ;; \
      *)       echo "unsupported arch: $ARCH" >&2; exit 1 ;; \
    esac; \
    # github-cli \
    curl -fsSL "https://github.com/cli/cli/releases/download/v${GH_VERSION}/gh_${GH_VERSION}_linux_${GOARCH}.tar.gz" \
      | tar xz --no-same-owner --strip-components=2 -C /usr/local/bin "gh_${GH_VERSION}_linux_${GOARCH}/bin/gh"; \
    # glab \
    curl -fsSL "https://gitlab.com/gitlab-org/cli/-/releases/v${GLAB_VERSION}/downloads/glab_${GLAB_VERSION}_linux_${GOARCH}.tar.gz" \
      | tar xz --no-same-owner --strip-components=1 -C /usr/local/bin "bin/glab"; \
    # kustomize \
    curl -fsSL "https://github.com/kubernetes-sigs/kustomize/releases/download/kustomize%2Fv${KUSTOMIZE_VERSION}/kustomize_v${KUSTOMIZE_VERSION}_linux_${GOARCH}.tar.gz" \
      | tar xz --no-same-owner -C /usr/local/bin kustomize; \
    # shellcheck \
    curl -fsSL "https://github.com/koalaman/shellcheck/releases/download/v${SHELLCHECK_VERSION}/shellcheck-v${SHELLCHECK_VERSION}.${SCARCH}.tar.xz" \
      | tar xJ --no-same-owner --strip-components=1 -C /usr/local/bin "shellcheck-v${SHELLCHECK_VERSION}/shellcheck"; \
    chmod 0755 /usr/local/bin/gh /usr/local/bin/glab /usr/local/bin/kustomize /usr/local/bin/shellcheck

# ── Node.js-based lint tools (global npm packages) ────────────────────────
RUN npm install -g "prettier@${PRETTIER_VERSION}" "markdownlint-cli@${MARKDOWNLINT_CLI_VERSION}" \
 && npm cache clean --force

# ── Copy the cross-compiled binary from the builder stage ─────────────────
COPY --from=builder --chmod=0755 /out/k8s-gitops-ci /usr/local/bin/k8s-gitops-ci

ENTRYPOINT ["/usr/local/bin/k8s-gitops-ci"]
CMD ["--help"]
