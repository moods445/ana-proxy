# ana-proxy 使用说明

分析 OpenWrt 上 Xray 的访问/错误日志，按小时聚合写入 SQLite，并生成访问统计报告。

- 日志目录：`/tmp/xray`（`info.log`、`error.log`）
- 数据库：`/root/xray/ana-proxy.db`
- 配置：`/root/xray/ana-proxy.conf`
- 网页：`http://<路由器局域网IP>:<端口>/`（端口默认在 20000 以上随机选择，内建 HTTP 服务动态渲染，不生成静态文件）
- 二进制：`/root/xray/ana-proxy`（静态链接，无运行时依赖）

## 命令

所有功能通过子命令 + 短参数提供。

```
ana-proxy <命令> [短参数]
```

| 命令 | 说明 |
|---|---|
| （无参数） | 默认：统计一次，启动内建 HTTP 服务并按局域网地址访问 |
| `serve` | 启动内建 HTTP 服务（动态网页报告，端口默认 20000 以上随机） |
| `once` | 立即分析一次（不生成文件） |
| `run` | 常驻运行，按 `-i` 分钟间隔分析（不启动网页） |
| `report` | 终端输出统计报告（Markdown，`-j` JSON） |
| `domains` | 域名/主机排行（`-t all\|proxy\|direct\|block`） |
| `direct` | 将域名加入直连规则（`-u` 域名，`-x` 移除，`-k` 不重启） |
| `proxy` | 将域名加入代理规则（`-u` 域名，`-x` 移除，`-k` 不重启） |
| `errors` | 错误类别与 Top 错误信息 |
| `prune` | 统计后清理超过 `-r` 天的日志 |
| `status` | 查看读取进度、最近分析记录、数据库大小、服务地址 |
| `tz` | 查看或设置显示时区（持久化到配置文件） |
| `install` | 安装开机自启动服务（procd，自动启动网页） |
| `uninstall` | 停止并删除自启动服务 |
| `version` / `help` | 版本 / 帮助 |

### 短参数

| 参数 | 含义 | 默认 |
|---|---|---|
| `-L` | 日志目录 | `/tmp/xray` |
| `-b` | SQLite 数据库 | `/root/xray/ana-proxy.db` |
| `-c` | 配置文件 | `/root/xray/ana-proxy.conf` |
| `-p` | HTTP 服务端口（serve） | 20000 以上随机端口 |
| `-r` | 日志保留天数 | `3` |
| `-d` | 统计天数 | `3` |
| `-l` | 排行条数 | `20` |
| `-t` | 类型过滤（domains） | `all` |
| `-z` | 显示时区（tz） | 空（auto） |
| `-u` | 域名（direct/proxy） | 必填 |
| `-x` | 移除域名规则（direct/proxy） | 关闭 |
| `-k` | 不重启 Xray（direct/proxy） | 关闭 |
| `-i` | 分析间隔分钟（serve/run） | `60` |
| `-n` | 不清理日志（开发模式） | 关闭 |
| `-j` | JSON 输出 | 关闭 |
| `-q` | 安静模式 | 关闭 |
| `-v` | 详细输出 | 关闭 |

### 示例

```sh
/root/xray/ana-proxy                        # 统计并启动 http://<局域网IP>:<随机端口>/
/root/xray/ana-proxy serve -p 9000          # 指定端口启动网页服务
/root/xray/ana-proxy once -n                # 只统计，不删除日志
/root/xray/ana-proxy once                   # 统计并清理三天前日志
/root/xray/ana-proxy report -d 3 -l 30      # 终端查看最近三天 Top30
/root/xray/ana-proxy domains -t proxy       # 代理域名排行
/root/xray/ana-proxy direct -u example.com  # example.com 走直连
/root/xray/ana-proxy proxy -u example.com   # example.com 走代理
/root/xray/ana-proxy direct -u example.com -x  # 移除直连规则
/root/xray/ana-proxy errors -l 10           # 错误 Top10
/root/xray/ana-proxy status
```

## 内建网页服务

`ana-proxy`（无参数）或 `ana-proxy serve` 会：

1. 先增量统计一次；
2. 启动内建 HTTP 服务，监听 `0.0.0.0:<端口>`；
3. 自动探测路由器局域网 IPv4，并打印访问地址，如 `http://192.168.0.100:23456/`；未用 `-p` 指定端口时在 20000~65535 中随机选择，若端口被占用自动重试 3 次，仍失败则报错退出；
4. 服务内每 `-i` 分钟（默认 60）自动统计一次；
5. 每个请求实时从 SQLite 渲染页面，不生成 `report.html`/`report.md` 等静态文件。

页面特性：

- 每 60 秒自动刷新，显示生成时间与统计范围
- 顶部可切换近 1/3/7/30 天（`?d=1`、`?d=3` 等）
- JSON 接口：`/api/report?d=3&l=20`
- 健康检查：`/healthz`

该页面包含局域网可访问的流量统计（域名、代理/直连/拦截次数、代理率、错误、小时趋势），请按需控制访问范围。

## 域名直连 / 代理

