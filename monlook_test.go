package main

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestUnixSocketAndTCP(t *testing.T) {
	dir, err := os.MkdirTemp("", "monlook-socket-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	socket := filepath.Join(dir, "monit.sock")
	t.Setenv("MONLOOK_TEST_PASSWORD", "socket test password")
	socketHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, password, ok := r.BasicAuth()
		if !ok || user != "reader" || password != "socket test password" ||
			r.Method != http.MethodGet || r.Host != "localhost" ||
			r.URL.RequestURI() != "/_status2?format=xml&level=full" {
			t.Errorf("unexpected Unix socket request: %s %s host %q, auth user %q", r.Method, r.URL, r.Host, user)
			http.Error(w, "unexpected request", http.StatusBadRequest)
			return
		}
		io.WriteString(w, sample)
	})
	tcp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, strings.Replace(sample, "<localhostname>lab", "<localhostname>tcp", 1))
	}))
	defer tcp.Close()
	configPath := filepath.Join(dir, "config.yaml")
	configText := "instances:\n  - id: socket\n    unix_socket: " + socket +
		"\n    username: reader\n    password_env: MONLOOK_TEST_PASSWORD\n  - id: tcp\n    url: " + tcp.URL + "\n"
	if err := os.WriteFile(configPath, []byte(configText), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := readConfig(configPath)
	if err != nil {
		t.Fatal(err)
	}
	h, err := openHistory(filepath.Join(dir, "history.db"), 0)
	if err != nil {
		t.Fatal(err)
	}
	defer h.close()
	client, socketClients := newPollClients(cfg.Instances)
	defer socketClients["socket"].CloseIdleConnections()
	a := &app{cfg: cfg, history: h, client: client, socketClients: socketClients, state: map[string]snapshot{}}
	refresh := func(socketAvailable bool) {
		t.Helper()
		for _, e := range cfg.Instances {
			a.refresh(context.Background(), e)
			s := a.state[e.ID]
			if e.ID == "socket" && !socketAvailable {
				if s.Error == "" {
					t.Fatal("expected a poll error with no socket")
				}
				continue
			}
			wantHost := e.ID
			if e.ID == "socket" {
				wantHost = "lab"
			}
			if s.Error != "" || s.Report == nil || s.Report.Host != wantHost || len(s.Report.Checks) != 7 {
				t.Fatalf("%s: unexpected snapshot %+v", e.ID, s)
			}
		}
	}
	startSocket := func() *http.Server {
		t.Helper()
		listener, err := net.Listen("unix", socket)
		if err != nil {
			t.Fatal(err)
		}
		server := &http.Server{Handler: socketHandler}
		go server.Serve(listener)
		t.Cleanup(func() { server.Close() })
		return server
	}

	refresh(false)
	first := startSocket()
	refresh(true)
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	refresh(false)
	startSocket()
	refresh(true)
}

func TestInvalidUnixSocketConfig(t *testing.T) {
	for _, tc := range []struct {
		name, fields, want string
	}{
		{"both", "    url: http://localhost\n    unix_socket: /run/monit.sock\n", "exactly one"},
		{"neither", "", "exactly one"},
		{"relative socket", "    unix_socket: run/monit.sock\n", "absolute"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.yaml")
			if err := os.WriteFile(path, []byte("instances:\n  - id: local\n"+tc.fields), 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := readConfig(path); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("readConfig error = %v, want %q", err, tc.want)
			}
		})
	}
}

