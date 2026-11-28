# TODO v1

最小可编码单元清单。完成一项将 `[ ]` 改为 `[x]`，并与实际进度保持同步。

- [x] Go 项目骨架、纯 Go SQLite 驱动（modernc.org/sqlite），无 CGO
- [x] 解析 info.log：`//host:port`、`http://host/path`、`socks tcp:`、DNS `udp:`、IPv6
- [x] 解析 error.log：级别、类别、连接编号/IP 归一化
- [x] SQLite 表结构：hour_host、hour_error、log_state、runs、meta
- [x] 增量读取：记录 inode/size/offset/last_sec，仅处理新增日志
- [x] 报告生成：总览、代理使用率、代理/直连/总排行、错误统计、小时趋势
- [x] 命令与短参数：once/run/report/domains/errors/prune/status/version/help
- [x] 清理三天前日志：先统计后清理，`-n` 开发模式跳过
- [x] flock 防并发；`run` 按小时对齐运行
- [x] 单元测试：解析、增量、清理、去重
- [x] arm64 交叉编译并部署到 `/root/xray`，实机全量日志验证
- [x] 文档 `docs/usage.md`
- [x] 定时任务由程序安装/删除：`install` / `uninstall` 写入 crontab 并重启 cron
- [x] 日志时区自动识别（最后一行时间 vs mtime），修正历史数据 8 小时偏移
- [x] 显示时区可配置并持久化：`tz -z UTC+8` 写入 `/root/xray/ana-proxy.conf`，重启生效
- [x] 默认无参数执行：统计一次并启动内建 HTTP 服务
- [x] 动态网页报告：按请求实时渲染，60 秒自动刷新，JSON/健康检查接口
- [x] 自动探测路由器局域网 IP 并打印访问地址（默认 20000 以上随机端口，可用 `-p`）
- [x] 端口被占用时自动重试 3 次随机端口，仍失败则报错退出
- [x] procd 开机自启服务：`install` / `uninstall` 管理，自动清理旧 cron
- [x] 域名直连/代理：`direct` / `proxy -u <域名> [-x] [-k]`，置顶规则、备份、校验、自动重启
