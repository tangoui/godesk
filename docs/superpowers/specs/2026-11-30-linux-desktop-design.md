# Linux 远程桌面（X11 + GStreamer）设计

日期：2026-11-30
状态：待用户审阅

## 1. 为什么做

kkdesk 的 Linux 版目前只能传文件：`internal/capture`、`internal/codec`、`internal/display`、`internal/inject` 在 Linux 上都是 `*_other.go` 的"不支持"实现。用户要在国内常见的 Linux 上用远程控制：**Ubuntu、统信 UOS、麒麟 Kylin**，既能被控也能当控制端。

## 2. 目标、非目标、反目标

**目标（第一期）**
- Linux 被控端：采集屏幕、编码 H.264、注入键鼠，控制端（Mac/Windows/Linux/手机）能正常远控。
- Linux 控制端：解码并显示远程画面、转发键鼠，能控制 Mac/Windows/Linux。
- **支持的发行版（用户决定：只支持新版本）**：Ubuntu 22.04 及以后、统信 UOS V23、麒麟 V11、openKylin 2.x。不支持 UOS V20、麒麟 V10 等老版本（glibc、WebKitGTK、GStreamer 都太旧）。
- **X11 会话**：被控端要求 X11 会话（Ubuntu 选"Ubuntu on Xorg"，统信/麒麟选 X11 会话）。控制端在 Wayland 会话下通过 XWayland 照常使用（见 4.3）。
- 架构：**x86_64、arm64**（飞腾、鲲鹏）。
- 剪贴板同步、文件传输、远程光标形状在 Linux 上与其他平台一致（文件传输已可用；剪贴板、光标形状按需补齐）。

**非目标（第一期不做，以后分期）**
- Wayland（Ubuntu 默认会话）：第二期，走 xdg-desktop-portal（ScreenCast + RemoteDesktop，经 PipeWire），需用户授权。第一期在 Wayland 会话里如实提示"请切换到 X11 会话（Ubuntu on Xorg）"。
- loong64（龙芯）、mips64：以后再说。
- 隐私屏、锁屏远控、断开后锁屏在 Linux 上：第一期返回"此系统暂不支持"，沿用现有的不支持路径。
- 多显示器选择（与其他平台一致，只采主显示器）。

**反目标**
- Linux 版改成必须 cgo 才能构建（会破坏现有交叉编译、CI 和发版）。
- 编解码只能硬件（没有 VA-API 的机器就用不了）。
- 缺少 GStreamer 插件时默默失败或崩溃，用户不知道装什么。
- 采集/注入在 Wayland 下假装成功（得到黑屏或无效输入）。

## 3. 现状与约束

- 四个包的接口（以代码为准）：
  - `capture.Start(Options, func(Frame)) (Session, error)`；`Frame.Pixels` 在 macOS 是 CVPixelBuffer、Windows 是 D3D11 NV12 纹理，Linux 需要定义自己的像素承载（如内存中的 NV12/BGRA 缓冲 + 尺寸），并在 `codec.Frame` 中对应。
  - `codec.NewEncoder(w, h, fps, bps, EncodeOutput)`、`codec.NewDecoder(DecodeOutput)`，输出 Annex-B NAL / 解码后像素（`DecodeOutput(pix uintptr, captureAt)`）。
  - `display.New() (*View, error)`、`View.Handle()`（交给 Tango 原生视图嵌入的句柄）、`Enqueue(pix, captureAt)`、`NextVsync`、`FrameSize`、`Release`。
  - `inject.New()`、`Injector.Apply(input.Event)`、`Bounds()`、`Refresh()`。
- Tango 在 Linux 上是 GTK 3，**用 purego 动态加载库，不需要 cgo**（`internal/platform/linux`）。原生视图嵌入（`nativeembed_linux.go`）接收应用自己的 **GtkWidget**；"PassInput 让鼠标事件穿透到画布"在 GTK 桌面上**尚未实机验证**（Tango 代码注释原话）。
- kkdesk 发版的 Linux 构建是 `tan build -platform linux/{amd64,arm64}`，CI 用 `CGO_ENABLED=0` 在 Linux 上 vet 和测试。
- 远程光标形状、剪贴板、文件传输等上层逻辑与平台无关，Linux 只需提供平台接口。

## 4. 方案（用户已选：系统 GStreamer）

### 4.1 编解码：系统 GStreamer 1.x，运行时动态加载

