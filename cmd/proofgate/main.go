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
	"syscall"
	"time"

	"proofgate/internal/platform"
	"proofgate/web"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}
func run() error {
	var cfg platform.Config
	var opts platform.Deployment
	addr := flag.String("addr", ":8787", "listen address")
	flag.StringVar(&cfg.Data, "data", "data", "private data directory")
	flag.StringVar(&opts.Origin, "origin", "", "public widget origin (HTTPS in production)")
	flag.StringVar(&opts.AdminOrigin, "admin-origin", "", "separate HTTPS admin origin if configured")
	flag.StringVar(&opts.Proxy, "proxy", "", "trusted proxy IPs or CIDRs, separated by commas or spaces")
	flag.StringVar(&opts.IPHeader, "ip-header", "", "visitor IP header set by trusted proxies (default X-Real-IP)")
	flag.StringVar(&cfg.Replica, "replica", "", "existing external directory for encrypted replicas")
	cert := flag.String("cert", "", "TLS certificate path")
	key := flag.String("key", "", "TLS key path")
	flag.StringVar(&opts.Demo, "demo", "auto", "auto (loopback only), on or off")
	flag.BoolVar(&opts.Recovery, "recover-owner", false, "open local owner recovery wizard and disable existing operators upon completion")
	restore := flag.String("restore", "", "offline recovery from encrypted archive into NEW data directory")
	rollback := flag.String("prepare-version-rollback", "", "prepare a confirmed Docker rollback while offline")
	schema := flag.Bool("rollback-schema", false, "print the database schema fingerprint for this image")
	check := flag.String("check-rollback-data", "", "test an isolated copy of current data with this image")
	master := flag.String("master-key", "", "existing 32-byte master key file, mandatory for offline recovery")
	flag.Parse()
	if *schema {
		hash, e := platform.RollbackSchema()
		if e != nil {
			return e
		}
		fmt.Println(hash)
		return nil
	}
	if *check != "" {
		return platform.CheckRollbackData(cfg.Data, *check, web.Assets())
	}
	if *rollback != "" {
		return platform.PrepareVersionRollback(cfg.Data, *rollback)
	}
	if *restore != "" {
		return platform.OfflineRestore(cfg.Data, *restore, *master)
	}
	cfg.MasterKey = *master
	host, port, err := net.SplitHostPort(*addr)
	if err != nil {
		return err
	}
	local := net.ParseIP(host).IsLoopback() || host == "localhost"
	if (*cert == "") != (*key == "") {
		return errors.New("provide both -cert and -key")
	}
	if opts.Recovery && !local {
		return errors.New("owner recovery requires -addr 127.0.0.1:8787")
	}
	opts.Password = os.Getenv("PROOFGATE_SETUP_PASSWORD")
	opts.TLS = *cert != ""
	scheme := "http"
	if opts.TLS {
		scheme = "https"
	}
	if !local {
		host = "127.0.0.1"
	}
	opts.Fallback = scheme + "://" + net.JoinHostPort(host, port)
	cfg.Origin = opts.Fallback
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
	handler, setup, err := app.Configure(opts)
	if err != nil {
		return err
	}
	fmt.Println("ProofGate  |  ", ln.Addr())
	if setup {
		fmt.Println("请用浏览器访问服务根地址完成初始化。请限制安装期间的访问来源。")
	} else {
		fmt.Println("管理后台  " + app.AdminOrigin + "/admin")
	}
	app.Start()
	srv := &http.Server{Handler: handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 2 * time.Minute, WriteTimeout: 3 * time.Minute, IdleTimeout: 45 * time.Second, MaxHeaderBytes: 16384}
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
