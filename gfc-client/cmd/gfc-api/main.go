package main

import (
	"fmt"
	"log"
	"net/http"
	"os"
	"sync"

	"github.com/278946647/sip-proxy/gfc-client/internal/api"
	"github.com/278946647/sip-proxy/gfc-client/internal/config"
	"github.com/278946647/sip-proxy/gfc-client/internal/store"
)

func main() {
	cfg := config.Load()
	if err := cfg.EnsureDirs(); err != nil {
		log.Fatal(err)
	}
	st, err := store.Open(cfg.Paths.DBFile)
	if err != nil {
		log.Fatal(err)
	}
	defer st.Close()

	mode := os.Getenv("GFC_WEB_MODE")
	if mode == "" {
		mode = "api"
	}
	switch mode {
	case "both":
		// 共用同一个 Server 实例：admin 与 flash 只是路由/白名单不同，
		// 不能各自 NewServer，否则采集器、接口守卫、数据面会重复启动。
		srv := api.NewServer(cfg, st, "admin")
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			serveHTTP(srv.Router(), cfg.WebPort, "admin")
		}()
		go func() {
			defer wg.Done()
			serveHTTP(srv.FlashRouter(), cfg.FlashPort, "flash")
		}()
		wg.Wait()
	case "flash":
		runListener(cfg, st, cfg.FlashPort, "flash")
	case "admin":
		// Legacy: Vue SPA; use api + LuCI on new deployments.
		runListener(cfg, st, cfg.WebPort, "admin")
	default:
		runListener(cfg, st, cfg.WebPort, "api")
	}
}

func runListener(cfg *config.Config, st *store.Store, port int, mode string) {
	srv := api.NewServer(cfg, st, mode)
	serveHTTP(srv.Router(), port, mode)
}

func serveHTTP(handler http.Handler, port int, label string) {
	addr := fmt.Sprintf("0.0.0.0:%d", port)
	log.Printf("gfc-api mode=%s http://%s", label, addr)
	if err := http.ListenAndServe(addr, handler); err != nil {
		log.Fatalf("listen %s: %v", addr, err)
	}
}
