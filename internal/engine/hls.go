package engine

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Variant is one quality offered by an HLS master playlist.
type Variant struct {
	URL        string `json:"url"`
	Label      string `json:"label"`
	Bandwidth  int    `json:"bandwidth"`
	Resolution string `json:"resolution"`
	Audio      string `json:"audio"` // address of a separate audio playlist
}

type hlsSeg struct {
	url      string
	off, n   int64 // byte range; n = 0 means the whole resource
	isInit   bool
	duration float64
}

var attrRe = regexp.MustCompile(`([A-Z0-9-]+)=("[^"]*"|[^,]*)`)

func attrs(s string) map[string]string {
	out := map[string]string{}
	for _, m := range attrRe.FindAllStringSubmatch(s, -1) {
		out[m[1]] = strings.Trim(m[2], `"`)
	}
	return out
}

func resolve(base, ref string) string {
	b, err := url.Parse(base)
	if err != nil {
		return ref
	}
	r, err := b.Parse(ref)
	if err != nil {
		return ref
	}
	return r.String()
}

func parseMaster(base, text string) []Variant {
	audio := map[string]string{}
	var out []Variant
	var cur map[string]string
	sc := bufio.NewScanner(strings.NewReader(text))
	sc.Buffer(nil, 4<<20)
	for sc.Scan() {
		l := strings.TrimSpace(sc.Text())
		switch {
		case strings.HasPrefix(l, "#EXT-X-MEDIA:"):
			a := attrs(l[13:])
			if a["TYPE"] == "AUDIO" && a["URI"] != "" && (audio[a["GROUP-ID"]] == "" || a["DEFAULT"] == "YES") {
				audio[a["GROUP-ID"]] = resolve(base, a["URI"])
			}
		case strings.HasPrefix(l, "#EXT-X-STREAM-INF:"):
			cur = attrs(l[18:])
		case l != "" && l[0] != '#' && cur != nil:
			bw, _ := strconv.Atoi(cur["BANDWIDTH"])
			v := Variant{URL: resolve(base, l), Bandwidth: bw, Resolution: cur["RESOLUTION"], Audio: cur["AUDIO"]}
			v.Label = fmt.Sprintf("%d kbps", bw/1000)
			if _, h, ok := strings.Cut(v.Resolution, "x"); ok {
				v.Label = h + "p, " + v.Label
			}
			out = append(out, v)
			cur = nil
		}
	}
	for i := range out {
		out[i].Audio = audio[out[i].Audio]
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Bandwidth > out[j].Bandwidth })
	return out
}

func parseMedia(base, text string) ([]hlsSeg, error) {
	var out []hlsSeg
	var dur float64
	var rngOff, rngN, prevEnd int64
	ended := false
	byteRange := func(s string) (n, off int64) {
		a, b, has := strings.Cut(s, "@")
		n, _ = strconv.ParseInt(a, 10, 64)
		off = prevEnd
		if has {
			off, _ = strconv.ParseInt(b, 10, 64)
		}
		return
	}
	sc := bufio.NewScanner(strings.NewReader(text))
	sc.Buffer(nil, 4<<20)
	for sc.Scan() {
		l := strings.TrimSpace(sc.Text())
		switch {
		case strings.HasPrefix(l, "#EXT-X-KEY:"):
			if attrs(l[11:])["METHOD"] != "NONE" {
				return nil, &fatalError{"This video is encrypted. Encrypted videos cannot be downloaded."}
			}
		case strings.HasPrefix(l, "#EXT-X-MAP:"):
			a := attrs(l[11:])
			s := hlsSeg{url: resolve(base, a["URI"]), isInit: true}
			if b := a["BYTERANGE"]; b != "" {
				prevEnd = 0
				s.n, s.off = byteRange(b)
			}
			out = append(out, s)
		case strings.HasPrefix(l, "#EXTINF:"):
			d, _, _ := strings.Cut(l[8:], ",")
			dur, _ = strconv.ParseFloat(d, 64)
		case strings.HasPrefix(l, "#EXT-X-BYTERANGE:"):
			rngN, rngOff = byteRange(l[17:])
		case l == "#EXT-X-ENDLIST":
			ended = true
		case l != "" && l[0] != '#':
			s := hlsSeg{url: resolve(base, l), duration: dur, n: rngN, off: rngOff}
			prevEnd = rngOff + rngN
			rngN, rngOff, dur = 0, 0, 0
			out = append(out, s)
		}
	}
	if len(out) == 0 {
		return nil, &fatalError{"The video playlist is empty."}
	}
	if !ended {
		return nil, &fatalError{"This is a live stream. Only finished videos can be downloaded."}
	}
	return out, nil
}

