package main

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

type report struct {
	XMLName     xml.Name `xml:"monit"`
	Host        string   `xml:"server>localhostname"`
	Version     string   `xml:"server>version"`
	VersionAttr string   `xml:"version,attr"`
	OS          string   `xml:"platform>name"`
	Cores       int      `xml:"platform>cpu"`
	Checks      []check  `xml:"service"`
	Wrapped     []check  `xml:"services>service"`
}

type check struct {
	TypeAttr *int     `xml:"type,attr"`
	Type     int      `xml:"type"`
	NameAttr string   `xml:"name,attr"`
	Name     string   `xml:"name"`
	Status   *int64   `xml:"status"`
	Hint     int64    `xml:"status_hint"`
	Monitor  *int     `xml:"monitor"`
	Every    schedule `xml:"every"`
	At       int64    `xml:"collected_sec"`
	Uptime   *int64   `xml:"uptime"`
	PID      *int     `xml:"pid"`
	Modified int64    `xml:"timestamps>modify"`
	FSType   string   `xml:"fstype"`
	System   *struct {
		CPU struct {
			Parts []cpuPart `xml:",any"`
		} `xml:"cpu"`
		Memory *usage   `xml:"memory"`
		Swap   *usage   `xml:"swap"`
		Load   *float64 `xml:"load>avg01"`
	} `xml:"system"`
	Block   *usage   `xml:"block"`
	Inode   *usage   `xml:"inode"`
	Memory  *usage   `xml:"memory"`
	CPU     *usage   `xml:"cpu"`
	Ports   []port   `xml:"port"`
	Program *program `xml:"program"`
}

type schedule struct {
	Type    int    `xml:"type"`
	Counter *int   `xml:"counter"`
	Number  int    `xml:"number"`
	Cron    string `xml:"cron"`
}

type cpuPart struct {
	XMLName xml.Name
	Value   float64 `xml:",chardata"`
}

type usage struct {
	Percent *float64 `xml:"percent"`
}

type port struct {
	Host     string   `xml:"hostname"`
	Number   int      `xml:"portnumber"`
	Protocol string   `xml:"protocol"`
	TLS      string   `xml:"type"`
	Response *float64 `xml:"responsetime"`
	Days     *int     `xml:"certificate>valid"`
}

type program struct {
	Output string `xml:"output"`
}

func poll(ctx context.Context, client *http.Client, target endpoint) (*report, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.URL.String(), nil)
	if err != nil {
		return nil, err
	}
	if target.Username != "" {
		req.SetBasicAuth(target.Username, target.Password)
	}
	res, err := client.Do(req)
	if err != nil {
		return nil, errors.New("could not connect to Monit")
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Monit returned HTTP %d", res.StatusCode)
	}
	const limit = 8 << 20
	data, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil || len(data) > limit {
		return nil, errors.New("could not read Monit response")
	}
	return parseReport(data)
}

func parseReport(data []byte) (*report, error) {
	var r report
	decoder := xml.NewDecoder(bytes.NewReader(data))
	decoder.CharsetReader = func(label string, input io.Reader) (io.Reader, error) {
		if !strings.EqualFold(label, "ISO-8859-1") {
			return nil, fmt.Errorf("unsupported XML encoding %q", label)
		}
		raw, err := io.ReadAll(input)
		if err != nil {
			return nil, err
		}
		// Monit can label the XML Latin-1 while inserting UTF-8 program output.
		if utf8.Valid(raw) {
			return bytes.NewReader(raw), nil
		}
		var decoded strings.Builder
		decoded.Grow(len(raw))
		for len(raw) > 0 {
			character, width := utf8.DecodeRune(raw)
			if character == utf8.RuneError && width == 1 {
				character = rune(raw[0])
			}
			decoded.WriteRune(character)
			raw = raw[width:]
		}
		return strings.NewReader(decoded.String()), nil
	}
	if err := decoder.Decode(&r); err != nil {
		return nil, errors.New("invalid Monit XML response")
	}
	for {
		token, err := decoder.Token()
		if err == io.EOF {
			break
		}
		switch value := token.(type) {
		case xml.CharData:
			if err == nil && len(bytes.TrimSpace(value)) == 0 {
				continue
			}
		case xml.Comment:
			continue
		}
		return nil, errors.New("invalid trailing data in Monit response")
	}
	if r.Version == "" {
		r.Version = r.VersionAttr
	}
	if r.Host == "" && r.Version == "" && len(r.Checks)+len(r.Wrapped) == 0 {
		return nil, errors.New("Monit response contains no server or service data")
	}
	r.Checks = append(r.Checks, r.Wrapped...)
	r.Wrapped = nil
	seen := map[string]bool{}
	for i := range r.Checks {
		c := &r.Checks[i]
		if c.TypeAttr != nil {
			c.Type = *c.TypeAttr
		}
		if c.Name == "" {
			c.Name = c.NameAttr
		}
		if strings.TrimSpace(c.Name) == "" || seen[c.Name] || c.Status == nil || c.Monitor == nil {
			return nil, errors.New("Monit response contains an invalid or duplicate check")
		}
		seen[c.Name] = true
	}
	sort.Slice(r.Checks, func(i, j int) bool { return r.Checks[i].Name < r.Checks[j].Name })
	return &r, nil
}

