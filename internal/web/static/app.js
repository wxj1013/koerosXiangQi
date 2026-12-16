(() => {
  const SVG_NS = "http://www.w3.org/2000/svg";
  const PAD_X = 52;
  const PAD_Y = 52;
  const CELL = 62;

  const PIECE_LABELS = {
    K: "帥", A: "仕", B: "相", N: "傌", R: "俥", C: "炮", P: "兵",
    k: "將", a: "士", b: "象", n: "馬", r: "車", c: "砲", p: "卒",
  };

  const TERM_LABELS = {
    ongoing: "进行中",
    checkmate: "将死",
    stalemate: "困毙判负",
    perpetual_check: "长将判负",
    repetition: "三次重复判和",
    sixty_move_rule: "自然限着判和",
    insufficient_material: "无进攻子力判和",
    resignation: "认输",
    agreed_draw: "协议和棋",
    illegal_move: "违规着法",
    timeout: "超时判负",
    max_plies: "步数上限判和",
  };

  let state = null;
  let flipped = false;
  let selectedSq = null;
  let viewPly = null; // null => live head; integer 0..history.length => replay mode
  let playTimer = null;
  let audioCtx = null;

  const svg = document.getElementById("boardSvg");

  function showToast(msg) {
    const el = document.getElementById("toast");
    el.textContent = msg;
    el.classList.remove("hidden");
    clearTimeout(el._t);
    el._t = setTimeout(() => el.classList.add("hidden"), 2400);
  }

  function playClick(type = "move") {
    if (!document.getElementById("chkSound").checked) return;
    try {
      if (!audioCtx) audioCtx = new (window.AudioContext || window.webkitAudioContext)();
      const osc = audioCtx.createOscillator();
      const gain = audioCtx.createGain();
      osc.type = "triangle";
      const now = audioCtx.currentTime;
      if (type === "capture") {
        osc.frequency.setValueAtTime(220, now);
        osc.frequency.exponentialRampToValueAtTime(70, now + 0.09);
      } else if (type === "check") {
        osc.frequency.setValueAtTime(520, now);
        osc.frequency.exponentialRampToValueAtTime(260, now + 0.14);
      } else {
        osc.frequency.setValueAtTime(300, now);
        osc.frequency.exponentialRampToValueAtTime(110, now + 0.06);
      }
      gain.gain.setValueAtTime(0.22, now);
      gain.gain.exponentialRampToValueAtTime(0.001, now + 0.12);
      osc.connect(gain);
      gain.connect(audioCtx.destination);
      osc.start(now);
      osc.stop(now + 0.13);
    } catch (_) {}
  }

  function parseFENSquares(fen) {
    const boardPart = fen.trim().split(/\s+/)[0];
    const ranks = boardPart.split("/");
    const sqs = new Array(90).fill(".");
    for (let i = 0; i < 10; i++) {
      const rank = 9 - i;
      let file = 0;
      for (const ch of ranks[i]) {
        if (ch >= "1" && ch <= "9") {
          file += parseInt(ch, 10);
        } else {
          sqs[rank * 9 + file] = ch;
          file++;
        }
      }
    }
    return sqs;
  }

  function sqToXY(sq) {
    const file = sq % 9;
    const rank = Math.floor(sq / 9);
    const dispFile = flipped ? 8 - file : file;
    const dispRank = flipped ? rank : 9 - rank;
    return {
      x: PAD_X + dispFile * CELL,
      y: PAD_Y + dispRank * CELL,
    };
  }

  function elSvg(tag, attrs = {}, text = null) {
    const el = document.createElementNS(SVG_NS, tag);
    for (const [k, v] of Object.entries(attrs)) {
      el.setAttribute(k, v);
    }
    if (text !== null) el.textContent = text;
    return el;
  }

  function isLiveMode() {
    return viewPly === null || (state && viewPly === state.history.length);
  }

  function getDisplayedPosition() {
    if (!state) return { squares: new Array(90).fill("."), lastMove: null, fen: "" };
    if (isLiveMode()) {
      const last = state.history.length > 0 ? state.history[state.history.length - 1] : null;
      return { squares: state.squares, lastMove: last, fen: state.fen };
    }
    if (viewPly === 0) {
      return { squares: parseFENSquares(state.initial_fen), lastMove: null, fen: state.initial_fen };
    }
    const item = state.history[viewPly - 1];
    return { squares: parseFENSquares(item.fen_after), lastMove: item, fen: item.fen_after };
  }

  function drawStarMarker(g, x, y, leftOk, rightOk) {
    const gap = 5, len = 11;
    const drawCorner = (dx, dy) => {
      g.appendChild(elSvg("path", {
        d: `M ${x + dx * gap} ${y + dy * (gap + len)} L ${x + dx * gap} ${y + dy * gap} L ${x + dx * (gap + len)} ${y + dy * gap}`,
        fill: "none", stroke: "#4b3117", "stroke-width": 1.4,
      }));
    };
    if (leftOk) { drawCorner(-1, -1); drawCorner(-1, 1); }
    if (rightOk) { drawCorner(1, -1); drawCorner(1, 1); }
  }

  function renderBoard() {
    svg.innerHTML = "";
    const { squares, lastMove } = getDisplayedPosition();
    const showCoords = document.getElementById("chkCoords").checked;

    // Wood background & outer border
    const defs = elSvg("defs");
    const grad = elSvg("linearGradient", { id: "woodGrad", x1: "0%", y1: "0%", x2: "100%", y2: "100%" });
    grad.appendChild(elSvg("stop", { offset: "0%", "stop-color": "#f0d6a7" }));
    grad.appendChild(elSvg("stop", { offset: "100%", "stop-color": "#d9b174" }));
    defs.appendChild(grad);
    svg.appendChild(defs);

    svg.appendChild(elSvg("rect", { x: 0, y: 0, width: 600, height: 660, rx: 6, fill: "url(#woodGrad)" }));
    svg.appendChild(elSvg("rect", {
      x: PAD_X - 8, y: PAD_Y - 8,
      width: 8 * CELL + 16, height: 9 * CELL + 16,
      fill: "none", stroke: "#4b3117", "stroke-width": 3,
    }));

    const gridG = elSvg("g", { stroke: "#4b3117", "stroke-width": 1.4 });
    // Horizontal lines (10 ranks)
    for (let r = 0; r < 10; r++) {
      const y = PAD_Y + r * CELL;
      gridG.appendChild(elSvg("line", { x1: PAD_X, y1: y, x2: PAD_X + 8 * CELL, y2: y }));
    }
    // Vertical lines (outer full, inner split by river)
    for (let f = 0; f < 9; f++) {
      const x = PAD_X + f * CELL;
      if (f === 0 || f === 8) {
        gridG.appendChild(elSvg("line", { x1: x, y1: PAD_Y, x2: x, y2: PAD_Y + 9 * CELL }));
      } else {
        gridG.appendChild(elSvg("line", { x1: x, y1: PAD_Y, x2: x, y2: PAD_Y + 4 * CELL }));
        gridG.appendChild(elSvg("line", { x1: x, y1: PAD_Y + 5 * CELL, x2: x, y2: PAD_Y + 9 * CELL }));
      }
    }
    // Palace diagonals
    gridG.appendChild(elSvg("line", { x1: PAD_X + 3 * CELL, y1: PAD_Y, x2: PAD_X + 5 * CELL, y2: PAD_Y + 2 * CELL }));
    gridG.appendChild(elSvg("line", { x1: PAD_X + 5 * CELL, y1: PAD_Y, x2: PAD_X + 3 * CELL, y2: PAD_Y + 2 * CELL }));
    gridG.appendChild(elSvg("line", { x1: PAD_X + 3 * CELL, y1: PAD_Y + 7 * CELL, x2: PAD_X + 5 * CELL, y2: PAD_Y + 9 * CELL }));
    gridG.appendChild(elSvg("line", { x1: PAD_X + 5 * CELL, y1: PAD_Y + 7 * CELL, x2: PAD_X + 3 * CELL, y2: PAD_Y + 9 * CELL }));
    svg.appendChild(gridG);

    // Cannon & Pawn crosshairs
    const stars = [
      [1, 2], [7, 2], [1, 7], [7, 7],
      [0, 3], [2, 3], [4, 3], [6, 3], [8, 3],
      [0, 6], [2, 6], [4, 6], [6, 6], [8, 6],
    ];
    for (const [f, r] of stars) {
      drawStarMarker(svg, PAD_X + f * CELL, PAD_Y + r * CELL, f > 0, f < 8);
    }

    // River labels
    const riverY = PAD_Y + 4.5 * CELL + 10;
    svg.appendChild(elSvg("text", {
      x: PAD_X + 2 * CELL, y: riverY,
      "text-anchor": "middle", fill: "#5a3c1d",
      "font-family": "KaiTi, STKaiti, serif", "font-size": 30, opacity: 0.85,
    }, flipped ? "漢 界" : "楚 河"));
    svg.appendChild(elSvg("text", {
      x: PAD_X + 6 * CELL, y: riverY,
      "text-anchor": "middle", fill: "#5a3c1d",
      "font-family": "KaiTi, STKaiti, serif", "font-size": 30, opacity: 0.85,
    }, flipped ? "楚 河" : "漢 界"));

    // Traditional file numbers + optional engine coordinates
    const redNums = ["九", "八", "七", "六", "五", "四", "三", "二", "一"];
    const blackNums = ["1", "2", "3", "4", "5", "6", "7", "8", "9"];
    for (let dispF = 0; dispF < 9; dispF++) {
      const realF = flipped ? 8 - dispF : dispF;
      const x = PAD_X + dispF * CELL;
      const topLabel = flipped ? redNums[realF] : blackNums[realF];
      const botLabel = flipped ? blackNums[realF] : redNums[realF];
      svg.appendChild(elSvg("text", {
        x, y: PAD_Y - 22, "text-anchor": "middle", fill: "#5c4022", "font-size": 14, "font-weight": 600,
      }, topLabel));
      svg.appendChild(elSvg("text", {
        x, y: PAD_Y + 9 * CELL + 32, "text-anchor": "middle", fill: "#5c4022", "font-size": 14, "font-weight": 600,
      }, botLabel));
      if (showCoords) {
        svg.appendChild(elSvg("text", {
          x, y: PAD_Y + 9 * CELL + 48, "text-anchor": "middle", fill: "#7a5b38", "font-size": 11, "font-family": "monospace",
        }, String.fromCharCode(97 + realF)));
      }
    }
    if (showCoords) {
      for (let dispR = 0; dispR < 10; dispR++) {
        const realR = flipped ? dispR : 9 - dispR;
        svg.appendChild(elSvg("text", {
          x: PAD_X - 28, y: PAD_Y + dispR * CELL + 4,
          "text-anchor": "middle", fill: "#7a5b38", "font-size": 11, "font-family": "monospace",
        }, String(realR)));
      }
    }

    // Last move highlight
    if (lastMove) {
      for (const sq of [lastMove.from, lastMove.to]) {
        const { x, y } = sqToXY(sq);
        svg.appendChild(elSvg("rect", {
          x: x - 26, y: y - 26, width: 52, height: 52, rx: 8,
          fill: "rgba(235, 165, 25, 0.28)", stroke: "#d48a15", "stroke-width": 2,
        }));
      }
    }

    // Pieces
    const legalFromSelected = (isLiveMode() && selectedSq !== null && state && state.legal_moves[selectedSq]) || [];
    const targetMap = new Map(legalFromSelected.map((m) => [m.to, m]));

    for (let sq = 0; sq < 90; sq++) {
      const ch = squares[sq];
      const { x, y } = sqToXY(sq);

      if (ch !== ".") {
        const isRed = ch >= "A" && ch <= "Z";
        const g = elSvg("g", { class: "piece" });
        g.addEventListener("click", () => onSquareClick(sq));

        // Check glow on checked king
        if (isLiveMode() && state && state.in_check && ((state.side_to_move === "red" && ch === "K") || (state.side_to_move === "black" && ch === "k"))) {
          g.appendChild(elSvg("circle", { cx: x, cy: y, r: 29, fill: "rgba(220, 30, 30, 0.35)", stroke: "#e52222", "stroke-width": 2.5 }));
        }

        // Shadow
        g.appendChild(elSvg("circle", { cx: x + 1.5, cy: y + 3, r: 25, fill: "rgba(0,0,0,0.28)" }));
        // Piece body
        g.appendChild(elSvg("circle", {
          cx: x, cy: y, r: 25,
          fill: "#f9ecd2",
          stroke: selectedSq === sq ? "#2a9d6f" : (isRed ? "#a8241d" : "#22262b"),
          "stroke-width": selectedSq === sq ? 3.5 : 2.2,
        }));
        // Inner decorative ring
        g.appendChild(elSvg("circle", {
          cx: x, cy: y, r: 20.5,
          fill: "none",
          stroke: isRed ? "#c9342b" : "#3a4048",
          "stroke-width": 1.1,
        }));
        // Calligraphy character
        g.appendChild(elSvg("text", {
          x, y: y + 9,
          "text-anchor": "middle",
          fill: isRed ? "#b81d18" : "#1a1e24",
          "font-family": "KaiTi, STKaiti, LiSu, serif",
          "font-size": 27,
          "font-weight": "bold",
        }, PIECE_LABELS[ch] || ch));

        svg.appendChild(g);
      } else {
        // Invisible click target on empty intersection
        const hit = elSvg("circle", { cx: x, cy: y, r: 24, fill: "transparent" });
        hit.addEventListener("click", () => onSquareClick(sq));
        svg.appendChild(hit);
      }

      // Legal move indicator overlay
      if (targetMap.has(sq)) {
        const mv = targetMap.get(sq);
        const marker = mv.capture
          ? elSvg("circle", { cx: x, cy: y, r: 27, fill: "none", stroke: "#18a86b", "stroke-width": 3.5, "stroke-dasharray": "6 4" })
          : elSvg("circle", { cx: x, cy: y, r: 9, fill: "rgba(24, 168, 107, 0.78)" });
        marker.style.pointerEvents = "none";
        svg.appendChild(marker);
      }
    }
  }

  function renderUI() {
    if (!state) return;
    const turnPill = document.getElementById("turnPill");
    const checkBadge = document.getElementById("checkBadge");
    const replayBadge = document.getElementById("replayBadge");
    const resumeBtn = document.getElementById("btnResumeHere");

    if (state.status.is_over) {
      const resText = state.status.result === "1-0" ? "红胜" : state.status.result === "0-1" ? "黑胜" : "和棋";
      const termText = TERM_LABELS[state.status.termination] || state.status.termination;
      turnPill.textContent = `对局结束：${resText}（${termText}）`;
      turnPill.className = "turn-pill over";
    } else if (state.side_to_move === "red") {
      turnPill.textContent = "红方走棋";
      turnPill.className = "turn-pill";
    } else {
      turnPill.textContent = "黑方走棋";
      turnPill.className = "turn-pill black";
    }

    const shownPly = isLiveMode() ? state.history.length : viewPly;
    document.getElementById("plyInfo").textContent = `第 ${shownPly} / ${state.history.length} 步`;
    document.getElementById("clockInfo").textContent = `自然限着 ${state.half_move}/120`;
    checkBadge.classList.toggle("hidden", !(isLiveMode() && state.in_check && !state.status.is_over));

    const inReplay = !isLiveMode();
    replayBadge.classList.toggle("hidden", !inReplay);
    resumeBtn.classList.toggle("hidden", !inReplay);

    document.getElementById("txtFen").value = getDisplayedPosition().fen;
    document.getElementById("recordsPathLabel").textContent = state.records_path || "records/games.jsonl";

    renderMovesList();
    renderBoard();
  }

  function renderMovesList() {
    const list = document.getElementById("movesList");
    if (!state || state.history.length === 0) {
      list.innerHTML = `<div class="empty-hint">暂无着法，点击红方棋子开始对弈</div>`;
      return;
    }
    const activePly = isLiveMode() ? state.history.length : viewPly;
    const frag = document.createDocumentFragment();
    for (let i = 0; i < state.history.length; i += 2) {
      const row = document.createElement("div");
      row.className = "move-row";
      const num = document.createElement("div");
      num.className = "move-num";
      num.textContent = `${i / 2 + 1}.`;
      row.appendChild(num);

      for (let j = 0; j < 2; j++) {
        const idx = i + j;
        const cell = document.createElement("div");
        if (idx < state.history.length) {
          const item = state.history[idx];
          cell.className = "move-cell" + (activePly === idx + 1 ? " active" : "");
          cell.innerHTML = `<span>${item.chinese}</span><span class="iccs">${item.iccs}</span>`;
          cell.addEventListener("click", () => jumpToPly(idx + 1));
        }
        row.appendChild(cell);
      }
      frag.appendChild(row);
    }
    list.innerHTML = "";
    list.appendChild(frag);
    if (isLiveMode()) list.scrollTop = list.scrollHeight;
  }

  function stopAutoPlay() {
    if (playTimer) {
      clearInterval(playTimer);
      playTimer = null;
      document.getElementById("btnPlay").textContent = "▶";
    }
  }

  function jumpToPly(ply) {
    if (!state) return;
    selectedSq = null;
    const clamped = Math.max(0, Math.min(ply, state.history.length));
    viewPly = clamped === state.history.length ? null : clamped;
    renderUI();
  }

  async function api(path, body = null) {
    const opts = body !== null
      ? { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) }
      : { method: "GET" };
    const res = await fetch(path, opts);
    const data = await res.json();
    if (!res.ok) throw new Error(data.error || "请求失败");
    return data;
  }

  function updateState(newState) {
    state = newState;
    selectedSq = null;
    viewPly = null;
    stopAutoPlay();
    renderUI();
    if (state.auto_saved_id) {
      showToast(`对局结束，已自动保存棋谱 (${state.auto_saved_id})`);
      loadRecordsList();
    }
  }

  async function onSquareClick(sq) {
    if (!state || state.status.is_over) return;
    if (!isLiveMode()) {
      showToast("当前处于复盘视图，请点击 >| 返回最新局面或点击「从此处续下」");
      return;
    }

    const ch = state.squares[sq];
    const isMyPiece = ch !== "." && ((state.side_to_move === "red" && ch >= "A" && ch <= "Z") || (state.side_to_move === "black" && ch >= "a" && ch <= "z"));

    // If a piece is selected and sq is a legal destination -> make move!
    if (selectedSq !== null) {
      const legal = state.legal_moves[selectedSq] || [];
      const target = legal.find((m) => m.to === sq);
      if (target) {
        try {
          const next = await api("/api/move", { from: selectedSq, to: sq });
          playClick(next.in_check ? "check" : target.capture ? "capture" : "move");
          updateState(next);
        } catch (err) {
          showToast(err.message);
        }
        return;
      }
    }

    // Otherwise select own piece (or clear selection)
    if (isMyPiece) {
      selectedSq = selectedSq === sq ? null : sq;
    } else {
      selectedSq = null;
    }
    renderBoard();
  }

  async function loadRecordsList() {
    try {
      const data = await api("/api/records");
      const list = document.getElementById("recordsList");
      const recs = data.records || [];
      if (recs.length === 0) {
        list.innerHTML = `<div class="empty-hint">尚无已保存棋谱，下完一局或点击「保存棋谱」即可记录</div>`;
        return;
      }
      list.innerHTML = "";
      for (const r of recs) {
        const div = document.createElement("div");
        div.className = "record-item";
        const term = TERM_LABELS[r.termination] || r.termination;
        const ts = (r.created_at || "").replace("T", " ").slice(0, 19);
        div.innerHTML = `
          <div class="record-top">
            <span>${r.red_player} vs ${r.black_player}</span>
            <span style="color: var(--gold)">${r.result}</span>
          </div>
          <div class="record-sub">
            <span>${r.ply_count} 步 · ${term}</span>
            <span>${ts}</span>
          </div>`;
        div.addEventListener("click", async () => {
          try {
            const st = await api("/api/records/load", { game_id: r.game_id });
            state = st;
            viewPly = 0; // Start replay from opening!
            selectedSq = null;
            stopAutoPlay();
            switchTab("moves");
            renderUI();
            showToast(`已载入棋谱 ${r.game_id}（共 ${r.ply_count} 步）`);
          } catch (err) {
            showToast(err.message);
          }
        });
        list.appendChild(div);
      }
    } catch (err) {
      showToast(err.message);
    }
  }

  function switchTab(name) {
    document.querySelectorAll(".tab").forEach((t) => t.classList.toggle("active", t.dataset.tab === name));
    document.querySelectorAll(".tab-panel").forEach((p) => p.classList.toggle("active", p.id === "tab-" + name));
    if (name === "records") loadRecordsList();
  }

  // Event bindings
  document.querySelectorAll(".tab").forEach((t) => t.addEventListener("click", () => switchTab(t.dataset.tab)));
  document.getElementById("chkCoords").addEventListener("change", renderBoard);
  document.getElementById("chkAutoSave").addEventListener("change", async (e) => {
    await api("/api/settings", { auto_save: e.target.checked });
  });

  for (const [id, key] of [["inputRed", "red_player"], ["inputBlack", "black_player"]]) {
    document.getElementById(id).addEventListener("change", async (e) => {
      await api("/api/settings", { [key]: e.target.value });
    });
  }

  document.getElementById("btnNew").addEventListener("click", async () => {
    const st = await api("/api/new", {
      red_player: document.getElementById("inputRed").value,
      black_player: document.getElementById("inputBlack").value,
    });
    updateState(st);
    showToast("已开始新对局");
  });

  document.getElementById("btnUndo").addEventListener("click", async () => {
    updateState(await api("/api/undo", {}));
  });

  document.getElementById("btnFlip").addEventListener("click", () => {
    flipped = !flipped;
    renderBoard();
  });

  document.getElementById("btnBaseline").addEventListener("click", async () => {
    try {
      const st = await api("/api/baseline-move", {});
      playClick(st.in_check ? "check" : "move");
      updateState(st);
    } catch (err) {
      showToast(err.message);
    }
  });

  document.getElementById("btnDraw").addEventListener("click", async () => {
    updateState(await api("/api/draw", {}));
  });

  document.getElementById("btnResign").addEventListener("click", async () => {
    updateState(await api("/api/resign", {}));
  });

  document.getElementById("btnSave").addEventListener("click", async () => {
    try {
      const rec = await api("/api/records/save", {});
      showToast(`棋谱已保存 (${rec.game_id})`);
      loadRecordsList();
    } catch (err) {
      showToast(err.message);
    }
  });

  document.getElementById("btnFirst").addEventListener("click", () => { stopAutoPlay(); jumpToPly(0); });
  document.getElementById("btnPrev").addEventListener("click", () => {
    stopAutoPlay();
    const cur = isLiveMode() ? state.history.length : viewPly;
    jumpToPly(cur - 1);
  });
  document.getElementById("btnNext").addEventListener("click", () => {
    stopAutoPlay();
    const cur = isLiveMode() ? state.history.length : viewPly;
    jumpToPly(cur + 1);
  });
  document.getElementById("btnLast").addEventListener("click", () => { stopAutoPlay(); jumpToPly(state.history.length); });

  document.getElementById("btnPlay").addEventListener("click", () => {
    if (playTimer) { stopAutoPlay(); return; }
    if (!state || state.history.length === 0) return;
    if (isLiveMode()) jumpToPly(0);
    document.getElementById("btnPlay").textContent = "⏸";
    playTimer = setInterval(() => {
      const cur = isLiveMode() ? state.history.length : viewPly;
      if (cur >= state.history.length) {
        stopAutoPlay();
        return;
      }
      jumpToPly(cur + 1);
      playClick("move");
    }, 650);
  });

  document.getElementById("btnResumeHere").addEventListener("click", async () => {
    if (isLiveMode()) return;
    updateState(await api("/api/truncate", { ply: viewPly }));
    showToast("已从当前复盘局面继续对弈");
  });

  document.getElementById("btnRefreshRecords").addEventListener("click", loadRecordsList);

  document.getElementById("btnCopyFen").addEventListener("click", async () => {
    await navigator.clipboard.writeText(document.getElementById("txtFen").value);
    showToast("已复制 FEN");
  });

  document.getElementById("btnLoadFen").addEventListener("click", async () => {
    try {
      const fen = document.getElementById("txtFen").value.trim();
      updateState(await api("/api/new", { fen }));
      showToast("已按指定 FEN 开局");
    } catch (err) {
      showToast(err.message);
    }
  });

  async function exportPgn(format) {
    const res = await fetch(`/api/export/pgn?format=${format}`);
    document.getElementById("txtPgn").value = await res.text();
    showToast(`已导出 ${format} 格式 PGN`);
  }
  document.getElementById("btnExportPgnCn").addEventListener("click", () => exportPgn("Chinese"));
  document.getElementById("btnExportPgnIccs").addEventListener("click", () => exportPgn("ICCS"));
  document.getElementById("btnExportPgnUci").addEventListener("click", () => exportPgn("UCI"));

  document.getElementById("btnImportPgn").addEventListener("click", async () => {
    try {
      const pgn = document.getElementById("txtPgn").value;
      const st = await api("/api/import/pgn", { pgn });
      state = st;
      viewPly = 0;
      switchTab("moves");
      renderUI();
      showToast(`已导入 PGN（共 ${st.history.length} 步）`);
    } catch (err) {
      showToast(err.message);
    }
  });

  // Boot
  api("/api/state").then(updateState).catch((e) => showToast(e.message));
})();
