// Package api connects the interface and the browser link to the engine over
// a private address on this computer. Every call needs the instance token.
package api

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"grabtide/internal/brand"
	"grabtide/internal/engine"
	"grabtide/internal/platform"
)

// Windows shows a page of the interface in its own window.
type Windows interface {
	Open(view, id string)
}

type Server struct {
	M      *engine.Manager
	W      Windows
	Quit   func()
	Token  string
	Port   int
	ExtDir string

	mu       sync.Mutex
	links    map[string]linkSet
	power    string // pending "shutdown", "sleep" or "exit"
	powerAt  time.Time
	powerOff *time.Timer
	lastExt  time.Time
	fns      map[string]func(json.RawMessage) (any, error)
}

type link struct {
	URL    string `json:"url"`
	Text   string `json:"text"`
	Cookie string `json:"cookie,omitempty"`
}

type linkSet struct {
	Links     []link `json:"links"`
	Referer   string `json:"referer"`
	UserAgent string `json:"userAgent"`
}

func Token() string {
	b := make([]byte, 24)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// Listen binds a free port on the loopback address and serves in the background.
func (s *Server) Listen(files fs.FS) error {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	s.Port = l.Addr().(*net.TCPAddr).Port
	s.links = map[string]linkSet{}
	s.routes()
	mux := http.NewServeMux()
	mux.Handle("/", http.FileServerFS(files))
	mux.HandleFunc("/api/", s.call)
	host := fmt.Sprintf("127.0.0.1:%d", s.Port)
	srv := &http.Server{ReadHeaderTimeout: 10 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != host { // stops DNS rebinding
			http.Error(w, "wrong host", http.StatusForbidden)
			return
		}
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; frame-ancestors 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cache-Control", "no-store")
		mux.ServeHTTP(w, r)
	})}
	go srv.Serve(l)
	return nil
}

func (s *Server) URL(view, id string) string {
	q := url.Values{"view": {view}, "id": {id}}
	page := "dialog.html?" + q.Encode()
	if view == "main" {
		page = ""
	}
	// The token travels in the fragment, which is never sent over the network.
	return fmt.Sprintf("http://127.0.0.1:%d/%s#t=%s", s.Port, page, s.Token)
}

func (s *Server) call(w http.ResponseWriter, r *http.Request) {
	if subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Token")), []byte(s.Token)) != 1 {
		http.Error(w, "not allowed", http.StatusUnauthorized)
		return
	}
	fn := s.fns[strings.TrimPrefix(r.URL.Path, "/api/")]
	if fn == nil || r.Method != "POST" {
		http.NotFound(w, r)
		return
	}
	var body json.RawMessage
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<20)).Decode(&body); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	out, err := fn(body)
	res := map[string]any{"ok": err == nil, "data": out}
	if err != nil {
		res["error"] = err.Error()
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(res)
}

// on registers a typed handler.
func on[T any](s *Server, name string, f func(T) (any, error)) {
	s.fns[name] = func(b json.RawMessage) (any, error) {
		var v T
		if err := json.Unmarshal(b, &v); err != nil {
			return nil, errors.New("the request could not be read")
		}
		return f(v)
	}
}

type none struct{}
type byID struct {
	ID string `json:"id"`
}
type byIDs struct {
	IDs   []string `json:"ids"`
	Files bool     `json:"files"`
}

func (s *Server) each(ids []string, f func(string) error) error {
	var first error
	for _, id := range ids {
		if err := f(id); err != nil && first == nil {
			first = err
		}
	}
	return first
}

