# 部署跨网服务

`godesk-server` 是 GoDesk 的自托管跨网服务，一个程序里包含两部分：

- **信令**（HTTPS + WebSocket）：被控端用设备码上线，控制端用设备码找到它并交换 WebRTC 连接信息。
- **TURN 中继**支持 UDP、TCP 和 TLS，地址按客户端需要下发。客户端无法直连时，经 TURN 转发加密的画面和操作。

客户端会自动选择直连或中继。

## 服务器要求

- 一台有**公网 IPv4** 的 Linux 服务器；
- 使用域名 HTTPS 时，需要指向服务器的域名和域名证书。公网 IP 公钥模式由安装脚本生成 TLS 身份。
- 放行下面的端口：

| 端口 | 协议 | 用途 |
|---|---|---|
| 8443（IP 公钥模式）或 443（域名 HTTPS） | TCP | 信令（HTTPS），可通过 `--listen-port` 修改 |
| 3478 | UDP | TURN UDP，由 `-turn-listen` 指定 |
| 3478（IP 公钥或网页版模式） | TCP | 手机或网页连接 TURN 的明文 TCP 端口，默认与 UDP 使用相同端口，可通过 `-turn-tcp-listen` 修改 |
| 49160–49259 | UDP | TURN 为媒体分配的中继端口范围，手机通过 TCP 连接 TURN 时也需开放 |
| 5349（网页版默认，由 `-turn-tls-listen` 指定） | TCP | TURN over TLS，适合只放行 TCP 的网络 |

服务器在 NAT 后面时，要把这些端口映射进来，并且路由器要支持对公布的公网地址做回环转发。

## 公网 IP 与服务器公钥

用公网 IPv4 安装时，服务端会生成并保存 Ed25519 密钥。手机和电脑都用服务器公钥验证 HTTPS/WebSocket 信令，电脑也用它验证已配置的 TURN TLS。

IP 公钥模式下，服务端只向手机控制端下发 `turn:` 的 UDP 和明文 TCP 地址。手机原生 WebRTC 的 TURN TLS 无法使用 GoDesk 的 Ed25519 公钥校验。WebRTC 音视频仍使用 DTLS-SRTP 端到端加密，数据通道由 DTLS 保护。TURN 使用信令服务签发的 HMAC 临时凭据，默认有效期 8 小时，可通过 `-turn-credential-ttl` 设置。

### 1. 准备安装文件

一键安装支持运行 systemd 的 Debian 和 Ubuntu。先在服务器上运行 `uname -m` 确认架构。

| `uname -m` | 选择的 Linux 服务端包 |
|---|---|
| `x86_64` | 文件名以 `-linux-amd64.tar.gz` 结尾 |
| `aarch64` | 文件名以 `-linux-arm64.tar.gz` 结尾 |

