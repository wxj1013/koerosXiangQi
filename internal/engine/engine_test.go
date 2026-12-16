package engine

import (
	"math/rand"
	"testing"
)

func TestActionSpace(t *testing.T) {
	if got := NumActions(); got != 2086 {
		t.Fatalf("expected canonical action space size 2086, got %d", got)
	}
	// Verify every action round-trips and 180-degree flip stays within action space.
	for id := 0; id < NumActions(); id++ {
		m, ok := ActionIDToMove(id)
		if !ok {
			t.Fatalf("ActionIDToMove(%d) failed", id)
		}
		if got := MoveToActionID(m); got != id {
			t.Fatalf("MoveToActionID mismatch for id %d: got %d", id, got)
		}
		flipped := m.Flip180()
		fid := MoveToActionID(flipped)
		if fid < 0 {
			t.Fatalf("flipped move %s (from id %d) not in action space", FormatICCS(flipped), id)
		}
		if flipped.Flip180() != m {
			t.Fatalf("double flip failed for %s", FormatICCS(m))
		}
	}
}

func TestPerftStartPos(t *testing.T) {
	p := NewPosition()
	expected := []struct {
		depth int
		nodes uint64
	}{
		{1, 44},
		{2, 1920},
		{3, 79666},
		{4, 3290240},
	}
	for _, tc := range expected {
		got := p.Perft(tc.depth)
		if got != tc.nodes {
			t.Fatalf("Perft(%d): got %d, want %d", tc.depth, got, tc.nodes)
		}
	}
	if p.FEN() != StandardStartFEN {
		t.Fatalf("position mutated after Perft: got %s", p.FEN())
	}
}

func TestFENRoundTripAndAliases(t *testing.T) {
	p := NewPosition()
	if got := p.FEN(); got != StandardStartFEN {
		t.Fatalf("FEN mismatch:\n got: %s\nwant: %s", got, StandardStartFEN)
	}

	// Test aliases: 'r' for Red, 'E'/'e' for Elephant, 'H'/'h' for Horse
	aliasFEN := "rheakaehr/9/1c5c1/p1p1p1p1p/9/9/P1P1P1P1P/1C5C1/9/RHEAKAEHR r - - 0 1"
	p2, err := NewPositionFromFEN(aliasFEN)
	if err != nil {
		t.Fatalf("failed to parse alias FEN: %v", err)
	}
	if p2.FEN() != StandardStartFEN {
		t.Fatalf("alias FEN did not normalize to standard FEN: %s", p2.FEN())
	}
	if p2.Hash != p.Hash {
		t.Fatalf("Zobrist hash mismatch between standard and alias FEN")
	}
}

func TestFlyingGeneralRule(t *testing.T) {
	// Kings facing on file e (4), single red rook on e4 blocking them.
	// Rook must NOT be allowed to move off file e.
	p, err := NewPositionFromFEN("4k4/9/9/9/9/4R4/9/9/9/4K4 w - - 0 1")
	if err != nil {
		t.Fatal(err)
	}
	// Moving rook horizontally (e4->d4) exposes kings -> MUST be illegal
	mIllegal, _ := ParseICCS("e4d4")
	if p.IsLegalMove(mIllegal) {
		t.Fatalf("expected e4d4 to be illegal due to flying general")
	}
	// Moving rook vertically along file e (e4->e5) keeps kings blocked -> MUST be legal
	mLegal, _ := ParseICCS("e4e5")
	if !p.IsLegalMove(mLegal) {
		t.Fatalf("expected e4e5 to be legal")
	}

	// Red king cannot step onto the black king's open file
	p2, err := NewPositionFromFEN("3k5/9/9/9/9/9/9/9/9/4K4 w - - 0 1")
	if err != nil {
		t.Fatal(err)
	}
	mFace, _ := ParseICCS("e0d0")
	if p2.IsLegalMove(mFace) {
		t.Fatalf("expected e0d0 to be illegal due to flying general")
	}
}

func TestSongJiangMoveIntoCheckIllegal(t *testing.T) {
	// 送将: Black rook on a0 is screened by Red pawn on c0 from Red king on e0.
	// Black king sits on d9 so the e-file is not an open flying-general line.
	// Moving the pawn (c0-c1) opens the rook ray onto the king → illegal.
	p, err := NewPositionFromFEN("3k5/9/9/9/9/9/9/9/9/r1P1K4 w - - 0 1")
	if err != nil {
		t.Fatal(err)
	}
	if p.IsInCheck(Red) {
		t.Fatalf("red should not start in check")
	}
	m, _ := ParseICCS("c0c1")
	if p.IsLegalMove(m) {
		t.Fatalf("expected c0c1 to be illegal (送将: opens rook check on king)")
	}
	mSafe, _ := ParseICCS("e0e1")
	if !p.IsLegalMove(mSafe) {
		t.Fatalf("expected e0e1 to be legal")
	}
}

