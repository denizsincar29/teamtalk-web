#!/bin/sh
# Кладёт заголовок TeamTalk и libTeamTalk5.so в third_party/.
# Заголовок — из репозитория BearWare, библиотека — из клиентского архива команды.
set -eu
cd "$(dirname "$0")/.."
mkdir -p third_party/lib

if [ ! -f third_party/TeamTalk.h ]; then
  curl -fsSL -o third_party/TeamTalk.h \
    https://raw.githubusercontent.com/BearWare/TeamTalk5/master/Library/TeamTalk_DLL/TeamTalk.h
  echo "TeamTalk.h скачан"
fi

if [ ! -f third_party/lib/libTeamTalk5.so ]; then
  echo "Нужен libTeamTalk5.so: возьмите его из архива клиента TeamTalk 5 для Linux"
  echo "(.../client/libTeamTalk5.so) и положите в third_party/lib/"
  exit 1
fi
echo ok
