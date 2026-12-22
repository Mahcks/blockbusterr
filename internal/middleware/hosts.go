package middleware

import (
	"net"
	"slices"
	"strings"

	"github.com/gofiber/fiber/v2"
)

// AllowedHostsEnv lists extra hostnames (comma separated) that may reach an
// installation without BLOCKBUSTERR_AUTH_TOKEN, such as a reverse-proxy domain.
// "*.example.com" allows subdomains; "*" turns the check off.
const AllowedHostsEnv = "BLOCKBUSTERR_ALLOWED_HOSTS"

// privateSuffixes are names only local networks resolve, so a public website
// cannot point one of them at a home server.
var privateSuffixes = []string{".localhost", ".local", ".lan", ".home", ".home.arpa", ".internal", ".localdomain"}

// TrustedHosts blocks DNS-rebinding attacks on installations without a token:
// a website that points its own domain at the server's address would otherwise
// be treated as the same origin and could read or change settings. Requests
// must name the server by IP address, localhost, a local network name, or a
// host listed in BLOCKBUSTERR_ALLOWED_HOSTS.
func TrustedHosts(allowed string) fiber.Handler {
	var exact, suffixes []string
	allowAll := false
	for entry := range strings.SplitSeq(allowed, ",") {
		entry = strings.ToLower(strings.TrimSpace(entry))
		switch {
		case entry == "":
		case entry == "*":
			allowAll = true
		case strings.HasPrefix(entry, "*."):
			suffixes = append(suffixes, entry[1:])
		default:
			exact = append(exact, entry)
		}
	}

	return func(c *fiber.Ctx) error {
		if allowAll {
			return c.Next()
		}
		host := hostname(string(c.Context().Host()))
		if isLocalHost(host) {
			return c.Next()
		}
		if slices.Contains(exact, host) {
			return c.Next()
		}
		for _, suffix := range suffixes {
			if strings.HasSuffix(host, suffix) {
				return c.Next()
			}
		}
		return c.Status(fiber.StatusForbidden).SendString("Blockbusterr does not recognize the host \"" + host + "\". " +
			"Add it to " + AllowedHostsEnv + " (for example " + AllowedHostsEnv + "=" + host + "), " +
			"or set BLOCKBUSTERR_AUTH_TOKEN to require a password instead.")
	}
}

// hostname strips the port and brackets from a Host header value and lowercases it.
func hostname(hostHeader string) string {
	host := hostHeader
	if h, _, err := net.SplitHostPort(hostHeader); err == nil {
		host = h
	}
	host = strings.TrimSuffix(strings.Trim(host, "[]"), ".")
	return strings.ToLower(host)
}

func isLocalHost(host string) bool {
	if host == "" {
		return false
	}
	if net.ParseIP(host) != nil || host == "localhost" || !strings.Contains(host, ".") {
		return true
	}
	for _, suffix := range privateSuffixes {
		if strings.HasSuffix(host, suffix) {
			return true
		}
	}
	return false
}
