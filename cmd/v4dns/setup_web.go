package main

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/dahraf/V4Dns/internal/profile"
	"github.com/dahraf/V4Dns/internal/provider"
	"github.com/dahraf/V4Dns/internal/system"
)

//go:embed setupui/*
var setupAssets embed.FS

type setupWebState struct {
	OS       string           `json:"os"`
	Systemd  int              `json:"systemd"`
	Settings setupSettings    `json:"settings"`
	Options  []resolvedOption `json:"options"`
}

type setupReview struct {
	ID      string `json:"id"`
	Config  string `json:"config"`
	Current string `json:"current"`
	Notice  string `json:"notice"`
}

type setupWebSession struct {
	host   string
	token  string
	state  setupWebState
	review func(context.Context, setupSettings) (browserSetupPlan, error)
	apply  func(browserSetupPlan) error
	close  context.CancelFunc

	mu     sync.Mutex
	busy   bool
	planID string
	plan   browserSetupPlan
}

func serveSetup(snapshot system.Snapshot, p profile.DNSProfile, ipv6 string, port int) error {
	if port < 1024 || port > 65535 {
		return errors.New("setup web port must be between 1024 and 65535")
	}
	ctx, signalDone := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer signalDone()
	ctx, closeSession := context.WithTimeout(ctx, 15*time.Minute)
	defer closeSession()

	version, err := detectSystemdVersion(ctx)
	if err != nil {
		return err
	}
	listener, err := net.Listen("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		return fmt.Errorf("listen on local setup port: %w", err)
	}
	defer listener.Close()
	token, err := setupToken()
	if err != nil {
		return err
	}
	initial := setupSettings{
		IPv6: ipv6, DNSv4: strings.Join(p.IPv4, ", "), DNSv6: strings.Join(p.IPv6, ", "),
		DNSOverTLS: "yes", DNSSEC: "yes", Fallback: "none", Advanced: map[string]string{},
	}
	checkCtx, stop := context.WithTimeout(ctx, 5*time.Second)
	if current, err := inspectSetup(checkCtx); err == nil && current != "" {
		if security, err := provider.ResolvedSecurityStatus(checkCtx); err == nil {
			initial = existingBrowserSettings(current, security)
		}
	}
	stop()
	session := &setupWebSession{
		host: listener.Addr().String(), token: token, close: closeSession,
		state: setupWebState{
			OS: valueOr(snapshot.OSName, "Linux"), Systemd: version, Options: resolvedOptions,
			Settings: initial,
		},
		review: func(ctx context.Context, form setupSettings) (browserSetupPlan, error) {
			return makeBrowserSetupPlan(ctx, snapshot, version, form)
		},
		apply: func(plan browserSetupPlan) error {
			actual, err := setupHost()
			if err != nil {
				return err
			}
			if actual.ResolvConfTarget != snapshot.ResolvConfTarget {
				return errors.New("the resolver symlink changed; restart browser setup")
			}
			// A browser disconnect must not interrupt a resolver transaction.
			return commitSetup(context.Background(), plan.current, provider.ApplyOptions{
				Config: plan.config, Security: &plan.security,
			})
		},
	}
	server := &http.Server{
		Handler: session, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second,
		WriteTimeout: 65 * time.Second, IdleTimeout: 30 * time.Second,
	}
	fmt.Printf("Temporary V4Dns setup, available for 15 minutes.\nSSH port forward: -L %d:127.0.0.1:%d\n", port, port)
	fmt.Printf("Open in your local browser: http://%s/#%s\n", session.host, token)
	served := make(chan error, 1)
	go func() { served <- server.Serve(listener) }()
	select {
	case err := <-served:
		return err
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 55*time.Second)
		defer cancel()
		return server.Shutdown(shutdown)
	}
}

func detectSystemdVersion(ctx context.Context) (int, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "systemctl", "--version").Output()
	if err != nil {
		return 0, fmt.Errorf("read systemd version: %w", err)
	}
	fields := strings.Fields(string(out))
	if len(fields) >= 2 && fields[0] == "systemd" {
		if version, err := strconv.Atoi(strings.SplitN(fields[1], ".", 2)[0]); err == nil {
			return version, nil
		}
	}
	return 0, errors.New("could not identify the systemd version")
}

func setupToken() (string, error) {
	var token [32]byte
	if _, err := rand.Read(token[:]); err != nil {
		return "", fmt.Errorf("generate setup session token: %w", err)
	}
	return hex.EncodeToString(token[:]), nil
}

