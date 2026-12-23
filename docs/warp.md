# Как это работает: выход через WARP

Команды для установки — в [README](../README.md). Здесь — зачем каждая часть нужна и как проверить её отдельно.

## Почему такая схема

Наблюдение осенью 2026: зарубежные VPN-серверы блокируются **точечно по IP** — весь адрес недоступен из РФ, соседние адреса той же подсети работают. Протокол, хостер и страна роли не играют.

Ведущая гипотеза: российские приложения на телефоне (их обязали по методичке Минцифры) видят, что включён VPN, а их серверы видят **адрес, с которого пришёл запрос** — то есть адрес выхода. Этот адрес уходит регулятору и блокируется. Если выход и вход — один и тот же IP, блокируется и вход, и сервер умирает за дни.

Правило: **трафик клиентов никогда не выходит с адреса, на который они подключаются.**

```text
телефон ──AmneziaWG──► <ENTRY_IP> (вход)  ──WARP──► Cloudflare ──► сайты
                       └ этот адрес знает только   └ приложения видят адрес Cloudflare
                         оператор связи
```

Если WARP упал — трафик клиентов **выбрасывается** (blackhole), а не уходит в обход через `<ENTRY_IP>`. «VPN подключён, интернета нет» — это безопасная поломка; утечка входа — нет.


## Как устроен выход через WARP

Одинаково для обоих серверов. Правило «вход ≠ выход» касается и компьютеров, просто на телефонах приложений-«стукачей» больше.

### Другой способ получить аккаунт: wgcf

В README аккаунт для сервера делает `warp-gen`. То же самое умеет отдельная программа `wgcf`:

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

### Файл `/etc/amnezia/amneziawg/warp.conf`

README заполняет этот файл сам. Вручную: ключи и адрес берём из `wgcf-profile.conf` (открыть рядом: `cat /root/warp/wgcf-profile.conf`). **Только IPv4**, строку `DNS` не переносим. Создать файл: `nano /etc/amnezia/amneziawg/warp.conf` и вставить:

```ini
[Interface]
PrivateKey = <из wgcf-profile.conf>
Address = <IPv4-адрес из wgcf-profile.conf, например 172.16.0.2/32>
MTU = 1280
# маскировка от фильтров; Cloudflare эти пакеты игнорирует
Jc = 6
Jmin = 10
Jmax = 50
I1 = <строка I1 из любого конфига warp-gen, README, «Б»>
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

### Blackhole в `awg0.conf` (fail-closed)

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

### Запуск и полный откат

```bash
ip rule show                                         # 100 и 101 должны быть свободны
systemctl enable --now awg-quick@warp
```

Полный откат WARP: `systemctl disable --now awg-quick@warp` **и** убрать две строки blackhole из `awg0.conf` (stop → edit → start). Без второго шага все клиенты останутся без интернета.


## Подробные проверки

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


## Watchdog

`warp-watchdog` раз в 3 минуты проверяет `warp=on` через `https://www.cloudflare.com/cdn-cgi/trace`. При сбое перезапускает `awg-quick@warp`, а если не помогло — перебирает другие адреса Cloudflare, пока WARP не ответит. Пока всё хорошо, он ничего не пишет в журнал.

Ещё не сделано: уведомление в Telegram, переключение на запасной аккаунт WARP, пауза на час после неудачной перерегистрации.

## Дополнительная защита системы

Закрываем непривилегированные user namespaces (меньше поверхность для эксплойтов ядра; на VPN-сервере они не нужны):

```bash
echo 'kernel.unprivileged_userns_clone = 0' | sudo tee /etc/sysctl.d/99-userns.conf
sudo sysctl --system | grep userns           # expect: kernel.unprivileged_userns_clone = 0
```

Откат: `sudo rm /etc/sysctl.d/99-userns.conf && sudo sysctl -w kernel.unprivileged_userns_clone=1`.

Docker на VPN-сервер **не ставим**: всё, что выходит из контейнеров, маскарадится на `<ENTRY_IP>`, а это тот самый адрес, который нельзя светить.

