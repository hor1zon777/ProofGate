# PowCaptcha 版本记录

## v1.1 · 存储和备份

- 保留核心业务与核销数据的 SQLite 单事务边界。事件持久化后每 5 秒分批汇总，查询自动合并尚未汇总的尾部。v1.0 的小时统计不会重复计数。
- 可配置 7 到 30 天在线事件保留期，支持过期前按 UTC 月份写入独立 SQLite 归档。归档未成功时不删除热数据，归档目录需单独备份。
- 备份上限提高至 64 GiB，分块读写、容量与 WAL 监测、预留空间告警、支持桌面 Chromium 流式导出。
- 实测临时主库 2,166,628,352 字节通过备份、解密复检及还原长度校验。可在至少有 12 GiB 可用空间的测试机设置 `POW_LARGE_BACKUP=1`，执行 `go test -count=1 -run TestLargeBackup -timeout 15m ./internal/platform`。

## v1.0 · 初始版本

- Go 验证服务、ALTCHA v2 求解组件、SQLite、Vue 控制台、MFA、单次票据及加密备份与恢复。
