# The image under the suite's self-check: the reference image plus a distorting reverse proxy.
# BREAK (environment of the container) selects one distortion, or "passthrough" for the proxy
# with none; with BREAK unset the entrypoint starts the application alone, as in the reference
# image, and the proxy is not involved.
# The default base is the reference: the published 2.1.0 pinned by digest (the same value as
# REFERENCE_IMAGE in the Makefile and defaultReferenceImage in compat/harness; a test keeps them
# equal). It has no Node, so the proxy is the Go program compat/cmd/selfcheck-proxy (standard library
# only), built here outside the module; the entrypoint needs bash, which the Debian base carries.
# Build (the context is compat/): docker build -t mcp-registry:compat-broken -f compat/selfcheck/Dockerfile compat
ARG BASE=ghcr.io/ai-pipes/mcp-registry:2.1.0@sha256:3b15807f5ff2ce6abb870b70493c77a2c2b85e13154b5426376a181b3c2c9175

# The Go toolchain of the main Dockerfile, by digest.
FROM golang:1.27-bookworm@sha256:4fa7c968ba93f1635670522dbb01a2c78150443e1385746924566079f36570ea AS proxy
WORKDIR /src
COPY cmd/selfcheck-proxy/main.go ./
RUN CGO_ENABLED=0 GOTOOLCHAIN=local GOFLAGS=-buildvcs=false go build -tags compat -trimpath -o /out/selfcheck-proxy main.go

FROM ${BASE}
COPY --from=proxy --chmod=0755 /out/selfcheck-proxy /selfcheck/selfcheck-proxy
COPY --chmod=0755 selfcheck/entrypoint.sh /selfcheck/entrypoint.sh
ENTRYPOINT ["/selfcheck/entrypoint.sh"]
CMD ["mcp-registry"]
