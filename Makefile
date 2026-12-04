VERSION ?= 1.11.0
MACOSX_DEPLOYMENT_TARGET ?= 12.0
LDFLAGS := -s -w -X github.com/6667084/HS-PRX/internal/app.Version=$(VERSION)

.PHONY: all build build-desktop build-headless build-linux-desktop build-linux-headless app-macos package-macos package-macos-arm64 package-linux-headless package-linux test vet clean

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

test:
	go test -race -v ./...

vet:
	go vet ./...
	go vet -tags desktop ./...

clean:
	rm -rf dist