- 用 purego 加载 `libgstreamer-1.0.so.0`、`libgstapp-1.0.so.0`、`libgstvideo-1.0.so.0`（1.x ABI 稳定），不引入 cgo。
- 编码（被控端）：`appsrc → (videoconvert) → <编码器> → h264parse → appsink`，输出 Annex-B、byte-stream、低延迟（无 B 帧、zero-latency 调优、关键帧按需）。编码器按优先级自动选：`vah264enc`/`vaapih264enc`（VA-API 硬件）→ `x264enc`（tune=zerolatency）→ `openh264enc`。码率、帧率可在会话中修改（`SetBitrate`、`SetFPS`），强制关键帧用 force-key-unit 事件。
- 解码（控制端）：`appsrc(h264) → h264parse → <解码器> → videoconvert → appsink`（或直接接显示，见 4.3），解码器自动选：`vah264dec`/`vaapih264dec` → `avdec_h264`（gst-libav）→ `openh264dec`。
- 启动时探测可用元素，日志写明选中了哪个编码器/解码器（与 Mac/Windows 的 EncoderInfo 一致）。都不可用时返回明确错误，界面提示缺哪类插件以及各发行版的安装命令（如 `gstreamer1.0-plugins-ugly`/`gstreamer1.0-libav`/`gstreamer1.0-vaapi`）。
- deb 包 `Depends` 写 GStreamer 核心与 base/good（显示、格式转换要用，各发行版默认都装）；`Recommends` 写 ugly/libav/vaapi。AppImage 不打包 GStreamer，依赖系统（文档写明）。

### 4.1.1 兜底：运行时下载思科 OpenH264（用户决定：开箱即用）

Ubuntu/统信/麒麟默认不装 x264/libav，国产显卡的 VA-API 也不可靠。系统 GStreamer 里**找不到可用的 H.264 编码器（被控端）或解码器（控制端）**时：
- 从思科官方地址下载固定版本的 OpenH264 二进制（`http://ciscobinary.openh264.org/libopenh264-<版本>-linux64.<soversion>.so.bz2`、`linux-arm64` 对应文件），版本和每个架构的 SHA-256 写死在代码里，校验不符即丢弃并报错；存到用户数据目录（如 `~/.local/share/kkdesk/openh264/`），以后直接复用。按思科的专利授权要求，**不随安装包分发**，只在用户机器上下载；第一次下载前在界面告知（"需要下载思科提供的 H.264 编解码器（约 1 MB）"），用户确认后下载，并在关于/设置里注明许可。
- 用 purego 加载 OpenH264 的 C 接口（`WelsCreateSVCEncoder`/`WelsCreateDecoder`，经函数指针表调用），在 Go 里实现 `codec.Encoder`/`codec.Decoder`：编码输入 I420（采集的 BGRA 转 I420），输出 Annex-B；解码输出 I420，交给显示管线（`appsrc` 原始视频 → `videoconvert` → gtkglsink，只用 base/good 插件）。
- 选择顺序：VA-API 硬件 → 系统 x264/openh264/libav → 下载的思科 OpenH264。离线且无可用编解码器时，提示联网或安装插件的命令。

### 4.2 采集与注入：X11（动态加载 Xlib）

- 采集：`libX11` + `libXext`（MIT-SHM，`XShmGetImage`）抓根窗口；可选 `libXdamage` 只在变化时采（第一期可先定时采，帧率受 `Options.FPS` 控制）。缩放按 `Options.MaxWidth`。像素交给编码器（BGRA→NV12 由 GStreamer `videoconvert` 做，或自行转换，实现者按性能选）。
- 光标：用 `libXfixes`（`XFixesGetCursorImage` / 光标名）提供远程光标形状（接入现有 `hostCursor`）。
- 注入：`libXtst`（`XTestFakeKeyEvent`、`XTestFakeButtonEvent`、`XTestFakeMotionEvent`），键码用 HID→X keysym/keycode 映射（新增 `input` 包的 Linux 映射表，参照 Mac/Windows 表）。滚轮用按钮 4/5/6/7。
- 会话类型检测：`XDG_SESSION_TYPE=wayland` 或没有 `DISPLAY` 时，采集/注入返回专门的错误，`CaptureHelp` 提示"当前是 Wayland 会话，请在登录界面切换到 X11（如 Ubuntu on Xorg）后再试"。
- 权限：X11 无需额外授权；`HasPermission` 返回 true。

### 4.3 显示：嵌入 GStreamer 的 GTK 视频组件

- **Wayland 会话下的控制端**：kkdesk 在 `XDG_SESSION_TYPE=wayland` 时以 `GDK_BACKEND=x11`（XWayland）启动 GTK，嵌入与输入转发按 X11 路径工作。会话类型只看 `XDG_SESSION_TYPE`，不能用 `DISPLAY` 判断（Wayland 下也有 XWayland 的 `DISPLAY`）。
- **两条管线**：解码与显示是两个对象（解码器在视频 goroutine 懒创建，视图由界面在 GTK 主线程创建、可中途挂上/卸下并请求关键帧），因此用两条管线：解码器经 `appsink` 取出 GstSample（零拷贝），`Enqueue` 推给显示侧 `appsrc → gtkglsink`。允许放宽 `DecodeOutput`"在 Decode 返回前同步回调"的约定（GStreamer 异步出帧），统计时间戳相应调整并写明；需要时可小改 `internal/app/viewer.go`，但不改其他平台的行为。

