# kkdesk 桌面性能报告 · 2026-12-01

基线为 `f1ecaa8`（0.1.0-beta.4）。分段复测的基线二进制只加了测量标记和无窗口解码选项。机器为 Mac mini M4（10 核、16 GiB）、macOS 26.6（25G72）、Go 1.27.2。显示器以 60 Hz 运行，系统报告 4608×2592 渲染像素和 2304×1296 逻辑点。视频为 1920×1080、目标 60 fps、自动 8 Mbps，使用原有 NV12 和 VideoToolbox H.264。实验使用回环网卡、独立配置目录和 `TANGO_LAUNCH_BACKGROUND=1`。

原始 JSONL、运行日志、`ps` 和负载采样位于 `/Users/admin/min/outputs/kkdesk-perf/2026-12-01/`。下文用该目录下的子目录名定位原始数据。

## 本地延迟与帧率

未改动的 beta.4 第一轮动画自连（`01-baseline-motion`，45 秒）得到 45.7 fps 和 p50/p95 23.5/27.9 ms。采集时戳到编码输出 8.9 ms、编码后到发送 0.1 ms、接收后解码 0.9 ms、送显到下一次垂直同步估算 11.1 ms。与 11 月报告的 30.7 fps、33.0/49.8 ms 相比，桌面模式、负载和动画条件有差异。因此以本次配对测试为优化基线。

`18-session-pairs` 每个场景按 A/B/B/A 运行，两组各两轮。每轮 18 秒，稳态汇总剔除首两条和最后一条统计记录。端到端分位数按合并后的帧计算，CPU 为每秒进程 CPU% 的均值，RSS 为每两秒采样的中位数。丢包报告为 0.00%。

| 稳态指标 | 基线 | 优化后 |
|---|---:|---:|
| 可见自连，采集到发送 p50 / p95 | 8.89 / 13.89 ms | 8.42 / 14.54 ms |
| 可见自连，采集到下一次刷新时点 p50 / p95 | 21.08 / 27.03 ms | 20.74 / 27.06 ms |
| 可见自连，控制端 fps | 48.4 | 44.1 |
| 可见自连，动画源 fps 中位数 | 60.0 | 51.7 |
| 可见自连，1 分钟负载中位数 | 6.6 | 7.6 |
| 无控制端窗口，有动画，采集到发送 p50 / p95 | 9.43 / 11.95 ms | 9.16 / 11.17 ms |
| 无控制端窗口，有动画，控制端解码 fps | 47.2 | 46.1 |
| 无控制端窗口，有动画，动画源 fps 中位数 | 57.1 | 52.2 |

可见自连的 p50 下降 0.34 ms、p95 相差 0.03 ms，落在轮间波动内。该轮可见自连的帧率下降与动画源降频同时出现，单机结果不足以建立帧率提升。可见自连在同一显示器上同时合成动画和控制端窗口。为避免画面递归，ScreenCaptureKit 还必须生成排除本应用的采集画面。UI 一侧的下一次垂直同步是上屏最早可能时点，实际扫描出屏可能再等一帧以上。

换用和 11 月历史测量相同的 960×540 动画窗口，按 A/B/B/A 进行四轮 23 秒复测（`20-rechecks/motion`，1 分钟负载均值在 4.90–6.13）。稳态 p50/p95 为 26.43/28.54 → 25.39/28.98 ms，帧率为 49.6 → 47.8 fps。两次配对均测到 p50 小幅下降，p95 和帧率尚未达到验收目标。

单独打开动画并运行 `capdiag -exclude '' -secs 12`，基线连续三轮各采集 720 帧，达到 **60.0 fps**（`03-baseline-capdiag`），共 2/2,157 个交付间隔超过 25 ms。编码调用到输出中位数 9.70–9.87 ms。源画面显示时间戳通常比 SCK 回调晚约 11 ms，编码能在该显示时间戳前约 1.3 ms 产出。SCK 回调已经提前交帧，等到源显示时点才调用编码会浪费这段重叠时间。可见自连的送显调用约 0.08 ms，主要等待发生在此后的垂直同步。AVSampleBufferDisplayLayer 在现有路径以 `DisplayImmediately` 立即接受 VideoToolbox 的像素缓冲。

