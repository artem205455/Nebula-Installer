package main

import (
	"bytes"
	"crypto/subtle"
	"errors"
	"fmt"
	"image/png"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type capeItem struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	ImageURL    string `json:"image_url"`
	Kind        string `json:"kind"`
	Price       int    `json:"price"`
	Owned       bool   `json:"owned"`
	Selected    bool   `json:"selected"`
}

func (a *authService) migrateCosmetics() error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS nebula_skins (user_id VARCHAR(64) NOT NULL PRIMARY KEY, file_name VARCHAR(96) NOT NULL, updated_at DATETIME(6) NOT NULL, CONSTRAINT fk_nebula_skin_user FOREIGN KEY (user_id) REFERENCES nebula_users(id) ON DELETE CASCADE) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
		`CREATE TABLE IF NOT EXISTS nebula_capes (id BIGINT NOT NULL AUTO_INCREMENT PRIMARY KEY, name VARCHAR(64) NOT NULL, description VARCHAR(255) NOT NULL DEFAULT '', file_name VARCHAR(96) NOT NULL, kind ENUM('vanilla','nebula') NOT NULL DEFAULT 'nebula', price INT NOT NULL DEFAULT 0, active BOOLEAN NOT NULL DEFAULT TRUE, created_at DATETIME(6) NOT NULL, KEY ix_nebula_capes_active (active)) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
		`CREATE TABLE IF NOT EXISTS nebula_cape_ownership (user_id VARCHAR(64) NOT NULL, cape_id BIGINT NOT NULL, granted_at DATETIME(6) NOT NULL, PRIMARY KEY(user_id,cape_id), CONSTRAINT fk_nebula_cape_owner FOREIGN KEY (user_id) REFERENCES nebula_users(id) ON DELETE CASCADE, CONSTRAINT fk_nebula_cape_item FOREIGN KEY (cape_id) REFERENCES nebula_capes(id) ON DELETE CASCADE) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
		`CREATE TABLE IF NOT EXISTS nebula_user_cosmetics (user_id VARCHAR(64) NOT NULL PRIMARY KEY, selected_cape_id BIGINT NULL, updated_at DATETIME(6) NOT NULL, CONSTRAINT fk_nebula_cosmetics_user FOREIGN KEY (user_id) REFERENCES nebula_users(id) ON DELETE CASCADE, CONSTRAINT fk_nebula_cosmetics_cape FOREIGN KEY (selected_cape_id) REFERENCES nebula_capes(id) ON DELETE SET NULL) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
	}
	for _, q := range stmts {
		if _, err := a.db.Exec(q); err != nil {
			return fmt.Errorf("cosmetics migration: %w", err)
		}
	}
	if err := ensureDefaultCapeAssets(); err != nil {
		return err
	}
	seeds := []struct {
		name, description, file, kind string
		price                         int
	}{
		{"Classic Blue", "Сдержанный плащ в классическом стиле Minecraft.", "cape-classic-blue.png", "vanilla", 0},
		{"Nebula Aurora", "Эксклюзивный плащ Nebula с северным сиянием.", "cape-nebula-aurora.png", "nebula", 0},
		{"Nebula Eclipse", "Премиальный плащ Nebula с эмблемой затмения.", "cape-nebula-eclipse.png", "nebula", 500},
	}
	for _, c := range seeds {
		_, err := a.db.Exec(`INSERT INTO nebula_capes(name,description,file_name,kind,price,active,created_at) SELECT ?,?,?,?,?,TRUE,UTC_TIMESTAMP(6) WHERE NOT EXISTS (SELECT 1 FROM nebula_capes WHERE name=?)`, c.name, c.description, c.file, c.kind, c.price, c.name)
		if err != nil {
			return fmt.Errorf("seed default cape %q: %w", c.name, err)
		}
	}
	return nil
}
func ensureDefaultCapeAssets() error {
	if err := os.MkdirAll(cosmeticsDir(), 0750); err != nil {
		return err
	}
	for _, name := range []string{"cape-classic-blue.png", "cape-nebula-aurora.png", "cape-nebula-eclipse.png"} {
		dst := filepath.Join(cosmeticsDir(), name)
		if _, err := os.Stat(dst); err == nil {
			continue
		}
		b, err := os.ReadFile(filepath.Join("web", "assets", "capes", name))
		if err != nil {
			return fmt.Errorf("read default cape asset %s: %w", name, err)
		}
		if err = os.WriteFile(dst, b, 0640); err != nil {
			return fmt.Errorf("install default cape asset %s: %w", name, err)
		}
	}
	return nil
}

func cosmeticsDir() string {
	d := strings.TrimSpace(os.Getenv("NEBULA_COSMETICS_DIR"))
	if d == "" {
		d = "./data/cosmetics"
	}
	return d
}
func savePNG(r *http.Request, field, prefix string, max int64, w, h int) (string, error) {
	if err := os.MkdirAll(cosmeticsDir(), 0750); err != nil {
		return "", err
	}
	f, _, err := r.FormFile(field)
	if err != nil {
		return "", err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, max+1))
	if err != nil {
		return "", err
	}
	if int64(len(b)) > max {
		return "", errors.New("Файл слишком большой")
	}
	img, err := png.Decode(bytes.NewReader(b))
	if err != nil {
		return "", errors.New("Файл не является корректным PNG")
	}
	if img.Bounds().Dx() != w || img.Bounds().Dy() != h {
		return "", fmt.Errorf("Размер изображения должен быть %dx%d", w, h)
	}
	name := fmt.Sprintf("%s-%d-%d.png", prefix, time.Now().UnixNano(), os.Getpid())
	if err = os.WriteFile(filepath.Join(cosmeticsDir(), name), b, 0640); err != nil {
		return "", err
	}
	return name, nil
}
func (a *authService) skinAPI(w http.ResponseWriter, r *http.Request) {
	u, ok := a.current(r)
	if !ok {
		jsonReply(w, 401, map[string]string{"error": "unauthorized"})
		return
	}
	switch r.Method {
	case http.MethodGet:
		var name string
		err := a.db.QueryRow(`SELECT file_name FROM nebula_skins WHERE user_id=?`, u.ID).Scan(&name)
		if err != nil {
			jsonReply(w, 200, map[string]any{"skin_url": "", "updated_at": nil})
			return
		}
		jsonReply(w, 200, map[string]string{"skin_url": "/cosmetics/skins/" + name})
	case http.MethodPost:
		if !a.requireSameOriginForm(w, r) {
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 3<<20)
		if err := r.ParseMultipartForm(3 << 20); err != nil {
			jsonReply(w, 400, map[string]string{"error": "Не удалось прочитать PNG"})
			return
		}
		name, err := savePNG(r, "skin", "skin-"+u.ID, 2<<20, 64, 64)
		if err != nil {
			jsonReply(w, 400, map[string]string{"error": err.Error()})
			return
		}
		var previous string
		_ = a.db.QueryRow(`SELECT file_name FROM nebula_skins WHERE user_id=?`, u.ID).Scan(&previous)
		_, err = a.db.Exec(`INSERT INTO nebula_skins(user_id,file_name,updated_at) VALUES(?,?,UTC_TIMESTAMP(6)) ON DUPLICATE KEY UPDATE file_name=VALUES(file_name),updated_at=VALUES(updated_at)`, u.ID, name)
		if err != nil {
			_ = os.Remove(filepath.Join(cosmeticsDir(), name))
			jsonReply(w, 500, map[string]string{"error": "Не удалось сохранить скин"})
			return
		}
		if previous != "" && previous != name {
			_ = os.Remove(filepath.Join(cosmeticsDir(), filepath.Base(previous)))
		}
		jsonReply(w, 200, map[string]string{"skin_url": "/cosmetics/skins/" + name, "message": "Скин сохранён"})
	case http.MethodDelete:
		if !a.requireSameOriginJSON(w, r) {
			return
		}
		var name string
		_ = a.db.QueryRow(`SELECT file_name FROM nebula_skins WHERE user_id=?`, u.ID).Scan(&name)
		_, err := a.db.Exec(`DELETE FROM nebula_skins WHERE user_id=?`, u.ID)
		if err != nil {
			jsonReply(w, 500, map[string]string{"error": "Не удалось удалить скин"})
			return
		}
		if name != "" {
			_ = os.Remove(filepath.Join(cosmeticsDir(), name))
		}
		jsonReply(w, 200, map[string]string{"message": "Скин удалён"})
	default:
		w.WriteHeader(405)
	}
}
func (a *authService) capesAPI(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(405)
		return
	}
	u, ok := a.current(r)
	if !ok {
		jsonReply(w, 401, map[string]string{"error": "unauthorized"})
		return
	}
	rows, err := a.db.Query(`SELECT c.id,c.name,c.description,c.file_name,c.kind,c.price,EXISTS(SELECT 1 FROM nebula_cape_ownership o WHERE o.user_id=? AND o.cape_id=c.id),COALESCE(x.selected_cape_id= c.id,FALSE) FROM nebula_capes c LEFT JOIN nebula_user_cosmetics x ON x.user_id=? WHERE c.active=TRUE ORDER BY c.price,c.id`, u.ID, u.ID)
	if err != nil {
		jsonReply(w, 500, map[string]string{"error": "Не удалось загрузить плащи"})
		return
	}
	defer rows.Close()
	items := []capeItem{}
	for rows.Next() {
		var c capeItem
		var file string
		if err = rows.Scan(&c.ID, &c.Name, &c.Description, &file, &c.Kind, &c.Price, &c.Owned, &c.Selected); err != nil {
			jsonReply(w, 500, map[string]string{"error": "Ошибка каталога"})
			return
		}
		c.ImageURL = "/cosmetics/capes/" + file
		items = append(items, c)
	}
	jsonReply(w, 200, map[string]any{"capes": items})
}
func (a *authService) selectCapeAPI(w http.ResponseWriter, r *http.Request) {
	u, ok := a.current(r)
	if !ok {
		jsonReply(w, 401, map[string]string{"error": "unauthorized"})
		return
	}
	if !a.requireSameOriginJSON(w, r) {
		return
	}
	var in struct {
		CapeID int64 `json:"cape_id"`
	}
	if err := decodeJSON(w, r, &in); err != nil {
		jsonReply(w, 400, map[string]string{"error": "invalid_request"})
		return
	}
	if in.CapeID == 0 {
		_, err := a.db.Exec(`INSERT INTO nebula_user_cosmetics(user_id,selected_cape_id,updated_at) VALUES(?,NULL,UTC_TIMESTAMP(6)) ON DUPLICATE KEY UPDATE selected_cape_id=NULL,updated_at=VALUES(updated_at)`, u.ID)
		if err != nil {
			jsonReply(w, 500, map[string]string{"error": "Не удалось снять плащ"})
			return
		}
		jsonReply(w, 200, map[string]string{"message": "Плащ снят"})
		return
	}
	var count, price int
	err := a.db.QueryRow(`SELECT c.price,EXISTS(SELECT 1 FROM nebula_cape_ownership o WHERE o.user_id=? AND o.cape_id=c.id) FROM nebula_capes c WHERE c.id=? AND c.active=TRUE`, u.ID, in.CapeID).Scan(&price, &count)
	if err != nil {
		jsonReply(w, 404, map[string]string{"error": "Плащ не найден"})
		return
	}
	if count == 0 && price == 0 {
		if _, err = a.db.Exec(`INSERT IGNORE INTO nebula_cape_ownership(user_id,cape_id,granted_at) VALUES(?,?,UTC_TIMESTAMP(6))`, u.ID, in.CapeID); err != nil {
			jsonReply(w, 500, map[string]string{"error": "Не удалось получить плащ"})
			return
		}
		count = 1
	}
	if count == 0 {
		jsonReply(w, 403, map[string]string{"error": "Этот плащ ещё не доступен аккаунту"})
		return
	}
	_, err = a.db.Exec(`INSERT INTO nebula_user_cosmetics(user_id,selected_cape_id,updated_at) VALUES(?,?,UTC_TIMESTAMP(6)) ON DUPLICATE KEY UPDATE selected_cape_id=VALUES(selected_cape_id),updated_at=VALUES(updated_at)`, u.ID, in.CapeID)
	if err != nil {
		jsonReply(w, 500, map[string]string{"error": "Не удалось выбрать плащ"})
		return
	}
	jsonReply(w, 200, map[string]string{"message": "Плащ выбран"})
}
func (a *authService) adminCapeAPI(w http.ResponseWriter, r *http.Request) {
	key := strings.TrimSpace(os.Getenv("PANEL_ADMIN_KEY"))
	got := strings.TrimSpace(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
	if key == "" || len(got) != len(key) || subtle.ConstantTimeCompare([]byte(got), []byte(key)) != 1 {
		jsonReply(w, 403, map[string]string{"error": "forbidden"})
		return
	}
	if r.Method != http.MethodPost {
		w.WriteHeader(405)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 3<<20)
	if err := r.ParseMultipartForm(3 << 20); err != nil {
		jsonReply(w, 400, map[string]string{"error": "invalid_request"})
		return
	}
	name := strings.TrimSpace(r.FormValue("name"))
	desc := strings.TrimSpace(r.FormValue("description"))
	kind := r.FormValue("kind")
	price := 0
	if _, err := fmt.Sscanf(r.FormValue("price"), "%d", &price); err != nil || price < 0 {
		jsonReply(w, 400, map[string]string{"error": "Некорректная цена"})
		return
	}
	if len(name) < 2 || len(name) > 64 || (kind != "vanilla" && kind != "nebula") {
		jsonReply(w, 400, map[string]string{"error": "Проверь название и тип плаща"})
		return
	}
	file, err := savePNG(r, "file", "cape", 2<<20, 64, 32)
	if err != nil {
		jsonReply(w, 400, map[string]string{"error": err.Error()})
		return
	}
	res, err := a.db.Exec(`INSERT INTO nebula_capes(name,description,file_name,kind,price,active,created_at) VALUES(?,?,?,?,?,TRUE,UTC_TIMESTAMP(6))`, name, desc, file, kind, price)
	if err != nil {
		_ = os.Remove(filepath.Join(cosmeticsDir(), file))
		jsonReply(w, 500, map[string]string{"error": "Не удалось опубликовать плащ"})
		return
	}
	id, _ := res.LastInsertId()
	jsonReply(w, 201, map[string]any{"id": id, "message": "Плащ опубликован"})
}
func (a *authService) grantCapeAPI(w http.ResponseWriter, r *http.Request) {
	key := strings.TrimSpace(os.Getenv("PANEL_ADMIN_KEY"))
	got := strings.TrimSpace(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
	if key == "" || len(got) != len(key) || subtle.ConstantTimeCompare([]byte(got), []byte(key)) != 1 {
		jsonReply(w, 403, map[string]string{"error": "forbidden"})
		return
	}
	var in struct {
		Nick   string `json:"nick"`
		CapeID int64  `json:"cape_id"`
	}
	if err := decodeJSON(w, r, &in); err != nil {
		jsonReply(w, 400, map[string]string{"error": "invalid_request"})
		return
	}
	res, err := a.db.Exec(`INSERT IGNORE INTO nebula_cape_ownership(user_id,cape_id,granted_at) SELECT id,?,UTC_TIMESTAMP(6) FROM nebula_users WHERE nick=?`, in.CapeID, in.Nick)
	if err != nil {
		jsonReply(w, 500, map[string]string{"error": "Не удалось выдать плащ"})
		return
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		jsonReply(w, 404, map[string]string{"error": "Аккаунт или плащ не найден"})
		return
	}
	jsonReply(w, 200, map[string]string{"message": "Плащ выдан"})
}
func (a *authService) clientCosmeticsAPI(w http.ResponseWriter, r *http.Request) {
	if !a.allowRequest(w, r, "client-cosmetics", 90, time.Minute) {
		return
	}
	nick := strings.TrimSpace(r.URL.Query().Get("nick"))
	if nick == "" || len(nick) > 16 {
		jsonReply(w, 400, map[string]string{"error": "nick_required"})
		return
	}
	for _, ch := range nick {
		if !((ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || ch == '_') {
			jsonReply(w, 400, map[string]string{"error": "invalid_nick"})
			return
		}
	}
	var out struct {
		Nick     string `json:"nick"`
		SkinURL  string `json:"skin_url"`
		CapeURL  string `json:"cape_url"`
		CapeKind string `json:"cape_kind"`
	}
	out.Nick = nick
	var skin string
	_ = a.db.QueryRow(`SELECT s.file_name FROM nebula_skins s JOIN nebula_users u ON u.id=s.user_id WHERE u.nick=?`, nick).Scan(&skin)
	if skin != "" {
		out.SkinURL = strings.TrimRight(a.publicURL, "/") + "/cosmetics/skins/" + url.PathEscape(skin)
	}
	_ = a.db.QueryRow(`SELECT c.file_name,c.kind FROM nebula_user_cosmetics x JOIN nebula_users u ON u.id=x.user_id JOIN nebula_capes c ON c.id=x.selected_cape_id WHERE u.nick=? AND c.active=TRUE`, nick).Scan(&skin, &out.CapeKind)
	if skin != "" {
		out.CapeURL = strings.TrimRight(a.publicURL, "/") + "/cosmetics/capes/" + url.PathEscape(skin)
	}
	jsonReply(w, 200, out)
}

func (a *authService) serveCosmetic(w http.ResponseWriter, r *http.Request) {
	name := filepath.Base(r.URL.Path)
	if name == "." || name == "/" || !strings.HasSuffix(name, ".png") {
		http.NotFound(w, r)
		return
	}
	folder := "skins"
	if strings.HasPrefix(r.URL.Path, "/cosmetics/capes/") {
		folder = "capes"
	}
	path := filepath.Join(cosmeticsDir(), name)
	if folder == "capes" && !strings.HasPrefix(name, "cape-") {
		http.NotFound(w, r)
		return
	}
	if folder == "skins" && !strings.HasPrefix(name, "skin-") {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "public, max-age=300")
	http.ServeFile(w, r, path)
}

func (a *authService) changePasswordAPI(w http.ResponseWriter, r *http.Request) {
	u, ok := a.current(r)
	if !ok {
		jsonReply(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}
	if !a.requireSameOriginJSON(w, r) {
		return
	}
	var in struct {
		Current string `json:"current_password"`
		Next    string `json:"new_password"`
	}
	if err := decodeJSON(w, r, &in); err != nil {
		jsonReply(w, 400, map[string]string{"error": "Некорректный запрос"})
		return
	}
	if len(in.Next) < 10 || len(in.Next) > 128 {
		jsonReply(w, 400, map[string]string{"error": "Новый пароль должен содержать от 10 до 128 символов"})
		return
	}
	if !passwordOK(in.Current, u.PasswordHash) {
		jsonReply(w, 403, map[string]string{"error": "Текущий пароль указан неверно"})
		return
	}
	hashed, err := passwordHash(in.Next)
	if err != nil {
		jsonReply(w, 500, map[string]string{"error": "Не удалось обновить пароль"})
		return
	}
	if _, err = a.db.Exec(`UPDATE nebula_users SET password_hash=? WHERE id=?`, hashed, u.ID); err != nil {
		jsonReply(w, 500, map[string]string{"error": "Не удалось обновить пароль"})
		return
	}
	jsonReply(w, 200, map[string]string{"message": "Пароль обновлён"})
}
