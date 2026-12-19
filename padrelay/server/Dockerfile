FROM golang:1.24-alpine AS build
WORKDIR /src
COPY go.mod ./
COPY *.go ./
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/padrelay .

FROM alpine:3.20
RUN apk add --no-cache ca-certificates tzdata ffmpeg \
 && adduser -D -u 10001 padrelay \
 && mkdir -p /data && chown padrelay:padrelay /data
WORKDIR /app
COPY --from=build /out/padrelay /app/padrelay
COPY web /app/web
COPY entrypoint.sh /app/entrypoint.sh
RUN chmod 755 /app/entrypoint.sh
ENV PADRELAY_WEB_DIR=/app/web \
    PADRELAY_ACCOUNTS=/data/accounts.json \
    PADRELAY_CONFIG=/data/config.json
USER padrelay
VOLUME ["/data"]
EXPOSE 8095
HEALTHCHECK --interval=30s --timeout=3s --start-period=5s \
  CMD wget -qO- http://127.0.0.1:8095/health >/dev/null || exit 1
ENTRYPOINT ["/app/entrypoint.sh"]
