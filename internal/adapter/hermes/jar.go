package hermes

import (
	"net/http"
	"net/http/cookiejar"
)

// cookiejarNew is the jar the two login steps share. It is a named function so
// the flow reads as the four steps rather than as plumbing.
func cookiejarNew() (http.CookieJar, error) { return cookiejar.New(nil) }
