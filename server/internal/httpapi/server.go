package httpapi

import (
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/WMD001/cert-monitor/server/internal/config"
	"github.com/WMD001/cert-monitor/server/internal/logging"
	"github.com/WMD001/cert-monitor/server/internal/service"
	"github.com/WMD001/cert-monitor/server/internal/store"
)

// Version 服务版本号。
const Version = "0.1.0"

// Server HTTP 服务。
type Server struct {
	db      *store.DB
	cfg     *config.Config
	service *service.Service
	mux     *http.ServeMux
	// webDistReady 前端构建产物是否存在且可用。
	webDistReady bool
	// routes 路由表：路径模式 -> 请求方法 -> 处理器。
	routes map[string]map[string]http.HandlerFunc
}

// New 构造 HTTP 服务并注册全部路由。
func New(db *store.DB, cfg *config.Config, svc *service.Service) *Server {
	server := &Server{
		db:      db,
		cfg:     cfg,
		service: svc,
		mux:     http.NewServeMux(),
		routes:  map[string]map[string]http.HandlerFunc{},
	}
	if cfg.WebDist != "" {
		if info, err := os.Stat(cfg.WebDist); err == nil && info.IsDir() {
			server.webDistReady = true
		}
	}
	server.registerRoutes()
	return server
}

// Handler 返回可直接挂到 http.Server 上的处理器。
func (s *Server) Handler() http.Handler {
	return s.withRecovery(s.withRequestLog(s.withCORS(s.mux)))
}

// Close 释放服务持有的后台资源（当前为批量检测任务）。
func (s *Server) Close() {
	if s.service != nil {
		s.service.Close()
	}
}

// registerRoutes 注册全部路由。
//
// Go 1.22 起 ServeMux 支持带方法与路径参数的模式，更具体的模式优先级更高，
// 因此 /api/monitors/bulk 不会被 /api/monitors/{id} 抢走。
func (s *Server) registerRoutes() {
	s.route("GET /api/health", s.handleHealth)

	s.route("GET /api/dashboard/summary", s.handleDashboardSummary)

	s.route("GET /api/monitors", s.handleListMonitors)
	s.route("POST /api/monitors", s.handleCreateMonitor)
	s.route("POST /api/monitors/bulk/preview", s.handleBulkPreview)
	s.route("POST /api/monitors/bulk", s.handleBulkCreate)
	s.route("POST /api/monitors/bulk/delete", s.handleBulkDeleteMonitors)
	s.route("POST /api/monitors/bulk/enabled", s.handleBulkSetEnabled)
	s.route("POST /api/monitors/bulk/check", s.handleBulkCheckMonitors)
	s.route("GET /api/monitors/bulk/check/{jobId}", s.handleGetCheckJob)
	s.route("GET /api/monitors/{id}", s.handleGetMonitor)
	s.route("PATCH /api/monitors/{id}", s.handleUpdateMonitor)
	s.route("DELETE /api/monitors/{id}", s.handleDeleteMonitor)
	s.route("POST /api/monitors/{id}/check", s.handleCheckMonitor)
	s.route("GET /api/monitors/{id}/certificates", s.handleListCertificates)

	s.route("GET /api/events", s.handleListEvents)
	s.route("POST /api/events/{id}/ack", s.handleAcknowledgeEvent)

	s.route("GET /api/channels", s.handleListChannels)
	s.route("POST /api/channels", s.handleCreateChannel)
	s.route("GET /api/channels/export", s.handleExportChannels)
	s.route("POST /api/channels/import", s.handleImportChannels)
	s.route("POST /api/channels/test", s.handleTestChannelConfig)
	s.route("PATCH /api/channels/{id}", s.handleUpdateChannel)
	s.route("DELETE /api/channels/{id}", s.handleDeleteChannel)
	s.route("POST /api/channels/{id}/test", s.handleTestChannel)

	s.route("GET /metrics", s.handleMetrics)

	// 把路由表挂到 ServeMux 上
	for path, methods := range s.routes {
		s.mux.HandleFunc(path, s.dispatch(methods))
	}

	// 兜底：没有匹配到任何路由的请求。
	s.mux.HandleFunc("/", s.handleFallback)
}

// route 登记一条路由。
//
// 这里自己维护「路径 -> 方法 -> 处理器」的表，而不是直接用 ServeMux 的
// "METHOD /path" 模式，原因有两个：
//  1. ServeMux 对方法不匹配的请求返回 405，而 Fastify 走 notFoundHandler 返回 404；
//  2. ServeMux 认为 "GET /a/{id}" 与 "/a/b" 这类组合互相冲突，注册时会 panic。
//
// 自己分派就没这些问题，行为也能完全对齐原版。
func (s *Server) route(pattern string, handler http.HandlerFunc) {
	method, path := splitRoutePattern(pattern)
	if s.routes[path] == nil {
		s.routes[path] = map[string]http.HandlerFunc{}
	}
	s.routes[path][method] = handler
}

// splitRoutePattern 把 "GET /api/health" 拆成方法与路径模式。
func splitRoutePattern(pattern string) (string, string) {
	if index := strings.Index(pattern, " "); index >= 0 {
		return pattern[:index], pattern[index+1:]
	}
	return http.MethodGet, pattern
}

// dispatch 按请求方法分派。
//
// 方法不匹配时返回 404 + {"error":"接口不存在"}，与原版的 notFoundHandler 一致。
// HEAD 走 GET 的处理器（Fastify 默认会为 GET 路由自动暴露 HEAD）。
func (s *Server) dispatch(methods map[string]http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		handler, ok := methods[r.Method]
		if !ok && r.Method == http.MethodHead {
			handler, ok = methods[http.MethodGet]
		}
		if !ok {
			s.handleNotFound(w, r)
			return
		}
		handler(w, r)
	}
}

