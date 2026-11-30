# kkdesk Linux 远控阶段 0 验证报告

日期 2026-11-30

五项探测均在 Lima 的 Ubuntu 24.04.5 arm64 上通过。Tango 使用 kkdesk 锁定的 `v0.2.2-0.20261124110843-ed116886df41`。虚拟机配置为 4 vCPU、4 GiB RAM，使用 Go 1.27.4、GTK 3.24.41、GStreamer 1.24.2，以及 1280×800×24 的 Xvfb :99 和 Openbox。Tango 在此环境选择 CPU 画布，GStreamer 的 GL 显示使用 Mesa llvmpipe。实测范围为这台 VM 上的本地 X11。Wayland/XWayland、硬件 GL/VA-API、其他发行版及实体机性能留待后续实机验收。

五个独立命令在 `cmd/linuxspike/`，使用 `linuxspike` 构建标签和现有 purego 模块。五个命令均通过 `CGO_ENABLED=0` 的 Linux arm64 构建、amd64 交叉构建及探测包的 `go vet`。仓库默认路径的 `go vet ./...` 和 `go test -count=1 ./...` 在 arm64 VM 上通过。截图、原始日志和抽取的首个 H.264 访问单元统一归档。 [证据目录](/Users/admin/min/outputs/kkdesk-linux-spike)

## 1. Tango NativeView 与 PassInput

**能收到。** 通过 kkdesk 正在使用的 `uihost.NativeHost`（内部调用 `ui.NativeView`）嵌入有独立 GdkWindow 的 `GtkDrawingArea`，并按会话窗口的方式设置焦点。用 `xdotool` 从画布边缘移动到嵌入矩形内两点，依次点击左键、上下滚动并按 `A`。打开 PassInput 后，Tango 的 `PointerEvents` 收到移动、按下和释放，`WheelFor` 收到 `dy=-40` 和 `dy=40`，`EventsFor` 收到 HID `0x04` 的按下和释放。关闭 PassInput 后，GTK widget 的信号处理器收到同一组鼠标动作，Tango 仍收到有焦点的 `A` 键。这个对照确认 PassInput 改变了嵌入区域的鼠标事件归属。保留现有 Tango 版本即可。 [开启日志](/Users/admin/min/outputs/kkdesk-linux-spike/passinput-on.log) · [关闭日志](/Users/admin/min/outputs/kkdesk-linux-spike/passinput-off.log) · [嵌入截图](/Users/admin/min/outputs/kkdesk-linux-spike/passinput-on.png)

## 2. GTK 视频 widget 嵌入

**两个 sink 均能显示和缩放。** 将 I420 的 320×180 SMPTE 彩条分别通过 `glupload ! glcolorconvert ! gtkglsink` 和 `videoconvert ! gtksink` 输出。从 sink 的 `widget` 属性取 GtkWidget 交给 NativeHost，等 GTK 主循环将其挂入窗口后启动管线。Tango 窗口从 672×432 改到 896×560，widget 分配从 624×384 改到 848×512，彩条始终留在距客户区四边 24 px 的嵌入框内并维持 16:9。GL 路径需要可工作的 GL 上下文和 `gstreamer1.0-gl`，虚拟机刚开始缺这个包。软件路径接受系统内存中的 BGRx/BGRA。 [GL 初始截图](/Users/admin/min/outputs/kkdesk-linux-spike/gtkglsink-initial.png) · [GL 放大截图](/Users/admin/min/outputs/kkdesk-linux-spike/gtkglsink-resized.png) · [软件初始截图](/Users/admin/min/outputs/kkdesk-linux-spike/gtksink-initial.png) · [软件放大截图](/Users/admin/min/outputs/kkdesk-linux-spike/gtksink-resized.png) · [GL 日志](/Users/admin/min/outputs/kkdesk-linux-spike/gtkglsink.log) · [软件日志](/Users/admin/min/outputs/kkdesk-linux-spike/gtksink.log)

