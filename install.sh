#!/usr/bin/bash
# ============================================================
# 后端节点一键安装脚本
#   - 自动检测架构并下载最新 release 二进制
#   - 交互式输入配置（环境变量注入，无需 setting.json）
#   - 生成并启用 systemd 守护进程
#   - 非 root 运行时会提示是否改用 systemd --user（用户级服务）
# 用法：sudo bash install.sh      # 系统级安装（推荐，开机自启、独立于登录会话）
#       bash install.sh          # 非 root：确认后走 systemd --user，仅对当前用户生效
# ============================================================

text="
██╗██████╗ ██╗    ██╗      ███╗   ██╗ ██████╗ ██████╗ ███████╗
██║██╔══██╗██║    ██║      ████╗  ██║██╔═══██╗██╔══██╗██╔════╝
██║██████╔╝██║ █╗ ██║█████╗██╔██╗ ██║██║   ██║██║  ██║█████╗  
██║██╔═══╝ ██║███╗██║╚════╝██║╚██╗██║██║   ██║██║  ██║██╔══╝  
██║██║     ╚███╔███╔╝      ██║ ╚████║╚██████╔╝██████╔╝███████╗
╚═╝╚═╝      ╚══╝╚══╝       ╚═╝  ╚═══╝ ╚═════╝ ╚═════╝ ╚══════╝
                                                              
"
echo "$text"

set -e

# ---------- 前置检查与 systemd 作用域 ----------

# system = 系统级：写 /etc/systemd/system，开机自启走 multi-user.target（需 root）
# user   = 用户级：写 ~/.config/systemd/user，开机自启走 default.target（systemd --user，无需 root）
SYSTEMD_MODE="system"

if [ "$(id -u)" -ne 0 ]; then
    echo "提示：当前不是 root 环境，无法写入 /etc/systemd/system 与系统安装目录。"
    read -r -p "是否改用 systemd --user（用户级服务，仅对当前用户生效）？[y/N]: " USE_USER_SYSTEMD
    case "${USE_USER_SYSTEMD,,}" in
        y|yes) SYSTEMD_MODE="user" ;;
        *)
            echo "已取消：如需系统级安装，请用 sudo 重新运行" >&2
            exit 1
            ;;
    esac
fi

if ! command -v systemctl >/dev/null 2>&1; then
    echo "错误：未检测到 systemd（systemctl 不存在），无法创建守护进程" >&2
    exit 1
fi
# 用户级实例依赖登录会话与 DBus，容器 / cron 等环境常常拿不到，提前拦掉
if [ "$SYSTEMD_MODE" = "user" ] && ! systemctl --user list-units >/dev/null 2>&1; then
    echo "错误：当前环境无法使用 systemd --user（无用户级 systemd 实例或缺少 DBus 会话）" >&2
    echo "      可改用 sudo bash install.sh 做系统级安装" >&2
    exit 1
fi

SERVICE_NAME="lemon-ipw"
if [ "$SYSTEMD_MODE" = "user" ]; then
    SERVICE_FILE="${XDG_CONFIG_HOME:-$HOME/.config}/systemd/user/${SERVICE_NAME}.service"
    DEFAULT_INSTALL_DIR="${XDG_DATA_HOME:-$HOME/.local/share}/lemon-ipw"
    UNIT_USER_LINE=""
    UNIT_NETWORK_LINES=""
    UNIT_WANTED_BY="default.target"
else
    SERVICE_FILE="/etc/systemd/system/${SERVICE_NAME}.service"
    DEFAULT_INSTALL_DIR="/opt/lemon-ipw"
    # 系统级 unit 的 User= 行与 network-online 依赖；用户级没有这两个概念
    UNIT_USER_LINE="User=root
"
    UNIT_NETWORK_LINES="After=network-online.target
Wants=network-online.target
"
    UNIT_WANTED_BY="multi-user.target"
fi

# 统一 systemctl / journalctl 调用（用户级自动补 --user）
sc() { if [ "$SYSTEMD_MODE" = "user" ]; then systemctl --user "$@"; else systemctl "$@"; fi; }
jc() { if [ "$SYSTEMD_MODE" = "user" ]; then journalctl --user "$@"; else journalctl "$@"; fi; }

if ! command -v wget >/dev/null 2>&1 && ! command -v curl >/dev/null 2>&1; then
    echo "错误：未找到 wget 或 curl，无法下载" >&2
    exit 1
fi

