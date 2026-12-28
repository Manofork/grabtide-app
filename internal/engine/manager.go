package engine

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Hooks connect the engine to the operating system and the interface.
// Every hook is optional and is called without the manager lock held,
// except PreparePart.
type Hooks struct {
	Protect, Unprotect func([]byte) ([]byte, error)
	SystemProxy        func(*http.Request) (*url.URL, error)
	PreparePart        func(*os.File)
	MarkFromWeb        func(path, url, referer string)
	HideWindow         func(*exec.Cmd)
	FreeSpace          func(dir string) (int64, bool)
	Started, Finished  func(id string)
	QueueDone          func(action string)
}

type Manager struct {
	Hooks Hooks

	mu       sync.Mutex
	dir      string
	items    []*Item
	queues   []*Queue
	settings Settings
	client   *http.Client
	jar      http.CookieJar
	global   *Limiter
	dirty    bool
	saveMu   sync.Mutex
	finalMu  sync.Mutex
	stop     chan struct{}
}

var errGone = errors.New("that download is no longer in the list")

type state struct {
	Items    []*Item  `json:"items"`
	Queues   []*Queue `json:"queues"`
	Settings Settings `json:"settings"`
	Logins   []byte   `json:"logins,omitempty"`
}

func New(dir string, h Hooks) (*Manager, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	jar, _ := cookiejar.New(nil)
	m := &Manager{Hooks: h, dir: dir, settings: DefaultSettings(), global: &Limiter{}, jar: jar, stop: make(chan struct{})}
	m.load()
	if len(m.queues) == 0 {
		m.queues = []*Queue{{ID: "main", Name: "Main queue", MaxActive: 3, StartAt: "23:00", StopAt: "07:00", OnDone: "none"}}
	}
	m.applySettings()
	go m.loop()
	return m, nil
}

func (m *Manager) file() string { return filepath.Join(m.dir, "state.json") }

func (m *Manager) load() {
	b, err := os.ReadFile(m.file())
	if err != nil {
		return
	}
	s := state{Settings: m.settings}
	if err := json.Unmarshal(b, &s); err != nil {
		os.Rename(m.file(), m.file()+".damaged")
		return
	}
	m.settings, m.queues = s.Settings, s.Queues
	m.settings.Logins = nil
	if len(s.Logins) > 0 {
		json.Unmarshal(m.unprotect(s.Logins), &m.settings.Logins)
	}
	for _, it := range s.Items {
		if it == nil || it.Status == Pending {
			continue
		}
		if it.Status == Downloading {
			it.Status = Paused
		}
		if len(it.Enc) > 0 {
			json.Unmarshal(m.unprotect(it.Enc), &it.secret)
			it.Enc = nil
		}
		it.limit = &Limiter{}
		it.limit.Set(it.SpeedLimit)
		m.items = append(m.items, it)
	}
	for _, q := range m.queues {
		q.Running = false
	}
}

func (m *Manager) protect(b []byte) []byte {
	if m.Hooks.Protect == nil {
		return b
	}
	out, err := m.Hooks.Protect(b)
	if err != nil {
		return nil
	}
	return out
}

func (m *Manager) unprotect(b []byte) []byte {
	if m.Hooks.Unprotect == nil {
		return b
	}
	out, _ := m.Hooks.Unprotect(b)
	return out
}

// Save writes the state atomically. Part files are flushed after the
// snapshot is taken, so the recorded progress never runs ahead of the disk.
func (m *Manager) Save() error {
	m.saveMu.Lock()
	defer m.saveMu.Unlock()
	m.mu.Lock()
	var files []*os.File
	s := state{Queues: m.queues, Settings: m.settings}
	s.Settings.Logins = nil
	if len(m.settings.Logins) > 0 {
		b, _ := json.Marshal(m.settings.Logins)
		s.Logins = m.protect(b)
	}
	for _, it := range m.items {
		if it.Status == Pending {
			continue
		}
		c := *it
		if it.secret != (Secrets{}) {
			b, _ := json.Marshal(it.secret)
			c.Enc = m.protect(b)
		}
		s.Items = append(s.Items, &c)
		if it.run != nil && it.run.f != nil {
			files = append(files, it.run.f)
		}
	}
	b, err := json.MarshalIndent(s, "", " ")
	m.dirty = false
	m.mu.Unlock()
	if err != nil {
		return err
	}
	for _, f := range files {
		f.Sync()
	}
	tmp := m.file() + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, m.file())
}

