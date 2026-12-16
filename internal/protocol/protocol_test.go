package protocol

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"koeros-xq/internal/engine"
)

func TestServeEngineUCCIAndUCI(t *testing.T) {
	// Test UCCI session (a0-i9 coordinates)
	ucciIn := strings.NewReader("ucci\nisready\nposition startpos moves h2e2\ngo time 10\nquit\n")
	var ucciOut bytes.Buffer
	if err := ServeEngine(context.Background(), ucciIn, &ucciOut, NewBaselineSelector("greedy", 1)); err != nil {
		t.Fatal(err)
	}
	outStr := ucciOut.String()
	if !strings.Contains(outStr, "ucciok") || !strings.Contains(outStr, "readyok") || !strings.Contains(outStr, "bestmove ") {
		t.Fatalf("unexpected UCCI output:\n%s", outStr)
	}

	// Validate bestmove returned by UCCI is legal after h2e2
	pos := engine.NewPosition()
	m0, _ := engine.ParseICCS("h2e2")
	pos.MakeMove(m0)
	for _, line := range strings.Split(outStr, "\n") {
		if strings.HasPrefix(line, "bestmove ") {
			mvStr := strings.Fields(line)[1]
			mv, err := engine.ParseICCS(mvStr)
			if err != nil || !pos.IsLegalMove(mv) {
				t.Fatalf("UCCI returned invalid move %q", mvStr)
			}
		}
	}

	// Test UCI session (a1-i10 coordinates)
	uciIn := strings.NewReader("uci\nisready\nposition startpos moves h3e3\ngo movetime 10\nquit\n")
	var uciOut bytes.Buffer
	if err := ServeEngine(context.Background(), uciIn, &uciOut, NewBaselineSelector("greedy", 2)); err != nil {
		t.Fatal(err)
	}
	outStr = uciOut.String()
	if !strings.Contains(outStr, "uciok") || !strings.Contains(outStr, "readyok") || !strings.Contains(outStr, "bestmove ") {
		t.Fatalf("unexpected UCI output:\n%s", outStr)
	}
	for _, line := range strings.Split(outStr, "\n") {
		if strings.HasPrefix(line, "bestmove ") {
			mvStr := strings.Fields(line)[1]
			mv, err := engine.ParseUCI(mvStr)
			if err != nil || !pos.IsLegalMove(mv) {
				t.Fatalf("UCI returned invalid move %q", mvStr)
			}
		}
	}
}
