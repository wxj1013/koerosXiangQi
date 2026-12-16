package engine

// Observation tensor encoding for neural network training (AlphaZero / KataGo / RL).
//
// Canonical observation planes (16 x 10 x 9 = 1440 float32 / uint8 values):
//   Planes 0..6:   Current player's pieces (K, A, B, N, R, C, P)
//   Planes 7..13:  Opponent's pieces       (K, A, B, N, R, C, P)
//   Plane  14:     Normalized halfmove clock (HalfMove / HalfMoveLimit, clipped to [0, 1])
//   Plane  15:     Color plane (all 1.0 if Red to move, all 0.0 if Black to move)
//
// When canonical=true and SideToMove==Black, squares are rotated 180 degrees
// (sq -> 89 - sq) so the current player ALWAYS plays upward from rank 0 to rank 9,
// matching ActionID of Move.Flip180().

const (
	ObsChannels = 16
	ObsSize     = ObsChannels * NumRanks * NumFiles // 1440
)

// EncodeObservation writes the (16, 10, 9) float32 tensor into dst (must have len >= ObsSize).
// If canonical is true, the board is always oriented from SideToMove's perspective.
func (p *Position) EncodeObservation(dst []float32, canonical bool) {
	for i := 0; i < ObsSize; i++ {
		dst[i] = 0
	}

	flip := canonical && p.SideToMove == Black
	myColor := p.SideToMove

	for sq := 0; sq < NumSquares; sq++ {
		pc := p.Squares[sq]
		if pc == Empty {
			continue
		}
		outSq := sq
		if flip {
			outSq = FlipSquare180(sq)
		}

		plane := int(pc.Type()) - 1 // 0..6
		if canonical {
			if pc.Color() != myColor {
				plane += 7
			}
		} else {
			if pc.Color() == Black {
				plane += 7
			}
		}
		dst[plane*NumSquares+outSq] = 1.0
	}

	// Plane 14: halfmove clock progress
	hmVal := float32(0)
	if p.HalfMoveLimit > 0 {
		hmVal = float32(p.HalfMove) / float32(p.HalfMoveLimit)
		if hmVal > 1.0 {
			hmVal = 1.0
		}
	}
	base14 := 14 * NumSquares
	for sq := 0; sq < NumSquares; sq++ {
		dst[base14+sq] = hmVal
	}

	// Plane 15: side to move indicator (1.0 for Red, 0.0 for Black)
	if p.SideToMove == Red {
		base15 := 15 * NumSquares
		for sq := 0; sq < NumSquares; sq++ {
			dst[base15+sq] = 1.0
		}
	}
}

// EncodeLegalActionMask writes a binary legal-action mask (len >= NumActions(), i.e. 2086)
// into dst (1 = legal, 0 = illegal). If canonical is true and SideToMove==Black,
// action IDs correspond to moves rotated 180 degrees.
// Returns the number of legal moves.
func (p *Position) EncodeLegalActionMask(dst []uint8, canonical bool) int {
	numA := NumActions()
	for i := 0; i < numA; i++ {
		dst[i] = 0
	}
	var buf [MaxMoves]Move
	n := p.GenerateLegalMoves(&buf)
	flip := canonical && p.SideToMove == Black
	for i := 0; i < n; i++ {
		m := buf[i]
		if flip {
			m = m.Flip180()
		}
		id := MoveToActionID(m)
		if id >= 0 {
			dst[id] = 1
		}
	}
	return n
}

// CanonicalActionToMove converts a canonical action ID back to a real board Move
// given the current SideToMove.
func (p *Position) CanonicalActionToMove(actionID int, canonical bool) (Move, bool) {
	m, ok := ActionIDToMove(actionID)
	if !ok {
		return NoMove, false
	}
	if canonical && p.SideToMove == Black {
		m = m.Flip180()
	}
	return m, true
}
