package api

import (
	"bytes"
	"fmt"
	"html/template"
	"net/http"
	"runtime"
	"strings"

	"github.com/6667084/HS-PRX/internal/app"
)

const defaultReleasesURL = "https://github.com/6667084/HS-PRX/releases/latest"

type promptActionItem struct {
	Title   string
	Desc    string
	Command string
}

type webPromptView struct {
	PageTitle       string
	BadgeText       string
	Heading         string
	Subtitle        string
	EnvLabel        string
	VersionText     string
	PlatformText    string
	HasUpdate       bool
	LatestVersion   string
	UpdateNote      string
	ReleaseURL      string
	RecommendedPkg  string
	Actions         []promptActionItem
	Footnote        string
	ShowBackToApp   bool
	BackToAppHref   string
	BackToAppLabel  string
	StatusBannerCls string
}

func acceptsHTML(r *http.Request) bool {
	if r == nil {
		return false
	}
	accept := strings.ToLower(r.Header.Get("Accept"))
	return strings.Contains(accept, "text/html") || strings.Contains(accept, "application/xhtml+xml")
}

func recommendedAssetHint(env, goos, goarch, ver string) string {
	v := strings.TrimPrefix(strings.TrimSpace(ver), "v")
	if v == "" {
		v = app.Version
	}
	switch env {
	case app.DeployEnvMacOSDesktop:
		if goarch == "arm64" {
			return fmt.Sprintf("HS-PRX-%s-macos-arm64.dmg", v)
		}
		return fmt.Sprintf("HS-PRX-%s-macos-amd64.dmg", v)
	case app.DeployEnvLinuxDesktop:
		return fmt.Sprintf("hs-prx-desktop_%s_%s.deb / .rpm", v, goarch)
	case app.DeployEnvWindowsDesktop:
		return fmt.Sprintf("HS-PRX-%s-windows-%s-setup.exe / hs-prx-%s-windows-%s.zip", v, goarch, v, goarch)
	case app.DeployEnvWindowsService:
		return fmt.Sprintf("HS-PRX-%s-windows-%s-machine-setup.exe", v, goarch)
	case app.DeployEnvWindowsHeadless:
		return fmt.Sprintf("hs-prx-%s-windows-%s-headless.zip", v, goarch)
	case app.DeployEnvDocker:
		return fmt.Sprintf("最新容器镜像或 hs-prx-%s-linux-%s.tar.gz", v, goarch)
	case app.DeployEnvLinuxHeadless:
		return fmt.Sprintf("hs-prx_%s_%s.deb / .rpm / hs-prx-%s-linux-%s.tar.gz", v, goarch, v, goarch)
	case app.DeployEnvMacOSHeadless:
		return fmt.Sprintf("hs-prx-%s-darwin-%s.tar.gz", v, goarch)
	default:
		return fmt.Sprintf("hs-prx-%s-%s-%s.tar.gz", v, goos, goarch)
	}
}

func safeReleaseURL(raw, latest string) string {
	u := strings.TrimSpace(raw)
	if strings.HasPrefix(u, "https://github.com/6667084/HS-PRX/") {
		return u
	}
	if lv := strings.TrimPrefix(strings.TrimSpace(latest), "v"); lv != "" {
		return "https://github.com/6667084/HS-PRX/releases/tag/v" + lv
	}
	return defaultReleasesURL
}

