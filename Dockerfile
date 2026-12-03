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

# yt-dlp 解析 YouTube 需要 JS 运行时。deno 是默认启用的运行时，单个静态二进制。
ARG DENO_VERSION=2.9.8
ARG DENO_SHA256=e890975bc2549807bbcc0b584ffafda72cc7c93349dd99c80483dd784f6c4609
RUN apk add --no-cache unzip \
    && wget -q -O /tmp/deno.zip "https://github.com/denoland/deno/releases/download/v${DENO_VERSION}/deno-x86_64-unknown-linux-gnu.zip" \
    && echo "${DENO_SHA256}  /tmp/deno.zip" | sha256sum -c - \
    && unzip -q /tmp/deno.zip -d /out \
    && chmod +x /out/deno

FROM debian:12-slim
ENV TZ=Asia/Shanghai PORT=8090 YTDLP_BIN=/app/yt-dlp

# ffmpeg 用于合并 YouTube 的音视频分轨。
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates ffmpeg \
    && rm -rf /var/lib/apt/lists/*

WORKDIR /app
COPY --from=build /out/link2media /app/link2media
COPY --from=build /out/yt-dlp /app/yt-dlp
COPY --from=build /out/deno /usr/local/bin/deno
COPY web/ ./web/

RUN groupadd --system app && useradd --system --gid app --create-home app \
    && mkdir -p /app/data \
    && chown -R app:app /app
USER app

EXPOSE 8090
CMD ["/app/link2media"]

HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
    CMD ["/app/link2media", "--health"]
