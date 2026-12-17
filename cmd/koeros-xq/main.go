// Command koeros-xq is the CLI entrypoint for the Xiangqi engine, Web GUI,
// UCCI/UCI baseline, Elo arena, and the Python RL worker.
package main

import (
	"context"
	"flag"
	"fmt"
	"math/rand"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"koeros-xq/internal/arena"
	"koeros-xq/internal/engine"
	"koeros-xq/internal/protocol"
	"koeros-xq/internal/record"
	"koeros-xq/internal/web"
	"koeros-xq/internal/worker"
)

func main() {
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(2)
	}

	cmd := os.Args[1]
	args := os.Args[2:]
	var err error
	switch cmd {
	case "serve":
		err = runServe(args)
	case "worker":
		err = runWorker(args)
	case "engine":
		err = runEngine(args)
	case "arena":
		err = runArena(args)
	case "perft":
		err = runPerft(args)
	case "selfplay-bench":
		err = runSelfplayBench(args)
	case "help", "-h", "--help":
		printUsage()
		return
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n", cmd)
		printUsage()
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "koeros-xq %s: %v\n", cmd, err)
		os.Exit(1)
	}
}

func printUsage() {
	fmt.Fprintf(os.Stderr, `KoerosXiangQi — Xiangqi engine + Web GUI + training worker

Usage:
  koeros-xq <command> [flags]

Commands:
  serve           Start the Web GUI (HTTP)
  worker          Binary stdio worker for Python VecXiangQiEnv
  engine          Speak UCCI/UCI on stdin/stdout (baseline AI)
  arena           Head-to-head Elo match between two engines
  perft           Count legal move trees from the start position
  selfplay-bench  Multi-core random self-play throughput

Build (binary is not checked into git):
  go build -o koeros-xq ./cmd/koeros-xq

Examples:
  koeros-xq serve --addr 127.0.0.1:8765 --records records/games.jsonl --open
  koeros-xq worker
  koeros-xq engine --mode greedy
  koeros-xq perft --depth 4
  koeros-xq selfplay-bench --games 2000
  koeros-xq arena \
    --engine-a "./koeros-xq engine --mode greedy" --proto-a ucci \
    --engine-b "./koeros-xq engine --mode random" --proto-b uci \
    --games 10 --concurrency 2
`)
}

func runServe(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	addr := fs.String("addr", "127.0.0.1:8765", "listen address")
	records := fs.String("records", "records/games.jsonl", "JSONL game records path")
	openBrowser := fs.Bool("open", false, "open the GUI in the default browser")
	if err := fs.Parse(args); err != nil {
		return err
	}

	if dir := filepath.Dir(*records); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("create records dir: %w", err)
		}
	}

	srv := web.NewServer(*records)
	httpSrv := &http.Server{
		Addr:              *addr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	url := "http://" + *addr
	fmt.Printf("KoerosXiangQi Web GUI listening on %s\n", url)
	fmt.Printf("Records: %s\n", *records)

	errCh := make(chan error, 1)
	go func() {
		errCh <- httpSrv.ListenAndServe()
	}()

	if *openBrowser {
		go func() {
			time.Sleep(300 * time.Millisecond)
			_ = openURL(url)
		}()
	}

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	select {
	case sig := <-sigCh:
		fmt.Printf("\nShutting down (%v)...\n", sig)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = httpSrv.Shutdown(ctx)
		return nil
	case err := <-errCh:
		if err == http.ErrServerClosed {
			return nil
		}
		return err
	}
}

