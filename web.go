//go:build web

package main

import (
	"compress/gzip"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path"
	"reflect"
	"strings"
	"sync"
	"syscall"
	"time"
)

//go:embed all:dist
var webDist embed.FS

const (
	sessionCookieName = "taskpod_session"
	sessionTTL        = 7 * 24 * time.Hour
	maxRequestBody    = 128 << 20
)

type webAuth struct {
	password string
	mu       sync.Mutex
	sessions map[string]time.Time
}

func newWebAuth(password string) *webAuth {
	return &webAuth{password: password, sessions: make(map[string]time.Time)}
}

func (a *webAuth) createSession() (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	now := time.Now()
	a.mu.Lock()
	for tok, exp := range a.sessions {
		if !exp.After(now) {
			delete(a.sessions, tok)
		}
	}
	a.sessions[token] = now.Add(sessionTTL)
	a.mu.Unlock()
	return token, nil
}

func (a *webAuth) validSession(token string) bool {
	if token == "" {
		return false
	}
	now := time.Now()
	a.mu.Lock()
	defer a.mu.Unlock()
	exp, ok := a.sessions[token]
	if !ok {
		return false
	}
	if !exp.After(now) {
		delete(a.sessions, token)
		return false
	}
	return true
}

func (a *webAuth) deleteSession(token string) {
	a.mu.Lock()
	delete(a.sessions, token)
	a.mu.Unlock()
}

func (a *webAuth) checkPassword(got string) bool {
	return subtle.ConstantTimeCompare([]byte(got), []byte(a.password)) == 1
}

func (a *webAuth) authenticated(r *http.Request) bool {
	cookie, err := r.Cookie(sessionCookieName)
	if err != nil {
		return false
	}
	return a.validSession(cookie.Value)
}

func isHTTPSRequest(r *http.Request) bool {
	return r.TLS != nil || strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")), "https")
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeJSONError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

func (a *webAuth) requireAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !a.authenticated(r) {
			writeJSONError(w, http.StatusUnauthorized, "未登录或会话已过期")
			return
		}
		if r.Method != http.MethodGet && r.Header.Get("X-TaskPod-Request") != "1" {
			writeJSONError(w, http.StatusForbidden, "缺少请求标记")
			return
		}
		next(w, r)
	}
}

func (a *webAuth) handleSession(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"authenticated": a.authenticated(r)})
}

