package main

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/278946647/sip-proxy/gfc-client/internal/config"
	"github.com/278946647/sip-proxy/gfc-client/internal/dataplane"
	"github.com/278946647/sip-proxy/gfc-client/internal/network"
	"github.com/278946647/sip-proxy/gfc-client/internal/reversessh"
	"github.com/278946647/sip-proxy/gfc-client/internal/rules"
	"github.com/278946647/sip-proxy/gfc-client/internal/store"
)

func main() {
	cfg := config.Load()
	// ADR-0008: 构建期数据生产线入口（与运行期 API 同一实现）。
	// gfc-bootstrap rules gen --kind=cn_ip|cn_domain --out=<path> [--allow-cached]
	// 必须放在 EnsureDirs 之前：构建机上通常没有写 /gfc-client 的权限。
	if len(os.Args) > 2 && os.Args[1] == "rules" && os.Args[2] == "gen" {
		os.Exit(rulesGen(cfg, os.Args[3:]))
	}
	if err := cfg.EnsureDirs(); err != nil {
		log.Fatal(err)
	}
	st, err := store.Open(cfg.Paths.DBFile)
	if err != nil {
		log.Fatal(err)
	}
	defer st.Close()

	engine := dataplane.New(cfg)
	if len(os.Args) > 1 && os.Args[1] == "--rollback-network" {
		result, err := network.New(cfg).RollbackNetwork()
		if err != nil {
			fmt.Fprintf(os.Stderr, "rollback network failed: %s\n", err)
			os.Exit(1)
		}
		fmt.Printf("%v\n", result)
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "--apply-network" {
		result, err := network.New(cfg).ApplyNetwork()
		if err != nil {
			fmt.Fprintf(os.Stderr, "apply network failed: %s\n", err)
			os.Exit(1)
		}
		reversessh.RequestRestoreAfterNetwork()
		if ok, msg := reversessh.New(cfg).RestoreAfterNetwork(); msg != "" {
			fmt.Printf("reverse ssh restore: %s (ok=%v)\n", msg, ok)
		}
		fmt.Printf("%v\n", result)
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "--reapply" {
		ok, msg := engine.ReapplyLocal(true)
		if !ok {
			fmt.Fprintf(os.Stderr, "reapply failed: %s\n", msg)
			os.Exit(1)
		}
		fmt.Println(msg)
		return
	}

	ok, msg := engine.ReapplyLocal(false)
	if !ok {
		fmt.Fprintf(os.Stderr, "bootstrap failed: %s\n", msg)
		os.Exit(1)
	}
	fmt.Println(msg)
}

// rulesGen 构建期重出 CN 规则数据（ADR-0008）。--allow-cached 时若目标文件
// 已存在，生成失败只告警不报错，避免离线构建因上游不可达而中断。
func rulesGen(cfg *config.Config, args []string) int {
	var kind, out string
	allowCached := false
	for _, a := range args {
		switch {
		case strings.HasPrefix(a, "--kind="):
			kind = strings.TrimPrefix(a, "--kind=")
		case strings.HasPrefix(a, "--out="):
			out = strings.TrimPrefix(a, "--out=")
		case a == "--allow-cached":
			allowCached = true
		}
	}
	if kind == "" || out == "" {
		fmt.Fprintln(os.Stderr, "usage: gfc-bootstrap rules gen --kind=cn_ip|cn_domain --out=<path> [--allow-cached]")
		return 2
	}
	data, entries, source, err := rules.New(cfg).Generate(kind)
	if err != nil {
		if allowCached {
			if _, serr := os.Stat(out); serr == nil {
				fmt.Fprintf(os.Stderr, "WARN: %s 生成失败，沿用现有文件 %s: %v\n", kind, out, err)
				return 0
			}
		}
		fmt.Fprintf(os.Stderr, "rules gen failed: %v\n", err)
		return 1
	}
	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		fmt.Fprintf(os.Stderr, "rules gen failed: %v\n", err)
		return 1
	}
	if err := os.WriteFile(out, data, 0o644); err != nil {
		fmt.Fprintf(os.Stderr, "rules gen failed: %v\n", err)
		return 1
	}
	fmt.Printf("rules gen: kind=%s entries=%d bytes=%d source=%s out=%s\n",
		kind, entries, len(data), source, out)
	return 0
}