func (m *Manager) applySettings() {
	s := &m.settings
	s.MaxConns = min(max(s.MaxConns, 1), 32)
	s.Retries = min(max(s.Retries, 0), 1000)
	s.TimeoutSec = min(max(s.TimeoutSec, 5), 600)
	if s.UserAgent == "" {
		s.UserAgent = DefaultSettings().UserAgent
	}
	old := m.client
	m.client = newClient(s, m.Hooks.SystemProxy)
	m.client.Jar = m.jar
	if old != nil {
		old.CloseIdleConnections()
	}
	if s.LimitOn {
		m.global.Set(max64(1, s.LimitKB) * 1024)
	} else {
		m.global.Set(0)
	}
	m.dirty = true
}

func (m *Manager) Settings() Settings {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.settings
}

func (m *Manager) SetSettings(s Settings) error {
	if s.ProxyMode == "manual" {
		if _, err := parseProxy(s.ProxyURL); err != nil {
			return err
		}
	}
	for _, c := range s.Categories {
		if c.Name == "" || !filepath.IsAbs(c.Dir) {
			return fmt.Errorf("category %q needs a full folder path", c.Name)
		}
	}
	if len(s.Categories) == 0 || s.Categories[0].Name != General {
		return errors.New("the General category cannot be removed")
	}
	m.mu.Lock()
	m.settings = s
	m.applySettings()
	m.mu.Unlock()
	return m.Save()
}

func (m *Manager) loop() {
	tick := time.NewTicker(500 * time.Millisecond)
	defer tick.Stop()
	n := 0
	last := time.Now()
	for {
		select {
		case <-m.stop:
			return
		case <-tick.C:
		}
		now := time.Now()
		m.sampleSpeeds(now.Sub(last).Seconds())
		last = now
		m.runQueues(now)
		if n++; n%10 == 0 {
			m.mu.Lock()
			d := m.dirty
			m.mu.Unlock()
			if d {
				m.Save()
			}
		}
	}
}

func (m *Manager) sampleSpeeds(dt float64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, it := range m.items {
		if it.Status != Downloading {
			it.speed = 0
			it.sample = it.Done
			continue
		}
		v := float64(it.Done-it.sample) / dt
		it.sample = it.Done
		if v < 0 {
			v = 0
		}
		if it.speed == 0 {
			it.speed = v
		} else {
			it.speed += (v - it.speed) * 0.25
		}
	}
}

// Close pauses everything and saves.
func (m *Manager) Close() {
	close(m.stop)
	m.StopAll()
	m.Save()
}

func (m *Manager) find(id string) *Item {
	for _, it := range m.items {
		if it.ID == id {
			return it
		}
	}
	return nil
}

type AddRequest struct {
	URL         string `json:"url"`
	Kind        string `json:"kind"`
	FileName    string `json:"fileName"`
	Dir         string `json:"dir"`
	Category    string `json:"category"`
	Queue       string `json:"queue"`
	Description string `json:"description"`
	Referer     string `json:"referer"`
	UserAgent   string `json:"userAgent"`
	PageURL     string `json:"pageUrl"`
	Cookie      string `json:"cookie"`
	Username    string `json:"username"`
	Password    string `json:"password"`
	Mime        string `json:"mime"`
	Size        int64  `json:"size"`
	LockName    bool   `json:"lockName"`
	Status      Status `json:"-"`
}

var errUnknownKind = &fatalError{"This kind of download is not supported."}

