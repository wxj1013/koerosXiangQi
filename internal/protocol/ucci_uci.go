package protocol

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"math/rand"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"koeros-xq/internal/engine"
)

// Proto identifies the chess engine communication protocol.
type Proto string

const (
	ProtoAuto Proto = "auto"
	ProtoUCCI Proto = "ucci" // Universal Chinese Chess Interface (a0-i9, ElephantEye)
	ProtoUCI  Proto = "uci"  // UCI for Xiangqi (a1-i10, Pikafish / Fairy-Stockfish / Cutechess)
)

// GoParams holds search parameters parsed from a `go ...` command.
type GoParams struct {
	MoveTimeMs int
	Depth      int
	Nodes      int64
	WTimeMs    int
	BTimeMs    int
	WIncMs     int
	BIncMs     int
}

// MoveSelector chooses a move for a given Position.
// Users can swap this interface with their own trained AI later.
type MoveSelector interface {
	Name() string
	Author() string
	SelectMove(ctx context.Context, pos *engine.Position, params GoParams) engine.Move
}

// BaselineSelector is a fast, lightweight built-in move selector (no heavy AI)
// useful for protocol verification, GUI testing, and Elo baseline anchoring.
type BaselineSelector struct {
	Mode string // "random" or "greedy"
	rng  *rand.Rand
	mu   sync.Mutex
}

// NewBaselineSelector creates a lightweight baseline player ("random" or "greedy").
func NewBaselineSelector(mode string, seed int64) *BaselineSelector {
	if mode == "" {
		mode = "greedy"
	}
	if seed == 0 {
		seed = time.Now().UnixNano()
	}
	return &BaselineSelector{
		Mode: mode,
		rng:  rand.New(rand.NewSource(seed)),
	}
}

func (b *BaselineSelector) Name() string {
	return "KoerosXQ-Baseline-" + b.Mode
}

func (b *BaselineSelector) Author() string {
	return "KoerosXiangQi"
}

var pieceValue = [8]int{
	0,    // NoPieceType
	1000, // King
	20,   // Advisor
	20,   // Elephant
	45,   // Horse
	90,   // Rook
	48,   // Cannon
	10,   // Pawn
}

func (b *BaselineSelector) SelectMove(_ context.Context, pos *engine.Position, _ GoParams) engine.Move {
	var buf [engine.MaxMoves]engine.Move
	n := pos.GenerateLegalMoves(&buf)
	if n == 0 {
		return engine.NoMove
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	if b.Mode == "random" {
		return buf[b.rng.Intn(n)]
	}

	// "greedy": 1-ply tactical baseline (prefers checkmate, captures, checks, slight noise)
	bestScore := -1000000
	var bestMoves []engine.Move
	for i := 0; i < n; i++ {
		m := buf[i]
		captured := pos.Squares[m.To()]
		score := 0
		if captured != engine.Empty {
			score += pieceValue[captured.Type()] * 10
		}
		// Slight bonus for advancing pawn or centralizing
		pos.MakeMoveUnchecked(m)
		if !pos.HasLegalMove() {
			score += 100000 // Immediate mate / stalemate win!
		} else if pos.IsInCheck(pos.SideToMove) {
			score += 15
		}
		pos.UnmakeMove()

		if score > bestScore {
			bestScore = score
			bestMoves = append(bestMoves[:0], m)
		} else if score == bestScore {
			bestMoves = append(bestMoves, m)
		}
	}
	return bestMoves[b.rng.Intn(len(bestMoves))]
}

// ServeEngine runs a standard UCCI/UCI engine loop over in/out.
// Automatically detects whether the GUI/host speaks UCCI ("ucci") or UCI ("uci")
// and formats/parses move coordinates accordingly.
func ServeEngine(ctx context.Context, in io.Reader, out io.Writer, selector MoveSelector) error {
	scanner := bufio.NewScanner(in)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	writer := bufio.NewWriter(out)

	pos := engine.NewPosition()
	proto := ProtoUCCI

	writeLine := func(line string) {
		_, _ = writer.WriteString(line)
		_ = writer.WriteByte('\n')
		_ = writer.Flush()
	}

	for scanner.Scan() {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}

		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		cmd := strings.ToLower(fields[0])

		switch cmd {
		case "ucci":
			proto = ProtoUCCI
			writeLine("id name " + selector.Name())
			writeLine("id author " + selector.Author())
			writeLine("ucciok")

		case "uci":
			proto = ProtoUCI
			writeLine("id name " + selector.Name())
			writeLine("id author " + selector.Author())
			writeLine("option name UCI_Variant type combo default xiangqi var xiangqi")
			writeLine("uciok")

		case "isready":
			writeLine("readyok")

		case "setoption", "ucinewgame", "uccinewgame", "banmoves":
			if cmd == "ucinewgame" || cmd == "uccinewgame" {
				pos.Reset()
			}

		case "position":
			if err := applyPositionCommand(pos, fields[1:], proto); err != nil {
				writeLine("info string position error: " + err.Error())
			}

		case "go":
			params := parseGoParams(fields[1:])
			m := selector.SelectMove(ctx, pos.Clone(), params)
			if m == engine.NoMove {
				if proto == ProtoUCCI {
					writeLine("nobestmove")
				} else {
					writeLine("bestmove (none)")
				}
			} else {
				writeLine("bestmove " + engine.FormatMoveProto(m, string(proto)))
			}

		case "stop":
			// Baseline selector returns immediately.

		case "d":
			writeLine("info string fen " + pos.FEN())

		case "quit":
			if proto == ProtoUCCI {
				writeLine("bye")
			}
			return nil
		}
	}
	return scanner.Err()
}