func buildWebDisabledPlainText(deploy app.DeployInfo, curVer, latest string, hasUpdate bool) string {
	var msg string
	switch deploy.Env {
	case app.DeployEnvMacOSDesktop:
		msg = "Web 管理界面未启用（当前环境：macOS 桌面版，macOS 默认关闭外部浏览器访问；请直接使用 HS-PRX.app 桌面端，或在桌面端「设置 → Web 管理界面」打开开关，亦可执行：hs-prx web on）"
	case app.DeployEnvLinuxDesktop:
		msg = "Web 管理界面未启用（当前环境：Linux 桌面版；请直接使用 HS-PRX 桌面端，或在桌面端「设置 → Web 管理界面」打开开关，亦可执行：hs-prx web on）"
	case app.DeployEnvWindowsDesktop:
		msg = "Web 管理界面未启用（当前环境：Windows 桌面版，默认关闭外部浏览器访问并启用强制本地认证；请直接使用 HS-PRX 桌面端，或先设置凭据再开启外部 Web：hs-prx web enable）"
	case app.DeployEnvWindowsService, app.DeployEnvWindowsHeadless:
		msg = "Web 管理界面未启用（当前环境：Windows 服务/命令行版，默认关闭外部浏览器访问；如需开启请在终端执行：hs-prx web enable）"
	case app.DeployEnvDocker:
		msg = "Web 管理界面未启用（当前环境：Docker / 容器部署；请在宿主机执行：docker exec -it <容器名> hs-prx web enable 或 docker exec -it <容器名> hs-prx web on，并确认已通过 -p 映射端口）"
	case app.DeployEnvLinuxHeadless:
		msg = "Web 管理界面未启用（当前环境：Linux 无头服务器版；请在服务器终端执行：hs-prx web enable 开启远程 Web 管理，或执行：hs-prx web on 开启本机访问）"
	case app.DeployEnvMacOSHeadless:
		msg = "Web 管理界面未启用（当前环境：macOS 命令行服务版，macOS 默认关闭外部浏览器访问；如需开启请在终端执行：hs-prx web on 或 hs-prx web enable）"
	default:
		msg = "Web 管理界面未启用；如需开启请在终端执行：hs-prx web on 或 hs-prx web enable"
	}
	if hasUpdate && latest != "" {
		switch deploy.Env {
		case app.DeployEnvDocker:
			msg += fmt.Sprintf("\n发现新版本 v%s（当前 v%s）：容器部署请拉取最新镜像并重建容器升级。", latest, curVer)
		case app.DeployEnvMacOSDesktop, app.DeployEnvLinuxDesktop, app.DeployEnvWindowsDesktop:
			msg += fmt.Sprintf("\n发现新版本 v%s（当前 v%s）：请在 HS-PRX 桌面端「设置 → HS-PRX 应用程序」一键升级，或执行：hs-prx update app。", latest, curVer)
		default:
			msg += fmt.Sprintf("\n发现新版本 v%s（当前 v%s）：可在终端执行 hs-prx update app 完成升级。", latest, curVer)
		}
	}
	return msg
}

