package main

import (
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"

	"gopkg.in/yaml.v3"
)

type endpoint struct {
	ID, Name, Username, Password string
	URL                          *url.URL
	UnixSocket                   string
}

type config struct {
	Listen, Database  string
	HistoryMaxEntries int
	Instances         []endpoint
}

type yamlInstance struct {
	ID          string `yaml:"id"`
	Name        string `yaml:"name"`
	URL         string `yaml:"url"`
	UnixSocket  string `yaml:"unix_socket"`
	Username    string `yaml:"username"`
	PasswordEnv string `yaml:"password_env"`
}

var instanceID = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]*$`)
var envName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func readConfig(path string) (config, error) {
	out := config{Listen: "127.0.0.1:8080", Database: "monlook.db"}
	file, err := os.Open(path)
	if err != nil {
		return out, err
	}
	defer file.Close()

	input := struct {
		Listen            string         `yaml:"listen"`
		Database          string         `yaml:"database"`
		HistoryMaxEntries int            `yaml:"history_max_entries"`
		Instances         []yamlInstance `yaml:"instances"`
	}{Listen: out.Listen, Database: out.Database}
	decoder := yaml.NewDecoder(file)
	decoder.KnownFields(true)
	if err := decoder.Decode(&input); err != nil {
		return out, fmt.Errorf("read %s: %w", path, err)
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return out, fmt.Errorf("%s must contain a single YAML document", path)
	}
	out.Listen, out.Database = input.Listen, input.Database
	if input.HistoryMaxEntries < 0 {
		return out, fmt.Errorf("%s requires history_max_entries to be zero or positive", path)
	}
	out.HistoryMaxEntries = input.HistoryMaxEntries
	if out.Listen == "" || out.Database == "" || len(input.Instances) == 0 {
		return out, fmt.Errorf("%s requires a listen address, database path and at least one Monit instance", path)
	}
	seen := map[string]bool{}
	for _, entry := range input.Instances {
		id := entry.ID
		if !instanceID.MatchString(id) || seen[id] {
			return out, fmt.Errorf("invalid or duplicate instance id %q", id)
		}
		seen[id] = true
		if (entry.URL == "") == (entry.UnixSocket == "") {
			return out, fmt.Errorf("instance %q requires exactly one of url or unix_socket", id)
		}
		baseURL := entry.URL
		if entry.UnixSocket != "" {
			if !filepath.IsAbs(entry.UnixSocket) {
				return out, fmt.Errorf("instance %q requires an absolute unix_socket path", id)
			}
			baseURL = "http://localhost"
		}
		u, err := url.Parse(baseURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" ||
			u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			return out, fmt.Errorf("instance %q requires an HTTP(S) base URL", id)
		}
		u = u.JoinPath("_status2")
		u.RawQuery = "format=xml&level=full"

		e := endpoint{ID: id, Name: entry.Name, URL: u, UnixSocket: entry.UnixSocket, Username: entry.Username}
		if e.Name == "" {
			e.Name = id
		}
		if entry.PasswordEnv != "" || e.Username != "" {
			if e.Username == "" || !envName.MatchString(entry.PasswordEnv) {
				return out, fmt.Errorf("instance %q requires username and password_env together", id)
			}
			var ok bool
			e.Password, ok = os.LookupEnv(entry.PasswordEnv)
			if !ok {
				return out, fmt.Errorf("instance %q requires environment variable %s", id, entry.PasswordEnv)
			}
		}
		out.Instances = append(out.Instances, e)
	}
	return out, nil
}