func (s *Server) routes() {
	m := s.M
	s.fns = map[string]func(json.RawMessage) (any, error){}

	on(s, "meta", func(none) (any, error) {
		return map[string]any{"name": brand.B.Name, "version": brand.B.Version, "contact": brand.B.Contact, "extDir": s.ExtDir}, nil
	})
	on(s, "state", func(none) (any, error) {
		set := m.Settings()
		s.mu.Lock()
		linked := time.Since(s.lastExt) < 3*time.Minute
		s.mu.Unlock()
		return map[string]any{"items": m.List(), "queues": m.Queues(), "linked": linked, "limitOn": set.LimitOn, "limitKB": set.LimitKB, "theme": set.Theme}, nil
	})
	on(s, "item", func(r byID) (any, error) { return m.Get(r.ID) })
	on(s, "add", func(r struct {
		engine.AddRequest
		Mode string `json:"mode"` // "ask", "start", "queue", "later"
	}) (any, error) {
		return s.add(r.AddRequest, r.Mode)
	})
	on(s, "batch", func(r struct {
		Pattern string `json:"pattern"`
	}) (any, error) {
		return engine.ExpandBatch(r.Pattern)
	})
	on(s, "probe", func(r byID) (any, error) {
		if err := m.Probe(r.ID); err != nil {
			return nil, err
		}
		return m.Get(r.ID)
	})
	on(s, "variants", func(r byID) (any, error) { return m.Variants(r.ID) })
	on(s, "confirm", func(r struct {
		byID
		Mode string `json:"mode"`
	}) (any, error) {
		return nil, s.begin(r.ID, r.Mode)
	})
	on(s, "discard", func(r byID) (any, error) {
		if m.IsPending(r.ID) {
			return nil, m.Delete(r.ID, false)
		}
		return nil, nil
	})
	on(s, "start", func(r byIDs) (any, error) { return nil, s.each(r.IDs, m.Start) })
	on(s, "stop", func(r byIDs) (any, error) { return nil, s.each(r.IDs, m.Stop) })
	on(s, "stopAll", func(none) (any, error) { m.StopAll(); return nil, nil })
	on(s, "restart", func(r byIDs) (any, error) { return nil, s.each(r.IDs, m.Restart) })
	on(s, "delete", func(r byIDs) (any, error) {
		return nil, s.each(r.IDs, func(id string) error { return m.Delete(id, r.Files) })
	})
	on(s, "update", func(r struct {
		byID
		engine.Patch
	}) (any, error) {
		return nil, m.Update(r.ID, r.Patch)
	})
	on(s, "move", func(r struct {
		byID
		Delta int `json:"delta"`
	}) (any, error) {
		return nil, m.Move(r.ID, r.Delta)
	})
	on(s, "open", func(r byID) (any, error) {
		v, err := s.done(r.ID)
		if err != nil {
			return nil, err
		}
		return nil, platform.Open(v.Path)
	})
	on(s, "reveal", func(r byID) (any, error) {
		v, err := m.Get(r.ID)
		if err != nil {
			return nil, err
		}
		return nil, platform.Reveal(v.Path)
	})
	on(s, "pickFolder", func(r struct {
		Start string `json:"start"`
	}) (any, error) {
		return platform.PickFolder(r.Start)
	})
	on(s, "writeMail", func(none) (any, error) { return nil, platform.Open("mailto:" + brand.B.Contact) })
	on(s, "openExtDir", func(none) (any, error) { return nil, platform.Open(s.ExtDir) })
	on(s, "window", func(r struct {
		View string `json:"view"`
		ID   string `json:"id"`
	}) (any, error) {
		s.W.Open(r.View, r.ID)
		return nil, nil
	})
	on(s, "settings", func(none) (any, error) { return m.Settings(), nil })
	on(s, "saveSettings", func(v engine.Settings) (any, error) {
		if err := m.SetSettings(v); err != nil {
			return nil, err
		}
		return nil, platform.SetAutostart(v.Autostart)
	})
	on(s, "limit", func(r struct {
		On bool  `json:"on"`
		KB int64 `json:"kb"`
	}) (any, error) {
		v := m.Settings()
		v.LimitOn = r.On
		if r.KB > 0 {
			v.LimitKB = r.KB
		}
		return nil, m.SetSettings(v)
	})
	on(s, "saveQueues", func(q []engine.Queue) (any, error) { return nil, m.SetQueues(q) })
	on(s, "runQueue", func(r struct {
		byID
		On bool `json:"on"`
	}) (any, error) {
		return nil, m.RunQueue(r.ID, r.On)
	})
	on(s, "power", func(none) (any, error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		return map[string]any{"action": s.power, "seconds": int(time.Until(s.powerAt).Seconds())}, nil
	})
	on(s, "cancelPower", func(none) (any, error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.powerOff != nil {
			s.powerOff.Stop()
		}
		s.power = ""
		return nil, nil
	})
	on(s, "links", func(r byID) (any, error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		set, ok := s.links[r.ID]
		if !ok {
			return nil, errors.New("this list of links is no longer available")
		}
		c := set
		c.Links = append([]link{}, set.Links...)
		for i := range c.Links {
			c.Links[i].Cookie = ""
		}
		return c, nil
	})
	on(s, "addLinks", func(r struct {
		byID
		Picked   []int  `json:"picked"`
		Queue    string `json:"queue"`
		Category string `json:"category"`
		Start    bool   `json:"start"`
	}) (any, error) {
		return nil, s.addLinks(r.ID, r.Picked, r.Queue, r.Category, r.Start)
	})
	on(s, "quit", func(none) (any, error) {
		time.AfterFunc(100*time.Millisecond, s.Quit)
		return nil, nil
	})
	s.extRoutes()
}

