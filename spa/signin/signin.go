// Package signin opens the dashboard only for its operator.
//
// Tailscale Serve adds the visitor's tailnet login to every request it
// hands on (Tailscale-User-Login) and drops any copy the visitor sent.
// Anyone who reaches the dashboard by another path can send the header
// too, so it counts only on a connection Serve made: one that arrived on
// the dashboard's front network (Network, a network only the dashboard
// and the host are on) from that network's gateway (Proxy, the host).
// The stack's shared network doesn't do: a container there could
// pretend to be its gateway. This is the reader's and writer's tailnet
// sign-in, without a token to fall back to: the dashboard has none, so a
// request that doesn't carry the operator's login is turned away.
//
// The login is an ambient credential: the browser's requests carry it
// whichever site started them. So every write also passes Go's
// cross-origin check, with sign-in on or off.
//
// A request the gate let in carries the login on its context
// (Operator), for the few actions that must say who made them: the
// maker App's key. With sign-in off nobody is named, so those actions
// stay off.
package signin

import (
	"context"
	"errors"
	"fmt"
	"log"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"strings"
)

// The values of Config.Mode (SCHEFF_SIGN_IN).
const (
	// ModeTailnet, also when the mode is empty: the operator's tailnet
	// login, through Serve.
	ModeTailnet = "tailnet"
	// ModeOff lets anyone who reaches the dashboard in. A rollback
	// switch, and the demo's setting (it has no Serve in front).
	ModeOff = "off"
)

// Config is the gate's settings, from the environment.
type Config struct {
	Mode    string // ModeTailnet (or empty) or ModeOff
	Login   string // the operator's tailnet login; empty turns everyone away
	Proxy   string // the address Serve's connections arrive from
	Network string // the network they arrive on (CIDR)
}

// Reason says why a request was turned away. It never names a login.
type Reason string

// Why a request was turned away.
const (
	NotConfigured Reason = "no-login-set"  // the gate has no login to let in
	NotViaServe   Reason = "not-via-serve" // not a connection Serve made
	NoLogin       Reason = "no-login"      // Serve named nobody (a tagged or shared device)
	OtherLogin    Reason = "other-login"   // Serve named someone else
)

// Refuser answers a request the gate turned away, with status 403. It is
// told why.
type Refuser func(w http.ResponseWriter, r *http.Request, why Reason)

// Gate sits in front of the dashboard's routes.
type Gate struct {
	off    bool
	login  string
	proxy  netip.Addr
	front  netip.Prefix
	refuse Refuser
	cop    *http.CrossOriginProtection

	// Logf writes the line for a request turned away (log.Printf).
	Logf func(format string, args ...any)
}

// New checks c and builds the gate. A bad setting is an error, so the
// dashboard doesn't start half-locked. A missing login is not: the gate
// then turns everyone away and the refusal page says how to set one.
func New(c Config, refuse Refuser) (*Gate, error) {
	if refuse == nil {
		return nil, errors.New("signin: no refusal page")
	}
	g := &Gate{refuse: refuse, cop: http.NewCrossOriginProtection(), Logf: log.Printf}
	switch c.Mode {
	case ModeOff:
		g.off = true
		return g, nil
	case "", ModeTailnet:
	default:
		return nil, fmt.Errorf("signin: SCHEFF_SIGN_IN must be %q or %q, not %q", ModeTailnet, ModeOff, c.Mode)
	}
	if c.Login == "" {
		return g, nil
	}
	if strings.ContainsAny(c.Login, " \t\r\n") {
		return nil, errors.New("signin: the tailnet login must not contain spaces")
	}
	if c.Proxy == "" || c.Network == "" {
		return nil, errors.New("signin: the tailnet login needs the proxy address and the front network")
	}
	proxy, err := netip.ParseAddr(c.Proxy)
	if err != nil {
		return nil, errors.New("signin: the tailnet proxy must be an IP address")
	}
	front, err := netip.ParsePrefix(c.Network)
	if err != nil {
		return nil, errors.New("signin: the tailnet network must be a CIDR, e.g. 172.30.244.0/29")
	}
	front = front.Masked()
	proxy = proxy.Unmap()
	if !front.Contains(proxy) {
		return nil, errors.New("signin: the tailnet proxy must be inside the tailnet network")
	}
	g.login, g.proxy, g.front = c.Login, proxy, front
	return g, nil
}

