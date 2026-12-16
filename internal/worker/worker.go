package worker

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"runtime"
	"strings"
	"sync"

	"koeros-xq/internal/engine"
	"koeros-xq/internal/record"
)

const (
	OpInit           uint8 = 1
	OpResetAll       uint8 = 2
	OpStepBatch      uint8 = 3
	OpResetOne       uint8 = 4
	OpGetActionTable uint8 = 5
	OpGetFENs        uint8 = 6
	OpSaveGame       uint8 = 7
	OpClose          uint8 = 255

	StatusOK  uint8 = 0
	StatusErr uint8 = 1
)

type envSlot struct {
	pos *engine.Position
}

// Server implements a high-speed binary stdio vectorized Xiangqi environment
// for Python RL / self-play training.
type Server struct {
	envs          []envSlot
	canonical     bool
	halfMoveLimit uint16
	maxPlies      uint16
	autoReset     bool
	store         *record.JSONLStore
	obsBuf        []float32
	maskBuf       []uint8
	rewardBuf     []float32
	doneBuf       []uint8
	resultBuf     []uint8
	sideBuf       []uint8
	respBuf       []byte
}

// ServeStdio runs the binary worker protocol on r/w until OpClose or EOF.
func ServeStdio(r io.Reader, w io.Writer) error {
	br := bufio.NewReaderSize(r, 1024*1024)
	bw := bufio.NewWriterSize(w, 2*1024*1024)
	srv := &Server{}

	var hdr [5]byte
	for {
		if _, err := io.ReadFull(br, hdr[:]); err != nil {
			if err == io.EOF {
				return nil
			}
			return err
		}
		op := hdr[0]
		payloadLen := binary.LittleEndian.Uint32(hdr[1:5])
		var payload []byte
		if payloadLen > 0 {
			payload = make([]byte, payloadLen)
			if _, err := io.ReadFull(br, payload); err != nil {
				return err
			}
		}

		if op == OpClose {
			if err := writeResp(bw, StatusOK, nil); err != nil {
				return err
			}
			return nil
		}

		resp, err := srv.handle(op, payload)
		if err != nil {
			if werr := writeResp(bw, StatusErr, []byte(err.Error())); werr != nil {
				return werr
			}
			continue
		}
		if err := writeResp(bw, StatusOK, resp); err != nil {
			return err
		}
	}
}

func writeResp(bw *bufio.Writer, status uint8, payload []byte) error {
	var hdr [5]byte
	hdr[0] = status
	binary.LittleEndian.PutUint32(hdr[1:5], uint32(len(payload)))
	if _, err := bw.Write(hdr[:]); err != nil {
		return err
	}
	if len(payload) > 0 {
		if _, err := bw.Write(payload); err != nil {
			return err
		}
	}
	return bw.Flush()
}

func (s *Server) handle(op uint8, payload []byte) ([]byte, error) {
	switch op {
	case OpInit:
		return s.handleInit(payload)
	case OpResetAll:
		return s.handleResetAll(payload)
	case OpStepBatch:
		return s.handleStepBatch(payload)
	case OpResetOne:
		return s.handleResetOne(payload)
	case OpGetActionTable:
		return s.handleGetActionTable()
	case OpGetFENs:
		return s.handleGetFENs()
	case OpSaveGame:
		return s.handleSaveGame(payload)
	default:
		return nil, fmt.Errorf("unknown op %d", op)
	}
}

