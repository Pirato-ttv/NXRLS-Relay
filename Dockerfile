# --- build ---
FROM golang:1.24-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
# empty: the version written in main.go is used
ARG VERSION=
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w ${VERSION:+-X main.version=${VERSION}}" -o /out/nxrls-relay ./cmd/nxrls-relay

# --- run ---
FROM alpine:3.20
RUN apk add --no-cache ca-certificates tzdata \
    && adduser -D -H -u 10001 relay \
    && mkdir -p /data && chown relay:relay /data
COPY --from=build /out/nxrls-relay /usr/local/bin/nxrls-relay
USER relay
ENV RELAY_DATA_DIR=/data
VOLUME /data
# web UI, NOALBS stats, SRTla, SRT play, SRT publish
EXPOSE 3000/tcp 8080/tcp 5000/udp 4000/udp 4001/udp
HEALTHCHECK --interval=30s --timeout=3s CMD wget -qO- http://127.0.0.1:${RELAY_HTTP_PORT:-3000}/healthz >/dev/null || exit 1
ENTRYPOINT ["/usr/local/bin/nxrls-relay"]