func buildWebDisabledView(snap app.StatusSnapshot, deploy app.DeployInfo) webPromptView {
	curVer := strings.TrimSpace(snap.Version)
	if curVer == "" {
		curVer = app.Version
	}
	latest := strings.TrimPrefix(strings.TrimSpace(snap.UpdateState.AppLatest), "v")
	hasUpdate := snap.UpdateState.AppHasUpdate && latest != ""
	goos := snap.OS
	if goos == "" {
		goos = runtime.GOOS
	}
	goarch := snap.Arch
	if goarch == "" {
		goarch = runtime.GOARCH
	}
	relURL := safeReleaseURL(snap.UpdateState.AppReleaseURL, latest)
	recPkg := recommendedAssetHint(deploy.Env, goos, goarch, latest)

	v := webPromptView{
		PageTitle:       "HS-PRX · Web 管理界面未启用",
		BadgeText:       deploy.Label,
		Heading:         "Web 管理界面未启用",
		EnvLabel:        deploy.Label,
		VersionText:     "v" + curVer,
		PlatformText:    fmt.Sprintf("%s/%s", goos, goarch),
		HasUpdate:       hasUpdate,
		LatestVersion:   latest,
		ReleaseURL:      relURL,
		RecommendedPkg:  recPkg,
		StatusBannerCls: "warn",
	}

	switch deploy.Env {
	case app.DeployEnvMacOSDesktop:
		v.Subtitle = "macOS 桌面版默认关闭外部浏览器 Web 管理入口，以保护本机配置安全。HS-PRX.app 桌面客户端与命令行工具不受影响。"
		v.Actions = []promptActionItem{
			{
				Title: "方式 1：直接使用 HS-PRX 桌面客户端（推荐）",
				Desc:  "点击顶部菜单栏 HS-PRX 图标即可直接查看状态、切换节点与升级；如需同时允许浏览器管理，请进入「设置 → Web 管理界面」打开开关。",
			},
			{
				Title:   "方式 2：通过终端命令临时或长期开启",
				Desc:    "仅允许本机浏览器访问可执行第一条；需要局域网或远程浏览器访问并自动生成账号密码可执行第二条：",
				Command: "hs-prx web on\n# 或开启远程访问（自动分配端口与账号密码）：\nhs-prx web enable",
			},
		}
		if hasUpdate {
			v.UpdateNote = fmt.Sprintf("检测到新版 HS-PRX v%s（当前 v%s）。桌面版建议直接在 HS-PRX.app 内前往「设置 → HS-PRX 应用程序」点击「一键升级」，或在终端执行 hs-prx update app。", latest, curVer)
		}
		v.Footnote = "提示：若你是从旧版桌面端跳转至此页面，请退出并重新打开最新版 HS-PRX.app，桌面端将直接在软件内跳转到更新区域。"

	case app.DeployEnvLinuxDesktop:
		v.Subtitle = "当前 Linux 桌面版实例已关闭外部浏览器 Web 访问，HS-PRX 桌面客户端与命令行工具不受影响。"
		v.Actions = []promptActionItem{
			{
				Title: "方式 1：在 HS-PRX 桌面端中开启",
				Desc:  "点击系统托盘图标打开 HS-PRX 主窗口，进入「设置 → Web 管理界面」打开开关即可在浏览器管理。",
			},
			{
				Title:   "方式 2：通过终端命令开启",
				Desc:    "本机浏览器访问使用 web on；远程浏览器访问（含随机端口与账号密码保护）使用 web enable：",
				Command: "hs-prx web on\n# 或开启远程访问：\nhs-prx web enable",
			},
		}
		if hasUpdate {
			v.UpdateNote = fmt.Sprintf("检测到新版 HS-PRX v%s（当前 v%s）。请在 HS-PRX 桌面端「设置 → HS-PRX 应用程序」点击「一键升级」，或在终端执行 hs-prx update app。", latest, curVer)
		}
		v.Footnote = "提示：Linux 桌面版支持软件内直接升级并保留全部配置。"

	case app.DeployEnvDocker:
		v.Heading = "Web 管理界面未启用（容器部署）"
		v.Subtitle = "检测到当前 HS-PRX 运行于 Docker / 容器环境中，且外部 Web 管理页面当前已关闭（容器环境不含桌面客户端）。"
		v.Actions = []promptActionItem{
			{
				Title:   "步骤 1：在宿主机进入容器开启 Web 管理",
				Desc:    "建议开启带账号密码认证的 0.0.0.0 监听，并指定已映射的容器端口（如 23330）：",
				Command: "docker exec -it <容器名> hs-prx web enable --listen 0.0.0.0 --port 23330\n# 若仅需恢复当前监听端口的 Web 页面：\ndocker exec -it <容器名> hs-prx web on",
			},
			{
				Title:   "步骤 2：查看访问地址与登录凭据",
				Desc:    "开启后运行以下命令查看账号密码，并确认 docker run / compose 已通过 -p 映射对应端口：",
				Command: "docker exec -it <容器名> hs-prx web info",
			},
		}
		if hasUpdate {
			v.UpdateNote = fmt.Sprintf("检测到新版 HS-PRX v%s（当前 v%s）。容器部署建议通过拉取最新镜像并重建容器完成升级（请确保持久化挂载配置目录 ~/.config/hs-prx 与数据目录），不建议在容器内原地替换进程。", latest, curVer)
		}
		v.Footnote = "容器提示：修改监听端口后请同步检查 Docker 端口映射与宿主机防火墙/安全组规则。"

	case app.DeployEnvLinuxHeadless:
		v.Heading = "Web 管理界面未启用（无头服务器）"
		v.Subtitle = "当前实例以 Linux 无头服务器版运行，静态 Web 管理界面处于关闭状态（例如安装时使用了 --no-web 或执行过 hs-prx web off）。"
		v.Actions = []promptActionItem{
			{
				Title:   "方式 1：一键开启远程 Web 管理（推荐服务器使用）",
				Desc:    "自动分配随机空闲端口并生成登录账号密码，同时兼容防火墙与云服务器安全组：",
				Command: "hs-prx web enable",
			},
			{
				Title:   "方式 2：仅在当前监听地址开启 Web 页面",
				Desc:    "适用于通过 SSH 端口转发（如 ssh -L 23330:127.0.0.1:23330）或内网访问：",
				Command: "hs-prx web on\nhs-prx web info",
			},
		}
		if hasUpdate {
			v.UpdateNote = fmt.Sprintf("检测到新版 HS-PRX v%s（当前 v%s）。无头服务器可直接在终端执行 hs-prx update app 完成 SHA-256 校验与平滑重启升级。", latest, curVer)
		}
		v.Footnote = "安全提示：远程开启 Web 管理后请确保服务器防火墙（ufw / firewalld）与云控制台安全组已放行对应 TCP 端口。"

	case app.DeployEnvMacOSHeadless:
		v.Subtitle = "当前为 macOS 命令行 / 无头服务运行模式；macOS 默认关闭外部浏览器 Web 访问，如需在浏览器中管理请通过终端手动开启。"
		v.Actions = []promptActionItem{
			{
				Title:   "通过终端开启 Web 管理界面",
				Desc:    "本机访问执行 web on；远程带密码访问执行 web enable：",
				Command: "hs-prx web on\n# 或开启远程访问：\nhs-prx web enable",
			},
			{
				Title: "或安装原生 macOS 桌面应用",
				Desc:  fmt.Sprintf("如需顶部菜单栏弹窗与原生通知体验，可前往 GitHub Releases 下载 %s。", recPkg),
			},
		}
		if hasUpdate {
			v.UpdateNote = fmt.Sprintf("检测到新版 HS-PRX v%s（当前 v%s）。可在终端执行 hs-prx update app 完成原地升级。", latest, curVer)
		}
		v.Footnote = "提示：所有节点、端口与分流配置均保存在 ~/.config/hs-prx/config.json，开启或升级均不会丢失配置。"

	default:
		v.Subtitle = "当前实例已关闭外部浏览器 Web 管理界面，仅保留本地 API 与命令行控制。"
		v.Actions = []promptActionItem{
			{
				Title:   "通过命令行开启 Web 管理界面",
				Desc:    "在本机终端执行以下命令即可开启：",
				Command: "hs-prx web on\n# 或开启远程访问并自动设置账号密码：\nhs-prx web enable",
			},
		}
		if hasUpdate {
			v.UpdateNote = fmt.Sprintf("检测到新版 HS-PRX v%s（当前 v%s），可执行 hs-prx update app 或前往 GitHub Releases 获取对应安装包。", latest, curVer)
		}
		v.Footnote = "查看当前 Web 监听状态与凭据可执行：hs-prx web info。"
	}

	return v
}

