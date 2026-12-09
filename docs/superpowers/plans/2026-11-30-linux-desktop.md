# kkdesk Linux 远程桌面实施计划

目标是在 Linux x64 和 arm64 上提供 X11 被控和控制端。控制端可在 Wayland 登录会话内通过 XWayland 运行。

设计见 [Linux 远程桌面](../specs/2026-11-30-linux-desktop-design.md) 和 [阶段 0 报告](../specs/2026-11-30-linux-desktop-spike.md)。在现有捕获、编解码、输入和显示接口上增加 Linux 实现。GStreamer 解码出口与 GTK 显示入口共享 GstBuffer。X11、GStreamer 和 OpenH264 一律使用现有 purego 动态加载。Ubuntu 22.04 为发版构建基线。

每项实现先添加测试并验证它失败，再实现、复跑测试、完成下列检查并单独提交。提交信息为英文，带 `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`。工作区为 `feat/linux-desktop`。Tango 与 Go 模块清单为只读。

## 一、被控端

### 1. 会话类型和错误提示

- [ ] 在 `internal/core/linuxx11` 测试 `XDG_SESSION_TYPE=wayland` 在有无 DISPLAY 时均识别为 Wayland，空值和 x11 继续尝试 X11，显示连接故障保留自己的提示。
- [ ] 在 `internal/ui/app/host_linux.go` 提供 `PrepareProcess`、`CaptureHelp` 和 `InjectHelp`。在 GTK 初始化之前按会话类型设置 XWayland 后端。调整其他平台构建标签。

### 2. MIT-SHM 捕获

- [ ] 在 `internal/core/capture/capture_linux_test.go` 测试带 padding 的 32 位 BGRX、反字节序、24 位和 RGB565、无效掩码及等比缩放。在 VM 测试真实采集、尺寸、变更 FPS 及 Close 后回调停止。
- [ ] 在 `internal/core/capture/capture_linux.go` 实现 `Start`，打开会话的根窗口，检查 MIT-SHM，创建和释放 XShm 图像与共享内存。根据 XImage stride、掩码、字节序和存储位数转换为紧密排列 BGRA，每像素 alpha 为 255。按 `scaledSize` 处理 MaxWidth，并在尺寸变化时重建缓冲区。
- [ ] 用 `capture.Frame` 和 `codec.Frame` 的 BGRA 字段交接同步生命周期内的字节切片。捕获后端继续报告尺寸、帧数和滚动 FPS。

### 3. GStreamer 编码

- [ ] 测试元素优先级和候选失败后继续选择、低延迟参数、Annex-B AU 格式和 IDR 识别。在 VM 测试强制关键帧、修改码率与帧率、交还管线引用。
- [ ] 在 `internal/core/gst` 移植阶段 0 的动态加载、管线生命周期、bus 错误、buffer 与 caps 操作。在 `internal/core/codec/encode_linux.go` 按 vah264enc、vaapih264enc、x264enc 和 openh264enc 顺序尝试实际可运行的元素。对硬件与软件分别配置低延迟和码率单位。输出 byte-stream AU，补齐四字节起始码，关键帧携带 SPS/PPS。实现 `SetBitrate`、`SetFPS`、force-key-unit、`Info` 和 `Close`。

### 4. 思科 OpenH264 下载与编码兜底

- [ ] 在 `internal/core/openh264` 测试固定架构和版本映射、先确认后联网、下载错误、压缩包校验失败、缓存及并发安装。VM 测试编码生成 SPS/PPS/IDR 和分辨率正确的可解码帧。
- [ ] 固定设计中的 v2.6.0 x64 与 arm64 HTTPS URL 和 SHA-256，限制响应与解压大小。通过用户数据目录的临时文件和原子改名安装，重用有效缓存。网络、权限、校验和拒绝授权分别返回可读错误。
- [ ] 让被控和控制端复用现有界面上的确认交互。缺少可用系统编解码器时，首次下载前显示思科说明与确认，取消时给出插件安装指引。设置或关于页面显示许可。会话关闭时取消等待。
- [ ] 扩展阶段 0 的 C ABI 绑定，BGRA 转 I420，接入编码接口的码率、帧率和 IDR 控制。

### 5. XTest 输入

- [ ] 在 `internal/core/input` 测试 HID 到 Xorg 键位，在 `internal/core/inject` 测试滚轮方向与余量、按钮编号以及缺少 XTEST 的错误。VM 用 xev 检查真实注入。
- [ ] 优先按物理键位置匹配 XKB 键位。XTest 注入移动、左右中键和滚轮按钮 4–7；复用上层 Held 释放路径。释放注入器的 X11 连接前归还会话按键。

### 6. XFixes 光标

