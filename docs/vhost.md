# Виртуальные хосты и обратный прокси

Гейтвей слушает `127.0.0.1:8090` и отдаёт:

- обычные HTTP-страницы (`/login`, `/`, `/app.js`, …);
- **WebSocket** `/ws` — по нему идёт весь звук (сырой PCM в обе стороны), а не
  WebRTC. Поэтому никаких STUN/TURN/ICE настраивать не нужно, но прокси обязан
  пропускать WebSocket и не буферизовать поток.

Требования к прокси одинаковые для всех серверов:

1. `Upgrade` и `Connection` пробрасываются как есть (`http/1.1`);
2. таймаут чтения — большой (или нулевой): соединение живёт, пока человек в канале;
3. буферизация ответа выключена;
4. сайт открыт по **HTTPS** — иначе браузер не даст доступ к микрофону
   (`getUserMedia` работает только в защищённом контексте; исключение — `localhost`).

Поддомен в примерах — `tt.example.org`, апстрим — `127.0.0.1:8090`.

---

## Caddy (проще всего, сам получает сертификат)

```caddyfile
tt.example.org {
    reverse_proxy 127.0.0.1:8090 {
        # Caddy сам пробрасывает Upgrade/Connection,
        # но поток звука буферизовать нельзя
        flush_interval -1
    }
    # долгие соединения: без таймаута простоя
    timeouts {
        idle 0
    }
}
```

Если Caddy в докере на том же хосте: `reverse_proxy teamtalk-web:8090`.

---

## nginx

```nginx
map $http_upgrade $connection_upgrade {
    default upgrade;
    ''      close;
}

server {
    listen 443 ssl http2;
    server_name tt.example.org;

    ssl_certificate     /etc/letsencrypt/live/tt.example.org/fullchain.pem;
    ssl_certificate_key /etc/letsencrypt/live/tt.example.org/privkey.pem;

    location / {
        proxy_pass http://127.0.0.1:8090;
        proxy_http_version 1.1;

        proxy_set_header Host              $host;
        proxy_set_header X-Real-IP         $remote_addr;
        proxy_set_header X-Forwarded-For   $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;

        # WebSocket
        proxy_set_header Upgrade    $http_upgrade;
        proxy_set_header Connection $connection_upgrade;

        # звук идёт непрерывно — не буферизуем и не рвём по таймауту
        proxy_buffering off;
        proxy_read_timeout 3600s;
        proxy_send_timeout 3600s;
    }
}

server {
    listen 80;
    server_name tt.example.org;
    return 301 https://$host$request_uri;
}
```

Для старых nginx (до 1.3.13) вместо `map` пишут явно:
`proxy_set_header Connection "upgrade";` — но `map` надёжнее, потому что для
обычных запросов оставляет `close`.

---

## Apache httpd

Нужны модули `proxy`, `proxy_http`, `proxy_wstunnel`, `headers`, `ssl`, `rewrite`.

```apache
<VirtualHost *:443>
    ServerName tt.example.org

    SSLEngine on
    SSLCertificateFile    /etc/letsencrypt/live/tt.example.org/fullchain.pem
    SSLCertificateKeyFile /etc/letsencrypt/live/tt.example.org/privkey.pem

    # WebSocket: отдельный путь, поэтому правило идёт ПЕРВЫМ
    ProxyPass        /ws  ws://127.0.0.1:8090/ws
    ProxyPassReverse /ws  ws://127.0.0.1:8090/ws

    # всё остальное — обычный HTTP
    ProxyPreserveHost On
    ProxyPass        /  http://127.0.0.1:8090/
    ProxyPassReverse /  http://127.0.0.1:8090/

    # не буферизовать поток
    SetEnv proxy-sendchunked 1
    SetEnv proxy-nokeepalive 0
    ProxyTimeout 3600
</VirtualHost>

<VirtualHost *:80>
    ServerName tt.example.org
    Redirect permanent / https://tt.example.org/
</VirtualHost>
```

Если Apache стоит за другим прокси и WebSocket не поднимается, проверьте, что
модуль `proxy_wstunnel` включён (`a2enmod proxy_wstunnel`) и в логах нет
`AH01144: No protocol handler was valid for the URL /ws` — эта ошибка значит,
что запрос ушёл в `http://`, а не в `ws://`.

---

## Несколько поддоменов на один сервер TeamTalk

Один гейтвей умеет ходить только на один сервер TeamTalk (`TT_HOST`/`TT_PORT`),
но поднимать рядом второй экземпляр — это просто второй контейнер с другим
портом и другим `.env`:

```yaml
services:
  gateway-a:
    image: teamtalk-web:latest
    env_file: .env.a
    ports: ["127.0.0.1:8090:8090"]

  gateway-b:
    image: teamtalk-web:latest
    env_file: .env.b
    ports: ["127.0.0.1:8091:8090"]
```

```caddyfile
a.example.org {
    reverse_proxy 127.0.0.1:8090 {
        flush_interval -1
    }
}
b.example.org {
    reverse_proxy 127.0.0.1:8091 {
        flush_interval -1
    }
}
```

---

## Каналы в адресе

Путь в URL — это путь канала на сервере TeamTalk:

```
https://tt.example.org/                    → корневой канал
https://tt.example.org/Альянс              → канал «Альянс»
https://tt.example.org/Альянс/Студия       → подканал «Студия»
https://tt.example.org/alyans/studio?nick=Аня
```

- кириллицу браузер кодирует сам (`%D0%90...`), гейтвей раскодирует;
- `+` в пути тоже считается пробелом (как в поисковых строках);
- английские алиасы (`alyans`, `studio`) задаются в `gateway.json`:

```json
{
  "aliases": {
    "alyans": "Альянс",
    "studio": "Альянс/Студия"
  }
}
```

Алиас можно писать в любом сегменте пути — он разворачивается в полный путь
канала, например `/alyans/studio` → `/Альянс/Студия`.
