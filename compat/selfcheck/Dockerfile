# The image under the suite's self-check: the reference image plus a distorting reverse proxy.
# BREAK (environment of the container) selects one distortion, or "passthrough" for the proxy
# with none; with BREAK unset the entrypoint starts the application alone, as in the reference
# image, and the proxy is not involved.
# The default base is the reference: the published 2.4.0 pinned by digest (the same value as
# REFERENCE_IMAGE in the Makefile and defaultReferenceImage in compat/harness; a test keeps them
# equal). It has no Node, so the proxy is the Go program compat/cmd/selfcheck-proxy (standard library
# only), built here outside the module; the entrypoint needs bash, which the Debian base carries.
# Build (the context is compat/): docker build -t mcp-registry:compat-broken -f compat/selfcheck/Dockerfile compat
ARG BASE=ghcr.io/ai-pipes/mcp-registry:2.4.0@sha256:ed63c544271d7d011774b141124025baf9a0913f04ec486d36451d23505b3c1d

# The Go toolchain of the main Dockerfile, by digest.
FROM golang:1.27-bookworm@sha256:ce59b41415e2524ae99926fe1f37ce48ba8c194dcbd2a56a65436cdcefa2bd34 AS proxy
WORKDIR /src
COPY cmd/selfcheck-proxy/main.go ./
RUN CGO_ENABLED=0 GOTOOLCHAIN=local GOFLAGS=-buildvcs=false go build -tags compat -trimpath -o /out/selfcheck-proxy main.go

FROM ${BASE}
COPY --from=proxy --chmod=0755 /out/selfcheck-proxy /selfcheck/selfcheck-proxy
COPY --chmod=0755 selfcheck/entrypoint.sh /selfcheck/entrypoint.sh
ENTRYPOINT ["/selfcheck/entrypoint.sh"]
CMD ["mcp-registry"]
