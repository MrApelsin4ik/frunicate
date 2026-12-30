# Multi-stage build so the target host only needs Docker -- no Go/Node
# toolchains have to be installed on it. Builds the frontend, embeds it into
# the Go binary (go:embed), and ships a minimal runtime image.
FROM node:24-alpine AS web-build
WORKDIR /web
# VITE_DEMO=1 включает баннер «демо-версия» в собранном фронтенде
ARG VITE_DEMO=0
ENV VITE_DEMO=$VITE_DEMO
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
RUN npm run build

FROM golang:1.26-alpine AS server-build
WORKDIR /server
COPY server/go.mod server/go.sum ./
RUN go mod download
COPY server/ ./
COPY --from=web-build /server/internal/httpapi/static/dist ./internal/httpapi/static/dist
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/p2p-calls-server ./cmd/server

FROM alpine:3.23
# ffmpeg assembles the downloadable recording mix server-side (one pass, cached)
# and burns the conference chat in as subtitles -- without it the mix endpoint
# reports itself unavailable. font-dejavu is required for Cyrillic subtitles:
# libass renders nothing for glyphs it has no font for, so the chat would
# silently come out blank.
RUN apk upgrade --no-cache && apk add --no-cache \
    ca-certificates postgresql16 su-exec ffmpeg font-dejavu
COPY --from=server-build /out/p2p-calls-server /usr/local/bin/p2p-calls-server
COPY deploy/entrypoint.sh /usr/local/bin/frunicate-entrypoint
VOLUME /data
ENTRYPOINT ["/usr/local/bin/frunicate-entrypoint"]