- [ ] 测试光标名和常见 GTK 别名的协议形状映射及未知形状的默认值。在 VM 分别观察箭头、文本与调整大小。
- [ ] 在 `internal/ui/app/host_cursor_linux.go` 注册 XFixes 光标采样，按需读取名称，释放 Xlib 分配的内存，经既有 `cursorPublisher` 推送变化。

## 二、控制端

### 7. GStreamer 与 OpenH264 解码

- [ ] 测试硬件、avdec_h264、系统 OpenH264 的次序、无帧情况、解码出帧的时间对应以及关闭后禁止回调。在 VM 用阶段 0 和编码端生成的 AU 验证系统与思科解码。
- [ ] 在 `internal/core/codec/decode_linux.go` 输入 byte-stream AU，选择 vah264dec、vaapih264dec、avdec_h264 或 openh264dec，libav 使用 slice threads。通过 appsink 交付带 caps 的 GstSample，回调返回后释放样本。思科解码接收 Annex-B 并把 I420 打包成同样的样本，按实际 plane stride 复制。
- [ ] 保留访问单元对应的接收时间。若 Decode 回调异步或回调来自后续访问单元，仅在 Linux 路径调整 `internal/ui/app/viewer.go` 统计。让下载拒绝、断网和缺插件文案抵达会话窗口。

### 8. GTK 显示与两条管线交接

- [ ] 测试 GL 与软件路径选择、未挂载缓冲区的处理、尺寸变化和释放时并发入队。在 VM 验证 GL、软件回退和窗口缩放。核对两条管线传递同一 GstBuffer。
- [ ] 在 `internal/ui/display/display_linux.go` 创建 GtkWidget，优先使用 `glupload ! glcolorconvert ! gtkglsink`，失败后使用 `videoconvert ! gtksink`。NativeHost Create 返回后由 GTK 主循环确认挂载，再进入 PAUSED/PLAYING。对实际 bus 错误回退并重用外层 widget。
- [ ] 用 `gst_app_src_push_sample` 传递含 buffer 和 caps 的样本，保持 `FrameSize`、60 Hz `NextVsync` 和 PassInput 下的焦点约定。先解绑 Viewer，再停止显示管线并归还引用。

## 三、打包、文档和验收

### 9. 打包、CI 和文档

- [ ] 先给打包验证加断言，检查 deb 的架构、Depends 和 Recommends，产物内容匹配且可在 glibc 2.35 上启动。
- [ ] 更新 `tan.json` 与 kkdesk 的打包步骤，声明 GStreamer 核心及 base、good、bad、GTK3 和 GL，推荐 ugly、libav、vaapi。Linux 构建机用 ubuntu-22.04 与 ubuntu-22.04-arm。保留 release 对可复用打包工作流及其产物的消费。让 Linux 单测在 CI 无图形会话也能运行。
- [ ] 更新 install、introduction、FAQ 和三语 README 平台表。写明两种架构、发行版范围、X11 登录、Wayland 控制端、系统插件和 VA-API 日志确认方式。

### 10. Lima 端到端验收

- [ ] 在 Ubuntu arm64 VM 使用隔离的 X11 显示、KKDESK_CONFIG_DIR 与端口启动两个实际桌面进程，以局域网地址和密码连接。
- [ ] 检查控制窗口远端画面，使用 xev 或 GTK 接收窗口验证点击、移动、滚轮、按键与光标。验证跨显示的剪贴板复制及文件的传输内容，保存截图、应用日志和接收日志。
- [ ] 隔离系统编解码插件及下载缓存，记录同意前后、首次 HTTPS 下载并解码、断网错误。设 XDG_SESSION_TYPE=wayland 验证被控端提示。
- [ ] 将证据写入 `/Users/admin/min/outputs/kkdesk-linux-e2e/`，给出统信、麒麟、Ubuntu 真机验收步骤。Mac 与 Linux 双向真实互连和硬件加速在实体机验收，记录两端选中的插件和日志。

## 每项实现后和最终检查

Mac 工作区依次确认以下命令成功。

```sh
test -z "$(gofmt -l .)"
go vet ./...
go test -count=1 ./...
GOOS=linux CGO_ENABLED=0 go vet ./...
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build ./...
GOOS=windows GOARCH=amd64 CGO_ENABLED=1 CC=x86_64-w64-mingw32-gcc CXX=x86_64-w64-mingw32-g++ go vet ./...
GOOS=windows GOARCH=amd64 CGO_ENABLED=1 CC=x86_64-w64-mingw32-gcc CXX=x86_64-w64-mingw32-g++ go build -o /tmp/kk.exe .
```

在 `limactl shell kkdesk-linux` 的工作区运行 `go vet ./...` 与 `go test -count=1 ./...`。仅推送 `feat/linux-desktop` 来取得 CI 结果。
