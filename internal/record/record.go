package record

import (
	"bufio"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"koeros-xq/internal/engine"
)

const CurrentSchemaVersion = 1

// StepSample holds per-ply training metadata.
// Policy and Value are optional (nil for human games; populated during RL/MCTS self-play).
type StepSample struct {
	Ply               int             `json:"ply"`
	Move              string          `json:"move"`                          // ICCS move e.g. "h2e2"
	ActionID          int             `json:"action_id"`                     // Raw 0..2085 action ID
	CanonicalActionID int             `json:"canonical_action_id"`           // 180-deg flipped for Black
	Policy            map[int]float32 `json:"policy,omitempty"`              // Sparse canonical action_id -> prob
	Value             *float32        `json:"value,omitempty"`               // Value estimate from side-to-move perspective [-1, 1]
	ThinkMs           int64           `json:"think_ms,omitempty"`            // Thinking time in ms
}

// GameRecord is a complete, training-ready Xiangqi game record.
type GameRecord struct {
	SchemaVersion int            `json:"schema_version"`
	GameID        string         `json:"game_id"`
	CreatedAt     string         `json:"created_at"`
	Event         string         `json:"event"`
	RedPlayer     string         `json:"red_player"`
	BlackPlayer   string         `json:"black_player"`
	InitialFEN    string         `json:"initial_fen"`
	FinalFEN      string         `json:"final_fen"`
	Result        string         `json:"result"`      // "1-0", "0-1", "1/2-1/2", "*"
	Termination   string         `json:"termination"` // checkmate, stalemate, perpetual_check, ...
	PlyCount      int            `json:"ply_count"`
	Moves         []string       `json:"moves"`                   // ICCS coordinates (a0-i9)
	UCIMoves      []string       `json:"uci_moves"`               // UCI coordinates (a1-i10)
	ChineseMoves  []string       `json:"chinese_moves"`           // Chinese notation (炮二平五...)
	Samples       []StepSample   `json:"samples,omitempty"`       // Optional per-ply training samples
	Metadata      map[string]any `json:"metadata,omitempty"`
}

// RecordMeta provides game-level labels when building a GameRecord.
type RecordMeta struct {
	GameID      string
	Event       string
	RedPlayer   string
	BlackPlayer string
	Result      engine.GameResult
	Termination engine.Termination
	Samples     []StepSample
	Metadata    map[string]any
}

// NewGameID generates a short random hex game identifier.
func NewGameID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return time.Now().Format("20060102-150405-") + hex.EncodeToString(b[:4])
}

// BuildFromPosition constructs a complete GameRecord by replaying Position's history
// from its InitialFEN so all notations and action IDs are verified and consistent.
func BuildFromPosition(pos *engine.Position, meta RecordMeta) (*GameRecord, error) {
	initialFEN := pos.InitialFEN
	if initialFEN == "" {
		initialFEN = engine.StandardStartFEN
	}
	replay, err := engine.NewPositionFromFEN(initialFEN)
	if err != nil {
		return nil, fmt.Errorf("invalid initial FEN: %w", err)
	}

	n := len(pos.History)
	iccs := make([]string, 0, n)
	uci := make([]string, 0, n)
	cn := make([]string, 0, n)
	samples := make([]StepSample, 0, n)

	for i, entry := range pos.History {
		m := entry.Move
		iccsStr := engine.FormatICCS(m)
		uciStr := engine.FormatUCI(m)
		cnStr := replay.FormatChinese(m)

		rawID := engine.MoveToActionID(m)
		canonMove := m
		if replay.SideToMove == engine.Black {
			canonMove = m.Flip180()
		}
		canonID := engine.MoveToActionID(canonMove)

		iccs = append(iccs, iccsStr)
		uci = append(uci, uciStr)
		cn = append(cn, cnStr)

		sample := StepSample{
			Ply:               i,
			Move:              iccsStr,
			ActionID:          rawID,
			CanonicalActionID: canonID,
		}
		if i < len(meta.Samples) {
			sample.Policy = meta.Samples[i].Policy
			sample.Value = meta.Samples[i].Value
			sample.ThinkMs = meta.Samples[i].ThinkMs
		}
		samples = append(samples, sample)

		if !replay.MakeMove(m) {
			return nil, fmt.Errorf("illegal move %s at ply %d during record build", iccsStr, i)
		}
	}

	res := meta.Result
	term := meta.Termination
	if res == engine.ResultOngoing && term == "" {
		st := pos.GameStatus()
		res = st.Result
		term = st.Termination
	}
	if term == "" {
		term = engine.TermOngoing
	}

	gameID := meta.GameID
	if gameID == "" {
		gameID = NewGameID()
	}
	event := meta.Event
	if event == "" {
		event = "KoerosXiangQi Game"
	}
	red := meta.RedPlayer
	if red == "" {
		red = "Red"
	}
	black := meta.BlackPlayer
	if black == "" {
		black = "Black"
	}

	return &GameRecord{
		SchemaVersion: CurrentSchemaVersion,
		GameID:        gameID,
		CreatedAt:     time.Now().UTC().Format(time.RFC3339),
		Event:         event,
		RedPlayer:     red,
		BlackPlayer:   black,
		InitialFEN:    initialFEN,
		FinalFEN:      pos.FEN(),
		Result:        res.String(),
		Termination:   string(term),
		PlyCount:      n,
		Moves:         iccs,
		UCIMoves:      uci,
		ChineseMoves:  cn,
		Samples:       samples,
		Metadata:      meta.Metadata,
	}, nil
}

