# 网页版控制端设计

日期：2026-12-01
状态：设计稿，待用户确认
设计图：`docs/design/web-prototype.html`

## 1. 为什么做

用户想在没装 kkdesk 的电脑、平板或手机浏览器里临时控制自己的电脑，比如在公司、网吧或者别人的电脑上看一眼、操作一下。浏览器原生支持 WebRTC 和 H.264 解码，kkdesk 的视频和数据都走 WebRTC，网页版只需要把控制端协议用 TypeScript 再实现一遍，加上浏览器能用的信令入口。

## 2. 目标、非目标、反目标

**目标**
- 第一期：跨网网页版。自托管的 `kkdesk-server` 用 HTTPS 提供网页，浏览器用设备码和密码连接被控电脑，支持远程控制、仅查看、文件传输、文字剪贴板、画质切换、全屏和键盘锁定、远程光标形状、延迟和帧率显示。
- 第二期：局域网网页入口。被控端可选开启，浏览器打开 `http://被控IP:21119/` 连接本机。
- 支持 Chrome/Edge 110+、Safari 16.4+、Firefox 115+，包括手机和平板浏览器（窄屏触控布局）。

**非目标**
- 网页版当被控端（浏览器不能注入本机键鼠）。
- 网页版的锁屏远控解锁、隐私屏开关、扫码配对、生物识别免确认。第一期只显示被控端状态。
- 声音、多显示器选择（与桌面版一致，以后再说）。

**反目标**
- 为了网页版降低连接认证强度：密码仍只在 DTLS 加密通道里证明，应答签名仍必须校验。
- 把服务端的全局 service token 下发到浏览器。
- 改动现有桌面版、手机端的协议，导致它们与 0.1.0 不互通。

## 3. 现状（以代码为准）

- 局域网信令：裸 TCP 21118，每行一个 JSON（`internal/core/session/signal.go:63-93`）。浏览器不能开 TCP，不能直接用。
- 跨网信令：`kkdesk-server` 的 WebSocket `/v1/signal`，用 `Authorization: Bearer <service token>` 认证（`internal/core/rendezvous/server.go:115-118`）。浏览器的 WebSocket 不能设请求头；而且 service token 不能给浏览器。
- 服务端 TLS 有三种：CA 证书、`-tls-identity` 自签 Ed25519 证书加客户端公钥固定、仅回环明文（`cmd/kkdesk-server/main.go:42-71`）。浏览器只能用 CA 证书。
- 跨网加入流程：`join{code}` → `ready{ice,relayOnly}` → `offer` → `answer`。被控端公钥和签名放在应答 SDP 的 `a=x-kkdesk-host-key:`、`a=x-kkdesk-host-sig:` 行里，控制端去掉这两行、校验签名，并核对 `DeviceCode(key) == code`（`internal/core/session/auth.go:17-60`、`internal/core/session/remote.go:36-41`）。设备码格式 `KD-` + 12 位 base32（`internal/core/pairing/store.go:112-129`）。
- 认证 v2：签名内容、密码证明（HMAC-SHA256）、`meta` 通道上的 `0x49` 身份声明和 `0x41` 密码证明、`0x52` 结果和锁定，见 `internal/core/session/auth.go:70-89`、`internal/core/session/peer_auth.go`。
- WebRTC 会话：控制端建 4 个数据通道 `input-move`（无序、不重传）、`input`、`meta`、`files`，全部打开才算就绪（`internal/core/session/peer.go:41-45,297-306,355-370`）；视频 H.264 Constrained Baseline（`profile-level-id=42e01f`、`packetization-mode=1`），RTX 103（`peer.go:29-31,160-173`）。输入、meta 帧、文件协议的二进制格式见 `internal/core/input/proto.go`、`internal/core/session/*.go`、`internal/core/files/proto.go`。
- 手机端已用 Dart 重写过一遍，Go 与 Dart 共用金样本：`internal/core/session/testdata/auth-v2.json`、`mobile/test/fixtures/{pairing,files,meta}`。网页版沿用这些金样本。
- 局域网被控端只收集 UDP4 候选并关闭了 mDNS（`peer.go:180-189`），浏览器的 `.local` 主机候选无法解析。第二期要处理。

