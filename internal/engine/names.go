package engine

import (
	"fmt"
	"mime"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

var (
	badChars = regexp.MustCompile(`[<>:"/\\|?*\x00-\x1f\x7f]`)
	bidi     = regexp.MustCompile(`[\x{200e}\x{200f}\x{202a}-\x{202e}\x{2066}-\x{2069}]`)
	reserved = regexp.MustCompile(`(?i)^(con|prn|aux|nul|com[0-9]|lpt[0-9])(\.|$)`)
	cdName   = regexp.MustCompile(`(?i)filename\s*=\s*"?([^";]+)`)
)

// CleanName makes any string safe to use as a single Windows file name.
func CleanName(s string) string {
	if !utf8.ValidString(s) {
		r := make([]rune, 0, len(s))
		for i := 0; i < len(s); i++ {
			r = append(r, rune(s[i])) // treat as Latin-1
		}
		s = string(r)
	}
	s = bidi.ReplaceAllString(s, "")
	s = badChars.ReplaceAllString(s, "_")
	s = strings.TrimRight(strings.TrimSpace(s), ". ")
	if reserved.MatchString(s) {
		s = "_" + s
	}
	if r := []rune(s); len(r) > 180 {
		ext := []rune(filepath.Ext(s))
		if len(ext) > 16 {
			ext = nil
		}
		s = strings.TrimRight(string(r[:180-len(ext)]), ". ") + string(ext)
	}
	return s
}

func nameFromDisposition(cd string) string {
	if cd == "" {
		return ""
	}
	name := ""
	if _, p, err := mime.ParseMediaType(cd); err == nil {
		name = p["filename"]
	}
	if name == "" {
		if m := cdName.FindStringSubmatch(cd); m != nil {
			name = strings.TrimSpace(m[1])
		}
	}
	if strings.Contains(name, "%") {
		if u, err := url.PathUnescape(name); err == nil {
			name = u
		}
	}
	name = strings.ReplaceAll(name, "\\", "/")
	if name == "" {
		return ""
	}
	return CleanName(path.Base(name))
}

func nameFromURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	b := path.Base(u.Path)
	if b == "/" || b == "." {
		return ""
	}
	return CleanName(b)
}

var mimeExt = map[string]string{
	"application/zip": ".zip", "application/x-zip-compressed": ".zip", "application/pdf": ".pdf",
	"application/x-rar-compressed": ".rar", "application/vnd.rar": ".rar", "application/x-7z-compressed": ".7z",
	"application/gzip": ".gz", "application/x-msdownload": ".exe", "application/json": ".json",
	"video/mp4": ".mp4", "video/webm": ".webm", "video/x-matroska": ".mkv", "video/quicktime": ".mov",
	"video/x-flv": ".flv", "video/mp2t": ".ts", "audio/mpeg": ".mp3", "audio/mp4": ".m4a", "audio/ogg": ".ogg",
	"audio/wav": ".wav", "audio/flac": ".flac", "audio/webm": ".webm", "image/jpeg": ".jpg", "image/png": ".png",
	"image/gif": ".gif", "image/webp": ".webp", "text/html": ".html", "text/plain": ".txt", "text/csv": ".csv",
}

func extFor(contentType string) string {
	t, _, _ := mime.ParseMediaType(contentType)
	return mimeExt[t]
}

func extOf(name string) string {
	return strings.ToLower(strings.TrimPrefix(filepath.Ext(name), "."))
}

func plausibleExt(name string) bool {
	e := extOf(name)
	return e != "" && len(e) <= 8 && !strings.ContainsAny(e, " _-")
}

func exists(p string) bool { _, err := os.Lstat(p); return err == nil }

func uniqueName(dir, name string) string {
	if !exists(filepath.Join(dir, name)) {
		return name
	}
	ext := filepath.Ext(name)
	base := strings.TrimSuffix(name, ext)
	for i := 1; ; i++ {
		n := fmt.Sprintf("%s (%d)%s", base, i, ext)
		if !exists(filepath.Join(dir, n)) {
			return n
		}
	}
}

func (s *Settings) categoryFor(name string) Category {
	e := extOf(name)
	for _, c := range s.Categories {
		for _, x := range c.Exts {
			if e != "" && x == e {
				return c
			}
		}
	}
	return s.category(General)
}

func (s *Settings) category(name string) Category {
	for _, c := range s.Categories {
		if c.Name == name {
			return c
		}
	}
	if len(s.Categories) > 0 {
		return s.Categories[0]
	}
	return DefaultSettings().Categories[0]
}

var batchRange = regexp.MustCompile(`\[(\d+)-(\d+)\]|\[([a-zA-Z])-([a-zA-Z])\]`)

// ExpandBatch turns http://x/img[001-120].jpg or [a-f] into a list of addresses.
func ExpandBatch(pattern string) ([]string, error) {
	m := batchRange.FindStringSubmatchIndex(pattern)
	if m == nil {
		return nil, fmt.Errorf("add a range such as [001-100] or [a-z] to the address")
	}
	pre, post := pattern[:m[0]], pattern[m[1]:]
	var out []string
	if m[2] >= 0 {
		from, to := pattern[m[2]:m[3]], pattern[m[4]:m[5]]
		a, e1 := strconv.Atoi(from)
		b, e2 := strconv.Atoi(to)
		if e1 != nil || e2 != nil || b < a || b-a >= 10000 {
			return nil, fmt.Errorf("the range must go upward and cover at most 10,000 files")
		}
		for i := a; i <= b; i++ {
			out = append(out, pre+fmt.Sprintf("%0*d", len(from), i)+post)
		}
	} else {
		a, b := pattern[m[6]], pattern[m[8]]
		if b < a || b-a > 25 {
			return nil, fmt.Errorf("the letter range must go upward, for example [a-z]")
		}
		for c := a; c <= b; c++ {
			out = append(out, pre+string(rune(c))+post)
		}
	}
	return out, nil
}
