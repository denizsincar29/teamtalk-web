# TeamTalk-гейтвей: сборка с cgo против официального SDK BearWare.
# SDK собран под Ubuntu 26.04 (glibc 2.43), поэтому база — ubuntu:26.04.

# --- сборка ---
FROM ubuntu:26.04 AS build
ARG GO_VERSION=1.27.5
RUN apt-get update && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends \
        ca-certificates curl p7zip-full gcc libc6-dev file \
        libasound2-dev libpulse-dev \
    && rm -rf /var/lib/apt/lists/*

RUN curl -fsSL "https://go.dev/dl/go${GO_VERSION}.linux-amd64.tar.gz" -o /tmp/go.tgz \
    && tar -C /usr/local -xzf /tmp/go.tgz && rm -f /tmp/go.tgz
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

# Все библиотеки, которые нужны SDK, собираем рядом с ним — тогда в рантайме
# не важно, как называются пакеты в дистрибутиве.
RUN mkdir -p /out/libs \
    && ldd third_party/lib/libTeamTalk5.so | awk '/=> \//{print $3}' | sort -u > /tmp/deps.txt \
    && grep -vE '/(libc|libm|libdl|libpthread|librt|ld-linux)[^/]*\.so' /tmp/deps.txt | xargs -r cp -L -t /out/libs \
    && cp -L third_party/lib/libTeamTalk5.so /out/libs/ \
    && ls /out/libs

# --- запуск ---
FROM ubuntu:26.04

RUN apt-get update && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends \
        ca-certificates \
    && rm -rf /var/lib/apt/lists/*

COPY --from=build /out/gateway /usr/local/bin/gateway
COPY --from=build /out/libs/ /usr/local/lib/teamtalk/

ENV LD_LIBRARY_PATH=/usr/local/lib/teamtalk
RUN ! ldd /usr/local/lib/teamtalk/libTeamTalk5.so | grep -q "not found"

RUN useradd --system --create-home --home-dir /data --shell /usr/sbin/nologin gateway

ENV LISTEN=0.0.0.0:8090 \
    SECURE_COOKIE=true \
    CONFIG=/data/gateway.json

WORKDIR /data
USER gateway
EXPOSE 8090

ENTRYPOINT ["/usr/local/bin/gateway"]