### 参数实验

| 实验（`12-video-trials`） | 数据 | 处理 |
|---|---|---|
| SCK 最小间隔从 0.9 降至 0.5 个刷新周期 | 原设置两轮 36.8 / 40.5 fps，实验 34.8 / 38.6 fps。编码调用中位数由 9.12–9.22 ms 变为 9.77–10.40 ms | 撤回 |
| SCK `captureResolution=Nominal` | 24.0 / 44.4 fps。低负载基线已经能交付 60 fps | 撤回 |
| VT `MaxFrameDelayCount=0` | 两轮都返回 `-12900`（属性不受支持） | 撤回 |
| VT `PrioritizeEncodingSpeedOverQuality` | 两轮都返回 `-12900` | 撤回 |

现行 SCK 配置已经用 `width/height` 缩放并直接输出 NV12，`queueDepth=3`，sRGB/BT.709，光标独立传输。历史深度 6 实验无收益。VT 已启用实时、禁用重排并优先使用低延迟码控，关键帧最长间隔为 2 秒。可见自连复测中编码完成到 Pion 发送的中位数为 0.12 ms，Annex-B 与 RTP 的拷贝、分包和发送锁就在这个区间。保留现有传输路径与重传语义。未观察到需要靠降低画质、缩短关键帧间隔或缩短恢复窗口来解决的瓶颈。

## CPU 与内存

空闲数据来自 `14-idle-pairs`。每个状态启动独立进程，舍去起始两次采样，余下十个 `ps` 样本取中位数。macOS 权限检查原来每 2 秒唤醒主窗口重建。现在窗口获焦和正常绘制时刷新权限状态，授权对话框打开时继续定时检查。远控会话中的辅助功能状态检查遵循原有节奏。

| 状态与角色 | CPU 基线 → 优化后 | RSS 基线 → 优化后 |
|---|---:|---:|
| 应用启动后空闲，被控关闭 | 0.85% → 0.00% | 172.3 → 118.0 MiB |
| 应用启动后空闲，被控等待连接 | 0.75% → 0.00% | 137.1 → 175.9 MiB |
| 可见动画自连，被控端 | 10.87% → 10.49% | 178.2 → 146.0 MiB |
| 可见动画自连，控制端 | 9.61% → 8.43% | 194.2 → 172.3 MiB |
| 无窗口解码，有动画，被控端 | 10.77% → 9.95% | 186.0 → 141.3 MiB |
| 无窗口解码，有动画，控制端 | 3.71% → 3.60% | 85.4 → 77.0 MiB |
| 无窗口解码，停用动画，被控端 | 9.45% → 10.40% | 201.2 → 197.5 MiB |
| 无窗口解码，停用动画，控制端 | 3.32% → 3.74% | 86.4 → 85.4 MiB |

等待连接的 RSS 在同一次运行中可波动约 74 MiB。短时 RSS 包含运行时、Tango 和原生图面，只用于描述观测。动画自连的 CPU 也受交付帧数影响。未启动动画的共享桌面仍受到其他进程绘制影响，实测仍交付 44.5–47.3 fps。因此静态场景本轮没有可归因于优化的 CPU 下降。SCK 已跳过 `Idle` 回调，进一步做逐帧像素相等判断会增加一次像素读回。鼠标由独立通道发布，现有定时和恢复关键帧机制保留。

会话统计复用分段名，并按值保存时钟状态。会话只使用最新一秒的聚合，完整历史留在显式请求的 JSONL 中。默认输出到 `io.Discard` 时跳过 JSON 构造。以五轮、每轮 50,000 帧的 `BenchmarkViewerFrameStats` 测量默认控制端统计路径（`09-stats-benchmark`）。

| 每帧统计开销 | 基线 | 优化后 |
|---|---:|---:|
| 中位时间 | 669.1 ns | 107.7 ns |
| 分配字节 | 468 B | 96 B |
| Go 分配次数 | 6 | 小于 1，基准按整数显示为 0 |