**启动顺序有约束。** 在 NativeHost 的 `Create` 内直接切换到 PLAYING 时，两个 sink 都会发现 widget 尚无顶层窗口，并主动创建独立 GtkWindow。随后 Tango 挂载会报 `Can't set a parent on widget which has a parent`。探测程序默认从 `Create` 返回 widget，再通过 GLib idle 回调启动管线，日志确认 `parented=true`。`-early-start` 可复现提前启动。 [GStreamer 1.24.2 源码](https://github.com/GStreamer/gstreamer/blob/1.24.2/subprojects/gst-plugins-good/ext/gtk/gstgtkbasesink.c#L369) · [提前启动截图](/Users/admin/min/outputs/kkdesk-linux-spike/gtkglsink-early.png) · [提前启动日志](/Users/admin/min/outputs/kkdesk-linux-spike/gtkglsink-early.log)

## 3. XShm 根窗口采集

**通过。** libX11、libXext 和 libc 经 purego 加载。使用 MIT-SHM 和 SysV 共享内存连续抓取 1280×800 根窗口，预热 10 帧后测 200 帧。`XShmGetImage` 中位数 **0.325 ms**，P95 **0.865 ms**，平均 **0.382 ms**，最大 **1.845 ms**。计时范围是单次抓取调用，PNG 转换和写盘在计时结束后执行。根窗口深度 24，XImage 实际为 32 bpp、LSBFirst、每行 5120 字节，RGB 掩码为 `0xff0000/0xff00/0xff`。末帧由 BGRX 转成 PNG，与同一静态桌面的 ImageMagick `import -window root` 参考帧对比，绝对差异为 **0 像素**。 [测量日志](/Users/admin/min/outputs/kkdesk-linux-spike/xshm.log) · [XShm PNG](/Users/admin/min/outputs/kkdesk-linux-spike/xshm.png) · [参考 PNG](/Users/admin/min/outputs/kkdesk-linux-spike/xshm-reference.png) · [像素对比](/Users/admin/min/outputs/kkdesk-linux-spike/xshm-compare.log)

## 4. XTest 注入

**通过。** 通过 purego 调用 libXtst 的 `XTestFakeMotionEvent`、`XTestFakeButtonEvent`、`XTestFakeKeyEvent`。XTEST 2.2 接收端 `xev` 收到根坐标 (161,170) 的移动、按钮 1 和滚轮按钮 4/5/6/7 的成对按下和释放，以及 `a`（该键盘布局下 keycode 38）的按下和释放。日志显示这些是 X 服务器交付的事件（`synthetic NO`）。 [注入日志](/Users/admin/min/outputs/kkdesk-linux-spike/xtest.log) · [接收窗口几何](/Users/admin/min/outputs/kkdesk-linux-spike/xtest-window.log) · [xev 原始日志](/Users/admin/min/outputs/kkdesk-linux-spike/xev.log)

## 5. GStreamer H.264 往返与思科 OpenH264

**GStreamer 往返通过。** 编码端将 1280×800 BGRA 经 `videoconvert` 转 I420，再交给 `x264enc tune=zerolatency speed-preset=ultrafast` 和 `h264parse`。输出 caps 为 `stream-format=byte-stream,alignment=au`。首个访问单元 14,900 字节，含 SPS、PPS、IDR，使用另一条 `appsrc ! h264parse ! avdec_h264 ! appsink` 管线解回 1280×800 I420，解码缓冲区 1,536,000 字节。解码器使用 `max-threads=2 thread-type=slice`，逐帧拉取且无需 EOS。10 帧预热后测 120 帧，每帧提交后等待输出，60/1 为 caps 声明的帧率。计时含 appsrc 输入复制、异步管线等待及编码结果读取，覆盖本地编解码，不含采集、传输和显示。首帧的编码和解码分别耗时 9.38 ms 和 6.95 ms。 [原始测量](/Users/admin/min/outputs/kkdesk-linux-spike/codec.log) · [首个 x264 访问单元](/Users/admin/min/outputs/kkdesk-linux-spike/x264-first.h264)

| 测量段 | 中位数 | P95 | 平均 | 最大 |
|---|---:|---:|---:|---:|
| BGRA 提交至 Annex-B 字节 | 3.094 ms | 3.633 ms | 3.180 ms | 5.895 ms |
| Annex-B 提交至解码 sample | 0.474 ms | 0.864 ms | 0.559 ms | 1.826 ms |
| 编解码往返 | 3.639 ms | 4.480 ms | 3.739 ms | 7.721 ms |

**思科下载及单帧编码通过。** 选用官方发布页列出的固定探测版本 **v2.6.0，SONAME 8**。VM 发出的 HTTP 和 HTTPS 下载均返回 200，内容逐字节相同。 [官方发布页](https://github.com/cisco/openh264/releases/tag/v2.6.0) · [HTTP 响应头](/Users/admin/min/outputs/kkdesk-linux-spike/cisco-http.headers) · [HTTPS 响应头](/Users/admin/min/outputs/kkdesk-linux-spike/cisco-https.headers) · [大小与校验和日志](/Users/admin/min/outputs/kkdesk-linux-spike/cisco-checksums.log)

| 项目 | 实测值 |
|---|---|
| HTTP URL | `http://ciscobinary.openh264.org/libopenh264-2.6.0-linux-arm64.8.so.bz2` |
| HTTPS URL | `https://ciscobinary.openh264.org/libopenh264-2.6.0-linux-arm64.8.so.bz2` |
| 压缩包大小 | 619,371 字节 |
| 压缩包 SHA-256 | `a78aea7970150f46bcd3bb7994c9e6dd90bd7a9ea785920f5a73f6964e3fcda7` |
| 解压后 ELF 大小 | 1,492,120 字节 |
| 解压后 ELF SHA-256 | `12e7b33623667cdab0e575170c147b1b36eadb77d0d2aa7ceb5afd3e58902140` |

经 purego 加载解压后的 ELF，调用 `WelsCreateSVCEncoder`，从函数指针表调用 `Initialize` 和 `EncodeFrame`。320×192 I420 首帧编码耗时 **0.709 ms**，输出 280 字节，包含 NAL 类型 7、8、5。用 GStreamer 的独立解码管线解回 320×192 I420，共 92,160 字节。思科库的解码入口、正式下载交互、断网和校验失败场景属于后续验收。 [编码和解码日志](/Users/admin/min/outputs/kkdesk-linux-spike/codec.log)

## 设计需要修订的地方

1. §4.3 写明视频 widget 的生命周期顺序。GTK 主线程在 `Create` 内读取并持有 widget，Tango 挂载后再让管线进入 PAUSED/PLAYING。释放时协调管线停止及引用归还。PassInput 验证结果可以替换原风险描述。键盘继续走显式设置的 Tango 焦点。
2. §4.3 和 §4.4 补足显示管线的 caps 及系统包。GTK GL sink 接受 RGBA GLMemory，I420 路径采用 `glupload ! glcolorconvert ! gtkglsink`，软件路径采用 `videoconvert ! gtksink`。Ubuntu 把两种 widget 放在 `gstreamer1.0-gtk3`，把 GL 元素放在 `gstreamer1.0-gl`，把 `h264parse` 放在 `gstreamer1.0-plugins-bad`。按实际选择的路径检查元素和状态切换，并在 GL 初始化失败时使用软件 sink。
3. §4.2 明确从 XImage 读取 stride、掩码、字节序和存储位数。常见深度 24 的缓冲区为 BGRX，送进 BGRA 路径时将 alpha 规范化。显式检查 MIT-SHM 和 XTEST 是否可用。
4. §4.1 和 §4.3 明确 H.264 的 AU 边界、解码器线程模式，以及两个管线之间的引用归属。appsrc 推送的是 GstBuffer，可以使用 `gst_app_src_push_sample` 传递 sample 的 buffer 和 caps，或分别设置 caps 并推送持有引用的 buffer。两条正式管线之间的零拷贝与异步统计仍需在控制端阶段验证。
5. §4.1.1 将思科地址写成官方清单中按版本与架构确定的完整文件名，优先 HTTPS，固定每个架构的压缩包 SHA-256。v2.6.0 属于本次探测选择，正式发布前在两个目标架构上固定并验证选用版本。§6 将编解码和思科下载补入阶段 0 的验收清单。

## 复现

在 VM 工作区编译五个命令，运行时按需启动同一个本地 X11 会话。

```sh
cd /Users/admin/min/.kkdesk-linux
mkdir -p /tmp/kkdesk-linux-spike
CGO_ENABLED=0 go build -mod=readonly -tags linuxspike \
  -o /tmp/kkdesk-linux-spike/ ./cmd/linuxspike/...
cd /tmp/kkdesk-linux-spike
export DISPLAY=:99 GDK_BACKEND=x11
```

- 运行 `./passinput` 与 `./passinput -pass-input=false`，分别激活测试窗口。用 `xdotool mousemove --window "$win" 180 150`、`xdotool mousemove --window "$win" 250 185 click 1`、`xdotool click 4 click 5 key a` 操作嵌入区域。
- 运行 `./video -sink gtkglsink` 与 `./video -sink gtksink`。对各窗口调用 `xdotool windowsize --sync "$win" 896 560`，用 `import -window root snapshot.png` 保存缩放前后画面。
- 打开静态窗口后运行 `./xshm -frames 200 -png xshm.png`，再运行 `import -window root xshm-reference.png` 和 `compare -metric AE xshm.png xshm-reference.png null:`。
- 打开并激活 `xev -geometry 320x200+60+60 -event mouse -event button -event keyboard`，从 `xwininfo -id "$win"` 取窗口在根窗口中的位置，选择位于其客户区的 `x`、`y`，运行 `./xtest -x "$x" -y "$y"` 并核查接收日志。
- 在 VM 用 `curl -fLO` 下载表中的 HTTPS 压缩包，用 `sha256sum` 验证后运行 `bunzip2 -k libopenh264-2.6.0-linux-arm64.8.so.bz2`，再运行 `./codec -frames 120 -annexb x264-first.h264 -openh264 ./libopenh264-2.6.0-linux-arm64.8.so`。
