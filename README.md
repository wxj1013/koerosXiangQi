# KoerosXiangQi

高性能中国象棋对弈环境，面向后续自对弈训练与 Elo 评测。

当前阶段：**规则引擎 + 棋谱记录 + Web 对弈界面 + UCCI/UCI 通用协议** 已完成；**还没有训练好的强力 AI**（仅有弱基线供测试）。

---

## 快速开始

先编译 CLI（产物不提交到 git）：

```bash
go build -o koeros-xq ./cmd/koeros-xq
# Windows:
# go build -o koeros-xq.exe ./cmd/koeros-xq
```

```powershell
# 方式一：双击（会自动 go build）
start_gui.bat

# 方式二：命令行
.\koeros-xq.exe serve --addr 127.0.0.1:8765 --records records/games.jsonl --open
```

浏览器打开：**http://127.0.0.1:8765**

> 注意：默认不用 `8080`，因为本机 Steam 常占用该端口。

### 界面怎么下

1. 红方先走：点己方棋子 → 点绿色落点
2. 「基线走一步」：弱电脑替当前方走一步（贪心吃子，不是强 AI）
3. 对局结束后棋谱会自动写入 `records/games.jsonl`
4. 右侧可复盘、导入/导出 PGN、浏览棋谱库

---

## 目录结构

```
KoerosXiangQi/
├── cmd/koeros-xq/main.go          # CLI 入口（serve / worker / engine / arena …）
├── internal/
│   ├── engine/                    # ★ 核心：规则、着法生成、记谱、张量编码
│   ├── record/                    # 棋谱 JSONL / PGN
│   ├── protocol/                  # UCCI + UCI 协议
│   ├── arena/                     # 多线程 Elo 对战
│   ├── worker/                    # Python 训练用二进制向量化环境
│   └── web/                       # Web GUI 后端 + 内嵌前端
├── python/
│   ├── koeros_xq/                 # Python SDK（环境、数据集、UCI 适配器）
│   └── examples/                  # 自对弈 / 随机 AI 示例
├── records/                       # 运行后生成的棋谱（.jsonl）
├── start_gui.bat                  # Windows 一键编译并启动 GUI
└── go.mod
```

> 二进制不入库：请先 `go build -o koeros-xq ./cmd/koeros-xq`（Windows 可用 `koeros-xq.exe`）。`.gitignore` 已忽略预编译产物。

---

## 推荐阅读顺序

按「从棋盘规则 → 棋谱 → 对外接口 → 训练桥」往下读即可。标了 ★ 的是主干。

### 第一层：搞清「一盘棋」怎么在内存里表示

| 顺序 | 文件 | 看什么 |
|------|------|--------|
| 1 | `internal/engine/types.go` | 颜色、棋子、格子、`Move`、结果、开局 FEN |
| 2 | `internal/engine/tables.go` | 预计算着法表、Zobrist、**2086 维动作空间** |
| 3 | `internal/engine/board.go` | `Position`、走子/悔棋、重复局面、终局判定 |
| 4 | `internal/engine/movegen.go` | 伪合法着法 → 合法着法、将军检测、Perft |
| 5 | `internal/engine/notation.go` | ICCS(`a0-i9`) / UCI(`a1-i10`) / 中文纵线 |
| 6 | `internal/engine/tensor.go` | `(16,10,9)` 观测张量、合法动作 mask |

读完这一层，你就知道引擎如何保证规则正确，以及以后神经网络的输入/输出长什么样。

相关测试（建议对照着跑）：`internal/engine/engine_test.go`

### 第二层：棋谱如何记录（训练数据从哪来）

| 顺序 | 文件 | 看什么 |
|------|------|--------|
| 7 | `internal/record/record.go` | `GameRecord`、JSONL 追加、PGN 导入导出 |

每局 JSONL 一行，含 `moves` / `uci_moves` / `chinese_moves`，以及每步 `samples`（`action_id`、`canonical_action_id`，预留了 `policy` / `value` 给后续 MCTS）。

### 第三层：人怎么下、外面引擎怎么接