func (s *Server) handleInit(payload []byte) ([]byte, error) {
	// [num_envs: u32][canonical: u8][half_move_limit: u16][max_plies: u16][auto_reset: u8][rec_len: u16][rec_path]
	if len(payload) < 12 {
		return nil, fmt.Errorf("OpInit payload too short")
	}
	numEnvs := int(binary.LittleEndian.Uint32(payload[0:4]))
	if numEnvs <= 0 || numEnvs > 4096 {
		return nil, fmt.Errorf("invalid num_envs %d", numEnvs)
	}
	s.canonical = payload[4] != 0
	s.halfMoveLimit = binary.LittleEndian.Uint16(payload[5:7])
	s.maxPlies = binary.LittleEndian.Uint16(payload[7:9])
	s.autoReset = payload[9] != 0
	recLen := int(binary.LittleEndian.Uint16(payload[10:12]))
	if len(payload) < 12+recLen {
		return nil, fmt.Errorf("OpInit truncated record path")
	}
	recPath := strings.TrimSpace(string(payload[12 : 12+recLen]))
	if recPath != "" {
		s.store = record.NewJSONLStore(recPath)
	} else {
		s.store = nil
	}

	s.envs = make([]envSlot, numEnvs)
	for i := 0; i < numEnvs; i++ {
		p := engine.NewPosition()
		p.HalfMoveLimit = s.halfMoveLimit
		s.envs[i].pos = p
	}

	numActions := engine.NumActions()
	s.obsBuf = make([]float32, numEnvs*engine.ObsSize)
	s.maskBuf = make([]uint8, numEnvs*numActions)
	s.rewardBuf = make([]float32, numEnvs)
	s.doneBuf = make([]uint8, numEnvs)
	s.resultBuf = make([]uint8, numEnvs)
	s.sideBuf = make([]uint8, numEnvs)

	resp := make([]byte, 16)
	binary.LittleEndian.PutUint32(resp[0:4], uint32(engine.ObsChannels))
	binary.LittleEndian.PutUint32(resp[4:8], uint32(engine.NumRanks))
	binary.LittleEndian.PutUint32(resp[8:12], uint32(engine.NumFiles))
	binary.LittleEndian.PutUint32(resp[12:16], uint32(numActions))
	return resp, nil
}

func (s *Server) handleResetAll(payload []byte) ([]byte, error) {
	if len(s.envs) == 0 {
		return nil, fmt.Errorf("worker not initialized")
	}
	fen := ""
	if len(payload) >= 2 {
		fenLen := int(binary.LittleEndian.Uint16(payload[0:2]))
		if len(payload) >= 2+fenLen {
			fen = strings.TrimSpace(string(payload[2 : 2+fenLen]))
		}
	}

	n := len(s.envs)
	numActions := engine.NumActions()

	for i := 0; i < n; i++ {
		if fen == "" {
			s.envs[i].pos.Reset()
		} else {
			if err := s.envs[i].pos.SetFEN(fen); err != nil {
				return nil, err
			}
		}
		s.envs[i].pos.HalfMoveLimit = s.halfMoveLimit
		s.envs[i].pos.EncodeObservation(s.obsBuf[i*engine.ObsSize:(i+1)*engine.ObsSize], s.canonical)
		s.envs[i].pos.EncodeLegalActionMask(s.maskBuf[i*numActions:(i+1)*numActions], s.canonical)
		s.sideBuf[i] = uint8(s.envs[i].pos.SideToMove)
	}

	return s.packResetResponse(), nil
}

func (s *Server) handleResetOne(payload []byte) ([]byte, error) {
	if len(payload) < 6 {
		return nil, fmt.Errorf("OpResetOne payload too short")
	}
	idx := int(binary.LittleEndian.Uint32(payload[0:4]))
	if idx < 0 || idx >= len(s.envs) {
		return nil, fmt.Errorf("env index %d out of range", idx)
	}
	fenLen := int(binary.LittleEndian.Uint16(payload[4:6]))
	fen := ""
	if fenLen > 0 && len(payload) >= 6+fenLen {
		fen = strings.TrimSpace(string(payload[6 : 6+fenLen]))
	}
	pos := s.envs[idx].pos
	if fen == "" {
		pos.Reset()
	} else {
		if err := pos.SetFEN(fen); err != nil {
			return nil, err
		}
	}
	pos.HalfMoveLimit = s.halfMoveLimit

	numActions := engine.NumActions()
	obs := make([]float32, engine.ObsSize)
	mask := make([]uint8, numActions)
	pos.EncodeObservation(obs, s.canonical)
	pos.EncodeLegalActionMask(mask, s.canonical)

	totalBytes := engine.ObsSize*4 + numActions + 1
	out := make([]byte, totalBytes)
	off := 0
	for _, v := range obs {
		binary.LittleEndian.PutUint32(out[off:off+4], math.Float32bits(v))
		off += 4
	}
	copy(out[off:off+numActions], mask)
	off += numActions
	out[off] = uint8(pos.SideToMove)
	return out, nil
}

