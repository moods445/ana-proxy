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
| （无参数） | 默认：未安装服务则提示安装；已安装则显示访问地址 |
| `serve` | 启动内建 HTTP 服务（动态网页报告，默认转入后台，`-f` 前台运行） |
| `once` | 立即分析一次（不生成文件） |
| `run` | 常驻运行，按 `-i` 分钟间隔分析（不启动网页） |
| `report` | 终端输出统计报告（Markdown，`-j` JSON） |
| `domains` | 域名/主机排行（`-t all\|proxy\|direct\|block`） |
| `direct` | 将域名加入直连规则（`-u` 域名，`-x` 移除，`-k` 不重启） |
| `proxy` | 将域名加入代理规则（`-u` 域名，`-x` 移除，`-k` 不重启） |
| `errors` | 错误类别与 Top 错误信息 |
| `prune` | 统计后清理超过 `-r` 天的日志 |
| `status` | 查看读取进度、最近分析记录、数据库大小、运行中服务 URL |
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
| `-f` | 前台运行，不进入后台（serve） | 关闭 |
| `-j` | JSON 输出 | 关闭 |
| `-q` | 安静模式 | 关闭 |
| `-v` | 详细输出 | 关闭 |

### 示例

```sh
/root/xray/ana-proxy                        # 未安装提示安装；已安装显示访问地址
/root/xray/ana-proxy serve -p 9000          # 指定端口，后台启动
/root/xray/ana-proxy serve -f               # 前台运行（调试或由 procd 托管）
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

无参数执行 `ana-proxy` 时：

- 未安装 procd 服务：提示执行 `ana-proxy install`，不会启动临时服务；
- 已安装：直接显示访问地址（运行中会同时显示 PID），不会重复启动。

`ana-proxy serve` 会：

1. 自动转入后台运行（独立会话，关闭终端不影响服务）：先绑定端口，再打印访问地址后父进程退出；
2. 子进程先增量统计一次，再启动内建 HTTP 服务，监听 `0.0.0.0:<端口>`；
3. 自动探测路由器局域网 IPv4，并打印访问地址，如 `http://192.168.0.100:23456/`；未用 `-p` 指定端口时在 20000~65535 中随机选择，若端口被占用自动重试 3 次，仍失败则报错退出；
4. 服务内每 `-i` 分钟（默认 60）自动统计一次；
5. 每个请求实时从 SQLite 渲染页面，不生成 `report.html`/`report.md` 等静态文件。

后台运行信息：

- 后台日志：`/root/xray/ana-proxy.log`（与数据库同目录）；
- 运行状态文件：`/root/xray/ana-proxy.state`（PID 与实际端口，程序退出时自动清除）；
- 启动成功后输出 `停止服务: kill <PID>`；若错过了启动输出，随时执行 `/root/xray/ana-proxy status` 查看运行中的 URL；
- 调试或由 procd 托管时使用 `-f` 保持前台运行。

页面特性：

- 每 60 秒自动刷新，显示生成时间与统计范围
- 顶部可切换近 1/3/7/30 天（`?d=1`、`?d=3` 等）
- 「日志清理」区块标题下显示 `info.log`、`error.log` 的当前大小与合计（人类可读格式，如 `26.8 MiB`），随页面刷新更新
- 「日志清理」区块提供两个功能：
  - **删除三天以前的日志**：立即执行一次统计并删除超过保留期的完整日志行，返回删除的字节数与行数；
  - **自动清理三天以前的日志**：开关每次统计后是否自动清理，设置持久化到 `/root/xray/ana-proxy.conf`（`auto_prune=1/0`，默认关闭）；`-n` 开发模式下不自动清理，但手动清理仍然可用；
- 直连/代理列表展示全部域名，默认折叠为前 10 条；表格右上角按钮可展开全部/收起（展开状态在本次会话内保留）
- 「禁止访问」区块按拦截次数列出所有被 block 的域名/IP、拦截次数与发起 IP，同样默认折叠前 10 条
- 「发起 IP」列：直连、代理访问表格按 `from <IP>` 自动解析来源地址，同一主机有多个来源时按次数降序展示前 3 个（DNS 查询等无来源 IP 的记录不显示）；旧数据库升级后首次分析会从保留日志自动回填历史来源 IP
- 每行「直连」「代理」「禁止连接」按钮可一键把该域名或 IP 写入 Xray 路由规则（`POST /api/route`，tag 为 `direct`/`proxy`/`block`），写入后自动备份、校验并重启 Xray；禁止连接会先二次确认；已存在于对应规则中的按钮会置灰不可点
- 页面右侧浮动目录，点击可跳转到各统计区块；窄屏下收起为右下角「目录」按钮
- JSON 接口：`/api/report?d=3&l=20`
- 手动清理接口：`POST /api/prune`
- 自动清理开关接口：`POST /api/autoprune`，请求体 `{"enabled":true|false}`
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

