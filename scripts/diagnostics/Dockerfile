# syntax=docker/dockerfile:1
FROM golang:1.27.5-bookworm@sha256:d4287285014a0f2664e06158c254c19ac707abbdc2120e66cf6a5b6b6d29ed8f
ENV GOENV=off GOTOOLCHAIN=local GOTELEMETRY=off GOFLAGS=-mod=readonly
RUN apt-get update && apt-get install -y --no-install-recommends \
    make git ca-certificates gcc libc6-dev pkg-config dpkg util-linux \
    strace iproute2 tcpdump procps graphviz sudo python3 libicu72 libssl3 \
    && rm -rf /var/lib/apt/lists/*
WORKDIR /build
COPY Makefile go.mod go.sum ./
COPY tests/profiles/ ./tests/profiles/
COPY scripts/diagnostics/install-powershell.sh ./scripts/diagnostics/install-powershell.sh
COPY scripts/install-quality-analyzer.go ./scripts/install-quality-analyzer.go
COPY scripts/check-tools.go ./scripts/check-tools.go
RUN make tools-install DIAGNOSTIC_TOOLS=1
COPY third_party/quic-go/ ./third_party/quic-go/
RUN go mod download && go mod verify
COPY internal/diagnostics/runtimeevent/ ./internal/diagnostics/runtimeevent/
COPY internal/diagnostics/logstore/ ./internal/diagnostics/logstore/
COPY internal/diagnostics/runner/ ./internal/diagnostics/runner/
COPY cmd/ardents-diagnostics/ ./cmd/ardents-diagnostics/
RUN go build -trimpath -buildvcs=false -o /usr/local/bin/ardents-diagnostics ./cmd/ardents-diagnostics \
    && mkdir -p /opt/ardents-diagnostics \
    && (go version; staticcheck -version; govulncheck -version; dlv version; pwsh --version; dpkg-query -W; go version -m /go/bin/dlv; go version -m /go/bin/errcheck; go version -m /go/bin/pprof; go version -m /go/bin/trace) > /opt/ardents-diagnostics/inventory.txt
RUN groupadd -g 10001 diagnostic && useradd -m -u 10001 -g diagnostic diagnostic \
    && mkdir -p /cache /state && chown diagnostic:diagnostic /cache /state \
    && printf "diagnostic ALL=(root) NOPASSWD: ALL\n" > /etc/sudoers.d/diagnostic \
    && chmod 440 /etc/sudoers.d/diagnostic
USER diagnostic
WORKDIR /source
ENTRYPOINT ["ardents-diagnostics"]
CMD ["doctor"]
