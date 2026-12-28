// Package engine is the download core: segmented transfers, queues,
// scheduling and persistence. It has no knowledge of windows or browsers.
package engine

import (
	"os"
	"path/filepath"
	"strings"
	"time"
)

type Status string

const (
	Pending     Status = "pending" // waiting for the user to confirm the capture dialog
	Paused      Status = "paused"
	Queued      Status = "queued"
	Downloading Status = "downloading"
	Complete    Status = "complete"
	Failed      Status = "error"
)

// Segment is a byte range [Start, End). End is -1 while the size is unknown.
type Segment struct {
	Start int64 `json:"start"`
	End   int64 `json:"end"`
	Done  int64 `json:"done"`

	owned bool
	state string
}

func (s *Segment) pos() int64     { return s.Start + s.Done }
func (s *Segment) complete() bool { return s.End >= 0 && s.pos() >= s.End }

// Secrets are encrypted at rest (see Manager.Protect) and are never sent to the UI.
type Secrets struct {
	Cookie   string `json:"cookie,omitempty"`
	Username string `json:"username,omitempty"`
	Password string `json:"password,omitempty"`
}

type Item struct {
	ID           string     `json:"id"`
	URL          string     `json:"url"`
	Kind         string     `json:"kind"` // "file" or "hls"
	FileName     string     `json:"fileName"`
	NameLocked   bool       `json:"nameLocked"`
	Dir          string     `json:"dir"`
	DirLocked    bool       `json:"dirLocked"`
	Category     string     `json:"category"`
	Queue        string     `json:"queue"`
	Order        int64      `json:"order"`
	Description  string     `json:"description"`
	Referer      string     `json:"referer"`
	UserAgent    string     `json:"userAgent"`
	PageURL      string     `json:"pageUrl"`
	Size         int64      `json:"size"` // -1 when unknown
	Done         int64      `json:"done"`
	ETag         string     `json:"etag"`
	LastModified string     `json:"lastModified"`
	Resumable    string     `json:"resumable"` // "", "yes", "no"
	Segments     []*Segment `json:"segments"`
	Status       Status     `json:"status"`
	Error        string     `json:"error"`
	MaxConns     int        `json:"maxConns"`   // 0 = use the global setting
	SpeedLimit   int64      `json:"speedLimit"` // bytes per second, 0 = none
	Added        time.Time  `json:"added"`
	LastTry      time.Time  `json:"lastTry"`
	Finished     time.Time  `json:"finished"`
	AudioURL     string     `json:"audioUrl"` // separate audio playlist of an HLS video
	HLSDone      int        `json:"hlsDone"`
	HLSTotal     int        `json:"hlsTotal"`
	Enc          []byte     `json:"enc,omitempty"`

	secret Secrets
	speed  float64
	sample int64
	limit  *Limiter
	run    *transfer
}

func (it *Item) path() string     { return filepath.Join(it.Dir, it.FileName) }
func (it *Item) partPath() string { return filepath.Join(it.Dir, "."+it.ID+".part") }

type Category struct {
	Name string   `json:"name"`
	Exts []string `json:"exts"`
	Dir  string   `json:"dir"`
}

type Queue struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	MaxActive  int    `json:"maxActive"`
	Running    bool   `json:"running"`
	ScheduleOn bool   `json:"scheduleOn"`
	StartAt    string `json:"startAt"` // "HH:MM"
	StopAt     string `json:"stopAt"`  // "HH:MM" or ""
	Days       []int  `json:"days"`    // 0 = Sunday; empty = every day
	OnDone     string `json:"onDone"`  // "none", "exit", "sleep", "shutdown"

	lastStart, lastStop string
	didWork             bool
}

type Login struct {
	Host     string `json:"host"`
	Username string `json:"username"`
	Password string `json:"password"`
}

type Settings struct {
	MaxConns         int        `json:"maxConns"`
	LimitOn          bool       `json:"limitOn"`
	LimitKB          int64      `json:"limitKB"`
	Retries          int        `json:"retries"`
	TimeoutSec       int        `json:"timeoutSec"`
	UserAgent        string     `json:"userAgent"`
	ProxyMode        string     `json:"proxyMode"` // "system", "none", "manual"
	ProxyURL         string     `json:"proxyUrl"`
	Capture          bool       `json:"capture"`
	CaptureExts      []string   `json:"captureExts"`
	CaptureMinKB     int64      `json:"captureMinKB"`
	ExcludedSites    []string   `json:"excludedSites"`
	VideoPanel       bool       `json:"videoPanel"`
	ShowCapture      bool       `json:"showCapture"`
	ShowProgress     bool       `json:"showProgress"`
	ShowComplete     bool       `json:"showComplete"`
	Autostart        bool       `json:"autostart"`
	ClipboardMonitor bool       `json:"clipboardMonitor"`
	Theme            string     `json:"theme"` // "system", "light", "dark"
	Categories       []Category `json:"categories"`
	Logins           []Login    `json:"logins,omitempty"`
}

const General = "General"

func words(s string) []string { return strings.Fields(s) }

func DefaultSettings() Settings {
	home, _ := os.UserHomeDir()
	dl := filepath.Join(home, "Downloads")
	return Settings{
		MaxConns: 8, LimitKB: 1024, Retries: 10, TimeoutSec: 30,
		UserAgent: "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0.0.0 Safari/537.36",
		ProxyMode: "system", Capture: true, VideoPanel: true,
		CaptureExts: words("3gp 7z aac ace aif apk appx arj asf avi bin bz2 csv dmg doc docx epub exe flac flv gz gzip img iso lzh m4a m4v mkv mov mp3 mp4 mpa mpe mpeg mpg msi msix msu ogg ogv pdf plj pps ppt pptx rar rm rmvb rtf sea sit sitx tar tgz tif tiff ts wav webm wma wmv xls xlsx xz z zip zst"),
		ShowCapture: true, ShowProgress: true, ShowComplete: true, Theme: "system",
		Categories: []Category{
			{General, nil, dl},
			{"Compressed", words("zip rar 7z gz gzip tar tgz bz2 xz zst ace arj lzh sit sitx sea z iso img"), filepath.Join(dl, "Compressed")},
			{"Documents", words("pdf doc docx xls xlsx ppt pptx pps rtf txt csv epub odt ods odp md tif tiff"), filepath.Join(dl, "Documents")},
			{"Music", words("mp3 wav wma aac flac m4a ogg opus aif mpa"), filepath.Join(dl, "Music")},
			{"Programs", words("exe msi msix msu appx apk dmg bat jar"), filepath.Join(dl, "Programs")},
			{"Video", words("mp4 mkv avi mov wmv flv webm m4v mpg mpeg mpe 3gp ts ogv rm rmvb asf"), filepath.Join(dl, "Video")},
		},
	}
}
