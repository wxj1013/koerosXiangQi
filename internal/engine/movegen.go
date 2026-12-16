package engine

// IsInCheck reports whether the king of `side` is attacked by the opponent,
// including the Xiangqi "Flying General" (将帅照面) rule.
func (p *Position) IsInCheck(side Color) bool {
	ksq := int(p.KingSq[side])
	if ksq < 0 {
		return false
	}

	opp := side.Opponent()
	oppKing := MakePiece(opp, King)
	oppRook := MakePiece(opp, Rook)
	oppCannon := MakePiece(opp, Cannon)
	oppHorse := MakePiece(opp, Horse)
	oppPawn := MakePiece(opp, Pawn)

	// 1. Check orthogonal rays from our king:
	//    - First piece seen: if enemy Rook or enemy King (on vertical file), we are in check!
	//    - Second piece seen (jumping over 1 screen): if enemy Cannon, we are in check!
	for d := 0; d < 4; d++ {
		ray := &orthoRays[ksq][d]
		n := int(ray.n)
		i := 0
		// Scan for first piece along ray
		for ; i < n; i++ {
			pc := p.Squares[ray.sq[i]]
			if pc != Empty {
				if pc == oppRook || (d < 2 && pc == oppKing) {
					return true
				}
				i++
				break
			}
		}
		// Scan for enemy Cannon behind the first screen piece
		for ; i < n; i++ {
			pc := p.Squares[ray.sq[i]]
			if pc != Empty {
				if pc == oppCannon {
					return true
				}
				break
			}
		}
	}

	// 2. Check enemy Knights (with unblocked leg square)
	ka := &knightAttackers[ksq]
	for i := int8(0); i < ka.n; i++ {
		item := ka.items[i]
		if p.Squares[item.to] == oppHorse && p.Squares[item.leg] == Empty {
			return true
		}
	}

	// 3. Check enemy Pawns
	pa := &enemyPawnAttackers[side][ksq]
	for i := int8(0); i < pa.n; i++ {
		if p.Squares[pa.sq[i]] == oppPawn {
			return true
		}
	}

	return false
}

// GeneratePseudoLegalMoves writes all pseudo-legal moves for SideToMove into buf
// and returns the count. Zero heap allocations.
func (p *Position) GeneratePseudoLegalMoves(buf *[MaxMoves]Move) int {
	side := p.SideToMove
	count := 0

	var minPiece, maxPiece Piece
	if side == Red {
		minPiece, maxPiece = RedKing, RedPawn
	} else {
		minPiece, maxPiece = BlackKing, BlackPawn
	}

	for sq := 0; sq < NumSquares; sq++ {
		pc := p.Squares[sq]
		if pc < minPiece || pc > maxPiece {
			continue
		}

		pt := pc.Type()
		switch pt {
		case King:
			km := &kingMoves[side][sq]
			for i := int8(0); i < km.n; i++ {
				to := int(km.sq[i])
				dst := p.Squares[to]
				if dst == Empty || dst < minPiece || dst > maxPiece {
					buf[count] = NewMove(sq, to)
					count++
				}
			}

		case Advisor:
			am := &advisorMoves[side][sq]
			for i := int8(0); i < am.n; i++ {
				to := int(am.sq[i])
				dst := p.Squares[to]
				if dst == Empty || dst < minPiece || dst > maxPiece {
					buf[count] = NewMove(sq, to)
					count++
				}
			}

		case Elephant:
			em := &elephantMoves[side][sq]
			for i := int8(0); i < em.n; i++ {
				item := em.items[i]
				if p.Squares[item.eye] != Empty {
					continue
				}
				to := int(item.to)
				dst := p.Squares[to]
				if dst == Empty || dst < minPiece || dst > maxPiece {
					buf[count] = NewMove(sq, to)
					count++
				}
			}

		case Horse:
			hm := &knightMoves[sq]
			for i := int8(0); i < hm.n; i++ {
				item := hm.items[i]
				if p.Squares[item.leg] != Empty {
					continue
				}
				to := int(item.to)
				dst := p.Squares[to]
				if dst == Empty || dst < minPiece || dst > maxPiece {
					buf[count] = NewMove(sq, to)
					count++
				}
			}

		case Rook:
			for d := 0; d < 4; d++ {
				ray := &orthoRays[sq][d]
				n := int(ray.n)
				for i := 0; i < n; i++ {
					to := int(ray.sq[i])
					dst := p.Squares[to]
					if dst == Empty {
						buf[count] = NewMove(sq, to)
						count++
					} else {
						if dst < minPiece || dst > maxPiece {
							buf[count] = NewMove(sq, to)
							count++
						}
						break
					}
				}
			}

		case Cannon:
			for d := 0; d < 4; d++ {
				ray := &orthoRays[sq][d]
				n := int(ray.n)
				i := 0
				// Non-capture slides until first screen piece
				for ; i < n; i++ {
					to := int(ray.sq[i])
					if p.Squares[to] == Empty {
						buf[count] = NewMove(sq, to)
						count++
					} else {
						i++
						break
					}
				}
				// Capture first piece after screen if it is an enemy
				for ; i < n; i++ {
					to := int(ray.sq[i])
					dst := p.Squares[to]
					if dst != Empty {
						if dst < minPiece || dst > maxPiece {
							buf[count] = NewMove(sq, to)
							count++
						}
						break
					}
				}
			}

		case Pawn:
			pm := &pawnMoves[side][sq]
			for i := int8(0); i < pm.n; i++ {
				to := int(pm.sq[i])
				dst := p.Squares[to]
				if dst == Empty || dst < minPiece || dst > maxPiece {
					buf[count] = NewMove(sq, to)
					count++
				}
			}
		}
	}
	return count
}