type state struct {
	Label string
	Code  string
}

func (c check) State() state {
	switch {
	case *c.Monitor == 0:
		return state{"Unmonitored", ""}
	case *c.Monitor&4 != 0:
		return state{"Waiting", ""}
	case *c.Monitor&2 != 0:
		return state{"Initializing", ""}
	case *c.Status != 0:
		label := "Error"
		if *c.Status&^c.Hint == 0 {
			label = "Changed"
		}
		return state{label, fmt.Sprintf("Monit status 0x%X", uint32(*c.Status))}
	default:
		return state{"OK", ""}
	}
}

func (c check) WaitDetail() string {
	if c.State().Label != "Waiting" {
		return ""
	}

	// Monit's Every_Type enum identifies cycle, cron, and exclusion schedules.
	switch c.Every.Type {
	case 1:
		if c.Every.Number > 0 {
			detail := fmt.Sprintf("Scheduled every %d Monit cycles.", c.Every.Number)
			if counter := c.Every.Counter; counter != nil && *counter >= 0 && *counter < c.Every.Number {
				remaining := c.Every.Number - *counter
				if remaining == 1 {
					return detail + " Due on the next Monit cycle."
				}
				return fmt.Sprintf("%s Due in %d Monit cycles.", detail, remaining)
			}
			return detail
		}
	case 2:
		if cron := strings.TrimSpace(c.Every.Cron); cron != "" {
			return "Waiting for the cron schedule to match " + cron + "."
		}
	case 3:
		if cron := strings.TrimSpace(c.Every.Cron); cron != "" {
			return "Waiting for the cron exclusion window to end (" + cron + ")."
		}
	}
	return "Monit did not report the wait schedule."
}

func (c check) Category() string {
	name := strings.ToLower(c.Name)
	switch {
	case c.Type == 5 || strings.HasPrefix(name, "host-memory") || strings.HasPrefix(name, "host-load"):
		return "system"
	case c.Type == 0 || strings.HasPrefix(name, "filesystem-") || strings.HasPrefix(name, "smart-"):
		return "disk"
	case strings.Contains(name, "backup"):
		return "backups"
	case strings.Contains(name, "update") && c.Type == 7:
		return "updates"
	case strings.HasPrefix(name, "tls-") || strings.Contains(name, "certificate"):
		return "certificates"
	}
	for _, p := range c.Ports {
		protocol := strings.ToLower(p.Protocol + " " + p.TLS)
		if p.Days != nil || strings.Contains(protocol, "ssl") || strings.Contains(protocol, "tls") || strings.Contains(protocol, "https") {
			return "certificates"
		}
	}
	return "services"
}

func (c check) Priority() int {
	switch c.State().Label {
	case "Error":
		return 0
	case "Changed":
		return 1
	case "OK":
		return 3
	default:
		return 2
	}
}

func (c check) Output() string {
	if c.Program == nil {
		return ""
	}
	return strings.TrimSpace(c.Program.Output)
}

type filesystemView struct {
	Name, Mount, Status string
	Percent             *float64
}

var programFilesystemUsage = regexp.MustCompile(`\bspace ([0-9]+(?:\.[0-9]+)?)% used\b`)

func (c check) filesystem() (filesystemView, bool) {
	item := filesystemView{Name: c.Name, Status: c.State().Label}
	if c.Type == 0 {
		if c.Block != nil {
			item.Percent = c.Block.Percent
		}
		return item, true
	}
	if c.Type != 7 || !strings.HasPrefix(strings.ToLower(c.Name), "filesystem-") {
		return filesystemView{}, false
	}
	output := c.Output()
	// These existing program checks report space and inodes separately in plain text.
	if match := programFilesystemUsage.FindStringSubmatch(output); match != nil {
		if value, err := strconv.ParseFloat(match[1], 64); err == nil {
			item.Percent = &value
		}
	}
	_, description, found := strings.Cut(output, " — ")
	if !found {
		description = output
	}
	if mount, _, found := strings.Cut(description, " ("); found && strings.HasPrefix(mount, "/") {
		item.Mount = mount
	}
	return item, true
}

func (c check) CPUUsage() *float64 {
	if c.System == nil {
		return nil
	}
	var total float64
	var count int
	for _, part := range c.System.CPU.Parts {
		switch part.XMLName.Local {
		case "user", "system", "nice", "wait", "hardirq", "softirq", "steal", "guest", "guestnice":
			if part.Value >= 0 {
				total += part.Value
				count++
			}
		}
	}
	if count == 0 {
		return nil
	}
	return &total
}

func (p port) HasResponseTime() bool { return p.Response != nil && *p.Response >= 0 }

func (p port) HasCertificateDays() bool { return p.Days != nil && *p.Days >= 0 }

func (p port) Address() string { return net.JoinHostPort(p.Host, strconv.Itoa(p.Number)) }

func timestamp(seconds int64) string {
	if seconds <= 0 {
		return "—"
	}
	return time.Unix(seconds, 0).UTC().Format("02 Jan 2006 15:04 UTC")
}
