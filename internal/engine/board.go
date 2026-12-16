package engine

import (
	"fmt"
	"strconv"
	"strings"
)

// UndoEntry stores minimal state needed to reverse a move and detect repetitions.
type UndoEntry struct {
	Move         Move
	Captured     Piece
	PrevHalfMove uint16
	PrevHash     uint64
	GaveCheck    bool
	GaveChase    bool
}

// Position represents a complete Xiangqi game state.
type Position struct {
	Squares       [NumSquares]Piece
	SideToMove    Color
	KingSq        [2]int8
	AttackCount   [2]uint8 // count of R, C, N, P per color
	HalfMove      uint16
	FullMove      uint16
	Hash          uint64
	InitialHash   uint64
	InitialFEN    string
	HalfMoveLimit uint16 // default 120 (60 full moves without capture); 0 disables
	History       []UndoEntry
}

// NewPosition returns a Position initialized to the standard Xiangqi starting position.
func NewPosition() *Position {
	p, err := NewPositionFromFEN(StandardStartFEN)
	if err != nil {
		panic(err)
	}
	return p
}

// NewPositionFromFEN parses a Xiangqi FEN string and returns a new Position.
func NewPositionFromFEN(fen string) (*Position, error) {
	p := &Position{
		HalfMoveLimit: DefaultHalfMoveLimit,
		History:       make([]UndoEntry, 0, 256),
	}
	if err := p.SetFEN(fen); err != nil {
		return nil, err
	}
	return p, nil
}

// Clone returns a deep copy of the Position.
func (p *Position) Clone() *Position {
	cp := *p
	cp.History = make([]UndoEntry, len(p.History), cap(p.History))
	copy(cp.History, p.History)
	return &cp
}

// Reset restores the standard starting position while preserving configuration.
func (p *Position) Reset() {
	limit := p.HalfMoveLimit
	_ = p.SetFEN(StandardStartFEN)
	p.HalfMoveLimit = limit
}

// SetFEN resets the position from a Xiangqi FEN string.
// Accepts both "w" and "r" for Red to move, and optional clock fields.
func (p *Position) SetFEN(fen string) error {
	fen = strings.TrimSpace(fen)
	fields := strings.Fields(fen)
	if len(fields) < 2 {
		return fmt.Errorf("invalid FEN: expected at least 2 fields, got %d", len(fields))
	}

	var sqs [NumSquares]Piece
	kingSq := [2]int8{NoSquare, NoSquare}
	var attackCount [2]uint8

	ranks := strings.Split(fields[0], "/")
	if len(ranks) != NumRanks {
		return fmt.Errorf("invalid FEN: expected %d ranks, got %d", NumRanks, len(ranks))
	}

	// FEN starts from rank 9 (top / Black baseline) down to rank 0 (bottom / Red baseline).
	for i, rankStr := range ranks {
		rank := NumRanks - 1 - i
		file := 0
		for j := 0; j < len(rankStr); j++ {
			ch := rankStr[j]
			if ch >= '1' && ch <= '9' {
				file += int(ch - '0')
				if file > NumFiles {
					return fmt.Errorf("invalid FEN: rank %d overflows 9 files", rank)
				}
				continue
			}
			pc, ok := PieceFromFENChar(ch)
			if !ok {
				return fmt.Errorf("invalid FEN: unknown piece char %q", ch)
			}
			if file >= NumFiles {
				return fmt.Errorf("invalid FEN: rank %d exceeds 9 files", rank)
			}
			sq := Square(file, rank)
			sqs[sq] = pc
			if pc == RedKing {
				kingSq[Red] = int8(sq)
			} else if pc == BlackKing {
				kingSq[Black] = int8(sq)
			}
			if pc.IsAttacking() {
				attackCount[pc.Color()]++
			}
			file++
		}
		if file != NumFiles {
			return fmt.Errorf("invalid FEN: rank %d has %d files, expected %d", rank, file, NumFiles)
		}
	}

	if kingSq[Red] == NoSquare || kingSq[Black] == NoSquare {
		return fmt.Errorf("invalid FEN: missing king(s)")
	}

	var side Color
	switch strings.ToLower(fields[1]) {
	case "w", "r":
		side = Red
	case "b":
		side = Black
	default:
		return fmt.Errorf("invalid FEN: invalid side to move %q", fields[1])
	}

	halfMove := uint16(0)
	fullMove := uint16(1)
	if len(fields) >= 5 {
		if v, err := strconv.Atoi(fields[4]); err == nil && v >= 0 {
			halfMove = uint16(v)
		}
	}
	if len(fields) >= 6 {
		if v, err := strconv.Atoi(fields[5]); err == nil && v >= 1 {
			fullMove = uint16(v)
		}
	}

	p.Squares = sqs
	p.SideToMove = side
	p.KingSq = kingSq
	p.AttackCount = attackCount
	p.HalfMove = halfMove
	p.FullMove = fullMove
	p.Hash = p.computeHash()
	p.InitialHash = p.Hash
	p.History = p.History[:0]
	p.InitialFEN = p.FEN()
	return nil
}