func TestStalemateIsLossInXiangqi(t *testing.T) {
	// Black king at d9 (file 3, rank 9), Red king at e0 (file 4, rank 0) controls file e!
	// Red rook at a8 (rank 8) controls rank 8!
	// Black has no legal moves, and is NOT in check -> Stalemate => Red wins!
	p, err := NewPositionFromFEN("3k5/R8/9/9/9/9/9/9/9/4K4 b - - 0 1")
	if err != nil {
		t.Fatal(err)
	}
	if p.IsInCheck(Black) {
		t.Fatalf("black should NOT be in check in this stalemate setup")
	}
	st := p.GameStatus()
	if st.Result != ResultRedWin || st.Termination != TermStalemate {
		t.Fatalf("expected RedWin by stalemate, got %+v", st)
	}
}

func TestCheckmate(t *testing.T) {
	// Classic double-rook checkmate (双车错):
	// Black king at e9, Red rook at a9 checks along rank 9, Red rook at a8 covers rank 8.
	p, err := NewPositionFromFEN("R3k4/R8/9/9/9/9/9/9/9/4K4 b - - 0 1")
	if err != nil {
		t.Fatal(err)
	}
	if !p.IsInCheck(Black) {
		t.Fatalf("black should be in check")
	}
	st := p.GameStatus()
	if st.Result != ResultRedWin || st.Termination != TermCheckmate {
		t.Fatalf("expected RedWin by checkmate, got %+v", st)
	}
}

func TestPerpetualCheckLastStepIllegal(t *testing.T) {
	// 长将: Red rook perpetually checks Black king (d9↔e9). The completing
	// check that would trigger 3-fold with all-check by Red must be illegal
	// (cannot be played), rather than only adjudicated after the fact.
	p, err := NewPositionFromFEN("3k5/9/9/9/2R6/9/9/9/9/5K3 w - - 0 1")
	if err != nil {
		t.Fatal(err)
	}
	seq := []string{
		"c5d5", "d9e9",
		"d5e5", "e9d9",
		"e5d5", "d9e9",
		"d5e5", "e9d9",
	}
	for _, s := range seq {
		m, err := ParseICCS(s)
		if err != nil {
			t.Fatal(err)
		}
		if !p.MakeMove(m) {
			t.Fatalf("illegal move %s in FEN %s", s, p.FEN())
		}
		if p.GameStatus().IsOver() {
			t.Fatalf("game ended early after %s: %+v", s, p.GameStatus())
		}
	}
	// Completing 长将 step: Re5-d5+ would make Red the perpetual checker.
	last, _ := ParseICCS("e5d5")
	if p.IsLegalMove(last) {
		t.Fatalf("expected e5d5 to be illegal (last step of 长将)")
	}
	if p.MakeMove(last) {
		t.Fatalf("MakeMove must reject the completing 长将 move")
	}
	// Red still has other legal moves (e.g. retreat), so the game continues.
	if !p.HasLegalMove() {
		t.Fatalf("red should still have non-perpetual legal moves")
	}
	if st := p.GameStatus(); st.IsOver() {
		t.Fatalf("game should still be ongoing, got %+v", st)
	}
}

func TestPerpetualChaseLastStepIllegal(t *testing.T) {
	// 长捉: Red rook on the i-file repeatedly chases Black's unprotected cannon
	// (i7↔i9). Advisor on e1 blocks flying general.
	p, err := NewPositionFromFEN("4k4/9/8c/9/8R/9/9/9/4A4/4K4 w - - 0 1")
	if err != nil {
		t.Fatal(err)
	}
	seq := []string{
		"i5i6", "i7a7",
		"i6a6", "a7i7",
		"a6i6", "i7a7",
		"i6a6", "a7i7",
	}
	for _, s := range seq {
		m, err := ParseICCS(s)
		if err != nil {
			t.Fatal(err)
		}
		if !p.MakeMove(m) {
			t.Fatalf("illegal move %s in FEN %s", s, p.FEN())
		}
		if st := p.GameStatus(); st.IsOver() {
			t.Fatalf("game ended early after %s: %+v", s, st)
		}
	}
	// Completing 长捉 step: Ra6-i6 would perpetuate the chase of the cannon.
	last, _ := ParseICCS("a6i6")
	if p.IsLegalMove(last) {
		t.Fatalf("expected a6i6 to be illegal (last step of 长捉)")
	}
	if p.MakeMove(last) {
		t.Fatalf("MakeMove must reject the completing 长捉 move")
	}
	if !p.HasLegalMove() {
		t.Fatalf("red should still have non-perpetual legal moves")
	}
}