// ReplayToPosition validates and replays a GameRecord into an engine.Position.
func (r *GameRecord) ReplayToPosition() (*engine.Position, error) {
	fen := r.InitialFEN
	if fen == "" {
		fen = engine.StandardStartFEN
	}
	pos, err := engine.NewPositionFromFEN(fen)
	if err != nil {
		return nil, err
	}
	for i, mvStr := range r.Moves {
		m, err := engine.ParseICCS(mvStr)
		if err != nil {
			m, err = engine.ParseUCI(mvStr)
			if err != nil {
				return nil, fmt.Errorf("invalid move %q at ply %d: %w", mvStr, i, err)
			}
		}
		if !pos.MakeMove(m) {
			return nil, fmt.Errorf("illegal move %q at ply %d", mvStr, i)
		}
	}
	return pos, nil
}

// JSONLStore provides thread-safe appending and reading of JSONL game record files.
type JSONLStore struct {
	mu   sync.Mutex
	path string
}

// NewJSONLStore creates a store backed by the given .jsonl file path.
func NewJSONLStore(path string) *JSONLStore {
	return &JSONLStore{path: path}
}

// Path returns the underlying file path.
func (s *JSONLStore) Path() string {
	return s.path
}

// Append writes a single GameRecord as one JSON line atomically under a mutex.
func (s *JSONLStore) Append(rec *GameRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if dir := filepath.Dir(s.path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}

	data, err := json.Marshal(rec)
	if err != nil {
		return err
	}

	f, err := os.OpenFile(s.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()

	_, err = f.Write(append(data, '\n'))
	return err
}

// LoadAll reads all GameRecords from the JSONL file. Returns an empty slice if file does not exist.
func (s *JSONLStore) LoadAll() ([]*GameRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return LoadJSONLFile(s.path)
}

// LoadJSONLFile reads all GameRecords from a .jsonl file.
func LoadJSONLFile(path string) ([]*GameRecord, error) {
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return []*GameRecord{}, nil
		}
		return nil, err
	}
	defer f.Close()

	var records []*GameRecord
	scanner := bufio.NewScanner(f)
	// Allow up to 16MB per line (for games with dense MCTS policy vectors)
	scanner.Buffer(make([]byte, 64*1024), 16*1024*1024)
	lineNum := 0
	for scanner.Scan() {
		lineNum++
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var rec GameRecord
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			return nil, fmt.Errorf("%s:%d: %w", path, lineNum, err)
		}
		records = append(records, &rec)
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return records, nil
}

// ExportPGN formats a GameRecord as standard Xiangqi PGN.
// format can be "ICCS", "UCI", or "Chinese" (defaults to "Chinese").
func (r *GameRecord) ExportPGN(format string) string {
	var sb strings.Builder
	dateStr := time.Now().Format("2006.01.02")
	if len(r.CreatedAt) >= 10 {
		dateStr = strings.ReplaceAll(r.CreatedAt[:10], "-", ".")
	}
	res := r.Result
	if res == "" {
		res = "*"
	}

	fmtMode := strings.ToUpper(strings.TrimSpace(format))
	if fmtMode == "" {
		fmtMode = "CHINESE"
	}

	sb.WriteString("[Game \"Chinese Chess\"]\n")
	sb.WriteString(fmt.Sprintf("[Event %q]\n", r.Event))
	sb.WriteString(fmt.Sprintf("[Date %q]\n", dateStr))
	sb.WriteString(fmt.Sprintf("[Red %q]\n", r.RedPlayer))
	sb.WriteString(fmt.Sprintf("[Black %q]\n", r.BlackPlayer))
	sb.WriteString(fmt.Sprintf("[Result %q]\n", res))
	if r.Termination != "" && r.Termination != string(engine.TermOngoing) {
		sb.WriteString(fmt.Sprintf("[Termination %q]\n", r.Termination))
	}
	if r.InitialFEN != "" && r.InitialFEN != engine.StandardStartFEN {
		sb.WriteString(fmt.Sprintf("[FEN %q]\n", r.InitialFEN))
	}
	switch fmtMode {
	case "ICCS":
		sb.WriteString("[Format \"ICCS\"]\n")
	case "UCI":
		sb.WriteString("[Format \"UCI\"]\n")
	default:
		sb.WriteString("[Format \"Chinese\"]\n")
	}
	sb.WriteString("\n")

	var moves []string
	switch fmtMode {
	case "ICCS":
		moves = r.Moves
	case "UCI":
		if len(r.UCIMoves) == len(r.Moves) {
			moves = r.UCIMoves
		} else {
			moves = r.Moves
		}
	default:
		if len(r.ChineseMoves) == len(r.Moves) {
			moves = r.ChineseMoves
		} else {
			moves = r.Moves
		}
	}

	for i := 0; i < len(moves); i += 2 {
		moveNum := i/2 + 1
		if i+1 < len(moves) {
			sb.WriteString(fmt.Sprintf("%d. %s %s\n", moveNum, moves[i], moves[i+1]))
		} else {
			sb.WriteString(fmt.Sprintf("%d. %s\n", moveNum, moves[i]))
		}
	}
	sb.WriteString(res)
	sb.WriteString("\n")
	return sb.String()
}

