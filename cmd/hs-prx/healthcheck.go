package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/6667084/HS-PRX/internal/config"
	"github.com/6667084/HS-PRX/internal/doctor"
)

// cmdHealthcheck backs container HEALTHCHECK instructions and external monitoring (scratch
// images have no curl): exit 0 silently when the local daemon answers GET /healthz with "ok",
// otherwise print one reason to stderr and exit 1. It needs neither HOME nor a config write.
func cmdHealthcheck(ctx *cliContext, args []string) int {
	if len(args) > 0 {
		if args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
			fmt.Fprintln(os.Stderr, "用法：hs-prx healthcheck（服务健康时静默退出 0，否则输出原因并退出 1）")
			return 0
		}
		fmt.Fprintf(os.Stderr, "healthcheck：不支持的参数 %q\n", args[0])
		return 2
	}
	base, err := healthcheckBaseURL(ctx)
	if err != nil {
		fmt.Fprintln(os.Stderr, "healthcheck："+err.Error())
		return 1
	}
	if err := doctor.ProbeHealthz(context.Background(), base, doctor.HealthzTimeout); err != nil {
		fmt.Fprintln(os.Stderr, "healthcheck："+err.Error())
		return 1
	}
	return 0
}

// healthcheckBaseURL decides which management listener to probe:
//  1. an explicit --api;
//  2. the live runtime file (api-listen.json with a running PID), wildcard binds mapped to
//     the matching loopback address;
//  3. api.listen from an existing config file — except in an isolated environment
//     (HS_PRX_CONFIG_DIR / HS_PRX_DATA_DIR) outside a container, where falling back could hit
//     another instance on this host.
func healthcheckBaseURL(ctx *cliContext) (string, error) {
	if strings.TrimSpace(ctx.apiURL) != "" {
		return ctx.apiURL, nil
	}
	if rt, _, _ := readRuntimeAPIInfoWithPID(ctx.paths); rt != "" {
		if base := doctor.LocalBaseURL(rt); base != "" {
			return base, nil
		}
	}
	if config.HasPathEnvOverride() && !runningInContainer() {
		return "", errors.New("未找到运行中的 HS-PRX 实例（运行时文件 api-listen.json 不存在或进程已退出）")
	}
	cfg, exists, err := ctx.store.LoadIfExists()
	if err != nil {
		return "", fmt.Errorf("读取配置失败：%v", err)
	}
	if !exists {
		return "", errors.New("未找到运行中的 HS-PRX 实例（运行时文件与配置文件均不存在）")
	}
	base := doctor.LocalBaseURL(cfg.API.Listen)
	if base == "" {
		return "", fmt.Errorf("配置中的管理监听地址 %q 无效", cfg.API.Listen)
	}
	return base, nil
}

// runningInContainer reports a container deployment marked by the image (HS_PRX_CONTAINER=1) or
// by the explicit deployment override.
func runningInContainer() bool {
	return containerFromEnv(os.Getenv)
}

func containerFromEnv(getenv func(string) string) bool {
	switch strings.ToLower(strings.TrimSpace(getenv("HS_PRX_CONTAINER"))) {
	case "1", "true", "yes", "on":
		return true
	}
	switch strings.ToLower(strings.TrimSpace(getenv("HS_PRX_DEPLOY_ENV"))) {
	case "docker", "container", "podman", "k8s", "kubernetes":
		return true
	}
	return false
}
