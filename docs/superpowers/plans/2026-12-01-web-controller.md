# kkdesk 网页版控制端实施计划

> 使用 superpowers:executing-plans 按步骤实施。两期设计均已确认。

**目标**　浏览器通过自托管服务或局域网入口连接 kkdesk，被控端核对密码并确认后提供画面、控制、文件和文字剪贴板。

**实现**　使用原生 DOM、TypeScript、Vite 和 WebRTC。两种入口提供同一套前端资源，分别复用跨网 broker 和局域网 v2 握手。将 Vite 产物纳入版本控制，由纯 Go 包嵌入并由 CI 核对重新构建的产物，以支持现有直接运行 Go 构建的流程。

**依据**　[设计](../specs/2026-12-01-web-controller-design.md)第 8 节与[界面原型](../../design/web-prototype.html)。

## 全局约束

- 保持 0.1.0 的 /v1/signal、TCP 21118、认证 v2、数据通道、meta 和文件协议兼容。协商只增加可选字段。
- /v1/web 使用 HTTPS、同源 WebSocket、每 IP 频率及并发限制、可选独立网页口令和主机登记的 web 能力。服务密钥留在原有接口。
- 网页连接在密码验证后每次由被控端确认。仅显式测量参数 -host -autoaccept 可跳过确认。
- 使用锁定版本的 noble 密码学库。签名涵盖原协议的 SDP 指纹。跨网验证设备码，局域网按来源地址固定首次人工核对的公钥。密码证明在 DTLS 内发送。
- 桌面安全设置默认打开跨网网页功能，默认关闭 TCP 21119。网页资源同源且采用 CSP。
- 工作位于 feat/web-controller，使用仓库提交身份及约定的 Co-Authored-By。保留本地独立分支。测试使用隔离的配置目录、端口及临时文件。

## 1. 浏览器协议层

- [ ] 创建 `web/package.json`、`pnpm-lock.yaml`、TypeScript/Vite 配置。将协议源代码置于 `web/src/protocol/`。
- [ ] 编写 `auth.test.ts` 和 `wire.test.ts`。读取现有 Go 认证及 Dart pairing、files、meta 金样本，断言签名、身份派生、密码证明、设备码和二进制帧逐字节相同。用 Go 的输入映射核对常见键位、修饰键与功能键。测试畸形帧及剪贴板分片。
- [ ] 写认证及编解码实现。由 WebRTC 会话调用协议层，界面使用有类型的事件与方法。
- [ ] 跑 `pnpm lint && pnpm typecheck && pnpm test && pnpm build`，完成批次检查并提交。

## 2. 第一期信令与确认

- [ ] 在 `internal/core/rendezvous` 增加测试，覆盖未登记的设备、旧登记、禁用网页、错误口令、每 IP 限流、网页来源标注和旧 join。关闭或取消的连接须释放并发名额。
- [ ] 增加有签名的 web 登记能力和 `Server.WebSignaling`，由 broker 认定来源后复用 join 流程。在 `internal/ui/app` 将网页来源带到现有确认队列，回归测试验证普通自动接受和已信任身份均不能替代网页确认。
- [ ] 在 `web/` 增加静态资源 Go handler，设置 CSP。在 `cmd/kkdesk-server` 按证书模式挂载页面和 WebSocket。添加 autocert 及 TCP/TLS TURN 支持，并保留 IP 公钥固定模式。
- [ ] 验证 `go test -count=1 ./internal/core/rendezvous ./internal/ui/app ./cmd/kkdesk-server`、静态资源与关闭模式、批次检查及提交。

## 3. 网页连接与会话

- [ ] 实现 IndexedDB 种子和最近连接，清除时同时移除已存网页口令及 LAN 身份固定信息。
- [ ] 实现跨网 WebSocket 流程、H.264 收流、四个数据通道和认证阶段反馈。校验应答公钥与设备码后再接入 DTLS。测试设备码与签名替换、超时、取消、密码错误、锁定、拒绝和重新连接。
- [ ] 按原型实现连接页、等待状态、工具栏、画质和状态统计、分辨率与黑边坐标、组合键、光标、触控和全屏。控制暂停、焦点丢失及断开时释放按键与鼠标按钮。
- [ ] 实现文件浏览、上传、下载和哈希验证。支持流式保存与 Blob 下载。文字剪贴板由用户触发读写。验证错误中止与重试、文件/观看权限和队列清理。
- [ ] 执行协议及前端检查，验证页面和响应式布局，提交。

## 4. 第二期局域网入口

- [ ] 增加配置、桌面安全页、地址复制及端口启动、关闭、重启测试。跨网设置改变时刷新 broker 登记。
- [ ] 在 `internal/core/session` 复用 v2 握手的收发消息抽象，为 `/v1/lan` 新增 WebSocket 适配器。复用握手超时和来源限额，保留真实远端地址供密码限流。仅接受同源、仅允许网页会话。
- [ ] 浏览器显示首次设备码比较，保存地址对应的身份，改变时终止连接。被控端只为网页 ICE 查询 mDNS。用 Chromium 实测候选结果并记录。
- [ ] 验证 TCP 21118 和 21119 同时工作，检查关闭设置立即停止接入，执行各平台批次检查并提交。

## 5. 集成验证和文档

- [ ] 在 `web/e2e/` 写 Playwright 端到端测试。独立测试宿主提供视频和输入记录，测试文件使用临时目录。测试 HTTPS 跨网和 HTTP 局域网的出画面、键鼠、文件 SHA-256 往返与文字剪贴板往返。补 CI 的锁定 Node、锁文件安装、构建产物一致性及浏览器用例。
- [ ] 在临时目录构建 91ba67e。验证旧被控端与新控制端、新被控端与旧控制端，覆盖 TCP 与跨网。执行手机协议金样本（Go，Flutter 可用时也运行 Dart）。
- [ ] 使用独立本机 Mac 实例运行 Chrome、Safari。实际使用屏幕录制或前台前通过 agent-progress 通知。收集浏览器、网络及宿主证据。证据目录为 `/Users/admin/min/outputs/kkdesk-web/evidence/`。
- [ ] 更新三语 README 平台表、网页版使用文档、服务端部署页，以及需要的部署脚本说明。执行最终批次检查，审阅交付和验证记录后提交。

## 每批提交前

运行 `gofmt -l .`、`go vet ./...`、`go test -count=1 ./...`、`GOOS=linux CGO_ENABLED=0 go vet ./...`、`GOOS=windows GOARCH=amd64 CGO_ENABLED=1 CC=x86_64-w64-mingw32-gcc CXX=x86_64-w64-mingw32-g++ go build -o /tmp/kk.exe .`。前端建立后执行 `pnpm typecheck`、`pnpm lint`、`pnpm test` 和 `pnpm build`。记录每项退出结果及实机覆盖范围。
