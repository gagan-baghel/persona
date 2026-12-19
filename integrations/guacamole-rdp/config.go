package main

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"net/url"
	"os"
	"path"
	"regexp"
	"strings"
)

const (
	maxConfigBytes = 1 << 20
	viewerSuffix   = "/api/rdp-viewer/"
	localGateway   = "host.persona.internal"
)

var machineID = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,62}$`)

type rdpTarget struct {
	Hostname        string `json:"hostname"`
	Port            int    `json:"port"`
	Username        string `json:"username"`
	Password        string `json:"password"`
	Domain          string `json:"domain,omitempty"`
	CertFingerprint string `json:"cert_fingerprint"`
}

type config struct {
	ViewerURL    *url.URL
	GuacamoleURL *url.URL
	Secret       [16]byte
	Targets      map[string]rdpTarget
}

func loadConfig(location string) (config, error) {
	file, err := os.Open(location)
	if err != nil {
		return config{}, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return config{}, err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0o077 != 0 {
		return config{}, errors.New("configuration must be a private regular file (chmod 600)")
	}
	return parseConfig(io.LimitReader(file, maxConfigBytes+1))
}

func parseConfig(input io.Reader) (config, error) {
	var raw struct {
		ViewerURL    string               `json:"viewer_url"`
		GuacamoleURL string               `json:"guacamole_url"`
		Secret       string               `json:"json_secret_key"`
		Targets      map[string]rdpTarget `json:"targets"`
	}
	d := json.NewDecoder(input)
	d.DisallowUnknownFields()
	if d.Decode(&raw) != nil || d.InputOffset() > maxConfigBytes || d.Decode(new(any)) != io.EOF {
		return config{}, errors.New("invalid Guacamole RDP configuration JSON")
	}
	viewer, err := parseServiceURL(raw.ViewerURL)
	if err != nil || viewer.Scheme != "https" || !strings.HasSuffix(viewer.Path, viewerSuffix) {
		return config{}, errors.New("viewer_url must be the HTTPS Persona viewer URL ending in " + viewerSuffix)
	}
	guacamole, err := parseServiceURL(raw.GuacamoleURL)
	if err != nil || !allowedGatewayURL(guacamole) {
		return config{}, errors.New("guacamole_url must use HTTPS or address a service on the extension host")
	}
	key, err := hex.DecodeString(raw.Secret)
	if err != nil || len(key) != 16 {
		return config{}, errors.New("json_secret_key must be a 32-digit hexadecimal key")
	}
	for id, target := range raw.Targets {
		if !machineID.MatchString(id) {
			return config{}, errors.New("target keys must be Persona machine IDs")
		}
		if err := target.validate(); err != nil {
			return config{}, fmt.Errorf("target %s: %w", id, err)
		}
		raw.Targets[id] = target
	}
	return config{
		ViewerURL: viewer, GuacamoleURL: guacamole, Secret: [16]byte(key), Targets: raw.Targets,
	}, nil
}

func parseServiceURL(value string) (*url.URL, error) {
	u, err := url.Parse(value)
	if err != nil || u.Hostname() == "" || u.User != nil || u.ForceQuery || u.RawQuery != "" ||
		u.Fragment != "" || u.RawPath != "" || strings.ContainsRune(u.Path, '\\') ||
		(u.Path != "" && path.Clean(u.Path) != strings.TrimSuffix(u.Path, "/") && u.Path != "/") {
		return nil, errors.New("invalid service URL")
	}
	return u, nil
}

func allowedGatewayURL(u *url.URL) bool {
	if u.Scheme == "https" {
		return true
	}
	if u.Scheme != "http" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	ip, err := netip.ParseAddr(host)
	return host == localGateway || host == "localhost" || (err == nil && ip.IsLoopback())
}

func (t *rdpTarget) validate() error {
	if t.Hostname == "" || strings.ContainsAny(t.Hostname, " /\\@?#\t\r\n") ||
		t.Port < 1 || t.Port > 65535 || t.Username == "" || t.Password == "" {
		return errors.New("hostname, port, username and password are required")
	}
	fingerprint, err := hex.DecodeString(strings.ReplaceAll(t.CertFingerprint, ":", ""))
	if err != nil || len(fingerprint) != 32 {
		return errors.New("cert_fingerprint must contain a SHA-256 fingerprint")
	}
	// FreeRDP matches the pin against its colon-separated certificate digest.
	t.CertFingerprint = strings.ReplaceAll(fmt.Sprintf("% x", fingerprint), " ", ":")
	return nil
}
