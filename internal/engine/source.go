package engine

import (
	"compress/gzip"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/jlaffaye/ftp"
)

// remote describes what the server said about the file.
type remote struct {
	size         int64 // -1 unknown
	resumable    bool
	name         string
	contentType  string
	attachment   bool
	etag         string
	lastModified string
	finalURL     string
}

// httpError carries the status so callers can tell fatal from temporary.
type httpError struct {
	code  int
	after time.Duration
}

func (e *httpError) Error() string {
	switch e.code {
	case 401:
		return "The server asked for a user name and password (401). Add them under Options, Site logins."
	case 403:
		return "The server refused access (403). The link may have expired. Try Refresh download address."
	case 404, 410:
		return fmt.Sprintf("The file was not found on the server (%d).", e.code)
	}
	return fmt.Sprintf("The server answered with an error: %d %s", e.code, http.StatusText(e.code))
}

func (e *httpError) fatal() bool {
	switch e.code {
	case 408, 425, 429:
		return false
	}
	return e.code >= 400 && e.code < 500
}

type fatalError struct{ msg string }

func (e *fatalError) Error() string { return e.msg }

var errChanged = &fatalError{"The file on the server is different from the one you started. Refresh the download address, or use Restart to begin again."}

func newClient(s *Settings, systemProxy func(*http.Request) (*url.URL, error)) *http.Client {
	tr := &http.Transport{
		DialContext:           (&net.Dialer{Timeout: 20 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		TLSHandshakeTimeout:   20 * time.Second,
		ResponseHeaderTimeout: time.Duration(max(10, s.TimeoutSec)) * time.Second,
		DisableCompression:    true,
		MaxIdleConnsPerHost:   32,
		IdleConnTimeout:       30 * time.Second,
		ReadBufferSize:        64 << 10,
		// HTTP/2 would put every segment on one TCP connection, which
		// defeats the purpose of segmenting, so it is turned off.
		TLSNextProto: map[string]func(string, *tls.Conn) http.RoundTripper{},
	}
	switch s.ProxyMode {
	case "manual":
		if u, err := parseProxy(s.ProxyURL); err == nil {
			tr.Proxy = http.ProxyURL(u)
		}
	case "none":
	default:
		tr.Proxy = systemProxy
	}
	return &http.Client{Transport: tr, CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if len(via) >= 20 {
			return &fatalError{"The server redirected too many times."}
		}
		// Go drops Cookie and Authorization itself when the host changes.
		return nil
	}}
}

func parseProxy(s string) (*url.URL, error) {
	if !strings.Contains(s, "://") {
		s = "http://" + s
	}
	u, err := url.Parse(s)
	if err == nil && u.Host == "" {
		err = errors.New("the proxy address is not valid")
	}
	return u, err
}

// request is an immutable snapshot of what is needed to contact the server.
type request struct {
	client       *http.Client
	url, referer string
	userAgent    string
	secret       Secrets
	validator    string // for If-Range
}

func (r *request) newHTTP(ctx context.Context, u string) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", u, nil)
	if err != nil {
		return nil, &fatalError{"The address is not valid: " + u}
	}
	if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
		return nil, &fatalError{"Only http, https and ftp addresses can be downloaded."}
	}
	req.Header.Set("Accept", "*/*")
	req.Header.Set("Accept-Encoding", "identity")
	req.Header.Set("User-Agent", r.userAgent)
	if r.referer != "" {
		req.Header.Set("Referer", r.referer)
	}
	// Cookies were collected for the original host only.
	if r.secret.Cookie != "" && sameHost(u, r.url) {
		req.Header.Set("Cookie", r.secret.Cookie)
	}
	if r.secret.Username != "" && sameHost(u, r.url) {
		req.SetBasicAuth(r.secret.Username, r.secret.Password)
	}
	return req, nil
}

func sameHost(a, b string) bool {
	x, e1 := url.Parse(a)
	y, e2 := url.Parse(b)
	return e1 == nil && e2 == nil && strings.EqualFold(x.Host, y.Host)
}

