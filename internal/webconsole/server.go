package webconsole

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"io/fs"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"
)

//go:embed assets/*
var assets embed.FS

type Server struct {
	listener net.Listener
	server   *http.Server
	done     chan error
}

func NewHandler(state *State, expectedHost string) http.Handler {
	root, _ := fs.Sub(assets, "assets")
	files := http.FileServer(http.FS(root))
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/snapshot", func(w http.ResponseWriter, r *http.Request) {
		if !validRequest(r, expectedHost) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_ = json.NewEncoder(w).Encode(state.Snapshot())
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if !validRequest(r, expectedHost) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if r.URL.Path != "/" && !strings.HasPrefix(r.URL.Path, "/assets/") {
			http.NotFound(w, r)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/assets/") {
			r.URL.Path = strings.TrimPrefix(r.URL.Path, "/assets")
		}
		files.ServeHTTP(w, r)
	})
	return securityHeaders(expectedHost, mux)
}

func validRequest(r *http.Request, expectedHost string) bool {
	if r.Host != expectedHost {
		return false
	}
	if origin := r.Header.Get("Origin"); origin != "" {
		parsed, err := url.Parse(origin)
		if err != nil || parsed.Scheme != "http" || parsed.Host != expectedHost || parsed.User != nil || parsed.Path != "" && parsed.Path != "/" || parsed.RawQuery != "" || parsed.Fragment != "" {
			return false
		}
	}
	return true
}

func securityHeaders(expectedHost string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store, no-cache, must-revalidate, private")
		w.Header().Set("Pragma", "no-cache")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data:; connect-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'")
		next.ServeHTTP(w, r)
	})
}

func Listen(state *State, bindIP string) (*Server, error) {
	if err := ValidateBindIP(bindIP); err != nil {
		return nil, errors.New("web console bind address must be an RFC1918 IPv4 address")
	}
	address := "127.0.0.1:0"
	if bindIP != "" {
		address = net.JoinHostPort(bindIP, "0")
	}
	listener, err := net.Listen("tcp4", address)
	if err != nil {
		return nil, err
	}
	return serveListener(state, listener), nil
}

func ValidateBindIP(bindIP string) error {
	if bindIP == "" {
		return nil
	}
	ip, err := netip.ParseAddr(bindIP)
	if err != nil || !ip.Is4() || !ip.IsPrivate() {
		return errors.New("not a private RFC1918 IPv4 address")
	}
	return nil
}

func serveListener(state *State, listener net.Listener) *Server {
	address := listener.Addr().String()
	server := &http.Server{Handler: NewHandler(state, address), ReadHeaderTimeout: 3 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 8 << 10}
	result := &Server{listener: listener, server: server, done: make(chan error, 1)}
	go func() {
		err := server.Serve(listener)
		if errors.Is(err, http.ErrServerClosed) {
			err = nil
		}
		result.done <- err
	}()
	return result
}

func (s *Server) URL() string        { return "http://" + s.listener.Addr().String() + "/" }
func (s *Server) Done() <-chan error { return s.done }

func (s *Server) Close(ctx context.Context) error {
	err := s.server.Shutdown(ctx)
	if err != nil {
		_ = s.server.Close()
	}
	return errors.Join(err, ctx.Err())
}
