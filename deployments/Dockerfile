# syntax=docker/dockerfile:1

FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS builder
WORKDIR /src
RUN apk add --no-cache ca-certificates tzdata

COPY go.mod go.sum ./
RUN go mod download

COPY . .

ARG TARGETOS=linux
ARG TARGETARCH=amd64
ARG VERSION=dev

RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -trimpath -ldflags="-s -w -X main.version=${VERSION}" -o /out/rxguard-api ./cmd/api
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -trimpath -ldflags="-s -w -X main.version=${VERSION}" -o /out/rxguard-etl ./cmd/etl

FROM gcr.io/distroless/static-debian12:nonroot
LABEL org.opencontainers.image.source="https://github.com/Khatchi/RxGuard" \
      org.opencontainers.image.description="RxGuard — Stateless, PHI-free Drug Knowledge & Clinical Decision Support (CDS) API" \
      org.opencontainers.image.licenses="Apache-2.0"

WORKDIR /app
COPY --from=builder /out/rxguard-api /app/rxguard-api
COPY --from=builder /out/rxguard-etl /app/rxguard-etl
COPY --from=builder /src/migrations /app/migrations
COPY --from=builder /src/data /app/data

EXPOSE 8080
USER nonroot:nonroot
ENTRYPOINT ["/app/rxguard-api"]
