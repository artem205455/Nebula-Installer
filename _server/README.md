# Nebula Server

Go-сервер Nebula обслуживает основной сайт и закрытую раздачу релизов. Публичных домена два: `nebula.xyz.ci` и `installer.nebula.xyz.ci`.

## Маршрутизация

| Домен | Порт контейнера | Назначение |
|---|---:|---|
| `nebula.xyz.ci` | `39079` | Сайт из `./web`, документы и личный кабинет по пути `/account` |
| `installer.nebula.xyz.ci` | `39079` | Шлюз к приватному Distribution API |

Go-шлюз слушает `0.0.0.0:39079`. Distribution API слушает только `127.0.0.1:39080` и не должен публиковаться напрямую. Шлюз направляет запросы по hostname: основной домен получает сайт, домен Installer проксируется к внутреннему API. Запрос `https://installer.nebula.xyz.ci/` перенаправляется на установщик.

Публичные URL не содержат номера портов. В панели хостинга оба домена должны быть направлены на порт контейнера `39079`.

## Раздача релизов

- `GET /installer/stable/NebulaInstaller.exe` — установщик.
- `GET /installer/stable/NebulaInstaller.exe.sha256` — SHA-256 установщика.
- `GET /client/stable/client-manifest.json` и разрешённые assets — манифест и файлы клиента.
- `GET /launcher/stable/launcher-manifest.json` и разрешённые assets — манифест и файлы лаунчера.
- `GET /healthz` — техническое состояние Distribution API.

Сервер получает приватные GitHub Releases через `GITHUB_TOKEN`. Токен задаётся переменной окружения или приватным файлом `files/token.txt`; его нельзя помещать в архив, публичный репозиторий или браузерный код.

## Сайт

Все страницы и ресурсы сайта находятся в `web/`:

- `/` и `/download.html` — главная и загрузка;
- `/security` — центр безопасности;
- `/version-history` — история версий;
- `/privacy`, `/terms`, `/eula` — документы;
- `/contact` и `/faq` — контакты и ответы;
- `/account` и `/dashboard` — личный кабинет.

Главная страница и страница загрузки сохраняют исходный контент. Изменены только навигация и нижние ссылки, чтобы открыть новые информационные страницы. Загрузка всех компонентов по-прежнему проходит через Installer.

## Личный кабинет

Личный кабинет работает на основном домене: `/login` и `/dashboard`. API авторизации и косметики, подтверждение почты, скины и плащи используют тот же origin (`/api/auth/*`, `/api/cosmetics/*`, `/api/client/cosmetics`, `/cosmetics/*`, `/verify`). Отдельный panel-поддомен не нужен. Для включения нужны `AUTH_SECRET`, MySQL и учётные данные Mailjet. Без настроенной базы сайт и информационные страницы продолжают работать, а API аккаунта возвращает `503`.

Пользователи и сессии хранятся в MySQL. Пароли хешируются PBKDF2-HMAC-SHA256 (310 000 итераций), токены сессий хранятся в виде HMAC-хешей. Регистрация требует подтверждения email. Настройки и SQL-права описаны в `server/PANEL-SETUP.md`.

## TLS и запуск

Сервер поддерживает TLS passthrough и HTTP от TLS-терминатора на одном gateway listener. Для прямого TLS укажите сертификат и ключ через `TLS_CERT_FILE` и `TLS_KEY_FILE`. Сертификат должен покрывать `nebula.xyz.ci` и `installer.nebula.xyz.ci`.

См. `server/HOST-ROUTING.md`, `server/DEPLOY-TLS.md` и `CONTAINER-INSTALL-RU.md`. Реальные секреты и приватные ключи в архив не включаются.

## Прозрачность статуса

История версий не подставляет вымышленные номера и даты релизов. Заметки добавляются после публикации подтверждённых изменений.

## Nebula Account Dashboard

The account application is served on the main `nebula.xyz.ci` origin: `/login` and `/dashboard`. Authentication, cosmetics APIs, skin/cape files and email verification share that origin; the former panel hostname only redirects old links to the main domain.

The dashboard includes account overview, PNG skin upload/removal, a cape catalog with free and locked paid entries, cape selection, and password changes. Cosmetics are persisted in MySQL and PNG files under `NEBULA_COSMETICS_DIR`. See [`server/COSMETICS-API.md`](server/COSMETICS-API.md) for admin publishing, ownership grants, and the client cosmetics API.

Set a long random `PANEL_ADMIN_KEY` before enabling cape administration. The client cosmetics endpoint is read-only and rate-limited; it does not require a secret embedded in the distributed client. Paid cape checkout is not integrated: paid entries remain locked until an administrator grants ownership after confirming payment externally.