// isStrictlyLegalUnchecked reports whether the move just applied with
// MakeMoveUnchecked is legal for mover: king safe, and does not complete a
// self-losing perpetual (长将 / 长捉). Records temporary history flags.
func (p *Position) isStrictlyLegalUnchecked(mover Color) bool {
	if p.IsInCheck(mover) {
		return false
	}
	p.recordMoveFlags()
	if p.repetitionSelfLoss() {
		return false
	}
	return true
}

// GenerateLegalMoves writes all strictly legal moves for SideToMove into buf
// and returns the count. Zero heap allocations.
// Filters 送将 (leaves own king in check) and completing self-loss perpetuals
// (长将 / 长捉) so those moves cannot be played.
func (p *Position) GenerateLegalMoves(buf *[MaxMoves]Move) int {
	var pseudo [MaxMoves]Move
	n := p.GeneratePseudoLegalMoves(&pseudo)
	mover := p.SideToMove
	legal := 0
	for i := 0; i < n; i++ {
		m := pseudo[i]
		p.MakeMoveUnchecked(m)
		if p.isStrictlyLegalUnchecked(mover) {
			buf[legal] = m
			legal++
		}
		p.UnmakeMove()
	}
	return legal
}

// LegalMoves returns a freshly allocated slice of legal moves (convenience helper).
func (p *Position) LegalMoves() []Move {
	var buf [MaxMoves]Move
	n := p.GenerateLegalMoves(&buf)
	out := make([]Move, n)
	copy(out, buf[:n])
	return out
}

// HasLegalMove returns true as soon as at least one legal move exists.
func (p *Position) HasLegalMove() bool {
	var pseudo [MaxMoves]Move
	n := p.GeneratePseudoLegalMoves(&pseudo)
	mover := p.SideToMove
	for i := 0; i < n; i++ {
		p.MakeMoveUnchecked(pseudo[i])
		ok := p.isStrictlyLegalUnchecked(mover)
		p.UnmakeMove()
		if ok {
			return true
		}
	}
	return false
}

// Perft counts the number of leaf nodes at the given depth (used for correctness testing & benchmarking).
func (p *Position) Perft(depth int) uint64 {
	if depth <= 0 {
		return 1
	}
	var buf [MaxMoves]Move
	n := p.GenerateLegalMoves(&buf)
	if depth == 1 {
		return uint64(n)
	}
	var nodes uint64
	for i := 0; i < n; i++ {
		p.MakeMoveUnchecked(buf[i])
		nodes += p.Perft(depth - 1)
		p.UnmakeMove()
	}
	return nodes
}
