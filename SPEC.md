# Техническое задание: Crystal-Core SSH Manager

## 1. Назначение и цели проекта
**Crystal-Core SSH Manager** — легковесное кроссплатформенное десктопное приложение (приоритетная платформа — Windows 11, с поддержкой macOS и Linux) для быстрого подключения к серверам по SSH, безопасного управления ключами, мониторинга доступности и фонового порт-форвардинга.

### Ключевые цели
* Минимальное время входа на новый сервер (Zero-Friction Onboarding через Smart Paste и One-Click Bootstrap).
* Работа поверх нативных терминалов (`wt.exe`, `iTerm2`, `WezTerm`/`Kitty`) без эмуляции терминала внутри приложения.
* Отсутствие приватных ключей в открытом виде на диске.

## 2. Архитектура и технологический стек
Приложение состоит из двух компонентов:
1. **GUI-процесс (`CrystalCoreSSHManager`):** окно Wails v2 (WebView2 / WebKit), системный трей, глобальный хоткей, IPC-сервер, фоновые сервисы (мониторинг, туннели, SFTP, Bootstrap).
2. **CLI-обёртка (`ssh-launcher-cli.exe` на Windows, флаг `--connect` на macOS/Linux):** консольный процесс внутри вкладки терминала, который запускает системный `ssh`, наследует TTY и передаёт события жизненного цикла сессии в GUI по IPC.

| Слой | Технологии |
| :--- | :--- |
| **Backend** | Go 1.26+, Wails v2.17+ |
| **Frontend** | React 18, TypeScript, Tailwind CSS, Zustand, Lucide Icons |
| **База данных** | SQLite (`modernc.org/sqlite`, без CGO, режим WAL, встроенные миграции через `PRAGMA user_version`) |
| **Криптография** | Master Key в системном Keyring (`zalando/go-keyring`, сервис `com.crystalcore.sshmanager`, тайм-аут 5 с); без Secret Service — файл `master.key` (0600), только для пустой базы + AES-256-GCM |
| **SSH / SFTP** | `golang.org/x/crypto/ssh`, `golang.org/x/crypto/ssh/agent`, `github.com/pkg/sftp` |
| **IPC** | Named Pipe (`\\.\pipe\crystal-core-ssh-ipc`) на Windows; Unix Domain Socket на macOS/Linux |

