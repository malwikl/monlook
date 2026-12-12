package main

import (
	"bytes"
	"context"
	"embed"
	"errors"
	"flag"
	"fmt"
	"html/template"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
)

const pollInterval = time.Minute

//go:embed web/*
var assets embed.FS

var pages = template.Must(template.New("pages").Funcs(template.FuncMap{
	"stamp": timestamp,
	"lower": strings.ToLower,
	"percent": func(n *float64) string {
		if n == nil || *n < 0 {
			return "—"
		}
		return fmt.Sprintf("%.1f%%", *n)
	},
	"resourceMetric": func(name string, value *float64) metric { return metric{name, value} },
	"available":      func(n *float64) bool { return n != nil && *n >= 0 },
	"milliseconds":   func(n *float64) string { return fmt.Sprintf("%.1f ms", *n*1000) },
}).ParseFS(assets, "web/*.html"))

type metric struct {
	Name  string
	Value *float64
}

type snapshot struct {
	Report       *report
	LastSuccess  time.Time
	Error        string
	HistoryError bool
}

type group struct {
	ID, Name                         string
	Checks                           []check
	Rating                           string
	HasChecks                        bool
	OK, Alerts, Pending, Unmonitored int
}

func (g group) RatedCount() int { return g.OK + g.Alerts }

func (g group) Filesystems() []filesystemView {
	var items []filesystemView
	for _, c := range g.Checks {
		if item, ok := c.filesystem(); ok {
			items = append(items, item)
		}
	}
	return items
}

var monitoringAreas = []group{
	{ID: "system", Name: "Server status"},
	{ID: "resources", Name: "CPU, RAM & swap"},
	{ID: "disk", Name: "Disk utilization"},
	{ID: "services", Name: "Services"},
	{ID: "certificates", Name: "Certificates"},
	{ID: "updates", Name: "System updates"},
	{ID: "backups", Name: "Backups"},
}

type hostView struct {
	ID, Name string
	snapshot
	Groups         []group
	Recent         []change
	RecentError    bool
	ShowBack       bool
	CPU, RAM, Swap *float64
	State          string
	OK             int
	Alerts         int
	Pending        int
	Unmonitored    int
}

type view struct {
	Hosts                       []hostView
	Host                        *hostView
	Area                        *group
	Rows                        []change
	Page, Instance, Subject     string
	RefreshURL, HistoryQuery    string
	FilterSubject, HistoryError bool
}

type app struct {
	cfg           config
	history       *history
	client        *http.Client
	socketClients map[string]*http.Client
	mu            sync.RWMutex
	state         map[string]snapshot
}