func (a *webAuth) handleLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if r.Header.Get("X-TaskPod-Request") != "1" {
		writeJSONError(w, http.StatusForbidden, "缺少请求标记")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	var req struct {
		Password string `json:"password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	if !a.checkPassword(req.Password) {
		time.Sleep(300 * time.Millisecond)
		writeJSONError(w, http.StatusUnauthorized, "密码错误")
		return
	}
	token, err := a.createSession()
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "创建会话失败")
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		Secure:   isHTTPSRequest(r),
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int(sessionTTL / time.Second),
	})
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (a *webAuth) handleLogout(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if r.Header.Get("X-TaskPod-Request") != "1" {
		writeJSONError(w, http.StatusForbidden, "缺少请求标记")
		return
	}
	if cookie, err := r.Cookie(sessionCookieName); err == nil {
		a.deleteSession(cookie.Value)
	}
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   isHTTPSRequest(r),
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
	})
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

var serviceErrorType = reflect.TypeOf((*error)(nil)).Elem()

type serviceMethod struct {
	fn       reflect.Value
	argTypes []reflect.Type
	hasError bool
	hasRet   bool
}

type methodTable map[string]serviceMethod

func buildMethodTable(service *TaskService) methodTable {
	sv := reflect.ValueOf(service)
	st := sv.Type()
	tbl := make(methodTable, st.NumMethod())
	for i := range st.NumMethod() {
		mt := st.Method(i)
		ft := mt.Type
		if ft.IsVariadic() {
			continue
		}
		numIn := ft.NumIn() - 1 // exclude receiver
		argTypes := make([]reflect.Type, numIn)
		for j := range numIn {
			argTypes[j] = ft.In(j + 1)
		}
		numOut := ft.NumOut()
		hasErr := numOut > 0 && ft.Out(numOut-1).Implements(serviceErrorType)
		retCount := numOut
		if hasErr {
			retCount--
		}
		tbl["TaskService."+mt.Name] = serviceMethod{
			fn:       sv.Method(i),
			argTypes: argTypes,
			hasError: hasErr,
			hasRet:   retCount > 0,
		}
	}
	return tbl
}

func (tbl methodTable) call(method string, rawArgs []json.RawMessage) (any, error) {
	sm, ok := tbl[method]
	if !ok {
		if !strings.HasPrefix(method, "TaskService.") {
			return nil, errors.New("未知的接口方法")
		}
		return nil, fmt.Errorf("未知的接口方法: %s", method)
	}
	if len(rawArgs) != len(sm.argTypes) {
		return nil, fmt.Errorf("参数数量不匹配: %s 需要 %d 个参数", method, len(sm.argTypes))
	}
	args := make([]reflect.Value, len(sm.argTypes))
	for i, typ := range sm.argTypes {
		argPtr := reflect.New(typ)
		if len(rawArgs[i]) > 0 {
			if err := json.Unmarshal(rawArgs[i], argPtr.Interface()); err != nil {
				return nil, fmt.Errorf("参数 %d 解析失败: %w", i+1, err)
			}
		}
		args[i] = argPtr.Elem()
	}
	out := sm.fn.Call(args)
	if sm.hasError {
		last := out[len(out)-1]
		if !last.IsNil() {
			return nil, last.Interface().(error)
		}
	}
	if !sm.hasRet {
		return nil, nil
	}
	return out[0].Interface(), nil
}

func callServiceMethod(service *TaskService, method string, rawArgs []json.RawMessage) (any, error) {
	return buildMethodTable(service).call(method, rawArgs)
}

func handleAPICall(service *TaskService) http.HandlerFunc {
	tbl := buildMethodTable(service)
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxRequestBody)
		var req struct {
			Method string            `json:"method"`
			Args   []json.RawMessage `json:"args"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSONError(w, http.StatusBadRequest, "请求格式错误")
			return
		}
		result, err := tbl.call(req.Method, req.Args)
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"result": result})
	}
}

func handleEvents(service *TaskService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		flusher, ok := w.(http.Flusher)
		if !ok {
			writeJSONError(w, http.StatusInternalServerError, "streaming unsupported")
			return
		}
		w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache, no-store")
		w.Header().Set("Connection", "keep-alive")
		w.Header().Set("X-Accel-Buffering", "no")

		ch, unsub := service.subscribeStateChanges()
		defer unsub()

		_, _ = fmt.Fprintf(w, "data: %d\n\n", service.GetRevision())
		flusher.Flush()

		keepAlive := time.NewTicker(25 * time.Second)
		defer keepAlive.Stop()

		for {
			select {
			case rev := <-ch:
				if _, err := fmt.Fprintf(w, "data: %d\n\n", rev); err != nil {
					return
				}
				flusher.Flush()
			case <-keepAlive.C:
				if _, err := io.WriteString(w, ": ping\n\n"); err != nil {
					return
				}
				flusher.Flush()
			case <-r.Context().Done():
				return
			case <-service.stopCh:
				return
			}
		}
	}
}

func newWebAppHandler() http.HandlerFunc {
	sub, subErr := fs.Sub(webDist, "dist")
	var fileServer http.Handler
	if subErr == nil {
		fileServer = http.FileServerFS(sub)
	}
	return func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			writeJSONError(w, http.StatusNotFound, "not found")
			return
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		if subErr != nil {
			http.Error(w, "frontend not embedded", http.StatusInternalServerError)
			return
		}
		clean := path.Clean("/" + r.URL.Path)
		if clean == "/" {
			clean = "/index.html"
		}
		if strings.HasPrefix(clean, "/assets/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "no-cache")
		}
		if _, err := fs.Stat(sub, strings.TrimPrefix(clean, "/")); err != nil {
			w.Header().Set("Cache-Control", "no-cache")
			http.ServeFileFS(w, r, webDist, "dist/index.html")
			return
		}
		fileServer.ServeHTTP(w, r)
	}
}