func (s *Server) handleStepBatch(payload []byte) ([]byte, error) {
	n := len(s.envs)
	if n == 0 {
		return nil, fmt.Errorf("worker not initialized")
	}
	if len(payload) != n*4 {
		return nil, fmt.Errorf("OpStepBatch expected %d bytes, got %d", n*4, len(payload))
	}

	numActions := engine.NumActions()

	stepEnv := func(i int) error {
		pos := s.envs[i].pos
		actionID := int(int32(binary.LittleEndian.Uint32(payload[i*4 : i*4+4])))
		mover := pos.SideToMove

		mv, ok := pos.CanonicalActionToMove(actionID, s.canonical)
		if !ok || !pos.MakeMove(mv) {
			return fmt.Errorf("env %d: illegal action %d in FEN %s", i, actionID, pos.FEN())
		}

		st := pos.GameStatus()
		if !st.IsOver() && s.maxPlies > 0 && pos.Ply() >= int(s.maxPlies) {
			st = engine.Status{Result: engine.ResultDraw, Termination: engine.TermMaxPliesDraw}
		}

		var reward float32
		if st.IsOver() {
			s.doneBuf[i] = 1
			s.resultBuf[i] = uint8(st.Result)
			switch st.Result {
			case engine.ResultRedWin:
				if mover == engine.Red {
					reward = 1.0
				} else {
					reward = -1.0
				}
			case engine.ResultBlackWin:
				if mover == engine.Black {
					reward = 1.0
				} else {
					reward = -1.0
				}
			default:
				reward = 0.0
			}

			if s.store != nil {
				if rec, err := record.BuildFromPosition(pos, record.RecordMeta{
					Event:       "Self-Play Training",
					RedPlayer:   "SelfPlay",
					BlackPlayer: "SelfPlay",
					Result:      st.Result,
					Termination: st.Termination,
				}); err == nil {
					_ = s.store.Append(rec)
				}
			}

			if s.autoReset {
				pos.Reset()
				pos.HalfMoveLimit = s.halfMoveLimit
			}
		} else {
			s.doneBuf[i] = 0
			s.resultBuf[i] = uint8(engine.ResultOngoing)
			reward = 0.0
		}

		s.rewardBuf[i] = reward
		pos.EncodeObservation(s.obsBuf[i*engine.ObsSize:(i+1)*engine.ObsSize], s.canonical)
		pos.EncodeLegalActionMask(s.maskBuf[i*numActions:(i+1)*numActions], s.canonical)
		s.sideBuf[i] = uint8(pos.SideToMove)
		return nil
	}

	if n >= 16 {
		workers := runtime.NumCPU()
		if workers > n {
			workers = n
		}
		var wg sync.WaitGroup
		var errMu sync.Mutex
		var firstErr error
		chunk := (n + workers - 1) / workers
		for w := 0; w < workers; w++ {
			start := w * chunk
			end := start + chunk
			if start >= n {
				break
			}
			if end > n {
				end = n
			}
			wg.Add(1)
			go func(lo, hi int) {
				defer wg.Done()
				for i := lo; i < hi; i++ {
					if err := stepEnv(i); err != nil {
						errMu.Lock()
						if firstErr == nil {
							firstErr = err
						}
						errMu.Unlock()
						return
					}
				}
			}(start, end)
		}
		wg.Wait()
		if firstErr != nil {
			return nil, firstErr
		}
	} else {
		for i := 0; i < n; i++ {
			if err := stepEnv(i); err != nil {
				return nil, err
			}
		}
	}

	return s.packStepResponse(), nil
}

func (s *Server) packResetResponse() []byte {
	n := len(s.envs)
	numActions := engine.NumActions()
	obsBytes := n * engine.ObsSize * 4
	maskBytes := n * numActions
	total := obsBytes + maskBytes + n
	if cap(s.respBuf) < total {
		s.respBuf = make([]byte, total)
	}
	out := s.respBuf[:total]
	off := 0
	for _, v := range s.obsBuf {
		binary.LittleEndian.PutUint32(out[off:off+4], math.Float32bits(v))
		off += 4
	}
	copy(out[off:off+maskBytes], s.maskBuf)
	off += maskBytes
	copy(out[off:off+n], s.sideBuf)
	return out
}

