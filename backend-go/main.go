package main

import (
	"context"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"fmt"
	"github.com/gin-gonic/gin"
	ms "github.com/go-sql-driver/mysql"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	"io"
	"io/fs"
	"log"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

//go:embed schema.sql
var schema string

//go:embed all:web/dist
var assets embed.FS

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}
func limit(k string, def int) int {
	v, e := strconv.Atoi(env(k, strconv.Itoa(def)))
	if e != nil || v < 1 {
		log.Fatalf("%s must be positive", k)
	}
	return v
}
func main() {
	if len(os.Args) == 2 && os.Args[1] == "check-directory" {
		if err := checkDirectoryTLS(context.Background()); err != nil {
			log.Fatal(err)
		}
		fmt.Println("域控 TLS 握手和证书校验通过")
		return
	}
	gin.SetMode(gin.ReleaseMode)
	allowHTTP, e := strconv.ParseBool(env("AUDIT_ALLOW_HTTP", "false"))
	if e != nil {
		log.Fatal("AUDIT_ALLOW_HTTP 必须为布尔值")
	}
	dir, e := configuredDirectory()
	if e != nil {
		log.Fatal(e)
	}
	ingress, e := trustedProxies(os.Getenv("AUDIT_TRUSTED_PROXIES"))
	if e != nil {
		log.Fatal(e)
	}
	cert, keyFile := os.Getenv("AUDIT_TLS_CERT"), os.Getenv("AUDIT_TLS_KEY")
	if (cert == "") != (keyFile == "") {
		log.Fatal("TLS certificate and private key must be configured together")
	}
	if dir != nil && !allowHTTP && cert == "" && len(ingress) == 0 {
		log.Fatal("AD 模式请使用 HTTPS 或设置可信反向代理 AUDIT_TRUSTED_PROXIES。使用 HTTP 时须显式设置 AUDIT_ALLOW_HTTP=true")
	}
	key, e := hex.DecodeString(os.Getenv("AUDIT_MASTER_KEY"))
	if e != nil || len(key) != 32 {
		log.Fatal("AUDIT_MASTER_KEY requires 32 bytes in hex")
	}
	cfg, e := ms.ParseDSN(os.Getenv("AUDIT_MYSQL_DSN"))
	if e != nil || cfg.DBName == "" {
		log.Fatal("AUDIT_MYSQL_DSN requires a MySQL database")
	}
	if cfg.Timeout == 0 {
		cfg.Timeout = 5 * time.Second
	}
	cfg.ParseTime = true
	cfg.Loc = time.UTC
	db, e := gorm.Open(mysql.Open(cfg.FormatDSN()), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent), NowFunc: func() time.Time { return time.Now().UTC() }})
	if e != nil {
		log.Fatal("MySQL connection failed")
	}
	conn, _ := db.DB()
	var version string
	must(db.Raw("SELECT VERSION()").Scan(&version).Error)
	var major, minor, patch int
	fmt.Sscanf(version, "%d.%d.%d", &major, &minor, &patch)
	if major != 8 || (minor == 0 && patch < 32) {
		log.Fatal("requires MySQL 8.0.32+ or MySQL 8.4")
	}
	conn.SetMaxOpenConns(24)
	conn.SetMaxIdleConns(8)
	conn.SetConnMaxLifetime(5 * time.Minute)
	lockConn, e := conn.Conn(context.Background())
	must(e)
	defer lockConn.Close()
	var acquired int
	must(lockConn.QueryRowContext(context.Background(), "SELECT GET_LOCK(?,0)", "material-audit:"+digest([]byte(cfg.DBName))[:40]).Scan(&acquired))
	if acquired != 1 {
		log.Fatal("another server already owns this database")
	}
	if err := migrateSchema(db); err != nil {
		log.Fatal(err)
	}
	st, e := filepath.Abs(env("AUDIT_STORAGE", "./audit-storage"))
	must(e)
	must(os.MkdirAll(st, 0700))
	py, e := filepath.Abs(env("AUDIT_PARSER", "../parser-py/parser_cli.py"))
	must(e)
	if f, err := os.Stat(py); err != nil || !f.Mode().IsRegular() {
		log.Fatal("AUDIT_PARSER must point to the parser CLI")
	}
	python, e := exec.LookPath(env("AUDIT_PYTHON", "python3"))
	if e != nil {
		log.Fatal("AUDIT_PYTHON interpreter is unavailable")
	}
	s := &Server{directory: dir, sharedWorkspace: dir != nil, trustedIngress: ingress, emergencyUser: env("AUDIT_ADMIN_USER", "admin"), db: db, key: key, storage: st, parser: py, python: python, fileLimit: int64(limit("AUDIT_FILE_MB", 32)) << 20, expanded: int64(limit("AUDIT_EXPANDED_MB", 128)) << 20, uploadLimit: int64(limit("AUDIT_UPLOAD_MB", 160)) << 20, entries: limit("AUDIT_ZIP_ENTRIES", 1000), depth: limit("AUDIT_ZIP_DEPTH", 4)}
	// The switch affects new snapshots only. The worker and resume path
	// always read the version captured at submission.
	switch os.Getenv("AUDIT_REVIEW_VERSION") {
	case "", "6":
	case "5":
		s.legacyReviewForNewAudits = true
	default:
		log.Fatal("AUDIT_REVIEW_VERSION must be 5 or 6")
	}
	if _, e := parseFileBatchFlagFromEnv(); e != nil {
		log.Fatal(e)
	}
	storagePolicy, e := parseStorageRetentionPolicyFromEnv()
	if e != nil {
		log.Fatal(e)
	}
	configureStorageRetentionPolicy(storagePolicy)
	s.allowHTTP = allowHTTP
	s.runtime = newRuntimeLog(logDirectory(st))
	s.event(context.Background(), "service.start", "info", M{})
	s.bootstrap()
	s.interrupt()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var workers sync.WaitGroup
	for i := 0; i < limit("AUDIT_WORKERS", 2); i++ {
		workers.Add(1)
		go func() { defer workers.Done(); s.worker(ctx) }()
	}
	srv := &http.Server{Addr: env("AUDIT_LISTEN", "127.0.0.1:8080"), Handler: s.router(), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 90 * time.Second}
	shutdownDone := make(chan struct{})
	go func() {
		defer close(shutdownDone)
		<-ctx.Done()
		timeout, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		srv.Shutdown(timeout)
	}()
	log.Print("listening on ", srv.Addr)
	var serveErr error
	if cert != "" {
		serveErr = srv.ListenAndServeTLS(cert, keyFile)
	} else {
		serveErr = srv.ListenAndServe()
	}
	if e := serveErr; e != nil && e != http.ErrServerClosed {
		log.Fatal(e)
	}
	if ctx.Err() != nil {
		<-shutdownDone
		workers.Wait()
	}
}
func (s *Server) router() *gin.Engine {
	r := gin.New()
	proxies := make([]string, 0, len(s.trustedIngress))
	for _, prefix := range s.trustedIngress {
		proxies = append(proxies, prefix.String())
	}
	must(r.SetTrustedProxies(proxies))
	r.RemoteIPHeaders = []string{"X-Forwarded-For"}
	r.Use(s.logRequest)
	api := r.Group("/api")
	healthInstance := os.Getenv("AUDIT_HEALTH_INSTANCE")
	api.GET("/health", func(c *gin.Context) {
		c.Header("Cache-Control", "no-store")
		ctx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Second)
		defer cancel()
		conn, err := s.db.DB()
		if err != nil || conn.PingContext(ctx) != nil {
			reject(503, "database_unavailable", "数据库暂不可用")
		}
		const probeHeader = "X-Material-Audit-Instance"
		if healthInstance != "" && subtle.ConstantTimeCompare([]byte(c.GetHeader(probeHeader)), []byte(healthInstance)) == 1 {
			c.Header(probeHeader, healthInstance)
		}
		ok(c, M{"status": "ok"})
	})
	api.GET("/auth/mode", func(c *gin.Context) {
		c.Header("Cache-Control", "no-store")
		ok(c, M{"mode": s.authMode()})
	})
	api.Use(s.requireLoginTransport)
	api.GET("/auth/password-challenge", s.passwordChallenge)
	api.POST("/auth/login", s.login)
	if s.directory != nil {
		api.POST("/auth/admin/login", s.login)
	}
	auth := api.Group("")
	auth.Use(s.authenticate)
	auth.GET("/auth/me", func(c *gin.Context) { ok(c, s.publicUser(who(c))) })
	auth.PUT("/auth/me", s.profile)
	auth.POST("/auth/logout", s.logout)
	admin := auth.Group("/admin", role("admin"))
	admin.GET("/users", s.users)
	admin.GET("/users/import/template", s.userTemplate)
	admin.POST("/users/import", s.importUsers)
	admin.POST("/users", s.users)
	admin.PUT("/users/:id", s.adminUpdate)
	admin.POST("/users/:id/reset-password", s.adminUpdate)
	biz := auth.Group("", role("user", "manager", "admin"))
	biz.GET("/workbench", s.workbench)
	biz.GET("/ai-tasks", s.aiTasks)
	s.catalogRoutes(biz)
	s.materialRoutes(biz)
	s.auditRoutes(biz)
	s.documentCenterRoutes(biz)
	s.approvalRoutes(biz)
	s.contractRuleRoutes(biz)
	s.storageRoutes(biz)
	static, _ := fs.Sub(assets, "web/dist")
	r.NoRoute(func(c *gin.Context) {
		p := strings.TrimPrefix(path.Clean(c.Request.URL.Path), "/")
		if p == "api" || strings.HasPrefix(p, "api/") {
			absent()
		}
		if c.Request.Method != "GET" && c.Request.Method != "HEAD" {
			c.Status(404)
			return
		}
		if p == "" || p == "." {
			p = "index.html"
		}
		if _, e := fs.Stat(static, p); e != nil {
			if strings.HasPrefix(p, "assets/") || path.Ext(p) != "" || !strings.Contains(c.GetHeader("Accept"), "text/html") {
				c.Status(404)
				return
			}
			p = "index.html"
		}
		if _, e := fs.Stat(static, p); e != nil {
			c.String(503, "前端尚未构建")
			return
		}
		f, err := static.Open(p)
		if err != nil {
			c.Status(404)
			return
		}
		defer f.Close()
		content, valid := f.(io.ReadSeeker)
		if !valid {
			c.Status(404)
			return
		}
		info, err := f.Stat()
		if err != nil || info.IsDir() {
			c.Status(404)
			return
		}
		http.ServeContent(c.Writer, c.Request, p, info.ModTime(), content)
	})
	return r
}
func role(allowed ...string) gin.HandlerFunc {
	return func(c *gin.Context) {
		if !has(allowed, who(c).Role) {
			reject(403, "forbidden", "当前角色无权执行此操作")
		}
		c.Next()
	}
}