func buildUpdateGuideView(snap app.StatusSnapshot, deploy app.DeployInfo) webPromptView {
	curVer := strings.TrimSpace(snap.Version)
	if curVer == "" {
		curVer = app.Version
	}
	latest := strings.TrimPrefix(strings.TrimSpace(snap.UpdateState.AppLatest), "v")
	hasUpdate := snap.UpdateState.AppHasUpdate && latest != ""
	goos := snap.OS
	if goos == "" {
		goos = runtime.GOOS
	}
	goarch := snap.Arch
	if goarch == "" {
		goarch = runtime.GOARCH
	}
	relURL := safeReleaseURL(snap.UpdateState.AppReleaseURL, latest)
	targetVer := latest
	if targetVer == "" {
		targetVer = curVer
	}
	recPkg := recommendedAssetHint(deploy.Env, goos, goarch, targetVer)

	heading := "HS-PRX 版本升级指引"
	if hasUpdate {
		heading = fmt.Sprintf("发现新版 HS-PRX v%s", latest)
	}

	v := webPromptView{
		PageTitle:       "HS-PRX · 版本升级指引",
		BadgeText:       deploy.Label,
		Heading:         heading,
		EnvLabel:        deploy.Label,
		VersionText:     "v" + curVer,
		PlatformText:    fmt.Sprintf("%s/%s", goos, goarch),
		HasUpdate:       hasUpdate,
		LatestVersion:   latest,
		ReleaseURL:      relURL,
		RecommendedPkg:  recPkg,
		ShowBackToApp:   true,
		BackToAppHref:   "/?tab=system&focus=app-update",
		BackToAppLabel:  "返回管理界面 → 设置",
		StatusBannerCls: "info",
	}

	switch deploy.Env {
	case app.DeployEnvDocker:
		v.Subtitle = fmt.Sprintf("当前运行在 Docker / 容器部署环境（%s/%s · v%s）。为确保持久化与容器稳定性，请通过更新镜像并重建容器完成升级，不要在容器内直接原地覆盖主进程。", goos, goarch, curVer)
		v.Actions = []promptActionItem{
			{
				Title:   "方式 1：Docker Compose 一键拉取并重建（推荐）",
				Desc:    "在包含 docker-compose.yml 的目录执行，配置卷挂载保留的情况下不会丢失任何节点与端口：",
				Command: "docker compose pull && docker compose up -d",
			},
			{
				Title:   "方式 2：自定义 Dockerfile / 单容器重建",
				Desc:    "拉取最新基础镜像或基于最新 Release 二进制重新构建镜像，替换旧容器后验证版本：",
				Command: fmt.Sprintf("# 拉取并重建后校验版本号：\ndocker exec -it <容器名> hs-prx version\n# 对应架构静态发布包：%s", recPkg),
			},
			{
				Title: "升级前持久化检查",
				Desc:  "请确认已将配置目录（HS_PRX_CONFIG_DIR，默认 /root/.config/hs-prx）与数据目录（HS_PRX_DATA_DIR）挂载到宿主机卷，避免重建容器后配置重置。",
			},
		}
		v.Footnote = "如你在宿主机使用反向代理或自建镜像，可点击下方按钮前往 GitHub Releases 获取 SHA256SUMS.txt 与最新静态二进制。"

	case app.DeployEnvLinuxHeadless:
		v.Subtitle = fmt.Sprintf("当前运行在 Linux 无头服务器版（%s/%s · v%s）。支持命令行原地升级、一键脚本升级或返回 Web 界面一键升级，全部配置自动保留。", goos, goarch, curVer)
		v.Actions = []promptActionItem{
			{
				Title:   "方式 1：服务器终端一条命令原地升级（推荐）",
				Desc:    "自动通过可用代理或直连下载对应架构包，完成 SHA-256 校验后原子替换并由 systemd 自动重启：",
				Command: "hs-prx update app",
			},
			{
				Title:   "方式 2：官方一键安装 / 升级脚本",
				Desc:    "适用于同时刷新 systemd 服务配置或从早期版本升级：",
				Command: "curl -fsSL https://raw.githubusercontent.com/6667084/HS-PRX/main/scripts/install.sh | sh",
			},
			{
				Title: "方式 3：返回 Web 管理界面直接一键升级",
				Desc:  fmt.Sprintf("点击下方「返回管理界面 → 设置」按钮，在「HS-PRX 应用程序」卡片点击一键升级即可。如需手动安装包，对应架构为：%s。", recPkg),
			},
		}
		v.Footnote = "提示：systemd 托管服务在升级完成后会自动拉起新版本，通常 2–3 秒内自动恢复服务与 Web 访问。"

	case app.DeployEnvMacOSHeadless:
		v.Subtitle = fmt.Sprintf("当前运行在 macOS 命令行服务版（%s/%s · v%s）。可通过终端命令一键原地升级，或切换安装原生 macOS 桌面应用。", goos, goarch, curVer)
		v.Actions = []promptActionItem{
			{
				Title:   "方式 1：终端原地升级（推荐）",
				Desc:    "自动下载校验对应芯片架构版本并重启服务，配置全保留：",
				Command: "hs-prx update app",
			},
			{
				Title:   "方式 2：官方一键升级脚本",
				Desc:    "也可使用官方脚本原地更新：",
				Command: "curl -fsSL https://raw.githubusercontent.com/6667084/HS-PRX/main/scripts/install.sh | sh",
			},
		}
		v.Footnote = "提示：如果你希望使用菜单栏状态弹窗与软件内直接跳转升级，可前往 GitHub Releases 下载原生 .dmg 桌面版。"

	case app.DeployEnvMacOSDesktop, app.DeployEnvLinuxDesktop:
		v.Subtitle = fmt.Sprintf("当前安装的是 %s（%s/%s · v%s）。桌面软件版推荐直接在软件内「设置 → HS-PRX 应用程序」一键升级并自动重启。", deploy.Label, goos, goarch, curVer)
		v.BackToAppLabel = "直接前往软件内更新"
		v.Actions = []promptActionItem{
			{
				Title: "方式 1：在 HS-PRX 桌面软件内一键升级（推荐）",
				Desc:  "点击下方「直接前往软件内更新」，在「HS-PRX 应用程序」卡片点击一键升级即可经 SHA-256 校验后自动重启。",
			},
			{
				Title:   "方式 2：终端或手动安装包升级",
				Desc:    fmt.Sprintf("也可在终端执行以下命令，或下载原生安装包（%s）覆盖安装：", recPkg),
				Command: "hs-prx update app",
			},
		}
		v.Footnote = "所有配置均独立存储在 ~/.config/hs-prx/config.json，覆盖安装或原地升级均不会丢失配置。"

	default:
		v.Subtitle = fmt.Sprintf("当前环境：%s（%s/%s · v%s）。可前往 GitHub Releases 获取最新版本并按部署方式更新。", deploy.Label, goos, goarch, curVer)
		v.Actions = []promptActionItem{
			{
				Title:   "命令行检查并升级",
				Desc:    "若当前部署支持原地二进制替换，可执行：",
				Command: "hs-prx update app",
			},
		}
		v.Footnote = "查看发布详情与校验文件请访问官方 GitHub Releases。"
	}

	return v
}