func applyPositionCommand(pos *engine.Position, args []string, proto Proto) error {
	if len(args) == 0 {
		return fmt.Errorf("empty position args")
	}
	idx := 0
	if args[0] == "startpos" {
		pos.Reset()
		idx = 1
	} else if args[0] == "fen" {
		idx = 1
		var fenParts []string
		for idx < len(args) && args[idx] != "moves" {
			fenParts = append(fenParts, args[idx])
			idx++
		}
		if err := pos.SetFEN(strings.Join(fenParts, " ")); err != nil {
			return err
		}
	} else {
		return fmt.Errorf("unexpected token %q", args[0])
	}

	if idx < len(args) && args[idx] == "moves" {
		idx++
		for ; idx < len(args); idx++ {
			mv, err := engine.ParseMoveProto(args[idx], string(proto))
			if err != nil {
				// Fallback to the other coordinate convention if needed
				if proto == ProtoUCI {
					mv, err = engine.ParseICCS(args[idx])
				} else {
					mv, err = engine.ParseUCI(args[idx])
				}
			}
			if err != nil {
				return fmt.Errorf("invalid move %q: %w", args[idx], err)
			}
			if !pos.MakeMove(mv) {
				return fmt.Errorf("illegal move %q", args[idx])
			}
		}
	}
	return nil
}

func parseGoParams(args []string) GoParams {
	var p GoParams
	for i := 0; i < len(args); i++ {
		switch strings.ToLower(args[i]) {
		case "movetime", "time":
			if i+1 < len(args) {
				p.MoveTimeMs, _ = strconv.Atoi(args[i+1])
				i++
			}
		case "depth":
			if i+1 < len(args) {
				p.Depth, _ = strconv.Atoi(args[i+1])
				i++
			}
		case "nodes":
			if i+1 < len(args) {
				p.Nodes, _ = strconv.ParseInt(args[i+1], 10, 64)
				i++
			}
		case "wtime":
			if i+1 < len(args) {
				p.WTimeMs, _ = strconv.Atoi(args[i+1])
				i++
			}
		case "btime":
			if i+1 < len(args) {
				p.BTimeMs, _ = strconv.Atoi(args[i+1])
				i++
			}
		case "winc":
			if i+1 < len(args) {
				p.WIncMs, _ = strconv.Atoi(args[i+1])
				i++
			}
		case "binc":
			if i+1 < len(args) {
				p.BIncMs, _ = strconv.Atoi(args[i+1])
				i++
			}
		}
	}
	return p
}

