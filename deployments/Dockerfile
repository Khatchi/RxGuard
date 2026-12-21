# syntax=docker/dockerfile:1

FROM golang:1.26-alpine AS builder
WORKDIR /src
RUN apk add --no-cache ca-certificates tzdata

COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/rxguard-api ./cmd/api
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/rxguard-etl ./cmd/etl

FROM gcr.io/distroless/static-debian12:nonroot
WORKDIR /app
COPY --from=builder /out/rxguard-api /app/rxguard-api
COPY --from=builder /out/rxguard-etl /app/rxguard-etl
COPY --from=builder /src/migrations /app/migrations
COPY --from=builder /src/data /app/data

EXPOSE 8080
USER nonroot:nonroot
ENTRYPOINT ["/app/rxguard-api"]
