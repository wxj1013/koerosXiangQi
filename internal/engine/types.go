package engine

// Color represents the side to move (Red moves first in Xiangqi).
type Color uint8

const (
	Red   Color = 0
	Black Color = 1
)

// Opponent returns the opposite color.
func (c Color) Opponent() Color {
	return c ^ 1
}

// String returns "red" or "black".
func (c Color) String() string {
	if c == Red {
		return "red"
	}
	return "black"
}

// PieceType identifies the kind of piece without color.
type PieceType uint8

const (
	NoPieceType PieceType = iota
	King                  // 帅 / 将
	Advisor               // 仕 / 士
	Elephant              // 相 / 象
	Horse                 // 傌 / 馬
	Rook                  // 俥 / 車
	Cannon                // 炮 / 砲
	Pawn                  // 兵 / 卒
)

// Piece encodes both Color and PieceType in a single byte.
// 0 = Empty
// 1..7  = Red:   K, A, B, N, R, C, P
// 8..14 = Black: k, a, b, n, r, c, p
type Piece uint8

const (
	Empty Piece = 0

	RedKing     Piece = 1
	RedAdvisor  Piece = 2
	RedElephant Piece = 3
	RedHorse    Piece = 4
	RedRook     Piece = 5
	RedCannon   Piece = 6
	RedPawn     Piece = 7

	BlackKing     Piece = 8
	BlackAdvisor  Piece = 9
	BlackElephant Piece = 10
	BlackHorse    Piece = 11
	BlackRook     Piece = 12
	BlackCannon   Piece = 13
	BlackPawn     Piece = 14

	NumPieceValues = 15
)

// MakePiece creates a Piece from Color and PieceType.
func MakePiece(c Color, pt PieceType) Piece {
	if pt == NoPieceType {
		return Empty
	}
	if c == Red {
		return Piece(pt)
	}
	return Piece(pt) + 7
}

// Color returns the color of a non-empty piece.
func (p Piece) Color() Color {
	if p >= BlackKing {
		return Black
	}
	return Red
}

// Type returns the PieceType of p.
func (p Piece) Type() PieceType {
	if p == Empty {
		return NoPieceType
	}
	if p >= BlackKing {
		return PieceType(p - 7)
	}
	return PieceType(p)
}

// IsRed reports whether p is a Red piece.
func (p Piece) IsRed() bool {
	return p >= RedKing && p <= RedPawn
}

// IsBlack reports whether p is a Black piece.
func (p Piece) IsBlack() bool {
	return p >= BlackKing && p <= BlackPawn
}

// IsColor reports whether p is non-empty and belongs to color c.
func (p Piece) IsColor(c Color) bool {
	if c == Red {
		return p >= RedKing && p <= RedPawn
	}
	return p >= BlackKing && p <= BlackPawn
}

// IsAttacking reports whether p is an attacking piece (Rook, Cannon, Horse, Pawn).
func (p Piece) IsAttacking() bool {
	pt := p.Type()
	return pt >= Horse
}

// FENChar returns the standard FEN character for the piece.
func (p Piece) FENChar() byte {
	const chars = ".KABNRCPkabnrcp"
	if int(p) < len(chars) {
		return chars[p]
	}
	return '.'
}

// ChineseName returns the traditional Chinese character for the piece.
func (p Piece) ChineseName() string {
	switch p {
	case RedKing:
		return "帅"
	case RedAdvisor:
		return "仕"
	case RedElephant:
		return "相"
	case RedHorse:
		return "马"
	case RedRook:
		return "车"
	case RedCannon:
		return "炮"
	case RedPawn:
		return "兵"
	case BlackKing:
		return "将"
	case BlackAdvisor:
		return "士"
	case BlackElephant:
		return "象"
	case BlackHorse:
		return "马"
	case BlackRook:
		return "车"
	case BlackCannon:
		return "炮"
	case BlackPawn:
		return "卒"
	default:
		return ""
	}
}

