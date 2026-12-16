package engine

// Precomputed lookup tables for ultra-fast, zero-allocation move generation,
// check detection, Zobrist hashing, and canonical neural-network action space.

type knightTarget struct {
	to  int8
	leg int8
}

type elephantTarget struct {
	to  int8
	eye int8
}

type sqList struct {
	sq [4]int8
	n  int8
}

type knightList struct {
	items [8]knightTarget
	n     int8
}

type elephantList struct {
	items [4]elephantTarget
	n     int8
}

type rayList struct {
	sq [9]int8
	n  int8
}

var (
	// King orthogonal moves restricted to own palace (indexed by [color][sq]).
	kingMoves [2][NumSquares]sqList

	// Advisor diagonal moves restricted to own palace (indexed by [color][sq]).
	advisorMoves [2][NumSquares]sqList

	// Elephant moves restricted to own side of the river (indexed by [color][sq]).
	elephantMoves [2][NumSquares]elephantList

	// Knight moves and their blocking leg square (color-independent).
	knightMoves [NumSquares]knightList

	// Reverse knight attack table: from a target square, which knight squares
	// can attack it and which leg square must be empty.
	knightAttackers [NumSquares]knightList

	// Pawn moves (indexed by [color][sq]).
	pawnMoves [2][NumSquares]sqList

	// Reverse pawn attack table: from a king square of `color`, which squares
	// could hold an ENEMY pawn attacking that king square.
	enemyPawnAttackers [2][NumSquares]sqList

	// Orthogonal rays from each square in 4 directions:
	// 0 = Up (+rank), 1 = Down (-rank), 2 = Right (+file), 3 = Left (-file).
	orthoRays [NumSquares][4]rayList

	// Zobrist hash keys (deterministic PRNG for reproducibility across runs/machines).
	zobristPiece [NumPieceValues][NumSquares]uint64
	zobristBlack uint64

	// Canonical Action Space: all geometrically valid (from, to) moves in Xiangqi.
	// ActionToMove[id] -> Move, MoveToAction[from*90+to] -> id (or -1 if invalid).
	ActionToMove []Move
	MoveToAction [NumSquares * NumSquares]int16
)

func init() {
	initMoveTables()
	initZobrist()
	initActionSpace()
}

func inBoard(f, r int) bool {
	return f >= 0 && f < NumFiles && r >= 0 && r < NumRanks
}

func inPalace(c Color, f, r int) bool {
	if f < 3 || f > 5 {
		return false
	}
	if c == Red {
		return r >= 0 && r <= 2
	}
	return r >= 7 && r <= 9
}

func inOwnHalf(c Color, r int) bool {
	if c == Red {
		return r >= 0 && r <= 4
	}
	return r >= 5 && r <= 9
}

