include $(TOPDIR)/rules.mk

PKG_NAME:=gfc-client
# 版本号唯一来源：gfc-client/VERSION（$(CURDIR) = .../gfc-client/deploy/immortalwrt/package）。
# 与 Go 二进制注入的 config.Version、镜像/OTA 包名保持同一来源，避免多处手改不同步。
PKG_VERSION:=$(shell cat $(CURDIR)/../../../VERSION 2>/dev/null | tr -d '\r\n')
PKG_RELEASE:=2

ifeq ($(strip $(PKG_VERSION)),)
$(error gfc-client: PKG_VERSION 为空，缺少 $(CURDIR)/../../../VERSION)
endif
PKG_BUILD_DIR:=$(BUILD_DIR)/$(PKG_NAME)
PKG_BUILD_DEPENDS:=golang/host
GFC_CLIENT_SRC ?= $(abspath $(CURDIR)/../../..)

# OpenWrt ARCH → Go GOARCH (GO_ARCH from golang/host when available)
GFC_GOARCH=$(if $(GO_ARCH),$(GO_ARCH),$(if $(filter $(ARCH),x86_64),amd64,$(if $(filter $(ARCH),aarch64),arm64,$(ARCH))))
GFC_GOFLAGS?=-buildvcs=false

include $(INCLUDE_DIR)/package.mk

define Package/gfc-client
  SECTION:=net
  CATEGORY:=Network
  TITLE:=GFC client box management agent
  # No runtime DEPENDS — invalid/missing deps remove gfc-client from Kconfig entirely.
  # All runtime packages are selected via config/gfc-packages.config (+ ensure-gfc-package-index.sh).
  DEPENDS:=
endef

define Package/gfc-client/description
GFC client agent and LuCI-backed API for ImmortalWrt/OpenWrt boxes.
endef