// open starts reading at off. When ranged is false a plain request is sent.
func (r *request) open(ctx context.Context, off int64) (io.ReadCloser, *remote, error) {
	if strings.HasPrefix(strings.ToLower(r.url), "ftp://") {
		return r.openFTP(ctx, off)
	}
	req, err := r.newHTTP(ctx, r.url)
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("Range", fmt.Sprintf("bytes=%d-", off))
	if r.validator != "" && off > 0 {
		req.Header.Set("If-Range", r.validator)
	}
	res, err := r.client.Do(req)
	if err != nil {
		return nil, nil, err
	}
	if res.StatusCode == 416 && off == 0 {
		// Empty files and a few odd servers reject bytes=0-.
		res.Body.Close()
		req.Header.Del("Range")
		if res, err = r.client.Do(req); err != nil {
			return nil, nil, err
		}
	}
	if res.StatusCode != 200 && res.StatusCode != 206 {
		res.Body.Close()
		he := &httpError{code: res.StatusCode}
		if s, e := strconv.Atoi(res.Header.Get("Retry-After")); e == nil && s > 0 {
			he.after = time.Duration(min(s, 120)) * time.Second
		}
		return nil, nil, he
	}
	h := res.Header
	m := &remote{size: res.ContentLength, contentType: h.Get("Content-Type"), etag: h.Get("ETag"),
		lastModified: h.Get("Last-Modified"), finalURL: res.Request.URL.String()}
	cd := h.Get("Content-Disposition")
	m.attachment = strings.HasPrefix(strings.ToLower(strings.TrimSpace(cd)), "attachment")
	if m.name = nameFromDisposition(cd); m.name == "" {
		m.name = nameFromURL(m.finalURL)
	}
	if res.StatusCode == 206 {
		start, total, ok := parseContentRange(h.Get("Content-Range"))
		if !ok || start != off {
			res.Body.Close()
			return nil, nil, &fatalError{"The server sent the wrong part of the file."}
		}
		m.size, m.resumable = total, total > 0
	} else if off > 0 {
		res.Body.Close()
		return nil, m, errChanged
	}
	if strings.EqualFold(h.Get("Content-Encoding"), "gzip") {
		// The server compressed the stream although it was asked not to.
		// Ranges would refer to compressed bytes, so use one connection.
		if off > 0 {
			res.Body.Close()
			return nil, m, errChanged
		}
		z, err := gzip.NewReader(res.Body)
		if err != nil {
			res.Body.Close()
			return nil, nil, err
		}
		m.size, m.resumable = -1, false
		return struct {
			io.Reader
			io.Closer
		}{z, res.Body}, m, nil
	}
	return res.Body, m, nil
}

func parseContentRange(s string) (start, total int64, ok bool) {
	s, found := strings.CutPrefix(strings.TrimSpace(s), "bytes ")
	if !found {
		return
	}
	rng, tot, found := strings.Cut(s, "/")
	if !found {
		return
	}
	a, _, found := strings.Cut(rng, "-")
	if !found {
		return
	}
	start, err := strconv.ParseInt(strings.TrimSpace(a), 10, 64)
	if err != nil {
		return
	}
	if total, err = strconv.ParseInt(strings.TrimSpace(tot), 10, 64); err != nil {
		total = -1
	}
	return start, total, true
}

type ftpBody struct {
	*ftp.Response
	c    *ftp.ServerConn
	stop func() bool
}

func (b *ftpBody) Close() error {
	b.stop()
	b.Response.SetDeadline(time.Now().Add(2 * time.Second))
	err := b.Response.Close()
	b.c.Quit()
	return err
}

func (r *request) openFTP(ctx context.Context, off int64) (io.ReadCloser, *remote, error) {
	u, err := url.Parse(r.url)
	if err != nil {
		return nil, nil, &fatalError{"The address is not valid."}
	}
	host := u.Host
	if u.Port() == "" {
		host = net.JoinHostPort(u.Hostname(), "21")
	}
	c, err := ftp.Dial(host, ftp.DialWithContext(ctx), ftp.DialWithTimeout(20*time.Second))
	if err != nil {
		return nil, nil, err
	}
	user, pass := "anonymous", "anonymous"
	if u.User != nil {
		user = u.User.Username()
		pass, _ = u.User.Password()
	} else if r.secret.Username != "" {
		user, pass = r.secret.Username, r.secret.Password
	}
	if err = c.Login(user, pass); err != nil {
		c.Quit()
		return nil, nil, &fatalError{"The FTP server refused the login: " + err.Error()}
	}
	m := &remote{size: -1, name: nameFromURL(r.url), finalURL: r.url}
	if n, e := c.FileSize(u.Path); e == nil {
		m.size, m.resumable = n, n > 0
	}
	res, err := c.RetrFrom(u.Path, uint64(off))
	if err != nil {
		c.Quit()
		return nil, nil, err
	}
	stop := context.AfterFunc(ctx, func() { res.SetDeadline(time.Now()) })
	return &ftpBody{res, c, stop}, m, nil
}
