package web

import (
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"koeros-xq/internal/engine"
	"koeros-xq/internal/protocol"
	"koeros-xq/internal/record"
)

//go:embed static/*
var staticFS embed.FS

type HistoryItem struct {
	Ply      int    `json:"ply"`
	From     int    `json:"from"`
	To       int    `json:"to"`
	ICCS     string `json:"iccs"`
	UCI      string `json:"uci"`
	Chinese  string `json:"chinese"`
	FENAfter string `json:"fen_after"`
	Side     string `json:"side"`
	ThinkMs  int64  `json:"think_ms,omitempty"`
}

type LegalMoveInfo struct {
	From    int    `json:"from"`
	To      int    `json:"to"`
	ICCS    string `json:"iccs"`
	UCI     string `json:"uci"`
	Chinese string `json:"chinese"`
	Capture bool   `json:"capture"`
}

type StatusInfo struct {
	Result      string `json:"result"`
	Termination string `json:"termination"`
	IsOver      bool   `json:"is_over"`
}

type GameStateResponse struct {
	Squares      []string                `json:"squares"`
	FEN          string                  `json:"fen"`
	InitialFEN   string                  `json:"initial_fen"`
	SideToMove   string                  `json:"side_to_move"`
	InCheck      bool                    `json:"in_check"`
	Status       StatusInfo              `json:"status"`
	Ply          int                     `json:"ply"`
	HalfMove     int                     `json:"half_move"`
	FullMove     int                     `json:"full_move"`
	RedPlayer    string                  `json:"red_player"`
	BlackPlayer  string                  `json:"black_player"`
	Event        string                  `json:"event"`
	LegalMoves   map[int][]LegalMoveInfo `json:"legal_moves"`
	History      []HistoryItem           `json:"history"`
	AutoSavedID  string                  `json:"auto_saved_id,omitempty"`
	RecordsPath  string                  `json:"records_path"`
}

// Server hosts the interactive Xiangqi Web GUI and REST API.
type Server struct {
	mu           sync.Mutex
	pos          *engine.Position
	history      []HistoryItem
	samples      []record.StepSample
	redPlayer    string
	blackPlayer  string
	event        string
	manualResult engine.GameResult
	manualTerm   engine.Termination
	lastMoveAt   time.Time
	autoSave     bool
	savedThisEnd bool
	store        *record.JSONLStore
	baseline     *protocol.BaselineSelector
}

// NewServer initializes a web GUI server storing game records in recordsPath.
func NewServer(recordsPath string) *Server {
	if recordsPath == "" {
		recordsPath = "records/games.jsonl"
	}
	return &Server{
		pos:         engine.NewPosition(),
		history:     make([]HistoryItem, 0, 128),
		samples:     make([]record.StepSample, 0, 128),
		redPlayer:   "红方 (Human)",
		blackPlayer: "黑方 (Human)",
		event:       "KoerosXiangQi Local Game",
		lastMoveAt:  time.Now(),
		autoSave:    true,
		store:       record.NewJSONLStore(recordsPath),
		baseline:    protocol.NewBaselineSelector("greedy", 0),
	}
}

// Handler returns the HTTP handler serving both the embedded UI and JSON API.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	sub, err := fs.Sub(staticFS, "static")
	if err != nil {
		panic(err)
	}
	mux.Handle("/", http.FileServer(http.FS(sub)))

	mux.HandleFunc("/api/state", s.handleState)
	mux.HandleFunc("/api/new", s.handleNew)
	mux.HandleFunc("/api/move", s.handleMove)
	mux.HandleFunc("/api/undo", s.handleUndo)
	mux.HandleFunc("/api/resign", s.handleResign)
	mux.HandleFunc("/api/draw", s.handleDraw)
	mux.HandleFunc("/api/truncate", s.handleTruncate)
	mux.HandleFunc("/api/baseline-move", s.handleBaselineMove)
	mux.HandleFunc("/api/records", s.handleListRecords)
	mux.HandleFunc("/api/records/save", s.handleSaveRecord)
	mux.HandleFunc("/api/records/load", s.handleLoadRecord)
	mux.HandleFunc("/api/records/download", s.handleDownloadJSONL)
	mux.HandleFunc("/api/import/pgn", s.handleImportPGN)
	mux.HandleFunc("/api/export/pgn", s.handleExportPGN)
	mux.HandleFunc("/api/settings", s.handleSettings)

	return mux
}

func (s *Server) currentStatusLocked() engine.Status {
	if s.manualResult != engine.ResultOngoing {
		return engine.Status{Result: s.manualResult, Termination: s.manualTerm}
	}
	return s.pos.GameStatus()
}

