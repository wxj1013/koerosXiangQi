package arena

import (
	"context"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sync"
	"time"

	"koeros-xq/internal/engine"
	"koeros-xq/internal/protocol"
	"koeros-xq/internal/record"
)

// MatchConfig configures an automated head-to-head match between two UCCI/UCI engines
// for Elo evaluation and game recording.
type MatchConfig struct {
	Event       string
	EngineA     protocol.EngineConfig
	EngineB     protocol.EngineConfig
	Games       int      // Total games to play (paired color swaps)
	Concurrency int      // Number of concurrent engine pairs
	MoveTimeMs  int      // Movetime per move in ms (if Depth == 0)
	Depth       int      // Fixed search depth (if > 0)
	MaxPlies    int      // Hard ply limit before adjudicating draw (default 300)
	Openings    []string // Optional list of starting FENs (defaults to standard startpos)
	OutputJSONL string   // Optional path to record all games in training JSONL format
	OutputPGN   string   // Optional path to append all games in PGN format
	OnGameEnd   func(gameIndex int, rec *record.GameRecord, stats MatchStats)
}

// MatchStats tracks match results from EngineA's perspective.
type MatchStats struct {
	Played     int
	WinsA      int
	LossesA    int
	Draws      int
	RedWins    int
	BlackWins  int
	TotalPlies int
	Elapsed    time.Duration
}

// ScoreRate returns EngineA's score rate in [0, 1].
func (s MatchStats) ScoreRate() float64 {
	if s.Played == 0 {
		return 0.5
	}
	return (float64(s.WinsA) + 0.5*float64(s.Draws)) / float64(s.Played)
}

// EloResult holds Elo difference, 95% error margin, and Likelihood of Superiority (LOS).
type EloResult struct {
	EloDiff    float64
	Error95    float64
	LOSPercent float64
}

// ComputeElo calculates Elo difference, 95% confidence interval, and LOS (Likelihood of Superiority)
// using the standard logistic Elo formula used by Cutechess / BayesElo / Ordo.
func (s MatchStats) ComputeElo() EloResult {
	if s.Played == 0 {
		return EloResult{LOSPercent: 50.0}
	}
	n := float64(s.Played)
	w := float64(s.WinsA)
	l := float64(s.LossesA)
	d := float64(s.Draws)

	score := (w + 0.5*d) / n
	// Clamp score slightly to avoid +/-Inf when 100% or 0%
	eps := 0.5 / (n + 1.0)
	clamped := score
	if clamped < eps {
		clamped = eps
	} else if clamped > 1.0-eps {
		clamped = 1.0 - eps
	}

	eloDiff := -400.0 * math.Log10(1.0/clamped-1.0)

	// Variance of game outcomes (1, 0.5, 0)
	wFrac := w / n
	dFrac := d / n
	lFrac := l / n
	variance := wFrac*math.Pow(1.0-score, 2) + dFrac*math.Pow(0.5-score, 2) + lFrac*math.Pow(0.0-score, 2)
	stdErr := math.Sqrt(variance / n)

	// 95% confidence interval bounds on score -> Elo
	z := 1.959963984540054
	clampScore := func(v float64) float64 {
		if v < eps {
			return eps
		}
		if v > 1.0-eps {
			return 1.0 - eps
		}
		return v
	}
	loScore := clampScore(score - z*stdErr)
	hiScore := clampScore(score + z*stdErr)
	eloLo := -400.0 * math.Log10(1.0/loScore-1.0)
	eloHi := -400.0 * math.Log10(1.0/hiScore-1.0)
	err95 := 0.5 * (eloHi - eloLo)
	if err95 < 0 {
		err95 = 0
	}

	// Likelihood of Superiority (LOS) = 0.5 * (1 + erf((W - L) / sqrt(2*(W + L))))
	los := 50.0
	if w+l > 0 {
		los = 50.0 * (1.0 + math.Erf((w-l)/math.Sqrt(2.0*(w+l))))
	}

	return EloResult{
		EloDiff:    eloDiff,
		Error95:    err95,
		LOSPercent: los,
	}
}

type gameTask struct {
	index    int
	fen      string
	aIsRed   bool
}

