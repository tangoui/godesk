#!/usr/bin/env bash
set -euo pipefail

usage() {
  cat <<'EOF'
Usage: sudo bash install-server.sh DOMAIN PUBLIC_IPV4 [--binary PATH]
       sudo bash install-server.sh --ip PUBLIC_IPV4 [--listen-port PORT] [--web auto] [--binary PATH]

Installs kkdesk-server on Debian or Ubuntu with systemd.
Point DOMAIN at PUBLIC_IPV4 before running. The installer reuses a
Let's Encrypt certificate for DOMAIN or obtains one on TCP 80.
IP mode generates a persistent server identity and defaults to TCP 8443.
Copy its public key into the kkdesk clients.
Use --web auto with a compatible binary to add HTTPS on TCP 443 at
the IPv4 address written with hyphens, followed by .sslip.io.
EOF
}

fail() { printf 'kkdesk-server: %s\n' "$*" >&2; exit 1; }

print_web_url() {
  printf '网页版入口  https://%s.sslip.io/\n' "${public_ip//./-}"
  printf '请在云安全组和服务器防火墙放行 TCP 443。首次访问时申请网页证书。\n'
}

prepare_web_upgrade() {
  local dropin dropin_paths
  local -a dropins
  dropin_paths=$(systemctl show --property=DropInPaths --value kkdesk-server.service) || return 1
  read -r -a dropins <<< "$dropin_paths"
  for dropin in "${dropins[@]}"; do
    if [[ ! -r $dropin ]] || grep -Eq '^[[:blank:]]*ExecStart[[:blank:]]*=' "$dropin"; then
      return 1
    fi
  done
  awk -v extra="$web_args" -v binary="$installed_binary" -v ip="$public_ip" -v check="$work_dir/ip-entry" '
    function flag_value(line, flag,    value) {
      value = line
      if (!sub("^.*[[:blank:]]--?" flag "([[:blank:]]+|=)", "", value)) return ""
      if (!match(value, /^("[^"]+"|\047[^\047]+\047|[^[:blank:]]+)/)) return ""
      value = substr(value, 1, RLENGTH)
      if (value ~ /^["\047]/) value = substr(value, 2, length(value) - 2)
      return value
    }
    /^[[:blank:]]*ExecStart[[:blank:]]*=/ && !collecting {
      count++
      collecting = 1
      command = $0
      sub(/^[^=]*=[[:blank:]]*/, "", command)
    }
    collecting {
      if (command == "") exit 1
      if (first && $0 ~ /^[[:blank:]]*[#;]/) { print; next }
      if (first) command = command " " $0
      if (sub(/\\$/, " ", command)) { first = 1; print; next }
      collecting = first = 0
      identity = flag_value(command, "tls-identity")
      listen = flag_value(command, "listen")
      if (index(command, binary " ") != 1 || identity !~ /^\// ||
          listen !~ /:[0-9]+$/ || listen ~ /:443$/ ||
          flag_value(command, "turn-public-ip") != ip) exit 1
      print identity "\n" listen > check
      if (command ~ /[[:blank:]]-+web-(listen|acme|acme-cache|tls-cert|tls-key)([[:blank:]]|=)/) {
        if (!index(command " ", " " extra " ")) exit 1
        print "web" > check
      } else {
        $0 = $0 " " extra
      }
    }
    { print }
    END { if (count != 1 || collecting) exit 1 }
  ' "$unit_file" >"$work_dir/kkdesk-server.service"
}

check_web_port() {
  local own_pid=0 listeners inode fd target
  local -a tables=(/proc/net/tcp)
  if [[ -r /proc/net/tcp6 ]]; then
    tables+=(/proc/net/tcp6)
  fi
  listeners=$(awk '$2 ~ /:01BB$/ && $4 == "0A" { print $10 }' "${tables[@]}") ||
    fail '无法检查 TCP 443，请确认可以读取 /proc/net/tcp。'
  [[ -n $listeners ]] || return 0
  if [[ ${1:-} == web ]]; then
    own_pid=$(systemctl show --property=MainPID --value kkdesk-server.service)
  fi
  for inode in $listeners; do
    if [[ $own_pid =~ ^[1-9][0-9]*$ ]]; then
      for fd in /proc/"$own_pid"/fd/*; do
        target=$(readlink "$fd") || continue
        if [[ $target == "socket:[$inode]" ]]; then
          continue 2
        fi
      done
    fi
    fail 'TCP 443 已被其他服务占用。请参阅 docs/deploy/server.md 的「443 已被宝塔、nginx 等占用」，使用其他端口配置网页入口。'
  done
}

replace_file() {
  local source=$1 target=$2 mode=$3 next_file
  next_file=$(mktemp "$target.XXXXXX") || return 1
  if ! install -m "$mode" "$source" "$next_file" || ! mv -f "$next_file" "$target"; then
    rm -f "$next_file"
    return 1
  fi
}

check_health() {
  local host=$1 port=$2 dial_host=$3 reply
  shift 3
  reply=$(curl -fsS "$@" --retry 8 --retry-connrefused --retry-delay 1 --max-time 3 \
    --noproxy '*' --connect-to "$host:$port:$dial_host:$port" "https://$host:$port/healthz") &&
    [[ $reply == ok ]]
}

if [[ ${1:-} == -h || ${1:-} == --help ]]; then
  usage
  exit
fi
if [[ $# -lt 2 ]]; then
  usage >&2
  exit 2
fi
mode=$1
public_ip=$2
shift 2
binary=
web=
listen_port=443
if [[ $mode == --ip ]]; then
  listen_port=8443
fi
while (( $# )); do
  [[ $# -ge 2 ]] || fail "missing value for $1"
  case $1 in
    --binary) binary=$2; [[ -f $binary && -r $binary ]] || fail 'use --binary with a readable kkdesk-server file' ;;
    --listen-port) listen_port=$2 ;;
    --web) [[ $mode == --ip && $2 == auto ]] || fail 'use --web auto with --ip'; web=$2 ;;
    *) fail "unknown option $1" ;;
  esac
  shift 2
done
if ! [[ $listen_port =~ ^[1-9][0-9]{0,4}$ ]] || (( listen_port > 65535 )); then
  fail 'invalid HTTPS port'
fi
(( listen_port != 5349 )) || fail 'TCP 5349 is used by TURN TLS'
service_host=$public_ip
if [[ $mode != --ip ]]; then
  label='[a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?'
  [[ ${#mode} -le 253 && $mode =~ ^($label\.)+$label$ ]] || fail 'provide a DNS name such as desk.example.com or use --ip'
  service_host=${mode,,}
fi
[[ $public_ip =~ ^([0-9]{1,3}\.){3}[0-9]{1,3}$ ]] || fail 'provide an IPv4 address'
IFS=. read -r -a octets <<< "$public_ip"
for octet in "${octets[@]}"; do
  if [[ $octet != 0 && $octet == 0* ]] || (( 10#$octet > 255 )); then
    fail 'invalid IPv4 address'
  fi
done

[[ $(uname -s) == Linux && -d /run/systemd/system ]] || fail 'run this installer on Linux with systemd running'
(( EUID == 0 )) || fail 'run this installer with sudo'
command -v apt-get >/dev/null || fail 'this installer requires Debian or Ubuntu'
case $(uname -m) in
  x86_64) arch=amd64 ;;
  aarch64) arch=arm64 ;;
  *) fail 'supported architectures are x86_64 and aarch64' ;;
esac

install_dir=/etc/kkdesk-server
env_file=$install_dir/server.env
config_file=$install_dir/server.json
installed_binary=/usr/local/bin/kkdesk-server
unit_file=/etc/systemd/system/kkdesk-server.service
lineage=/etc/letsencrypt/live/$service_host
renewal_hook=/etc/letsencrypt/renewal-hooks/deploy/kkdesk-server
identity_file=/var/lib/kkdesk-server/tls-identity.pem
web_args=
if [[ $web == auto ]]; then
  web_args='-web-listen :443 -web-acme auto -web-acme-cache /var/lib/kkdesk-server/web-acme'
fi
required_flag=-config
if [[ $mode == --ip ]]; then
  required_flag=-tls-identity
fi
service_url=https://$service_host
if (( listen_port != 443 )); then
  service_url+=:$listen_port
fi

exec 9>/run/lock/kkdesk-server-install.lock
flock -n 9 || fail 'another installation is in progress'
umask 077
work_dir=$(mktemp -d)
trap 'rm -rf "$work_dir"' EXIT

unit_state=$(systemctl show --property=LoadState --value kkdesk-server.service)
if [[ $unit_state != not-found ]]; then
  fragment=$(systemctl show --property=FragmentPath --value kkdesk-server.service)
  [[ $unit_state == loaded && $fragment == "$unit_file" ]] ||
    fail 'existing service uses a different systemd unit; follow the manual upgrade instructions'
fi

if [[ $web == auto && ! -e $unit_file && $listen_port == 443 ]]; then
  fail 'IP signaling and the web listener need separate TCP ports; use an IP signaling port such as 8443'
fi

if [[ $web == auto ]]; then
  existing_web=
  can_upgrade=
  if [[ -e $unit_file ]] && prepare_web_upgrade; then
    can_upgrade=yes
    {
      IFS= read -r probe_identity
      IFS= read -r probe_listen
      IFS= read -r existing_web || true
    } <"$work_dir/ip-entry"
  fi
  check_web_port "$existing_web"
  if [[ -e $unit_file && $can_upgrade != yes ]]; then
    fail 'cannot append web flags to the installed ExecStart; follow the systemd upgrade instructions'
  fi
fi

if [[ -z $binary && $web == auto ]]; then
  if [[ ! -x $installed_binary ]] || ! "$installed_binary" -help >"$work_dir/help" 2>&1 ||
      ! grep -Fq -- '-web-listen' "$work_dir/help"; then
    fail 'use --binary with a kkdesk-server build that supports -web-listen'
  fi
fi

packages=()
command -v curl >/dev/null || packages+=(curl)
command -v openssl >/dev/null || packages+=(openssl)
[[ -s /etc/ssl/certs/ca-certificates.crt ]] || packages+=(ca-certificates)
if [[ ! -e $unit_file && $mode != --ip && ( ! -s $lineage/fullchain.pem || ! -s $lineage/privkey.pem ) ]]; then
  command -v certbot >/dev/null || packages+=(certbot)
fi
if (( ${#packages[@]} )); then
  apt-get update
  apt-get install -y "${packages[@]}"
fi

if [[ -z $binary && -x $installed_binary ]] &&
    "$installed_binary" -help >"$work_dir/help" 2>&1 &&
    grep -Fq -- "$required_flag" "$work_dir/help"; then
  server=$installed_binary
else
  server=$work_dir/server
fi

if [[ -z $binary && $server != "$installed_binary" ]]; then
  # Build a fixed, published server revision (never a moving branch: this
  # runs as root and installs a service). It has -config, /healthz, pinned
  # public keys for --ip, the phone rendezvous, signed device-code
  # registration and per-computer phone credentials. A local build can be
  # supplied with --binary.
  revision=v0.0.0-20261126133313-757fc1858421
  if [[ $(go version 2>/dev/null || true) =~ go1\.([0-9]+) ]] && (( BASH_REMATCH[1] >= 27 )); then
    go_bin=$(command -v go)
  else
    go_version=1.27.4
    case $arch in
      amd64) checksum=7226736c2339719cda28fbf3a54d71aa63bcefe376e98cef00034268dab24840 ;;
      arm64) checksum=3392582988a273a87ab5043ee1b2c9c17a2c3c00580bf9326c47a2e0aaaeac92 ;;
    esac
    curl -fsSL "https://go.dev/dl/go$go_version.linux-$arch.tar.gz" -o "$work_dir/go.tar.gz"
    printf '%s  %s\n' "$checksum" "$work_dir/go.tar.gz" | sha256sum -c -
    tar -xzf "$work_dir/go.tar.gz" -C "$work_dir"
    go_bin=$work_dir/go/bin/go
  fi
  printf 'Building kkdesk-server for Linux %s\n' "$arch"
  export GOBIN="$work_dir" GOENV=off GOWORK=off GOTOOLCHAIN=local GOOS=linux GOARCH="$arch" CGO_ENABLED=0
  if ! "$go_bin" install -trimpath "github.com/tangoui/kkdesk/cmd/kkdesk-server@$revision"; then
    printf 'Retrying the server build\n' >&2
    "$go_bin" install -trimpath "github.com/tangoui/kkdesk/cmd/kkdesk-server@$revision"
  fi
  binary=$work_dir/kkdesk-server
fi

if [[ -n $binary ]]; then
  install -m 0755 "$binary" "$server"
  "$server" -help >"$work_dir/help" 2>&1 || fail 'unable to run the supplied kkdesk-server on this machine'
  grep -Fq -- "$required_flag" "$work_dir/help" || fail "the server binary must support $required_flag"
fi

if [[ $web == auto ]]; then
  grep -Fq -- '-web-listen' "$work_dir/help" || fail 'the server binary must support -web-listen'
fi

if [[ -e $unit_file ]]; then
  if [[ $web == auto ]]; then
    probe_port=${probe_listen##*:}
    probe_host=${probe_listen%:*}
    if [[ -z $probe_host || $probe_host == 0.0.0.0 || $probe_host == '[::]' ]]; then
      probe_host=127.0.0.1
    fi
    openssl pkey -in "$probe_identity" -pubout -out "$work_dir/public.pem" ||
      fail 'cannot read the installed IP identity'
    cp -p "$unit_file" "$work_dir/previous.service"
  fi
  if [[ -n $binary ]]; then
    effective_start=$(systemctl show --property=ExecStart --value kkdesk-server.service)
    [[ -x $installed_binary && $effective_start == "{ path=$installed_binary ;"* ]] ||
      fail 'existing unit requires a manual upgrade of its server binary'
    cp -pL "$installed_binary" "$work_dir/previous-server"
  fi
  if { [[ $web != auto ]] || replace_file "$work_dir/kkdesk-server.service" "$unit_file" 0644; } &&
      { [[ -z $binary ]] || replace_file "$server" "$installed_binary" 0755; } &&
      systemctl daemon-reload && systemctl restart kkdesk-server.service &&
      { [[ $web != auto ]] || check_health "$public_ip" "$probe_port" "$probe_host" --insecure --pinnedpubkey "$work_dir/public.pem"; } &&
      sleep 1 && systemctl is-active --quiet kkdesk-server.service; then
    printf 'kkdesk-server 已重启，原有启动参数已保留。\n'
    if [[ $web == auto ]]; then
      print_web_url
    fi
  else
    if [[ -n $binary ]]; then
      replace_file "$work_dir/previous-server" "$installed_binary" 0755
    fi
    if [[ $web == auto ]]; then
      replace_file "$work_dir/previous.service" "$unit_file" 0644
    fi
    systemctl daemon-reload
    systemctl reset-failed kkdesk-server.service || true
    systemctl restart kkdesk-server.service || true
    fail 'upgrade failed. Run sudo journalctl -u kkdesk-server -n 50 --no-pager'
  fi
  exit
fi

tls_args="-tls-cert $install_dir/fullchain.pem -tls-key $install_dir/privkey.pem"
if [[ $mode == --ip ]]; then
  if ! curl --help all | grep -Fq -- '--pinnedpubkey'; then
    fail 'curl must support --pinnedpubkey'
  fi
  tls_args="-tls-identity $identity_file"
elif [[ ! -s $lineage/fullchain.pem || ! -s $lineage/privkey.pem ]]; then
  certbot certonly --standalone --non-interactive --agree-tos \
    --register-unsafely-without-email --cert-name "$service_host" -d "$service_host"
fi
[[ $mode == --ip || ( -s $lineage/fullchain.pem && -s $lineage/privkey.pem ) ]] ||
  fail "certificate files are missing under $lineage"

getent group kkdesk-server >/dev/null || groupadd --system kkdesk-server
if ! id -u kkdesk-server >/dev/null 2>&1; then
  useradd --system --gid kkdesk-server --home-dir /nonexistent --shell /usr/sbin/nologin kkdesk-server
fi
[[ $(id -gn kkdesk-server) == kkdesk-server ]] || fail 'the kkdesk-server account must use the kkdesk-server group'

install -d -o root -g kkdesk-server -m 0750 "$install_dir"
if [[ ! -e $env_file ]]; then
  printf 'KKDESK_SERVER_TOKEN=%s\nKKDESK_TURN_SECRET=%s\n' \
    "$(openssl rand -hex 32)" "$(openssl rand -hex 32)" >"$work_dir/server.env"
  install -m 0600 "$work_dir/server.env" "$env_file"
fi
if [[ ! -e $config_file ]]; then
  printf '{}\n' >"$work_dir/server.json"
  install -o root -g kkdesk-server -m 0640 "$work_dir/server.json" "$config_file"
fi
chgrp kkdesk-server "$config_file"
chmod 0640 "$config_file"

cat >"$work_dir/kkdesk-server.service" <<EOF
[Unit]
Description=kkdesk cross-network service
After=network-online.target
Wants=network-online.target

[Service]
EnvironmentFile=$env_file
ExecStart=$installed_binary -config $config_file -listen :$listen_port $tls_args -turn-public-ip $public_ip -turn-host $service_host -turn-tls-listen :5349${web_args:+ $web_args}
User=kkdesk-server
Group=kkdesk-server
StateDirectory=kkdesk-server
StateDirectoryMode=0700
AmbientCapabilities=CAP_NET_BIND_SERVICE
CapabilityBoundingSet=CAP_NET_BIND_SERVICE
NoNewPrivileges=yes
Restart=on-failure
RestartSec=2s

[Install]
WantedBy=multi-user.target
EOF

cat >"$work_dir/renewal-hook" <<EOF
#!/bin/sh
set -eu
if [ "\${RENEWED_LINEAGE:-}" = "$lineage" ] &&
    [ "\$(cat "$install_dir/tls-lineage" 2>/dev/null || true)" = "$lineage" ]; then
    install -o root -g kkdesk-server -m 0640 "$lineage/fullchain.pem" "$install_dir/fullchain.pem"
    install -o root -g kkdesk-server -m 0640 "$lineage/privkey.pem" "$install_dir/privkey.pem"
    if [ "\${1:-}" = '--copy-only' ]; then exit 0; fi
    systemctl try-restart kkdesk-server.service
fi
EOF
if [[ $mode == --ip ]]; then
  lineage=
fi
printf '%s\n' "$lineage" >"$work_dir/tls-lineage"
install -m 0600 "$work_dir/tls-lineage" "$install_dir/tls-lineage"
if [[ $mode != --ip ]]; then
  install -D -m 0755 "$work_dir/renewal-hook" "$renewal_hook"
  RENEWED_LINEAGE="$lineage" "$renewal_hook" --copy-only
fi

if [[ -n $binary ]]; then
  replace_file "$server" "$installed_binary" 0755
fi
replace_file "$work_dir/kkdesk-server.service" "$unit_file" 0644
systemctl daemon-reload
systemctl enable kkdesk-server.service
systemctl restart kkdesk-server.service

health_args=()
if [[ $mode == --ip ]]; then
  for _ in {1..8}; do
    [[ -s $identity_file ]] && break
    sleep 1
  done
  [[ -s $identity_file ]] || fail 'server identity was not created. Run sudo journalctl -u kkdesk-server -n 50 --no-pager'
  openssl pkey -in "$identity_file" -pubout -out "$work_dir/public.pem"
  health_args=(--insecure --pinnedpubkey "$work_dir/public.pem")
fi
if ! check_health "$service_host" "$listen_port" 127.0.0.1 "${health_args[@]}"; then
  fail 'health check failed. Run sudo journalctl -u kkdesk-server -n 50 --no-pager'
fi
printf '\n服务地址  %s\n' "$service_url"
if [[ $mode == --ip ]]; then
  # An Ed25519 SubjectPublicKeyInfo ends with the 32-byte public key.
  public_key=$(openssl pkey -pubin -in "$work_dir/public.pem" -outform DER | tail -c 32 | openssl base64 -A)
  printf '服务器公钥  %s\n' "$public_key"
  if [[ $web == auto ]]; then
    print_web_url
  fi
elif "$installed_binary" -help 2>&1 | grep -- '-web-token' >/dev/null; then
  printf '网页版入口  %s/\n' "$service_url"
fi
printf "读取客户端服务密钥  sudo sed -n 's/^KKDESK_SERVER_TOKEN=//p' %s\n" "$env_file"