func (s *Server) buildStateLocked(autoSavedID string) GameStateResponse {
	squares := make([]string, engine.NumSquares)
	for sq := 0; sq < engine.NumSquares; sq++ {
		squares[sq] = string(s.pos.Squares[sq].FENChar())
	}

	st := s.currentStatusLocked()
	legalMap := make(map[int][]LegalMoveInfo)
	if !st.IsOver() {
		var buf [engine.MaxMoves]engine.Move
		n := s.pos.GenerateLegalMoves(&buf)
		for i := 0; i < n; i++ {
			m := buf[i]
			from, to := m.From(), m.To()
			legalMap[from] = append(legalMap[from], LegalMoveInfo{
				From:    from,
				To:      to,
				ICCS:    engine.FormatICCS(m),
				UCI:     engine.FormatUCI(m),
				Chinese: s.pos.FormatChinese(m),
				Capture: s.pos.Squares[to] != engine.Empty,
			})
		}
	}

	histCopy := make([]HistoryItem, len(s.history))
	copy(histCopy, s.history)

	return GameStateResponse{
		Squares:     squares,
		FEN:         s.pos.FEN(),
		InitialFEN:  s.pos.InitialFEN,
		SideToMove:  s.pos.SideToMove.String(),
		InCheck:     s.pos.IsInCheck(s.pos.SideToMove),
		Status: StatusInfo{
			Result:      st.Result.String(),
			Termination: string(st.Termination),
			IsOver:      st.IsOver(),
		},
		Ply:         s.pos.Ply(),
		HalfMove:    int(s.pos.HalfMove),
		FullMove:    int(s.pos.FullMove),
		RedPlayer:   s.redPlayer,
		BlackPlayer: s.blackPlayer,
		Event:       s.event,
		LegalMoves:  legalMap,
		History:     histCopy,
		AutoSavedID: autoSavedID,
		RecordsPath: s.store.Path(),
	}
}

func (s *Server) maybeAutoSaveLocked() string {
	st := s.currentStatusLocked()
	if !s.autoSave || !st.IsOver() || s.savedThisEnd || s.pos.Ply() == 0 {
		return ""
	}
	rec, err := s.buildRecordLocked()
	if err != nil {
		return ""
	}
	if err := s.store.Append(rec); err != nil {
		return ""
	}
	s.savedThisEnd = true
	return rec.GameID
}

func (s *Server) buildRecordLocked() (*record.GameRecord, error) {
	st := s.currentStatusLocked()
	return record.BuildFromPosition(s.pos, record.RecordMeta{
		Event:       s.event,
		RedPlayer:   s.redPlayer,
		BlackPlayer: s.blackPlayer,
		Result:      st.Result,
		Termination: st.Termination,
		Samples:     s.samples,
	})
}

func (s *Server) applyMoveLocked(m engine.Move) (string, error) {
	st := s.currentStatusLocked()
	if st.IsOver() {
		return "", fmt.Errorf("game is already over (%s)", st.Termination)
	}
	if !s.pos.IsLegalMove(m) {
		return "", fmt.Errorf("illegal move %s", engine.FormatICCS(m))
	}

	side := s.pos.SideToMove
	cn := s.pos.FormatChinese(m)
	iccs := engine.FormatICCS(m)
	uci := engine.FormatUCI(m)
	thinkMs := time.Since(s.lastMoveAt).Milliseconds()
	s.lastMoveAt = time.Now()

	s.pos.MakeMoveFast(m)
	ply := len(s.history)
	s.history = append(s.history, HistoryItem{
		Ply:      ply,
		From:     m.From(),
		To:       m.To(),
		ICCS:     iccs,
		UCI:      uci,
		Chinese:  cn,
		FENAfter: s.pos.FEN(),
		Side:     side.String(),
		ThinkMs:  thinkMs,
	})
	s.samples = append(s.samples, record.StepSample{
		Ply:     ply,
		Move:    iccs,
		ThinkMs: thinkMs,
	})
	autoID := s.maybeAutoSaveLocked()
	return autoID, nil
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

func (s *Server) handleState(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	writeJSON(w, http.StatusOK, s.buildStateLocked(""))
}

func (s *Server) handleNew(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "POST required")
		return
	}
	var req struct {
		FEN         string `json:"fen"`
		RedPlayer   string `json:"red_player"`
		BlackPlayer string `json:"black_player"`
		Event       string `json:"event"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)

	s.mu.Lock()
	defer s.mu.Unlock()

	if strings.TrimSpace(req.FEN) != "" {
		pos, err := engine.NewPositionFromFEN(req.FEN)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		s.pos = pos
	} else {
		s.pos = engine.NewPosition()
	}
	if strings.TrimSpace(req.RedPlayer) != "" {
		s.redPlayer = strings.TrimSpace(req.RedPlayer)
	}
	if strings.TrimSpace(req.BlackPlayer) != "" {
		s.blackPlayer = strings.TrimSpace(req.BlackPlayer)
	}
	if strings.TrimSpace(req.Event) != "" {
		s.event = strings.TrimSpace(req.Event)
	}
	s.history = s.history[:0]
	s.samples = s.samples[:0]
	s.manualResult = engine.ResultOngoing
	s.manualTerm = ""
	s.savedThisEnd = false
	s.lastMoveAt = time.Now()

	writeJSON(w, http.StatusOK, s.buildStateLocked(""))
}

func (s *Server) handleMove(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "POST required")
		return
	}
	var req struct {
		From    *int   `json:"from"`
		To      *int   `json:"to"`
		ICCS    string `json:"iccs"`
		UCI     string `json:"uci"`
		Chinese string `json:"chinese"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	var m engine.Move
	var err error
	switch {
	case req.From != nil && req.To != nil:
		m = engine.NewMove(*req.From, *req.To)
	case req.ICCS != "":
		m, err = engine.ParseICCS(req.ICCS)
	case req.UCI != "":
		m, err = engine.ParseUCI(req.UCI)
	case req.Chinese != "":
		m, err = s.pos.ParseChinese(req.Chinese)
	default:
		writeErr(w, http.StatusBadRequest, "missing move fields")
		return
	}
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}

	autoID, err := s.applyMoveLocked(m)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.buildStateLocked(autoID))
}