旧路径以 60 fps 保存控制端 5 条 `time.Duration` 样本流，每小时可多保留约 8.2 MiB 样本数据，另有切片容量和时钟样本。默认会话移除了这部分随会话时长增长的内存。空闲时地址簿探测仍每 10 秒运行，空地址簿没有网络目标。被控监听由阻塞 Accept 驱动，远端服务按配置启动。以上 CPU 口径为进程占一个逻辑核的比例，WindowServer 和 VT XPC 数据另在原始日志中。未使用 `vmmap` 或依赖 purego/Metal 栈的 CPU pprof 归因。

## 启动、页面与连接首帧

### 主窗口和页面切换

七组交替启动（`08-ui-pairs`）。每次用新的配置目录、预生成的设备记录、启用被控监听。主窗口可见并能查到「对方地址」输入框作为可交互标记，页面切换以动作发出到该页特有控件可见为止。应用进程为冷启动，macOS 文件缓存与 WindowServer 连续运行。

| 指标（中位数） | 基线 | 优化后 |
|---|---:|---:|
| 启动到主窗口可交互 | 725.27 ms | 358.47 ms |
| 启动后立即打开我的设备，到设备行可见 | 746.54 ms | 378.17 ms |
| 我的设备切换 | 21.25 ms | 22.49 ms |
| 设置切换 | 58.29 ms | 53.42 ms |
| 文件传输切换 | 31.97 ms | 40.76 ms |

系统快照移离启动热路径，macOS 的 GPU 与显示信息仍由 `system_profiler` 提供给当次的诊断日志。它原来同步执行，反复占用约数百毫秒。文件传输第一次切换在此次启动序列慢约 9 ms，单轮波动与切换耗时同量级。配置、身份和仅正式版的更新启动维持原顺序。Linux 的 OpenH264/GStreamer 等到首帧需要解码时才初始化。Tango 自身的调度与字形首次构建包含在页面时间内。

### 首帧分段

七组本机连接使用显式自动接受，免除人工确认耗时（`10-first-frame-pairs`）。同一墙钟记录事件，表内为分别取的阶段中位数，合计行由逐轮总耗时中位数得到。

| 阶段 | 基线 | 系统快照异步后 |
|---|---:|---:|
| 控制端进程进入 main → 发起连接 | 502.92 ms | 128.67 ms |
| 信令开始 → SDP 答复验证 | 2.53 ms | 3.18 ms |
| 验证 SDP → ICE Connected | 0.26 ms | 0.42 ms |
| ICE Connected → DTLS Connected | 0.67 ms | 0.89 ms |
| DTLS Connected → 数据通道就绪并开始认证 | 0.72 ms | 0.92 ms |
| 认证开始 → auth v2 成功 | 0.36 ms | 0.72 ms |
| 认证成功 → 第一个关键帧发出 | 496.79 ms | 506.03 ms |
| 第一个关键帧发出 → 第一帧成功解码 | 53.83 ms | 63.82 ms |
| 第一帧解码 → 下一次刷新时点 | 13.47 ms | 5.68 ms |
| 控制端 main → 第一帧刷新时点 | **1112.15 ms** | **675.50 ms** |
| 发起连接 → 第一帧刷新时点 | 576.04 ms | 577.50 ms |

对无应用或隐私窗口排除的采集，使用仅在屏窗口的 SCK 内容查询，随后直接创建整屏过滤器。指定应用排除或隐私窗口时仍查询完整内容。候选查询的同二进制交替实验（`15-capture-cold`）中，内容列表中位数 65.4 → 33.9 ms。按生产条件显式禁用本机窗口排除、关闭控制端显示，再做同二进制三组配对（`20-rechecks/sck`），查询中位数 104.7 → 44.1 ms，发起连接到首次解码 1097.7 → 838.7 ms。后者从 533 到 1943 ms 波动，不能归因于查询本身。已经打开的控制端发起连接后，认证至关键帧仍受 SCK 启动与第一张图交付支配。连接中的身份验证与人工确认仍在视频开始前完成。

## Windows 审查与真机步骤