```sh
/root/xray/ana-proxy direct -u example.com        # 加入直连
/root/xray/ana-proxy proxy  -u example.com        # 加入代理
/root/xray/ana-proxy direct -u example.com -x     # 从直连移除
/root/xray/ana-proxy proxy  -u example.com -k     # 只改配置，不重启 Xray
```

规则处理：

- 使用 `domain:example.com` 形式，匹配该域名及其子域名。
- 规则插入到 `routing.rules` 最前面，确保优先级最高；重复执行不会产生重复条目。
- 加入直连/代理时会从其它规则的 `domain` 列表中移除同名条目，避免冲突。
- 修改前备份到 `/root/xray/config.json.ana-bak`，写回后执行 `xray run -test -c` 校验，失败自动回滚。
- 默认校验通过后重启 Xray 使规则立即生效；`-k` 跳过重启（下次重启后生效）。
- 重启由程序完成（结束旧进程后以独立会话启动新进程），不依赖 `restart.sh`，SSH 断开不会导致 Xray 退出。
- 重启会短暂中断现有连接。

## 开机自启服务

`install` 通过 OpenWrt procd 注册常驻服务（不再使用 cron）：

```sh
/root/xray/ana-proxy install            # 安装并启动，开机自动运行网页服务
/root/xray/ana-proxy install -p 9000    # 指定端口
/root/xray/ana-proxy install -i 30      # 每 30 分钟统计一次
/root/xray/ana-proxy uninstall          # 停止并删除服务
```

- 生成 `/etc/init.d/ana-proxy` 并 `enable`，开机自动启动；
- 实际运行命令：`ana-proxy serve -q -p <随机端口> -L /tmp/xray -b ... -c ... -r 3 -d 3 -l 20 -i 60`（安装时未指定 `-p` 则随机选一个 20000 以上端口并固定写入服务脚本）；
- 自动清理旧版本写入的 cron 任务，避免重复统计；
- 进程异常退出由 procd 自动拉起；
- 可用 `ana-proxy status` 查看服务地址。

## 统计口径

- 请求：`info.log` 中 `accepted` 行，目标主机按 `//host:port`、`http://host/path`、`tcp:`/`udp:host:port`、IPv6 `[addr]:port` 解析。
- 分类：按路由结果统计 `proxy`、`direct`、`block`（`block` 为拦截，不计入代理率）。
- 代理使用率：`proxy / (proxy + direct)`。
- 域名与 IP 分开标记（`kind` 为 `domain` / `ip`）。
- 错误：按类别（read_response、write_response、read_request、write_request、dial、dns、tls、connection_ends、other）与归一化后的消息聚合，连接编号、IP 会脱敏为 `IP`/`IP6`。
- 时区：日志解析按写入进程时区自动识别（Xray 在 OpenWrt 上常以 UTC 写日志），保证统计与保留边界正确；报告与 `status` 的展示时间使用显示时区，默认 `auto`（跟随日志时区），可用 `tz` 命令固定为 `UTC+8` 等。

## 显示时区

```sh
/root/xray/ana-proxy tz                # 查看当前显示时区
/root/xray/ana-proxy tz -z UTC+8       # 固定为 UTC+8
/root/xray/ana-proxy tz -z auto        # 跟随日志时区
```

设置写入 `/root/xray/ana-proxy.conf`（`timezone=UTC+8`），保存在闪存上，重启后仍生效；网页服务会自动读取该配置。

## 增量与清理

- 每个日志文件在 `log_state` 表记录 inode、大小、读取偏移与最后时间戳；每次只读取新增内容。
- 清理条件：先完成增量统计，且清理边界（第一条不早于保留期的日志）已在已统计范围内，才会删除更早的完整行；因此三天以前的数据一定先入库。
- 清理采用“原地前移”方式：把保留部分按块前移覆盖文件开头，再截断文件尾部，不需要额外磁盘空间（适合空间紧张的 `/tmp`），Xray 以追加方式写日志不受影响。前移瞬间新写入的极少量日志行可能丢失，属于该方案已知取舍。
- 文件被轮转/截断（inode 变化或大小变小）时从 0 重新读取，并用最后时间戳避免重复统计。
- 开发阶段使用 `-n` 跳过清理。

## 数据库结构

| 表 | 说明 |
|---|---|
| `hour_host` | 按小时 + 主机 + 入口 + 出口聚合的访问次数 |
| `hour_error` | 按小时 + 级别 + 类别 + 消息聚合的错误次数 |
| `log_state` | 日志读取进度 |
| `runs` | 每次分析的结果记录 |
| `meta` | 结构版本等元信息 |

## 构建与部署

构建与部署分离：

```sh
./build.sh     # 仅编译 linux/arm64 静态二进制到 src/ana-proxy
./deploy.sh    # 上传到 openwrt:/root/xray/ 并校验版本

# 覆盖参数
TARGET_ARCH=arm64 ./build.sh
DEPLOY_HOST=openwrt DEPLOY_DIR=/root/xray ./deploy.sh
```

手动构建（源码位于 `src/`）：

```sh
cd src
GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o ana-proxy .
scp ana-proxy openwrt:/root/xray/
ssh openwrt 'chmod +x /root/xray/ana-proxy && /root/xray/ana-proxy version'
```

测试：`cd src && go test ./...`
