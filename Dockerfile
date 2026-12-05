# syntax=docker/dockerfile:1.7
# The build image is pinned by digest; TARGETARCH lets BuildKit produce amd64 and arm64 binaries.
FROM --platform=$BUILDPLATFORM golang:1.24.0-bookworm@sha256:b970e6d47c09fdd34179acef5c4fecaf6410f0b597a759733b3cbea04b4e604a AS build
WORKDIR /src
ARG TARGETARCH
ARG VCS_REF=unknown
ARG SOURCE_DATE_EPOCH=0
ENV CGO_ENABLED=0 GOOS=linux
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY . .
RUN mkdir -p /out/tmp /out/independent && chown 65532:65532 /out/tmp && \
    GOARCH=${TARGETARCH} go build -trimpath -buildvcs=false -ldflags="-s -w -X main.version=${VCS_REF}" -o /out/ghif ./cmd/ghif && \
    GOARCH=${TARGETARCH} go build -trimpath -buildvcs=false -ldflags="-s -w -X main.version=${VCS_REF}" -o /out/ghif-worker ./cmd/ghif-worker && \
    GOARCH=${TARGETARCH} go build -trimpath -buildvcs=false -ldflags="-s -w" -o /out/ghif-healthcheck ./cmd/ghif-healthcheck && \
    GOARCH=${TARGETARCH} go build -trimpath -buildvcs=false -ldflags="-s -w" -o /out/ghif-tombstones ./cmd/ghif-tombstones

FROM scratch AS api
LABEL org.opencontainers.image.title="Ghif API" org.opencontainers.image.source="https://github.com/mojtaba-arvin/ghif"
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build /out/ghif /ghif
COPY --from=build /out/ghif-healthcheck /ghif-healthcheck
COPY --from=build /out/ghif-tombstones /ghif-tombstones
COPY --from=build --chown=65532:65532 /out/tmp /tmp
COPY --from=build --chown=65532:65532 /out/independent /var/lib/ghif-independent
ENV TMPDIR=/tmp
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
COPY --from=build --chown=65532:65532 /out/tmp /tmp
ENV TMPDIR=/tmp
USER 65532:65532
EXPOSE 8081
STOPSIGNAL SIGTERM
HEALTHCHECK --interval=10s --timeout=3s --start-period=20s --retries=5 CMD ["/ghif-healthcheck", "http://127.0.0.1:8081/healthz"]
ENTRYPOINT ["/ghif-worker"]


FROM build AS e2e-test
CMD ["go", "test", "-p", "1", "./internal/recordings", "-run", "^TestComposeProcessingEndToEnd$", "-count=1"]