func initMoveTables() {
	orthoDirs := [4][2]int{{0, 1}, {0, -1}, {1, 0}, {-1, 0}}
	diagDirs := [4][2]int{{1, 1}, {1, -1}, {-1, 1}, {-1, -1}}

	// Knight offsets: {df, dr, legDf, legDr}
	knightOffsets := [8][4]int{
		{1, 2, 0, 1},
		{-1, 2, 0, 1},
		{1, -2, 0, -1},
		{-1, -2, 0, -1},
		{2, 1, 1, 0},
		{2, -1, 1, 0},
		{-2, 1, -1, 0},
		{-2, -1, -1, 0},
	}

	// Elephant offsets: {df, dr, eyeDf, eyeDr}
	elephantOffsets := [4][4]int{
		{2, 2, 1, 1},
		{2, -2, 1, -1},
		{-2, 2, -1, 1},
		{-2, -2, -1, -1},
	}

	for sq := 0; sq < NumSquares; sq++ {
		f := FileOf(sq)
		r := RankOf(sq)

		// Orthogonal rays
		for d := 0; d < 4; d++ {
			df, dr := orthoDirs[d][0], orthoDirs[d][1]
			nf, nr := f+df, r+dr
			idx := 0
			for inBoard(nf, nr) {
				orthoRays[sq][d].sq[idx] = int8(Square(nf, nr))
				idx++
				nf += df
				nr += dr
			}
			orthoRays[sq][d].n = int8(idx)
		}

		// King & Advisor moves in palace
		for _, c := range []Color{Red, Black} {
			if inPalace(c, f, r) {
				for _, d := range orthoDirs {
					nf, nr := f+d[0], r+d[1]
					if inPalace(c, nf, nr) {
						n := kingMoves[c][sq].n
						kingMoves[c][sq].sq[n] = int8(Square(nf, nr))
						kingMoves[c][sq].n = n + 1
					}
				}
				for _, d := range diagDirs {
					nf, nr := f+d[0], r+d[1]
					if inPalace(c, nf, nr) {
						n := advisorMoves[c][sq].n
						advisorMoves[c][sq].sq[n] = int8(Square(nf, nr))
						advisorMoves[c][sq].n = n + 1
					}
				}
			}

			// Elephant moves (only valid on own side of river)
			if inOwnHalf(c, r) {
				for _, e := range elephantOffsets {
					nf, nr := f+e[0], r+e[1]
					if inBoard(nf, nr) && inOwnHalf(c, nr) {
						ef, er := f+e[2], r+e[3]
						n := elephantMoves[c][sq].n
						elephantMoves[c][sq].items[n] = elephantTarget{
							to:  int8(Square(nf, nr)),
							eye: int8(Square(ef, er)),
						}
						elephantMoves[c][sq].n = n + 1
					}
				}
			}
		}

		// Knight moves & reverse attackers
		for _, k := range knightOffsets {
			nf, nr := f+k[0], r+k[1]
			if inBoard(nf, nr) {
				lf, lr := f+k[2], r+k[3]
				toSq := Square(nf, nr)
				legSq := Square(lf, lr)

				n := knightMoves[sq].n
				knightMoves[sq].items[n] = knightTarget{
					to:  int8(toSq),
					leg: int8(legSq),
				}
				knightMoves[sq].n = n + 1

				// From toSq, an enemy knight at sq attacks toSq if legSq is empty.
				rn := knightAttackers[toSq].n
				knightAttackers[toSq].items[rn] = knightTarget{
					to:  int8(sq),
					leg: int8(legSq),
				}
				knightAttackers[toSq].n = rn + 1
			}
		}

		// Red Pawn moves (forward = +1 rank; crossed river when r >= 5)
		if r < 9 {
			n := pawnMoves[Red][sq].n
			pawnMoves[Red][sq].sq[n] = int8(Square(f, r+1))
			pawnMoves[Red][sq].n = n + 1
		}
		if r >= 5 {
			if f > 0 {
				n := pawnMoves[Red][sq].n
				pawnMoves[Red][sq].sq[n] = int8(Square(f-1, r))
				pawnMoves[Red][sq].n = n + 1
			}
			if f < 8 {
				n := pawnMoves[Red][sq].n
				pawnMoves[Red][sq].sq[n] = int8(Square(f+1, r))
				pawnMoves[Red][sq].n = n + 1
			}
		}

		// Black Pawn moves (forward = -1 rank; crossed river when r <= 4)
		if r > 0 {
			n := pawnMoves[Black][sq].n
			pawnMoves[Black][sq].sq[n] = int8(Square(f, r-1))
			pawnMoves[Black][sq].n = n + 1
		}
		if r <= 4 {
			if f > 0 {
				n := pawnMoves[Black][sq].n
				pawnMoves[Black][sq].sq[n] = int8(Square(f-1, r))
				pawnMoves[Black][sq].n = n + 1
			}
			if f < 8 {
				n := pawnMoves[Black][sq].n
				pawnMoves[Black][sq].sq[n] = int8(Square(f+1, r))
				pawnMoves[Black][sq].n = n + 1
			}
		}
	}

	// Build reverse enemy pawn attackers table:
	// For each square sq, which squares could contain a Black pawn attacking Red king at sq,
	// and which squares could contain a Red pawn attacking Black king at sq.
	for sq := 0; sq < NumSquares; sq++ {
		// If a Black pawn is at sq, every target it moves to has sq as an attacker of Red.
		bp := pawnMoves[Black][sq]
		for i := int8(0); i < bp.n; i++ {
			target := int(bp.sq[i])
			n := enemyPawnAttackers[Red][target].n
			enemyPawnAttackers[Red][target].sq[n] = int8(sq)
			enemyPawnAttackers[Red][target].n = n + 1
		}
		// If a Red pawn is at sq, every target it moves to has sq as an attacker of Black.
		rp := pawnMoves[Red][sq]
		for i := int8(0); i < rp.n; i++ {
			target := int(rp.sq[i])
			n := enemyPawnAttackers[Black][target].n
			enemyPawnAttackers[Black][target].sq[n] = int8(sq)
			enemyPawnAttackers[Black][target].n = n + 1
		}
	}
}

