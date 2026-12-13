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
# Копируем с сохранением путей: libpulse ищет libpulsecommon рядом с собой в
# подкаталоге pulseaudio, плоское копирование ломает зависимости.
RUN mkdir -p /out/root /tmp/libs \
    && ldd third_party/lib/libTeamTalk5.so | awk '/=> \//{print $3}' | sort -u > /tmp/deps.txt \
    && grep -vE '/(libc|libm|libdl|libpthread|librt|ld-linux)[^/]*\.so' /tmp/deps.txt > /tmp/keep.txt \
    && cat /tmp/keep.txt | xargs -r cp -L --parents -t /out/root \
    && install -D -m 755 third_party/lib/libTeamTalk5.so /out/root/usr/local/lib/libTeamTalk5.so \
    && cat /tmp/keep.txt

# --- запуск ---
FROM ubuntu:26.04

RUN apt-get update && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends \
        ca-certificates \
        libmpg123-0t64 libmp3lame0 \
        libasound2t64 \
    && rm -rf /var/lib/apt/lists/*

COPY --from=build /out/gateway /usr/local/bin/gateway
COPY --from=build /out/root/ /

ENV LD_LIBRARY_PATH=/usr/local/lib
RUN ldconfig \
    && ldd /usr/local/lib/libTeamTalk5.so > /tmp/ldd.txt \
    && grep "not found" /tmp/ldd.txt || true
RUN ! grep -q "not found" /tmp/ldd.txt

RUN useradd --system --create-home --home-dir /data --shell /usr/sbin/nologin gateway

ENV LISTEN=0.0.0.0:8090 \
    SECURE_COOKIE=true \
    CONFIG=/data/gateway.json

WORKDIR /data
USER gateway
EXPOSE 8090

ENTRYPOINT ["/usr/local/bin/gateway"]