## 4. 方案

### 4.1 网页客户端

- 目录 `web/`：TypeScript + Vite，不用大型框架（界面简单，Preact 或原生 DOM 均可，实施计划里定）。构建产物用 `go:embed` 嵌入 `kkdesk-server`（第一期）和 kkdesk 桌面端（第二期）。
- 协议模块与界面分离：`protocol/`（认证 v2、输入编码、meta 帧、文件协议、剪贴板分片、时钟同步、画质请求）可在 Node 下单测，用现有金样本校验与 Go 逐字节一致。
- 加密：用 `@noble/ed25519`、`@noble/hashes`（HKDF、HMAC、SHA-256），不依赖 WebCrypto，第二期的 http 页面（非安全上下文）也能用。
- 浏览器身份：首次打开时生成 Ed25519 种子存 IndexedDB，按桌面版规则对每台被控端派生控制端密钥并发送 `0x49` 身份声明，让被控端按身份单独计算输错锁定。连接页提供「清除」，用于公用电脑。
- 视频：`RTCPeerConnection` 加 recvonly 视频收发器，`<video>` 播放；用 `requestVideoFrameCallback` 的 RTP 时间戳对上 `'c'` 帧里的采集时间，配合时钟 ping/pong 计算端到端延迟，口径同桌面版。
- 输入：`KeyboardEvent.code` → HID usage 映射表（新增，与 `internal/core/input` 的表对照测试）；指针坐标按 `<video>` 实际画面区域（去掉黑边）归一化到 [0,1]；滚轮按逻辑像素；修饰键位同桌面版。全屏时 Chrome/Edge 用 Keyboard Lock API 锁 `MetaLeft`、`Tab`、`Escape` 等；其他浏览器提供组合键菜单（Ctrl+Alt+Del、Cmd+Tab、Win 等）。
- 剪贴板：对方→本机，显示在面板里，点击写入系统剪贴板；本机→对方，在画面上 Ctrl/Cmd+V 时取 `paste` 事件文字发送后再转发按键。不主动读剪贴板。
- 文件：复用 `files` 通道协议；下载在 Chrome/Edge 用 File System Access 流式写盘，其他浏览器用内存 Blob（界面提示单文件建议 2 GB 内）；上传支持拖放。
- 远程光标：`0x9b` 形状映射到 CSS cursor。
- 窄屏（<760px）：工具栏到底部，默认触控板手势，规则同手机 App（`mobile/lib/touch_controller.dart`）。

### 4.2 服务端（第一期）

- 新增 HTTPS 静态页 `/`（嵌入的 `web/dist`）和浏览器专用 WebSocket `/v1/web`：
  - 不用 `Authorization` 头。浏览器连上后先发 `web_join{code}`，服务端只允许加入**在登记时声明接受网页连接**的电脑。
  - 可选的网页访问口令 `-web-token`：配置后，网页首次使用要求输入，存浏览器本地，作为第一条消息发送；用于不想把入口公开的服务端。
  - 限流：每个来源 IP 每分钟加入次数上限、同时进行的加入上限；失败计数写日志。
  - 加入后的 `ready`/`offer`/`answer` 与现有 `join` 流程相同，ICE 服务器下发同样的 TURN REST 临时凭证（浏览器也需要 `turn:…?transport=tcp` 和 `turns:` 以穿过只放行 443 的网络）。
- 证书：网页版要求 `-tls-cert/-tls-key`（CA 证书）或新增 `-acme <域名>` 自动申请 Let's Encrypt。只用 `-tls-identity` 时网页版不启用，启动日志说明原因。
- 不改 `/v1/signal`，桌面端和手机端不受影响。

### 4.3 被控端

- 「设置 › 安全」新增「允许网页版连接」，默认打开。打开时在 `register` 里带 `web: true`（新字段，旧服务端忽略）；关闭时服务端拒绝浏览器加入这台电脑。
- 被控端从信令知道这次连接来自网页（服务端在转发的 offer 上标注 `client: "web"`，以及网页自报的浏览器和系统），确认弹窗写「网页版 · Chrome · macOS 请求控制本机」。网页连接和客户端一样按「连接前需要确认」处理（2026-12-02 用户决定，原为一律确认）。
- 其余（应答签名、密码证明、锁定、会话、画质、文件、剪贴板）完全复用。

