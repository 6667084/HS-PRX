VERSION ?= 1.16.1
MACOSX_DEPLOYMENT_TARGET ?= 12.0
LDFLAGS := -s -w -X github.com/6667084/HS-PRX/internal/app.Version=$(VERSION)

.PHONY: all build build-desktop build-headless build-linux-desktop build-linux-headless build-windows-amd64 build-windows-arm64 app-macos package-macos package-macos-arm64 package-linux-headless package-linux package-windows image image-save image-push test vet clean

all: build

build:
	go build -ldflags "$(LDFLAGS)" -o dist/hs-prx ./cmd/hs-prx

build-desktop:
	MACOSX_DEPLOYMENT_TARGET=$(MACOSX_DEPLOYMENT_TARGET) CGO_ENABLED=1 go build -tags desktop -ldflags "$(LDFLAGS) -X github.com/6667084/HS-PRX/internal/app.BuildMode=desktop" -o dist/hs-prx-desktop ./cmd/hs-prx

build-headless:
	CGO_ENABLED=0 go build -ldflags "$(LDFLAGS) -X github.com/6667084/HS-PRX/internal/app.BuildMode=headless" -o dist/hs-prx ./cmd/hs-prx

build-linux-desktop:
	VERSION=$(VERSION) MODE=desktop ./scripts/build-linux.sh

build-linux-headless:
	VERSION=$(VERSION) MODE=headless ./scripts/build-linux.sh

app-macos:
	VERSION=$(VERSION) ./scripts/build-macos-app.sh

package-macos:
	VERSION=$(VERSION) ./scripts/package-macos.sh

package-macos-arm64:
	VERSION=$(VERSION) ARCH_ONLY=arm64 ./scripts/package-macos.sh

package-linux-headless:
	VERSION=$(VERSION) MODE=headless PACKAGE=1 GOARCH=amd64 ./scripts/build-linux.sh
	VERSION=$(VERSION) MODE=headless PACKAGE=1 GOARCH=arm64 ./scripts/build-linux.sh

package-linux:
	VERSION=$(VERSION) MODE=both PACKAGE=1 ./scripts/build-linux.sh

build-windows-amd64:
	VERSION=$(VERSION) MODE=both GOARCH=amd64 ./scripts/build-windows.sh

build-windows-arm64:
	VERSION=$(VERSION) MODE=both GOARCH=arm64 ./scripts/build-windows.sh

package-windows:
	VERSION=$(VERSION) MODE=both PACKAGE=1 GOARCH=amd64 ./scripts/build-windows.sh
	VERSION=$(VERSION) MODE=both PACKAGE=1 GOARCH=arm64 ./scripts/build-windows.sh

# 容器镜像（scratch）：本机架构加载到本地 / 导出 amd64+arm64 离线镜像包 / 推送多架构到 GHCR
image:
	VERSION=$(VERSION) ./scripts/build-image.sh

image-save:
	VERSION=$(VERSION) SAVE=1 ./scripts/build-image.sh

image-push:
	VERSION=$(VERSION) PUSH=1 ./scripts/build-image.sh

test:
	go test -race -v ./...

vet:
	go vet ./...
	go vet -tags desktop ./...

clean:
	rm -rf dist
