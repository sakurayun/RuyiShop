# bun 装依赖，Node 跑 react-router build：纯 bun 运行时会把 react-dom/server
# 解析到 server.bun.js（缺 renderToPipeableStream），SPA 预渲染直接失败。
FROM node:22-bookworm-slim AS web-build
# 小内存构建机（如 2 GB 内存的服务器）用 --build-arg NODE_OPTIONS=--max-old-space-size=2560 放宽 V8 堆上限；不传时不变。
ARG NODE_OPTIONS
COPY --from=oven/bun:1.3 /usr/local/bin/bun /usr/local/bin/bun
WORKDIR /src
COPY frontend/ .
RUN bun install --frozen-lockfile && bun run build

FROM golang:1.26.10-bookworm AS api-build
WORKDIR /src
COPY backend/go.mod backend/go.sum ./
RUN go mod download
COPY backend/ .
COPY --from=web-build /src/build/client/ ./internal/pkg/webfs/dist/
RUN CGO_ENABLED=0 go build -trimpath -tags release -ldflags="-s -w" -o /pointshop ./cmd/server

# 视频/音频水印需要 ffmpeg、ffprobe、fpcalc，因此不用 scratch。
FROM debian:bookworm-slim
LABEL "language"="go"
RUN apt-get update \
  && apt-get install -y --no-install-recommends ca-certificates tzdata ffmpeg libchromaprint-tools \
  && rm -rf /var/lib/apt/lists/*
# 上传目录为 ./data/uploads，持久卷挂载到 /src/data。
WORKDIR /src
COPY --from=api-build /pointshop /src/pointshop
ENV TZ=Asia/Shanghai
EXPOSE 8080
CMD ["/src/pointshop"]
