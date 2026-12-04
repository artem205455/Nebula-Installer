# Nebula Client website

## Files
- `index.html` — главная страница.
- `download.html` — отдельная страница загрузки.
- `style.css` — стили и адаптивная вёрстка.
- `assets/nebula-mark.png` — сгенерированный знак Nebula.
- `assets/minecraft-landscape.webp` — фон в Minecraft-стилистике.
- `assets/site.js` — лёгкий эффект движения фона за курсором.

## Deploy
Эта папка уже используется Go-сервером как `./web`. Сохраняйте структуру `assets/` при развёртывании.
Главная страница — `index.html`.

Кнопка загрузки ведёт на:
https://installer.nebula.xyz.ci/installer/stable/NebulaInstaller.exe

Если хотите убрать внешний CDN шрифта, удалите `@import` в начале `style.css`; сайт автоматически использует системный Segoe UI.

## Account area

- `https://nebula.xyz.ci/login` — вход и регистрация.
- `https://nebula.xyz.ci/dashboard` — личный кабинет после входа.
- API авторизации и косметики использует тот же origin: `/api/auth/*`, `/api/cosmetics/*`, `/api/client/cosmetics` и `/verify`.
- Скины и плащи доступны на том же origin по `/cosmetics/skins/*` и `/cosmetics/capes/*`. Отдельный panel-поддомен не требуется.

## Trust and information pages

The Go gateway maps friendly routes to these static pages:

- `/security` → `security.html`
- `/version-history` → `version-history.html`
- `/privacy` → `privacy.html`
- `/terms` → `terms.html`
- `/eula` → `eula.html`
- `/contact` → `contact.html`
- `/faq` → `faq.html`

Shared public-page styles are in `trust.css`. The existing home and download page content is unchanged; only their navigation and footer links were extended.