// Add puts a download in the list without starting it.
func (m *Manager) Add(r AddRequest) (string, error) {
	r.URL = strings.TrimSpace(r.URL)
	u, err := url.Parse(r.URL)
	if err != nil || u.Host == "" {
		return "", errors.New("that is not a valid download address")
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https", "ftp":
	default:
		return "", errors.New("only http, https and ftp addresses can be downloaded")
	}
	if r.Dir != "" && !filepath.IsAbs(r.Dir) {
		return "", errors.New("the folder must be a full path")
	}
	if r.Kind != "" && r.Kind != "file" && r.Kind != "hls" {
		return "", errUnknownKind
	}
	// Credentials typed into the address go to the encrypted store instead.
	if u.User != nil {
		if r.Username == "" {
			r.Username = u.User.Username()
			r.Password, _ = u.User.Password()
		}
		u.User = nil
		r.URL = u.String()
	}
	id := make([]byte, 8)
	rand.Read(id)
	it := &Item{ID: hex.EncodeToString(id), URL: r.URL, Kind: r.Kind, Queue: r.Queue, Description: r.Description,
		Referer: r.Referer, UserAgent: strings.NewReplacer("\r", "", "\n", "").Replace(r.UserAgent), PageURL: r.PageURL,
		Size: -1, Status: r.Status, Added: time.Now(), limit: &Limiter{},
		secret: Secrets{Cookie: r.Cookie, Username: r.Username, Password: r.Password}}
	if r.Size > 0 {
		it.Size = r.Size
	}
	if it.Kind == "" {
		it.Kind = "file"
	}
	if it.Kind == "file" {
		if strings.HasSuffix(strings.ToLower(u.Path), ".m3u8") {
			it.Kind = "hls"
		}
	}
	if it.Status == "" {
		it.Status = Paused
	}
	name := CleanName(filepath.Base(strings.ReplaceAll(r.FileName, "\\", "/")))
	if r.FileName == "" {
		name = nameFromURL(r.URL)
	}
	if name == "" || name == "_" {
		name = "download"
	}
	if it.Kind != "file" {
		if e := extOf(name); isMedia(e) {
			name = strings.TrimSuffix(name, filepath.Ext(name))
		}
		name += ".mp4"
	} else if !plausibleExt(name) && extFor(r.Mime) != "" {
		name += extFor(r.Mime)
	}
	it.FileName, it.NameLocked = name, r.LockName
	m.mu.Lock()
	defer m.mu.Unlock()
	cat := m.settings.categoryFor(name)
	if r.Category != "" {
		cat = m.settings.category(r.Category)
	}
	it.Category, it.Dir = cat.Name, cat.Dir
	it.DirLocked = r.Dir != "" || r.Category != ""
	if r.Dir != "" {
		it.Dir = filepath.Clean(r.Dir)
	}
	it.Order = time.Now().UnixNano()
	m.items = append(m.items, it)
	m.dirty = true
	return it.ID, nil
}

// apply stores what the server said. It returns a message when the answer is
// clearly not the wanted file. Caller holds m.mu.
func (m *Manager) apply(it *Item, r *remote) string {
	ct, _, _ := mime.ParseMediaType(r.contentType)
	if ct == "text/html" && !r.attachment {
		if e := extOf(it.FileName); e != "" && e != "html" && e != "htm" && m.settings.categoryFor(it.FileName).Name != General {
			return "The site sent a web page instead of the file. The link may have expired or you may need to sign in. Try Refresh download address."
		}
	}
	it.Size, it.ETag, it.LastModified = r.size, r.etag, r.lastModified
	it.Resumable = "no"
	if r.resumable {
		it.Resumable = "yes"
	}
	if !it.NameLocked {
		name := r.name
		// A name the browser worked out beats one guessed from the address.
		if !r.attachment && plausibleExt(it.FileName) {
			name = it.FileName
		}
		if name == "" {
			name = it.FileName
		}
		if !plausibleExt(name) {
			name += extFor(r.contentType)
		}
		it.FileName = name
	}
	return ""
}

// place picks the category folder from the final name. The part file lives in
// the destination folder, so this only happens before data is written.
func (m *Manager) place(it *Item) {
	if !it.DirLocked {
		c := m.settings.categoryFor(it.FileName)
		it.Category, it.Dir = c.Name, c.Dir
	}
}

func (m *Manager) requestFor(it *Item) *request {
	r := &request{client: m.client, url: it.URL, referer: it.Referer, userAgent: it.UserAgent, secret: it.secret}
	if r.userAgent == "" {
		r.userAgent = m.settings.UserAgent
	}
	if r.secret.Username == "" {
		if u, err := url.Parse(it.URL); err == nil {
			h := strings.ToLower(u.Hostname())
			for _, l := range m.settings.Logins {
				lh := strings.ToLower(l.Host)
				if lh != "" && (h == lh || strings.HasSuffix(h, "."+lh)) {
					r.secret.Username, r.secret.Password = l.Username, l.Password
				}
			}
		}
	}
	return r
}