- 控制端用 GStreamer 的 `gtkglsink`（不可用时 `gtksink`），取它的 `widget` 属性作为 GtkWidget 交给 Tango 原生视图（`View.Handle()` 返回该 widget）。解码管线直接接这个 sink，不经过 Go 拷贝像素。
- `Enqueue` 的语义在 Linux 上改为"把待解码数据推进管线"，或保持现有接口：解码器输出 GstSample 指针，`Enqueue` 推给显示 appsrc。实现者在不改上层（`internal/app/viewer.go`）调用约定的前提下选择更简单、延迟更低的一种，并在代码中写明。
- `FrameSize`、`NextVsync`（无精确 vsync 时按 60Hz 估算，与 `display_other` 一致）、统计用的时间戳尽量保持与其他平台同义。
- **风险**：Tango 的 PassInput（鼠标事件穿透到画布以便转发键鼠）在 GTK 上未实机验证。若不能穿透，需要在 Tango 修复（单独提交到 Tango，遵守 Tango 规则：不加 Claude 署名、推送前交叉 vet、apitxt、gofmt），或在 kkdesk 侧由视频组件自己收鼠标事件再转发。实现计划里把这一项放在最前面验证。

### 4.4 构建与发版

- **事实更正**：Linux 发版用 `tan.json` 的 `"cgo": true`，即 `CGO_ENABLED=1`；目前在 `ubuntu-24.04` 构建，产物要求 glibc 2.39，Ubuntu 22.04（glibc 2.35）起不来。**改为在 `ubuntu-22.04` / `ubuntu-22.04-arm` 上构建 Linux**（`package-desktop.yml`），最低 glibc 2.35，覆盖第 2 节的发行版。新代码里的系统库（X11、GStreamer、OpenH264）一律 purego 运行时加载，不增加构建期依赖。
- deb 依赖声明更新；release 的 Linux 产物不变（AppImage、deb、tar.gz）。Tango 的 deb 默认依赖 `libwebkit2gtk-4.1-0`，新版本发行版都有，不需要改 Tango。
- CI 增加 Linux 包的单元测试（映射表、管线字符串构造、元素选择逻辑、会话类型判断），实机部分不在 CI。

### 4.5 文档

- `docs/guide/introduction.md`、`install.md`、三语 README 的平台表：Linux 改为"被控端、控制端（X11）"，写明需要的 GStreamer 插件、Wayland 需切换 X11、支持架构。
- FAQ：Wayland 提示、缺插件时怎么装、VA-API 硬件加速怎么确认。

## 5. 测试与验收

- 单元测试：HID→X keycode 映射、GStreamer 元素优先级选择（用假的元素注册表）、管线描述字符串、会话类型检测、错误提示文案。
- 实机验收（必须在 Linux 图形桌面上做，容器不行）：
  1. Linux(X11) 被控，Mac 控制：画面、键鼠、滚轮、中文输入法下的按键、剪贴板、文件传输、远程光标形状。
  2. Mac 被控，Linux 控制：同上反向。
  3. 编码器回退：无 VA-API 时用 x264/openh264；缺插件时提示正确。
  4. Wayland 会话里打开：提示切换 X11。
  5. 统信 V23 或麒麟 V11/openKylin 至少一台（x64 或 arm64）。
  6. 无 x264/libav 的干净系统：确认会提示并下载思科 OpenH264，下载后编解码正常；断网时提示正确。
- 实机环境：用户提供的统信/麒麟/Ubuntu 机器，或在本机用 UTM 装 arm64 Ubuntu/麒麟虚拟机（需用户同意安装与占用磁盘）。

## 6. 分阶段

1. **验证阶段（先做，做完汇报）**：在 Linux 实机/虚拟机上验证 Tango 原生视图嵌入 + PassInput、`gtkglsink` widget 嵌入、XShm 采集、XTest 注入四件事各自可行（小探测程序，不进正式路径）。
2. 被控端：采集 + 编码 + 注入 + 光标。
3. 控制端：解码 + 显示 + 输入转发。
4. 打包依赖、文档、CI。

## 7. 我替用户做的决定（请审阅确认）

1. 第一期只做 X11，Wayland 第二期。
2. 第一期只做 x64、arm64。
3. 编解码用系统 GStreamer（用户已选），运行时加载、不引入 cgo。
4. 显示用 GStreamer 的 GTK 视频组件嵌入 Tango 原生视图。
5. Linux 上隐私屏、锁屏相关功能第一期不支持。
6. 先做验证阶段，确认 Tango 原生视图在 GTK 上能收发鼠标后再全面实现。
7. 只支持新版本发行版（用户决定）；Linux 构建机改为 Ubuntu 22.04，最低 glibc 2.35。
8. 无可用编解码器时运行时下载思科 OpenH264（用户决定），下载前征得用户同意，不随包分发。
9. Wayland 会话下控制端走 XWayland；被控端提示切换 X11。
10. 解码与显示用两条 GStreamer 管线，允许放宽 DecodeOutput 的同步约定。