func TestQuietRepetitionDraw(t *testing.T) {
	p := NewPosition()
	// Both sides shuffle rooks back and forth without checking
	seq := []string{
		"a0a1", "a9a8",
		"a1a0", "a8a9",
		"a0a1", "a9a8",
		"a1a0", "a8a9",
	}
	var finalSt Status
	for _, s := range seq {
		m, _ := ParseICCS(s)
		if !p.MakeMove(m) {
			t.Fatalf("illegal move %s", s)
		}
		finalSt = p.GameStatus()
		if finalSt.IsOver() {
			break
		}
	}
	if finalSt.Result != ResultDraw || finalSt.Termination != TermRepetitionDraw {
		t.Fatalf("expected Draw by repetition, got %+v", finalSt)
	}
}

func TestInsufficientMaterialAndSixtyMoveRule(t *testing.T) {
	p, err := NewPositionFromFEN("3ak4/9/4b4/9/9/9/9/4B4/9/3AK4 w - - 0 1")
	if err != nil {
		t.Fatal(err)
	}
	st := p.GameStatus()
	if st.Result != ResultDraw || st.Termination != TermInsufficientMaterial {
		t.Fatalf("expected Draw by insufficient_material, got %+v", st)
	}

	p2, err := NewPositionFromFEN("4k4/9/9/9/9/9/9/9/9/R3K4 w - - 120 61")
	if err != nil {
		t.Fatal(err)
	}
	st2 := p2.GameStatus()
	if st2.Result != ResultDraw || st2.Termination != TermHalfMoveLimitDraw {
		t.Fatalf("expected Draw by sixty_move_rule, got %+v", st2)
	}
}

func TestNotations(t *testing.T) {
	p := NewPosition()
	// Red Cannon 2 to 5: h2e2 (ICCS) == h3e3 (UCI) == 炮二平五
	m, err := ParseICCS("h2e2")
	if err != nil {
		t.Fatal(err)
	}
	if got := FormatUCI(m); got != "h3e3" {
		t.Fatalf("FormatUCI: got %s, want h3e3", got)
	}
	mUCI, err := ParseUCI("h3e3")
	if err != nil || mUCI != m {
		t.Fatalf("ParseUCI(h3e3) failed: %v, %v", mUCI, err)
	}
	if got := p.FormatChinese(m); got != "炮二平五" {
		t.Fatalf("FormatChinese: got %s, want 炮二平五", got)
	}
	mCN, err := p.ParseChinese("炮二平五")
	if err != nil || mCN != m {
		t.Fatalf("ParseChinese(炮二平五) failed: %v", err)
	}

	p.MakeMove(m)
	// Black Horse 8 advance 7: h9g7 (ICCS) == h10g8 (UCI) == 马8进7
	m2, err := ParseUCI("h10g8")
	if err != nil {
		t.Fatal(err)
	}
	if got := FormatICCS(m2); got != "h9g7" {
		t.Fatalf("FormatICCS: got %s, want h9g7", got)
	}
	if got := p.FormatChinese(m2); got != "马8进7" {
		t.Fatalf("FormatChinese: got %s, want 马8进7", got)
	}
	m2CN, err := p.ParseChinese("馬8進7") // traditional chars normalization
	if err != nil || m2CN != m2 {
		t.Fatalf("ParseChinese(馬8進7) failed: %v", err)
	}
}

func TestIncrementalHashConsistency(t *testing.T) {
	rng := rand.New(rand.NewSource(42))
	p := NewPosition()
	var buf [MaxMoves]Move

	for game := 0; game < 20; game++ {
		p.Reset()
		for ply := 0; ply < 80; ply++ {
			n := p.GenerateLegalMoves(&buf)
			if n == 0 {
				break
			}
			m := buf[rng.Intn(n)]
			p.MakeMoveFast(m)
			if p.Hash != p.computeHash() {
				t.Fatalf("hash mismatch at game %d ply %d", game, ply)
			}
		}
		for p.Ply() > 0 {
			p.UnmakeMove()
			if p.Hash != p.computeHash() {
				t.Fatalf("hash mismatch during unmake in game %d", game)
			}
		}
		if p.FEN() != StandardStartFEN {
			t.Fatalf("board not restored to startpos after unmaking all moves")
		}
	}
}

func BenchmarkPerft3(b *testing.B) {
	p := NewPosition()
	for i := 0; i < b.N; i++ {
		if p.Perft(3) != 79666 {
			b.Fatal("wrong perft")
		}
	}
}

func BenchmarkLegalMoveGen(b *testing.B) {
	p := NewPosition()
	var buf [MaxMoves]Move
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = p.GenerateLegalMoves(&buf)
	}
}

func BenchmarkRandomPlayout(b *testing.B) {
	rng := rand.New(rand.NewSource(12345))
	p := NewPosition()
	var buf [MaxMoves]Move
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		p.Reset()
		for ply := 0; ply < 200; ply++ {
			n := p.GenerateLegalMoves(&buf)
			if n == 0 {
				break
			}
			p.MakeMoveFast(buf[rng.Intn(n)])
			if p.HalfMove >= 120 || (p.AttackCount[Red] == 0 && p.AttackCount[Black] == 0) {
				break
			}
		}
	}
}
