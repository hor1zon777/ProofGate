package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"powcaptcha/internal/platform"
	"powcaptcha/web"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}
func run() error {
	var cfg platform.Config
	addr := flag.String("addr", "127.0.0.1:8787", "listen address")
	flag.StringVar(&cfg.Data, "data", "data", "private data directory")
	flag.StringVar(&cfg.Origin, "origin", "", "public widget origin (HTTPS in production)")
	flag.StringVar(&cfg.AdminOrigin, "admin-origin", "", "separate HTTPS admin origin if configured")
	flag.StringVar(&cfg.TrustedProxy, "proxy", "", "trusted reverse proxy IP (overwrite X-Real-IP and X-Forwarded-Proto)")
	flag.StringVar(&cfg.Replica, "replica", "", "existing external directory for encrypted replicas")
	cert := flag.String("cert", "", "TLS certificate path")
	key := flag.String("key", "", "TLS key path")
	demo := flag.String("demo", "auto", "auto (loopback only), on or off")
	setupFile := flag.Bool("setup-file", false, "save the one-time setup link in the private data directory instead of stdout")
	reset := flag.Bool("recover-owner", false, "disable all operator accounts and issue a fresh owner invitation")
	restore := flag.String("restore", "", "offline recovery from encrypted archive into NEW data directory")
	master := flag.String("master-key", "", "existing 32-byte master key file, mandatory for offline recovery")
	flag.Parse()
	if *restore != "" {
		return platform.OfflineRestore(cfg.Data, *restore, *master)
	}
	cfg.MasterKey = *master
	host, _, err := net.SplitHostPort(*addr)
	if err != nil {
		return err
	}
	local := net.ParseIP(host).IsLoopback() || host == "localhost"
	if cfg.Origin == "" {
		if !local {
			return errors.New("specify -origin https://... for public deployments")
		}
		scheme := "http"
		if *cert != "" {
			scheme = "https"
		}
		cfg.Origin = scheme + "://" + *addr
	}
	if !local && (!strings.HasPrefix(cfg.Origin, "https://") || cfg.AdminOrigin != "" && !strings.HasPrefix(cfg.AdminOrigin, "https://")) {
		return errors.New("public deployments require HTTPS")
	}
	if strings.HasPrefix(cfg.Origin, "https://") && (*cert == "" || *key == "") && cfg.TrustedProxy == "" {
		return errors.New("HTTPS requires -cert and -key or -proxy")
	}
	if *demo != "auto" && *demo != "on" && *demo != "off" {
		return errors.New("demo must be auto, on or off")
	}
	cfg.Demo = *demo == "on" || *demo == "auto" && local && cfg.TrustedProxy == "" && strings.HasPrefix(cfg.Origin, "http://")
	cfg.Web = web.Assets()
	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		return err
	}
	defer ln.Close()
	app, err := platform.Open(cfg)
	if err != nil {
		return err
	}
	defer app.Close()
	link, err := app.Bootstrap(*reset)
	if err != nil {
		return err
	}
	fmt.Println("PowCaptcha  |  " + app.Origin)
	if link != "" && *setupFile {
		path, err := app.SaveSetup(link)
		if err != nil {
			return err
		}
		fmt.Println("管理员初始化链接（30 分钟内有效）  " + path)
	} else if link != "" {
		fmt.Println("一次性管理员初始化链接（30 分钟内有效，请妥善保管）\n" + link)
	} else {
		fmt.Println("管理后台  " + app.AdminOrigin + "/admin")
	}
	app.Start()
	srv := &http.Server{Handler: app.Handler(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 2 * time.Minute, WriteTimeout: 3 * time.Minute, IdleTimeout: 45 * time.Second, MaxHeaderBytes: 16384}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	done := make(chan error, 1)
	go func() {
		if *cert != "" {
			done <- srv.ServeTLS(ln, *cert, *key)
		} else {
			done <- srv.Serve(ln)
		}
	}()
	select {
	case <-ctx.Done():
		drain, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		return srv.Shutdown(drain)
	case err = <-done:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	}
}