func (s *Server) done(id string) (engine.View, error) {
	v, err := s.M.Get(id)
	if err == nil && v.Status != engine.Complete {
		err = errors.New("the file is not finished yet")
	}
	return v, err
}

func (s *Server) add(r engine.AddRequest, mode string) (string, error) {
	r.Status = engine.Pending
	id, err := s.M.Add(r)
	if err != nil {
		return "", err
	}
	if mode == "ask" {
		s.W.Open("capture", id)
		return id, nil
	}
	return id, s.begin(id, mode)
}

func (s *Server) begin(id, mode string) error {
	if err := s.M.Confirm(id); err != nil {
		return err
	}
	switch mode {
	case "start":
		if err := s.M.Start(id); err != nil {
			return err
		}
		if s.M.Settings().ShowProgress {
			s.W.Open("progress", id)
		}
	case "queue":
		v, err := s.M.Get(id)
		if err != nil {
			return err
		}
		q := v.Queue
		if q == "" {
			q = s.M.Queues()[0].ID
		}
		return s.M.Update(id, engine.Patch{Queue: &q})
	}
	return nil
}

func (s *Server) addLinks(id string, picked []int, queue, category string, start bool) error {
	s.mu.Lock()
	set, ok := s.links[id]
	delete(s.links, id)
	s.mu.Unlock()
	if !ok {
		return errors.New("this list of links is no longer available")
	}
	if queue == "" {
		queue = s.M.Queues()[0].ID
	}
	for _, i := range picked {
		if i < 0 || i >= len(set.Links) {
			continue
		}
		l := set.Links[i]
		s.M.Add(engine.AddRequest{URL: l.URL, Cookie: l.Cookie, Referer: set.Referer, PageURL: set.Referer,
			UserAgent: set.UserAgent, Queue: queue, Category: category, Description: l.Text, Status: engine.Queued})
	}
	if start {
		return s.M.RunQueue(queue, true)
	}
	return nil
}

// OfferLinks opens the picker window for a list of links.
func (s *Server) OfferLinks(set linkSet) {
	id := Token()[:12]
	s.mu.Lock()
	s.links[id] = set
	s.mu.Unlock()
	s.W.Open("links", id)
}

// SchedulePower gives the user a minute to cancel.
func (s *Server) SchedulePower(action string) {
	s.mu.Lock()
	s.power, s.powerAt = action, time.Now().Add(60*time.Second)
	s.powerOff = time.AfterFunc(60*time.Second, func() {
		s.mu.Lock()
		a := s.power
		s.power = ""
		s.mu.Unlock()
		if a == "" {
			return
		}
		s.M.StopAll()
		s.M.Save()
		if a != "exit" {
			platform.Power(a)
		}
		if a != "sleep" {
			s.Quit()
		}
	})
	s.mu.Unlock()
	s.W.Open("power", "")
}

// OfferText is called with copied text when clipboard watching is on.
func (s *Server) OfferText(t string) {
	t = strings.TrimSpace(t)
	if strings.ContainsAny(t, " \r\n\t") {
		return
	}
	u, err := url.Parse(t)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https" && u.Scheme != "ftp") {
		return
	}
	if s.wanted(filepath.Ext(u.Path)) {
		s.add(engine.AddRequest{URL: t}, "ask")
	}
}

func (s *Server) wanted(ext string) bool {
	ext = strings.ToLower(strings.TrimPrefix(ext, "."))
	for _, e := range s.M.Settings().CaptureExts {
		if e == ext && ext != "" {
			return true
		}
	}
	return false
}