var webPromptTmpl = template.Must(template.New("web_prompt").Parse(`<!DOCTYPE html>
<html lang="zh-CN">
<head>
  <meta charset="UTF-8" />
  <meta name="viewport" content="width=device-width, initial-scale=1.0" />
  <meta name="color-scheme" content="light dark" />
  <title>{{.PageTitle}}</title>
  <style>
    :root {
      --bg: #f5f5f7;
      --card: #ffffff;
      --card-sub: #fafafa;
      --border: rgba(15, 23, 42, 0.10);
      --text: #111827;
      --muted: #6b7280;
      --accent: #16a34a;
      --accent-soft: rgba(22, 163, 74, 0.12);
      --warn: #d97706;
      --warn-soft: rgba(217, 119, 6, 0.12);
      --code-bg: #111827;
      --code-fg: #f3f4f6;
      --btn-bg: #111827;
      --btn-fg: #ffffff;
      --btn-ghost-bg: rgba(15, 23, 42, 0.05);
    }
    @media (prefers-color-scheme: dark) {
      :root {
        --bg: #161618;
        --card: #1f1f23;
        --card-sub: #26262b;
        --border: rgba(255, 255, 255, 0.10);
        --text: #f4f4f5;
        --muted: #a1a1aa;
        --accent: #22c55e;
        --accent-soft: rgba(34, 197, 94, 0.16);
        --warn: #f59e0b;
        --warn-soft: rgba(245, 158, 11, 0.16);
        --code-bg: #111114;
        --code-fg: #e4e4e7;
        --btn-bg: #f4f4f5;
        --btn-fg: #111114;
        --btn-ghost-bg: rgba(255, 255, 255, 0.08);
      }
    }
    * { box-sizing: border-box; }
    body {
      margin: 0;
      min-height: 100vh;
      font-family: -apple-system, BlinkMacSystemFont, "SF Pro Text", "PingFang SC", "Helvetica Neue", sans-serif;
      background: var(--bg);
      color: var(--text);
      display: flex;
      align-items: center;
      justify-content: center;
      padding: 28px 16px;
      line-height: 1.6;
    }
    .wrap {
      width: 100%;
      max-width: 680px;
      background: var(--card);
      border: 1px solid var(--border);
      border-radius: 18px;
      padding: 28px 28px 24px;
      box-shadow: 0 18px 50px rgba(0, 0, 0, 0.08);
    }
    .head {
      display: flex;
      align-items: center;
      justify-content: space-between;
      gap: 12px;
      flex-wrap: wrap;
      margin-bottom: 14px;
    }
    .brand {
      display: inline-flex;
      align-items: center;
      gap: 10px;
      font-weight: 650;
      font-size: 16px;
      letter-spacing: -0.01em;
    }
    .meta-pills {
      display: flex;
      align-items: center;
      gap: 6px;
      flex-wrap: wrap;
    }
    .pill {
      display: inline-flex;
      align-items: center;
      padding: 3px 10px;
      border-radius: 999px;
      font-size: 12px;
      font-weight: 550;
      border: 1px solid var(--border);
      background: var(--card-sub);
      color: var(--muted);
    }
    .pill.env {
      color: var(--accent);
      background: var(--accent-soft);
      border-color: transparent;
    }
    .pill.warn {
      color: var(--warn);
      background: var(--warn-soft);
      border-color: transparent;
    }
    h1 {
      margin: 0 0 8px;
      font-size: 22px;
      font-weight: 700;
      letter-spacing: -0.02em;
    }
    .sub {
      margin: 0 0 18px;
      font-size: 14px;
      color: var(--muted);
    }
    .update-box {
      margin: 0 0 18px;
      padding: 13px 15px;
      border-radius: 12px;
      background: var(--warn-soft);
      border: 1px solid rgba(217, 119, 6, 0.25);
      font-size: 13.5px;
    }
    .update-box strong { color: var(--warn); }
    .cards {
      display: flex;
      flex-direction: column;
      gap: 12px;
    }
    .card {
      background: var(--card-sub);
      border: 1px solid var(--border);
      border-radius: 13px;
      padding: 14px 16px;
    }
    .card-title {
      font-size: 14px;
      font-weight: 650;
      margin: 0 0 4px;
    }
    .card-desc {
      font-size: 13px;
      color: var(--muted);
      margin: 0;
    }
    .code-wrap {
      position: relative;
      margin-top: 10px;
    }
    pre {
      margin: 0;
      padding: 11px 68px 11px 13px;
      border-radius: 10px;
      background: var(--code-bg);
      color: var(--code-fg);
      font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
      font-size: 12.5px;
      overflow-x: auto;
      line-height: 1.55;
      white-space: pre-wrap;
      word-break: break-all;
    }
    .copy-btn {
      position: absolute;
      top: 8px;
      right: 8px;
      border: 1px solid rgba(255,255,255,0.18);
      background: rgba(255,255,255,0.10);
      color: #f4f4f5;
      border-radius: 7px;
      padding: 4px 9px;
      font-size: 11.5px;
      cursor: pointer;
    }
    .copy-btn:hover { background: rgba(255,255,255,0.18); }
    .footer-actions {
      display: flex;
      align-items: center;
      gap: 10px;
      flex-wrap: wrap;
      margin-top: 20px;
    }
    .btn {
      display: inline-flex;
      align-items: center;
      justify-content: center;
      text-decoration: none;
      padding: 8px 15px;
      border-radius: 10px;
      font-size: 13.5px;
      font-weight: 600;
      border: 1px solid var(--border);
      background: var(--btn-ghost-bg);
      color: var(--text);
      cursor: pointer;
    }
    .btn.primary {
      background: var(--btn-bg);
      color: var(--btn-fg);
      border-color: transparent;
    }
    .footnote {
      margin: 16px 0 0;
      font-size: 12.5px;
      color: var(--muted);
    }
  </style>
</head>
<body>
  <main class="wrap">
    <div class="head">
      <div class="brand">
        <svg viewBox="0 0 24 24" width="22" height="22" fill="none" aria-hidden="true">
          <rect width="24" height="24" rx="6" fill="currentColor"/>
          <path d="M7 8.5h4.2l1.8 3.5-1.8 3.5H7l1.8-3.5L7 8.5Z" fill="#ffffff" opacity="0.95"/>
          <circle cx="16.4" cy="12" r="2.2" fill="#22c55e"/>
        </svg>
        <span>HS-PRX</span>
      </div>
      <div class="meta-pills">
        <span class="pill env">{{.BadgeText}}</span>
        <span class="pill">{{.VersionText}}</span>
        <span class="pill">{{.PlatformText}}</span>
        {{if .HasUpdate}}<span class="pill warn">新版 v{{.LatestVersion}}</span>{{end}}
      </div>
    </div>

    <h1>{{.Heading}}</h1>
    <p class="sub">{{.Subtitle}}</p>

    {{if .UpdateNote}}
    <div class="update-box">
      <strong>版本更新提示：</strong>{{.UpdateNote}}
    </div>
    {{end}}

    <div class="cards">
      {{range .Actions}}
      <section class="card">
        <h2 class="card-title">{{.Title}}</h2>
        <p class="card-desc">{{.Desc}}</p>
        {{if .Command}}
        <div class="code-wrap">
          <pre><code>{{.Command}}</code></pre>
          <button type="button" class="copy-btn" data-copy-cmd>复制</button>
        </div>
        {{end}}
      </section>
      {{end}}
    </div>

    <div class="footer-actions">
      {{if .ShowBackToApp}}
      <a class="btn primary" href="{{.BackToAppHref}}">{{.BackToAppLabel}}</a>
      {{end}}
      <a class="btn{{if not .ShowBackToApp}} primary{{end}}" href="{{.ReleaseURL}}" target="_blank" rel="noopener noreferrer">查看 GitHub 发布说明</a>
    </div>

    {{if .Footnote}}
    <p class="footnote">{{.Footnote}}</p>
    {{end}}
  </main>
  <script>
    document.querySelectorAll('[data-copy-cmd]').forEach(function(btn) {
      btn.addEventListener('click', function() {
        var pre = btn.parentElement && btn.parentElement.querySelector('code');
        var txt = pre ? pre.textContent : '';
        if (!txt) return;
        if (navigator.clipboard && navigator.clipboard.writeText) {
          navigator.clipboard.writeText(txt).then(function() {
            btn.textContent = '已复制';
            setTimeout(function() { btn.textContent = '复制'; }, 1600);
          }).catch(function() {});
        }
      });
    });
  </script>
</body>
</html>
`))