func (s *Server) handleUndo(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "POST required")
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.pos.UnmakeMove() {
		if len(s.history) > 0 {
			s.history = s.history[:len(s.history)-1]
		}
		if len(s.samples) > 0 {
			s.samples = s.samples[:len(s.samples)-1]
		}
		s.manualResult = engine.ResultOngoing
		s.manualTerm = ""
		s.savedThisEnd = false
		s.lastMoveAt = time.Now()
	}
	writeJSON(w, http.StatusOK, s.buildStateLocked(""))
}

func (s *Server) handleTruncate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "POST required")
		return
	}
	var req struct {
		Ply int `json:"ply"` // Keep first `ply` moves (0 = initial position)
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	if req.Ply < 0 || req.Ply > s.pos.Ply() {
		writeErr(w, http.StatusBadRequest, "ply out of range")
		return
	}
	for s.pos.Ply() > req.Ply {
		s.pos.UnmakeMove()
	}
	s.history = s.history[:req.Ply]
	if len(s.samples) > req.Ply {
		s.samples = s.samples[:req.Ply]
	}
	s.manualResult = engine.ResultOngoing
	s.manualTerm = ""
	s.savedThisEnd = false
	s.lastMoveAt = time.Now()
	writeJSON(w, http.StatusOK, s.buildStateLocked(""))
}

func (s *Server) handleResign(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "POST required")
		return
	}
	var req struct {
		Side string `json:"side"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)

	s.mu.Lock()
	defer s.mu.Unlock()

	loser := s.pos.SideToMove
	if strings.ToLower(req.Side) == "red" {
		loser = engine.Red
	} else if strings.ToLower(req.Side) == "black" {
		loser = engine.Black
	}
	if loser == engine.Red {
		s.manualResult = engine.ResultBlackWin
	} else {
		s.manualResult = engine.ResultRedWin
	}
	s.manualTerm = engine.TermResignation
	autoID := s.maybeAutoSaveLocked()
	writeJSON(w, http.StatusOK, s.buildStateLocked(autoID))
}

func (s *Server) handleDraw(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "POST required")
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.manualResult = engine.ResultDraw
	s.manualTerm = engine.TermAgreedDraw
	autoID := s.maybeAutoSaveLocked()
	writeJSON(w, http.StatusOK, s.buildStateLocked(autoID))
}

func (s *Server) handleBaselineMove(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "POST required")
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.currentStatusLocked().IsOver() {
		writeJSON(w, http.StatusOK, s.buildStateLocked(""))
		return
	}
	m := s.baseline.SelectMove(context.Background(), s.pos.Clone(), protocol.GoParams{})
	if m == engine.NoMove {
		writeJSON(w, http.StatusOK, s.buildStateLocked(""))
		return
	}
	autoID, err := s.applyMoveLocked(m)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.buildStateLocked(autoID))
}

func (s *Server) handleSettings(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "POST required")
		return
	}
	var req struct {
		AutoSave    *bool  `json:"auto_save"`
		RedPlayer   string `json:"red_player"`
		BlackPlayer string `json:"black_player"`
		Event       string `json:"event"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if req.AutoSave != nil {
		s.autoSave = *req.AutoSave
	}
	if req.RedPlayer != "" {
		s.redPlayer = req.RedPlayer
	}
	if req.BlackPlayer != "" {
		s.blackPlayer = req.BlackPlayer
	}
	if req.Event != "" {
		s.event = req.Event
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "auto_save": s.autoSave})
}

