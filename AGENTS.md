# AGENTS.md — HS-PRX 智能体协作指南

本文件面向操作或维护 `HS-PRX` 的 AI 智能体，提供确定性接口与安全约束。

## 核心原则

1. **严禁改变本机系统代理或触碰本机已安装的 HS-PRX（强制红线）**：
   - **绝对禁止**使用本机已安装的 `/Applications/HS-PRX.app` 或正在运行的本机 HS-PRX 服务（如 `127.0.0.1:23330`、端口 `23333` 等）进行开发测试，严禁向本机运行中的代理服务发起任何写入/修改请求，严禁改动 `~/.config/hs-prx/`、`~/Library/Application Support/hs-prx/`、本机 LaunchDaemon/LaunchAgent 及系统代理设置。
   - **所有测试与验证必须在完全隔离的独立环境中执行**：使用独立临时目录（`t.TempDir()`、自定义 `HS_PRX_CONFIG_DIR` 与 `HS_PRX_DATA_DIR`）以及随机临时监听端口（`127.0.0.1:0`）；当指定了 `HS_PRX_CONFIG_DIR` / `HS_PRX_DATA_DIR` 且该隔离目录无运行中实例时，严禁回退连接默认 `127.0.0.1:23330`。
2. **全流程交付与一键升级发布规范（强制要求）**：
   - 每次修改或新增功能后，必须走完完整发布流程才算任务完成：**同步递增版本号**（`Makefile`、`internal/app/engine.go`、`scripts/*.sh`、`README.md`、`docs/*.md`）→ **隔离环境通过全量 `go test -race` / `go test -tags desktop -race` / `go vet` / `make build`** → **提交并推送 `main` 到 GitHub** → **创建并推送 `vX.Y.Z` 标签触发 `.github/workflows/release.yml`** → **等待 GitHub Actions Release 构建全部通过并核验多平台安装包与 `SHA256SUMS.txt` 已发布** → **补充清晰中文 Release Notes**，确保旧版本用户可直接通过「设置 → HS-PRX 应用程序 → 检查更新 / 一键升级」或 `hs-prx update app` 完成升级。
3. **优先使用 `--json` 命令行或本地 REST / SSE API**（`http://127.0.0.1:23330/api/*`），不要解析人类可读表格或抓取 HTML。
4. **所有配置变更均经校验并原子落盘**：配置文件路径 `~/.config/hs-prx/config.json`（或 `$HS_PRX_CONFIG_DIR/config.json`），文件权限 `0600`。
5. **敏感字段保护**：节点密码、端口认证密码与 API 令牌仅存储于本地配置文件，日志与状态快照默认脱敏（不输出明文密码）。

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
