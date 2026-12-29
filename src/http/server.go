package http

import (
	"crypto/tls"
	"embed"
	"fmt"
	"io"
	stdlog "log"
	"net"
	stdhttp "net/http"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/ddns"
	"github.com/daniellavrushin/b4/http/handler"
	"github.com/daniellavrushin/b4/http/ws"
	"github.com/daniellavrushin/b4/log"
	"github.com/daniellavrushin/b4/metrics"
	"github.com/daniellavrushin/b4/nfq"
	"github.com/daniellavrushin/b4/utils"
)

//go:embed ui/dist/*
var uiDist embed.FS

var webListening atomic.Bool

func WebListening() bool {
	return webListening.Load()
}

type errLogFilter struct{ w io.Writer }

func (f errLogFilter) Write(p []byte) (int, error) {
	s := string(p)
	if strings.Contains(s, "panic serving") {
		return f.w.Write(p)
	}
	if strings.Contains(s, "TLS handshake error") ||
		strings.Contains(s, "tls: ") ||
		strings.Contains(s, "http: URL query contains semicolon") {
		return len(p), nil
	}
	return f.w.Write(p)
}

func StartServer(cfgPtr *atomic.Pointer[config.Config], pool *nfq.Pool) (*stdhttp.Server, *handler.API, error) {
	cfg := cfgPtr.Load()
	if cfg.System.WebServer.Port == 0 {
		log.Infof("Web server disabled (port 0)")
		if cfg.System.WebServer.MCP.Enabled {
			log.Warnf("MCP server is enabled but unreachable: it is served by the web server, which is disabled (port 0)")
		}
		return nil, nil, nil
	}

	mux := stdhttp.NewServeMux()

	handler.SetNFQPool(pool)
	registerWebSocketEndpoints(mux)

	api := registerAPIEndpoints(mux, cfgPtr)
	registerAuthEndpoints(mux, cfgPtr)

	handler.RegisterSpa(mux, uiDist)

	httpHandler := logServerErrors(mux)
	httpHandler = authMiddleware(cfgPtr, httpHandler)
	httpHandler = cors(cfgPtr, httpHandler)
	httpHandler = redirectToManagedTLS(ddns.Certificate, httpHandler)
	httpHandler = telegramWebProxyVhost(httpHandler)

	if authEnabled(cfg) {
		log.Infof("Web server authentication enabled")
	} else if cfg.System.WebServer.MCP.Enabled {
		log.Warnf("MCP server is reachable without authentication (no web_server username/password set)")
	}

	bindAddr := cfg.System.WebServer.BindAddress
	if bindAddr == "" {
		bindAddr = "0.0.0.0"
	}

	addr := net.JoinHostPort(bindAddr, strconv.Itoa(cfg.System.WebServer.Port))

	mc := metrics.GetMetricsCollector()

	var ownCert *utils.KeyPairFiles
	if cfg.System.WebServer.TLSCert != "" || cfg.System.WebServer.TLSKey != "" {
		err := cfg.ValidateWebServerTLS()
		if err == nil {
			ownCert, err = utils.LoadKeyPairFiles(cfg.System.WebServer.TLSCert, cfg.System.WebServer.TLSKey)
		}
		if err != nil {
			log.Errorf("Web server TLS is not usable, serving plain HTTP instead: %v", err)
			mc.Event(metrics.LevelError, metrics.EventWebTLSUnusable, map[string]string{"error": err.Error()}, fmt.Sprintf("Web server TLS is not usable, serving plain HTTP instead: %v", err))
		}
	}

	protocol := "http"
	if ownCert != nil {
		protocol = "https"
	}
	log.Infof("Starting web server on %s://%s", protocol, addr)

	srv := &stdhttp.Server{
		Addr:              addr,
		Handler:           httpHandler,
		ReadHeaderTimeout: 5 * time.Second,
		ErrorLog:          stdlog.New(errLogFilter{w: os.Stderr}, "", stdlog.LstdFlags),
		ConnContext:       authAtAccept(cfgPtr),
	}
	if ownCert != nil {
		srv.TLSConfig = &tls.Config{GetCertificate: webCertificate(ddns.Certificate, ownCert)}
	}

	ln, err := net.Listen("tcp", addr)
	if err != nil {
		log.Errorf("Web server error: %v", err)
		mc.Event(metrics.LevelError, metrics.EventWebFailed, map[string]string{"error": err.Error()}, fmt.Sprintf("Web server error: %v", err))
		return srv, api, nil
	}
	webListening.Store(true)
	loadSessions(cfg.ConfigPath)
	keepSessionsOf(cfg)
	handler.SetLoginChangedFunc(noteLoginChanged)

	go func() {
		var err error
		if ownCert != nil {
			err = srv.ServeTLS(ln, "", "")
		} else {
			err = srv.Serve(newSniffListener(ln, ddns.Certificate))
		}
		webListening.Store(false)

		if err != nil && err != stdhttp.ErrServerClosed {
			log.Errorf("Web server error: %v", err)
			mc.Event(metrics.LevelError, metrics.EventWebFailed, map[string]string{"error": err.Error()}, fmt.Sprintf("Web server error: %v", err))
		}
	}()

	return srv, api, nil
}

// registerWebSocketEndpoints registers all WebSocket handlers
func registerWebSocketEndpoints(mux *stdhttp.ServeMux) {
	mux.HandleFunc("/api/ws/logs", ws.HandleLogsWebSocket)
	mux.HandleFunc("/api/ws/metrics", ws.HandleMetricsWebSocket)
	mux.HandleFunc("/api/ws/discovery", ws.HandleDiscoveryWebSocket)
	mux.HandleFunc("/api/ws/connections", ws.HandleConnectionsWebSocket)
	log.Tracef("WebSocket endpoints registered: /api/ws/logs, /api/ws/metrics, /api/ws/discovery, /api/ws/connections")
}

// registerAPIEndpoints registers all REST API handlers
func registerAPIEndpoints(mux *stdhttp.ServeMux, cfgPtr *atomic.Pointer[config.Config]) *handler.API {

	api := handler.NewAPIHandler(cfgPtr)
	api.RegisterEndpoints(mux, cfgPtr)

	log.Tracef("REST API endpoints registered")
	return api
}

func LogWriter() io.Writer {
	return ws.LogWriter()
}

func Shutdown() {
	checkpointSessions()
	// Shutdown the log hub
	ws.Shutdown()
}