// Off says sign-in is switched off: anyone who reaches the dashboard
// gets in.
func (g *Gate) Off() bool { return g.off }

// Configured says the gate has a login to let in.
func (g *Gate) Configured() bool { return g.login != "" }

// operatorKey is the context key for the login the gate let in.
type operatorKey struct{}

// Operator is the login the gate let r in with, as it was configured
// (Serve may spell it in another case). Only the tailnet sign-in names
// one: with sign-in off, on the open paths, or for a request that never
// passed the gate, there is none, whatever headers it carries.
func Operator(r *http.Request) (string, bool) {
	login, _ := r.Context().Value(operatorKey{}).(string)
	return login, login != ""
}

// Wrap puts the gate in front of next. The health check and the static
// files stay open; everything else needs the operator's login, and every
// write passes the cross-origin check.
func (g *Gate) Wrap(next http.Handler) http.Handler {
	inner := g.cop.Handler(next)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if g.off || open(r) {
			inner.ServeHTTP(w, r)
			return
		}
		if why, ok := g.check(r); !ok {
			g.Logf("signin: turned away %s %s: %s (fetch %s, %s)",
				r.Method, routeOf(r.URL.Path), why, fetchSite(r), device(r.UserAgent()))
			if r.Header.Get("HX-Request") == "true" {
				// htmx doesn't swap a 403 into the page; a reload shows
				// the page that says why.
				w.Header().Set("HX-Refresh", "true")
			}
			g.refuse(w, r, why)
			return
		}
		inner.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), operatorKey{}, g.login)))
	})
}

// open says r is one of the few things anyone may fetch: the container's
// health check, and the static files the refusal page itself needs. Only
// reads, and only clean paths.
func open(r *http.Request) bool {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return false
	}
	p := r.URL.Path
	if strings.Contains(p, "..") || strings.Contains(p, "//") {
		return false
	}
	return p == "/healthz" || p == "/favicon.ico" || strings.HasPrefix(p, "/static/")
}

// check says whether r carries the operator's login on a connection
// Serve made, and if not, why.
func (g *Gate) check(r *http.Request) (Reason, bool) {
	if g.login == "" {
		return NotConfigured, false
	}
	if !g.viaServe(r) {
		return NotViaServe, false
	}
	v := r.Header.Get("Tailscale-User-Login")
	if v == "" {
		return NoLogin, false
	}
	// Serve encodes a non-ASCII value as an RFC 2047 word.
	if d, err := new(mime.WordDecoder).DecodeHeader(v); err == nil {
		v = d
	}
	if !strings.EqualFold(v, g.login) {
		return OtherLogin, false
	}
	return "", true
}

func (g *Gate) viaServe(r *http.Request) bool {
	remote, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil || remote.Addr().Unmap() != g.proxy {
		return false
	}
	la, ok := r.Context().Value(http.LocalAddrContextKey).(net.Addr)
	if !ok {
		return false
	}
	local, err := netip.ParseAddrPort(la.String())
	return err == nil && g.front.Contains(local.Addr().Unmap())
}

// routeOf keeps a path's first two segments: enough to tell the page or
// action, without anything a later segment might name.
func routeOf(p string) string {
	parts := strings.SplitN(strings.TrimPrefix(p, "/"), "/", 3)
	if len(parts) > 2 {
		parts = parts[:2]
	}
	return "/" + strings.Join(parts, "/")
}

// fetchSite is the browser's word on where the request came from, one
// of the four values browsers send (the header is the visitor's to set).
func fetchSite(r *http.Request) string {
	switch v := r.Header.Get("Sec-Fetch-Site"); v {
	case "same-origin", "same-site", "cross-site", "none":
		return v
	case "":
		return "-"
	}
	return "other"
}

// device names the kind of device from its user agent, for telling the
// operator's phone from their laptop in the log.
func device(ua string) string {
	ua = strings.ToLower(ua)
	switch {
	case ua == "":
		return "no-agent"
	case strings.Contains(ua, "iphone"):
		return "iphone"
	case strings.Contains(ua, "ipad"):
		return "ipad"
	case strings.Contains(ua, "android"):
		return "android"
	case strings.Contains(ua, "macintosh"), strings.Contains(ua, "mac os x"):
		return "mac"
	case strings.Contains(ua, "windows"):
		return "windows"
	case strings.Contains(ua, "linux"):
		return "linux"
	}
	return "other"
}