// EngineConfig describes how to launch an external UCCI or UCI engine process.
type EngineConfig struct {
	Name    string
	Command string            // Executable path or command
	Args    []string          // Command-line arguments
	Proto   Proto             // "uci", "ucci", or "auto"
	Options map[string]string // Optional setoption key=value pairs
}

// ExternalEngine manages a running external UCCI/UCI engine subprocess.
type ExternalEngine struct {
	cfg     EngineConfig
	proto   Proto
	cmd     *exec.Cmd
	stdin   io.WriteCloser
	lines   chan string
	readErr chan error
	name    string
	closed  bool
	mu      sync.Mutex
}

// StartExternalEngine spawns and handshakes with an external UCCI/UCI engine.
func StartExternalEngine(ctx context.Context, cfg EngineConfig) (*ExternalEngine, error) {
	if cfg.Command == "" {
		return nil, fmt.Errorf("engine command is empty")
	}
	if cfg.Proto == "" {
		cfg.Proto = ProtoUCI
	}

	cmd := exec.Command(cfg.Command, cfg.Args...)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("failed to start engine %q: %w", cfg.Command, err)
	}

	e := &ExternalEngine{
		cfg:     cfg,
		proto:   cfg.Proto,
		cmd:     cmd,
		stdin:   stdin,
		lines:   make(chan string, 256),
		readErr: make(chan error, 1),
		name:    cfg.Name,
	}

	go func() {
		sc := bufio.NewScanner(stdout)
		sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
		for sc.Scan() {
			e.lines <- strings.TrimSpace(sc.Text())
		}
		e.readErr <- sc.Err()
		close(e.lines)
	}()

	initCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	// Handshake
	if cfg.Proto == ProtoUCCI {
		if err := e.send("ucci"); err != nil {
			e.Close()
			return nil, err
		}
		if err := e.waitFor(initCtx, "ucciok"); err != nil {
			e.Close()
			return nil, fmt.Errorf("ucci handshake failed: %w", err)
		}
	} else {
		// UCI (or auto defaults to trying UCI first)
		e.proto = ProtoUCI
		if err := e.send("uci"); err != nil {
			e.Close()
			return nil, err
		}
		if err := e.waitFor(initCtx, "uciok"); err != nil {
			e.Close()
			return nil, fmt.Errorf("uci handshake failed: %w", err)
		}
	}

	for k, v := range cfg.Options {
		if e.proto == ProtoUCCI {
			_ = e.send(fmt.Sprintf("setoption %s %s", k, v))
		} else {
			_ = e.send(fmt.Sprintf("setoption name %s value %s", k, v))
		}
	}

	if err := e.IsReady(initCtx); err != nil {
		e.Close()
		return nil, err
	}

	if e.name == "" {
		e.name = cfg.Command
	}
	return e, nil
}

// Name returns the engine's display name.
func (e *ExternalEngine) Name() string {
	return e.name
}

// Proto returns the active protocol ("uci" or "ucci").
func (e *ExternalEngine) Proto() Proto {
	return e.proto
}

func (e *ExternalEngine) send(line string) error {
	_, err := io.WriteString(e.stdin, line+"\n")
	return err
}

func (e *ExternalEngine) waitFor(ctx context.Context, token string) error {
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case line, ok := <-e.lines:
			if !ok {
				return io.EOF
			}
			if strings.HasPrefix(line, "id name ") && e.cfg.Name == "" {
				e.name = strings.TrimSpace(strings.TrimPrefix(line, "id name "))
			}
			if line == token || strings.HasPrefix(line, token+" ") {
				return nil
			}
		}
	}
}

// IsReady synchronizes with the engine using isready / readyok.
func (e *ExternalEngine) IsReady(ctx context.Context) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if err := e.send("isready"); err != nil {
		return err
	}
	return e.waitFor(ctx, "readyok")
}

