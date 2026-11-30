VERSION ?= 0.1.0
LDFLAGS := -s -w -X github.com/6667084/HS-PRX/internal/app.Version=$(VERSION)

.PHONY: all build build-desktop build-headless app-macos test vet clean

all: build

build:
	go build -ldflags "$(LDFLAGS)" -o dist/hs-prx ./cmd/hs-prx

build-desktop:
	CGO_ENABLED=1 go build -tags desktop -ldflags "$(LDFLAGS) -X github.com/6667084/HS-PRX/internal/app.BuildMode=desktop" -o dist/hs-prx-desktop ./cmd/hs-prx

build-headless:
	CGO_ENABLED=0 go build -ldflags "$(LDFLAGS) -X github.com/6667084/HS-PRX/internal/app.BuildMode=headless" -o dist/hs-prx ./cmd/hs-prx

app-macos:
	VERSION=$(VERSION) ./scripts/build-macos-app.sh

test:
	go test -race -v ./...

vet:
	go vet ./...

clean:
	rm -rf dist