const sample = `<?xml version="1.0" encoding="ISO-8859-1"?>
<monit><server><localhostname>lab</localhostname><version>5.34.3</version></server>
<platform><name>Linux</name><cpu>8</cpu></platform>
<service type="5"><name>system</name><status>0</status><monitor>1</monitor>
<system><cpu><user>7.5</user><system>1.5</system></cpu><memory><percent>20</percent></memory>
<swap><percent>0</percent></swap></system></service>
<service type="0"><name>root</name><status>0</status><monitor>1</monitor>
<block><percent>54.1</percent></block><inode><percent>6</percent></inode></service>
<service type="7"><name>filesystem-storage</name><status>0</status><monitor>1</monitor>
<program><output><![CDATA[filesystem-storage: OK — /mnt/Storage (/dev/test): mounted rw; space 65.5% used; inodes 3.2% used]]></output></program></service>
<service type="7"><name>apt-updates</name><status>0</status><monitor>1</monitor>
<program><output><![CDATA[No updates]]></output></program></service>
<service type="4"><name>web &amp; mail</name><status>0</status><monitor>1</monitor>
<port><hostname>example.test</hostname><portnumber>443</portnumber><protocol>HTTP</protocol>
<type>TCPSSL</type><responsetime>0.010000</responsetime><certificate><valid>4</valid></certificate></port></service>
<service type="7"><name>host-security-updates</name><status>0</status><monitor>1</monitor>
<program><status>0</status><output><![CDATA[1 pending · <script> — reboot suggested]]></output></program></service>
<service type="2"><name>backup-marker</name><status>0</status><monitor>1</monitor>
<timestamps><modify>1700000000</modify></timestamps></service></monit>`

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestNativeXMLDashboardAndHistory(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	configText := `listen: "127.0.0.1:8080"
instances:
  - id: lab
    name: Lab host
    url: https://monit.example.test
    username: reader
    password_env: MONLOOK_TEST_PASSWORD
`
	t.Setenv("MONLOOK_TEST_PASSWORD", "test password")
	if err := os.WriteFile(path, []byte(configText), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := readConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	db := filepath.Join(dir, "history.db")
	h, err := openHistory(db, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { h.close() })

	response := strings.ReplaceAll(sample, "·", "\xb7")
	code := http.StatusOK
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		user, password, ok := r.BasicAuth()
		if r.Method != "GET" || r.URL.RequestURI() != "/_status2?format=xml&level=full" ||
			!ok || user != "reader" || password != "test password" {
			t.Fatalf("unexpected Monit request %s %s", r.Method, r.URL)
		}
		return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(response))}, nil
	})}
	a := &app{cfg: cfg, history: h, client: client, state: map[string]snapshot{}}
	handler := a.routes()
	assertPage := func(path string, expected ...string) string {
		t.Helper()
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		if w.Code != http.StatusOK {
			t.Fatalf("%s returned %d: %s", path, w.Code, w.Body)
		}
		for _, want := range expected {
			if !strings.Contains(w.Body.String(), want) {
				t.Errorf("%s missing %q in %s", path, want, w.Body)
			}
		}
		return w.Body.String()
	}
	refresh := func() { a.refresh(context.Background(), cfg.Instances[0]) }
	refresh()
	overview := assertPage("/", "Lab host", "9.0%", "20.0%", "0.0%", "Backups", "Server status", "CPU, RAM &amp; swap",
		"Disk utilization", "System updates", "Recent status history", "Monit connection", ">Healthy<",
		`href="/server?instance=lab&amp;area=certificates"`, `src="/theme.js"`, `class="icon-button" href="/" aria-label="Refresh page"`)
	for _, detail := range []string{"54.1%", "Program output", "web%20%26%20mail", "<meter ", `href="/server?instance=lab&amp;area=services"`} {
		if strings.Contains(overview, detail) {
			t.Errorf("overview exposed detail %q", detail)
		}
	}
	disk := assertPage("/server?instance=lab&area=disk", "Filesystem usage", `value="54.1"`, `value="65.5"`, "/mnt/Storage",
		`action="/#host-lab"`, `aria-label="Back to server overview"`,
		`href="/server?instance=lab&amp;area=disk" aria-label="Refresh page"`)
	if strings.Contains(disk, `href="/server?instance=lab&amp;area=services"`) {
		t.Fatal("category navigation includes Services with no checks")
	}
	header := strings.Index(disk, `<header class="host-header">`)
	back := strings.Index(disk, `aria-label="Back to server overview"`)
	name := strings.Index(disk, "<h2>Lab host</h2>")
	if header < 0 || back <= header || name <= back || strings.Contains(overview, "Back to server overview") {
		t.Fatal("back button must appear beside the server name on detail pages only")
	}
	assertPage("/server?instance=lab&area=certificates", "4 days", "web%20%26%20mail")
	updates := assertPage("/server?instance=lab&area=updates", "1 pending · &lt;script&gt; — reboot suggested", "data-preview", "rating-healthy")
	if strings.Contains(updates, "Exit code") || strings.Contains(updates, ">Program<") {
		t.Fatal("detail includes unnecessary program metadata")
	}
	assertPage("/server?instance=lab&area=resources", `value="9"`)
	assertPage("/server?instance=lab&area=services", "Monit returned no checks for this area.")
	assertPage("/events", "No changes recorded")
	assertPage("/history?instance=lab&check=system", "Ongoing", ">OK<", `href="/events?check=system&amp;instance=lab"`)

	failedProgram := strings.Replace(response, "host-security-updates</name><status>0", "host-security-updates</name><status>8192", 1)
	response = failedProgram
	refresh()
	refresh()
	assertPage("/events?instance=lab&check=host-security-updates", ">Error<", "0x2000")
	assertPage("/", ">Critical<", ">host-security-updates<")
	updates = assertPage("/server?instance=lab&area=updates", "rating-critical", `class="check check-attention"`)
	failed := strings.Index(updates, ">host-security-updates<")
	healthy := strings.Index(updates, ">apt-updates<")
	if failed < 0 || healthy < failed || strings.Contains(updates[failed:healthy], "data-preview") {
		t.Fatal("check needing attention must come first with its full output visible")
	}
	rows, err := h.list("lab", "host-security-updates", true, true)
	if err != nil || len(rows) != 2 || rows[0].After != "Error" || rows[1].After != "OK" || rows[1].Until == "" {
		t.Fatalf("unexpected intervals %+v, %v", rows, err)
	}

	code = http.StatusServiceUnavailable
	refresh()
	assertPage("/", "Showing the last successful response", ">Unavailable<")
	assertPage("/server?instance=lab&area=disk", "Filesystem usage", `value="54.1"`, `value="65.5"`, "/mnt/Storage",
		`action="/#host-lab"`, `aria-label="Back to server overview"`,
		`href="/server?instance=lab&amp;area=disk" aria-label="Refresh page"`)
	assertPage("/history?instance=lab&check=", "Monit connection", ">Unavailable<")
	h.close()
	h, err = openHistory(db, 0)
	if err != nil {
		t.Fatal(err)
	}
	a.history = h
	code = http.StatusOK
	response = strings.ReplaceAll(sample, "·", "\xb7")
	refresh()
	assertPage("/events?instance=lab&check=host-security-updates", ">Error<", ">OK<")
	assertPage("/events?instance=lab&check=", ">Unavailable<", ">Reachable<")

	response = `<monit>
<service type="3"><name>stopped</name><status>0</status><monitor>0</monitor></service>
<service type="3"><name>starting</name><status>16</status><status_hint>16</status_hint><monitor>2</monitor></service>
<service type="3"><name>queued</name><status>8192</status><monitor>5</monitor></service>
<service type="3"><name>healthy</name><status>0</status></service>
</monit>`
	refresh()
	assertPage("/", `class="area-link rating-critical" href="/server?instance=lab&amp;area=services"`,
		"2 of 4 rated checks OK · 2 with alerts")
	detail := assertPage("/server?instance=lab&area=services", ">OK<", ">Changed<", ">Error<", "0x2000")
	for _, label := range []string{"Unmonitored", "Initializing", "Waiting"} {
		if strings.Contains(detail, ">"+label+"<") {
			t.Errorf("dashboard shows Monit monitoring state %q", label)
		}
	}
	response = strings.Replace(response, "<monitor>5</monitor>", "<monitor>1</monitor>", 1)
	refresh()
	rows, err = h.list("lab", "queued", true, true)
	if err != nil || len(rows) != 1 || rows[0].After != "Error" {
		t.Fatalf("monitoring state changed status history: %+v, %v", rows, err)
	}

	response = strings.Replace(sample, "<service ", "<services><service ", 1)
	response = strings.Replace(response, "</monit>", `</services><servicegroups>
<servicegroup name="Storage"><service>root</service><service>filesystem-storage</service></servicegroup>
<servicegroup name="Public"><service><![CDATA[web & mail]]></service><service>root</service></servicegroup>
</servicegroups></monit>`, 1)
	refresh()
	overview = assertPage("/", "<strong>7</strong> OK", "Storage", "Public", "Ungrouped",
		`<input type="checkbox" data-show-ungrouped>`, `data-ungrouped hidden class="area-link`,
		`href="/server?instance=lab&amp;area=group-Storage"`)
	if strings.Contains(overview, `area=certificates"`) {
		t.Error("Monit group member also appears in an inferred category")
	}
	assertPage("/server?instance=lab&area=group-Storage", "Filesystem usage", "filesystem-storage", ">root<")
	assertPage("/server?instance=lab&area=group-Public", "web%20%26%20mail", ">root<")
	assertPage("/server?instance=lab&area=ungrouped", "backup-marker")
	assertPage("/server?instance=lab&area=resources", `value="9"`)

	response = "<monit><server><localhostname>lab</localhostname></server></monit>"
	refresh()
	assertPage("/events?instance=lab&check=system", ">Removed<")
}