// splitMix64 generates high-quality deterministic 64-bit Zobrist keys.
type splitMix64 struct {
	state uint64
}

func (s *splitMix64) next() uint64 {
	s.state += 0x9e3779b97f4a7c15
	z := s.state
	z = (z ^ (z >> 30)) * 0xbf58476d1ce4e5b9
	z = (z ^ (z >> 27)) * 0x94d049bb133111eb
	return z ^ (z >> 31)
}

func initZobrist() {
	rng := splitMix64{state: 0x4b6f65726f735851} // "KoerosXQ"
	for p := Piece(1); p < NumPieceValues; p++ {
		for sq := 0; sq < NumSquares; sq++ {
			zobristPiece[p][sq] = rng.next()
		}
	}
	zobristBlack = rng.next()
}

// initActionSpace builds the exact canonical set of geometrically legal Xiangqi moves.
// Total size is 2086 (compact policy output space for neural networks).
func initActionSpace() {
	for i := range MoveToAction {
		MoveToAction[i] = -1
	}

	var valid [NumSquares][NumSquares]bool

	// 1. All orthogonal moves (Rook, Cannon, King, Pawn)
	for sq := 0; sq < NumSquares; sq++ {
		f, r := FileOf(sq), RankOf(sq)
		for nf := 0; nf < NumFiles; nf++ {
			if nf != f {
				valid[sq][Square(nf, r)] = true
			}
		}
		for nr := 0; nr < NumRanks; nr++ {
			if nr != r {
				valid[sq][Square(f, nr)] = true
			}
		}
	}

	// 2. All Knight moves
	for sq := 0; sq < NumSquares; sq++ {
		km := knightMoves[sq]
		for i := int8(0); i < km.n; i++ {
			valid[sq][km.items[i].to] = true
		}
	}

	// 3. All Advisor diagonal moves (both palaces)
	// Restrict to the 5 actual advisor squares per palace:
	// Red: d0(3), f0(5), e1(13), d2(21), f2(23)
	// Black: d7(66), f7(68), e8(76), d9(84), f9(86)
	advisorSquares := []int{
		Square(3, 0), Square(5, 0), Square(4, 1), Square(3, 2), Square(5, 2),
		Square(3, 7), Square(5, 7), Square(4, 8), Square(3, 9), Square(5, 9),
	}
	for _, sq := range advisorSquares {
		c := Red
		if RankOf(sq) >= 5 {
			c = Black
		}
		am := advisorMoves[c][sq]
		for i := int8(0); i < am.n; i++ {
			valid[sq][am.sq[i]] = true
		}
	}

	// 4. All Elephant diagonal moves (only from the 7 reachable elephant squares per side)
	// Red: c0, g0, a2, e2, i2, c4, g4
	// Black: c5, g5, a7, e7, i7, c9, g9
	elephantSquares := []int{
		Square(2, 0), Square(6, 0), Square(0, 2), Square(4, 2), Square(8, 2), Square(2, 4), Square(6, 4),
		Square(2, 5), Square(6, 5), Square(0, 7), Square(4, 7), Square(8, 7), Square(2, 9), Square(6, 9),
	}
	for _, sq := range elephantSquares {
		c := Red
		if RankOf(sq) >= 5 {
			c = Black
		}
		em := elephantMoves[c][sq]
		for i := int8(0); i < em.n; i++ {
			valid[sq][em.items[i].to] = true
		}
	}

	ActionToMove = make([]Move, 0, 2086)
	for from := 0; from < NumSquares; from++ {
		for to := 0; to < NumSquares; to++ {
			if valid[from][to] {
				id := int16(len(ActionToMove))
				ActionToMove = append(ActionToMove, NewMove(from, to))
				MoveToAction[from*NumSquares+to] = id
			}
		}
	}
}

// NumActions returns the size of the canonical Xiangqi action space (2086).
func NumActions() int {
	return len(ActionToMove)
}

// MoveToActionID returns the canonical action index (0..NumActions-1), or -1 if invalid.
func MoveToActionID(m Move) int {
	from, to := m.From(), m.To()
	if from < 0 || from >= NumSquares || to < 0 || to >= NumSquares {
		return -1
	}
	return int(MoveToAction[from*NumSquares+to])
}

// ActionIDToMove converts a canonical action index back to a Move.
func ActionIDToMove(id int) (Move, bool) {
	if id < 0 || id >= len(ActionToMove) {
		return NoMove, false
	}
	return ActionToMove[id], true
}