// Probe asks the server for name and size without downloading.
func (m *Manager) Probe(id string) error {
	m.mu.Lock()
	it := m.find(id)
	if it == nil {
		m.mu.Unlock()
		return errGone
	}
	if it.Kind != "file" || it.Status == Downloading || len(it.Segments) > 0 {
		m.mu.Unlock()
		return nil
	}
	req := m.requestFor(it)
	m.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	body, r, err := req.open(ctx, 0)
	if err != nil {
		return err
	}
	cancel()
	body.Close()
	m.mu.Lock()
	defer m.mu.Unlock()
	if it.Status == Downloading {
		return nil
	}
	if msg := m.apply(it, r); msg != "" {
		return errors.New(msg)
	}
	m.place(it)
	return nil
}

// Start begins or resumes a download right away.
func (m *Manager) Start(id string) error {
	m.mu.Lock()
	it := m.find(id)
	if it == nil {
		m.mu.Unlock()
		return errGone
	}
	if it.Status == Downloading || it.Status == Complete || it.run != nil {
		m.mu.Unlock()
		return nil
	}
	conns := it.MaxConns
	if conns <= 0 {
		conns = m.settings.MaxConns
	}
	ctx, cancel := context.WithCancel(context.Background())
	t := &transfer{m: m, it: it, req: m.requestFor(it), ctx: ctx, cancel: cancel, allowed: min(conns, 32),
		done: make(chan struct{}), timeout: time.Duration(m.settings.TimeoutSec) * time.Second, retries: m.settings.Retries}
	it.run, it.Status, it.Error, it.LastTry = t, Downloading, "", time.Now()
	it.sample, it.speed = it.Done, 0
	m.dirty = true
	m.mu.Unlock()
	go m.execute(t)
	if m.Hooks.Started != nil {
		m.Hooks.Started(id)
	}
	return nil
}

func (m *Manager) execute(t *transfer) {
	it := t.it
	defer close(t.done)
	defer t.cancel()
	var err error
	switch it.Kind {
	case "hls":
		err = t.runHLS()
	case "file":
		err = t.runFile()
	default:
		err = errUnknownKind
	}
	finished := false
	if err == nil {
		err = m.finalize(it)
		finished = err == nil
	}
	m.mu.Lock()
	it.run = nil
	for _, s := range it.Segments {
		s.owned, s.state = false, ""
	}
	switch {
	case finished:
	case errors.Is(err, context.Canceled) && t.err == nil:
		if it.Status == Downloading {
			it.Status = Paused
		}
	default:
		it.Status, it.Error = Failed, friendly(err)
	}
	path, u, ref := it.path(), it.URL, it.PageURL
	m.dirty = true
	m.mu.Unlock()
	if finished && m.Hooks.MarkFromWeb != nil {
		m.Hooks.MarkFromWeb(path, u, ref)
	}
	m.Save()
	if finished && m.Hooks.Finished != nil {
		m.Hooks.Finished(it.ID)
	}
}

func friendly(err error) string {
	s := err.Error()
	switch {
	case strings.Contains(s, "no such host"):
		return "The server address could not be found. Check your internet connection."
	case strings.Contains(s, "unexpected EOF"):
		return "The connection was cut before the file was complete."
	case strings.Contains(s, "Client.Timeout"), strings.Contains(s, "i/o timeout"), strings.Contains(s, "deadline exceeded"):
		return "The server took too long to answer."
	}
	return s
}

