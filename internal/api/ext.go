package api

import (
	"errors"
	"net/url"
	"strings"
	"time"

	"grabtide/internal/brand"
	"grabtide/internal/engine"
)

// extRoutes are the only calls the browser link program passes on.
func (s *Server) extRoutes() {
	on(s, "ext.config", func(none) (any, error) {
		s.mu.Lock()
		s.lastExt = time.Now()
		s.mu.Unlock()
		c := s.M.Settings()
		active := 0
		for _, v := range s.M.List() {
			if v.Status == engine.Downloading {
				active++
			}
		}
		return map[string]any{"name": brand.B.Name, "version": brand.B.Version, "capture": c.Capture, "exts": c.CaptureExts,
			"minKB": c.CaptureMinKB, "excluded": c.ExcludedSites, "videoPanel": c.VideoPanel, "active": active}, nil
	})
	on(s, "ext.capture", func(r engine.AddRequest) (any, error) {
		if !strings.HasPrefix(r.URL, "http://") && !strings.HasPrefix(r.URL, "https://") {
			return nil, errors.New("only web addresses can be sent from the browser")
		}
		// The browser may suggest a name, but not where files are stored.
		r.Dir, r.Category, r.Queue, r.LockName = "", "", "", false
		mode := "start"
		if s.M.Settings().ShowCapture {
			mode = "ask"
		}
		return s.add(r, mode)
	})
	on(s, "ext.links", func(r linkSet) (any, error) {
		var ok []link
		seen := map[string]bool{}
		for _, l := range r.Links {
			if u, err := url.Parse(l.URL); err == nil && (u.Scheme == "http" || u.Scheme == "https") && !seen[l.URL] {
				seen[l.URL] = true
				ok = append(ok, l)
			}
		}
		if len(ok) == 0 {
			return nil, errors.New("no links were found on this page")
		}
		r.Links = ok
		s.OfferLinks(r)
		return len(ok), nil
	})
	on(s, "ext.set", func(r struct {
		Capture *bool  `json:"capture"`
		Exclude string `json:"exclude"`
		Include string `json:"include"`
	}) (any, error) {
		c := s.M.Settings()
		if r.Capture != nil {
			c.Capture = *r.Capture
		}
		var sites []string
		for _, h := range c.ExcludedSites {
			if h != r.Include && h != r.Exclude {
				sites = append(sites, h)
			}
		}
		if r.Exclude != "" {
			sites = append(sites, r.Exclude)
		}
		c.ExcludedSites = sites
		return nil, s.M.SetSettings(c)
	})
	on(s, "ext.show", func(none) (any, error) { s.W.Open("main", ""); return nil, nil })
}