var (
	pgnTagRe      = regexp.MustCompile(`^\s*\[(\w+)\s+"([^"]*)"\]\s*$`)
	pgnCommentRe  = regexp.MustCompile(`\{[^}]*\}`)
	pgnMoveNumRe  = regexp.MustCompile(`^\d+\.+$`)
)

// ImportPGN parses a Xiangqi PGN string (supporting ICCS, UCI, and Chinese move notations)
// into a verified GameRecord.
func ImportPGN(pgnText string) (*GameRecord, error) {
	tags := make(map[string]string)
	var bodyLines []string

	scanner := bufio.NewScanner(strings.NewReader(pgnText))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		if m := pgnTagRe.FindStringSubmatch(line); m != nil {
			tags[m[1]] = m[2]
			continue
		}
		bodyLines = append(bodyLines, line)
	}

	initialFEN := engine.StandardStartFEN
	if f, ok := tags["FEN"]; ok && strings.TrimSpace(f) != "" {
		initialFEN = f
	}
	pos, err := engine.NewPositionFromFEN(initialFEN)
	if err != nil {
		return nil, fmt.Errorf("PGN FEN error: %w", err)
	}

	body := strings.Join(bodyLines, " ")
	body = pgnCommentRe.ReplaceAllString(body, " ")
	tokens := strings.Fields(body)

	formatHint := strings.ToUpper(strings.TrimSpace(tags["Format"]))

	for _, tok := range tokens {
		// Strip leading move numbers like "1.炮二平五"
		if dot := strings.IndexByte(tok, '.'); dot >= 0 {
			prefix := tok[:dot]
			isDigits := len(prefix) > 0
			for i := 0; i < len(prefix); i++ {
				if prefix[i] < '0' || prefix[i] > '9' {
					isDigits = false
					break
				}
			}
			if isDigits {
				tok = strings.TrimLeft(tok[dot+1:], ".")
			}
		}
		if tok == "" || pgnMoveNumRe.MatchString(tok) {
			continue
		}
		if tok == "1-0" || tok == "0-1" || tok == "1/2-1/2" || tok == "*" {
			if _, ok := tags["Result"]; !ok {
				tags["Result"] = tok
			}
			break
		}

		// Try parsing according to format hint, then fallback across ICCS / UCI / Chinese
		var mv engine.Move
		var parseErr error
		tryOrder := []string{"CHINESE", "ICCS", "UCI"}
		switch formatHint {
		case "ICCS":
			tryOrder = []string{"ICCS", "UCI", "CHINESE"}
		case "UCI":
			tryOrder = []string{"UCI", "ICCS", "CHINESE"}
		}

		parsed := false
		for _, mode := range tryOrder {
			switch mode {
			case "ICCS":
				mv, parseErr = engine.ParseICCS(tok)
			case "UCI":
				mv, parseErr = engine.ParseUCI(tok)
			case "CHINESE":
				mv, parseErr = pos.ParseChinese(tok)
			}
			if parseErr == nil && pos.IsLegalMove(mv) {
				parsed = true
				break
			}
		}
		if !parsed {
			return nil, fmt.Errorf("failed to parse or validate PGN move token %q at ply %d", tok, pos.Ply())
		}
		pos.MakeMoveFast(mv)
	}

	res := engine.ResultOngoing
	switch tags["Result"] {
	case "1-0":
		res = engine.ResultRedWin
	case "0-1":
		res = engine.ResultBlackWin
	case "1/2-1/2":
		res = engine.ResultDraw
	}
	term := engine.Termination(tags["Termination"])
	if res == engine.ResultOngoing && term == "" {
		st := pos.GameStatus()
		res = st.Result
		term = st.Termination
	}

	meta := RecordMeta{
		Event:       tags["Event"],
		RedPlayer:   tags["Red"],
		BlackPlayer: tags["Black"],
		Result:      res,
		Termination: term,
	}
	return BuildFromPosition(pos, meta)
}
