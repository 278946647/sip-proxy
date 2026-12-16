GO ?= go
GOOS ?= linux
GOARCH ?= amd64
CGO_ENABLED ?= 0
LDFLAGS ?= -s -w
GOFLAGS ?=

# 版本号唯一来源：本目录 VERSION 文件。package/Makefile 的 PKG_VERSION、
# 镜像/OTA 包名、以及二进制里 config.Version 全部由它派生，避免多处手改不同步。
VERSION_FILE ?= VERSION
GFC_VERSION := $(shell cat $(VERSION_FILE) 2>/dev/null | tr -d '\r\n')
GFC_LDFLAGS := $(LDFLAGS)
ifneq ($(strip $(GFC_VERSION)),)
GFC_LDFLAGS += -X github.com/278946647/sip-proxy/gfc-client/internal/config.Version=$(GFC_VERSION)
endif

.PHONY: build-openwrt pack-immortalwrt
build-openwrt:
	mkdir -p bin
	CGO_ENABLED=$(CGO_ENABLED) GOOS=$(GOOS) GOARCH=$(GOARCH) GOFLAGS="$(GOFLAGS)" \
		$(GO) build -trimpath -ldflags "$(GFC_LDFLAGS)" -o bin/gfc-api ./cmd/gfc-api
	CGO_ENABLED=$(CGO_ENABLED) GOOS=$(GOOS) GOARCH=$(GOARCH) GOFLAGS="$(GOFLAGS)" \
		$(GO) build -trimpath -ldflags "$(GFC_LDFLAGS)" -o bin/gfc-agent ./cmd/gfc-agent
	CGO_ENABLED=$(CGO_ENABLED) GOOS=$(GOOS) GOARCH=$(GOARCH) GOFLAGS="$(GOFLAGS)" \
		$(GO) build -trimpath -ldflags "$(GFC_LDFLAGS)" -o bin/gfc-bootstrap ./cmd/gfc-bootstrap

pack-immortalwrt:
	GOARCH=$(GOARCH) GOARM=$(GOARM) CGO_ENABLED=$(CGO_ENABLED) bash deploy/immortalwrt/pack-runtime.sh