// finalize gives the finished part file its real name. The move can take a
// while between drives, so it runs without the lock; it.run is still set and
// keeps everyone else away from the file.
func (m *Manager) finalize(it *Item) error {
	m.mu.Lock()
	old, size := it.partPath(), it.Size
	if it.Kind == "file" {
		m.place(it)
	}
	dir, name := it.Dir, it.FileName
	m.mu.Unlock()
	st, err := os.Stat(old)
	if err != nil {
		return err
	}
	if size >= 0 && st.Size() != size {
		return fmt.Errorf("the file has the wrong size (%d of %d bytes)", st.Size(), size)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	m.finalMu.Lock() // two downloads must not pick the same free name
	defer m.finalMu.Unlock()
	name = uniqueName(dir, name)
	if err := moveFile(old, filepath.Join(dir, name)); err != nil {
		return err
	}
	m.mu.Lock()
	it.FileName, it.Status, it.Finished, it.Segments = name, Complete, time.Now(), nil
	it.Size, it.Done = st.Size(), st.Size()
	it.secret = Secrets{} // no longer needed
	m.mu.Unlock()
	return nil
}

// Stop pauses a download and waits until its files are closed.
func (m *Manager) Stop(id string) error {
	m.mu.Lock()
	it := m.find(id)
	if it == nil {
		m.mu.Unlock()
		return errGone
	}
	if it.Status == Queued || it.Status == Downloading {
		it.Status = Paused
	}
	t := it.run
	m.dirty = true
	m.mu.Unlock()
	if t != nil {
		t.cancel()
		<-t.done
	}
	return nil
}

func (m *Manager) StopAll() {
	m.mu.Lock()
	var wait []*transfer
	for _, q := range m.queues {
		q.Running = false
	}
	for _, it := range m.items {
		if it.run != nil {
			it.Status = Paused
			it.run.cancel()
			wait = append(wait, it.run)
		}
	}
	m.dirty = true
	m.mu.Unlock()
	for _, t := range wait {
		<-t.done
	}
}

// Delete removes a download from the list. Partial data always goes; a
// finished file is only removed when withFile is set.
func (m *Manager) Delete(id string, withFile bool) error {
	if err := m.Stop(id); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for i, it := range m.items {
		if it.ID != id {
			continue
		}
		m.items = append(m.items[:i], m.items[i+1:]...)
		m.dirty = true
		if it.Status != Complete {
			dropParts(it)
		} else if withFile {
			if err := os.Remove(it.path()); err != nil && !os.IsNotExist(err) {
				return err
			}
		}
		break
	}
	return nil
}

func isMedia(ext string) bool {
	switch ext {
	case "mp4", "webm", "mkv", "m3u8", "mpd", "ts", "mov":
		return true
	}
	return false
}

func dropParts(it *Item) {
	p := it.partPath()
	os.Remove(p)
	os.Remove(p + "a")
	os.Remove(p + ".mp4")
	os.RemoveAll(p + "s")
}

// Restart throws away partial data and downloads again from the beginning.
func (m *Manager) Restart(id string) error {
	if err := m.Stop(id); err != nil {
		return err
	}
	m.mu.Lock()
	it := m.find(id)
	if it == nil {
		m.mu.Unlock()
		return errGone
	}
	dropParts(it)
	it.Segments, it.Done, it.Size, it.Resumable, it.Status, it.Error = nil, 0, -1, "", Paused, ""
	it.ETag, it.LastModified, it.HLSDone, it.HLSTotal = "", "", 0, 0
	m.mu.Unlock()
	return m.Start(id)
}

// Patch changes user editable fields. Nil fields are left alone.
type Patch struct {
	URL         *string `json:"url"`
	Cookie      *string `json:"cookie"`
	FileName    *string `json:"fileName"`
	Dir         *string `json:"dir"`
	Category    *string `json:"category"`
	Queue       *string `json:"queue"`
	Description *string `json:"description"`
	AudioURL    *string `json:"audioUrl"`
	MaxConns    *int    `json:"maxConns"`
	SpeedLimit  *int64  `json:"speedLimit"`
}

func (m *Manager) Update(id string, p Patch) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	it := m.find(id)
	if it == nil {
		return errGone
	}
	if p.URL != nil {
		u, err := url.Parse(strings.TrimSpace(*p.URL))
		if err != nil || u.Host == "" || !strings.Contains("http https ftp", strings.ToLower(u.Scheme)) {
			return errors.New("that is not a valid download address")
		}
		if it.run != nil {
			return errors.New("pause the download first")
		}
		if u.String() != it.URL {
			// Servers often tag the same file differently per link, so the
			// size is what decides whether the new address can continue it.
			it.URL, it.ETag, it.LastModified = u.String(), "", ""
			if p.Cookie == nil {
				it.secret.Cookie = ""
			}
		}
		if it.Status == Failed {
			it.Status, it.Error = Paused, ""
		}
	}
	if p.Cookie != nil {
		it.secret.Cookie = *p.Cookie
	}
	if p.Category != nil {
		c := m.settings.category(*p.Category)
		it.Category = c.Name
		it.DirLocked = true
		if p.Dir == nil && it.Status != Complete {
			if err := m.move(it, c.Dir); err != nil {
				return err
			}
		}
	}
	if p.Dir != nil {
		if !filepath.IsAbs(*p.Dir) {
			return errors.New("the folder must be a full path")
		}
		if err := m.move(it, filepath.Clean(*p.Dir)); err != nil {
			return err
		}
		it.DirLocked = true
	}
	if p.FileName != nil {
		n := CleanName(*p.FileName)
		if n == "" {
			return errors.New("the file name is empty")
		}
		if n != it.FileName {
			if it.Status == Complete {
				if exists(filepath.Join(it.Dir, n)) {
					return errors.New("a file with that name already exists")
				}
				if err := os.Rename(it.path(), filepath.Join(it.Dir, n)); err != nil {
					return err
				}
			}
			it.FileName, it.NameLocked = n, true
		}
	}
	if p.Queue != nil {
		it.Queue = *p.Queue
		if it.Queue != "" && (it.Status == Paused || it.Status == Failed) {
			it.Status, it.Error = Queued, ""
		} else if it.Queue == "" && it.Status == Queued {
			it.Status = Paused
		}
	}
	if p.Description != nil {
		it.Description = *p.Description
	}
	if p.AudioURL != nil {
		it.AudioURL = *p.AudioURL
	}
	if p.MaxConns != nil {
		it.MaxConns = min(max(*p.MaxConns, 0), 32)
	}
	if p.SpeedLimit != nil {
		it.SpeedLimit = max64(0, *p.SpeedLimit)
		it.limit.Set(it.SpeedLimit)
	}
	m.dirty = true
	return nil
}

