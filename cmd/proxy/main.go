package main

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync/atomic"

	"github.com/fsnotify/fsnotify"

	"github.com/terjelafton/catflap/internal/config"
)

const configPath = "/etc/catflap/config.json"

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	slog.SetDefault(logger)

	var cfg atomic.Pointer[config.Config]

	initial, err := loadConfig()
	if err != nil {
		slog.Warn("no initial config, starting with empty config", "error", err)
		initial = &config.Config{}
	}
	cfg.Store(initial)

	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		slog.Error("failed to create watcher", "error", err)
		os.Exit(1)
	}
	defer watcher.Close()

	go func() {
		for event := range watcher.Events {
			if event.Has(fsnotify.Create) || event.Has(fsnotify.Write) {
				updated, err := loadConfig()
				if err != nil {
					slog.Error("failed to reload config", "error", err)
					continue
				}
				cfg.Store(updated)
				slog.Info("config reloaded")
			}
		}
	}()

	if err := watcher.Add("/etc/catflap"); err != nil {
		slog.Error("failed to watch config directory", "error", err)
		os.Exit(1)
	}

	http.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		currentCfg := cfg.Load()

		backend, ok := findBackend(currentCfg, r)
		if !ok {
			http.NotFound(w, r)
			return
		}

		target, err := url.Parse(fmt.Sprintf("http://%s.%s.svc:%d", backend.Name, backend.Namespace, backend.Port))
		if err != nil {
			slog.Error("failed to parse backend URL", "error", err)
			http.Error(w, "bad gateway", http.StatusBadGateway)
			return
		}

		proxy := &httputil.ReverseProxy{
			Director: func(req *http.Request) {
				req.URL.Scheme = target.Scheme
				req.URL.Host = target.Host
				req.Host = target.Host
			},
		}
		proxy.ServeHTTP(w, r)
	})

	slog.Info("starting proxy", "addr", ":8080")
	if err := http.ListenAndServe(":8080", nil); err != nil {
		slog.Error("server failed", "error", err)
		os.Exit(1)
	}
}

func findBackend(cfg *config.Config, r *http.Request) (config.BackendRef, bool) {
	host := strings.Split(r.Host, ":")[0]

	for _, route := range cfg.Routes {
		if len(route.Hostnames) > 0 && !matchesHostname(host, route.Hostnames) {
			continue
		}

		for _, rule := range route.Rules {
			if matchesRule(r, rule) && len(rule.BackendRefs) > 0 {
				return rule.BackendRefs[0], true
			}
		}
	}

	return config.BackendRef{}, false
}

func matchesHostname(host string, hostnames []string) bool {
	return slices.Contains(hostnames, host)
}

func matchesRule(r *http.Request, rule config.Rule) bool {
	if len(rule.Matches) == 0 {
		return true
	}

	for _, match := range rule.Matches {
		if match.Method != "" && match.Method != r.Method {
			continue
		}
		if match.Path != nil {
			switch match.Path.Type {
			case "PathPrefix":
				if !strings.HasPrefix(r.URL.Path, match.Path.Value) {
					continue
				}
			case "Exact":
				if r.URL.Path != match.Path.Value {
					continue
				}
			}
		}
		return true
	}

	return false
}

func loadConfig() (*config.Config, error) {
	configRaw, err := os.ReadFile(configPath)
	if err != nil {
		return nil, err
	}

	var config config.Config
	if err := json.Unmarshal(configRaw, &config); err != nil {
		return nil, err
	}

	return &config, nil
}