func (s *setupWebSession) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; connect-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if r.Host != s.host {
		http.Error(w, "invalid setup host", http.StatusForbidden)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/api/") {
		if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+s.token)) != 1 {
			writeSetupError(w, http.StatusUnauthorized, errors.New("open the private setup URL printed on the server"))
			return
		}
		if r.Method == http.MethodPost && r.Header.Get("Origin") != "http://"+s.host {
			writeSetupError(w, http.StatusForbidden, errors.New("invalid setup origin"))
			return
		}
		s.serveAPI(w, r)
		return
	}
	var name, contentType string
	switch r.URL.Path {
	case "/":
		name, contentType = "index.html", "text/html; charset=utf-8"
	case "/setup.css":
		name, contentType = "setup.css", "text/css; charset=utf-8"
	case "/setup.js":
		name, contentType = "setup.js", "text/javascript; charset=utf-8"
	default:
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	body, err := setupAssets.ReadFile("setupui/" + name)
	if err != nil {
		http.Error(w, "setup page unavailable", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", contentType)
	_, _ = w.Write(body)
}

func (s *setupWebSession) serveAPI(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/api/state":
		writeSetupJSON(w, http.StatusOK, s.state)
	case r.Method == http.MethodPost && r.URL.Path == "/api/review":
		var form setupSettings
		if err := decodeSetupJSON(w, r, &form); err != nil {
			writeSetupError(w, http.StatusBadRequest, err)
			return
		}
		s.handleReview(w, r, form)
	case r.Method == http.MethodPost && r.URL.Path == "/api/apply":
		var request struct {
			ID string `json:"id"`
		}
		if err := decodeSetupJSON(w, r, &request); err != nil {
			writeSetupError(w, http.StatusBadRequest, err)
			return
		}
		s.handleApply(w, request.ID)
	case r.Method == http.MethodPost && r.URL.Path == "/api/close":
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.busy {
			writeSetupError(w, http.StatusConflict, errors.New("wait for the active setup operation"))
			return
		}
		writeSetupJSON(w, http.StatusOK, map[string]bool{"closed": true})
		s.close()
	default:
		writeSetupError(w, http.StatusNotFound, errors.New("unknown setup endpoint"))
	}
}

func (s *setupWebSession) handleReview(w http.ResponseWriter, r *http.Request, form setupSettings) {
	s.mu.Lock()
	if s.busy {
		s.mu.Unlock()
		writeSetupError(w, http.StatusConflict, errors.New("wait for the active setup operation"))
		return
	}
	s.busy = true
	s.planID = ""
	s.mu.Unlock()

	ctx, cancel := context.WithTimeout(r.Context(), 35*time.Second)
	defer cancel()
	plan, err := s.review(ctx, form)
	var id string
	if err == nil {
		id, err = setupToken()
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.busy = false
	if err != nil {
		writeSetupError(w, http.StatusUnprocessableEntity, err)
		return
	}
	s.plan, s.planID = plan, id
	writeSetupJSON(w, http.StatusOK, setupReview{ID: id, Config: plan.config, Current: plan.current, Notice: plan.notice})
}

func (s *setupWebSession) handleApply(w http.ResponseWriter, id string) {
	s.mu.Lock()
	if s.busy || s.planID == "" || s.planID != id {
		s.mu.Unlock()
		writeSetupError(w, http.StatusConflict, errors.New("review the current settings before applying"))
		return
	}
	s.busy = true
	plan := s.plan
	s.planID = ""
	s.mu.Unlock()

	err := s.apply(plan)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.busy = false
	if err != nil {
		writeSetupError(w, http.StatusUnprocessableEntity, err)
		return
	}
	writeSetupJSON(w, http.StatusOK, map[string]bool{"applied": true})
}

func decodeSetupJSON(w http.ResponseWriter, r *http.Request, value any) error {
	contentType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || contentType != "application/json" {
		return errors.New("setup requests require application/json")
	}
	reader := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<10))
	reader.DisallowUnknownFields()
	if err := reader.Decode(value); err != nil {
		return fmt.Errorf("invalid setup request: %w", err)
	}
	if err := reader.Decode(new(json.RawMessage)); !errors.Is(err, io.EOF) {
		return errors.New("invalid trailing data in setup request")
	}
	return nil
}

func writeSetupError(w http.ResponseWriter, status int, err error) {
	writeSetupJSON(w, status, map[string]string{"error": err.Error()})
}

func writeSetupJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
