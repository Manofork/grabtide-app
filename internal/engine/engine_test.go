package engine

import (
	"bytes"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func newMgr(t *testing.T) *Manager {
	t.Helper()
	m, err := New(t.TempDir(), Hooks{})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	s := m.Settings()
	s.ProxyMode = "none"
	s.Retries = 3
	for i := range s.Categories {
		s.Categories[i].Dir = filepath.Join(dir, s.Categories[i].Name)
	}
	if err := m.SetSettings(s); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		defer func() { recover() }()
		m.Close()
	})
	return m
}

func add(t *testing.T, m *Manager, r AddRequest) string {
	t.Helper()
	id, err := m.Add(r)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func wait(t *testing.T, m *Manager, id string, want Status) View {
	t.Helper()
	for end := time.Now().Add(40 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		v, err := m.Get(id)
		if err != nil {
			t.Fatal(err)
		}
		if v.Status == want {
			return v
		}
		if v.Status == Failed && want != Failed {
			t.Fatalf("failed: %s", v.Error)
		}
	}
	v, _ := m.Get(id)
	t.Fatalf("still %s, want %s", v.Status, want)
	return v
}

func data(n int) []byte {
	b := make([]byte, n)
	rand.New(rand.NewSource(int64(n))).Read(b)
	return b
}

func same(t *testing.T, path string, want []byte) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("%s differs (%d vs %d bytes)", path, len(got), len(want))
	}
}

// slow serves content with ranges at a limited speed per connection.
func slow(d []byte, delay time.Duration, open, peak *int32) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(open, 1)
		defer atomic.AddInt32(open, -1)
		for p := atomic.LoadInt32(peak); n > p && !atomic.CompareAndSwapInt32(peak, p, n); p = atomic.LoadInt32(peak) {
		}
		w.Header().Set("ETag", `"v1"`)
		http.ServeContent(slowWriter{w, delay}, r, "f.zip", time.Time{}, bytes.NewReader(d))
	}
}

type slowWriter struct {
	http.ResponseWriter
	d time.Duration
}

func (s slowWriter) Write(b []byte) (int, error) { time.Sleep(s.d); return s.ResponseWriter.Write(b) }

func TestSegmentedDownload(t *testing.T) {
	d := data(24 << 20)
	var open, peak int32
	srv := httptest.NewServer(slow(d, 2*time.Millisecond, &open, &peak))
	defer srv.Close()
	m := newMgr(t)
	id := add(t, m, AddRequest{URL: srv.URL + "/f.zip"})
	m.Start(id)
	v := wait(t, m, id, Complete)
	same(t, v.Path, d)
	if peak < 6 {
		t.Errorf("only %d parallel connections", peak)
	}
	if v.Category != "Compressed" || filepath.Base(v.Path) != "f.zip" {
		t.Errorf("placed at %s", v.Path)
	}
}

func TestPauseResumeAcrossRestart(t *testing.T) {
	d := data(20 << 20)
	var open, peak int32
	srv := httptest.NewServer(slow(d, 25*time.Millisecond, &open, &peak))
	defer srv.Close()
	m := newMgr(t)
	id := add(t, m, AddRequest{URL: srv.URL + "/f.zip", Cookie: "a=b"})
	m.Start(id)
	time.Sleep(400 * time.Millisecond)
	for i := 0; i < 5; i++ { // hammer pause and resume
		m.Stop(id)
		m.Start(id)
		time.Sleep(50 * time.Millisecond)
	}
	m.Close()
	v, _ := m.Get(id)
	if v.Status != Paused || v.Done == 0 || v.Done >= int64(len(d)) {
		t.Fatalf("bad pause state %s %d", v.Status, v.Done)
	}
	m2, err := New(m.dir, Hooks{})
	if err != nil {
		t.Fatal(err)
	}
	defer m2.Close()
	if m2.find(id).secret.Cookie != "a=b" {
		t.Error("cookie lost")
	}
	m2.Start(id)
	v = wait(t, m2, id, Complete)
	same(t, v.Path, d)
}

