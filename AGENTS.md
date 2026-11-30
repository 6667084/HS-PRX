# AGENTS.md — HS-PRX 智能体协作指南 / Agent Experience (AX) Guide

[中文](#中文) | [English](#english)

---

<a id="中文"></a>

## 中文

本文件面向操作或维护 `HS-PRX` 的 AI 智能体，提供确定性接口与安全约束。

### 核心原则

1. **优先使用 `--json` CLI 或本地 REST API**：不要解析人类可读表格或抓取 HTML。
2. **所有变更均经校验并原子落盘**：配置文件路径 `~/.config/hs-prx/config.json`（或 `$HS_PRX_CONFIG_DIR/config.json`）。
3. **敏感字段保护**：节点密码与端口认证密码仅存储于本地 `0600` 权限配置文件，日志与状态接口默认脱敏（不输出明文密码）。

### 常用确定性命令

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
```

### 本地开发与验证

```bash
go test ./...
go vet ./...
make build
```

---

<a id="english"></a>

## English

This file guides AI agents operating or contributing to `HS-PRX`.

### Rules of Thumb

1. **Prefer `--json` CLI commands or the local REST/SSE API** (`http://127.0.0.1:23330/api/*`) instead of scraping UI output.
2. **Atomic configuration**: All mutations validate inputs before writing `~/.config/hs-prx/config.json` (`0600` permissions).
3. **Secret hygiene**: Node passwords and endpoint credentials are redacted in logs and status snapshots.

### Deterministic Inspection & Control

```bash
hs-prx status --json
hs-prx node ls --json
hs-prx node probe --json
hs-prx port ls --json
hs-prx routing get --json
hs-prx update status --json
hs-prx alerts events --limit 20 --json
```

### Build & Test

```bash
go test ./...
go vet ./...
make build
```
