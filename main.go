package main

import (
	"database/sql"
	"encoding/json"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	_ "github.com/mattn/go-sqlite3"
)

type Share struct {
	ID        int64    `json:"id"`
	Topic     string   `json:"topic"`
	Presenter string   `json:"presenter"`
	Date      string   `json:"date"`
	Summary   string   `json:"summary"`
	Resource  string   `json:"resource"`
	Tags      []string `json:"tags"`
	CreatedAt string   `json:"createdAt"`
}

type TopPresenter struct {
	Presenter string `json:"presenter"`
	Count     int    `json:"count"`
}

var db *sql.DB

func initDB(path string) {
	var err error
	db, err = sql.Open("sqlite3", path+"?_journal_mode=WAL&_busy_timeout=5000&_foreign_keys=on")
	if err != nil {
		log.Fatalf("open db: %v", err)
	}

	migrationStmts := []string{
		`DROP TABLE IF EXISTS share_tags`,
		`DROP TABLE IF EXISTS tags`,
	}
	for _, s := range migrationStmts {
		if _, err := db.Exec(s); err != nil {
			log.Fatalf("migration exec %s: %v", s, err)
		}
	}

	stmts := []string{
		`CREATE TABLE IF NOT EXISTS shares (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			topic TEXT NOT NULL,
			presenter TEXT NOT NULL,
			date TEXT NOT NULL,
			summary TEXT NOT NULL,
			resource TEXT,
			created_at DATETIME DEFAULT CURRENT_TIMESTAMP
		)`,
		`CREATE TABLE IF NOT EXISTS share_tags (
			share_id INTEGER NOT NULL,
			tag TEXT NOT NULL,
			PRIMARY KEY (share_id, tag),
			FOREIGN KEY (share_id) REFERENCES shares(id) ON DELETE CASCADE
		)`,
		`CREATE INDEX IF NOT EXISTS idx_shares_date ON shares(date DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_shares_topic ON shares(topic)`,
		`CREATE INDEX IF NOT EXISTS idx_shares_presenter ON shares(presenter)`,
		`CREATE INDEX IF NOT EXISTS idx_share_tags_tag ON share_tags(tag)`,
	}
	for _, s := range stmts {
		if _, err := db.Exec(s); err != nil {
			log.Fatalf("exec %s: %v", s, err)
		}
	}
}

func tagsForShare(shareID int64) ([]string, error) {
	rows, err := db.Query(`SELECT tag FROM share_tags WHERE share_id = ? ORDER BY tag`, shareID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	tags := []string{}
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			return nil, err
		}
		tags = append(tags, n)
	}
	return tags, rows.Err()
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
}

func createShare(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var s Share
	if err := json.NewDecoder(r.Body).Decode(&s); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	s.Topic = strings.TrimSpace(s.Topic)
	s.Presenter = strings.TrimSpace(s.Presenter)
	s.Summary = strings.TrimSpace(s.Summary)
	s.Resource = strings.TrimSpace(s.Resource)
	if s.Topic == "" || s.Presenter == "" || s.Date == "" || s.Summary == "" {
		writeError(w, http.StatusBadRequest, "topic, presenter, date, summary required")
		return
	}
	if _, err := time.Parse("2006-01-02", s.Date); err != nil {
		writeError(w, http.StatusBadRequest, "date must be YYYY-MM-DD")
		return
	}

	tx, err := db.Begin()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	defer tx.Rollback()

	res, err := tx.Exec(`INSERT INTO shares(topic, presenter, date, summary, resource) VALUES(?,?,?,?,?)`,
		s.Topic, s.Presenter, s.Date, s.Summary, s.Resource)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	id, _ := res.LastInsertId()

	seen := map[string]bool{}
	for _, t := range s.Tags {
		name := strings.TrimSpace(t)
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		if _, err := tx.Exec(`INSERT OR IGNORE INTO share_tags(share_id, tag) VALUES(?,?)`, id, name); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}

	if err := tx.Commit(); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	tags, _ := tagsForShare(id)
	var createdAt string
	_ = db.QueryRow(`SELECT created_at FROM shares WHERE id = ?`, id).Scan(&createdAt)
	writeJSON(w, Share{ID: id, Topic: s.Topic, Presenter: s.Presenter, Date: s.Date,
		Summary: s.Summary, Resource: s.Resource, Tags: tags, CreatedAt: createdAt})
}

