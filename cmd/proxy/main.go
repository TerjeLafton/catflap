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
		host := strings.Split(r.Host, ":")[0]

		for _, route := range currentCfg.Routes {
			if slices.Contains(route.Hostnames, host) {
				target, err := url.Parse(fmt.Sprintf("http://%s.%s.svc:%d", route.BackendRef.Name, route.BackendRef.Namespace, route.BackendRef.Port))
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
				slog.Info("proxying request", "host", host, "path", r.URL.Path, "backend", target.Host)
				proxy.ServeHTTP(w, r)
				return
			}
		}

		slog.Info("no route matched", "host", host, "path", r.URL.Path)
		http.NotFound(w, r)
	})

	slog.Info("starting proxy", "addr", ":8080")
	if err := http.ListenAndServe(":8080", nil); err != nil {
		slog.Error("server failed", "error", err)
		os.Exit(1)
	}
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