var gzipWriterPool = sync.Pool{
	New: func() any {
		zw, _ := gzip.NewWriterLevel(io.Discard, gzip.BestSpeed)
		return zw
	},
}

type gzipResponseWriter struct {
	http.ResponseWriter
	zw          *gzip.Writer
	wroteHeader bool
	gzipped     bool
}

func (g *gzipResponseWriter) WriteHeader(code int) {
	if g.wroteHeader {
		return
	}
	g.wroteHeader = true
	if code == http.StatusNoContent || code == http.StatusNotModified || (code >= 100 && code < 200) {
		g.ResponseWriter.Header().Del("Content-Encoding")
		g.ResponseWriter.WriteHeader(code)
		return
	}
	g.gzipped = true
	h := g.ResponseWriter.Header()
	h.Set("Content-Encoding", "gzip")
	h.Del("Content-Length")
	g.ResponseWriter.WriteHeader(code)
}

func (g *gzipResponseWriter) Write(p []byte) (int, error) {
	if !g.wroteHeader {
		g.WriteHeader(http.StatusOK)
	}
	if !g.gzipped {
		return g.ResponseWriter.Write(p)
	}
	return g.zw.Write(p)
}

func (g *gzipResponseWriter) Flush() {
	if g.gzipped {
		_ = g.zw.Flush()
	}
	if f, ok := g.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func gzipMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead || r.URL.Path == "/api/events" || !strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
			next.ServeHTTP(w, r)
			return
		}
		w.Header().Add("Vary", "Accept-Encoding")

		zw := gzipWriterPool.Get().(*gzip.Writer)
		zw.Reset(w)
		grw := &gzipResponseWriter{ResponseWriter: w, zw: zw}
		defer func() {
			if grw.gzipped {
				_ = zw.Close()
			}
			zw.Reset(io.Discard)
			gzipWriterPool.Put(zw)
		}()

		next.ServeHTTP(grw, r)
	})
}

func recoverJSON(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				log.Printf("web panic %s %s: %v", r.Method, r.URL.Path, rec)
				writeJSONError(w, http.StatusInternalServerError, "服务器内部错误")
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func main() {
	password := os.Getenv("TASKPOD_PASSWORD")
	if strings.TrimSpace(password) == "" {
		log.Fatal("TASKPOD_PASSWORD is required for web mode")
	}
	addr := strings.TrimSpace(os.Getenv("TASKPOD_ADDR"))
	if addr == "" {
		addr = "127.0.0.1:8787"
	}

	var (
		service *TaskService
		err     error
	)
	if dir := strings.TrimSpace(os.Getenv("TASKPOD_DATA_DIR")); dir != "" {
		service, err = newTaskServiceWithDir(dir)
	} else {
		service, err = newTaskService()
	}
	if err != nil {
		log.Fatalf("init task service: %v", err)
	}
	if version := strings.TrimSpace(os.Getenv("TASKPOD_VERSION")); version != "" {
		service.appVersion = version
	}
	service.startScheduler()

	auth := newWebAuth(password)
	mux := http.NewServeMux()
	mux.HandleFunc("/api/session", auth.handleSession)
	mux.HandleFunc("/api/login", auth.handleLogin)
	mux.HandleFunc("/api/logout", auth.handleLogout)
	mux.HandleFunc("/api/call", auth.requireAuth(handleAPICall(service)))
	mux.HandleFunc("/api/events", auth.requireAuth(handleEvents(service)))
	mux.HandleFunc("/", newWebAppHandler())

	srv := &http.Server{
		Addr:              addr,
		Handler:           recoverJSON(gzipMiddleware(mux)),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	}()

	log.Printf("TaskPod web server listening on http://%s", addr)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		service.Shutdown()
		log.Fatalf("web server: %v", err)
	}
	service.Shutdown()
}