// get fetches a small resource fully, with an optional byte range.
func (r *request) get(ctx context.Context, u string, off, n, limit int64) ([]byte, string, error) {
	req, err := r.newHTTP(ctx, u)
	if err != nil {
		return nil, "", err
	}
	if n > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", off, off+n-1))
	}
	res, err := r.client.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 && res.StatusCode != 206 {
		return nil, "", &httpError{code: res.StatusCode}
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil {
		return nil, "", err
	}
	if int64(len(b)) > limit {
		return nil, "", &fatalError{"A part of the video is larger than expected."}
	}
	if n > 0 && res.StatusCode == http.StatusOK { // server ignored the range
		if int64(len(b)) < off+n {
			return nil, "", io.ErrUnexpectedEOF
		}
		b = b[off : off+n]
	}
	if n > 0 && int64(len(b)) != n {
		return nil, "", io.ErrUnexpectedEOF
	}
	return b, res.Request.URL.String(), nil
}

func (r *request) playlist(ctx context.Context, u string) (text, base string, err error) {
	b, base, err := r.get(ctx, u, 0, 0, 16<<20)
	if err != nil {
		return "", "", err
	}
	text = strings.TrimPrefix(string(b), "\ufeff")
	if !strings.HasPrefix(strings.TrimSpace(text), "#EXTM3U") {
		return "", "", &fatalError{"The address does not point to a video playlist."}
	}
	return text, base, nil
}

// runHLS downloads every part, joins them, and merges a separate audio track
// when ffmpeg is available. It leaves the result in the part file.
func (t *transfer) runHLS() error {
	m, it := t.m, t.it
	m.mu.Lock()
	part, dir := it.partPath(), it.Dir
	m.mu.Unlock()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return &fatalError{"The folder cannot be created: " + err.Error()}
	}

	video, audio := it.URL, ""
	text, base, err := t.req.playlist(t.ctx, video)
	if err != nil {
		return err
	}
	if vs := parseMaster(base, text); len(vs) > 0 {
		video, audio = vs[0].URL, vs[0].Audio
		if text, base, err = t.req.playlist(t.ctx, video); err != nil {
			return err
		}
	} else {
		audio = it.AudioURL
	}
	vsegs, err := parseMedia(base, text)
	if err != nil {
		return err
	}
	var asegs []hlsSeg
	if audio != "" {
		if text, base, err = t.req.playlist(t.ctx, audio); err != nil {
			return err
		}
		if asegs, err = parseMedia(base, text); err != nil {
			return err
		}
	}
	m.mu.Lock()
	it.HLSTotal, it.HLSDone, it.Done = len(vsegs)+len(asegs), 0, 0
	it.Size, it.Resumable = -1, "yes"
	m.mu.Unlock()

	tmp := part + "s"
	if err := os.MkdirAll(tmp, 0o755); err != nil {
		return &fatalError{err.Error()}
	}
	if err := t.fetchParts(tmp, "v", vsegs); err != nil {
		return err
	}
	if err := t.fetchParts(tmp, "a", asegs); err != nil {
		return err
	}
	fmp4 := vsegs[0].isInit
	ext := ".ts"
	if fmp4 {
		ext = ".mp4"
	}
	if err := joinParts(tmp, "v", len(vsegs), part); err != nil {
		return err
	}
	apart := ""
	if len(asegs) > 0 {
		apart = part + "a"
		if err := joinParts(tmp, "a", len(asegs), apart); err != nil {
			return err
		}
	}
	if ff := findFFmpeg(); ff != "" {
		args := []string{"-y", "-loglevel", "error", "-i", part}
		if apart != "" {
			args = append(args, "-i", apart, "-map", "0:v", "-map", "1:a")
		}
		out := part + ".mp4"
		cmd := exec.CommandContext(t.ctx, ff, append(args, "-c", "copy", "-movflags", "+faststart", out)...)
		if m.Hooks.HideWindow != nil {
			m.Hooks.HideWindow(cmd)
		}
		if cmd.Run() == nil {
			os.Remove(part)
			if err := os.Rename(out, part); err != nil {
				return &fatalError{err.Error()}
			}
			ext = ".mp4"
			if apart != "" {
				os.Remove(apart)
				apart = ""
			}
		} else {
			os.Remove(out)
		}
	}
	os.RemoveAll(tmp)
	st, err := os.Stat(part)
	if err != nil {
		return err
	}
	m.mu.Lock()
	base = strings.TrimSuffix(it.FileName, filepath.Ext(it.FileName))
	it.FileName = base + ext
	it.Size, it.Done = st.Size(), st.Size()
	if apart != "" {
		aext := ".aac"
		if asegs[0].isInit {
			aext = ".m4a"
		}
		name := uniqueName(it.Dir, base+" (audio)"+aext)
		if err := os.Rename(apart, filepath.Join(it.Dir, name)); err == nil {
			it.Error = "The sound of this video is a separate file: " + name + ". Install ffmpeg to have them merged."
		}
	}
	m.mu.Unlock()
	return nil
}