// NewGame notifies the engine that a new game is starting.
func (e *ExternalEngine) NewGame(ctx context.Context) error {
	e.mu.Lock()
	if e.proto == ProtoUCI {
		_ = e.send("ucinewgame")
	} else {
		_ = e.send("uccinewgame")
	}
	e.mu.Unlock()
	return e.IsReady(ctx)
}

// SearchResult holds the move and timing info returned by an engine search.
type SearchResult struct {
	Move    engine.Move
	RawMove string
	ThinkMs int64
}

// BestMove sends the current position (initialFEN + move list) and requests the best move.
func (e *ExternalEngine) BestMove(ctx context.Context, initialFEN string, moves []engine.Move, params GoParams) (SearchResult, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	var posCmd strings.Builder
	if initialFEN == "" || initialFEN == engine.StandardStartFEN {
		if e.proto == ProtoUCCI {
			posCmd.WriteString("position fen ")
			posCmd.WriteString(engine.StandardStartFEN)
		} else {
			posCmd.WriteString("position startpos")
		}
	} else {
		posCmd.WriteString("position fen ")
		posCmd.WriteString(initialFEN)
	}
	if len(moves) > 0 {
		posCmd.WriteString(" moves")
		for _, m := range moves {
			posCmd.WriteByte(' ')
			posCmd.WriteString(engine.FormatMoveProto(m, string(e.proto)))
		}
	}
	if err := e.send(posCmd.String()); err != nil {
		return SearchResult{}, err
	}

	var goCmd strings.Builder
	goCmd.WriteString("go")
	if params.Depth > 0 {
		goCmd.WriteString(fmt.Sprintf(" depth %d", params.Depth))
	}
	if params.Nodes > 0 {
		goCmd.WriteString(fmt.Sprintf(" nodes %d", params.Nodes))
	}
	if params.MoveTimeMs > 0 {
		if e.proto == ProtoUCCI {
			goCmd.WriteString(fmt.Sprintf(" time %d", params.MoveTimeMs))
		} else {
			goCmd.WriteString(fmt.Sprintf(" movetime %d", params.MoveTimeMs))
		}
	}
	if params.Depth == 0 && params.Nodes == 0 && params.MoveTimeMs == 0 {
		if e.proto == ProtoUCCI {
			goCmd.WriteString(" time 100")
		} else {
			goCmd.WriteString(" movetime 100")
		}
	}

	start := time.Now()
	if err := e.send(goCmd.String()); err != nil {
		return SearchResult{}, err
	}

	for {
		select {
		case <-ctx.Done():
			_ = e.send("stop")
			return SearchResult{}, ctx.Err()
		case line, ok := <-e.lines:
			if !ok {
				return SearchResult{}, fmt.Errorf("engine exited before returning bestmove")
			}
			if strings.HasPrefix(line, "nobestmove") {
				return SearchResult{Move: engine.NoMove, ThinkMs: time.Since(start).Milliseconds()}, nil
			}
			if strings.HasPrefix(line, "bestmove ") {
				parts := strings.Fields(line)
				if len(parts) < 2 || parts[1] == "(none)" || parts[1] == "0000" {
					return SearchResult{Move: engine.NoMove, ThinkMs: time.Since(start).Milliseconds()}, nil
				}
				mv, err := engine.ParseMoveProto(parts[1], string(e.proto))
				if err != nil {
					return SearchResult{RawMove: parts[1], ThinkMs: time.Since(start).Milliseconds()}, err
				}
				return SearchResult{
					Move:    mv,
					RawMove: parts[1],
					ThinkMs: time.Since(start).Milliseconds(),
				}, nil
			}
		}
	}
}

// Close gracefully terminates the external engine process.
func (e *ExternalEngine) Close() {
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return
	}
	e.closed = true
	_ = e.send("quit")
	_ = e.stdin.Close()
	e.mu.Unlock()

	done := make(chan struct{})
	go func() {
		_ = e.cmd.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		_ = e.cmd.Process.Kill()
	}
}