// handleNotFound 方法不匹配时的响应，与原版的 notFoundHandler 一致。
func (s *Server) handleNotFound(w http.ResponseWriter, r *http.Request) {
	writeError(w, http.StatusNotFound, "接口不存在")
}

// withRecovery 兜住处理器里的 panic，统一转成 500。
func (s *Server) withRecovery(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if recovered := recover(); recovered != nil {
				logging.Errorf("[http] 处理 %s %s 时发生异常：%v", r.Method, r.URL.Path, recovered)
				writeError(w, http.StatusInternalServerError, "服务器内部错误")
			}
		}()
		next.ServeHTTP(w, r)
	})
}

// withRequestLog 记录每条请求的完成情况（方法、路径、状态码、耗时）。
//
// 级别为 info，mon_log_level 设成 warn 以上即可关掉；Prometheus 抓 /metrics 也会记一行。
func (s *Server) withRequestLog(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started := time.Now()
		recorder := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(recorder, r)
		elapsed := float64(time.Since(started).Microseconds()) / 1000
		logging.Infof("[http] %s %s %d %.1fms",
			r.Method, r.URL.RequestURI(), recorder.status, elapsed)
	})
}

// statusRecorder 记录响应状态码的包装器。
type statusRecorder struct {
	http.ResponseWriter
	status int
}

// WriteHeader 记录状态码后再写回。
func (r *statusRecorder) WriteHeader(status int) {
	r.status = status
	r.ResponseWriter.WriteHeader(status)
}

// withCORS 处理跨域。
//
// CORS 默认关闭：本机自用时前后端同源，不需要跨域。
// 之前的 `origin: true` 等于允许任意网站的脚本读写这个接口，
// 运营者访问的任意网页都能读走监控数据（往往含内网域名）并创建监控项。
// 确需跨域时用 mon_cors_origins 指定来源白名单。
func (s *Server) withCORS(next http.Handler) http.Handler {
	origins := s.cfg.Security.CorsOrigins

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if len(origins) > 0 {
			origin := r.Header.Get("Origin")
			allowed := false
			for _, item := range origins {
				if item == "*" || strings.EqualFold(item, origin) {
					allowed = true
					break
				}
			}
			if allowed {
				w.Header().Set("Access-Control-Allow-Origin", origin)
				w.Header().Set("Vary", "Origin")
				w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PATCH, DELETE, OPTIONS")
				w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
			}
			if r.Method == http.MethodOptions {
				w.WriteHeader(http.StatusNoContent)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// healthPayload 健康检查的响应。
type healthPayload struct {
	OK       bool   `json:"ok"`
	Database string `json:"database"`
	Detail   string `json:"detail,omitempty"`
	Time     string `json:"time"`
	Version  string `json:"version"`
}

// handleHealth 健康检查。
//
// 会真的探一下数据库：DB 损坏时如果还返回 ok，
// 拿这个端点当探针的负载均衡器会把坏掉的实例留在流量里。
func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	database := "ok"
	detail := ""

	var probe int
	if err := s.db.QueryRow("SELECT 1 AS value").Scan(&probe); err != nil {
		database = "error"
		detail = err.Error()
	}

	payload := healthPayload{
		OK:       database == "ok",
		Database: database,
		Detail:   detail,
		Time:     store.NowISO(),
		Version:  Version,
	}

	if database != "ok" {
		writeJSON(w, http.StatusServiceUnavailable, payload)
		return
	}
	writeJSON(w, http.StatusOK, payload)
}

// notFoundPayload Fastify 默认的 404 响应体。
//
// 没有前端产物时，原版走的是 Fastify 自带的 notFoundHandler，
// 响应体是这个形状；字段顺序也照抄。
type notFoundPayload struct {
	Message    string `json:"message"`
	Error      string `json:"error"`
	StatusCode int    `json:"statusCode"`
}

// handleFallback 处理没有匹配到任何路由的请求。
//
// 有前端产物时按原版的 notFoundHandler 处理：
// /api/ 开头返回「接口不存在」，其余路径回落到 index.html。
// 没有前端产物时用 Fastify 默认的 404 响应体。
func (s *Server) handleFallback(w http.ResponseWriter, r *http.Request) {
	if !s.webDistReady {
		writeJSON(w, http.StatusNotFound, notFoundPayload{
			Message:    "Route " + r.Method + ":" + r.URL.RequestURI() + " not found",
			Error:      "Not Found",
			StatusCode: http.StatusNotFound,
		})
		return
	}

	if strings.HasPrefix(r.URL.Path, "/api/") {
		writeError(w, http.StatusNotFound, "接口不存在")
		return
	}

	s.serveStatic(w, r)
}

// serveStatic 托管前端构建产物，并把非 /api 的未知路径回落到 index.html。
func (s *Server) serveStatic(w http.ResponseWriter, r *http.Request) {
	// 静态资源只对 GET / HEAD 生效，其它方法按原版回落到 index.html。
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.ServeFile(w, r, filepath.Join(s.cfg.WebDist, "index.html"))
		return
	}

	// path.Clean 会把 ../ 之类压平，保证不会跳出 web/dist 目录。
	relative := path.Clean("/" + strings.TrimPrefix(r.URL.Path, "/"))
	target := filepath.Join(s.cfg.WebDist, filepath.FromSlash(relative))
	if info, err := os.Stat(target); err == nil && !info.IsDir() {
		http.ServeFile(w, r, target)
		return
	}

	http.ServeFile(w, r, filepath.Join(s.cfg.WebDist, "index.html"))
}
