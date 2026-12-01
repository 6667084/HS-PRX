# AGENTS.md — HS-PRX 智能体协作指南

本文件面向操作或维护 `HS-PRX` 的 AI 智能体，提供确定性接口与安全约束。

## 核心原则

1. **优先使用 `--json` 命令行或本地 REST / SSE API**（`http://127.0.0.1:23330/api/*`），不要解析人类可读表格或抓取 HTML。
2. **所有配置变更均经校验并原子落盘**：配置文件路径 `~/.config/hs-prx/config.json`（或 `$HS_PRX_CONFIG_DIR/config.json`），文件权限 `0600`。
3. **敏感字段保护**：节点密码、端口认证密码与 API 令牌仅存储于本地配置文件，日志与状态快照默认脱敏（不输出明文密码）。

## 常用确定性命令

```bash
hs-prx status --json
hs-prx node ls --json
hs-prx node import "anytls://..." --bind ep-default --json
hs-prx node probe --json
hs-prx port ls --json
hs-prx port set ep-default --listen 0.0.0.0 --port 23333 --json
hs-prx routing mode bypass_cn --json
hs-prx update status --json
hs-prx update core --auto on --json
hs-prx update rules --auto on --json
hs-prx alerts events --limit 20 --json
hs-prx daemon status --json
```

## 本地开发与验证

```bash
go test -race ./...
go vet ./...
go vet -tags desktop ./...
make build
```
