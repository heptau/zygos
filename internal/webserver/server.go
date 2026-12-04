package webserver

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"net/netip"
	"sort"
	"strings"
	"sync"
	"time"
)

// DefaultPort is the port offered in the settings.
const DefaultPort = 8787

// DefaultAllow are the address ranges allowed by default: this computer and the private networks.
const DefaultAllow = "127.0.0.0/8, ::1/128, 10.0.0.0/8, 172.16.0.0/12, 192.168.0.0/16, fc00::/7, fe80::/10"

// Settings of the server.
type Settings struct {
	Enabled bool
	Port    int
	Allow   []netip.Prefix
	// ReadOnly refuses every method of Policy.Write: browsers can look but not change anything.
	ReadOnly bool
}

// Policy says which methods of the target a browser may not call.
type Policy struct {
	// Blocked methods are never available (native dialogs of the host, the server's own settings).
	Blocked []string
	// Write methods change data or settings: refused in read-only mode.
	Write []string
}

// Status says what the server is doing.
type Status struct {
	Running bool
	Error   string
	URLs    []string
}

// ParseAllow reads address ranges: CIDR (192.168.1.0/24) or single addresses, separated by commas, semicolons, spaces or new lines.
func ParseAllow(text string) ([]netip.Prefix, error) {
	fields := strings.FieldsFunc(text, func(r rune) bool { return r == ',' || r == ';' || r == ' ' || r == '\n' || r == '\r' || r == '\t' })
	var out []netip.Prefix
	for _, f := range fields {
		var p netip.Prefix
		if strings.Contains(f, "/") {
			var err error
			if p, err = netip.ParsePrefix(f); err != nil {
				return nil, fmt.Errorf("%q is not an address range like 192.168.1.0/24", f)
			}
		} else {
			a, err := netip.ParseAddr(f)
			if err != nil {
				return nil, fmt.Errorf("%q is not an IP address or range", f)
			}
			p = netip.PrefixFrom(a, a.BitLen())
		}
		out = append(out, p.Masked())
	}
	if len(out) == 0 {
		return nil, errors.New("at least one address range is needed")
	}
	return out, nil
}

// Allowed says whether the address is inside one of the ranges (IPv4-mapped IPv6 addresses count as IPv4).
func Allowed(addr netip.Addr, allow []netip.Prefix) bool {
	addr = addr.Unmap().WithZone("")
	for _, p := range allow {
		if p.Contains(addr) {
			return true
		}
	}
	return false
}

// Server listens on a port and serves the handler to the allowed addresses only. Apply starts,
// restarts or stops it as the settings say.
type Server struct {
	mu      sync.Mutex
	assets  fs.FS
	policy  Policy
	broker  *Broker
	target  any
	srv     *http.Server
	port    int
	allow   []netip.Prefix
	lastErr string
}

// NewServer creates a stopped server for the frontend `assets`. SetTarget must be called before Apply.
func NewServer(assets fs.FS, policy Policy) *Server {
	return &Server{assets: assets, policy: policy, broker: NewBroker()}
}

// SetTarget sets the facade that the browsers call.
func (s *Server) SetTarget(target any) { s.mu.Lock(); s.target = target; s.mu.Unlock() }

// Publish forwards an event of the app to the connected browsers.
func (s *Server) Publish(event string, data any) { s.broker.Publish(event, data) }

// Apply makes the server match the settings. An error (typically: the port is taken) leaves it stopped.
func (s *Server) Apply(set Settings) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stopLocked()
	s.lastErr = ""
	if !set.Enabled {
		return nil
	}
	ln, err := net.Listen("tcp", fmt.Sprintf(":%d", set.Port))
	if err != nil {
		s.lastErr = err.Error()
		return err
	}
	s.port, s.allow = set.Port, set.Allow
	srv := &http.Server{
		Handler:           NewHandler(Config{Target: s.target, Assets: s.assets, Blocked: s.policy.Blocked, Write: s.policy.Write, ReadOnly: set.ReadOnly, Events: s.broker}),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}
	s.srv = srv
	go srv.Serve(&filterListener{Listener: ln, allow: set.Allow})
	return nil
}

func (s *Server) stopLocked() {
	if s.srv == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_ = s.srv.Shutdown(ctx)
	_ = s.srv.Close() // event streams never end by themselves
	s.srv = nil
}

// Close stops the server.
func (s *Server) Close() { s.mu.Lock(); s.stopLocked(); s.mu.Unlock() }

// Status reports whether the server runs and where it can be reached.
func (s *Server) Status() Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := Status{Running: s.srv != nil, Error: s.lastErr}
	if st.Running {
		st.URLs = urls(s.port, s.allow)
	}
	return st
}

// urls lists the addresses of this computer that the allowed ranges can reach.
func urls(port int, allow []netip.Prefix) []string {
	out := []string{fmt.Sprintf("http://localhost:%d", port)}
	addrs, _ := net.InterfaceAddrs()
	var ips []string
	for _, a := range addrs {
		ipn, ok := a.(*net.IPNet)
		if !ok {
			continue
		}
		ip, ok := netip.AddrFromSlice(ipn.IP)
		if !ok || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsMulticast() {
			continue
		}
		ip = ip.Unmap()
		if !Allowed(ip, allow) {
			continue
		}
		host := ip.String()
		if ip.Is6() {
			host = "[" + host + "]"
		}
		ips = append(ips, fmt.Sprintf("http://%s:%d", host, port))
	}
	sort.Strings(ips)
	return append(out, ips...)
}

// filterListener closes connections from addresses outside the allowed ranges before any HTTP is spoken.
type filterListener struct {
	net.Listener
	allow []netip.Prefix
}

func (l *filterListener) Accept() (net.Conn, error) {
	for {
		c, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		if ap, err := netip.ParseAddrPort(c.RemoteAddr().String()); err == nil && Allowed(ap.Addr(), l.allow) {
			return c, nil
		}
		_ = c.Close()
	}
}