| 顺序 | 文件 | 看什么 |
|------|------|--------|
| 8 | `internal/web/server.go` | HTTP API：走子、悔棋、复盘、存谱 |
| 9 | `internal/web/static/app.js` | 前端棋盘交互（点选、高亮、复盘） |
| 10 | `internal/protocol/ucci_uci.go` | UCCI/UCI 服务端 + 外部引擎客户端 + 弱基线 |
| 11 | `internal/arena/arena.go` | 两引擎并发对战、Elo / 95% CI / LOS |

### 第四层：以后训练 AI 时会用到的桥

| 顺序 | 文件 | 看什么 |
|------|------|--------|
| 12 | `internal/worker/worker.go` | 二进制 stdio 协议，批量 `reset` / `step` |
| 13 | `python/koeros_xq/env.py` | `VecXiangQiEnv`：Python 侧向量化环境 |
| 14 | `python/koeros_xq/dataset.py` | 从 JSONL 读出训练样本 |
| 15 | `python/koeros_xq/uci_adapter.py` | 把 Python 模型包装成 UCCI/UCI 引擎 |
| 16 | `cmd/koeros-xq/main.go` | 把以上能力串成命令行子命令 |

示例脚本：

- `python/examples/demo_env.py` — 自对弈吞吐 + 张量一致性
- `python/examples/demo_random_ai.py` — 可被 `arena` 调用的随机 UCI 引擎

---

## 数据流（一眼看懂架构）

```
┌─────────────┐     JSONL/PGN      ┌──────────────┐
│  Web GUI    │ ─────────────────► │   records/   │
│  人对弈     │                    │  games.jsonl │
└──────┬──────┘                    └──────▲───────┘
       │                                  │
       ▼                                  │
┌─────────────┐   MakeMove / FEN   ┌──────┴───────┐
│engine.Pos.  │ ◄─────────────────►│   record     │
└──────┬──────┘                    └──────────────┘
       │
       ├──── protocol ──► UCCI/UCI ──► arena Elo 对战
       │
       └──── worker ────► Python VecXiangQiEnv ──► 以后的自对弈训练
```

---

## 常用命令

```powershell
# 编译
go build -o koeros-xq.exe ./cmd/koeros-xq

# 跑全部测试
go test ./...

# 规则正确性 + 速度（标准 Perft）
.\koeros-xq.exe perft --depth 4

# 多核随机自对弈吞吐
.\koeros-xq.exe selfplay-bench --games 2000

# 作为 UCCI/UCI 引擎（弱基线）
.\koeros-xq.exe engine --mode greedy

# 两个引擎打 Elo（可换你自己的 Python AI）
.\koeros-xq.exe arena `
  --engine-a ".\koeros-xq.exe engine --mode greedy" --proto-a ucci `
  --engine-b "D:\condaenvs\py311\python.exe python\examples\demo_random_ai.py" --proto-b uci `
  --games 10 --concurrency 2

# Python 向量化环境冒烟
D:\condaenvs\py311\python.exe python\examples\demo_env.py
```

---

## 关键约定（读代码时要记住）

| 概念 | 约定 |
|------|------|
| 格子编号 | `sq = rank*9 + file`，红方底线 `rank=0`，黑方底线 `rank=9`，文件 `a..i` → `0..8` |
| UCCI / ICCS | `a0`–`i9`（如 `h2e2`） |
| UCI（Pikafish 等） | `a1`–`i10`（如 `h3e3`） |
| 动作空间 | 固定 **2086** 维；黑方视角时做 180° 翻转（`Flip180`） |
| 观测张量 | `(16, 10, 9)`：己方 7 平面 + 对方 7 平面 + 自然限着 + 行棋方 |
| 棋谱主格式 | `records/games.jsonl`（训练用）；PGN 用于对外交换 |

---

## 当前能力 vs 下一步

| 已有 | 尚未做 |
|------|--------|
| 完整规则引擎（含长将、困毙等） | 神经网络 / MCTS 搜索 AI |
| Web 人对弈 + 棋谱复盘 | 「人机对战」一键模式（可加） |
| JSONL 训练级棋谱 | 自对弈数据生成流水线 |
| UCCI/UCI + Elo arena | 真正的强模型权重 |

你先下两盘没问题；棋谱会落在 `records/games.jsonl`。等你准备训练 AI 时，从 `python/koeros_xq/env.py` 和 `dataset.py` 接上去即可。