// FEN returns the canonical Xiangqi FEN string for the current position.
func (p *Position) FEN() string {
	var sb strings.Builder
	sb.Grow(96)
	for rank := NumRanks - 1; rank >= 0; rank-- {
		empty := 0
		for file := 0; file < NumFiles; file++ {
			pc := p.Squares[Square(file, rank)]
			if pc == Empty {
				empty++
			} else {
				if empty > 0 {
					sb.WriteByte(byte('0' + empty))
					empty = 0
				}
				sb.WriteByte(pc.FENChar())
			}
		}
		if empty > 0 {
			sb.WriteByte(byte('0' + empty))
		}
		if rank > 0 {
			sb.WriteByte('/')
		}
	}
	if p.SideToMove == Red {
		sb.WriteString(" w - - ")
	} else {
		sb.WriteString(" b - - ")
	}
	sb.WriteString(strconv.Itoa(int(p.HalfMove)))
	sb.WriteByte(' ')
	sb.WriteString(strconv.Itoa(int(p.FullMove)))
	return sb.String()
}

func (p *Position) computeHash() uint64 {
	var h uint64
	for sq := 0; sq < NumSquares; sq++ {
		if pc := p.Squares[sq]; pc != Empty {
			h ^= zobristPiece[pc][sq]
		}
	}
	if p.SideToMove == Black {
		h ^= zobristBlack
	}
	return h
}

// Ply returns the number of half-moves made since the initial position.
func (p *Position) Ply() int {
	return len(p.History)
}

// MakeMoveUnchecked applies a move without checking legality or recording GaveCheck.
// Designed for zero-overhead search, perft, and internal legality filtering.
func (p *Position) MakeMoveUnchecked(m Move) {
	from := m.From()
	to := m.To()
	moved := p.Squares[from]
	captured := p.Squares[to]

	entry := UndoEntry{
		Move:         m,
		Captured:     captured,
		PrevHalfMove: p.HalfMove,
		PrevHash:     p.Hash,
	}
	p.History = append(p.History, entry)

	h := p.Hash ^ zobristPiece[moved][from] ^ zobristPiece[moved][to] ^ zobristBlack
	if captured != Empty {
		h ^= zobristPiece[captured][to]
		if captured.IsAttacking() {
			p.AttackCount[captured.Color()]--
		}
		p.HalfMove = 0
	} else {
		p.HalfMove++
	}

	p.Squares[from] = Empty
	p.Squares[to] = moved
	if moved == RedKing {
		p.KingSq[Red] = int8(to)
	} else if moved == BlackKing {
		p.KingSq[Black] = int8(to)
	}

	if p.SideToMove == Black {
		p.FullMove++
	}
	p.SideToMove = p.SideToMove.Opponent()
	p.Hash = h
}

// UnmakeMove reverses the most recent move in O(1) time.
func (p *Position) UnmakeMove() bool {
	n := len(p.History)
	if n == 0 {
		return false
	}
	entry := p.History[n-1]
	p.History = p.History[:n-1]

	p.SideToMove = p.SideToMove.Opponent()
	if p.SideToMove == Black {
		p.FullMove--
	}

	from := entry.Move.From()
	to := entry.Move.To()
	moved := p.Squares[to]
	captured := entry.Captured

	p.Squares[from] = moved
	p.Squares[to] = captured
	if moved == RedKing {
		p.KingSq[Red] = int8(from)
	} else if moved == BlackKing {
		p.KingSq[Black] = int8(from)
	}
	if captured != Empty && captured.IsAttacking() {
		p.AttackCount[captured.Color()]++
	}

	p.HalfMove = entry.PrevHalfMove
	p.Hash = entry.PrevHash
	return true
}

// recordMoveFlags fills GaveCheck / GaveChase on the latest history entry.
// Must be called immediately after MakeMoveUnchecked.
func (p *Position) recordMoveFlags() {
	i := len(p.History) - 1
	gaveCheck := p.IsInCheck(p.SideToMove)
	p.History[i].GaveCheck = gaveCheck
	if gaveCheck {
		p.History[i].GaveChase = false
		return
	}
	p.History[i].GaveChase = p.MovedPieceGivesChase(p.History[i].Move.To())
}

// MakeMove validates that m is legal in the current position, applies it,
// and records check/chase flags for perpetual adjudication.
func (p *Position) MakeMove(m Move) bool {
	if !p.IsLegalMove(m) {
		return false
	}
	p.MakeMoveUnchecked(m)
	p.recordMoveFlags()
	return true
}

// MakeMoveFast assumes m has already been verified as legal (e.g., chosen from GenerateLegalMoves),
// applies it, and records check/chase flags for repetition rules.
func (p *Position) MakeMoveFast(m Move) {
	p.MakeMoveUnchecked(m)
	p.recordMoveFlags()
}

// IsLegalMove checks whether m is a legal move in the current position.
func (p *Position) IsLegalMove(m Move) bool {
	var buf [MaxMoves]Move
	n := p.GenerateLegalMoves(&buf)
	for i := 0; i < n; i++ {
		if buf[i] == m {
			return true
		}
	}
	return false
}

