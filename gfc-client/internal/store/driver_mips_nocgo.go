//go:build (mips || mipsle || mips64 || mips64le) && !cgo

package store

import (
	"database/sql"
	"fmt"
	"runtime"
)

// MIPS 平台没有纯 Go 的 SQLite 实现（modernc.org/libc 未支持 mips），
// 必须用 CGO + mattn/go-sqlite3。这里在未启用 CGO 时给出明确错误，
// 避免 mattn 的 !cgo 空实现让程序启动后才报模糊的“unknown driver”。
func openSQLite(string) (*sql.DB, error) {
	return nil, fmt.Errorf("mips 平台需要 CGO 编译: 请用 CGO_ENABLED=1 及 mips 交叉工具链构建 (GOARCH=%s)", runtime.GOARCH)
}