func openURL(url string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	case "darwin":
		cmd = exec.Command("open", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	return cmd.Start()
}

func runWorker(args []string) error {
	fs := flag.NewFlagSet("worker", flag.ContinueOnError)
	if err := fs.Parse(args); err != nil {
		return err
	}
	return worker.ServeStdio(os.Stdin, os.Stdout)
}

func runEngine(args []string) error {
	fs := flag.NewFlagSet("engine", flag.ContinueOnError)
	mode := fs.String("mode", "greedy", "baseline move selector: greedy or random")
	seed := fs.Int64("seed", 0, "RNG seed (0 = time-based)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	selector := protocol.NewBaselineSelector(*mode, *seed)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return protocol.ServeEngine(ctx, os.Stdin, os.Stdout, selector)
}

func runArena(args []string) error {
	fs := flag.NewFlagSet("arena", flag.ContinueOnError)
	engineA := fs.String("engine-a", "", "engine A launch command (quoted)")
	engineB := fs.String("engine-b", "", "engine B launch command (quoted)")
	protoA := fs.String("proto-a", "auto", "engine A protocol: auto, ucci, or uci")
	protoB := fs.String("proto-b", "auto", "engine B protocol: auto, ucci, or uci")
	games := fs.Int("games", 10, "total games (paired color swaps)")
	concurrency := fs.Int("concurrency", 1, "concurrent engine pairs")
	moveTime := fs.Int("movetime", 100, "movetime per move in ms (if depth=0)")
	depth := fs.Int("depth", 0, "fixed search depth (overrides movetime when > 0)")
	maxPlies := fs.Int("max-plies", 300, "adjudicate draw after this many plies")
	outJSONL := fs.String("output-jsonl", "", "optional JSONL path for recorded games")
	outPGN := fs.String("output-pgn", "", "optional PGN append path")
	event := fs.String("event", "KoerosXiangQi Elo Match", "event name written into records")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if strings.TrimSpace(*engineA) == "" || strings.TrimSpace(*engineB) == "" {
		return fmt.Errorf("--engine-a and --engine-b are required")
	}

	cmdA, argsA, err := splitCommand(*engineA)
	if err != nil {
		return fmt.Errorf("parse --engine-a: %w", err)
	}
	cmdB, argsB, err := splitCommand(*engineB)
	if err != nil {
		return fmt.Errorf("parse --engine-b: %w", err)
	}

	cfg := arena.MatchConfig{
		Event: *event,
		EngineA: protocol.EngineConfig{
			Name:    "EngineA",
			Command: cmdA,
			Args:    argsA,
			Proto:   protocol.Proto(*protoA),
		},
		EngineB: protocol.EngineConfig{
			Name:    "EngineB",
			Command: cmdB,
			Args:    argsB,
			Proto:   protocol.Proto(*protoB),
		},
		Games:       *games,
		Concurrency: *concurrency,
		MoveTimeMs:  *moveTime,
		Depth:       *depth,
		MaxPlies:    *maxPlies,
		OutputJSONL: *outJSONL,
		OutputPGN:   *outPGN,
		OnGameEnd: func(gameIndex int, _ *record.GameRecord, stats arena.MatchStats) {
			fmt.Printf("game %d done | played=%d W=%d L=%d D=%d score=%.3f\n",
				gameIndex+1, stats.Played, stats.WinsA, stats.LossesA, stats.Draws, stats.ScoreRate())
		},
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	fmt.Printf("Arena: %d games, concurrency=%d\n", cfg.Games, cfg.Concurrency)
	fmt.Printf("  A: %s %s (%s)\n", cfg.EngineA.Command, strings.Join(cfg.EngineA.Args, " "), cfg.EngineA.Proto)
	fmt.Printf("  B: %s %s (%s)\n", cfg.EngineB.Command, strings.Join(cfg.EngineB.Args, " "), cfg.EngineB.Proto)

	stats, err := arena.RunMatch(ctx, cfg)
	if err != nil {
		return err
	}
	elo := stats.ComputeElo()
	fmt.Printf("\nResult (A perspective): W=%d L=%d D=%d  score=%.3f  EloDiff=%+.1f±%.1f  LOS=%.1f%%\n",
		stats.WinsA, stats.LossesA, stats.Draws, stats.ScoreRate(), elo.EloDiff, elo.Error95, elo.LOSPercent)
	fmt.Printf("Games=%d plies=%d elapsed=%s\n", stats.Played, stats.TotalPlies, stats.Elapsed.Round(time.Millisecond))
	return nil
}

func runPerft(args []string) error {
	fs := flag.NewFlagSet("perft", flag.ContinueOnError)
	depth := fs.Int("depth", 3, "perft depth")
	fen := fs.String("fen", "", "optional starting FEN (default: standard start)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *depth < 0 {
		return fmt.Errorf("depth must be >= 0")
	}

	var pos *engine.Position
	if strings.TrimSpace(*fen) == "" {
		pos = engine.NewPosition()
	} else {
		var err error
		pos, err = engine.NewPositionFromFEN(*fen)
		if err != nil {
			return err
		}
	}

	fmt.Printf("Perft depth=%d FEN=%s\n", *depth, pos.FEN())
	t0 := time.Now()
	nodes := pos.Perft(*depth)
	elapsed := time.Since(t0)
	nps := float64(0)
	if elapsed > 0 {
		nps = float64(nodes) / elapsed.Seconds()
	}
	fmt.Printf("nodes=%d elapsed=%s (%.0f nps)\n", nodes, elapsed.Round(time.Millisecond), nps)
	return nil
}

func runSelfplayBench(args []string) error {
	fs := flag.NewFlagSet("selfplay-bench", flag.ContinueOnError)
	games := fs.Int("games", 1000, "number of random games to play")
	workers := fs.Int("workers", 0, "worker goroutines (0 = NumCPU)")
	maxPlies := fs.Int("max-plies", 300, "hard ply limit per game")
	seed := fs.Int64("seed", 1, "RNG seed base")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *games <= 0 {
		return fmt.Errorf("games must be > 0")
	}
	nWorkers := *workers
	if nWorkers <= 0 {
		nWorkers = runtime.NumCPU()
	}

	tasks := make(chan int, *games)
	for i := 0; i < *games; i++ {
		tasks <- i
	}
	close(tasks)

	var totalPlies atomic.Int64
	var wg sync.WaitGroup
	t0 := time.Now()
	for w := 0; w < nWorkers; w++ {
		wg.Add(1)
		go func(workerID int) {
			defer wg.Done()
			rng := rand.New(rand.NewSource(*seed + int64(workerID)*1_000_003))
			var buf [engine.MaxMoves]engine.Move
			for range tasks {
				pos := engine.NewPosition()
				plies := 0
				for plies < *maxPlies {
					n := pos.GenerateLegalMoves(&buf)
					if n == 0 {
						break
					}
					m := buf[rng.Intn(n)]
					if !pos.MakeMove(m) {
						break
					}
					plies++
					if pos.GameStatus().IsOver() {
						break
					}
				}
				totalPlies.Add(int64(plies))
			}
		}(w)
	}
	wg.Wait()
	elapsed := time.Since(t0)
	plies := totalPlies.Load()
	gps := float64(*games) / elapsed.Seconds()
	pps := float64(plies) / elapsed.Seconds()
	fmt.Printf("selfplay-bench: games=%d workers=%d plies=%d elapsed=%s (%.0f games/s, %.0f plies/s)\n",
		*games, nWorkers, plies, elapsed.Round(time.Millisecond), gps, pps)
	return nil
}

// splitCommand splits a shell-like command string into executable + args.
// Supports simple double/single quotes; does not expand env vars.
func splitCommand(s string) (string, []string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", nil, fmt.Errorf("empty command")
	}
	var parts []string
	var cur strings.Builder
	inSingle := false
	inDouble := false
	flush := func() {
		if cur.Len() > 0 {
			parts = append(parts, cur.String())
			cur.Reset()
		}
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '\'' && !inDouble:
			inSingle = !inSingle
		case c == '"' && !inSingle:
			inDouble = !inDouble
		case (c == ' ' || c == '\t') && !inSingle && !inDouble:
			flush()
		default:
			cur.WriteByte(c)
		}
	}
	if inSingle || inDouble {
		return "", nil, fmt.Errorf("unclosed quote in %q", s)
	}
	flush()
	if len(parts) == 0 {
		return "", nil, fmt.Errorf("empty command")
	}
	return parts[0], parts[1:], nil
}