# ---------- 架构检测 ----------
systemArch=$(uname -m)
case "$systemArch" in
    x86_64)         BINARY="lemonipw-linux-amd64" ;;
    i386|i486|i586|i686) BINARY="lemonipw-linux-386" ;;
    aarch64|arm64)  BINARY="lemonipw-linux-arm64" ;;
    armv7l|armv7hl) BINARY="lemonipw-linux-armv7" ;;
    armv6l)         BINARY="lemonipw-linux-armv6" ;;
    loongarch64)    BINARY="lemonipw-linux-loong64" ;;
    *)
        echo "错误：不支持的架构 '$systemArch'" >&2
        exit 1
        ;;
esac
echo "检测到架构 $systemArch，将下载 $BINARY"

# ---------- 交互式配置输入 ----------

# 生成 UUID（优先 /proc，其次 uuidgen，最后 /dev/urandom）
gen_uuid() {
    if [ -r /proc/sys/kernel/random/uuid ]; then
        cat /proc/sys/kernel/random/uuid
    elif command -v uuidgen >/dev/null 2>&1; then
        uuidgen | tr 'A-Z' 'a-z'
    else
        od -An -N16 -tx1 /dev/urandom | tr -d ' \n' | sed 's/\(........\)\(....\)\(....\)\(....\)\(............\)/\1-\2-\3-\4-\5/'
    fi
}

echo ""
echo "========================================"
echo " 配置后端节点（直接回车使用默认值）"
echo "========================================"

read -r -p "安装目录 [$DEFAULT_INSTALL_DIR]: " INSTALL_DIR
INSTALL_DIR=${INSTALL_DIR:-$DEFAULT_INSTALL_DIR}
# unit 里 WorkingDirectory/ExecStart 按 systemd 语法裸写（不加引号），
# 路径含空白会被拆成多个参数导致启动失败，这里提前拦掉
case "$INSTALL_DIR" in
    *[[:space:]]*)
        echo "错误：安装目录不能包含空格或制表符（当前值：$INSTALL_DIR）" >&2
        exit 1
        ;;
esac

read -r -p "监听端口 [8080]: " PORTS
PORTS=${PORTS:-8080}

read -r -p "单栈模式 SINGLE_STACK（留空=双栈，ipv4 或 ipv6）: " SINGLE_STACK

read -r -p "访问令牌 access-token（留空=不启用鉴权）: " ACCESS_TOKEN

read -r -p "DNS 服务器（留空=启动时自动探测系统 DNS；主从逗号分隔，如 119.28.28.28:53,223.5.5.5:53）: " DNS_SERVER

read -r -p "DNSSEC 专用 DNS（留空=沿用上面 dns-server）: " DNSSEC_DNS_SERVER

read -r -p "启用 IP 数据库 ipdb（首次启动下载约 450MB，用于 IP 归属地/ASN 类拨测）[y/N]: " IPDB_CHOICE
case "${IPDB_CHOICE,,}" in
    y|yes) IPDB="true" ;;
    *)     IPDB="false" ;;
esac

read -r -p "CORS 允许来源（逗号分隔，留空=不限）: " CORS

read -r -p "远端配置地址 remote-config-url（留空=不启用）: " REMOTE_CONFIG_URL

read -r -p "节点 id NODE_ID（回车自动生成 UUID；WS 注册与 HTTP 上报共用）: " NODE_ID
if [ -z "$NODE_ID" ]; then
    NODE_ID=$(gen_uuid)
    echo "节点 id（自动生成 UUID）: $NODE_ID"
fi

echo ""
echo "--- WS 通道接入（可选，接入独立中间件）---"
read -r -p "接入中间件 WS 通道？[y/N]: " WS_CHOICE
WS_URL=""
NODE_KEY=""
WS_USED_DEFAULT=""
case "${WS_CHOICE,,}" in
    y|yes)
        read -r -p "  中间件 WS 完整地址（含 wss:// 前缀与 /ws 路径，如 wss://host:8092/ws；多个用逗号分隔将同时连接全部；留空=贡献节点给 LEMONIPW项目组的两条公共中间件）: " WS_URL
        if [ -z "$WS_URL" ]; then
            WS_URL="wss://boce-api.api-ipw.wsmdn.top/ws,wss://middleware-1.api-ipw.wsmdn.top/ws"
            WS_USED_DEFAULT="true"
        fi
        # 多地址（逗号分隔）：逐段去掉首尾空白并校验 scheme。
        # 不清理的话空格会原样写进 unit 的 Environment，节点侧解析失败后只会反复重连，很难排查。
        _ws_norm=""
        _old_ifs="$IFS"; IFS=','
        for _seg in $WS_URL; do
            _seg="${_seg#"${_seg%%[![:space:]]*}"}"
            _seg="${_seg%"${_seg##*[![:space:]]}"}"
            case "$_seg" in
                ws://*|wss://*) ;;
                "")
                    IFS="$_old_ifs"
                    echo "错误：WS 地址含空段（检查是否多写了逗号）" >&2
                    exit 1
                    ;;
                *)
                    IFS="$_old_ifs"
                    echo "错误：WS 地址的每一段都需以 ws:// 或 wss:// 开头（问题段：${_seg}）" >&2
                    exit 1
                    ;;
            esac
            _ws_norm="${_ws_norm:+${_ws_norm},}${_seg}"
        done
        IFS="$_old_ifs"
        WS_URL="$_ws_norm"
        read -r -p "  注册 key（留空自动生成，中间件 ws-keys 必须包含此节点，否则注册被拒 401）: " NODE_KEY
        if [ -z "$NODE_KEY" ]; then
            NODE_KEY=$(gen_uuid | tr -d '-')
            echo "  注册 key（自动生成）: $NODE_KEY"
        fi
        ;;
