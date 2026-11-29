package app

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"cfnat-cross/internal/config"
	"cfnat-cross/internal/webui"
)

type httpServer struct {
	srv  *http.Server
	ln   net.Listener
	addr string
}

func (a *App) startWeb(ctx context.Context) error {
	cfg := a.Config()
	addr := cfg.Web.Listen
	if strings.TrimSpace(addr) == "" {
		addr = "0.0.0.0:8080"
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("监听 %s 失败: %w", addr, err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/", a.handleIndex)
	mux.HandleFunc("/api/status", a.handleStatus)
	mux.HandleFunc("/api/config", a.handleConfig)
	mux.HandleFunc("/api/scan", a.handleScan)
	mux.HandleFunc("/api/serve/start", a.handleServeStart)
	mux.HandleFunc("/api/serve/stop", a.handleServeStop)
	mux.HandleFunc("/api/serve/restart", a.handleServeRestart)
	mux.HandleFunc("/api/publish", a.handlePublish)
	mux.HandleFunc("/api/results", a.handleResults)
	mux.HandleFunc("/api/history", a.handleHistory)
	mux.HandleFunc("/api/logs", a.handleLogs)
	mux.HandleFunc("/api/events", a.handleEvents)
	mux.HandleFunc("/api/netmode", a.handleNetmode)
	mux.HandleFunc("/sub/", a.handleSub)
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("ok")) })
	mux.Handle("/assets/", http.StripPrefix("/assets/", noCache(http.FileServer(http.FS(mustSub(webui.FS, "assets"))))))

	sub := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	srv := &httpServer{srv: sub, ln: ln, addr: addr}
	a.mu.Lock()
	a.httpSrv = srv
	a.mu.Unlock()

	go func() {
		if err := sub.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			a.log.Errorf("管理界面异常退出: %v", err)
		}
	}()
	a.log.Infof("管理界面已启动：http://%s", displayAddr(addr))
	return nil
}

func (a *App) stopWeb(ctx context.Context) {
	a.mu.Lock()
	srv := a.httpSrv
	a.httpSrv = nil
	a.mu.Unlock()
	if srv == nil {
		return
	}
	sctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	_ = srv.srv.Shutdown(sctx)
}

func (a *App) restartWeb() {
	a.mu.RLock()
	srv := a.httpSrv
	a.mu.RUnlock()
	if srv == nil {
		return
	}
	_ = srv.srv.Close()
	a.mu.Lock()
	a.httpSrv = nil
	a.mu.Unlock()
	if a.Config().Web.Enabled {
		if err := a.startWeb(context.Background()); err != nil {
			a.log.Errorf("%v", err)
		}
	}
}

func (a *App) handleIndex(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	data, err := fs.ReadFile(webui.FS, "assets/index.html")
	if err != nil {
		http.Error(w, "界面文件缺失", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write(data)
}

func (a *App) handleStatus(w http.ResponseWriter, r *http.Request) {
	if !a.authorized(w, r) {
		return
	}
	if r.Method != http.MethodGet {
		methodNotAllowed(w)
		return
	}
	writeJSON(w, http.StatusOK, a.Status())
}

func (a *App) handleConfig(w http.ResponseWriter, r *http.Request) {
	if !a.authorized(w, r) {
		return
	}
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, a.Config().MaskSecrets())
	case http.MethodPut, http.MethodPost:
		var next config.Config
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&next); err != nil {
			writeError(w, http.StatusBadRequest, "配置格式错误: "+err.Error())
			return
		}
		if err := a.SetConfig(&next); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "config": a.Config().MaskSecrets()})
	default:
		methodNotAllowed(w)
	}
}

func (a *App) handleScan(w http.ResponseWriter, r *http.Request) {
	if !a.authorized(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		methodNotAllowed(w)
		return
	}
	if err := a.TriggerScan("manual", nil); err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"ok": true})
}

func (a *App) handleServeStart(w http.ResponseWriter, r *http.Request) {
	if !a.authorized(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		methodNotAllowed(w)
		return
	}
	if err := a.StartServe(); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "proxy": a.proxy.Stats()})
}

func (a *App) handleServeStop(w http.ResponseWriter, r *http.Request) {
	if !a.authorized(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		methodNotAllowed(w)
		return
	}
	a.StopServe()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "proxy": a.proxy.Stats()})
}

func (a *App) handleServeRestart(w http.ResponseWriter, r *http.Request) {
	if !a.authorized(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		methodNotAllowed(w)
		return
	}
	if err := a.RestartServe(); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "proxy": a.proxy.Stats()})
}

func (a *App) handlePublish(w http.ResponseWriter, r *http.Request) {
	if !a.authorized(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		methodNotAllowed(w)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	reports, err := a.Push(ctx)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "reports": reports})
}