### 4.4 局域网网页入口（第二期）

- 被控端可选开启，默认关闭；开启后监听 TCP 21119：HTTP 提供网页，WebSocket `/v1/lan` 把现有 21118 的 JSON 行信令一条条转成 WebSocket 消息，握手逻辑复用 `signal.go`。
- 地址是 http，没有安全上下文：加密用 noble 库（已满足），剪贴板只能写不能读，File System Access 不可用。界面提示「只建议在家里或公司内网打开」。
- 按地址连接没有设备码约束，第一次连接沿用桌面版「核对对方设备码」流程，身份记在浏览器里。
- ICE：被控端开启 mDNS 查询（pion `MulticastDNSModeQueryOnly`）以解析浏览器的 `.local` 候选；或依赖对端反射候选。实测后定。

## 5. 安全

- 浏览器从不持有 service token；服务端只让登记过 `web: true` 的电脑接受浏览器加入，并对来源 IP 限流。
- 端到端信任不依赖服务端：应答签名 + 设备码与公钥绑定，服务端或中间人无法冒充被控端；密码证明只在 DTLS 通道里，服务端看不到密码。
- 被控端对网页连接按「连接前需要确认」处理；输错锁定照常按来源和身份计算。
- 网页资源与服务端同源，设置严格 CSP（只允许自身脚本、`connect-src` 只到本服务端 wss），不加载第三方 CDN。
- 浏览器身份种子在 IndexedDB 里，没有硬件保护；关闭确认后，知道密码的人可从任何浏览器连入，文档里写明这一点。公用电脑上一键清除。

## 6. 测试与验收

- 单元测试（vitest）：认证 v2、身份派生、设备码、输入编码、meta 帧、文件协议、剪贴板分片，全部用现有金样本与 Go 对齐；HID 映射表与 Go 表对照。
- 服务端测试：`/v1/web` 只能加入 `web: true` 的电脑、口令、限流、旧客户端不受影响。
- 端到端（Playwright + 无头 Chromium，CI 可跑）：本机起 `kkdesk-server`（测试证书）和被控端测量模式，网页连接、出画面、键鼠事件到达、文件往返哈希一致、剪贴板往返。
- 实机：Mac/Windows/Linux 被控各一次；Chrome、Edge、Safari、Firefox 各一次；iPhone Safari 和安卓 Chrome 各一次；只放行 443 的网络下走 `turns:`。

## 7. 分期与工作量估计

1. 协议模块 + 单测（金样本对齐）：约 2–3 天。
2. 服务端 `/v1/web`、静态页、证书与限流：约 1–2 天。
3. 被控端 `web` 登记、来源标注、设置项：约 1 天。
4. 网页界面（连接、会话、工具栏、文件、剪贴板、窄屏触控）：约 3–4 天。
5. 端到端测试与实机验收、文档：约 2 天。
6. 第二期局域网入口：约 2–3 天（另立计划）。

## 8. 我替用户做的决定（请审阅确认）

1. 第一期只做跨网（经自托管服务端），局域网网页入口第二期、默认关闭。
2. 网页版不做被控、锁屏解锁、隐私屏开关、扫码配对。
3. ~~网页版每次连接都要被控端确认，不提供免确认。~~ 2026-12-02 用户改为：网页版按「连接前需要确认」处理。
4. 服务端用新的浏览器专用接口 `/v1/web`，不改现有 `/v1/signal`；浏览器不持有 service token，服务端只让声明接受网页连接的电脑被浏览器加入。
5. 被控端「允许网页版连接」默认打开（仍需密码；是否本机确认按「连接前需要确认」）。
6. 网页版服务端必须用 CA 证书（或新增自动申请 Let's Encrypt）；只有自签公钥固定证书的服务端不启用网页版。
7. 加密统一用 noble 库，不依赖 WebCrypto，为第二期 http 页面铺路。
8. 剪贴板只同步文字，不主动读本机剪贴板。