用宝塔「文件」、云控制台或 SFTP 上传对应的预编译包，再解压。正式发布包可从 GitHub Releases 获取。也可按下文「构建」章节自行生成二进制，ARM64 服务器将 `GOARCH` 设为 `arm64`。[GitHub Releases](https://github.com/tangoui/godesk/releases)

把压缩包名换成实际上传的文件名。

```sh
tar -xzf ./实际上传的文件名.tar.gz
```

安装脚本和 `godesk-server` 应放在同一个目录。如果压缩包只包含服务端二进制，在这个目录下载当前安装脚本。

```sh
curl -fsSL -o install-server.sh https://raw.githubusercontent.com/tangoui/godesk/main/scripts/install-server.sh
```

如果 GitHub Raw 无法访问，可用下文的 [备用下载地址](#下载缓慢或连接被重置) 获取支持 IP 公钥模式的脚本。

### 2. 开放端口并安装

在云安全组和服务器防火墙放行 **TCP 8443、3478、5349** 和 **UDP 3478、49160–49259**。在安装文件所在目录运行以下命令，把示例 IP 换成服务器的公网 IPv4。以 root 登录时可以省略 `sudo`。

```sh
sudo bash install-server.sh --ip 203.0.113.10 --binary ./godesk-server
```

`--binary` 使用上传的二进制，跳过在服务器上下载 Go 和编译。二进制需要支持 `-tls-identity`。0.3.0 发布后也可省略 `--binary ./godesk-server`，由脚本构建该版本。通过 `--listen-port` 修改信令端口时，同时调整防火墙和客户端地址中的端口。

如果已有信令或 TURN TLS 使用了与 TURN UDP 相同的端口号，手机 TURN TCP 会从 `3479` 开始选择一个端口号，避开已有的两个 TCP 配置。实际监听地址见服务日志的 `godesk TURN TCP on`。也可在 `/etc/godesk-server/server.json` 设置 `"turn-tcp-listen": ":3479"` 指定独立端口，放行对应 TCP 端口后重启服务。

### 3. 读取客户端配置

安装成功后，脚本会显示跨网服务地址和服务器公钥。如果关掉了终端，可以在服务器上运行下面两条命令。第一条读取服务器公钥，第二条读取服务密钥。

```sh
sudo journalctl -u godesk-server -o cat --no-pager |
  sed -n 's/.*godesk server public key: //p' | tail -1
sudo sed -n 's/^GODESK_SERVER_TOKEN=//p' /etc/godesk-server/server.env
```

在两台电脑上打开支持公钥模式的 GoDesk，进入「设置 → 跨网连接」，填写相同的配置。

| 字段 | 填写内容 |
|---|---|
| 跨网服务 | 脚本显示的 HTTPS 地址，例如 `https://203.0.113.10:8443` |
| 服务器公钥 | 第一条命令输出的值 |
| 服务密钥 | 第二条命令输出的值 |

点「保存跨网配置」。被控端打开「允许被远程控制」，连接页出现 `GD-` 开头的设备码表示已上线。控制端将设备码填入「对方地址」并连接，被控端点「接受」。

私钥保存在 `/var/lib/godesk-server/tls-identity.pem`，服务密钥保存在 `/etc/godesk-server/server.env`。重装时保留这两个文件，两端即可继续使用原来的公钥和服务密钥。

## 一键安装

支持运行 systemd 的 **Debian／Ubuntu**，架构为 x86_64 或 arm64。先把域名的 A 记录指向实际公网 IPv4。安装脚本会复用已有的 Let's Encrypt 证书，或通过 Certbot 申请证书。申请和续期时，公网需要能访问服务器的 TCP 80，且该端口可由 Certbot 使用。一键安装也会启用 TCP 5349 上的 TURN TLS。

在服务器上单独下载并运行安装脚本，将示例域名和 IP 换成实际值。

```sh
curl -fsSL -o install-server.sh https://raw.githubusercontent.com/tangoui/godesk/main/scripts/install-server.sh &&
  sudo bash install-server.sh desk.example.com 203.0.113.10
```

0.3.0 发布后脚本会构建并启动服务，创建 `/etc/godesk-server/server.env` 和 `/etc/godesk-server/server.json`，并设置开机启动。重复执行会沿用这两个文件。手头已有支持 `-config` 的当前架构二进制时，可以在命令末尾加 `--binary ./godesk-server`。

安装成功后，在两台电脑的「设置 → 跨网连接」填写相同的配置。**跨网服务**填安装时使用的域名，例如 `https://desk.example.com`。**服务密钥**填下面第二条命令输出的值。如果忘记了域名，第一条命令可以从一键安装生成的 systemd 服务中查到 HTTPS 地址。

```sh
systemctl show -p ExecStart --value godesk-server.service |
  sed -nE 's/.*-turn-host ([^[:space:];]+).*/https:\/\/\1/p'
sudo sed -n 's/^GODESK_SERVER_TOKEN=//p' /etc/godesk-server/server.env
```

填写后点「保存跨网配置」。已经以 root 登录时可以省略 `sudo`。服务端 JSON 配置在 `/etc/godesk-server/server.json`，TURN 密钥留在服务器上。

### 下载缓慢或连接被重置

如果下载脚本时出现 `curl: (35) ... Connection reset by peer`，可以通过 jsDelivr 下载脚本。链接固定到 GoDesk 的首个发行版本。下载后按所选模式运行上面的安装命令。

```sh
curl -fsSL --connect-timeout 5 --max-time 20 -o install-server.sh \
  https://cdn.jsdelivr.net/gh/tangoui/godesk@v0.3.0/scripts/install-server.sh
```

如果是安装脚本下载 Go 或 Go 模块时太慢，可以在网络较快的电脑上准备好 Linux 二进制和安装脚本，再通过 SFTP 或云控制台上传到服务器。服务器上运行 `uname -m` 确认架构，`x86_64` 对应 `amd64`，`aarch64` 对应 `arm64`。

有正式发布包时，从 GitHub Releases 下载对应架构的 `godesk-server-<版本>-linux-<架构>.tar.gz` 并解压出 `godesk-server`。也可以按下面的「构建」章节生成二进制，ARM64 服务器将 `GOARCH` 改为 `arm64`。[GitHub Releases](https://github.com/tangoui/godesk/releases)

将 `install-server.sh` 和可执行文件 `godesk-server` 放到服务器的同一个目录，在该目录运行下面的命令。已经以 root 登录时可以省略 `sudo`。

```sh
sudo bash install-server.sh desk.example.com 203.0.113.10 --binary ./godesk-server
```

`--binary` 会跳过 Go 工具链下载、Go 模块下载和服务端编译。安装所需的系统软件包和证书仍由脚本准备。

## 网页版

使用包含网页版的 `godesk-server` 二进制。域名安装可通过 `--binary ./godesk-server` 指定该二进制。主入口使用 `-tls-cert/-tls-key` 或 `-acme` 时，浏览器直接访问同一 HTTPS 地址的首页。

也可以让服务自动管理 Let's Encrypt 证书。将域名 A 记录指向服务器，确保公网 TCP 443 可访问，并将 ACME 目录放在服务可写的持久目录。服务使用 TLS-ALPN-01 验证域名。

```sh
godesk-server -acme desk.example.com -acme-cache /var/lib/godesk-server/acme \
  -listen :443 -turn-public-ip 203.0.113.10 -turn-tls-listen :5349
```

配置中可加 `"web-token": "独立的网页访问口令"`，浏览器会在连接时要求填写。服务密钥 `GODESK_SERVER_TOKEN` 仍用于被控端登记。网页只能连接已登记并允许网页版接入的电脑，服务按连接来源 IP 限制尝试频率和并发数。

主入口使用 CA 证书时，网页客户端会接收 UDP、TCP 和 TLS 的 TURN 地址。TCP 默认与 TURN UDP 使用相同端口，TLS 默认用 5349。默认 TCP 或 TLS 端口被占用时，服务会选择空闲端口并在日志打印实际地址。防火墙只允许出站 TCP 443 时，需要为 TURN 配置可访问的独立 443 监听地址及与之匹配的证书和域名。HTTPS 信令与 TURN TLS 使用各自的 TCP 监听地址。[网页版使用说明](../guide/web.md)

### IP 公钥模式与 sslip.io

可以给 `-tls-identity` 部署加一个独立的网页 HTTPS 入口。电脑和手机继续使用原来的 IP 地址、服务器公钥和服务密钥。浏览器使用网页域名，通过同一进程的设备登记表连接从 IP 入口上线的电脑。

在云安全组和服务器防火墙放行 TCP 443，然后使用包含新参数的脚本和二进制。把示例 IP 换成服务器的公网 IPv4。

```sh
sudo bash install-server.sh --ip 203.0.113.10 --web auto --binary ./godesk-server
```

新装时脚本默认把 IP 信令放在 TCP 8443。升级脚本安装的服务时，`--web auto` 会在原有 `ExecStart` 后追加网页参数，并在重启后检查 IP 入口能否用原公钥访问。以后只换二进制时，可省略 `--web auto`，继续复用现有 unit、配置、私钥和密钥。通过 drop-in 自定义了 `ExecStart` 或使用其他位置的 unit 时，可按下文手工追加参数。

#### 用 systemd 手工升级已有服务

将新版二进制上传到服务器。以下示例沿用安装脚本的二进制路径和服务账号。

```sh
sudo install -m 0755 ./godesk-server /usr/local/bin/godesk-server.new
sudo mv -f /usr/local/bin/godesk-server.new /usr/local/bin/godesk-server
sudo install -d -m 0700 -o godesk-server -g godesk-server /var/lib/godesk-server/web-acme
sudo systemctl cat godesk-server.service
sudo systemctl edit godesk-server.service
```

在 drop-in 中先用空的 `ExecStart=` 清除继承的命令，再复制原来生效的整条 `ExecStart`，末尾加上以下参数。服务账号、二进制路径或状态目录自定义过时，沿用现有值，并确保网页证书缓存可由服务账号写入。绑定 TCP 443 的非 root 服务需要 `CAP_NET_BIND_SERVICE`，安装脚本已配置。

```ini
[Service]
ExecStart=
ExecStart=/usr/local/bin/godesk-server -config /etc/godesk-server/server.json -listen :8443 -tls-identity /var/lib/godesk-server/tls-identity.pem -turn-public-ip 203.0.113.10 -turn-host 203.0.113.10 -turn-tls-listen :5349 -web-listen :443 -web-acme auto -web-acme-cache /var/lib/godesk-server/web-acme
```

```sh
sudo systemctl daemon-reload
sudo systemctl restart godesk-server.service
sudo journalctl -u godesk-server.service -n 30 --no-pager
curl -fsS https://203-0-113-10.sslip.io/healthz
```

`auto` 根据 `-turn-public-ip` 生成域名。首次访问会触发 Let's Encrypt 通过公网 TCP 443 进行 TLS-ALPN-01 验证，服务将账户和证书写入持久缓存。访问 `https://203-0-113-10.sslip.io/` 打开网页。

sslip.io 是共享域名，可能遇到 Let's Encrypt 的签发频率限制。遇到限制时可用自己的域名替换 `-web-acme auto`，先将其 A 记录指向服务器。也可使用现成的 CA 证书，设置 `-web-tls-cert` 和 `-web-tls-key` 并省略 `-web-acme` 和 `-web-acme-cache`。网页地址须使用证书覆盖的主机名。

| 端口 | 协议 | 用途 |
|---|---|---|
| 443 | TCP | 网页 HTTPS、浏览器信令、Let's Encrypt TLS-ALPN-01 |
| 8443 或现有信令端口 | TCP | 电脑、手机的 IP 公钥信令 |
| 3478 | UDP | STUN、TURN UDP，由 `-turn-listen` 指定 |
| 3478 或已配置的 TCP 端口 | TCP | 网页和手机的 TURN TCP，由 `-turn-tcp-listen` 指定 |
| 5349 或现有 TURN TLS 端口 | TCP | 已配置的 IP 公钥 TURN TLS，供电脑使用 |
| 49160–49259 | UDP | 现有 TURN 中继端口范围 |

#### 443 已被宝塔、nginx 等占用

安装脚本会在安装或重启服务前检查 TCP 443。端口已被宝塔、nginx 等其他服务占用时，脚本会提示并退出。可以按以下步骤让网页入口使用 8445，由现有面板申请证书。

1. 在宝塔「网站 › 添加站点」新建站点，域名填 `203-0-113-10.sslip.io`（换成你的 IP，用连字符），再在站点的「SSL › Let's Encrypt」用文件验证申请证书。证书保存在 `/www/server/panel/vhost/cert/<域名>/`。
2. 替换二进制并复制证书，让服务账号可以读取：

   ```sh
   sudo systemctl stop godesk-server
   sudo install -m 0755 ./godesk-server /usr/local/bin/godesk-server
   sudo install -d -m 0700 -o godesk-server -g godesk-server /var/lib/godesk-server/web-cert
   sudo cp /www/server/panel/vhost/cert/203-0-113-10.sslip.io/{fullchain,privkey}.pem /var/lib/godesk-server/web-cert/
   sudo chown godesk-server:godesk-server /var/lib/godesk-server/web-cert/*.pem
   sudo chmod 600 /var/lib/godesk-server/web-cert/privkey.pem
   ```

3. 在 `/etc/godesk-server/server.json` 中加入以下三项，再启动服务：

   ```json
   "web-listen": ":8445",
   "web-tls-cert": "/var/lib/godesk-server/web-cert/fullchain.pem",
   "web-tls-key": "/var/lib/godesk-server/web-cert/privkey.pem"
   ```

4. 在云安全组和面板防火墙放行 TCP 8445。浏览器访问 `https://203-0-113-10.sslip.io:8445/`。
5. 面板续期后，将 `fullchain.pem` 和 `privkey.pem` 复制到同一目录，保留第 2 步的文件属主和权限。新的 TLS 握手会自动读取更新后的证书和私钥。两个文件依次复制期间，服务继续使用上一对有效文件。

需要回退时，删除这三项并重启服务。

网页入口签发的 ICE 配置包含 STUN、TURN UDP 和 TURN TCP。已有 IP 公钥 TURN TLS 继续供电脑使用。如果现有 IP 信令或 TURN 已经占用同一公网地址的 TCP 443，需要为网页监听安排独立的公网 TCP 443 地址，才能保留现有配置并使用 TLS-ALPN-01。

## 构建

在仓库根目录：

```sh
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o godesk-server ./cmd/godesk-server
```

得到一个静态链接的可执行文件，复制到服务器即可。

## 启动

```sh
export GODESK_SERVER_TOKEN="$(openssl rand -hex 32)"   # 客户端要填的服务密钥
export GODESK_TURN_SECRET="$(openssl rand -hex 32)"    # 只留在服务器上

./godesk-server -listen :443 \
  -tls-cert /etc/letsencrypt/live/desk.example.com/fullchain.pem \
  -tls-key  /etc/letsencrypt/live/desk.example.com/privkey.pem \
  -turn-public-ip 203.0.113.10 \
  -turn-host desk.example.com -turn-tls-listen :5349
```

把域名和 IP 换成服务器的实际值。**重启服务时请使用相同的两个密钥**，否则所有客户端都要重新填写服务密钥。

## 参数

| 参数 | 默认值 | 说明 |
|---|---|---|
| `-config` | | 从 JSON 文件读取部署参数。 |
| `-listen` | `127.0.0.1:8080` | 信令监听地址。对外服务一般用 `:443`。 |
| `-acme` | | 通过公网上的 TCP 443 为该域名自动申请证书。 |
| `-acme-cache` | `godesk-acme` | ACME 账户与证书缓存目录。 |
| `-web-listen` | | `-tls-identity` 模式的独立网页 HTTPS 地址，例如 `:443`。 |
| `-web-acme` | | 网页入口的 Let's Encrypt 域名。用 `auto` 从公网 IPv4 生成 sslip.io 域名。 |
| `-web-acme-cache` | TLS 身份文件旁的 `godesk-web-acme` | 网页 ACME 账户与证书缓存目录。 |
| `-web-tls-cert`、`-web-tls-key` | | 网页入口的 CA 证书链和私钥 PEM 文件，可代替网页 ACME。 |
| `-web-token` | | 可选的网页访问口令。 |
| `-tls-cert` | | TLS 证书（含证书链）的 PEM 文件。 |
| `-tls-key` | | TLS 私钥的 PEM 文件。 |
| `-tls-identity` | | 公网 IP 模式的 Ed25519 私钥文件。服务首次启动时创建，后续启动复用。 |
| `-turn-listen` | `0.0.0.0:3478` | TURN UDP 监听地址。 |
| `-turn-tcp-listen` | 沿用 `-turn-listen` | 仅适用于 `-tls-identity`。手机使用的明文 TURN TCP 监听地址，例如 `:3479`。 |
| `-turn-tls-listen` | | 可选的 TURN over TLS 监听地址，例如 `:5349`。 |
| `-turn-host` | | TURN TLS 使用的公网域名或 IP。公钥模式使用服务器的公网 IP。 |
| `-turn-public-ip` | | 公布给客户端的中继公网 IPv4。 |
| `-relay-bind` | `0.0.0.0` | 中继分配绑定的本机 IPv4。 |
| `-relay-min` | `49160` | 中继 UDP 端口范围的起点。 |
| `-relay-max` | `49259` | 中继 UDP 端口范围的终点。 |
| `-relay-only` | `false` | 强制所有媒体走中继，用来验证中继是否可用。 |
| `-max-signaling-connections` | `2048` | 同时开放的信令连接上限，包含在线设备和正在配对的控制端。 |
| `-turn-credential-ttl` | `8h` | TURN 凭据有效期。缩短有效期会影响长时间中继会话的续期。 |

| 环境变量 | 说明 |
|---|---|
| `GODESK_SERVER_TOKEN` | 服务密钥。客户端在「设置 › 跨网连接 › 服务密钥」里填它。 |
| `GODESK_TURN_SECRET` | 签发 TURN 临时凭据的密钥，只留在服务器上。 |

可用 `./godesk-server -config server.json` 启动。JSON 键名与命令行参数相同，去掉开头的 `-`。命令行上显式提供的参数优先。两个密钥通过环境变量设置。[完整配置示例](https://github.com/tangoui/godesk#服务端配置文件)

## 用 systemd 常驻

```ini
# /etc/systemd/system/godesk-server.service
[Unit]
Description=godesk cross-network service
After=network-online.target
Wants=network-online.target

[Service]
EnvironmentFile=/etc/godesk-server/server.env
ExecStart=/usr/local/bin/godesk-server -config /etc/godesk-server/server.json -listen :443 \
  -tls-cert /etc/godesk-server/fullchain.pem \
  -tls-key /etc/godesk-server/privkey.pem \
  -turn-public-ip 203.0.113.10 -turn-host desk.example.com -turn-tls-listen :5349
User=godesk-server
Group=godesk-server
StateDirectory=godesk-server
StateDirectoryMode=0700
AmbientCapabilities=CAP_NET_BIND_SERVICE
Restart=on-failure

[Install]
WantedBy=multi-user.target
```

先创建 `godesk-server` 服务账户，在 `/etc/godesk-server/` 写入 `server.json`（无配置可填 `{}`）并放入 TLS 证书与私钥，授予服务组读取权限。两个密钥写入 `/etc/godesk-server/server.env`，由 root 持有且权限设为 600。

```sh
GODESK_SERVER_TOKEN=...
GODESK_TURN_SECRET=...
```

```sh
sudo systemctl daemon-reload
sudo systemctl enable --now godesk-server
```

## 从 kkdesk-server 迁移

先准备与服务器架构匹配的 `godesk-server` 和本仓库的 `install-server.sh`。记录旧服务的启动参数，迁移时沿用原来的域名或公网 IP、信令端口和网页版配置。以下命令以旧服务使用默认目录为例。

```sh
sudo systemctl cat kkdesk-server.service
sudo systemctl disable --now kkdesk-server.service
getent group godesk-server >/dev/null || sudo groupadd --system godesk-server
id -u godesk-server >/dev/null 2>&1 || sudo useradd --system \
  --gid godesk-server --home-dir /nonexistent --shell /usr/sbin/nologin godesk-server
sudo install -d -o root -g godesk-server -m 0750 /etc/godesk-server
sudo install -d -o godesk-server -g godesk-server -m 0700 /var/lib/godesk-server
```

复制服务 token 和 TURN secret，改环境变量名。旧服务若使用 `/etc/kkdesk-server.env`，将第一条命令里的源文件换成该路径。`server.json` 中的旧目录引用也要改为新路径，`web-token` 等部署参数可以沿用。没有旧 `server.json` 时可保留安装器生成的空配置。

```sh
sudo sh -c 'umask 077; sed -e "s/^KKDESK_SERVER_TOKEN=/GODESK_SERVER_TOKEN=/" \
  -e "s/^KKDESK_TURN_SECRET=/GODESK_TURN_SECRET=/" \
  /etc/kkdesk-server/server.env > /etc/godesk-server/server.env'
sudo sh -c 'umask 077; sed -e "s|/etc/kkdesk-server/|/etc/godesk-server/|g" \
  -e "s|/var/lib/kkdesk-server/|/var/lib/godesk-server/|g" \
  /etc/kkdesk-server/server.json > /etc/godesk-server/server.json'
sudo chown root:godesk-server /etc/godesk-server/server.json
sudo chmod 0640 /etc/godesk-server/server.json
```

IP 公钥模式下，复制旧 TLS 身份私钥，客户端可以继续用原服务器公钥。域名模式可以复用原 Let's Encrypt 证书。自管证书按原配置的文件名复制，并在新服务中引用新路径。

```sh
# IP 公钥模式
sudo install -o godesk-server -g godesk-server -m 0600 \
  /var/lib/kkdesk-server/tls-identity.pem /var/lib/godesk-server/tls-identity.pem

# 域名模式使用已保存的证书文件时
sudo install -o root -g godesk-server -m 0640 \
  /etc/kkdesk-server/fullchain.pem /etc/kkdesk-server/privkey.pem /etc/godesk-server/
```

网页版启用了证书缓存或单独的网页证书时，复制旧部署中实际存在的目录。若旧缓存用的是默认的 `kkdesk-web-acme` 名称，将它复制到 `godesk-web-acme`，并同步修改 `server.json` 或 `ExecStart` 中的缓存路径。对于手工配置的 ACME 缓存，也按同样方式复制并更新路径。

```sh
# --web auto 使用的缓存
sudo cp -a /var/lib/kkdesk-server/web-acme /var/lib/godesk-server/web-acme
sudo chown -R godesk-server:godesk-server /var/lib/godesk-server/web-acme

# 使用独立网页证书时
sudo cp -a /var/lib/kkdesk-server/web-cert /var/lib/godesk-server/web-cert
sudo chown -R godesk-server:godesk-server /var/lib/godesk-server/web-cert
```

用与旧部署对应的方式安装。按需追加原有的 `--listen-port` 或 `--web auto`。原部署有自定义 systemd 参数或 drop-in 时，参照上面的 systemd 示例在新单元中重建，并更新路径、用户名和组名。

```sh
# 以下两条按原部署方式选一条
sudo bash install-server.sh --ip 203.0.113.10 --binary ./godesk-server
sudo bash install-server.sh desk.example.com 203.0.113.10 --binary ./godesk-server

sudo systemctl daemon-reload
sudo systemctl enable --now godesk-server.service
sudo journalctl -u godesk-server.service -n 30 --no-pager
```

切换成功后移除旧的 Certbot 部署钩子（如果有），后续续期由 GoDesk 的钩子处理。用 GoDesk 客户端重新填写跨网地址、服务密钥和服务器公钥，确认设备码以 `GD-` 开头。手机需要重新扫码配对。

```sh
sudo rm -f /etc/letsencrypt/renewal-hooks/deploy/kkdesk-server
```

## 客户端配置与验证

使用域名 HTTPS 时，访问 `https://desk.example.com/healthz`。返回 `ok` 表示 HTTPS 信令服务正在响应。公网 IP 公钥模式通过客户端保存配置后是否出现设备码来验证信令。中继连通性可通过强制中继验证。

1. 两台电脑在「设置 › 跨网连接」填同一个 **跨网服务** 地址（`https://desk.example.com`）和 **服务密钥**，点「保存跨网配置」。
2. 被控端开启「允许被远程控制」，连接页出现 `GD-` 开头的设备码，说明已经在服务上线。
3. 控制端用设备码连接，被控端接受。
4. 想确认中继可用：给服务端加 `-relay-only` 重启，再连一次，控制中心里「中继连接」应该被勾上。验证完记得去掉。

## 当前限制

- 单实例，所有设备共用一个服务密钥。
- 设备上线与配对状态只保存在内存里。服务重启后，被控端每 3 秒自动重连，设备码不变。