func (a *App) handleResults(w http.ResponseWriter, r *http.Request) {
	if !a.authorized(w, r) {
		return
	}
	a.mu.RLock()
	updated := a.snapshot.UpdatedAt
	a.mu.RUnlock()
	writeJSON(w, http.StatusOK, map[string]any{
		"updated_at": updated,
		"results":    a.Results(),
		"history":    a.History(),
	})
}

func (a *App) handleHistory(w http.ResponseWriter, r *http.Request) {
	if !a.authorized(w, r) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"history": a.History()})
}

func (a *App) handleLogs(w http.ResponseWriter, r *http.Request) {
	if !a.authorized(w, r) {
		return
	}
	since, _ := strconv.ParseInt(r.URL.Query().Get("since"), 10, 64)
	lines, last := a.log.Snapshot(since)
	writeJSON(w, http.StatusOK, map[string]any{"lines": lines, "last": last})
}

func (a *App) handleNetmode(w http.ResponseWriter, r *http.Request) {
	if !a.authorized(w, r) {
		return
	}
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, a.Netmode(false))
	case http.MethodPost:
		var in struct {
			Mode string `json:"mode"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&in); err != nil {
			writeError(w, http.StatusBadRequest, "请求格式错误: "+err.Error())
			return
		}
		switch in.Mode {
		case "static", "dhcp", "toggle":
		default:
			writeError(w, http.StatusBadRequest, "mode 只能是 static / dhcp / toggle")
			return
		}
		if a.isScanning() {
			writeError(w, http.StatusConflict, "优选进行中，请等本轮结束后再切换网络模式")
			return
		}
		st, err := a.SetNetmode(in.Mode)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error(), "status": st})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "status": st})
	default:
		methodNotAllowed(w)
	}
}

func (a *App) handleEvents(w http.ResponseWriter, r *http.Request) {
	if !a.authorized(w, r) {
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "不支持流式响应")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	ch, cancel := a.log.Subscribe()
	defer cancel()

	enc := json.NewEncoder(w)
	send := func(v any) bool {
		if _, err := fmt.Fprint(w, "data: "); err != nil {
			return false
		}
		if err := enc.Encode(v); err != nil {
			return false
		}
		if _, err := fmt.Fprint(w, "\n"); err != nil {
			return false
		}
		flusher.Flush()
		return true
	}
	for {
		select {
		case <-r.Context().Done():
			return
		case line, ok := <-ch:
			if !ok {
				return
			}
			if !send(line) {
				return
			}
		case <-time.After(15 * time.Second):
			if _, err := fmt.Fprint(w, ": ping\n\n"); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

// subscription 允许用 token 直接访问，方便客户端订阅。
func (a *App) handleSub(w http.ResponseWriter, r *http.Request) {
	cfg := a.Config()
	token := strings.TrimPrefix(r.URL.Path, "/sub/")
	want := strings.TrimSpace(cfg.Publish.Sub.Token)
	if !cfg.Publish.Sub.Enabled || want == "" || subtle.ConstantTimeCompare([]byte(token), []byte(want)) != 1 {
		http.NotFound(w, r)
		return
	}
	text, err := a.Subscription()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte(text))
}

func (a *App) authorized(w http.ResponseWriter, r *http.Request) bool {
	cfg := a.Config()
	user, pass := cfg.Web.Username, cfg.Web.Password
	if user == "" && pass == "" {
		return true
	}
	u, p, ok := r.BasicAuth()
	if ok && subtle.ConstantTimeCompare([]byte(u), []byte(user)) == 1 &&
		subtle.ConstantTimeCompare([]byte(p), []byte(pass)) == 1 {
		return true
	}
	w.Header().Set("WWW-Authenticate", `Basic realm="cfnat-cross"`)
	http.Error(w, "需要登录", http.StatusUnauthorized)
	return false
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

func methodNotAllowed(w http.ResponseWriter) {
	writeError(w, http.StatusMethodNotAllowed, "方法不允许")
}

// noCache 避免升级二进制后浏览器继续使用旧的 JS/CSS。
func noCache(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
		w.Header().Set("Pragma", "no-cache")
		h.ServeHTTP(w, r)
	})
}

func displayAddr(addr string) string {
	if strings.HasPrefix(addr, "0.0.0.0:") {
		return "127.0.0.1:" + strings.TrimPrefix(addr, "0.0.0.0:")
	}
	if strings.HasPrefix(addr, ":") {
		return "127.0.0.1" + addr
	}
	return addr
}

func mustSub(f fs.FS, dir string) fs.FS {
	sub, err := fs.Sub(f, dir)
	if err != nil {
		panic(err)
	}
	return sub
}