esac

echo ""
echo "--- 其他环境变量（可选）---"
echo "输入额外的 Environment= 项，每行一个（如 GH_PROXY=https://ghproxy.com/），空行结束："
EXTRA_ENVS=""
while true; do
    read -r -p "  > " EXTRA
    [ -z "$EXTRA" ] && break
    if [ -z "$EXTRA_ENVS" ]; then
        EXTRA_ENVS="$EXTRA"
    else
        EXTRA_ENVS="$EXTRA_ENVS
$EXTRA"
    fi
done

# ---------- 汇总展示 ----------
echo ""
echo "========================================"
echo " 配置汇总"
echo "========================================"
echo "安装目录:     $INSTALL_DIR"
echo "服务名:       lemon-ipw"
if [ "$SYSTEMD_MODE" = "user" ]; then
    echo "服务作用域:   用户级（systemd --user，仅对当前用户生效）"
else
    echo "服务作用域:   系统级（systemd）"
fi
echo "监听端口:     $PORTS"
echo "节点 id:      $NODE_ID"
echo "单栈模式:     ${SINGLE_STACK:-双栈}"
echo "access-token: ${ACCESS_TOKEN:+已设置 (隐藏)}"
echo "DNS:          ${DNS_SERVER:-自动探测（系统 DNS）}"
echo "ipdb:         $IPDB"
echo "WS 接入:      $(if [ -n "$WS_URL" ]; then printf '%s (注册 key=%s)' "$WS_URL" "$NODE_KEY"; else printf '未启用'; fi)"
echo "========================================"
read -r -p "确认安装？[Y/n]: " CONFIRM
case "${CONFIRM,,}" in
    n|no) echo "已取消" ; exit 0 ;;
    *) : ;;
esac