func TestServerRefusesExtraConnections(t *testing.T) {
	d := data(12 << 20)
	var open, peak int32
	h := slow(d, 2*time.Millisecond, &open, &peak)
	var n int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if atomic.AddInt32(&n, 1) > 2 {
			atomic.AddInt32(&n, -1)
			http.Error(w, "busy", 503)
			return
		}
		defer atomic.AddInt32(&n, -1)
		h(w, r)
	}))
	defer srv.Close()
	m := newMgr(t)
	id := add(t, m, AddRequest{URL: srv.URL + "/f.zip"})
	m.Start(id)
	same(t, wait(t, m, id, Complete).Path, d)
}

func TestDroppedConnectionsRecover(t *testing.T) {
	d := data(8 << 20)
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		off := int64(0)
		fmt.Sscanf(r.Header.Get("Range"), "bytes=%d-", &off)
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", off, len(d)-1, len(d)))
		w.Header().Set("Content-Length", fmt.Sprint(int64(len(d))-off))
		w.WriteHeader(206)
		if atomic.AddInt32(&hits, 1)%2 == 1 { // cut every other response short
			w.Write(d[off:min(int64(len(d)), off+700_000)])
			w.(http.Flusher).Flush()
			panic(http.ErrAbortHandler)
		}
		w.Write(d[off:])
	}))
	defer srv.Close()
	m := newMgr(t)
	id := add(t, m, AddRequest{URL: srv.URL + "/f.zip"})
	m.Start(id)
	same(t, wait(t, m, id, Complete).Path, d)
}

func TestNoRangeSupportAndUnknownSize(t *testing.T) {
	d := data(3 << 20)
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Disposition", `attachment; filename*=UTF-8''r%C3%A9sum%C3%A9.pdf`)
		if atomic.AddInt32(&hits, 1) == 1 { // first try dies halfway
			w.Write(d[:1<<20])
			w.(http.Flusher).Flush()
			panic(http.ErrAbortHandler)
		}
		w.Write(d[:100])
		w.(http.Flusher).Flush() // forces chunked, so no length
		w.Write(d[100:])
	}))
	defer srv.Close()
	m := newMgr(t)
	id := add(t, m, AddRequest{URL: srv.URL + "/get?id=1"})
	m.Start(id)
	v := wait(t, m, id, Complete)
	same(t, v.Path, d)
	if v.FileName != "résumé.pdf" || v.Category != "Documents" {
		t.Errorf("name %q category %q", v.FileName, v.Category)
	}
}

func TestEmptyFile(t *testing.T) {
	srv := httptest.NewServer(slow(nil, 0, new(int32), new(int32)))
	defer srv.Close()
	m := newMgr(t)
	id := add(t, m, AddRequest{URL: srv.URL + "/f.zip"})
	m.Start(id)
	same(t, wait(t, m, id, Complete).Path, nil)
}

func TestChangedFileKeepsProgressAndRefreshWorks(t *testing.T) {
	d := data(16 << 20)
	var expired atomic.Bool
	var open, peak int32
	good := slow(d, 6*time.Millisecond, &open, &peak)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if expired.Load() && r.URL.Path != "/new.zip" {
			w.Header().Set("Content-Type", "text/html")
			w.Write([]byte("<html>please log in</html>"))
			return
		}
		good(w, r)
	}))
	defer srv.Close()
	m := newMgr(t)
	id := add(t, m, AddRequest{URL: srv.URL + "/f.zip"})
	m.Start(id)
	time.Sleep(300 * time.Millisecond)
	m.Stop(id)
	before, _ := m.Get(id)
	expired.Store(true)
	m.Start(id)
	v := wait(t, m, id, Failed)
	if v.Done < before.Done || v.Done == 0 {
		t.Fatalf("progress lost: %d -> %d", before.Done, v.Done)
	}
	u := srv.URL + "/new.zip"
	if err := m.Update(id, Patch{URL: &u}); err != nil {
		t.Fatal(err)
	}
	m.Start(id)
	same(t, wait(t, m, id, Complete).Path, d)

	id = add(t, m, AddRequest{URL: srv.URL + "/other.zip"}) // a login page is not a zip
	m.Start(id)
	if v := wait(t, m, id, Failed); !strings.Contains(v.Error, "web page") {
		t.Error(v.Error)
	}
}

