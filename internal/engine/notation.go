package engine

import (
	"fmt"
	"strconv"
	"strings"
)

// FormatICCS formats a Move in UCCI/ICCS coordinate notation (files a-i, ranks 0-9), e.g. "h2e2".
func FormatICCS(m Move) string {
	if m == NoMove {
		return "0000"
	}
	ff, fr := FileOf(m.From()), RankOf(m.From())
	tf, tr := FileOf(m.To()), RankOf(m.To())
	var b [4]byte
	b[0] = byte('a' + ff)
	b[1] = byte('0' + fr)
	b[2] = byte('a' + tf)
	b[3] = byte('0' + tr)
	return string(b[:])
}

// ParseICCS parses a UCCI/ICCS coordinate move (files a-i, ranks 0-9), e.g. "h2e2".
func ParseICCS(s string) (Move, error) {
	s = strings.TrimSpace(strings.ToLower(s))
	if len(s) != 4 {
		return NoMove, fmt.Errorf("invalid ICCS move %q", s)
	}
	ff := int(s[0] - 'a')
	fr := int(s[1] - '0')
	tf := int(s[2] - 'a')
	tr := int(s[3] - '0')
	if !inBoard(ff, fr) || !inBoard(tf, tr) {
		return NoMove, fmt.Errorf("out-of-bounds ICCS move %q", s)
	}
	return NewMove(Square(ff, fr), Square(tf, tr)), nil
}

// FormatUCI formats a Move in UCI / Fairy-Stockfish / Pikafish coordinate notation
// (files a-i, ranks 1-10), e.g. "h3e3" or "h10g8".
func FormatUCI(m Move) string {
	if m == NoMove {
		return "0000"
	}
	ff, fr := FileOf(m.From()), RankOf(m.From())+1
	tf, tr := FileOf(m.To()), RankOf(m.To())+1
	return fmt.Sprintf("%c%d%c%d", byte('a'+ff), fr, byte('a'+tf), tr)
}

// ParseUCI parses a UCI / Pikafish coordinate move (files a-i, ranks 1-10), e.g. "h3e3" or "h10g8".
func ParseUCI(s string) (Move, error) {
	s = strings.TrimSpace(strings.ToLower(s))
	if len(s) < 4 || len(s) > 6 {
		return NoMove, fmt.Errorf("invalid UCI move %q", s)
	}
	if s[0] < 'a' || s[0] > 'i' {
		return NoMove, fmt.Errorf("invalid UCI move file %q", s)
	}
	ff := int(s[0] - 'a')
	idx := 1
	for idx < len(s) && s[idx] >= '0' && s[idx] <= '9' {
		idx++
	}
	if idx == 1 || idx >= len(s) {
		return NoMove, fmt.Errorf("invalid UCI move %q", s)
	}
	fr1, err := strconv.Atoi(s[1:idx])
	if err != nil {
		return NoMove, fmt.Errorf("invalid UCI move rank %q", s)
	}
	if s[idx] < 'a' || s[idx] > 'i' {
		return NoMove, fmt.Errorf("invalid UCI dest file %q", s)
	}
	tf := int(s[idx] - 'a')
	tr1, err := strconv.Atoi(s[idx+1:])
	if err != nil {
		return NoMove, fmt.Errorf("invalid UCI dest rank %q", s)
	}
	fr, tr := fr1-1, tr1-1
	if !inBoard(ff, fr) || !inBoard(tf, tr) {
		return NoMove, fmt.Errorf("out-of-bounds UCI move %q", s)
	}
	return NewMove(Square(ff, fr), Square(tf, tr)), nil
}

// FormatMoveProto formats a move according to protocol ("ucci"/"iccs" vs "uci").
func FormatMoveProto(m Move, proto string) string {
	if strings.ToLower(proto) == "uci" {
		return FormatUCI(m)
	}
	return FormatICCS(m)
}

// ParseMoveProto parses a move according to protocol ("ucci"/"iccs" vs "uci").
func ParseMoveProto(s string, proto string) (Move, error) {
	if strings.ToLower(proto) == "uci" {
		return ParseUCI(s)
	}
	return ParseICCS(s)
}

var redDigits = [10]string{"", "一", "二", "三", "四", "五", "六", "七", "八", "九"}
var blackDigits = [10]string{"", "1", "2", "3", "4", "5", "6", "7", "8", "9"}

func formatNum(c Color, n int) string {
	if n < 1 || n > 9 {
		return strconv.Itoa(n)
	}
	if c == Red {
		return redDigits[n]
	}
	return blackDigits[n]
}

