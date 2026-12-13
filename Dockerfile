# TeamTalk-гейтвей: сборка с cgo против официального SDK BearWare.
# SDK собран под Ubuntu 26.04 (glibc 2.43), поэтому база — ubuntu:26.04.

# --- Go-тулчейн берём из официального образа, он статический ---
FROM golang:1.25 AS gotool

# --- сборка ---
FROM ubuntu:26.04 AS build
RUN apt-get update && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends \
        ca-certificates curl p7zip-full gcc libc6-dev \
    && rm -rf /var/lib/apt/lists/*

COPY --from=gotool /usr/local/go /usr/local/go
ENV PATH="/usr/local/go/bin:${PATH}" \
    GOTOOLCHAIN=local \
    CGO_ENABLED=1 \
    CGO_CFLAGS="-O2"

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .

# TeamTalk.h и libTeamTalk5.so из архива SDK
RUN chmod +x scripts/fetch-sdk.sh && ./scripts/fetch-sdk.sh
RUN go build -trimpath -ldflags "-s -w" -o /out/gateway ./cmd/gateway

# --- запуск ---
FROM ubuntu:26.04

RUN apt-get update && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends \
        ca-certificates \
        libasound2t64 libpulse0 libsndfile1 \
        libx11-6 libxcb1 libdbus-1-3 \
        libssl3t64 libvorbis0a libzstd1 zlib1g libstdc++6 \
    && rm -rf /var/lib/apt/lists/*

COPY --from=build /out/gateway /usr/local/bin/gateway
COPY --from=build /src/third_party/lib/libTeamTalk5.so /usr/local/lib/libTeamTalk5.so
RUN echo /usr/local/lib > /etc/ld.so.conf.d/teamtalk.conf && ldconfig \
    && ! ldd /usr/local/lib/libTeamTalk5.so | grep -q "not found"

RUN useradd --system --create-home --home-dir /data --shell /usr/sbin/nologin gateway

ENV LISTEN=0.0.0.0:8090 \
    SECURE_COOKIE=true \
    CONFIG=/data/gateway.json

WORKDIR /data
USER gateway
EXPOSE 8090

ENTRYPOINT ["/usr/local/bin/gateway"]
