# syntax=docker/dockerfile:1.7
FROM --platform=$BUILDPLATFORM golang:1.26.11-alpine3.23@sha256:23f198931d4bd83b4f5a613bd75656257ae8bf832dcbc2db80e1050b5219ca2a AS build

WORKDIR /src
COPY apps/api/go.mod apps/api/go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download

COPY apps/api/ ./
ARG TARGETOS TARGETARCH VERSION=dev
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -buildvcs=false -trimpath \
    -ldflags="-s -w -X main.version=$VERSION" \
    -o /out/extractor-ocr . && \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -buildvcs=false -trimpath -ldflags="-s -w" \
    -o /out/migrate ./cmd/migrate

# El OCR usa el binario de Tesseract, por eso el runtime ya no es distroless.
# TODO: fijar el digest con `docker buildx imagetools inspect alpine:3.23` (como en la etapa build).
FROM alpine:3.23
# hadolint ignore=DL3018
RUN apk upgrade --no-cache && \
    apk add --no-cache tesseract-ocr tesseract-ocr-data-eng tesseract-ocr-data-spa && \
    adduser -S -D -H -u 10001 -s /sbin/nologin app
WORKDIR /app
COPY --from=build --chown=app /out/extractor-ocr /app/extractor-ocr
COPY --from=build --chown=app /out/migrate /app/migrate

USER app
EXPOSE 8080
HEALTHCHECK --interval=10s --timeout=3s --start-period=10s --retries=3 CMD ["/app/extractor-ocr", "healthcheck"]
ENTRYPOINT ["/app/extractor-ocr"]