define Build/Prepare
	mkdir -p $(PKG_BUILD_DIR)
	$(CP) $(GFC_CLIENT_SRC)/* $(PKG_BUILD_DIR)/
endef

define Build/Compile
	$(MAKE) -C $(PKG_BUILD_DIR) build-openwrt \
		GOOS=linux GOARCH=$(GFC_GOARCH) CGO_ENABLED=0 GOFLAGS="$(GFC_GOFLAGS)"
endef

define Package/gfc-client/install
	# Canonical home: /gfc-client (ADR-0001 D6). System paths keep only symlinks.
	$(INSTALL_DIR) $(1)/gfc-client/bin $(1)/gfc-client/app $(1)/gfc-client/data
	$(INSTALL_BIN) $(PKG_BUILD_DIR)/bin/gfc-api $(1)/gfc-client/bin/gfc-api
	$(INSTALL_BIN) $(PKG_BUILD_DIR)/bin/gfc-agent $(1)/gfc-client/bin/gfc-agent
	$(INSTALL_BIN) $(PKG_BUILD_DIR)/bin/gfc-bootstrap $(1)/gfc-client/bin/gfc-bootstrap
	$(INSTALL_DIR) $(1)/usr/bin
	$(LN) /gfc-client/bin/gfc-api $(1)/usr/bin/gfc-api
	$(LN) /gfc-client/bin/gfc-agent $(1)/usr/bin/gfc-agent
	$(LN) /gfc-client/bin/gfc-bootstrap $(1)/usr/bin/gfc-bootstrap

	$(CP) $(PKG_BUILD_DIR)/deploy $(1)/gfc-client/app/
	# 版本文件：升级后 /gfc-client/app/VERSION 可与 ipk 版本对齐，运维/OTA 校验都依赖它。
	$(INSTALL_DATA) $(PKG_BUILD_DIR)/VERSION $(1)/gfc-client/app/VERSION
	if [ -d "$(PKG_BUILD_DIR)/share" ]; then $(CP) $(PKG_BUILD_DIR)/share $(1)/gfc-client/app/; fi
	# Built SPA (80 客户看板/刷码 + 8080 管理台). $GFC_ROOT/web is the WebRoot the
	# API serves, so without this the console answers "please use LuCI".
	if [ -d "$(PKG_BUILD_DIR)/web/dist" ]; then \
		$(INSTALL_DIR) $(1)/gfc-client/app/web; \
		$(CP) $(PKG_BUILD_DIR)/web/dist/. $(1)/gfc-client/app/web/; \
	fi
	# Git may store *.sh as 0644; hotplug/init invoke them directly — force +x.
	chmod -R a+X $(1)/gfc-client/app/deploy
	find $(1)/gfc-client/app/deploy -type f \( -name '*.sh' -o -path '*/cgi-bin/*' \) -exec chmod 0755 {} +

	$(INSTALL_CONF) ./files/etc/gfc-client/gfc.env $(1)/gfc-client/data/gfc.env

	# Backward-compat symlinks (kept 2 major versions; D16). /usr/lib/gfc-client and
	# /etc/gfc-client resolve to the canonical tree so legacy hard-coded paths keep working.
	$(INSTALL_DIR) $(1)/usr/lib $(1)/etc
	$(LN) /gfc-client/app $(1)/usr/lib/gfc-client
	$(LN) /gfc-client/data $(1)/etc/gfc-client
	# run/log default to tmpfs (persistence switch for log added in Phase 3).
	$(LN) /tmp/gfc $(1)/gfc-client/run
	$(LN) /tmp/gfc-log $(1)/gfc-client/log

	# Do NOT install /etc/opkg/distfeeds.conf here — base-files owns that path
	# (opkg clash). OEM feeds come from image/files overlay (prepare_rootfs).

	# TCP BBR sysctl (kmod-tcp-bbr + kmod-sched selected via gfc-packages.config).
	$(INSTALL_DIR) $(1)/etc/sysctl.d
	$(INSTALL_DATA) ./files/etc/sysctl.d/12-gfc-bbr.conf $(1)/etc/sysctl.d/12-gfc-bbr.conf

	$(INSTALL_DIR) $(1)/etc/init.d
	$(INSTALL_BIN) ./files/etc/init.d/gfc-api $(1)/etc/init.d/gfc-api
	$(INSTALL_BIN) ./files/etc/init.d/gfc-agent $(1)/etc/init.d/gfc-agent
	$(INSTALL_BIN) ./files/etc/init.d/gfc-unbound $(1)/etc/init.d/gfc-unbound
	$(INSTALL_BIN) ./files/etc/init.d/gfc-sing-box $(1)/etc/init.d/gfc-sing-box
	$(INSTALL_BIN) ./files/etc/init.d/gfc-routing $(1)/etc/init.d/gfc-routing
	$(INSTALL_BIN) ./files/etc/init.d/gfc-lan-dhcp $(1)/etc/init.d/gfc-lan-dhcp
	$(INSTALL_BIN) ./files/etc/init.d/gfc-netports $(1)/etc/init.d/gfc-netports

	$(INSTALL_DIR) $(1)/etc/uci-defaults
	$(INSTALL_BIN) ./files/etc/uci-defaults/93-gfc-vga-console $(1)/etc/uci-defaults/93-gfc-vga-console
	$(INSTALL_BIN) ./files/etc/uci-defaults/95-gfc-rootpt-resize $(1)/etc/uci-defaults/95-gfc-rootpt-resize
	$(INSTALL_BIN) ./files/etc/uci-defaults/96-gfc-rootfs-resize $(1)/etc/uci-defaults/96-gfc-rootfs-resize
	$(INSTALL_BIN) ./files/etc/uci-defaults/97-gfc-oem-root-password $(1)/etc/uci-defaults/97-gfc-oem-root-password
	$(INSTALL_BIN) ./files/etc/uci-defaults/98-gfc-network-ports $(1)/etc/uci-defaults/98-gfc-network-ports
	$(INSTALL_BIN) ./files/etc/uci-defaults/99-gfc-firstboot $(1)/etc/uci-defaults/99-gfc-firstboot

	$(INSTALL_DIR) $(1)/etc/hotplug.d/net
	$(INSTALL_BIN) ./files/etc/hotplug.d/net/99-gfc-tun $(1)/etc/hotplug.d/net/99-gfc-tun
	$(INSTALL_DIR) $(1)/etc/hotplug.d/iface
	$(INSTALL_BIN) ./files/etc/hotplug.d/iface/99-gfc-dnsmasq $(1)/etc/hotplug.d/iface/99-gfc-dnsmasq

	# Port-80 activation assets (uhttpd). Do NOT install /www/index.html here —
	# luci-base owns that path (opkg clash). 99-gfc-firstboot / 99-gfc-portal
	# overwrite it at runtime from $DEPLOY/www/index.html.
	$(INSTALL_DIR) $(1)/www/cgi-bin $(1)/www/gfc
	$(INSTALL_BIN) $(PKG_BUILD_DIR)/deploy/immortalwrt/www/cgi-bin/gfc-activation $(1)/www/cgi-bin/gfc-activation
	$(CP) $(PKG_BUILD_DIR)/deploy/immortalwrt/www/gfc/* $(1)/www/gfc/
endef

define Package/gfc-client/postinst
#!/bin/sh
[ -n "$$IPKG_INSTROOT" ] && exit 0
# Migrate legacy /etc/gfc-client + /usr/lib/gfc-client into the canonical /gfc-client
# tree and install the backward-compat symlinks (idempotent; no-op once done).
for _p in /gfc-client/app/deploy/immortalwrt/lib-gfc-paths.sh \
	/usr/lib/gfc-client/deploy/immortalwrt/lib-gfc-paths.sh; do
	[ -f "$$_p" ] && { . "$$_p"; break; }
done
export GFC_PLATFORM=immortalwrt
command -v gfc_migrate_layout >/dev/null 2>&1 && gfc_migrate_layout 2>/dev/null || true
command -v gfc_migrate_volatile_lib >/dev/null 2>&1 && gfc_migrate_volatile_lib 2>/dev/null || true
mkdir -p /gfc-client/data/lib/state /gfc-client/data/lib/rules \
	/gfc-client/data/lib/dns-lists /tmp/gfc-log
/etc/init.d/unbound stop 2>/dev/null || true
/etc/init.d/unbound disable 2>/dev/null || true
/etc/init.d/gfc-api enable
/etc/init.d/gfc-agent enable
/etc/init.d/gfc-unbound enable
/etc/init.d/gfc-sing-box enable
/etc/init.d/gfc-routing enable
/etc/init.d/gfc-lan-dhcp enable
/etc/init.d/gfc-netports enable
if [ -f /gfc-client/data/lib/state/config_bundle.json ]; then
	GFC_PLATFORM=immortalwrt GFC_LIB=/gfc-client/data/lib gfc-bootstrap --reapply >/tmp/gfc-bootstrap.log 2>&1 || echo "gfc-bootstrap reapply failed; keeping existing config" >>/tmp/gfc-bootstrap.log
else
	GFC_PLATFORM=immortalwrt GFC_LIB=/gfc-client/data/lib gfc-bootstrap >/tmp/gfc-bootstrap.log 2>&1 || true
fi
exit 0
endef

$(eval $(call BuildPackage,gfc-client))