# ---------- 下载二进制 ----------
echo ""
echo "正在获取最新版本..."
if command -v curl >/dev/null 2>&1; then
    LATEST_TAG=$(curl -s https://api.github.com/repos/nomdn/ipw-cn/releases/latest | grep -o '"tag_name": *"[^"]*"' | head -1 | cut -d'"' -f4)
else
    LATEST_TAG=$(wget -qO- https://api.github.com/repos/nomdn/ipw-cn/releases/latest | grep -o '"tag_name": *"[^"]*"' | head -1 | cut -d'"' -f4)
fi
if [ -z "$LATEST_TAG" ]; then
    echo "错误：无法获取最新版本号（检查网络或 GitHub API 速率限制）" >&2
    exit 1
fi
echo "最新版本：$LATEST_TAG"
DOWNLOAD_URL="https://github.com/nomdn/ipw-cn/releases/download/$LATEST_TAG/$BINARY"

mkdir -p "$INSTALL_DIR"
echo "下载 $BINARY ..."
if command -v wget >/dev/null 2>&1; then
    wget -q -O "$INSTALL_DIR/lemonipw" "$DOWNLOAD_URL"
else
    # -f 让 404/4xx 直接失败，避免把 GitHub 的 "Not Found" 页面存成二进制
    curl -fsSL -o "$INSTALL_DIR/lemonipw" "$DOWNLOAD_URL"
fi
chmod +x "$INSTALL_DIR/lemonipw"
echo "二进制已安装到 $INSTALL_DIR/lemonipw"

# ---------- 生成 systemd 服务 ----------

# 用户级 unit 目录（~/.config/systemd/user）默认可能不存在
mkdir -p "$(dirname "$SERVICE_FILE")"

# 收集环境变量（仅非空的写入，避免空值覆盖默认）
# 值里的双引号/反斜杠需要转义，否则会提前终止 systemd 的引号包裹、损坏 unit
ENV_LINES=""
add_env() {
    local name="$1" value="$2"
    [ -n "$value" ] || return 0
    value="${value//\\/\\\\}"
    value="${value//\"/\\\"}"
    ENV_LINES="${ENV_LINES}Environment=\"${name}=${value}\"
"
}
add_env PORTS "$PORTS"
add_env SINGLE_STACK "$SINGLE_STACK"
add_env ACCESS_TOKEN "$ACCESS_TOKEN"
add_env DNS_SERVER "$DNS_SERVER"
add_env DNSSEC_DNS_SERVER "$DNSSEC_DNS_SERVER"
add_env IPDB "$IPDB"
add_env CORS "$CORS"
add_env REMOTE_CONFIG_URL "$REMOTE_CONFIG_URL"
add_env WS_URL "$WS_URL"
add_env NODE_ID "$NODE_ID"
add_env NODE_KEY "$NODE_KEY"
if [ -n "$EXTRA_ENVS" ]; then
    while IFS= read -r line; do
        [ -n "$line" ] || continue
        add_env "${line%%=*}" "${line#*=}"
    done <<< "$EXTRA_ENVS"
fi

cat > "$SERVICE_FILE" << EOF
[Unit]
Description=Lemon IPW Backend Node
${UNIT_NETWORK_LINES}
[Service]
Type=simple
${UNIT_USER_LINE}WorkingDirectory=${INSTALL_DIR}
ExecStart=${INSTALL_DIR}/lemonipw
${ENV_LINES}Restart=always
RestartSec=5

[Install]
WantedBy=${UNIT_WANTED_BY}
EOF

echo "已生成服务文件 $SERVICE_FILE"

# ---------- 启动服务 ----------
sc daemon-reload
# restart 而非 enable --now：重跑安装改配置后旧进程必须重启才会生效
sc enable lemon-ipw
sc restart lemon-ipw
sc status lemon-ipw --no-pager | head -15

# 用户级服务默认随最后一个会话结束而停止，注销后要继续跑必须开 linger
if [ "$SYSTEMD_MODE" = "user" ]; then
    if loginctl show-user "$(id -un)" -p Linger 2>/dev/null | grep -q 'Linger=yes'; then
        echo "linger 已启用：用户注销后服务继续运行"
    elif loginctl enable-linger "$(id -un)" >/dev/null 2>&1; then
        echo "已启用 linger：用户注销后服务继续运行"
    else
        echo "提示：未能自动启用 linger，注销后服务会被停止。请手动执行：" >&2
        echo "      sudo loginctl enable-linger $(id -un)" >&2
    fi
fi

echo ""
echo "========================================"
echo " 安装完成"
echo "========================================"
# 用户级服务的运维命令都要带 --user，否则看到的是系统级命名空间（空）
if [ "$SYSTEMD_MODE" = "user" ]; then
    CTL_CMD="systemctl --user"
    JRN_CMD="journalctl --user -u"
else
    CTL_CMD="systemctl"
    JRN_CMD="journalctl -u"
fi
echo "常用命令："
echo "  $CTL_CMD status lemon-ipw      # 查看状态"
echo "  $JRN_CMD lemon-ipw -f      # 查看日志"
echo "  $CTL_CMD restart lemon-ipw     # 重启（改配置后）"
echo "验证：curl http://127.0.0.1:$PORTS/ 应返回 {\"status\":\"ok\"}"
if [ -n "$WS_URL" ]; then
    echo ""
    echo "WS 通道已启用，请把节点注册信息加入每一个对应中间件 setting.json 的 ws-keys（缺一个该条连接会被拒 401）："
    echo "  \"$NODE_ID\": \"$NODE_KEY\""
    echo "  地址清单："
    _old_ifs="$IFS"; IFS=','
    for _seg in $WS_URL; do
        echo "    - $_seg"
    done
    IFS="$_old_ifs"
fi
if [ -n "$WS_USED_DEFAULT" ]; then
    echo ""
    echo "========================================"
    echo "感谢您的贡献，请向 iduhih777@outlook.com 提交您的节点信息，谢谢！"
    echo "  节点 id:      $NODE_ID"
    echo "  注册 key:     $NODE_KEY"
    echo "  WS 地址:      $WS_URL"
    echo "  监听端口:     $PORTS"
    echo "  单栈模式:     ${SINGLE_STACK:-双栈}"
    echo "  access-token: ${ACCESS_TOKEN:+已设置 (隐藏)}"
    echo "  CORS:         ${CORS:-不限}"
    echo "  地区-运营商    请自行填写"
    echo "========================================"
fi
echo "========================================"