func (a *app) collect(ctx context.Context) {
	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()
	for {
		var batch sync.WaitGroup
		for _, e := range a.cfg.Instances {
			batch.Add(1)
			go func() {
				defer batch.Done()
				a.refresh(ctx, e)
			}()
		}
		batch.Wait()
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (a *app) refresh(ctx context.Context, e endpoint) {
	client := a.client
	if socketClient := a.socketClients[e.ID]; socketClient != nil {
		client = socketClient
	}
	r, pollErr := poll(ctx, client, e)
	if ctx.Err() != nil {
		return
	}

	at := time.Now()
	dbErr := a.history.record(e.ID, at, r, pollErr)
	if dbErr != nil {
		log.Printf("record history for %s: %v", e.ID, dbErr)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	s := a.state[e.ID]
	s.HistoryError = dbErr != nil
	s.Error = ""
	if pollErr == nil {
		s.LastSuccess = at
		s.Report = r
	} else {
		s.Error = pollErr.Error()
	}
	a.state[e.ID] = s
}

func (a *app) hosts() []hostView {
	a.mu.RLock()
	defer a.mu.RUnlock()
	result := make([]hostView, 0, len(a.cfg.Instances))
	for _, e := range a.cfg.Instances {
		host := hostView{ID: e.ID, Name: e.Name, snapshot: a.state[e.ID], State: "Waiting"}
		if host.Error != "" {
			host.State = "Unavailable"
		} else if host.Report != nil {
			host.State = "Reachable"
		}
		host.Groups = append([]group(nil), monitoringAreas...)
		if host.Report != nil {
			for _, c := range host.Report.Checks {
				for i := range host.Groups {
					area := &host.Groups[i]
					if area.ID == c.Category() {
						area.Checks = append(area.Checks, c)
						break
					}
				}
				if c.System != nil {
					if host.CPU == nil {
						host.CPU = c.CPUUsage()
					}
					if host.RAM == nil && c.System.Memory != nil {
						host.RAM = c.System.Memory.Percent
					}
					if host.Swap == nil && c.System.Swap != nil {
						host.Swap = c.System.Swap.Percent
					}
				}
			}
		}
		for i := range host.Groups {
			area := &host.Groups[i]
			checks := area.Checks
			if area.ID == "resources" {
				// Monit's system checks supply both the resource metrics and their alert state.
				checks = host.Groups[0].Checks
			}
			area.HasChecks = len(checks) > 0
			critical := false
			for _, c := range checks {
				switch c.State().Label {
				case "OK":
					area.OK++
				case "Unmonitored":
					area.Unmonitored++
				case "Waiting", "Initializing":
					area.Pending++
				case "Error":
					critical = true
					area.Alerts++
				default:
					area.Alerts++
				}
			}
			switch {
			case host.State == "Unavailable":
				area.Rating = "Unavailable"
			case host.State == "Waiting":
				area.Rating = "Pending"
			case !area.HasChecks:
				area.Rating = "No checks"
			case area.RatedCount() == 0:
				area.Rating = ""
			case critical:
				area.Rating = "Critical"
			case area.Alerts > 0:
				area.Rating = "Warning"
			case area.ID == "resources" && (host.CPU == nil || host.RAM == nil || host.Swap == nil):
				area.Rating = "Incomplete"
			default:
				area.Rating = "Healthy"
			}
			if area.ID != "resources" {
				host.OK += area.OK
				host.Alerts += area.Alerts
				host.Pending += area.Pending
				host.Unmonitored += area.Unmonitored
			}
		}
		result = append(result, host)
	}
	return result
}

func (a *app) page(w http.ResponseWriter, r *http.Request) {
	page := strings.TrimPrefix(r.URL.Path, "/")
	if page == "" {
		page = "overview"
	}
	v := view{Hosts: a.hosts(), Page: page, RefreshURL: r.URL.RequestURI()}
	status := http.StatusOK
	query := r.URL.Query()
	switch page {
	case "overview":
		for i := range v.Hosts {
			host := &v.Hosts[i]
			recent, err := a.history.listLimit(host.ID, "", false, false, 3)
			if err == nil && len(recent) == 0 {
				recent, err = a.history.listLimit(host.ID, "", true, true, 1)
			}
			if err != nil {
				log.Printf("read recent history for %s: %v", host.ID, err)
				host.RecentError = true
			}
			host.Recent = recent
		}
	case "server":
		for i := range v.Hosts {
			host := &v.Hosts[i]
			if host.ID == query.Get("instance") {
				v.Host = host
				host.ShowBack = true
				for j := range host.Groups {
					if host.Groups[j].ID == query.Get("area") {
						v.Area = &host.Groups[j]
						slices.SortStableFunc(v.Area.Checks, func(a, b check) int {
							return a.Priority() - b.Priority()
						})
						break
					}
				}
				break
			}
		}
		if v.Area == nil {
			http.NotFound(w, r)
			return
		}
	default:
		v.Instance = query.Get("instance")
		v.Subject = query.Get("check")
		v.FilterSubject = query.Has("check")
		filters := url.Values{}
		if v.Instance != "" {
			filters.Set("instance", v.Instance)
		}
		if v.FilterSubject {
			filters.Set("check", v.Subject)
		}
		if encoded := filters.Encode(); encoded != "" {
			v.HistoryQuery = "?" + encoded
		}
		var err error
		v.Rows, err = a.history.list(v.Instance, v.Subject, v.FilterSubject, page == "history")
		if err != nil {
			log.Printf("read history: %v", err)
			v.HistoryError = true
			status = http.StatusServiceUnavailable
		}
	}
	var html bytes.Buffer
	if err := pages.ExecuteTemplate(&html, "layout", v); err != nil {
		log.Printf("render dashboard: %v", err)
		http.Error(w, "Could not render the dashboard", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'self'; script-src 'self'; manifest-src 'self'; img-src 'self'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'")
	w.WriteHeader(status)
	html.WriteTo(w)
}

func (a *app) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", a.page)
	mux.HandleFunc("GET /events", a.page)
	mux.HandleFunc("GET /history", a.page)
	mux.HandleFunc("GET /server", a.page)
	for name, contentType := range map[string]string{
		"style.css":            "text/css",
		"refresh.js":           "text/javascript",
		"theme.js":             "text/javascript",
		"manifest.webmanifest": "application/manifest+json",
		"icon-192.png":         "image/png",
		"icon-512.png":         "image/png",
	} {
		data, err := assets.ReadFile("web/" + name)
		if err != nil {
			panic(err)
		}
		mux.HandleFunc("GET /"+name, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", contentType+"; charset=utf-8")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			w.Write(data)
		})
	}
	return mux
}

func newPollClients(instances []endpoint) (*http.Client, map[string]*http.Client) {
	shared := &http.Client{
		Timeout: 12 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	sockets := make(map[string]*http.Client)
	for _, e := range instances {
		if e.UnixSocket == "" {
			continue
		}
		dialer := &net.Dialer{}
		client := *shared
		client.Transport = &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return dialer.DialContext(ctx, "unix", e.UnixSocket)
			},
			IdleConnTimeout: 90 * time.Second,
		}
		sockets[e.ID] = &client
	}
	return shared, sockets
}

func run() error {
	path := flag.String("config", "config.yaml", "path to YAML configuration")
	flag.Parse()
	cfg, err := readConfig(*path)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(cfg.Database), 0750); err != nil {
		return err
	}
	h, err := openHistory(cfg.Database)
	if err != nil {
		return err
	}
	defer h.close()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	client, socketClients := newPollClients(cfg.Instances)
	for _, socketClient := range socketClients {
		defer socketClient.CloseIdleConnections()
	}
	a := &app{cfg: cfg, history: h, state: map[string]snapshot{}, client: client, socketClients: socketClients}
	server := &http.Server{Addr: cfg.Listen, Handler: a.routes(), ReadHeaderTimeout: 5 * time.Second, WriteTimeout: 15 * time.Second}
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		a.collect(ctx)
	}()
	serverError := make(chan error, 1)
	go func() { serverError <- server.ListenAndServe() }()
	log.Printf("monlook listening on %s", cfg.Listen)
	select {
	case err = <-serverError:
		stop()
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		err = server.Shutdown(shutdown)
		if err != nil {
			server.Close()
		} else if listenErr := <-serverError; !errors.Is(listenErr, http.ErrServerClosed) {
			err = listenErr
		}
	}
	<-finished
	return err
}

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}