func (s *Server) packStepResponse() []byte {
	n := len(s.envs)
	numActions := engine.NumActions()
	obsBytes := n * engine.ObsSize * 4
	maskBytes := n * numActions
	rewBytes := n * 4
	total := obsBytes + maskBytes + rewBytes + n*3
	if cap(s.respBuf) < total {
		s.respBuf = make([]byte, total)
	}
	out := s.respBuf[:total]
	off := 0
	for _, v := range s.obsBuf {
		binary.LittleEndian.PutUint32(out[off:off+4], math.Float32bits(v))
		off += 4
	}
	copy(out[off:off+maskBytes], s.maskBuf)
	off += maskBytes
	for _, v := range s.rewardBuf {
		binary.LittleEndian.PutUint32(out[off:off+4], math.Float32bits(v))
		off += 4
	}
	copy(out[off:off+n], s.doneBuf)
	off += n
	copy(out[off:off+n], s.resultBuf)
	off += n
	copy(out[off:off+n], s.sideBuf)
	return out
}

func (s *Server) handleGetActionTable() ([]byte, error) {
	numA := engine.NumActions()
	out := make([]byte, 4+numA*2)
	binary.LittleEndian.PutUint32(out[0:4], uint32(numA))
	for i := 0; i < numA; i++ {
		m, _ := engine.ActionIDToMove(i)
		out[4+i*2] = uint8(m.From())
		out[4+i*2+1] = uint8(m.To())
	}
	return out, nil
}

func (s *Server) handleGetFENs() ([]byte, error) {
	fens := make([]string, len(s.envs))
	for i, e := range s.envs {
		fens[i] = e.pos.FEN()
	}
	return []byte(strings.Join(fens, "\n")), nil
}

type saveGameRequest struct {
	Path        string              `json:"path"`
	Event       string              `json:"event"`
	RedPlayer   string              `json:"red_player"`
	BlackPlayer string              `json:"black_player"`
	Result      string              `json:"result"`
	Termination string              `json:"termination"`
	Samples     []record.StepSample `json:"samples"`
	Metadata    map[string]any      `json:"metadata"`
}

func (s *Server) handleSaveGame(payload []byte) ([]byte, error) {
	if len(payload) < 8 {
		return nil, fmt.Errorf("OpSaveGame payload too short")
	}
	idx := int(binary.LittleEndian.Uint32(payload[0:4]))
	if idx < 0 || idx >= len(s.envs) {
		return nil, fmt.Errorf("env index %d out of range", idx)
	}
	jsonLen := int(binary.LittleEndian.Uint32(payload[4:8]))
	if len(payload) < 8+jsonLen {
		return nil, fmt.Errorf("OpSaveGame truncated JSON")
	}
	var req saveGameRequest
	if jsonLen > 0 {
		if err := json.Unmarshal(payload[8:8+jsonLen], &req); err != nil {
			return nil, err
		}
	}

	res := engine.ResultOngoing
	switch req.Result {
	case "1-0":
		res = engine.ResultRedWin
	case "0-1":
		res = engine.ResultBlackWin
	case "1/2-1/2":
		res = engine.ResultDraw
	}

	rec, err := record.BuildFromPosition(s.envs[idx].pos, record.RecordMeta{
		Event:       req.Event,
		RedPlayer:   req.RedPlayer,
		BlackPlayer: req.BlackPlayer,
		Result:      res,
		Termination: engine.Termination(req.Termination),
		Samples:     req.Samples,
		Metadata:    req.Metadata,
	})
	if err != nil {
		return nil, err
	}

	store := s.store
	if req.Path != "" {
		store = record.NewJSONLStore(req.Path)
	}
	if store == nil {
		return nil, fmt.Errorf("no record path configured")
	}
	if err := store.Append(rec); err != nil {
		return nil, err
	}
	return []byte(rec.GameID), nil
}