func TestRejectsIncompleteXML(t *testing.T) {
	for _, raw := range []string{
		`<monit><service type="7"><name>updates</name><monitor>1</monitor></service></monit>`,
		`<monit><server><localhostname>lab</localhostname></server></monit><other/>`,
		`<monit/>`,
	} {
		if _, err := parseReport([]byte(raw)); err == nil {
			t.Errorf("accepted invalid report %q", raw)
		}
	}
}

func TestHistoryRetention(t *testing.T) {
	h, err := openHistory(filepath.Join(t.TempDir(), "history.db"), 2)
	if err != nil {
		t.Fatal(err)
	}
	defer h.close()

	record := func(at int64, status int64) {
		t.Helper()
		ok := int64(0)
		r := &report{Checks: []check{{Name: "stable", Status: &ok}, {Name: "changing", Status: &status}}}
		if err := h.record("lab", time.Unix(at, 0), r, nil); err != nil {
			t.Fatal(err)
		}
	}
	record(1, 0)
	record(2, 1)
	record(3, 0)
	record(4, 1)
	record(5, 1)

	rows, err := h.list("lab", "changing", true, true)
	if err != nil || len(rows) != 2 || rows[0].After != "Error" || rows[1].After != "OK" || rows[1].Until != rows[0].From {
		t.Fatalf("unexpected retained intervals %+v, %v", rows, err)
	}
	rows, err = h.list("lab", "stable", true, true)
	if err != nil || len(rows) != 1 || rows[0].After != "OK" || rows[0].Before != "" {
		t.Fatalf("unexpected stable check history %+v, %v", rows, err)
	}
}