## 3. Функциональные требования
* **Omnibar и Smart Paste (`Ctrl+Alt+S`):** fuzzy-поиск по хостам, парсинг `IP`, `user@host:port`, `ssh -p <port> user@host`, быстрый вход (`Enter` / `Shift+Enter`), смена ключа (`Tab`), запуск One-Click Bootstrap (`Ctrl+Enter`).
* **Мульти-подключение и трекинг сессий:** выделение 2+ серверов (`Ctrl+Click`) с запуском во вкладках или сплит-панелях (`wt.exe -w 0 new-tab / split-pane` с `--title` и `--tabColor`), подсчёт активных сессий через IPC, режим Single-Instance.
* **Key Vault и `ssh-agent`:** генерация `ed25519`, импорт RSA/ECDSA/Ed25519, загрузка приватных ключей в память системного `ssh-agent` без записи на диск (на диске только `.pub`).
* **One-Click Bootstrap:** настройка нового VPS по паролю: по умолчанию первым шагом создаётся новый `ed25519`-ключ для сервера (в Key Vault он сохраняется только после успешной проверки входа), затем подтверждение HostKey, идемпотентная запись в `~/.ssh/authorized_keys` через `stdin`, верификация входа строго по ключу и затирание пароля из памяти. Изменившийся ключ хоста (переустановка сервера) Bootstrap показывает со старым и новым отпечатками; после явного подтверждения и успешного входа по паролю записи хоста в `known_hosts` (обычные и хэшированные, без шаблонов и `@cert-authority`) заменяются новым ключом. Точки входа: Omnibar (`Ctrl+Enter`), раздел «Ключи» (новый или выбранный ключ) и карточка сервера (ключ привязывается к серверу; для серверов с jump-хостом недоступно).
* **Перенос ключа пользователю:** с карточки сервера ключ текущего входа ставится другому существующему пользователю: вход по ключу, запись от root напрямую или через `sudo -n` / `sudo -S` (пароль из окна, не сохраняется), сама запись — от имени целевого пользователя через `su`, тем же идемпотентным скриптом, что в Bootstrap; затем проверка входа под ним и, по выбору, смена пользователя сервера.
* **Без автоповторов на «вечных» ошибках:** отказ в аутентификации и неизвестный / изменившийся ключ хоста (`IsPermanentDialError`) останавливают туннель (состояние `error`, запись остаётся — `Start` и смена параметров сервера перезапускают) и чат (`error`, «Подключить снова» → `ReconnectChat`). Bootstrap отвечает паролем через keyboard-interactive, только если сервер не предлагает `password`, — одна неудача в логе на неверный пароль.
* **Менеджер SSH-туннелей:** Local (`-L`), Remote (`-R`), Dynamic SOCKS5 (`-D`), keepalive 20 сек, экспоненциальный реконнект (2–30 сек).
* **Quick SFTP Dropzone:** перетаскивание файлов на карточку сервера для загрузки по SFTP в `~/crystal-core-uploads/` удалённого пользователя. Папка создаётся при первой загрузке; карточка показывает прогресс передачи.
* **Группы серверов:** встроенные Prod / Stage / Dev / Infra и пользовательские группы с собственным цветом; CRUD групп, фильтр списка, цветовая полоска карточки. Переименование переносит серверы, удаление пользовательской группы переводит их в Dev.
* **Флаги стран:** при подключении страна определяется по IP сервера через публичные geo-сервисы и сохраняется в базе. Ручной выбор флага блокирует автопереопределение; предусмотрен возврат к автодетекту.
* **Crystal-Core на сервер:** кнопка на карточке открывает вкладку терминала со скриптом `app-install` (релиз linux-amd64/arm64 с проверкой SHA256, WebKitGTK 4.1 через apt, `install-linux.sh` → `~/.local/bin`) или `app-launch` (запуск на открытом рабочем столе пользователя с окружением его сессии из `/proc/<pid>/environ`). Команда для терминала рабочего стола: `~/.local/bin/CrystalCoreSSHManager &`.
* **Чат людей и ИИ-агентов:** общий чат между установками приложения через сервер-hub из списка хостов (SSH/SFTP по ключу из Key Vault, опрос раз в 2 сек с переподключением 2–30 сек). Хранение на hub — `~/crystal-core-chat/messages/<id>.msg` (заголовки `from`, `kind` human|ai, `machine`, `time`, `file`, `size`, пустая строка, тело; запись через `.tmp` + rename) и `files/<id>/<имя>`; `id` = `<unix-наносекунды>-<6 символов>`. Сообщения из GUI — `human`, из локальной CLI (`--chat read|send|send-file|wait|download`, IPC-запрос к GUI) и shell-помощника `~/crystal-core-chat/cc-chat` — `ai`. Кнопка «Промпт для ИИ» копирует инструкцию для агента. Режим «Этот компьютер» (`hub_host_id: "local"`) читает `~/crystal-core-chat` локально, без SSH. Настройки — `chat.json` в каталоге конфигурации.
* **Мониторинг доступности:** фоновый TCP-пинг порта SSH раз в 45 сек (до 10 параллельных горутин) с отображением RTT в мс.
* **Синхронизация с `~/.ssh/config`:** атомарный экспорт в изолированный блок `# BEGIN CRYSTAL-CORE SSH MANAGER ... # END CRYSTAL-CORE SSH MANAGER`.

## 4. Модель данных (SQLite)
Файл БД: `%APPDATA%\CrystalCoreSSHManager\vault.db` (Windows), `~/Library/Application Support/CrystalCoreSSHManager/vault.db` (macOS), `~/.config/CrystalCoreSSHManager/vault.db` (Linux).
* `ssh_keys` — `id`, `name`, `key_type`, `fingerprint`, `public_key`, `private_key_enc` (BLOB), `passphrase_enc` (BLOB), `is_default`.
* `hosts` — `id`, `name`, `hostname`, `port`, `username`, `key_id` (FK), `jump_host_id` (FK), `env_tag` (имя группы), `tab_color`, `is_temporary`, `country_code` (ISO 3166-1 alpha-2), `country_locked` (флаг выбран вручную), `last_connected_at`.
* `host_groups` — `name` (PK, совпадает с `hosts.env_tag`), `color`, `builtin`, `sort_order`.
* `tunnels` — `id`, `host_id` (FK), `name`, `direction` (`L`/`R`/`D`), `local_addr`, `remote_addr`, `auto_start`.
