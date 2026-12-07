# syntax=docker/dockerfile:1
FROM golang:1.24-bookworm AS build
WORKDIR /src
ENV CGO_ENABLED=0
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN go build -trimpath -ldflags="-s -w" -o /out/genealogy ./cmd/server

FROM debian:bookworm-slim
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates tzdata && rm -rf /var/lib/apt/lists/*
RUN useradd -u 65532 -r -s /usr/sbin/nologin appuser && mkdir -p /data && chown 65532:65532 /data
WORKDIR /app
COPY --from=build /out/genealogy /usr/local/bin/genealogy
COPY web /app/web
COPY data /app/data
# CI compiles the YAML source-of-record into the starter DB. A validation failure fails the image build.
RUN /usr/local/bin/genealogy build --seed /app/data --db /data/genealogy.sqlite && chown 65532:65532 /data/genealogy.sqlite
USER 65532:65532
ENV DB_PATH=/data/genealogy.sqlite
ENV WEB_DIR=/app/web
ENV SEED_PATH=/app/data
ENV LISTEN_ADDR=:8080
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/genealogy"]
