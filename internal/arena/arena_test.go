package arena

import (
	"math"
	"testing"
)

func TestComputeElo(t *testing.T) {
	// Equal score -> 0 Elo, 50% LOS
	eq := MatchStats{Played: 100, WinsA: 30, LossesA: 30, Draws: 40}
	res := eq.ComputeElo()
	if math.Abs(res.EloDiff) > 1e-6 {
		t.Fatalf("expected 0 Elo diff, got %f", res.EloDiff)
	}
	if math.Abs(res.LOSPercent-50.0) > 1e-6 {
		t.Fatalf("expected 50%% LOS, got %f", res.LOSPercent)
	}

	// Stronger engine (75% score => +190.85 Elo)
	strong := MatchStats{Played: 100, WinsA: 65, LossesA: 15, Draws: 20}
	res2 := strong.ComputeElo()
	if res2.EloDiff < 185 || res2.EloDiff > 196 {
		t.Fatalf("expected ~+191 Elo, got %.2f", res2.EloDiff)
	}
	if res2.LOSPercent < 99.9 {
		t.Fatalf("expected >99.9%% LOS, got %.2f", res2.LOSPercent)
	}

	// 100% and 0% edge cases must remain finite and non-negative error margin
	for _, st := range []MatchStats{
		{Played: 3, WinsA: 3},
		{Played: 3, LossesA: 3},
	} {
		r := st.ComputeElo()
		if math.IsNaN(r.EloDiff) || math.IsInf(r.EloDiff, 0) || math.IsNaN(r.Error95) || math.IsInf(r.Error95, 0) || r.Error95 < 0 {
			t.Fatalf("invalid Elo result for extreme score %+v: %+v", st, r)
		}
	}
}