func fileNumber(c Color, file int) int {
	if c == Red {
		return 9 - file
	}
	return file + 1
}

// FormatChinese formats a legal move in standard Chinese Xiangqi notation (e.g. "炮二平五", "马8进7").
// Must be called BEFORE the move is applied to Position p.
func (p *Position) FormatChinese(m Move) string {
	from, to := m.From(), m.To()
	pc := p.Squares[from]
	if pc == Empty {
		return FormatICCS(m)
	}
	c := pc.Color()
	pt := pc.Type()
	ff, fr := FileOf(from), RankOf(from)
	tf, tr := FileOf(to), RankOf(to)

	// Find same-color same-type pieces on the same file (ordered front-to-back).
	var sameFileRanks []int
	if c == Red {
		for r := NumRanks - 1; r >= 0; r-- {
			if p.Squares[Square(ff, r)] == pc {
				sameFileRanks = append(sameFileRanks, r)
			}
		}
	} else {
		for r := 0; r < NumRanks; r++ {
			if p.Squares[Square(ff, r)] == pc {
				sameFileRanks = append(sameFileRanks, r)
			}
		}
	}

	pieceName := pc.ChineseName()
	var prefix string
	// Advisors and Elephants on the same file always move in opposite vertical directions,
	// so traditional Chinese notation never uses 前/后 for them.
	if len(sameFileRanks) >= 2 && pt != Advisor && pt != Elephant {
		posIdx := 0
		for i, r := range sameFileRanks {
			if r == fr {
				posIdx = i
				break
			}
		}

		// For pawns, check if ANOTHER file also has 2+ same-color pawns.
		multiPawnFiles := false
		if pt == Pawn {
			for f := 0; f < NumFiles; f++ {
				if f == ff {
					continue
				}
				cnt := 0
				for r := 0; r < NumRanks; r++ {
					if p.Squares[Square(f, r)] == pc {
						cnt++
					}
				}
				if cnt >= 2 {
					multiPawnFiles = true
					break
				}
			}
		}

		var rankLabel string
		switch len(sameFileRanks) {
		case 2:
			if posIdx == 0 {
				rankLabel = "前"
			} else {
				rankLabel = "后"
			}
		case 3:
			labels := [3]string{"前", "中", "后"}
			rankLabel = labels[posIdx]
		default:
			rankLabel = formatNum(c, posIdx+1)
		}

		if multiPawnFiles {
			prefix = rankLabel + formatNum(c, fileNumber(c, ff))
		} else {
			prefix = rankLabel + pieceName
		}
	} else {
		prefix = pieceName + formatNum(c, fileNumber(c, ff))
	}

	// Direction and target
	var dir string
	var target int
	if fr == tr {
		dir = "平"
		target = fileNumber(c, tf)
	} else {
		advancing := (c == Red && tr > fr) || (c == Black && tr < fr)
		if advancing {
			dir = "进"
		} else {
			dir = "退"
		}
		if pt == Horse || pt == Elephant || pt == Advisor {
			target = fileNumber(c, tf)
		} else {
			diff := tr - fr
			if diff < 0 {
				diff = -diff
			}
			target = diff
		}
	}

	return prefix + dir + formatNum(c, target)
}

// ParseChinese parses a Chinese notation move (e.g. "炮二平五", "马8进7") in the context of Position p.
// Normalizes common traditional/simplified variants (帥->帅, 俥->车, 傌->马, 砲->炮, etc.).
func (p *Position) ParseChinese(s string) (Move, error) {
	norm := normalizeChineseNotation(s)
	var buf [MaxMoves]Move
	n := p.GenerateLegalMoves(&buf)
	for i := 0; i < n; i++ {
		if normalizeChineseNotation(p.FormatChinese(buf[i])) == norm {
			return buf[i], nil
		}
	}
	return NoMove, fmt.Errorf("cannot match Chinese move %q in current position", s)
}

func normalizeChineseNotation(s string) string {
	s = strings.TrimSpace(s)
	replacer := strings.NewReplacer(
		"帥", "帅",
		"將", "将",
		"俥", "车",
		"車", "车",
		"傌", "马",
		"馬", "马",
		"砲", "炮",
		"進", "进",
		"後", "后",
		"１", "1", "２", "2", "３", "3", "４", "4", "５", "5",
		"６", "6", "７", "7", "８", "8", "９", "9",
	)
	return replacer.Replace(s)
}
