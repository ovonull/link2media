FROM golang:1.27-alpine AS build
RUN apk add --no-cache ca-certificates
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -o /out/link2media .

ARG YTDLP_VERSION=2026.11.23
ARG YTDLP_SHA256=249ddb058234276bc449b9cd9492aad9f133bda5923c61a9e39983ae114ef17d
RUN wget -q -O /out/yt-dlp "https://github.com/yt-dlp/yt-dlp/releases/download/${YTDLP_VERSION}/yt-dlp_linux" \
    && echo "${YTDLP_SHA256}  /out/yt-dlp" | sha256sum -c - \
    && chmod +x /out/yt-dlp

FROM debian:12-slim
ENV TZ=Asia/Shanghai PORT=8090 YTDLP_BIN=/app/yt-dlp

RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates \
    && rm -rf /var/lib/apt/lists/*

WORKDIR /app
COPY --from=build /out/link2media /app/link2media
COPY --from=build /out/yt-dlp /app/yt-dlp
COPY web/ ./web/

RUN groupadd --system app && useradd --system --gid app --create-home app \
    && mkdir -p /app/data \
    && chown -R app:app /app
USER app

EXPOSE 8090
CMD ["/app/link2media"]

HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
    CMD ["/app/link2media", "--health"]
