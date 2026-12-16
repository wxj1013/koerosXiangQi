package web

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestWebServerPlayAndRecordFlow(t *testing.T) {
	recPath := filepath.Join(t.TempDir(), "gui_games.jsonl")
	srv := NewServer(recPath)
	h := srv.Handler()

	// 1. Static index page
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "KoerosXiangQi") {
		t.Fatalf("expected index.html 200, got %d", rec.Code)
	}

	// 2. Initial state
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/state", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/state failed: %d", rec.Code)
	}
	var st GameStateResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	if st.SideToMove != "red" || st.Ply != 0 {
		t.Fatalf("unexpected initial state: side=%s ply=%d", st.SideToMove, st.Ply)
	}

	// 3. Make move h2e2 (炮二平五)
	body := bytes.NewBufferString(`{"iccs":"h2e2"}`)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/move", body))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/move failed: %d %s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	if st.Ply != 1 || st.SideToMove != "black" || st.History[0].Chinese != "炮二平五" {
		t.Fatalf("unexpected state after move: %+v", st.History)
	}

	// 4. Save record to JSONL and list it
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/records/save", bytes.NewBufferString(`{}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/records/save failed: %d %s", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/records", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "h2e2") {
		t.Fatalf("GET /api/records did not contain saved game: %s", rec.Body.String())
	}

	// 5. Export PGN
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/export/pgn?format=Chinese", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "炮二平五") {
		t.Fatalf("GET /api/export/pgn failed: %d %s", rec.Code, rec.Body.String())
	}
}
