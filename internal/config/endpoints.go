package config

import (
	"fmt"
	"net/url"
	"strings"
)

func parseEndpoint(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil || u.ForceQuery || u.RawQuery != "" || u.Fragment != "" {
		return nil, fmt.Errorf("expected a server URL without credentials, query or fragment")
	}
	return u, nil
}

func ValidateServer(raw string) error {
	u, err := parseEndpoint(raw)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") {
		return fmt.Errorf("invalid HTTP server address")
	}
	return nil
}

func defaultHost(u *url.URL) bool {
	return strings.EqualFold(u.Hostname(), "kerynex.codectn.com") && (u.Port() == "" || u.Port() == "443")
}

func IsDefaultServer(raw string) bool {
	u, err := parseEndpoint(raw)
	return err == nil && u.Scheme == "https" && defaultHost(u) && strings.TrimRight(u.EscapedPath(), "/") == ""
}

func ValidateGateway(server, gateway string) error {
	if err := ValidateServer(server); err != nil {
		return err
	}
	api, _ := url.Parse(server)
	ws, err := parseEndpoint(gateway)
	if err != nil || (ws.Scheme != "wss" && ws.Scheme != "ws") {
		return fmt.Errorf("invalid WebSocket address")
	}
	if api.Scheme == "https" && ws.Scheme != "wss" {
		return fmt.Errorf("HTTPS requires a secure WebSocket gateway")
	}
	if IsDefaultServer(server) != defaultHost(ws) || (defaultHost(ws) && ws.EscapedPath() != "/ws") {
		return fmt.Errorf("unexpected default service gateway")
	}
	return nil
}

// LoginOptions are discovered at runtime and never saved across environments.
type LoginOptions struct {
	PasswordOnly bool
	EmailOnly    bool
	PhoneOnly    bool
}

func PasswordOnly(disabled string) bool {
	for _, value := range strings.Split(disabled, ",") {
		if strings.EqualFold(strings.TrimSpace(value), "verification") {
			return true
		}
	}
	return false
}