// PieceFromFENChar parses a FEN character into a Piece.
// Accepts both B/b and E/e for Elephant, and both N/n and H/h for Horse.
func PieceFromFENChar(ch byte) (Piece, bool) {
	switch ch {
	case 'K':
		return RedKing, true
	case 'A':
		return RedAdvisor, true
	case 'B', 'E':
		return RedElephant, true
	case 'N', 'H':
		return RedHorse, true
	case 'R':
		return RedRook, true
	case 'C':
		return RedCannon, true
	case 'P':
		return RedPawn, true
	case 'k':
		return BlackKing, true
	case 'a':
		return BlackAdvisor, true
	case 'b', 'e':
		return BlackElephant, true
	case 'n', 'h':
		return BlackHorse, true
	case 'r':
		return BlackRook, true
	case 'c':
		return BlackCannon, true
	case 'p':
		return BlackPawn, true
	default:
		return Empty, false
	}
}

// Board dimensions.
// Square index = rank*9 + file, where:
//
//	file in [0..8] corresponds to 'a'..'i' (left to right from Red's perspective)
//	rank in [0..9] corresponds to ICCS '0'..'9' (Red bottom = 0, Black top = 9)
const (
	NumFiles   = 9
	NumRanks   = 10
	NumSquares = 90
	NoSquare   = -1
	MaxMoves   = 128
)

// Square returns the 0..89 square index for (file, rank).
func Square(file, rank int) int {
	return rank*NumFiles + file
}

// FileOf returns the file (0..8) of a square.
func FileOf(sq int) int {
	return sq % NumFiles
}

// RankOf returns the rank (0..9) of a square.
func RankOf(sq int) int {
	return sq / NumFiles
}

// FlipSquareVertical mirrors a square across the river (rank -> 9-rank, file -> 8-file)
// for 180-degree board rotation (canonical perspective for Black).
func FlipSquare180(sq int) int {
	return (NumSquares - 1) - sq
}

// Move packs from-square (bits 0..6) and to-square (bits 7..13) into uint16.
// Zero value (NoMove) represents no/null move.
type Move uint16

const NoMove Move = 0

// NewMove constructs a Move from source and destination squares (0..89).
func NewMove(from, to int) Move {
	return Move(from | (to << 7))
}

// From returns the source square (0..89).
func (m Move) From() int {
	return int(m & 0x7F)
}

// To returns the destination square (0..89).
func (m Move) To() int {
	return int((m >> 7) & 0x7F)
}

// Flip180 rotates a move 180 degrees for canonical Black perspective.
func (m Move) Flip180() Move {
	if m == NoMove {
		return NoMove
	}
	return NewMove(FlipSquare180(m.From()), FlipSquare180(m.To()))
}

// GameResult represents the outcome of a game from Red's perspective.
type GameResult uint8

const (
	ResultOngoing GameResult = iota
	ResultRedWin             // 1-0
	ResultBlackWin           // 0-1
	ResultDraw               // 1/2-1/2
)

// String returns PGN-standard result notation: "*", "1-0", "0-1", "1/2-1/2".
func (r GameResult) String() string {
	switch r {
	case ResultRedWin:
		return "1-0"
	case ResultBlackWin:
		return "0-1"
	case ResultDraw:
		return "1/2-1/2"
	default:
		return "*"
	}
}

// Termination describes why a game ended.
type Termination string

const (
	TermOngoing              Termination = "ongoing"
	TermCheckmate            Termination = "checkmate"
	TermStalemate            Termination = "stalemate"
	TermPerpetualCheckLoss   Termination = "perpetual_check"
	TermPerpetualChaseLoss   Termination = "perpetual_chase"
	TermRepetitionDraw       Termination = "repetition"
	TermHalfMoveLimitDraw    Termination = "sixty_move_rule"
	TermInsufficientMaterial Termination = "insufficient_material"
	TermResignation          Termination = "resignation"
	TermAgreedDraw           Termination = "agreed_draw"
	TermIllegalMove          Termination = "illegal_move"
	TermTimeout              Termination = "timeout"
	TermMaxPliesDraw         Termination = "max_plies"
)

// Status summarizes the terminal/ongoing state of a position.
type Status struct {
	Result      GameResult
	Termination Termination
}

// IsOver reports whether the game has terminated.
func (s Status) IsOver() bool {
	return s.Result != ResultOngoing
}

// StandardStartFEN is the canonical Xiangqi starting position FEN.
const StandardStartFEN = "rnbakabnr/9/1c5c1/p1p1p1p1p/9/9/P1P1P1P1P/1C5C1/9/RNBAKABNR w - - 0 1"

// DefaultHalfMoveLimit is 120 plies (60 full moves without capture).
const DefaultHalfMoveLimit = 120
