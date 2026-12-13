#!/usr/bin/env python3
"""Создаёт .tt-файлы TeamTalk (двойной клик = вход под своей учёткой)
из XML-конфига сервера TeamTalk.

Пример:
    python3 serverxml_to_tt.py \\
        --input ~/tt/tt5srv.xml \\
        --output ./teamtalks/ \\
        --domain gumerov-amir.ru \\
        [--tcpport 10333 --udpport 10333] [--channel "Канал/Подканал"]

--tcpport/--udpport нужны, если сервер в Docker и снаружи порты другие.
Пароли берутся из XML; файлы получают права 600.
"""

import argparse
import os
import re
import sys
import xml.etree.ElementTree as ET

TT_VERSION = "5.0"
DEFAULT_PORT = 10333


def local(tag: str) -> str:
    """Имя тега без пространства имён, в нижнем регистре."""
    return tag.rsplit("}", 1)[-1].strip().lower()


def text(el) -> str:
    return (el.text or "").strip()


def find_text(root, names, parent_names=None):
    """Первое непустое значение тега из names (опционально — внутри parent_names)."""
    names = {n.lower() for n in names}
    parents = {p.lower() for p in parent_names} if parent_names else None
    for el in root.iter():
        if local(el.tag) not in names:
            continue
        if parents is not None:
            # ищем предка с нужным именем
            found = False
            for p in root.iter():
                if local(p.tag) in parents and el in list(p.iter()):
                    found = True
                    break
            if not found:
                continue
        if text(el):
            return text(el)
    return None


def collect_accounts(root):
    """Учётки: <user> (tt5srv 5.x) или <useraccount>/<account> — с логином/паролем."""
    accounts = []
    for el in root.iter():
        tag = local(el.tag)
        if tag not in ("user", "useraccount", "user-account", "account"):
            continue
        data = {local(k): (v or "").strip() for k, v in el.attrib.items()}
        for child in el:
            if text(child):
                data.setdefault(local(child.tag), text(child))
        username = data.get("username", "")
        password = data.get("password", "")
        if not username or not password:
            continue
        accounts.append({
            "username": username,
            "password": password,
            "note": data.get("note", ""),
            "type": data.get("user-type", data.get("usertype", "")),
        })
    return accounts


def safe_name(name: str) -> str:
    cleaned = re.sub(r'[\\/:*?"<>|\x00-\x1f]', "_", name).strip()
    return cleaned or "account"


def build_tt(server_name, domain, tcpport, udpport, encrypted, username, password, nickname, channel):
    tt = ET.Element("teamtalk", {"version": TT_VERSION})
    host = ET.SubElement(tt, "host")

    ET.SubElement(host, "name").text = server_name
    ET.SubElement(host, "address").text = domain
    ET.SubElement(host, "tcpport").text = str(tcpport)
    ET.SubElement(host, "udpport").text = str(udpport)
    ET.SubElement(host, "encrypted").text = "true" if encrypted else "false"

    auth = ET.SubElement(host, "auth")
    ET.SubElement(auth, "username").text = username
    ET.SubElement(auth, "password").text = password
    ET.SubElement(auth, "nickname").text = nickname
    ET.SubElement(auth, "statusmsg").text = ""

    if channel:
        join = ET.SubElement(host, "join")
        ET.SubElement(join, "channel").text = channel
        ET.SubElement(join, "password").text = ""
        ET.SubElement(join, "join-last-channel").text = "false"

    ET.indent(tt, space="    ")
    body = ET.tostring(tt, encoding="UTF-8", xml_declaration=False).decode("utf-8")
    return '<?xml version="1.0" encoding="UTF-8" ?>\n' + body + "\n"


def main() -> int:
    ap = argparse.ArgumentParser(description="Генерирует .tt-файлы из XML-конфига сервера TeamTalk.")
    ap.add_argument("--input", required=True, help="XML сервера TeamTalk (tt5srv.xml / tt5prosrv.xml)")
    ap.add_argument("--output", required=True, help="папка для .tt-файлов")
    ap.add_argument("--domain", required=True, help="публичный адрес сервера, например example.org")
    ap.add_argument("--tcpport", type=int, help="переопределить TCP-порт из XML")
    ap.add_argument("--udpport", type=int, help="переопределить UDP-порт из XML")
    ap.add_argument("--channel", default="", help="канал, в который заходить после входа")
    ap.add_argument("--encrypted", action="store_true", help="сервер с шифрованием (TLS)")
    ap.add_argument("--nickname-from-file", action="store_true",
                    help="не подставлять ник (клиент спросит сам)")
    args = ap.parse_args()

    root = ET.parse(args.input).getroot()

    server_name = find_text(root, ["server-name", "servername"], ["general", "hostproperties", "serverproperties"])
    server_name = server_name or "TeamTalk"

    tcpport = args.tcpport or int(find_text(root, ["tcpport"], ["general", "hostproperties"]) or DEFAULT_PORT)
    udpport = args.udpport or int(find_text(root, ["udpport"], ["general", "hostproperties"]) or DEFAULT_PORT)

    accounts = collect_accounts(root)
    if not accounts:
        print("В XML не нашлось учёток (ожидались <user> с <username>/<password>).", file=sys.stderr)
        return 1

    os.makedirs(args.output, exist_ok=True)

    written = []
    for acc in accounts:
        filename = safe_name(acc["username"]) + ".tt"
        path = os.path.join(args.output, filename)
        nickname = "" if args.nickname_from_file else acc["username"]
        body = build_tt(server_name, args.domain, tcpport, udpport, args.encrypted,
                        acc["username"], acc["password"], nickname, args.channel)
        with open(path, "w", encoding="utf-8", newline="\n") as fh:
            fh.write(body)
        os.chmod(path, 0o600)
        written.append(filename)

    print(f"Сервер: {server_name} — {args.domain}, TCP {tcpport}, UDP {udpport}, "
          f"шифрование: {'да' if args.encrypted else 'нет'}")
    print(f"Готово: {len(written)} файл(ов) в {args.output}")
    for name in written:
        print("  ", name)
    print("Внимание: в файлах лежат пароли — передавайте только владельцам учёток.")
    return 0


if __name__ == "__main__":
    sys.exit(main())