// move changes the folder and takes existing data along.
func (m *Manager) move(it *Item, dir string) error {
	if dir == it.Dir {
		return nil
	}
	if it.run != nil {
		return errors.New("pause the download before moving it")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if it.Status == Complete {
		name := uniqueName(dir, it.FileName)
		if err := moveFile(it.path(), filepath.Join(dir, name)); err != nil {
			return err
		}
		it.FileName = name
	} else if old := it.partPath(); exists(old) {
		if err := moveFile(old, filepath.Join(dir, filepath.Base(old))); err != nil {
			return err
		}
	}
	os.RemoveAll(it.partPath() + "s") // video parts are fetched again
	it.Dir = dir
	return nil
}

// Confirm turns a pending capture into a normal entry.
func (m *Manager) Confirm(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	it := m.find(id)
	if it == nil {
		return errGone
	}
	if it.Status == Pending {
		it.Status = Paused
		m.dirty = true
	}
	return nil
}

func (m *Manager) IsPending(id string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	it := m.find(id)
	return it != nil && it.Status == Pending
}

// View is what the interface sees. It never contains cookies or passwords.
type View struct {
	Item
	Speed float64   `json:"speed"`
	ETA   int64     `json:"eta"` // seconds, -1 unknown
	Path  string    `json:"path"`
	Conns []ConnRow `json:"conns,omitempty"`
}

type ConnRow struct {
	Start int64  `json:"start"`
	End   int64  `json:"end"`
	Done  int64  `json:"done"`
	State string `json:"state"`
}

func (m *Manager) view(it *Item, full bool) View {
	v := View{Item: *it, Speed: it.speed, ETA: -1, Path: it.path()}
	v.Segments, v.Enc, v.secret, v.run, v.limit = nil, nil, Secrets{}, nil, nil
	if it.speed > 0 {
		if it.Size > 0 {
			v.ETA = int64(float64(it.Size-it.Done) / it.speed)
		} else if it.HLSTotal > 0 && it.HLSDone > 0 {
			left := float64(it.Done) / float64(it.HLSDone) * float64(it.HLSTotal-it.HLSDone)
			v.ETA = int64(left / it.speed)
		}
	}
	if full {
		for _, s := range it.Segments {
			v.Conns = append(v.Conns, ConnRow{s.Start, s.End, s.Done, s.state})
		}
	}
	return v
}

func (m *Manager) Get(id string) (View, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	it := m.find(id)
	if it == nil {
		return View{}, errGone
	}
	return m.view(it, true), nil
}

func (m *Manager) List() []View {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []View{}
	for _, it := range m.items {
		if it.Status != Pending {
			out = append(out, m.view(it, false))
		}
	}
	return out
}

func (m *Manager) Queues() []Queue {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []Queue{}
	for _, q := range m.queues {
		out = append(out, *q)
	}
	return out
}

func (m *Manager) SetQueues(qs []Queue) error {
	if len(qs) == 0 {
		return errors.New("keep at least one queue")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	old := map[string]*Queue{}
	for _, q := range m.queues {
		old[q.ID] = q
	}
	m.queues = nil
	for i := range qs {
		q := qs[i]
		if q.ID == "" || strings.TrimSpace(q.Name) == "" {
			return errors.New("every queue needs a name")
		}
		q.MaxActive = min(max(q.MaxActive, 1), 50)
		if o := old[q.ID]; o != nil {
			q.Running, q.lastStart, q.lastStop, q.didWork = o.Running, o.lastStart, o.lastStop, o.didWork
			delete(old, q.ID)
		}
		m.queues = append(m.queues, &q)
	}
	for _, it := range m.items {
		if old[it.Queue] != nil {
			it.Queue = m.queues[0].ID
		}
	}
	m.dirty = true
	return nil
}

// RunQueue starts or stops a queue. Stopping pauses its running downloads,
// which stay queued for the next start.
func (m *Manager) RunQueue(id string, on bool) error {
	m.mu.Lock()
	var q *Queue
	for _, x := range m.queues {
		if x.ID == id {
			q = x
		}
	}
	if q == nil {
		m.mu.Unlock()
		return errors.New("that queue does not exist")
	}
	q.Running, q.didWork = on, false
	var wait []*transfer
	for _, it := range m.items {
		if it.Queue != id {
			continue
		}
		if on && (it.Status == Paused || it.Status == Failed) {
			it.Status, it.Error = Queued, ""
		}
		if !on && it.run != nil {
			it.Status = Queued
			it.run.cancel()
			wait = append(wait, it.run)
		}
	}
	m.dirty = true
	m.mu.Unlock()
	for _, t := range wait {
		<-t.done
	}
	return nil
}

// Move shifts an item up (-1) or down (+1) inside its queue.
func (m *Manager) Move(id string, delta int) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	it := m.find(id)
	if it == nil {
		return errGone
	}
	list := m.queued(it.Queue, func(*Item) bool { return true })
	for i, x := range list {
		if x == it {
			if j := i + delta; j >= 0 && j < len(list) {
				x.Order, list[j].Order = list[j].Order, x.Order
				m.dirty = true
			}
			break
		}
	}
	return nil
}

func (m *Manager) queued(q string, ok func(*Item) bool) []*Item {
	var out []*Item
	for _, it := range m.items {
		if it.Queue == q && it.Status != Complete && it.Status != Pending && ok(it) {
			out = append(out, it)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Order < out[j].Order })
	return out
}

func (m *Manager) runQueues(now time.Time) {
	hm, day := now.Format("15:04"), now.Format("2006-01-02")
	var start, stop, begin []string
	var actions []string
	m.mu.Lock()
	for _, q := range m.queues {
		if q.ScheduleOn {
			today := len(q.Days) == 0
			for _, d := range q.Days {
				today = today || d == int(now.Weekday())
			}
			if today && hm == q.StartAt && q.lastStart != day+hm {
				q.lastStart = day + hm
				begin = append(begin, q.ID)
			}
			if q.StopAt != "" && hm == q.StopAt && q.lastStop != day+hm {
				q.lastStop = day + hm
				if q.Running {
					stop = append(stop, q.ID)
				}
			}
		}
		if !q.Running {
			continue
		}
		active := 0
		for _, it := range m.items {
			if it.Queue == q.ID && it.run != nil {
				active++
			}
		}
		wait := m.queued(q.ID, func(it *Item) bool { return it.Status == Queued && it.run == nil })
		for _, it := range wait {
			if active >= q.MaxActive {
				break
			}
			start = append(start, it.ID)
			active++
			q.didWork = true
		}
		if active == 0 {
			q.Running = false
			if q.didWork && q.OnDone != "none" && q.OnDone != "" {
				actions = append(actions, q.OnDone)
			}
			q.didWork = false
		}
	}
	m.mu.Unlock()
	for _, id := range begin {
		m.RunQueue(id, true)
	}
	for _, id := range stop {
		go m.RunQueue(id, false)
	}
	for _, id := range start {
		m.Start(id)
	}
	for _, a := range actions {
		if m.Hooks.QueueDone != nil {
			go m.Hooks.QueueDone(a)
		}
	}
}