// RepetitionCount returns how many times the current position (hash) has occurred
// since the last irreversible capture (including the current position).
func (p *Position) RepetitionCount() int {
	count := 1
	n := len(p.History)
	// Same side to move can only occur at even ply distances.
	for i := n - 2; i >= 0; i -= 2 {
		if p.History[i].Captured != Empty || p.History[i+1].Captured != Empty {
			break
		}
		if p.History[i].PrevHash == p.Hash {
			count++
		}
	}
	return count
}

// CheckRepetition evaluates 3-fold repetition with Xiangqi perpetual
// check / chase adjudication. Returns (status, triggered).
func (p *Position) CheckRepetition() (Status, bool) {
	n := len(p.History)
	if n < 4 {
		return Status{}, false
	}

	count := 1
	lastMatchIdx := -1
	for i := n - 2; i >= 0; i -= 2 {
		if p.History[i].Captured != Empty || p.History[i+1].Captured != Empty {
			break
		}
		if p.History[i].PrevHash == p.Hash {
			count++
			if lastMatchIdx == -1 {
				lastMatchIdx = i
			}
			if count >= 3 {
				break
			}
		}
	}

	if count < 3 {
		return Status{}, false
	}

	// Inspect the most recent repetition cycle [lastMatchIdx .. n-1].
	// Mover who just played move (n-1) is p.SideToMove.Opponent().
	mover := p.SideToMove.Opponent()
	other := p.SideToMove

	moverAllCheck := true
	otherAllCheck := true
	moverAllChase := true
	otherAllChase := true
	for k := n - 1; k >= lastMatchIdx; k-- {
		// Moves at distance 0, 2, 4... from (n-1) belong to mover;
		// moves at distance 1, 3, 5... belong to other.
		if (n-1-k)%2 == 0 {
			if !p.History[k].GaveCheck {
				moverAllCheck = false
			}
			if !p.History[k].GaveChase {
				moverAllChase = false
			}
		} else {
			if !p.History[k].GaveCheck {
				otherAllCheck = false
			}
			if !p.History[k].GaveChase {
				otherAllChase = false
			}
		}
	}

	loss := func(loser Color, term Termination) Status {
		if loser == Red {
			return Status{Result: ResultBlackWin, Termination: term}
		}
		return Status{Result: ResultRedWin, Termination: term}
	}

	// Perpetual check (长将) takes priority over chase.
	if moverAllCheck && !otherAllCheck {
		return loss(mover, TermPerpetualCheckLoss), true
	}
	if otherAllCheck && !moverAllCheck {
		return loss(other, TermPerpetualCheckLoss), true
	}

	// Perpetual chase (长捉): chasing side loses when only one side chased.
	if moverAllChase && !otherAllChase {
		return loss(mover, TermPerpetualChaseLoss), true
	}
	if otherAllChase && !moverAllChase {
		return loss(other, TermPerpetualChaseLoss), true
	}

	return Status{Result: ResultDraw, Termination: TermRepetitionDraw}, true
}

// repetitionSelfLoss reports whether the side that just moved would lose
// under CheckRepetition (perpetual check / chase). Position must already
// include that move with flags recorded.
func (p *Position) repetitionSelfLoss() bool {
	st, ok := p.CheckRepetition()
	if !ok {
		return false
	}
	if st.Termination != TermPerpetualCheckLoss && st.Termination != TermPerpetualChaseLoss {
		return false
	}
	mover := p.SideToMove.Opponent()
	if mover == Red {
		return st.Result == ResultBlackWin
	}
	return st.Result == ResultRedWin
}

// GameStatus evaluates whether the current position is terminal and returns its Status.
// Checks in priority order:
//  1. No legal moves => Checkmate (if in check) or Stalemate (both lose in Xiangqi!)
//  2. Repetition / Perpetual Check / Perpetual Chase (3-fold)
//  3. Insufficient attacking material (neither side has R/C/N/P)
//  4. Halfmove clock limit (default 120 plies / 60 full moves without capture)
//
// Note: moves that would complete a self-losing perpetual are filtered out of
// GenerateLegalMoves / IsLegalMove, so normal play never reaches step 2 for the
// losing side's completing move. Step 2 still handles draws and cases where the
// opponent is the perpetual offender.
func (p *Position) GameStatus() Status {
	if !p.HasLegalMove() {
		winner := ResultRedWin
		if p.SideToMove == Red {
			winner = ResultBlackWin
		}
		if p.IsInCheck(p.SideToMove) {
			return Status{Result: winner, Termination: TermCheckmate}
		}
		return Status{Result: winner, Termination: TermStalemate}
	}

	if st, ok := p.CheckRepetition(); ok {
		return st
	}

	if p.AttackCount[Red] == 0 && p.AttackCount[Black] == 0 {
		return Status{Result: ResultDraw, Termination: TermInsufficientMaterial}
	}

	if p.HalfMoveLimit > 0 && p.HalfMove >= p.HalfMoveLimit {
		return Status{Result: ResultDraw, Termination: TermHalfMoveLimitDraw}
	}

	return Status{Result: ResultOngoing, Termination: TermOngoing}
}