func TestSpeedLimit(t *testing.T) {
	d := data(1 << 20)
	srv := httptest.NewServer(slow(d, 0, new(int32), new(int32)))
	defer srv.Close()
	m := newMgr(t)
	s := m.Settings()
	s.LimitOn, s.LimitKB = true, 512
	m.SetSettings(s)
	id := add(t, m, AddRequest{URL: srv.URL + "/f.zip"})
	at := time.Now()
	m.Start(id)
	same(t, wait(t, m, id, Complete).Path, d)
	if e := time.Since(at); e < 1700*time.Millisecond || e > 3*time.Second {
		t.Errorf("1 MB at 512 KB/s took %v", e)
	}
}

func TestQueueRespectsMaxActive(t *testing.T) {
	d := data(1 << 20)
	srv := httptest.NewServer(slow(d, 5*time.Millisecond, new(int32), new(int32)))
	defer srv.Close()
	m := newMgr(t)
	done := make(chan string, 1)
	m.Hooks.QueueDone = func(a string) { done <- a }
	qs := m.Queues()
	qs[0].MaxActive, qs[0].OnDone = 2, "exit"
	m.SetQueues(qs)
	for i := 0; i < 5; i++ {
		add(t, m, AddRequest{URL: srv.URL + "/f.zip", Queue: "main", Status: Queued})
	}
	m.RunQueue("main", true)
	most := 0
	for {
		n := 0
		for _, v := range m.List() {
			if v.Status == Downloading {
				n++
			}
		}
		most = max(most, n)
		select {
		case a := <-done:
			if a != "exit" || most > 2 {
				t.Errorf("action %s, %d active", a, most)
			}
			names := map[string]bool{}
			for _, v := range m.List() {
				same(t, v.Path, d)
				names[v.Path] = true
			}
			if len(names) != 5 {
				t.Errorf("names collided: %v", names)
			}
			return
		case <-time.After(20 * time.Millisecond):
		}
	}
}

func TestScheduleFiresOnce(t *testing.T) {
	m := newMgr(t)
	now := time.Date(2026, 1, 5, 23, 0, 0, 0, time.Local) // a Monday
	qs := m.Queues()
	qs[0].ScheduleOn, qs[0].StartAt, qs[0].Days = true, "23:00", []int{2}
	m.SetQueues(qs)
	id := add(t, m, AddRequest{URL: "http://127.0.0.1:1/f.zip", Queue: "main"})
	m.runQueues(now)
	if v, _ := m.Get(id); v.Status != Paused {
		t.Fatal("ran on the wrong day")
	}
	m.runQueues(now.AddDate(0, 0, 1))
	if v, _ := m.Get(id); v.Status == Paused {
		t.Fatal("did not run")
	}
}

