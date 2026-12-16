package engine

// pawnHasCrossedRiver reports whether a pawn on sq has crossed the river
// (and is therefore a valid chase victim under Asian-style rules).
func pawnHasCrossedRiver(pc Piece, sq int) bool {
	r := RankOf(sq)
	if pc.Color() == Red {
		return r >= 5
	}
	return r <= 4
}

// pieceAttacksSquare reports whether the piece on from can capture/move to to
// given the current occupancy (to may be empty or occupied).
func (p *Position) pieceAttacksSquare(from, to int) bool {
	if from == to || from < 0 || to < 0 {
		return false
	}
	pc := p.Squares[from]
	if pc == Empty {
		return false
	}
	pt := pc.Type()
	side := pc.Color()

	switch pt {
	case King:
		km := &kingMoves[side][from]
		for i := int8(0); i < km.n; i++ {
			if int(km.sq[i]) == to {
				return true
			}
		}
	case Advisor:
		am := &advisorMoves[side][from]
		for i := int8(0); i < am.n; i++ {
			if int(am.sq[i]) == to {
				return true
			}
		}
	case Elephant:
		em := &elephantMoves[side][from]
		for i := int8(0); i < em.n; i++ {
			item := em.items[i]
			if int(item.to) == to && p.Squares[item.eye] == Empty {
				return true
			}
		}
	case Horse:
		hm := &knightMoves[from]
		for i := int8(0); i < hm.n; i++ {
			item := hm.items[i]
			if int(item.to) == to && p.Squares[item.leg] == Empty {
				return true
			}
		}
	case Rook:
		ff, fr := FileOf(from), RankOf(from)
		tf, tr := FileOf(to), RankOf(to)
		if ff != tf && fr != tr {
			return false
		}
		d := -1
		switch {
		case tr > fr:
			d = 0
		case tr < fr:
			d = 1
		case tf > ff:
			d = 2
		case tf < ff:
			d = 3
		}
		ray := &orthoRays[from][d]
		n := int(ray.n)
		for i := 0; i < n; i++ {
			sq := int(ray.sq[i])
			if sq == to {
				return true
			}
			if p.Squares[sq] != Empty {
				return false
			}
		}
	case Cannon:
		ff, fr := FileOf(from), RankOf(from)
		tf, tr := FileOf(to), RankOf(to)
		if ff != tf && fr != tr {
			return false
		}
		d := -1
		switch {
		case tr > fr:
			d = 0
		case tr < fr:
			d = 1
		case tf > ff:
			d = 2
		case tf < ff:
			d = 3
		}
		ray := &orthoRays[from][d]
		n := int(ray.n)
		screens := 0
		for i := 0; i < n; i++ {
			sq := int(ray.sq[i])
			occ := p.Squares[sq] != Empty
			if sq == to {
				// Cannon captures only with exactly one screen.
				return screens == 1 && occ
			}
			if occ {
				screens++
				if screens > 1 {
					return false
				}
			}
		}
	case Pawn:
		pm := &pawnMoves[side][from]
		for i := int8(0); i < pm.n; i++ {
			if int(pm.sq[i]) == to {
				return true
			}
		}
	}
	return false
}

// hasSafeRecapture reports whether side can legally capture on sq
// (king remains safe after the recapture).
func (p *Position) hasSafeRecapture(sq int, side Color) bool {
	var minPiece, maxPiece Piece
	if side == Red {
		minPiece, maxPiece = RedKing, RedPawn
	} else {
		minPiece, maxPiece = BlackKing, BlackPawn
	}
	for from := 0; from < NumSquares; from++ {
		pc := p.Squares[from]
		if pc < minPiece || pc > maxPiece {
			continue
		}
		if !p.pieceAttacksSquare(from, sq) {
			continue
		}
		m := NewMove(from, sq)
		p.MakeMoveUnchecked(m)
		safe := !p.IsInCheck(side)
		p.UnmakeMove()
		if safe {
			return true
		}
	}
	return false
}

// isChaseWorthyCapture reports whether capturing victim on to with the piece on
// from counts as a chase threat (Asian-style simplifications used by this engine):
//   - King and Pawn never chase
//   - King is never a chase victim (that is check)
//   - Uncrossed pawns are never chase victims
//   - Horse/Cannon attacking a Rook always count
//   - Otherwise: chase iff the victim has no safe recapture on to
func (p *Position) isChaseWorthyCapture(from, to int) bool {
	attacker := p.Squares[from]
	victim := p.Squares[to]
	if attacker == Empty || victim == Empty {
		return false
	}
	if attacker.Color() == victim.Color() {
		return false
	}
	at := attacker.Type()
	vt := victim.Type()
	if at == King || at == Pawn || vt == King {
		return false
	}
	if vt == Pawn && !pawnHasCrossedRiver(victim, to) {
		return false
	}
	if !p.pieceAttacksSquare(from, to) {
		return false
	}

	// HxR / CxR: always treated as chase candidates (material-winning class).
	if vt == Rook && (at == Horse || at == Cannon) {
		return true
	}

	// Equal major-piece exchanges that can be reversed are not chases.
	if at == vt && (at == Rook || at == Cannon || at == Horse) {
		if p.pieceAttacksSquare(to, from) {
			// Verify reverse capture is king-safe for the defender.
			m := NewMove(to, from)
			def := victim.Color()
			p.MakeMoveUnchecked(m)
			ok := !p.IsInCheck(def)
			p.UnmakeMove()
			if ok {
				return false
			}
		}
	}

	// Simulate the capture; chase if defender cannot safely recapture.
	cap := NewMove(from, to)
	attackerSide := attacker.Color()
	p.MakeMoveUnchecked(cap)
	legalCap := !p.IsInCheck(attackerSide)
	canRecapture := false
	if legalCap {
		canRecapture = p.hasSafeRecapture(to, attackerSide.Opponent())
	}
	p.UnmakeMove()
	if !legalCap {
		return false
	}
	return !canRecapture
}

// MovedPieceGivesChase reports whether the piece that just landed on to
// (side to move is already the opponent) creates a chase threat.
// Checks and discovered-only threats from other pieces are out of scope;
// this matches the engine's simplified perpetual-check style.
func (p *Position) MovedPieceGivesChase(to int) bool {
	mover := p.SideToMove.Opponent()
	if p.IsInCheck(p.SideToMove) {
		return false
	}
	pc := p.Squares[to]
	if pc == Empty || pc.Color() != mover {
		return false
	}
	var minV, maxV Piece
	if mover == Red {
		minV, maxV = BlackKing, BlackPawn
	} else {
		minV, maxV = RedKing, RedPawn
	}
	for vic := 0; vic < NumSquares; vic++ {
		v := p.Squares[vic]
		if v < minV || v > maxV {
			continue
		}
		if p.isChaseWorthyCapture(to, vic) {
			return true
		}
	}
	return false
}