- DXGI 的两段节奏是上一次交付之后按帧率等待，以及 `AcquireNextFrame` 在有新画面时立即返回，最长等待约一帧。静态桌面每秒可补发一帧。真机比较 60/120 Hz 时的 `AcquireTotal`、`AccumulatedFrames` 与超时计数，确认 GTX、AMD 或 Intel 驱动上哪个环节在积帧。带日志的 `kkdesk.exe -selftest -fps 60` 输出第一帧和平均等待诊断。
- Media Foundation 编码器已尝试通过 `ICodecAPI` 启用 `CODECAPI_AVLowLatencyMode`，解码器也设置该属性。真机对硬件及软件回退分别记录实际 MFT、属性返回状态和首帧、稳态 p50/p95。驱动是否落实低延迟配置需要在真机测量。
- 当前 D3D11 显示用双缓冲 flip-discard 和 `Present(0, 0)`。比较可等待交换链时，可用 PresentMon 或 GPUView 测量 present 排队和显示时点。候选为 `DXGI_SWAP_CHAIN_FLAG_FRAME_LATENCY_WAITABLE_OBJECT` 加 `IDXGISwapChain2::SetMaximumFrameLatency(1)`。需同时验证 `ResizeBuffers` 标志、窗口最小化恢复、设备丢失和移动到不同刷新率的显示器。延迟等待应避开 UI 线程。
- 建议真机以同一 1080p60 设置分别运行 Mac→Windows 和 Windows→Mac，各三轮，每轮 60 秒，记录静止与持续动画、进程 CPU 与工作集、丢包、阶段时间和首帧。用 `-log` 原始文件与 `scripts/summary`，检查跨机时钟是否同步。拍摄源与目标屏同画面可核对实际出屏时间。

## 功能回归

- `gofmt -l .` 无输出，macOS `go vet ./...`、`go test -count=1 ./...` 和 Linux 无 CGO 的 `go vet ./...` 通过。Windows amd64 CGO 在本机 MinGW GCC 16.2 和 Ubuntu 22.04 的 MinGW GCC 10 下均完成交叉链接。旧版 SDK 需要显式指定 Windows 10 目标，以及补齐 `IMFShutdown` 接口和 GOP 属性 GUID。交叉链接日志见 `22-final-checks` 和 `16-checks/ubuntu22-final-link.log`。
- beta.4 原版与优化版分别担当被控端和控制端，通过真实 macOS 自连完成 auth v2 并解码画面，两方向分别显示 199 和 137 帧（`20-rechecks/interop`）。Go 手机协议夹具随套件执行，实体手机待复验。
- 额外的 `TestE2ERemote` 通过。导航端到端用例等待「接受」时，应用在首连「核对对方设备码」对话框中等待。配对端到端用例在「安全」页等待手机名。两个超时均用未修改的 beta.4 复现，日志见 `16-checks/gui-e2e.log` 和 `21-baseline-e2e/gui-e2e.log`。

## 复测命令

```sh
base=/Users/admin/min/outputs/kkdesk-perf/2026-12-01
mkdir -p "$base/repro/bin"
go build -o "$base/repro/bin/kkdesk" .
go build -o "$base/repro/bin/anim" ./scripts/anim
go build -o "$base/repro/bin/capdiag" ./scripts/capdiag
go build -tags tango_dev -o "$base/repro/bin/desktop-ui" .

PORT=22940 KKDESK_PERF_TRACE=1 ANIM_ARGS='-w 960 -h 540' \
  KKDESK_BIN="$base/repro/bin/kkdesk" ANIM_BIN="$base/repro/bin/anim" \
  scripts/loopback.sh "$base/repro/motion" 30
PORT=22940 DECODE_ONLY=1 KKDESK_EXCLUDE_SELF=0 \
  KKDESK_BIN="$base/repro/bin/kkdesk" ANIM_BIN="$base/repro/bin/anim" \
  scripts/loopback.sh "$base/repro/decode" 30
python3 scripts/perf-ui.py "$base/repro/bin/desktop-ui" "$base/repro/ui" \
  --allow-remote --idle-samples 12
go test ./internal/stats -run '^$' -bench BenchmarkViewerFrameStats \
  -benchmem -benchtime=50000x -count=5
```

无显示模式只记录解码完成和帧率，`summary` 的上屏延迟字段显示 0.0。复测静态桌面时须关掉动画并冻结其余桌面内容，`STATIC=1` 只负责前者。
