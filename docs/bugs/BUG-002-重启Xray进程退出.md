# BUG-002 重启 Xray 后进程随即退出

## 现象

`direct` / `proxy` 命令修改配置后调用 `/root/xray/restart.sh`，命令提示重启成功，但 Xray 在 SSH 会话结束后退出，10809 端口不再监听，代理中断。

## 复现步骤

1. 通过 SSH 执行 `ana-proxy direct -u example.com`。
2. 命令内部执行 `restart.sh`，其 `nohup ... &` 启动新 Xray。
3. SSH 会话退出后，`ps` 中已无 Xray 进程；`nohup.out` 无新的错误输出。

## 原因

`nohup` 仅在标准输出为终端时重定向到 `nohup.out`。通过 `exec.Command` 调用时 stdout 是 SSH 管道，新 Xray 继承了该管道；SSH 断开后写日志触发 SIGPIPE，进程退出。

## 修复

- 不再调用 `restart.sh`，由程序自行重启 Xray：
  - 扫描 `/proc/*/cmdline` 找到 `xray run` 进程，SIGTERM 等待 5 秒，必要时 SIGKILL。
  - 以 `SysProcAttr{Setsid:true}` 启动新进程，stdin/stdout/stderr 指向 `/root/xray/nohup.out`，脱离 SSH 会话。
  - 启动后检查进程存活，失败时提示查看 `nohup.out`。
- 配置写回前备份 `config.json.ana-bak`，并用 `xray run -test` 校验，失败自动回滚。

## 状态

已修复并实机验证：连续两次改规则重启后 Xray 持续运行，10809 正常监听，代理请求返回 200。