func partName(dir, kind string, i int) string {
	return filepath.Join(dir, fmt.Sprintf("%s%06d", kind, i))
}

func (t *transfer) fetchParts(tmp, kind string, segs []hlsSeg) error {
	m, it := t.m, t.it
	one := func(i int) error {
		s, dst := segs[i], partName(tmp, kind, i)
		if st, err := os.Stat(dst); err == nil {
			m.mu.Lock()
			it.HLSDone++
			it.Done += st.Size()
			m.dirty = true
			m.mu.Unlock()
			return nil
		}
		ctx, cancel := context.WithTimeout(t.ctx, 4*t.timeout)
		defer cancel()
		b, _, err := t.req.get(ctx, s.url, s.off, s.n, 512<<20)
		if err != nil {
			return err
		}
		n := len(b)
		if err := os.WriteFile(dst+".tmp", b, 0o644); err != nil {
			return &fatalError{"The disk refused the data: " + err.Error()}
		}
		if err := os.Rename(dst+".tmp", dst); err != nil {
			return &fatalError{err.Error()}
		}
		m.mu.Lock()
		it.HLSDone++
		it.Done += int64(n)
		m.dirty = true
		m.mu.Unlock()
		if err := m.global.Wait(t.ctx, n); err != nil {
			return err
		}
		return it.limit.Wait(t.ctx, n)
	}
	jobs := make(chan int)
	var wg sync.WaitGroup
	for w := 0; w < min(t.allowed, len(segs)); w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range jobs {
				for try := 0; ; try++ {
					err := one(i)
					if err == nil {
						break
					}
					if t.ctx.Err() != nil {
						return
					}
					if isFatal(err) || try >= t.retries {
						t.fail(err)
						return
					}
					if sleep(t.ctx, backoff(try, err)) != nil {
						return
					}
				}
			}
		}()
	}
feed:
	for i := range segs {
		select {
		case jobs <- i:
		case <-t.ctx.Done():
			break feed
		}
	}
	close(jobs)
	wg.Wait()
	m.mu.Lock()
	defer m.mu.Unlock()
	if t.err != nil {
		return t.err
	}
	return t.ctx.Err()
}

func joinParts(tmp, kind string, n int, dst string) error {
	out, err := os.Create(dst)
	if err != nil {
		return &fatalError{err.Error()}
	}
	defer out.Close()
	for i := 0; i < n; i++ {
		in, err := os.Open(partName(tmp, kind, i))
		if err != nil {
			return err
		}
		_, err = io.Copy(out, in)
		in.Close()
		if err != nil {
			return &fatalError{"The disk refused the data: " + err.Error()}
		}
	}
	return out.Sync()
}

func findFFmpeg() string {
	if exe, err := os.Executable(); err == nil {
		for _, n := range []string{"ffmpeg.exe", "ffmpeg"} {
			if p := filepath.Join(filepath.Dir(exe), n); exists(p) {
				return p
			}
		}
	}
	p, err := exec.LookPath("ffmpeg")
	if err != nil {
		return ""
	}
	return p
}

// Variants lists the qualities behind a playlist address, best first.
func (m *Manager) Variants(id string) ([]Variant, error) {
	m.mu.Lock()
	it := m.find(id)
	if it == nil {
		m.mu.Unlock()
		return nil, errGone
	}
	req := m.requestFor(it)
	m.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	text, base, err := req.playlist(ctx, req.url)
	if err != nil {
		return nil, err
	}
	return parseMaster(base, text), nil
}