func updateShare(w http.ResponseWriter, r *http.Request, id int64) {
	if r.Method != http.MethodPut {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var s Share
	if err := json.NewDecoder(r.Body).Decode(&s); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	s.Topic = strings.TrimSpace(s.Topic)
	s.Presenter = strings.TrimSpace(s.Presenter)
	s.Summary = strings.TrimSpace(s.Summary)
	s.Resource = strings.TrimSpace(s.Resource)
	if s.Topic == "" || s.Presenter == "" || s.Date == "" || s.Summary == "" {
		writeError(w, http.StatusBadRequest, "topic, presenter, date, summary required")
		return
	}
	if _, err := time.Parse("2006-01-02", s.Date); err != nil {
		writeError(w, http.StatusBadRequest, "date must be YYYY-MM-DD")
		return
	}

	tx, err := db.Begin()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	defer tx.Rollback()

	res, err := tx.Exec(`UPDATE shares SET topic=?, presenter=?, date=?, summary=?, resource=? WHERE id=?`,
		s.Topic, s.Presenter, s.Date, s.Summary, s.Resource, id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		writeError(w, http.StatusNotFound, "share not found")
		return
	}
	if _, err := tx.Exec(`DELETE FROM share_tags WHERE share_id=?`, id); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	seen := map[string]bool{}
	for _, t := range s.Tags {
		name := strings.TrimSpace(t)
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		if _, err := tx.Exec(`INSERT OR IGNORE INTO share_tags(share_id, tag) VALUES(?,?)`, id, name); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	if err := tx.Commit(); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	tags, _ := tagsForShare(id)
	var createdAt string
	_ = db.QueryRow(`SELECT created_at FROM shares WHERE id = ?`, id).Scan(&createdAt)
	writeJSON(w, Share{ID: id, Topic: s.Topic, Presenter: s.Presenter, Date: s.Date,
		Summary: s.Summary, Resource: s.Resource, Tags: tags, CreatedAt: createdAt})
}

func deleteShare(w http.ResponseWriter, r *http.Request, id int64) {
	if r.Method != http.MethodDelete {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	tx, err := db.Begin()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	defer tx.Rollback()

	if _, err := tx.Exec(`DELETE FROM share_tags WHERE share_id=?`, id); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	res, err := tx.Exec(`DELETE FROM shares WHERE id=?`, id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		writeError(w, http.StatusNotFound, "share not found")
		return
	}
	if err := tx.Commit(); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, map[string]string{"status": "ok"})
}

func listShares(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	search := strings.TrimSpace(q.Get("q"))
	tagFilter := strings.TrimSpace(q.Get("tag"))
	presenter := strings.TrimSpace(q.Get("presenter"))

	where := []string{}
	args := []any{}
	if search != "" {
		where = append(where, `(s.topic LIKE ? OR s.summary LIKE ?)`)
		pat := "%" + search + "%"
		args = append(args, pat, pat)
	}
	if tagFilter != "" {
		where = append(where, `s.id IN (SELECT share_id FROM share_tags WHERE tag = ?)`)
		args = append(args, tagFilter)
	}
	if presenter != "" {
		where = append(where, `s.presenter = ?`)
		args = append(args, presenter)
	}

	sqlQ := `SELECT s.id, s.topic, s.presenter, s.date, s.summary, COALESCE(s.resource,''), s.created_at FROM shares s`
	if len(where) > 0 {
		sqlQ += ` WHERE ` + strings.Join(where, " AND ")
	}
	sqlQ += ` ORDER BY s.date DESC, s.id DESC`

	rows, err := db.Query(sqlQ, args...)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	defer rows.Close()

	shares := []Share{}
	for rows.Next() {
		var s Share
		var res sql.NullString
		if err := rows.Scan(&s.ID, &s.Topic, &s.Presenter, &s.Date, &s.Summary, &res, &s.CreatedAt); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		s.Resource = res.String
		tags, err := tagsForShare(s.ID)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		s.Tags = tags
		shares = append(shares, s)
	}
	if err := rows.Err(); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, shares)
}

func getShare(w http.ResponseWriter, id int64) {
	var s Share
	var res sql.NullString
	err := db.QueryRow(`SELECT id, topic, presenter, date, summary, COALESCE(resource,''), created_at FROM shares WHERE id=?`, id).
		Scan(&s.ID, &s.Topic, &s.Presenter, &s.Date, &s.Summary, &res, &s.CreatedAt)
	if err == sql.ErrNoRows {
		writeError(w, http.StatusNotFound, "share not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.Resource = res.String
	tags, _ := tagsForShare(id)
	s.Tags = tags
	writeJSON(w, s)
}

func allTags(w http.ResponseWriter, _ *http.Request) {
	rows, err := db.Query(`SELECT tag, COUNT(share_id) AS cnt FROM share_tags GROUP BY tag ORDER BY tag`)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	defer rows.Close()
	out := []struct {
		Name  string `json:"name"`
		Count int    `json:"count"`
	}{}
	for rows.Next() {
		var n string
		var c int
		if err := rows.Scan(&n, &c); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		out = append(out, struct {
			Name  string `json:"name"`
			Count int    `json:"count"`
		}{n, c})
	}
	writeJSON(w, out)
}

func allPresenters(w http.ResponseWriter, _ *http.Request) {
	rows, err := db.Query(`SELECT DISTINCT presenter FROM shares ORDER BY presenter`)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	defer rows.Close()
	names := []string{}
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		names = append(names, n)
	}
	writeJSON(w, names)
}

func stats(w http.ResponseWriter, _ *http.Request) {
	rows, err := db.Query(`SELECT presenter, COUNT(*) AS cnt FROM shares GROUP BY presenter ORDER BY cnt DESC, presenter ASC LIMIT 3`)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	defer rows.Close()
	top := []TopPresenter{}
	for rows.Next() {
		var t TopPresenter
		if err := rows.Scan(&t.Presenter, &t.Count); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		top = append(top, t)
	}

	var totalShares int
	var totalTags int
	_ = db.QueryRow(`SELECT COUNT(*) FROM shares`).Scan(&totalShares)
	_ = db.QueryRow(`SELECT COUNT(DISTINCT tag) FROM share_tags`).Scan(&totalTags)

	writeJSON(w, map[string]any{
		"topPresenters": top,
		"totalShares":   totalShares,
		"totalTags":     totalTags,
	})
}

func handleShares(w http.ResponseWriter, r *http.Request) {
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if len(parts) == 1 && parts[0] == "api" {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	if len(parts) == 2 && parts[1] == "shares" {
		switch r.Method {
		case http.MethodGet:
			listShares(w, r)
		case http.MethodPost:
			createShare(w, r)
		default:
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		}
		return
	}
	if len(parts) == 3 && parts[1] == "shares" {
		id, err := strconv.ParseInt(parts[2], 10, 64)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid id")
			return
		}
		switch r.Method {
		case http.MethodGet:
			getShare(w, id)
		case http.MethodPut:
			updateShare(w, r, id)
		case http.MethodDelete:
			deleteShare(w, r, id)
		default:
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		}
		return
	}
	writeError(w, http.StatusNotFound, "not found")
}

func main() {
	dataDir := "."
	if len(os.Args) > 1 {
		dataDir = os.Args[1]
	}
	dbPath := dataDir + "/team_knowledge.db"
	initDB(dbPath)
	defer db.Close()

	mux := http.NewServeMux()
	mux.HandleFunc("/api/", handleShares)
	mux.HandleFunc("/api/tags", allTags)
	mux.HandleFunc("/api/presenters", allPresenters)
	mux.HandleFunc("/api/stats", stats)

	fs := http.FileServer(http.Dir(dataDir + "/static"))
	mux.Handle("/", noCache(fs))

	addr := ":8080"
	log.Printf("Team Knowledge sharing tool running on http://localhost%s", addr)
	if err := http.ListenAndServe(addr, mux); err != nil {
		log.Fatalf("server: %v", err)
	}
}

func noCache(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		h.ServeHTTP(w, r)
	})
}