// RunMatch executes a multi-threaded match between EngineA and EngineB.
func RunMatch(ctx context.Context, cfg MatchConfig) (MatchStats, error) {
	if cfg.Games <= 0 {
		return MatchStats{}, fmt.Errorf("games must be > 0")
	}
	if cfg.Concurrency <= 0 {
		cfg.Concurrency = 1
	}
	if cfg.Concurrency > cfg.Games {
		cfg.Concurrency = cfg.Games
	}
	if cfg.MaxPlies <= 0 {
		cfg.MaxPlies = 300
	}
	if cfg.Event == "" {
		cfg.Event = "KoerosXiangQi Elo Match"
	}
	openings := cfg.Openings
	if len(openings) == 0 {
		openings = []string{engine.StandardStartFEN}
	}

	var jsonlStore *record.JSONLStore
	if cfg.OutputJSONL != "" {
		jsonlStore = record.NewJSONLStore(cfg.OutputJSONL)
	}
	var pgnMu sync.Mutex

	// Build paired tasks: each opening is played twice (A=Red, then B=Red).
	tasks := make(chan gameTask, cfg.Games)
	for i := 0; i < cfg.Games; i++ {
		openingIdx := (i / 2) % len(openings)
		tasks <- gameTask{
			index:  i,
			fen:    openings[openingIdx],
			aIsRed: i%2 == 0,
		}
	}
	close(tasks)

	var statsMu sync.Mutex
	var stats MatchStats
	startTime := time.Now()

	var wg sync.WaitGroup
	errCh := make(chan error, cfg.Concurrency)

	for w := 0; w < cfg.Concurrency; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()

			engA, err := protocol.StartExternalEngine(ctx, cfg.EngineA)
			if err != nil {
				errCh <- fmt.Errorf("start engine A: %w", err)
				return
			}
			defer engA.Close()

			engB, err := protocol.StartExternalEngine(ctx, cfg.EngineB)
			if err != nil {
				errCh <- fmt.Errorf("start engine B: %w", err)
				return
			}
			defer engB.Close()

			for task := range tasks {
				select {
				case <-ctx.Done():
					return
				default:
				}

				rec, res, err := playSingleGame(ctx, engA, engB, task, cfg)
				if err != nil {
					errCh <- err
					return
				}

				if jsonlStore != nil {
					_ = jsonlStore.Append(rec)
				}
				if cfg.OutputPGN != "" {
					pgnMu.Lock()
					_ = appendTextFile(cfg.OutputPGN, rec.ExportPGN("ICCS")+"\n")
					pgnMu.Unlock()
				}

				statsMu.Lock()
				stats.Played++
				stats.TotalPlies += rec.PlyCount
				stats.Elapsed = time.Since(startTime)
				switch res {
				case engine.ResultRedWin:
					stats.RedWins++
					if task.aIsRed {
						stats.WinsA++
					} else {
						stats.LossesA++
					}
				case engine.ResultBlackWin:
					stats.BlackWins++
					if task.aIsRed {
						stats.LossesA++
					} else {
						stats.WinsA++
					}
				case engine.ResultDraw:
					stats.Draws++
				}
				snap := stats
				statsMu.Unlock()

				if cfg.OnGameEnd != nil {
					cfg.OnGameEnd(task.index, rec, snap)
				}
			}
		}()
	}

	wg.Wait()
	close(errCh)
	stats.Elapsed = time.Since(startTime)

	for err := range errCh {
		if err != nil {
			return stats, err
		}
	}
	return stats, nil
}

func playSingleGame(
	ctx context.Context,
	engA *protocol.ExternalEngine,
	engB *protocol.ExternalEngine,
	task gameTask,
	cfg MatchConfig,
) (*record.GameRecord, engine.GameResult, error) {
	if err := engA.NewGame(ctx); err != nil {
		return nil, engine.ResultOngoing, err
	}
	if err := engB.NewGame(ctx); err != nil {
		return nil, engine.ResultOngoing, err
	}

	pos, err := engine.NewPositionFromFEN(task.fen)
	if err != nil {
		return nil, engine.ResultOngoing, err
	}

	var redEng, blackEng *protocol.ExternalEngine
	if task.aIsRed {
		redEng, blackEng = engA, engB
	} else {
		redEng, blackEng = engB, engA
	}

	params := protocol.GoParams{
		MoveTimeMs: cfg.MoveTimeMs,
		Depth:      cfg.Depth,
	}

	moves := make([]engine.Move, 0, 128)
	samples := make([]record.StepSample, 0, 128)

	var finalResult engine.GameResult
	var finalTerm engine.Termination

	moveTimeout := 30 * time.Second
	if cfg.MoveTimeMs > 0 {
		moveTimeout = time.Duration(cfg.MoveTimeMs)*time.Millisecond + 10*time.Second
	}

	for {
		st := pos.GameStatus()
		if st.IsOver() {
			finalResult = st.Result
			finalTerm = st.Termination
			break
		}
		if pos.Ply() >= cfg.MaxPlies {
			finalResult = engine.ResultDraw
			finalTerm = engine.TermMaxPliesDraw
			break
		}

		active := redEng
		if pos.SideToMove == engine.Black {
			active = blackEng
		}

		mvCtx, cancel := context.WithTimeout(ctx, moveTimeout)
		sr, err := active.BestMove(mvCtx, task.fen, moves, params)
		cancel()

		if err != nil {
			// Timeout or engine crash => forfeit
			if pos.SideToMove == engine.Red {
				finalResult = engine.ResultBlackWin
			} else {
				finalResult = engine.ResultRedWin
			}
			finalTerm = engine.TermTimeout
			break
		}
		if sr.Move == engine.NoMove || !pos.MakeMove(sr.Move) {
			// Illegal move => forfeit
			if pos.SideToMove == engine.Red {
				finalResult = engine.ResultBlackWin
			} else {
				finalResult = engine.ResultRedWin
			}
			finalTerm = engine.TermIllegalMove
			break
		}

		moves = append(moves, sr.Move)
		samples = append(samples, record.StepSample{
			Ply:     len(moves) - 1,
			Move:    engine.FormatICCS(sr.Move),
			ThinkMs: sr.ThinkMs,
		})
	}

	rec, err := record.BuildFromPosition(pos, record.RecordMeta{
		Event:       cfg.Event,
		RedPlayer:   redEng.Name(),
		BlackPlayer: blackEng.Name(),
		Result:      finalResult,
		Termination: finalTerm,
		Samples:     samples,
		Metadata: map[string]any{
			"game_index": task.index,
			"red_proto":  string(redEng.Proto()),
			"black_proto": string(blackEng.Proto()),
		},
	})
	if err != nil {
		return nil, finalResult, err
	}
	return rec, finalResult, nil
}

func appendTextFile(path string, content string) error {
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.WriteString(content)
	return err
}
