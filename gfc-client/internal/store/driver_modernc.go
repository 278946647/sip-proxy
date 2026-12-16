//go:build !mips && !mipsle && !mips64 && !mips64le

package store

import (
	"database/sql"

	// 纯 Go 的 SQLite 实现，支持 amd64/386/arm/arm64/riscv64/ppc64le/s390x/loong64，
	// 不支持 MIPS 系列（modernc.org/libc 未转译 mips）。MIPS 目标见 driver_mattn.go。
	_ "modernc.org/sqlite"
)

// openSQLite 在非 MIPS 平台上使用 modernc.org/sqlite（CGO_ENABLED=0 可交叉编译）。
// busy_timeout 让并发写（agent 心跳 / API 采样）在锁冲突时等待而不是直接 SQLITE_BUSY。
func openSQLite(path string) (*sql.DB, error) {
	return sql.Open("sqlite", path+"?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)")
}
