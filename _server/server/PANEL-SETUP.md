# Аккаунт и Dashboard Nebula

Аккаунт и Dashboard обслуживаются на основном домене `https://nebula.xyz.ci`: вход и регистрация — `/login`, Dashboard — `/dashboard`. API авторизации, косметики и подтверждения email, а также файлы скинов и плащей используют тот же origin. Отдельный `panel`-поддомен не нужен.

## 1. Сеть и TLS

`nebula.xyz.ci` и `installer.nebula.xyz.ci` направляются на Go gateway `0.0.0.0:39079`. Distribution API остаётся на `127.0.0.1:39080` и не публикуется. TLS-сертификат должен покрывать оба hostname. Если старый `panel.nebula.xyz.ci` ещё используется для закешированных ссылок или закладок, его можно временно оставить на том же gateway; приложение перенаправит его на `nebula.xyz.ci`.

## 2. MySQL

Используйте MySQL 8+ или совместимую MariaDB с InnoDB и `utf8mb4`. Создайте отдельную базу и пользователя. Пример (замените пароль):

```sql
CREATE DATABASE nebula CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;
CREATE USER 'nebula_user'@'127.0.0.1' IDENTIFIED BY 'REPLACE_WITH_LONG_RANDOM_PASSWORD';
GRANT SELECT, INSERT, UPDATE, DELETE, CREATE, ALTER, INDEX, REFERENCES ON nebula.* TO 'nebula_user'@'127.0.0.1';
FLUSH PRIVILEGES;
```

При запуске сервис создаёт таблицы аккаунтов, сессий и косметики: `nebula_users`, `nebula_pending_registrations`, `nebula_sessions`, `nebula_skins`, `nebula_capes`, `nebula_cape_ownership` и `nebula_user_cosmetics`. Три стартовых плаща добавляются автоматически. Поэтому учётной записи MySQL нужны права на создание и изменение таблиц в этой базе.

## 3. Переменные окружения

```env
PANEL_PUBLIC_URL=https://nebula.xyz.ci
AUTH_SECRET=<случайная-строка-не-короче-32-символов>
AUTH_COOKIE_SECURE=true
DB_HOST=127.0.0.1
DB_PORT=3306
DB_NAME=nebula
DB_USER=nebula_user
DB_PASSWORD=<пароль-базы>
SMTP_USERNAME=<mailjet-api-key>
SMTP_PASSWORD=<mailjet-secret-key>
SMTP_FROM=<подтверждённый-адрес-отправителя>
NEBULA_COSMETICS_DIR=./data/cosmetics
PANEL_ADMIN_KEY=<другой-длинный-случайный-ключ>
```

`PANEL_PUBLIC_URL` оставлен с прежним именем для совместимости существующих `.env`, но его значение должно быть `https://nebula.xyz.ci`. Старое значение `https://panel.nebula.xyz.ci` автоматически нормализуется приложением на основной домен.

`SMTP_USERNAME` и `SMTP_PASSWORD` используются как ключ и секрет Mailjet HTTPS API. Адрес `SMTP_FROM` должен быть подтверждён у поставщика. Храните `.env`, `AUTH_SECRET`, ключи Mailjet и пароль базы вне Git и публичных архивов.

Для удалённой базы данных включите `DB_TLS=true` и используйте сертификат, доверенный системному хранилищу.

## 4. Сборка и проверка

Из корня проекта:

```bash
go mod download
go build -o nebula-server .
./nebula-server
```

На Windows используйте `go build -o nebula-server.exe .`.

Проверка `GET https://nebula.xyz.ci/api/health` показывает состояние API аккаунта. Если MySQL не настроен или недоступен, сайт и информационные страницы продолжают работать, а API аккаунта отключается и возвращает `503`.

Регистрация создаёт временную заявку на пять минут. Аккаунт создаётся только после явного подтверждения email. Пароли хешируются PBKDF2-HMAC-SHA256 с 310 000 итерациями; в базе хранится HMAC-хеш случайного токена сессии.

## 5. Скины, плащи и Nebula Client

PNG-скины пользователей и файлы плащей сохраняются в `NEBULA_COSMETICS_DIR`; каталог плащей и права пользователей хранятся в MySQL. Обязательно сохраняйте и базу, и эту папку при резервном копировании. Административная публикация плащей и выдача платных плащей описаны в [`COSMETICS-API.md`](COSMETICS-API.md). Оплата на сайте пока не подключена: платный плащ остаётся закрытым до ручной выдачи администратором после проверки оплаты.

Клиентский endpoint косметики: `GET /api/client/cosmetics?nick=<minecraft_nick>`. Он возвращает `nick`, абсолютные `skin_url` и `cape_url` на основном домене и `cape_kind`. Файлы доступны по `/cosmetics/skins/<file>.png` и `/cosmetics/capes/<file>.png`. Запрос ограничен rate limit; endpoint не требует пользовательской cookie, так как игровой клиент запрашивает публичные косметические данные по игровому нику.

## 6. Границы текущей реализации

В этой версии сервера есть локальные аккаунты с email-подтверждением и API косметики. Отдельная реализация Microsoft OAuth, серверная система лицензий и API управления устройствами в исходном проекте не обнаружены. Не подменяйте их фиктивными ответами: для интеграции Launcher и Dashboard сначала нужно согласовать существующий источник лицензий и контракт OAuth.
