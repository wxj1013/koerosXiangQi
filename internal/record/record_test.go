package record

import (
	"path/filepath"
	"testing"

	"koeros-xq/internal/engine"
)

func TestJSONLAndPGNRoundTrip(t *testing.T) {
	pos := engine.NewPosition()
	moves := []string{"h2e2", "h9g7", "h0g2", "i9h9", "i0h0", "b9c7"}
	for _, s := range moves {
		m, err := engine.ParseICCS(s)
		if err != nil {
			t.Fatal(err)
		}
		if !pos.MakeMove(m) {
			t.Fatalf("illegal move %s", s)
		}
	}

	rec, err := BuildFromPosition(pos, RecordMeta{
		Event:       "Unit Test Match",
		RedPlayer:   "Alice",
		BlackPlayer: "Bob",
		Result:      engine.ResultRedWin,
		Termination: engine.TermResignation,
	})
	if err != nil {
		t.Fatal(err)
	}
	if rec.PlyCount != len(moves) {
		t.Fatalf("expected %d plies, got %d", len(moves), rec.PlyCount)
	}
	if rec.ChineseMoves[0] != "炮二平五" {
		t.Fatalf("expected first Chinese move 炮二平五, got %s", rec.ChineseMoves[0])
	}
	if rec.UCIMoves[0] != "h3e3" {
		t.Fatalf("expected first UCI move h3e3, got %s", rec.UCIMoves[0])
	}

	// JSONL round-trip
	tmpPath := filepath.Join(t.TempDir(), "games.jsonl")
	store := NewJSONLStore(tmpPath)
	if err := store.Append(rec); err != nil {
		t.Fatal(err)
	}
	loaded, err := store.LoadAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded) != 1 || loaded[0].GameID != rec.GameID || loaded[0].FinalFEN != rec.FinalFEN {
		t.Fatalf("JSONL round-trip mismatch: %+v", loaded)
	}

	// PGN round-trip across Chinese, ICCS, and UCI formats
	for _, fmtName := range []string{"Chinese", "ICCS", "UCI"} {
		pgn := rec.ExportPGN(fmtName)
		imported, err := ImportPGN(pgn)
		if err != nil {
			t.Fatalf("ImportPGN(%s) failed: %v\nPGN:\n%s", fmtName, err, pgn)
		}
		if imported.FinalFEN != rec.FinalFEN || imported.Result != "1-0" {
			t.Fatalf("PGN(%s) mismatch: got FEN=%s res=%s", fmtName, imported.FinalFEN, imported.Result)
		}
	}
}