func (s *Server) handleListRecords(w http.ResponseWriter, r *http.Request) {
	recs, err := s.store.LoadAll()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	// Reverse order (newest first)
	for i, j := 0, len(recs)-1; i < j; i, j = i+1, j-1 {
		recs[i], recs[j] = recs[j], recs[i]
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"path":    s.store.Path(),
		"records": recs,
	})
}

func (s *Server) handleSaveRecord(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "POST required")
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, err := s.buildRecordLocked()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := s.store.Append(rec); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.savedThisEnd = true
	writeJSON(w, http.StatusOK, rec)
}

func (s *Server) handleLoadRecord(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "POST required")
		return
	}
	var req struct {
		GameID string `json:"game_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	recs, err := s.store.LoadAll()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	var target *record.GameRecord
	for _, rec := range recs {
		if rec.GameID == req.GameID {
			target = rec
			break
		}
	}
	if target == nil {
		writeErr(w, http.StatusNotFound, "game_id not found")
		return
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.loadGameRecordLocked(target); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.buildStateLocked(""))
}

func (s *Server) loadGameRecordLocked(rec *record.GameRecord) error {
	fen := rec.InitialFEN
	if fen == "" {
		fen = engine.StandardStartFEN
	}
	pos, err := engine.NewPositionFromFEN(fen)
	if err != nil {
		return err
	}
	hist := make([]HistoryItem, 0, len(rec.Moves))
	samples := make([]record.StepSample, 0, len(rec.Moves))
	for i, mvStr := range rec.Moves {
		m, err := engine.ParseICCS(mvStr)
		if err != nil {
			m, err = engine.ParseUCI(mvStr)
			if err != nil {
				return err
			}
		}
		side := pos.SideToMove
		cn := pos.FormatChinese(m)
		if !pos.MakeMove(m) {
			return fmt.Errorf("illegal move %s at ply %d", mvStr, i)
		}
		var thinkMs int64
		if i < len(rec.Samples) {
			thinkMs = rec.Samples[i].ThinkMs
		}
		hist = append(hist, HistoryItem{
			Ply:      i,
			From:     m.From(),
			To:       m.To(),
			ICCS:     engine.FormatICCS(m),
			UCI:      engine.FormatUCI(m),
			Chinese:  cn,
			FENAfter: pos.FEN(),
			Side:     side.String(),
			ThinkMs:  thinkMs,
		})
		samples = append(samples, record.StepSample{
			Ply:     i,
			Move:    engine.FormatICCS(m),
			ThinkMs: thinkMs,
		})
	}
	s.pos = pos
	s.history = hist
	s.samples = samples
	if rec.RedPlayer != "" {
		s.redPlayer = rec.RedPlayer
	}
	if rec.BlackPlayer != "" {
		s.blackPlayer = rec.BlackPlayer
	}
	if rec.Event != "" {
		s.event = rec.Event
	}
	s.manualResult = engine.ResultOngoing
	s.manualTerm = ""
	switch rec.Result {
	case "1-0":
		s.manualResult = engine.ResultRedWin
		s.manualTerm = engine.Termination(rec.Termination)
	case "0-1":
		s.manualResult = engine.ResultBlackWin
		s.manualTerm = engine.Termination(rec.Termination)
	case "1/2-1/2":
		s.manualResult = engine.ResultDraw
		s.manualTerm = engine.Termination(rec.Termination)
	}
	s.savedThisEnd = true
	s.lastMoveAt = time.Now()
	return nil
}

func (s *Server) handleImportPGN(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "POST required")
		return
	}
	var req struct {
		PGN string `json:"pgn"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	rec, err := record.ImportPGN(req.PGN)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.loadGameRecordLocked(rec); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.buildStateLocked(""))
}

func (s *Server) handleExportPGN(w http.ResponseWriter, r *http.Request) {
	fmtMode := r.URL.Query().Get("format")
	s.mu.Lock()
	rec, err := s.buildRecordLocked()
	s.mu.Unlock()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = w.Write([]byte(rec.ExportPGN(fmtMode)))
}

func (s *Server) handleDownloadJSONL(w http.ResponseWriter, r *http.Request) {
	data, err := os.ReadFile(s.store.Path())
	if err != nil {
		if os.IsNotExist(err) {
			data = []byte{}
		} else {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	w.Header().Set("Content-Type", "application/x-ndjson; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="koeros_xiangqi_games.jsonl"`)
	_, _ = w.Write(data)
}
