//go:build (mips || mipsle || mips64 || mips64le) && cgo

package store

import (
	"database/sql"

	// mattn/go-sqlite3 通过 CGO 链接系统 SQLite，是唯一支持 MIPS 系列的 SQLite
	// 驱动。交叉编译 MIPS 时必须设置 CGO_ENABLED=1 并提供对应架构的 C 工具链
	// （OpenWrt SDK / mips-openwrt-linux-musl-gcc）。SQL 与 modernc 版本完全一致，
	// 仅驱动名与 DSN 参数不同。
	_ "github.com/mattn/go-sqlite3"
)

// openSQLite 在 MIPS 平台上使用 mattn/go-sqlite3。
// busy_timeout 与 modernc 版保持一致，避免并发写直接 SQLITE_BUSY。
func openSQLite(path string) (*sql.DB, error) {
	return sql.Open("sqlite3", path+"?_foreign_keys=1&_busy_timeout=5000")
}
