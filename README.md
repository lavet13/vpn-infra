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
1. [SSH: ключи, подключение, настройка клиента](#1-ssh-ключи-подключение-настройка-клиента) — команды по порядку: [1.0](#10-быстрый-путь-что-именно-набирать)
2. [Пользователь с sudo без пароля](#2-пользователь-с-sudo-без-пароля)
3. [Вход по ключу и жёсткая настройка sshd](#3-вход-по-ключу-и-жёсткая-настройка-sshd)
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

## 1. SSH: ключи, подключение, настройка клиента

### 1.0 Быстрый путь: что именно набирать

Это **все команды** для шагов 1–3 по порядку. Перед каждым шагом написано, **где** его выполнять. Подробные объяснения каждой команды и разбор ошибок — в 1.1–3.5; читать их не обязательно, если всё прошло гладко.

Везде замени заглушки: `<USER>` — имя пользователя (например `ivan`), `<ENTRY_IP>` — адрес сервера из панели хостера, `<HOST>` — любое короткое имя (например `vpn`).

| Метка              | Где выполнять                                                     |
| ------------------ | ----------------------------------------------------------------- |
| **[ПК]**           | терминал на своём компьютере                                      |
| **[сервер, root]** | на сервере, вошёл как `root` (приглашение заканчивается на `#`)   |
| **[сервер, user]** | на сервере, вошёл как `<USER>` (приглашение заканчивается на `$`) |

**Шаг 1 [ПК] — создать ключ.** На вопрос о пути — Enter, на passphrase — придумай пароль к ключу и введи дважды:

```bash
ssh-keygen -t ed25519 -C "<USER>@my-pc"
```

**Шаг 2 [ПК] — короткое имя для сервера.** Открыть файл:

```bash
nano ~/.ssh/config
```

Вставить, заменив заглушки, сохранить (`Ctrl+O`, `Enter`, `Ctrl+X`):

```text
Host <HOST>
    HostName <ENTRY_IP>
    User <USER>
    IdentityFile ~/.ssh/id_ed25519
    IdentitiesOnly yes
    ServerAliveInterval 30
```

```bash
chmod 600 ~/.ssh/config
```

**Шаг 3 [ПК] — первый вход под root.** Клиент спросит про отпечаток сервера — ответь `yes` (как сверить отпечаток, чтобы не попасть на подмену, — в 1.5). Пароль root — из письма или панели хостера:

```bash
ssh root@<ENTRY_IP>
```

**Шаг 4 [сервер, root] — пользователь с sudo без пароля.** `adduser` спросит пароль для нового пользователя (он понадобится один раз, в шаге 5) и данные вроде имени — их можно пропустить Enter'ом:

```bash
apt update && apt install -y sudo
adduser <USER>
usermod -aG sudo <USER>
echo '<USER> ALL=(ALL) NOPASSWD:ALL' > /etc/sudoers.d/90-<USER>
chmod 440 /etc/sudoers.d/90-<USER>
visudo -cf /etc/sudoers.d/90-<USER>
```

Последняя команда должна написать `parsed OK`. **Это окно не закрывай** до конца шага 8 — оно твоя страховка.

**Шаг 5 [ПК, новое окно терминала] — положить ключ на сервер.** Спросит пароль `<USER>` из шага 4:

```bash
ssh-copy-id -i ~/.ssh/id_ed25519.pub <USER>@<ENTRY_IP>
```

**Шаг 6 [ПК] — проверить вход по ключу.** Пароль пользователя спрашиваться **не должен** (может спросить только passphrase ключа):

```bash
ssh <HOST>
```

Уже на сервере проверь sudo — должно напечатать `OK`:

```bash
sudo -n true && echo OK
```

**Шаг 7 [сервер, user] — запретить вход по паролю и под root.** В этом же окне (вошёл через `ssh <HOST>`), заменив `<USER>` в строке `AllowUsers`:

```bash
sudo tee /etc/ssh/sshd_config.d/10-hardening.conf > /dev/null <<'EOF'
PermitRootLogin no
PasswordAuthentication no
KbdInteractiveAuthentication no
PubkeyAuthentication yes
AuthenticationMethods publickey
AllowUsers <USER>
MaxAuthTries 3
LoginGraceTime 30
X11Forwarding no
AllowAgentForwarding no
EOF
sudo sshd -t && sudo systemctl reload ssh
```

`sshd -t` молчит, если всё в порядке. Если он что-то напечатал — `reload` не выполнится; разбор в 3.2.

**Шаг 8 [ПК, ещё одно новое окно] — убедиться, что закрылось то, что нужно, и открыто то, что нужно:**

```bash
ssh -o PubkeyAuthentication=no <USER>@<ENTRY_IP>    # должно быть: Permission denied (publickey)
ssh root@<ENTRY_IP>                                  # должно быть: Permission denied
ssh <HOST>                                           # должно пустить
```

Все три совпали — можно закрывать окно root из шага 4. Не совпало — в окне root: `rm /etc/ssh/sshd_config.d/10-hardening.conf && systemctl reload ssh`, и смотри 3.4.

Готово. Дальше — [раздел 4](#4-базовая-подготовка-системы).

### 1.1 Как это устроено

В SSH две независимые проверки, и путать их — главный источник непонимания:

| Кто кого проверяет                                                               | Чем                                                | Где хранится                                               |
| -------------------------------------------------------------------------------- | -------------------------------------------------- | ---------------------------------------------------------- |
| **Ты проверяешь сервер** — что подключился к своему серверу, а не к подменённому | **ключ хоста** сервера (`/etc/ssh/ssh_host_*_key`) | у тебя в `~/.ssh/known_hosts` после первого подключения    |
| **Сервер проверяет тебя** — что ты имеешь право войти                            | **твой ключ пользователя** (`~/.ssh/id_ed25519`)   | публичная половина — на сервере в `~/.ssh/authorized_keys` |

Ключ — это пара файлов:

- **приватный** (`id_ed25519`) — остаётся только у тебя, никуда не копируется и не пересылается;
- **публичный** (`id_ed25519.pub`) — одна строка текста, её можно класть на любые серверы и показывать кому угодно.

При входе сервер даёт задачу, которую можно решить только приватным ключом; сам ключ по сети не передаётся. Поэтому вход по ключу надёжнее пароля: пароль можно подобрать или подсмотреть, ключ — нет.

### 1.2 Создать ключ (на своём ПК)

Один раз, на своём компьютере — не на сервере:

```bash
ssh-keygen -t ed25519 -C "<USER>@my-pc"
#   -t ed25519  тип ключа: короткий, быстрый, современный стандарт
#   -C          комментарий в конце публичного ключа, чтобы потом понять, чей он и откуда
```

Он спросит:

- **куда сохранить** — Enter (по умолчанию `~/.ssh/id_ed25519`);
- **passphrase** — пароль на сам файл ключа. **Задай его.** Украденный файл без passphrase сразу даёт вход на все твои серверы; с passphrase он бесполезен. Чтобы не вводить его каждый раз, есть агент (1.4).

В гайдах часто встречается `ssh-keygen -t rsa -b 4096` — тоже рабочий вариант, но ed25519 короче, быстрее и поддерживается любым OpenSSH последних десяти лет. RSA нужен только для очень старых систем.

Права на файлы — SSH **откажется** использовать ключ, если его могут читать другие:

```bash
chmod 700 ~/.ssh
chmod 600 ~/.ssh/id_ed25519
chmod 644 ~/.ssh/id_ed25519.pub
ls -la ~/.ssh                         # expect: drwx------ для папки, -rw------- для приватного ключа
```

Полезное:

```bash
cat ~/.ssh/id_ed25519.pub             # показать публичный ключ (одна строка: тип, ключ, комментарий)
ssh-keygen -lf ~/.ssh/id_ed25519.pub  # отпечаток (fingerprint) — короткий идентификатор ключа
ssh-keygen -p -f ~/.ssh/id_ed25519    # сменить или добавить passphrase, ключ остаётся тем же
```

**Резервная копия.** Потерял приватный ключ — потерял вход (останется только консоль хостера). Храни копию в менеджере паролей или на зашифрованном носителе, не в облаке открытым файлом.

**С телефона (Termux)** — то же самое: `pkg install openssh`, затем `ssh-keygen -t ed25519`. Это **отдельный** ключ со своей строкой в `authorized_keys`: так потерянный телефон отзывается удалением одной строки, не трогая ключ ПК.

### 1.3 `~/.ssh/config` — чтобы не набирать всё руками

```text
Host <HOST>
    HostName <ENTRY_IP>
    User <USER>
    Port 22
    IdentityFile ~/.ssh/id_ed25519
    IdentitiesOnly yes
    ServerAliveInterval 30
    ServerAliveCountMax 4
```

| Строка                   | Зачем                                                                                                                                                                                                        |
| ------------------------ | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| `Host <HOST>`            | короткое имя: дальше просто `ssh <HOST>`, `scp <HOST>:файл .`                                                                                                                                                |
| `HostName`               | реальный адрес                                                                                                                                                                                               |
| `User`, `Port`           | кем и на какой порт заходить                                                                                                                                                                                 |
| `IdentityFile`           | какой ключ предлагать                                                                                                                                                                                        |
| `IdentitiesOnly yes`     | предлагать **только** этот ключ. Без неё клиент перебирает все ключи из агента, и при 5–6 ключах сервер рвёт соединение по лимиту попыток (`Too many authentication failures`) раньше, чем дойдёт до нужного |
| `ServerAliveInterval 30` | каждые 30 секунд слать серверу «я жив». Иначе NAT (домашний роутер, мобильный оператор) молча забывает тихое соединение, и сессия зависает                                                                   |
| `ServerAliveCountMax 4`  | после 4 неотвеченных (2 минуты) — разорвать, а не висеть вечно                                                                                                                                               |

Права: `chmod 600 ~/.ssh/config`.

### 1.4 Агент: passphrase один раз за сеанс

`ssh-agent` держит расшифрованный ключ в памяти, и passphrase вводится один раз:

```bash
ssh-add ~/.ssh/id_ed25519     # спросит passphrase
ssh-add -l                    # какие ключи загружены в агент
ssh-add -D                    # выгрузить все (уходишь от компьютера надолго)
```

В большинстве рабочих окружений Linux агент уже запущен. Если `ssh-add` пишет `Could not open a connection to your authentication agent` — запусти его в текущей оболочке: `eval "$(ssh-agent -s)"`. Строка `AddKeysToAgent yes` в `~/.ssh/config` добавляет ключ в агент автоматически при первом использовании.

**Не включай `ForwardAgent`** для серверов, где root не только у тебя: root такого сервера может воспользоваться твоим агентом, пока ты подключён. Для захода через промежуточный сервер есть `ProxyJump` (1.6) — он агент не пробрасывает.

### 1.5 Первое подключение и проверка сервера

При первом входе клиент покажет:

```text
The authenticity of host '<ENTRY_IP>' can't be established.
ED25519 key fingerprint is SHA256:AbCd...
Are you sure you want to continue connecting (yes/no/[fingerprint])?
```

Это проверка из таблицы 1.1: «ты уверен, что это твой сервер?». Правильно — сравнить отпечаток с тем, что сервер показывает **сам о себе**. Открой веб-консоль (VNC) в панели хостера — она идёт не через сеть, подменить её нельзя — и выполни там:

```bash
ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub     # expect: тот же SHA256:..., что спросил клиент
```

Совпало — отвечай `yes`, отпечаток запишется в `~/.ssh/known_hosts`, и дальше клиент проверяет его молча.

Если позже увидишь:

```text
WARNING: REMOTE HOST IDENTIFICATION HAS CHANGED!
```

— ключ сервера на этом адресе другой. Нормальные причины: ты переустановил систему, или хостер выдал этот IP другому серверу, или ты сменил IP и старая запись осталась. **Ненормальная:** кто-то перехватывает соединение. Если причину знаешь — удали старую запись и подключись заново (снова сверив отпечаток):

```bash
ssh-keygen -R <ENTRY_IP>     # -R удалить записи этого адреса из known_hosts
```

Если причину не знаешь — не подключайся, сначала проверь отпечаток через консоль хостера.

Хостер прислал root-пароль письмом — смени его сразу после первого входа: `passwd`.

### 1.6 Повседневное

```bash
ssh <HOST>                                   # войти
ssh <HOST> 'uptime'                          # выполнить одну команду и выйти
ssh -t <HOST> 'sudo systemctl status ssh'    # -t: выделить терминал — нужно командам, которые что-то спрашивают
scp <HOST>:путь/на/сервере ./                # скачать файл
scp ./файл <HOST>:                           # загрузить в домашнюю папку на сервере
ssh -J <USER>@<JUMP_IP> <USER>@<ENTRY_IP>    # зайти через промежуточный сервер (ProxyJump)
```

Для долгих операций на сервере (установщик AmneziaWG с перезагрузками, большие обновления) запускай их внутри `tmux`: оборвалась связь — `ssh <HOST>`, затем `tmux attach`, и процесс никуда не делся.

```bash
sudo apt install -y tmux
tmux               # новая сессия
                   # отсоединиться, оставив всё работать: Ctrl+B, затем D
tmux attach        # вернуться
```

---

## 2. Пользователь с sudo без пароля

> Команды для набора — в [1.0](#10-быстрый-путь-что-именно-набирать), шаг 4. Здесь — что они делают.

Работать под root постоянно опасно: любая опечатка выполняется с полными правами, а root-вход по SSH — первое, что перебирают боты. Поэтому отдельный пользователь, а root-вход закрываем.

Заходим под root (пароль или ключ из панели хостера), сверив отпечаток (1.5):

```bash
ssh root@<ENTRY_IP>
```

Создаём пользователя и даём ему sudo:

```bash
apt update && apt install -y sudo           # sudo и вместе с ним visudo; на облачных образах обычно уже есть
id <USER>                                   # такого пользователя ещё нет? expect: "no such user"
adduser <USER>                              # спросит пароль: задай, он нужен для ssh-copy-id в шаге 3
usermod -aG sudo <USER>                     # -a добавить, -G в группу; без -a пользователь вылетит из остальных групп
```

`sudo` без пароля — отдельным файлом в `/etc/sudoers.d/`, сам `/etc/sudoers` не трогаем. Без редактора, одной командой (мы root, поэтому `>` работает):

```bash
echo '<USER> ALL=(ALL) NOPASSWD:ALL' > /etc/sudoers.d/90-<USER>
chmod 440 /etc/sudoers.d/90-<USER>          # sudo игнорирует файлы с правами шире 440
visudo -cf /etc/sudoers.d/90-<USER>         # -c только проверить, -f этот файл; expect: parsed OK
```

Что значит строка: пользователь `<USER>` на любом хосте (`ALL`) может выполнять команды от имени любого пользователя (`(ALL)`), любые (`ALL`), без пароля (`NOPASSWD:`).

Зачем `visudo -cf`: ошибка в sudoers ломает `sudo` целиком, а root-вход мы скоро закроем — можно остаться без прав. Если проверка ругается — `rm /etc/sudoers.d/90-<USER>` и заново, пока ты ещё root.

**`visudo: command not found`?** Две причины:

1. Не установлен пакет `sudo` — `visudo` приходит вместе с ним: `apt install -y sudo`.
2. Ты не root. `visudo` лежит в `/usr/sbin`, а в Debian этой папки нет в `PATH` обычного пользователя. Запускай как `sudo visudo …` или стань root через `su -` — **с дефисом**: `su` без дефиса оставляет твой `PATH`, и `/usr/sbin` в нём так и не появится. Проверка: `ls -l /usr/sbin/visudo`.

Проверка (может провалиться — для того и делаем):

```bash
visudo -c                                   # expect: все файлы "parsed OK"
ls -l /etc/sudoers.d/90-<USER>              # expect: -r--r----- root root (440)
su - <USER> -c 'sudo -n true && echo OK'    # -n: не спрашивать пароль; expect: OK
```

Цена `NOPASSWD`: кто получил твой SSH-ключ — получил root. Поэтому ключ с passphrase (1.2) и вход только по ключу (шаг 3).

Откат: `rm /etc/sudoers.d/90-<USER>` (вернёт sudo с паролем), `deluser --remove-home <USER>`.

---

## 3. Вход по ключу и жёсткая настройка sshd

> Команды для набора — в [1.0](#10-быстрый-путь-что-именно-набирать), шаги 5–8. Здесь — что они делают и что делать, если что-то не так.

### 3.1 Положить публичный ключ на сервер

**Вариант А — `ssh-copy-id` со своего ПК** (самый простой):

```bash
ssh-copy-id -i ~/.ssh/id_ed25519.pub <USER>@<ENTRY_IP>
#   спросит пароль <USER> из шага 2 — в последний раз; создаст ~/.ssh и authorized_keys с правильными правами
```

**Вариант Б — хостер уже положил твой ключ root'у** (ключ добавлен в панели при создании VPS). Копируем его пользователю, на сервере под root:

```bash
install -d -m 700 -o <USER> -g <USER> /home/<USER>/.ssh
install -m 600 -o <USER> -g <USER> /root/.ssh/authorized_keys /home/<USER>/.ssh/authorized_keys
```

**Вариант В — вручную.** На ПК `cat ~/.ssh/id_ed25519.pub`, скопировать строку целиком, на сервере под root:

```bash
install -d -m 700 -o <USER> -g <USER> /home/<USER>/.ssh
echo 'ssh-ed25519 AAAA... <USER>@my-pc' >> /home/<USER>/.ssh/authorized_keys    # >> дописать, > затёр бы
chown <USER>:<USER> /home/<USER>/.ssh/authorized_keys
chmod 600 /home/<USER>/.ssh/authorized_keys
```

Формат `authorized_keys`: **одна строка — один ключ** (ПК, телефон, ноутбук — каждый своей строкой). Строка должна быть цельной: перенос посередине при копировании ломает ключ.

Права важны: sshd по умолчанию (`StrictModes yes`) **игнорирует** `authorized_keys`, если домашняя папка, `~/.ssh` или сам файл доступны на запись кому-то кроме владельца. Снаружи это выглядит как «ключ не принимается» без объяснений.

```bash
ls -ld /home/<USER> /home/<USER>/.ssh                # expect: владелец <USER>, без w у группы и остальных
ls -l /home/<USER>/.ssh/authorized_keys              # expect: -rw------- <USER> <USER>
```

**Проверь вход по ключу в новом окне терминала**, старую сессию не закрывай:

```bash
ssh <HOST>          # должен пустить без пароля пользователя (максимум спросит passphrase ключа)
sudo -n true && echo OK
```

### 3.2 Закрыть пароли и root

Только после успешного входа по ключу. Настройки — отдельным файлом, основной `/etc/ssh/sshd_config` не трогаем (его может перезаписать обновление пакета):

```bash
sudo tee /etc/ssh/sshd_config.d/10-hardening.conf > /dev/null <<'EOF'
PermitRootLogin no
PasswordAuthentication no
KbdInteractiveAuthentication no
PubkeyAuthentication yes
AuthenticationMethods publickey
AllowUsers <USER>
MaxAuthTries 3
LoginGraceTime 30
X11Forwarding no
AllowAgentForwarding no
EOF
```

| Параметр                          | Что делает                                                                                                      |
| --------------------------------- | --------------------------------------------------------------------------------------------------------------- |
| `PermitRootLogin no`              | root по SSH не войдёт вообще; работаем через `<USER>` и `sudo`                                                  |
| `PasswordAuthentication no`       | пароли не принимаются — перебор паролей ботами теряет смысл                                                     |
| `KbdInteractiveAuthentication no` | закрывает второй путь ввода пароля (через PAM), иначе пароль мог бы проходить в обход предыдущей строки         |
| `PubkeyAuthentication yes`        | вход по ключу (и так включён; явно — для ясности)                                                               |
| `AuthenticationMethods publickey` | единственный разрешённый способ — ключ                                                                          |
| `AllowUsers <USER>`               | входить может только этот пользователь, остальные учётные записи — нет, даже с ключом. Несколько — через пробел |
| `MaxAuthTries 3`                  | после 3 неудачных попыток за соединение — разрыв                                                                |
| `LoginGraceTime 30`               | 30 секунд на вход, потом соединение закрывается (по умолчанию 120)                                              |
| `X11Forwarding no`                | пробрасывать графику на сервер без экрана незачем                                                               |
| `AllowAgentForwarding no`         | запрет проброса агента (см. 1.4)                                                                                |

`AllowTcpForwarding` не трогаем: проброс портов нужен для `ssh -J` (ProxyJump) через этот сервер и для туннелей вида `ssh -L`.

Почему имя файла начинается с `10-`: в sshd **для каждого параметра побеждает первое найденное значение**, а файлы из `sshd_config.d/` подключаются в самом начале `sshd_config` и читаются по алфавиту. cloud-init часто кладёт `50-cloud-init.conf` с `PasswordAuthentication yes` — наш `10-` прочитается раньше и победит.

Применить и проверить:

```bash
sudo sshd -t                                # проверка синтаксиса; пустой вывод = ок
sudo sshd -T | grep -Ei '^(permitrootlogin|passwordauthentication|kbdinteractiveauthentication|allowusers|maxauthtries) '
#   -T печатает ИТОГОВЫЕ значения после всех файлов; expect: no / no / no / <user> / 3
sudo systemctl reload ssh                   # на Debian сервис называется ssh; reload не рвёт текущие сессии
```

Проверка, которая может провалиться — **из нового окна**, старое не закрывай, пока все три не прошли:

```bash
ssh -o PubkeyAuthentication=no <USER>@<ENTRY_IP>    # expect: Permission denied (publickey)
ssh root@<ENTRY_IP>                                  # expect: Permission denied
ssh <HOST>                                           # expect: пускает
```

Откат: `sudo rm /etc/ssh/sshd_config.d/10-hardening.conf && sudo systemctl reload ssh`. Если заперся — консоль в панели хостера (она не зависит от SSH).

Двухфакторная аутентификация (коды из приложения) для личного сервера с входом только по ключу и passphrase — избыточна: это уже «что у тебя есть» (файл) плюс «что ты знаешь» (passphrase).

### 3.3 Порт SSH, файрвол и Fail2Ban

**Смена порта** (например, 22 → 2222) — не защита, а снижение шума: боты стучатся в 22-й, и журнал засоряется. Ключи и запрет паролей защищают и на 22-м. Если всё же меняешь — **до** установки AmneziaWG: установщик сам находит порт SSH и открывает именно его в UFW (или задай явно `--ssh-port=2222`).

```bash
echo 'Port 2222' | sudo tee /etc/ssh/sshd_config.d/20-port.conf
sudo sshd -t && sudo systemctl reload ssh
sudo ss -tlnp | grep sshd                   # -t TCP, -l слушающие, -n цифрами, -p процесс; expect: :2222
```

Если `ss` всё ещё показывает `:22` — проверь, не включена ли сокет-активация: `systemctl is-active ssh.socket`. При `active` порт задаётся в сокете, а не в `sshd_config` (`sudo systemctl edit ssh.socket`). Не забудь `Port 2222` в `~/.ssh/config` на ПК. Старую сессию держи открытой, пока не зайдёшь по новому порту.

**UFW и Fail2Ban вручную ставить не нужно** — установщик AmneziaWG (шаг 5) делает это сам: входящие запрещены, кроме SSH (с ограничением частоты подключений) и порта VPN; Fail2Ban банит адреса, перебирающие SSH. Как проверить:

```bash
sudo ufw status verbose                     # expect: deny (incoming), ALLOW/LIMIT для порта SSH и порта VPN
sudo fail2ban-client status sshd            # сколько адресов забанено сейчас
```

Если забанило тебя самого (например, после сканера портов или серии неудачных входов) — зайди через консоль хостера или с другого адреса:

```bash
sudo fail2ban-client set sshd unbanip <ТВОЙ_IP>
```

**Ставишь UFW сам, без установщика?** Сначала разреши SSH, потом включай — в обратном порядке отрежешь себя:

```bash
sudo ufw limit 22/tcp                       # limit: разрешить, но не больше 6 подключений за 30 с с одного адреса
sudo ufw enable
```

### 3.4 Диагностика: что значат ошибки

Подробный лог клиента: `ssh -v <HOST>` (`-vv`, `-vvv` — ещё подробнее). Лог сервера: `sudo journalctl -u ssh -n 50`.

| Ошибка                                   | Частые причины                                                                                                                                         |
| ---------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------ |
| `Permission denied (publickey)`          | не тот ключ (`IdentityFile`), не тот пользователь, ключа нет в `authorized_keys`, неправильные права на `~/.ssh` (3.1), пользователь не в `AllowUsers` |
| `Too many authentication failures`       | клиент перебрал слишком много ключей из агента — добавь `IdentitiesOnly yes` (1.3)                                                                     |
| `Connection refused`                     | sshd не запущен или слушает другой порт (`sudo ss -tlnp \| grep sshd`)                                                                                 |
| `Connection timed out`                   | файрвол режет порт, Fail2Ban забанил твой адрес, или IP сервера недоступен из твоей сети (блокировка)                                                  |
| `REMOTE HOST IDENTIFICATION HAS CHANGED` | ключ сервера сменился — разбор в 1.5                                                                                                                   |
| `UNPROTECTED PRIVATE KEY FILE!`          | права на приватный ключ шире 600 — `chmod 600 ~/.ssh/id_ed25519`                                                                                       |

### 3.5 Отозвать ключ

Потерял телефон, уволил ноутбук — удали его строку из `~/.ssh/authorized_keys` на сервере. Строки различаются по комментарию в конце (`-C` из 1.2):

```bash
grep -n '' ~/.ssh/authorized_keys           # строки с номерами
sed -i '/<USER>@old-phone$/d' ~/.ssh/authorized_keys    # удалить строку с этим комментарием
```

Остальные ключи продолжают работать.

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
# маскировка от фильтров; Cloudflare эти пакеты игнорирует
Jc = 6
Jmin = 10
Jmax = 50
I1 = <строка I1 из любого конфига warp-gen, раздел 8.1>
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

### 8.1 Запасной конфиг: WARP напрямую, без сервера

Если IP сервера заблокировали, устройство может подключаться **сразу к Cloudflare WARP**. Сервер здесь только создаёт файлы, трафик через него не идёт. Сайты видят IP Cloudflare, но с примерным местоположением самого устройства, а не сервера.

```bash
sudo apt install -y jq qrencode python3-cryptography
sudo install -m 700 scripts/warp-gen /usr/local/sbin/warp-gen
sudo warp-gen phone        # новый аккаунт WARP + 3 конфига с разными адресами: phone-1, phone-2, phone-3
sudo warp-gen anna         # другой человек или устройство — другое имя
```

- **Одно имя = одно устройство.** Один конфиг на двух устройствах работать не будет: они выбивают друг друга.
- Импортировать все три, включать **только один**: ключ у них общий.
- Перестал работать — включить следующий. Умерли все три — снова `sudo warp-gen phone`: аккаунт тот же, адреса новые.
- Файлы лежат в `/root/warp-gen/<имя>/` и содержат приватный ключ — в репозиторий не класть.

### 8.2 Вход через WARP: клиент → WARP → сервер → WARP

Оператор видит только Cloudflare, поэтому **блокировка IP сервера не мешает**. Сайты видят WARP сервера, а не сам сервер. Нужны два вложенных туннеля. Здесь — вариант для Linux, для Android — раздел 8.3.

На сервере (нужен установленный `warp-gen`, раздел 8.1):

```bash
sudo install -m 700 scripts/warp-chain /usr/local/sbin/warp-chain
sudo warp-chain pc         # клиент pc_chain + свой аккаунт WARP → 3 пары конфигов в /root/warp-chain/pc/
```

На клиенте все шесть файлов положить в `/etc/amnezia/amneziawg/` (права 600), дальше одной командой:

```bash
sudo awg-quick up chain-1    # сам поднимает и warpout-1
sudo awg-quick down chain-1  # сам опускает и warpout-1
```

Или через systemd, чтобы поднималось при загрузке (только одну пару; не смешивать с ручным `awg-quick`):

```bash
sudo systemctl enable --now awg-quick@chain-1
```

Проверка: `curl -4 -s https://api.ipify.org` показывает адрес Cloudflare, а на сервере у этого клиента в `awg show awg0 endpoints` тоже адрес Cloudflare, а не домашний.

- Включать **только одну** пару: ключи у них общие. Перестала подключаться — `down chain-1`, затем `up chain-2`.
- Умерли все три — снова `sudo warp-chain pc`: клиент и аккаунт те же, адреса WARP новые; на клиенте заменить файлы.
- Если WARP отвалился, маршрут `blackhole` не даёт клиенту обратиться к серверу напрямую.
- Одно имя = одно устройство. В файлах приватные ключи.

### 8.3 То же самое на Android (по QR)

Приложение [WG Tunnel](https://github.com/wgtunnel/android) умеет вложенные туннели (Multihop, с версии 5.8.0). Скрипт не нужен, хватает двух обычных QR:

```bash
sudo warp-gen phone                                          # вход: phone-1, phone-2, phone-3 (раздел 8.1)
sudo sh -c 'qrencode -t ansiutf8 < /root/awg/my_phone.conf'  # выход: обычный клиент сервера
```

1. Отсканировать оба QR в WG Tunnel.
2. В туннеле сервера (`my_phone`) у пира поставить `AllowedIPs = 0.0.0.0/0, ::/0`. Иначе IPv6 пойдёт только через WARP, мимо сервера.
3. В настройках `my_phone`: **Multihop → Entry tunnel → phone-1**.
4. Включать только `my_phone`: он сам поднимет вход.

Вход перестал работать — выбрать в Entry tunnel `phone-2` или `phone-3`.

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
4. Обновить `HostName` в `~/.ssh/config` и удалить старую запись из `known_hosts`: `ssh-keygen -R <OLD_IP>`. При первом входе на новый адрес клиент снова спросит отпечаток — он должен совпасть с прежним, ведь сервер тот же (сверка — 1.5). Раздать новые конфиги, повторить проверки из раздела 7.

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

Скрипт `scripts/warp-watchdog` + `systemd/warp-watchdog.{service,timer}`: каждые 3 минуты проверяет `warp=on` через `https://www.cloudflare.com/cdn-cgi/trace`, при сбое перезапускает `awg-quick@warp`, а если не помогло — перебирает другие адреса Cloudflare, пока WARP не ответит. Дальше по плану: уведомление в Telegram, переключение на запасной аккаунт WARP, пауза на час после неудачной перерегистрации.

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
├── LICENSE
├── .gitignore
├── warp/warp.conf.example           ← раздел 6.2 с заглушками вместо ключей
├── scripts/
│   ├── warp-chain                   ← раздел 8.2
│   ├── warp-gen                     ← раздел 8.1
│   └── warp-watchdog                ← раздел 11
└── systemd/
    ├── warp-watchdog.service
    └── warp-watchdog.timer
```

Правила игнорирования — в файле [`.gitignore`](.gitignore): конфиги с ключами, ключи и QR клиентов, аккаунт WARP, архивы установщика.

Репозиторий публичный, поэтому в нём **только заглушки**: ни реальных адресов, ни портов SSH, ни имён пользователей, ни ключей. Схема сама по себе не секрет; секрет — какой именно сервер её использует. Перед каждым коммитом:

```bash
git diff --cached | grep -Ei 'privatekey|presharedkey|headerprotectionkey|[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+'
```

Найтись могут только строки с заглушками в `<...>`, внутренние адреса `10.9.9.x` / `172.16.0.x` и адреса из примеров (`104.28.x.x`). Любой реальный адрес или ключ — убрать до коммита.
