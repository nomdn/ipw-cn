#!/bin/sh
# 容器里同时跑中间件（8091/8092）和 nginx（CONSOLE_PORT，默认 8080）。
# 任一进程退出都带停另一个——健康检查打到 8080，中间件挂了必须表现为容器不健康。
set -u

# 注入对外监听端口（nginx 不支持环境变量展开，模板里的 listen 是占位符）
sed "s/listen CONSOLE_PORT;/listen ${CONSOLE_PORT:-8080};/" /etc/nginx/nginx.conf.template > /etc/nginx/nginx.conf

# 数据目录 + 首次启动的示例配置（没有 setting.json 也能进 setup 向导，这份只是给默认端口）
mkdir -p "${DATA_DIR:-/app/data}"
if [ ! -f /app/setting.json ]; then
    cp /app/setting.json.example /app/setting.json
fi

/app/middleware-plus &
MP=$!
nginx -g 'daemon off;' &
NG=$!

trap 'kill "$MP" "$NG" 2>/dev/null; exit 0' INT TERM

# 双进程都活着就继续等；谁先退出都算容器故障（退出码非 0），停掉另一个并收场
while kill -0 "$MP" 2>/dev/null && kill -0 "$NG" 2>/dev/null; do
    sleep 3
done

kill "$MP" "$NG" 2>/dev/null
exit 1
