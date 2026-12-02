# vpn-infra: свой AmneziaWG-сервер с выходом через Cloudflare WARP

Пошаговая инструкция: как поднять VPS с нуля, сделать пользователя с sudo и входом по ключу, поставить AmneziaWG (сервер для компьютеров и сервер для телефонов) и выпускать трафик клиентов через Cloudflare WARP так, чтобы адрес входа нигде не светился.

> Везде ниже — заглушки. Реальные адреса, порты, имена пользователей и ключи в этот репозиторий не попадают.
>
> | Заглушка     | Что подставить                                                |
> | ------------ | ------------------------------------------------------------- |
> | `<USER>`     | имя твоего пользователя на сервере                            |
> | `<ENTRY_IP>` | публичный IPv4 сервера (вход для клиентов)                    |
> | `<HOST>`     | короткое имя сервера в `~/.ssh/config`, например `vpn-mobile` |

> **Редактор.** В инструкции файлы правятся в `nano`: он есть в Debian из коробки, а подсказки по клавишам видны внизу экрана. Сохранить — `Ctrl+O`, затем `Enter`; выйти — `Ctrl+X`. Если привык к `vim` или `nvim` — используй его, команды те же, меняется только имя редактора.

## Содержание

0. [Почему такая схема](#0-почему-такая-схема)
1. [Ключ SSH на своём компьютере](#1-ключ-ssh-на-своём-компьютере)
2. [Пользователь с sudo без пароля](#2-пользователь-с-sudo-без-пароля)
3. [Вход по ключу и закрытие паролей](#3-вход-по-ключу-и-закрытие-паролей)
4. [Базовая подготовка системы](#4-базовая-подготовка-системы)
5. [Установка AmneziaWG (desktop и mobile)](#5-установка-amneziawg)
6. [Выход через WARP с защитой от утечки](#6-выход-через-warp-с-защитой-от-утечки)
7. [Проверки](#7-проверки)
8. [Клиенты: выдать и забрать конфиги](#8-клиенты)
9. [Если сменился IP сервера](#9-если-сменился-ip-сервера)
10. [План Б: второй IP вместо WARP](#10-план-б-второй-ip-вместо-warp)
11. [Watchdog (в работе)](#11-watchdog-в-работе)
12. [Структура репозитория и .gitignore](#12-структура-репозитория)

---

## 0. Почему такая схема

Наблюдение осенью 2026: зарубежные VPN-серверы блокируются **точечно по IP** — весь адрес недоступен из РФ, соседние адреса той же подсети работают. Протокол, хостер и страна роли не играют.

Ведущая гипотеза: российские приложения на телефоне (их обязали по методичке Минцифры) видят, что включён VPN, а их серверы видят **адрес, с которого пришёл запрос** — то есть адрес выхода. Этот адрес уходит регулятору и блокируется. Если выход и вход — один и тот же IP, блокируется и вход, и сервер умирает за дни.

Правило: **трафик клиентов никогда не выходит с адреса, на который они подключаются.**

```text
телефон ──AmneziaWG──► <ENTRY_IP> (вход)  ──WARP──► Cloudflare ──► сайты
                       └ этот адрес знает только   └ приложения видят адрес Cloudflare
                         оператор связи
```

Если WARP упал — трафик клиентов **выбрасывается** (blackhole), а не уходит в обход через `<ENTRY_IP>`. «VPN подключён, интернета нет» — это безопасная поломка; утечка входа — нет.

---

## 1. Ключ SSH на своём компьютере

Делается один раз на своём ПК, не на сервере.

```bash
ssh-keygen -t ed25519 -C "<USER>@my-pc"
#   -t ed25519  современный тип ключа: короткий и быстрый
#   -C          комментарий, чтобы потом понять, чей это ключ
# Пароль на ключ (passphrase) — желательно: украденный файл без него бесполезен.
```

Получатся два файла: `~/.ssh/id_ed25519` (приватный, **никому не отдавать**) и `~/.ssh/id_ed25519.pub` (публичный, его кладём на серверы).

Чтобы не набирать адрес каждый раз, запись в `~/.ssh/config`:

```text
Host <HOST>
    HostName <ENTRY_IP>
    User <USER>
    IdentityFile ~/.ssh/id_ed25519
```

После этого достаточно `ssh <HOST>` и `scp <HOST>:файл .`.

---

## 2. Пользователь с sudo без пароля

На свежем VPS заходим под root (пароль или ключ из панели хостера):

```bash
ssh root@<ENTRY_IP>
```

Создаём пользователя и даём ему sudo:

```bash
apt update && apt install -y sudo          # на облачных образах обычно уже есть
adduser <USER>                              # спросит пароль: задай, он нужен для ssh-copy-id в шаге 3
usermod -aG sudo <USER>                     # -a добавить, -G в группу; без -a пользователь вылетит из остальных групп
```

`sudo` без пароля — отдельным файлом в `/etc/sudoers.d/`, сам `/etc/sudoers` не трогаем. Без редактора, одной командой (мы ещё root, поэтому `>` работает):

```bash
echo '<USER> ALL=(ALL) NOPASSWD:ALL' > /etc/sudoers.d/90-<USER>
chmod 440 /etc/sudoers.d/90-<USER>          # sudo игнорирует файлы с правами шире 440
visudo -cf /etc/sudoers.d/90-<USER>         # -c только проверить, -f этот файл; expect: parsed OK
```

Что значит строка: пользователь `<USER>` на любом хосте (`ALL`) может выполнять команды от имени любого пользователя (`(ALL)`), любые (`ALL`), без пароля (`NOPASSWD:`).

Зачем `visudo -cf`: ошибка в sudoers ломает `sudo` целиком, а root-вход мы скоро закроем — можно остаться без прав. Если проверка ругается — `rm /etc/sudoers.d/90-<USER>` и заново, пока ты ещё root.

Проверка (может провалиться — для того и делаем):

```bash
visudo -c                                   # expect: все файлы "parsed OK"
ls -l /etc/sudoers.d/90-<USER>              # expect: -r--r----- root root (440)
su - <USER> -c 'sudo -n true && echo OK'    # -n: не спрашивать пароль; expect: OK
```

Цена `NOPASSWD`: кто получил твой SSH-ключ — получил root. Поэтому ключ с паролем (шаг 1) и вход только по ключу (шаг 3).

Откат: `rm /etc/sudoers.d/90-<USER>` (вернёт sudo с паролем), `deluser --remove-home <USER>`.

---

## 3. Вход по ключу и закрытие паролей

С **своего ПК** копируем публичный ключ на сервер:

```bash
ssh-copy-id -i ~/.ssh/id_ed25519.pub <USER>@<ENTRY_IP>
#   спросит пароль <USER> из шага 2 — последний раз
```

Если хостер уже положил твой ключ root'у, можно скопировать его на сервере:

```bash
install -d -m 700 -o <USER> -g <USER> /home/<USER>/.ssh
install -m 600 -o <USER> -g <USER> /root/.ssh/authorized_keys /home/<USER>/.ssh/authorized_keys
```

**Проверь вход по ключу в новом окне терминала**, старую сессию не закрывай:

```bash
ssh <HOST>          # должен пустить без пароля пользователя (максимум спросит passphrase ключа)
```

Только после этого закрываем пароли и root. Отдельным файлом, основной конфиг не трогаем:

```bash
sudo tee /etc/ssh/sshd_config.d/10-hardening.conf > /dev/null <<'EOF'
PermitRootLogin no
PasswordAuthentication no
KbdInteractiveAuthentication no
EOF
```

Почему имя начинается с `10-`: в sshd **для каждого параметра побеждает первое найденное значение**, а файлы из `sshd_config.d/` читаются по алфавиту. cloud-init часто кладёт `50-cloud-init.conf` с `PasswordAuthentication yes` — наш `10-` прочитается раньше и победит.

```bash
sudo sshd -t                                # проверка синтаксиса; пустой вывод = ок
sudo sshd -T | grep -Ei '^(permitrootlogin|passwordauthentication|kbdinteractiveauthentication) '
#   -T печатает ИТОГОВЫЕ значения; expect: no / no / no
sudo systemctl reload ssh                   # на Debian сервис называется ssh
```

Проверка, которая может провалиться — из нового окна:

```bash
ssh -o PubkeyAuthentication=no <USER>@<ENTRY_IP>    # expect: Permission denied (publickey)
ssh root@<ENTRY_IP>                                  # expect: Permission denied
ssh <HOST>                                           # expect: пускает
```

Откат: `sudo rm /etc/ssh/sshd_config.d/10-hardening.conf && sudo systemctl reload ssh`. Если заперся — консоль в панели хостера.

Порт SSH менять не обязательно. Если меняешь — до установки AmneziaWG: установщик сам находит порт SSH и открывает его в UFW (или явно `--ssh-port=`).

---

## 4. Базовая подготовка системы

```bash
sudo apt update && sudo apt full-upgrade -y
sudo reboot                                  # если пришло новое ядро
```

Закрываем непривилегированные user namespaces (меньше поверхность для эксплойтов ядра; на VPN-сервере они не нужны):

```bash
echo 'kernel.unprivileged_userns_clone = 0' | sudo tee /etc/sysctl.d/99-userns.conf
sudo sysctl --system | grep userns           # expect: kernel.unprivileged_userns_clone = 0
```

Откат: `sudo rm /etc/sysctl.d/99-userns.conf && sudo sysctl -w kernel.unprivileged_userns_clone=1`.

Docker на VPN-сервер **не ставим**: всё, что выходит из контейнеров, маскарадится на `<ENTRY_IP>`, а это тот самый адрес, который нельзя светить.

---

## 5. Установка AmneziaWG

Установщик: [bivlked/amneziawg-installer](https://github.com/bivlked/amneziawg-installer). Он ставит модуль ядра (DKMS), UFW, Fail2Ban и создаёт клиентов `my_phone` и `my_laptop`.

### 5.1 Скачать и проверить подпись

Не в `/root/awg/` — эту папку удаляет `--uninstall`.

```bash
sudo -i
apt install -y minisign
mkdir -p /root/installer && cd /root/installer
BASE="https://github.com/bivlked/amneziawg-installer/releases/latest/download"
wget -O install_amneziawg_en.sh         "$BASE/install_amneziawg_en.sh"
wget -O install_amneziawg_en.sh.minisig "$BASE/install_amneziawg_en.sh.minisig"
minisign -V -P RWQXfpABHIpZPttqrwYrQNHRTk/iLIz4cVh9KkRwAElHP+CoW/NPEysN \
  -m install_amneziawg_en.sh -x install_amneziawg_en.sh.minisig
```

Должно быть **обе** строки: `Signature and comment signature verified` и `Trusted comment: amneziawg-installer vX.Y.Z install_amneziawg_en.sh` (версия = последняя на странице релизов). Не сошлось — скачать оба файла заново; опять не сошлось — не запускать.

### 5.2 Запуск

Сервер для **компьютеров** (домашний интернет):

```bash
bash ./install_amneziawg_en.sh --endpoint=<ENTRY_IP>
```

Сервер для **телефонов** (мобильный интернет):

```bash
bash ./install_amneziawg_en.sh --mobile --endpoint=<ENTRY_IP>
#   --mobile    мобильный пресет обфускации + порт 443/udp (операторы режут нестандартные UDP-порты)
```

`--endpoint` — явно фиксируем адрес входа, чтобы не надеяться на автоопределение. Он сохраняется в `/root/awg/awgsetup_cfg.init` (строка `export AWG_ENDPOINT=...`).

Ответы на вопросы:

| Вопрос          | Ответ               | Почему                                                                                       |
| --------------- | ------------------- | -------------------------------------------------------------------------------------------- |
| Disable IPv6?   | **Y**               | IPv6 — лишний путь для утечки                                                                |
| Routing mode    | **1 — All traffic** | весь трафик телефона обязан уйти через выход; split-туннель отдаёт часть трафика мимо        |
| Package cleanup | Enter (да)          | удалит `unattended-upgrades`: обновления безопасности больше не ставятся сами — ставь руками |
| Reboot now?     | **y**               | перезагрузок две; после каждой: `sudo -i`, `cd /root/installer`, та же команда ещё раз       |

Проверка:

```bash
bash /root/awg/manage_amneziawg.sh check
bash /root/awg/manage_amneziawg.sh list
grep -h '^Endpoint' /root/awg/*.conf | sort | uniq -c    # expect: Endpoint = <ENTRY_IP>:<порт> у всех
```

Откат: `bash ./install_amneziawg_en.sh --uninstall` (сначала делает архив `/root/awg_uninstall_backup_*.tar.gz` с ключами; удалить его, когда не нужен).

---

## 6. Выход через WARP с защитой от утечки

Одинаково для обоих серверов. Правило «вход ≠ выход» касается и компьютеров, просто на телефонах приложений-«стукачей» больше.

### 6.1 Профиль WARP через wgcf

```bash
sudo -i
mkdir -p /root/warp && chmod 700 /root/warp && cd /root/warp
V=2.3.0                                              # проверь последнюю: github.com/ViRb3/wgcf/releases
curl -fsSLO "https://github.com/ViRb3/wgcf/releases/download/v${V}/checksums.txt"
grep linux_amd64 checksums.txt                       # точное имя файла
F=wgcf_${V}_linux_amd64
curl -fsSLO "https://github.com/ViRb3/wgcf/releases/download/v${V}/${F}"
grep " ${F}\$" checksums.txt | sha256sum -c -        # expect: OK; иначе стоп
mv "$F" wgcf && chmod 700 wgcf
./wgcf register --accept-tos                         # wgcf-account.toml — твой аккаунт WARP (секрет)
./wgcf generate                                      # wgcf-profile.conf — WireGuard-конфиг (секрет)
chmod 600 wgcf-*
grep -E '^(Address|MTU|Endpoint)' wgcf-profile.conf  # строки без ключей
```

### 6.2 `/etc/amnezia/amneziawg/warp.conf`

Ключи и адрес берём из `wgcf-profile.conf` (открыть рядом: `cat /root/warp/wgcf-profile.conf`). **Только IPv4**, строку `DNS` не переносим. Создать файл: `nano /etc/amnezia/amneziawg/warp.conf` и вставить:

```ini
[Interface]
PrivateKey = <из wgcf-profile.conf>
Address = <IPv4-адрес из wgcf-profile.conf, например 172.16.0.2/32>
MTU = 1280
Table = off

PostUp = ip route add default dev %i table 200
PostUp = ip rule add iif awg0 lookup 200 priority 100
PostUp = iptables -I FORWARD -i awg0 -o %i -j ACCEPT
PostUp = iptables -I FORWARD -i %i -o awg0 -m conntrack --ctstate RELATED,ESTABLISHED -j ACCEPT
PostUp = iptables -t nat -A POSTROUTING -o %i -j MASQUERADE

PostDown = ip rule del iif awg0 lookup 200 priority 100
PostDown = iptables -D FORWARD -i awg0 -o %i -j ACCEPT
PostDown = iptables -D FORWARD -i %i -o awg0 -m conntrack --ctstate RELATED,ESTABLISHED -j ACCEPT
PostDown = iptables -t nat -D POSTROUTING -o %i -j MASQUERADE

[Peer]
PublicKey = <из wgcf-profile.conf>
AllowedIPs = 0.0.0.0/0
Endpoint = engage.cloudflareclient.com:2408
```

Что делает каждая часть:

| Строка                                         | Зачем                                                                                                                                                                                                                                              |
| ---------------------------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `Table = off`                                  | без неё `awg-quick` сделает WARP маршрутом по умолчанию для **всего сервера**, включая твою SSH-сессию                                                                                                                                             |
| `MTU = 1280`                                   | установщик уже режет MSS до 1240 на `awg0` — совпадает                                                                                                                                                                                             |
| `ip route add default dev %i table 200`        | отдельная таблица маршрутов: «всё — в WARP». `%i` = `warp`. Без `via`: у WireGuard-интерфейса нет шлюза, он точка-точка                                                                                                                            |
| `ip rule add iif awg0 lookup 200 priority 100` | пакеты, **пришедшие от клиентов** (`iif awg0`), сначала смотрят в таблицу 200. Свой трафик сервера (включая сам туннель WARP) сюда не попадает — поэтому нет петли                                                                                 |
| `FORWARD ... -i awg0 -o %i ACCEPT`             | разрешить пересылку клиенты → WARP (вставка `-I` наверх, выше запретов UFW)                                                                                                                                                                        |
| `FORWARD ... RELATED,ESTABLISHED`              | обратно пускаем только **ответы** на соединения клиентов; извне к телефонам открыть соединение нельзя                                                                                                                                              |
| `nat POSTROUTING -o %i MASQUERADE`             | подменить адрес клиента `10.x` на адрес WARP — Cloudflare знает только его                                                                                                                                                                         |
| `PostDown`                                     | те же правила с `del`/`-D`. **Для маршрута зеркала нет**: он исчезает вместе с интерфейсом, а `PostDown` выполняется после удаления интерфейса — `ip route del` упал бы, и из-за `set -e` в `awg-quick` остальные строки очистки не выполнились бы |
| `AllowedIPs = 0.0.0.0/0`                       | только IPv4                                                                                                                                                                                                                                        |

```bash
chmod 600 /etc/amnezia/amneziawg/warp.conf           # там приватный ключ
```

### 6.3 Blackhole в `awg0.conf` (fail-closed)

В `/etc/amnezia/amneziawg/awg0.conf`, секция `[Interface]`, **добавить** (строки установщика не трогать):

```ini
PostUp = ip rule add iif %i blackhole priority 101
PostDown = ip rule del iif %i blackhole priority 101
```

Здесь `%i` = `awg0`. Если в таблице 200 нет маршрута (WARP остановлен или упал), правило 100 ничего не находит, ядро идёт к следующему правилу — 101 выбрасывает пакет. До таблицы `main` (выход через `<ENTRY_IP>`) трафик клиентов не доходит никогда.

Почему blackhole в `awg0.conf`, а не в `warp.conf`: при `systemctl stop awg-quick@warp` выполнился бы `PostDown` WARP и удалил бы blackhole в тот самый момент, когда таблица 200 опустела — трафик ушёл бы через вход. Blackhole должен жить, пока живы клиенты, то есть вместе с `awg0`.

Порядок правки: **stop → edit → start** (не `restart`: при `restart` остановка выполнит уже новый `PostDown` и попробует удалить правило, которого ещё нет):

```bash
systemctl stop awg-quick@awg0
nano /etc/amnezia/amneziawg/awg0.conf      # две строки — перед первой строкой [Peer]
systemctl start awg-quick@awg0
```

Важно: `--force`-переустановка пересобирает `[Interface]` в `awg0.conf` — эти две строки придётся добавить снова. `add`, `regen`, `remove` их сохраняют.

### 6.4 Запуск

```bash
ip rule show                                         # 100 и 101 должны быть свободны
systemctl enable --now awg-quick@warp
```

Полный откат WARP: `systemctl disable --now awg-quick@warp` **и** убрать две строки blackhole из `awg0.conf` (stop → edit → start). Без второго шага все клиенты останутся без интернета.

---

## 7. Проверки

Каждая может провалиться — для того они и нужны.

```bash
ip rule show
#   expect: 100: from all iif awg0 lookup 200
#           101: from all iif awg0 blackhole
ip route show table 200                              # expect: default dev warp scope link
curl -4 -sS --max-time 10 --interface warp https://api.ipify.org; echo
#   expect: адрес Cloudflare (часто 104.28.x.x), НЕ <ENTRY_IP>
awg show warp latest-handshakes                      # Unix-время; date -d @<число> — перевести
iptables -S FORWARD | sort | uniq -d                 # expect: пусто (нет дублей)
iptables -t nat -S POSTROUTING                       # expect: по одному MASQUERADE на eth0 и на warp
```

С телефона (на мобильном интернете для mobile-сервера):

1. Сайт «какой мой IP» → **адрес Cloudflare**. Показывает `<ENTRY_IP>` — стоп, трафик утекает мимо WARP.
2. На сервере `systemctl stop awg-quick@warp` → VPN подключён, страницы **не грузятся** (blackhole работает). `ip rule show` → осталось только 101.
3. `systemctl start awg-quick@warp` → всё работает.

Перезагрузка: `sudo reboot`, потом `uptime -s` (время загрузки), `ip rule show` (100 и 101 на месте), `curl --interface warp …` (адрес Cloudflare).

Как читать «свежесть» WARP: рукопожатие обновляется примерно раз в 2 минуты, **пока идёт трафик**. Клиенты активны и возраст рукопожатия растёт дальше ~3 минут — WARP завис, первое действие `systemctl restart awg-quick@warp`. Никого нет — любой возраст нормален.

---

## 8. Клиенты

```bash
sudo bash /root/awg/manage_amneziawg.sh add <имя>            # новый клиент: .conf, .vpnuri, QR в /root/awg/
sudo bash /root/awg/manage_amneziawg.sh list
sudo bash /root/awg/manage_amneziawg.sh remove <имя>
```

Забрать файлы на ПК. `/root/awg/` недоступна обычному пользователю, поэтому через промежуточную копию:

```bash
# на сервере: копия в домашнюю папку, владелец — ты
sudo install -m 600 -o <USER> -g <USER> /root/awg/{my_phone,my_laptop}.vpnuri /home/<USER>/
#   {a,b} разворачивает ТВОЯ оболочка как текст, папку читать не нужно — поэтому работает с обычным sudo
#   (звёздочка /root/awg/*.vpnuri так не сработает: её разворачивает оболочка, а читать /root/awg она не может)

# на ПК:
scp '<HOST>:*.vpnuri' ~/vpn/                                  # кавычки: звёздочку разворачивает сервер, не ПК

# на сервере: убрать промежуточные копии
rm ~/*.vpnuri
```

После раздачи удали файлы и на ПК: каждый — рабочий ключ к серверу.

---

## 9. Если сменился IP сервера

От адреса зависят только конфиги клиентов. `warp.conf`, правила `ip rule`, UFW и MASQUERADE привязаны к именам интерфейсов.

1. **Проверить, что новый адрес не заблокирован заранее** (хостеры переиспользуют адреса). С телефона на мобильном интернете, в Termux:
   ```bash
   ping -c 3 <NEW_IP>
   nc -vz -w 5 <NEW_IP> 22             # expect: succeeded / open
   ```
   Не отвечает с мобильного, но отвечает из дома — адрес мёртв, менять снова.
2. В `/root/awg/awgsetup_cfg.init` поменять строку на `export AWG_ENDPOINT='<NEW_IP>'` (формат строго такой: без отступа, без пробелов вокруг `=`, одинарные кавычки).
3. Перевыпустить конфиги и проверить:
   ```bash
   sudo bash /root/awg/manage_amneziawg.sh regen
   sudo sh -c 'grep -h "^Endpoint" /root/awg/*.conf' | sort | uniq -c   # expect: везде <NEW_IP>
   ```
4. Обновить `HostName` в `~/.ssh/config`, раздать новые конфиги, повторить проверки из раздела 7.

---

## 10. План Б: второй IP вместо WARP

Если WARP станет проблемой (капчи, отказ в регистрации, блокировка аккаунта), выход можно сделать на **втором IPv4 того же сервера**. Блокировки точечные по IP, поэтому заблокированный выход не задевает вход. Лучше, если второй адрес из другой подсети.

1. Купить дополнительный IPv4 у хостера. Если после перезагрузки из панели его нет в `ip -br addr` — добавить вручную в отдельный файл (не в `50-cloud-init`, его перезаписывает cloud-init):
   ```text
   # /etc/network/interfaces.d/60-exit-ip
   iface eth0 inet static
       address <EXIT_IP>/32
   ```
   Применяется перезагрузкой — держи консоль хостера под рукой.
2. Проверить адрес (на время теста остановить `awg0`, иначе MASQUERADE перепишет источник):
   ```bash
   sudo systemctl stop awg-quick@awg0
   curl -4 -sS --max-time 10 --interface <EXIT_IP> https://api.ipify.org; echo     # expect: <EXIT_IP>
   sudo systemctl start awg-quick@awg0
   ```
3. Отключить WARP (раздел 6.4, полный откат), затем:
   ```bash
   sudo bash /root/awg/manage_amneziawg.sh exit-ip <EXIT_IP>    # нужен установщик v6.3.0+
   sudo apt update && sudo apt install conntrack                # чтобы при смене выхода сбрасывались открытые соединения
   ```
   Конфиги клиентов не меняются. Заблокировали выход — купить новый IP и снова `exit-ip <новый>`. Отключить: `exit-ip off` (тогда трафик пойдёт с `<ENTRY_IP>` — только если клиентов нет).

Пока блокировка односторонняя (абоненты в РФ не могут подключиться к адресу, но сам адрес достучаться до российских сайтов может), заблокированный выход продолжает работать. Менять его нужно, только когда перестали открываться российские сайты.

---

## 11. Watchdog (в работе)

Скрипт `scripts/warp-watchdog` + `systemd/warp-watchdog.{service,timer}`: каждые 3 минуты проверяет `warp=on` через `https://www.cloudflare.com/cdn-cgi/trace`, при первом сбое перезапускает `awg-quick@warp`. Дальше по плану: уведомление в Telegram, переключение на запасной аккаунт WARP, пауза на час после неудачной перерегистрации.

Установка (когда будет готов):

```bash
sudo install -m 700 scripts/warp-watchdog /usr/local/sbin/warp-watchdog
sudo install -m 644 systemd/warp-watchdog.service systemd/warp-watchdog.timer /etc/systemd/system/
sudo systemctl daemon-reload
sudo systemctl enable --now warp-watchdog.timer
sudo journalctl -u warp-watchdog -n 20
```

---

## 12. Структура репозитория

```text
vpn-infra/
├── README.md                        ← этот файл
├── .gitignore
├── warp/warp.conf.example           ← раздел 6.2 с заглушками вместо ключей
├── scripts/warp-watchdog
└── systemd/
    ├── warp-watchdog.service
    └── warp-watchdog.timer
```

`.gitignore` — страховка от случайного коммита секретов:

```gitignore
# конфиги с ключами
*.conf
!*.conf.example
# клиентские ключи и QR
*.vpn
*.vpnuri
*.png
# аккаунт и профиль WARP
wgcf-account.toml
wgcf-profile.conf
# архивы установщика с ключами
*.tar.gz
```

Репозиторий публичный, поэтому в нём **только заглушки**: ни реальных адресов, ни портов SSH, ни имён пользователей, ни ключей. Схема сама по себе не секрет; секрет — какой именно сервер её использует. Перед каждым коммитом:

```bash
git diff --cached | grep -Ei 'privatekey|presharedkey|headerprotectionkey|[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+'
```

Найтись могут только строки с заглушками в `<...>`, внутренние адреса `10.9.9.x` / `172.16.0.x` и адреса из примеров (`104.28.x.x`). Любой реальный адрес или ключ — убрать до коммита.
