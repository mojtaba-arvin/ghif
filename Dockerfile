# syntax=docker/dockerfile:1.7
# Pin the Go toolchain to the module's declared minimum; dependencies are pinned by go.mod/go.sum.
FROM golang:1.24.0-bookworm AS build
WORKDIR /src
ENV CGO_ENABLED=0 GOOS=linux GOARCH=amd64
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY . .
ARG VCS_REF=unknown
ARG SOURCE_DATE_EPOCH=0
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    go build -trimpath -buildvcs=false -ldflags="-s -w -X main.version=${VCS_REF}" -o /out/ghif ./cmd/ghif && \
    go build -trimpath -buildvcs=false -ldflags="-s -w -X main.version=${VCS_REF}" -o /out/ghif-worker ./cmd/ghif-worker && \
    go build -trimpath -buildvcs=false -ldflags="-s -w" -o /out/ghif-healthcheck ./cmd/ghif-healthcheck

FROM scratch AS api
LABEL org.opencontainers.image.title="Ghif API" org.opencontainers.image.source="https://github.com/mojtaba-arvin/ghif"
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build /out/ghif /ghif
COPY --from=build /out/ghif-healthcheck /ghif-healthcheck
USER 65532:65532
EXPOSE 8080
STOPSIGNAL SIGTERM
HEALTHCHECK --interval=10s --timeout=3s --start-period=20s --retries=5 CMD ["/ghif-healthcheck", "http://127.0.0.1:8080/healthz"]
ENTRYPOINT ["/ghif"]

FROM scratch AS worker
LABEL org.opencontainers.image.title="Ghif processing worker" org.opencontainers.image.source="https://github.com/mojtaba-arvin/ghif"
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build /out/ghif-worker /ghif-worker
COPY --from=build /out/ghif-healthcheck /ghif-healthcheck
USER 65532:65532
EXPOSE 8081
STOPSIGNAL SIGTERM
HEALTHCHECK --interval=10s --timeout=3s --start-period=20s --retries=5 CMD ["/ghif-healthcheck", "http://127.0.0.1:8081/healthz"]
ENTRYPOINT ["/ghif-worker"]
