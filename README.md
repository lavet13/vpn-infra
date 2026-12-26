# vpn-infra: свой VPN-сервер с выходом через Cloudflare WARP

Инструкция, как поднять сервер AmneziaWG и подключить к нему телефон и компьютер. Здесь только команды по порядку, объяснения — в [`docs/`](docs).

```text
ты ──AmneziaWG──► твой сервер ──WARP──► Cloudflare ──► сайты
```

Сайты видят адрес Cloudflare, а не сервера. Если WARP упал, интернет в VPN пропадает, но адрес сервера не утекает. Зачем так — [docs/warp.md](docs/warp.md).

**Содержание:** [настроить сервер](#часть-1-настроить-сервер) · [подключить устройство](#часть-2-подключить-устройство) · [если сломалось](#часть-3-если-сломалось) · [шпаргалка по скриптам](#шпаргалка-по-скриптам)

**Что подставить в команды:**

| Заглушка | Что это |
|---|---|
| `<ENTRY_IP>` | IP сервера из панели хостера |
| `<USER>` | твой пользователь на сервере |
| `<HOST>` | короткое имя сервера в `~/.ssh/config`, например `vpn-mobile` |

---

## Часть 1. Настроить сервер

Все шаги одинаковы для обоих серверов. **Разница только в шаге 3**: у сервера для телефонов есть флаг `--mobile`.

### Шаг 1. Вход по SSH

Новый VPS: создать ключ и пользователя, закрыть вход по паролю. Команды — [docs/ssh.md, раздел 1.0](docs/ssh.md#10-быстрый-путь-что-именно-набирать).

Дальше всё выполняется **на сервере под root**:

```bash
ssh <HOST>
sudo -i
```

### Шаг 2. Обновить систему

```bash
apt update && apt full-upgrade -y
apt install -y git jq qrencode python3-cryptography minisign
reboot
```

После перезагрузки снова `ssh <HOST>` и `sudo -i`.

### Шаг 3. Установить AmneziaWG

Скачать [установщик](https://github.com/bivlked/amneziawg-installer) и проверить подпись:

```bash
mkdir -p /root/installer && cd /root/installer
BASE="https://github.com/bivlked/amneziawg-installer/releases/latest/download"
wget -O install_amneziawg_en.sh         "$BASE/install_amneziawg_en.sh"
wget -O install_amneziawg_en.sh.minisig "$BASE/install_amneziawg_en.sh.minisig"
minisign -V -P RWQXfpABHIpZPttqrwYrQNHRTk/iLIz4cVh9KkRwAElHP+CoW/NPEysN \
  -m install_amneziawg_en.sh -x install_amneziawg_en.sh.minisig
```

Должно быть `Signature and comment signature verified`. **Если нет — не запускать**, скачать оба файла заново.

Запустить **одну** из команд:

```bash
bash ./install_amneziawg_en.sh --endpoint=<ENTRY_IP>             # сервер для компьютеров
bash ./install_amneziawg_en.sh --mobile --endpoint=<ENTRY_IP>    # сервер для телефонов
```

| Вопрос | Ответ |
|---|---|
| Disable IPv6? | **Y** |
| Routing mode | **1 — All traffic** |
| Package cleanup | Enter. Удалит `unattended-upgrades`: обновления безопасности дальше ставить руками |
| Reboot now? | **y** |

Перезагрузок две. После каждой: `sudo -i`, `cd /root/installer` и та же команда ещё раз.

Проверка:

```bash
bash /root/awg/manage_amneziawg.sh check
```

### Шаг 4. Установить скрипты

```bash
git clone https://github.com/lavet13/vpn-infra.git /root/vpn-infra
cd /root/vpn-infra
install -m 700 scripts/* /usr/local/sbin/
```

Обновить их потом: `cd /root/vpn-infra && git pull && install -m 700 scripts/* /usr/local/sbin/`

### Шаг 5. Выход через WARP

**Только на новом сервере:** этот шаг перезаписывает `warp.conf`. Создать аккаунт WARP для сервера и заполнить файл из шаблона:

```bash
cd /root/vpn-infra
warp-gen server 1                        # QR-код сканировать не нужно, это для самого сервера

conf=/root/warp-gen/server/server-1.conf
get() { sed -nE "s/^$1 = //p" "$conf"; }
sed -E "
  s|^PrivateKey = .*|PrivateKey = $(get PrivateKey)|
  s|^Address = .*|Address = $(get Address | cut -d, -f1)/32|
  s|^I1 = .*|I1 = $(get I1)|
  s|^PublicKey = .*|PublicKey = $(get PublicKey)|
" warp/warp.conf.example > /etc/amnezia/amneziawg/warp.conf
chmod 600 /etc/amnezia/amneziawg/warp.conf
grep -c '= <из' /etc/amnezia/amneziawg/warp.conf    # должно быть 0: заглушек не осталось
```

Добавить защиту от утечки в `awg0.conf`. Порядок важен: остановить, изменить, запустить.

```bash
cd /etc/amnezia/amneziawg
grep -c blackhole awg0.conf              # должно быть 0; если 2 — уже добавлено, пропусти этот блок
systemctl stop awg-quick@awg0
sed -i '/^ListenPort/a PostUp = ip rule add iif %i blackhole priority 101\nPostDown = ip rule del iif %i blackhole priority 101' awg0.conf
systemctl start awg-quick@awg0
```

Включить WARP:

```bash
systemctl enable --now awg-quick@warp
```

> Переустановка с `--force` удаляет эти две строки из `awg0.conf`. После неё добавь их снова.

### Шаг 6. Watchdog

Сам чинит WARP, если тот завис. Проверяет раз в 3 минуты, запускать руками не нужно:

```bash
cd /root/vpn-infra
install -m 644 systemd/warp-watchdog.* /etc/systemd/system/
systemctl daemon-reload
systemctl enable --now warp-watchdog.timer
```

### Шаг 7. Проверить

```bash
curl -s --interface warp https://www.cloudflare.com/cdn-cgi/trace | grep warp=    # warp=on
ip rule show                                       # есть строки 100 (lookup 200) и 101 (blackhole)
systemctl list-timers | grep warp                  # watchdog запланирован
```

Затем подключи устройство (часть 2) и открой <https://api.ipify.org>: там должен быть адрес Cloudflare. **Если там `<ENTRY_IP>` — стоп, трафик идёт мимо WARP.**

---

## Часть 2. Подключить устройство

Есть три способа. Начинай с А, остальные — если А заблокировали.

| | Путь | Когда нужен |
|---|---|---|
| **А. Обычный** | ты → сервер → WARP | по умолчанию |
| **Б. Только WARP** | ты → WARP | запасной: работает без сервера |
| **В. Каскад** | ты → WARP → сервер → WARP | IP сервера заблокирован, но нужен именно сервер |

**Правила для всех способов:**

- Одно имя — одно устройство. С одним конфигом на двух устройствах они выбивают друг друга.
- QR-коды и файлы — это ключи. Передавай их лично и удаляй копии.
- Запасные конфиги (Б и В) добавь **заранее**: когда всё заблокируют, взять их будет сложнее.

Все команды — на сервере под root (`sudo -i`).

### А. Обычный

```bash
bash /root/awg/manage_amneziawg.sh add anna_phone          # новый клиент
qrencode -t ansiutf8 < /root/awg/anna_phone.conf           # показать QR
```

Отсканировать в приложении AmneziaWG или WG Tunnel. Для AmneziaVPN — файл `/root/awg/anna_phone.vpnuri`, для компьютера — `/root/awg/anna_phone.conf` ([как скачать](#как-скачать-файлы-с-сервера)).

Другие команды: `list` — список клиентов, `remove anna_phone` — удалить.

### Б. Только WARP

```bash
warp-gen anna                                              # 3 QR-кода, Enter — следующий
```

Отсканировать все три в AmneziaWG или WG Tunnel, **включать только один**. Перестал работать — включить следующий. Файлы: `/root/warp-gen/anna/`.

Сайты видят IP Cloudflare, но с местоположением самого устройства, а не сервера.

### В. Каскад на телефоне или компьютере (WG Tunnel)

Нужно приложение WG Tunnel: [Android](https://github.com/wgtunnel/android) (версия 5.8.0 или новее) или [Windows, Linux, macOS](https://github.com/wgtunnel/desktop). Обычные AmneziaVPN и AmneziaWG так не умеют.

На сервере под root:

```bash
warp-chain anna                                            # создать конфиги
warp-chain anna qr                                         # показать 4 QR-кода для телефона
```

Для компьютера — файлы ([как скачать](#как-скачать-файлы-с-сервера)), MTU и `AllowedIPs` в них уже правильные:

- Windows — `/root/warp-chain/anna/windows/`. С файлами из `app` будет ошибка «Недопустимый запрос»: Windows не принимает MTU меньше 1280;
- Linux, macOS — `/root/warp-chain/anna/app/`.

1. Добавить в приложение все четыре: `anna-server` и `anna-warp-1`, `-2`, `-3`.
2. В настройках `anna-server`: **Входной туннель** → `anna-warp-1` (раздел «Каскад» на Android, «Цепочка» на компьютере).
3. Включать **только `anna-server`**, WARP он поднимет сам.

Перестало работать — выбрать входным другой туннель WARP.

### В. Каскад в терминале Linux (awg-quick)

То же самое без приложения. Скрипт делает обе половины и связывает их:

```bash
warp-chain pc                                              # 3 пары файлов в /root/warp-chain/pc/
```

[Скачать](#как-скачать-файлы-с-сервера) все шесть файлов на компьютер и там выполнить:

```bash
sudo install -m 600 ./*.conf /etc/amnezia/amneziawg/
sudo awg-quick up chain-1                                  # включить; warpout-1 поднимется сам
sudo awg-quick down chain-1                                # выключить
```

Включать только одну пару. Перестала работать — `down chain-1`, затем `up chain-2`. Чтобы включалась при загрузке: `sudo systemctl enable --now awg-quick@chain-1`.

### Проверить каскад

На устройстве <https://api.ipify.org> показывает адрес Cloudflare. На сервере:

```bash
awg show awg0 endpoints                  # у этого клиента адрес Cloudflare (часто 104.28.x.x), не домашний
```

### Как скачать файлы с сервера

Папки в `/root` обычному пользователю закрыты, поэтому через временную копию. Пример для `warp-chain pc`:

```bash
# на сервере под root
install -d -m 700 -o <USER> -g <USER> /home/<USER>/share
install -m 600 -o <USER> -g <USER> /root/warp-chain/pc/*.conf /home/<USER>/share/

# на своём компьютере
scp '<HOST>:share/*' .

# снова на сервере: удалить копию, там ключи
rm -r /home/<USER>/share
```

---

## Часть 3. Если сломалось

Конфиги сами не устаревают, менять их по расписанию не нужно.

| Что видно | Что сломалось | Что делать |
|---|---|---|
| VPN подключён, сайты не грузятся | WARP на сервере | подождать 3–5 минут: watchdog чинит сам. Журнал — ниже |
| Не подключаются и VPN, и SSH, но с другой сети работает | заблокирован IP сервера | перейти на Б или В, либо [сменить IP](docs/ip.md) |
| Не подключается VPN, SSH работает | маскировка или порт | попробовать способ Б или В |
| Каскад работает, но медленно или рвётся | потери пакетов по дороге | [подобрать адрес WARP](#подобрать-хороший-адрес-warp) |
| Не работает один конфиг WARP | его адрес Cloudflare | включить следующий из трёх |
| Не работают все три | все три адреса | снова `warp-gen anna` или `warp-chain pc`: аккаунт тот же, адреса новые. Заменить конфиги на устройстве |
| Конфиг попал в чужие руки | — | удалить клиента (`remove`) и папку в `/root/warp-gen/` или `/root/warp-chain/`, создать заново |

```bash
journalctl -u warp-watchdog --since today          # что чинил watchdog; пусто или только Starting/Finished — сбоев не было
systemctl restart awg-quick@warp                   # перезапустить WARP вручную
awg show all latest-handshakes                     # 0 — туннель ни разу не подключился
```

### Подобрать хороший адрес WARP

Адреса Cloudflare неодинаковы: через одни пакеты теряются, через другие нет. Проверяет их `warp-probe` на компьютере с Linux. Ему нужна одна готовая пара `warpout-1.conf` и `chain-1.conf` в `/etc/amnezia/amneziawg/`: он берёт из неё ключи и адрес сервера, а адреса WARP подставляет разные. Поэтому сначала один раз создать конфиги обычным `warp-chain` и установить их, как в разделе про `awg-quick`; включать их не обязательно.

Выключить все VPN и запустить из копии репозитория:

```bash
sudo scripts/warp-probe 12            # проверить текущие адреса и 12 случайных, около 4 минут
sudo scripts/warp-probe 12 save       # то же и записать три лучших в warpout-1..3
```

| WARP | SERVER | Что это значит |
|---|---|---|
| потерь мало | потерь мало | хороший адрес |
| потерь много | — | адрес плохой именно для твоей сети, взять другой |
| потерь мало | много у всех адресов | UDP теряется перед сервером: хостер или маршрут. Адрес WARP не поможет — другой сервер или письмо хостеру |

Для второго набора конфигов с префиксом (`mob-warpout-1`, `mob-chain-1`): `sudo PREFIX=mob- scripts/warp-probe 12`.

Для WG Tunnel и телефонов: создать конфиги сразу с найденными адресами. На сервере под root:

```bash
ENDPOINT="8.47.69.3:955 162.159.195.1:946" warp-chain anna    # каскад, адреса из строки best
```

#### Проверить с компьютера друга (Windows, Linux)

`warp-probe` работает только на Linux и только в твоей сети. Другу отправить программу `warp-test` вместе с его конфигами:

1. Положить `warp-test.exe` и `warp-test/warp-test.bat` в папку с файлами `anna-server.conf` и `anna-warp-*.conf`.
2. Выключить VPN и запустить `warp-test.bat`: он спросит, сколько конфигов сохранить, сколько адресов проверить и сколько минут держать каждый. Без вопросов — сам `warp-test.exe`. Права администратора не нужны, проверка идёт 30–65 минут.
3. Удалить старые туннели из WG Tunnel и добавить файлы из появившейся папки `best`: там до пяти лучших адресов. Другое количество: `warp-test -best 8`, больше случайных адресов за один круг: `-n 20`. Если хороших не хватило, программа сама начинает новый круг с другими адресами, пока не наберёт нужное количество или не выйдет время (`-max 120` — в минутах). Со второго круга каждый адрес получает и новую маскировку (`I1`), поэтому если старые заблокируют, новые конфиги с сервера не нужны.

Сначала каждый адрес проверяется около 10 секунд. Потом хорошие по очереди держатся по 5 минут (`-long 5`): многие адреса сначала работают, а через пару минут обрываются. Чем дольше, тем надёжнее: `-long 30`. Без долгой проверки: `-long 0`.

Проверяется тот сервер, чей `-server.conf` лежит в папке. Таблица сохраняется в `warp-test.txt`, ключей в ней нет. Собрать программу самому:

```bash
cd warp-test && go mod tidy
GOOS=windows go build -trimpath -ldflags='-s -w' .      # warp-test.exe
go build -trimpath -ldflags='-s -w' .                   # для Linux
GOOS=android GOARCH=arm64 go build -trimpath -ldflags='-s -w' -o warp-test-android .
```

#### Проверить на телефоне (Android)

Нужен [Termux](https://github.com/termux/termux-app). Скачать на телефон `warp-test-android` и файлы из `/root/warp-chain/anna/app/`, выключить VPN и Wi-Fi, затем в Termux:

```bash
termux-setup-storage                                  # один раз: доступ к папке загрузок
mkdir -p ~/anna && cd ~/anna
cp ~/storage/downloads/{warp-test-android,anna-*.conf} .
chmod +x warp-test-android
./warp-test-android
rm -rf ~/storage/downloads/anna-best && cp -r best ~/storage/downloads/anna-best
```

Добавить в WG Tunnel файлы из `Download/anna-best`, потом удалить их из загрузок: в них ключи.

Адрес хорош только для той сети, где его проверяли. Для мобильного интернета раздай его с телефона на компьютер и запусти `warp-probe` там.

### Сменился IP сервера

```bash
sed -i "s/^export AWG_ENDPOINT=.*/export AWG_ENDPOINT='<NEW_IP>'/" /root/awg/awgsetup_cfg.init
bash /root/awg/manage_amneziawg.sh regen
```

Затем заново раздать конфиги из **А** и, если есть, заново выполнить `warp-chain`. Конфиги из **Б** менять не нужно. Как проверить новый адрес до раздачи конфигов и что делать, если сервер его не видит, — [docs/ip.md](docs/ip.md).

---

## Шпаргалка по скриптам

| Скрипт | Где запускать | Что делает |
|---|---|---|
| `manage_amneziawg.sh add имя` | сервер | клиент для способа А (скрипт установщика, лежит в `/root/awg/`) |
| `warp-gen имя [сколько]` | сервер | конфиги «устройство → WARP», по умолчанию 3 |
| `warp-chain имя [сколько]` | сервер | конфиги каскада для `awg-quick` и для WG Tunnel |
| `warp-chain имя qr` | сервер | QR-коды каскада для телефона |
| `warp-watchdog` | сам, по таймеру | чинит WARP на сервере |
| `warp-probe [сколько] [save]` | компьютер с Linux | ищет адреса WARP без потерь |

`warp-gen` делает одну половину каскада. `warp-chain` создаёт клиента на сервере, сам вызывает `warp-gen` и готовит обе половины: для `awg-quick` уже связанные, для WG Tunnel — в папке `app`, там их связывает приложение.

## Подробнее

- [docs/ssh.md](docs/ssh.md) — SSH с нуля, защита входа, разбор ошибок
- [docs/warp.md](docs/warp.md) — зачем WARP, что значит каждая строка, подробные проверки
- [docs/ip.md](docs/ip.md) — смена IP и второй IP вместо WARP

## Перед каждым коммитом

Репозиторий публичный: никаких реальных адресов, портов SSH, имён и ключей.

```bash
git diff --cached | grep -Ei 'privatekey|presharedkey|headerprotectionkey|[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+'
```

Найтись могут только заглушки в `<...>`, внутренние адреса `10.9.9.x` / `172.16.0.x`, адреса Cloudflare из скриптов и примеров. Реальный адрес сервера или ключ — убрать до коммита.