func TestHLS(t *testing.T) {
	var want []byte
	var fetched atomic.Int32
	parts := map[string][]byte{}
	pl := "#EXTM3U\n#EXT-X-KEY:METHOD=NONE\n"
	for i := 0; i < 12; i++ {
		p, n := data(50_000+i), fmt.Sprintf("/s%d.ts", i)
		want = append(want, p...)
		parts[n] = p
		pl += "#EXTINF:4,\n" + n + "\n"
	}
	pl += "#EXT-X-ENDLIST\n"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/master.m3u8":
			io.WriteString(w, "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=100,RESOLUTION=1x240\nlow.m3u8\n#EXT-X-STREAM-INF:BANDWIDTH=900000,RESOLUTION=1280x720,CODECS=\"a,b\"\nhi.m3u8\n")
		case "/hi.m3u8":
			io.WriteString(w, pl)
		case "/aes.m3u8":
			io.WriteString(w, "#EXTM3U\n#EXTINF:1,\nx0.ts\n#EXT-X-KEY:METHOD=AES-128,URI=\"/key\"\n#EXTINF:1,\nx1.ts\n#EXT-X-ENDLIST\n")
		case "/drm.m3u8":
			io.WriteString(w, "#EXTM3U\n#EXT-X-KEY:METHOD=SAMPLE-AES,URI=\"skd://x\"\n#EXTINF:1,\nx0.ts\n#EXT-X-ENDLIST\n")
		case "/key", "/x0.ts", "/x1.ts":
			fetched.Add(1)
		default:
			w.Write(parts[r.URL.Path])
		}
	}))
	defer srv.Close()
	t.Setenv("PATH", "") // without ffmpeg the joined stream is kept as it is
	m := newMgr(t)
	id := add(t, m, AddRequest{URL: srv.URL + "/master.m3u8", FileName: "My clip"})
	vs, err := m.Variants(id)
	if err != nil || len(vs) != 2 || vs[0].Label != "720p, 900 kbps" {
		t.Fatalf("%v %v", vs, err)
	}
	m.Start(id)
	v := wait(t, m, id, Complete)
	same(t, v.Path, want)
	if v.FileName != "My clip.ts" {
		t.Error(v.FileName)
	}
	for _, p := range []string{"/aes.m3u8", "/drm.m3u8"} {
		id = add(t, m, AddRequest{URL: srv.URL + p})
		m.Start(id)
		if v := wait(t, m, id, Failed); !strings.Contains(v.Error, "encrypted") {
			t.Error(p, v.Error)
		}
	}
	if n := fetched.Load(); n != 0 {
		t.Errorf("%d keys or parts of encrypted videos were fetched", n)
	}
}

func TestUnknownKindIsRefused(t *testing.T) {
	m := newMgr(t)
	if _, err := m.Add(AddRequest{URL: "https://video.example/watch", Kind: "site"}); err == nil {
		t.Error("accepted")
	}
	id := add(t, m, AddRequest{URL: "https://video.example/watch"})
	m.find(id).Kind = "site" // as an old list on disk could have it
	m.Start(id)
	if v := wait(t, m, id, Failed); !strings.Contains(v.Error, "not supported") {
		t.Error(v.Error)
	}
}

func TestCookiesStayOnTheirHost(t *testing.T) {
	var got sync.Map
	cdn := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got.Store("cdn", r.Header.Get("Cookie"))
		w.Write([]byte("x"))
	}))
	defer cdn.Close()
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got.Store("site", r.Header.Get("Cookie"))
		http.Redirect(w, r, strings.Replace(cdn.URL, "127.0.0.1", "localhost", 1)+"/f.zip", 302)
	}))
	defer site.Close()
	m := newMgr(t)
	id := add(t, m, AddRequest{URL: site.URL + "/go", Cookie: "s=1"})
	m.Start(id)
	wait(t, m, id, Complete)
	if a, _ := got.Load("site"); a != "s=1" {
		t.Error("cookie not sent", a)
	}
	if b, _ := got.Load("cdn"); b != "" {
		t.Error("cookie leaked", b)
	}
}

func TestNames(t *testing.T) {
	for in, want := range map[string]string{
		"a/b:c?.txt": "a_b_c_.txt", "con.txt": "_con.txt", "x. . ": "x", "ab\u202egpj.exe": "abgpj.exe",
	} {
		if got := CleanName(in); got != want {
			t.Errorf("%q -> %q", in, got)
		}
	}
	if n := nameFromDisposition(`attachment; filename="..\..\evil.exe"`); n != "evil.exe" {
		t.Error(n)
	}
	if n := nameFromDisposition(`attachment; filename=my file.zip`); n != "my file.zip" {
		t.Error(n)
	}
	l, err := ExpandBatch("http://x/[08-11].jpg")
	if err != nil || len(l) != 4 || l[0] != "http://x/08.jpg" || l[3] != "http://x/11.jpg" {
		t.Error(l, err)
	}
}
