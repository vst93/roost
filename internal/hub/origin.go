package hub

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
)

// Canonical origins in the CORS allow-list.
//
// The --allow-origin flag used to be taken verbatim: anything that was not "*"
// went into the map and could never match a browser's Origin header unless the
// operator typed it exactly. A trailing slash, a pasted path, an omitted scheme
// or a capitalised host all produced a hub that looked configured and silently
// granted nothing — the failure mode is invisible until a real browser is
// pointed at it, which is exactly the kind of gap D6 forbids.
//
// So an entry is now parsed and either accepted in canonical form or refused at
// start-up, where the operator can see it:
//
//	http://localhost:5173      ok
//	https://Example.COM/       ok -> https://example.com
//	localhost:5173             error: no scheme
//	http://localhost:5173/app  error: an origin has no path
//	null                       error: opaque origin, never allowed
//	*                          ok alone; refused next to explicit origins

// canonicalOrigin validates one origin and returns its canonical form:
// lowercase scheme and host, no trailing slash, no path, query or fragment.
func canonicalOrigin(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", errors.New("empty origin")
	}
	if strings.EqualFold(trimmed, "null") {
		// "Origin: null" is what a sandboxed iframe or a file:// page sends.
		// Allowing it would grant every opaque origin at once.
		return "", errors.New(`"null" is an opaque origin and can never be allowed`)
	}
	if !strings.Contains(trimmed, "://") {
		return "", fmt.Errorf("%q has no scheme; write it like http://localhost:5173", trimmed)
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return "", fmt.Errorf("%q: %w", trimmed, err)
	}
	if u.Opaque != "" || u.User != nil {
		return "", fmt.Errorf("%q is not an origin (no userinfo, no opaque form)", trimmed)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", fmt.Errorf("%q: scheme must be http or https", trimmed)
	}
	if u.Host == "" {
		return "", fmt.Errorf("%q has no host", trimmed)
	}
	if u.Path != "" && u.Path != "/" {
		return "", fmt.Errorf("%q has a path; an origin is scheme://host[:port]", trimmed)
	}
	if u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.RawFragment != "" {
		return "", fmt.Errorf("%q has a query or fragment; an origin is scheme://host[:port]", trimmed)
	}
	return scheme + "://" + strings.ToLower(u.Host), nil
}

// parseOrigins turns the --allow-origin values into the match set. It returns
// the canonical set and whether "*" was asked for.
func parseOrigins(values []string) (map[string]bool, bool, error) {
	set := make(map[string]bool, len(values))
	allowAny := false
	for _, v := range values {
		if strings.TrimSpace(v) == "*" {
			allowAny = true
			continue
		}
		c, err := canonicalOrigin(v)
		if err != nil {
			return nil, false, fmt.Errorf("allow-origin: %w", err)
		}
		set[c] = true
	}
	if allowAny && len(set) > 0 {
		// "*" already grants every origin; listing others next to it would read
		// like a restriction that is not one.
		return nil, false, errors.New(`allow-origin: "*" cannot be combined with explicit origins`)
	}
	return set, allowAny, nil
}