func renderPromptHTML(v webPromptView) ([]byte, error) {
	var buf bytes.Buffer
	if err := webPromptTmpl.Execute(&buf, v); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (s *Server) writeWebUIDisabledResponse(w http.ResponseWriter, r *http.Request) {
	snap := s.engine.Status()
	deploy := app.DetectDeployInfo()
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")

	if acceptsHTML(r) {
		view := buildWebDisabledView(snap, deploy)
		if htmlBytes, err := renderPromptHTML(view); err == nil {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write(htmlBytes)
			return
		}
	}

	latest := strings.TrimPrefix(strings.TrimSpace(snap.UpdateState.AppLatest), "v")
	plain := buildWebDisabledPlainText(deploy, snap.Version, latest, snap.UpdateState.AppHasUpdate && latest != "")
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusNotFound)
	_, _ = w.Write([]byte(plain + "\n"))
}

func (s *Server) handleUpdateGuide(w http.ResponseWriter, r *http.Request) {
	apiCfg := s.engine.Config().API
	if s.authenticationRequired(apiCfg) && !s.isRequestAuthenticated(r, apiCfg) {
		http.Redirect(w, r, "/?tab=system&focus=app-update", http.StatusFound)
		return
	}
	snap := s.engine.Status()
	deploy := app.DetectDeployInfo()
	view := buildUpdateGuideView(snap, deploy)

	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	htmlBytes, err := renderPromptHTML(view)
	if err != nil {
		http.Error(w, "render update guide failed", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(htmlBytes)
}
