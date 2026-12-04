# Nebula Account cosmetics API

The panel uses the existing MySQL account database. On startup, the service creates the skin, cape, ownership and selected-cosmetics tables. PNG assets are stored persistently under `NEBULA_COSMETICS_DIR` (default `./data/cosmetics`). Back up this directory together with MySQL.

## Player endpoints

All player endpoints except public PNG asset URLs use the `nebula_session` HttpOnly session cookie.

- `GET /api/cosmetics/skin` — current account skin.
- `POST /api/cosmetics/skin` — multipart field `skin`, PNG 64×64, maximum 2 MiB.
- `DELETE /api/cosmetics/skin` — remove current skin.
- `GET /api/cosmetics/capes` — active cape catalog and ownership state.
- `POST /api/cosmetics/capes/select` — JSON `{ "cape_id": 123 }`; `cape_id: 0` removes the selected cape. Free capes are claimed on first selection. Paid capes require an ownership grant.
- `POST /api/auth/password` — JSON `current_password` and `new_password` (10–128 characters).

## Admin endpoints

Set `PANEL_ADMIN_KEY` to a long random secret and keep it server-side. Never put it in browser code or the launcher.

- `POST /api/admin/capes` — multipart fields `name`, `description`, `kind` (`vanilla` or `nebula`), `price` (0 for free; positive for paid), and `file` (PNG 64×32, maximum 2 MiB). Send `Authorization: Bearer <PANEL_ADMIN_KEY>`.
- `POST /api/admin/capes/grant` — JSON `{ "nick": "Player", "cape_id": 123 }` with the same admin bearer token.

This code does not include a payment provider or checkout. A paid cape remains locked until an administrator grants ownership after an external payment has been confirmed.

## Nebula Client integration

`GET /api/client/cosmetics?nick=Player` is a read-only public endpoint with per-IP rate limiting and strict Minecraft nickname validation. It returns only the requested player nickname and public skin/cape URLs, never account email or session data. Do not embed a server secret in the distributed Minecraft client. The API currently looks up by nickname; connect UUID resolution in the client integration if the client already has a stable account UUID.