- 域名使用 `domain:example.com` 形式，匹配该域名及其子域名；IP 使用 `ip` 字段（如 `1.2.3.4/32`、`2001:db8::1/128`，也接受 CIDR 写法）。
- 规则插入到 `routing.rules` 最前面，确保优先级最高；重复执行不会产生重复条目。
- 加入直连/代理时会从其它规则对应字段（`domain`/`ip`）中移除同名条目，避免冲突。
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
- 实际运行命令：`ana-proxy serve -f -q -p <随机端口> -L /tmp/xray -b ... -c ... -r 3 -d 3 -l 20 -i 60`（`-f` 由 procd 托管，不再二次转入后台；安装时未指定 `-p` 则随机选一个 20000 以上端口并固定写入服务脚本）；
- 自动清理旧版本写入的 cron 任务，避免重复统计；
- 进程异常退出由 procd 自动拉起；
- 安装后直接执行 `ana-proxy` 即可显示访问地址；`ana-proxy status` 查看运行状态与详情。

## 统计口径

- 请求：`info.log` 中 `accepted` 行，目标主机按 `//host:port`、`http://host/path`、`tcp:`/`udp:host:port`、IPv6 `[addr]:port` 解析。
- 分类：按路由结果统计 `proxy`、`direct`、`block`（`block` 为拦截，不计入代理率）。
- 代理使用率：`proxy / (proxy + direct)`。
- 域名与 IP 分开标记（`kind` 为 `domain` / `ip`）。
- 发起 IP：解析 `from <来源>`（支持 `ip:port`、`tcp:ip:port`、`[IPv6]:port`），按「小时 + 主机 + 来源 IP + 出口」聚合到 `hour_host_client`，用于直连/代理表格的「发起 IP」列；`from DNS` 这类无 IP 记录不计入。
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
- 自动清理默认关闭，可在网页开启或配置 `auto_prune=1`；手动清理始终可用（网页「删除三天以前的日志」或 `prune` 命令）。
- 开发阶段保持默认即可不删除任何日志；`-n` 可显式跳过自动清理。

## 数据库结构

| 表 | 说明 |
|---|---|
| `hour_host` | 按小时 + 主机 + 入口 + 出口聚合的访问次数 |
| `hour_error` | 按小时 + 级别 + 类别 + 消息聚合的错误次数 |
| `hour_host_client` | 按小时 + 主机 + 发起请求 IP + 出口聚合的访问次数 |
| `log_state` | 日志读取进度 |
| `runs` | 每次分析的结果记录 |
| `meta` | 结构版本等元信息 |

## 构建与部署

构建与部署分离：

```sh
./build.sh      # 仅编译 linux/arm64 静态二进制到 src/ana-proxy
./build.sh -d   # 编译并自动部署：上传、校验版本、安装/重启 /etc/init.d/ana-proxy

# 覆盖参数
TARGET_ARCH=arm64 ./build.sh
DEPLOY_HOST=openwrt DEPLOY_DIR=/root/xray ./build.sh -d
```

`./build.sh -d` 上传完成后会自动执行远端 `ana-proxy install`：生成或更新 `/etc/init.d/ana-proxy`、`enable` 开机自启并重启服务。首次安装时在 20000~65535 随机选择空闲端口并固定写入服务脚本，之后重新部署沿用该端口、不再改变；旧版本遗留的 8080 等范围外端口会自动改为新的 20000+ 随机端口。已固定端口被其它程序占用时安装会报错，可停止占用进程或用 `-p` 指定端口。安装时还会结束遗留的手动/旧版本网页进程。

手动构建（源码位于 `src/`）：

```sh
cd src
GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o ana-proxy .
scp ana-proxy openwrt:/root/xray/
ssh openwrt 'chmod +x /root/xray/ana-proxy && /root/xray/ana-proxy version'
```

测试：`cd src && go test ./...`
